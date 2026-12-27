package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func stubMotionPlanner(t *testing.T, plan service.InfluencerMotionPlan, err error, seen *service.InfluencerMotionPlanInput) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	previous := influencerMotionPlanner
	t.Cleanup(func() { influencerMotionPlanner = previous })
	influencerMotionPlanner = func(_ context.Context, in service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
		calls.Add(1)
		if seen != nil {
			*seen = in
		}
		return plan, err
	}
	return &calls
}

func stubMotionDepthDisabled(t *testing.T) {
	t.Helper()
	prev := influencerMotionDepthEnabled
	t.Cleanup(func() { influencerMotionDepthEnabled = prev })
	influencerMotionDepthEnabled = func() bool { return false }
}

func stubMotionDepthPipeline(
	t *testing.T,
	enabled bool,
	planner func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error),
	converter func(context.Context, int, string) (string, func(), error),
) {
	t.Helper()
	prevEnabled := influencerMotionDepthEnabled
	prevPlanner := influencerMotionDepthPlanner
	prevConverter := influencerMotionDepthConverter
	t.Cleanup(func() {
		influencerMotionDepthEnabled = prevEnabled
		influencerMotionDepthPlanner = prevPlanner
		influencerMotionDepthConverter = prevConverter
	})
	influencerMotionDepthEnabled = func() bool { return enabled }
	if planner != nil {
		influencerMotionDepthPlanner = planner
	}
	if converter != nil {
		influencerMotionDepthConverter = converter
	}
}

func motionPlanClaimedFixture(t *testing.T, out, meta map[string]any) (model.User, *model.Task, *model.SystemTask) {
	t.Helper()
	_, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	generationMaterialQueue(t, user, out, meta, true)
	claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	return user, claimed[0], scanner
}

func motionFrozenInputs(t *testing.T, user model.User) (string, string) {
	t.Helper()
	require.NoError(t, model.DB.AutoMigrate(&model.File{}))
	driver := generationMaterialStore(t)
	videoKey := "influencer-reference/frozen/motion-video.mp4"
	imageKey := "influencer-reference/frozen/motion-subject.png"
	videoURL, err := driver.Upload(context.Background(), videoKey, []byte("frozen-video"), "video/mp4")
	require.NoError(t, err)
	imageURL, err := driver.Upload(context.Background(), imageKey, []byte("frozen-image"), "image/png")
	require.NoError(t, err)
	for i, item := range []struct {
		key, url string
	}{
		{videoKey, videoURL},
		{imageKey, imageURL},
	} {
		require.NoError(t, model.CreateFile(&model.File{
			FileId:     common.GetUUID() + string(rune('a'+i)),
			UserId:     user.Id,
			StorageKey: item.key,
			FileUrl:    item.url,
			Status:     model.FileStatusActive,
			ExpiresAt:  time.Now().Add(time.Hour),
		}))
	}
	return videoURL, imageURL
}

func TestPlanInfluencerMotionPromptReplacesFixedFramingForMotion(t *testing.T) {
	for _, tc := range []struct {
		name, videoKey, imageKey string
	}{
		{"canonical", "video_urls", "image_urls"},
		{"legacy", "videos", "images"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubMotionDepthDisabled(t)
			var seen service.InfluencerMotionPlanInput
			calls := stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "【主体】planned【场景】x"}, nil, &seen)
			out := map[string]any{
				"prompt":    "fixed",
				tc.videoKey: []any{"https://files.example/v.mp4"},
				tc.imageKey: []any{"https://files.example/i.png"},
			}
			meta := map[string]any{
				"mode":               "motion",
				"prompt":             "沙发绿色",
				"duration_sec":       4,
				"subject_image_tags": []string{"角色"},
			}
			_, task, scanner := motionPlanClaimedFixture(t, out, meta)

			require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
			assert.Equal(t, "【主体】planned【场景】x", out["prompt"])
			assert.Equal(t, "沙发绿色", seen.UserPrompt, "the caller's words go to the planner, not appended to a fixed framing")
			assert.Equal(t, []string{"角色"}, seen.ImageTags)
			assert.Equal(t, "https://files.example/v.mp4", seen.VideoURL)
			assert.Equal(t, int32(1), calls.Load())

			var stored model.Task
			require.NoError(t, model.DB.First(&stored, task.ID).Error)
			require.NotNil(t, stored.PrivateData.MotionPreparation)
			assert.Equal(t, model.GenerationMotionPlanReady, stored.PrivateData.MotionPreparation.State)
			assert.Equal(t, model.GenerationMotionPathLegacy, stored.PrivateData.MotionPreparation.Path)
			assert.Empty(t, stored.PrivateData.MotionPreparation.VideoURL)
		})
	}
}

func TestPlanInfluencerMotionPromptFailsClosedByDefaultAndAllowsExplicitFallback(t *testing.T) {
	t.Run("default fail closed stops and never replays", func(t *testing.T) {
		stubMotionDepthDisabled(t)
		calls := stubMotionPlanner(t, service.InfluencerMotionPlan{}, errors.New("down"), nil)
		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/v.mp4"},
			"image_urls": []any{"https://files.example/i.png"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})

		err := prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction")
		require.Error(t, err)
		assert.Equal(t, "动作规划失败或未完成，视频生成未开始", err.Error())
		assert.Equal(t, "fixed", out["prompt"])
		assert.Equal(t, int32(1), calls.Load())

		var stored model.Task
		require.NoError(t, model.DB.First(&stored, task.ID).Error)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Equal(t, model.GenerationMotionPlanFailed, stored.PrivateData.MotionPreparation.State)
		assert.Empty(t, stored.PrivateData.MotionPreparation.Prompt)
		var details influencerMotionPlanDetails
		require.NoError(t, common.Unmarshal(stored.PrivateData.MotionPreparation.Details, &details))
		assert.False(t, details.FallbackAllowed)
		assert.False(t, details.FallbackUsed)

		mode, needsPlan := influencerVideoTaskNeedsPlanning(&stored)
		assert.Equal(t, "motion", mode)
		assert.False(t, needsPlan)
		err = prepareInfluencerMotionPrompt(context.Background(), &stored, out, scanner, "correction")
		require.Error(t, err)
		assert.Equal(t, int32(1), calls.Load(), "failed preparation must never replay planner")
	})

	t.Run("explicit fallback opt in records static_fallback and reuses on recovery", func(t *testing.T) {
		t.Setenv("INFLUENCER_MOTION_ALLOW_STATIC_FALLBACK", "true")
		stubMotionDepthDisabled(t)
		calls := stubMotionPlanner(t, service.InfluencerMotionPlan{}, errors.New("down"), nil)
		out := map[string]any{
			"prompt":     "fixed-english-framing",
			"video_urls": []any{"https://files.example/v.mp4"},
			"image_urls": []any{"https://files.example/i.png"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.Equal(t, "fixed-english-framing", out["prompt"])
		assert.Equal(t, int32(1), calls.Load())

		var stored model.Task
		require.NoError(t, model.DB.First(&stored, task.ID).Error)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Equal(t, model.GenerationMotionPlanReady, stored.PrivateData.MotionPreparation.State)
		assert.Equal(t, model.GenerationMotionPathStaticFallback, stored.PrivateData.MotionPreparation.Path)
		assert.Equal(t, "fixed-english-framing", stored.PrivateData.MotionPreparation.Prompt)
		var details influencerMotionPlanDetails
		require.NoError(t, common.Unmarshal(stored.PrivateData.MotionPreparation.Details, &details))
		assert.True(t, details.FallbackAllowed)
		assert.True(t, details.FallbackUsed)

		recoveredOut := map[string]any{
			"prompt":     "stale",
			"video_urls": []any{"https://files.example/v.mp4"},
			"image_urls": []any{"https://files.example/i.png"},
		}
		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), &stored, recoveredOut, scanner, "correction"))
		assert.Equal(t, "fixed-english-framing", recoveredOut["prompt"])
		assert.Equal(t, int32(1), calls.Load())
	})
}

