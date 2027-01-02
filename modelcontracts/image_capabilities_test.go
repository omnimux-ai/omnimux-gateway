package modelcontracts

import (
	"testing"

	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func findParam(t *testing.T, op Operation, name string) Parameter {
	t.Helper()
	for _, p := range op.Parameters {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("parameter %q not found on operation %q", name, op.ID)
	return Parameter{}
}

func findOp(t *testing.T, modelID, opID string) Operation {
	t.Helper()
	contract, ok := For(modelID)
	require.True(t, ok, "contract %q must exist", modelID)
	for _, op := range contract.Operations {
		if op.ID == opID {
			return op
		}
	}
	t.Fatalf("operation %q not found on model %q", opID, modelID)
	return Operation{}
}

func TestImageCapabilityAllows(t *testing.T) {
	t2iOnly := kitdto.ImageModelCapability{
		Operations:    []string{kitdto.ImageOpTextToImage},
		EditsProtocol: kitdto.ImageEditsProtocolNone,
		Resolutions:   []string{"1k", "2k"},
	}
	assert.True(t, ImageCapabilityAllows(t2iOnly, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Resolution: "1k"}))
	assert.False(t, ImageCapabilityAllows(t2iOnly, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, ReferenceCount: 1}))
	assert.False(t, ImageCapabilityAllows(t2iOnly, &ImageRouteIntent{Operation: kitdto.ImageOpImageUpscale}))
	assert.False(t, ImageCapabilityAllows(t2iOnly, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Resolution: "4k"}))
	assert.False(t, ImageCapabilityAllows(t2iOnly, &ImageRouteIntent{Operation: ""}))

	editor := kitdto.ImageModelCapability{
		Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
		EditsProtocol: kitdto.ImageEditsProtocolOpenAIJSONEdits,
		SizeMode:      kitdto.ImageSizeModePixel,
		Resolutions:   []string{"2k", "4k"},
		Versions:      []string{"flare"},
		MaxReferences: 2,
	}
	assert.True(t, ImageCapabilityAllows(editor, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, Version: "flare", Resolution: "2k", ReferenceCount: 2}))
	assert.False(t, ImageCapabilityAllows(editor, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, Version: "flare", Resolution: "2k", ReferenceCount: 3}))
	assert.False(t, ImageCapabilityAllows(editor, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, Version: "sunburst", Resolution: "2k", ReferenceCount: 1}))
	assert.False(t, ImageCapabilityAllows(editor, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Version: "flare", Resolution: "1k"}))

	invalid := kitdto.ImageModelCapability{
		Operations:    []string{kitdto.ImageOpImageToImage},
		EditsProtocol: kitdto.ImageEditsProtocolNone,
	}
	assert.False(t, ImageCapabilityAllows(invalid, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, ReferenceCount: 1}))

	restricted := kitdto.ImageModelCapability{
		Operations:        []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
		EditsProtocol:     kitdto.ImageEditsProtocolOpenAIJSONEdits,
		SizeMode:          kitdto.ImageSizeModePixel,
		Resolutions:       []string{"1k", "2k", "4k"},
		AspectRatios:      []string{"1:1", "16:9"},
		UnsupportedParams: []string{"quality", "complexity", "n"},
	}
	assert.True(t, ImageCapabilityAllows(restricted, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Resolution: "2k", AspectRatio: "16:9", Count: 1}))
	assert.False(t, ImageCapabilityAllows(restricted, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Resolution: "2k", AspectRatio: "9:16"}))
	assert.False(t, ImageCapabilityAllows(restricted, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Resolution: "2k", Quality: "high"}))
	assert.False(t, ImageCapabilityAllows(restricted, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Resolution: "2k", Complexity: "medium"}))
	assert.False(t, ImageCapabilityAllows(restricted, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, Resolution: "2k", Count: 2}))

	allUnsup := kitdto.ImageModelCapability{
		Operations:        []string{kitdto.ImageOpTextToImage},
		UnsupportedParams: []string{"seed", "size", "resolution", "version"},
	}
	assert.True(t, ImageCapabilityAllows(allUnsup, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage}))
	assert.False(t, ImageCapabilityAllows(allUnsup, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, HasSeed: true}))
	assert.False(t, ImageCapabilityAllows(allUnsup, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, HasSize: true}))
	assert.False(t, ImageCapabilityAllows(allUnsup, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, HasResolution: true}))
	assert.False(t, ImageCapabilityAllows(allUnsup, &ImageRouteIntent{Operation: kitdto.ImageOpTextToImage, HasVersion: true}))

	assert.True(t, ImageCapabilitiesEquivalent(
		kitdto.ImageModelCapability{Operations: []string{"text_to_image"}, SizeMode: ""},
		kitdto.ImageModelCapability{Operations: []string{"text_to_image"}, SizeMode: "ratio"},
	))

	// Legacy desktop v2.0.47/v2.0.48 compat: pixel channel without explicit AspectRatios still accepts "auto"
	pixelNoList := kitdto.ImageModelCapability{
		Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
		EditsProtocol: kitdto.ImageEditsProtocolOpenAIJSONEdits,
		SizeMode:      kitdto.ImageSizeModePixel,
		Resolutions:   []string{"1k", "2k", "4k"},
	}
	assert.True(t, ImageCapabilityAllows(pixelNoList, &ImageRouteIntent{Operation: kitdto.ImageOpImageToImage, Resolution: "1k", AspectRatio: "auto", ReferenceCount: 1}))

	assert.True(t, ImageCapabilitiesEquivalent(
		kitdto.ImageModelCapability{Operations: []string{"image_to_image", "text_to_image"}, EditsProtocol: "image_urls_json", Resolutions: []string{"2k", "1k"}},
		kitdto.ImageModelCapability{Operations: []string{"text_to_image", "image_to_image"}, EditsProtocol: "image_urls_json", Resolutions: []string{"1k", "2k"}},
	))
	assert.False(t, ImageCapabilitiesEquivalent(
		kitdto.ImageModelCapability{Operations: []string{"text_to_image"}, SizeMode: "ratio"},
		kitdto.ImageModelCapability{Operations: []string{"text_to_image"}, SizeMode: "pixel"},
	))
}

