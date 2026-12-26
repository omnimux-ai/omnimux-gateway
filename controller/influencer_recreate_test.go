package controller

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/relay/channel/task/apimart"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func recreateTestContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/pg/influencer/motion", nil)
	c.Set("id", 1)
	return c
}

func validRecreatePrompt() string {
	return "Reference image 1 is the hero product, a matte black perfume bottle; it defines the cap and the glass body. " +
		"A hand lifts it against a pale grey counter in one continuous take. The frame stays free of captions, lettering, logos and watermarks."
}

// The recreation submit body must carry images and the compiled prompt and must
// never carry the reference clip: that clip was decomposition material.
func TestPrepareInfluencerMotionRequestRecreateHasNoVideo(t *testing.T) {
	c := recreateTestContext()
	req := influencerMotionRequest{
		Mode:             "recreate",
		Prompt:           validRecreatePrompt(),
		SubjectImageURLs: []string{"https://cdn.example.com/a.jpg", "https://cdn.example.com/b.jpg"},
		DurationSec:      5,
		Resolution:       "720p",
	}
	out, meta, prepared, ok := prepareInfluencerMotionRequest(c, req, true)
	require.True(t, ok)
	require.NotNil(t, prepared)
	assert.NotContains(t, out, "video_urls")
	assert.NotContains(t, out, "audio_urls")
	assert.NotContains(t, out, "videos")
	assert.NotContains(t, out, "audios")
	assert.Equal(t, "seedance-2-6", out["model"])
	assert.Equal(t, "seedance-2-6-720p-plus", out["group"])
	assert.Equal(t, "video_multi_ref", out["operation"])
	assert.Equal(t, "5", out["seconds"])
	assert.Equal(t, "9:16", out["aspect_ratio"])
	assert.Equal(t, "720p", out["resolution"])
	assert.Equal(t, req.SubjectImageURLs, out["images"])
	assert.NotContains(t, out, "duration")
	assert.NotContains(t, out, "image_urls")
	assert.NotContains(t, out, "generate_audio")
	assert.Equal(t, "recreate", meta["mode"])
	assert.Equal(t, req.SubjectImageURLs, meta["subject_image_urls"])
}

func TestPrepareInfluencerMotionRequestRecreateRejectsBadPrompt(t *testing.T) {
	cases := map[string]string{
		"empty":          "",
		"video wording":  "Reference video 1 is the source. Reference image 1 is the product. The frame stays free of captions and logos.",
		"missing images": "A product rotates in a soft studio. The frame stays free of captions, lettering, logos and watermarks.",
		"too long":       validRecreatePrompt() + strings.Repeat("文字", 2500),
	}
	for name, prompt := range cases {
		t.Run(name, func(t *testing.T) {
			c := recreateTestContext()
			_, _, _, ok := prepareInfluencerMotionRequest(c, influencerMotionRequest{
				Mode:             "recreate",
				Prompt:           prompt,
				SubjectImageURLs: []string{"https://cdn.example.com/a.jpg"},
				DurationSec:      5,
				Resolution:       "720p",
			}, true)
			assert.False(t, ok)
		})
	}
}

func TestInfluencerRecreatePromptGate(t *testing.T) {
	clean := validRecreatePrompt()
	assert.Empty(t, service.InfluencerRecreatePromptGate(clean, 2))

	assert.NotEmpty(t, service.InfluencerRecreatePromptGate(strings.Replace(clean, "image 1", "image 2", 1), 1), "image 2 does not exist")
	assert.NotEmpty(t, service.InfluencerRecreatePromptGate(strings.Replace(clean, "image 1", "image 4", 1), 2))
	assert.NotEmpty(t, service.InfluencerRecreatePromptGate(strings.Replace(clean, "Reference image 1", "The original clip", 1), 2))
	assert.NotEmpty(t, service.InfluencerRecreatePromptGate("Reference image 1 is the product.", 1), "needs the no-text constraint")
	assert.NotEmpty(t, service.InfluencerRecreatePromptGate(strings.Replace(clean, "free of captions, lettering, logos and watermarks", "with captions and logos", 1), 1))
}

// Historical recreation tasks predate video_reference_url and must keep planning
// from their original video_url. Both canonical and legacy media keys are cleared.
func TestPrepareInfluencerVideoPromptRecreatePlansAndDropsVideo(t *testing.T) {
	const finalPrompt = "Reference image 1 is the hero product. The frame stays free of captions, lettering, logos and watermarks."
	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })
	var seen service.InfluencerRecreatePlanInput
	influencerRecreatePlanner = func(_ context.Context, in service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		seen = in
		return service.InfluencerRecreatePlan{Prompt: finalPrompt, DurationSec: 8}, nil
	}

	input, err := common.Marshal(map[string]any{
		"mode":               "recreate",
		"prompt":             "keep it punchy",
		"video_url":          "https://cdn.example.com/reference.mp4",
		"subject_image_urls": []string{"https://cdn.example.com/hero.jpg", "https://cdn.example.com/detail.jpg"},
		"subject_image_tags": []string{"hero", "detail"},
		"resolution":         "720p",
		"duration_sec":       5,
	})
	require.NoError(t, err)
	task := &model.Task{Properties: model.Properties{Input: string(input)}}
	out := map[string]any{
		"model":      "seedance-2-5",
		"group":      "seedance-2-5-720p-plus",
		"resolution": "720p",
		"prompt":     "",
		"seconds":    "5",
		"images":     []any{"https://cdn.example.com/hero.jpg"},
		"video_urls": []any{"https://cdn.example.com/reference.mp4"},
		"audio_urls": []any{"https://cdn.example.com/reference.m4a"},
		"videos":     []any{"https://cdn.example.com/reference.mp4"},
		"audios":     []any{"https://cdn.example.com/reference.m4a"},
	}
	require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), task, out, nil, ""))

	assert.Equal(t, finalPrompt, out["prompt"])
	assert.Equal(t, "8", out["seconds"])
	assert.Equal(t, []string{"https://cdn.example.com/hero.jpg", "https://cdn.example.com/detail.jpg"}, out["images"])
	assert.NotContains(t, out, "duration")
	assert.NotContains(t, out, "image_urls")
	assert.NotContains(t, out, "generate_audio")
	assert.NotContains(t, out, "video_urls")
	assert.NotContains(t, out, "audio_urls")
	assert.NotContains(t, out, "videos")
	assert.NotContains(t, out, "audios")
	assert.Equal(t, "https://cdn.example.com/reference.mp4", seen.VideoURL)
	assert.Equal(t, []string{"https://cdn.example.com/hero.jpg", "https://cdn.example.com/detail.jpg"}, seen.ImageURLs)
	assert.Equal(t, []string{"hero", "detail"}, seen.ImageTags)
	assert.Equal(t, "keep it punchy", seen.UserPrompt)
}