func TestPlanInfluencerMotionPromptLeavesObjectSwapUntouched(t *testing.T) {
	stubMotionDepthDisabled(t)
	previous := influencerMotionPlanner
	influencerMotionPlanner = func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
		t.Fatal("object swap must not be planned by motion planner")
		return service.InfluencerMotionPlan{}, nil
	}
	t.Cleanup(func() { influencerMotionPlanner = previous })
	request := validMotionRequest()
	request["mode"], request["prompt"] = "replace", ""
	recorder, probe := runMotionPrepare(t, request)
	require.True(t, probe.reached, recorder.Body.String())
	var meta map[string]any
	encodedMeta, err := common.Marshal(probe.meta)
	require.NoError(t, err)
	require.NoError(t, common.Unmarshal(encodedMeta, &meta))
	_, task, scanner := motionPlanClaimedFixture(t, probe.body, meta)

	err = prepareInfluencerMotionPrompt(context.Background(), task, probe.body, scanner, "correction")
	require.Error(t, err)
	assert.Equal(t, influencerMotionPrompts["replace"], probe.body["prompt"])
	assert.Equal(t, []any{motionTestImage}, probe.body["images"])
	assert.Equal(t, []any{motionTestFrozenVideo}, probe.body["video_urls"])
}

func TestPlanInfluencerMotionPromptKeepsAnimalSpeciesPriority(t *testing.T) {
	stubMotionDepthDisabled(t)
	calls := stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "【主体】cat【场景】x"}, nil, nil)
	out := map[string]any{
		"video_urls": []any{"https://files.example/v.mp4"},
		"image_urls": []any{"https://files.example/i.png"},
	}
	_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion", "subject_character_type": "cat"})
	require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
	prompt, _ := out["prompt"].(string)
	require.Contains(t, prompt, "【主体】cat")
	assert.Equal(t, 1, strings.Count(prompt, "PRIORITY: the saved cat species"))

	var stored model.Task
	require.NoError(t, model.DB.First(&stored, task.ID).Error)
	recoveredOut := map[string]any{
		"video_urls": []any{"https://files.example/v.mp4"},
		"image_urls": []any{"https://files.example/i.png"},
	}
	require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), &stored, recoveredOut, scanner, "correction"))
	assert.Equal(t, prompt, recoveredOut["prompt"])
	assert.Equal(t, 1, strings.Count(recoveredOut["prompt"].(string), "PRIORITY: the saved cat species"))
	assert.Equal(t, int32(1), calls.Load())
}

func TestPlanInfluencerMotionPromptDepthParallelSuccessAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, videoKey, imageKey string
	}{
		{"canonical", "video_urls", "image_urls"},
		{"legacy", "videos", "images"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "fallback"}, nil, nil)
			previousRGB := influencerMotionPlanner
			influencerMotionPlanner = func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				t.Fatal("legacy RGB planner must not run when depth path succeeds")
				return service.InfluencerMotionPlan{}, nil
			}
			t.Cleanup(func() { influencerMotionPlanner = previousRGB })

			entered := make(chan string, 2)
			bothStarted := make(chan struct{})
			go func() {
				<-entered
				<-entered
				close(bothStarted)
			}()

			var depthPlannerCalls, depthConvCalls atomic.Int32
			out := map[string]any{
				"prompt":    "fixed",
				tc.videoKey: []any{"https://files.example/orig.mp4"},
				tc.imageKey: []any{"https://files.example/char.png"},
			}
			user, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion", "subject_character_type": "cat"})

			stubMotionDepthPipeline(
				t,
				true,
				func(ctx context.Context, _ service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
					depthPlannerCalls.Add(1)
					entered <- "planner"
					select {
					case <-bothStarted:
					case <-time.After(2 * time.Second):
						return service.InfluencerMotionPlan{}, errors.New("planner and converter did not run concurrently")
					}
					return service.InfluencerMotionPlan{
						Prompt: "【素材分工】depth",
						Traces: []service.InfluencerPlannerTrace{{Outcome: "received", Transport: "openai_chat"}},
					}, nil
				},
				func(ctx context.Context, userID int, videoURL string) (string, func(), error) {
					depthConvCalls.Add(1)
					entered <- "converter"
					select {
					case <-bothStarted:
					case <-time.After(2 * time.Second):
						return "", nil, errors.New("converter and planner did not run concurrently")
					}
					assert.Equal(t, user.Id, userID)
					assert.Equal(t, "https://files.example/orig.mp4", videoURL)
					return "https://files.example/depth.mp4", func() { t.Error("discard must not run on success") }, nil
				},
			)

			require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
			prompt, _ := out["prompt"].(string)
			assert.Contains(t, prompt, "【素材分工】depth")
			assert.Contains(t, prompt, "PRIORITY: the saved cat species")
			assert.Equal(t, []string{"https://files.example/depth.mp4"}, out[tc.videoKey])
			assert.Equal(t, false, out["generate_audio"])

			var stored model.Task
			require.NoError(t, model.DB.First(&stored, task.ID).Error)
			require.NotNil(t, stored.PrivateData.MotionPreparation)
			assert.Equal(t, model.GenerationMotionPlanReady, stored.PrivateData.MotionPreparation.State)
			assert.Equal(t, model.GenerationMotionPathDepth, stored.PrivateData.MotionPreparation.Path)
			assert.Equal(t, "https://files.example/depth.mp4", stored.PrivateData.MotionPreparation.VideoURL)

			mode, needsPlan := influencerVideoTaskNeedsPlanning(&stored)
			assert.Equal(t, "motion", mode)
			assert.False(t, needsPlan)

			recoveredOut := map[string]any{
				"prompt":    "fixed",
				tc.videoKey: []any{"https://files.example/orig.mp4"},
				tc.imageKey: []any{"https://files.example/char.png"},
			}
			require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), &stored, recoveredOut, scanner, "correction"))
			assert.Equal(t, prompt, recoveredOut["prompt"])
			assert.Equal(t, []string{"https://files.example/depth.mp4"}, recoveredOut[tc.videoKey])
			assert.Equal(t, false, recoveredOut["generate_audio"])
			assert.Equal(t, int32(1), depthPlannerCalls.Load())
			assert.Equal(t, int32(1), depthConvCalls.Load())
		})
	}
}

