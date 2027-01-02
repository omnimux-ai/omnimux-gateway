package relay

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	taskvolcvoice "github.com/QuantumNous/new-api/relay/channel/task/volcvoice"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	relaykittypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupRelayChannelDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB := model.DB
	previousType := common.MainDatabaseType()
	previousCache := common.MemoryCacheEnabled
	previousRedis := common.RedisEnabled
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, database.AutoMigrate(&model.Channel{}))
	model.DB = database
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled = false
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		common.MemoryCacheEnabled = previousCache
		common.RedisEnabled = previousRedis
		require.NoError(t, sqlDB.Close())
	})
	return database
}

func TestRealtimeFetchAppliesChannelHeaderOverrides(t *testing.T) {
	database := setupRelayChannelDB(t)
	service.InitHttpClient()
	requests := make(chan *http.Request, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Clone(r.Context())
		_, _ = w.Write([]byte(`{"name":"operations/task-1","done":false}`))
	}))
	t.Cleanup(server.Close)
	headerOverride := `{"X-API-Key":"{api_key}"}`
	channel := &model.Channel{
		Name: "realtime-header-override", Type: constant.ChannelTypeGemini,
		Key: "channel-key", BaseURL: &server.URL, HeaderOverride: &headerOverride,
	}
	require.NoError(t, database.Create(channel).Error)
	task := &model.Task{
		TaskID: "public-task", ChannelId: channel.Id,
		Status: model.TaskStatusInProgress, Progress: "50%",
		PrivateData: model.TaskPrivateData{
			Key: "saved-key", UpstreamTaskID: base64.RawURLEncoding.EncodeToString([]byte("operations/task-1")),
		},
	}

	tryRealtimeFetch(task, true)

	require.Len(t, requests, 1)
	request := <-requests
	assert.Equal(t, "/v1beta/operations/task-1", request.URL.Path)
	assert.Equal(t, "saved-key", request.Header.Get("X-API-Key"))
	assert.Equal(t, "saved-key", request.Header.Get("X-Goog-Api-Key"))
}

func TestApplyChannelPinPreservesOriginTasksAndRetryMode(t *testing.T) {
	require.NoError(t, i18n.Init())
	database := setupRelayChannelDB(t)
	channel := &model.Channel{Name: "origin-channel", Key: "sk-test", Status: common.ChannelStatusEnabled, Type: constant.ChannelTypeDoubaoVideo}
	require.NoError(t, database.Create(channel).Error)
	originTask := &model.Task{
		TaskID: "task-lock", ChannelId: channel.Id, Action: "text_to_video", Status: model.TaskStatusSuccess,
		PrivateData: model.TaskPrivateData{UpstreamTaskID: "upstream-task-lock"},
		Data:        []byte(`{"id":"upstream-task-lock"}`),
	}

	for _, tc := range []struct {
		name     string
		tokenPin bool
		apply    func(*gin.Context, *relaycommon.RelayInfo) *dto.TaskError
	}{
		{name: "origin affinity", apply: ApplyOriginTaskAffinity},
		{name: "same channel retry", apply: ApplyChannelPin},
		{name: "token pin suppresses channel lock", tokenPin: true, apply: ApplyChannelPin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			common.SetContextKey(c, constant.ContextKeyOriginTasks, []*model.Task{originTask})
			constraints := service.GetChannelConstraints(c)
			constraints.AddPin(dto.ChannelPin{ChannelId: channel.Id, Source: dto.PinSourceOriginTask, Rank: dto.PinRankOriginTask, RetryMode: dto.PinRetrySameChannel})
			if tc.tokenPin {
				constraints.AddPin(dto.ChannelPin{ChannelId: channel.Id, Source: dto.PinSourceToken, Rank: dto.PinRankToken, RetryMode: dto.PinRetrySingleAttempt})
			}
			info := &relaycommon.RelayInfo{TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
			require.Nil(t, tc.apply(c, info))
			if tc.tokenPin {
				assert.Nil(t, info.LockedChannel)
			} else {
				locked, ok := info.LockedChannel.(*model.Channel)
				require.True(t, ok)
				require.NotNil(t, locked)
				assert.Equal(t, channel.Id, locked.Id)
			}
			require.Len(t, info.OriginTasks, 1)
			assert.Equal(t, "task-lock", info.OriginTasks[0].TaskID)
			assert.Equal(t, "upstream-task-lock", info.OriginTasks[0].UpstreamTaskID)
			assert.Equal(t, "text_to_video", info.OriginTasks[0].Action)
			assert.Equal(t, string(model.TaskStatusSuccess), info.OriginTasks[0].Status)
			assert.Equal(t, []byte(originTask.Data), info.OriginTasks[0].Data)
		})
	}
}

func TestTaskModel2DtoNormalizesLegacyAction(t *testing.T) {
	cases := []struct {
		name string
		task model.Task
		want string
	}{
		{
			name: "legacy video firstTailGenerate",
			task: model.Task{Action: "firstTailGenerate"},
			want: constant.TaskActionFirstTailToVideo,
		},
		{
			name: "legacy video generate remains image_to_video",
			task: model.Task{
				Action:     constant.TaskActionGenerate,
				Properties: model.Properties{OriginModelName: "grok-imagine-video"},
			},
			want: constant.TaskActionImageToVideo,
		},
		{
			name: "legacy persisted gpt-image-2.6 generate without result url maps to text_to_image",
			task: model.Task{
				Action:     constant.TaskActionGenerate,
				Properties: model.Properties{OriginModelName: "gpt-image-2.6"},
			},
			want: constant.TaskActionTextToImage,
		},
		{
			name: "legacy persisted seedream-5-5 generate without result url maps to text_to_image",
			task: model.Task{
				Action:     constant.TaskActionGenerate,
				Properties: model.Properties{OriginModelName: "seedream-5-5"},
			},
			want: constant.TaskActionTextToImage,
		},
		{
			name: "legacy persisted upstream-only async image generate maps to text_to_image",
			task: model.Task{
				Action:     constant.TaskActionGenerate,
				Properties: model.Properties{UpstreamModelName: "gpt-image-2.6-ext"},
			},
			want: constant.TaskActionTextToImage,
		},
		{
			name: "legacy persisted non-image model with png result url maps to text_to_image",
			task: model.Task{
				Action:      constant.TaskActionGenerate,
				Properties:  model.Properties{OriginModelName: "custom-model"},
				PrivateData: model.TaskPrivateData{ResultURL: "https://cdn.example/out.png"},
			},
			want: constant.TaskActionTextToImage,
		},
		{
			name: "canonical text_to_image preserved",
			task: model.Task{
				Action:     constant.TaskActionTextToImage,
				Properties: model.Properties{OriginModelName: "gpt-image-2.6"},
			},
			want: constant.TaskActionTextToImage,
		},
		{
			name: "canonical image_to_image preserved",
			task: model.Task{
				Action:     constant.TaskActionImageToImage,
				Properties: model.Properties{OriginModelName: "gpt-image-2.6"},
			},
			want: constant.TaskActionImageToImage,
		},
		{
			name: "imageEdit preserved",
			task: model.Task{
				Action:     constant.TaskActionImageEdit,
				Properties: model.Properties{OriginModelName: "gpt-image-2.6"},
			},
			want: constant.TaskActionImageEdit,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rawAction := tc.task.Action
			dtoTask := TaskModel2Dto(&tc.task)

			assert.Equal(t, tc.want, dtoTask.Action)
			assert.Equal(t, rawAction, tc.task.Action)
		})
	}

	t.Run("GET /v1/images/tasks returns text_to_image for legacy persisted generate row", func(t *testing.T) {
		db := setupRelayChannelDB(t)
		require.NoError(t, db.AutoMigrate(&model.Task{}))
		task := &model.Task{
			TaskID:     "task_gpt_image_26_legacy_generate",
			UserId:     42,
			ChannelId:  1,
			Platform:   constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeSora)),
			Action:     constant.TaskActionGenerate,
			Status:     model.TaskStatusSuccess,
			Progress:   "100%",
			Properties: model.Properties{OriginModelName: "gpt-image-2.6", UpstreamModelName: "gpt-image-2.6-ext"},
			PrivateData: model.TaskPrivateData{
				ResultURL: "https://cdn.example/out.png",
			},
		}
		require.NoError(t, db.Create(task).Error)

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/tasks/"+task.TaskID, nil)
		c.Set("id", 42)
		c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
		body, taskErr := videoFetchByIDRespBodyBuilder(c)
		require.Nil(t, taskErr)
		var resp dto.TaskResponse[dto.TaskDto]
		require.NoError(t, common.Unmarshal(body, &resp))
		assert.Equal(t, constant.TaskActionTextToImage, resp.Data.Action)
	})
}

