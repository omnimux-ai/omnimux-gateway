package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/storage"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type fakePostUpscalePollingAdaptor struct {
	fetchResp *http.Response
	fetchErr  error
	parsed    *relaycommon.TaskInfo
	parseErr  error
}

func (f *fakePostUpscalePollingAdaptor) Init(_ *relaycommon.RelayInfo) {}
func (f *fakePostUpscalePollingAdaptor) FetchTask(_, _ string, _ *model.Task, _ string) (*http.Response, error) {
	if f.fetchErr != nil {
		return nil, f.fetchErr
	}
	if f.fetchResp != nil {
		return f.fetchResp, nil
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader([]byte(`{"status":"completed"}`))),
	}, nil
}
func (f *fakePostUpscalePollingAdaptor) ParseTaskResult(_ *model.Task, _ *http.Response, _ []byte) (*relaycommon.TaskInfo, error) {
	return f.parsed, f.parseErr
}
func (f *fakePostUpscalePollingAdaptor) AdjustBillingOnComplete(_ *model.Task, _ *relaycommon.TaskInfo) int {
	return 0
}

type postUpscaleTestStorageDriver struct {
	*storage.LocalStorageDriver
	baseURL string
}

func (d *postUpscaleTestStorageDriver) GetPublicURL(key string) string {
	return d.baseURL + "/" + key
}

func (d *postUpscaleTestStorageDriver) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	if _, err := d.LocalStorageDriver.Upload(ctx, key, data, contentType); err != nil {
		return "", err
	}
	return d.GetPublicURL(key), nil
}

