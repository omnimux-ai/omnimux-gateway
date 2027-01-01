package sora

import (
	"io"
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func geminiPixelSizeRelayInfo(origin, upstream string) *relaycommon.RelayInfo {
	info := newImageRelayInfo(origin, constant.TaskActionGenerate)
	info.UpstreamModelName = upstream
	info.ChannelBaseUrl = "https://api.goeasyapi.xyz"
	return info
}

func buildImageBody(t *testing.T, info *relaycommon.RelayInfo, body string) map[string]any {
	t.Helper()
	ctx := newJSONImageContext(t, "/v1/images/generations", body)
	reader, err := (&TaskAdaptor{}).BuildRequestBody(ctx, info)
	require.NoError(t, err)
	encoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, common.Unmarshal(encoded, &got))
	return got
}

func TestGeminiPixelSizeHostRecognition(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	info.ChannelMeta = &relaycommon.ChannelMeta{ChannelBaseUrl: "https://api.goeasyapi.xyz"}
	assert.True(t, geminiImageNeedsPixelSize(info))

	info.ChannelBaseUrl = "https://api.apimart.ai"
	assert.False(t, geminiImageNeedsPixelSize(info))

	info.ChannelBaseUrl = "https://api.goeasyapi.xyz.evil.example"
	assert.False(t, geminiImageNeedsPixelSize(info))
	assert.False(t, geminiImageNeedsPixelSize(nil))
	assert.False(t, geminiImageNeedsPixelSize(&relaycommon.RelayInfo{}))
}

// TestGeminiPixelSizeNanoBanana21 guards the GoEasy sync contract: its
// Gemini SKUs reject the ratio `size` and the `quality` tier that APIMart and
// EvoLink read, so the relay must send WIDTHxHEIGHT pixels for the billed tier.
func TestGeminiPixelSizeNanoBanana21(t *testing.T) {
	t.Run("default 2K with ratio becomes 2K pixels", func(t *testing.T) {
		info := geminiPixelSizeRelayInfo("nano-banana-2-1", "gemini-nano-banana-2.1")
		got := buildImageBody(t, info, `{"model":"nano-banana-2-1","prompt":"a cat","size":"16:9"}`)
		assert.Equal(t, "gemini-nano-banana-2.1", got["model"])
		assert.Equal(t, "2752x1536", got["size"])
		_, hasQuality := got["quality"]
		assert.False(t, hasQuality)
		_, hasResolution := got["resolution"]
		assert.False(t, hasResolution)
		_, hasAspect := got["aspect_ratio"]
		assert.False(t, hasAspect)
	})

	t.Run("explicit 4K with aspect_ratio scales the box", func(t *testing.T) {
		info := geminiPixelSizeRelayInfo("nano-banana-2-1", "gemini-nano-banana-2.1")
		ctx := newJSONImageContext(t, "/v1/images/generations", `{"model":"nano-banana-2-1","prompt":"a cat","aspect_ratio":"16:9"}`)
		ctx.Set("task_request", relaycommon.TaskSubmitReq{Resolution: "4K"})
		reader, err := (&TaskAdaptor{}).BuildRequestBody(ctx, info)
		require.NoError(t, err)
		encoded, err := io.ReadAll(reader)
		require.NoError(t, err)
		var got map[string]any
		require.NoError(t, common.Unmarshal(encoded, &got))
		assert.Equal(t, "5504x3072", got["size"])
	})

	t.Run("auto size uses the tier square", func(t *testing.T) {
		info := geminiPixelSizeRelayInfo("nano-banana-2-1", "gemini-nano-banana-2.1")
		ctx := newJSONImageContext(t, "/v1/images/generations", `{"model":"nano-banana-2-1","prompt":"a cat","size":"auto"}`)
		ctx.Set("task_request", relaycommon.TaskSubmitReq{Resolution: "1K"})
		reader, err := (&TaskAdaptor{}).BuildRequestBody(ctx, info)
		require.NoError(t, err)
		encoded, err := io.ReadAll(reader)
		require.NoError(t, err)
		var got map[string]any
		require.NoError(t, common.Unmarshal(encoded, &got))
		assert.Equal(t, "1024x1024", got["size"])
	})
}

