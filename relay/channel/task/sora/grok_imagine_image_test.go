package sora

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsGrokImagineImage(t *testing.T) {
	assert.True(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "grok-imagine-image"}))
	assert.True(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "grok-imagine-image-2-0"}))
	assert.True(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "grok-imagine-image-lite"}))
	assert.True(t, IsAsyncImageModel("grok-imagine-image"))
	assert.True(t, IsAsyncImageModel("grok-imagine-image-2-0"))
	assert.True(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "gemini-3.1-flash-image"}))
	assert.True(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "nano-banana-2-lite"}))
	assert.True(t, IsAsyncImageModel("gemini-3.1-flash-image"))
	assert.True(t, IsAsyncImageModel("nano-banana-2-lite"))
	assert.False(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "dall-e-3"}))
	assert.False(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "gpt-image-1"}))
	assert.False(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "sora-2"}))
	assert.False(t, IsGrokImagineImage(nil))
	assert.False(t, IsAsyncImageModel("dall-e-3"))
}

func TestGrokImagineImageUpstreamModel(t *testing.T) {
	assert.Equal(t, "grok-imagine-image-2.0", grokImagineImageUpstreamModel("grok-imagine-image-2-0"))
	assert.Equal(t, "grok-imagine-image-lite", grokImagineImageUpstreamModel("grok-imagine-image-lite"))
}

func TestLooksLikeSyncImageResponse(t *testing.T) {
	// 1. grok2api direct sync response with URL
	syncBody := []byte(`{
		"created": 1783860000,
		"data": [
			{"url": "http://127.0.0.1:8000/v1/media/images/img_123.jpg"}
		]
	}`)
	url, isSync := looksLikeSyncImageResponse(syncBody)
	assert.True(t, isSync)
	assert.Equal(t, "http://127.0.0.1:8000/v1/media/images/img_123.jpg", url)

	// 2. sync response with b64_json
	b64Body := []byte(`{
		"created": 1783860000,
		"data": [
			{"b64_json": "iVBORw0KGgoAAAANS..."}
		]
	}`)
	_, isSyncB64 := looksLikeSyncImageResponse(b64Body)
	assert.True(t, isSyncB64)

	// 3. async response is not sync
	asyncBody := []byte(`{
		"code": 200,
		"data": [
			{"status": "submitted", "task_id": "task_abc123"}
		]
	}`)
	_, isSyncAsync := looksLikeSyncImageResponse(asyncBody)
	assert.False(t, isSyncAsync)
}

func TestRewriteSyncImageResponse(t *testing.T) {
	prevServer := system_setting.ServerAddress
	system_setting.ServerAddress = "https://omnimux.ai"
	t.Cleanup(func() { system_setting.ServerAddress = prevServer })

	syncBody := []byte(`{
		"created": 1783860000,
		"data": [
			{"url": "http://127.0.0.1:8000/v1/media/images/img_123.jpg", "revised_prompt": "a sunny beach"}
		]
	}`)
	rewritten, origURL, err := rewriteSyncImageResponse(syncBody, "task_pub_999")
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:8000/v1/media/images/img_123.jpg", origURL)

	var parsed struct {
		Created int64 `json:"created"`
		Data    []struct {
			URL           string `json:"url"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"data"`
	}
	err = common.Unmarshal(rewritten, &parsed)
	require.NoError(t, err)
	assert.Equal(t, int64(1783860000), parsed.Created)
	require.Len(t, parsed.Data, 1)
	assert.Equal(t, "https://omnimux.ai/v1/images/task_pub_999/content", parsed.Data[0].URL)
	assert.Equal(t, "a sunny beach", parsed.Data[0].RevisedPrompt)
}

func TestLooksLikeAsyncImageSubmit(t *testing.T) {
	// 1. Apimart / Evolink format
	body1 := []byte(`{
		"code": 200,
		"data": [
			{"status": "submitted", "task_id": "task_evolink_123"}
		]
	}`)
	taskID, ok := looksLikeAsyncImageSubmit(body1)
	assert.True(t, ok)
	assert.Equal(t, "task_evolink_123", taskID)

	// 2. Flat format
	body2 := []byte(`{
		"id": "task_flat_456",
		"status": "queued"
	}`)
	taskID2, ok2 := looksLikeAsyncImageSubmit(body2)
	assert.True(t, ok2)
	assert.Equal(t, "task_flat_456", taskID2)

	// 3. Sync response should not match async submit
	body3 := []byte(`{
		"created": 1783860000,
		"data": [
			{"url": "http://127.0.0.1:8000/v1/media/images/img_123.jpg"}
		]
	}`)
	_, ok3 := looksLikeAsyncImageSubmit(body3)
	assert.False(t, ok3)
}

func TestParseImageTaskPollApimart(t *testing.T) {
	body := []byte(`{
		"code": 200,
		"data": {
			"task_id": "task_img_789",
			"status": "completed",
			"progress": 100,
			"result": {
				"images": ["https://cdn.apimart.ai/img_final.png"]
			}
		}
	}`)
	info, err := parseImageTaskPoll(body)
	require.NoError(t, err)
	assert.Equal(t, "task_img_789", info.TaskID)
	assert.Equal(t, string(model.TaskStatusSuccess), info.Status)
	assert.Equal(t, "https://cdn.apimart.ai/img_final.png", info.Url)
	assert.Equal(t, "100%", info.Progress)
}

// TestParseImageTaskPollApimartArrayURL covers the real APIMart shape where
// result.images contains objects whose "url" field is itself an array:
//
//	{"result":{"images":[{"url":["https://..."]}]}}
func TestParseImageTaskPollApimartArrayURL(t *testing.T) {
	body := []byte(`{
		"code": 200,
		"data": {
			"id": "task_01M1JZA2EZR79QDV9ATPZV5JKS",
			"status": "completed",
			"progress": 100,
			"result": {
				"images": [{"url": ["https://getapib.org/image/9998211582970689-x.jpg"], "expires_at": 1788503429}]
			}
		}
	}`)
	info, err := parseImageTaskPoll(body)
	require.NoError(t, err)
	assert.Equal(t, string(model.TaskStatusSuccess), info.Status)
	assert.Equal(t, "https://getapib.org/image/9998211582970689-x.jpg", info.Url)
	assert.Equal(t, "100%", info.Progress)
}

func TestParseImageTaskPollEvolinkProgress(t *testing.T) {
	body := []byte(`{
		"task_id": "task_evo_456",
		"status": "in_progress",
		"progress": 40
	}`)
	info, err := parseImageTaskPoll(body)
	require.NoError(t, err)
	assert.Equal(t, "task_evo_456", info.TaskID)
	assert.Equal(t, string(model.TaskStatusInProgress), info.Status)
	assert.Equal(t, "40%", info.Progress)
}

func TestParseImageTaskPollFailure(t *testing.T) {
	body := []byte(`{
		"code": 200,
		"data": {
			"task_id": "task_fail_1",
			"status": "failed",
			"error": {
				"message": "content filtered"
			}
		}
	}`)
	info, err := parseImageTaskPoll(body)
	require.NoError(t, err)
	assert.Equal(t, "task_fail_1", info.TaskID)
	assert.Equal(t, string(model.TaskStatusFailure), info.Status)
	assert.Equal(t, "content filtered", info.Reason)
}

func TestTaskAdaptorImageMethods(t *testing.T) {
	a := &TaskAdaptor{baseURL: "http://grok2api:8000"}
	info := &relaycommon.RelayInfo{
		OriginModelName: "grok-imagine-image",
		TaskRelayInfo: &relaycommon.TaskRelayInfo{
			PublicTaskID: "task_pub_image_1",
		},
	}

	// 1. BuildRequestURL
	reqURL, err := a.BuildRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, "http://grok2api:8000/v1/images/generations", reqURL)

	// 2. EstimateBilling
	billing := a.EstimateBilling(nil, info)
	assert.Equal(t, map[string]float64{"units": 1}, billing)

	// 3. DoResponse with sync response (grok2api direct)
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	syncRespBody := `{"created":123,"data":[{"url":"http://127.0.0.1:8000/v1/media/images/test.jpg"}]}`
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewBufferString(syncRespBody)),
		Header:     make(http.Header),
	}
	upstreamID, taskData, taskErr := a.DoResponse(c, resp, info)
	require.Nil(t, taskErr)
	assert.Equal(t, "task_pub_image_1", upstreamID)
	assert.Contains(t, string(taskData), "content")
	assert.Equal(t, 0, w.Body.Len(), "DoResponse must not write directly to client writer")

	// Verify ParseResponse wraps ClientResponse and sets Immediate success
	respParse := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewBufferString(syncRespBody)),
		Header:     make(http.Header),
	}
	parsed, parseErr := a.ParseResponse(c, respParse, info)
	require.Nil(t, parseErr)
	require.NotNil(t, parsed)
	assert.NotNil(t, parsed.ClientResponse)
	assert.Contains(t, string(parsed.ClientResponse.([]byte)), "content")
	require.NotNil(t, parsed.Immediate)
	assert.Equal(t, string(model.TaskStatusSuccess), parsed.Immediate.Status)

	// 4. DoResponse with async submit (Evolink / Apimart)
	wAsync := httptest.NewRecorder()
	cAsync, _ := gin.CreateTestContext(wAsync)

	asyncRespBody := `{"code":200,"data":[{"status":"submitted","task_id":"task_evo_submit_1"}]}`
	respAsync := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewBufferString(asyncRespBody)),
		Header:     make(http.Header),
	}
	upstreamIDAsync, _, taskErrAsync := a.DoResponse(cAsync, respAsync, info)
	require.Nil(t, taskErrAsync)
	assert.Equal(t, "task_evo_submit_1", upstreamIDAsync)
	assert.Equal(t, 0, wAsync.Body.Len(), "DoResponse async submit must not write directly to client writer")
}

// TestParseImageTaskPollEvolinkResults covers the real Evolink shape:
//
//	{"id":"task-...","type":"image","status":"completed","results":["https://..."],"result_data":[{"url":"..."}]}
func TestParseImageTaskPollEvolinkResults(t *testing.T) {
	body := []byte(`{
		"id": "task-abc123",
		"type": "image",
		"model": "grok-imagine-image-2.0",
		"object": "image.generation.task",
		"status": "completed",
		"created": 1788418736,
		"results": ["https://files.evolink.ai/004WHG72X3R4OM77IN/images/2026/09/03/6e5a1b40.jpg"],
		"duration": 90,
		"progress": 100,
		"task_info": {"can_cancel": false},
		"result_data": [{"url": "https://files.evolink.ai/004WHG72X3R4OM77IN/images/2026/09/03/6e5a1b40.jpg", "mime_type": "image/jpeg"}]
	}`)
	info, err := parseImageTaskPoll(body)
	require.NoError(t, err)
	assert.Equal(t, string(model.TaskStatusSuccess), info.Status)
	assert.Equal(t, "https://files.evolink.ai/004WHG72X3R4OM77IN/images/2026/09/03/6e5a1b40.jpg", info.Url)
	assert.Equal(t, "100%", info.Progress)
}