func TestPrepareInfluencerVideoPromptRecreatePreservesLegacyMAGI2Contract(t *testing.T) {
	const finalPrompt = "Reference image 1 is the hero product. The frame stays free of captions, lettering, logos and watermarks."
	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })
	influencerRecreatePlanner = func(_ context.Context, in service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		assert.Equal(t, "1080p", in.Resolution)
		return service.InfluencerRecreatePlan{Prompt: finalPrompt, DurationSec: 8}, nil
	}

	input, err := common.Marshal(map[string]any{
		"mode":               "recreate",
		"prompt":             "legacy inflight",
		"video_url":          "https://cdn.example.com/reference.mp4",
		"subject_image_urls": []string{"https://cdn.example.com/hero.jpg", "https://cdn.example.com/detail.jpg"},
		"resolution":         "1080p",
		"duration_sec":       5,
	})
	require.NoError(t, err)
	task := &model.Task{Properties: model.Properties{Input: string(input)}}
	out := map[string]any{
		"model":          "magi-2",
		"group":          "default",
		"resolution":     "1080p",
		"prompt":         "",
		"duration":       5,
		"generate_audio": true,
		"image_urls":     []any{"https://cdn.example.com/hero.jpg"},
		"videos":         []any{"https://cdn.example.com/reference.mp4"},
		"audios":         []any{"https://cdn.example.com/reference.m4a"},
	}
	require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), task, out, nil, ""))

	assert.Equal(t, finalPrompt, out["prompt"])
	assert.Equal(t, 8, out["duration"])
	assert.Equal(t, []string{"https://cdn.example.com/hero.jpg", "https://cdn.example.com/detail.jpg"}, out["image_urls"])
	assert.Equal(t, true, out["generate_audio"])
	assert.Equal(t, "1080p", out["resolution"])
	assert.Equal(t, "default", out["group"])
	assert.NotContains(t, out, "seconds")
	assert.NotContains(t, out, "images")
	assert.NotContains(t, out, "video_urls")
	assert.NotContains(t, out, "audio_urls")
	assert.NotContains(t, out, "videos")
	assert.NotContains(t, out, "audios")
}

// A browser task may carry both the original (possibly expiring) URL and the
// server-resolved stable reference; the worker must plan from the stable one.
func TestPrepareInfluencerVideoPromptRecreatePrefersStableReference(t *testing.T) {
	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })
	var seen service.InfluencerRecreatePlanInput
	influencerRecreatePlanner = func(_ context.Context, in service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		seen = in
		return service.InfluencerRecreatePlan{Prompt: validRecreatePrompt(), DurationSec: 8}, nil
	}

	const (
		originalURL = "https://files.omnimux.ai/v1/tasks/history/artifacts/video/content?access=expiring"
		stableURL   = "https://files.omnimux.ai/influencer-reference/frozen/history.mp4"
	)
	input, err := common.Marshal(map[string]any{
		"mode":                "recreate",
		"video_url":           originalURL,
		"video_reference_url": stableURL,
		"subject_image_urls":  []string{"https://cdn.example.com/hero.jpg"},
		"resolution":          "1080p",
	})
	require.NoError(t, err)
	task := &model.Task{Properties: model.Properties{Input: string(input)}}
	require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), task, map[string]any{"prompt": ""}, nil, ""))
	assert.Equal(t, stableURL, seen.VideoURL)
}

func TestPrepareInfluencerVideoPromptRecreateFailureStopsBeforeVideo(t *testing.T) {
	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })
	influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		return service.InfluencerRecreatePlan{}, service.ErrInfluencerRecreateTimeout
	}
	input, err := common.Marshal(map[string]any{
		"mode":               "recreate",
		"video_url":          "https://cdn.example.com/reference.mp4",
		"subject_image_urls": []string{"https://cdn.example.com/hero.jpg"},
		"resolution":         "1080p",
	})
	require.NoError(t, err)
	task := &model.Task{Properties: model.Properties{Input: string(input)}}
	out := map[string]any{"prompt": "", "image_urls": []any{"https://cdn.example.com/hero.jpg"}}
	err = prepareInfluencerVideoPrompt(context.Background(), task, out, nil, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "超时")
	assert.Equal(t, "https://cdn.example.com/hero.jpg", out["image_urls"].([]any)[0])
	assert.Empty(t, out["prompt"], "a failed plan must not install a guessed prompt")
}

func TestPostInfluencerRecreateAnalyzeValidatesInput(t *testing.T) {
	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })
	called := false
	influencerRecreatePlanner = func(ctx context.Context, in service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		called = true
		return service.InfluencerRecreatePlan{Prompt: validRecreatePrompt()}, nil
	}

	cases := map[string]map[string]any{
		"missing video":  {"image_urls": []string{"https://cdn.example.com/a.jpg"}},
		"insecure video": {"video_url": "http://cdn.example.com/a.mp4", "image_urls": []string{"https://cdn.example.com/a.jpg"}},
		"no images":      {"video_url": "https://cdn.example.com/a.mp4"},
		"too many":       {"video_url": "https://cdn.example.com/a.mp4", "image_urls": tooManyURLs(31)},
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			raw, err := common.Marshal(body)
			require.NoError(t, err)
			c.Request = httptest.NewRequest("POST", "/pg/influencer/recreate/analyze", strings.NewReader(string(raw)))
			c.Request.Header.Set("Content-Type", "application/json")
			PostInfluencerRecreateAnalyze(c)
			assert.Equal(t, 400, recorder.Code)
			assert.False(t, called)
		})
	}
}

