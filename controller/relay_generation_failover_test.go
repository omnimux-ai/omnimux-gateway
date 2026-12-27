package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type nativeFailoverFixture struct {
	db      *gorm.DB
	c       *gin.Context
	info    *relaycommon.RelayInfo
	task    *model.Task
	user    model.User
	primary model.Channel
	backup  model.Channel
}

// The primary GoEasy request is genuinely prepared by the production adaptor.
// An invalid URL fails inside DoTaskApiRequest before transport, then the
// native selector picks the alternate group and rebuilds the Sora protocol.
func newNativeFailoverFixture(t *testing.T, primaryURL, backupURL string, sameGroup bool) *nativeFailoverFixture {
	t.Helper()
	db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.Channel{}, &model.Ability{}, &model.Task{}, &model.Log{}, &model.SystemTaskLock{}, &model.UserSubscription{}, &model.SubscriptionPlan{})
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldMemory, oldBatch, oldConsume, oldRetries := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.RetryTimes
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(dialect, dialect)
	common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.RetryTimes = false, false, false, false, 1
	t.Setenv("LOG_SQL_DSN", "")
	oldMaster := common.IsMasterNode
	common.IsMasterNode = false
	require.NoError(t, model.InitLogDB())
	common.IsMasterNode = oldMaster
	oldGroups, oldUsable := ratio_setting.GroupRatio2JSONString(), setting.UserUsableGroups2JSONString()
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"backup":1}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","backup":"Backup"}`))
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.RetryTimes = oldRedis, oldMemory, oldBatch, oldConsume, oldRetries
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroups))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(oldUsable))
	})
	withTieredBillingConfig(t, map[string]string{"gpt-image-2.5": "tiered_expr", "failover-video": "tiered_expr"}, map[string]string{"gpt-image-2.5": `tier("request", fixed(0.01))`, "failover-video": `tier("request", fixed(0.01))`})
	name := "gpt-image-2.5"
	primaryType, backupType := constant.ChannelTypeGoEasyAPI, constant.ChannelTypeOpenAI
	group, mode, groups := "backup", model.GenerationRoutingAuto, []string{"default", "backup"}
	if sameGroup {
		name, primaryType, backupType = "failover-video", constant.ChannelTypeTaskPlugin, constant.ChannelTypeTaskPlugin
		group, mode, groups = "default", model.GenerationRoutingGroup, []string{"default"}
		source := `export const meta={apiVersion:1,key:"native-failover-video",name:"Failover video",version:"1.0.0",author:{name:"Test"},models:["failover-video"],fetchMode:"per_task"};export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit",headers:ctx.apiKey?{Authorization:"Bearer "+ctx.apiKey}:{},body:ctx.baseUrl.includes("not-sent.invalid")?{file:{__fileRef:"missing",encoding:"base64"}}:ctx.requestBody};}export function parseSubmitResponse(ctx,resp){return {taskId:resp.body.id,taskData:resp.body,immediate:{status:"SUCCESS",url:resp.body.url}};}export function buildQueryRequest(){return {}}export function parseTaskResult(){return {status:"SUCCESS"}};`
		_, err := pluginruntime.DefaultRegistry.Register(source, pluginruntime.Options{})
		require.NoError(t, err)
		t.Cleanup(func() { pluginruntime.DefaultRegistry.Unregister("native-failover-video") })
	}
	user := model.User{Username: "native_failover", AffCode: "native_failover", Status: common.UserStatusEnabled, Role: common.RoleCommonUser, Group: "default", Quota: 100000, Setting: `{"billing_preference":"wallet_only"}`}
	require.NoError(t, db.Create(&user).Error)
	primary := model.Channel{Name: "primary", Type: primaryType, Status: common.ChannelStatusEnabled, Key: "primary-test-only", Group: "default", Models: name, BaseURL: &primaryURL, Priority: common.GetPointer(int64(20))}
	backup := model.Channel{Name: "backup", Type: backupType, Status: common.ChannelStatusEnabled, Key: "backup-test-only", Group: group, Models: name, BaseURL: &backupURL, Priority: common.GetPointer(int64(10))}
	if sameGroup {
		primary.Setting, backup.Setting = common.GetPointer(`{"task_plugin_key":"native-failover-video"}`), common.GetPointer(`{"task_plugin_key":"native-failover-video"}`)
	}
	require.NoError(t, db.Create(&primary).Error)
	require.NoError(t, db.Create(&backup).Error)
	for _, ch := range []model.Channel{primary, backup} {
		require.NoError(t, db.Create(&model.Ability{Group: ch.Group, Model: name, ChannelId: ch.Id, Enabled: true, Priority: ch.Priority}).Error)
	}
	body := fmt.Sprintf(`{"model":%q,"prompt":"person","size":"1024x1024","images":["https://example.test/ref.png"],"duration":5,"resolution":"720p","audio":true}`, name)
	task := &model.Task{TaskID: "task_native_failover", UserId: user.Id, Group: "default", Action: ActionInfluencerSheet, Status: model.TaskStatusDispatching, Properties: model.Properties{OriginModelName: name}, PrivateData: model.TaskPrivateData{GenerationQueue: &model.GenerationQueueRequest{Path: "/pg/images/generations", Body: []byte(body), ClaimOwner: "native-scan", Routing: &model.GenerationRoutingPolicy{Mode: mode, Groups: groups, MaxAttempts: 2}}}}
	require.NoError(t, task.Insert())
	scanner := &model.SystemTask{TaskID: "native-scan"}
	require.NoError(t, db.Create(&model.SystemTaskLock{Type: model.SystemTaskTypeGenerationQueue, TaskID: scanner.TaskID, LockedBy: "runner", LockedUntil: common.GetTimestamp() + 60}).Error)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", strings.NewReader(body)).WithContext(context.Background())
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", user.Id)
	user.ToBaseUser().WriteContext(c)
	c.Set("generation_queue_reserved_task", task)
	c.Set("generation_queue_scanner", scanner)
	c.Set("generation_queue_runner", "runner")
	common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, groups)
	common.SetContextKey(c, constant.ContextKeyAutoGroup, "default")
	require.Nil(t, middleware.SetupContextForSelectedChannel(c, &primary, name))
	tokenGroup := "auto"
	if sameGroup {
		tokenGroup = "default"
	}
	info := &relaycommon.RelayInfo{UserId: user.Id, UserGroup: "default", UsingGroup: "default", TokenGroup: tokenGroup, OriginModelName: name, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: task.TaskID}}
	return &nativeFailoverFixture{db: db, c: c, info: info, task: task, user: user, primary: primary, backup: backup}
}

func TestNativeGenerationFailoverUsesActualPreSendEvidenceAcrossProtocols(t *testing.T) {
	var calls atomic.Int32
	var server *httptest.Server
	var pixels bytes.Buffer
	require.NoError(t, png.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/result.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pixels.Bytes())
			return
		}
		calls.Add(1)
		var body map[string]any
		require.NoError(t, common.DecodeJson(r.Body, &body))
		assert.Equal(t, "person", body["prompt"])
		assert.Equal(t, "Bearer backup-test-only", r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"created":1,"data":[{"url":%q}]}`, server.URL+"/result.png")
	}))
	defer server.Close()
	f := newNativeFailoverFixture(t, ":bad-url", server.URL, false)
	outcome, err := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
	require.Nil(t, err)
	require.NotNil(t, outcome)
	assert.Equal(t, int32(1), calls.Load())
	assert.Equal(t, f.backup.Id, outcome.Task.ChannelId)
	assert.Equal(t, 5000, outcome.Task.Quota)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), outcome.Task.Status)
	response, getErr := http.Get(outcome.Task.PrivateData.ResultURL)
	require.NoError(t, getErr)
	defer response.Body.Close()
	_, getErr = png.Decode(response.Body)
	require.NoError(t, getErr)
	var user model.User
	require.NoError(t, f.db.First(&user, f.user.Id).Error)
	assert.Equal(t, 95000, user.Quota)
}

func TestNativeGenerationFailoverSameGroupVideoRetainsAllInputs(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var body map[string]any
		require.NoError(t, common.DecodeJson(r.Body, &body))
		assert.Equal(t, float64(5), body["duration"])
		assert.Equal(t, "720p", body["resolution"])
		assert.Equal(t, true, body["audio"])
		assert.Equal(t, []any{"https://example.test/ref.png"}, body["images"])
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"video-b","url":"https://example.test/result.mp4"}`))
	}))
	defer server.Close()
	f := newNativeFailoverFixture(t, "https://not-sent.invalid", server.URL, true)
	outcome, err := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
	require.Nil(t, err)
	require.NotNil(t, outcome)
	assert.Equal(t, int32(1), calls.Load())
	assert.Equal(t, f.backup.Id, outcome.Task.ChannelId)
	assert.Equal(t, "video-b", outcome.Task.PrivateData.UpstreamTaskID)
}

