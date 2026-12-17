package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func objectSwapClaimedRequest(t *testing.T, db *gorm.DB, user model.User, scanner *model.SystemTask) (*model.Task, map[string]any) {
	t.Helper()
	require.NoError(t, db.AutoMigrate(&model.File{}))
	driver := generationMaterialStore(t)
	out := map[string]any{
		"model": "queue-correction", "prompt": "old generic framing",
		"images":  []any{"https://8.8.4.4/subject.png", "https://8.8.4.4/detail.png", "https://8.8.4.4/product.png"},
		"seconds": "5", "aspect_ratio": "9:16", "resolution": "720p",
	}
	for _, field := range []string{"video_urls", "audio_urls"} {
		key := "influencer-reference/frozen/" + field + ".bin"
		url, err := driver.Upload(context.Background(), key, []byte("accepted-original-"+field), "application/octet-stream")
		require.NoError(t, err)
		require.NoError(t, model.CreateFile(&model.File{FileId: "swap_" + field, UserId: user.Id, StorageKey: key, FileUrl: url, Status: model.FileStatusActive, ExpiresAt: time.Now().Add(time.Hour)}))
		out[field] = []any{url}
	}
	meta := map[string]any{
		"kind": "motion", "mode": "replace", "duration_sec": 5,
		"prompt":                    "只换靠右的容器，保持左侧倒水容器和人物不变。",
		"subject_image_tags":        []string{"主图", "补充细节", "商品"},
		"verified_subject_identity": "已核实的角色身份，仅在采用人物身份时使用",
		"prepared_video_sha256":     "accepted-source-digest",
	}
	generationMaterialQueue(t, user, out, meta, true)
	claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	return claimed[0], out
}

func objectSwapStubPlanner(t *testing.T, planner func(context.Context, service.InfluencerObjectSwapPlanInput) (service.InfluencerObjectSwapPlan, error)) {
	t.Helper()
	previous := influencerObjectSwapPlanner
	influencerObjectSwapPlanner = planner
	t.Cleanup(func() { influencerObjectSwapPlanner = previous })
}

func TestObjectSwapPreparationUsesFrozenJointInputsAndDurablyReusesPrompt(t *testing.T) {
	db, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("preparation must not submit a video")
	}))
	task, out := objectSwapClaimedRequest(t, db, user, scanner)
	originalBody, err := common.Marshal(out)
	require.NoError(t, err)
	originalInput := task.Properties.Input
	var calls int
	var seen service.InfluencerObjectSwapPlanInput
	const finalPrompt = "编辑@视频1，以@图片3替换画面右侧接水容器，保持倒水容器、人物、动作、镜头与原音。"
	objectSwapStubPlanner(t, func(_ context.Context, in service.InfluencerObjectSwapPlanInput) (service.InfluencerObjectSwapPlan, error) {
		calls++
		seen = in
		return service.InfluencerObjectSwapPlan{Prompt: finalPrompt, Audit: []byte(`{"status":"ready","edits":[{"images":[3],"target":"右侧接水容器"}]}`), Trace: service.InfluencerObjectSwapPlanTrace{Outcome: "completed", RequestID: "joint-request", Usage: []byte(`{"total_tokens":321}`)}}, nil
	})
	require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), task, out, scanner, "correction"))
	assert.Equal(t, out["video_urls"].([]any)[0], seen.VideoURL)
	assert.Equal(t, []string{"https://8.8.4.4/subject.png", "https://8.8.4.4/detail.png", "https://8.8.4.4/product.png"}, seen.ImageURLs)
	assert.Equal(t, []string{"主图", "补充细节", "商品"}, seen.ImageTags)
	assert.Equal(t, "只换靠右的容器，保持左侧倒水容器和人物不变。", seen.UserPrompt)
	assert.Equal(t, "已核实的角色身份，仅在采用人物身份时使用", seen.VerifiedIdentity)
	assert.Equal(t, 5, seen.DurationSec)
	assert.Equal(t, finalPrompt, out["prompt"])
	var expected map[string]any
	require.NoError(t, common.Unmarshal(originalBody, &expected))
	expected["prompt"] = finalPrompt
	actualBody, err := common.Marshal(out)
	require.NoError(t, err)
	expectedBody, err := common.Marshal(expected)
	require.NoError(t, err)
	assert.JSONEq(t, string(expectedBody), string(actualBody), "only the final prompt may change; source media, audio and output settings stay accepted")
	assert.Equal(t, originalInput, task.Properties.Input)

	// A different in-memory task instance must reuse storage, including after a
	// worker resumes with the original pre-planning request body.
	var recovered model.Task
	require.NoError(t, db.First(&recovered, task.ID).Error)
	var resumed map[string]any
	require.NoError(t, common.Unmarshal(originalBody, &resumed))
	require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), &recovered, resumed, scanner, "correction"))
	assert.Equal(t, 1, calls, "a completed paid understanding request must not be repeated")
	assert.Equal(t, finalPrompt, resumed["prompt"])
	require.NotNil(t, recovered.PrivateData.ObjectSwapPreparation)
	assert.Equal(t, model.GenerationObjectSwapReady, recovered.PrivateData.ObjectSwapPreparation.State)
	assert.Equal(t, finalPrompt, recovered.PrivateData.ObjectSwapPreparation.Prompt)
}

