package dto

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageModelCapabilityValidate(t *testing.T) {
	validCases := map[string]ImageModelCapability{
		"t2i only bare edits": {
			Operations: []string{ImageOpTextToImage},
		},
		"t2i only none edits": {
			Operations:    []string{ImageOpTextToImage},
			EditsProtocol: ImageEditsProtocolNone,
			SizeMode:      ImageSizeModeGeminiPixel,
			Resolutions:   []string{"1k", "2k", "4k"},
		},
		"t2i and i2i pixel 4k": {
			Operations:    []string{ImageOpTextToImage, ImageOpImageToImage},
			EditsProtocol: ImageEditsProtocolOpenAIJSONEdits,
			SizeMode:      ImageSizeModePixel,
			Size4K:        "4096",
			Resolutions:   []string{"2k", "4k"},
			Versions:      []string{"flare", "sunburst"},
			MaxReferences: 16,
		},
		"upscale only": {
			Operations:    []string{ImageOpImageUpscale},
			EditsProtocol: ImageEditsProtocolNone,
		},
		"full nano banana": {
			Operations:    []string{ImageOpTextToImage, ImageOpImageToImage, ImageOpImageUpscale, ImageOpLayerDecomposition},
			EditsProtocol: ImageEditsProtocolImageURLsJSON,
			SizeMode:      ImageSizeModeRatio,
			Resolutions:   []string{"1k", "2k", "4k", "8k"},
		},
		"t2i and i2i multipart edits": {
			Operations:    []string{ImageOpTextToImage, ImageOpImageToImage},
			EditsProtocol: ImageEditsProtocolOpenAIMultipart,
			SizeMode:      ImageSizeModePixel,
			Resolutions:   []string{"1k", "2k", "4k"},
			Versions:      []string{"flare", "sunburst"},
			MaxReferences: 16,
		},
		"explicit aspect ratios and unsupported params": {
			Operations:        []string{ImageOpTextToImage, ImageOpImageToImage},
			EditsProtocol:     ImageEditsProtocolOpenAIJSONEdits,
			SizeMode:          ImageSizeModePixel,
			Resolutions:       []string{"1k", "2k", "4k"},
			Versions:          []string{"flare", "sunburst"},
			AspectRatios:      []string{"1:1", "16:9", "9:16"},
			UnsupportedParams: []string{"quality", "complexity"},
			MaxReferences:     16,
		},
	}
	for name, cap := range validCases {
		t.Run("valid/"+name, func(t *testing.T) {
			require.NoError(t, cap.Validate())
		})
	}

	invalidCases := map[string]ImageModelCapability{
		"empty operations":               {},
		"unknown operation":              {Operations: []string{"video_generation"}},
		"duplicate operation":            {Operations: []string{ImageOpTextToImage, ImageOpTextToImage}},
		"i2i missing edits_protocol":     {Operations: []string{ImageOpTextToImage, ImageOpImageToImage}},
		"i2i none edits_protocol":        {Operations: []string{ImageOpImageToImage}, EditsProtocol: ImageEditsProtocolNone},
		"edits_protocol without i2i":     {Operations: []string{ImageOpTextToImage}, EditsProtocol: ImageEditsProtocolImageURLsJSON},
		"multipart without i2i":          {Operations: []string{ImageOpTextToImage}, EditsProtocol: ImageEditsProtocolOpenAIMultipart},
		"invalid edits_protocol":         {Operations: []string{ImageOpImageToImage}, EditsProtocol: "unknown"},
		"invalid size_mode":              {Operations: []string{ImageOpTextToImage}, SizeMode: "guess"},
		"size_4k without pixel mode":     {Operations: []string{ImageOpTextToImage}, SizeMode: ImageSizeModeRatio, Size4K: "3840"},
		"invalid size_4k":                {Operations: []string{ImageOpTextToImage}, SizeMode: ImageSizeModePixel, Size4K: "2048"},
		"invalid resolution case":        {Operations: []string{ImageOpTextToImage}, Resolutions: []string{"2K"}},
		"duplicate resolution":           {Operations: []string{ImageOpTextToImage}, Resolutions: []string{"1k", "1k"}},
		"invalid version":                {Operations: []string{ImageOpTextToImage}, Versions: []string{"turbo"}},
		"duplicate version":              {Operations: []string{ImageOpTextToImage}, Versions: []string{"flare", "flare"}},
		"invalid aspect ratio":           {Operations: []string{ImageOpTextToImage}, AspectRatios: []string{"1024x1024"}},
		"zero aspect ratio":              {Operations: []string{ImageOpTextToImage}, AspectRatios: []string{"16:0"}},
		"uppercase auto aspect ratio":    {Operations: []string{ImageOpTextToImage}, AspectRatios: []string{"AUTO"}},
		"duplicate aspect ratio":         {Operations: []string{ImageOpTextToImage}, AspectRatios: []string{"1:1", "1:1"}},
		"invalid unsupported param":      {Operations: []string{ImageOpTextToImage}, UnsupportedParams: []string{"prompt"}},
		"duplicate unsupported param":    {Operations: []string{ImageOpTextToImage}, UnsupportedParams: []string{"quality", "quality"}},
		"contradictory aspect ratio uns": {Operations: []string{ImageOpTextToImage}, AspectRatios: []string{"1:1"}, UnsupportedParams: []string{"aspect_ratio"}},
		"negative max_references":        {Operations: []string{ImageOpTextToImage}, MaxReferences: -1},
	}
	for name, cap := range invalidCases {
		t.Run("invalid/"+name, func(t *testing.T) {
			require.Error(t, cap.Validate())
		})
	}
}