func TestNativeGenerationPreparedMotionSurvivesFirstSendAndFailover(t *testing.T) {
	for _, failFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("fail_first_%t", failFirst), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, "/v1/videos", r.URL.Path)
				var body map[string]any
				require.NoError(t, common.DecodeJson(r.Body, &body))
				assert.Equal(t, "planned performance prompt", body["prompt"])
				_, containsGroup := body["group"]
				assert.False(t, containsGroup, "internal route must not reach the supplier")
				assert.Equal(t, []any{"https://example.test/face.png", "https://example.test/body.png"}, body["images"])
				assert.Equal(t, []any{"https://example.test/motion.mp4"}, body["videos"])
				assert.Equal(t, []any{"https://example.test/reference.mp3"}, body["audios"])
				assert.Equal(t, "9:16", body["aspect_ratio"])
				assert.Equal(t, "720p", body["resolution"])
				assert.Equal(t, "5", body["seconds"])
				assert.Equal(t, true, body["generate_audio"])
				assert.Equal(t, map[string]any{"camera": map[string]any{"movement": "tracking"}}, body["metadata"])
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"motion-accepted"}`)
			}))
			defer server.Close()
			f := newNativeFailoverFixture(t, server.URL, server.URL, false)
			const motionModel = "wan-2.6-r2v"
			withTieredBillingConfig(t, map[string]string{motionModel: "tiered_expr"}, map[string]string{motionModel: `tier("request", fixed(0.01))`})
			source, err := os.ReadFile("../plugins/tasks/sora/plugin.js")
			require.NoError(t, err)
			plugin, err := pluginruntime.CompilePlugin(string(source), pluginruntime.Options{})
			require.NoError(t, err)
			f.c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Generation: pluginruntime.DefaultRegistry.Generation(), Plugin: plugin})
			for _, channel := range []*model.Channel{&f.primary, &f.backup} {
				channel.Type, channel.Group, channel.Models = constant.ChannelTypeOpenAI, "default", motionModel
				require.NoError(t, f.db.Save(channel).Error)
				require.NoError(t, f.db.Model(&model.Ability{}).Where("channel_id = ?", channel.Id).Updates(map[string]any{"group": "default", "model": motionModel}).Error)
			}
			original := map[string]any{
				"model": motionModel, "group": "default", "prompt": "obsolete frozen prompt", "seconds": "5", "aspect_ratio": "9:16", "resolution": "720p",
				"images": []string{"https://example.test/face.png", "https://example.test/body.png"}, "videos": []string{"https://example.test/motion.mp4"}, "audios": []string{"https://example.test/reference.mp3"}, "generate_audio": true,
				"metadata": map[string]any{"camera": map[string]any{"movement": "tracking"}},
			}
			frozen, err := common.Marshal(original)
			require.NoError(t, err)
			f.task.Action, f.task.Properties.OriginModelName = ActionInfluencerMotion, motionModel
			f.task.PrivateData.GenerationQueue.Body = frozen
			f.task.PrivateData.GenerationQueue.Routing = &model.GenerationRoutingPolicy{Mode: model.GenerationRoutingGroup, Groups: []string{"default"}, MaxAttempts: 2}
			require.NoError(t, f.db.Save(f.task).Error)
			f.info.OriginModelName, f.info.TokenGroup = motionModel, "default"
			f.c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", bytes.NewReader(frozen))
			f.c.Request.Header.Set("Content-Type", "application/json")
			require.Nil(t, middleware.SetupContextForSelectedChannel(f.c, &f.primary, motionModel))
			original["prompt"] = "planned performance prompt"
			setInfluencerMotionTaskRequest(f.c, original)
			attempt := 0
			outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, func(c *gin.Context, info *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
				attempt++
				if failFirst && attempt == 1 {
					gate := info.BeforeTaskSend
					info.BeforeTaskSend = func(platform constant.TaskPlatform) error {
						if err := gate(platform); err != nil {
							return err
						}
						// The production plugin already prepared its complete body.
						// Force the shared helper's URL recheck to reject before transport.
						info.ChannelBaseUrl = "https://blocked-before-send.invalid"
						return nil
					}
					defer func() { info.BeforeTaskSend = gate }()
				}
				result, taskErr := relay.RelayTaskSubmit(c, info)
				if failFirst && attempt == 1 {
					current, _ := c.Get("task_request")
					providerCopy := current.(map[string]any)
					providerCopy["prompt"] = "provider-local mutation"
					providerCopy["metadata"].(map[string]any)["camera"].(map[string]any)["movement"] = "provider-local mutation"
				}
				return result, taskErr
			})
			require.Nil(t, taskErr)
			require.NotNil(t, outcome)
			assert.Equal(t, int32(1), calls.Load())
			if failFirst {
				assert.Equal(t, 2, attempt)
				assert.Equal(t, f.backup.Id, outcome.Task.ChannelId)
			} else {
				assert.Equal(t, 1, attempt)
				assert.Equal(t, f.primary.Id, outcome.Task.ChannelId)
			}
		})
	}
}

func TestNativeGenerationFailoverNeverRepeatsUncertainSubmission(t *testing.T) {
	for _, body := range []string{`{"error":{"code":"model_not_found","type":"new_api_error","message":"no available channel"}}`, `not-json`, `{"id":"accepted"}`} {
		t.Run(body, func(t *testing.T) {
			var first, second atomic.Int32
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				first.Add(1)
				w.WriteHeader(503)
				_, _ = w.Write([]byte(body))
			}))
			defer primary.Close()
			backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { second.Add(1) }))
			defer backup.Close()
			f := newNativeFailoverFixture(t, primary.URL, backup.URL, false)
			_, err := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
			require.NotNil(t, err)
			assert.False(t, err.NoTaskCreated)
			assert.Equal(t, int32(1), first.Load())
			assert.Equal(t, int32(0), second.Load())
			var stored model.Task
			require.NoError(t, f.db.First(&stored, f.task.ID).Error)
			assert.Equal(t, model.TaskStatusDispatching, stored.Status)
			assert.Equal(t, model.GenerationAttemptUnknown, stored.PrivateData.GenerationQueue.Routing.Attempts[0].Outcome)
		})
	}
}

func TestNativeGenerationFailoverAllPreSendRejectionsReleaseOnce(t *testing.T) {
	f := newNativeFailoverFixture(t, ":bad-url", ":bad-backup", false)
	_, err := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
	require.NotNil(t, err)
	assert.True(t, err.NoTaskCreated)
	var stored model.Task
	require.NoError(t, f.db.First(&stored, f.task.ID).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
	assert.Equal(t, "生成未被接受，预留已释放", stored.FailReason)
	assert.Zero(t, stored.Quota)
	var user model.User
	require.NoError(t, f.db.First(&user, f.user.Id).Error)
	assert.Equal(t, 100000, user.Quota)
	assert.True(t, f.c.GetBool("generation_queue_safe_failure"))
}

func TestNativeGenerationQuotaRejectionKeepsTerminalReason(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, tc := range []struct {
		name string
		code types.ErrorCode
	}{
		{"wallet_depleted", types.ErrorCodeInsufficientUserQuota},
		{"wallet_debt", types.ErrorCodeInsufficientUserQuota},
		{"token_quota", types.ErrorCodePreConsumeTokenQuotaFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
			defer upstream.Close()
			f := newNativeFailoverFixture(t, upstream.URL, upstream.URL, true)
			f.task.Status = model.TaskStatusWaiting
			scannerID := f.task.PrivateData.GenerationQueue.ClaimOwner
			f.task.PrivateData.GenerationQueue.ClaimOwner = ""
			require.NoError(t, f.task.Update())
			ctx := f.c.Request.Context()
			remaining := f.user.Quota
			switch tc.name {
			case "wallet_depleted":
				// Another request reserves the wallet balance after acceptance.
				reserved, err := model.TryReserveUserQuota(f.user.Id, remaining)
				require.NoError(t, err)
				require.True(t, reserved)
				remaining = 0
			case "wallet_debt":
				remaining = -1
				require.NoError(t, f.db.Model(&f.user).UpdateColumn("quota", remaining).Error)
			}
			claimed, err := model.ClaimGenerationTasks(ctx, f.user.Id, scannerID)
			require.NoError(t, err)
			require.Len(t, claimed, 1)
			f.c.Set("generation_queue_reserved_task", claimed[0])

			attempts := 0
			outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, func(c *gin.Context, info *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
				attempts++
				if tc.code == types.ErrorCodePreConsumeTokenQuotaFailed {
					// Queued playground requests skip token billing. Exercise the
					// shared quota-error mapping at the task submission boundary.
					return nil, service.TaskErrorFromAPIError(c, types.NewErrorWithStatusCode(
						errors.New("token quota is insufficient"), tc.code, http.StatusForbidden,
						types.ErrOptionWithSkipRetry(),
					))
				}
				return relay.RelayTaskSubmit(c, info)
			})
			require.Nil(t, outcome)
			require.NotNil(t, taskErr)
			assert.Equal(t, string(tc.code), taskErr.Code)
			assert.Equal(t, http.StatusForbidden, taskErr.StatusCode)
			assert.Equal(t, 1, attempts)
			assert.Zero(t, calls.Load())
			require.True(t, f.c.GetBool("generation_queue_safe_failure"))
			// The worker's final rejection pass must preserve the reason.
			failGenerationBeforeDispatch(ctx, claimed[0], "generation could not start; check account, balance and available route")
			var stored model.Task
			require.NoError(t, f.db.First(&stored, f.task.ID).Error)
			assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
			assert.Equal(t, "Insufficient user quota", stored.FailReason)
			assert.Zero(t, stored.Quota)
			balance, err := model.GetUserQuota(f.user.Id, true)
			require.NoError(t, err)
			assert.Equal(t, remaining, balance)
		})
	}
}

func TestTaskFundingAvailability(t *testing.T) {
	db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{})
	oldDB := model.DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldBatch := common.RedisEnabled, common.BatchUpdateEnabled
	model.DB = db
	common.SetDatabaseTypes(dialect, dialect)
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	t.Cleanup(func() {
		model.DB = oldDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled, common.BatchUpdateEnabled = oldRedis, oldBatch
	})
	require.NoError(t, i18n.Init())

	const charge = 100
	const resetPeriod = 3600
	now := model.GetDBTimestamp()
	funded := model.UserSubscription{
		Status: "active", StartTime: now - 2*resetPeriod, EndTime: now + 2*resetPeriod,
		AmountTotal: 2 * charge, AmountUsed: charge, AllowanceEpoch: 2, AllowWalletOverflow: true,
	}
	expired := funded
	expired.EndTime, expired.AllowWalletOverflow = now-resetPeriod, false
	exhausted := funded
	exhausted.AmountUsed = exhausted.AmountTotal
	strict := exhausted
	strict.AllowWalletOverflow = false
	partial := funded
	partial.AmountUsed = partial.AmountTotal - 60
	unlimited := funded
	unlimited.AmountTotal = 0
	due := exhausted
	due.StartTime = now - resetPeriod - resetPeriod/2
	due.LastResetTime, due.NextResetTime = due.StartTime, due.StartTime+resetPeriod
	pending := due
	pending.LastResetTime, pending.NextResetTime = now-resetPeriod/2, now+resetPeriod/2

	type rejection struct {
		code   types.ErrorCode
		status int
	}
	insufficient := rejection{types.ErrorCodeInsufficientUserQuota, http.StatusForbidden}
	badPrice := rejection{types.ErrorCodeModelPriceError, http.StatusBadRequest}
	for i, tc := range []struct {
		name, preference string
		wallet           int
		subs             []model.UserSubscription
		free, zeroQuote  bool
		saturated        bool
		want             rejection
	}{
		{name: "wallet_only_zero_ignores_funded_subscription", preference: "wallet_only", subs: []model.UserSubscription{funded}, want: insufficient},
		{name: "wallet_only_short", preference: "wallet_only", wallet: charge - 1, want: insufficient},
		{name: "wallet_only_at_exact_charge", preference: "wallet_only", wallet: charge},
		{name: "wallet_first_falls_back_to_subscription", preference: "wallet_first", wallet: charge - 1, subs: []model.UserSubscription{funded}},
		{name: "subscription_only_expired", preference: "subscription_only", wallet: charge, subs: []model.UserSubscription{expired}, want: insufficient},
		{name: "subscription_only_exhausted_until_reset", preference: "subscription_only", wallet: charge, subs: []model.UserSubscription{pending}, want: insufficient},
		{name: "subscription_only_at_exact_allowance", preference: "subscription_only", subs: []model.UserSubscription{funded}},
		{name: "subscription_only_unlimited", preference: "subscription_only", subs: []model.UserSubscription{unlimited}},
		{name: "subscription_only_due_reset", preference: "subscription_only", subs: []model.UserSubscription{due}},
		{name: "subscription_first_expired_allows_wallet", preference: "subscription_first", wallet: charge, subs: []model.UserSubscription{expired}},
		{name: "subscription_first_strict_subscription_blocks_wallet", preference: "subscription_first", wallet: charge, subs: []model.UserSubscription{exhausted, strict}, want: insufficient},
		{name: "subscription_first_exhausted_allows_wallet", preference: "subscription_first", wallet: charge, subs: []model.UserSubscription{exhausted, exhausted}},
		{name: "subscription_first_does_not_pool_sources", preference: "subscription_first", wallet: 60, subs: []model.UserSubscription{partial, partial}, want: insufficient},
		{name: "zero_quota_paid_quote_still_needs_funding", preference: "subscription_only", zeroQuote: true, want: insufficient},
		{name: "free_model_without_funds", preference: "subscription_only", free: true},
		{name: "wallet_debt_blocks_free_model", preference: "subscription_only", wallet: -1, free: true, want: insufficient},
		{name: "wallet_debt_blocks_funded_subscription", preference: "subscription_only", wallet: -1, subs: []model.UserSubscription{funded}, want: insufficient},
		{name: "saturated_quote_rejected_with_sufficient_wallet", preference: "wallet_only", wallet: common.MaxQuota, saturated: true, want: badPrice},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := fmt.Sprintf("task_funding_%d", i)
			user := model.User{Username: name, AffCode: name, Quota: tc.wallet}
			require.NoError(t, db.Create(&user).Error)
			for i := range tc.subs {
				sub := &tc.subs[i]
				plan := model.SubscriptionPlan{Title: name, TotalAmount: sub.AmountTotal}
				if sub.NextResetTime != 0 {
					plan.QuotaResetPeriod, plan.QuotaResetCustomSeconds = model.SubscriptionResetCustom, resetPeriod
				}
				require.NoError(t, db.Create(&plan).Error)
				model.InvalidateSubscriptionPlanCache(plan.Id)
				t.Cleanup(func() { model.InvalidateSubscriptionPlanCache(plan.Id) })
				sub.UserId, sub.PlanId = user.Id, plan.Id
				require.NoError(t, db.Create(sub).Error)
			}
			var records []model.SubscriptionPreConsumeRecord
			if len(tc.subs) != 0 {
				sub := tc.subs[0]
				prior := model.SubscriptionPreConsumeRecord{
					RequestId: name + "_previous", UserId: user.Id, UserSubscriptionId: sub.Id,
					PreConsumed: charge, Status: "consumed", AllowanceEpoch: sub.AllowanceEpoch,
				}
				require.NoError(t, db.Create(&prior).Error)
				records = append(records, prior)
			}

			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/pg/images/generations", nil)
			info := &relaycommon.RelayInfo{UserId: user.Id, RequestId: name, IsPlayground: true, ForcePreConsume: true}
			info.UserSetting.BillingPreference = tc.preference
			info.PriceData.Quota, info.PriceData.FreeModel = charge, tc.free
			if tc.free || tc.zeroQuote {
				info.PriceData.Quota = 0
			}
			if tc.saturated {
				info.PriceData.Quota, info.QuotaClamp = common.QuotaFromFloatChecked(float64(common.MaxQuota) + 1)
			}
			apiErr := service.CheckTaskFundingAvailability(c, info)
			if tc.want.code == "" {
				assert.Nil(t, apiErr)
			} else if assert.NotNil(t, apiErr) {
				assert.Equal(t, tc.want.code, apiErr.GetErrorCode())
				assert.Equal(t, tc.want.status, apiErr.StatusCode)
			}
			assert.Nil(t, info.Billing)
			assert.Zero(t, info.FinalPreConsumedQuota)

			var storedUser model.User
			require.NoError(t, db.First(&storedUser, user.Id).Error)
			assert.Equal(t, tc.wallet, storedUser.Quota)
			var storedSubs []model.UserSubscription
			require.NoError(t, db.Where("user_id = ?", user.Id).Find(&storedSubs).Error)
			assert.ElementsMatch(t, tc.subs, storedSubs)
			var storedRecords []model.SubscriptionPreConsumeRecord
			require.NoError(t, db.Where("user_id = ?", user.Id).Find(&storedRecords).Error)
			assert.ElementsMatch(t, records, storedRecords)
		})
	}

	t.Run("subscription_query_error_preserves_server_failure", func(t *testing.T) {
		// Keep subscriptions unmigrated on this fixture so the real SQL read fails.
		faultDB, _ := openTaskDialectDatabase(t, &model.User{}, &model.SubscriptionPreConsumeRecord{})
		model.DB = faultDB
		t.Cleanup(func() { model.DB = db })
		user := model.User{Username: "funding_query_error", AffCode: "funding_query_error", Quota: charge}
		require.NoError(t, faultDB.Create(&user).Error)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/pg/images/generations", nil)
		info := &relaycommon.RelayInfo{UserId: user.Id, RequestId: "funding_query_error", IsPlayground: true, ForcePreConsume: true}
		info.PriceData.Quota = charge

		for _, preference := range []string{"subscription_only", "subscription_first"} {
			info.UserSetting.BillingPreference = preference
			apiErr := service.CheckTaskFundingAvailability(c, info)
			if assert.NotNil(t, apiErr, preference) {
				assert.Equal(t, types.ErrorCodeQueryDataError, apiErr.GetErrorCode(), preference)
				assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode, preference)
			}
		}
		info.UserSetting.BillingPreference = "wallet_first"
		assert.Nil(t, service.CheckTaskFundingAvailability(c, info), "a fully funded wallet-first request need not query subscriptions")
		assert.Nil(t, info.Billing)
		var storedUser model.User
		require.NoError(t, faultDB.First(&storedUser, user.Id).Error)
		assert.Equal(t, charge, storedUser.Quota)
		var records int64
		require.NoError(t, faultDB.Model(&model.SubscriptionPreConsumeRecord{}).Count(&records).Error)
		assert.Zero(t, records)
	})
}

func TestGenerationQuoteChecksComputedChargeAndNativeBasis(t *testing.T) {
	base := &model.TaskBillingContext{ModelPrice: 0.01, GroupRatio: 1, PerCallBilling: true, OtherRatios: map[string]float64{"n": 1}}
	quote := &generationSubmissionQuote{Quota: 5000, Billing: base}
	assert.True(t, quote.Matches(5000, base))
	assert.False(t, quote.Matches(6000, base), "same reservation cannot conceal a new charge")
	copy := *base
	copy.OtherRatios = map[string]float64{"n": 2}
	assert.False(t, quote.Matches(5000, &copy), "equal rounded charge cannot conceal quantity drift")
}

func TestNativeGenerationBackupPriceChangeStopsBeforeSending(t *testing.T) {
	var calls atomic.Int32
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer backup.Close()
	f := newNativeFailoverFixture(t, ":not-sent", backup.URL, false)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"backup":2}`))
	_, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
	require.NotNil(t, taskErr)
	assert.Equal(t, "generation_quote_changed", taskErr.Code)
	assert.Zero(t, calls.Load())
	var user model.User
	require.NoError(t, f.db.First(&user, f.user.Id).Error)
	assert.Equal(t, 100000, user.Quota)
}