func TestPrepareInfluencerMotionRequestRecreateDurationContract(t *testing.T) {
	for _, seconds := range []int{5, 8, 15, 30} {
		c := recreateTestContext()
		out, _, _, ok := prepareInfluencerMotionRequest(c, influencerMotionRequest{
			Mode:             "recreate",
			Prompt:           validRecreatePrompt(),
			SubjectImageURLs: []string{"https://cdn.example.com/a.jpg"},
			DurationSec:      seconds,
			Resolution:       "720p",
		}, true)
		require.True(t, ok, "seconds=%d", seconds)
		assert.Equal(t, strconv.Itoa(seconds), out["seconds"])
		assert.NotContains(t, out, "duration")
	}
	for _, seconds := range []int{0, 4, 31} {
		c := recreateTestContext()
		_, _, _, ok := prepareInfluencerMotionRequest(c, influencerMotionRequest{
			Mode:             "recreate",
			Prompt:           validRecreatePrompt(),
			SubjectImageURLs: []string{"https://cdn.example.com/a.jpg"},
			DurationSec:      seconds,
			Resolution:       "720p",
		}, true)
		assert.False(t, ok, "seconds=%d must not be billable", seconds)
	}
}

// The generate button's amount follows the motion surface's per-second quote:
// model price x resolution group ratio x seconds, then USD -> credits.
func TestInfluencerRecreatePricingUsesResolutionGroup(t *testing.T) {
	originalPrices, err := common.Marshal(ratio_setting.GetModelPriceMap())
	require.NoError(t, err)
	originalGroups, err := common.Marshal(ratio_setting.GetGroupRatioCopy())
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = ratio_setting.UpdateModelPriceByJSONString(string(originalPrices))
		_ = ratio_setting.UpdateGroupRatioByJSONString(string(originalGroups))
	})
	withTieredBillingConfig(t, map[string]string{"seedance-2-5": "tiered_expr", "seedance-2-6": "tiered_expr"}, map[string]string{
		"seedance-2-5": `tier("base", u("seconds") * 0.8)`,
		"seedance-2-6": `tier("base", u("seconds") * 0.8)`,
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"seedance-2-5-480p-plus":0.15625,"seedance-2-5-720p-plus":0.266544,"seedance-2-6-720p-plus":0.266544,"seedance-2-5-1080p-plus":0.376838}`))

	c := recreateTestContext()
	c.Set("group", "default")
	assert.Nil(t, influencerRecreatePricing(c, 4))
	assert.Nil(t, influencerRecreatePricing(c, 31))
	require.NotNil(t, influencerRecreatePricing(c, 5))
	require.NotNil(t, influencerRecreatePricing(c, 30))
	pricing := influencerRecreatePricing(c, 11)
	require.NotNil(t, pricing)
	// 0.8 USD/s x 11 s x groupRatio x 10 credits/USD.
	assert.InDelta(t, 13.75, pricing["480p"], 0.02)
	assert.InDelta(t, 23.455872, pricing["720p"], 0.02)
	assert.InDelta(t, 33.161744, pricing["1080p"], 0.02)

	withTieredBillingConfig(t, map[string]string{}, map[string]string{})
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"seedance-2-5":0.8,"seedance-2-6":0.8}`))
	assert.Nil(t, influencerRecreatePricing(c, 11), "legacy ModelPrice must not fall back after Phase 2 cutoff")
}

func recreateAnalyzeContext(t *testing.T, body map[string]any) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	raw, err := common.Marshal(body)
	require.NoError(t, err)
	c.Request = httptest.NewRequest("POST", "/pg/influencer/recreate/analyze", strings.NewReader(string(raw)))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("id", 7)
	return c, recorder
}

func validRecreateAnalyzeBody() map[string]any {
	return map[string]any{
		"video_url":  "https://cdn.example.com/a.mp4",
		"image_urls": []string{"https://cdn.example.com/a.jpg"},
		"resolution": "720p",
	}
}

func TestInfluencerRecreateDailyLimitConfig(t *testing.T) {
	t.Setenv("INFLUENCER_RECREATE_DAILY_ANALYSES", "")
	assert.Equal(t, 5, influencerRecreateDailyLimit())
	t.Setenv("INFLUENCER_RECREATE_DAILY_ANALYSES", "8")
	assert.Equal(t, 8, influencerRecreateDailyLimit())
	t.Setenv("INFLUENCER_RECREATE_DAILY_ANALYSES", "not-a-number")
	assert.Equal(t, 5, influencerRecreateDailyLimit())
	t.Setenv("INFLUENCER_RECREATE_DAILY_ANALYSES", "0")
	assert.Equal(t, 0, influencerRecreateDailyLimit())

	t.Setenv("INFLUENCER_RECREATE_GLOBAL_DAILY_ANALYSES", "")
	assert.Equal(t, 50, influencerRecreateGlobalDailyLimit())
	t.Setenv("INFLUENCER_RECREATE_GLOBAL_DAILY_ANALYSES", "12")
	assert.Equal(t, 12, influencerRecreateGlobalDailyLimit())
	t.Setenv("INFLUENCER_RECREATE_GLOBAL_DAILY_ANALYSES", "not-a-number")
	assert.Equal(t, 50, influencerRecreateGlobalDailyLimit())
	t.Setenv("INFLUENCER_RECREATE_GLOBAL_DAILY_ANALYSES", "0")
	assert.Equal(t, 0, influencerRecreateGlobalDailyLimit())
}