const mappingOrderSubmitPlugin = `
export const meta = {apiVersion:1,key:"maporder",name:"Map Order",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl+"/submit", method:"POST", body:{upstreamModel: ctx.upstreamModel, model: ctx.model}, action:"text_to_video"};
}
export function parseSubmitResponse(){return {taskId:"1"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`

const mappingOrderRewritePlugin = `
export const meta = {apiVersion:1,key:"maporder-rw",name:"Map Order RW",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl+"/submit", method:"POST", body:{upstreamModel: ctx.upstreamModel}, rewriteModel:"rewritten"};
}
export function parseSubmitResponse(){return {taskId:"1"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`

func pinMappingOrderPlugin(t *testing.T, c *gin.Context, source string) {
	t.Helper()
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Plugin: plugin})
}

func newTaskSubmitContext(t *testing.T, originalModel, mapping string) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	database := setupRelayChannelDB(t)
	require.NoError(t, database.AutoMigrate(&model.User{}))
	require.NoError(t, database.Create(&model.User{Id: 1, Username: "task-submit-fixture", Quota: 100000}).Error)
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	common.SetContextKey(c, constant.ContextKeyOriginalModel, originalModel)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://provider.example")
	if mapping != "" {
		c.Set("model_mapping", mapping)
	}
	c.Set("task_request", map[string]any{"prompt": "p"})
	return c, &relaycommon.RelayInfo{UserId: 1, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
}

func TestRelayTaskSubmitMapsBeforeValidateWhenOriginSet(t *testing.T) {
	const mapping = `{"alias-model":"mid-model","mid-model":"declared-model"}`

	c, info := newTaskSubmitContext(t, "alias-model", mapping)
	pinMappingOrderPlugin(t, c, mappingOrderSubmitPlugin)
	info.OriginModelName = "alias-model"

	_, taskErr := RelayTaskSubmit(c, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, "model_price_error", taskErr.Code)
	assert.Equal(t, "alias-model", info.OriginModelName)
	assert.Equal(t, "declared-model", info.UpstreamModelName)
	assert.True(t, info.IsModelMapped)
}

func TestRelayTaskSubmitDeclaredNameWithoutMappingIsUnchanged(t *testing.T) {
	c, info := newTaskSubmitContext(t, "declared-model", "")
	pinMappingOrderPlugin(t, c, mappingOrderSubmitPlugin)
	info.OriginModelName = "declared-model"

	_, taskErr := RelayTaskSubmit(c, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, "model_price_error", taskErr.Code)
	assert.Equal(t, "declared-model", info.OriginModelName)
	assert.Equal(t, "declared-model", info.UpstreamModelName)
	assert.False(t, info.IsModelMapped)
}

func TestRelayTaskSubmitDoesNotApplyMappingTwice(t *testing.T) {
	c, info := newTaskSubmitContext(t, "alias-model", `{"alias-model":"declared-model"}`)
	pinMappingOrderPlugin(t, c, mappingOrderRewritePlugin)
	info.OriginModelName = "alias-model"

	_, taskErr := RelayTaskSubmit(c, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, "model_price_error", taskErr.Code)
	assert.Equal(t, "rewritten", info.UpstreamModelName, "late mapping would overwrite rewriteModel with the chain tail")
	assert.Equal(t, "alias-model", info.OriginModelName)
}

func TestRelayTaskSubmitEmptyOriginKeepsLateMapping(t *testing.T) {
	plugin, err := pluginruntime.NewRegistry().Register(mappingOrderSubmitPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	synthesized := service.CoverTaskActionToModelName(constant.TaskPlatform(plugin.Meta.Key), "text_to_video")
	c, info := newTaskSubmitContext(t, "pre-validate-upstream",
		`{"pre-validate-upstream":"should-not-apply-early","`+synthesized+`":"legacy-tail"}`)
	c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Plugin: plugin})
	info.OriginModelName = ""

	_, taskErr := RelayTaskSubmit(c, info)
	require.NotNil(t, taskErr)
	assert.Equal(t, "model_price_error", taskErr.Code)
	assert.Equal(t, synthesized, info.OriginModelName)
	assert.Equal(t, "legacy-tail", info.UpstreamModelName)
	assert.True(t, info.IsModelMapped)
}

const billingFallbackPlugin = `
export const meta = {apiVersion:1,key:"bill-fallback",name:"Bill Fallback",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl+"/submit", method:"POST", body:{upstreamModel: ctx.upstreamModel, model: ctx.model}, action:"text_to_video"};
}
export function parseSubmitResponse(){return {taskId:"1"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`

func saveBillingConfig(t *testing.T) {
	t.Helper()
	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		saved[key] = value
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
	})
}

func TestRelayTaskSubmitAliasBillingIdentityAndExprFallback(t *testing.T) {
	const mapping = `{"alias-model":"declared-model"}`
	const aliasExpr = `tier("alias", 2)`
	const tailExpr = `tier("tail", 3)`
	const legacyExpr = `tier("legacy", u("old_units") * 2)`

	tests := []struct {
		name       string
		modes      map[string]string
		exprs      map[string]string
		wantTiered bool
		wantExpr   string
		source     string
	}{
		{
			name:       "alias own tiered wins",
			modes:      map[string]string{"alias-model": "tiered_expr", "declared-model": "tiered_expr"},
			exprs:      map[string]string{"alias-model": aliasExpr, "declared-model": tailExpr},
			wantTiered: true,
			wantExpr:   aliasExpr,
		},
		{
			name:       "fallback uses tail expr",
			modes:      map[string]string{"declared-model": "tiered_expr"},
			exprs:      map[string]string{"declared-model": tailExpr},
			wantTiered: true,
			wantExpr:   tailExpr,
		},
		{
			name:       "stored expression keeps running after schema narrows",
			modes:      map[string]string{"declared-model": "tiered_expr"},
			exprs:      map[string]string{"declared-model": legacyExpr},
			wantTiered: true,
			wantExpr:   legacyExpr,
			source: strings.Replace(billingFallbackPlugin, `fetchMode:"per_task"`, `fetchMode:"per_task", usageSchema:{old_units:{type:"number",unit:"count"}}, usageProfiles:[{models:["declared-model"],schema:{seconds:{type:"number",unit:"second"}}}]`, 1) + `
export function extractUsage(){return {old_units:2};}
`,
		},
		{
			name:       "neither tiered uses ordinary pricing",
			wantTiered: false,
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			saveBillingConfig(t)
			if len(testCase.modes) > 0 {
				modeJSON, marshalErr := common.Marshal(testCase.modes)
				require.NoError(t, marshalErr)
				exprJSON, marshalErr := common.Marshal(testCase.exprs)
				require.NoError(t, marshalErr)
				require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
					"billing_setting.billing_mode": string(modeJSON),
					"billing_setting.billing_expr": string(exprJSON),
				}))
				if testCase.wantExpr == aliasExpr {
					require.Equal(t, billing_setting.BillingModeTieredExpr, billing_setting.GetBillingMode("alias-model"))
				} else {
					require.Equal(t, billing_setting.BillingModeRatio, billing_setting.GetBillingMode("alias-model"))
					require.Equal(t, billing_setting.BillingModeTieredExpr, billing_setting.GetBillingMode("declared-model"))
				}
			}

			c, info := newTaskSubmitContext(t, "alias-model", mapping)
			c.Set("group", "default")
			info.UserGroup = "default"
			info.UsingGroup = "default"
			source := testCase.source
			if source == "" {
				source = billingFallbackPlugin
			}
			pinMappingOrderPlugin(t, c, source)
			info.OriginModelName = "alias-model"

			_, taskErr := RelayTaskSubmit(c, info)
			require.NotNil(t, taskErr)
			assert.Equal(t, "alias-model", info.OriginModelName)
			assert.Equal(t, "declared-model", info.UpstreamModelName)
			assert.True(t, info.IsModelMapped)

			task := model.InitTask(constant.TaskPlatform("bill-fallback"), info)
			assert.Equal(t, "alias-model", task.Properties.OriginModelName)
			assert.Equal(t, "declared-model", task.Properties.UpstreamModelName)

			if testCase.wantTiered {
				require.NotNil(t, info.TieredBillingSnapshot, "submission error: %+v", taskErr)
				assert.Equal(t, "alias-model", info.TieredBillingSnapshot.ModelName)
				assert.Equal(t, testCase.wantExpr, info.TieredBillingSnapshot.ExprString)
				assert.Equal(t, billingexpr.ExprHashString(testCase.wantExpr), info.TieredBillingSnapshot.ExprHash)
				assert.NotEqual(t, "model_price_error", taskErr.Code)
				if testCase.wantExpr == legacyExpr {
					assert.Equal(t, 4*common.QuotaPerUnit, info.TieredBillingSnapshot.EstimatedQuotaBeforeGroup)
				}
			} else {
				assert.Nil(t, info.TieredBillingSnapshot)
				assert.Equal(t, "model_price_error", taskErr.Code)
			}
		})
	}
}