func TestNativeGenerationFixedAdjustmentAfterAcceptanceDoesNotChargeExtra(t *testing.T) {
	var calls atomic.Int32
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[{"url":"https://example.test/accepted.png"}]}`)
	}))
	defer backup.Close()
	f := newNativeFailoverFixture(t, ":not-sent", backup.URL, false)
	_, taskErr := executeTaskSubmissionWith(f.c, f.info, func(c *gin.Context, info *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		result, err := relay.RelayTaskSubmit(c, info)
		if result != nil {
			result.Quota += 5000
		}
		return result, err
	})
	require.NotNil(t, taskErr)
	assert.Equal(t, "generation_quote_changed", taskErr.Code)
	assert.Equal(t, int32(1), calls.Load())
	var user model.User
	require.NoError(t, f.db.First(&user, f.user.Id).Error)
	assert.Equal(t, 95000, user.Quota, "original reservation is retained, with no extra debit")
	var task model.Task
	require.NoError(t, f.db.First(&task, f.task.ID).Error)
	assert.Equal(t, model.TaskStatusDispatching, task.Status)
	assert.Equal(t, model.GenerationAttemptAccepted, task.PrivateData.GenerationQueue.Routing.Attempts[1].Outcome)
	assert.NotEmpty(t, task.PrivateData.UpstreamTaskID, "accepted receipt remains available for reconciliation")
}

func TestNativeGenerationLateAcceptedReceiptIsSavedWithoutRetry(t *testing.T) {
	var first, second atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"late-accepted","status":"queued"}`)
	}))
	defer primary.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { second.Add(1) }))
	defer backup.Close()
	f := newNativeFailoverFixture(t, primary.URL, backup.URL, false)
	ctx, cancel := context.WithCancel(f.c.Request.Context())
	defer cancel()
	f.c.Request = f.c.Request.WithContext(ctx)
	_, taskErr := executeTaskSubmissionWith(f.c, f.info, func(c *gin.Context, info *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		result, err := relay.RelayTaskSubmit(c, info)
		cancel()
		return result, err
	})
	require.NotNil(t, taskErr)
	assert.Equal(t, "request_cancelled", taskErr.Code)
	assert.Equal(t, int32(1), first.Load())
	assert.Zero(t, second.Load())
	var task model.Task
	require.NoError(t, f.db.First(&task, f.task.ID).Error)
	assert.Equal(t, "late-accepted", task.PrivateData.UpstreamTaskID)
	assert.Equal(t, model.TaskStatusDispatching, task.Status)
	assert.Equal(t, model.GenerationAttemptAccepted, task.PrivateData.GenerationQueue.Routing.Attempts[0].Outcome)
}