func TestSyncImageResponseIncludesTaskIDAndID(t *testing.T) {
	syncRespBody := []byte(`{"created":1790658579,"data":[{"url":"https://example.com/test.png","b64_json":"abcd"}]}`)
	rewritten, origURL, err := rewriteSyncImageResponse(syncRespBody, "task_sync_test_999")
	require.NoError(t, err)
	assert.Equal(t, "https://example.com/test.png", origURL)

	var envelope map[string]any
	require.NoError(t, common.Unmarshal(rewritten, &envelope))
	assert.Equal(t, "task_sync_test_999", envelope["task_id"])
	assert.Equal(t, "task_sync_test_999", envelope["id"])
}

func TestSeedreamImageModelRecognition(t *testing.T) {
	assert.True(t, IsAsyncImageModel("seedream-5-5"))
	assert.True(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "seedream-5-5"}))
	assert.True(t, IsSeedreamImageModel(&relaycommon.RelayInfo{OriginModelName: "seedream-5-5"}))
	assert.True(t, IsSeedreamImageModel(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "seedream-5-5"}}))
	assert.False(t, IsSeedreamImageModel(&relaycommon.RelayInfo{OriginModelName: "seedream-5-0-pro"}))
	assert.False(t, IsSeedreamImageModel(nil))
}

func TestSeedreamSizeRatio(t *testing.T) {
	cases := map[string]float64{
		"1K":   1,
		"1.5K": 1,
		"2K":   1.75,
		"2k":   1.75,
		"":     1.75, // omitted size bills the documented 2K default
	}
	for input, want := range cases {
		assert.Equal(t, want, seedreamSizeRatio(input), input)
	}
}

func TestSeedreamEstimateBilling(t *testing.T) {
	cases := []struct {
		size string
		want float64
	}{
		{"1K", 1},
		{"1.5K", 1},
		{"2K", 1.75},
		{"", 1.75},
	}
	for _, tc := range cases {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", relaycommon.TaskSubmitReq{Size: tc.size})
		info := &relaycommon.RelayInfo{OriginModelName: "seedream-5-5"}
		ratios := (&TaskAdaptor{}).EstimateBilling(c, info)
		assert.Equal(t, tc.want, ratios["size"], tc.size)
	}
}

func TestValidateSeedreamImageRequest(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		wantReject bool
	}{
		{"text-to-image 2K ok", `{"model":"seedream-5-5","prompt":"a cat","size":"2K","n":1}`, false},
		{"omitted size ok", `{"prompt":"a cat"}`, false},
		{"reference image_urls rejected", `{"prompt":"a cat","size":"2K","image_urls":["https://x/y.png"]}`, true},
		{"reference image string rejected", `{"prompt":"a cat","size":"2K","image":"https://x/y.png"}`, true},
		{"layer decomposition rejected", `{"prompt":"a cat","size":"2K","layer_decomposition":true}`, true},
		{"nested metadata image_urls rejected", `{"prompt":"a cat","metadata":{"image_urls":["https://x/y.png"]}}`, true},
		{"nested parameters n rejected", `{"prompt":"a cat","parameters":{"n":2}}`, true},
		{"n not 1 rejected", `{"prompt":"a cat","size":"2K","n":2}`, true},
		{"illegal size rejected", `{"prompt":"a cat","size":"4K"}`, true},
		{"pixel size rejected", `{"prompt":"a cat","size":"2048x2048"}`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{OriginModelName: "seedream-5-5"}
			taskErr := validateSeedreamImageRequest(c, info, relaycommon.TaskSubmitReq{})
			if tc.wantReject {
				require.NotNil(t, taskErr)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			} else {
				require.Nil(t, taskErr)
			}
		})
	}
}

// TestSeedreamPriceTierAnchors pins the official USD anchors the ModelPrice and
// size multiplier must reproduce: base 1K/1.5K = $0.02, 2K = $0.035.
func TestSeedreamPriceTierAnchors(t *testing.T) {
	const lowTierUSD = 0.02
	assert.InDelta(t, 0.02, lowTierUSD*seedreamSizeRatio("1K"), 1e-9)
	assert.InDelta(t, 0.02, lowTierUSD*seedreamSizeRatio("1.5K"), 1e-9)
	assert.InDelta(t, 0.035, lowTierUSD*seedreamSizeRatio("2K"), 1e-9)
}

func TestSeedreamCanonicalSize(t *testing.T) {
	cases := map[string]string{
		"1K": "1K", "1k": "1K",
		"1.5K": "1.5K", "1.5k": "1.5K",
		"2K": "2K", "2k": "2K",
		"": "2K",
	}
	for input, want := range cases {
		assert.Equal(t, want, seedreamCanonicalSize(input), input)
	}
}

// TestReferenceURLsFromBodyObjects guards the Finding 1 hardening: object-shaped
// references must be recognised so the MVP gate can reject them instead of
// forwarding them upstream under text-to-image pricing.
func TestReferenceURLsFromBodyObjects(t *testing.T) {
	cases := []map[string]any{
		{"image_urls": []any{map[string]any{"url": "https://x/a.png"}}},
		{"images": []any{map[string]any{"image_url": "https://x/b.png"}}},
		{"input_reference": map[string]any{"url": "https://x/c.png"}},
		{"image": map[string]any{"image_url": "https://x/d.png"}},
	}
	for _, body := range cases {
		assert.NotEmpty(t, referenceURLsFromBody(body), "%v", body)
	}
}

func TestValidateSeedreamImageRequestObjectReferences(t *testing.T) {
	bodies := []string{
		`{"prompt":"a cat","size":"2K","image_urls":[{"url":"https://x/a.png"}]}`,
		`{"prompt":"a cat","size":"2K","images":[{"image_url":"https://x/b.png"}]}`,
		`{"prompt":"a cat","size":"2K","input_reference":{"url":"https://x/c.png"}}`,
		`{"prompt":"a cat","size":"2K","images":["https://x/d.png"]}`,
		`{"prompt":"a cat","size":"2K","input_reference":"https://x/e.png"}`,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(body))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{OriginModelName: "seedream-5-5"}
			taskErr := validateSeedreamImageRequest(c, info, relaycommon.TaskSubmitReq{})
			require.NotNil(t, taskErr)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
		})
	}
}

func TestValidateSeedreamImageRequestSetsGenerateAction(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{"prompt":"a cat","size":"2K"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	info := &relaycommon.RelayInfo{OriginModelName: "seedream-5-5", TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	require.Nil(t, validateSeedreamImageRequest(c, info, relaycommon.TaskSubmitReq{Prompt: "a cat", Size: "2K"}))
	assert.Equal(t, constant.TaskActionGenerate, info.Action)
}

// TestSeedreamForwardedSizeMatchesBillingTier guards the F3 residual: the size
// forwarded upstream must be the same tier billing charges, including when the
// caller supplies only a resolution.
func TestSeedreamForwardedSizeMatchesBillingTier(t *testing.T) {
	cases := []struct {
		name string
		req  relaycommon.TaskSubmitReq
		want string
	}{
		{"size 2K", relaycommon.TaskSubmitReq{Size: "2K"}, "2K"},
		{"size 1k", relaycommon.TaskSubmitReq{Size: "1k"}, "1K"},
		{"resolution only 1K", relaycommon.TaskSubmitReq{Resolution: "1K"}, "1K"},
		{"resolution only 1.5k", relaycommon.TaskSubmitReq{Resolution: "1.5k"}, "1.5K"},
		{"resolution only 2K", relaycommon.TaskSubmitReq{Resolution: "2K"}, "2K"},
		{"empty", relaycommon.TaskSubmitReq{}, "2K"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Set("task_request", tc.req)
			assert.Equal(t, tc.want, seedreamCanonicalSize(seedreamRequestedSize(c)))
		})
	}
}

func TestNanoBanana21ImageModelRecognition(t *testing.T) {
	assert.True(t, IsAsyncImageModel("nano-banana-2-1"))
	assert.True(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "nano-banana-2-1"}))
	assert.True(t, IsNanoBanana21ImageModel(&relaycommon.RelayInfo{OriginModelName: "nano-banana-2-1"}))
	assert.False(t, IsNanoBanana21ImageModel(&relaycommon.RelayInfo{OriginModelName: "nano-banana-2"}))
	assert.False(t, IsNanoBanana21ImageModel(nil))
}

func TestNanoBanana21ResolutionRatio(t *testing.T) {
	cases := map[string]float64{
		"1K": 1,
		"2K": 0.051 / 0.034,
		"4K": 0.114 / 0.034,
		"2k": 0.051 / 0.034,
		"":   0.051 / 0.034, // omitted resolution bills the explicit 2K default
	}
	for input, want := range cases {
		assert.InDelta(t, want, nanoBanana21ResolutionRatio(input), 1e-12, input)
	}
}

func TestNanoBanana21EstimateBilling(t *testing.T) {
	cases := []struct {
		resolution string
		want       float64
	}{
		{"1K", 1},
		{"2K", 0.051 / 0.034},
		{"4K", 0.114 / 0.034},
		{"", 0.051 / 0.034},
	}
	for _, tc := range cases {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", relaycommon.TaskSubmitReq{Resolution: tc.resolution})
		info := &relaycommon.RelayInfo{OriginModelName: "nano-banana-2-1"}
		ratios := (&TaskAdaptor{}).EstimateBilling(c, info)
		assert.InDelta(t, tc.want, ratios["size"], 1e-12, tc.resolution)
	}
}

// TestNanoBanana21PriceTierAnchors pins the official Vertex USD anchors the
// 1K base ModelPrice and resolution multiplier must reproduce.
func TestNanoBanana21PriceTierAnchors(t *testing.T) {
	const base1KUSD = 0.034
	assert.InDelta(t, 0.034, base1KUSD*nanoBanana21ResolutionRatio("1K"), 1e-9)
	assert.InDelta(t, 0.051, base1KUSD*nanoBanana21ResolutionRatio("2K"), 1e-9)
	assert.InDelta(t, 0.114, base1KUSD*nanoBanana21ResolutionRatio("4K"), 1e-9)
}

func TestNanoBanana21CanonicalResolution(t *testing.T) {
	cases := map[string]string{
		"1K": "1K", "1k": "1K",
		"2K": "2K", "2k": "2K",
		"4K": "4K", "4k": "4K",
		"": "2K",
	}
	for input, want := range cases {
		assert.Equal(t, want, nanoBanana21CanonicalResolution(input), input)
	}
}