func TestChannelOtherSettingsValidateAndLookupImageCapabilities(t *testing.T) {
	require.NoError(t, (*ChannelOtherSettings)(nil).ValidateImageCapabilities())
	require.NoError(t, (&ChannelOtherSettings{}).ValidateImageCapabilities())

	invalidKey := &ChannelOtherSettings{
		ImageCapabilities: map[string]ImageModelCapability{
			" ": {Operations: []string{ImageOpTextToImage}},
		},
	}
	require.Error(t, invalidKey.ValidateImageCapabilities())

	settings := ChannelOtherSettings{
		ImageCapabilities: map[string]ImageModelCapability{
			"gpt-image-2.6": {
				Operations:    []string{ImageOpTextToImage},
				EditsProtocol: ImageEditsProtocolNone,
			},
			"nano-banana-3": {
				Operations:    []string{ImageOpTextToImage, ImageOpImageToImage},
				EditsProtocol: ImageEditsProtocolImageURLsJSON,
			},
		},
	}
	require.NoError(t, settings.ValidateImageCapabilities())
	cap, ok := settings.LookupImageCapability("gpt-image-2.6")
	require.True(t, ok)
	assert.Equal(t, []string{ImageOpTextToImage}, cap.Operations)

	_, ok = settings.LookupImageCapability("missing-model")
	assert.False(t, ok)
}

func TestImageModelCapabilitySupportsAutoSize(t *testing.T) {
	assert.True(t, ImageModelCapability{}.SupportsAutoSize())
	assert.True(t, ImageModelCapability{SizeMode: ImageSizeModeRatio}.SupportsAutoSize())
	assert.False(t, ImageModelCapability{SizeMode: ImageSizeModePixel}.SupportsAutoSize())
	assert.False(t, ImageModelCapability{SizeMode: ImageSizeModeGeminiPixel}.SupportsAutoSize())
	assert.False(t, ImageModelCapability{SizeMode: ImageSizeModeTierOnly}.SupportsAutoSize())
	assert.False(t, ImageModelCapability{SizeMode: ImageSizeModeRatio, AspectRatios: []string{"1:1", "16:9"}}.SupportsAutoSize())
	assert.True(t, ImageModelCapability{SizeMode: ImageSizeModeRatio, AspectRatios: []string{"auto", "1:1"}}.SupportsAutoSize())
	assert.False(t, ImageModelCapability{SizeMode: ImageSizeModeRatio, UnsupportedParams: []string{"aspect_ratio"}}.SupportsAutoSize())
}