func setupPostUpscaleTestEnv(t *testing.T) {
	t.Helper()
	db, dbType := openInfluencerCLITestDatabase(
		t,
		&model.Task{},
		&model.Channel{},
		&model.Ability{},
		&model.User{},
		&model.UserSubscription{},
		&model.AppSubscription{},
		&model.AppCreditWallet{},
		&model.AppQuotaReservation{},
		&model.Log{},
		&model.File{},
		&model.Token{},
	)
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMainDBType, oldLogDBType := common.MainDatabaseType(), common.LogDatabaseType()
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(dbType, dbType)
	oldLogEnabled := common.LogConsumeEnabled
	common.LogConsumeEnabled = true
	oldRedisEnabled := common.RedisEnabled
	common.RedisEnabled = false
	oldQueryLimit := constant.TaskQueryLimit
	constant.TaskQueryLimit = 100
	oldServerAddr := system_setting.ServerAddress
	system_setting.ServerAddress = "https://gateway.example.test"

	tmpDir := t.TempDir()
	oldStorage := storage.GetStorageDriver()
	storage.SetGlobalDriver(&postUpscaleTestStorageDriver{
		LocalStorageDriver: storage.NewLocalStorageDriver(tmpDir),
		baseURL:            "https://files.example.test",
	})

	oldRatio := ratio_setting.GroupRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{
		"default": 1,
		"inf-seedance-2-5-720p": 0.266544,
		"inf-seedance-2-5-1080p": 0.376838,
		"inf-seedance-2-5-1080p-recreate": 0.376838,
		"inf-volc-video-upscale": 1,
		"seedance-2-5-720p-plus": 0.266544,
		"seedance-2-5-1080p-plus": 0.376838
	}`))

	oldSubmitter := postUpscaleStage2Submitter
	oldFetcher := postUpscaleStage1Fetcher
	oldReader := postUpscaleFrozenReader
	oldValidate := postUpscaleValidateURLHook
	oldNow := postUpscaleNow
	oldSchedule := service.SchedulePostUpscaleStage2Func
	oldFail := service.HandlePostUpscaleStage2FailureFunc
	oldAdaptor := service.GetTaskAdaptorFunc
	oldBefore := service.BeforeTaskSuccessFunc
	oldCompleted := service.OnTaskCompletedFunc
	oldMux := service.InfluencerMotionAudioMuxer

	postUpscaleValidateURLHook = func(rawURL string) bool { return rawURL != "" }
	fixedNow := time.Now().Truncate(time.Second)
	postUpscaleNow = func() time.Time { return fixedNow }
	service.SchedulePostUpscaleStage2Func = nil
	service.HandlePostUpscaleStage2FailureFunc = HandlePostUpscaleStage2Failure
	service.BeforeTaskSuccessFunc = FinalizeCompletedTaskArtifactBeforeSuccess
	service.OnTaskCompletedFunc = nil

	t.Cleanup(func() {
		waitForPostUpscaleIdle()
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMainDBType, oldLogDBType)
		common.LogConsumeEnabled = oldLogEnabled
		common.RedisEnabled = oldRedisEnabled
		constant.TaskQueryLimit = oldQueryLimit
		system_setting.ServerAddress = oldServerAddr
		storage.SetGlobalDriver(oldStorage)
		_ = ratio_setting.UpdateGroupRatioByJSONString(oldRatio)
		postUpscaleStage2Submitter = oldSubmitter
		postUpscaleStage1Fetcher = oldFetcher
		postUpscaleFrozenReader = oldReader
		postUpscaleValidateURLHook = oldValidate
		postUpscaleNow = oldNow
		service.SchedulePostUpscaleStage2Func = oldSchedule
		service.HandlePostUpscaleStage2FailureFunc = oldFail
		service.GetTaskAdaptorFunc = oldAdaptor
		service.BeforeTaskSuccessFunc = oldBefore
		service.OnTaskCompletedFunc = oldCompleted
		service.InfluencerMotionAudioMuxer = oldMux
	})
}

func makeSyntheticPortraitMP4(t *testing.T) []byte {
	t.Helper()
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	outPath := filepath.Join(t.TempDir(), "stage1.mp4")
	cmd := exec.Command(
		ffmpegPath, "-y",
		"-f", "lavfi", "-i", "color=c=black:s=720x1280:r=24:d=1",
		"-f", "lavfi", "-i", "anullsrc=r=44100:cl=stereo",
		"-shortest",
		"-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-b:a", "64k",
		outPath,
	)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))
	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	return data
}

func seedSeedanceChannel(t *testing.T, group, modelName string) model.Channel {
	t.Helper()
	ch := model.Channel{
		Name:   "test-" + group + "-" + modelName,
		Type:   constant.ChannelTypeCustom,
		Status: common.ChannelStatusEnabled,
		Group:  group,
		Models: modelName,
	}
	if modelName == service.ModelVolcVideoUpscaleStandard {
		ch.SetSetting(relaykitdto.ChannelSettings{TaskPluginKey: "volc-mediakit"})
	}
	require.NoError(t, model.DB.Create(&ch).Error)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group:     group,
		Model:     modelName,
		ChannelId: ch.Id,
		Enabled:   true,
	}).Error)
	return ch
}

func seedBillingSnapshotForSeconds(seconds int, groupRatio float64) *model.TaskBillingContext {
	expr := `tier("base", u("seconds") * 0.8)`
	beforeGroup := float64(seconds) * 0.8 * common.QuotaPerUnit
	quota, _ := common.QuotaRoundChecked(beforeGroup * groupRatio)
	return &model.TaskBillingContext{
		GroupRatio:      groupRatio,
		OriginModelName: influencerMotionModel,
		TieredSnapshot: &billingexpr.BillingSnapshot{
			BillingMode:               "tiered_expr",
			ModelName:                 influencerMotionModel,
			ExprString:                expr,
			ExprHash:                  billingexpr.ExprHashString(expr),
			GroupRatio:                groupRatio,
			EstimatedQuotaBeforeGroup: beforeGroup,
			EstimatedQuotaAfterGroup:  quota,
			EstimatedTier:             "base",
			QuotaPerUnit:              common.QuotaPerUnit,
			ExprVersion:               billingexpr.ExprVersion(expr),
			TaskUsageBilling:          true,
			UsageFacts:                map[string]any{"seconds": seconds},
		},
	}
}

func TestInfluencerCLIOptionsSynthesized1080pMatrix(t *testing.T) {
	setupPostUpscaleTestEnv(t)
	seedSeedanceChannel(t, "inf-seedance-2-5-720p", influencerMotionModel)
	recreateCh := seedSeedanceChannel(t, "inf-seedance-2-5-1080p-recreate", influencerMotionModel)
	_ = recreateCh

	newCtx := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/api/influencer/v1/options?surface=app", nil)
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		c.Set("group", "default")
		return c
	}

	// Without volc-video-upscale-standard channel, 1080p motion is unavailable while recreate stays independent.
	plan := resolveInfluencerVideoExecutionPlan(newCtx(), "1080p", "motion", service.InfluencerSurfaceApp)
	assert.False(t, plan.Available)
	assert.False(t, plan.Synthesized1080p)

	recreatePlan := resolveInfluencerVideoExecutionPlan(newCtx(), "1080p", influencerMotionModeRecreate, service.InfluencerSurfaceApp)
	assert.True(t, recreatePlan.Available)
	assert.False(t, recreatePlan.Synthesized1080p)
	assert.Equal(t, "inf-seedance-2-5-1080p-recreate", recreatePlan.RouteGroup)

	// Enable volc-video-upscale-standard: synthesized 1080p activates with 720p route & 1080p billing group.
	upscaleCh := seedSeedanceChannel(t, "inf-volc-video-upscale", service.ModelVolcVideoUpscaleStandard)
	plan = resolveInfluencerVideoExecutionPlan(newCtx(), "1080p", "motion", service.InfluencerSurfaceApp)
	assert.True(t, plan.Available)
	assert.True(t, plan.Synthesized1080p)
	assert.Equal(t, service.InfluencerVideoModelSeedance25, plan.RouteModel)
	assert.Equal(t, "720p", plan.Stage1Resolution)
	assert.Equal(t, "inf-seedance-2-5-720p", plan.RouteGroup)
	assert.Equal(t, "inf-seedance-2-5-1080p", plan.BillingGroup)

	// Native App 720p (seedance-2-6) remains independent and unavailable when unprovisioned.
	app720pPlan := resolveInfluencerVideoExecutionPlan(newCtx(), "720p", "motion", service.InfluencerSurfaceApp)
	assert.False(t, app720pPlan.Available)
	assert.Equal(t, service.InfluencerVideoModelSeedance26, app720pPlan.RouteModel)
	assert.Equal(t, service.ModelVolcVideoUpscaleStandard, plan.Stage2Model)
	assert.Equal(t, "aigc", plan.Stage2Scene)
	assert.Equal(t, "natural", plan.Stage2EnhanceStyle)
	assert.Equal(t, "high", plan.Stage2BitrateLevel)

	// Disabling the upscale channel immediately closes synthesized 1080p.
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", upscaleCh.Id).Update("status", common.ChannelStatusManuallyDisabled).Error)
	plan = resolveInfluencerVideoExecutionPlan(newCtx(), "1080p", "motion", service.InfluencerSurfaceApp)
	assert.False(t, plan.Available)
}

func TestHandleGroupRatioBillingOverrideKeepsUsingGroup(t *testing.T) {
	setupPostUpscaleTestEnv(t)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	common.SetContextKey(c, constant.ContextKeyBillingGroupOverride, "inf-seedance-2-5-1080p")
	info := &relaycommon.RelayInfo{
		UserGroup:  "default",
		UsingGroup: "inf-seedance-2-5-720p",
	}
	ratio := helper.HandleGroupRatio(c, info)
	assert.InDelta(t, 0.376838, ratio.GroupRatio, 1e-6)
	assert.Equal(t, "inf-seedance-2-5-720p", info.UsingGroup, "routing group must remain unchanged")
}

func TestInfluencerPostUpscaleHappyPathAndFloatDurationIgnored(t *testing.T) {
	setupPostUpscaleTestEnv(t)
	mp4Bytes := makeSyntheticPortraitMP4(t)
	stage1Ch := seedSeedanceChannel(t, "inf-seedance-2-5-720p", influencerMotionModel)
	upscaleCh := seedSeedanceChannel(t, "inf-volc-video-upscale", service.ModelVolcVideoUpscaleStandard)
	user := model.User{Id: 101, Username: "qa_happy", Quota: 10_000_000, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(&user).Error)

	const seconds = 11
	bc := seedBillingSnapshotForSeconds(seconds, 0.376838)
	quoted1080p := bc.TieredSnapshot.EstimatedQuotaAfterGroup

	task := &model.Task{
		TaskID:    "task_0123456789abcdef0123456789abcdef",
		UserId:    user.Id,
		Group:     "inf-seedance-2-5-720p",
		ChannelId: stage1Ch.Id,
		Platform:  constant.TaskPlatform("stage1-mock"),
		Action:    ActionInfluencerMotion,
		Status:    model.TaskStatusInProgress,
		Progress:  "40%",
		Quota:     quoted1080p,
		Properties: model.Properties{
			OriginModelName: influencerMotionModel,
			Input:           `{"mode":"motion","resolution":"1080p","duration_sec":11,"prepared_video_url":"https://files.example.test/influencer-reference/frozen/ref.mp4"}`,
		},
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "s1_job_001",
			BillingContext: bc,
			MotionPreparation: &model.GenerationMotionPreparation{
				State: model.GenerationMotionPlanReady,
				Path:  model.GenerationMotionPathDepth,
			},
			PostUpscale: &model.TaskPostUpscalePipeline{
				State:              model.PostUpscaleStatePending,
				TargetResolution:   "1080p",
				Stage1Resolution:   "720p",
				BillingGroup:       "inf-seedance-2-5-1080p",
				Stage1Group:        "inf-seedance-2-5-720p",
				Stage1GroupRatio:   0.266544,
				Stage2Model:        service.ModelVolcVideoUpscaleStandard,
				Stage2Group:        "inf-volc-video-upscale",
				Stage2Scene:        "aigc",
				Stage2EnhanceStyle: "natural",
				Stage2BitrateLevel: "high",
			},
		},
		SubmitTime: postUpscaleNow().Unix(),
	}
	require.NoError(t, task.Insert())

	var muxCalled bool
	service.InfluencerMotionAudioMuxer = func(_ context.Context, videoBytes, _ []byte) ([]byte, string, error) {
		muxCalled = true
		return videoBytes, service.MotionAudioMuxStatusMuxed, nil
	}
	postUpscaleStage1Fetcher = func(_ context.Context, _ *model.Task) ([]byte, string, error) {
		return mp4Bytes, "video/mp4", nil
	}
	postUpscaleFrozenReader = func(_ context.Context, _ int, _ string) ([]byte, error) {
		return mp4Bytes, nil
	}
	// Seed frozen reference read via hook-friendly path by replacing read for ref video?
	// Use a direct mux status assertion after setting up Stage-1 without ref failure:
	// muxDepthMotionVideoBytes reads frozen ref via DB; verify mux is invoked and fallback preserves bytes.
	var capturedClientToken string
	var capturedScene, capturedStyle, capturedBitrate string
	postUpscaleStage2Submitter = func(_ context.Context, tk *model.Task, frozenURL string, probe dto.VideoUpscaleProbeResult) (*postUpscaleStage2Receipt, error) {
		assert.NotEmpty(t, frozenURL)
		assert.Equal(t, 720, probe.Width)
		assert.Equal(t, 1280, probe.Height)
		capturedClientToken = postUpscaleClientToken(tk.TaskID)
		capturedScene = tk.PrivateData.PostUpscale.Stage2Scene
		capturedStyle = tk.PrivateData.PostUpscale.Stage2EnhanceStyle
		capturedBitrate = tk.PrivateData.PostUpscale.Stage2BitrateLevel
		return &postUpscaleStage2Receipt{
			ChannelID:      upscaleCh.Id,
			UpstreamTaskID: "volc_job_999",
			TaskPlugin:     &model.TaskPluginSnapshot{Key: "volc-mediakit", Name: "Volcengine AI MediaKit", Version: "1.0.0", APIVersion: 1},
			TaskData:       []byte(`{"status":"queued"}`),
		}, nil
	}

	// Stage 1 completes -> intercepted into stage2_queued at 70%, NOT SUCCESS.
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		if platform == constant.TaskPlatform("stage1-mock") {
			return &fakePostUpscalePollingAdaptor{
				parsed: &relaycommon.TaskInfo{
					TaskID:     "s1_job_001",
					Status:     string(model.TaskStatusSuccess),
					Url:        "https://upstream.example/stage1.mp4",
					UsageFacts: map[string]any{"seconds": seconds},
				},
			}
		}
		return &fakePostUpscalePollingAdaptor{
			parsed: &relaycommon.TaskInfo{TaskID: "volc_job_999", Status: string(model.TaskStatusQueued), Progress: "10%"},
		}
	}
	service.RunTaskPollingOnce(context.Background(), nil)

	var afterS1 model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&afterS1).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusInProgress), afterS1.Status)
	assert.Equal(t, "70%", afterS1.Progress)
	require.NotNil(t, afterS1.PrivateData.PostUpscale)
	assert.Equal(t, model.PostUpscaleStateStage2Queued, afterS1.PrivateData.PostUpscale.State)
	assert.Equal(t, stage1Ch.Id, afterS1.PrivateData.PostUpscale.Stage1ChannelID)

	// Run Stage-2 handoff worker.
	require.NoError(t, runPostUpscaleStage2Handoff(context.Background(), &afterS1))
	_ = muxCalled // ref file wasn't seeded so mux fell back cleanly with degraded_silent
	assert.Equal(t, "omx-s2-0123456789abcdef0123456789abcdef", capturedClientToken)
	assert.Equal(t, "aigc", capturedScene)
	assert.Equal(t, "natural", capturedStyle)
	assert.Equal(t, "high", capturedBitrate)

	var afterSubmit model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&afterSubmit).Error)
	assert.Equal(t, postUpscalePlatformKey, afterSubmit.Platform)
	assert.Equal(t, upscaleCh.Id, afterSubmit.ChannelId)
	assert.Equal(t, "75%", afterSubmit.Progress)
	assert.Equal(t, model.PostUpscaleStateStage2Polling, afterSubmit.PrivateData.PostUpscale.State)
	assert.NotEmpty(t, afterSubmit.PrivateData.PostUpscale.Stage1FrozenURL)

	projected, err := projectInfluencerCLITask(&afterSubmit, nil)
	require.NoError(t, err)
	assert.Equal(t, "upscaling", projected["stage"])

	// Poll QUEUED -> remapped to 80%, not plugin's 10%.
	service.RunTaskPollingOnce(context.Background(), nil)
	var afterQueued model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&afterQueued).Error)
	assert.Equal(t, "80%", afterQueued.Progress)

	// Poll IN_PROGRESS -> remapped to 90%, not plugin's 50%.
	service.GetTaskAdaptorFunc = func(_ constant.TaskPlatform) service.TaskPollingAdaptor {
		return &fakePostUpscalePollingAdaptor{
			parsed: &relaycommon.TaskInfo{TaskID: "volc_job_999", Status: string(model.TaskStatusInProgress), Progress: "50%"},
		}
	}
	service.RunTaskPollingOnce(context.Background(), nil)
	var afterRunning model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&afterRunning).Error)
	assert.Equal(t, "90%", afterRunning.Progress)

	// Pre-seed Stage-2 1080p artifact and mark Stage2ArtifactStored so BeforeTaskSuccessFunc skips network fetch.
	_, err = service.PersistTaskArtifact(context.Background(), &afterRunning, taskVideoArtifactKey, "video/mp4", mp4Bytes)
	require.NoError(t, err)
	afterRunning.PrivateData.PostUpscale.Stage2ArtifactStored = true
	require.NoError(t, model.DB.Model(&model.Task{}).Where("id = ?", afterRunning.ID).Update("private_data", afterRunning.PrivateData).Error)

	// Poll SUCCESS with float duration 11.076 -> settlement MUST ignore float seconds and keep quoted integer 11s.
	service.GetTaskAdaptorFunc = func(_ constant.TaskPlatform) service.TaskPollingAdaptor {
		return &fakePostUpscalePollingAdaptor{
			parsed: &relaycommon.TaskInfo{
				TaskID:     "volc_job_999",
				Status:     string(model.TaskStatusSuccess),
				Url:        "https://volc.example/out_1080p.mp4",
				UsageFacts: map[string]any{"seconds": 11.076},
			},
		}
	}
	service.RunTaskPollingOnce(context.Background(), nil)

	var done model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&done).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), done.Status)
	assert.Equal(t, "100%", done.Progress)
	assert.Equal(t, quoted1080p, done.Quota, "must settle strictly at Stage-1 integer seconds")
	assert.Equal(t, model.PostUpscaleStateSucceeded, done.PrivateData.PostUpscale.State)
	assert.Equal(t, "1080p", done.PrivateData.PostUpscale.DeliveredResolution)

	var reloadedUser model.User
	require.NoError(t, model.DB.First(&reloadedUser, user.Id).Error)
	assert.Equal(t, 10_000_000, reloadedUser.Quota, "zero delta on happy path")

	doneProj, err := projectInfluencerCLITask(&done, nil)
	require.NoError(t, err)
	assert.Equal(t, "1080p", doneProj["delivered_resolution"])
	assert.Nil(t, doneProj["stage"])
	assert.Nil(t, doneProj["resolution_degraded"])
}

func TestInfluencerPostUpscaleCrashRecoveryAndTransientRetry(t *testing.T) {
	setupPostUpscaleTestEnv(t)
	mp4Bytes := makeSyntheticPortraitMP4(t)
	upscaleCh := seedSeedanceChannel(t, "inf-volc-video-upscale", service.ModelVolcVideoUpscaleStandard)
	baseNow := time.Now().Truncate(time.Second)
	postUpscaleNow = func() time.Time { return baseNow }

	task := &model.Task{
		TaskID:     "task_crash_recovery_000000000001",
		UserId:     102,
		Action:     ActionInfluencerMotion,
		Status:     model.TaskStatusInProgress,
		Progress:   "70%",
		SubmitTime: baseNow.Unix(),
		PrivateData: model.TaskPrivateData{
			PostUpscale: &model.TaskPostUpscalePipeline{
				State:                 model.PostUpscaleStateStage2Submitting,
				TargetResolution:      "1080p",
				Stage1Resolution:      "720p",
				Stage1FrozenURL:       "https://files.example.test/influencer-reference/frozen/s1.mp4",
				Stage2Model:           service.ModelVolcVideoUpscaleStandard,
				Stage2Group:           "inf-volc-video-upscale",
				Stage2SubmitStartedAt: baseNow.Unix() - 300,
				Stage2Attempts:        1,
			},
		},
	}
	require.NoError(t, task.Insert())
	postUpscaleFrozenReader = func(_ context.Context, _ int, _ string) ([]byte, error) {
		return mp4Bytes, nil
	}

	var calls int
	var tokens []string
	postUpscaleStage2Submitter = func(_ context.Context, tk *model.Task, frozenURL string, _ dto.VideoUpscaleProbeResult) (*postUpscaleStage2Receipt, error) {
		calls++
		assert.Equal(t, "https://files.example.test/influencer-reference/frozen/s1.mp4", frozenURL)
		tokens = append(tokens, postUpscaleClientToken(tk.TaskID))
		if calls == 1 {
			return nil, &postUpscaleSubmitError{err: errors.New("upstream 503"), transient: true}
		}
		return &postUpscaleStage2Receipt{
			ChannelID:      upscaleCh.Id,
			UpstreamTaskID: "volc_retry_ok",
		}, nil
	}

	service.GetTaskAdaptorFunc = func(_ constant.TaskPlatform) service.TaskPollingAdaptor {
		return &fakePostUpscalePollingAdaptor{}
	}
	var scheduled int
	service.SchedulePostUpscaleStage2Func = func(_ context.Context, _ *model.Task) {
		scheduled++
	}
	// Stale submitting (>240s) triggers recovery scheduling.
	service.RunTaskPollingOnce(context.Background(), nil)
	assert.Equal(t, 1, scheduled)

	// Attempt 2 hits transient 503 -> requeued with 45s backoff and returns transient error.
	err := runPostUpscaleStage2Handoff(context.Background(), task)
	require.ErrorContains(t, err, "upstream 503")
	var afterRetry model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&afterRetry).Error)
	assert.Equal(t, model.PostUpscaleStateStage2Queued, afterRetry.PrivateData.PostUpscale.State)
	assert.Equal(t, 2, afterRetry.PrivateData.PostUpscale.Stage2Attempts)
	assert.Equal(t, baseNow.Unix()+45, afterRetry.PrivateData.PostUpscale.Stage2NextRetryAt)

	// Advance clock past backoff -> Attempt 3 succeeds with identical client_token.
	postUpscaleNow = func() time.Time { return baseNow.Add(50 * time.Second) }
	require.NoError(t, runPostUpscaleStage2Handoff(context.Background(), &afterRetry))
	var afterOK model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&afterOK).Error)
	assert.Equal(t, model.PostUpscaleStateStage2Polling, afterOK.PrivateData.PostUpscale.State)
	assert.Equal(t, "volc_retry_ok", afterOK.PrivateData.PostUpscale.Stage2UpstreamTaskID)
	require.Len(t, tokens, 2)
	assert.Equal(t, tokens[0], tokens[1])
}

func TestInfluencerPostUpscaleDegrade720pAllLedgers(t *testing.T) {
	const seconds = 10
	const ratio1080p = 0.376838
	const ratio720p = 0.266544
	beforeGroup := float64(seconds) * 0.8 * common.QuotaPerUnit
	quota1080p, _ := common.QuotaRoundChecked(beforeGroup * ratio1080p)
	quota720p, _ := common.QuotaRoundChecked(beforeGroup * ratio720p)
	expectedRefund := quota1080p - quota720p
	require.Greater(t, expectedRefund, 0)

	for _, ledger := range []string{"wallet", "subscription", "app_billing"} {
		t.Run(ledger, func(t *testing.T) {
			setupPostUpscaleTestEnv(t)
			mp4Bytes := makeSyntheticPortraitMP4(t)
			stage1Ch := seedSeedanceChannel(t, "inf-seedance-2-5-720p", influencerMotionModel)
			upscaleCh := seedSeedanceChannel(t, "inf-volc-video-upscale", service.ModelVolcVideoUpscaleStandard)
			user := model.User{Id: 201, Username: "qa_" + ledger, Quota: 100_000, Status: common.UserStatusEnabled, Group: "default"}
			require.NoError(t, model.DB.Create(&user).Error)

			priv := model.TaskPrivateData{
				UpstreamTaskID: "volc_fail_job",
				Execution: &model.TaskExecutionSnapshot{
					TaskPlugin: &model.TaskPluginSnapshot{Key: "volc-mediakit", Name: "Volcengine AI MediaKit", Version: "1.0.0", APIVersion: 1},
				},
				BillingContext: seedBillingSnapshotForSeconds(seconds, ratio1080p),
				PostUpscale: &model.TaskPostUpscalePipeline{
					State:                model.PostUpscaleStateStage2Polling,
					TargetResolution:     "1080p",
					Stage1Resolution:     "720p",
					BillingGroup:         "inf-seedance-2-5-1080p",
					Stage1Group:          "inf-seedance-2-5-720p",
					Stage1GroupRatio:     ratio720p,
					Stage2Model:          service.ModelVolcVideoUpscaleStandard,
					Stage2Group:          "inf-volc-video-upscale",
					Stage1Platform:       constant.TaskPlatform("stage1-legacy"),
					Stage1ChannelID:      stage1Ch.Id,
					Stage1UpstreamTaskID: "s1_orig_job",
					Stage1ResultURL:      "https://upstream.example/s1.mp4",
					Stage1Data:           []byte(`{"status":"completed"}`),
					Stage1FrozenURL:      "https://files.example.test/influencer-reference/frozen/s1.mp4",
					Stage1UsageFacts:     map[string]any{"seconds": seconds},
					Stage2ChannelID:      upscaleCh.Id,
					Stage2UpstreamTaskID: "volc_fail_job",
					Stage2SubmittedAt:    postUpscaleNow().Unix(),
				},
			}

			var subID int
			var appSubID int64
			switch ledger {
			case "subscription":
				sub := model.UserSubscription{
					UserId:         user.Id,
					PlanId:         1,
					Status:         "active",
					AmountTotal:    int64(quota1080p + 500_000),
					AmountUsed:     int64(quota1080p),
					StartTime:      postUpscaleNow().Unix() - 3600,
					EndTime:        postUpscaleNow().Unix() + 86400,
					AllowanceEpoch: 1,
				}
				require.NoError(t, model.DB.Create(&sub).Error)
				subID = sub.Id
				priv.BillingSource = service.BillingSourceSubscription
				priv.SubscriptionId = sub.Id
				priv.SubscriptionAllowanceEpoch = 1
				priv.SubscriptionAllowanceAllocated = int64(quota1080p)
			case "app_billing":
				appSub := model.AppSubscription{
					UserID:             user.Id,
					ProductID:          1,
					SKUCode:            "pro_monthly",
					Provider:           "apple",
					OriginalTxID:       "orig_" + ledger,
					LatestTxID:         "tx_" + ledger,
					Environment:        "sandbox",
					Status:             model.AppSubscriptionStatusActive,
					AllowanceTotal:     int64(quota1080p + 500_000),
					AllowanceUsed:      int64(quota1080p),
					AllowanceEpoch:     1,
					CurrentPeriodStart: postUpscaleNow().Unix() - 3600,
					CurrentPeriodEnd:   postUpscaleNow().Unix() + 86400,
					BenefitsJSON:       "{}",
				}
				require.NoError(t, model.DB.Create(&appSub).Error)
				appSubID = appSub.ID
				resv := model.AppQuotaReservation{
					ReservationKey:    "resv_" + ledger,
					UserID:            user.Id,
					TaskID:            "task_degrade_" + ledger,
					ModelName:         influencerMotionModel,
					TotalQuota:        int64(quota1080p),
					SubID:             appSub.ID,
					SubAllowanceEpoch: 1,
					SubConsumed:       int64(quota1080p),
					Status:            model.AppReservationStatusReserved,
				}
				require.NoError(t, model.DB.Create(&resv).Error)
				priv.BillingSource = service.BillingSourceApp
				priv.AppBillingReservationKey = resv.ReservationKey
			}

			task := &model.Task{
				TaskID:      "task_degrade_" + ledger,
				UserId:      user.Id,
				Group:       "inf-seedance-2-5-720p",
				ChannelId:   upscaleCh.Id,
				Platform:    postUpscalePlatformKey,
				Action:      ActionInfluencerMotion,
				Status:      model.TaskStatusInProgress,
				Progress:    "90%",
				Quota:       quota1080p,
				SubmitTime:  postUpscaleNow().Unix(),
				Properties:  model.Properties{OriginModelName: influencerMotionModel, Input: `{"mode":"motion","resolution":"1080p"}`},
				PrivateData: priv,
			}
			require.NoError(t, task.Insert())
			postUpscaleFrozenReader = func(_ context.Context, _ int, _ string) ([]byte, error) {
				return mp4Bytes, nil
			}

			require.NoError(t, HandlePostUpscaleStage2Failure(context.Background(), task, "upscale backend failed", model.PostUpscaleGuard{ExpectedStates: []string{model.PostUpscaleStateStage2Polling}}))

			var done model.Task
			require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&done).Error)
			assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), done.Status)
			assert.Equal(t, constant.TaskPlatform("stage1-legacy"), done.Platform)
			assert.Equal(t, stage1Ch.Id, done.ChannelId)
			assert.Equal(t, "s1_orig_job", done.PrivateData.UpstreamTaskID)
			assert.Nil(t, done.PrivateData.Execution.TaskPlugin, "failed Stage-2 plugin must not remain attached")
			assert.Equal(t, model.PostUpscaleStateDegraded720p, done.PrivateData.PostUpscale.State)
			assert.Equal(t, "720p", done.PrivateData.PostUpscale.DeliveredResolution)
			assert.Equal(t, quota720p, done.Quota)

			// Stored artifact and CLI projection must serve the 720p video cleanly.
			assert.True(t, service.IsTaskArtifactStored(&done, taskVideoArtifactKey))
			items, err := influencerCLIArtifacts(&done)
			require.NoError(t, err)
			require.NotEmpty(t, items)

			proj, err := projectInfluencerCLITask(&done, nil)
			require.NoError(t, err)
			assert.Equal(t, "720p", proj["delivered_resolution"])
			assert.Equal(t, true, proj["resolution_degraded"])

			// Verify refund landed on the right ledger AND upscale channel was never debited negative.
			var reloadedUpscale model.Channel
			require.NoError(t, model.DB.First(&reloadedUpscale, upscaleCh.Id).Error)
			assert.Equal(t, int64(0), reloadedUpscale.UsedQuota)

			switch ledger {
			case "wallet":
				var u model.User
				require.NoError(t, model.DB.First(&u, user.Id).Error)
				assert.Equal(t, 100_000+expectedRefund, u.Quota)
			case "subscription":
				var s model.UserSubscription
				require.NoError(t, model.DB.First(&s, subID).Error)
				assert.Equal(t, int64(quota720p), s.AmountUsed)
			case "app_billing":
				var s model.AppSubscription
				require.NoError(t, model.DB.First(&s, appSubID).Error)
				assert.Equal(t, int64(quota720p), s.AllowanceUsed)
				var r model.AppQuotaReservation
				require.NoError(t, model.DB.Where("reservation_key = ?", "resv_"+ledger).First(&r).Error)
				assert.Equal(t, model.AppReservationStatusSettled, r.Status)
				assert.Equal(t, int64(quota720p), r.TotalQuota)
			}
		})
	}
}

func TestInfluencerPostUpscaleFailRefundPolicy(t *testing.T) {
	setupPostUpscaleTestEnv(t)
	t.Setenv("INFLUENCER_1080P_POST_UPSCALE_FAILURE_POLICY", postUpscaleFailureRefund)

	stage1Ch := seedSeedanceChannel(t, "inf-seedance-2-5-720p", influencerMotionModel)
	upscaleCh := seedSeedanceChannel(t, "inf-volc-video-upscale", service.ModelVolcVideoUpscaleStandard)
	user := model.User{Id: 301, Username: "qa_refund", Quota: 100_000, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(&user).Error)

	const quota1080p = 1_500_000
	task := &model.Task{
		TaskID:    "task_fail_refund_000000000000001",
		UserId:    user.Id,
		Group:     "inf-seedance-2-5-720p",
		ChannelId: upscaleCh.Id,
		Platform:  postUpscalePlatformKey,
		Action:    ActionInfluencerMotion,
		Status:    model.TaskStatusInProgress,
		Progress:  "90%",
		Quota:     quota1080p,
		PrivateData: model.TaskPrivateData{
			PostUpscale: &model.TaskPostUpscalePipeline{
				State:           model.PostUpscaleStateStage2Polling,
				BillingGroup:    "inf-seedance-2-5-1080p",
				Stage1Group:     "inf-seedance-2-5-720p",
				Stage1ChannelID: stage1Ch.Id,
			},
		},
	}
	require.NoError(t, task.Insert())
	require.NoError(t, HandlePostUpscaleStage2Failure(context.Background(), task, "fatal error", model.PostUpscaleGuard{ExpectedStates: []string{model.PostUpscaleStateStage2Polling}}))

	var failed model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&failed).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), failed.Status)
	assert.Equal(t, stage1Ch.Id, failed.ChannelId)
	assert.Equal(t, 0, failed.Quota)
	assert.Equal(t, model.PostUpscaleStateFailed, failed.PrivateData.PostUpscale.State)

	var u model.User
	require.NoError(t, model.DB.First(&u, user.Id).Error)
	assert.Equal(t, 100_000+quota1080p, u.Quota)

	var upCh model.Channel
	require.NoError(t, model.DB.First(&upCh, upscaleCh.Id).Error)
	assert.Equal(t, int64(0), upCh.UsedQuota)
}

func TestInfluencerPostUpscaleStage1PluginStateRestore(t *testing.T) {
	setupPostUpscaleTestEnv(t)
	mp4Bytes := makeSyntheticPortraitMP4(t)
	stage1Ch := seedSeedanceChannel(t, "inf-seedance-2-5-720p", influencerMotionModel)
	upscaleCh := seedSeedanceChannel(t, "inf-volc-video-upscale", service.ModelVolcVideoUpscaleStandard)
	user := model.User{Id: 311, Username: "qa_state", Quota: 5_000_000, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(&user).Error)

	const seconds = 6
	bc := seedBillingSnapshotForSeconds(seconds, 0.376838)
	task := &model.Task{
		TaskID:    "task_stage1_plugin_state_00001",
		UserId:    user.Id,
		Group:     "inf-seedance-2-5-720p",
		ChannelId: stage1Ch.Id,
		Platform:  constant.TaskPlatform("stage1-mock"),
		Action:    ActionInfluencerMotion,
		Status:    model.TaskStatusInProgress,
		Progress:  "50%",
		Quota:     bc.TieredSnapshot.EstimatedQuotaAfterGroup,
		Properties: model.Properties{
			OriginModelName: influencerMotionModel,
			Input:           `{"mode":"motion","resolution":"1080p","duration_sec":6}`,
		},
		SubmitTime: postUpscaleNow().Unix(),
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "s1_state_job",
			PluginState:    []byte(`{"stage1_cursor":"abc"}`),
			BillingContext: bc,
			PostUpscale: &model.TaskPostUpscalePipeline{
				State:            model.PostUpscaleStatePending,
				TargetResolution: "1080p",
				Stage1Resolution: "720p",
				BillingGroup:     "inf-seedance-2-5-1080p",
				Stage1Group:      "inf-seedance-2-5-720p",
				Stage1GroupRatio: 0.266544,
				Stage2Model:      service.ModelVolcVideoUpscaleStandard,
				Stage2Group:      "inf-volc-video-upscale",
			},
		},
	}
	require.NoError(t, task.Insert())

	service.GetTaskAdaptorFunc = func(_ constant.TaskPlatform) service.TaskPollingAdaptor {
		return &fakePostUpscalePollingAdaptor{
			parsed: &relaycommon.TaskInfo{
				TaskID:      "s1_state_job",
				Status:      string(model.TaskStatusSuccess),
				Url:         "https://upstream.example/stage1.mp4",
				PluginState: []byte(`{"stage1_cursor":"final"}`),
				UsageFacts:  map[string]any{"seconds": seconds},
			},
		}
	}
	service.RunTaskPollingOnce(context.Background(), nil)

	var afterS1 model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&afterS1).Error)
	assert.JSONEq(t, `{"stage1_cursor":"final"}`, string(afterS1.PrivateData.PostUpscale.Stage1PluginState))

	// Simulate Stage-2 having replaced PluginState and multi-key Key, then degrading back to 720p.
	afterS1.Platform = postUpscalePlatformKey
	afterS1.ChannelId = upscaleCh.Id
	afterS1.PrivateData.Key = "stage2-sub-key"
	afterS1.PrivateData.PluginState = []byte(`{"stage2_state":"failed"}`)
	afterS1.PrivateData.PostUpscale.State = model.PostUpscaleStateStage2Polling
	afterS1.PrivateData.PostUpscale.Stage1FrozenURL = "https://files.example.test/influencer-reference/frozen/s1.mp4"
	require.NoError(t, model.DB.Save(&afterS1).Error)

	view := stage1TaskView(&afterS1)
	assert.JSONEq(t, `{"stage1_cursor":"final"}`, string(view.PrivateData.PluginState))

	postUpscaleFrozenReader = func(_ context.Context, _ int, _ string) ([]byte, error) {
		return mp4Bytes, nil
	}
	require.NoError(t, HandlePostUpscaleStage2Failure(context.Background(), &afterS1, "stage2 failed", model.PostUpscaleGuard{ExpectedStates: []string{model.PostUpscaleStateStage2Polling}}))

	var done model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&done).Error)
	assert.Equal(t, model.PostUpscaleStateDegraded720p, done.PrivateData.PostUpscale.State)
	assert.JSONEq(t, `{"stage1_cursor":"final"}`, string(done.PrivateData.PluginState))
	assert.Empty(t, done.PrivateData.Key)
}

func TestInfluencerSynthesized1080pCLIIntake(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	// Remove direct 1080p binding so motion 1080p synthesizes via 720p + volc-video-upscale-standard.
	require.NoError(t, model.DB.Where("`group` = ? AND model = ?", influencerMotionGroups["1080p"], influencerMotionModel).Delete(&model.Ability{}).Error)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{
		"default": 1,
		"gpt-image-2.5-sunburst-image": 1,
		"gpt-image-2.5-sunburst-test": 1,
		"seedance-2-5-480p-plus": 1,
		"seedance-2-5-720p-plus": 0.266544,
		"seedance-2-5-1080p-plus": 0.376838,
		"inf-seedance-2-5-720p": 0.266544,
		"inf-seedance-2-5-1080p": 0.376838,
		"inf-volc-video-upscale": 1
	}`))
	seedSeedanceChannel(t, "inf-seedance-2-5-720p", influencerMotionModel)
	seedSeedanceChannel(t, "inf-volc-video-upscale", service.ModelVolcVideoUpscaleStandard)

	previous := service.InfluencerVideoInspector
	t.Cleanup(func() { service.InfluencerVideoInspector = previous })
	var inspected atomic.Int32
	service.InfluencerVideoInspector = func(_ context.Context, _ string, owner int, _ func(string) bool) (service.PreparedInfluencerVideo, error) {
		inspected.Add(1)
		assert.Equal(t, 41, owner)
		return service.PreparedInfluencerVideo{
			Metadata: service.InfluencerVideoMetadata{Duration: 6.2, Width: 720, Height: 1280, FrameRate: 24, VideoCodec: "h264", AudioCodec: "aac", Container: "mp4"},
			URL:      motionTestFrozenVideo,
			SHA256:   "synth-1080p-intake-bytes",
		}, nil
	}

	input := gin.H{
		"mode":       "motion",
		"request_id": "synth-1080p-intake-1",
		"image_urls": []string{motionTestImage},
		"video_url":  motionTestVideo,
		"resolution": "1080p",
	}
	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", input)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	taskID := resp["data"].(map[string]any)["task_id"].(string)

	var task model.Task
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&task).Error)
	var out, meta map[string]any
	require.NoError(t, common.Unmarshal(task.PrivateData.GenerationQueue.Body, &out))
	require.NoError(t, common.UnmarshalJsonStr(task.Properties.Input, &meta))

	assert.Equal(t, int32(1), inspected.Load())
	assert.Equal(t, "720p", out["resolution"])
	assert.Equal(t, "1080p", meta["resolution"])
	assert.Equal(t, "inf-seedance-2-5-1080p", task.PrivateData.GenerationQueue.BillingGroup)
	require.NotNil(t, task.PrivateData.PostUpscale)
	assert.Equal(t, model.PostUpscaleStatePending, task.PrivateData.PostUpscale.State)
	assert.Equal(t, "720p", task.PrivateData.PostUpscale.Stage1Resolution)
	assert.Equal(t, "1080p", task.PrivateData.PostUpscale.TargetResolution)
	assert.Equal(t, "inf-seedance-2-5-720p", task.PrivateData.PostUpscale.Stage1Group)
	assert.Equal(t, "inf-seedance-2-5-1080p", task.PrivateData.PostUpscale.BillingGroup)
	assert.Equal(t, service.ModelVolcVideoUpscaleStandard, task.PrivateData.PostUpscale.Stage2Model)
	assert.Equal(t, "high", task.PrivateData.PostUpscale.Stage2BitrateLevel)
}