func TestPlanInfluencerMotionPromptDepthSilentAudioCompatibility(t *testing.T) {
	tests := []struct {
		name            string
		outModel        string
		originModel     string
		wantSilentAudio bool
	}{
		{name: "seedance-2-5 keeps generate_audio=false", outModel: "seedance-2-5", wantSilentAudio: true},
		{name: "seedance-2-6 omits generate_audio", outModel: "seedance-2-6", wantSilentAudio: false},
		{name: "seedance-2.6 dotted alias omits generate_audio", outModel: "Seedance-2.6", wantSilentAudio: false},
		{name: "seedance-2-6-flash omits generate_audio", outModel: "seedance-2-6-flash", wantSilentAudio: false},
		{name: "fallback origin_model_name seedance-2-6 omits generate_audio", outModel: "", originModel: "seedance-2-6", wantSilentAudio: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := map[string]any{
				"prompt":     "fixed",
				"video_urls": []any{"https://files.example/orig.mp4"},
				"image_urls": []any{"https://files.example/char.png"},
			}
			if tc.outModel != "" {
				out["model"] = tc.outModel
			}
			_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})
			if tc.originModel != "" {
				task.Properties.OriginModelName = tc.originModel
				require.NoError(t, model.DB.Model(task).Update("properties", task.Properties).Error)
			}

			stubMotionDepthPipeline(
				t,
				true,
				func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
					return service.InfluencerMotionPlan{
						Prompt: "depth prompt",
						Traces: []service.InfluencerPlannerTrace{{Outcome: "received", Transport: "gemini_native"}},
					}, nil
				},
				func(context.Context, int, string) (string, func(), error) {
					return "https://files.example/depth.mp4", func() {}, nil
				},
			)

			require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
			assert.Equal(t, []string{"https://files.example/depth.mp4"}, out["video_urls"])
			if tc.wantSilentAudio {
				assert.Equal(t, false, out["generate_audio"])
			} else {
				assert.NotContains(t, out, "generate_audio")
			}

			var stored model.Task
			require.NoError(t, model.DB.First(&stored, task.ID).Error)
			recoveredOut := map[string]any{
				"prompt":         "fixed",
				"video_urls":     []any{"https://files.example/orig.mp4"},
				"image_urls":     []any{"https://files.example/char.png"},
				"generate_audio": false,
			}
			if tc.outModel != "" {
				recoveredOut["model"] = tc.outModel
			}
			require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), &stored, recoveredOut, scanner, "correction"))
			if tc.wantSilentAudio {
				assert.Equal(t, false, recoveredOut["generate_audio"])
			} else {
				assert.NotContains(t, recoveredOut, "generate_audio")
			}
		})
	}
}

func TestPlanInfluencerMotionPromptDepthFallbackAtomicity(t *testing.T) {
	t.Run("depth converter fails cancels sibling and falls back", func(t *testing.T) {
		stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "rgb-fallback"}, nil, nil)
		siblingCanceled := make(chan struct{})
		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})
		stubMotionDepthPipeline(
			t,
			true,
			func(ctx context.Context, _ service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				select {
				case <-ctx.Done():
					close(siblingCanceled)
					return service.InfluencerMotionPlan{}, ctx.Err()
				case <-time.After(2 * time.Second):
					return service.InfluencerMotionPlan{Prompt: "depth-prompt-unused"}, nil
				}
			},
			func(context.Context, int, string) (string, func(), error) {
				return "", nil, errors.New("depth service down")
			},
		)

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		select {
		case <-siblingCanceled:
		case <-time.After(time.Second):
			t.Fatal("expected converter failure to cancel sibling prompt branch")
		}
		assert.Equal(t, "rgb-fallback", out["prompt"])
		assert.Equal(t, []any{"https://files.example/orig.mp4"}, out["video_urls"])
		assert.Equal(t, model.GenerationMotionPathLegacy, task.PrivateData.MotionPreparation.Path)
	})

	t.Run("depth prompt fails triggers discard", func(t *testing.T) {
		stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "rgb-fallback"}, nil, nil)
		discarded := false
		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				return service.InfluencerMotionPlan{}, errors.New("vision model failed")
			},
			func(context.Context, int, string) (string, func(), error) {
				return "https://files.example/depth.mp4", func() { discarded = true }, nil
			},
		)

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.True(t, discarded)
		assert.Equal(t, "rgb-fallback", out["prompt"])
		assert.Equal(t, []any{"https://files.example/orig.mp4"}, out["video_urls"])
	})

	t.Run("finish failure after depth success triggers discard", func(t *testing.T) {
		discarded := false
		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				return service.InfluencerMotionPlan{Prompt: "【素材分工】depth"}, nil
			},
			func(context.Context, int, string) (string, func(), error) {
				// Simulate ownership loss before FinishGenerationMotionPreparation runs.
				require.NoError(t, model.DB.Model(&model.Task{}).Where("id = ?", task.ID).Update("status", model.TaskStatusDispatching).Error)
				return "https://files.example/depth.mp4", func() { discarded = true }, nil
			},
		)

		err := prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction")
		require.Error(t, err)
		assert.Equal(t, "动作规划结果未确认保存，视频生成未开始", err.Error())
		assert.True(t, discarded, "discard must clean up depth file when finish fails")
		assert.Equal(t, "fixed", out["prompt"])
	})

	t.Run("parent cancel skips RGB and static fallback then marks unknown on recovery", func(t *testing.T) {
		t.Setenv("INFLUENCER_MOTION_ALLOW_STATIC_FALLBACK", "true")
		stubMotionPlanner(t, service.InfluencerMotionPlan{}, nil, nil)
		previousRGB := influencerMotionPlanner
		influencerMotionPlanner = func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
			t.Fatal("RGB fallback must not run after parent context cancellation")
			return service.InfluencerMotionPlan{}, nil
		}
		t.Cleanup(func() { influencerMotionPlanner = previousRGB })

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		user, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})
		ctx, cancel := context.WithCancel(context.Background())
		stubMotionDepthPipeline(
			t,
			true,
			func(stepCtx context.Context, _ service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				cancel()
				return service.InfluencerMotionPlan{}, stepCtx.Err()
			},
			func(stepCtx context.Context, _ int, _ string) (string, func(), error) {
				<-stepCtx.Done()
				return "", nil, stepCtx.Err()
			},
		)

		err := prepareInfluencerMotionPrompt(ctx, task, out, scanner, "correction")
		require.Error(t, err)
		assert.Equal(t, "fixed", out["prompt"])

		newScanner := &model.SystemTask{TaskID: "motion-recovery-scanner"}
		require.NoError(t, model.DB.Model(&model.SystemTaskLock{}).Where("type = ?", model.SystemTaskTypeGenerationQueue).Updates(map[string]any{
			"task_id":   newScanner.TaskID,
			"locked_by": "replacement",
		}).Error)
		require.NoError(t, model.RecoverGenerationClaims(context.Background(), newScanner, "replacement"))
		reclaimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, newScanner.TaskID)
		require.NoError(t, err)
		require.Len(t, reclaimed, 1)

		err = prepareInfluencerMotionPrompt(context.Background(), reclaimed[0], out, newScanner, "replacement")
		require.Error(t, err)
		assert.Equal(t, "动作规划未完成或结果待核对，视频生成未开始，不会自动重复规划", err.Error())
		assert.Equal(t, model.GenerationMotionPlanUnknown, reclaimed[0].PrivateData.MotionPreparation.State)
	})
}

func TestPlanInfluencerMotionPromptUnobservedAndUnknownOutcomes(t *testing.T) {
	t.Run("unobserved video reports user safe reason", func(t *testing.T) {
		stubMotionDepthDisabled(t)
		stubMotionPlanner(t, service.InfluencerMotionPlan{
			Traces: []service.InfluencerPlannerTrace{{Outcome: "received"}},
		}, service.ErrInfluencerMotionVideoUnobserved, nil)
		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/v.mp4"},
			"image_urls": []any{"https://files.example/i.png"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})

		err := prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction")
		require.Error(t, err)
		assert.Equal(t, "参考视频动作解析未观察到视频画面，视频生成未开始", err.Error())
		assert.Equal(t, model.GenerationMotionPlanFailed, task.PrivateData.MotionPreparation.State)
	})

	t.Run("unknown planner trace transitions to unknown and blocks retry", func(t *testing.T) {
		stubMotionDepthDisabled(t)
		calls := stubMotionPlanner(t, service.InfluencerMotionPlan{
			Traces: []service.InfluencerPlannerTrace{{Outcome: "unknown"}},
		}, errors.New("stream truncated"), nil)
		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/v.mp4"},
			"image_urls": []any{"https://files.example/i.png"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})

		err := prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction")
		require.Error(t, err)
		assert.Equal(t, "动作规划结果待核对，视频生成未开始，不会自动重复规划", err.Error())
		assert.Equal(t, model.GenerationMotionPlanUnknown, task.PrivateData.MotionPreparation.State)

		var stored model.Task
		require.NoError(t, model.DB.First(&stored, task.ID).Error)
		err = prepareInfluencerMotionPrompt(context.Background(), &stored, out, scanner, "correction")
		require.Error(t, err)
		assert.Equal(t, int32(1), calls.Load())
	})
}