func TestInfluencerRecreateGlobalDailyLimitWithRedis(t *testing.T) {
	mr := miniredis.RunT(t)
	prevRDB := common.RDB
	prevEnabled := common.RedisEnabled
	common.RDB = redis.NewClient(&redis.Options{Addr: mr.Addr()})
	common.RedisEnabled = true
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RDB = prevRDB
		common.RedisEnabled = prevEnabled
	})

	t.Setenv("INFLUENCER_RECREATE_DAILY_ANALYSES", "2")
	t.Setenv("INFLUENCER_RECREATE_GLOBAL_DAILY_ANALYSES", "3")

	makeCtx := func(userID int) *gin.Context {
		gin.SetMode(gin.TestMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("POST", "/pg/influencer/recreate/analyze", nil)
		c.Set("id", userID)
		return c
	}

	assert.True(t, allowInfluencerRecreateAnalysis(makeCtx(10), true))
	assert.True(t, allowInfluencerRecreateAnalysis(makeCtx(10), true))
	// Third call for user 10 hits per-user cap and must NOT consume global allowance.
	assert.False(t, allowInfluencerRecreateAnalysis(makeCtx(10), true))

	globalKey := fmt.Sprintf("influencer:recreate:analysis:global:%s", time.Now().Format("20060102"))
	globalCount, err := common.RDB.Get(context.Background(), globalKey).Int64()
	require.NoError(t, err)
	assert.Equal(t, int64(2), globalCount)

	// Fresh user 11 uses the 3rd and final global slot.
	assert.True(t, allowInfluencerRecreateAnalysis(makeCtx(11), true))
	// Fresh user 12 is blocked on standalone free route by global cap.
	assert.False(t, allowInfluencerRecreateAnalysis(makeCtx(12), true))
	// Paid queued path checks per-user cap only and remains unblocked.
	assert.True(t, influencerRecreateDailyAllow(makeCtx(12)))
}

// The cap never touches a deployment without Redis; the request limiter still
// gates the route.
func TestInfluencerRecreateDailyAllowWithoutRedis(t *testing.T) {
	original := common.RedisEnabled
	t.Cleanup(func() { common.RedisEnabled = original })
	common.RedisEnabled = false
	c := recreateTestContext()
	assert.True(t, influencerRecreateDailyAllow(c))
}

// setupRecreateAnalysisDB installs a throwaway database with one claimed
// analysis job, mirroring what the queue hands to the worker.
func setupRecreateAnalysisDB(t *testing.T) (*model.Task, *model.User) {
	t.Helper()
	db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.Task{})
	oldDB, oldLog := model.DB, model.LOG_DB
	oldMain, oldLogType := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis := common.RedisEnabled
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(dialect, dialect)
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLog
		common.SetDatabaseTypes(oldMain, oldLogType)
		common.RedisEnabled = oldRedis
	})
	user := &model.User{Username: "recreate_worker", AffCode: "recreate_worker", Status: common.UserStatusEnabled, Role: common.RoleCommonUser, Group: "default", Quota: 100000}
	require.NoError(t, db.Create(user).Error)
	body, err := common.Marshal(influencerRecreateAnalysisSnapshot{
		VideoURL:   "https://cdn.example.com/a.mp4",
		ImageURLs:  []string{"https://cdn.example.com/a.jpg", "https://cdn.example.com/b.jpg"},
		Prompt:     "换我的产品",
		Resolution: "1080p",
	})
	require.NoError(t, err)
	task := &model.Task{
		TaskID:     model.GenerateTaskID(),
		UserId:     user.Id,
		Group:      "default",
		Action:     ActionInfluencerRecreateAnalysis,
		Status:     model.TaskStatusClaimed,
		Progress:   "10%",
		SubmitTime: time.Now().Unix(),
		Properties: model.Properties{Input: string(body), OriginModelName: influencerMotionModel},
		PrivateData: model.TaskPrivateData{GenerationQueue: &model.GenerationQueueRequest{
			Path:       influencerRecreateAnalysisQueuePath,
			Body:       body,
			ClaimOwner: "scan_test",
		}},
	}
	require.NoError(t, task.InsertWithContext(context.Background()))
	return task, user
}

// The queue worker stores the plan on the task and the poll surface returns it
// to the owner; no provider request is involved.
func TestRecreateAnalysisWorkerStoresResultAndPollReadsIt(t *testing.T) {
	task, user := setupRecreateAnalysisDB(t)
	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })
	influencerRecreatePlanner = func(ctx context.Context, in service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		assert.Equal(t, 2, len(in.ImageURLs))
		return service.InfluencerRecreatePlan{
			Prompt:           validRecreatePrompt(),
			AnalysisJSON:     `{"shots":[{"shot_id":"S01","start_s":0,"end_s":4.2,"narrative_job":"hook"}]}`,
			ImageJSON:        `[{"image_index":1,"kind":"product","summary":"香水瓶"}]`,
			ShotCount:        1,
			DurationSec:      11,
			ReferenceSeconds: 10.51,
			Hook:             "curiosity_gap",
			RiskFlags:        []string{"text_leak"},
		}, nil
	}
	runInfluencerRecreateAnalysis(context.Background(), task)

	reloaded, exists, err := model.GetByTaskId(user.Id, task.TaskID)
	require.NoError(t, err)
	require.True(t, exists)
	assert.EqualValues(t, model.TaskStatusSuccess, reloaded.Status)
	assert.Contains(t, string(reloaded.Data), validRecreatePrompt()[:20])

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("GET", "/pg/influencer/recreate/"+task.TaskID, nil)
	c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
	c.Set("id", user.Id)
	GetInfluencerRecreateAnalysis(c)
	require.Equal(t, 200, recorder.Code)
	body := recorder.Body.String()
	assert.Contains(t, body, `"status":"success"`)
	assert.Contains(t, body, `"duration_sec":11`)
	assert.Contains(t, body, `"reference_duration_sec":10.51`)
	assert.Contains(t, body, `"hook":"curiosity_gap"`)
}