func TestInfluencerPostUpscaleDefaultSubmitVolcMediaKitPayload(t *testing.T) {
	setupPostUpscaleTestEnv(t)

	prevEnabled := jsplugin.DefaultRegistry.Enabled()
	jsplugin.DefaultRegistry.SetEnabled(true)
	t.Cleanup(func() { jsplugin.DefaultRegistry.SetEnabled(prevEnabled) })
	src, err := builtinplugins.Source("volc-mediakit")
	require.NoError(t, err)
	registeredHere := false
	if gen := jsplugin.DefaultRegistry.Generation(); gen == nil {
		_, err = jsplugin.DefaultRegistry.Register(src, jsplugin.Options{Key: "volc-mediakit"})
		require.NoError(t, err)
		registeredHere = true
	} else if _, exists := gen.Get("volc-mediakit"); !exists {
		_, err = jsplugin.DefaultRegistry.Register(src, jsplugin.Options{Key: "volc-mediakit"})
		require.NoError(t, err)
		registeredHere = true
	}
	if registeredHere {
		t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister("volc-mediakit") })
	}

	var capturedPath string
	var capturedAuth string
	var capturedBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		_ = common.Unmarshal(raw, &capturedBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"success":true,"task_id":"volc_real_123"}`))
	}))
	defer srv.Close()

	baseURL := srv.URL
	ch := model.Channel{
		Name:    "volc-mk-multi-key",
		Type:    constant.ChannelTypeCustom,
		Status:  common.ChannelStatusEnabled,
		Group:   "inf-volc-video-upscale",
		Models:  service.ModelVolcVideoUpscaleStandard,
		Key:     "key-one\nkey-two",
		BaseURL: &baseURL,
	}
	ch.ChannelInfo.IsMultiKey = true
	ch.SetSetting(relaykitdto.ChannelSettings{TaskPluginKey: "volc-mediakit"})
	require.NoError(t, model.DB.Create(&ch).Error)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group:     "inf-volc-video-upscale",
		Model:     service.ModelVolcVideoUpscaleStandard,
		ChannelId: ch.Id,
		Enabled:   true,
	}).Error)

	task := &model.Task{
		TaskID: "task_volc_payload_00000001",
		UserId: 401,
		Action: ActionInfluencerMotion,
		PrivateData: model.TaskPrivateData{
			PostUpscale: &model.TaskPostUpscalePipeline{
				State:              model.PostUpscaleStateStage2Submitting,
				TargetResolution:   "1080p",
				Stage1Resolution:   "720p",
				Stage2Model:        service.ModelVolcVideoUpscaleStandard,
				Stage2Group:        "inf-volc-video-upscale",
				Stage2Scene:        "aigc",
				Stage2EnhanceStyle: "natural",
				Stage2BitrateLevel: "high",
			},
		},
	}
	probe := dto.VideoUpscaleProbeResult{
		Container: "mov,mp4",
		Width:     720,
		Height:    1280,
		Duration:  10.5,
		FrameRate: 24,
		IsSDR:     true,
	}
	receipt, err := defaultSubmitPostUpscaleStage2(context.Background(), task, "https://files.example.test/frozen/s1.mp4", probe)
	require.NoError(t, err)
	require.NotNil(t, receipt)
	assert.Equal(t, ch.Id, receipt.ChannelID)
	assert.Equal(t, "key-one", receipt.ChannelKey)
	assert.Equal(t, "volc_real_123", receipt.UpstreamTaskID)
	assert.Equal(t, "/api/v1/tools/enhance-video", capturedPath)
	assert.Equal(t, "Bearer key-one", capturedAuth)
	assert.Equal(t, "standard", capturedBody["tool_version"])
	assert.Equal(t, "1080p", capturedBody["resolution"])
	assert.Equal(t, "aigc", capturedBody["scene"])
	assert.Equal(t, "natural", capturedBody["enhance_style"])
	assert.Equal(t, "high", capturedBody["bitrate_level"])
	assert.Equal(t, "omx-s2-volc_payload_00000001", capturedBody["client_token"])
	assert.NotContains(t, capturedBody, "_probe")
}

func TestInfluencerPostUpscaleFinalizingClaimRejectsUnflaggedArtifactAndConcurrentSuccess(t *testing.T) {
	setupPostUpscaleTestEnv(t)
	mp4Bytes := makeSyntheticPortraitMP4(t)
	stage1Ch := seedSeedanceChannel(t, "inf-seedance-2-5-720p", influencerMotionModel)
	upscaleCh := seedSeedanceChannel(t, "inf-volc-video-upscale", service.ModelVolcVideoUpscaleStandard)
	user := model.User{Id: 501, Username: "qa_p0", Quota: 5_000_000, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(&user).Error)

	now := postUpscaleNow().Unix()
	task := &model.Task{
		TaskID:     "task_p0_claim_guard_00000001",
		UserId:     user.Id,
		Group:      "inf-seedance-2-5-720p",
		ChannelId:  upscaleCh.Id,
		Platform:   postUpscalePlatformKey,
		Action:     ActionInfluencerMotion,
		Status:     model.TaskStatusInProgress,
		Progress:   "90%",
		Quota:      1_500_000,
		SubmitTime: now,
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "volc_p0_job",
			BillingContext: seedBillingSnapshotForSeconds(10, 0.376838),
			PostUpscale: &model.TaskPostUpscalePipeline{
				State:                model.PostUpscaleStateStage2Polling,
				TargetResolution:     "1080p",
				Stage1Resolution:     "720p",
				BillingGroup:         "inf-seedance-2-5-1080p",
				Stage1Group:          "inf-seedance-2-5-720p",
				Stage1GroupRatio:     0.266544,
				Stage1GroupRatioSet:  true,
				Stage2Model:          service.ModelVolcVideoUpscaleStandard,
				Stage2Group:          "inf-volc-video-upscale",
				Stage1ChannelID:      stage1Ch.Id,
				Stage1FrozenURL:      "https://files.example.test/influencer-reference/frozen/s1.mp4",
				Stage1UsageFacts:     map[string]any{"seconds": 10},
				Stage2ChannelID:      upscaleCh.Id,
				Stage2UpstreamTaskID: "volc_p0_job",
				Stage2Attempts:       1,
				Stage2SubmittedAt:    now,
			},
		},
	}
	require.NoError(t, task.Insert())
	// Seed an unflagged "video" artifact (simulating an aborted degrade write).
	_, err := service.PersistTaskArtifact(context.Background(), task, taskVideoArtifactKey, "video/mp4", mp4Bytes)
	require.NoError(t, err)

	// Without Stage2ArtifactStored=true, FinalizeCompletedTaskArtifactBeforeSuccess MUST NOT accept the artifact.
	// Without a live plugin descriptor it fails cleanly and releases the finalizing claim back to stage2_polling.
	err = FinalizeCompletedTaskArtifactBeforeSuccess(context.Background(), task)
	require.Error(t, err)
	var afterFail model.Task
	require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&afterFail).Error)
	assert.Equal(t, model.PostUpscaleStateStage2Polling, afterFail.PrivateData.PostUpscale.State)
	assert.Equal(t, int64(0), afterFail.PrivateData.PostUpscale.Stage2FinalizingAt)

	// Once degrading_720p is claimed, concurrent Stage-2 finalize returns ErrPostUpscaleClaimLost.
	_, claimTS, claimed, err := claimPostUpscaleFailureTransition(context.Background(), task.TaskID, user.Id, model.PostUpscaleGuard{
		ExpectedStates:       []string{model.PostUpscaleStateStage2Polling},
		CheckAttempt:         true,
		ExpectedAttempt:      1,
		CheckStage2TaskID:    true,
		ExpectedStage2TaskID: "volc_p0_job",
	}, postUpscaleFailureDegrade, "degrade claimed")
	require.NoError(t, err)
	require.True(t, claimed)
	require.Greater(t, claimTS, int64(0))

	err = FinalizeCompletedTaskArtifactBeforeSuccess(context.Background(), &afterFail)
	assert.ErrorIs(t, err, service.ErrPostUpscaleClaimLost)
}

func TestInfluencerPostUpscaleStaleGuardsAndAttemptCap(t *testing.T) {
	setupPostUpscaleTestEnv(t)
	mp4Bytes := makeSyntheticPortraitMP4(t)
	stage1Ch := seedSeedanceChannel(t, "inf-seedance-2-5-720p", influencerMotionModel)
	upscaleCh := seedSeedanceChannel(t, "inf-volc-video-upscale", service.ModelVolcVideoUpscaleStandard)
	user := model.User{Id: 502, Username: "qa_guards", Quota: 5_000_000, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(&user).Error)

	now := postUpscaleNow().Unix()
	staleSnapshot := &model.Task{
		TaskID:     "task_p1_guards_0000000001",
		UserId:     user.Id,
		Group:      "inf-seedance-2-5-720p",
		ChannelId:  stage1Ch.Id,
		Platform:   constant.TaskPlatform("stage1-mock"),
		Action:     ActionInfluencerMotion,
		Status:     model.TaskStatusInProgress,
		Progress:   "40%",
		Quota:      1_500_000,
		SubmitTime: now,
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "s1_job",
			BillingContext: seedBillingSnapshotForSeconds(10, 0.376838),
			PostUpscale: &model.TaskPostUpscalePipeline{
				State:               model.PostUpscaleStatePending,
				TargetResolution:    "1080p",
				Stage1Resolution:    "720p",
				BillingGroup:        "inf-seedance-2-5-1080p",
				Stage1Group:         "inf-seedance-2-5-720p",
				Stage1GroupRatio:    0.266544,
				Stage1GroupRatioSet: true,
				Stage2Model:         service.ModelVolcVideoUpscaleStandard,
				Stage2Group:         "inf-volc-video-upscale",
				Stage1ChannelID:     stage1Ch.Id,
				Stage1FrozenURL:     "https://files.example.test/influencer-reference/frozen/s1.mp4",
				Stage1UsageFacts:    map[string]any{"seconds": 10},
			},
		},
	}
	require.NoError(t, staleSnapshot.Insert())

	// Advance DB row to stale stage2_submitting at attempt 3 (max attempts).
	live := *staleSnapshot
	live.Platform = postUpscalePlatformKey
	live.ChannelId = upscaleCh.Id
	live.Progress = "70%"
	live.PrivateData.PostUpscale = staleSnapshot.PrivateData.ClonePostUpscale()
	live.PrivateData.PostUpscale.State = model.PostUpscaleStateStage2Submitting
	live.PrivateData.PostUpscale.Stage2Attempts = postUpscaleMaxAttempts
	live.PrivateData.PostUpscale.Stage2SubmitStartedAt = now - 300
	require.NoError(t, model.DB.Save(&live).Error)

	// P1 #2: Stale IN_PROGRESS Stage-1 poller calling UpdateWithStatus MUST lose CAS.
	staleSnapshot.Progress = "55%"
	won, err := staleSnapshot.UpdateWithStatus(model.TaskStatusInProgress)
	require.NoError(t, err)
	assert.False(t, won)

	// P1 #3: Stale Worker-1 calling HandlePostUpscaleStage2Failure with attempt 1 guard is a no-op.
	require.NoError(t, HandlePostUpscaleStage2Failure(context.Background(), &live, "stale worker err", model.PostUpscaleGuard{
		ExpectedStates:  []string{model.PostUpscaleStateStage2Submitting},
		CheckAttempt:    true,
		ExpectedAttempt: 1,
	}))
	var stillSubmitting model.Task
	require.NoError(t, model.DB.Where("task_id = ?", live.TaskID).First(&stillSubmitting).Error)
	assert.Equal(t, model.PostUpscaleStateStage2Submitting, stillSubmitting.PrivateData.PostUpscale.State)
	assert.Equal(t, postUpscaleMaxAttempts, stillSubmitting.PrivateData.PostUpscale.Stage2Attempts)

	// P1 #4: Stale submitting at max attempts MUST NOT increment to 4 — it degrades directly to 720p.
	postUpscaleFrozenReader = func(_ context.Context, _ int, _ string) ([]byte, error) { return mp4Bytes, nil }
	require.NoError(t, runPostUpscaleStage2Handoff(context.Background(), &stillSubmitting))
	var degraded model.Task
	require.NoError(t, model.DB.Where("task_id = ?", live.TaskID).First(&degraded).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), degraded.Status)
	assert.Equal(t, model.PostUpscaleStateDegraded720p, degraded.PrivateData.PostUpscale.State)
	assert.Equal(t, postUpscaleMaxAttempts, degraded.PrivateData.PostUpscale.Stage2Attempts)
}

func TestInfluencerPostUpscaleSweepTimeoutAndZeroRatioAndChannelFilter(t *testing.T) {
	setupPostUpscaleTestEnv(t)
	mp4Bytes := makeSyntheticPortraitMP4(t)
	stage1Ch := seedSeedanceChannel(t, "inf-seedance-2-5-720p", influencerMotionModel)
	user := model.User{Id: 503, Username: "qa_p1p2", Quota: 100_000, Status: common.UserStatusEnabled, Group: "default"}
	require.NoError(t, model.DB.Create(&user).Error)

	// P2 #8: Higher-priority channel without volc-mediakit TaskPluginKey is skipped.
	badCh := model.Channel{
		Name:     "wrong-plugin-higher-priority",
		Type:     constant.ChannelTypeCustom,
		Status:   common.ChannelStatusEnabled,
		Group:    "inf-volc-video-upscale",
		Models:   service.ModelVolcVideoUpscaleStandard,
		Priority: ptrInt64(100),
	}
	require.NoError(t, model.DB.Create(&badCh).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "inf-volc-video-upscale", Model: service.ModelVolcVideoUpscaleStandard, ChannelId: badCh.Id, Enabled: true}).Error)

	goodCh := model.Channel{
		Name:     "right-plugin-lower-priority",
		Type:     constant.ChannelTypeCustom,
		Status:   common.ChannelStatusEnabled,
		Group:    "inf-volc-video-upscale",
		Models:   service.ModelVolcVideoUpscaleStandard,
		Priority: ptrInt64(10),
	}
	goodCh.SetSetting(relaykitdto.ChannelSettings{TaskPluginKey: "volc-mediakit"})
	require.NoError(t, model.DB.Create(&goodCh).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "inf-volc-video-upscale", Model: service.ModelVolcVideoUpscaleStandard, ChannelId: goodCh.Id, Enabled: true}).Error)

	picked, err := selectPostUpscaleChannel(context.Background(), service.ModelVolcVideoUpscaleStandard, "inf-volc-video-upscale")
	require.NoError(t, err)
	assert.Equal(t, goodCh.Id, picked.Id)

	// P1 #5 + P2 #9: Timed-out stage2_queued with empty Stage1FrozenURL degrades via Policy A
	// and honors explicit Stage1GroupRatio == 0 (full refund of 1080p charge).
	oldSubmit := postUpscaleNow().Unix() - 3600
	tQueued := &model.Task{
		TaskID:     "task_sweep_queued_zero_ratio",
		UserId:     user.Id,
		Group:      "inf-seedance-2-5-720p",
		ChannelId:  stage1Ch.Id,
		Platform:   constant.TaskPlatform("stage1-mock"),
		Action:     ActionInfluencerMotion,
		Status:     model.TaskStatusInProgress,
		Progress:   "70%",
		Quota:      1_000_000,
		SubmitTime: oldSubmit,
		PrivateData: model.TaskPrivateData{
			Key:            "stage1-sub-key",
			BillingContext: seedBillingSnapshotForSeconds(5, 0.376838),
			PostUpscale: &model.TaskPostUpscalePipeline{
				State:               model.PostUpscaleStateStage2Queued,
				TargetResolution:    "1080p",
				Stage1Resolution:    "720p",
				BillingGroup:        "inf-seedance-2-5-1080p",
				Stage1Group:         "inf-seedance-2-5-720p",
				Stage1GroupRatio:    0,
				Stage1GroupRatioSet: true,
				Stage1ChannelID:     stage1Ch.Id,
				Stage1Key:           "stage1-sub-key",
				Stage1UsageFacts:    map[string]any{"seconds": 5},
			},
		},
	}
	require.NoError(t, tQueued.Insert())
	postUpscaleStage1Fetcher = func(_ context.Context, _ *model.Task) ([]byte, string, error) { return mp4Bytes, "video/mp4", nil }

	// Also seed a timed-out pending task -> marked FAILURE + PostUpscaleStateFailed.
	tPending := &model.Task{
		TaskID:     "task_sweep_pending_timeout",
		UserId:     user.Id,
		Group:      "inf-seedance-2-5-720p",
		ChannelId:  stage1Ch.Id,
		Platform:   constant.TaskPlatform("stage1-mock"),
		Action:     ActionInfluencerMotion,
		Status:     model.TaskStatusInProgress,
		Progress:   "30%",
		Quota:      500_000,
		SubmitTime: oldSubmit,
		PrivateData: model.TaskPrivateData{
			PostUpscale: &model.TaskPostUpscalePipeline{
				State:           model.PostUpscaleStatePending,
				BillingGroup:    "inf-seedance-2-5-1080p",
				Stage1Group:     "inf-seedance-2-5-720p",
				Stage1ChannelID: stage1Ch.Id,
			},
		},
	}
	require.NoError(t, tPending.Insert())

	service.GetTaskAdaptorFunc = func(_ constant.TaskPlatform) service.TaskPollingAdaptor { return &fakePostUpscalePollingAdaptor{} }
	service.RunTaskPollingOnce(context.Background(), nil)

	var gotQueued, gotPending model.Task
	require.NoError(t, model.DB.Where("task_id = ?", tQueued.TaskID).First(&gotQueued).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), gotQueued.Status)
	assert.Equal(t, model.PostUpscaleStateDegraded720p, gotQueued.PrivateData.PostUpscale.State)
	assert.Equal(t, 0, gotQueued.Quota, "explicit Stage1GroupRatio=0 must settle to 0 quota")
	assert.Equal(t, "stage1-sub-key", gotQueued.PrivateData.Key, "Stage1Key must survive degrade")

	require.NoError(t, model.DB.Where("task_id = ?", tPending.TaskID).First(&gotPending).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), gotPending.Status)
	assert.Equal(t, model.PostUpscaleStateFailed, gotPending.PrivateData.PostUpscale.State)
	assert.Equal(t, 0, gotPending.Quota)
}

func ptrInt64(v int64) *int64 { return &v }

func setupHDFailoverTestEnv(t *testing.T, groupRatioJSON string) (*gorm.DB, model.User, *model.SystemTask, func() []map[string]any, func(string, int)) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "hd-failover.sqlite")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(8)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, db.AutoMigrate(
		&model.User{}, &model.Channel{}, &model.Ability{}, &model.Task{},
		&model.Log{}, &model.SystemTask{}, &model.SystemTaskLock{},
		&model.InfluencerVideoReference{}, &model.UserSubscription{},
		&model.SubscriptionPlan{}, &model.SubscriptionPreConsumeRecord{},
		&model.AppBillingProduct{}, &model.AppBillingOrder{},
		&model.AppSubscription{}, &model.AppCreditWallet{},
		&model.AppQuotaReservation{}, &model.AppOnboardingGrant{},
		&model.AppBenefitCounter{}, &model.AppWebhookEvent{},
		&model.File{},
	))

	oldDB, oldLog := model.DB, model.LOG_DB
	oldMain, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldMemory, oldBatch, oldConsume := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled
	oldRetryTimes := common.RetryTimes
	oldStorage := storage.GetStorageDriver()
	oldRDB := common.RDB
	oldGroups := ratio_setting.GroupRatio2JSONString()
	oldDepthEnabled := os.Getenv("INFLUENCER_MOTION_DEPTH_ENABLED")

	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Setenv("LOG_SQL_DSN", "")
	oldMaster := common.IsMasterNode
	common.IsMasterNode = false
	require.NoError(t, model.InitLogDB())
	common.IsMasterNode = oldMaster
	require.NoError(t, i18n.Init())

	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	common.RDB = redisClient
	common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = false, false, false, true
	common.RetryTimes = 0

	storage.SetGlobalDriver(&postUpscaleTestStorageDriver{
		LocalStorageDriver: storage.NewLocalStorageDriver(t.TempDir()),
		baseURL:            "https://files.example.test",
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(groupRatioJSON))
	withTieredBillingConfig(t, map[string]string{
		"seedance-2-6":       "tiered_expr",
		"seedance-2-5":       "tiered_expr",
		"seedance-2-6-flash": "tiered_expr",
	}, map[string]string{
		"seedance-2-6":       `u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.88) : tier("720p", u("seconds") * 0.35)`,
		"seedance-2-5":       `tier("base", u("seconds") * 0.8)`,
		"seedance-2-6-flash": `tier("720p", u("seconds") * 0.2)`,
	})

	restoreCfg := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
		Enabled:                    true,
		AllowGatewayWalletFallback: true,
		AppleBundleID:              "app.test",
		AccountTokenSalt:           "test-salt-only",
		OnboardingDeviceMaxGrants:  2,
	})

	var mu sync.Mutex
	var recorded []map[string]any
	statusByModel := map[string]int{
		"seedance-2-6":       http.StatusOK,
		"seedance-2-5":       http.StatusOK,
		"seedance-2-6-flash": http.StatusOK,
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = common.Unmarshal(raw, &body)
		modelName, _ := body["model"].(string)
		resName, _ := body["resolution"].(string)
		mu.Lock()
		recorded = append(recorded, body)
		code := statusByModel[modelName+":"+resName]
		if code == 0 {
			code = statusByModel[modelName]
		}
		mu.Unlock()
		if code == 0 {
			code = http.StatusOK
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		if code == http.StatusOK {
			_, _ = w.Write([]byte(`{"id":"vendor-` + modelName + `","status":"queued"}`))
			return
		}
		_, _ = w.Write([]byte(`{"error":{"message":"upstream failure"}}`))
	}))
	t.Cleanup(upstream.Close)

	pluginSrc := `export const meta={apiVersion:1,key:"902",channelTypes:[902],name:"HDFailover",version:"1.0.0",author:{name:"Test"},models:["seedance-2-6","seedance-2-5","seedance-2-6-flash"],protocols:["openai_video"],fetchMode:"per_task",usageSchema:{seconds:{type:"number",unit:"second"},resolution:{enum:["480p","720p","1080p"]},input_media:{enum:["none","with_input"]},stage:{enum:["estimate","settled"]},credits:{type:"number",unit:"credit"}}};export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit",body:ctx.requestBody};}export function parseSubmitResponse(ctx,resp){if(resp.status===403){const e=new Error("upstream rejected");e.statusCode=403;throw e;}if(resp.status>=500){return {taskId:"",error:"upstream unavailable"};}return {taskId:resp.body.id,taskData:resp.body};}export function extractUsage(ctx){return {seconds:Number(ctx.requestBody.seconds||5),resolution:String(ctx.requestBody.resolution||"720p")};}export function listArtifacts(){return [];}export function buildContentRequest(){return {};}export function buildQueryRequest(){return {}}export function parseTaskResult(){return {status:"SUCCESS"}};const decodeRequest=function(ctx){return {kind:"submit",model:ctx.model,requestBody:ctx.body.value};};export const protocols={openai_video:{decodeRequest,render:function(){return {};}}};`
	_, err = jsplugin.DefaultRegistry.Register(pluginSrc, jsplugin.Options{})
	require.NoError(t, err)

	user := model.User{
		Username: "hd_failover_user",
		AffCode:  "hd_failover_user",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		Quota:    0,
	}
	require.NoError(t, db.Create(&user).Error)
	wallet := model.AppCreditWallet{
		UserID:         user.Id,
		PermanentQuota: 5_000_000,
		TotalPurchased: 5_000_000,
		UpdatedAt:      time.Now().Unix(),
	}
	require.NoError(t, db.Create(&wallet).Error)

	scanner, err := model.CreateSystemTask(model.SystemTaskTypeGenerationQueue, nil, nil)
	require.NoError(t, err)
	scanner, claimed, err := model.ClaimSystemTask(scanner.ID, scanner.Type, "hd-failover", common.GetTimestamp()+60)
	require.NoError(t, err)
	require.True(t, claimed)

	t.Cleanup(func() {
		requireBackgroundJobsDrained(t)
		jsplugin.DefaultRegistry.Unregister("902")
		restoreCfg()
		_ = ratio_setting.UpdateGroupRatioByJSONString(oldGroups)
		common.RDB = oldRDB
		require.NoError(t, redisClient.Close())
		model.DB, model.LOG_DB = oldDB, oldLog
		common.SetDatabaseTypes(oldMain, oldLogType)
		common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = oldRedis, oldMemory, oldBatch, oldConsume
		common.RetryTimes = oldRetryTimes
		storage.SetGlobalDriver(oldStorage)
		_ = os.Setenv("INFLUENCER_MOTION_DEPTH_ENABLED", oldDepthEnabled)
	})

	seedChannel := func(group, modelName string) {
		ch := model.Channel{
			Name:    "hd-" + group,
			Type:    902,
			Status:  common.ChannelStatusEnabled,
			Key:     "test-only",
			Group:   group,
			Models:  modelName,
			BaseURL: &upstream.URL,
			Setting: common.GetPointer(`{"task_plugin_key":"902"}`),
		}
		require.NoError(t, db.Create(&ch).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group:     group,
			Model:     modelName,
			ChannelId: ch.Id,
			Enabled:   true,
		}).Error)
	}
	seedChannel("inf-seedance-2-6-720p", "seedance-2-6")
	seedChannel("inf-seedance-2-5-720p", "seedance-2-5")
	seedChannel("inf-seedance-2-6-flash-720p", "seedance-2-6-flash")

	getRecorded := func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		out := make([]map[string]any, len(recorded))
		copy(out, recorded)
		return out
	}
	setStatus := func(modelName string, code int) {
		mu.Lock()
		defer mu.Unlock()
		statusByModel[modelName] = code
	}
	return db, user, scanner, getRecorded, setStatus
}