func TestNativeGenerationFinalPersistenceFailureRetainsReceiptAcrossRestart(t *testing.T) {
	var first, second atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		first.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"accepted-before-database-failure","status":"queued"}`)
	}))
	defer primary.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { second.Add(1) }))
	defer backup.Close()
	f := newNativeFailoverFixture(t, primary.URL, backup.URL, false)
	require.NoError(t, f.db.Callback().Update().Before("gorm:update").Register("test:fail-final-submission", func(tx *gorm.DB) {
		if task, ok := tx.Statement.Dest.(*model.Task); ok && task.TaskID == f.task.TaskID && task.PrivateData.GenerationQueue == nil {
			tx.AddError(errors.New("injected final persistence failure"))
		}
	}))
	t.Cleanup(func() { require.NoError(t, f.db.Callback().Update().Remove("test:fail-final-submission")) })
	_, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
	require.NotNil(t, taskErr)
	assert.Equal(t, "task_insert_failed", taskErr.Code)
	var task model.Task
	require.NoError(t, f.db.First(&task, f.task.ID).Error)
	assert.Equal(t, "accepted-before-database-failure", task.PrivateData.UpstreamTaskID)
	assert.Equal(t, model.TaskStatusDispatching, task.Status)
	assert.Equal(t, 5000, task.Quota)
	assert.Equal(t, model.GenerationAttemptAccepted, task.PrivateData.GenerationQueue.Routing.Attempts[0].Outcome)
	claimed, err := model.ClaimGenerationTasks(context.Background(), f.user.Id, "after-restart")
	require.NoError(t, err)
	assert.Empty(t, claimed)
	scanner, _ := f.c.Get("generation_queue_scanner")
	dispatchInfluencerGeneration(context.Background(), &task, scanner.(*model.SystemTask), "runner")
	assert.Equal(t, int32(1), first.Load())
	assert.Zero(t, second.Load())
	var user model.User
	require.NoError(t, f.db.First(&user, f.user.Id).Error)
	assert.Equal(t, 95000, user.Quota)
}

func TestNativeGenerationAcceptedOrMissingReceiptAndDisconnectNeverUseBackup(t *testing.T) {
	for _, scenario := range []string{"accepted", "missing_receipt", "disconnected"} {
		t.Run(scenario, func(t *testing.T) {
			var first, second atomic.Int32
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				first.Add(1)
				if scenario == "disconnected" {
					connection, _, err := w.(http.Hijacker).Hijack()
					require.NoError(t, err)
					_ = connection.Close()
					return
				}
				w.Header().Set("Content-Type", "application/json")
				if scenario == "accepted" {
					_, _ = io.WriteString(w, `{"id":"first-accepted","status":"queued"}`)
				} else {
					_, _ = io.WriteString(w, `{"status":"queued"}`)
				}
			}))
			defer primary.Close()
			backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { second.Add(1) }))
			defer backup.Close()
			f := newNativeFailoverFixture(t, primary.URL, backup.URL, false)
			outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
			if scenario == "accepted" {
				require.Nil(t, taskErr)
				require.NotNil(t, outcome)
				assert.Equal(t, "first-accepted", outcome.Task.PrivateData.UpstreamTaskID)
			} else {
				require.NotNil(t, taskErr)
			}
			assert.Equal(t, int32(1), first.Load())
			assert.Zero(t, second.Load())
		})
	}
}

func TestNativeGenerationFailoverVideoReferenceDisabledSameGroupAndAllRejected(t *testing.T) {
	require.NoError(t, i18n.Init())
	t.Run("same-group failover succeeds when primary returns HTTP 400 video_reference_disabled", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":"video_reference_disabled","message":"video reference disabled","data":null}`)
		}))
		defer primary.Close()
		var backup *httptest.Server
		backup = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			backupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"backup-ok","url":%q}`, backup.URL+"/done.mp4")
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.Nil(t, taskErr)
		require.NotNil(t, outcome)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Equal(t, int32(1), backupCalls.Load())
		assert.Equal(t, f.backup.Id, outcome.Task.ChannelId)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), outcome.Task.Status)
		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 95000, user.Quota)
	})

	t.Run("fast fails and releases full quota when every candidate returns video_reference_disabled", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":"video_reference_disabled","message":"video reference disabled","data":null}`)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			backupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":"video_reference_disabled","message":"video reference disabled"}}`)
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		f.task.PrivateData.GenerationQueue.Routing.MaxAttempts = 2
		require.NoError(t, f.db.Save(f.task).Error)
		_, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.NotNil(t, taskErr)
		assert.Equal(t, "video_reference_disabled", taskErr.Code)
		assert.True(t, taskErr.NoTaskCreated)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Equal(t, int32(1), backupCalls.Load())

		var stored model.Task
		require.NoError(t, f.db.First(&stored, f.task.ID).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		assert.Equal(t, "生成未被接受，预留已释放", stored.FailReason)
		assert.Zero(t, stored.Quota)
		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 100000, user.Quota)
		assert.True(t, f.c.GetBool("generation_queue_safe_failure"))
	})

	t.Run("non-queued same-priority failover excludes rejecting channel and single-channel fails fast", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":400,"error":{"code":"video_reference_disabled","message":"video reference disabled"}}`)
		}))
		defer primary.Close()
		var backup *httptest.Server
		backup = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			backupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"direct-ok","url":%q}`, backup.URL+"/done.mp4")
		}))
		defer backup.Close()

		setupDirect := func(fx *nativeFailoverFixture) {
			delete(fx.c.Keys, "generation_queue_reserved_task")
			require.NoError(t, fx.db.AutoMigrate(&model.Token{}))
			tok := model.Token{UserId: fx.user.Id, Key: "direct-failover-tok", Status: common.TokenStatusEnabled, UnlimitedQuota: true, RemainQuota: 100000}
			require.NoError(t, fx.db.Create(&tok).Error)
			fx.info.TokenId = tok.Id
			fx.c.Set("token_id", tok.Id)
			fx.c.Set("token_unlimited_quota", true)
			common.SetContextKey(fx.c, constant.ContextKeyTokenUnlimited, true)
		}

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		setupDirect(f)
		// Force equal priority so retry must rely on ExcludeAttemptedChannel rather than lower priority.
		require.NoError(t, f.db.Model(&model.Ability{}).Where("channel_id = ?", f.backup.Id).Update("priority", int64(20)).Error)
		require.NoError(t, f.db.Model(&model.Channel{}).Where("id = ?", f.backup.Id).Update("priority", int64(20)).Error)

		_, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.Nil(t, taskErr)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Equal(t, int32(1), backupCalls.Load())

		// Single-channel rejection must fail fast on attempt 2 channel selection without re-hitting primary.
		primaryCalls.Store(0)
		f2 := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		setupDirect(f2)
		require.NoError(t, f2.db.Where("channel_id = ?", f2.backup.Id).Delete(&model.Ability{}).Error)
		_, singleErr := executeTaskSubmissionWith(f2.c, f2.info, relay.RelayTaskSubmit)
		require.NotNil(t, singleErr)
		assert.Equal(t, int32(1), primaryCalls.Load())
	})
}

func TestNativeGenerationDeterministic4xxRejectionFailsFastRefundsAndFailsOver(t *testing.T) {
	require.NoError(t, i18n.Init())

	t.Run("single-attempt edit or styling task fails fast and refunds on HTTP 402 and 400", func(t *testing.T) {
		for _, status := range []int{http.StatusPaymentRequired, http.StatusBadRequest} {
			t.Run(fmt.Sprintf("http_%d", status), func(t *testing.T) {
				var primaryCalls, backupCalls atomic.Int32
				primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					primaryCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					_, _ = io.WriteString(w, `{"error":{"message":"upstream rejected"}}`)
				}))
				defer primary.Close()
				backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					backupCalls.Add(1)
				}))
				defer backup.Close()

				f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
				f.task.PrivateData.GenerationQueue.Routing.MaxAttempts = 1
				require.NoError(t, f.db.Save(f.task).Error)

				outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
				require.Nil(t, outcome)
				require.NotNil(t, taskErr)
				assert.Equal(t, status, taskErr.StatusCode)
				assert.True(t, taskErr.NoTaskCreated)
				assert.Equal(t, int32(1), primaryCalls.Load())
				assert.Zero(t, backupCalls.Load())

				var stored model.Task
				require.NoError(t, f.db.First(&stored, f.task.ID).Error)
				assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
				assert.Zero(t, stored.Quota)
				assert.Equal(t, "生成未被接受，预留已释放", stored.FailReason)
				assert.Equal(t, "failed", influencerCLITaskStatus(&stored))
				require.NotNil(t, stored.PrivateData.GenerationQueue)
				require.NotNil(t, stored.PrivateData.GenerationQueue.Routing)
				require.Len(t, stored.PrivateData.GenerationQueue.Routing.Attempts, 1)
				assert.Equal(t, model.GenerationAttemptRejected, stored.PrivateData.GenerationQueue.Routing.Attempts[0].Outcome)

				var user model.User
				require.NoError(t, f.db.First(&user, f.user.Id).Error)
				assert.Equal(t, 100000, user.Quota)
				assert.True(t, f.c.GetBool("generation_queue_safe_failure"))
			})
		}
	})

	t.Run("multi-attempt fails over to backup on HTTP 402 and 429 without double charge", func(t *testing.T) {
		for _, status := range []int{http.StatusPaymentRequired, http.StatusTooManyRequests} {
			t.Run(fmt.Sprintf("http_%d", status), func(t *testing.T) {
				var primaryCalls, backupCalls atomic.Int32
				primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					primaryCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					_, _ = io.WriteString(w, `{"error":{"message":"upstream rejected"}}`)
				}))
				defer primary.Close()
				var backup *httptest.Server
				backup = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					backupCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					_, _ = fmt.Fprintf(w, `{"id":"backup-ok","url":%q}`, backup.URL+"/done.mp4")
				}))
				defer backup.Close()

				f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
				outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
				require.Nil(t, taskErr)
				require.NotNil(t, outcome)
				assert.Equal(t, int32(1), primaryCalls.Load())
				assert.Equal(t, int32(1), backupCalls.Load())
				assert.Equal(t, f.backup.Id, outcome.Task.ChannelId)
				assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), outcome.Task.Status)

				var user model.User
				require.NoError(t, f.db.First(&user, f.user.Id).Error)
				assert.Equal(t, 95000, user.Quota)
			})
		}
	})

	t.Run("multi-attempt fails fast and refunds when all candidates return HTTP 402", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = io.WriteString(w, `{"error":{"message":"insufficient balance"}}`)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = io.WriteString(w, `{"error":{"message":"insufficient balance"}}`)
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.Nil(t, outcome)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusPaymentRequired, taskErr.StatusCode)
		assert.True(t, taskErr.NoTaskCreated)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Equal(t, int32(1), backupCalls.Load())

		var stored model.Task
		require.NoError(t, f.db.First(&stored, f.task.ID).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		assert.Zero(t, stored.Quota)
		assert.Equal(t, "生成未被接受，预留已释放", stored.FailReason)
		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 100000, user.Quota)
		assert.True(t, f.c.GetBool("generation_queue_safe_failure"))
	})

	t.Run("multi-attempt does not retry generic HTTP 400 and refunds immediately", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"invalid prompt parameter"}}`)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.Nil(t, outcome)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
		assert.True(t, taskErr.NoTaskCreated)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Zero(t, backupCalls.Load())

		var stored model.Task
		require.NoError(t, f.db.First(&stored, f.task.ID).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		assert.Zero(t, stored.Quota)
		assert.Equal(t, "生成未被接受，预留已释放", stored.FailReason)
		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 100000, user.Quota)
		assert.True(t, f.c.GetBool("generation_queue_safe_failure"))
	})

	t.Run("uncertain HTTP 408 and 503 retain send fence and stay reconciling", func(t *testing.T) {
		for _, status := range []int{http.StatusRequestTimeout, http.StatusServiceUnavailable} {
			t.Run(fmt.Sprintf("http_%d", status), func(t *testing.T) {
				var primaryCalls, backupCalls atomic.Int32
				primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					primaryCalls.Add(1)
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					_, _ = io.WriteString(w, `{"error":{"message":"uncertain upstream state"}}`)
				}))
				defer primary.Close()
				backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					backupCalls.Add(1)
				}))
				defer backup.Close()

				f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
				outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
				require.Nil(t, outcome)
				require.NotNil(t, taskErr)
				assert.Equal(t, status, taskErr.StatusCode)
				assert.False(t, taskErr.NoTaskCreated)
				assert.Equal(t, int32(1), primaryCalls.Load())
				assert.Zero(t, backupCalls.Load())

				var stored model.Task
				require.NoError(t, f.db.First(&stored, f.task.ID).Error)
				assert.Equal(t, model.TaskStatusDispatching, stored.Status)
				assert.NotEmpty(t, stored.FailReason)
				assert.Equal(t, 5000, stored.Quota)
				assert.Equal(t, "reconciling", influencerCLITaskStatus(&stored))
				require.NotNil(t, stored.PrivateData.GenerationQueue)
				require.NotNil(t, stored.PrivateData.GenerationQueue.Routing)
				require.Len(t, stored.PrivateData.GenerationQueue.Routing.Attempts, 1)
				assert.Equal(t, model.GenerationAttemptUnknown, stored.PrivateData.GenerationQueue.Routing.Attempts[0].Outcome)

				var user model.User
				require.NoError(t, f.db.First(&user, f.user.Id).Error)
				assert.Equal(t, 95000, user.Quota)
				assert.False(t, f.c.GetBool("generation_queue_safe_failure"))
			})
		}
	})

	t.Run("legacy queue without routing fails fast and refunds on HTTP 402", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = io.WriteString(w, `{"error":{"message":"insufficient balance"}}`)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		f.task.PrivateData.GenerationQueue.Routing = nil
		require.NoError(t, f.db.Model(f.task).Select("private_data").Updates(f.task).Error)

		outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.Nil(t, outcome)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusPaymentRequired, taskErr.StatusCode)
		assert.True(t, taskErr.NoTaskCreated)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Zero(t, backupCalls.Load())

		var stored model.Task
		require.NoError(t, f.db.First(&stored, f.task.ID).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		assert.Zero(t, stored.Quota)
		assert.Equal(t, "生成未被接受，预留已释放", stored.FailReason)
		assert.Equal(t, "failed", influencerCLITaskStatus(&stored))

		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 100000, user.Quota)
		assert.True(t, f.c.GetBool("generation_queue_safe_failure"))
	})

	t.Run("persist attempt outcome failure keeps fail-closed reconciling without refunding", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = io.WriteString(w, `{"error":{"message":"insufficient balance"}}`)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		require.NoError(t, f.db.Callback().Update().Before("gorm:update").Register("test:fail-attempt-outcome", func(tx *gorm.DB) {
			if !strings.HasSuffix(tx.Statement.Table, "tasks") {
				return
			}
			fields, ok := tx.Statement.Dest.(map[string]any)
			if !ok {
				return
			}
			pd, ok := fields["private_data"].(model.TaskPrivateData)
			if !ok || pd.GenerationQueue == nil || pd.GenerationQueue.Routing == nil || len(pd.GenerationQueue.Routing.Attempts) == 0 {
				return
			}
			last := pd.GenerationQueue.Routing.Attempts[len(pd.GenerationQueue.Routing.Attempts)-1]
			if last.Outcome == model.GenerationAttemptRejected {
				tx.AddError(errors.New("injected attempt outcome write failure"))
			}
		}))
		t.Cleanup(func() { require.NoError(t, f.db.Callback().Update().Remove("test:fail-attempt-outcome")) })

		outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.Nil(t, outcome)
		require.NotNil(t, taskErr)
		assert.Equal(t, "generation_snapshot_failed", taskErr.Code)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Zero(t, backupCalls.Load())

		var stored model.Task
		require.NoError(t, f.db.First(&stored, f.task.ID).Error)
		assert.Equal(t, model.TaskStatusDispatching, stored.Status)
		assert.Equal(t, 5000, stored.Quota)
		assert.Contains(t, stored.FailReason, "generation_snapshot_failed")
		assert.Equal(t, "reconciling", influencerCLITaskStatus(&stored))
		require.NotNil(t, stored.PrivateData.GenerationQueue)
		require.NotNil(t, stored.PrivateData.GenerationQueue.Routing)
		require.Len(t, stored.PrivateData.GenerationQueue.Routing.Attempts, 1)
		assert.Equal(t, model.GenerationAttemptPending, stored.PrivateData.GenerationQueue.Routing.Attempts[0].Outcome)

		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 95000, user.Quota)
		assert.False(t, f.c.GetBool("generation_queue_safe_failure"))
	})

	setupDirect := func(fx *nativeFailoverFixture) *[]time.Duration {
		t.Helper()
		delete(fx.c.Keys, "generation_queue_reserved_task")
		require.NoError(t, fx.db.AutoMigrate(&model.Token{}))
		tok := model.Token{UserId: fx.user.Id, Key: "direct-4xx-tok", Status: common.TokenStatusEnabled, UnlimitedQuota: true, RemainQuota: 100000}
		require.NoError(t, fx.db.Create(&tok).Error)
		fx.info.TokenId = tok.Id
		fx.c.Set("token_id", tok.Id)
		fx.c.Set("token_unlimited_quota", true)
		common.SetContextKey(fx.c, constant.ContextKeyTokenUnlimited, true)
		oldWait := taskSameChannelRetryWait
		var waits []time.Duration
		taskSameChannelRetryWait = func(ctx context.Context, delay time.Duration) error {
			waits = append(waits, delay)
			return ctx.Err()
		}
		t.Cleanup(func() { taskSameChannelRetryWait = oldWait })
		return &waits
	}

	t.Run("non-queued multi-key channel rotates keys on 401, 402, 403, and 429 without backoff", func(t *testing.T) {
		for _, status := range []int{http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusTooManyRequests} {
			t.Run(fmt.Sprintf("http_%d", status), func(t *testing.T) {
				var usedKeys []string
				var server *httptest.Server
				server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
					usedKeys = append(usedKeys, key)
					w.Header().Set("Content-Type", "application/json")
					if key == "key-a" {
						w.WriteHeader(status)
						_, _ = io.WriteString(w, `{"error":{"message":"key scoped rejection"}}`)
						return
					}
					_, _ = fmt.Fprintf(w, `{"id":"multi-key-ok","url":%q}`, server.URL+"/done.mp4")
				}))
				defer server.Close()

				f := newNativeFailoverFixture(t, server.URL, server.URL, true)
				waits := setupDirect(f)
				require.NoError(t, f.db.Where("channel_id = ?", f.backup.Id).Delete(&model.Ability{}).Error)
				f.primary.Key = "key-a\nkey-b"
				f.primary.AutoBan = common.GetPointer(0)
				f.primary.ChannelInfo = model.ChannelInfo{
					IsMultiKey:   true,
					MultiKeySize: 2,
					MultiKeyMode: constant.MultiKeyModePolling,
				}
				require.NoError(t, f.db.Model(&model.Channel{}).Where("id = ?", f.primary.Id).Updates(map[string]any{
					"key":          f.primary.Key,
					"auto_ban":     0,
					"channel_info": f.primary.ChannelInfo,
				}).Error)
				require.Nil(t, middleware.SetupContextForSelectedChannel(f.c, &f.primary, f.info.OriginModelName))

				outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
				require.Nil(t, taskErr)
				require.NotNil(t, outcome)
				assert.Equal(t, []string{"key-a", "key-b"}, usedKeys)
				assert.Empty(t, *waits)
			})
		}
	})

	t.Run("non-queued single-key channel retries 429 with same-channel backoff", func(t *testing.T) {
		var calls atomic.Int32
		var server *httptest.Server
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if calls.Add(1) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"message":"rate limited"}}`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"id":"retry-429-ok","url":%q}`, server.URL+"/done.mp4")
		}))
		defer server.Close()

		f := newNativeFailoverFixture(t, server.URL, server.URL, true)
		waits := setupDirect(f)
		require.NoError(t, f.db.Where("channel_id = ?", f.backup.Id).Delete(&model.Ability{}).Error)

		outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.Nil(t, taskErr)
		require.NotNil(t, outcome)
		assert.Equal(t, int32(2), calls.Load())
		assert.Equal(t, []time.Duration{300 * time.Millisecond}, *waits)
	})

	t.Run("non-queued single-key channel excludes HTTP 402 for backup failover or fast fail", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = io.WriteString(w, `{"error":{"message":"insufficient balance"}}`)
		}))
		defer primary.Close()
		var backup *httptest.Server
		backup = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"backup-ok","url":%q}`, backup.URL+"/done.mp4")
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		waits := setupDirect(f)
		require.NoError(t, f.db.Model(&model.Ability{}).Where("channel_id = ?", f.backup.Id).Update("priority", int64(20)).Error)
		require.NoError(t, f.db.Model(&model.Channel{}).Where("id = ?", f.backup.Id).Update("priority", int64(20)).Error)

		outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.Nil(t, taskErr)
		require.NotNil(t, outcome)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Equal(t, int32(1), backupCalls.Load())
		assert.Equal(t, f.backup.Id, outcome.Task.ChannelId)
		assert.Empty(t, *waits)

		primaryCalls.Store(0)
		f2 := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		waits2 := setupDirect(f2)
		require.NoError(t, f2.db.Where("channel_id = ?", f2.backup.Id).Delete(&model.Ability{}).Error)

		outcome2, taskErr2 := executeTaskSubmissionWith(f2.c, f2.info, relay.RelayTaskSubmit)
		require.Nil(t, outcome2)
		require.NotNil(t, taskErr2)
		assert.Equal(t, http.StatusPaymentRequired, taskErr2.StatusCode)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Empty(t, *waits2)
	})
}

func TestNativeGenerationFailoverStructured503AndThreeAttemptCap(t *testing.T) {
	require.NoError(t, i18n.Init())

	addTertiaryChannel := func(t *testing.T, f *nativeFailoverFixture, tertiaryURL string) model.Channel {
		t.Helper()
		tertiary := model.Channel{
			Name:     "tertiary",
			Type:     constant.ChannelTypeTaskPlugin,
			Status:   common.ChannelStatusEnabled,
			Key:      "tertiary-test-only",
			Group:    "default",
			Models:   f.info.OriginModelName,
			BaseURL:  &tertiaryURL,
			Priority: common.GetPointer(int64(5)),
			Setting:  common.GetPointer(`{"task_plugin_key":"native-failover-video"}`),
		}
		require.NoError(t, f.db.Create(&tertiary).Error)
		require.NoError(t, f.db.Create(&model.Ability{
			Group:     tertiary.Group,
			Model:     f.info.OriginModelName,
			ChannelId: tertiary.Id,
			Enabled:   true,
			Priority:  tertiary.Priority,
		}).Error)
		return tertiary
	}

	t.Run("three-attempt failover succeeds across 400 video_reference_disabled and 503 distributor model_not_found", func(t *testing.T) {
		var primaryCalls, backupCalls, tertiaryCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":"video_reference_disabled","message":"video reference disabled","data":null}`)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"code":"model_not_found","message":"no available channel (distributor)","type":"new_api_error"}}`)
		}))
		defer backup.Close()
		var tertiaryServer *httptest.Server
		tertiaryServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			tertiaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"tertiary-ok","url":%q}`, tertiaryServer.URL+"/done.mp4")
		}))
		defer tertiaryServer.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		common.RetryTimes = 2
		tertiary := addTertiaryChannel(t, f, tertiaryServer.URL)
		f.task.PrivateData.GenerationQueue.Routing.MaxAttempts = model.GenerationMaxAttempts
		require.NoError(t, f.db.Save(f.task).Error)

		outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.Nil(t, taskErr)
		require.NotNil(t, outcome)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Equal(t, int32(1), backupCalls.Load())
		assert.Equal(t, int32(1), tertiaryCalls.Load())
		assert.Equal(t, tertiary.Id, outcome.Task.ChannelId)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), outcome.Task.Status)
		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 95000, user.Quota)
	})

	t.Run("all channels exhausted on 400 and structured 503 fast-fails and refunds reservation", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":"video_reference_disabled","message":"video reference disabled","data":null}`)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"code":"model_not_found","message":"no available channel (distributor)","type":"new_api_error"}}`)
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		common.RetryTimes = 2
		f.task.PrivateData.GenerationQueue.Routing.MaxAttempts = model.GenerationMaxAttempts
		require.NoError(t, f.db.Save(f.task).Error)

		_, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.NotNil(t, taskErr)
		assert.Equal(t, "fail_to_fetch_task", taskErr.Code)
		assert.Equal(t, http.StatusServiceUnavailable, taskErr.StatusCode)
		assert.True(t, taskErr.NoTaskCreated)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Equal(t, int32(1), backupCalls.Load())

		var stored model.Task
		require.NoError(t, f.db.First(&stored, f.task.ID).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		assert.Equal(t, "生成未被接受，预留已释放", stored.FailReason)
		assert.Zero(t, stored.Quota)
		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 100000, user.Quota)
		assert.True(t, f.c.GetBool("generation_queue_safe_failure"))
	})

	t.Run("generic 503 stops failover and preserves DISPATCHING reconciliation", func(t *testing.T) {
		var primaryCalls, backupCalls, tertiaryCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"code":"video_reference_disabled","message":"video reference disabled","data":null}`)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"code":"upstream_overloaded","message":"service busy","type":"upstream_error"}}`)
		}))
		defer backup.Close()
		tertiaryServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			tertiaryCalls.Add(1)
			_, _ = io.WriteString(w, `{"id":"should-not-run"}`)
		}))
		defer tertiaryServer.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		common.RetryTimes = 2
		addTertiaryChannel(t, f, tertiaryServer.URL)
		f.task.PrivateData.GenerationQueue.Routing.MaxAttempts = model.GenerationMaxAttempts
		require.NoError(t, f.db.Save(f.task).Error)

		_, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusServiceUnavailable, taskErr.StatusCode)
		assert.False(t, taskErr.NoTaskCreated)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Equal(t, int32(1), backupCalls.Load())
		assert.Zero(t, tertiaryCalls.Load())

		var stored model.Task
		require.NoError(t, f.db.First(&stored, f.task.ID).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusDispatching), stored.Status)
		assert.False(t, f.c.GetBool("generation_queue_safe_failure"))
		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 95000, user.Quota)
	})
}

