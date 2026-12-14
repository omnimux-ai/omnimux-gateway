package controller

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func motionPlanTask(input string) *model.Task {
	return &model.Task{Action: ActionInfluencerMotion, Properties: model.Properties{Input: input}}
}

func stubMotionPlanner(t *testing.T, plan service.InfluencerMotionPlan, err error, seen *service.InfluencerMotionPlanInput) {
	t.Helper()
	previous := influencerMotionPlanner
	t.Cleanup(func() { influencerMotionPlanner = previous })
	influencerMotionPlanner = func(_ context.Context, in service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
		if seen != nil {
			*seen = in
		}
		return plan, err
	}
}

func TestPlanInfluencerMotionPromptReplacesFixedFramingForMotion(t *testing.T) {
	for _, tc := range []struct {
		name, videoKey, imageKey string
	}{
		{"canonical", "video_urls", "image_urls"},
		{"legacy", "videos", "images"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var seen service.InfluencerMotionPlanInput
			stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "【主体】planned【场景】x"}, nil, &seen)
			out := map[string]any{"prompt": "fixed", tc.videoKey: []any{"https://files.example/v.mp4"}, tc.imageKey: []any{"https://files.example/i.png"}}
			planInfluencerMotionPrompt(context.Background(), motionPlanTask(`{"mode":"motion","prompt":"沙发绿色","duration_sec":4,"subject_image_tags":["角色"]}`), out)
			assert.Equal(t, "【主体】planned【场景】x", out["prompt"])
			assert.Equal(t, "沙发绿色", seen.UserPrompt, "the caller's words go to the planner, not appended to a fixed framing")
			assert.Equal(t, []string{"角色"}, seen.ImageTags)
			assert.Equal(t, "https://files.example/v.mp4", seen.VideoURL)
		})
	}
}

func TestPlanInfluencerMotionPromptKeepsFixedFramingWhenPlannerFails(t *testing.T) {
	stubMotionPlanner(t, service.InfluencerMotionPlan{}, errors.New("down"), nil)
	out := map[string]any{"prompt": "fixed", "video_urls": []any{"https://files.example/v.mp4"}, "image_urls": []any{"https://files.example/i.png"}}
	planInfluencerMotionPrompt(context.Background(), motionPlanTask(`{"mode":"motion"}`), out)
	assert.Equal(t, "fixed", out["prompt"])
}

func TestPlanInfluencerMotionPromptLeavesObjectSwapUntouched(t *testing.T) {
	stubMotionPlanner(t, service.InfluencerMotionPlan{}, nil, nil)
	previous := influencerMotionPlanner
	influencerMotionPlanner = func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
		t.Fatal("object swap must not be planned")
		return service.InfluencerMotionPlan{}, nil
	}
	t.Cleanup(func() { influencerMotionPlanner = previous })
	request := validMotionRequest()
	request["mode"], request["prompt"] = "replace", ""
	recorder, probe := runMotionPrepare(t, request)
	require.True(t, probe.reached, recorder.Body.String())
	input, err := common.Marshal(probe.meta)
	require.NoError(t, err)
	planInfluencerMotionPrompt(context.Background(), motionPlanTask(string(input)), probe.body)
	assert.Equal(t, influencerMotionPrompts["replace"], probe.body["prompt"])
	assert.Equal(t, []any{motionTestImage}, probe.body["image_urls"])
	assert.Equal(t, []any{motionTestFrozenVideo}, probe.body["video_urls"])
}

func TestPlanInfluencerMotionPromptKeepsAnimalSpeciesPriority(t *testing.T) {
	stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "【主体】cat【场景】x"}, nil, nil)
	out := map[string]any{"video_urls": []any{"https://files.example/v.mp4"}, "image_urls": []any{"https://files.example/i.png"}}
	planInfluencerMotionPrompt(context.Background(), motionPlanTask(`{"mode":"motion","subject_character_type":"cat"}`), out)
	prompt, _ := out["prompt"].(string)
	require.Contains(t, prompt, "【主体】cat")
	assert.Contains(t, prompt, "PRIORITY: the saved cat species")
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

