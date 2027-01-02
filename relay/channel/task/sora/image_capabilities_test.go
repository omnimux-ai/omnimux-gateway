package sora

import (
	"bytes"
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestGPTImage26OpenAIMultipartEditsProtocol(t *testing.T) {
	gin.SetMode(gin.TestMode)
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-png-payload")
	jpegBytes := []byte("\xff\xd8\xff\xe0fake-jpeg-payload")
	pngDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	newContext := func(path, body string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, path, bytes.NewReader([]byte(body)))
		c.Request.Header.Set("Content-Type", "application/json")
		bs, err := common.CreateBodyStorage([]byte(body))
		require.NoError(t, err)
		c.Set(common.KeyBodyStorage, bs)
		return c
	}
	multipartInfo := func(resolutions []string) *relaycommon.RelayInfo {
		return &relaycommon.RelayInfo{
			OriginModelName: "gpt-image-2.6",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gpt-image-2.6-1k|gpt-image-2.6-{version}",
				IsModelMapped:     true,
				ChannelBaseUrl:    "https://neutral-upstream.example",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"gpt-image-2.6": {
							Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
							EditsProtocol: kitdto.ImageEditsProtocolOpenAIMultipart,
							SizeMode:      kitdto.ImageSizeModePixel,
							Resolutions:   resolutions,
							Versions:      []string{"flare", "sunburst"},
							MaxReferences: 16,
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
	}

	t.Run("text to image stays JSON and clears stale multipart Content-Type", func(t *testing.T) {
		body := `{"model":"gpt-image-2.6","prompt":"a ceramic vase","size":"16:9","resolution":"1k"}`
		c := newContext("/v1/images/generations", body)
		c.Set(imageTaskContentTypeKey, "multipart/form-data; boundary=stale")
		info := multipartInfo([]string{"1k", "2k", "4k"})
		adaptor := &TaskAdaptor{baseURL: "https://neutral-upstream.example", apiKey: "test-key"}

		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		rawBody, err := io.ReadAll(reader)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, common.Unmarshal(rawBody, &payload))
		assert.Equal(t, "gpt-image-2.6-1k", payload["model"])
		assert.Equal(t, "16:9", payload["size"])
		assert.Equal(t, "1k", payload["resolution"])
		assert.False(t, info.HasReferenceImages)

		targetURL, err := adaptor.BuildRequestURL(info)
		require.NoError(t, err)
		assert.Equal(t, "https://neutral-upstream.example/v1/images/generations", targetURL)

		req := httptest.NewRequest(http.MethodPost, targetURL, bytes.NewReader(rawBody))
		require.NoError(t, adaptor.BuildRequestHeader(c, req, info))
		assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
	})

	t.Run("1k split template with base64 reference uses multipart edits", func(t *testing.T) {
		body := `{"model":"gpt-image-2.6","prompt":"add a star","size":"16:9","resolution":"1k","image_urls":["` + pngDataURL + `"]}`
		c := newContext("/v1/images/edits", body)
		info := multipartInfo([]string{"1k", "2k", "4k"})
		adaptor := &TaskAdaptor{baseURL: "https://neutral-upstream.example", apiKey: "test-key"}

		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		assert.True(t, info.HasReferenceImages)

		targetURL, err := adaptor.BuildRequestURL(info)
		require.NoError(t, err)
		assert.Equal(t, "https://neutral-upstream.example/v1/images/edits", targetURL)

		rawBody, err := io.ReadAll(reader)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, targetURL, bytes.NewReader(rawBody))
		require.NoError(t, adaptor.BuildRequestHeader(c, req, info))
		mediaType, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
		require.NoError(t, err)
		assert.Equal(t, "multipart/form-data", mediaType)

		form, err := multipart.NewReader(bytes.NewReader(rawBody), params["boundary"]).ReadForm(1 << 20)
		require.NoError(t, err)
		t.Cleanup(func() { _ = form.RemoveAll() })
		assert.Equal(t, []string{"gpt-image-2.6-1k"}, form.Value["model"])
		assert.Equal(t, []string{"16:9"}, form.Value["size"])
		assert.Equal(t, []string{"1k"}, form.Value["resolution"])
		assert.Equal(t, []string{"add a star"}, form.Value["prompt"])
		require.Len(t, form.File["image"], 1)
		f, err := form.File["image"][0].Open()
		require.NoError(t, err)
		t.Cleanup(func() { _ = f.Close() })
		gotBytes, err := io.ReadAll(f)
		require.NoError(t, err)
		assert.Equal(t, pngBytes, gotBytes)
		assert.Equal(t, "image/png", form.File["image"][0].Header.Get("Content-Type"))
	})

	t.Run("2k and 4k mixed base64 and HTTPS URL preserve order and pixel size", func(t *testing.T) {
		origFetch := gptImage26FetchReferenceImage
		gptImage26FetchReferenceImage = func(rawURL string, maxBytes int64) ([]byte, string, error) {
			assert.Equal(t, "https://cdn.example/ref2.jpg", rawURL)
			assert.Positive(t, maxBytes)
			return jpegBytes, "image/jpeg", nil
		}
		t.Cleanup(func() { gptImage26FetchReferenceImage = origFetch })

		for _, tc := range []struct {
			name       string
			resolution string
			size       string
			wantSize   string
		}{
			{"2k square", "2k", "1:1", "2048x2048"},
			{"4k landscape", "4k", "16:9", "3840x2160"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				body := `{"model":"gpt-image-2.6","version":"flare","prompt":"merge both","size":"` + tc.size + `","resolution":"` + tc.resolution + `","image_urls":["` + pngDataURL + `","https://cdn.example/ref2.jpg"]}`
				c := newContext("/v1/images/edits", body)
				info := multipartInfo([]string{"1k", "2k", "4k"})
				adaptor := &TaskAdaptor{baseURL: "https://neutral-upstream.example", apiKey: "test-key"}

				reader, err := adaptor.BuildRequestBody(c, info)
				require.NoError(t, err)
				rawBody, err := io.ReadAll(reader)
				require.NoError(t, err)
				req := httptest.NewRequest(http.MethodPost, "https://neutral-upstream.example/v1/images/edits", bytes.NewReader(rawBody))
				require.NoError(t, adaptor.BuildRequestHeader(c, req, info))
				_, params, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
				require.NoError(t, err)
				form, err := multipart.NewReader(bytes.NewReader(rawBody), params["boundary"]).ReadForm(1 << 20)
				require.NoError(t, err)
				t.Cleanup(func() { _ = form.RemoveAll() })
				assert.Equal(t, []string{"gpt-image-2.6-flare"}, form.Value["model"])
				assert.Equal(t, []string{tc.wantSize}, form.Value["size"])
				assert.Empty(t, form.Value["resolution"])
				require.Len(t, form.File["image"], 2)

				f0, err := form.File["image"][0].Open()
				require.NoError(t, err)
				t.Cleanup(func() { _ = f0.Close() })
				b0, err := io.ReadAll(f0)
				require.NoError(t, err)
				assert.Equal(t, pngBytes, b0)
				assert.Equal(t, "image/png", form.File["image"][0].Header.Get("Content-Type"))

				f1, err := form.File["image"][1].Open()
				require.NoError(t, err)
				t.Cleanup(func() { _ = f1.Close() })
				b1, err := io.ReadAll(f1)
				require.NoError(t, err)
				assert.Equal(t, jpegBytes, b1)
				assert.Equal(t, "image/jpeg", form.File["image"][1].Header.Get("Content-Type"))
			})
		}
	})

	t.Run("retry from multipart channel to JSON edits channel resets Content-Type", func(t *testing.T) {
		body := `{"model":"gpt-image-2.6","prompt":"restyle","size":"1:1","resolution":"2k","image_urls":["https://cdn.example/ref.png"]}`
		c := newContext("/v1/images/edits", body)
		c.Set(imageTaskContentTypeKey, "multipart/form-data; boundary=prior-attempt")
		jsonInfo := &relaycommon.RelayInfo{
			OriginModelName: "gpt-image-2.6",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gpt-image-2.6-{version}",
				IsModelMapped:     true,
				ChannelBaseUrl:    "https://neutral-upstream.example",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"gpt-image-2.6": {
							Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
							EditsProtocol: kitdto.ImageEditsProtocolOpenAIJSONEdits,
							SizeMode:      kitdto.ImageSizeModePixel,
							Resolutions:   []string{"2k", "4k"},
							Versions:      []string{"flare", "sunburst"},
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		adaptor := &TaskAdaptor{baseURL: "https://neutral-upstream.example", apiKey: "test-key"}
		reader, err := adaptor.BuildRequestBody(c, jsonInfo)
		require.NoError(t, err)
		rawBody, err := io.ReadAll(reader)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "https://neutral-upstream.example/v1/images/edits", bytes.NewReader(rawBody))
		require.NoError(t, adaptor.BuildRequestHeader(c, req, jsonInfo))
		assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
		var payload map[string]any
		require.NoError(t, common.Unmarshal(rawBody, &payload))
		assert.Contains(t, payload, "images")
	})

	t.Run("fail-closed guards reject unsupported model, non-image data URL, oversize ref, and disallowed resolution", func(t *testing.T) {
		adaptor := &TaskAdaptor{baseURL: "https://neutral-upstream.example", apiKey: "test-key"}

		nonGPTInfo := &relaycommon.RelayInfo{
			OriginModelName: "nano-banana-3",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "gemini-nano-banana-3",
				IsModelMapped:     true,
				ChannelBaseUrl:    "https://neutral-upstream.example",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{
					ImageCapabilities: map[string]kitdto.ImageModelCapability{
						"nano-banana-3": {
							Operations:    []string{kitdto.ImageOpTextToImage, kitdto.ImageOpImageToImage},
							EditsProtocol: kitdto.ImageEditsProtocolOpenAIMultipart,
						},
					},
				},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{HasReferenceImages: true},
		}
		_, err := adaptor.BuildRequestURL(nonGPTInfo)
		require.ErrorContains(t, err, "openai_multipart protocol is not supported")

		textBody := `{"model":"nano-banana-3","prompt":"edit","image_urls":["https://cdn.example/a.png"]}`
		_, err = adaptor.BuildRequestBody(newContext("/v1/images/edits", textBody), nonGPTInfo)
		require.ErrorContains(t, err, "openai_multipart protocol is not supported")

		badMime := "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte("hello"))
		badMimeBody := `{"model":"gpt-image-2.6","prompt":"edit","size":"1:1","resolution":"1k","image_urls":["` + badMime + `"]}`
		_, err = adaptor.BuildRequestBody(newContext("/v1/images/edits", badMimeBody), multipartInfo([]string{"1k"}))
		require.ErrorContains(t, err, "support only PNG, JPEG, and WebP")

		_, _, err = loadGPTImage26ReferenceImage(badMime)
		require.ErrorContains(t, err, "not a supported image")

		_, _, err = loadGPTImage26ReferenceImage("data:image/png,not-base64")
		require.ErrorContains(t, err, "base64 encoding")

		_, _, err = loadGPTImage26ReferenceImage("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte("<svg/>")))
		require.ErrorContains(t, err, "not a supported image")

		// Non-canonical image/jpg canonicalizes to image/jpeg and .jpg filename.
		jpgBody := `{"model":"gpt-image-2.6","prompt":"edit","size":"1:1","resolution":"1k","output_format":"png","image_urls":["data:image/jpg;base64,` + base64.StdEncoding.EncodeToString(jpegBytes) + `"]}`
		jpgCtx := newContext("/v1/images/edits", jpgBody)
		jpgInfo := multipartInfo([]string{"1k"})
		jpgReader, err := adaptor.BuildRequestBody(jpgCtx, jpgInfo)
		require.NoError(t, err)
		jpgRaw, err := io.ReadAll(jpgReader)
		require.NoError(t, err)
		jpgReq := httptest.NewRequest(http.MethodPost, "https://neutral-upstream.example/v1/images/edits", bytes.NewReader(jpgRaw))
		require.NoError(t, adaptor.BuildRequestHeader(jpgCtx, jpgReq, jpgInfo))
		_, jpgParams, err := mime.ParseMediaType(jpgReq.Header.Get("Content-Type"))
		require.NoError(t, err)
		jpgForm, err := multipart.NewReader(bytes.NewReader(jpgRaw), jpgParams["boundary"]).ReadForm(1 << 20)
		require.NoError(t, err)
		t.Cleanup(func() { _ = jpgForm.RemoveAll() })
		assert.Equal(t, []string{"png"}, jpgForm.Value["output_format"])
		require.Len(t, jpgForm.File["image"], 1)
		assert.Equal(t, "image/jpeg", jpgForm.File["image"][0].Header.Get("Content-Type"))
		assert.True(t, strings.HasSuffix(jpgForm.File["image"][0].Filename, ".jpg"))

		// Exact 20 MiB boundary (mod 3 == 2, producing '=' padding) must pass; +1 byte must fail.
		exactLimit := make([]byte, gptImage26MaxReferenceBytes)
		copy(exactLimit, pngBytes)
		exactData, exactMIME, err := loadGPTImage26ReferenceImage("data:image/png;base64," + base64.StdEncoding.EncodeToString(exactLimit))
		require.NoError(t, err)
		assert.Len(t, exactData, gptImage26MaxReferenceBytes)
		assert.Equal(t, "image/png", exactMIME)

		overByOne := make([]byte, gptImage26MaxReferenceBytes+1)
		copy(overByOne, pngBytes)
		_, _, err = loadGPTImage26ReferenceImage("data:image/png;base64," + base64.StdEncoding.EncodeToString(overByOne))
		require.ErrorContains(t, err, "exceeds maximum allowed size")

		oversizeB64 := "data:image/png;base64," + strings.Repeat("A", (gptImage26MaxReferenceBytes+16)*4/3)
		_, _, err = loadGPTImage26ReferenceImage(oversizeB64)
		require.ErrorContains(t, err, "exceeds maximum allowed size")

		// Direct coverage for fetchGPTImage26ReferenceImage error, size limit, and MIME sniffing paths.
		origDL := gptImage26DownloadRequest
		t.Cleanup(func() { gptImage26DownloadRequest = origDL })
		makeResp := func(status int, ct string, cl int64, body []byte) *http.Response {
			hdr := make(http.Header)
			if ct != "" {
				hdr.Set("Content-Type", ct)
			}
			return &http.Response{StatusCode: status, Header: hdr, ContentLength: cl, Body: io.NopCloser(bytes.NewReader(body))}
		}
		for _, tc := range []struct {
			name    string
			resp    *http.Response
			limit   int64
			wantErr string
			wantCT  string
		}{
			{"http 404", makeResp(http.StatusNotFound, "image/png", 4, []byte("nope")), 64, "HTTP 404", ""},
			{"content-length overflow", makeResp(http.StatusOK, "image/png", 100, pngBytes), 10, "exceeds maximum allowed size", ""},
			{"stream overflow without content-length", makeResp(http.StatusOK, "image/png", -1, bytes.Repeat([]byte("a"), 32)), 16, "exceeds maximum allowed size", ""},
			{"empty body", makeResp(http.StatusOK, "image/png", 0, nil), 64, "empty", ""},
			{"non-image header", makeResp(http.StatusOK, "text/html", -1, []byte("<html/>")), 64, "not a supported image", ""},
			{"octet-stream sniffs png", makeResp(http.StatusOK, "application/octet-stream", -1, pngBytes), 64, "", "image/png"},
		} {
			gptImage26DownloadRequest = func(_ string, _ ...string) (*http.Response, error) { return tc.resp, nil }
			gotBytes, gotCT, fetchErr := fetchGPTImage26ReferenceImage("https://cdn.example/test", tc.limit)
			if tc.wantErr != "" {
				require.ErrorContains(t, fetchErr, tc.wantErr, tc.name)
			} else {
				require.NoError(t, fetchErr, tc.name)
				assert.Equal(t, tc.wantCT, gotCT, tc.name)
				assert.Equal(t, pngBytes, gotBytes, tc.name)
			}
		}

		disallowedResBody := `{"model":"gpt-image-2.6","prompt":"edit","size":"1:1","resolution":"4k","image_urls":["` + pngDataURL + `"]}`
		_, err = adaptor.BuildRequestBody(newContext("/v1/images/edits", disallowedResBody), multipartInfo([]string{"1k", "2k"}))
		require.ErrorContains(t, err, "does not accept requested operation or parameters")
	})
}