func TestMotionDispatchFailClosedFallbackAndDepthRecoveryEndToEnd(t *testing.T) {
	t.Run("default fail closed stops before upstream submit and native charge", func(t *testing.T) {
		var upstreamCalls atomic.Int32
		db, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			upstreamCalls.Add(1)
			_, _ = w.Write([]byte(`{"id":"unexpected-submit"}`))
		}))
		precharged := generationMaterialObservePrecharge(t, db)
		videoURL, imageURL := motionFrozenInputs(t, user)
		stubMotionDepthDisabled(t)
		planCalls := stubMotionPlanner(t, service.InfluencerMotionPlan{}, errors.New("planner down"), nil)

		out := map[string]any{
			"model":      "queue-correction",
			"prompt":     "fixed",
			"video_urls": []string{videoURL},
			"image_urls": []string{imageURL},
		}
		meta := map[string]any{"kind": "motion", "mode": "motion", "duration_sec": 5}
		task := generationMaterialQueue(t, user, out, meta, true)
		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)

		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "correction")

		assert.Equal(t, int32(1), planCalls.Load())
		assert.Zero(t, upstreamCalls.Load(), "failed planning must stop before upstream video send")
		assert.False(t, precharged.Load(), "failed planning must stop before native charge")

		stored, found, err := model.GetByTaskId(user.Id, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Equal(t, model.GenerationMotionPlanFailed, stored.PrivateData.MotionPreparation.State)
		assert.Zero(t, stored.Quota)

		account, err := model.GetUserById(user.Id, false)
		require.NoError(t, err)
		assert.Equal(t, 100000, account.Quota)
	})

	t.Run("explicit fallback opt-in submits static framing and retains audit", func(t *testing.T) {
		t.Setenv("INFLUENCER_MOTION_ALLOW_STATIC_FALLBACK", "true")
		var upstreamCalls atomic.Int32
		var sentPrompt string
		_, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upstreamCalls.Add(1)
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			var body map[string]any
			require.NoError(t, common.Unmarshal(raw, &body))
			sentPrompt, _ = body["prompt"].(string)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"vendor-fallback-ok"}`))
		}))
		videoURL, imageURL := motionFrozenInputs(t, user)
		stubMotionDepthDisabled(t)
		stubMotionPlanner(t, service.InfluencerMotionPlan{}, errors.New("planner down"), nil)

		out := map[string]any{
			"model":      "queue-correction",
			"prompt":     "fixed-english-framing",
			"video_urls": []string{videoURL},
			"image_urls": []string{imageURL},
		}
		meta := map[string]any{"kind": "motion", "mode": "motion", "duration_sec": 5}
		task := generationMaterialQueue(t, user, out, meta, true)
		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)

		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "correction")

		assert.Equal(t, int32(1), upstreamCalls.Load())
		assert.Equal(t, "fixed-english-framing", sentPrompt)
		stored, found, err := model.GetByTaskId(user.Id, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, model.TaskStatus(model.TaskStatusNotStart), stored.Status)
		assert.Equal(t, "vendor-fallback-ok", stored.PrivateData.UpstreamTaskID)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Equal(t, model.GenerationMotionPlanReady, stored.PrivateData.MotionPreparation.State)
		assert.Equal(t, model.GenerationMotionPathStaticFallback, stored.PrivateData.MotionPreparation.Path)
	})

	t.Run("depth recovery restores depth video URL and survives native handoff", func(t *testing.T) {
		var sentVideos []string
		var sentPrompt string
		_, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			var body map[string]any
			require.NoError(t, common.Unmarshal(raw, &body))
			sentPrompt, _ = body["prompt"].(string)
			if rawVideos, ok := body["video_urls"].([]any); ok {
				for _, item := range rawVideos {
					if s, ok := item.(string); ok {
						sentVideos = append(sentVideos, s)
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"vendor-depth-ok"}`))
		}))
		videoURL, imageURL := motionFrozenInputs(t, user)
		const depthURL = "https://8.8.8.8/influencer-reference/depth/recovered-depth.mp4"

		out := map[string]any{
			"model":      "queue-correction",
			"prompt":     "fixed",
			"video_urls": []string{videoURL},
			"image_urls": []string{imageURL},
		}
		meta := map[string]any{"kind": "motion", "mode": "motion", "duration_sec": 5}
		task := generationMaterialQueue(t, user, out, meta, true)
		details, err := common.Marshal(influencerMotionPlanDetails{
			DepthEnabled: true,
			DepthUsed:    true,
			Path:         model.GenerationMotionPathDepth,
			DepthOutcome: "received",
		})
		require.NoError(t, err)
		task.PrivateData.MotionPreparation = &model.GenerationMotionPreparation{
			State:     model.GenerationMotionPlanReady,
			Path:      model.GenerationMotionPathDepth,
			StartedAt: 1,
			Prompt:    "recovered-depth-prompt",
			VideoURL:  depthURL,
			Details:   json.RawMessage(details),
		}
		require.NoError(t, task.Update())

		claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
		require.NoError(t, err)
		require.Len(t, claimed, 1)

		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				t.Fatal("cached ready motion plan must not re-run depth planner")
				return service.InfluencerMotionPlan{}, nil
			},
			func(context.Context, int, string) (string, func(), error) {
				t.Fatal("cached ready motion plan must not re-run depth converter")
				return "", nil, nil
			},
		)

		dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "correction")

		assert.Equal(t, "recovered-depth-prompt", sentPrompt)
		assert.Equal(t, []string{depthURL}, sentVideos)
		stored, found, err := model.GetByTaskId(user.Id, task.TaskID)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, model.TaskStatus(model.TaskStatusNotStart), stored.Status)
		assert.Equal(t, "vendor-depth-ok", stored.PrivateData.UpstreamTaskID)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Equal(t, depthURL, stored.PrivateData.MotionPreparation.VideoURL)
	})
}

func TestInfluencerMotionAllowStaticFallbackEnvParsing(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{raw: "", want: false},
		{raw: "false", want: false},
		{raw: "0", want: false},
		{raw: "no", want: false},
		{raw: "off", want: false},
		{raw: "true", want: true},
		{raw: "1", want: true},
		{raw: "yes", want: true},
		{raw: "on", want: true},
		{raw: " TRUE ", want: true},
		{raw: " Yes ", want: true},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			t.Setenv("INFLUENCER_MOTION_ALLOW_STATIC_FALLBACK", tc.raw)
			assert.Equal(t, tc.want, influencerMotionAllowStaticFallback())
		})
	}
}