// A plan failure becomes a terminal task the poll surface reports with its reason.
func TestRecreateAnalysisWorkerRecordsFailure(t *testing.T) {
	task, user := setupRecreateAnalysisDB(t)
	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })
	influencerRecreatePlanner = func(ctx context.Context, in service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		return service.InfluencerRecreatePlan{
			Traces: []service.InfluencerPlannerTrace{{
				Model:     "gemini-4-hydrogen",
				Group:     "inf-planner-multimodal",
				ChannelID: 42,
				Outcome:   "rejected",
			}},
		}, service.ErrInfluencerRecreateTimeout
	}
	runInfluencerRecreateAnalysis(context.Background(), task)

	reloaded, exists, err := model.GetByTaskId(user.Id, task.TaskID)
	require.NoError(t, err)
	require.True(t, exists)
	assert.EqualValues(t, model.TaskStatusFailure, reloaded.Status)
	assert.Contains(t, reloaded.FailReason, "超时")
	assert.Contains(t, string(reloaded.PrivateData.PlannerTraces), `"rejected"`)

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("GET", "/pg/influencer/recreate/"+task.TaskID, nil)
	c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
	c.Set("id", user.Id)
	GetInfluencerRecreateAnalysis(c)
	require.Equal(t, 200, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"status":"failed"`)
	assert.Contains(t, recorder.Body.String(), "超时")
}

func TestPostInfluencerRecreateAnalyzePropagatesPublicExploreMetadata(t *testing.T) {
	settings := system_setting.GetFetchSetting()
	previousSettings := *settings
	settings.ApplyIPFilterForDomain = false
	t.Cleanup(func() { *settings = previousSettings })

	prevDriver := storage.GetStorageDriver()
	t.Cleanup(func() {
		storage.SetGlobalDriver(prevDriver)
		invalidateInfluencerExploreCache(influencerExploreSurfaceWeb)
	})
	storage.SetGlobalDriver(nil)
	invalidateInfluencerExploreCache(influencerExploreSurfaceWeb)

	db, user, _ := generationCorrectionFixture(t, nil)
	require.NoError(t, db.AutoMigrate(&model.File{}, &model.InfluencerVideoReference{}))

	ownedUploadURL := "https://cdn.example/user/file_cli_own.mp4"
	require.NoError(t, db.Create(&model.File{
		FileId: "cli-own-upload", UserId: user.Id, FileUrl: ownedUploadURL, Status: model.FileStatusActive, ExpiresAt: time.Now().Add(time.Hour),
	}).Error)

	builtinURL := "https://files.omnimux.ai/influencer/motion/741a2220a4c89289.mp4"
	reqBuiltin := validRecreateAnalyzeBody()
	reqBuiltin["video_url"] = builtinURL
	cBuiltin, recBuiltin := recreateAnalyzeContext(t, reqBuiltin)
	cBuiltin.Set("id", user.Id)
	cBuiltin.Request.Host = "app.example"
	PostInfluencerRecreateAnalyze(cBuiltin)
	require.Equal(t, http.StatusAccepted, recBuiltin.Code, recBuiltin.Body.String())

	var taskBuiltin model.Task
	require.NoError(t, db.Order("id DESC").First(&taskBuiltin).Error)
	var snapBuiltin influencerRecreateAnalysisSnapshot
	require.NoError(t, common.Unmarshal(taskBuiltin.PrivateData.GenerationQueue.Body, &snapBuiltin))
	assert.True(t, snapBuiltin.PublicCatalogVideo)
	assert.GreaterOrEqual(t, snapBuiltin.TrustedDurationSec, service.InfluencerRecreateMinSeconds)

	reqOwned := validRecreateAnalyzeBody()
	reqOwned["video_url"] = ownedUploadURL
	cOwned, recOwned := recreateAnalyzeContext(t, reqOwned)
	cOwned.Set("id", user.Id)
	cOwned.Request.Host = "app.example"
	PostInfluencerRecreateAnalyze(cOwned)
	require.Equal(t, http.StatusAccepted, recOwned.Code, recOwned.Body.String())

	var taskOwned model.Task
	require.NoError(t, db.Order("id DESC").First(&taskOwned).Error)
	var snapOwned influencerRecreateAnalysisSnapshot
	require.NoError(t, common.Unmarshal(taskOwned.PrivateData.GenerationQueue.Body, &snapOwned))
	assert.False(t, snapOwned.PublicCatalogVideo)
	assert.Zero(t, snapOwned.TrustedDurationSec)
}

func TestRecreateAnalysisRejectsWithdrawnPublicImage(t *testing.T) {
	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	t.Setenv("ASSET_CATALOG_MEDIA_ORIGINS", "https://cdn.example.com")
	t.Setenv("REFERENCE_TEMPLATES_DIR", "")
	driver := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(driver)
	t.Cleanup(storage.ResetGlobalDriver)
	referencetemplates.ResetCache()
	t.Cleanup(referencetemplates.ResetCache)

	task, user := setupRecreateAnalysisDB(t)
	var input influencerRecreateAnalysisSnapshot
	require.NoError(t, common.Unmarshal(task.PrivateData.GenerationQueue.Body, &input))
	require.Len(t, input.ImageURLs, 2)
	const withdrawnID = "recreate-test-costume"
	withdrawnURL := input.ImageURLs[1]
	release := referencetemplates.AssetCatalog{
		Schema:     1,
		Categories: []referencetemplates.Category{{ID: "costume", ZH: "服饰", EN: "Costume"}},
		Items: []referencetemplates.Asset{{
			TemplateView: referencetemplates.TemplateView{
				ID: withdrawnID, Slot: referencetemplates.SlotCostume, Title: "Test costume", Safety: "sfw", DefaultVariant: "front",
				Variants: []referencetemplates.VariantView{{Key: "front", URL: withdrawnURL, Width: 100, Height: 100, Format: "jpg"}},
			},
			Revision: "r1", Category: "costume", MediaType: "image", Usages: []string{"costume"}, Surfaces: []string{"web"},
		}},
	}
	body, err := common.Marshal(release)
	require.NoError(t, err)
	version := fmt.Sprintf("%x", sha256.Sum256(body))
	_, err = driver.Upload(t.Context(), "asset-catalog/v1/releases/"+version+".json", body, "application/json")
	require.NoError(t, err)
	uploadJSON := func(name string, value any) {
		t.Helper()
		body, err := common.Marshal(value)
		require.NoError(t, err)
		_, err = driver.Upload(t.Context(), "asset-catalog/v1/"+name, body, "application/json")
		require.NoError(t, err)
	}
	uploadJSON("active.json", map[string]any{"version": version})
	uploadJSON("revocations.json", map[string]any{"schema": 1, "revoked": []string{}, "sources": []string{}})
	_, err = referencetemplates.CurrentCatalog(t.Context())
	require.NoError(t, err)
	require.NoError(t, referencetemplates.CheckAssetURL(t.Context(), withdrawnURL))

	uploadJSON("revocations.json", map[string]any{"schema": 1, "revoked": []string{withdrawnID}, "sources": []string{version}})
	referencetemplates.ResetCache()
	_, err = referencetemplates.CurrentCatalog(t.Context())
	require.NoError(t, err)
	require.NoError(t, referencetemplates.CheckAssetURL(t.Context(), input.ImageURLs[0]))
	require.Error(t, referencetemplates.CheckAssetURL(t.Context(), withdrawnURL))

	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })
	influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		t.Error("withdrawn image reached the planner")
		return service.InfluencerRecreatePlan{}, errors.New("unexpected planner call")
	}
	request := validRecreateAnalyzeBody()
	request["image_urls"] = input.ImageURLs
	c, recorder := recreateAnalyzeContext(t, request)
	c.Set("id", user.Id)
	c.Request.Host = "cdn.example.com"
	PostInfluencerRecreateAnalyze(c)
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "invalid_reference_image")

	runInfluencerRecreateAnalysis(t.Context(), task)
	reloaded, exists, err := model.GetByTaskId(user.Id, task.TaskID)
	require.NoError(t, err)
	require.True(t, exists)
	assert.EqualValues(t, model.TaskStatusFailure, reloaded.Status)
	assert.Equal(t, "参考图不可用", reloaded.FailReason)
}

// A poll by another account does not reveal the job.
func TestRecreateAnalysisPollIsOwnerScoped(t *testing.T) {
	task, _ := setupRecreateAnalysisDB(t)
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest("GET", "/pg/influencer/recreate/"+task.TaskID, nil)
	c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
	c.Set("id", 999999)
	GetInfluencerRecreateAnalysis(c)
	assert.Equal(t, 404, recorder.Code)
}

// The token-scoped acceptance route follows the command-line creation switch.
func TestPostInfluencerRecreateAnalyzeCLIWriteGate(t *testing.T) {
	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "false")
	c, recorder := recreateAnalyzeContext(t, validRecreateAnalyzeBody())
	c.Set("influencer_creation_api", true)
	PostInfluencerRecreateAnalyze(c)
	assert.Equal(t, 503, recorder.Code)
	assert.Contains(t, recorder.Body.String(), "influencer_creation_disabled")
}

func tooManyURLs(count int) []string {
	urls := make([]string, 0, count)
	for i := 0; i < count; i++ {
		urls = append(urls, "https://cdn.example.com/image.jpg")
	}
	return urls
}

func TestPrepareInfluencerMotionRecreateQueuedUsesBrowserClipAndMetadata(t *testing.T) {
	req := map[string]any{
		"mode":               "recreate",
		"prompt":             "keep the hook but make it mine",
		"subject_image_urls": []string{motionTestImage},
		"video_url":          motionTestVideo,
		"duration_sec":       5,
		"resolution":         "720p",
		"video_metadata": service.InfluencerVideoMetadata{
			Duration: 5, VideoDuration: 5, Width: 720, Height: 1280, FrameRate: 24,
			VideoCodec: "h264", AudioCodec: "aac", Container: "mp4", SizeBytes: 1234,
		},
	}
	rec, probe := runMotionPrepare(t, req)
	require.Equal(t, http.StatusNoContent, rec.Code, rec.Body.String())
	require.True(t, probe.reached)
	assert.NotContains(t, probe.body, "video_urls")
	assert.NotContains(t, probe.body, "videos")
	assert.NotContains(t, probe.body, "duration")
	assert.NotContains(t, probe.body, "image_urls")
	assert.NotContains(t, probe.body, "generate_audio")
	assert.Equal(t, "video_multi_ref", probe.body["operation"])
	assert.Equal(t, "", probe.body["prompt"], "the worker owns prompt compilation")
	assert.Equal(t, "5", probe.body["seconds"])
	assert.Equal(t, "9:16", probe.body["aspect_ratio"])
	assert.Equal(t, []any{motionTestImage}, probe.body["images"])
	assert.Equal(t, "keep the hook but make it mine", probe.meta["prompt"])
	assert.Equal(t, motionTestVideo, probe.meta["video_url"])
	assert.Equal(t, "recreate", probe.meta["mode"])
	assert.NotNil(t, probe.meta["video_metadata"])
}

// The queued Web path keeps the synchronous /recreate/analyze intent budget
// instead of accepting the wider generic motion prompt limit.
func TestPrepareInfluencerMotionRecreateQueuedRejectsOverlongIntent(t *testing.T) {
	req := map[string]any{
		"mode":               "recreate",
		"prompt":             strings.Repeat("字", influencerRecreateMaxIntentRunes+1),
		"subject_image_urls": []string{motionTestImage},
		"video_url":          motionTestVideo,
		"duration_sec":       5,
		"resolution":         "720p",
		"video_metadata": service.InfluencerVideoMetadata{
			Duration: 5, VideoDuration: 5, Width: 720, Height: 1280, FrameRate: 24,
			VideoCodec: "h264", AudioCodec: "aac", Container: "mp4", SizeBytes: 1234,
		},
	}
	rec, probe := runMotionPrepare(t, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.False(t, probe.reached)
}

func TestInfluencerRecreateDispatchFailureStopsBeforeVideoAndReleasesReservation(t *testing.T) {
	var videoCalls atomic.Int32
	db, user, scanner := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		videoCalls.Add(1)
		_, _ = w.Write([]byte(`{"id":"must-not-be-submitted"}`))
	}))
	precharged := generationMaterialObservePrecharge(t, db)
	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })
	influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		return service.InfluencerRecreatePlan{}, errors.New("reference video decomposition failed")
	}
	out := map[string]any{
		"model": "queue-correction", "prompt": "", "seconds": "5",
		"aspect_ratio": "9:16", "resolution": "720p",
		"images": []any{"https://8.8.4.4/hero.png"},
	}
	meta := map[string]any{
		"kind": "motion", "mode": "recreate", "prompt": "make it mine",
		"video_url":          "https://cdn.example.com/reference.mp4",
		"subject_image_urls": []string{"https://8.8.4.4/hero.png"},
		"resolution":         "720p", "duration_sec": 5,
	}
	task := generationMaterialQueue(t, user, out, meta, true)
	claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
	require.NoError(t, err)
	require.Len(t, claimed, 1)

	dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "correction")

	assert.Zero(t, videoCalls.Load(), "a failed decomposition must never reach provider video POST")
	assert.False(t, precharged.Load(), "native video funds must never be reserved")
	var stored model.Task
	require.NoError(t, db.First(&stored, task.ID).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), stored.Status)
	assert.Contains(t, stored.FailReason, "decomposition failed")
	assert.Zero(t, stored.Quota)
	assert.Nil(t, stored.PrivateData.BillingContext)
	account, err := model.GetUserById(user.Id, false)
	require.NoError(t, err)
	assert.Equal(t, 100000, account.Quota)
	assert.Zero(t, account.UsedQuota)
}

func TestPostInfluencerMotionRecreateReturnsTaskIDImmediately(t *testing.T) {
	settings := system_setting.GetFetchSetting()
	previousSettings := *settings
	settings.ApplyIPFilterForDomain = false
	t.Cleanup(func() { *settings = previousSettings })
	var providerCalls atomic.Int32
	_, user, _ := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		providerCalls.Add(1)
		_, _ = w.Write([]byte(`{"id":"must-not-be-submitted"}`))
	}))
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/pg/influencer/motion", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", "default")
	}, PrepareInfluencerMotion, PostInfluencerMotion)
	body := map[string]any{
		"mode":               "recreate",
		"prompt":             "keep the hook but make it mine",
		"subject_image_urls": []string{motionTestImage},
		"video_url":          motionTestVideo,
		"duration_sec":       5,
		"resolution":         "720p",
		"video_metadata": service.InfluencerVideoMetadata{
			Duration: 5, VideoDuration: 5, Width: 720, Height: 1280, FrameRate: 24,
			VideoCodec: "h264", AudioCodec: "aac", Container: "mp4", SizeBytes: 1234,
		},
	}
	raw, err := common.Marshal(body)
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "/pg/influencer/motion", strings.NewReader(string(raw)))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var response struct {
		TaskID string `json:"task_id"`
		ID     string `json:"id"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	taskID := response.TaskID
	if taskID == "" {
		taskID = response.ID
	}
	require.NotEmpty(t, taskID)
	stored, exists, err := model.GetByTaskId(user.Id, taskID)
	require.NoError(t, err)
	require.True(t, exists)
	assert.Equal(t, ActionInfluencerMotion, stored.Action)
	assert.Equal(t, model.TaskStatus(model.TaskStatusWaiting), stored.Status)
	assert.Zero(t, providerCalls.Load(), "queue acceptance must not call the provider")
	var meta struct {
		Mode     string `json:"mode"`
		VideoURL string `json:"video_url"`
		Prompt   string `json:"prompt"`
	}
	require.NoError(t, common.UnmarshalJsonStr(stored.Properties.Input, &meta))
	assert.Equal(t, "recreate", meta.Mode)
	assert.Equal(t, motionTestVideo, meta.VideoURL)
	assert.Equal(t, "keep the hook but make it mine", meta.Prompt)
}