func TestNativeGenerationPreDispatch503FailoverAndFence(t *testing.T) {
	require.NoError(t, i18n.Init())

	t.Run("pre-dispatch DNS 503 fails over immediately to backup", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成,请稍后再试","data":null}`)
		}))
		defer primary.Close()
		var backup *httptest.Server
		backup = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"id":"backup-ok","url":%q}`, backup.URL+"/done.mp4")
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		common.RetryTimes = 2
		f.task.PrivateData.GenerationQueue.Routing.MaxAttempts = model.GenerationMaxAttempts
		require.NoError(t, f.db.Save(f.task).Error)

		outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.Nil(t, taskErr)
		require.NotNil(t, outcome)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Equal(t, int32(1), backupCalls.Load())
		assert.Equal(t, f.backup.Id, outcome.Task.ChannelId)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), outcome.Task.Status)
		var stored model.Task
		require.NoError(t, f.db.First(&stored, f.task.ID).Error)
		require.NotNil(t, stored.PrivateData.GenerationRouting)
		require.Len(t, stored.PrivateData.GenerationRouting.Attempts, 2)
		assert.Equal(t, model.GenerationAttemptRejected, stored.PrivateData.GenerationRouting.Attempts[0].Outcome)
		assert.Equal(t, model.GenerationAttemptAccepted, stored.PrivateData.GenerationRouting.Attempts[1].Outcome)
		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 95000, user.Quota)
	})

	t.Run("all channels exhausted on pre-dispatch DNS 503 releases reservation immediately", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,未发起生成,请稍后再试","data":null}`)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"code":"generation_failed","message":"视频服务域名解析暂时失败,未发起生成,请稍后再试","data":null}`)
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		common.RetryTimes = 2
		f.task.PrivateData.GenerationQueue.Routing.MaxAttempts = model.GenerationMaxAttempts
		require.NoError(t, f.db.Save(f.task).Error)

		_, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.NotNil(t, taskErr)
		assert.Equal(t, "fail_to_fetch_task", taskErr.Code)
		assert.Equal(t, http.StatusServiceUnavailable, taskErr.StatusCode)
		assert.True(t, taskErr.NoTaskCreated)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Equal(t, int32(1), backupCalls.Load())

		var stored model.Task
		require.NoError(t, f.db.First(&stored, f.task.ID).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		assert.Equal(t, "生成未被接受，预留已释放", stored.FailReason)
		assert.Zero(t, stored.Quota)
		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 100000, user.Quota)
		assert.True(t, f.c.GetBool("generation_queue_safe_failure"))
	})

	t.Run("ambiguous DNS 503 missing 未发起生成 keeps send fence intact", func(t *testing.T) {
		var primaryCalls, backupCalls atomic.Int32
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"code":"service_unavailable","message":"视频服务域名解析暂时失败,请稍后再试","data":null}`)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupCalls.Add(1)
			_, _ = io.WriteString(w, `{"id":"should-not-run"}`)
		}))
		defer backup.Close()

		f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
		common.RetryTimes = 2
		f.task.PrivateData.GenerationQueue.Routing.MaxAttempts = model.GenerationMaxAttempts
		require.NoError(t, f.db.Save(f.task).Error)

		_, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusServiceUnavailable, taskErr.StatusCode)
		assert.False(t, taskErr.NoTaskCreated)
		assert.Equal(t, int32(1), primaryCalls.Load())
		assert.Zero(t, backupCalls.Load())

		var stored model.Task
		require.NoError(t, f.db.First(&stored, f.task.ID).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusDispatching), stored.Status)
		require.Len(t, stored.PrivateData.GenerationQueue.Routing.Attempts, 1)
		assert.Equal(t, model.GenerationAttemptUnknown, stored.PrivateData.GenerationQueue.Routing.Attempts[0].Outcome)
		assert.False(t, f.c.GetBool("generation_queue_safe_failure"))
		var user model.User
		require.NoError(t, f.db.First(&user, f.user.Id).Error)
		assert.Equal(t, 95000, user.Quota)
	})
}