func TestValidateNanoBanana21ImageRequest(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		wantReject bool
	}{
		{"text-to-image 2K ok", `{"model":"nano-banana-2-1","prompt":"a cat","resolution":"2K","n":1}`, false},
		{"omitted resolution ok", `{"prompt":"a cat"}`, false},
		{"auto size ok", `{"prompt":"a cat","size":"auto","resolution":"1K"}`, false},
		{"aspect ratio ok", `{"prompt":"a cat","size":"16:9","resolution":"4K"}`, false},
		{"0.5K rejected", `{"prompt":"a cat","resolution":"0.5K"}`, true},
		{"3K rejected", `{"prompt":"a cat","resolution":"3K"}`, true},
		{"illegal size rejected", `{"prompt":"a cat","size":"7:3"}`, true},
		{"pixel size rejected", `{"prompt":"a cat","size":"1024x1024"}`, true},
		{"n not 1 rejected", `{"prompt":"a cat","resolution":"2K","n":2}`, true},
		{"image_urls rejected", `{"prompt":"a cat","resolution":"2K","image_urls":["https://x/y.png"]}`, true},
		{"image string rejected", `{"prompt":"a cat","resolution":"2K","image":"https://x/y.png"}`, true},
		{"layer decomposition rejected", `{"prompt":"a cat","resolution":"2K","layer_decomposition":true}`, true},
		{"nested metadata image_urls rejected", `{"prompt":"a cat","metadata":{"image_urls":["https://x/y.png"]}}`, true},
		{"nested parameters n rejected", `{"prompt":"a cat","parameters":{"n":2}}`, true},
		{"nested metadata layer decomposition rejected", `{"prompt":"a cat","metadata":{"layer_decomposition":true}}`, true},
		{"deep nested image_urls rejected", `{"prompt":"a cat","metadata":{"parameters":{"image_urls":["https://x/y.png"]}}}`, true},
		{"model_params rejected", `{"prompt":"a cat","model_params":{"web_search":true}}`, true},
		{"nested parameters n=1 ok", `{"prompt":"a cat","parameters":{"n":1}}`, false},
		{"official_fallback true rejected", `{"prompt":"a cat","resolution":"2K","official_fallback":true}`, true},
		{"official_fallback false ok", `{"prompt":"a cat","resolution":"2K","official_fallback":false}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{OriginModelName: "nano-banana-2-1"}
			taskErr := validateNanoBanana21ImageRequest(c, info, relaycommon.TaskSubmitReq{})
			if tc.wantReject {
				require.NotNil(t, taskErr)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			} else {
				require.Nil(t, taskErr)
			}
		})
	}
}

func TestValidateNanoBanana21ImageRequestSetsGenerateAction(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewBufferString(`{"prompt":"a cat","resolution":"2K"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	info := &relaycommon.RelayInfo{OriginModelName: "nano-banana-2-1", TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	require.Nil(t, validateNanoBanana21ImageRequest(c, info, relaycommon.TaskSubmitReq{Prompt: "a cat", Resolution: "2K"}))
	assert.Equal(t, constant.TaskActionGenerate, info.Action)
}

// TestNanoBanana21BuildRequestBodyMapsResolutionAndDisablesFallback guards R5 and
// R3: APIMart Ext must receive `resolution` plus official_fallback=false (never a
// token-priced fallback), while EvoLink receives the same tier as `quality`.
func TestNanoBanana21BuildRequestBodyMapsResolutionAndDisablesFallback(t *testing.T) {
	t.Run("apimart ext uses resolution and disables fallback", func(t *testing.T) {
		info := newImageRelayInfo("nano-banana-2-1", "")
		info.UpstreamModelName = "gemini-nano-banana-2.1-ext"
		ctx := newJSONImageContext(t, "/v1/images/generations", `{"model":"nano-banana-2-1","prompt":"a cat","size":"auto"}`)
		reader, err := (&TaskAdaptor{}).BuildRequestBody(ctx, info)
		require.NoError(t, err)
		encoded, err := io.ReadAll(reader)
		require.NoError(t, err)
		var got map[string]any
		require.NoError(t, common.Unmarshal(encoded, &got))
		assert.Equal(t, "gemini-nano-banana-2.1-ext", got["model"])
		assert.Equal(t, "2K", got["resolution"])
		assert.Equal(t, false, got["official_fallback"])
		_, hasQuality := got["quality"]
		assert.False(t, hasQuality)
	})

	t.Run("evolink uses quality for the same tier", func(t *testing.T) {
		info := newImageRelayInfo("nano-banana-2-1", "")
		info.UpstreamModelName = "gemini-nano-banana-2.1"
		ctx := newJSONImageContext(t, "/v1/images/generations", `{"model":"nano-banana-2-1","prompt":"a cat","size":"auto","official_fallback":false}`)
		ctx.Set("task_request", relaycommon.TaskSubmitReq{Resolution: "4K"})
		reader, err := (&TaskAdaptor{}).BuildRequestBody(ctx, info)
		require.NoError(t, err)
		encoded, err := io.ReadAll(reader)
		require.NoError(t, err)
		var got map[string]any
		require.NoError(t, common.Unmarshal(encoded, &got))
		assert.Equal(t, "gemini-nano-banana-2.1", got["model"])
		assert.Equal(t, "4K", got["quality"])
		_, hasResolution := got["resolution"]
		assert.False(t, hasResolution)
		_, hasFallback := got["official_fallback"]
		assert.False(t, hasFallback)
	})
}

// TestValidateImageMVPRejectsMultipart guards F1: a multipart request hides its
// file parts from the JSON validator, so a reference image uploaded as image /
// input_reference / file must be rejected as a whole for both MVP image models.
func TestValidateImageMVPRejectsMultipart(t *testing.T) {
	for _, model := range []string{"nano-banana-2-1", "seedream-5-5", "gpt-image-2.6"} {
		for _, field := range []string{"image", "input_reference", "file"} {
			t.Run(model+"/"+field, func(t *testing.T) {
				var buf bytes.Buffer
				mw := multipart.NewWriter(&buf)
				require.NoError(t, mw.WriteField("model", model))
				require.NoError(t, mw.WriteField("prompt", "a cat"))
				fw, err := mw.CreateFormFile(field, "ref.png")
				require.NoError(t, err)
				_, err = fw.Write([]byte("png"))
				require.NoError(t, err)
				require.NoError(t, mw.Close())

				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", &buf)
				c.Request.Header.Set("Content-Type", mw.FormDataContentType())
				info := &relaycommon.RelayInfo{OriginModelName: model}
				info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: model}
				taskErr := (&TaskAdaptor{}).ValidateRequestAndSetAction(c, info)
				require.NotNil(t, taskErr)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			})
		}
	}
}

func TestRestrictedImageModelsMatchPublishedContracts(t *testing.T) {
	gin.SetMode(gin.TestMode)

	jsonOnlyModels := []string{seedreamImageModelName, nanoBanana21ImageModelName, gptImage26ImageModelName, nanoBanana3ImageModelName, mjV82ImageModelName}
	for _, modelID := range jsonOnlyModels {
		t.Run("json-only/"+modelID, func(t *testing.T) {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			require.NoError(t, mw.WriteField("model", modelID))
			require.NoError(t, mw.WriteField("prompt", "a cat"))
			require.NoError(t, mw.Close())

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", &buf)
			c.Request.Header.Set("Content-Type", mw.FormDataContentType())
			info := &relaycommon.RelayInfo{OriginModelName: modelID}
			info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: modelID}

			taskErr := rejectNonJSONImageRequest(c, info)
			require.NotNil(t, taskErr, "runtime guard must reject multipart requests for %s", modelID)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)

			contract, ok := modelcontracts.For(modelID)
			require.True(t, ok, "missing published contract for %s", modelID)
			assert.Equal(t, "line_restricted", contract.Basis)
			assert.NotEmpty(t, strings.TrimSpace(contract.ServiceNotes))
			assert.Contains(t, strings.ToLower(contract.ServiceNotes), "json")
		})
	}

	textToImageMVPModels := []string{seedreamImageModelName, nanoBanana21ImageModelName, mjV82ImageModelName}
	for _, modelID := range textToImageMVPModels {
		t.Run("text-to-image-mvp/"+modelID, func(t *testing.T) {
			taskErr := validateTextToImageMVPSurface(
				map[string]any{"image_urls": []any{"https://example.com/ref.png"}},
				relaycommon.TaskSubmitReq{},
				modelID,
			)
			require.NotNil(t, taskErr, "runtime guard must reject reference images for %s", modelID)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)

			contract, ok := modelcontracts.For(modelID)
			require.True(t, ok, "missing published contract for %s", modelID)
			assert.Equal(t, "partial", contract.Status)
			assert.Equal(t, "line_restricted", contract.Basis)
			assert.Equal(t, []string{"text_to_image"}, contract.OperationIDs)
			require.NotNil(t, contract.ReferenceImages)
			require.NotNil(t, contract.ReferenceImages.Max)
			assert.Equal(t, 0, *contract.ReferenceImages.Max)
			assert.Contains(t, contract.ServiceNotes, "参考图")
		})
	}
}