// The Web queued path consumes the same daily analysis budget as the
// synchronous /recreate/analyze route: an exhausted budget must be rejected
// before a second task row is created.
func TestPostInfluencerMotionRecreateDailyAnalysisBudget(t *testing.T) {
	settings := system_setting.GetFetchSetting()
	previousSettings := *settings
	settings.ApplyIPFilterForDomain = false
	t.Cleanup(func() { *settings = previousSettings })

	db, user, _ := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("queue acceptance must not call the provider")
	}))
	previousRedisEnabled := common.RedisEnabled
	common.RedisEnabled = true
	t.Cleanup(func() { common.RedisEnabled = previousRedisEnabled })
	t.Setenv("INFLUENCER_RECREATE_DAILY_ANALYSES", "1")

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.POST("/pg/influencer/motion", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", "default")
	}, PrepareInfluencerMotion, PostInfluencerMotion)

	body := map[string]any{
		"mode":               "recreate",
		"prompt":             "keep the hook but make it mine",
		"subject_image_urls": []string{motionTestImage},
		"video_url":          motionTestVideo,
		"duration_sec":       5,
		"resolution":         "720p",
		"video_metadata": service.InfluencerVideoMetadata{
			Duration: 5, VideoDuration: 5, Width: 720, Height: 1280, FrameRate: 24,
			VideoCodec: "h264", AudioCodec: "aac", Container: "mp4", SizeBytes: 1234,
		},
	}
	raw, err := common.Marshal(body)
	require.NoError(t, err)
	request := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/pg/influencer/motion", strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, req)
		return recorder
	}

	first := request()
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	second := request()
	require.Equal(t, http.StatusTooManyRequests, second.Code, second.Body.String())
	assert.Contains(t, second.Body.String(), "recreate_analysis_limit")

	var count int64
	require.NoError(t, db.Model(&model.Task{}).Where("user_id = ? AND action = ?", user.Id, ActionInfluencerMotion).Count(&count).Error)
	assert.EqualValues(t, 1, count, "an over-budget request must not create a task")
}

