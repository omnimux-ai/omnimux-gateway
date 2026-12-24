package controller

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/relay"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/perf_metrics_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFinalizeDepthMotionAudioBeforeSuccessAndVideoProxy(t *testing.T) {
	silentVideoBytes := []byte("\x00\x00\x00\x18ftypisom-silent-upstream")
	muxedVideoBytes := []byte("\x00\x00\x00\x18ftypisom-muxed-with-ref-audio")
	refBytes := []byte("\x00\x00\x00\x18ftypisom-frozen-reference")

	var serveUpstreamVideoStatus atomic.Int32
	serveUpstreamVideoStatus.Store(http.StatusOK)

	var upstreamServer *httptest.Server
	upstreamServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/videos/upstream-depth-1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"upstream-depth-1","object":"video","status":"completed","progress":100,"video_url":"` + upstreamServer.URL + `/dl/raw.mp4"}`))
		case "/dl/raw.mp4", "/v1/videos/upstream-depth-1/content":
			status := int(serveUpstreamVideoStatus.Load())
			if status != http.StatusOK {
				w.WriteHeader(status)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(silentVideoBytes)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstreamServer.Close()

	db, dialect := openTaskDialectDatabase(t, &model.Task{}, &model.Channel{}, &model.User{}, &model.File{}, &model.Log{})
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldMemory, oldBatch, oldConsume := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled
	oldPerfEnabled := strconv.FormatBool(perf_metrics_setting.GetSetting().Enabled)
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(dialect, dialect)
	common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = false, false, false, false
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"perf_metrics_setting.enabled": "false",
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"perf_metrics_setting.enabled": oldPerfEnabled,
		}))
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled = oldRedis, oldMemory, oldBatch, oldConsume
	})
	require.NoError(t, i18n.Init())
	t.Cleanup(service.InitHttpClient)
	allowPrivateTaskMediaTest(t)

	user := model.User{
		Username: "mux-owner",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		Quota:    100000,
	}
	require.NoError(t, db.Create(&user).Error)
	driver := generationMaterialStore(t)

	prevRegistryEnabled := jsplugin.DefaultRegistry.Enabled()
	jsplugin.DefaultRegistry.SetEnabled(true)
	t.Cleanup(func() { jsplugin.DefaultRegistry.SetEnabled(prevRegistryEnabled) })
	if gen := jsplugin.DefaultRegistry.Generation(); gen == nil {
		soraSrc, srcErr := builtinplugins.Source("sora")
		require.NoError(t, srcErr)
		_, regErr := jsplugin.DefaultRegistry.Register(soraSrc, jsplugin.Options{})
		require.NoError(t, regErr)
		t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister("sora") })
	} else if _, exists := gen.Get("sora"); !exists {
		soraSrc, srcErr := builtinplugins.Source("sora")
		require.NoError(t, srcErr)
		_, regErr := jsplugin.DefaultRegistry.Register(soraSrc, jsplugin.Options{})
		require.NoError(t, regErr)
		t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister("sora") })
	}

	refKey := model.InternalUploadPathInfluencerReferenceFrozen + "/ref-clip.mp4"
	refURL, err := driver.Upload(context.Background(), refKey, refBytes, "video/mp4")
	require.NoError(t, err)
	require.NoError(t, model.CreateFile(&model.File{
		FileId:     "file_ref_clip",
		UserId:     user.Id,
		FileName:   "ref-clip.mp4",
		StorageKey: refKey,
		UploadPath: model.InternalUploadPathInfluencerReferenceFrozen,
		FileUrl:    refURL,
		FileSize:   int64(len(refBytes)),
		MimeType:   "video/mp4",
		Status:     model.FileStatusActive,
		ExpiresAt:  time.Now().Add(time.Hour),
	}))

	ch := model.Channel{
		Name: "ch-sora-test", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
		Models: "seedance-2-5", Group: "default", Key: "vendor-secret", BaseURL: &upstreamServer.URL,
	}
	ch.SetSetting(relaykitdto.ChannelSettings{TaskPluginKey: "sora"})
	require.NoError(t, model.DB.Create(&ch).Error)

	oldGetAdaptor := service.GetTaskAdaptorFunc
	oldBeforeSuccess := service.BeforeTaskSuccessFunc
	oldOnCompleted := service.OnTaskCompletedFunc
	oldMuxer := service.InfluencerMotionAudioMuxer
	oldPoster := service.VideoPosterExtractor
	oldQueryLimit := constant.TaskQueryLimit
	t.Cleanup(func() {
		service.GetTaskAdaptorFunc = oldGetAdaptor
		service.BeforeTaskSuccessFunc = oldBeforeSuccess
		service.OnTaskCompletedFunc = oldOnCompleted
		service.InfluencerMotionAudioMuxer = oldMuxer
		service.VideoPosterExtractor = oldPoster
		constant.TaskQueryLimit = oldQueryLimit
	})
	constant.TaskQueryLimit = 100
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		return relay.GetTaskAdaptor(platform)
	}
	service.BeforeTaskSuccessFunc = FinalizeCompletedTaskArtifactBeforeSuccess
	service.OnTaskCompletedFunc = nil
	service.VideoPosterExtractor = func(context.Context, []byte) ([]byte, error) {
		return []byte{0xff, 0xd8, 0xff, 0xd9}, nil
	}

	var muxMode atomic.Value
	muxMode.Store("ok")
	var muxCalls atomic.Int32
	service.InfluencerMotionAudioMuxer = func(_ context.Context, gen, ref []byte) ([]byte, string, error) {
		muxCalls.Add(1)
		assert.Equal(t, silentVideoBytes, gen)
		assert.Equal(t, refBytes, ref)
		if muxMode.Load().(string) == "fail" {
			return nil, "", errors.New("mux error")
		}
		return muxedVideoBytes, service.MotionAudioMuxStatusMuxed, nil
	}

	inputJSON, _ := common.Marshal(map[string]any{
		"mode":               "motion",
		"prepared_video_url": refURL,
	})
	createDepthTask := func(taskID string) *model.Task {
		task := &model.Task{
			TaskID:     taskID,
			Platform:   constant.TaskPlatform("sora"),
			UserId:     user.Id,
			ChannelId:  ch.Id,
			Quota:      5000,
			Action:     ActionInfluencerMotion,
			Status:     model.TaskStatusInProgress,
			Progress:   "50%",
			SubmitTime: time.Now().Unix(),
			Properties: model.Properties{Input: string(inputJSON), OriginModelName: "seedance-2-5"},
			PrivateData: model.TaskPrivateData{
				UpstreamTaskID: "upstream-depth-1",
				Execution: &model.TaskExecutionSnapshot{
					TaskPlugin: &model.TaskPluginSnapshot{Key: "sora", Name: "Sora", Version: "1.1.0", APIVersion: 1},
				},
				MotionPreparation: &model.GenerationMotionPreparation{
					State:    model.GenerationMotionPlanReady,
					Path:     model.GenerationMotionPathDepth,
					Prompt:   "test",
					VideoURL: "https://files.example/depth.mp4",
				},
			},
			Data: json.RawMessage(`{"id":"upstream-depth-1","object":"video"}`),
		}
		require.NoError(t, model.DB.Create(task).Error)
		return task
	}

	t.Run("transient upstream video fetch failure keeps task IN_PROGRESS and retries to SUCCESS with muxed artifact", func(t *testing.T) {
		task := createDepthTask("task_depth_retry_ok")
		serveUpstreamVideoStatus.Store(http.StatusBadGateway)

		service.RunTaskPollingOnce(context.Background(), nil)

		var mid model.Task
		require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&mid).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusInProgress), mid.Status)
		assert.Equal(t, 1, mid.PrivateData.PollFailures)
		assert.False(t, service.IsTaskArtifactStored(&mid, taskVideoArtifactKey))
		assert.Equal(t, "", mid.PrivateData.MotionAudioMuxStatus)

		serveUpstreamVideoStatus.Store(http.StatusOK)
		service.RunTaskPollingOnce(context.Background(), nil)

		var done model.Task
		require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&done).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), done.Status)
		assert.Equal(t, service.MotionAudioMuxStatusMuxed, done.PrivateData.MotionAudioMuxStatus)
		assert.True(t, service.IsTaskArtifactStored(&done, taskVideoArtifactKey))

		stored, _, readErr := service.ReadTaskArtifact(context.Background(), &done, taskVideoArtifactKey, 1<<20)
		require.NoError(t, readErr)
		assert.Equal(t, muxedVideoBytes, stored)

		// Verify legacy /v1/videos/:task_id/content serves the stored muxed artifact instead of upstream raw video.
		oldAllowDirect := serveUpstreamVideoStatus.Load()
		serveUpstreamVideoStatus.Store(http.StatusInternalServerError)
		defer serveUpstreamVideoStatus.Store(oldAllowDirect)

		gin.SetMode(gin.TestMode)
		prevServerAddr := system_setting.ServerAddress
		prevTaskProxy := setting.TaskProxyEnabled
		system_setting.ServerAddress = "https://omnimux.ai"
		setting.TaskProxyEnabled = true
		t.Cleanup(func() {
			system_setting.ServerAddress = prevServerAddr
			setting.TaskProxyEnabled = prevTaskProxy
		})
		r := gin.New()
		r.GET("/v1/videos/:task_id/content", func(c *gin.Context) {
			c.Set("id", user.Id)
			VideoProxy(c)
		})
		req := httptest.NewRequest(http.MethodGet, "/v1/videos/"+task.TaskID+"/content", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, muxedVideoBytes, rec.Body.Bytes())
	})

	t.Run("mux failure retries once and degrades gracefully to silent artifact before SUCCESS", func(t *testing.T) {
		muxCalls.Store(0)
		muxMode.Store("fail")
		serveUpstreamVideoStatus.Store(http.StatusOK)

		task := createDepthTask("task_depth_degrade_silent")
		service.RunTaskPollingOnce(context.Background(), nil)

		var done model.Task
		require.NoError(t, model.DB.Where("task_id = ?", task.TaskID).First(&done).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), done.Status)
		assert.Equal(t, int32(2), muxCalls.Load())
		assert.Equal(t, service.MotionAudioMuxStatusDegradedSilent, done.PrivateData.MotionAudioMuxStatus)
		stored, _, err := service.ReadTaskArtifact(context.Background(), &done, taskVideoArtifactKey, 1<<20)
		require.NoError(t, err)
		assert.Equal(t, silentVideoBytes, stored)
	})

	t.Run("non-depth legacy task skips pre-SUCCESS audio muxing", func(t *testing.T) {
		beforeCalls := muxCalls.Load()
		task := &model.Task{
			TaskID: "task_legacy_skip",
			Action: ActionInfluencerMotion,
			Status: model.TaskStatusSuccess,
			PrivateData: model.TaskPrivateData{
				MotionPreparation: &model.GenerationMotionPreparation{
					State: model.GenerationMotionPlanReady,
					Path:  model.GenerationMotionPathLegacy,
				},
			},
		}
		require.NoError(t, FinalizeCompletedTaskArtifactBeforeSuccess(context.Background(), task))
		assert.Equal(t, beforeCalls, muxCalls.Load())
		assert.Equal(t, "", task.PrivateData.MotionAudioMuxStatus)
		assert.Equal(t, "", task.PrivateData.MotionFaceLockStatus)
	})

	t.Run("face lock runs before audio mux, skips non-human, and fails open on error", func(t *testing.T) {
		lockedBytes := []byte("\x00\x00\x00\x18ftypisom-face-locked")
		oldLocker := service.InfluencerMotionFaceLocker
		t.Cleanup(func() { service.InfluencerMotionFaceLocker = oldLocker })
		t.Setenv("INFLUENCER_MOTION_FACE_LOCK_URL", "https://face-lock.example")

		var lockCalls atomic.Int32
		var lockMode atomic.Value
		lockMode.Store("ok")
		var stepOrder []string
		service.InfluencerMotionFaceLocker = func(_ context.Context, video []byte, src string) ([]byte, string, error) {
			lockCalls.Add(1)
			stepOrder = append(stepOrder, "lock")
			assert.Equal(t, silentVideoBytes, video)
			assert.Equal(t, "https://files.example/character.jpg", src)
			if lockMode.Load().(string) == "fail" {
				return nil, "", errors.New("sidecar timeout")
			}
			return lockedBytes, service.MotionFaceLockStatusLocked, nil
		}
		muxMode.Store("ok")
		service.InfluencerMotionAudioMuxer = func(_ context.Context, gen, ref []byte) ([]byte, string, error) {
			stepOrder = append(stepOrder, "mux")
			assert.Equal(t, refBytes, ref)
			if lockMode.Load().(string) == "ok" {
				assert.Equal(t, lockedBytes, gen)
			} else {
				assert.Equal(t, silentVideoBytes, gen)
			}
			return muxedVideoBytes, service.MotionAudioMuxStatusMuxed, nil
		}

		// 1) Human depth-motion: lock -> mux
		humanInput, _ := common.Marshal(map[string]any{
			"mode":                   "motion",
			"prepared_video_url":     refURL,
			"subject_character_type": "human",
			"subject_image_url":      "https://files.example/character.jpg",
		})
		humanTask := createDepthTask("task_depth_face_lock_ok")
		humanTask.Properties.Input = string(humanInput)
		require.NoError(t, model.DB.Save(humanTask).Error)

		service.RunTaskPollingOnce(context.Background(), nil)

		var doneHuman model.Task
		require.NoError(t, model.DB.Where("task_id = ?", humanTask.TaskID).First(&doneHuman).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), doneHuman.Status)
		assert.Equal(t, service.MotionFaceLockStatusLocked, doneHuman.PrivateData.MotionFaceLockStatus)
		assert.Equal(t, service.MotionAudioMuxStatusMuxed, doneHuman.PrivateData.MotionAudioMuxStatus)
		assert.Equal(t, []string{"lock", "mux"}, stepOrder)

		// 2) Non-human (cat) skips face lock
		stepOrder = nil
		catInput, _ := common.Marshal(map[string]any{
			"mode":                   "motion",
			"prepared_video_url":     refURL,
			"subject_character_type": "cat",
			"subject_image_url":      "https://files.example/cat.jpg",
		})
		catTask := createDepthTask("task_depth_face_lock_cat")
		catTask.Properties.Input = string(catInput)
		require.NoError(t, model.DB.Save(catTask).Error)
		beforeCatLocks := lockCalls.Load()
		service.InfluencerMotionAudioMuxer = func(_ context.Context, gen, ref []byte) ([]byte, string, error) {
			assert.Equal(t, silentVideoBytes, gen)
			return muxedVideoBytes, service.MotionAudioMuxStatusMuxed, nil
		}
		service.RunTaskPollingOnce(context.Background(), nil)

		var doneCat model.Task
		require.NoError(t, model.DB.Where("task_id = ?", catTask.TaskID).First(&doneCat).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), doneCat.Status)
		assert.Equal(t, beforeCatLocks, lockCalls.Load())
		assert.Equal(t, service.MotionFaceLockStatusSkippedNonHuman, doneCat.PrivateData.MotionFaceLockStatus)

		// 3) Face lock error fails open and still persists audio-muxed video
		lockMode.Store("fail")
		stepOrder = nil
		service.InfluencerMotionAudioMuxer = func(_ context.Context, gen, ref []byte) ([]byte, string, error) {
			stepOrder = append(stepOrder, "mux")
			assert.Equal(t, silentVideoBytes, gen)
			return muxedVideoBytes, service.MotionAudioMuxStatusMuxed, nil
		}
		failTask := createDepthTask("task_depth_face_lock_fail_open")
		failTask.Properties.Input = string(humanInput)
		require.NoError(t, model.DB.Save(failTask).Error)
		service.RunTaskPollingOnce(context.Background(), nil)

		var doneFail model.Task
		require.NoError(t, model.DB.Where("task_id = ?", failTask.TaskID).First(&doneFail).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), doneFail.Status)
		assert.Equal(t, service.MotionFaceLockStatusDegradedUnlocked, doneFail.PrivateData.MotionFaceLockStatus)
		assert.Equal(t, service.MotionAudioMuxStatusMuxed, doneFail.PrivateData.MotionAudioMuxStatus)
		assert.Equal(t, []string{"lock", "mux"}, stepOrder)
		stored, _, err := service.ReadTaskArtifact(context.Background(), &doneFail, taskVideoArtifactKey, 1<<20)
		require.NoError(t, err)
		assert.Equal(t, muxedVideoBytes, stored)

		// 4) Deadline headroom is reserved for mux/persist, and tight deadlines skip face lock cleanly
		lockMode.Store("ok")
		var seenLockDeadline time.Time
		service.InfluencerMotionFaceLocker = func(lockCtx context.Context, video []byte, _ string) ([]byte, string, error) {
			seenLockDeadline, _ = lockCtx.Deadline()
			return lockedBytes, service.MotionFaceLockStatusLocked, nil
		}
		parentCtx, parentCancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer parentCancel()
		parentDeadline, _ := parentCtx.Deadline()
		_, _, st := applyDepthMotionFaceLockBytes(parentCtx, humanTask, silentVideoBytes, "video/mp4")
		assert.Equal(t, service.MotionFaceLockStatusLocked, st)
		assert.False(t, seenLockDeadline.IsZero())
		assert.GreaterOrEqual(t, parentDeadline.Sub(seenLockDeadline), motionFaceLockMuxHeadroom-time.Second)

		tightCtx, tightCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer tightCancel()
		beforeTight := lockCalls.Load()
		service.InfluencerMotionFaceLocker = func(_ context.Context, _ []byte, _ string) ([]byte, string, error) {
			lockCalls.Add(1)
			return lockedBytes, service.MotionFaceLockStatusLocked, nil
		}
		gotTight, gotTightMime, tightStatus := applyDepthMotionFaceLockBytes(tightCtx, humanTask, silentVideoBytes, "video/mp4")
		assert.Equal(t, beforeTight, lockCalls.Load())
		assert.Equal(t, service.MotionFaceLockStatusDegradedUnlocked, tightStatus)
		assert.Equal(t, silentVideoBytes, gotTight)
		assert.Equal(t, "video/mp4", gotTightMime)
	})
}