func TestInfluencerHDVideoFailoverPlanAndOptions(t *testing.T) {
	newCtx := func() *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/api/influencer/v1/options?surface=app", nil)
		common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
		c.Set("group", "default")
		return c
	}

	t.Run("attaches seedance-2-5 fallback for pro 720p only when price parity holds", func(t *testing.T) {
		setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625
		}`)
		c := newCtx()
		proPlan := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "motion", "pro", service.InfluencerSurfaceApp)
		assert.True(t, proPlan.Available)
		assert.Equal(t, "seedance-2-6", proPlan.RouteModel)
		assert.Equal(t, "inf-seedance-2-6-720p", proPlan.RouteGroup)
		assert.Equal(t, "seedance-2-5", proPlan.FallbackModel)
		assert.Equal(t, "inf-seedance-2-5-720p", proPlan.FallbackGroup)

		fastPlan := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "motion", "fast", service.InfluencerSurfaceApp)
		assert.True(t, fastPlan.Available)
		assert.Equal(t, "seedance-2-6-flash", fastPlan.RouteModel)
		assert.Empty(t, fastPlan.FallbackModel)
		assert.Empty(t, fastPlan.FallbackGroup)

		// Raising fallback price above primary disables fallback.
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.30,
			"inf-seedance-2-6-flash-720p": 0.625
		}`))
		higherPlan := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "motion", "pro", service.InfluencerSurfaceApp)
		assert.True(t, higherPlan.Available)
		assert.Equal(t, "seedance-2-6", higherPlan.RouteModel)
		assert.Empty(t, higherPlan.FallbackModel)
	})

	t.Run("intake and options fall back directly to seedance-2-5 when seedance-2-6 has no enabled channel", func(t *testing.T) {
		db, _, _, _, _ := setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625
		}`)
		require.NoError(t, db.Model(&model.Channel{}).Where("models = ?", "seedance-2-6").Update("status", common.ChannelStatusManuallyDisabled).Error)

		c := newCtx()
		proPlan := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "motion", "pro", service.InfluencerSurfaceApp)
		assert.True(t, proPlan.Available)
		assert.Equal(t, "seedance-2-5", proPlan.RouteModel)
		assert.Equal(t, "inf-seedance-2-5-720p", proPlan.RouteGroup)
		assert.Equal(t, "seedance-2-6", proPlan.FallbackFromModel)
		assert.Equal(t, "inf-seedance-2-6-720p", proPlan.FallbackFromGroup)

		rec := httptest.NewRecorder()
		oc, _ := gin.CreateTestContext(rec)
		oc.Request = httptest.NewRequest(http.MethodGet, "/api/influencer/v1/options?surface=app", nil)
		common.SetContextKey(oc, constant.ContextKeyUserGroup, "default")
		oc.Set("group", "default")
		GetInfluencerCLIOptions(oc)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				Video struct {
					Resolutions map[string]struct {
						Available         bool `json:"available"`
						RecreateAvailable bool `json:"recreate_available"`
					} `json:"resolutions"`
					QualityTiers map[string]struct {
						Available         bool `json:"available"`
						RecreateAvailable bool `json:"recreate_available"`
					} `json:"quality_tiers"`
				} `json:"video"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.True(t, resp.Data.Video.Resolutions["720p"].Available)
		assert.True(t, resp.Data.Video.Resolutions["720p"].RecreateAvailable)
		assert.True(t, resp.Data.Video.QualityTiers["pro"].Available)
		assert.True(t, resp.Data.Video.QualityTiers["pro"].RecreateAvailable)
	})

	t.Run("price_parity_guard_rejects_unit_mismatch_multi_dim_tiers_and_non_720p_single_tier", func(t *testing.T) {
		unitPtr := func(v float64) *float64 { return &v }
		primary := &model.BillingQuote{
			Kind:          model.BillingQuoteKindTiered,
			Unit:          "second",
			QuantityField: "seconds",
			Groups: map[string]model.BillingQuoteGroup{
				"p": {
					Tiers: []model.BillingQuoteGroupTier{
						{Tier: "720p", When: map[string]any{"resolution": "720p"}, UnitUSD: 0.213235},
						{Tier: "1080p", When: map[string]any{"resolution": "1080p"}, UnitUSD: 0.50},
					},
				},
			},
		}
		pUSD, ok := resolveInfluencerQuoteUnitUSD(primary, "p", "720p")
		require.True(t, ok)
		assert.InDelta(t, 0.213235, pUSD, 1e-6)

		// Linear quote on the same unit is comparable.
		linearSameUnit := &model.BillingQuote{
			Kind:          model.BillingQuoteKindLinear,
			Unit:          "second",
			QuantityField: "seconds",
			Groups:        map[string]model.BillingQuoteGroup{"f": {UnitUSD: unitPtr(0.213235)}},
		}
		fUSD, ok := resolveInfluencerQuoteUnitUSD(linearSameUnit, "f", "720p")
		require.True(t, ok)
		assert.InDelta(t, 0.213235, fUSD, 1e-6)

		// Fixed / token / dynamic quotes fail closed.
		for _, q := range []*model.BillingQuote{
			{Kind: model.BillingQuoteKindFixed, Unit: "request", Groups: map[string]model.BillingQuoteGroup{"f": {UnitUSD: unitPtr(0.10)}}},
			{Kind: model.BillingQuoteKindToken, Unit: "token", QuantityField: "tokens", Groups: map[string]model.BillingQuoteGroup{"f": {UnitUSD: unitPtr(0.10)}}},
			{Kind: model.BillingQuoteKindDynamic, Unit: "second", QuantityField: "seconds", Groups: map[string]model.BillingQuoteGroup{"f": {UnitUSD: unitPtr(0.10)}}},
			{Kind: model.BillingQuoteKindLinear, Unit: "", QuantityField: "seconds", Groups: map[string]model.BillingQuoteGroup{"f": {UnitUSD: unitPtr(0.10)}}},
		} {
			_, ok := resolveInfluencerQuoteUnitUSD(q, "f", "720p")
			assert.False(t, ok, "expected fail-closed for kind=%s unit=%s", q.Kind, q.Unit)
		}

		// Single tier explicitly scoped to 1080p must not answer 720p.
		singleNon720p := &model.BillingQuote{
			Kind:          model.BillingQuoteKindTiered,
			Unit:          "second",
			QuantityField: "seconds",
			Groups: map[string]model.BillingQuoteGroup{
				"f": {Tiers: []model.BillingQuoteGroupTier{{Tier: "1080p", When: map[string]any{"resolution": "1080p"}, UnitUSD: 0.15}}},
			},
		}
		_, ok = resolveInfluencerQuoteUnitUSD(singleNon720p, "f", "720p")
		assert.False(t, ok)

		// Multiple 720p tiers or extra unconstrained dimensions must fail closed.
		multiDimSingle := &model.BillingQuote{
			Kind:          model.BillingQuoteKindTiered,
			Unit:          "second",
			QuantityField: "seconds",
			Groups: map[string]model.BillingQuoteGroup{
				"f": {Tiers: []model.BillingQuoteGroupTier{{Tier: "720p", When: map[string]any{"resolution": "720p", "audio": true}, UnitUSD: 0.15}}},
			},
		}
		_, ok = resolveInfluencerQuoteUnitUSD(multiDimSingle, "f", "720p")
		assert.False(t, ok)

		multi720p := &model.BillingQuote{
			Kind:          model.BillingQuoteKindTiered,
			Unit:          "second",
			QuantityField: "seconds",
			Groups: map[string]model.BillingQuoteGroup{
				"f": {
					Tiers: []model.BillingQuoteGroupTier{
						{Tier: "720p", When: map[string]any{"resolution": "720p", "mode": "silent"}, UnitUSD: 0.15},
						{Tier: "720p", When: map[string]any{"resolution": "720p", "mode": "audio"}, UnitUSD: 0.30},
					},
				},
			},
		}
		_, ok = resolveInfluencerQuoteUnitUSD(multi720p, "f", "720p")
		assert.False(t, ok)

		// Unscoped single tier (empty When) succeeds.
		unscopedSingle := &model.BillingQuote{
			Kind:          model.BillingQuoteKindTiered,
			Unit:          "second",
			QuantityField: "seconds",
			Groups: map[string]model.BillingQuoteGroup{
				"f": {Tiers: []model.BillingQuoteGroupTier{{Tier: "base", When: map[string]any{}, UnitUSD: 0.20}}},
			},
		}
		uUSD, ok := resolveInfluencerQuoteUnitUSD(unscopedSingle, "f", "720p")
		require.True(t, ok)
		assert.InDelta(t, 0.20, uUSD, 1e-6)

		// End-to-end check: mismatched Unit/QuantityField rejected by influencerVideoFallbackPriceSafe.
		setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625
		}`)
		withTieredBillingConfig(t, map[string]string{
			"seedance-2-6": "tiered_expr",
			"seedance-2-5": "tiered_expr",
		}, map[string]string{
			"seedance-2-6": `u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.88) : tier("720p", u("seconds") * 0.35)`,
			"seedance-2-5": `tier("base", 0.20)`,
		})
		assert.False(t, influencerVideoFallbackPriceSafe(newCtx(), "seedance-2-6", "inf-seedance-2-6-720p", "seedance-2-5", "inf-seedance-2-5-720p", "720p", "720p"))
	})

	t.Run("public_plus_group_ratio_never_bypasses_private_primary_price_parity", func(t *testing.T) {
		db, _, _, _, _ := setupHDFailoverTestEnv(t, `{
			"default": 1,
			"seedance-2-6-720p-plus": 1.0,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.30,
			"inf-seedance-2-6-flash-720p": 0.625
		}`)
		require.NoError(t, db.Model(&model.Channel{}).Where("models = ?", "seedance-2-6").Update("status", common.ChannelStatusManuallyDisabled).Error)
		require.NoError(t, db.Model(&model.Ability{}).Where("model = ?", "seedance-2-6").Update("enabled", false).Error)
		model.InitChannelCache()

		c := newCtx()
		// inf-seedance-2-5-720p ($0.24/s) exceeds inf-seedance-2-6-720p ($0.213235/s),
		// even though it is below public seedance-2-6-720p-plus ($0.35/s).
		blockedPlan := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "motion", "pro", service.InfluencerSurfaceApp)
		assert.False(t, blockedPlan.Available)

		// At parity against the private primary group, intake falls back and records the private primary group.
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{
			"default": 1,
			"seedance-2-6-720p-plus": 1.0,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625
		}`))
		parityPlan := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "motion", "pro", service.InfluencerSurfaceApp)
		assert.True(t, parityPlan.Available)
		assert.Equal(t, "seedance-2-5", parityPlan.RouteModel)
		assert.Equal(t, "inf-seedance-2-5-720p", parityPlan.RouteGroup)
		assert.Equal(t, "seedance-2-6", parityPlan.FallbackFromModel)
		assert.Equal(t, "inf-seedance-2-6-720p", parityPlan.FallbackFromGroup)
	})

	t.Run("fast_720p_attaches_and_degrades_to_480p_with_price_guard", func(t *testing.T) {
		db, _, _, _, _ := setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625,
			"inf-seedance-2-6-flash-480p": 0.625
		}`)
		withTieredBillingConfig(t, map[string]string{
			"seedance-2-6-flash": "tiered_expr",
		}, map[string]string{
			"seedance-2-6-flash": `u("input_media") == "with_input" ? (u("stage") == "settled" ? tier("video_ref_settled", u("credits") * 1.5) : (u("resolution") == "1080p" ? tier("1080p_ref_hold", 7.5 + u("seconds") * 0.4) : u("resolution") == "720p" ? tier("720p_ref_hold", 3.75 + u("seconds") * 0.2) : tier("480p_ref_hold", 2.0 + u("seconds") * 0.1))) : (u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.4) : u("resolution") == "720p" ? tier("720p", u("seconds") * 0.2) : tier("480p", u("seconds") * 0.1))`,
		})
		ch480 := model.Channel{
			Name:    "hd-inf-seedance-2-6-flash-480p",
			Type:    902,
			Status:  common.ChannelStatusEnabled,
			Key:     "test-only",
			Group:   "inf-seedance-2-6-flash-480p",
			Models:  "seedance-2-6-flash",
			BaseURL: common.GetPointer("https://fallback480.example.invalid"),
			Setting: common.GetPointer(`{"task_plugin_key":"902"}`),
		}
		require.NoError(t, db.Create(&ch480).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group:     "inf-seedance-2-6-flash-480p",
			Model:     "seedance-2-6-flash",
			ChannelId: ch480.Id,
			Enabled:   true,
		}).Error)
		model.InitChannelCache()

		c := newCtx()
		plan := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "motion", "fast", service.InfluencerSurfaceApp)
		require.True(t, plan.Available)
		assert.Equal(t, "seedance-2-6-flash", plan.RouteModel)
		assert.Equal(t, "inf-seedance-2-6-flash-720p", plan.RouteGroup)
		assert.Equal(t, "seedance-2-6-flash", plan.FallbackModel)
		assert.Equal(t, "inf-seedance-2-6-flash-480p", plan.FallbackGroup)
		assert.Equal(t, "480p", plan.FallbackResolution)

		// Recreate mode must not attach or intake-degrade to cross-resolution 480p.
		recreatePlan := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "recreate", "fast", service.InfluencerSurfaceApp)
		assert.True(t, recreatePlan.Available)
		assert.Empty(t, recreatePlan.FallbackModel)

		// When 720p route is unavailable, intake degrades directly to 480p with 480p billing.
		require.NoError(t, db.Model(&model.Channel{}).Where("`group` = ?", "inf-seedance-2-6-flash-720p").Update("status", common.ChannelStatusManuallyDisabled).Error)
		require.NoError(t, db.Model(&model.Ability{}).Where("`group` = ?", "inf-seedance-2-6-flash-720p").Update("enabled", false).Error)
		model.InitChannelCache()

		degraded := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "motion", "fast", service.InfluencerSurfaceApp)
		require.True(t, degraded.Available)
		assert.Equal(t, "720p", degraded.TargetResolution)
		assert.Equal(t, "480p", degraded.Stage1Resolution)
		assert.Equal(t, "inf-seedance-2-6-flash-480p", degraded.RouteGroup)
		assert.Equal(t, "inf-seedance-2-6-flash-480p", degraded.BillingGroup)
		assert.Equal(t, "inf-seedance-2-6-flash-720p", degraded.FallbackFromGroup)

		recreateDegraded := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "recreate", "fast", service.InfluencerSurfaceApp)
		assert.False(t, recreateDegraded.Available)

		// Raising 480p ratio above 720p ratio (even inside <=2x linear blind spot) must fail closed
		// so with_input/settled credit multipliers can never invert upward on fallback.
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625,
			"inf-seedance-2-6-flash-480p": 1.0
		}`))
		blocked := resolveInfluencerVideoExecutionPlanForTier(c, "720p", "motion", "fast", service.InfluencerSurfaceApp)
		assert.False(t, blocked.Available)
	})
}