func TestProjectImageOperationForCapabilities(t *testing.T) {
	t.Run("gpt-image-2.6 i2i pixel-only drops auto and defaults to 1:1", func(t *testing.T) {
		orig := findOp(t, "gpt-image-2.6", kitdto.ImageOpImageToImage)
		origAspect := findParam(t, orig, "aspect_ratio")
		projected, ok := ProjectImageOperationForCapabilities(orig, []kitdto.ImageModelCapability{
			{
				Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
				EditsProtocol: kitdto.ImageEditsProtocolOpenAIJSONEdits,
				SizeMode:      kitdto.ImageSizeModePixel,
				Resolutions:   []string{"1k", "2k", "4k"},
				Versions:      []string{"flare", "sunburst"},
				MaxReferences: 16,
			},
			{
				Operations:    []string{kitdto.ImageOpTextToImage},
				EditsProtocol: kitdto.ImageEditsProtocolNone,
				SizeMode:      kitdto.ImageSizeModeRatio,
				Resolutions:   []string{"1k", "2k", "4k"},
				Versions:      []string{"flare", "sunburst"},
			},
		})
		require.True(t, ok)
		aspect := findParam(t, projected, "aspect_ratio")
		assert.NotContains(t, aspect.Enum, "auto")
		assert.Equal(t, "1:1", aspect.Default)
		assert.Contains(t, findParam(t, orig, "aspect_ratio").Enum, "auto", "must not mutate source contract")
		assert.Equal(t, origAspect.Default, findParam(t, orig, "aspect_ratio").Default)
	})

	t.Run("gpt-image-2.6 i2i mixed ratio and pixel intersects strictly and drops auto", func(t *testing.T) {
		orig := findOp(t, "gpt-image-2.6", kitdto.ImageOpImageToImage)
		projected, ok := ProjectImageOperationForCapabilities(orig, []kitdto.ImageModelCapability{
			{
				Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
				EditsProtocol: kitdto.ImageEditsProtocolImageURLsJSON,
				SizeMode:      kitdto.ImageSizeModeRatio,
				Resolutions:   []string{"1k", "2k", "4k"},
				Versions:      []string{"flare", "sunburst"},
				MaxReferences: 16,
			},
			{
				Operations:        []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
				EditsProtocol:     kitdto.ImageEditsProtocolOpenAIJSONEdits,
				SizeMode:          kitdto.ImageSizeModePixel,
				Resolutions:       []string{"1k", "2k"},
				Versions:          []string{"flare", "sunburst"},
				UnsupportedParams: []string{"quality", "complexity"},
				MaxReferences:     8,
			},
		})
		require.True(t, ok)
		aspect := findParam(t, projected, "aspect_ratio")
		assert.NotContains(t, aspect.Enum, "auto")
		assert.Equal(t, "1:1", aspect.Default)
		res := findParam(t, projected, "resolution")
		assert.Equal(t, []any{"1K", "2K"}, res.Enum)
		assert.Equal(t, []string{"1K", "2K"}, projected.Output.Sizes)
		for _, p := range projected.Parameters {
			assert.NotEqual(t, "quality", p.Name)
			assert.NotEqual(t, "complexity", p.Name)
		}
		require.NotNil(t, projected.Inputs[1].Max)
		assert.Equal(t, 8, *projected.Inputs[1].Max)
	})

	t.Run("gpt-image-2.6-flare 2k-only pixel narrows resolution to fixed 2K and drops auto", func(t *testing.T) {
		orig := findOp(t, "gpt-image-2.6-flare", kitdto.ImageOpImageToImage)
		projected, ok := ProjectImageOperationForCapabilities(orig, []kitdto.ImageModelCapability{
			{
				Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
				EditsProtocol: kitdto.ImageEditsProtocolImageURLsJSON,
				SizeMode:      kitdto.ImageSizeModePixel,
				Resolutions:   []string{"2k"},
				Versions:      []string{"flare"},
				MaxReferences: 16,
			},
		})
		require.True(t, ok)
		aspect := findParam(t, projected, "aspect_ratio")
		assert.NotContains(t, aspect.Enum, "auto")
		assert.Equal(t, "1:1", aspect.Default)

		res := findParam(t, projected, "resolution")
		assert.Equal(t, []any{"2K"}, res.Enum)
		assert.Equal(t, "2K", res.Fixed)
		assert.Equal(t, "2K", res.Default)
		assert.Equal(t, []string{"2K"}, projected.Output.Sizes)
	})

	t.Run("nano-banana-3 gemini_pixel t2i-only excludes i2i and upscale and narrows 8K", func(t *testing.T) {
		caps := []kitdto.ImageModelCapability{
			{
				Operations:    []string{kitdto.ImageOpTextToImage},
				EditsProtocol: kitdto.ImageEditsProtocolNone,
				SizeMode:      kitdto.ImageSizeModeGeminiPixel,
				Resolutions:   []string{"1k", "2k", "4k"},
			},
		}
		_, i2iOK := ProjectImageOperationForCapabilities(findOp(t, "nano-banana-3", kitdto.ImageOpImageToImage), caps)
		assert.False(t, i2iOK)
		_, upscaleOK := ProjectImageOperationForCapabilities(findOp(t, "nano-banana-3", kitdto.ImageOpImageUpscale), caps)
		assert.False(t, upscaleOK)

		t2i, t2iOK := ProjectImageOperationForCapabilities(findOp(t, "nano-banana-3", kitdto.ImageOpTextToImage), caps)
		require.True(t, t2iOK)
		aspect := findParam(t, t2i, "aspect_ratio")
		assert.NotContains(t, aspect.Enum, "auto")
		assert.Equal(t, "1:1", aspect.Default)
		res := findParam(t, t2i, "resolution")
		assert.Equal(t, []any{"1K", "2K", "4K"}, res.Enum)
		assert.Equal(t, []string{"1K", "2K", "4K"}, t2i.Output.Sizes)
	})

	t.Run("seedream-5-5 size K-tier narrowing drops 1.5K", func(t *testing.T) {
		orig := findOp(t, "seedream-5-5", kitdto.ImageOpTextToImage)
		projected, ok := ProjectImageOperationForCapabilities(orig, []kitdto.ImageModelCapability{
			{
				Operations:    []string{kitdto.ImageOpTextToImage},
				EditsProtocol: kitdto.ImageEditsProtocolNone,
				SizeMode:      kitdto.ImageSizeModeTierOnly,
				Resolutions:   []string{"1k", "2k"},
			},
		})
		require.True(t, ok)
		size := findParam(t, projected, "size")
		assert.Equal(t, []any{"1K", "2K"}, size.Enum)
		assert.Equal(t, "2K", size.Default)
		assert.Equal(t, []string{"1K", "2K"}, projected.Output.Sizes)
	})

	t.Run("max_references clamps 16 to 4 and never widens smaller max", func(t *testing.T) {
		orig := findOp(t, "gpt-image-2.6", kitdto.ImageOpImageToImage)
		clamped, ok := ProjectImageOperationForCapabilities(orig, []kitdto.ImageModelCapability{
			{
				Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
				EditsProtocol: kitdto.ImageEditsProtocolImageURLsJSON,
				SizeMode:      kitdto.ImageSizeModeRatio,
				MaxReferences: 4,
			},
		})
		require.True(t, ok)
		require.NotNil(t, clamped.Inputs[1].Max)
		assert.Equal(t, 4, *clamped.Inputs[1].Max)
		assert.Equal(t, 16, *orig.Inputs[1].Max, "must not mutate original input max")

		sunburst25 := findOp(t, "gpt-image-2.5-sunburst", kitdto.ImageOpImageToImage)
		kept, ok := ProjectImageOperationForCapabilities(sunburst25, []kitdto.ImageModelCapability{
			{
				Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
				EditsProtocol: kitdto.ImageEditsProtocolImageURLsJSON,
				MaxReferences: 16,
			},
		})
		require.True(t, ok)
		require.NotNil(t, kept.Inputs[1].Max)
		assert.Equal(t, 1, *kept.Inputs[1].Max)
	})

	t.Run("disjoint declared resolutions fail closed instead of widening to full contract", func(t *testing.T) {
		orig := findOp(t, "gpt-image-2.6", kitdto.ImageOpTextToImage)
		_, ok := ProjectImageOperationForCapabilities(orig, []kitdto.ImageModelCapability{
			{Operations: []string{kitdto.ImageOpTextToImage}, Resolutions: []string{"1k"}},
			{Operations: []string{kitdto.ImageOpTextToImage}, Resolutions: []string{"2k"}},
		})
		assert.False(t, ok)
	})

	t.Run("non-empty intersection disjoint from contract enum fails closed", func(t *testing.T) {
		orig := findOp(t, "gpt-image-2.6", kitdto.ImageOpTextToImage)
		_, ok := ProjectImageOperationForCapabilities(orig, []kitdto.ImageModelCapability{
			{Operations: []string{kitdto.ImageOpTextToImage}, Resolutions: []string{"8k"}},
		})
		assert.False(t, ok)
		_, ok = ProjectImageOperationForCapabilities(orig, []kitdto.ImageModelCapability{
			{Operations: []string{kitdto.ImageOpTextToImage}, AspectRatios: []string{"7:3"}},
		})
		assert.False(t, ok)
	})
}