func TestNativeGenerationSeedanceMetadataToFixedResFailoverQuoteParity(t *testing.T) {
	require.NoError(t, i18n.Init())

	var primaryCalls, backupCalls atomic.Int32
	var primaryBody, backupBody map[string]any
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		assert.NoError(t, common.DecodeJson(r.Body, &primaryBody))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"code":"insufficient_user_quota","message":"insufficient quota"}`)
	}))
	defer primary.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		assert.NoError(t, common.DecodeJson(r.Body, &backupBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"upstream_backup_1","status":"queued"}`)
	}))
	defer backup.Close()

	const (
		modelName = "seedance-2-6-flash"
		groupName = "inf-seedance-2-6-flash-720p"
		expr      = `u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.4) : tier("720p", u("seconds") * 0.2)`
	)

	f := newNativeFailoverFixture(t, primary.URL, backup.URL, false)
	common.RetryTimes = 2
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.user.Id).Update("quota", 1000000).Error)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"inf-seedance-2-6-flash-720p":0.625}`))
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","inf-seedance-2-6-flash-720p":"Flash 720p"}`))
	withTieredBillingConfig(t, map[string]string{modelName: "tiered_expr"}, map[string]string{modelName: expr})

	source, err := os.ReadFile("../plugins/tasks/sora/plugin.js")
	require.NoError(t, err)
	plugin, err := pluginruntime.CompilePlugin(string(source), pluginruntime.Options{})
	require.NoError(t, err)
	f.c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Generation: pluginruntime.DefaultRegistry.Generation(), Plugin: plugin})

	primaryMapping := `{"seedance-2-6-flash":"seedance-2.6-flash_meta"}`
	backupMapping := `{"seedance-2-6-flash":"sd2.6-flash-m9-720p"}`
	f.primary.Type, f.primary.Group, f.primary.Models, f.primary.ModelMapping = constant.ChannelTypeOpenAI, groupName, modelName, &primaryMapping
	f.backup.Type, f.backup.Group, f.backup.Models, f.backup.ModelMapping = constant.ChannelTypeOpenAI, groupName, modelName, &backupMapping
	require.NoError(t, f.db.Save(&f.primary).Error)
	require.NoError(t, f.db.Save(&f.backup).Error)
	for _, ch := range []model.Channel{f.primary, f.backup} {
		require.NoError(t, f.db.Model(&model.Ability{}).Where("channel_id = ?", ch.Id).Updates(map[string]any{"group": groupName, "model": modelName}).Error)
	}

	prevRules := modelcontracts.SetVideoCapabilities(nil)
	t.Cleanup(func() { modelcontracts.SetVideoCapabilities(prevRules) })
	rulesDoc := fmt.Sprintf(`{"models":{"seedance-2-6-flash":[
		{"channel_id":%d,"channel_type":%d,"profile":%q,"upstream_model":"seedance-2.6-flash_meta","base_url":%q,"evidence":"fixture","operations":[
			{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":10},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],"parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
		]},
		{"channel_id":%d,"channel_type":%d,"profile":%q,"upstream_model":"sd2.6-flash-m9-720p","base_url":%q,"evidence":"fixture","operations":[
			{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":10},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],"parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
		]}
	]}}`, f.primary.Id, constant.ChannelTypeOpenAI, modelcontracts.VideoProfileSeedanceMetadataOpenAI, primary.URL,
		f.backup.Id, constant.ChannelTypeOpenAI, modelcontracts.VideoProfileSeedanceOpenAI, backup.URL)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)

	payload := `{"model":"seedance-2-6-flash","group":"inf-seedance-2-6-flash-720p","operation":"video_multi_ref","prompt":"animate character","seconds":8,"resolution":"720p","aspect_ratio":"9:16","images":["https://example.test/ref.png"],"video_urls":["https://example.test/motion.mp4"]}`
	f.task.Action, f.task.Group, f.task.Properties.OriginModelName = ActionInfluencerMotion, groupName, modelName
	f.task.PrivateData.GenerationQueue.Path = "/pg/video/generations"
	f.task.PrivateData.GenerationQueue.Body = []byte(payload)
	f.task.PrivateData.GenerationQueue.Routing = &model.GenerationRoutingPolicy{Mode: model.GenerationRoutingGroup, Groups: []string{groupName}, MaxAttempts: model.GenerationMaxAttempts}
	require.NoError(t, f.db.Save(f.task).Error)
	f.user.Group = groupName
	require.NoError(t, f.db.Model(&model.User{}).Where("id = ?", f.user.Id).Update("group", groupName).Error)
	f.user.ToBaseUser().WriteContext(f.c)
	common.SetContextKey(f.c, constant.ContextKeyTokenAutoGroups, []string{groupName})
	common.SetContextKey(f.c, constant.ContextKeyAutoGroup, groupName)
	f.info.OriginModelName, f.info.UserGroup, f.info.UsingGroup, f.info.TokenGroup = modelName, groupName, groupName, groupName
	f.c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(payload)).WithContext(context.Background())
	f.c.Request.Header.Set("Content-Type", "application/json")
	require.Nil(t, middleware.SetupContextForSelectedChannel(f.c, &f.primary, modelName))

	outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
	require.Nil(t, taskErr)
	require.NotNil(t, outcome)
	assert.Equal(t, int32(1), primaryCalls.Load())
	assert.Equal(t, int32(1), backupCalls.Load())
	assert.Equal(t, "seedance-2.6-flash_meta", primaryBody["model"])
	assert.Equal(t, "sd2.6-flash-m9-720p", backupBody["model"])
	assert.Equal(t, f.backup.Id, outcome.Task.ChannelId)
	var stored model.Task
	require.NoError(t, f.db.First(&stored, f.task.ID).Error)
	require.NotNil(t, stored.PrivateData.GenerationRouting)
	require.Len(t, stored.PrivateData.GenerationRouting.Attempts, 2)
	assert.Equal(t, model.GenerationAttemptRejected, stored.PrivateData.GenerationRouting.Attempts[0].Outcome)
	assert.Equal(t, model.GenerationAttemptAccepted, stored.PrivateData.GenerationRouting.Attempts[1].Outcome)
	require.NotNil(t, stored.PrivateData.BillingContext)
	require.NotNil(t, stored.PrivateData.BillingContext.TieredSnapshot)
	assert.Equal(t, map[string]any{"seconds": float64(8), "resolution": "720p"}, stored.PrivateData.BillingContext.TieredSnapshot.UsageFacts)
	assert.Equal(t, "720p", stored.PrivateData.BillingContext.TieredSnapshot.EstimatedTier)
	var user model.User
	require.NoError(t, f.db.First(&user, f.user.Id).Error)
	assert.Equal(t, 500000, user.Quota)
}