func TestSharedTaskBillingExpressionSelectionAndFrozenSettlement(t *testing.T) {
	const baseExpr = `tier("base", u("seconds") * 2)`
	const alphaExpr = `tier("alpha", u("seconds") * 3)`
	const betaExpr = `tier("beta", u("credits") * 5)`
	const aliasExpr = `tier("alias", u("credits") * 7)`
	for _, tc := range []struct {
		name, plugin, model, mapping, modelExpr, mode, wantExpr string
		variants                                                map[string]string
		wantPriceError, profiled                                bool
	}{
		{name: "executing plugin override", plugin: "billing-beta", model: "declared-model", modelExpr: baseExpr, mode: "tiered_expr", variants: map[string]string{"billing-alpha::declared-model": alphaExpr, "billing-beta::declared-model": betaExpr}, wantExpr: betaExpr},
		{name: "override ignores model mode", plugin: "billing-beta", model: "declared-model", modelExpr: baseExpr, mode: "ratio", variants: map[string]string{"billing-beta::declared-model": betaExpr}, wantExpr: betaExpr},
		{name: "model expression fallback", plugin: "billing-alpha", model: "declared-model", modelExpr: baseExpr, mode: "tiered_expr", wantExpr: baseExpr},
		{name: "alias override precedes mapped override", plugin: "billing-beta", model: "alias-model", mapping: `{"alias-model":"declared-model"}`, modelExpr: baseExpr, mode: "tiered_expr", variants: map[string]string{"billing-beta::declared-model": betaExpr, "billing-beta::alias-model": aliasExpr}, wantExpr: aliasExpr},
		{name: "mapped override precedes model fallback", plugin: "billing-beta", model: "alias-model", mapping: `{"alias-model":"declared-model"}`, modelExpr: baseExpr, mode: "tiered_expr", variants: map[string]string{"billing-beta::declared-model": betaExpr}, wantExpr: betaExpr},
		{name: "unconfigured plugin cannot use another schema", plugin: "billing-beta", model: "declared-model", modelExpr: baseExpr, mode: "tiered_expr", wantPriceError: true},
		{name: "missing usage in skipped branch remains incompatible", plugin: "billing-beta", model: "declared-model", modelExpr: `true ? tier("free", 0) : tier("missing", u("seconds"))`, mode: "tiered_expr", wantPriceError: true},
		{name: "fixed pricing mixed with a usage meter is still rejected", plugin: "billing-beta", model: "declared-model", variants: map[string]string{"billing-beta::declared-model": `u("credits") > 0 ? tier("paid", fixed(1)) : tier("free", fixed(0))`}, wantPriceError: true},
		{name: "request scoped fixed pricing remains accepted", plugin: "billing-beta", model: "declared-model", variants: map[string]string{"billing-beta::declared-model": `tier("fixed", fixed(1))`}, wantExpr: `tier("fixed", fixed(1))`},
		{name: "endpoint mapping keeps the declared profile", plugin: "billing-beta", model: "declared-model", mapping: `{"declared-model":"ep-endpoint"}`, modelExpr: baseExpr, mode: "tiered_expr", variants: map[string]string{"billing-beta::declared-model": betaExpr}, wantExpr: betaExpr, profiled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saveBillingConfig(t)
			registry := pluginruntime.NewRegistry()
			for _, spec := range []struct{ key, field, unit string }{{"billing-alpha", "seconds", "second"}, {"billing-beta", "credits", "credit"}} {
				source := strings.ReplaceAll(billingFallbackPlugin, "bill-fallback", spec.key)
				schema := `usageSchema:{` + spec.field + `:{type:"number",unit:"` + spec.unit + `"}}`
				if tc.profiled && spec.key == "billing-beta" {
					// The endpoint ID is undeclared, so only the declared model's profile carries this schema.
					schema = `usageSchema:{seconds:{type:"number",unit:"second"}},usageProfiles:[{models:["declared-model"],schema:{` + spec.field + `:{type:"number",unit:"` + spec.unit + `"}}}]`
				}
				source = strings.Replace(source, `fetchMode:"per_task"`, `fetchMode:"per_task",`+schema, 1)
				source += `export function extractUsage(){return {` + spec.field + `:2};}`
				_, err := registry.Register(source, pluginruntime.Options{})
				require.NoError(t, err)
			}
			variants := tc.variants
			if variants == nil {
				variants = map[string]string{}
			}
			rawVariants, err := common.Marshal(variants)
			require.NoError(t, err)
			modes, err := common.Marshal(map[string]string{"declared-model": tc.mode})
			require.NoError(t, err)
			expressions, err := common.Marshal(map[string]string{"declared-model": tc.modelExpr})
			require.NoError(t, err)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				billing_setting.PluginBillingExprOption: string(rawVariants), "billing_setting.billing_mode": string(modes), "billing_setting.billing_expr": string(expressions),
			}))
			c, info := newTaskSubmitContext(t, tc.model, tc.mapping)
			c.Set("group", "default")
			c.Set("task_plugin_key", tc.plugin)
			info.UserGroup = "default"
			info.UsingGroup = "default"
			info.OriginModelName = tc.model
			plugin, ok := registry.Generation().Get(tc.plugin)
			require.True(t, ok)
			c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Generation: registry.Generation(), Plugin: plugin})
			_, taskErr := RelayTaskSubmit(c, info)
			require.NotNil(t, taskErr) // This fixture stops at reservation, before upstream submission.
			if tc.wantPriceError {
				assert.Equal(t, "model_price_error", taskErr.Code)
				assert.Nil(t, info.TieredBillingSnapshot)
				return
			}
			require.NotNil(t, info.TieredBillingSnapshot, "submission error: %+v", taskErr)
			assert.Equal(t, tc.wantExpr, info.TieredBillingSnapshot.ExprString)
			assert.NotEqual(t, "model_price_error", taskErr.Code)
			if billingexpr.IsRequestScopedFixedPricing(tc.wantExpr) {
				assert.False(t, info.TieredBillingSnapshot.TaskUsageBilling)
				assert.Empty(t, info.TieredBillingSnapshot.UsageFacts)
				assert.Equal(t, common.QuotaRound(common.QuotaPerUnit), info.TieredBillingSnapshot.EstimatedQuotaAfterGroup)
				return
			}
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: `{}`, "billing_setting.billing_expr": `{}`}))
			field := "seconds"
			if tc.plugin == "billing-beta" {
				field = "credits"
			}
			result, usage, err := service.EvaluateTaskCompletionUsage(info.TieredBillingSnapshot, map[string]any{field: float64(4)})
			require.NoError(t, err)
			assert.Equal(t, float64(4), usage[field])
			assert.Equal(t, float64(2), info.TieredBillingSnapshot.UsageFacts[field])
			assert.Equal(t, 2*info.TieredBillingSnapshot.EstimatedQuotaAfterGroup, result.ActualQuotaAfterGroup)
			assert.Equal(t, tc.wantExpr, info.TieredBillingSnapshot.ExprString)
		})
	}
}

func TestRelayTaskSubmitAdmitsRequestScopedFixedPricing(t *testing.T) {
	for _, tc := range []struct {
		name      string
		expr      string
		body      string
		wantQuota int
	}{
		{
			name:      "per-task fixed price",
			expr:      `tier("request", fixed(0.5))`,
			wantQuota: common.QuotaRound(0.5 * common.QuotaPerUnit),
		},
		{
			name:      "per-image fixed price scales with the requested quantity",
			expr:      `tier("image", fixed(0.25)) * image_count`,
			body:      `{"model":"declared-model","n":2}`,
			wantQuota: common.QuotaRound(0.25 * common.QuotaPerUnit * 2),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saveBillingConfig(t)
			c, info := newTaskSubmitContext(t, "declared-model", "")
			if tc.body != "" {
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(tc.body))
				c.Request.Header.Set("Content-Type", "application/json")
			}
			c.Set("group", "default")
			c.Set("task_plugin_key", "billing-beta")
			info.UserGroup = "default"
			info.UsingGroup = "default"
			info.OriginModelName = "declared-model"
			registry := pluginruntime.NewRegistry()
			source := strings.ReplaceAll(billingFallbackPlugin, "bill-fallback", "billing-beta")
			plugin, err := registry.Register(source, pluginruntime.Options{})
			require.NoError(t, err)
			c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Generation: registry.Generation(), Plugin: plugin})
			expressions, err := common.Marshal(map[string]string{"declared-model": tc.expr})
			require.NoError(t, err)
			modes, err := common.Marshal(map[string]string{"declared-model": "tiered_expr"})
			require.NoError(t, err)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_mode": string(modes),
				"billing_setting.billing_expr": string(expressions),
			}))
			_, taskErr := RelayTaskSubmit(c, info)
			require.NotNil(t, taskErr)
			assert.NotEqual(t, "model_price_error", taskErr.Code, "submission error: %+v", taskErr)
			snap := info.TieredBillingSnapshot
			require.NotNil(t, snap)
			assert.Equal(t, tc.expr, snap.ExprString)
			assert.False(t, snap.TaskUsageBilling)
			assert.Empty(t, snap.UsageFacts)
			assert.Equal(t, tc.wantQuota, snap.EstimatedQuotaAfterGroup)
			assert.Equal(t, tc.wantQuota, info.PriceData.Quota)
		})
	}
}