func TestPlanInfluencerMotionPromptRejectsInvalidPlannerGroupBeforeDepthConversion(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sharedEnv string
		motionEnv string
	}{
		{name: "shared comma list", sharedEnv: "group-a,group-b,group-c"},
		{name: "mode comma list overrides valid shared", sharedEnv: "shared-low", motionEnv: "low,default"},
		{name: "mode auto", sharedEnv: "shared-low", motionEnv: "auto"},
		{name: "shared uppercase auto", sharedEnv: " AUTO "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("INFLUENCER_PLANNER_GROUP", tc.sharedEnv)
			t.Setenv("INFLUENCER_MOTION_PLANNER_GROUP", tc.motionEnv)
			t.Setenv("INFLUENCER_MOTION_ALLOW_STATIC_FALLBACK", "")

			var depthPlannerCalls, depthConvCalls atomic.Int32
			legacyCalls := stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "unused"}, nil, nil)
			stubMotionDepthPipeline(
				t,
				true,
				func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
					depthPlannerCalls.Add(1)
					return service.InfluencerMotionPlan{}, nil
				},
				func(context.Context, int, string) (string, func(), error) {
					depthConvCalls.Add(1)
					return "https://files.example/depth.mp4", nil, nil
				},
			)

			out := map[string]any{
				"prompt":     "fixed",
				"video_urls": []any{"https://files.example/orig.mp4"},
				"image_urls": []any{"https://files.example/char.png"},
			}
			_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})

			err := prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction")
			require.Error(t, err)
			assert.Equal(t, "动作规划失败或未完成，视频生成未开始", err.Error())
			assert.NotContains(t, err.Error(), "INFLUENCER_")
			assert.NotContains(t, err.Error(), "group-a")
			assert.Zero(t, depthConvCalls.Load(), "depth converter sidecar must not be called on invalid group config")
			assert.Zero(t, depthPlannerCalls.Load(), "depth planner must not be called on invalid group config")
			assert.Zero(t, legacyCalls.Load(), "legacy planner must not be called on invalid group config")

			var stored model.Task
			require.NoError(t, model.DB.First(&stored, task.ID).Error)
			require.NotNil(t, stored.PrivateData.MotionPreparation)
			assert.Equal(t, model.GenerationMotionPlanFailed, stored.PrivateData.MotionPreparation.State)
			var details influencerMotionPlanDetails
			require.NoError(t, common.Unmarshal(stored.PrivateData.MotionPreparation.Details, &details))
			assert.True(t, details.DepthEnabled)
			assert.False(t, details.DepthUsed)
			assert.Equal(t, "not_sent", details.DepthOutcome)
			assert.Equal(t, "not_sent", details.LegacyOutcome)
		})
	}

	t.Run("valid mode env overrides comma shared env and proceeds with depth conversion", func(t *testing.T) {
		t.Setenv("INFLUENCER_PLANNER_GROUP", "group-a,group-b")
		t.Setenv("INFLUENCER_MOTION_PLANNER_GROUP", "motion-low")

		var depthPlannerCalls, depthConvCalls atomic.Int32
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				depthPlannerCalls.Add(1)
				return service.InfluencerMotionPlan{Prompt: "【素材分工】depth"}, nil
			},
			func(context.Context, int, string) (string, func(), error) {
				depthConvCalls.Add(1)
				return "https://files.example/depth.mp4", nil, nil
			},
		)

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.Equal(t, int32(1), depthPlannerCalls.Load())
		assert.Equal(t, int32(1), depthConvCalls.Load())
		require.NotNil(t, task.PrivateData.MotionPreparation)
		assert.Equal(t, model.GenerationMotionPlanReady, task.PrivateData.MotionPreparation.State)
		assert.Equal(t, "https://files.example/depth.mp4", task.PrivateData.MotionPreparation.VideoURL)
	})
}

func TestPrepareInfluencerMotionRejectsExpiredManagedSubjectImage(t *testing.T) {
	previousDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.File{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, sqlDB.Close())
	})

	driver := generationMaterialStore(t)
	now := time.Now()
	expiredKey := "photos/file_expired.jpg"
	pastExpiryKey := "photos/file_past_expiry.jpg"
	otherOwnerKey := "photos/file_other_owner.jpg"
	activeKey := "photos/file_active.jpg"
	prefixUploadKey := "influencer/file_expired_in_prefix.jpg"
	missingURL := driver.GetPublicURL("photos/file_missing.jpg")
	presetURL := driver.GetPublicURL("influencer/presets/sample.webp")
	externalURL := "https://8.8.4.4/external.png"

	rows := []model.File{
		{
			FileId:     "file_expired",
			UserId:     41,
			StorageKey: expiredKey,
			FileUrl:    driver.GetPublicURL(expiredKey),
			Status:     model.FileStatusExpired,
			CreatedAt:  now.Add(-73 * time.Hour),
			ExpiresAt:  now.Add(time.Hour),
		},
		{
			FileId:     "file_expired_in_prefix",
			UserId:     41,
			StorageKey: prefixUploadKey,
			FileUrl:    driver.GetPublicURL(prefixUploadKey),
			Status:     model.FileStatusExpired,
			CreatedAt:  now.Add(-73 * time.Hour),
			ExpiresAt:  now.Add(-time.Minute),
		},
		{
			FileId:     "file_past_expiry",
			UserId:     41,
			StorageKey: pastExpiryKey,
			FileUrl:    driver.GetPublicURL(pastExpiryKey),
			Status:     model.FileStatusActive,
			CreatedAt:  now.Add(-73 * time.Hour),
			ExpiresAt:  now.Add(-time.Minute),
		},
		{
			FileId:     "file_other_owner",
			UserId:     99,
			StorageKey: otherOwnerKey,
			FileUrl:    driver.GetPublicURL(otherOwnerKey),
			Status:     model.FileStatusActive,
			CreatedAt:  now.Add(-time.Hour),
			ExpiresAt:  now.Add(24 * time.Hour),
		},
		{
			FileId:     "file_active",
			UserId:     41,
			StorageKey: activeKey,
			FileUrl:    driver.GetPublicURL(activeKey),
			Status:     model.FileStatusActive,
			CreatedAt:  now.Add(-time.Hour),
			ExpiresAt:  now.Add(24 * time.Hour),
		},
	}
	for i := range rows {
		require.NoError(t, db.Create(&rows[i]).Error)
	}

	for _, tc := range []struct {
		name     string
		imageURL string
		wantOK   bool
	}{
		{name: "expired status", imageURL: driver.GetPublicURL(expiredKey), wantOK: false},
		{name: "expired under static-like prefix", imageURL: driver.GetPublicURL(prefixUploadKey), wantOK: false},
		{name: "missing file_ under static-like prefix", imageURL: driver.GetPublicURL("influencer/file_deleted_in_prefix.jpg"), wantOK: false},
		{name: "trailing dot host expired", imageURL: strings.Replace(driver.GetPublicURL(expiredKey), "https://8.8.8.8/", "https://8.8.8.8./", 1), wantOK: false},
		{name: "uppercase frozen path", imageURL: driver.GetPublicURL("Influencer-Reference/Frozen/clip.png"), wantOK: false},
		{name: "past expires_at", imageURL: driver.GetPublicURL(pastExpiryKey), wantOK: false},
		{name: "other owner", imageURL: driver.GetPublicURL(otherOwnerKey), wantOK: false},
		{name: "missing managed record", imageURL: missingURL, wantOK: false},
		{name: "active owned upload", imageURL: driver.GetPublicURL(activeKey), wantOK: true},
		{name: "built-in preset path", imageURL: presetURL, wantOK: true},
		{name: "external public url", imageURL: externalURL, wantOK: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := validMotionRequest()
			req["subject_image_url"] = tc.imageURL
			rec, probe := runMotionPrepare(t, req)
			if tc.wantOK {
				assert.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
				assert.True(t, probe.reached)
				return
			}
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.False(t, probe.reached)
			var body struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &body))
			assert.Equal(t, "invalid_reference_image", body.Error.Code)
			assert.Contains(t, rec.Body.String(), "参考图片已过期或不可用")
		})
	}

	t.Run("unauthenticated userID fails closed for managed file row", func(t *testing.T) {
		err := verifyManagedInfluencerImageFile(context.Background(), 0, driver.GetPublicURL(activeKey))
		assert.ErrorIs(t, err, errManagedInfluencerImageUnavailable)
	})

	t.Run("untrimmed managed expired url is rejected", func(t *testing.T) {
		err := verifyManagedInfluencerImageFile(context.Background(), 41, " "+driver.GetPublicURL(expiredKey)+" ")
		assert.ErrorIs(t, err, errManagedInfluencerImageUnavailable)
	})

	t.Run("recreate analysis rejects expired managed image", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		engine := gin.New()
		engine.POST("/api/influencer/v1/recreate/analysis", func(c *gin.Context) {
			c.Set("id", 41)
			c.Next()
		}, PostInfluencerRecreateAnalyze)
		payload, err := common.Marshal(map[string]any{
			"video_url":  motionTestVideo,
			"image_urls": []string{driver.GetPublicURL(expiredKey)},
			"resolution": "720p",
		})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/influencer/v1/recreate/analysis", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		var body struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, "invalid_reference_image", body.Error.Code)
		assert.Contains(t, rec.Body.String(), "参考图片已过期或不可用")
	})
}