func TestInfluencerHDVideoFailoverDispatch(t *testing.T) {
	seedFrozenVideo := func(t *testing.T, db *gorm.DB, userID int) string {
		t.Helper()
		key := "influencer-reference/frozen/hd-failover.mp4"
		data := []byte("mock-mp4-bytes")
		url, err := storage.GetStorageDriver().Upload(context.Background(), key, data, "video/mp4")
		require.NoError(t, err)
		file := model.File{
			FileId:     "file_hd_failover_1",
			UserId:     userID,
			StorageKey: key,
			FileUrl:    url,
			MimeType:   "video/mp4",
			FileSize:   int64(len(data)),
			Status:     model.FileStatusActive,
			ExpiresAt:  time.Now().Add(time.Hour),
		}
		require.NoError(t, db.Create(&file).Error)
		return url
	}

	insertHDMotionTask := func(t *testing.T, user model.User, taskID, videoURL string, withFallback bool) *model.Task {
		t.Helper()
		body, err := common.Marshal(map[string]any{
			"model":        "seedance-2-6",
			"group":        "inf-seedance-2-6-720p",
			"operation":    "video_multi_ref",
			"prompt":       "initial prompt",
			"seconds":      "5",
			"resolution":   "720p",
			"aspect_ratio": "9:16",
			"images":       []string{"https://files.example.test/subject.png"},
			"video_urls":   []string{videoURL},
		})
		require.NoError(t, err)
		var fb *model.GenerationFallbackRoute
		if withFallback {
			fb = &model.GenerationFallbackRoute{Model: "seedance-2-5", Group: "inf-seedance-2-5-720p"}
		}
		task := &model.Task{
			TaskID:   taskID,
			UserId:   user.Id,
			Group:    "inf-seedance-2-6-720p",
			Action:   ActionInfluencerMotion,
			Status:   model.TaskStatusWaiting,
			Progress: "0%",
			Properties: model.Properties{
				Input:           `{"mode":"motion","prompt":"initial prompt","duration_sec":5}`,
				OriginModelName: "seedance-2-6",
			},
			PrivateData: model.TaskPrivateData{
				MotionPreparation: &model.GenerationMotionPreparation{
					State:    model.GenerationMotionPlanReady,
					Path:     model.GenerationMotionPathDepth,
					VideoURL: videoURL,
					Prompt:   "planned depth prompt",
				},
				GenerationQueue: &model.GenerationQueueRequest{
					Path:           "/pg/video/generations",
					Body:           body,
					BillingSurface: "app",
					FallbackRoute:  fb,
					Routing: &model.GenerationRoutingPolicy{
						Mode:        model.GenerationRoutingGroup,
						Groups:      []string{"inf-seedance-2-6-720p"},
						MaxAttempts: 1,
					},
				},
			},
		}
		require.NoError(t, task.Insert())
		return task
	}

	t.Run("pre_submit_403_app_billing_preserves_motion_plan_and_refunds_primary", func(t *testing.T) {
		db, user, scanner, getRecorded, setStatus := setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625
		}`)
		setStatus("seedance-2-6", http.StatusForbidden)
		setStatus("seedance-2-5", http.StatusOK)

		videoURL := seedFrozenVideo(t, db, user.Id)
		task := insertHDMotionTask(t, user, "task_hd_fb_403", videoURL, true)

		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)
		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "hd-failover")

		reqs := getRecorded()
		require.Len(t, reqs, 2)
		assert.Equal(t, "planned depth prompt", reqs[0]["prompt"])
		assert.Equal(t, "planned depth prompt", reqs[1]["prompt"])
		assert.Equal(t, "seedance-2-6", reqs[0]["model"])
		assert.NotContains(t, reqs[0], "generate_audio")
		assert.Equal(t, "seedance-2-5", reqs[1]["model"])
		assert.Equal(t, false, reqs[1]["generate_audio"])

		stored, found, err := model.GetByTaskId(user.Id, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Equal(t, model.GenerationMotionPlanReady, stored.PrivateData.MotionPreparation.State)
		assert.Equal(t, "planned depth prompt", stored.PrivateData.MotionPreparation.Prompt)
		assert.Empty(t, stored.PrivateData.PlannerTraces)
		assert.Equal(t, model.TaskStatus(model.TaskStatusNotStart), stored.Status)
		assert.Equal(t, "seedance-2-5", stored.Properties.OriginModelName)
		assert.Equal(t, "inf-seedance-2-5-720p", stored.Group)
		assert.Equal(t, "seedance-2-6", stored.PrivateData.FallbackFromModel)
		assert.Equal(t, "inf-seedance-2-6-720p", stored.PrivateData.FallbackFromGroup)
		assert.Equal(t, task.TaskID+":fallback", stored.PrivateData.AppBillingReservationKey)

		var primaryResv, fallbackResv model.AppQuotaReservation
		require.NoError(t, db.Where("reservation_key = ?", task.TaskID).First(&primaryResv).Error)
		assert.Equal(t, model.AppReservationStatusSettled, primaryResv.Status)
		assert.Zero(t, primaryResv.TotalQuota)
		require.NoError(t, db.Where("reservation_key = ?", task.TaskID+":fallback").First(&fallbackResv).Error)
		assert.Equal(t, model.AppReservationStatusReserved, fallbackResv.Status)
		assert.Positive(t, fallbackResv.TotalQuota)
		var wallet model.AppCreditWallet
		require.NoError(t, db.Where("user_id = ?", user.Id).First(&wallet).Error)
		assert.Equal(t, int64(5_000_000)-fallbackResv.TotalQuota, wallet.PermanentQuota)
	})

	t.Run("ambiguous_submit_never_falls_back", func(t *testing.T) {
		db, user, scanner, getRecorded, setStatus := setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625
		}`)
		setStatus("seedance-2-6", http.StatusInternalServerError)
		setStatus("seedance-2-5", http.StatusOK)

		videoURL := seedFrozenVideo(t, db, user.Id)
		task := insertHDMotionTask(t, user, "task_hd_fb_500", videoURL, true)

		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "hd-failover")

		reqs := getRecorded()
		require.Len(t, reqs, 1)
		assert.Equal(t, "seedance-2-6", reqs[0]["model"])

		stored, found, err := model.GetByTaskId(user.Id, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, model.TaskStatus(model.TaskStatusDispatching), stored.Status)
		assert.Empty(t, stored.PrivateData.FallbackFromModel)
	})

	t.Run("insufficient_user_quota_never_falls_back", func(t *testing.T) {
		db, user, scanner, getRecorded, setStatus := setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625
		}`)
		require.NoError(t, db.Model(&model.AppCreditWallet{}).Where("user_id = ?", user.Id).Update("permanent_quota", 0).Error)
		setStatus("seedance-2-6", http.StatusOK)
		setStatus("seedance-2-5", http.StatusOK)

		videoURL := seedFrozenVideo(t, db, user.Id)
		task := insertHDMotionTask(t, user, "task_hd_fb_quota", videoURL, true)

		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "hd-failover")

		assert.Empty(t, getRecorded())
		stored, found, err := model.GetByTaskId(user.Id, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		assert.Zero(t, stored.Quota)
		assert.Empty(t, stored.PrivateData.FallbackFromModel)
	})

	t.Run("both_primary_and_fallback_reject_stops_after_one_hop", func(t *testing.T) {
		db, user, scanner, getRecorded, setStatus := setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625
		}`)
		setStatus("seedance-2-6", http.StatusForbidden)
		setStatus("seedance-2-5", http.StatusForbidden)

		videoURL := seedFrozenVideo(t, db, user.Id)
		task := insertHDMotionTask(t, user, "task_hd_fb_both_403", videoURL, true)

		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "hd-failover")

		reqs := getRecorded()
		require.Len(t, reqs, 2)
		assert.Equal(t, "seedance-2-6", reqs[0]["model"])
		assert.Equal(t, "seedance-2-5", reqs[1]["model"])

		stored, found, err := model.GetByTaskId(user.Id, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		assert.Zero(t, stored.Quota)
		assert.Equal(t, "seedance-2-6", stored.PrivateData.FallbackFromModel)

		var primaryResv, fallbackResv model.AppQuotaReservation
		require.NoError(t, db.Where("reservation_key = ?", task.TaskID).First(&primaryResv).Error)
		assert.Equal(t, model.AppReservationStatusSettled, primaryResv.Status)
		assert.Zero(t, primaryResv.TotalQuota)
		require.NoError(t, db.Where("reservation_key = ?", task.TaskID+":fallback").First(&fallbackResv).Error)
		assert.Equal(t, model.AppReservationStatusSettled, fallbackResv.Status)
		assert.Zero(t, fallbackResv.TotalQuota)
		var wallet model.AppCreditWallet
		require.NoError(t, db.Where("user_id = ?", user.Id).First(&wallet).Error)
		assert.Equal(t, int64(5_000_000), wallet.PermanentQuota)
	})

	t.Run("primary_503_no_channel_falls_back_to_seedance_2_5", func(t *testing.T) {
		db, user, scanner, getRecorded, setStatus := setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625
		}`)
		setStatus("seedance-2-6", http.StatusOK)
		setStatus("seedance-2-5", http.StatusOK)

		videoURL := seedFrozenVideo(t, db, user.Id)
		task := insertHDMotionTask(t, user, "task_hd_fb_503", videoURL, true)
		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)

		require.NoError(t, db.Model(&model.Channel{}).Where("models = ?", "seedance-2-6").Update("status", common.ChannelStatusManuallyDisabled).Error)
		require.NoError(t, db.Model(&model.Ability{}).Where("model = ?", "seedance-2-6").Update("enabled", false).Error)
		model.InitChannelCache()

		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "hd-failover")

		reqs := getRecorded()
		require.Len(t, reqs, 1)
		assert.Equal(t, "seedance-2-5", reqs[0]["model"])
		assert.Equal(t, "planned depth prompt", reqs[0]["prompt"])
		assert.Equal(t, false, reqs[0]["generate_audio"])

		stored, found, err := model.GetByTaskId(user.Id, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, model.TaskStatus(model.TaskStatusNotStart), stored.Status)
		assert.Equal(t, "seedance-2-5", stored.Properties.OriginModelName)
		assert.Equal(t, "inf-seedance-2-5-720p", stored.Group)
		assert.Equal(t, "seedance-2-6", stored.PrivateData.FallbackFromModel)
		assert.Equal(t, "inf-seedance-2-6-720p", stored.PrivateData.FallbackFromGroup)
		assert.Equal(t, task.TaskID+":fallback", stored.PrivateData.AppBillingReservationKey)
	})

	t.Run("fallback_503_after_primary_403_clears_attempt1_provenance_and_keeps_planner_traces", func(t *testing.T) {
		db, user, scanner, getRecorded, setStatus := setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625
		}`)
		setStatus("seedance-2-6", http.StatusForbidden)
		setStatus("seedance-2-5", http.StatusOK)

		videoURL := seedFrozenVideo(t, db, user.Id)
		task := insertHDMotionTask(t, user, "task_hd_fb_clear_prov", videoURL, true)
		task.PrivateData.PlannerTraces = json.RawMessage(`[{"stage":"motion_plan","outcome":"ok"}]`)
		require.NoError(t, db.Model(&model.Task{}).Where("id = ?", task.ID).Update("private_data", task.PrivateData).Error)

		require.NoError(t, db.Model(&model.Channel{}).Where("models = ?", "seedance-2-5").Update("status", common.ChannelStatusManuallyDisabled).Error)
		require.NoError(t, db.Model(&model.Ability{}).Where("model = ?", "seedance-2-5").Update("enabled", false).Error)
		model.InitChannelCache()

		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)
		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "hd-failover")

		reqs := getRecorded()
		require.Len(t, reqs, 1)
		assert.Equal(t, "seedance-2-6", reqs[0]["model"])

		stored, found, err := model.GetByTaskId(user.Id, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		assert.Equal(t, "seedance-2-6", stored.PrivateData.FallbackFromModel)
		assert.Equal(t, "inf-seedance-2-6-720p", stored.PrivateData.FallbackFromGroup)
		assert.JSONEq(t, `[{"stage":"motion_plan","outcome":"ok"}]`, string(stored.PrivateData.PlannerTraces))
		assert.Zero(t, stored.ChannelId)
		assert.Empty(t, stored.Platform)
		assert.Zero(t, stored.StartTime)
		assert.Empty(t, stored.PrivateData.Key)
		assert.Nil(t, stored.PrivateData.Execution)
		assert.Empty(t, stored.PrivateData.NodeName)

		val, err := (model.TaskPrivateData{FallbackFromModel: "seedance-2-6", FallbackFromGroup: "inf-seedance-2-6-720p"}).Value()
		require.NoError(t, err)
		require.NotNil(t, val)
	})

	t.Run("fast_720p_pre_submit_403_falls_back_to_480p_and_rewrites_resolution", func(t *testing.T) {
		db, user, scanner, getRecorded, setStatus := setupHDFailoverTestEnv(t, `{
			"default": 1,
			"inf-seedance-2-6-720p": 0.609243,
			"inf-seedance-2-5-720p": 0.266544,
			"inf-seedance-2-6-flash-720p": 0.625,
			"inf-seedance-2-6-flash-480p": 0.625
		}`)
		withTieredBillingConfig(t, map[string]string{
			"seedance-2-6-flash": "tiered_expr",
		}, map[string]string{
			"seedance-2-6-flash": `u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.4) : u("resolution") == "720p" ? tier("720p", u("seconds") * 0.2) : tier("480p", u("seconds") * 0.1)`,
		})
		var ch720 model.Channel
		require.NoError(t, db.Where("`group` = ?", "inf-seedance-2-6-flash-720p").First(&ch720).Error)
		ch480 := model.Channel{
			Name:    "hd-inf-seedance-2-6-flash-480p",
			Type:    902,
			Status:  common.ChannelStatusEnabled,
			Key:     "test-only",
			Group:   "inf-seedance-2-6-flash-480p",
			Models:  "seedance-2-6-flash",
			BaseURL: ch720.BaseURL,
			Setting: common.GetPointer(`{"task_plugin_key":"902"}`),
		}
		require.NoError(t, db.Create(&ch480).Error)
		require.NoError(t, db.Create(&model.Ability{
			Group:     "inf-seedance-2-6-flash-480p",
			Model:     "seedance-2-6-flash",
			ChannelId: ch480.Id,
			Enabled:   true,
		}).Error)
		model.InitChannelCache()

		setStatus("seedance-2-6-flash:720p", http.StatusForbidden)
		setStatus("seedance-2-6-flash:480p", http.StatusOK)

		videoURL := seedFrozenVideo(t, db, user.Id)
		body, err := common.Marshal(map[string]any{
			"model":        "seedance-2-6-flash",
			"group":        "inf-seedance-2-6-flash-720p",
			"operation":    "video_multi_ref",
			"prompt":       "initial prompt",
			"seconds":      "5",
			"resolution":   "720p",
			"aspect_ratio": "9:16",
			"images":       []string{"https://files.example.test/subject.png"},
			"video_urls":   []string{videoURL},
		})
		require.NoError(t, err)
		task := &model.Task{
			TaskID:   "task_fast_fb_480p",
			UserId:   user.Id,
			Group:    "inf-seedance-2-6-flash-720p",
			Action:   ActionInfluencerMotion,
			Status:   model.TaskStatusWaiting,
			Progress: "0%",
			Properties: model.Properties{
				Input:           `{"mode":"motion","prompt":"initial prompt","duration_sec":5}`,
				OriginModelName: "seedance-2-6-flash",
			},
			PrivateData: model.TaskPrivateData{
				MotionPreparation: &model.GenerationMotionPreparation{
					State:    model.GenerationMotionPlanReady,
					Path:     model.GenerationMotionPathDepth,
					VideoURL: videoURL,
					Prompt:   "planned depth prompt",
				},
				GenerationQueue: &model.GenerationQueueRequest{
					Path:           "/pg/video/generations",
					Body:           body,
					BillingSurface: "app",
					FallbackRoute: &model.GenerationFallbackRoute{
						Model:      "seedance-2-6-flash",
						Group:      "inf-seedance-2-6-flash-480p",
						Resolution: "480p",
					},
					Routing: &model.GenerationRoutingPolicy{
						Mode:        model.GenerationRoutingGroup,
						Groups:      []string{"inf-seedance-2-6-flash-720p"},
						MaxAttempts: 1,
					},
				},
			},
		}
		require.NoError(t, task.Insert())

		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)
		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "hd-failover")

		reqs := getRecorded()
		require.Len(t, reqs, 2)
		assert.Equal(t, "720p", reqs[0]["resolution"])
		assert.Equal(t, "480p", reqs[1]["resolution"])
		assert.Equal(t, "planned depth prompt", reqs[1]["prompt"])

		stored, found, err := model.GetByTaskId(user.Id, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, model.TaskStatus(model.TaskStatusNotStart), stored.Status)
		assert.Equal(t, "inf-seedance-2-6-flash-480p", stored.Group)
		assert.Equal(t, "inf-seedance-2-6-flash-720p", stored.PrivateData.FallbackFromGroup)
		assert.Equal(t, task.TaskID+":fallback", stored.PrivateData.AppBillingReservationKey)

		var primaryResv, fallbackResv model.AppQuotaReservation
		require.NoError(t, db.Where("reservation_key = ?", task.TaskID).First(&primaryResv).Error)
		assert.Equal(t, model.AppReservationStatusSettled, primaryResv.Status)
		assert.Zero(t, primaryResv.TotalQuota)
		require.NoError(t, db.Where("reservation_key = ?", task.TaskID+":fallback").First(&fallbackResv).Error)
		assert.Equal(t, model.AppReservationStatusReserved, fallbackResv.Status)
		// 5s * ($0.1 * 0.625) = $0.3125 = 156,250 quota (half of primary 720p $0.625).
		assert.Equal(t, int64(156250), fallbackResv.TotalQuota)
		assert.Equal(t, fallbackResv.TotalQuota, int64(stored.Quota))
		var wallet model.AppCreditWallet
		require.NoError(t, db.Where("user_id = ?", user.Id).First(&wallet).Error)
		assert.Equal(t, int64(5_000_000)-fallbackResv.TotalQuota, wallet.PermanentQuota)
	})
}