// Issue #7478: task APIs answer 201 Created or 202 Accepted on submission.
// Every 2xx must reach parseSubmitResponse; only other statuses are upstream
// failures that keep the upstream status and body.
func TestRelayTaskSubmitAcceptsAnySuccessfulUpstreamStatus(t *testing.T) {
	service.InitHttpClient()
	const source = `
export const meta = {apiVersion:1,key:"status-echo",name:"Status Echo",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) { return {url: ctx.baseUrl+"/submit", method:"POST", body:{model: ctx.model}, action:"text_to_video"}; }
export function parseSubmitResponse(ctx, response) { return {taskId: response.body.id, taskData: {status: response.statusCode}}; }
export function buildQueryRequest(ctx) { return {url: ctx.baseUrl+"/query"}; }
export function parseTaskResult() { return {status:"SUCCESS"}; }
`
	for _, tc := range []struct {
		status   int
		wantCode string
	}{
		{status: http.StatusOK},
		{status: http.StatusCreated},
		{status: http.StatusAccepted},
		{status: http.StatusBadRequest, wantCode: "fail_to_fetch_task"},
		{status: http.StatusBadGateway, wantCode: "fail_to_fetch_task"},
	} {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			saveBillingConfig(t)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_mode": `{"declared-model":"tiered_expr"}`,
				"billing_setting.billing_expr": `{"declared-model":"tier(\"flat\", 3)"}`,
			}))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"id":"job-42","message":"upstream body"}`))
			}))
			defer server.Close()

			c, info := newTaskSubmitContext(t, "declared-model", "")
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
			c.Set("group", "default")
			info.UserGroup, info.UsingGroup = "default", "default"
			info.OriginModelName = "declared-model"
			// An existing reservation skips pre-consume so the fixture reaches the upstream call.
			info.Billing = &imageReservation{limit: 1 << 30}
			pinMappingOrderPlugin(t, c, source)

			result, taskErr := RelayTaskSubmit(c, info)
			if tc.wantCode != "" {
				require.NotNil(t, taskErr)
				assert.Equal(t, tc.wantCode, taskErr.Code)
				assert.Equal(t, tc.status, taskErr.StatusCode)
				assert.Contains(t, taskErr.Message, "upstream body")
				assert.Nil(t, result)
				return
			}
			require.Nil(t, taskErr, "submission error: %+v", taskErr)
			require.NotNil(t, result)
			assert.Equal(t, "job-42", result.UpstreamTaskID)
			assert.JSONEq(t, `{"status":`+strconv.Itoa(tc.status)+`}`, string(result.TaskData))
		})
	}
}

func TestRelayTaskSubmitDeterministicRejectionMarksNoTaskCreated(t *testing.T) {
	service.InitHttpClient()
	const source = `
export const meta = {apiVersion:1,key:"status-rejection",name:"Status Rejection",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) { return {url: ctx.baseUrl+"/submit", method:"POST", body:{model: ctx.model}, action:"text_to_video"}; }
export function parseSubmitResponse(ctx, response) { return {taskId: response.body.id}; }
export function buildQueryRequest(ctx) { return {url: ctx.baseUrl+"/query"}; }
export function parseTaskResult() { return {status:"SUCCESS"}; }
`

	for _, tc := range []struct {
		status            int
		wantNoTaskCreated bool
	}{
		{status: http.StatusBadRequest, wantNoTaskCreated: true},
		{status: http.StatusUnauthorized, wantNoTaskCreated: true},
		{status: http.StatusPaymentRequired, wantNoTaskCreated: true},
		{status: http.StatusForbidden, wantNoTaskCreated: true},
		{status: http.StatusNotFound, wantNoTaskCreated: true},
		{status: http.StatusMethodNotAllowed, wantNoTaskCreated: true},
		{status: http.StatusRequestEntityTooLarge, wantNoTaskCreated: true},
		{status: http.StatusUnsupportedMediaType, wantNoTaskCreated: true},
		{status: http.StatusUnprocessableEntity, wantNoTaskCreated: true},
		{status: http.StatusTooManyRequests, wantNoTaskCreated: true},
		{status: http.StatusRequestTimeout, wantNoTaskCreated: false},
		{status: http.StatusConflict, wantNoTaskCreated: false},
		{status: http.StatusInternalServerError, wantNoTaskCreated: false},
		{status: http.StatusBadGateway, wantNoTaskCreated: false},
		{status: http.StatusServiceUnavailable, wantNoTaskCreated: false},
		{status: http.StatusGatewayTimeout, wantNoTaskCreated: false},
	} {
		t.Run(strconv.Itoa(tc.status), func(t *testing.T) {
			saveBillingConfig(t)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_mode": `{"declared-model":"tiered_expr"}`,
				"billing_setting.billing_expr": `{"declared-model":"tier(\"flat\", 3)"}`,
			}))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":{"message":"upstream rejected"}}`))
			}))
			defer server.Close()

			c, info := newTaskSubmitContext(t, "declared-model", "")
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
			c.Set("group", "default")
			info.UserGroup, info.UsingGroup = "default", "default"
			info.OriginModelName = "declared-model"
			info.Billing = &imageReservation{limit: 1 << 30}
			pinMappingOrderPlugin(t, c, source)

			result, taskErr := RelayTaskSubmit(c, info)
			assert.Nil(t, result)
			require.NotNil(t, taskErr)
			assert.Equal(t, "fail_to_fetch_task", taskErr.Code)
			assert.Equal(t, tc.status, taskErr.StatusCode)
			assert.Equal(t, tc.wantNoTaskCreated, taskErr.NoTaskCreated)
		})
	}
}

func TestStandardImageGroupRejectsUnreviewedInputsAndAdaptorsBeforePluginAndReservation(t *testing.T) {
	for name, extra := range map[string]string{
		"multiple images":   `,"n":2`,
		"high quality":      `,"quality":"high"`,
		"metadata override": `,"metadata":{"quality":"high"}`,
		"raw parameters":    `,"parameters":{"n":2}`,
		"unreviewed plugin": `,"n":1,"quality":"medium"`,
		"empty origin":      `,"n":1,"quality":"medium"`,
	} {
		t.Run(name, func(t *testing.T) {
			c, info := newTaskSubmitContext(t, "gpt-image-2.5", `{"gpt-image-2.5":"gpt-image-2.5-flare"}`)
			// The explicit plugin fixture proves validation precedes its submit hook.
			c.Set("original_model", "")
			pinMappingOrderPlugin(t, c, mappingOrderSubmitPlugin)
			info.OriginModelName, info.UsingGroup = "gpt-image-2.5", "gpt-image-2.5-economy"
			if name == "empty origin" {
				info.OriginModelName = ""
				common.SetContextKey(c, constant.ContextKeyOriginalModel, "gpt-image-2.5")
				c.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{})
			}
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(`{"model":"gpt-image-2.5","prompt":"a person","size":"16:9"`+extra+`}`))
			c.Request.Header.Set("Content-Type", "application/json")
			result, taskErr := RelayTaskSubmit(c, info)
			assert.Nil(t, result)
			require.NotNil(t, taskErr)
			assert.Equal(t, "invalid_request", taskErr.Code)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			assert.False(t, taskErr.NoRetry, "invalid input must not claim that a supplier accepted a task")
			assert.False(t, taskErr.NoTaskCreated)
			assert.Empty(t, c.GetString("task_action"), "the plugin submit hook must not run")
			var user model.User
			require.NoError(t, model.DB.First(&user, 1).Error)
			assert.Equal(t, 100000, user.Quota)
			assert.Zero(t, user.UsedQuota)
		})
	}
}