func TestPlanInfluencerMotionPromptFailsFastOnUnavailableReference(t *testing.T) {
	t.Run("depth unavailable skips legacy planner and static fallback", func(t *testing.T) {
		t.Setenv("INFLUENCER_MOTION_ALLOW_STATIC_FALLBACK", "true")
		var depthCalls, convCalls atomic.Int32
		legacyCalls := stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "unused"}, nil, nil)
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				depthCalls.Add(1)
				return service.InfluencerMotionPlan{}, service.ErrInfluencerMotionReferenceUnavailable
			},
			func(context.Context, int, string) (string, func(), error) {
				convCalls.Add(1)
				return "", nil, context.Canceled
			},
		)

		out := map[string]any{
			"prompt":     "fixed-english-framing",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/expired.jpg"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})

		err := prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction")
		require.Error(t, err)
		assert.Equal(t, "参考图片或参考视频已过期或无法访问，请重新上传后再试，视频生成未开始", err.Error())
		assert.Equal(t, int32(1), depthCalls.Load())
		assert.Zero(t, legacyCalls.Load(), "unavailable reference must skip legacy planner call")

		var stored model.Task
		require.NoError(t, model.DB.First(&stored, task.ID).Error)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Equal(t, model.GenerationMotionPlanFailed, stored.PrivateData.MotionPreparation.State)
		var details influencerMotionPlanDetails
		require.NoError(t, common.Unmarshal(stored.PrivateData.MotionPreparation.Details, &details))
		assert.Equal(t, "failed", details.DepthOutcome)
		assert.Equal(t, "not_sent", details.LegacyOutcome)
		assert.False(t, details.FallbackUsed)
	})

	t.Run("legacy-only unavailable returns clear message without static fallback", func(t *testing.T) {
		t.Setenv("INFLUENCER_MOTION_ALLOW_STATIC_FALLBACK", "true")
		stubMotionDepthDisabled(t)
		legacyCalls := stubMotionPlanner(t, service.InfluencerMotionPlan{}, service.ErrInfluencerMotionReferenceUnavailable, nil)

		out := map[string]any{
			"prompt":     "fixed-english-framing",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/expired.jpg"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, map[string]any{"mode": "motion"})

		err := prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction")
		require.Error(t, err)
		assert.Equal(t, "参考图片或参考视频已过期或无法访问，请重新上传后再试，视频生成未开始", err.Error())
		assert.Equal(t, int32(1), legacyCalls.Load())
	})
}

func TestPreflightInfluencerFrozenMediaRejectsExpiredManagedImage(t *testing.T) {
	previousDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.File{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		model.DB = previousDB
		require.NoError(t, sqlDB.Close())
	})

	driver := generationMaterialStore(t)
	imageKey := "photos/file_expired_after_enqueue.jpg"
	imageURL := driver.GetPublicURL(imageKey)
	require.NoError(t, db.Create(&model.File{
		FileId:     "file_expired_after_enqueue",
		UserId:     41,
		StorageKey: imageKey,
		FileUrl:    imageURL,
		Status:     model.FileStatusExpired,
		CreatedAt:  time.Now().Add(-73 * time.Hour),
		ExpiresAt:  time.Now().Add(-time.Minute),
	}).Error)

	err = preflightInfluencerFrozenMedia(context.Background(), 41, map[string]any{
		"images": []any{imageURL},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, errManagedInfluencerImageUnavailable)
}

func TestShouldAttachInfluencerMotionStyleBlur(t *testing.T) {
	t.Setenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR", "")
	assert.False(t, shouldAttachInfluencerMotionStyleBlur("", 8.0, 1, []string{"角色"}, ""))

	t.Setenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR", "true")
	cases := []struct {
		name        string
		envOff      bool
		charType    string
		durationSec float64
		imgCount    int
		tags        []string
		prompt      string
		wantStyle   bool
	}{
		{name: "single default role at 15s", durationSec: 15.0, imgCount: 1, tags: []string{"角色"}, wantStyle: true},
		{name: "single untagged image", durationSec: 8.0, imgCount: 1, wantStyle: true},
		{name: "multi identity cards", durationSec: 12.0, imgCount: 2, tags: []string{"人脸标准卡", "素衣全身卡"}, wantStyle: true},
		{name: "mixed case character tag", durationSec: 10.0, imgCount: 1, tags: []string{"Character"}, wantStyle: true},
		{name: "extra trailing tags ignored safely", durationSec: 8.0, imgCount: 1, tags: []string{"角色", "服装参考"}, wantStyle: true},
		{name: "zero duration denied", durationSec: 0, imgCount: 1, tags: []string{"角色"}, wantStyle: false},
		{name: "NaN duration denied", durationSec: math.NaN(), imgCount: 1, tags: []string{"角色"}, wantStyle: false},
		{name: "over 15s fractional denied", durationSec: 15.1, imgCount: 1, tags: []string{"角色"}, wantStyle: false},
		{name: "16s clip denied", durationSec: 16.0, imgCount: 1, tags: []string{"角色"}, wantStyle: false},
		{name: "30s clip denied", durationSec: 30.0, imgCount: 1, tags: []string{"角色"}, wantStyle: false},
		{name: "untagged multi image denied", durationSec: 8.0, imgCount: 2, wantStyle: false},
		{name: "missing tag entry denied", durationSec: 8.0, imgCount: 2, tags: []string{"角色"}, wantStyle: false},
		{name: "empty tag element denied", durationSec: 8.0, imgCount: 2, tags: []string{"角色", ""}, wantStyle: false},
		{name: "custom prompt denied", durationSec: 8.0, imgCount: 1, tags: []string{"角色"}, prompt: "穿红色外套", wantStyle: false},
		{name: "outfit slot override denied", durationSec: 8.0, imgCount: 2, tags: []string{"角色", "服装参考"}, wantStyle: false},
		{name: "scene slot override denied", durationSec: 8.0, imgCount: 2, tags: []string{"角色", "场景参考"}, wantStyle: false},
		{name: "hair slot override denied", durationSec: 8.0, imgCount: 2, tags: []string{"角色", "发型参考"}, wantStyle: false},
		{name: "style slot override denied", durationSec: 8.0, imgCount: 2, tags: []string{"角色", "风格参考"}, wantStyle: false},
		{name: "styled anchor tag denied", durationSec: 8.0, imgCount: 1, tags: []string{"定妆锚点"}, wantStyle: false},
		{name: "first frame tag denied", durationSec: 8.0, imgCount: 1, tags: []string{"首帧"}, wantStyle: false},
		{name: "combined ref tag denied", durationSec: 8.0, imgCount: 1, tags: []string{"综合参考"}, wantStyle: false},
		{name: "non-human character denied", charType: "cat", durationSec: 8.0, imgCount: 1, tags: []string{"角色"}, wantStyle: false},
		{name: "env disabled denied", envOff: true, durationSec: 8.0, imgCount: 1, tags: []string{"角色"}, wantStyle: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.envOff {
				t.Setenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR", "false")
			} else {
				t.Setenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR", "true")
			}
			assert.Equal(t, tc.wantStyle, shouldAttachInfluencerMotionStyleBlur(tc.charType, tc.durationSec, tc.imgCount, tc.tags, tc.prompt))
		})
	}
}