// The queued recreation worker must write planner output into the request body
// storage used by native adaptors, and the native adaptor must pass MAGI-2
// validation and build the expected request body without video_urls for both
// unmapped native channels and explicitly mapped split-SKU channels.
func TestInfluencerRecreateWorkerBodyFeedsAPIMartPrompt(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const finalPrompt = "Reference image 1 is the hero product. The frame stays free of captions, lettering, logos and watermarks."

	cases := []struct {
		name  string
		meta  *relaycommon.ChannelMeta
		check func(t *testing.T, providerBody map[string]any)
	}{
		{
			name: "native unmapped channel",
			meta: &relaycommon.ChannelMeta{},
			check: func(t *testing.T, providerBody map[string]any) {
				assert.Equal(t, "magi-2", providerBody["model"])
				assert.Equal(t, "1080p", providerBody["resolution"])
				assert.Equal(t, "reference", providerBody["omni_reference_task_type"])
				assert.NotContains(t, providerBody, "quality")
			},
		},
		{
			name: "explicitly mapped split-SKU channel",
			meta: &relaycommon.ChannelMeta{
				IsModelMapped:     true,
				UpstreamModelName: "magi-2-text-to-video",
			},
			check: func(t *testing.T, providerBody map[string]any) {
				assert.Equal(t, "magi-2-reference-to-video", providerBody["model"])
				assert.Equal(t, "1080p", providerBody["quality"])
				assert.NotContains(t, providerBody, "resolution")
				assert.NotContains(t, providerBody, "omni_reference_task_type")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := map[string]any{
				"model":          "magi-2",
				"prompt":         "",
				"duration":       5,
				"aspect_ratio":   "9:16",
				"resolution":     "1080p",
				"generate_audio": true,
				"image_urls":     []string{"https://cdn.example.com/hero.png"},
			}
			initialBody, err := common.Marshal(out)
			require.NoError(t, err)
			storage, err := common.CreateBodyStorage(initialBody)
			require.NoError(t, err)
			t.Cleanup(func() { _ = storage.Close() })
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(string(initialBody)))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(common.KeyBodyStorage, storage)

			originalPlanner := influencerRecreatePlanner
			t.Cleanup(func() { influencerRecreatePlanner = originalPlanner })
			influencerRecreatePlanner = func(context.Context, service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
				return service.InfluencerRecreatePlan{Prompt: finalPrompt, DurationSec: 5}, nil
			}
			meta, err := common.Marshal(map[string]any{
				"mode":               "recreate",
				"prompt":             "make it mine",
				"video_url":          "https://cdn.example.com/reference.mp4",
				"subject_image_urls": []string{"https://cdn.example.com/hero.png"},
				"resolution":         "1080p",
			})
			require.NoError(t, err)
			task := &model.Task{Properties: model.Properties{Input: string(meta)}}

			parsed := map[string]any{}
			require.NoError(t, common.Unmarshal(initialBody, &parsed))
			require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), task, parsed, nil, ""))
			require.NoError(t, writeInfluencerMotionTaskRequestBody(c, parsed))

			info := &relaycommon.RelayInfo{
				OriginModelName: "magi-2",
				TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
				ChannelMeta:     tc.meta,
			}
			adaptor := &apimart.TaskAdaptor{}
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info), "the worker body must pass APIMart magi-2 validation")
			reader, err := adaptor.BuildRequestBody(c, info)
			require.NoError(t, err)
			raw, err := io.ReadAll(reader)
			require.NoError(t, err)
			var providerBody map[string]any
			require.NoError(t, common.Unmarshal(raw, &providerBody))
			assert.Equal(t, finalPrompt, providerBody["prompt"])
			assert.Equal(t, []any{"https://cdn.example.com/hero.png"}, providerBody["image_urls"])
			assert.Equal(t, float64(5), providerBody["duration"])
			assert.Equal(t, "9:16", providerBody["aspect_ratio"])
			assert.Equal(t, true, providerBody["generate_audio"])
			assert.NotContains(t, providerBody, "images")
			assert.NotContains(t, providerBody, "seconds")
			assert.NotContains(t, providerBody, "size")
			assert.NotContains(t, providerBody, "video_urls")
			assert.NotContains(t, providerBody, "videos")
			assert.NotContains(t, providerBody, "operation")
			tc.check(t, providerBody)
		})
	}
}

