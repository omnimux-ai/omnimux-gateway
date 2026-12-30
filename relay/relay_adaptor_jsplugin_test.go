package relay

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	jspluginadaptor "github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	tasksora "github.com/QuantumNous/new-api/relay/channel/task/sora"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetTaskAdaptorMapsMigratedPlatformsToFactoryPlugins(t *testing.T) {
	platforms := []constant.TaskPlatform{
		constant.TaskPlatformSuno,
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeAli)),
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeDoubaoVideo)),
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeVolcEngine)),
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeGemini)),
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeMiniMax)),
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeJimeng)),
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeKling)),
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeVidu)),
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeSora)),
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeOpenAI)),
		constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeVertexAi)),
	}
	for _, platform := range platforms {
		_, isJS := GetTaskAdaptor(platform).(*jspluginadaptor.TaskAdaptor)
		assert.True(t, isJS, "platform %s should use its factory plugin", platform)
	}
}

func TestGetTaskAdaptorUsesPlatformAsThirdPartyPluginKey(t *testing.T) {
	t.Cleanup(func() {
		pluginruntime.DefaultRegistry.Unregister("registry-fallback")
	})
	source := `
export const meta = {apiVersion: 1, key: "registry-fallback", name: "Registry Fallback", version: "1.0.0", author: {name: "Test"}, channelTypes: [1999], models: ["fallback-v1"], fetchMode: "per_task"};
export function buildSubmitRequest(ctx) { return {url: ctx.baseUrl + "/submit"}; }
export function parseSubmitResponse(ctx, resp) { return {taskId: "id", taskData: resp.body}; }
export function buildQueryRequest(ctx) { return {url: ctx.baseUrl + "/tasks/" + ctx.taskId}; }
export function parseTaskResult(ctx, body) { return {taskId: body.id, status: "SUCCESS"}; }
`
	_, err := pluginruntime.DefaultRegistry.Register(source, pluginruntime.Options{})
	require.NoError(t, err)

	adaptor := GetTaskAdaptor(constant.TaskPlatform("registry-fallback"))
	require.NotNil(t, adaptor)
	assert.Equal(t, "Registry Fallback", adaptor.GetChannelName())
}

func TestGetTaskAdaptorReturnsNilForUnknownPlatform(t *testing.T) {
	assert.Nil(t, GetTaskAdaptor(constant.TaskPlatform("missing-task-platform")))
}

func TestGetTaskAdaptorForRequestUsesExactPinnedPlugin(t *testing.T) {
	source := `
export const meta = {apiVersion: 1, key: "pinned-request", name: "Pinned Generation", version: "1.0.0", author: {name: "Test"}, models: ["pinned-v1"], fetchMode: "per_task"};
export function buildSubmitRequest(ctx) { return {url: ctx.baseUrl + "/submit"}; }
export function parseSubmitResponse(ctx) { return {taskId: "one"}; }
export function buildQueryRequest(ctx) { return {url: ctx.baseUrl + "/query"}; }
export function parseTaskResult() { return {status: "SUCCESS"}; }
`
	pinned, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/vendor/submit", nil)
	c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Plugin: pinned})

	platform, adaptor := getTaskAdaptorForRequest(c, constant.TaskPlatform("missing-task-platform"))
	require.NotNil(t, adaptor)
	assert.Equal(t, constant.TaskPlatform("pinned-request"), platform)
	assert.Equal(t, "Pinned Generation", adaptor.GetChannelName())
}

func TestGetTaskAdaptorForRequestPinsLegacyMappedPlugin(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/video_1/remix", nil)
	legacyPlatform := constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeSora))

	platform, adaptor := getTaskAdaptorForRequest(c, legacyPlatform)

	require.NotNil(t, adaptor)
	assert.Equal(t, legacyPlatform, platform)
	pinnedValue, exists := c.Get(pluginruntime.ContextKeyPinnedPlugin)
	require.True(t, exists)
	pinned, ok := pinnedValue.(pluginruntime.PinnedPlugin)
	require.True(t, ok)
	require.NotNil(t, pinned.Generation)
	require.NotNil(t, pinned.Plugin)
	assert.Equal(t, "sora", pinned.Plugin.Meta.Key)
	assert.Same(t, pinned.Generation, pluginruntime.DefaultRegistry.Generation())
}

func TestNanoBanana3PersistsImageTaskPlatformV1AndPollsNativeAdaptor(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	c.Set("original_model", "nano-banana-3")

	platform, submitAdaptor := getTaskAdaptorForRequest(c, constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeOpenAI)))
	require.NotNil(t, submitAdaptor)
	assert.Equal(t, tasksora.ImageTaskPlatformV1, platform)
	_, submitNative := submitAdaptor.(*tasksora.TaskAdaptor)
	assert.True(t, submitNative, "submit adaptor must be native Go sora TaskAdaptor")

	pollAdaptor := GetTaskAdaptor(platform)
	require.NotNil(t, pollAdaptor)
	_, pollNative := pollAdaptor.(*tasksora.TaskAdaptor)
	assert.True(t, pollNative, "polling adaptor for persisted platform must be native Go sora TaskAdaptor, not factory JS plugin")

	// Legacy Sora platform "55" must keep resolving to the factory JS plugin.
	_, legacyIsJS := GetTaskAdaptor(constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeSora))).(*jspluginadaptor.TaskAdaptor)
	assert.True(t, legacyIsJS)

	task := &model.Task{
		TaskID:     "task_nb3_native_poll",
		Platform:   platform,
		Properties: model.Properties{OriginModelName: "nano-banana-3", UpstreamModelName: "gemini-nano-banana-3"},
		PrivateData: model.TaskPrivateData{
			BillingContext: &model.TaskBillingContext{
				TieredSnapshot: &billingexpr.BillingSnapshot{
					UsageFacts: map[string]any{"mode": "layer_decomposition", "stage": "estimate", "resolution": "1K", "image_count": float64(1), "credits": float64(0)},
				},
			},
		},
	}
	pollBody := []byte(`{"code":200,"data":{"id":"up_nb3","status":"completed","progress":100,"billing_status":"settled","cost":0.18305,"result":{"images":[{"url":["https://cdn.example/l0.png","https://cdn.example/l1.png","https://cdn.example/l2.png"]}]}}}`)
	parsed, err := pollAdaptor.ParseTaskResult(task, &http.Response{StatusCode: http.StatusOK}, pollBody)
	require.NoError(t, err)
	require.NotNil(t, parsed)
	assert.Equal(t, string(model.TaskStatusSuccess), parsed.Status)
	assert.Equal(t, "https://cdn.example/l0.png", parsed.Url)
	assert.Equal(t, []string{"https://cdn.example/l0.png", "https://cdn.example/l1.png", "https://cdn.example/l2.png"}, parsed.Urls)
	assert.Equal(t, map[string]any{"stage": "settled", "credits": 0.18305, "image_count": float64(3)}, parsed.UsageFacts)
}