func TestTaskModel2DtoRecreateStage(t *testing.T) {
	base := model.Task{
		TaskID: "recreate-stage",
		Action: "influencer_motion",
		Properties: model.Properties{
			Input: `{"mode":"recreate","video_url":"https://cdn.example.com/reference.mp4"}`,
		},
	}
	cases := []struct {
		status model.TaskStatus
		want   string
	}{
		{model.TaskStatusWaiting, "analyzing"},
		{model.TaskStatusClaimed, "analyzing"},
		{model.TaskStatusDispatching, "generating"},
		{model.TaskStatusSubmitted, "generating"},
		{model.TaskStatusInProgress, "generating"},
		{model.TaskStatusSuccess, ""},
		{model.TaskStatusFailure, ""},
	}
	for _, tc := range cases {
		t.Run(string(tc.status), func(t *testing.T) {
			task := base
			task.Status = tc.status
			assert.Equal(t, tc.want, TaskModel2Dto(&task).Stage)
		})
	}

	legacy := base
	legacy.Status = model.TaskStatusClaimed
	legacy.Properties.Input = `{"mode":"recreate","prompt":"compiled CLI prompt","duration_sec":4}`
	assert.Empty(t, TaskModel2Dto(&legacy).Stage, "the legacy CLI path has no worker analysis phase")
}

