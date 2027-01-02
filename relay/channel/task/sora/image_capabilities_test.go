package sora

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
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
		require.NoError(t, common.Unmarshal(got, &payload))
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

	t.Run("nano-banana-2-lite image_urls_json routes to generations and rewrites images to image_urls", func(t *testing.T) {
		adaptor := &TaskAdaptor{baseURL: "https://neutral-upstream.example"}
		info := &relaycommon.RelayInfo{
			OriginModelName: "nano-banana-2-lite",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gemini-3.1-flash-lite-image",
				IsModelMapped:     true,
				ChannelBaseUrl:    "https://neutral-upstream.example",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"nano-banana-2-lite": {
							Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
							EditsProtocol: kitdto.ImageEditsProtocolImageURLsJSON,
							SizeMode:      kitdto.ImageSizeModeRatio,
							Resolutions:   []string{"1k"},
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{Action: constant.TaskActionImageEdit, HasReferenceImages: true},
		}
		url, err := adaptor.BuildRequestURL(info)
		require.NoError(t, err)
		assert.Equal(t, "https://neutral-upstream.example/v1/images/generations", url)

		bodyBytes := []byte(`{"model":"nano-banana-2-lite","prompt":"restyle","aspect_ratio":"16:9","images":["https://cdn.example/ref.png"]}`)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(bodyBytes))
		c.Request.Header.Set("Content-Type", "application/json")
		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		var out map[string]any
		require.NoError(t, common.DecodeJson(reader, &out))
		assert.Equal(t, []any{"https://cdn.example/ref.png"}, out["image_urls"])
		assert.NotContains(t, out, "images")
		assert.Equal(t, "16:9", out["size"])
	})

	t.Run("gpt-image-2.6 unsupported_params rejects quality and complexity instead of dropping", func(t *testing.T) {
		info := &relaycommon.RelayInfo{
			OriginModelName: "gpt-image-2.6",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gpt-image-2.6-{version}-eco#edits=openai_json",
				IsModelMapped:     true,
				ChannelBaseUrl:    "https://neutral-upstream.example",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"gpt-image-2.6": {
							Operations:        []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
							EditsProtocol:     kitdto.ImageEditsProtocolOpenAIJSONEdits,
							SizeMode:          kitdto.ImageSizeModePixel,
							Resolutions:       []string{"1k", "2k", "4k"},
							Versions:          []string{"flare", "sunburst"},
							UnsupportedParams: []string{"quality", "complexity"},
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		_, err := buildGPTImage26UpstreamBody(nil, info, "gpt-image-2.6-{version}-eco#edits=openai_json", map[string]any{
			"model":      "gpt-image-2.6",
			"prompt":     "a chair",
			"size":       "1:1",
			"resolution": "1k",
			"quality":    "high",
		})
		require.Error(t, err)
		_, err = buildGPTImage26UpstreamBody(nil, info, "gpt-image-2.6-{version}-eco#edits=openai_json", map[string]any{
			"model":      "gpt-image-2.6",
			"prompt":     "a chair",
			"size":       "1:1",
			"resolution": "1k",
			"complexity": "low",
		})
		require.Error(t, err)
	})

	t.Run("gpt-image-2.6 omitted size does not trip missing auto or unsupported aspect_ratio", func(t *testing.T) {
		info := &relaycommon.RelayInfo{
			OriginModelName: "gpt-image-2.6",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gpt-image-2.6-{version}-eco#edits=openai_json",
				IsModelMapped:     true,
				ChannelBaseUrl:    "https://neutral-upstream.example",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"gpt-image-2.6": {
							Operations:        []string{kitdto.ImageOpTextToImage},
							EditsProtocol:     kitdto.ImageEditsProtocolNone,
							SizeMode:          kitdto.ImageSizeModePixel,
							AspectRatios:      []string{"1:1", "16:9"},
							UnsupportedParams: []string{"quality", "complexity"},
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		_, err := buildGPTImage26UpstreamBody(nil, info, "gpt-image-2.6-{version}-eco#edits=openai_json", map[string]any{
			"model":  "gpt-image-2.6",
			"prompt": "a chair",
		})
		require.NoError(t, err)
	})

	t.Run("normalizeImageURLsJSONEditBody errors instead of dropping unrecognized reference object", func(t *testing.T) {
		body := map[string]any{
			"prompt": "cat",
			"images": []any{map[string]any{"unexpected_key": "https://neutral-upstream.example/a.png"}},
		}
		err := normalizeImageURLsJSONEditBody(body)
		require.Error(t, err)
		_, stillPresent := body["images"]
		assert.True(t, stillPresent)
	})
}

func TestValidateNanoBanana2LiteImageRequest(t *testing.T) {
	info := &relaycommon.RelayInfo{
		OriginModelName: "nano-banana-2-lite",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gemini-3.1-flash-lite-image"},
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
	}
	cases := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"valid ratio", `{"model":"nano-banana-2-lite","prompt":"cat","aspect_ratio":"16:9"}`, false},
		{"valid auto", `{"model":"nano-banana-2-lite","prompt":"cat","size":"auto"}`, false},
		{"valid 1K", `{"model":"nano-banana-2-lite","prompt":"cat","resolution":"1K"}`, false},
		{"invalid pixel size", `{"model":"nano-banana-2-lite","prompt":"cat","size":"1024x1024"}`, true},
		{"invalid 2K resolution", `{"model":"nano-banana-2-lite","prompt":"cat","resolution":"2K"}`, true},
		{"mismatched size and aspect_ratio", `{"model":"nano-banana-2-lite","prompt":"cat","size":"1:1","aspect_ratio":"16:9"}`, true},
		{"invalid seed fractional", `{"model":"nano-banana-2-lite","prompt":"cat","seed":1.5}`, true},
		{"invalid n out of range", `{"model":"nano-banana-2-lite","prompt":"cat","n":5}`, true},
		{"invalid quality", `{"model":"nano-banana-2-lite","prompt":"cat","quality":"ultra"}`, true},
		{"valid seed n quality", `{"model":"nano-banana-2-lite","prompt":"cat","seed":7,"n":2,"quality":"high"}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader([]byte(tc.body)))
			c.Request.Header.Set("Content-Type", "application/json")
			var req relaycommon.TaskSubmitReq
			require.NoError(t, common.Unmarshal([]byte(tc.body), &req))
			taskErr := validateNanoBanana2LiteImageRequest(c, info, req)
			if tc.wantErr {
				require.NotNil(t, taskErr)
			} else {
				require.Nil(t, taskErr)
			}
		})
	}
	t.Run("gemini_pixel channel allows explicit pixel size", func(t *testing.T) {
		pixelInfo := &relaycommon.RelayInfo{
			OriginModelName: "nano-banana-2-lite",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gemini-3.1-flash-lite-image",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"nano-banana-2-lite": {
							Operations:    []string{kitdto.ImageOpTextToImage},
							EditsProtocol: kitdto.ImageEditsProtocolNone,
							SizeMode:      kitdto.ImageSizeModeGeminiPixel,
							Resolutions:   []string{"1k"},
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		body := `{"model":"nano-banana-2-lite","prompt":"cat","size":"1024x1536"}`
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader([]byte(body)))
		c.Request.Header.Set("Content-Type", "application/json")
		var req relaycommon.TaskSubmitReq
		require.NoError(t, common.Unmarshal([]byte(body), &req))
		assert.Nil(t, validateNanoBanana2LiteImageRequest(c, pixelInfo, req))
	})
}