func TestInfluencerRecreateRejectsUnownedReferenceAndAbortsMiddleware(t *testing.T) {
	settings := system_setting.GetFetchSetting()
	previousSettings := *settings
	settings.ApplyIPFilterForDomain = false
	t.Cleanup(func() { *settings = previousSettings })

	db, user, _ := generationCorrectionFixture(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	const unownedURL = "https://8.8.4.4/user-uploads/foreign-reference.mp4"
	require.NoError(t, db.AutoMigrate(&model.File{}))
	require.NoError(t, db.Create(&model.File{
		FileName:  "foreign-reference.mp4",
		FileUrl:   unownedURL,
		UserId:    user.Id + 1,
		Status:    model.FileStatusActive,
		ExpiresAt: time.Now().Add(time.Hour),
	}).Error)

	gin.SetMode(gin.TestMode)
	nextCalled := false
	engine := gin.New()
	engine.POST("/pg/influencer/motion", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", "default")
		c.Next()
	}, PrepareInfluencerMotion, func(c *gin.Context) {
		nextCalled = true
		c.Status(http.StatusNoContent)
	})

	body := map[string]any{
		"mode":               "recreate",
		"prompt":             "keep the hook but make it mine",
		"subject_image_urls": []string{motionTestImage},
		"video_url":          unownedURL,
		"duration_sec":       5,
		"resolution":         "720p",
		"video_metadata": service.InfluencerVideoMetadata{
			Duration: 5, VideoDuration: 5, Width: 720, Height: 1280, FrameRate: 24,
			VideoCodec: "h264", AudioCodec: "aac", Container: "mp4", SizeBytes: 1234,
		},
	}
	raw, err := common.Marshal(body)
	require.NoError(t, err)
	request := httptest.NewRequest(http.MethodPost, "/pg/influencer/motion", strings.NewReader(string(raw)))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)

	assert.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), "reference_video_forbidden")
	assert.False(t, nextCalled, "rejected recreate reference must abort middleware chain")
}

func TestRunInfluencerRecreateAnalysisAlwaysUsesThreeTurnMode(t *testing.T) {
	t.Setenv(influencerRecreateWebModeEnv, "direct")
	task, _ := setupRecreateAnalysisDB(t)
	original := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = original })

	var captured service.InfluencerRecreatePlanInput
	influencerRecreatePlanner = func(_ context.Context, in service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		captured = in
		return service.InfluencerRecreatePlan{
			Prompt:           validRecreatePrompt(),
			AnalysisJSON:     `{"shots":[{"shot_id":"S01","start_s":0,"end_s":5.0,"narrative_job":"hook"}]}`,
			ImageJSON:        `[{"image_index":1,"kind":"product","summary":"瓶身"}]`,
			ShotCount:        1,
			DurationSec:      5,
			ReferenceSeconds: 5.0,
			Hook:             "contrast",
		}, nil
	}

	runInfluencerRecreateAnalysis(context.Background(), task)
	assert.False(t, captured.DirectMode, "CLI analyze must preserve three-turn full breakdown regardless of Web mode env")
}