func TestRelayTaskSubmitRejectsUnconfiguredAndLegacyOnlyModels(t *testing.T) {
	savedPrices := ratio_setting.ModelPrice2JSONString()
	savedRatios := ratio_setting.ModelRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(savedPrices))
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(savedRatios))
	})

	for _, tc := range []struct {
		name        string
		legacyPrice string
		legacyRatio string
	}{
		{name: "unconfigured model"},
		{name: "legacy model price only", legacyPrice: `{"declared-model":0.25}`},
		{name: "legacy model ratio only", legacyRatio: `{"declared-model":15}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saveBillingConfig(t)
			require.NoError(t, ratio_setting.UpdateModelPriceByJSONString("{}"))
			require.NoError(t, ratio_setting.UpdateModelRatioByJSONString("{}"))
			if tc.legacyPrice != "" {
				require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(tc.legacyPrice))
			}
			if tc.legacyRatio != "" {
				require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(tc.legacyRatio))
			}
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_mode":          `{}`,
				"billing_setting.billing_expr":          `{}`,
				billing_setting.PluginBillingExprOption: `{}`,
				"group_ratio_setting.group_ratio":       `{"default":1}`,
			}))

			c, info := newTaskSubmitContext(t, "declared-model", "")
			c.Set("group", "default")
			info.UserGroup = "default"
			info.UsingGroup = "default"
			info.OriginModelName = "declared-model"
			pinMappingOrderPlugin(t, c, billingFallbackPlugin)

			result, taskErr := RelayTaskSubmit(c, info)
			assert.Nil(t, result)
			require.NotNil(t, taskErr)
			assert.Equal(t, "model_price_error", taskErr.Code)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			assert.Nil(t, info.TieredBillingSnapshot)
			assert.Zero(t, info.PriceData.Quota)
		})
	}
}

func TestPrepareTaskSubmissionPriceNonFiniteAndClampedFreeGuard(t *testing.T) {
	require.NoError(t, i18n.Init())
	previousEnableFree := operation_setting.GetQuotaSetting().EnableFreeModelPreConsume
	operation_setting.GetQuotaSetting().EnableFreeModelPreConsume = false
	t.Cleanup(func() {
		operation_setting.GetQuotaSetting().EnableFreeModelPreConsume = previousEnableFree
	})

	cases := []struct {
		name         string
		expr         string
		groupRatio   string
		wantErr      bool
		wantClamp    bool
		wantFree     bool
		wantQuotaVal int
	}{
		{
			name:       "inf cost rejected under zero group ratio",
			expr:       `tier("overflow", 1e308 * 10)`,
			groupRatio: `{"default":0}`,
			wantErr:    true,
		},
		{
			name:       "nan division rejected",
			expr:       `tier("nan", 0 / 0)`,
			groupRatio: `{"default":1}`,
			wantErr:    true,
		},
		{
			name:       "negative result rejected",
			expr:       `tier("neg", -1)`,
			groupRatio: `{"default":1}`,
			wantErr:    true,
		},
		{
			name:         "beforeGroup overflow into NaN clamp never sets FreeModel",
			expr:         `tier("huge", 1e308)`,
			groupRatio:   `{"default":0}`,
			wantErr:      false,
			wantClamp:    true,
			wantFree:     false,
			wantQuotaVal: 0,
		},
		{
			name:         "overflow clamp caps quota and never sets FreeModel",
			expr:         `tier("huge-overflow", 1e308)`,
			groupRatio:   `{"default":1}`,
			wantErr:      false,
			wantClamp:    true,
			wantFree:     false,
			wantQuotaVal: common.MaxQuota,
		},
		{
			name:         "valid zero cost marks FreeModel",
			expr:         `tier("free-cost", 0)`,
			groupRatio:   `{"default":1}`,
			wantErr:      false,
			wantClamp:    false,
			wantFree:     true,
			wantQuotaVal: 0,
		},
		{
			name:         "valid zero group ratio marks FreeModel",
			expr:         `tier("free-group", 1)`,
			groupRatio:   `{"default":0}`,
			wantErr:      false,
			wantClamp:    false,
			wantFree:     true,
			wantQuotaVal: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			saveBillingConfig(t)
			exprJSON, err := common.Marshal(map[string]string{"declared-model": tc.expr})
			require.NoError(t, err)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_mode":          `{"declared-model":"tiered_expr"}`,
				"billing_setting.billing_expr":          string(exprJSON),
				billing_setting.PluginBillingExprOption: `{}`,
				"group_ratio_setting.group_ratio":       tc.groupRatio,
			}))

			c, info := newTaskSubmitContext(t, "declared-model", "")
			c.Set("group", "default")
			info.UserGroup = "default"
			info.UsingGroup = "default"
			info.OriginModelName = "declared-model"
			pinMappingOrderPlugin(t, c, billingFallbackPlugin)

			_, _, taskErr := prepareTaskSubmissionPrice(c, info, false, false)
			if tc.wantErr {
				require.NotNil(t, taskErr)
				assert.Equal(t, "model_price_error", taskErr.Code)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
				assert.Nil(t, info.TieredBillingSnapshot)
				assert.False(t, info.PriceData.FreeModel)
				return
			}

			require.Nil(t, taskErr)
			require.NotNil(t, info.TieredBillingSnapshot)
			if tc.wantClamp {
				assert.NotNil(t, info.QuotaClamp)
			} else {
				assert.Nil(t, info.QuotaClamp)
			}
			assert.Equal(t, tc.wantFree, info.PriceData.FreeModel)
			assert.Equal(t, tc.wantQuotaVal, info.PriceData.Quota)
		})
	}
}

func TestRelayTaskSubmitUpstreamErrorClassificationAndHTMLSanitization(t *testing.T) {
	service.InitHttpClient()
	const source = `
export const meta = {apiVersion:1,key:"err-probe",name:"Error Probe",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};
export const native = {decode(ctx) { return {kind:"submit", model:"declared-model", requestBody:ctx.body.value}; }, created() { return {}; }, error(ctx, error) { return {message:error.message, upstream:error.upstream}; }};
export function buildSubmitRequest(ctx) { return {url: ctx.baseUrl+"/submit", method:"POST", body:{model: ctx.model}, action:"text_to_video"}; }
export function parseSubmitResponse(ctx, response) { return {taskId: response.body.id}; }
export function buildQueryRequest(ctx) { return {url: ctx.baseUrl+"/query"}; }
export function parseTaskResult() { return {status:"SUCCESS"}; }
`

	for _, tc := range []struct {
		name            string
		status          int
		contentType     string
		body            string
		wantMessage     string
		forbidSubstring string
		structured      bool
		retryAfter      []string
		wantProjection  *dto.TaskUpstreamError
	}{
		{
			name:            "html 502 gateway page is sanitized",
			status:          http.StatusBadGateway,
			contentType:     "text/html; charset=utf-8",
			body:            "<html><head><title>502 Bad Gateway</title></head><body>edge html</body></html>",
			wantMessage:     "upstream gateway error (HTTP 502 Bad Gateway)",
			forbidSubstring: "<html",
		},
		{
			name:        "empty 503 body gets concise gateway message",
			status:      http.StatusServiceUnavailable,
			contentType: "application/json",
			body:        "   \n",
			wantMessage: "upstream gateway error (HTTP 503 Service Unavailable)",
		},
		{
			name:            "oversized doctype html 502 is bounded and sanitized",
			status:          http.StatusBadGateway,
			contentType:     "text/plain",
			body:            "<!DOCTYPE html><html><body>" + strings.Repeat("x", maxTaskErrorBodyBytes*2) + "</body></html>",
			wantMessage:     "upstream gateway error (HTTP 502 Bad Gateway)",
			forbidSubstring: "<!DOCTYPE",
		},
		{
			name:        "json 502 body stays intact",
			status:      http.StatusBadGateway,
			contentType: "application/json",
			body:        `{"error":"upstream json failure"}`,
			wantMessage: `{"error":"upstream json failure"}`,
		},
		{
			name:        "plain text 500 body stays intact",
			status:      http.StatusInternalServerError,
			contentType: "text/plain",
			body:        "upstream database down",
			wantMessage: "upstream database down",
		},
		{
			name:   "structured 422 exposes a permitted code and canonical delay",
			status: http.StatusUnprocessableEntity, structured: true, retryAfter: []string{"0007"},
			body:        `{"error":{"code":"invalid_value","message":"private upstream detail"}}`,
			wantMessage: "task submission returned HTTP 422", forbidSubstring: "private upstream detail",
			wantProjection: &dto.TaskUpstreamError{Status: 422, Code: "invalid_value", RetryAfter: "7"},
		},
		{
			name:   "structured 400 exposes numeric code and canonical date",
			status: http.StatusBadRequest, structured: true,
			retryAfter: []string{"Sunday, 06-Nov-94 08:49:37 GMT"},
			body:       `{"code":-123}`, wantMessage: "task submission returned HTTP 400",
			wantProjection: &dto.TaskUpstreamError{Status: 400, Code: int32(-123), RetryAfter: "Sun, 06 Nov 1994 08:49:37 GMT"},
		},
		{
			name:   "structured 400 drops free-form code and repeated header",
			status: http.StatusBadRequest, structured: true, retryAfter: []string{"1", "2"},
			body:        `{"code":"private upstream detail"}`,
			wantMessage: "task submission returned HTTP 400", forbidSubstring: "private upstream detail",
			wantProjection: &dto.TaskUpstreamError{Status: 400},
		},
		{
			name:   "structured 400 ignores valid prefix of oversized response",
			status: http.StatusBadRequest, structured: true,
			body:           `{"code":"invalid_value"}` + strings.Repeat(" ", maxTaskErrorBodyBytes),
			wantMessage:    "task submission returned HTTP 400",
			wantProjection: &dto.TaskUpstreamError{Status: 400},
		},
		{
			name:   "structured 429 ignores body and accepts delay",
			status: http.StatusTooManyRequests, structured: true, retryAfter: []string{"8"},
			body:        `{"code":"invalid_value","message":"private upstream detail"}`,
			wantMessage: "task submission returned HTTP 429", forbidSubstring: "private upstream detail",
			wantProjection: &dto.TaskUpstreamError{Status: 429, RetryAfter: "8"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saveBillingConfig(t)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_mode": `{"declared-model":"tiered_expr"}`,
				"billing_setting.billing_expr": `{"declared-model":"tier(\"flat\", 3)"}`,
			}))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				for _, value := range tc.retryAfter {
					w.Header().Add("Retry-After", value)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			c, info := newTaskSubmitContext(t, "declared-model", "")
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
			c.Set("group", "default")
			info.UserGroup, info.UsingGroup = "default", "default"
			info.OriginModelName = "declared-model"
			info.Billing = &imageReservation{limit: 1 << 30}
			if tc.structured {
				declaringSource := strings.Replace(source, `fetchMode:"per_task"`, `fetchMode:"per_task",routes:[{method:"POST",path:"/vendor/submit",type:"submit",decode:"decode",render:"created",upstreamError:"structured"}]`, 1)
				plugin, err := pluginruntime.NewRegistry().Register(declaringSource, pluginruntime.Options{})
				require.NoError(t, err)
				c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Plugin: plugin})
				c.Set(pluginruntime.ContextKeyPinnedRoute, pluginruntime.PinnedRoute{Plugin: plugin, Route: plugin.Meta.Routes[0]})
			} else {
				pinMappingOrderPlugin(t, c, source)
			}

			result, taskErr := RelayTaskSubmit(c, info)
			assert.Nil(t, result)
			require.NotNil(t, taskErr)
			assert.Equal(t, "fail_to_fetch_task", taskErr.Code)
			assert.Equal(t, tc.status, taskErr.StatusCode)
			assert.Equal(t, tc.wantMessage, taskErr.Message)
			assert.Equal(t, tc.wantProjection, taskErr.Upstream)
			if tc.structured {
				assert.True(t, taskErr.NoTaskCreated)
				assert.EqualError(t, taskErr.Error, tc.wantMessage)
			}
			if tc.forbidSubstring != "" {
				assert.NotContains(t, taskErr.Message, tc.forbidSubstring)
			}
		})
	}

	t.Run("sent upstream timeout maps to 504 with NoTaskCreated false", func(t *testing.T) {
		saveBillingConfig(t)
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"billing_setting.billing_mode": `{"declared-model":"tiered_expr"}`,
			"billing_setting.billing_expr": `{"declared-model":"tier(\"flat\", 3)"}`,
		}))
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		c, info := newTaskSubmitContext(t, "declared-model", "")
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
		c.Set("group", "default")
		info.UserGroup, info.UsingGroup = "default", "default"
		info.OriginModelName = "declared-model"
		info.Billing = &imageReservation{limit: 1 << 30}
		info.BeforeTaskSend = func(constant.TaskPlatform) error {
			expiredCtx, cancel := context.WithDeadline(c.Request.Context(), time.Now().Add(-time.Second))
			t.Cleanup(cancel)
			c.Request = c.Request.WithContext(expiredCtx)
			return nil
		}
		pinMappingOrderPlugin(t, c, source)

		result, taskErr := RelayTaskSubmit(c, info)
		assert.Nil(t, result)
		require.NotNil(t, taskErr)
		assert.Equal(t, "do_request_failed", taskErr.Code)
		assert.Equal(t, http.StatusGatewayTimeout, taskErr.StatusCode)
		assert.False(t, taskErr.NoTaskCreated)
		assert.NotContains(t, taskErr.Message, server.URL)
	})

	t.Run("pre-send TaskRequestNotSentError preserves 500 and NoTaskCreated true", func(t *testing.T) {
		saveBillingConfig(t)
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"billing_setting.billing_mode": `{"declared-model":"tiered_expr"}`,
			"billing_setting.billing_expr": `{"declared-model":"tier(\"flat\", 3)"}`,
		}))
		c, info := newTaskSubmitContext(t, "declared-model", "")
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, "https://provider.example")
		c.Set("group", "default")
		info.UserGroup, info.UsingGroup = "default", "default"
		info.OriginModelName = "declared-model"
		info.Billing = &imageReservation{limit: 1 << 30}
		pinMappingOrderPlugin(t, c, source)
		info.BeforeTaskSend = func(constant.TaskPlatform) error {
			info.ChannelBaseUrl = "https://other.example"
			return nil
		}

		result, taskErr := RelayTaskSubmit(c, info)
		assert.Nil(t, result)
		require.NotNil(t, taskErr)
		assert.Equal(t, "do_request_failed", taskErr.Code)
		assert.Equal(t, http.StatusInternalServerError, taskErr.StatusCode)
		assert.True(t, taskErr.NoTaskCreated)
	})
}

func TestExtractUpstreamTaskErrorCode(t *testing.T) {
	assert.Equal(t, "video_reference_disabled", extractUpstreamTaskErrorCode([]byte(`{"code":"video_reference_disabled","error":"plain message"}`)))
	assert.Equal(t, "video_reference_disabled", extractUpstreamTaskErrorCode([]byte(`{"code":400,"error":{"code":"video_reference_disabled","message":"video ref disabled"}}`)))
	assert.Equal(t, "", extractUpstreamTaskErrorCode([]byte(`{"code":400,"error":"plain text"}`)))
	assert.Equal(t, "", extractUpstreamTaskErrorCode([]byte(`not json`)))
}

func TestRelayTaskSubmitStructured503NoChannelRejection(t *testing.T) {
	source := `export const meta={apiVersion:1,key:"submit-503-test",name:"Submit 503 test",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit",body:ctx.requestBody};}export function parseSubmitResponse(ctx,resp){return {taskId:resp.body.id};}export function buildQueryRequest(){return {};}export function parseTaskResult(){return {status:"SUCCESS"};}`

	for _, tc := range []struct {
		name              string
		status            int
		contentType       string
		body              string
		wantNoTaskCreated bool
	}{
		{
			name:              "503 distributor model_not_found marks NoTaskCreated",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"error":{"code":"model_not_found","message":"no available channel (distributor)","type":"new_api_error"}}`,
			wantNoTaskCreated: true,
		},
		{
			name:              "503 zh-CN full-width distributor model_not_found marks NoTaskCreated",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"error":{"code":"model_not_found","message":"分组 default 下模型 video-model 无可用渠道（distributor）","type":"new_api_error"}}`,
			wantNoTaskCreated: true,
		},
		{
			name:              "503 bare model_not_found without distributor marker keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"error":{"code":"model_not_found","message":"no available channel","type":"new_api_error"}}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 post-attempt half-width retry marker keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"error":{"code":"model_not_found","message":"no available channel (retry)","type":"new_api_error"}}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 post-attempt full-width retry marker keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"error":{"code":"model_not_found","message":"分组 default 下模型 video-model 无可用渠道（retry）","type":"new_api_error"}}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 generic upstream_error keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"error":{"code":"upstream_error","message":"upstream overloaded","type":"upstream_error"}}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 new_api_error with non-model_not_found code keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"error":{"code":"server_error","message":"busy","type":"new_api_error"}}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 empty body keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "",
			body:              "",
			wantNoTaskCreated: false,
		},
		{
			name:              "503 html error page keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "text/html",
			body:              "<!DOCTYPE html><html><body>503 Service Unavailable</body></html>",
			wantNoTaskCreated: false,
		},
		{
			name:              "503 plain text keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "text/plain",
			body:              "service unavailable",
			wantNoTaskCreated: false,
		},
		{
			name:              "502 with model_not_found payload keeps NoTaskCreated false",
			status:            http.StatusBadGateway,
			contentType:       "application/json",
			body:              `{"error":{"code":"model_not_found","message":"bad gateway","type":"new_api_error"}}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 pre-dispatch DNS service_unavailable marks NoTaskCreated",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成,请稍后再试","data":null}`,
			wantNoTaskCreated: true,
		},
		{
			name:              "503 pre-dispatch DNS generation_failed marks NoTaskCreated",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"generation_failed","message":"视频服务域名解析暂时失败,未发起生成,请稍后再试","data":null}`,
			wantNoTaskCreated: true,
		},
		{
			name:              "503 pre-dispatch connection failure generation_failed marks NoTaskCreated",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"generation_failed","message":"视频服务连接暂时失败,未发起生成,请稍后再试","data":null}`,
			wantNoTaskCreated: true,
		},
		{
			name:              "503 connection failure missing 未发起生成 keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"generation_failed","message":"视频服务连接暂时失败,请稍后再试","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 connection failure with non-null data keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"generation_failed","message":"视频服务连接暂时失败,未发起生成","data":{"task_id":"t_1"}}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 pre-dispatch DNS with full-width punctuation and omitted data marks NoTaskCreated",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败，未发起生成，请稍后再试"}`,
			wantNoTaskCreated: true,
		},
		{
			name:              "503 DNS failure missing 未发起生成 keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,请稍后再试","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 pre-dispatch message missing 域名解析 keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"上游服务繁忙,未发起生成,请稍后再试","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with non-null data keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成","data":{"task_id":"t_1"}}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with top-level task_id keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成","task_id":"t_1","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with top-level id keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成","id":"t_1","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with retry marker keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成 (retry)","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with unlisted code keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"timeout","message":"视频服务域名解析暂时失败,未发起生成","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "502 with DNS failure payload keeps NoTaskCreated false",
			status:            http.StatusBadGateway,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成,请稍后再试","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 nested error envelope with retry and task_id cannot fall through to DNS rule",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"error":{"type":"upstream_error","code":"server_error","message":"failed after dispatch (retry)","task_id":"t_1"},"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 non-object non-null error cannot fall through to DNS rule",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"error":"upstream failed","code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with uppercase Retry marker keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成 (Retry)","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with ambiguous wording keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败，无法确认是否未发起生成","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with empty object data keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成","data":{}}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with empty string data keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成","data":""}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with top-level taskId keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成","taskId":"t_1","data":null}`,
			wantNoTaskCreated: false,
		},
		{
			name:              "503 DNS failure with empty string id keeps NoTaskCreated false",
			status:            http.StatusServiceUnavailable,
			contentType:       "application/json",
			body:              `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成","id":"","data":null}`,
			wantNoTaskCreated: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			saveBillingConfig(t)
			require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
				"billing_setting.billing_mode": `{"declared-model":"tiered_expr"}`,
				"billing_setting.billing_expr": `{"declared-model":"tier(\"flat\", 3)"}`,
			}))
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			c, info := newTaskSubmitContext(t, "declared-model", "")
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
			c.Set("group", "default")
			info.UserGroup, info.UsingGroup = "default", "default"
			info.OriginModelName = "declared-model"
			info.Billing = &imageReservation{limit: 1 << 30}
			pinMappingOrderPlugin(t, c, source)

			result, taskErr := RelayTaskSubmit(c, info)
			assert.Nil(t, result)
			require.NotNil(t, taskErr)
			assert.Equal(t, "fail_to_fetch_task", taskErr.Code)
			assert.Equal(t, tc.status, taskErr.StatusCode)
			assert.Equal(t, tc.wantNoTaskCreated, taskErr.NoTaskCreated)
		})
	}
}