func TestObjectSwapPreparationFailurePreservesEvidenceAndNeverFallsBack(t *testing.T) {
	for _, tc := range []struct {
		name, outcome, state string
		usage                []byte
	}{
		{name: "unconfirmed provider result", outcome: "unknown", state: model.GenerationObjectSwapUnknown},
		{name: "invalid completed response", outcome: "completed", state: model.GenerationObjectSwapFailed, usage: []byte(`{"total_tokens":99}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				t.Error("failed preparation must not submit a video")
			}))
			task, out := objectSwapClaimedRequest(t, db, user, scanner)
			var calls int
			objectSwapStubPlanner(t, func(context.Context, service.InfluencerObjectSwapPlanInput) (service.InfluencerObjectSwapPlan, error) {
				calls++
				return service.InfluencerObjectSwapPlan{Trace: service.InfluencerObjectSwapPlanTrace{Outcome: tc.outcome, RequestID: "failed-joint-request", Usage: tc.usage}}, errors.New("provider response cannot establish a valid replacement")
			})
			err := prepareInfluencerVideoPrompt(context.Background(), task, out, scanner, "correction")
			require.Error(t, err)
			assert.Equal(t, "old generic framing", out["prompt"], "the untouched draft is not permission to continue generation")
			var stored model.Task
			require.NoError(t, db.First(&stored, task.ID).Error)
			require.NotNil(t, stored.PrivateData.ObjectSwapPreparation)
			assert.Equal(t, tc.state, stored.PrivateData.ObjectSwapPreparation.State)
			assert.Empty(t, stored.PrivateData.ObjectSwapPreparation.Prompt)
			var evidence service.InfluencerObjectSwapPlan
			require.NoError(t, common.Unmarshal(stored.PrivateData.ObjectSwapPreparation.Details, &evidence))
			assert.Equal(t, tc.outcome, evidence.Trace.Outcome)
			assert.Equal(t, "failed-joint-request", evidence.Trace.RequestID)
			if tc.usage == nil {
				assert.Empty(t, evidence.Trace.Usage, "missing usage is unknown; do not invent a zero charge")
			} else {
				assert.JSONEq(t, string(tc.usage), string(evidence.Trace.Usage))
			}
			require.Error(t, prepareInfluencerVideoPrompt(context.Background(), &stored, out, scanner, "correction"))
			assert.Equal(t, 1, calls, "an unconfirmed or failed call must not be silently repeated")
		})
	}
}

func TestObjectSwapDispatchFailureStopsBeforeVideoAndNativeCharge(t *testing.T) {
	var videoCalls atomic.Int32
	db, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		videoCalls.Add(1)
		_, _ = w.Write([]byte(`{"id":"must-not-be-submitted"}`))
	}))
	precharged := generationMaterialObservePrecharge(t, db)
	task, _ := objectSwapClaimedRequest(t, db, user, scanner)
	var understandingCalls int
	objectSwapStubPlanner(t, func(context.Context, service.InfluencerObjectSwapPlanInput) (service.InfluencerObjectSwapPlan, error) {
		understandingCalls++
		return service.InfluencerObjectSwapPlan{Trace: service.InfluencerObjectSwapPlanTrace{Outcome: "unknown"}}, errors.New("understanding result is unconfirmed")
	})
	dispatchInfluencerGeneration(context.Background(), task, scanner, "correction")
	assert.Equal(t, 1, understandingCalls, "the test must reach understanding after real routing and frozen-media checks")
	assert.Zero(t, videoCalls.Load(), "failure must never dispatch the old generic prompt")
	assert.False(t, precharged.Load(), "native video funds must never be reserved")
	var stored model.Task
	require.NoError(t, db.First(&stored, task.ID).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
	assert.Contains(t, stored.FailReason, "素材理解")
	assert.Zero(t, stored.Quota)
	assert.Nil(t, stored.PrivateData.BillingContext)
	require.NotNil(t, stored.PrivateData.ObjectSwapPreparation)
	assert.Equal(t, model.GenerationObjectSwapUnknown, stored.PrivateData.ObjectSwapPreparation.State)
	account, err := model.GetUserById(user.Id, false)
	require.NoError(t, err)
	assert.Equal(t, 100000, account.Quota)
	assert.Zero(t, account.UsedQuota)
	var consumeCount int64
	require.NoError(t, db.Model(&model.Log{}).Where("user_id = ? AND type = ?", user.Id, model.LogTypeConsume).Count(&consumeCount).Error)
	assert.Zero(t, consumeCount)
	// Re-entering the queue worker after its terminal rejection cannot repeat
	// either model request.
	dispatchInfluencerGeneration(context.Background(), &stored, scanner, "correction")
	assert.Equal(t, 1, understandingCalls)
	assert.Zero(t, videoCalls.Load())
}

func TestObjectSwapDispatchSendsOnlyPlannedPromptAndKeepsAuditAfterNativeHandoff(t *testing.T) {
	var videoCalls atomic.Int32
	var submitted map[string]any
	db, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		videoCalls.Add(1)
		require.NoError(t, common.DecodeJson(r.Body, &submitted))
		_, _ = w.Write([]byte(`{"id":"accepted-joint-video"}`))
	}))
	task, out := objectSwapClaimedRequest(t, db, user, scanner)
	originalInput := task.Properties.Input
	const finalPrompt = "编辑@视频1，根据@图片3替换右侧接水容器，保留其他内容与原音。"
	var understandingCalls int
	objectSwapStubPlanner(t, func(context.Context, service.InfluencerObjectSwapPlanInput) (service.InfluencerObjectSwapPlan, error) {
		understandingCalls++
		return service.InfluencerObjectSwapPlan{Prompt: finalPrompt, Audit: []byte(`{"status":"ready"}`), Trace: service.InfluencerObjectSwapPlanTrace{Outcome: "completed", RequestID: "accepted-joint-understanding", Usage: []byte(`{"total_tokens":456}`)}}, nil
	})
	dispatchInfluencerGeneration(context.Background(), task, scanner, "correction")
	assert.Equal(t, 1, understandingCalls)
	assert.Equal(t, int32(1), videoCalls.Load())
	out["prompt"] = finalPrompt
	expected, err := common.Marshal(out)
	require.NoError(t, err)
	actual, err := common.Marshal(submitted)
	require.NoError(t, err)
	assert.JSONEq(t, string(expected), string(actual), "native plugin submission must retain every accepted setting and media reference")
	var stored model.Task
	require.NoError(t, db.First(&stored, task.ID).Error)
	assert.Equal(t, "accepted-joint-video", stored.PrivateData.UpstreamTaskID)
	assert.Equal(t, originalInput, stored.Properties.Input)
	assert.Nil(t, stored.PrivateData.GenerationQueue)
	require.NotNil(t, stored.PrivateData.ObjectSwapPreparation)
	assert.Equal(t, model.GenerationObjectSwapReady, stored.PrivateData.ObjectSwapPreparation.State)
	assert.Equal(t, finalPrompt, stored.PrivateData.ObjectSwapPreparation.Prompt)
	var evidence service.InfluencerObjectSwapPlan
	require.NoError(t, common.Unmarshal(stored.PrivateData.ObjectSwapPreparation.Details, &evidence))
	assert.Equal(t, "accepted-joint-understanding", evidence.Trace.RequestID)
	assert.JSONEq(t, `{"total_tokens":456}`, string(evidence.Trace.Usage))
	assert.Equal(t, 5000, stored.Quota, "the native wallet continues to own the video charge")
	account, err := model.GetUserById(user.Id, false)
	require.NoError(t, err)
	assert.Equal(t, 95000, account.Quota)
}

func TestWorkerPlanningFundingRecheckStopsBeforePlannerWhenBalanceDrained(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode string
	}{
		{name: "motion", mode: "motion"},
		{name: "replace", mode: "replace"},
		{name: "recreate", mode: "recreate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var videoCalls atomic.Int32
			db, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				videoCalls.Add(1)
				_, _ = w.Write([]byte(`{"id":"must-not-submit"}`))
			}))
			common.RedisEnabled = true
			precharged := generationMaterialObservePrecharge(t, db)

			var (
				motionCalls    atomic.Int32
				depthPlanCalls atomic.Int32
				depthConvCalls atomic.Int32
				swapCalls      atomic.Int32
				recreateCalls  atomic.Int32
			)
			prevMotion, prevDepthEnabled, prevDepthPlanner, prevDepthConv, prevRecreate := influencerMotionPlanner, influencerMotionDepthEnabled, influencerMotionDepthPlanner, influencerMotionDepthConverter, influencerRecreatePlanner
			t.Cleanup(func() {
				influencerMotionPlanner = prevMotion
				influencerMotionDepthEnabled = prevDepthEnabled
				influencerMotionDepthPlanner = prevDepthPlanner
				influencerMotionDepthConverter = prevDepthConv
				influencerRecreatePlanner = prevRecreate
			})
			influencerMotionPlanner = func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				motionCalls.Add(1)
				return service.InfluencerMotionPlan{Prompt: "unused"}, nil
			}
			influencerMotionDepthEnabled = func() bool { return true }
			influencerMotionDepthPlanner = func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				depthPlanCalls.Add(1)
				return service.InfluencerMotionPlan{Prompt: "unused"}, nil
			}
			influencerMotionDepthConverter = func(context.Context, int, string) (string, func(), error) {
				depthConvCalls.Add(1)
				return "https://8.8.4.4/depth.mp4", nil, nil
			}
			objectSwapStubPlanner(t, func(context.Context, service.InfluencerObjectSwapPlanInput) (service.InfluencerObjectSwapPlan, error) {
				swapCalls.Add(1)
				return service.InfluencerObjectSwapPlan{Prompt: "unused"}, nil
			})
			influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
				recreateCalls.Add(1)
				return service.InfluencerRecreatePlan{Prompt: "unused", DurationSec: 5}, nil
			}

			var task *model.Task
			if tc.mode == "recreate" {
				out := map[string]any{
					"model": "queue-correction", "prompt": "", "duration": 5,
					"aspect_ratio": "9:16", "resolution": "1080p",
					"image_urls": []any{"https://8.8.4.4/hero.png"},
				}
				meta := map[string]any{
					"kind": "motion", "mode": "recreate", "prompt": "make it mine",
					"video_url":          "https://cdn.example.com/reference.mp4",
					"subject_image_urls": []string{"https://8.8.4.4/hero.png"},
					"resolution":         "1080p", "duration_sec": 5,
				}
				generationMaterialQueue(t, user, out, meta, true)
				claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
				require.NoError(t, err)
				require.Len(t, claimed, 1)
				task = claimed[0]
			} else {
				task, _ = objectSwapClaimedRequest(t, db, user, scanner)
				meta := map[string]any{
					"kind": "motion", "mode": tc.mode, "duration_sec": 5, "prompt": "test intent",
				}
				rawMeta, err := common.Marshal(meta)
				require.NoError(t, err)
				task.Properties.Input = string(rawMeta)
				require.NoError(t, task.Update())
			}

			// Drain wallet quota after acceptance so worker lightweight fallback
			// blocks planning even when jsplugin routes defer exact pre-plan quotes.
			require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 0).Error)
			require.NoError(t, common.RDB.FlushDB(context.Background()).Err())

			dispatchInfluencerGeneration(context.Background(), task, scanner, "correction")

			assert.Zero(t, motionCalls.Load())
			assert.Zero(t, depthPlanCalls.Load())
			assert.Zero(t, depthConvCalls.Load())
			assert.Zero(t, swapCalls.Load())
			assert.Zero(t, recreateCalls.Load())
			assert.Zero(t, videoCalls.Load())
			assert.False(t, precharged.Load())

			var stored model.Task
			require.NoError(t, db.First(&stored, task.ID).Error)
			assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
			assert.Equal(t, "Insufficient user quota", stored.FailReason)
			assert.Zero(t, stored.Quota)

			dailyKey := fmt.Sprintf("influencer:video:plan:%d:%s", user.Id, time.Now().Format("20060102"))
			exists, err := common.RDB.Exists(context.Background(), dailyKey).Result()
			require.NoError(t, err)
			assert.Zero(t, exists, "insufficient balance must fail before consuming a daily planning slot")
		})
	}

	t.Run("exact quote on native magi-2 channel rejects partial balance", func(t *testing.T) {
		var videoCalls atomic.Int32
		db, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			videoCalls.Add(1)
			_, _ = w.Write([]byte(`{"id":"must-not-submit"}`))
		}))
		common.RedisEnabled = true
		precharged := generationMaterialObservePrecharge(t, db)
		withTieredBillingConfig(t, map[string]string{"magi-2": "tiered_expr"}, map[string]string{"magi-2": `u("seconds") * 0.11`})
		ch := model.Channel{
			Name:   "native magi-2",
			Type:   constant.ChannelTypeApiMart,
			Status: common.ChannelStatusEnabled,
			Key:    "native-only",
			Group:  "default",
			Models: "magi-2",
		}
		require.NoError(t, db.Create(&ch).Error)
		require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "magi-2", ChannelId: ch.Id, Enabled: true}).Error)

		var recreateCalls atomic.Int32
		prevRecreate := influencerRecreatePlanner
		t.Cleanup(func() { influencerRecreatePlanner = prevRecreate })
		influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
			recreateCalls.Add(1)
			return service.InfluencerRecreatePlan{Prompt: "unused", DurationSec: 5}, nil
		}

		out := map[string]any{
			"model": "magi-2", "prompt": "", "duration": 5,
			"aspect_ratio": "9:16", "resolution": "1080p", "generate_audio": true,
			"image_urls": []any{"https://8.8.4.4/hero.png"},
		}
		meta := map[string]any{
			"kind": "motion", "mode": "recreate", "prompt": "make it mine",
			"video_url":          "https://cdn.example.com/reference.mp4",
			"subject_image_urls": []string{"https://8.8.4.4/hero.png"},
			"resolution":         "1080p", "duration_sec": 5,
		}
		body, err := common.Marshal(out)
		require.NoError(t, err)
		input, err := common.Marshal(meta)
		require.NoError(t, err)
		task := &model.Task{
			TaskID:     "magi2-partial-balance",
			UserId:     user.Id,
			Group:      "default",
			Action:     ActionInfluencerMotion,
			Status:     model.TaskStatusWaiting,
			Progress:   "0%",
			Properties: model.Properties{Input: string(input), OriginModelName: "magi-2"},
			PrivateData: model.TaskPrivateData{GenerationQueue: &model.GenerationQueueRequest{
				Path: "/pg/video/generations",
				Body: body,
			}},
		}
		require.NoError(t, task.Insert())
		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)

		// Positive balance below the 5s magi-2 quote ($0.55 = 275000 quota).
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 100).Error)
		require.NoError(t, common.RDB.FlushDB(context.Background()).Err())

		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "correction")

		assert.Zero(t, recreateCalls.Load())
		assert.Zero(t, videoCalls.Load())
		assert.False(t, precharged.Load())

		var stored model.Task
		require.NoError(t, db.First(&stored, claimed[0].ID).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		assert.Equal(t, "Insufficient user quota", stored.FailReason)
		assert.Zero(t, stored.Quota)

		dailyKey := fmt.Sprintf("influencer:video:plan:%d:%s", user.Id, time.Now().Format("20060102"))
		exists, err := common.RDB.Exists(context.Background(), dailyKey).Result()
		require.NoError(t, err)
		assert.Zero(t, exists, "partial balance below exact native quote must fail before daily planning slot")
	})
}

func TestWorkerDailyVideoPlanLimitConfigAndEnforcement(t *testing.T) {
	t.Setenv("INFLUENCER_VIDEO_DAILY_PLANS", "")
	assert.Equal(t, defaultInfluencerVideoDailyPlans, influencerVideoDailyPlanLimit())
	t.Setenv("INFLUENCER_VIDEO_DAILY_PLANS", "3")
	assert.Equal(t, 3, influencerVideoDailyPlanLimit())
	t.Setenv("INFLUENCER_VIDEO_DAILY_PLANS", "bad")
	assert.Equal(t, defaultInfluencerVideoDailyPlans, influencerVideoDailyPlanLimit())
	t.Setenv("INFLUENCER_VIDEO_DAILY_PLANS", "-1")
	assert.Equal(t, defaultInfluencerVideoDailyPlans, influencerVideoDailyPlanLimit())
	t.Setenv("INFLUENCER_VIDEO_DAILY_PLANS", "0")
	assert.Equal(t, 0, influencerVideoDailyPlanLimit())

	prevRedis := common.RedisEnabled
	t.Cleanup(func() { common.RedisEnabled = prevRedis })
	common.RedisEnabled = false
	assert.True(t, allowInfluencerVideoDailyPlan(context.Background(), 42))

	var videoCalls atomic.Int32
	db, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		videoCalls.Add(1)
		_, _ = w.Write([]byte(`{"id":"ok-task"}`))
	}))
	common.RedisEnabled = true
	t.Setenv("INFLUENCER_VIDEO_DAILY_PLANS", "2")

	var recreateCalls atomic.Int32
	prevRecreate := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = prevRecreate })
	influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		recreateCalls.Add(1)
		return service.InfluencerRecreatePlan{Prompt: "Reference image 1 holds the scene.", DurationSec: 5}, nil
	}

	enqueueRecreate := func(seq int) *model.Task {
		task := &model.Task{
			TaskID:     fmt.Sprintf("daily-recreate-%d", seq),
			UserId:     user.Id,
			Group:      "default",
			Action:     ActionInfluencerMotion,
			Status:     model.TaskStatusWaiting,
			Progress:   "0%",
			Properties: model.Properties{OriginModelName: "queue-correction"},
			PrivateData: model.TaskPrivateData{GenerationQueue: &model.GenerationQueueRequest{
				Path: "/pg/video/generations",
			}},
		}
		out := map[string]any{
			"model": "queue-correction", "prompt": "", "duration": 5,
			"aspect_ratio": "9:16", "resolution": "1080p",
			"image_urls": []any{"https://8.8.4.4/hero.png"},
		}
		meta := map[string]any{
			"kind": "motion", "mode": "recreate", "prompt": "make it mine",
			"video_url":          "https://cdn.example.com/reference.mp4",
			"subject_image_urls": []string{"https://8.8.4.4/hero.png"},
			"resolution":         "1080p", "duration_sec": 5,
		}
		body, err := common.Marshal(out)
		require.NoError(t, err)
		input, err := common.Marshal(meta)
		require.NoError(t, err)
		task.Properties.Input = string(input)
		task.PrivateData.GenerationQueue.Body = body
		require.NoError(t, task.Insert())
		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)
		return claimed[0]
	}

	for seq := 1; seq <= 2; seq++ {
		claimed := enqueueRecreate(seq)
		dispatchInfluencerGeneration(context.Background(), claimed, scanner, "correction")
	}
	assert.Equal(t, int32(2), recreateCalls.Load())
	assert.Equal(t, int32(2), videoCalls.Load())

	third := enqueueRecreate(3)
	dispatchInfluencerGeneration(context.Background(), third, scanner, "correction")
	assert.Equal(t, int32(2), recreateCalls.Load(), "third planning attempt must stop before calling planner")
	assert.Equal(t, int32(2), videoCalls.Load())

	var storedThird model.Task
	require.NoError(t, db.First(&storedThird, third.ID).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), storedThird.Status)
	assert.Equal(t, "今天的视频智能规划次数已用完，请明天再试", storedThird.FailReason)
	assert.Zero(t, storedThird.Quota)

	// Already-planned object-swap resumption bypasses the daily planning cap.
	var swapCalls atomic.Int32
	objectSwapStubPlanner(t, func(context.Context, service.InfluencerObjectSwapPlanInput) (service.InfluencerObjectSwapPlan, error) {
		swapCalls.Add(1)
		return service.InfluencerObjectSwapPlan{}, errors.New("must not replan")
	})
	resumed, _ := objectSwapClaimedRequest(t, db, user, scanner)
	resumed.PrivateData.ObjectSwapPreparation = &model.GenerationObjectSwapPreparation{
		State:  model.GenerationObjectSwapReady,
		Prompt: "编辑@视频1，根据@图片1完成替换，保留原音。",
	}
	require.NoError(t, resumed.Update())
	dispatchInfluencerGeneration(context.Background(), resumed, scanner, "correction")
	assert.Zero(t, swapCalls.Load())
	assert.Equal(t, int32(3), videoCalls.Load())
}

func TestPrepareInfluencerRecreatePromptWebModeSelection(t *testing.T) {
	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })

	var captured service.InfluencerRecreatePlanInput
	influencerRecreatePlanner = func(_ context.Context, in service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		captured = in
		return service.InfluencerRecreatePlan{
			Prompt:      "Reference image 1 holds the studio frame. The frame stays free of captions, lettering, logos and watermarks.",
			DurationSec: 6,
		}, nil
	}

	meta := influencerVideoPlanMetadata{
		Mode:              "recreate",
		VideoReferenceURL: "https://files.example.test/ref.mp4",
		SubjectImageURLs:  []string{"https://files.example.test/hero.png"},
		Resolution:        "720p",
		Prompt:            "keep pacing",
	}

	for _, tc := range []struct {
		name       string
		envVal     string
		wantDirect bool
	}{
		{name: "default unset enables direct mode", envVal: "", wantDirect: true},
		{name: "explicit direct enables direct mode", envVal: "direct", wantDirect: true},
		{name: "three_turn rolls back to three-turn mode", envVal: "three_turn", wantDirect: false},
		{name: "legacy rolls back to three-turn mode", envVal: "legacy", wantDirect: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(influencerRecreateWebModeEnv, tc.envVal)
			out := map[string]any{"model": "seedance-2-5", "prompt": ""}
			require.NoError(t, prepareInfluencerRecreatePrompt(context.Background(), nil, meta, out, nil, ""))
			assert.Equal(t, tc.wantDirect, captured.DirectMode)
			assert.Equal(t, "6", out["seconds"])
		})
	}
}

func TestRecreatePreparationDurablyFencesRetriesTimeoutsAndTrustedDuration(t *testing.T) {
	enqueueRecreateTask := func(t *testing.T, db *gorm.DB, user model.User, scanner *model.SystemTask, seq int) (*model.Task, map[string]any) {
		t.Helper()
		out := map[string]any{
			"model": "seedance-2-5", "prompt": "", "seconds": "5",
			"aspect_ratio": "9:16", "resolution": "720p",
			"images": []any{"https://8.8.8.8/hero.png"},
		}
		meta := map[string]any{
			"kind": "motion", "mode": "recreate", "prompt": "keep pacing",
			"video_url":          "https://cdn.example.com/reference.mp4",
			"subject_image_urls": []string{"https://8.8.8.8/hero.png"},
			"resolution":         "720p", "duration_sec": 5,
		}
		body, err := common.Marshal(out)
		require.NoError(t, err)
		input, err := common.Marshal(meta)
		require.NoError(t, err)
		task := &model.Task{
			TaskID:     fmt.Sprintf("durable-recreate-%d", seq),
			UserId:     user.Id,
			Group:      "default",
			Action:     ActionInfluencerMotion,
			Status:     model.TaskStatusWaiting,
			Progress:   "0%",
			Properties: model.Properties{Input: string(input), OriginModelName: "seedance-2-5"},
			PrivateData: model.TaskPrivateData{GenerationQueue: &model.GenerationQueueRequest{
				Path: "/pg/video/generations",
				Body: body,
			}},
		}
		require.NoError(t, task.Insert())
		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)
		return claimed[0], out
	}

	t.Run("ready preparation reuses compiled prompt across recovery and bypasses daily cap", func(t *testing.T) {
		t.Setenv("INFLUENCER_VIDEO_DAILY_PLANS", "1")
		db, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"id":"upstream-ok"}`)
		}))
		common.RedisEnabled = true

		var calls atomic.Int32
		prev := influencerRecreatePlanner
		t.Cleanup(func() { influencerRecreatePlanner = prev })
		influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
			calls.Add(1)
			return service.InfluencerRecreatePlan{
				Prompt:      "Reference image 1 holds the scene. Free of captions.",
				DurationSec: 9,
				ShotCount:   3,
				RiskFlags:   []string{"identity_drift"},
				Traces:      []service.InfluencerPlannerTrace{{Model: "gemini-4-hydrogen", Group: "g1", Outcome: "received"}},
			}, nil
		}

		task, out := enqueueRecreateTask(t, db, user, scanner, 1)
		require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), task, out, scanner, "correction"))
		assert.Equal(t, int32(1), calls.Load())
		assert.Equal(t, "Reference image 1 holds the scene. Free of captions.", out["prompt"])
		assert.Equal(t, "9", out["seconds"])
		assert.NotEmpty(t, task.PrivateData.PlannerTraces)
		require.NotNil(t, task.PrivateData.RecreatePreparation)
		assert.Equal(t, model.GenerationRecreatePlanReady, task.PrivateData.RecreatePreparation.State)
		assert.Equal(t, 9, task.PrivateData.RecreatePreparation.DurationSec)

		// Recovery onto pre-planning body must reuse persisted preparation without calling planner or hitting daily limit.
		var recovered model.Task
		require.NoError(t, db.First(&recovered, task.ID).Error)
		_, needsPlan := influencerVideoTaskNeedsPlanning(&recovered)
		assert.False(t, needsPlan)
		resumedOut := map[string]any{"model": "seedance-2-5", "prompt": "", "seconds": "5", "images": []any{"https://8.8.8.8/hero.png"}}
		require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), &recovered, resumedOut, scanner, "correction"))
		assert.Equal(t, int32(1), calls.Load())
		assert.Equal(t, "Reference image 1 holds the scene. Free of captions.", resumedOut["prompt"])
		assert.Equal(t, "9", resumedOut["seconds"])
	})

	t.Run("interrupted running and deadline timeout persist unknown and refuse auto-replay", func(t *testing.T) {
		db, user, scanner := generationCorrectionFixture(t, nil)
		var calls atomic.Int32
		prev := influencerRecreatePlanner
		t.Cleanup(func() { influencerRecreatePlanner = prev })
		influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
			calls.Add(1)
			return service.InfluencerRecreatePlan{}, service.ErrInfluencerRecreateTimeout
		}

		// Timeout persists state=unknown and refuses replay on retry.
		taskTimeout, outTimeout := enqueueRecreateTask(t, db, user, scanner, 2)
		err := prepareInfluencerVideoPrompt(context.Background(), taskTimeout, outTimeout, scanner, "correction")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "超时")
		assert.Equal(t, int32(1), calls.Load())

		var storedTimeout model.Task
		require.NoError(t, db.First(&storedTimeout, taskTimeout.ID).Error)
		require.NotNil(t, storedTimeout.PrivateData.RecreatePreparation)
		assert.Equal(t, model.GenerationRecreatePlanUnknown, storedTimeout.PrivateData.RecreatePreparation.State)

		replayErr := prepareInfluencerVideoPrompt(context.Background(), &storedTimeout, outTimeout, scanner, "correction")
		require.Error(t, replayErr)
		assert.Contains(t, replayErr.Error(), "不会自动重复规划")
		assert.Equal(t, int32(1), calls.Load())

		// Pre-existing running preparation transitions to unknown without invoking planner.
		taskRunning, outRunning := enqueueRecreateTask(t, db, user, scanner, 3)
		taskRunning.PrivateData.RecreatePreparation = &model.GenerationRecreatePreparation{
			State:     model.GenerationRecreatePlanRunning,
			StartedAt: common.GetTimestamp() - 10,
		}
		require.NoError(t, db.Model(&model.Task{}).Where("id = ?", taskRunning.ID).Update("private_data", taskRunning.PrivateData).Error)
		runningErr := prepareInfluencerVideoPrompt(context.Background(), taskRunning, outRunning, scanner, "correction")
		require.Error(t, runningErr)
		assert.Contains(t, runningErr.Error(), "不会自动重复规划")
		assert.Equal(t, int32(1), calls.Load())
		var storedRunning model.Task
		require.NoError(t, db.First(&storedRunning, taskRunning.ID).Error)
		require.NotNil(t, storedRunning.PrivateData.RecreatePreparation)
		assert.Equal(t, model.GenerationRecreatePlanUnknown, storedRunning.PrivateData.RecreatePreparation.State)

		// Worker context cancellation must persist unknown (never failed) and refuse replay.
		taskCanceled, outCanceled := enqueueRecreateTask(t, db, user, scanner, 4)
		canceledCtx, cancelFn := context.WithCancel(context.Background())
		beforeCancelCalls := calls.Load()
		influencerRecreatePlanner = func(planCtx context.Context, _ service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
			calls.Add(1)
			cancelFn()
			return service.InfluencerRecreatePlan{}, planCtx.Err()
		}
		cancelErr := prepareInfluencerVideoPrompt(canceledCtx, taskCanceled, outCanceled, scanner, "correction")
		require.Error(t, cancelErr)
		assert.Contains(t, cancelErr.Error(), "不会自动重复规划")
		assert.Equal(t, beforeCancelCalls+1, calls.Load())
		var storedCanceled model.Task
		require.NoError(t, db.First(&storedCanceled, taskCanceled.ID).Error)
		require.NotNil(t, storedCanceled.PrivateData.RecreatePreparation)
		assert.Equal(t, model.GenerationRecreatePlanUnknown, storedCanceled.PrivateData.RecreatePreparation.State)
		// Replay must remain refused without invoking planner again.
		replayCancelErr := prepareInfluencerVideoPrompt(context.Background(), &storedCanceled, outCanceled, scanner, "correction")
		require.Error(t, replayCancelErr)
		assert.Contains(t, replayCancelErr.Error(), "不会自动重复规划")
		assert.Equal(t, beforeCancelCalls+1, calls.Load())

		// Non-timeout transport failure with Outcome=="unknown" trace (ctx.Err() == nil)
		// must persist state=unknown AND save PlannerTraces atomically.
		beforeUnknownTraceCalls := calls.Load()
		influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
			calls.Add(1)
			return service.InfluencerRecreatePlan{
				Traces: []service.InfluencerPlannerTrace{{Model: "gemini-4-hydrogen", Group: "g1", ChannelID: 11, Outcome: "unknown", RequestID: "req-trunc-200"}},
			}, errors.New("视频分析服务连接中断，请稍后重试")
		}
		taskUnknownTrace, outUnknownTrace := enqueueRecreateTask(t, db, user, scanner, 5)
		unknownTraceErr := prepareInfluencerVideoPrompt(context.Background(), taskUnknownTrace, outUnknownTrace, scanner, "correction")
		require.Error(t, unknownTraceErr)
		assert.Contains(t, unknownTraceErr.Error(), "不会自动重复规划")
		assert.Equal(t, beforeUnknownTraceCalls+1, calls.Load())
		var storedUnknownTrace model.Task
		require.NoError(t, db.First(&storedUnknownTrace, taskUnknownTrace.ID).Error)
		require.NotNil(t, storedUnknownTrace.PrivateData.RecreatePreparation)
		assert.Equal(t, model.GenerationRecreatePlanUnknown, storedUnknownTrace.PrivateData.RecreatePreparation.State)
		assert.Contains(t, string(storedUnknownTrace.PrivateData.PlannerTraces), `"unknown"`)

		// Normal non-unknown rejection persists state=failed AND retains failed PlannerTraces.
		influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
			calls.Add(1)
			return service.InfluencerRecreatePlan{
				Traces: []service.InfluencerPlannerTrace{{Model: "gemini-4-hydrogen", Group: "g1", ChannelID: 12, Outcome: "rejected", RequestID: "req-rej-400"}},
			}, errors.New("upstream rejected")
		}
		taskRejectedTrace, outRejectedTrace := enqueueRecreateTask(t, db, user, scanner, 6)
		rejectedErr := prepareInfluencerVideoPrompt(context.Background(), taskRejectedTrace, outRejectedTrace, scanner, "correction")
		require.Error(t, rejectedErr)
		var storedRejectedTrace model.Task
		require.NoError(t, db.First(&storedRejectedTrace, taskRejectedTrace.ID).Error)
		require.NotNil(t, storedRejectedTrace.PrivateData.RecreatePreparation)
		assert.Equal(t, model.GenerationRecreatePlanFailed, storedRejectedTrace.PrivateData.RecreatePreparation.State)
		assert.Contains(t, string(storedRejectedTrace.PrivateData.PlannerTraces), `"rejected"`)
	})

	t.Run("explore catalog reference propagates TrustedDurationSec end-to-end while browser upload leaves zero", func(t *testing.T) {
		db := referenceInspectionTestDB(t)
		prevFetch := *system_setting.GetFetchSetting()
		prevDriver := storage.GetStorageDriver()
		t.Cleanup(func() {
			*system_setting.GetFetchSetting() = prevFetch
			storage.SetGlobalDriver(prevDriver)
			invalidateInfluencerExploreCache(influencerExploreSurfaceWeb)
		})
		system_setting.GetFetchSetting().ApplyIPFilterForDomain = false
		driver := &influencerExploreTestDriver{
			influencerPresetTestDriver: newInfluencerPresetTestDriver(),
			r2:                         true,
		}
		storage.SetGlobalDriver(driver)
		invalidateInfluencerExploreCache(influencerExploreSurfaceWeb)

		hexID := strings.Repeat("d", 16) + ".mp4"
		exploreVideoURL := "https://cdn.example/influencer/catalog/web/media/" + hexID
		manifestJSON := fmt.Sprintf(`{"version":1,"hero":["tpl"],"presets":[{"id":"tpl","title":"Preset","mode":"recreate","videoUrl":%q,"thumbPath":"https://cdn.example/influencer/catalog/web/media/%s.webp","durationSec":12}],"community":[]}`, exploreVideoURL, strings.Repeat("e", 16))
		_, putErr := driver.Upload(context.Background(), influencerExploreManifestKey(influencerExploreSurfaceWeb), []byte(manifestJSON), "application/json")
		require.NoError(t, putErr)

		ownedUploadURL := "https://cdn.example/user/uploads/file_own.mp4"
		require.NoError(t, db.Create(&model.File{
			FileId: "own-upload", UserId: 41, FileUrl: ownedUploadURL, Status: model.FileStatusActive, ExpiresAt: time.Now().Add(time.Hour),
		}).Error)

		buildCtx := func() *gin.Context {
			gin.SetMode(gin.TestMode)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/pg/influencer/motion", nil)
			c.Set("id", 41)
			return c
		}

		// 1) Explore catalog video gets TrustedDurationSec from server manifest.
		outCatalog, metaCatalog, _, ok := influencerRecreateQueuedGenerationOut(buildCtx(), influencerMotionRequest{
			Mode:             "recreate",
			VideoURL:         exploreVideoURL,
			SubjectImageURLs: []string{"https://cdn.example/hero.png"},
			Resolution:       "720p",
			VideoMetadata: &service.InfluencerVideoMetadata{
				Duration: 12, VideoDuration: 12, Width: 720, Height: 1280, FrameRate: 24, VideoCodec: "h264", Container: "mp4", SizeBytes: 1234,
			},
		}, "720p", "keep", []string{"https://cdn.example/hero.png"}, nil)
		require.True(t, ok)
		assert.Equal(t, 12, metaCatalog["trusted_duration_sec"])
		assert.Equal(t, "explore_catalog", metaCatalog["video_duration_source"])

		// 2) User uploaded video with browser-declared VideoMetadata must NOT set trusted_duration_sec.
		outBrowser, metaBrowser, _, okBrowser := influencerRecreateQueuedGenerationOut(buildCtx(), influencerMotionRequest{
			Mode:             "recreate",
			VideoURL:         ownedUploadURL,
			SubjectImageURLs: []string{"https://cdn.example/hero.png"},
			Resolution:       "720p",
			VideoMetadata: &service.InfluencerVideoMetadata{
				Duration: 12, VideoDuration: 12, Width: 720, Height: 1280, FrameRate: 24, VideoCodec: "h264", Container: "mp4", SizeBytes: 1234,
			},
		}, "720p", "keep", []string{"https://cdn.example/hero.png"}, nil)
		require.True(t, okBrowser)
		assert.NotContains(t, metaBrowser, "trusted_duration_sec")

		// 3) Verify end-to-end handoff through queued Task -> prepareInfluencerVideoPrompt -> TrustedDurationSec.
		_, queueUser, queueScanner := generationCorrectionFixture(t, nil)
		prevPlanner := influencerRecreatePlanner
		t.Cleanup(func() { influencerRecreatePlanner = prevPlanner })
		var seenTrusted []int
		influencerRecreatePlanner = func(_ context.Context, in service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
			seenTrusted = append(seenTrusted, in.TrustedDurationSec)
			return service.InfluencerRecreatePlan{
				Prompt:      "Reference image 1 holds the scene. Free of captions.",
				DurationSec: 12,
			}, nil
		}

		for idx, item := range []struct {
			out  map[string]any
			meta map[string]any
		}{
			{out: outCatalog, meta: metaCatalog},
			{out: outBrowser, meta: metaBrowser},
		} {
			bodyBytes, marshalErr := common.Marshal(item.out)
			require.NoError(t, marshalErr)
			inputBytes, marshalErr := common.Marshal(item.meta)
			require.NoError(t, marshalErr)
			queuedTask := &model.Task{
				TaskID:     fmt.Sprintf("e2e-trusted-%d", idx),
				UserId:     queueUser.Id,
				Group:      "default",
				Action:     ActionInfluencerMotion,
				Status:     model.TaskStatusWaiting,
				Progress:   "0%",
				Properties: model.Properties{Input: string(inputBytes), OriginModelName: "seedance-2-5"},
				PrivateData: model.TaskPrivateData{GenerationQueue: &model.GenerationQueueRequest{
					Path: "/pg/video/generations",
					Body: bodyBytes,
				}},
			}
			require.NoError(t, queuedTask.Insert())
			claimed, claimErr := model.ClaimGenerationTasks(context.Background(), queueUser.Id, queueScanner.TaskID)
			require.NoError(t, claimErr)
			require.Len(t, claimed, 1)
			require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), claimed[0], item.out, queueScanner, "correction"))
		}
		assert.Equal(t, []int{12, 0}, seenTrusted)
		assert.Equal(t, true, metaCatalog["public_catalog_video"])
		assert.NotContains(t, metaBrowser, "public_catalog_video")

		// 4) When R2 manifest does NOT include builtin /influencer/motion/ URLs, lookup rejects removed builtin items;
		//    when R2 has no custom web manifest (or storage falls back), builtin Web Explore /influencer/motion/ matches.
		var builtinTarget influencer.BuiltinExploreItem
		for _, candidate := range append(influencer.BuiltinWebExplore().Presets, influencer.BuiltinWebExplore().Community...) {
			if sec := influencerExploreTrustedDurationSec(InfluencerExploreItem{
				DurationSec: candidate.DurationSec,
				VideoMetadata: func() *service.InfluencerVideoMetadata {
					if candidate.VideoMetadata == nil {
						return nil
					}
					return &service.InfluencerVideoMetadata{
						Duration:      candidate.VideoMetadata.Duration,
						VideoDuration: candidate.VideoMetadata.VideoDuration,
					}
				}(),
			}); sec >= service.InfluencerRecreateMinSeconds {
				builtinTarget = candidate
				break
			}
		}
		require.NotEmpty(t, builtinTarget.VideoURL)

		// Under the custom R2 manifest above (which omitted builtinTarget), builtinTarget must NOT match.
		_, foundCustom, errCustom := lookupInfluencerExploreVideoReference(context.Background(), builtinTarget.VideoURL)
		require.NoError(t, errCustom)
		assert.False(t, foundCustom, "removed builtin item must not match when custom R2 web manifest is active")

		// Clear custom web manifest so web falls back to builtinWebExploreSnapshot().
		delete(driver.objects, influencerExploreManifestKey(influencerExploreSurfaceWeb))
		invalidateInfluencerExploreCache(influencerExploreSurfaceWeb)

		_, metaBuiltin, _, okBuiltin := influencerRecreateQueuedGenerationOut(buildCtx(), influencerMotionRequest{
			Mode:             "recreate",
			VideoURL:         builtinTarget.VideoURL,
			SubjectImageURLs: []string{"https://cdn.example/hero.png"},
			Resolution:       "720p",
			VideoMetadata: &service.InfluencerVideoMetadata{
				Duration: 14, VideoDuration: 14, Width: 720, Height: 1280, FrameRate: 24, VideoCodec: "h264", Container: "mp4", SizeBytes: 1234,
			},
		}, "720p", "keep", []string{"https://cdn.example/hero.png"}, nil)
		require.True(t, okBuiltin)
		assert.GreaterOrEqual(t, metaBuiltin["trusted_duration_sec"], service.InfluencerRecreateMinSeconds)
		assert.Equal(t, "explore_catalog", metaBuiltin["video_duration_source"])
		assert.Equal(t, true, metaBuiltin["public_catalog_video"])

		// Unknown hash or spoofed host under /influencer/motion/ must NOT receive trusted metadata.
		_, foundUnknown, errUnknown := lookupInfluencerExploreVideoReference(context.Background(), "https://files.omnimux.ai/influencer/motion/deadbeefdeadbeef.mp4")
		require.NoError(t, errUnknown)
		assert.False(t, foundUnknown)
		spoofed := strings.Replace(builtinTarget.VideoURL, "https://files.omnimux.ai/", "https://cdn.example/", 1)
		_, foundSpoofed, errSpoofed := lookupInfluencerExploreVideoReference(context.Background(), spoofed)
		require.NoError(t, errSpoofed)
		assert.False(t, foundSpoofed)
	})
}