func TestPrepareInfluencerMotionPromptStyleBlurEndToEndAndOverrideIsolation(t *testing.T) {
	t.Setenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR", "true")
	const validDepthPrompt = "【素材分工】\n参考@视频1与@图片1。\n【主体与服饰】\n人物锁定@图片1。\n【场景与光线】\n延续原片室内光影。\n【首帧与动作时间轴】\n同步@视频1。\n【画质、声音与锁定项】\n本阶段仅输出纯画面，全程保持完全静音，不生成任何背景音乐、人声、旁白或环境音效。"

	t.Run("default env unset disables face-blur style video and keeps single depth driver", func(t *testing.T) {
		t.Setenv("INFLUENCER_MOTION_DEPTH_STYLE_BLUR", "")
		var seenOpts service.InfluencerMotionDepthOptions
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				return service.InfluencerMotionPlan{Prompt: validDepthPrompt}, nil
			},
			func(ctx context.Context, _ int, _ string) (string, func(), error) {
				seenOpts = service.InfluencerMotionDepthOptionsFromContext(ctx)
				if seenOpts.DriverOut != nil {
					*seenOpts.DriverOut = service.MotionDriverDepth
				}
				return "https://files.example/depth.mp4", func() {}, nil
			},
		)

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		meta := map[string]any{
			"mode":               "motion",
			"duration_sec":       8,
			"subject_image_tags": []string{"角色"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, meta)

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.False(t, seenOpts.ReturnFaceBlurStyle)
		assert.Equal(t, []string{"https://files.example/depth.mp4"}, out["video_urls"])
		assert.NotContains(t, out["prompt"], "@视频2")

		var stored model.Task
		require.NoError(t, model.DB.First(&stored, task.ID).Error)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Empty(t, stored.PrivateData.MotionPreparation.StyleVideoURL)
		var details influencerMotionPlanDetails
		require.NoError(t, common.Unmarshal(stored.PrivateData.MotionPreparation.Details, &details))
		assert.False(t, details.StyleVideoUsed)
	})

	t.Run("default remake attaches driver plus face-blur style video and replays both", func(t *testing.T) {
		var seenOpts service.InfluencerMotionDepthOptions
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				return service.InfluencerMotionPlan{Prompt: validDepthPrompt}, nil
			},
			func(ctx context.Context, _ int, _ string) (string, func(), error) {
				seenOpts = service.InfluencerMotionDepthOptionsFromContext(ctx)
				if seenOpts.DriverOut != nil {
					*seenOpts.DriverOut = service.MotionDriverDepth
				}
				if seenOpts.ReturnFaceBlurStyle && seenOpts.StyleVideoURLOut != nil {
					*seenOpts.StyleVideoURLOut = "https://files.example/style_blur.mp4"
				}
				return "https://files.example/depth.mp4", func() {}, nil
			},
		)

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		meta := map[string]any{
			"mode":               "motion",
			"duration_sec":       8,
			"subject_image_tags": []string{"角色"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, meta)

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.True(t, seenOpts.ReturnFaceBlurStyle)
		assert.Equal(t, []string{"https://files.example/depth.mp4", "https://files.example/style_blur.mp4"}, out["video_urls"])
		promptStr, _ := out["prompt"].(string)
		assert.Contains(t, promptStr, "@视频2为人脸已柔焦脱敏的彩色光影、风格与转场参考视频")
		assert.Contains(t, promptStr, "严禁出现人工面部模糊块、马赛克或带入@视频2上下黑边")

		var stored model.Task
		require.NoError(t, model.DB.First(&stored, task.ID).Error)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Equal(t, "https://files.example/depth.mp4", stored.PrivateData.MotionPreparation.VideoURL)
		assert.Equal(t, "https://files.example/style_blur.mp4", stored.PrivateData.MotionPreparation.StyleVideoURL)
		var details influencerMotionPlanDetails
		require.NoError(t, common.Unmarshal(stored.PrivateData.MotionPreparation.Details, &details))
		assert.True(t, details.StyleVideoUsed)
		assert.Equal(t, service.MotionDriverDepth, details.MotionDriver)

		// Verify cached-ready recovery restores both driver and style video URLs without re-calling sidecar.
		recoveredOut := map[string]any{
			"prompt":     "stale",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), &stored, recoveredOut, scanner, "correction"))
		assert.Equal(t, []string{"https://files.example/depth.mp4", "https://files.example/style_blur.mp4"}, recoveredOut["video_urls"])
		assert.Equal(t, promptStr, recoveredOut["prompt"])
	})

	t.Run("outfit override disables face-blur style video and keeps single depth driver", func(t *testing.T) {
		var seenOpts service.InfluencerMotionDepthOptions
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				return service.InfluencerMotionPlan{Prompt: validDepthPrompt}, nil
			},
			func(ctx context.Context, _ int, _ string) (string, func(), error) {
				seenOpts = service.InfluencerMotionDepthOptionsFromContext(ctx)
				if seenOpts.DriverOut != nil {
					*seenOpts.DriverOut = service.MotionDriverDepth
				}
				return "https://files.example/depth.mp4", func() {}, nil
			},
		)

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png", "https://files.example/outfit.png"},
		}
		meta := map[string]any{
			"mode":               "motion",
			"duration_sec":       8,
			"subject_image_tags": []string{"角色", "服装参考"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, meta)

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.False(t, seenOpts.ReturnFaceBlurStyle)
		assert.Equal(t, []string{"https://files.example/depth.mp4"}, out["video_urls"])
		assert.NotContains(t, out["prompt"], "@视频2")

		var stored model.Task
		require.NoError(t, model.DB.First(&stored, task.ID).Error)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Empty(t, stored.PrivateData.MotionPreparation.StyleVideoURL)
		var details influencerMotionPlanDetails
		require.NoError(t, common.Unmarshal(stored.PrivateData.MotionPreparation.Details, &details))
		assert.False(t, details.StyleVideoUsed)
	})

	t.Run("source_duration_sec over 15s disables dual video despite rounded duration_sec", func(t *testing.T) {
		var seenOpts service.InfluencerMotionDepthOptions
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				return service.InfluencerMotionPlan{Prompt: validDepthPrompt}, nil
			},
			func(ctx context.Context, _ int, _ string) (string, func(), error) {
				seenOpts = service.InfluencerMotionDepthOptionsFromContext(ctx)
				return "https://files.example/depth.mp4", func() {}, nil
			},
		)

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		meta := map[string]any{
			"mode":                "motion",
			"duration_sec":        15,
			"source_duration_sec": 15.2,
			"subject_image_tags":  []string{"角色"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, meta)

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.False(t, seenOpts.ReturnFaceBlurStyle)
		assert.Equal(t, []string{"https://files.example/depth.mp4"}, out["video_urls"])
	})

	t.Run("pose fallback plus style video preserves both pose and @视频2 wording", func(t *testing.T) {
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				return service.InfluencerMotionPlan{Prompt: validDepthPrompt}, nil
			},
			func(ctx context.Context, _ int, _ string) (string, func(), error) {
				opts := service.InfluencerMotionDepthOptionsFromContext(ctx)
				if opts.DriverOut != nil {
					*opts.DriverOut = service.MotionDriverPose
				}
				if opts.ReturnFaceBlurStyle && opts.StyleVideoURLOut != nil {
					*opts.StyleVideoURLOut = "https://files.example/style_blur.mp4"
				}
				return "https://files.example/pose.mp4", func() {}, nil
			},
		)

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		meta := map[string]any{
			"mode":               "motion",
			"duration_sec":       8,
			"subject_image_tags": []string{"角色"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, meta)

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.Equal(t, []string{"https://files.example/pose.mp4", "https://files.example/style_blur.mp4"}, out["video_urls"])
		promptStr, _ := out["prompt"].(string)
		assert.Contains(t, promptStr, "纯黑底彩色骨骼动作参考视频")
		assert.Contains(t, promptStr, "@视频2为人脸已柔焦脱敏的彩色光影、风格与转场参考视频")
	})

	t.Run("legacy missing source_duration_sec adds rounding slack so duration_sec 15 fails closed", func(t *testing.T) {
		var seenOpts service.InfluencerMotionDepthOptions
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				return service.InfluencerMotionPlan{Prompt: validDepthPrompt}, nil
			},
			func(ctx context.Context, _ int, _ string) (string, func(), error) {
				seenOpts = service.InfluencerMotionDepthOptionsFromContext(ctx)
				return "https://files.example/depth.mp4", func() {}, nil
			},
		)

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		meta := map[string]any{
			"mode":               "motion",
			"duration_sec":       15,
			"subject_image_tags": []string{"角色"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, meta)

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.False(t, seenOpts.ReturnFaceBlurStyle)
		assert.Equal(t, []string{"https://files.example/depth.mp4"}, out["video_urls"])
	})

	t.Run("prompt over 6000-rune adaptation cap drops and cleans up style video", func(t *testing.T) {
		var cleaned []string
		longPrompt := validDepthPrompt + strings.Repeat("镜", 5800-len([]rune(validDepthPrompt)))
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				return service.InfluencerMotionPlan{Prompt: longPrompt}, nil
			},
			func(ctx context.Context, _ int, _ string) (string, func(), error) {
				opts := service.InfluencerMotionDepthOptionsFromContext(ctx)
				if opts.DriverOut != nil {
					*opts.DriverOut = service.MotionDriverDepth
				}
				if opts.ReturnFaceBlurStyle && opts.StyleVideoURLOut != nil {
					*opts.StyleVideoURLOut = "https://files.example/style_blur.mp4"
				}
				if opts.StyleCleanupOut != nil {
					*opts.StyleCleanupOut = func() { cleaned = append(cleaned, "style") }
				}
				return "https://files.example/depth.mp4", func() { cleaned = append(cleaned, "driver") }, nil
			},
		)

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		meta := map[string]any{
			"mode":                "motion",
			"duration_sec":        8,
			"source_duration_sec": 8.0,
			"subject_image_tags":  []string{"角色"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, meta)

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.Equal(t, []string{"https://files.example/depth.mp4"}, out["video_urls"])
		assert.Equal(t, longPrompt, out["prompt"])
		assert.NotContains(t, out["prompt"], "@视频2")
		assert.Equal(t, []string{"style"}, cleaned)

		var stored model.Task
		require.NoError(t, model.DB.First(&stored, task.ID).Error)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		assert.Empty(t, stored.PrivateData.MotionPreparation.StyleVideoURL)
		var details influencerMotionPlanDetails
		require.NoError(t, common.Unmarshal(stored.PrivateData.MotionPreparation.Details, &details))
		assert.False(t, details.StyleVideoUsed)
	})

	t.Run("persistence failure invokes dual cleanup for driver and style", func(t *testing.T) {
		var cleaned []string
		var taskID int64
		stubMotionDepthPipeline(
			t,
			true,
			func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				return service.InfluencerMotionPlan{Prompt: validDepthPrompt}, nil
			},
			func(ctx context.Context, _ int, _ string) (string, func(), error) {
				opts := service.InfluencerMotionDepthOptionsFromContext(ctx)
				if opts.DriverOut != nil {
					*opts.DriverOut = service.MotionDriverDepth
				}
				if opts.ReturnFaceBlurStyle && opts.StyleVideoURLOut != nil {
					*opts.StyleVideoURLOut = "https://files.example/style_blur.mp4"
				}
				styleCleanup := func() { cleaned = append(cleaned, "style") }
				if opts.StyleCleanupOut != nil {
					*opts.StyleCleanupOut = styleCleanup
				}
				// Delete the task row after Begin succeeded so FinishGenerationMotionPreparation fails.
				require.NoError(t, model.DB.Where("id = ?", taskID).Delete(&model.Task{}).Error)
				return "https://files.example/depth.mp4", func() {
					styleCleanup()
					cleaned = append(cleaned, "driver")
				}, nil
			},
		)

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		meta := map[string]any{
			"mode":                "motion",
			"duration_sec":        8,
			"source_duration_sec": 8.0,
			"subject_image_tags":  []string{"角色"},
		}
		_, task, scanner := motionPlanClaimedFixture(t, out, meta)
		taskID = task.ID

		err := prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction")
		require.Error(t, err)
		assert.Equal(t, "动作规划结果未确认保存，视频生成未开始", err.Error())
		assert.Equal(t, []string{"style", "driver"}, cleaned)
	})

	t.Run("mannequin driver adapts prompt with style video and forwards cache metadata", func(t *testing.T) {
		var seenIn service.InfluencerMotionPlanInput
		stubMotionDepthPipeline(
			t,
			true,
			func(_ context.Context, in service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				seenIn = in
				return service.InfluencerMotionPlan{Prompt: validDepthPrompt, CacheHit: true}, nil
			},
			func(ctx context.Context, _ int, _ string) (string, func(), error) {
				opts := service.InfluencerMotionDepthOptionsFromContext(ctx)
				if opts.DriverOut != nil {
					*opts.DriverOut = service.MotionDriverMannequin
				}
				if opts.ReturnFaceBlurStyle && opts.StyleVideoURLOut != nil {
					*opts.StyleVideoURLOut = "https://files.example/style_blur.mp4"
				}
				return "https://files.example/mannequin.mp4", func() {}, nil
			},
		)

		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/frozen_orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		meta := map[string]any{
			"mode":                  "motion",
			"duration_sec":          8,
			"source_duration_sec":   8.0,
			"video_url":             "https://files.example/user_upload.mp4",
			"prepared_video_sha256": "deadbeef1234",
			"subject_image_tags":    []string{"角色"},
		}
		user, task, scanner := motionPlanClaimedFixture(t, out, meta)

		require.NoError(t, prepareInfluencerMotionPrompt(context.Background(), task, out, scanner, "correction"))
		assert.Equal(t, user.Id, seenIn.UserID)
		assert.Equal(t, "https://files.example/user_upload.mp4", seenIn.SourceVideoURL)
		assert.Equal(t, "deadbeef1234", seenIn.VideoSHA256)
		assert.False(t, seenIn.PublicCatalogVideo)
		assert.Equal(t, []string{"https://files.example/mannequin.mp4", "https://files.example/style_blur.mp4"}, out["video_urls"])
		promptStr, _ := out["prompt"].(string)
		assert.Contains(t, promptStr, "哑光纯白人偶动作驱动视频")
		assert.Contains(t, promptStr, "@视频2为人脸已柔焦脱敏的彩色光影、风格与转场参考视频")
		assert.NotContains(t, promptStr, "灰度深度")

		var stored model.Task
		require.NoError(t, model.DB.First(&stored, task.ID).Error)
		require.NotNil(t, stored.PrivateData.MotionPreparation)
		var details influencerMotionPlanDetails
		require.NoError(t, common.Unmarshal(stored.PrivateData.MotionPreparation.Details, &details))
		assert.Equal(t, service.MotionDriverMannequin, details.MotionDriver)
		assert.True(t, details.StyleVideoUsed)
		assert.True(t, details.PlanCacheHit)
	})
}