func TestVoiceCloneAudioCaseInsensitiveAndDoRequestConflict(t *testing.T) {
	c, info := newTaskSubmitContext(t, taskvolcvoice.PublicModelVoiceClone, "")
	require.NoError(t, model.DB.AutoMigrate(&model.VoiceClone{}, &model.Task{}))

	// 1. AudioHelper enforces case-insensitive namespace ownership check.
	audioCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	audioCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
	audioInfo := &relaycommon.RelayInfo{
		UserId:          10,
		OriginModelName: "tts-1",
		Request: &relaykitdto.AudioRequest{
			Model: "tts-1",
			Input: "hello",
			Voice: "OMNIMUX_unowned01",
		},
	}
	apiErr := AudioHelper(audioCtx, audioInfo)
	require.NotNil(t, apiErr)
	assert.Equal(t, relaykittypes.ErrorCodeInvalidRequest, apiErr.GetErrorCode())
	assert.Contains(t, apiErr.Error(), "OMNIMUX_unowned01")

	// 2. RelayTaskSubmit maps DoRequest ErrVoiceCloneOwnedByOther conflict to 403 + NoTaskCreated=true.
	saveBillingConfig(t)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"volc-voice-clone":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"volc-voice-clone":"tier(\"flat\", 3)"}`,
	}))
	payload := `{"model":"volc-voice-clone","audio_data":"dGVzdA==","custom_speaker_id":"omnimux_race_voice01"}`
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/tasks", strings.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("group", "default")
	c.Set("task_request", nil)
	info.UserGroup, info.UsingGroup = "default", "default"
	info.OriginModelName = taskvolcvoice.PublicModelVoiceClone
	info.Billing = &imageReservation{limit: 1 << 30}
	info.BeforeTaskSend = func(constant.TaskPlatform) error {
		return model.DB.Create(&model.VoiceClone{
			SpeakerID: "omnimux_race_voice01",
			UserId:    99,
			TaskID:    "concurrent_task",
			Status:    "pending",
		}).Error
	}

	result, taskErr := RelayTaskSubmit(c, info)
	assert.Nil(t, result)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusForbidden, taskErr.StatusCode)
	assert.Equal(t, "voice_speaker_forbidden", taskErr.Code)
	assert.True(t, taskErr.LocalError)
	assert.True(t, taskErr.NoTaskCreated)
	assert.ErrorIs(t, taskErr.Error, model.ErrVoiceCloneOwnedByOther)
	var remaining int64
	require.NoError(t, model.DB.Model(&model.VoiceClone{}).Where("speaker_id = ?", "omnimux_race_voice01").Count(&remaining).Error)
	assert.EqualValues(t, 1, remaining)
	var owner int
	require.NoError(t, model.DB.Model(&model.VoiceClone{}).Select("user_id").Where("speaker_id = ?", "omnimux_race_voice01").Scan(&owner).Error)
	assert.Equal(t, 99, owner)
}

func TestNanoBanana3LayerDecompositionBillingGuardSettlementAndFetchArtifacts(t *testing.T) {
	const oldExpr = `u("route") == "official" && u("resolution") == "8K" ? tier("official_8k", u("image_count") * 0.360) : u("route") == "official" && u("resolution") == "4K" ? tier("official_4k", u("image_count") * 0.130) : u("route") == "official" && u("resolution") == "2K" ? tier("official_2k", u("image_count") * 0.060) : u("route") == "official" && u("resolution") == "1K" ? tier("official_1k", u("image_count") * 0.042) : u("route") == "ext" && u("resolution") == "8K" ? tier("ext_8k", u("image_count") * 0.028) : u("route") == "ext" && u("resolution") == "4K" ? tier("ext_4k", u("image_count") * 0.025) : u("route") == "ext" && u("resolution") == "2K" ? tier("ext_2k", u("image_count") * 0.019) : tier("ext_1k", u("image_count") * 0.016)`
	const newExpr = `u("mode") == "layer_decomposition" && u("stage") == "settled" ? tier("layer_decomp_settled", u("credits") * 1.5) : u("mode") == "layer_decomposition" && u("resolution") == "2K" ? tier("layer_decomp_2k_hold", u("image_count") * 0.50) : u("mode") == "layer_decomposition" ? tier("layer_decomp_1k_hold", u("image_count") * 0.35) : ` + oldExpr

	t.Run("old expression fails closed for layer_decomposition submission", func(t *testing.T) {
		c, info := newTaskSubmitContext(t, "nano-banana-3", "")
		saveBillingConfig(t)
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"billing_setting.billing_mode": `{"nano-banana-3":"tiered_expr"}`,
			"billing_setting.billing_expr": `{"nano-banana-3":` + strconv.Quote(oldExpr) + `}`,
		}))
		payload := `{"model":"nano-banana-3","layer_decomposition":true,"resolution":"2K","image_urls":["https://cdn.example/src.png"]}`
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("platform", strconv.Itoa(constant.ChannelTypeSora))
		c.Set("group", "default")
		info.ChannelMeta = &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			ChannelId:         1,
			UpstreamModelName: "nano-banana-3-ext",
		}
		info.OriginModelName = "nano-banana-3"
		info.UserGroup, info.UsingGroup = "default", "default"
		info.Billing = &imageReservation{limit: 1 << 30}

		result, taskErr := RelayTaskSubmit(c, info)
		assert.Nil(t, result)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
		assert.Equal(t, "model_price_error", taskErr.Code)
	})

	t.Run("requestScopedFixed expression fails closed for layer_decomposition submission", func(t *testing.T) {
		c, info := newTaskSubmitContext(t, "nano-banana-3", "")
		saveBillingConfig(t)
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"billing_setting.billing_mode": `{"nano-banana-3":"tiered_expr"}`,
			"billing_setting.billing_expr": `{"nano-banana-3":"tier(\"flat\", fixed(0.05))"}`,
		}))
		payload := `{"model":"nano-banana-3","layer_decomposition":true,"resolution":"1K","image_urls":["https://cdn.example/src.png"]}`
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("platform", strconv.Itoa(constant.ChannelTypeSora))
		c.Set("group", "default")
		info.ChannelMeta = &relaycommon.ChannelMeta{
			ChannelType:       constant.ChannelTypeOpenAI,
			ChannelId:         1,
			UpstreamModelName: "nano-banana-3-ext",
		}
		info.OriginModelName = "nano-banana-3"
		info.UserGroup, info.UsingGroup = "default", "default"
		info.Billing = &imageReservation{limit: 1 << 30}

		result, taskErr := RelayTaskSubmit(c, info)
		assert.Nil(t, result)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
		assert.Equal(t, "model_price_error", taskErr.Code)
	})

	t.Run("completion settlement handles 1K refund, 2K refund, high-cost debit, missing cost hold, and clamp", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			res             string
			completionFacts map[string]any
			wantUSD         float64
			wantClamp       bool
		}{
			{"1K settled refund", "1K", map[string]any{"stage": "settled", "credits": 0.158912, "image_count": float64(3)}, 0.158912 * 1.5, false},
			{"2K settled refund", "2K", map[string]any{"stage": "settled", "credits": 0.200432, "image_count": float64(3)}, 0.200432 * 1.5, false},
			{"2K high-cost supplemental debit", "2K", map[string]any{"stage": "settled", "credits": 0.40, "image_count": float64(6)}, 0.60, false},
			{"missing cost retains conservative 2K hold", "2K", nil, 0.50, false},
			{"oversized cost clamps cleanly", "2K", map[string]any{"stage": "settled", "credits": float64(common.MaxQuota), "image_count": float64(3)}, 0, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				snap := &billingexpr.BillingSnapshot{
					ModelName:        "nano-banana-3",
					ExprString:       newExpr,
					GroupRatio:       1,
					QuotaPerUnit:     common.QuotaPerUnit,
					TaskUsageBilling: true,
					UsageFacts: map[string]any{
						"image_count": float64(1),
						"resolution":  tc.res,
						"route":       "official",
						"mode":        "layer_decomposition",
						"stage":       "estimate",
						"credits":     float64(0),
					},
				}
				res, _, err := service.EvaluateTaskCompletionUsage(snap, tc.completionFacts)
				require.NoError(t, err)
				if tc.wantClamp {
					require.NotNil(t, res.Clamp)
					assert.Equal(t, common.MaxQuota, res.ActualQuotaAfterGroup)
					return
				}
				assert.Nil(t, res.Clamp)
				wantQuota, clamp := common.QuotaRoundChecked(tc.wantUSD * common.QuotaPerUnit)
				require.Nil(t, clamp)
				assert.Equal(t, wantQuota, res.ActualQuotaAfterGroup)
			})
		}
	})

	t.Run("fetch response attaches ordered multi-layer artifacts", func(t *testing.T) {
		db := setupRelayChannelDB(t)
		require.NoError(t, db.AutoMigrate(&model.Task{}))
		task := &model.Task{
			TaskID:     "task_nb3_fetch_layers",
			UserId:     42,
			ChannelId:  1,
			Platform:   constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeSora)),
			Action:     constant.TaskActionImageEdit,
			Status:     model.TaskStatusSuccess,
			Progress:   "100%",
			Properties: model.Properties{OriginModelName: "nano-banana-3", UpstreamModelName: "gemini-nano-banana-3"},
			PrivateData: model.TaskPrivateData{
				Execution: &model.TaskExecutionSnapshot{
					RequestID:   "req_native_nb3",
					RequestPath: "/v1/images/generations",
				},
				ResultURL: "https://cdn.example/bg.png",
				ResultURLs: []string{
					"https://cdn.example/bg.png",
					"https://cdn.example/fg1.avif#layer=2",
					"https://cdn.example/fg2.jpg?sig=1#frag",
					"https://cdn.example/fg3.gif",
				},
			},
		}
		require.NoError(t, db.Create(task).Error)

		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/tasks/"+task.TaskID, nil)
		c.Set("id", 42)
		c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
		body, taskErr := videoFetchByIDRespBodyBuilder(c)
		require.Nil(t, taskErr)
		var resp dto.TaskResponse[dto.TaskDto]
		require.NoError(t, common.Unmarshal(body, &resp))
		require.Len(t, resp.Data.Artifacts, 4)
		assert.Equal(t, "image", resp.Data.Artifacts[0].Key)
		assert.Equal(t, "image/png", resp.Data.Artifacts[0].MimeType)
		assert.Equal(t, "image-2", resp.Data.Artifacts[1].Key)
		assert.Equal(t, "image/avif", resp.Data.Artifacts[1].MimeType)
		assert.Equal(t, "image-3", resp.Data.Artifacts[2].Key)
		assert.Equal(t, "image/jpeg", resp.Data.Artifacts[2].MimeType)
		assert.Equal(t, "image-4", resp.Data.Artifacts[3].Key)
		assert.Equal(t, "image/gif", resp.Data.Artifacts[3].MimeType)

		pluginTask := &model.Task{
			TaskID:     "task_nb3_fetch_plugin_excluded",
			UserId:     42,
			ChannelId:  1,
			Platform:   constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeSora)),
			Action:     constant.TaskActionImageEdit,
			Status:     model.TaskStatusSuccess,
			Progress:   "100%",
			Properties: model.Properties{OriginModelName: "nano-banana-3", UpstreamModelName: "gemini-nano-banana-3"},
			PrivateData: model.TaskPrivateData{
				Execution: &model.TaskExecutionSnapshot{
					RequestID:  "req_plugin",
					TaskPlugin: &model.TaskPluginSnapshot{Key: "demo-plugin"},
				},
				ResultURL: "https://cdn.example/bg.png",
				ResultURLs: []string{
					"https://cdn.example/bg.png",
					"https://cdn.example/fg1.png",
				},
			},
		}
		require.NoError(t, db.Create(pluginTask).Error)

		cPlugin, _ := gin.CreateTestContext(httptest.NewRecorder())
		cPlugin.Request = httptest.NewRequest(http.MethodGet, "/v1/images/tasks/"+pluginTask.TaskID, nil)
		cPlugin.Set("id", 42)
		cPlugin.Params = gin.Params{{Key: "task_id", Value: pluginTask.TaskID}}
		pluginBody, pluginErr := videoFetchByIDRespBodyBuilder(cPlugin)
		require.Nil(t, pluginErr)
		var pluginResp dto.TaskResponse[dto.TaskDto]
		require.NoError(t, common.Unmarshal(pluginBody, &pluginResp))
		assert.Empty(t, pluginResp.Data.Artifacts)
	})
}