func TestExtractUsageFactsValidated_ImageAndVideoModels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	a := &TaskAdaptor{}

	for _, tc := range []struct {
		name          string
		modelName     string
		body          string
		paramOverride map[string]any
		skipValidate  bool
		wantFacts     map[string]any
		wantErr       bool
	}{
		{
			name:      "nano-banana-2-1 omitted defaults to 2K",
			modelName: "nano-banana-2-1",
			body:      `{"model":"nano-banana-2-1","prompt":"a cat"}`,
			wantFacts: map[string]any{"image_count": float64(1), "resolution": "2K"},
		},
		{
			name:      "nano-banana-2-1 1k normalized",
			modelName: "nano-banana-2-1",
			body:      `{"model":"nano-banana-2-1","prompt":"a cat","resolution":"1k"}`,
			wantFacts: map[string]any{"image_count": float64(1), "resolution": "1K"},
		},
		{
			name:      "nano-banana-2-1 4K",
			modelName: "nano-banana-2-1",
			body:      `{"model":"nano-banana-2-1","prompt":"a cat","resolution":"4K"}`,
			wantFacts: map[string]any{"image_count": float64(1), "resolution": "4K"},
		},
		{
			name:      "seedream-5-5 omitted defaults to 2K",
			modelName: "seedream-5-5",
			body:      `{"model":"seedream-5-5","prompt":"a cat"}`,
			wantFacts: map[string]any{"image_count": float64(1), "size": "2K"},
		},
		{
			name:      "seedream-5-5 1.5k normalized",
			modelName: "seedream-5-5",
			body:      `{"model":"seedream-5-5","prompt":"a cat","size":"1.5k"}`,
			wantFacts: map[string]any{"image_count": float64(1), "size": "1.5K"},
		},
		{
			name:      "seedream-5-5 1K",
			modelName: "seedream-5-5",
			body:      `{"model":"seedream-5-5","prompt":"a cat","size":"1K"}`,
			wantFacts: map[string]any{"image_count": float64(1), "size": "1K"},
		},
		{
			name:      "nano-banana-2-lite omitted n defaults to 1",
			modelName: "nano-banana-2-lite",
			body:      `{"model":"nano-banana-2-lite","prompt":"a cat"}`,
			wantFacts: map[string]any{"image_count": float64(1)},
		},
		{
			name:      "nano-banana-2-lite explicit n=3",
			modelName: "nano-banana-2-lite",
			body:      `{"model":"nano-banana-2-lite","prompt":"a cat","n":3}`,
			wantFacts: map[string]any{"image_count": float64(3)},
		},
		{
			name:      "nano-banana-2-lite rejects oversized n",
			modelName: "nano-banana-2-lite",
			body:      `{"model":"nano-banana-2-lite","prompt":"a cat","n":999}`,
			wantErr:   true,
		},
		{
			name:      "grok-imagine-video-1-5 per unit",
			modelName: "grok-imagine-video-1-5",
			body:      `{"model":"grok-imagine-video-1-5","prompt":"a cat"}`,
			wantFacts: map[string]any{"units": float64(1)},
		},
		{
			name:      "gpt-image-2.6 omitted defaults to flare 1K",
			modelName: "gpt-image-2.6",
			body:      `{"model":"gpt-image-2.6","prompt":"a cat"}`,
			wantFacts: map[string]any{"image_count": float64(1), "version": "flare", "resolution": "1K"},
		},
		{
			name:      "gpt-image-2.6 sunburst 4k normalized",
			modelName: "gpt-image-2.6",
			body:      `{"model":"gpt-image-2.6","prompt":"a cat","version":"SUNBURST","resolution":"4k"}`,
			wantFacts: map[string]any{"image_count": float64(1), "version": "sunburst", "resolution": "4K"},
		},
		{
			name:          "gpt-image-2.6 param override sunburst 2k",
			modelName:     "gpt-image-2.6",
			body:          `{"model":"gpt-image-2.6","prompt":"a cat","version":"flare","resolution":"1K"}`,
			paramOverride: map[string]any{"version": "sunburst", "resolution": "2k"},
			wantFacts:     map[string]any{"image_count": float64(1), "version": "sunburst", "resolution": "2K"},
		},
		{
			name:         "gpt-image-2.6 direct fallback without pre-validation",
			modelName:    "gpt-image-2.6",
			body:         `{"model":"gpt-image-2.6","prompt":"a cat","version":"SUNBURST","resolution":"2k"}`,
			skipValidate: true,
			wantFacts:    map[string]any{"image_count": float64(1), "version": "sunburst", "resolution": "2K"},
		},
		{
			name:          "gpt-image-2.6 operations override sunburst 2k",
			modelName:     "gpt-image-2.6",
			body:          `{"model":"gpt-image-2.6","prompt":"a cat","version":"flare","resolution":"1K"}`,
			paramOverride: map[string]any{"operations": []any{map[string]any{"path": "version", "mode": "set", "value": "sunburst"}, map[string]any{"path": "resolution", "mode": "set", "value": "2K"}}},
			wantFacts:     map[string]any{"image_count": float64(1), "version": "sunburst", "resolution": "2K"},
		},
		{
			name:      "gpt-image-2.6 rejects invalid version",
			modelName: "gpt-image-2.6",
			body:      `{"model":"gpt-image-2.6","prompt":"a cat","version":"pro"}`,
			wantErr:   true,
		},
		{
			name:      "gpt-image-2.6 rejects invalid resolution",
			modelName: "gpt-image-2.6",
			body:      `{"model":"gpt-image-2.6","prompt":"a cat","resolution":"8k"}`,
			wantErr:   true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{
				OriginModelName: tc.modelName,
				TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			}
			info.ChannelMeta = &relaycommon.ChannelMeta{UpstreamModelName: tc.modelName}
			if tc.paramOverride != nil {
				info.ParamOverride = tc.paramOverride
			}

			if !tc.skipValidate && !tc.wantErr && (tc.modelName == "nano-banana-2-1" || tc.modelName == "seedream-5-5" || tc.modelName == "gpt-image-2.6") {
				require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			}

			facts, err := a.ExtractUsageFactsValidated(c, info)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantFacts, facts)
		})
	}

	// Multipart form-data image_count bounds for grok/gemini async images.
	for _, tc := range []struct {
		name      string
		rawN      string
		wantCount float64
		wantErr   bool
	}{
		{"multipart n=2", "2", 2, false},
		{"multipart n=0 normalizes to 1", "0", 1, false},
		{"multipart n=999 rejected", "999", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			require.NoError(t, mw.WriteField("model", "nano-banana-2-lite"))
			require.NoError(t, mw.WriteField("prompt", "a cat"))
			require.NoError(t, mw.WriteField("n", tc.rawN))
			require.NoError(t, mw.Close())

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", &buf)
			c.Request.Header.Set("Content-Type", mw.FormDataContentType())
			info := &relaycommon.RelayInfo{
				OriginModelName: "nano-banana-2-lite",
				TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			}
			facts, err := a.ExtractUsageFactsValidated(c, info)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"image_count": tc.wantCount}, facts)
		})
	}
}

func TestGPTImage26ModelRecognitionAndRouting(t *testing.T) {
	assert.True(t, IsAsyncImageModel("gpt-image-2.6"))
	assert.True(t, IsAsyncImageModel("gpt-image-2.6-ext"))
	assert.True(t, IsGrokImagineImage(&relaycommon.RelayInfo{OriginModelName: "gpt-image-2.6"}))
	assert.True(t, IsGPTImage26Model(&relaycommon.RelayInfo{OriginModelName: "gpt-image-2.6"}))
	assert.True(t, IsGPTImage26Model(&relaycommon.RelayInfo{
		OriginModelName: "custom-alias",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-image-2.6-ext"},
	}))
	assert.False(t, IsGPTImage26Model(&relaycommon.RelayInfo{OriginModelName: "gpt-image-2.5"}))
	assert.False(t, IsGPTImage26Model(nil))

	adaptor := &TaskAdaptor{baseURL: "https://upstream.example"}
	genURL, err := adaptor.BuildRequestURL(newImageRelayInfo("gpt-image-2.6", constant.TaskActionGenerate))
	require.NoError(t, err)
	assert.Equal(t, "https://upstream.example/v1/images/generations", genURL)

	editURL, err := adaptor.BuildRequestURL(newImageRelayInfo("gpt-image-2.6", constant.TaskActionImageEdit))
	require.NoError(t, err)
	assert.Equal(t, "https://upstream.example/v1/images/generations", editURL)
}

