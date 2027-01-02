package sora

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageCapabilitiesDriveSoraAdaptorWireFormat(t *testing.T) {
	t.Run("bare gpt-image-2.6 template with size_mode pixel rewrites 16:9", func(t *testing.T) {
		info := &relaycommon.RelayInfo{
			OriginModelName: "gpt-image-2.6",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gpt-image-2.6",
				IsModelMapped:     true,
				ChannelBaseUrl:    "https://neutral-upstream.example",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"gpt-image-2.6": {
							Operations:    []string{kitdto.ImageOpTextToImage},
							EditsProtocol: kitdto.ImageEditsProtocolNone,
							SizeMode:      kitdto.ImageSizeModePixel,
							Resolutions:   []string{"1k", "2k"},
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		got, err := buildGPTImage26UpstreamBody(nil, info, "gpt-image-2.6", map[string]any{
			"model":      "gpt-image-2.6",
			"prompt":     "a mountain lake",
			"size":       "16:9",
			"resolution": "1k",
		})
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(got, &payload))
		assert.Equal(t, "1536x864", payload["size"])
		assert.Equal(t, "gpt-image-2.6", payload["model"])
	})

	t.Run("image_capabilities edits_protocol openai_json_edits routes to /v1/images/edits without hash directive", func(t *testing.T) {
		adaptor := &TaskAdaptor{baseURL: "https://neutral-upstream.example"}
		info := &relaycommon.RelayInfo{
			OriginModelName: "gpt-image-2.6-flare",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gpt-image-2.6-flare-clean",
				IsModelMapped:     true,
				ChannelBaseUrl:    "https://neutral-upstream.example",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"gpt-image-2.6-flare": {
							Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
							EditsProtocol: kitdto.ImageEditsProtocolOpenAIJSONEdits,
							SizeMode:      kitdto.ImageSizeModePixel,
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{HasReferenceImages: true},
		}
		url, err := adaptor.BuildRequestURL(info)
		require.NoError(t, err)
		assert.Equal(t, "https://neutral-upstream.example/v1/images/edits", url)

		got, err := buildGPTImage26UpstreamBody(nil, info, "gpt-image-2.6-flare-clean", map[string]any{
			"model":      "gpt-image-2.6-flare",
			"prompt":     "restyle",
			"size":       "1:1",
			"resolution": "2k",
			"image_urls": []string{"https://cdn.example/ref.png"},
		})
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, common.Unmarshal(got, &payload))
		assert.Equal(t, "2048x2048", payload["size"])
		assert.Contains(t, payload, "images")
		assert.NotContains(t, payload, "image_urls")
	})

	t.Run("size_mode gemini_pixel triggers rewrite independent of ChannelBaseUrl", func(t *testing.T) {
		info := &relaycommon.RelayInfo{
			OriginModelName: "nano-banana-3",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gemini-nano-banana-3",
				IsModelMapped:     true,
				ChannelBaseUrl:    "https://completely-different.example",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"nano-banana-3": {
							Operations:    []string{kitdto.ImageOpTextToImage},
							EditsProtocol: kitdto.ImageEditsProtocolNone,
							SizeMode:      kitdto.ImageSizeModeGeminiPixel,
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		assert.True(t, imageUsesGeminiPixelSize(info))
	})

	t.Run("size_mode ratio overrides legacy host pixel rewrite", func(t *testing.T) {
		info := &relaycommon.RelayInfo{
			OriginModelName: "nano-banana-3",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gemini-nano-banana-3",
				IsModelMapped:     true,
				ChannelBaseUrl:    "https://" + geminiPixelSizeHost,
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"nano-banana-3": {
							Operations:    []string{kitdto.ImageOpTextToImage},
							EditsProtocol: kitdto.ImageEditsProtocolNone,
							SizeMode:      kitdto.ImageSizeModeRatio,
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		assert.False(t, imageUsesGeminiPixelSize(info))
	})
}