// TestGeminiPixelSizeNanoBanana3 covers the nano-banana-3 builder, which
// emits its own payload before the shared JSON branch runs.
func TestGeminiPixelSizeNanoBanana3(t *testing.T) {
	t.Run("default 1K auto becomes square pixels", func(t *testing.T) {
		info := geminiPixelSizeRelayInfo("nano-banana-3", "gemini-nano-banana-3")
		got := buildImageBody(t, info, `{"model":"nano-banana-3","prompt":"a cat"}`)
		assert.Equal(t, "gemini-nano-banana-3", got["model"])
		assert.Equal(t, "1024x1024", got["size"])
		_, hasResolution := got["resolution"]
		assert.False(t, hasResolution)
	})

	t.Run("ratio with 2K resolution becomes 2K pixels", func(t *testing.T) {
		info := geminiPixelSizeRelayInfo("nano-banana-3", "gemini-nano-banana-3")
		got := buildImageBody(t, info, `{"model":"nano-banana-3","prompt":"a cat","resolution":"2K","size":"16:9"}`)
		assert.Equal(t, "2752x1536", got["size"])
		_, hasResolution := got["resolution"]
		assert.False(t, hasResolution)
	})
}

func TestGeminiPixelSizeSizeWinsOverAspectRatio(t *testing.T) {
	info := geminiPixelSizeRelayInfo("nano-banana-2-1", "gemini-nano-banana-2.1")
	got := buildImageBody(t, info, `{"model":"nano-banana-2-1","prompt":"a cat","size":"1:1","aspect_ratio":"16:9"}`)
	assert.Equal(t, "2048x2048", got["size"])
	_, hasAspect := got["aspect_ratio"]
	assert.False(t, hasAspect)
}

func TestGeminiPixelSizeNanoBanana2Lite(t *testing.T) {
	info := geminiPixelSizeRelayInfo("nano-banana-2-lite", "gemini-3.1-flash-lite-image")
	got := buildImageBody(t, info, `{"model":"nano-banana-2-lite","prompt":"a cat","size":"9:16"}`)
	assert.Equal(t, "gemini-3.1-flash-lite-image", got["model"])
	assert.Equal(t, "768x1376", got["size"])
}

// TestGeminiPixelSizeKeepsNonGeminiWireFormat ensures the rewrite is scoped to
// Gemini-family SKUs: seedream keeps its tier string and gpt-image-2.6 keeps
// its own builder output.
func TestGeminiPixelSizeKeepsNonGeminiWireFormat(t *testing.T) {
	seedream := geminiPixelSizeRelayInfo("seedream-5-5", "doubao-seedream-5-5-261028")
	ctx := newJSONImageContext(t, "/v1/images/generations", `{"model":"seedream-5-5","prompt":"a cat","size":"1K"}`)
	ctx.Set("task_request", relaycommon.TaskSubmitReq{Size: "1K"})
	reader, err := (&TaskAdaptor{}).BuildRequestBody(ctx, seedream)
	require.NoError(t, err)
	encoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, common.Unmarshal(encoded, &got))
	assert.Equal(t, "1K", got["size"])

	gptImage := geminiPixelSizeRelayInfo("gpt-image-2.6", "gpt-image-2.6")
	got = buildImageBody(t, gptImage, `{"model":"gpt-image-2.6","prompt":"a cat","resolution":"1K","aspect_ratio":"1:1"}`)
	assert.Equal(t, "gpt-image-2.6", got["model"])
}