func TestGPTImage26ValidationAndBodyNormalization(t *testing.T) {
	var sixteen []string
	for i := range 16 {
		sixteen = append(sixteen, fmt.Sprintf(`"https://cdn.example/%d.png"`, i+1))
	}
	seventeen := append(append([]string(nil), sixteen...), `"https://cdn.example/17.png"`)

	cases := []struct {
		name       string
		path       string
		body       string
		wantReject bool
		wantAction string
	}{
		{"t2i minimal defaults", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat"}`, false, constant.TaskActionTextToImage},
		{"t2i full valid", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","version":"SUNBURST","resolution":"4K","aspect_ratio":"16:9","quality":"xhigh","complexity":"medium","output_format":"jpg","n":1,"size_mode":"ratio","background":"opaque"}`, false, constant.TaskActionTextToImage},
		{"i2i 1 ref via generations path", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"edit","images":["data:image/png;base64,AAAA"]}`, false, constant.TaskActionImageToImage},
		{"i2i 1 ref alias + data url", "/pg/images/edits", `{"model":"gpt-image-2.6","prompt":"edit","images":["data:image/png;base64,AAAA"]}`, false, constant.TaskActionImageEdit},
		{"i2i jpeg and webp data urls", "/pg/images/edits", `{"model":"gpt-image-2.6","prompt":"edit","image_urls":["data:image/jpeg;base64,AAAA","data:image/webp;base64,AAAA"]}`, false, constant.TaskActionImageEdit},
		{"t2i top-level null image_urls ignored", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","image_urls":null}`, false, constant.TaskActionTextToImage},
		{"svg data url rejected", "/v1/images/edits", `{"model":"gpt-image-2.6","prompt":"edit","images":["data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="]}`, true, ""},
		{"gif data url rejected", "/v1/images/edits", `{"model":"gpt-image-2.6","prompt":"edit","images":["data:image/gif;base64,R0lGODlhAQABAAAAACw="]}`, true, ""},
		{"malformed base64 data url rejected", "/v1/images/edits", `{"model":"gpt-image-2.6","prompt":"edit","images":["data:image/png;base64,!!!"]}`, true, ""},
		{"non-base64 data url rejected", "/v1/images/edits", `{"model":"gpt-image-2.6","prompt":"edit","images":["data:image/png,raw"]}`, true, ""},
		{"oversized 20 MiB data url rejected", "/v1/images/edits", `{"model":"gpt-image-2.6","prompt":"edit","images":["data:image/png;base64,` + strings.Repeat("A", base64.StdEncoding.EncodedLen(gptImage26MaxReferenceBytes+1)) + `"]}`, true, ""},
		{"nil inside image_urls array rejected", "/v1/images/edits", `{"model":"gpt-image-2.6","prompt":"edit","image_urls":[null]}`, true, ""},
		{"i2i 16 refs across aliases", "/v1/images/edits", `{"model":"gpt-image-2.6","prompt":"edit","image_urls":[` + strings.Join(sixteen[:14], ",") + `],"image":{"url":` + sixteen[14] + `},"input_reference":` + sixteen[15] + `}`, false, constant.TaskActionImageEdit},
		{"17 refs rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"edit","image_urls":[` + strings.Join(seventeen, ",") + `]}`, true, ""},
		{"edit path 0 refs rejected", "/v1/images/edits", `{"model":"gpt-image-2.6","prompt":"edit"}`, true, ""},
		{"pixel size rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","size":"1024x1024"}`, true, ""},
		{"size aspect_ratio mismatch rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","size":"1:1","aspect_ratio":"16:9"}`, true, ""},
		{"invalid version rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","version":"pro"}`, true, ""},
		{"invalid resolution rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","resolution":"8k"}`, true, ""},
		{"invalid quality rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","quality":"ultra"}`, true, ""},
		{"invalid complexity rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","complexity":"extreme"}`, true, ""},
		{"gif output_format rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","output_format":"gif"}`, true, ""},
		{"svg output_format rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","output_format":"svg"}`, true, ""},
		{"svg object rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","svg":{"model":"gpt-5.4-mini"}}`, true, ""},
		{"gif frame_count rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","frame_count":9}`, true, ""},
		{"background transparent rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","background":"transparent"}`, true, ""},
		{"mask_url rejected", "/v1/images/edits", `{"model":"gpt-image-2.6","prompt":"a cat","image_urls":["https://cdn.example/1.png"],"mask_url":"https://cdn.example/m.png"}`, true, ""},
		{"markup_url rejected", "/v1/images/edits", `{"model":"gpt-image-2.6","prompt":"a cat","image_urls":["https://cdn.example/1.png"],"markup_url":"https://cdn.example/mk.png"}`, true, ""},
		{"width rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","width":1024}`, true, ""},
		{"n=2 rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","n":2}`, true, ""},
		{"nested metadata n=2 rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","metadata":{"n":2}}`, true, ""},
		{"nested parameters mask rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","parameters":{"mask":"https://cdn.example/m.png"}}`, true, ""},
		{"prompt > 32000 chars rejected", "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"` + strings.Repeat("a", 32001) + `"}`, true, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newJSONImageContext(t, tc.path, tc.body)
			info := newImageRelayInfo("gpt-image-2.6", "")
			info.UpstreamModelName = "gpt-image-2.6-ext"
			taskErr := (&TaskAdaptor{}).ValidateRequestAndSetAction(ctx, info)
			if tc.wantReject {
				require.NotNil(t, taskErr)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
				return
			}
			require.Nil(t, taskErr)
			assert.Equal(t, tc.wantAction, info.Action)
		})
	}

	t.Run("upstream body normalization and stripped fields", func(t *testing.T) {
		raw := `{"model":"gpt-image-2.6","prompt":"hello","version":"SUNBURST","resolution":"2K","aspect_ratio":"16:9","size_mode":"ratio","quality":"high","complexity":"low","output_format":"jpg","images":["https://cdn.example/a.png"],"image_url":{"url":"https://cdn.example/b.png"},"background":"opaque","seed":42,"nsfw_check":true,"group":"default","operation":"image_to_image","metadata":{"ignored":true}}`
		ctx := newJSONImageContext(t, "/pg/images/edits", raw)
		info := newImageRelayInfo("gpt-image-2.6", "")
		info.UpstreamModelName = "gpt-image-2.6-ext"

		adaptor := &TaskAdaptor{}
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctx, info))
		reader, err := adaptor.BuildRequestBody(ctx, info)
		require.NoError(t, err)
		encoded, err := io.ReadAll(reader)
		require.NoError(t, err)

		var got map[string]any
		require.NoError(t, common.Unmarshal(encoded, &got))
		assert.Equal(t, "gpt-image-2.6-ext", got["model"])
		assert.Equal(t, "sunburst", got["version"])
		assert.Equal(t, "2k", got["resolution"])
		assert.Equal(t, "16:9", got["size"])
		assert.Equal(t, "high", got["quality"])
		assert.Equal(t, "low", got["complexity"])
		assert.Equal(t, "jpeg", got["output_format"])
		assert.Equal(t, float64(1), got["n"])
		assert.Equal(t, []any{"https://cdn.example/a.png", "https://cdn.example/b.png"}, got["image_urls"])
		for _, stripped := range []string{"aspect_ratio", "size_mode", "group", "operation", "background", "seed", "nsfw_check", "images", "image_url", "metadata"} {
			assert.NotContains(t, got, stripped, stripped)
		}
	})

	t.Run("frozen billing input matches canonical version and resolution including override", func(t *testing.T) {
		expr := `param("version") == "sunburst" ? (param("resolution") == "4K" ? tier("sb_4k", fixed(0.18)) : tier("sb_1k", fixed(0.06))) : (param("resolution") == "4K" ? tier("fl_4k", fixed(0.12)) : tier("fl_1k", fixed(0.03)))`

		ctx := newJSONImageContext(t, "/v1/images/generations", `{"model":"gpt-image-2.6","prompt":"a cat","resolution":"4K"}`)
		info := newImageRelayInfo("gpt-image-2.6", "")
		info.UpstreamModelName = "gpt-image-2.6-ext"
		info.ParamOverride = map[string]any{"operations": []any{map[string]any{"path": "version", "mode": "set", "value": "sunburst"}}}

		adaptor := &TaskAdaptor{}
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctx, info))
		require.NotNil(t, info.BillingRequestInput)
		require.NotNil(t, info.BillingRequestInput.ImageCount)
		assert.Equal(t, 1, *info.BillingRequestInput.ImageCount)

		cost, trace, err := billingexpr.RunExprWithRequest(expr, billingexpr.TokenParams{}, *info.BillingRequestInput)
		require.NoError(t, err)
		assert.Equal(t, "sb_4k", trace.MatchedTier)
		assert.InDelta(t, 0.18*1_000_000, cost, 1e-6)

		reader, err := adaptor.BuildRequestBody(ctx, info)
		require.NoError(t, err)
		encoded, err := io.ReadAll(reader)
		require.NoError(t, err)
		var upstream map[string]any
		require.NoError(t, common.Unmarshal(encoded, &upstream))
		assert.Equal(t, "sunburst", upstream["version"])
		assert.Equal(t, "4k", upstream["resolution"])
	})

	t.Run("split-variant and single-variant upstream templates", func(t *testing.T) {
		for _, tc := range []struct {
			name           string
			upstreamModel  string
			path           string
			body           string
			wantErr        bool
			wantModel      string
			wantSize       string
			wantResolution string
			wantFormat     string
			wantImageURLs  []any
		}{
			{
				name:           "split template 1k flare 16:9 uses low-tier sku with ratio and resolution",
				upstreamModel:  "gpt-image-2.6-1k|gpt-image-2.6-{version}",
				path:           "/v1/images/generations",
				body:           `{"model":"gpt-image-2.6","prompt":"a cat","version":"flare","resolution":"1k","aspect_ratio":"16:9"}`,
				wantModel:      "gpt-image-2.6-1k",
				wantSize:       "16:9",
				wantResolution: "1k",
			},
			{
				name:           "split template 1k sunburst auto keeps image_urls",
				upstreamModel:  "gpt-image-2.6-1k|gpt-image-2.6-{version}",
				path:           "/v1/images/edits",
				body:           `{"model":"gpt-image-2.6","prompt":"edit","version":"sunburst","resolution":"1K","image_urls":["https://cdn.example/ref.png"]}`,
				wantModel:      "gpt-image-2.6-1k",
				wantSize:       "auto",
				wantResolution: "1k",
				wantImageURLs:  []any{"https://cdn.example/ref.png"},
			},
			{
				name:          "split template 2k flare 16:9 maps pixel size",
				upstreamModel: "gpt-image-2.6-1k|gpt-image-2.6-{version}",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"a cat","version":"flare","resolution":"2k","size":"16:9"}`,
				wantModel:     "gpt-image-2.6-flare",
				wantSize:      "2048x1152",
			},
			{
				name:          "split template 2k sunburst auto maps square pixel size",
				upstreamModel: "gpt-image-2.6-1k|gpt-image-2.6-{version}",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"a cat","version":"SUNBURST","resolution":"2K"}`,
				wantModel:     "gpt-image-2.6-sunburst",
				wantSize:      "2048x2048",
			},
			{
				name:          "split template 4k flare 1:1 maps 3840x3840",
				upstreamModel: "gpt-image-2.6-1k|gpt-image-2.6-{version}",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"a cat","version":"flare","resolution":"4k","size":"1:1"}`,
				wantModel:     "gpt-image-2.6-flare",
				wantSize:      "3840x3840",
			},
			{
				name:          "split template 4k sunburst 16:9 preserves image_urls and output_format",
				upstreamModel: "gpt-image-2.6-1k|gpt-image-2.6-{version}",
				path:          "/v1/images/edits",
				body:          `{"model":"gpt-image-2.6","prompt":"edit","version":"sunburst","resolution":"4K","size":"16:9","output_format":"webp","image_urls":["https://cdn.example/1.png"]}`,
				wantModel:     "gpt-image-2.6-sunburst",
				wantSize:      "3840x2160",
				wantFormat:    "webp",
				wantImageURLs: []any{"https://cdn.example/1.png"},
			},
			{
				name:          "single template 1k flare 1:1 maps pixel size",
				upstreamModel: "gpt-image-2.6-{version}",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"a cat","version":"flare","resolution":"1k","size":"1:1"}`,
				wantModel:     "gpt-image-2.6-flare",
				wantSize:      "1024x1024",
			},
			{
				name:          "single template 4k sunburst 21:9 maps pixel size",
				upstreamModel: "gpt-image-2.6-{version}",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"a cat","version":"sunburst","resolution":"4k","size":"21:9"}`,
				wantModel:     "gpt-image-2.6-sunburst",
				wantSize:      "3840x1648",
			},
			{
				name:          "malformed empty low tier rejected",
				upstreamModel: "|gpt-image-2.6-{version}",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"a cat"}`,
				wantErr:       true,
			},
			{
				name:          "malformed empty high tier rejected",
				upstreamModel: "gpt-image-2.6-1k|",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"a cat"}`,
				wantErr:       true,
			},
			{
				name:          "malformed extra pipe rejected",
				upstreamModel: "a|b|gpt-image-2.6-{version}",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"a cat"}`,
				wantErr:       true,
			},
			{
				name:          "malformed unknown directive rejected",
				upstreamModel: "gpt-image-2.6-{version}#edits=unknown",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"a cat"}`,
				wantErr:       true,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := newJSONImageContext(t, tc.path, tc.body)
				info := newImageRelayInfo("gpt-image-2.6", "")
				info.UpstreamModelName = tc.upstreamModel

				adaptor := &TaskAdaptor{}
				require.Nil(t, adaptor.ValidateRequestAndSetAction(ctx, info))
				reader, err := adaptor.BuildRequestBody(ctx, info)
				if tc.wantErr {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				encoded, err := io.ReadAll(reader)
				require.NoError(t, err)

				var got map[string]any
				require.NoError(t, common.Unmarshal(encoded, &got))
				assert.Equal(t, tc.wantModel, got["model"])
				assert.Equal(t, tc.wantSize, got["size"])
				assert.Equal(t, "url", got["response_format"])
				assert.Equal(t, float64(1), got["n"])
				assert.NotContains(t, got, "version")
				if tc.wantResolution != "" {
					assert.Equal(t, tc.wantResolution, got["resolution"])
				} else {
					assert.NotContains(t, got, "resolution")
				}
				if tc.wantFormat != "" {
					assert.Equal(t, tc.wantFormat, got["output_format"])
				} else {
					assert.NotContains(t, got, "output_format")
				}
				if tc.wantImageURLs != nil {
					assert.Equal(t, tc.wantImageURLs, got["image_urls"])
				} else {
					assert.NotContains(t, got, "image_urls")
				}
			})
		}
	})

	t.Run("openai_json edits directive routes reference requests to /v1/images/edits", func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			upstreamModel string
			path          string
			body          string
			wantURL       string
			wantModel     string
			wantImages    []any
			wantImageURLs []any
		}{
			{
				name:          "t2i stays on generations without images",
				upstreamModel: "gpt-image-2.6-{version}#edits=openai_json",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"a cat","version":"flare","resolution":"1k","size":"1:1"}`,
				wantURL:       "https://provider.example/v1/images/generations",
				wantModel:     "gpt-image-2.6-flare",
			},
			{
				name:          "edit path routes to /v1/images/edits with image_url objects",
				upstreamModel: "gpt-image-2.6-{version}#edits=openai_json",
				path:          "/v1/images/edits",
				body:          `{"model":"gpt-image-2.6","prompt":"recolor jacket","version":"sunburst","resolution":"2k","size":"16:9","image_urls":["https://cdn.example/a.png"]}`,
				wantURL:       "https://provider.example/v1/images/edits",
				wantModel:     "gpt-image-2.6-sunburst",
				wantImages:    []any{map[string]any{"image_url": "https://cdn.example/a.png"}},
			},
			{
				name:          "generations path with reference images also routes to /v1/images/edits",
				upstreamModel: "gpt-image-2.6-{version}#edits=openai_json",
				path:          "/v1/images/generations",
				body:          `{"model":"gpt-image-2.6","prompt":"recolor jacket","version":"flare","resolution":"4k","size":"16:9","images":["https://cdn.example/a.png","https://cdn.example/b.png"]}`,
				wantURL:       "https://provider.example/v1/images/edits",
				wantModel:     "gpt-image-2.6-flare",
				wantImages:    []any{map[string]any{"image_url": "https://cdn.example/a.png"}, map[string]any{"image_url": "https://cdn.example/b.png"}},
			},
			{
				name:          "existing split template without directive keeps generations and image_urls",
				upstreamModel: "gpt-image-2.6-1k|gpt-image-2.6-{version}",
				path:          "/v1/images/edits",
				body:          `{"model":"gpt-image-2.6","prompt":"edit","version":"sunburst","resolution":"4k","size":"16:9","image_urls":["https://cdn.example/a.png"]}`,
				wantURL:       "https://provider.example/v1/images/generations",
				wantModel:     "gpt-image-2.6-sunburst",
				wantImageURLs: []any{"https://cdn.example/a.png"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				ctx := newJSONImageContext(t, tc.path, tc.body)
				info := newImageRelayInfo("gpt-image-2.6", "https://provider.example")
				info.UpstreamModelName = tc.upstreamModel

				adaptor := &TaskAdaptor{baseURL: "https://provider.example"}
				require.Nil(t, adaptor.ValidateRequestAndSetAction(ctx, info))
				gotURL, err := adaptor.BuildRequestURL(info)
				require.NoError(t, err)
				assert.Equal(t, tc.wantURL, gotURL)

				reader, err := adaptor.BuildRequestBody(ctx, info)
				require.NoError(t, err)
				encoded, err := io.ReadAll(reader)
				require.NoError(t, err)
				var got map[string]any
				require.NoError(t, common.Unmarshal(encoded, &got))
				assert.Equal(t, tc.wantModel, got["model"])
				if tc.wantImages != nil {
					assert.Equal(t, tc.wantImages, got["images"])
					assert.NotContains(t, got, "image_urls")
				} else {
					assert.NotContains(t, got, "images")
				}
				if tc.wantImageURLs != nil {
					assert.Equal(t, tc.wantImageURLs, got["image_urls"])
				} else {
					assert.NotContains(t, got, "image_urls")
				}
			})
		}
	})

	t.Run("dedicated flare and sunburst models lock version and support directives", func(t *testing.T) {
		assert.True(t, IsAsyncImageModel("gpt-image-2.6-flare"))
		assert.True(t, IsAsyncImageModel("gpt-image-2.6-sunburst"))

		adaptor := &TaskAdaptor{baseURL: "https://provider.example"}

		// Matching variant succeeds and omits version from usage facts.
		ctxFlare := newJSONImageContext(t, "/v1/images/generations", `{"model":"gpt-image-2.6-flare","prompt":"a teapot","resolution":"2k","size":"16:9"}`)
		infoFlare := newImageRelayInfo("gpt-image-2.6-flare", "https://provider.example")
		infoFlare.UpstreamModelName = "gpt-image-2.6-ext#res=1k,2k,4k"
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctxFlare, infoFlare))
		factsFlare, err := adaptor.ExtractUsageFactsValidated(ctxFlare, infoFlare)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"image_count": float64(1), "resolution": "2K"}, factsFlare)
		bodyReader, err := adaptor.BuildRequestBody(ctxFlare, infoFlare)
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(bodyReader)
		require.NoError(t, err)
		var extBody map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &extBody))
		assert.Equal(t, "gpt-image-2.6-ext", extBody["model"])
		assert.Equal(t, "flare", extBody["version"])
		assert.Equal(t, "2k", extBody["resolution"])
		assert.Equal(t, "16:9", extBody["size"])

		// Conflicting version is rejected.
		ctxConflict := newJSONImageContext(t, "/v1/images/generations", `{"model":"gpt-image-2.6-sunburst","prompt":"a teapot","version":"flare"}`)
		infoConflict := newImageRelayInfo("gpt-image-2.6-sunburst", "https://provider.example")
		require.NotNil(t, adaptor.ValidateRequestAndSetAction(ctxConflict, infoConflict))

		// size4k=4096 directive emits 4096x2304 for 16:9 4K.
		ctx4K := newJSONImageContext(t, "/v1/images/generations", `{"model":"gpt-image-2.6-sunburst","prompt":"a vase","resolution":"4k","size":"16:9"}`)
		info4K := newImageRelayInfo("gpt-image-2.6-sunburst", "https://provider.example")
		info4K.UpstreamModelName = "gpt-image-2.6-sunburst-A#res=2k,4k&size4k=4096"
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctx4K, info4K))
		r4K, err := adaptor.BuildRequestBody(ctx4K, info4K)
		require.NoError(t, err)
		b4K, err := io.ReadAll(r4K)
		require.NoError(t, err)
		var p4K map[string]any
		require.NoError(t, common.Unmarshal(b4K, &p4K))
		assert.Equal(t, "gpt-image-2.6-sunburst-A", p4K["model"])
		assert.Equal(t, "4096x2304", p4K["size"])

		// edits=none rejects reference edits if reached directly.
		ctxNoEdit := newJSONImageContext(t, "/v1/images/generations", `{"model":"gpt-image-2.6-flare","prompt":"edit","image_urls":["https://cdn.example/a.png"]}`)
		infoNoEdit := newImageRelayInfo("gpt-image-2.6-flare", "https://provider.example")
		infoNoEdit.UpstreamModelName = "gpt-image-2.6-flare-new#res=1k&ver=flare&edits=none&size=ratio"
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctxNoEdit, infoNoEdit))
		_, err = adaptor.BuildRequestBody(ctxNoEdit, infoNoEdit)
		require.Error(t, err)

		// Native ext with edits=none rejects references but keeps native payload for text-only.
		ctxExtNoEditRef := newJSONImageContext(t, "/v1/images/generations", `{"model":"gpt-image-2.6-flare","prompt":"edit","image_urls":["https://cdn.example/a.png"]}`)
		infoExtNoEditRef := newImageRelayInfo("gpt-image-2.6-flare", "https://provider.example")
		infoExtNoEditRef.UpstreamModelName = "gpt-image-2.6-ext#edits=none"
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctxExtNoEditRef, infoExtNoEditRef))
		_, err = adaptor.BuildRequestBody(ctxExtNoEditRef, infoExtNoEditRef)
		require.Error(t, err)

		ctxExtNoEditText := newJSONImageContext(t, "/v1/images/generations", `{"model":"gpt-image-2.6-flare","prompt":"a cup"}`)
		infoExtNoEditText := newImageRelayInfo("gpt-image-2.6-flare", "https://provider.example")
		infoExtNoEditText.UpstreamModelName = "gpt-image-2.6-ext#edits=none"
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctxExtNoEditText, infoExtNoEditText))
		rExtText, err := adaptor.BuildRequestBody(ctxExtNoEditText, infoExtNoEditText)
		require.NoError(t, err)
		bExtText, err := io.ReadAll(rExtText)
		require.NoError(t, err)
		var pExtText map[string]any
		require.NoError(t, common.Unmarshal(bExtText, &pExtText))
		assert.Equal(t, "gpt-image-2.6-ext", pExtText["model"])
		assert.Equal(t, "flare", pExtText["version"])

		// res=2k defense-in-depth rejects 1k in BuildRequestBody.
		ctxResMismatch := newJSONImageContext(t, "/v1/images/generations", `{"model":"gpt-image-2.6-sunburst","prompt":"a cup","resolution":"1k"}`)
		infoResMismatch := newImageRelayInfo("gpt-image-2.6-sunburst", "https://provider.example")
		infoResMismatch.UpstreamModelName = "gpt-image-2.6-sunburst-A#res=2k&size=pixel"
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctxResMismatch, infoResMismatch))
		_, err = adaptor.BuildRequestBody(ctxResMismatch, infoResMismatch)
		require.Error(t, err)
	})
}