func TestPlanInfluencerMotionPromptDepthParallelSuccess(t *testing.T) {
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

			stubMotionDepthPipeline(
				t,
				true,
				func(ctx context.Context, _ service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
					entered <- "planner"
					select {
					case <-bothStarted:
					case <-time.After(2 * time.Second):
						return service.InfluencerMotionPlan{}, errors.New("planner and converter did not run concurrently")
					}
					return service.InfluencerMotionPlan{Prompt: "【素材分工】depth"}, nil
				},
				func(ctx context.Context, userID int, videoURL string) (string, func(), error) {
					entered <- "converter"
					select {
					case <-bothStarted:
					case <-time.After(2 * time.Second):
						return "", nil, errors.New("converter and planner did not run concurrently")
					}
					assert.Equal(t, 41, userID)
					assert.Equal(t, "https://files.example/orig.mp4", videoURL)
					return "https://files.example/depth.mp4", func() { t.Error("discard must not run on success") }, nil
				},
			)

			task := motionPlanTask(`{"mode":"motion","subject_character_type":"cat"}`)
			task.UserId = 41
			out := map[string]any{
				"prompt":    "fixed",
				tc.videoKey: []any{"https://files.example/orig.mp4"},
				tc.imageKey: []any{"https://files.example/char.png"},
			}
			planInfluencerMotionPrompt(context.Background(), task, out)
			prompt, _ := out["prompt"].(string)
			assert.Contains(t, prompt, "【素材分工】depth")
			assert.Contains(t, prompt, "PRIORITY: the saved cat species")
			assert.Equal(t, []string{"https://files.example/depth.mp4"}, out[tc.videoKey])
		})
	}
}

func TestPlanInfluencerMotionPromptDepthFallbackAtomicity(t *testing.T) {
	t.Run("depth converter fails cancels sibling and falls back", func(t *testing.T) {
		stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "rgb-fallback"}, nil, nil)
		siblingCanceled := make(chan struct{})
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

		task := motionPlanTask(`{"mode":"motion"}`)
		task.UserId = 41
		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		planInfluencerMotionPrompt(context.Background(), task, out)
		select {
		case <-siblingCanceled:
		case <-time.After(time.Second):
			t.Fatal("expected converter failure to cancel sibling prompt branch")
		}
		assert.Equal(t, "rgb-fallback", out["prompt"])
		assert.Equal(t, []any{"https://files.example/orig.mp4"}, out["video_urls"])
	})

	t.Run("depth prompt fails triggers discard", func(t *testing.T) {
		stubMotionPlanner(t, service.InfluencerMotionPlan{Prompt: "rgb-fallback"}, nil, nil)
		discarded := false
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

		task := motionPlanTask(`{"mode":"motion"}`)
		task.UserId = 41
		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		planInfluencerMotionPrompt(context.Background(), task, out)
		assert.True(t, discarded)
		assert.Equal(t, "rgb-fallback", out["prompt"])
		assert.Equal(t, []any{"https://files.example/orig.mp4"}, out["video_urls"])
	})

	t.Run("parent cancel skips RGB fallback", func(t *testing.T) {
		stubMotionPlanner(t, service.InfluencerMotionPlan{}, nil, nil)
		previousRGB := influencerMotionPlanner
		influencerMotionPlanner = func(context.Context, service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
			t.Fatal("RGB fallback must not run after parent context cancellation")
			return service.InfluencerMotionPlan{}, nil
		}
		t.Cleanup(func() { influencerMotionPlanner = previousRGB })

		ctx, cancel := context.WithCancel(context.Background())
		stubMotionDepthPipeline(
			t,
			true,
			func(ctx context.Context, _ service.InfluencerMotionPlanInput) (service.InfluencerMotionPlan, error) {
				cancel()
				return service.InfluencerMotionPlan{}, ctx.Err()
			},
			func(ctx context.Context, _ int, _ string) (string, func(), error) {
				<-ctx.Done()
				return "", nil, ctx.Err()
			},
		)

		task := motionPlanTask(`{"mode":"motion"}`)
		task.UserId = 41
		out := map[string]any{
			"prompt":     "fixed",
			"video_urls": []any{"https://files.example/orig.mp4"},
			"image_urls": []any{"https://files.example/char.png"},
		}
		planInfluencerMotionPrompt(ctx, task, out)
		assert.Equal(t, "fixed", out["prompt"])
	})
}