// TestGeminiPixelSizeValidatorRejectsUnknownRatio guards that an unsupported
// ratio is a local 400 (before pre-consumption), not a build-stage 500.
func TestGeminiPixelSizeValidatorRejectsUnknownRatio(t *testing.T) {
	info := geminiPixelSizeRelayInfo("nano-banana-2-lite", "gemini-3.1-flash-lite-image")
	ctx := newJSONImageContext(t, "/v1/images/generations", `{"model":"nano-banana-2-lite","prompt":"a cat","size":"7:3"}`)
	taskErr := validateGeminiPixelSizeImageRequest(ctx, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
	assert.Contains(t, taskErr.Message, "not supported by the upstream image contract")

	ctx = newJSONImageContext(t, "/v1/images/generations", `{"model":"nano-banana-2-lite","prompt":"a cat","aspect_ratio":"7:3"}`)
	taskErr = validateGeminiPixelSizeImageRequest(ctx, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
}

func TestGeminiPixelSizeValidatorRejectsMismatchedSizeAndAspect(t *testing.T) {
	info := geminiPixelSizeRelayInfo("nano-banana-2-1", "gemini-nano-banana-2.1")
	ctx := newJSONImageContext(t, "/v1/images/generations", `{"model":"nano-banana-2-1","prompt":"a cat","size":"1:1","aspect_ratio":"16:9"}`)
	taskErr := validateGeminiPixelSizeImageRequest(ctx, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
	assert.Contains(t, taskErr.Message, "must match")
}

func TestGeminiPixelSizeValidatorSkipsOtherUpstreams(t *testing.T) {
	info := geminiPixelSizeRelayInfo("seedream-5-5", "doubao-seedream-5-5-261028")
	ctx := newJSONImageContext(t, "/v1/images/generations", `{"model":"seedream-5-5","prompt":"a cat","size":"1K"}`)
	assert.Nil(t, validateGeminiPixelSizeImageRequest(ctx, info))
}

func TestGeminiPixelSizeKeepsExplicitPixels(t *testing.T) {
	info := geminiPixelSizeRelayInfo("nano-banana-2-lite", "gemini-3.1-flash-lite-image")
	got := buildImageBody(t, info, `{"model":"nano-banana-2-lite","prompt":"a cat","size":"1024x1536"}`)
	assert.Equal(t, "1024x1536", got["size"])
}

// TestGeminiPixelSizeKeepsQualityWord covers the public quality enum on
// nano-banana-2-lite: low/medium/high is not a resolution tier, so the word
// stays in the body while size still becomes pixels.
func TestGeminiPixelSizeKeepsQualityWord(t *testing.T) {
	info := geminiPixelSizeRelayInfo("nano-banana-2-lite", "gemini-3.1-flash-lite-image")
	got := buildImageBody(t, info, `{"model":"nano-banana-2-lite","prompt":"a cat","size":"1:1","quality":"high"}`)
	assert.Equal(t, "1024x1024", got["size"])
	assert.Equal(t, "high", got["quality"])
}

// TestGeminiPixelSizeRejectsNanoBanana3UpscaleAndLayers guards the unsupported
// nano-banana-3 modes on this host: they use their own upstream payload shape
// and are rejected locally with a readable 400 instead of reaching the upstream.
func TestGeminiPixelSizeRejectsNanoBanana3UpscaleAndLayers(t *testing.T) {
	for _, body := range []string{
		`{"model":"nano-banana-3","task":"upscale","image_urls":["https://cdn.example/a.png"],"resolution":"2K"}`,
		`{"model":"nano-banana-3","layer_decomposition":true,"image_urls":["https://cdn.example/a.png"]}`,
	} {
		info := geminiPixelSizeRelayInfo("nano-banana-3", "gemini-nano-banana-3")
		c := newJSONImageContext(t, "/v1/images/generations", body)
		taskErr := validateNanoBanana3ImageRequest(c, info, relaycommon.TaskSubmitReq{})
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
		assert.Contains(t, taskErr.Message, "is not supported by this image channel")
	}
}

// TestOtherChannelsKeepGeminiRatioContract ensures APIMart/EvoLink bodies are
// untouched by the GoEasy rewrite.
func TestOtherChannelsKeepGeminiRatioContract(t *testing.T) {
	info := newImageRelayInfo("nano-banana-2-1", constant.TaskActionGenerate)
	info.UpstreamModelName = "gemini-nano-banana-2.1"
	info.ChannelBaseUrl = "https://api.evolink.ai"
	got := buildImageBody(t, info, `{"model":"nano-banana-2-1","prompt":"a cat","size":"auto"}`)
	assert.Equal(t, "2K", got["quality"])
	assert.Equal(t, "auto", got["size"])
}