func TestNanoBanana3ContractAndBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fourteen := make([]string, 14)
	fifteen := make([]string, 15)
	for i := range fourteen {
		fourteen[i] = fmt.Sprintf(`"https://cdn.example/ref-%d.png"`, i)
		fifteen[i] = fmt.Sprintf(`"https://cdn.example/ref-%d.png"`, i)
	}
	fifteen[14] = `"https://cdn.example/ref-14.png"`

	oversizedRef := "data:image/png;base64," + strings.Repeat("A", base64.StdEncoding.EncodedLen(nanoBanana3MaxReferenceBytes+1))

	for _, tc := range []struct {
		name       string
		path       string
		body       string
		wantErr    bool
		wantAction string
	}{
		{"t2i minimal defaults", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"a cat"}`, false, constant.TaskActionGenerate},
		{"t2i 8k transparent png high thinking", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"a cat","resolution":"8k","size":"1:8","background":"transparent","thinking_level":"HIGH"}`, false, constant.TaskActionGenerate},
		{"t2i mime_type image/jpeg matches jpg", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"a cat","output_format":"jpg","mime_type":"image/jpeg"}`, false, constant.TaskActionGenerate},
		{"i2i 14 refs via edits path", "/v1/images/edits", `{"model":"nano-banana-3","prompt":"merge","image_urls":[` + strings.Join(fourteen, ",") + `],"media_resolution":"medium"}`, false, constant.TaskActionImageEdit},
		{"upscale 2 images default 2K", "/v1/images/generations", `{"model":"nano-banana-3","task":"upscale","image_urls":["https://cdn.example/1.png","https://cdn.example/2.jpg"]}`, false, constant.TaskActionGenerate},
		{"upscale via generation_type 8K", "/v1/images/generations", `{"model":"nano-banana-3","generation_type":"upscale","resolution":"8K","output_format":"png","image_urls":["https://cdn.example/1.png"]}`, false, constant.TaskActionGenerate},
		{"15 refs rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"edit","image_urls":[` + strings.Join(fifteen, ",") + `]}`, true, ""},
		{"oversized ref >10MiB rejected", "/v1/images/edits", `{"model":"nano-banana-3","prompt":"edit","image_urls":["` + oversizedRef + `"]}`, true, ""},
		{"edit path 0 refs rejected", "/v1/images/edits", `{"model":"nano-banana-3","prompt":"edit"}`, true, ""},
		{"upscale on edits path rejected", "/v1/images/edits", `{"model":"nano-banana-3","task":"upscale","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"upscale 1K rejected", "/v1/images/generations", `{"model":"nano-banana-3","task":"upscale","resolution":"1K","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"upscale non-empty prompt rejected", "/v1/images/generations", `{"model":"nano-banana-3","task":"upscale","prompt":"make sharper","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"upscale 0 refs rejected", "/v1/images/generations", `{"model":"nano-banana-3","task":"upscale"}`, true, ""},
		{"upscale thinking_level rejected", "/v1/images/generations", `{"model":"nano-banana-3","task":"upscale","thinking_level":"high","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"upscale media_resolution rejected", "/v1/images/generations", `{"model":"nano-banana-3","task":"upscale","media_resolution":"low","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"upscale non-auto aspect_ratio rejected", "/v1/images/generations", `{"model":"nano-banana-3","task":"upscale","aspect_ratio":"16:9","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"upscale opaque background rejected", "/v1/images/generations", `{"model":"nano-banana-3","task":"upscale","background":"opaque","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"n=2 rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"a cat","n":2}`, true, ""},
		{"nested metadata n=2 rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"a cat","metadata":{"n":2}}`, true, ""},
		{"mask_url rejected", "/v1/images/edits", `{"model":"nano-banana-3","prompt":"a cat","image_urls":["https://cdn.example/1.png"],"mask_url":"https://cdn.example/m.png"}`, true, ""},
		{"layer_decomposition 1K default via generations", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":true,"image_urls":["https://cdn.example/1.png"]}`, false, constant.TaskActionGenerate},
		{"layer_decomposition 2K via edits with custom prompt", "/v1/images/edits", `{"model":"nano-banana-3","prompt":"split layers","layer_decomposition":true,"resolution":"2k","output_format":"png","image_urls":["https://cdn.example/1.png"]}`, false, constant.TaskActionImageEdit},
		{"layer_decomposition nested parameters accepted", "/v1/images/edits", `{"model":"nano-banana-3","image_urls":["https://cdn.example/1.png"],"parameters":{"layer_decomposition":true}}`, false, constant.TaskActionImageEdit},
		{"layer_decomposition via operation alias", "/v1/images/generations", `{"model":"nano-banana-3","operation":"image_layer_decomposition","image_urls":["https://cdn.example/1.png"]}`, false, constant.TaskActionGenerate},
		{"layer_decomposition 4K rejected", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":true,"resolution":"4K","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"layer_decomposition 8K rejected", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":true,"resolution":"8K","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"layer_decomposition 0 images rejected", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":true}`, true, ""},
		{"layer_decomposition 2 images rejected", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":true,"image_urls":["https://cdn.example/1.png","https://cdn.example/2.png"]}`, true, ""},
		{"layer_decomposition jpeg rejected", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":true,"output_format":"jpeg","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"layer_decomposition non-auto background rejected", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":true,"background":"transparent","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"layer_decomposition non-auto size rejected", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":true,"size":"16:9","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"layer_decomposition thinking_level rejected", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":true,"thinking_level":"high","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"layer_decomposition media_resolution rejected", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":true,"media_resolution":"low","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"layer_decomposition conflict with upscale rejected", "/v1/images/generations", `{"model":"nano-banana-3","task":"upscale","layer_decomposition":true,"image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"layer_decomposition non-boolean rejected", "/v1/images/generations", `{"model":"nano-banana-3","layer_decomposition":"true","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"task svg rejected", "/v1/images/generations", `{"model":"nano-banana-3","task":"svg","prompt":"fox"}`, true, ""},
		{"google_search rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"weather","google_search":true}`, true, ""},
		{"image_search rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"tower","image_search":true}`, true, ""},
		{"nsfw_check rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"a cat","nsfw_check":true}`, true, ""},
		{"media_resolution ultra_high rejected", "/v1/images/edits", `{"model":"nano-banana-3","prompt":"edit","image_urls":["https://cdn.example/1.png"],"media_resolution":"ultra_high"}`, true, ""},
		{"transparent jpeg rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"icon","background":"transparent","output_format":"jpeg"}`, true, ""},
		{"conflicting output_format and mime_type rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"icon","output_format":"png","mime_type":"image/jpeg"}`, true, ""},
		{"conflicting task and generation_type rejected", "/v1/images/generations", `{"model":"nano-banana-3","task":"upscale","generation_type":"other","image_urls":["https://cdn.example/1.png"]}`, true, ""},
		{"conflicting size and aspect_ratio rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"a cat","size":"1:1","aspect_ratio":"16:9"}`, true, ""},
		{"pixel size rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"a cat","size":"1024x1024"}`, true, ""},
		{"width rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"a cat","width":1024}`, true, ""},
		{"prompt > 32000 chars rejected", "/v1/images/generations", `{"model":"nano-banana-3","prompt":"` + strings.Repeat("a", 32001) + `"}`, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newJSONImageContext(t, tc.path, tc.body)
			info := newImageRelayInfo("nano-banana-3", "")
			info.UpstreamModelName = "nano-banana-3-ext"
			adaptor := &TaskAdaptor{}
			reqURL, err := adaptor.BuildRequestURL(info)
			require.NoError(t, err)
			assert.True(t, strings.HasSuffix(reqURL, "/v1/images/generations"))

			taskErr := adaptor.ValidateRequestAndSetAction(ctx, info)
			if tc.wantErr {
				require.NotNil(t, taskErr, tc.name)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
				return
			}
			require.Nil(t, taskErr)
			assert.Equal(t, tc.wantAction, info.Action)
		})
	}

	t.Run("dual route upstream serialization and usage facts", func(t *testing.T) {
		adaptor := &TaskAdaptor{}

		// Ext generate/edit translates size->aspect_ratio and omits n
		rawGen := `{"model":"nano-banana-3","prompt":"edit vase","size":"16:9","resolution":"4k","background":"transparent","mime_type":"image/png","thinking_level":"HIGH","media_resolution":"LOW","images":["https://cdn.example/a.png"],"metadata":{"ignored":true}}`
		ctxExt := newJSONImageContext(t, "/v1/images/edits", rawGen)
		infoExt := newImageRelayInfo("nano-banana-3", "nano-banana-3-ext")
		infoExt.UpstreamModelName = "nano-banana-3-ext"
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctxExt, infoExt))

		factsExt, err := adaptor.ExtractUsageFactsValidated(ctxExt, infoExt)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"image_count": float64(1), "resolution": "4K", "route": "ext", "mode": "standard", "stage": "estimate", "credits": float64(0)}, factsExt)

		rExt, err := adaptor.BuildRequestBody(ctxExt, infoExt)
		require.NoError(t, err)
		bExt, err := io.ReadAll(rExt)
		require.NoError(t, err)
		var gotExt map[string]any
		require.NoError(t, common.Unmarshal(bExt, &gotExt))
		assert.Equal(t, "nano-banana-3-ext", gotExt["model"])
		assert.Equal(t, "16:9", gotExt["aspect_ratio"])
		assert.Equal(t, "4K", gotExt["resolution"])
		assert.Equal(t, "transparent", gotExt["background"])
		assert.Equal(t, "png", gotExt["output_format"])
		assert.Equal(t, "high", gotExt["thinking_level"])
		assert.Equal(t, "low", gotExt["media_resolution"])
		assert.Equal(t, []any{"https://cdn.example/a.png"}, gotExt["image_urls"])
		assert.NotContains(t, gotExt, "n")
		assert.NotContains(t, gotExt, "size")
		assert.NotContains(t, gotExt, "images")
		assert.NotContains(t, gotExt, "mime_type")
		assert.NotContains(t, gotExt, "metadata")

		// Official upscale translates generation_type->task, adds n=1, and counts image_urls for billing
		rawUp := `{"model":"nano-banana-3","generation_type":"upscale","image_urls":["https://cdn.example/1.png","https://cdn.example/2.png","https://cdn.example/3.png"],"output_format":"jpg"}`
		ctxOff := newJSONImageContext(t, "/v1/images/generations", rawUp)
		infoOff := newImageRelayInfo("nano-banana-3", "nano-banana-3-official")
		infoOff.UpstreamModelName = "gemini-nano-banana-3"
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctxOff, infoOff))

		factsOff, err := adaptor.ExtractUsageFactsValidated(ctxOff, infoOff)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"image_count": float64(3), "resolution": "2K", "route": "official", "mode": "standard", "stage": "estimate", "credits": float64(0)}, factsOff)

		rOff, err := adaptor.BuildRequestBody(ctxOff, infoOff)
		require.NoError(t, err)
		bOff, err := io.ReadAll(rOff)
		require.NoError(t, err)
		var gotOff map[string]any
		require.NoError(t, common.Unmarshal(bOff, &gotOff))
		assert.Equal(t, "gemini-nano-banana-3", gotOff["model"])
		assert.Equal(t, "upscale", gotOff["task"])
		assert.Equal(t, "2K", gotOff["resolution"])
		assert.Equal(t, float64(1), gotOff["n"])
		assert.Equal(t, "jpeg", gotOff["output_format"])
		assert.NotContains(t, gotOff, "generation_type")
		assert.NotContains(t, gotOff, "prompt")
		assert.NotContains(t, gotOff, "thinking_level")
		assert.NotContains(t, gotOff, "media_resolution")
		assert.NotContains(t, gotOff, "background")
	})

	t.Run("completion poll counts multi-image outputs for settlement", func(t *testing.T) {
		adaptor := &TaskAdaptor{}
		task := &model.Task{
			TaskID:     "task_nb3_1",
			Properties: model.Properties{OriginModelName: "nano-banana-3"},
		}
		pollBody := []byte(`{"code":200,"data":{"id":"up_1","status":"completed","progress":100,"result":{"images":[{"url":["https://cdn.example/out1.png"]},{"url":["https://cdn.example/out2.png"]},{"url":["https://cdn.example/out3.png"]}]}}}`)
		parsed, err := adaptor.ParseTaskResult(task, &http.Response{StatusCode: http.StatusOK}, pollBody)
		require.NoError(t, err)
		require.NotNil(t, parsed)
		assert.Equal(t, string(model.TaskStatusSuccess), parsed.Status)
		assert.Equal(t, "https://cdn.example/out1.png", parsed.Url)
		assert.Equal(t, []string{"https://cdn.example/out1.png", "https://cdn.example/out2.png", "https://cdn.example/out3.png"}, parsed.Urls)
		assert.Equal(t, map[string]any{"image_count": float64(3)}, parsed.UsageFacts)
	})

	t.Run("layer decomposition auto-routes to official model and extracts ordered layers and settled cost", func(t *testing.T) {
		adaptor := &TaskAdaptor{}
		rawLD := `{"model":"nano-banana-3","layer_decomposition":true,"resolution":"2k","image_urls":["https://cdn.example/src.png"]}`
		ctxLD := newJSONImageContext(t, "/v1/images/generations", rawLD)
		infoLD := newImageRelayInfo("nano-banana-3", "default")
		infoLD.UpstreamModelName = "nano-banana-3-ext"
		require.Nil(t, adaptor.ValidateRequestAndSetAction(ctxLD, infoLD))
		assert.Equal(t, "gemini-nano-banana-3", infoLD.UpstreamModelName)
		assert.True(t, infoLD.IsModelMapped)

		factsLD, err := adaptor.ExtractUsageFactsValidated(ctxLD, infoLD)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{
			"image_count": float64(1),
			"resolution":  "2K",
			"route":       "official",
			"mode":        "layer_decomposition",
			"stage":       "estimate",
			"credits":     float64(0),
		}, factsLD)

		rLD, err := adaptor.BuildRequestBody(ctxLD, infoLD)
		require.NoError(t, err)
		bLD, err := io.ReadAll(rLD)
		require.NoError(t, err)
		var gotLD map[string]any
		require.NoError(t, common.Unmarshal(bLD, &gotLD))
		assert.Equal(t, "gemini-nano-banana-3", gotLD["model"])
		assert.Equal(t, true, gotLD["layer_decomposition"])
		assert.Equal(t, "2K", gotLD["resolution"])
		assert.Equal(t, float64(1), gotLD["n"])
		assert.Equal(t, []any{"https://cdn.example/src.png"}, gotLD["image_urls"])
		assert.NotEmpty(t, gotLD["prompt"])
		assert.NotContains(t, gotLD, "background")
		assert.NotContains(t, gotLD, "thinking_level")
		assert.NotContains(t, gotLD, "media_resolution")
		assert.NotContains(t, gotLD, "aspect_ratio")
		assert.NotContains(t, gotLD, "size")

		ldTask := &model.Task{
			TaskID:     "task_nb3_ld",
			Properties: model.Properties{OriginModelName: "nano-banana-3", UpstreamModelName: "gemini-nano-banana-3"},
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{
					TieredSnapshot: &billingexpr.BillingSnapshot{UsageFacts: factsLD},
				},
			},
		}
		pollSettled := []byte(`{"code":200,"data":{"id":"up_ld","status":"completed","billing_status":"settled","cost":0.200432,"progress":100,"result":{"images":[{"url":["https://cdn.example/bg.png","https://cdn.example/fg1.png","https://cdn.example/fg2.png"]}]}}}`)
		parsedSettled, err := adaptor.ParseTaskResult(ldTask, &http.Response{StatusCode: http.StatusOK}, pollSettled)
		require.NoError(t, err)
		assert.Equal(t, "https://cdn.example/bg.png", parsedSettled.Url)
		assert.Equal(t, []string{"https://cdn.example/bg.png", "https://cdn.example/fg1.png", "https://cdn.example/fg2.png"}, parsedSettled.Urls)
		assert.Equal(t, map[string]any{"stage": "settled", "credits": 0.200432, "image_count": float64(3)}, parsedSettled.UsageFacts)

		// Missing / held / zero cost must keep stage="estimate" and NOT overwrite image_count.
		for _, tc := range []struct {
			name string
			body string
		}{
			{"held status ignored", `{"code":200,"data":{"id":"up_ld","status":"completed","billing_status":"held","cost":0.28224,"result":{"images":[{"url":["https://cdn.example/bg.png","https://cdn.example/fg1.png"]}]}}}`},
			{"missing cost ignored", `{"code":200,"data":{"id":"up_ld","status":"completed","billing_status":"settled","result":{"images":[{"url":["https://cdn.example/bg.png","https://cdn.example/fg1.png"]}]}}}`},
			{"zero cost ignored", `{"code":200,"data":{"id":"up_ld","status":"completed","billing_status":"settled","cost":0,"result":{"images":[{"url":["https://cdn.example/bg.png","https://cdn.example/fg1.png"]}]}}}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				parsed, err := adaptor.ParseTaskResult(ldTask, &http.Response{StatusCode: http.StatusOK}, []byte(tc.body))
				require.NoError(t, err)
				assert.Empty(t, parsed.UsageFacts)
			})
		}

		// Oversized cost is capped cleanly to MaxQuota.
		pollHuge := []byte(`{"code":200,"data":{"id":"up_ld","status":"completed","billing_status":"settled","cost":1e18,"result":{"images":[{"url":["https://cdn.example/bg.png","https://cdn.example/fg1.png"]}]}}}`)
		parsedHuge, err := adaptor.ParseTaskResult(ldTask, &http.Response{StatusCode: http.StatusOK}, pollHuge)
		require.NoError(t, err)
		assert.Equal(t, float64(common.MaxQuota), parsedHuge.UsageFacts["credits"])

		// Root billing_status="held" must still reject when nested data carries cost with empty billing_status.
		pollMixedStatus := []byte(`{"code":200,"billing_status":"held","data":{"id":"up_ld","status":"completed","cost":0.20,"result":{"images":[{"url":["https://cdn.example/bg.png","https://cdn.example/fg1.png"]}]}}}`)
		parsedMixed, err := adaptor.ParseTaskResult(ldTask, &http.Response{StatusCode: http.StatusOK}, pollMixedStatus)
		require.NoError(t, err)
		assert.Empty(t, parsedMixed.UsageFacts)

		// Raw b64_json and uppercase DATA: URIs are excluded; dual-key map items pick only the first valid URL;
		// top-level flat results/result_data are ignored when envelope.data is present.
		pollSanitize := []byte(`{"code":200,"results":["https://cdn.example/flat-ignored.png"],"data":{"id":"up_ld","status":"completed","result":{"images":[{"url":"DATA:image/png;base64,AAAA"},{"url":"https://cdn.example/l0.png","image_url":"https://cdn.example/dup-ignored.png"},{"url":"https://cdn.example/l1.png"}],"b64_json":"iVBORw0KGgoAAAANSUhEUg=="}}}`)
		parsedSanitize, err := adaptor.ParseTaskResult(ldTask, &http.Response{StatusCode: http.StatusOK}, pollSanitize)
		require.NoError(t, err)
		assert.Equal(t, "https://cdn.example/l0.png", parsedSanitize.Url)
		assert.Equal(t, []string{"https://cdn.example/l0.png", "https://cdn.example/l1.png"}, parsedSanitize.Urls)
	})
}

func TestMJV82TextToImageMVP(t *testing.T) {
	assert.True(t, IsAsyncImageModel("mj-v8-2"))
	assert.True(t, IsAsyncImageModel("midjourney-mj-v8.2"))
	assert.True(t, IsMJV82ImageModel(&relaycommon.RelayInfo{OriginModelName: "mj-v8-2"}))
	assert.False(t, IsMJV82ImageModel(&relaycommon.RelayInfo{OriginModelName: "mj-v8-1"}))

	t.Run("validation enforces text-to-image 1080p and 6 ratios", func(t *testing.T) {
		cases := []struct {
			name    string
			path    string
			body    string
			wantErr bool
		}{
			{"minimal defaults", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"editorial vase"}`, false},
			{"aspect_ratio 16:9 and 1080p", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"editorial vase","aspect_ratio":"16:9","resolution":"1080P"}`, false},
			{"size 21:9 matching aspect_ratio", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"editorial vase","size":"21:9","aspect_ratio":"21:9","n":1}`, false},
			{"edits path rejected", "/v1/images/edits", `{"model":"mj-v8-2","prompt":"edit vase"}`, true},
			{"reference images rejected", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"edit","images":["https://cdn.example/1.png"]}`, true},
			{"nested metadata image_urls rejected", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"edit","metadata":{"image_urls":["https://cdn.example/1.png"]}}`, true},
			{"n!=1 rejected", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"edit","n":2}`, true},
			{"unsupported ratio rejected", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"edit","aspect_ratio":"1:4"}`, true},
			{"size and aspect_ratio mismatch rejected", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"edit","size":"1:1","aspect_ratio":"16:9"}`, true},
			{"unsupported resolution rejected", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"edit","resolution":"2K"}`, true},
			{"model_params rejected", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"edit","model_params":{"operation":"upscale"}}`, true},
			{"empty prompt rejected", "/v1/images/generations", `{"model":"mj-v8-2","prompt":"   "}`, true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				adaptor := &TaskAdaptor{}
				info := newImageRelayInfo("mj-v8-2", "default")
				info.UpstreamModelName = "midjourney-mj-v8.2"
				c := newJSONImageContext(t, tc.path, tc.body)
				taskErr := adaptor.ValidateRequestAndSetAction(c, info)
				if tc.wantErr {
					require.NotNil(t, taskErr, tc.name)
					assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
					return
				}
				require.Nil(t, taskErr, tc.name)
				assert.Equal(t, constant.TaskActionGenerate, info.Action)
			})
		}
	})

	t.Run("multipart request is rejected", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		require.NoError(t, mw.WriteField("model", "mj-v8-2"))
		require.NoError(t, mw.WriteField("prompt", "hello"))
		require.NoError(t, mw.Close())
		req := httptest.NewRequest(http.MethodPost, "/v1/images/generations", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		c.Request = req
		adaptor := &TaskAdaptor{}
		info := newImageRelayInfo("mj-v8-2", "default")
		taskErr := adaptor.ValidateRequestAndSetAction(c, info)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
	})

	t.Run("submit URL, allowlisted body, usage facts, poll URL, and async envelope parsing", func(t *testing.T) {
		var seenPollPath string
		pollServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seenPollPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":"success","data":{"task_id":"task_mj_1","status":"SUCCESS","progress":"100%","images":[{"url":"https://img.example/mj.png"}],"result_url":"https://img.example/mj.png"}}`))
		}))
		defer pollServer.Close()

		adaptor := &TaskAdaptor{baseURL: pollServer.URL}
		info := newImageRelayInfo("mj-v8-2", "default")
		info.UpstreamModelName = "midjourney-mj-v8.2"
		c := newJSONImageContext(t, "/v1/images/generations", `{"model":"mj-v8-2","prompt":"ceramic vase","size":"4:3","quality":"hd"}`)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

		reqURL, err := adaptor.BuildRequestURL(info)
		require.NoError(t, err)
		assert.Equal(t, pollServer.URL+"/v1/image/generations", reqURL)

		facts, err := adaptor.ExtractUsageFactsValidated(c, info)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"image_count": float64(1)}, facts)

		bodyReader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		rawBody, err := io.ReadAll(bodyReader)
		require.NoError(t, err)
		var upstreamPayload map[string]any
		require.NoError(t, common.Unmarshal(rawBody, &upstreamPayload))
		assert.Equal(t, map[string]any{
			"model":        "midjourney-mj-v8.2",
			"prompt":       "ceramic vase",
			"aspect_ratio": "4:3",
			"resolution":   "1080p",
		}, upstreamPayload)

		// Submit response with string code and object data
		submitResp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(`{"code":"success","data":{"task_id":"task_mj_1","status":"IN_PROGRESS","progress":"0%"}}`)),
		}
		upstreamID, _, taskErr := adaptor.DoResponse(c, submitResp, info)
		require.Nil(t, taskErr)
		assert.Equal(t, "task_mj_1", upstreamID)

		// Poll hits singular /v1/image/generations/{task_id}
		pollResp, err := adaptor.FetchTaskMap(pollServer.URL, "k", map[string]any{
			"task_id":      "task_mj_1",
			"origin_model": "mj-v8-2",
		}, "")
		require.NoError(t, err)
		defer pollResp.Body.Close()
		assert.Equal(t, "/v1/image/generations/task_mj_1", seenPollPath)

		pollBytes, err := io.ReadAll(pollResp.Body)
		require.NoError(t, err)
		parsedSuccess, err := adaptor.ParseTaskResultBody(pollBytes)
		require.NoError(t, err)
		assert.Equal(t, "task_mj_1", parsedSuccess.TaskID)
		assert.Equal(t, string(model.TaskStatusSuccess), parsedSuccess.Status)
		assert.Equal(t, "https://img.example/mj.png", parsedSuccess.Url)
		assert.Equal(t, "100%", parsedSuccess.Progress)

		// In-progress poll with "0%" string progress
		parsedProgress, err := adaptor.ParseTaskResultBody([]byte(`{"code":"success","data":{"task_id":"task_mj_2","status":"IN_PROGRESS","progress":"0%"}}`))
		require.NoError(t, err)
		assert.Equal(t, string(model.TaskStatusInProgress), parsedProgress.Status)
		assert.Equal(t, "0%", parsedProgress.Progress)

		// Failure poll with error.message / fail_reason
		parsedFailure, err := adaptor.ParseTaskResultBody([]byte(`{"code":"success","data":{"task_id":"task_mj_3","status":"FAILURE","fail_reason":"task failed","error":{"code":"task_failed","message":"upstream rejected"}}}`))
		require.NoError(t, err)
		assert.Equal(t, string(model.TaskStatusFailure), parsedFailure.Status)
		assert.Equal(t, "upstream rejected", parsedFailure.Reason)
	})
}

func TestLiveImageContractsPollEndpointParityWithAsyncRouter(t *testing.T) {
	pollEndpoint := modelcontracts.Endpoint{
		Name:   "images_generations_get",
		Method: "GET",
		Path:   "/v1/images/generations/{task_id}",
	}
	checked := 0
	for id, contract := range modelcontracts.All().Models {
		if contract.Family != "image" || !contract.IsLiveExecutable() {
			continue
		}
		checked++
		assert.Equal(t, IsAsyncImageModel(id), slices.Contains(contract.Endpoints, pollEndpoint), "contract poll endpoint parity mismatch for live image model %s", id)
	}
	require.Greater(t, checked, 0)
}
