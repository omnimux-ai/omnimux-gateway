package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mountSupplyTestRoutes(engine *gin.Engine) {
	engine.GET("/api/influencer/admin/explore/:surface/supply/pending-l2", AdminListInfluencerPendingL2Imports)
	engine.POST("/api/influencer/admin/explore/:surface/supply/analysis", AdminSubmitInfluencerImportAnalysis)
	engine.POST("/api/influencer/admin/explore/:surface/supply/recompute", AdminRecomputeInfluencerSupplyLoop)
	engine.GET("/api/influencer/admin/explore/:surface/supply/plan", AdminGetInfluencerSupplyPlan)
	engine.POST("/api/influencer/admin/explore/:surface/supply/seed-creators/:seedCreatorId/round-result", AdminReportSeedCreatorRoundResult)
	engine.POST("/api/influencer/admin/explore/:surface/supply/ingest", AdminIngestInfluencerSupplyTemplate)
}

func TestInfluencerSupplyLoopAcceptance(t *testing.T) {
	items := makeRecCatalogItems(24)
	engine, driver := setupInfluencerRecTestEnv(t, items)
	mountSupplyTestRoutes(engine)
	require.NoError(t, model.DB.AutoMigrate(
		&model.Option{},
		&model.InfluencerImportVideoAnalysis{},
		&model.InfluencerUserImportLink{},
		&model.InfluencerCrawlGapDirective{},
		&model.InfluencerSeedCreator{},
		&model.InfluencerSearchQueryEvent{},
		&model.InfluencerSearchCrawlTarget{},
	))
	ctx := context.Background()
	nowSec := time.Now().Unix()
	t.Setenv("ENABLE_PRIVATE_ALBUM_SELF_TAGGING", "false")

	// TC-M5-01: 10 distinct users import the same uncached link -> 1 L2 item -> credits all 10 once.
	sharedFP := MediaFingerprintForCanonicalKey("douyin:shared_001")
	for i := range 10 {
		require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
			UserID: 100 + i, ImportID: fmt.Sprintf("imp_shared_%d", i), MediaFingerprint: sharedFP,
			SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
			CanonicalURL: "https://www.douyin.com/video/shared_001", Title: "无文案日常片段",
			DurationSec: 12, CreatedAt: nowSec,
		}))
	}
	pendingRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/pending-l2?limit=50", 0, nil, nil)
	require.Equal(t, http.StatusOK, pendingRec.Code)
	var pendingEnv struct {
		Data struct {
			L1Resolved int                          `json:"l1_resolved"`
			Items      []influencerPendingL2ItemDTO `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(pendingRec.Body.Bytes(), &pendingEnv))
	require.Len(t, pendingEnv.Data.Items, 1, "10 users importing same video must yield 1 L2 task")
	assert.Equal(t, sharedFP, pendingEnv.Data.Items[0].MediaFingerprint)

	// Invalid L2 schema returns 400.
	badAnalysis := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/analysis", 0, map[string]any{
		"media_fingerprint": sharedFP, "is_female_solo": true, "action_types": []string{"unknown_action"}, "aesthetic_styles": []string{},
		"remake_feasibility": 0.9, "confidence": 0.9,
	}, nil)
	assert.Equal(t, http.StatusBadRequest, badAnalysis.Code)

	okAnalysis := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/analysis", 0, map[string]any{
		"media_fingerprint": sharedFP, "source_channel": "public_link", "platform": "douyin",
		"analysis_stage": "l2_vlm", "is_female_solo": true,
		"action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"},
		"remake_feasibility": 0.88, "confidence": 0.91, "duration_sec": 12,
	}, nil)
	require.Equal(t, http.StatusOK, okAnalysis.Code)
	var anaEnv struct {
		Data struct {
			CreditedUsers int `json:"credited_users"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(okAnalysis.Body.Bytes(), &anaEnv))
	assert.Equal(t, 10, anaEnv.Data.CreditedUsers)
	// Repeating the same L2 submission must credit 0 additional users.
	dupAna := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/analysis", 0, map[string]any{
		"media_fingerprint": sharedFP, "source_channel": "public_link", "platform": "douyin",
		"analysis_stage": "l2_vlm", "is_female_solo": true,
		"action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"},
		"remake_feasibility": 0.88, "confidence": 0.91, "duration_sec": 12,
	}, nil)
	require.Equal(t, http.StatusOK, dupAna.Code)
	require.NoError(t, common.Unmarshal(dupAna.Body.Bytes(), &anaEnv))
	assert.Equal(t, 0, anaEnv.Data.CreditedUsers)
	p100, err := model.GetOrInitInfluencerUserProfile(ctx, 100)
	require.NoError(t, err)
	assert.Equal(t, 8.0, model.DecodeFloatMapJSON(p100.ImportTagBoostJSON)["french_chic"])

	// TC-M5-02: Single user imports 12 uncached links (2 converted) -> strictly 5 sampled including both converted.
	for i := range 12 {
		converted := i < 2
		require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
			UserID: 200, ImportID: fmt.Sprintf("imp_u200_%02d", i), MediaFingerprint: fmt.Sprintf("fp_u200_%02d", i),
			SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
			Title: "模糊标题", ConvertedToRemake: converted, CreatedAt: nowSec - int64(12-i),
		}))
	}
	u200Rec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/pending-l2?limit=50", 0, nil, nil)
	require.Equal(t, http.StatusOK, u200Rec.Code)
	require.NoError(t, common.Unmarshal(u200Rec.Body.Bytes(), &pendingEnv))
	require.Len(t, pendingEnv.Data.Items, 5)
	convertedCnt := 0
	for _, it := range pendingEnv.Data.Items {
		if it.Converted {
			convertedCnt++
		}
	}
	assert.Equal(t, 2, convertedCnt)

	// TC-M5-03: L1 text classifier resolves clear CN title with 0 L2 call.
	require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
		UserID: 201, ImportID: "imp_l1_clear", MediaFingerprint: "fp_l1_clear",
		SourceChannel: influencer.ImportChannelPublicLink, Platform: "xiaohongshu",
		Title: "清冷国风 氛围回眸 汉服", DurationSec: 10, CreatedAt: nowSec,
	}))
	l1Rec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/pending-l2?limit=50", 0, nil, nil)
	require.Equal(t, http.StatusOK, l1Rec.Code)
	require.NoError(t, common.Unmarshal(l1Rec.Body.Bytes(), &pendingEnv))
	assert.GreaterOrEqual(t, pendingEnv.Data.L1Resolved, 1)
	l1Stored, err := model.GetInfluencerImportVideoAnalysis(ctx, "fp_l1_clear")
	require.NoError(t, err)
	require.NotNil(t, l1Stored)
	assert.Equal(t, influencer.AnalysisStageL1Text, l1Stored.AnalysisStage)

	// TC-M5-04: Channel B toggle + Opt-Out isolation (zero URL/creator/title leak in pending-l2 or public tables).
	require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
		UserID: 202, ImportID: "prv_202", MediaFingerprint: "priv_fp_202",
		SourceChannel: influencer.ImportChannelPrivateRemake, Platform: "private",
		CanonicalURL: "https://private.example/leak.mp4", SourceCreatorKey: "douyin:leak",
		Title: "Private Secret", ConvertedToRemake: true, CreatedAt: nowSec,
	}))
	require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
		UserID: 203, ImportID: "imp_opt_203", MediaFingerprint: "fp_opt_203",
		SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
		Title: "Opt Out Video", TelemetryOptOut: true, CreatedAt: nowSec,
	}))
	t.Setenv("ENABLE_PRIVATE_ALBUM_SELF_TAGGING", "true")
	privRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/pending-l2?limit=50", 0, nil, nil)
	require.Equal(t, http.StatusOK, privRec.Code)
	pendingEnv.Data.Items = nil
	require.NoError(t, common.Unmarshal(privRec.Body.Bytes(), &pendingEnv))
	foundPriv := false
	for _, it := range pendingEnv.Data.Items {
		assert.NotEqual(t, "fp_opt_203", it.MediaFingerprint, "opt-out import must never be sampled")
		if it.MediaFingerprint == "priv_fp_202" {
			foundPriv = true
			assert.Empty(t, it.CanonicalURL)
			assert.Empty(t, it.Title)
		}
	}
	assert.True(t, foundPriv)
	t.Setenv("ENABLE_PRIVATE_ALBUM_SELF_TAGGING", "false")

	// Two-batch same-day regression: 5 cache-hit credits in batch 1 must NOT starve 1 uncached import in batch 2.
	for i := range 5 {
		fp := fmt.Sprintf("fp_cache_hit_%d", i)
		require.NoError(t, model.UpsertInfluencerImportVideoAnalysis(ctx, &model.InfluencerImportVideoAnalysis{
			MediaFingerprint: fp, SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
			AnalysisStage: influencer.AnalysisStageL1Text, IsFemaleSolo: true,
			ActionTypesJSON: `["slow_lookback"]`, AestheticStylesJSON: `["french_chic"]`,
			RemakeFeasibility: 0.9, Confidence: 0.92, AnalyzedAt: nowSec,
		}))
		require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
			UserID: 250, ImportID: fmt.Sprintf("imp_c250_%d", i), MediaFingerprint: fp,
			SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
			Title: "Cached Video", CreatedAt: nowSec,
		}))
	}
	batch1Rec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/pending-l2?limit=50", 0, nil, nil)
	require.Equal(t, http.StatusOK, batch1Rec.Code)
	var batch1Env struct {
		Data struct {
			CachedCredited int `json:"cached_credited"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(batch1Rec.Body.Bytes(), &batch1Env))
	assert.Equal(t, 5, batch1Env.Data.CachedCredited)

	require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
		UserID: 250, ImportID: "imp_uncached_after_cache", MediaFingerprint: "fp_uncached_after_cache",
		SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
		Title: "模糊待分析", CreatedAt: nowSec,
	}))
	batch2Rec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/pending-l2?limit=50", 0, nil, nil)
	require.Equal(t, http.StatusOK, batch2Rec.Code)
	pendingEnv.Data.Items = nil
	require.NoError(t, common.Unmarshal(batch2Rec.Body.Bytes(), &pendingEnv))
	foundUncachedAfterCache := false
	for _, it := range pendingEnv.Data.Items {
		if it.MediaFingerprint == "fp_uncached_after_cache" {
			foundUncachedAfterCache = true
		}
	}
	assert.True(t, foundUncachedAfterCache, "cache hits in batch 1 must not consume daily K=5 uncached quota in batch 2")

	// TC-M5-05, TC-M5-06, TC-M5-09: P0/P1/P2 seed tiers, P0_ZERO_SUPPLY gap, 45/25/20/10 quota, and circuit-breaker reallocation.
	require.NoError(t, model.UpsertInfluencerImportVideoAnalysis(ctx, &model.InfluencerImportVideoAnalysis{
		MediaFingerprint: "fp_seed_shared", SourceChannel: "public_link", Platform: "douyin",
		AnalysisStage: "l1_text", IsFemaleSolo: true,
		ActionTypesJSON: `["slow_lookback"]`, AestheticStylesJSON: `["french_chic"]`,
		RemakeFeasibility: 0.9, Confidence: 0.95, AnalyzedAt: nowSec,
	}))
	// Author X: pasted once without remake -> P2 (excluded from plan).
	require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
		UserID: 300, ImportID: "imp_x_1", MediaFingerprint: "fp_seed_shared", SourceChannel: "public_link",
		Platform: "douyin", SourceCreatorKey: "douyin:author_x", ConvertedToRemake: false, AnalyzedAt: nowSec, CreatedAt: nowSec,
	}))
	// Author Y: 1 user remake -> P1 (weekly cap 2).
	require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
		UserID: 301, ImportID: "imp_y_1", MediaFingerprint: "fp_seed_shared", SourceChannel: "public_link",
		Platform: "xiaohongshu", SourceCreatorKey: "xiaohongshu:author_y", ConvertedToRemake: true, AnalyzedAt: nowSec, CreatedAt: nowSec,
	}))
	// Author Z: 2 users remakes -> P0 (weekly cap 3).
	require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
		UserID: 302, ImportID: "imp_z_1", MediaFingerprint: "fp_seed_shared", SourceChannel: "public_link",
		Platform: "douyin", SourceCreatorKey: "douyin:author_z", ConvertedToRemake: true, AnalyzedAt: nowSec, CreatedAt: nowSec,
	}))
	require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
		UserID: 303, ImportID: "imp_z_2", MediaFingerprint: "fp_seed_shared", SourceChannel: "public_link",
		Platform: "douyin", SourceCreatorKey: "douyin:author_z", ConvertedToRemake: true, AnalyzedAt: nowSec, CreatedAt: nowSec,
	}))
	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/recompute", 0, map[string]any{}, nil).Code)

	planRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/plan?daily_budget=40", 0, nil, nil)
	require.Equal(t, http.StatusOK, planRec.Code)
	var planEnv struct {
		Data struct {
			BudgetMode    string                              `json:"budget_mode"`
			Quotas        influencer.DailyCrawlQuotas         `json:"quotas"`
			GapDirectives []model.InfluencerCrawlGapDirective `json:"gap_directives"`
			SeedCreators  []model.InfluencerSeedCreator       `json:"seed_creators"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(planRec.Body.Bytes(), &planEnv))
	assert.Equal(t, "manual_override", planEnv.Data.BudgetMode)
	assert.Equal(t, 18, planEnv.Data.Quotas.GapDirectives)
	assert.Equal(t, 10, planEnv.Data.Quotas.SeedCreators)
	assert.Equal(t, 8, planEnv.Data.Quotas.Trending)
	assert.Equal(t, 4, planEnv.Data.Quotas.BaselineRefresh)
	require.NotEmpty(t, planEnv.Data.GapDirectives)
	assert.Equal(t, influencer.GapPriorityP0ZeroSupply, planEnv.Data.GapDirectives[0].Priority)
	assert.Greater(t, planEnv.Data.GapDirectives[0].ExpiresAt, nowSec+70*3600)

	var authorY, authorZ model.InfluencerSeedCreator
	for _, sc := range planEnv.Data.SeedCreators {
		assert.NotEqual(t, "author_x", sc.AuthorKey, "P2 author_x must not appear in eligible plan")
		if sc.AuthorKey == "author_y" {
			authorY = sc
		}
		if sc.AuthorKey == "author_z" {
			authorZ = sc
		}
	}
	require.Equal(t, influencer.SeedTierP1, authorY.Tier)
	require.Equal(t, 2, authorY.WeeklyCap)
	require.Equal(t, influencer.SeedTierP0, authorZ.Tier)
	require.Equal(t, 3, authorZ.WeeklyCap)

	// TC-M5-07: 4 quality gates reject bad samples with HTTP 422 and zero DB writes.
	badSamples := []struct {
		name string
		body map[string]any
		gate string
	}{
		{"male_subject", map[string]any{"template_id": "bad_1", "is_female_solo": false, "action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"}, "duration_sec": 10, "width": 1080, "height": 1920, "remake_feasibility": 0.9}, influencer.GateWomenOnly},
		{"multi_person_tag", map[string]any{"template_id": "bad_2", "is_female_solo": true, "tags": []string{"multi_person"}, "action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"}, "duration_sec": 10, "width": 1080, "height": 1920, "remake_feasibility": 0.9}, influencer.GateWomenOnly},
		{"short_duration", map[string]any{"template_id": "bad_3", "is_female_solo": true, "action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"}, "duration_sec": 3, "width": 1080, "height": 1920, "remake_feasibility": 0.9}, influencer.GatePhysicalFeasibility},
		{"too_long", map[string]any{"template_id": "bad_3b", "is_female_solo": true, "action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"}, "duration_sec": 31, "width": 1080, "height": 1920, "remake_feasibility": 0.9}, influencer.GatePhysicalFeasibility},
		{"low_resolution", map[string]any{"template_id": "bad_4", "is_female_solo": true, "action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"}, "duration_sec": 10, "width": 480, "height": 854, "remake_feasibility": 0.9}, influencer.GatePhysicalFeasibility},
		{"landscape", map[string]any{"template_id": "bad_4b", "is_female_solo": true, "action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"}, "duration_sec": 10, "width": 1280, "height": 720, "remake_feasibility": 0.9}, influencer.GatePhysicalFeasibility},
		{"low_feasibility", map[string]any{"template_id": "bad_5", "is_female_solo": true, "action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"}, "duration_sec": 10, "width": 1080, "height": 1920, "remake_feasibility": 0.4}, influencer.GatePhysicalFeasibility},
		{"visual_dup", map[string]any{"template_id": "bad_6", "is_female_solo": true, "action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"}, "duration_sec": 10, "width": 1080, "height": 1920, "remake_feasibility": 0.9, "precomputed_max_similarity": 0.95}, influencer.GateVisualDedupe},
		{"bad_taxonomy", map[string]any{"template_id": "bad_7", "is_female_solo": true, "action_types": []string{"invalid_act"}, "aesthetic_styles": []string{"french_chic"}, "duration_sec": 10, "width": 1080, "height": 1920, "remake_feasibility": 0.9}, influencer.GateWeeklyCapTaxonomy},
	}
	for _, tc := range badSamples {
		r := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/ingest", 0, tc.body, nil)
		require.Equal(t, http.StatusUnprocessableEntity, r.Code, tc.name)
		var errEnv struct {
			Error struct {
				Gate string `json:"gate"`
			} `json:"error"`
		}
		require.NoError(t, common.Unmarshal(r.Body.Bytes(), &errEnv))
		assert.Equal(t, tc.gate, errEnv.Error.Gate, tc.name)
	}

	// Enforce P1 weekly cap = 2 (3rd ingest rejected with HTTP 422).
	for i := range 2 {
		r := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/ingest", 0, map[string]any{
			"template_id": fmt.Sprintf("tpl_y_%d", i+1), "category": "guofeng",
			"tags": []string{"french_chic", "slow_lookback"}, "action_types": []string{"slow_lookback"},
			"aesthetic_styles": []string{"french_chic"}, "duration_sec": 10, "width": 1080, "height": 1920,
			"is_female_solo": true, "remake_feasibility": 0.86, "embedding": []float64{float64(i), 1, 0},
			"seed_creator_id": authorY.SeedCreatorID, "gap_directive_id": planEnv.Data.GapDirectives[0].DirectiveID,
		}, nil)
		require.Equal(t, http.StatusOK, r.Code)
	}
	cap3 := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/ingest", 0, map[string]any{
		"template_id": "tpl_y_3", "category": "guofeng",
		"action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"},
		"duration_sec": 10, "width": 1080, "height": 1920, "is_female_solo": true, "remake_feasibility": 0.86,
		"embedding": []float64{0, 0, 1}, "seed_creator_id": authorY.SeedCreatorID,
	}, nil)
	assert.Equal(t, http.StatusUnprocessableEntity, cap3.Code)

	// TC-M5-08: 3 consecutive empty rounds auto-evict authorZ.
	for range 3 {
		evRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/seed-creators/"+authorZ.SeedCreatorID+"/round-result", 0, map[string]any{
			"ingested_count": 0, "empty_round": true,
		}, nil)
		require.Equal(t, http.StatusOK, evRec.Code)
	}
	var zAfter model.InfluencerSeedCreator
	require.NoError(t, model.DB.Where("seed_creator_id = ?", authorZ.SeedCreatorID).First(&zAfter).Error)
	assert.Equal(t, influencer.SeedStatusEvicted, zAfter.Status)

	// TC-M5-09: Circuit breaker on xiaohongshu reallocates seed quota 3:2 (15:10) to gap and trending.
	cbRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/seed-creators/_circuit/round-result", 0, map[string]any{
		"circuit_breaker": map[string]any{
			"platform": "xiaohongshu", "status": "open", "cooldown_sec": 1800, "failure_rate_pct": 55, "consecutive_blocks": 5,
		},
	}, nil)
	require.Equal(t, http.StatusOK, cbRec.Code)
	require.NoError(t, model.DB.Model(&model.InfluencerSeedCreator{}).Where("seed_creator_id = ?", authorY.SeedCreatorID).Update("weekly_ingested_count", 0).Error)
	cbPlanRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/plan?daily_budget=40", 0, nil, nil)
	require.Equal(t, http.StatusOK, cbPlanRec.Code)
	require.NoError(t, common.Unmarshal(cbPlanRec.Body.Bytes(), &planEnv))
	assert.Empty(t, planEnv.Data.SeedCreators, "circuit-open platform must be excluded from eligible seed creators")
	assert.Equal(t, 24, planEnv.Data.Quotas.GapDirectives)
	assert.Equal(t, 0, planEnv.Data.Quotas.SeedCreators)
	assert.Equal(t, 12, planEnv.Data.Quotas.Trending)
	assert.Equal(t, 4, planEnv.Data.Quotas.BaselineRefresh)

	// Seed a legacy ootd active row and a demoted row to verify supply/plan metric normalization & filtering.
	require.NoError(t, model.DB.Create(&model.InfluencerTemplateFeature{
		Surface: "app", TemplateID: "tpl_metric_ootd", Category: "ootd",
		TagsJSON: `["quiet_luxury"]`, ActionTypesJSON: `["street_walk"]`, AestheticStylesJSON: `["quiet_luxury"]`,
		OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
		Framing: "full_body", MotionIntensity: "low", DurationBucket: influencer.DurationBucketShort,
		IsFemaleSolo: true, RemakeFeasibility: 0.9, PoolStage: influencer.PoolStageActive,
		ColdStartScopeType: influencer.ColdStartScopeGlobal, ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: "[]",
		Impressions7d: 40, RemakeSubmits7d: 4, BayesianCVR: 0.06, CreatedAt: nowSec - 86400, UpdatedAt: nowSec,
	}).Error)
	require.NoError(t, model.DB.Create(&model.InfluencerTemplateFeature{
		Surface: "app", TemplateID: "tpl_metric_demoted", Category: "ootd",
		TagsJSON: `["quiet_luxury"]`, ActionTypesJSON: `["street_walk"]`, AestheticStylesJSON: `["quiet_luxury"]`,
		OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
		Framing: "full_body", MotionIntensity: "low", DurationBucket: influencer.DurationBucketShort,
		IsFemaleSolo: true, RemakeFeasibility: 0.9, PoolStage: influencer.PoolStageDemoted,
		ColdStartScopeType: influencer.ColdStartScopeGlobal, ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: "[]",
		Impressions7d: 99, RemakeSubmits7d: 0, BayesianCVR: 0.01, CreatedAt: nowSec - 86400, UpdatedAt: nowSec,
	}).Error)
	require.NoError(t, model.DB.Create(&model.InfluencerTemplateFeature{
		Surface: "app", TemplateID: "tpl_metric_nonfemale", Category: "ootd",
		TagsJSON: `["quiet_luxury"]`, ActionTypesJSON: `["street_walk"]`, AestheticStylesJSON: `["quiet_luxury"]`,
		OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
		Framing: "full_body", MotionIntensity: "low", DurationBucket: influencer.DurationBucketShort,
		IsFemaleSolo: false, RemakeFeasibility: 0.9, PoolStage: influencer.PoolStageActive,
		ColdStartScopeType: influencer.ColdStartScopeGlobal, ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: "[]",
		Impressions7d: 77, RemakeSubmits7d: 7, BayesianCVR: 0.09, CreatedAt: nowSec - 86400, UpdatedAt: nowSec,
	}).Error)

	// Dynamic budget mode (no daily_budget param) sizes budget from qualified active users.
	dynPlanRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/plan", 0, nil, nil)
	require.Equal(t, http.StatusOK, dynPlanRec.Code)
	type catMetricResp struct {
		ActiveCount     int     `json:"active_count"`
		Impressions7d   int64   `json:"impressions_7d"`
		RemakeSubmits7d int64   `json:"remake_submits_7d"`
		BayesianCVR     float64 `json:"bayesian_cvr"`
	}
	type tplMetricResp struct {
		Category        string  `json:"category"`
		PoolStage       string  `json:"pool_stage"`
		Impressions7d   int64   `json:"impressions_7d"`
		RemakeSubmits7d int64   `json:"remake_submits_7d"`
		BayesianCVR     float64 `json:"bayesian_cvr"`
		CreatedAt       int64   `json:"created_at"`
	}
	var dynPlanEnv struct {
		Data struct {
			DailyBudget      int                         `json:"daily_budget"`
			BudgetMode       string                      `json:"budget_mode"`
			ActiveUsers      int                         `json:"active_users"`
			UserDrivenBudget int                         `json:"user_driven_budget"`
			Quotas           influencer.DailyCrawlQuotas `json:"quotas"`
			CategoryMetrics  map[string]catMetricResp    `json:"category_metrics"`
			TemplateMetrics  map[string]tplMetricResp    `json:"template_metrics"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(dynPlanRec.Body.Bytes(), &dynPlanEnv))
	assert.Equal(t, "active_user_dynamic", dynPlanEnv.Data.BudgetMode)
	assert.GreaterOrEqual(t, dynPlanEnv.Data.DailyBudget, influencer.DefaultBudgetMinFloor)
	assert.Equal(t, dynPlanEnv.Data.DailyBudget, dynPlanEnv.Data.Quotas.TotalBudget)
	assert.Equal(t, influencer.FeedCategoryTextureOOTD, dynPlanEnv.Data.TemplateMetrics["tpl_metric_ootd"].Category)
	assert.Equal(t, influencer.PoolStageActive, dynPlanEnv.Data.TemplateMetrics["tpl_metric_ootd"].PoolStage)
	assert.Equal(t, int64(40), dynPlanEnv.Data.TemplateMetrics["tpl_metric_ootd"].Impressions7d)
	assert.Equal(t, int64(4), dynPlanEnv.Data.TemplateMetrics["tpl_metric_ootd"].RemakeSubmits7d)
	assert.Equal(t, influencer.PoolStageDemoted, dynPlanEnv.Data.TemplateMetrics["tpl_metric_demoted"].PoolStage)
	ootdAgg, hasOotdAgg := dynPlanEnv.Data.CategoryMetrics[influencer.FeedCategoryTextureOOTD]
	require.True(t, hasOotdAgg)
	assert.Equal(t, 1, ootdAgg.ActiveCount)
	assert.Equal(t, int64(40), ootdAgg.Impressions7d, "demoted row must be excluded from category_metrics")
	assert.Equal(t, int64(4), ootdAgg.RemakeSubmits7d)
	assert.Greater(t, ootdAgg.BayesianCVR, 0.0)

	// Manual daily_budget accepts up to 2000 and rejects 2001.
	manualOK := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/plan?daily_budget=2000", 0, nil, nil)
	assert.Equal(t, http.StatusOK, manualOK.Code)
	manualTooHigh := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/plan?daily_budget=2001", 0, nil, nil)
	assert.Equal(t, http.StatusBadRequest, manualTooHigh.Code)

	// TC-M5-10: Full flywheel E2E (ingest -> trigger user Top 6 -> 2nd refresh clears -> 150 high-CVR imps -> active -> cross-style User B discovers it).
	flyID := "tpl_flywheel_e2e"
	updatedItems := append(items, InfluencerExploreItem{
		ID: flyID, Title: "Flywheel Viral", Mode: "motion",
		VideoURL: "https://files.example.com/" + flyID + ".mp4", ThumbPath: "https://files.example.com/" + flyID + ".webp",
		DurationSec: 10, Category: "guofeng", Tags: []string{"french_chic", "slow_lookback"},
	})
	snapRaw, err := common.Marshal(InfluencerExploreSnapshot{
		Version: 2, Surface: "app", UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Hero: []string{}, Presets: updatedItems, Community: []InfluencerExploreItem{},
	})
	require.NoError(t, err)
	_, err = driver.Upload(ctx, influencerExploreManifestKey("app"), snapRaw, "application/json")
	require.NoError(t, err)
	invalidateInfluencerExploreCache("app")

	// Author Y is cleared of circuit breaker & cap for E2E ingest targeting User 301.
	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/ingest", 0, map[string]any{
		"template_id": flyID, "category": "guofeng", "tags": []string{"french_chic", "slow_lookback"},
		"action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"},
		"duration_sec": 10, "width": 1080, "height": 1920, "is_female_solo": true, "remake_feasibility": 0.9,
		"embedding": []float64{0, 0.2, 0.98}, "seed_creator_id": authorY.SeedCreatorID, "target_user_ids": []int{301},
	}, nil).Code)
	// Idempotent re-ingest of the same template_id with its embedding must NOT self-collide on gate_visual_dedupe.
	reIngestRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/ingest", 0, map[string]any{
		"template_id": flyID, "category": "guofeng", "tags": []string{"french_chic", "slow_lookback"},
		"action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"},
		"duration_sec": 10, "width": 1080, "height": 1920, "is_female_solo": true, "remake_feasibility": 0.9,
		"embedding": []float64{0, 0.2, 0.98}, "seed_creator_id": authorY.SeedCreatorID, "target_user_ids": []int{301},
	}, nil)
	require.Equal(t, http.StatusOK, reIngestRec.Code)
	var reIngestEnv struct {
		Data model.InfluencerSupplyIngestResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(reIngestRec.Body.Bytes(), &reIngestEnv))
	assert.False(t, reIngestEnv.Data.Inserted)
	assert.Empty(t, reIngestEnv.Data.PoolStage)

	feedA1 := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20", 301, nil, nil)
	require.Equal(t, http.StatusOK, feedA1.Code)
	var envA1 feedRespEnvelope
	require.NoError(t, common.Unmarshal(feedA1.Body.Bytes(), &envA1))
	foundTop6 := false
	for i := range min(6, len(envA1.Data.Items)) {
		if envA1.Data.Items[i].ID == flyID {
			foundTop6 = true
		}
	}
	assert.True(t, foundTop6, "trigger user 301 must hit newly ingested flywheel template in Top 6")
	p301, err := model.GetOrInitInfluencerUserProfile(ctx, 301)
	require.NoError(t, err)
	assert.NotContains(t, model.DecodeStringSliceJSON(p301.PendingPushbackJSON), flyID)

	// Seed 150 impressions + 30 remake_submits (20% CVR) and run maintenance pass to promote to active.
	evBatch := make([]model.InfluencerFeedEvent, 0, 180)
	for i := range 150 {
		evBatch = append(evBatch, model.InfluencerFeedEvent{
			EventID: fmt.Sprintf("fly_imp_%d", i), UserID: 500 + i, Surface: "app", SessionID: "s",
			TemplateID: flyID, EventType: "template_impression", TagsJSON: "[]", CreatedAt: nowSec - 60,
		})
	}
	for i := range 30 {
		evBatch = append(evBatch, model.InfluencerFeedEvent{
			EventID: fmt.Sprintf("fly_sub_%d", i), UserID: 500 + i, Surface: "app", SessionID: "s",
			TemplateID: flyID, EventType: "remake_submit", TagsJSON: "[]", CreatedAt: nowSec - 30,
		})
	}
	require.NoError(t, model.DB.CreateInBatches(&evBatch, 50).Error)
	maintSum, err := model.RunInfluencerRecMaintenancePass(ctx, nowSec, model.InfluencerRecMaintenanceOptions{
		Surface: "app", ColdStartTargetImps: 150, ColdStartWidenSeconds: 72 * 3600, EditorialMinImps: 200, BaselineFallbackCVR: 0.03,
	})
	require.NoError(t, err)
	assert.Equal(t, 1, maintSum.PromotedToActive)

	// Cross-style User B (kpop_idol) can now discover the promoted flywheel template in trending/explore.
	require.NoError(t, model.SaveInfluencerUserProfile(ctx, &model.InfluencerUserProfile{
		UserID: 999, OnboardingStatus: influencer.OnboardingStatusCompleted,
		OnboardingTagsJSON: `["kpop_idol"]`, ShortTagWeightsJSON: `{"kpop_idol":10}`,
	}))
	feedB := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=40", 999, nil, nil)
	require.Equal(t, http.StatusOK, feedB.Code)
	var envB feedRespEnvelope
	require.NoError(t, common.Unmarshal(feedB.Body.Bytes(), &envB))
	foundForB := false
	for _, it := range envB.Data.Items {
		if it.ID == flyID {
			foundForB = true
		}
	}
	assert.True(t, foundForB, "cross-style User B must discover promoted flywheel template")
}

func TestBuildEphemeralImportResolveURLAndPendingL2Lifecycle(t *testing.T) {
	cases := []struct {
		name     string
		rawURL   string
		resolved *research.ResolvedVideo
		want     string
	}{
		{
			name:   "xhs_explore_keeps_only_xsec_token",
			rawURL: "https://www.xiaohongshu.com/explore/66682fe0000000001d01bb9a?xsec_token=tok123&xhsshare=copy",
			resolved: &research.ResolvedVideo{
				Platform: research.PlatformXiaohongshu,
				ID:       "66682fe0000000001d01bb9a",
			},
			want: "https://www.xiaohongshu.com/explore/66682fe0000000001d01bb9a?xsec_token=tok123",
		},
		{
			name:   "xhs_short_link_drops_extra_query",
			rawURL: "https://xhslink.com/o/abc123?utm=drop",
			resolved: &research.ResolvedVideo{
				Platform: research.PlatformXiaohongshu,
				ID:       "66682fe0000000001d01bb9a",
			},
			want: "https://xhslink.com/o/abc123",
		},
		{
			name:   "xhs_bare_explore_returns_empty",
			rawURL: "https://www.xiaohongshu.com/explore/66682fe0000000001d01bb9a",
			resolved: &research.ResolvedVideo{
				Platform: research.PlatformXiaohongshu,
				ID:       "66682fe0000000001d01bb9a",
			},
			want: "",
		},
		{
			name:   "xhs_invalid_control_char_token_dropped",
			rawURL: "https://www.xiaohongshu.com/explore/66682fe0000000001d01bb9a?xsec_token=bad%00tok",
			resolved: &research.ResolvedVideo{
				Platform: research.PlatformXiaohongshu,
				ID:       "66682fe0000000001d01bb9a",
			},
			want: "",
		},
		{
			name:   "douyin_returns_empty",
			rawURL: "https://www.douyin.com/video/7412893045128940812?previous_page=web",
			resolved: &research.ResolvedVideo{
				Platform: research.PlatformDouyin,
				ID:       "7412893045128940812",
			},
			want: "",
		},
		{
			name:   "tiktok_returns_empty",
			rawURL: "https://www.tiktok.com/@creator/video/7412893045128940812",
			resolved: &research.ResolvedVideo{
				Platform: research.PlatformTikTok,
				ID:       "7412893045128940812",
			},
			want: "",
		},
		{
			name:   "bilibili_returns_empty",
			rawURL: "https://www.bilibili.com/video/BV1xx411c7XD",
			resolved: &research.ResolvedVideo{
				Platform: research.PlatformBilibili,
				ID:       "BV1xx411c7XD",
			},
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, buildEphemeralImportResolveURL(tc.rawURL, tc.resolved))
		})
	}

	engine, _ := setupInfluencerRecTestEnv(t, makeRecCatalogItems(4))
	mountSupplyTestRoutes(engine)
	require.NoError(t, model.DB.AutoMigrate(
		&model.Option{},
		&model.InfluencerImportVideoAnalysis{},
		&model.InfluencerUserImportLink{},
	))
	prevRedisEnabled := common.RedisEnabled
	prevRDB := common.RDB
	common.RedisEnabled = false
	common.RDB = nil
	t.Cleanup(func() {
		common.RedisEnabled = prevRedisEnabled
		common.RDB = prevRDB
		importResolveHintMu.Lock()
		clear(importResolveHintMem)
		importResolveHintMu.Unlock()
	})

	ctx := context.Background()
	nowSec := time.Now().Unix()
	fpL2 := MediaFingerprintForCanonicalKey("xiaohongshu:66682fe0000000001d01bb9a")
	fpSkip := MediaFingerprintForCanonicalKey("xiaohongshu:6138bb9b0000000021035935")
	fpPriv := "priv_xhs_hint_isolation"
	t.Cleanup(func() {
		deleteImportResolveURLHint(ctx, fpL2)
		deleteImportResolveURLHint(ctx, fpSkip)
		deleteImportResolveURLHint(ctx, fpPriv)
	})

	// Capture hint via recordResearchVideoGatewaySuccess while keeping canonical_url token-free.
	prevRecorder := researchImportRecorder
	var recordedEvent *model.ResearchVideoImportEvent
	researchImportRecorder = func(event *model.ResearchVideoImportEvent, _ bool, _ string) {
		recordedEvent = event
	}
	t.Cleanup(func() {
		researchImportRecorder = prevRecorder
	})
	ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ginCtx.Request = httptest.NewRequest(http.MethodPost, "/api/research/v1/video", nil)
	recordResearchVideoGatewaySuccess(ginCtx, 701, research.VideoRequest{
		URL: "https://www.xiaohongshu.com/explore/66682fe0000000001d01bb9a?xsec_token=liveTok42&xhsshare=copy",
	}, &research.ResolvedVideo{
		Platform:    research.PlatformXiaohongshu,
		ID:          "66682fe0000000001d01bb9a",
		URL:         "https://www.xiaohongshu.com/explore/66682fe0000000001d01bb9a",
		Title:       "阳光碎碎念",
		DurationSec: ptrInt(16),
	}, 10*time.Millisecond)
	require.NotNil(t, recordedEvent)
	assert.NotContains(t, recordedEvent.CanonicalURL, "xsec_token")
	recordPublicImportLinkFromEvent(ctx, recordedEvent)

	// Second XHS row to test analysis_stage=skipped clearing hint and not consuming daily quota.
	storeImportResolveURLHint(fpSkip, "https://www.xiaohongshu.com/explore/6138bb9b0000000021035935?xsec_token=skipTok99")
	require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
		UserID: 702, ImportID: "imp_xhs_skip", MediaFingerprint: fpSkip,
		SourceChannel: influencer.ImportChannelPublicLink, Platform: research.PlatformXiaohongshu,
		CanonicalURL: "https://www.xiaohongshu.com/explore/6138bb9b0000000021035935",
		Title:        "下班日常", DurationSec: 20, CreatedAt: nowSec,
	}))

	// Private remake must never emit resolve_url even if a hint exists under its fingerprint.
	storeImportResolveURLHint(fpPriv, "https://www.xiaohongshu.com/explore/6694e07000000000250050da?xsec_token=neverLeak")
	require.NoError(t, model.RecordInfluencerUserImportLink(ctx, &model.InfluencerUserImportLink{
		UserID: 703, ImportID: "prv_xhs_703", MediaFingerprint: fpPriv,
		SourceChannel: influencer.ImportChannelPrivateRemake, Platform: "private",
		ConvertedToRemake: true, DurationSec: 12, CreatedAt: nowSec,
	}))
	t.Setenv("ENABLE_PRIVATE_ALBUM_SELF_TAGGING", "true")

	pendingRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/pending-l2?limit=20", 0, nil, nil)
	require.Equal(t, http.StatusOK, pendingRec.Code)
	var pendingEnv struct {
		Data struct {
			Items []influencerPendingL2ItemDTO `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(pendingRec.Body.Bytes(), &pendingEnv))
	byFP := make(map[string]influencerPendingL2ItemDTO, len(pendingEnv.Data.Items))
	for _, it := range pendingEnv.Data.Items {
		byFP[it.MediaFingerprint] = it
	}
	require.Contains(t, byFP, fpL2)
	assert.Equal(t, "https://www.xiaohongshu.com/explore/66682fe0000000001d01bb9a", byFP[fpL2].CanonicalURL)
	assert.NotContains(t, byFP[fpL2].CanonicalURL, "xsec_token")
	assert.Equal(t, "https://www.xiaohongshu.com/explore/66682fe0000000001d01bb9a?xsec_token=liveTok42", byFP[fpL2].ResolveURL)

	require.Contains(t, byFP, fpSkip)
	assert.Equal(t, "https://www.xiaohongshu.com/explore/6138bb9b0000000021035935?xsec_token=skipTok99", byFP[fpSkip].ResolveURL)

	require.Contains(t, byFP, fpPriv)
	assert.Empty(t, byFP[fpPriv].CanonicalURL)
	assert.Empty(t, byFP[fpPriv].ResolveURL)
	assert.Empty(t, byFP[fpPriv].Title)

	// Confirm DB canonical_url stays token-free.
	var dbRow model.InfluencerUserImportLink
	require.NoError(t, model.DB.Where("media_fingerprint = ?", fpL2).First(&dbRow).Error)
	assert.NotContains(t, dbRow.CanonicalURL, "xsec_token")

	// Submitting l2_vlm clears the cached hint.
	l2Rec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/analysis", 0, map[string]any{
		"media_fingerprint": fpL2, "source_channel": "public_link", "platform": "xiaohongshu",
		"analysis_stage": "l2_vlm", "is_female_solo": true,
		"action_types": []string{"slow_lookback"}, "aesthetic_styles": []string{"french_chic"},
		"duration_sec": 16, "remake_feasibility": 0.9, "confidence": 0.92,
	}, nil)
	require.Equal(t, http.StatusOK, l2Rec.Code)
	assert.Empty(t, loadImportResolveURLHint(ctx, fpL2))

	// Submitting skipped clears the cached hint, marks analyzed_at > 0, and does not consume daily uncached quota.
	skipRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/analysis", 0, map[string]any{
		"media_fingerprint": fpSkip, "source_channel": "public_link", "platform": "xiaohongshu",
		"analysis_stage": "skipped", "is_female_solo": false,
		"duration_sec": 20, "remake_feasibility": 0, "confidence": 0,
	}, nil)
	require.Equal(t, http.StatusOK, skipRec.Code)
	assert.Empty(t, loadImportResolveURLHint(ctx, fpSkip))

	var skippedRow model.InfluencerUserImportLink
	require.NoError(t, model.DB.Where("media_fingerprint = ?", fpSkip).First(&skippedRow).Error)
	assert.Greater(t, skippedRow.AnalyzedAt, int64(0))
	assert.False(t, skippedRow.ConsumedUncachedQuota)

	afterRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/pending-l2?limit=20", 0, nil, nil)
	require.Equal(t, http.StatusOK, afterRec.Code)
	pendingEnv.Data.Items = nil
	require.NoError(t, common.Unmarshal(afterRec.Body.Bytes(), &pendingEnv))
	for _, it := range pendingEnv.Data.Items {
		assert.NotEqual(t, fpL2, it.MediaFingerprint)
		assert.NotEqual(t, fpSkip, it.MediaFingerprint)
	}
}

func TestRecordPublicImportLinkPrefersCreatorKeyHandle(t *testing.T) {
	setupInfluencerRecTestEnv(t, makeRecCatalogItems(2))
	require.NoError(t, model.DB.AutoMigrate(&model.InfluencerUserImportLink{}))
	ctx := context.Background()
	nowSec := time.Now().Unix()

	prevRecorder := researchImportRecorder
	var captured *model.ResearchVideoImportEvent
	researchImportRecorder = func(event *model.ResearchVideoImportEvent, _ bool, _ string) {
		captured = event
	}
	t.Cleanup(func() {
		researchImportRecorder = prevRecorder
	})

	ginCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ginCtx.Request = httptest.NewRequest(http.MethodPost, "/api/research/v1/video", nil)
	recordResearchVideoGatewaySuccess(ginCtx, 701, research.VideoRequest{URL: "https://www.douyin.com/video/7717150431624957210"}, &research.ResolvedVideo{
		Platform:        research.PlatformDouyin,
		ID:              "7717150431624957210",
		URL:             "https://www.douyin.com/video/7717150431624957210",
		AuthorHandle:    "dy_readable",
		AuthorChannelID: "MS4wLjABAAAA_CaseMix_77",
	}, 10*time.Millisecond)
	require.NotNil(t, captured)
	assert.Equal(t, "dy_readable", captured.AuthorHandle)
	assert.Equal(t, "MS4wLjABAAAA_CaseMix_77", captured.CreatorKeyHandle)
	recordPublicImportLinkFromEvent(ctx, captured)

	var secRow model.InfluencerUserImportLink
	require.NoError(t, model.DB.Where("import_id = ?", captured.ImportID).First(&secRow).Error)
	assert.Equal(t, "douyin:MS4wLjABAAAA_CaseMix_77", secRow.SourceCreatorKey)

	recordPublicImportLinkFromEvent(ctx, &model.ResearchVideoImportEvent{
		ImportID:     "rvi_fallback_handle",
		UserID:       702,
		Platform:     research.PlatformDouyin,
		CanonicalKey: "douyin:7717150431624957211",
		Status:       model.ResearchEventStatusSucceeded,
		AuthorHandle: "DyFallback",
		CreatedAt:    nowSec,
	})
	var fallbackRow model.InfluencerUserImportLink
	require.NoError(t, model.DB.Where("import_id = ?", "rvi_fallback_handle").First(&fallbackRow).Error)
	assert.Equal(t, "douyin:DyFallback", fallbackRow.SourceCreatorKey)
}

func TestAdminSupplyPlanReallocatesSeedBudgetWhenNoEligibleCrawlableSeeds(t *testing.T) {
	engine, _ := setupInfluencerRecTestEnv(t, makeRecCatalogItems(4))
	mountSupplyTestRoutes(engine)
	require.NoError(t, model.DB.AutoMigrate(
		&model.Option{},
		&model.InfluencerCrawlGapDirective{},
		&model.InfluencerSeedCreator{},
		&model.InfluencerSearchCrawlTarget{},
	))
	nowSec := time.Now().Unix()
	require.NoError(t, model.DB.Create(&model.InfluencerSeedCreator{
		SeedCreatorID: "seed_wx_only", Platform: "wechat_channels", AuthorKey: "wx_only_creator",
		Tier: influencer.SeedTierP1, UniqueRemakeUsers14d: 1, TotalRemakes14d: 1,
		PrimaryTagsJSON: "[]", TriggerUserIDs7dJSON: "[]", WeeklyCap: 2, WeeklyResetAt: nowSec,
		LastLowCVRTemplateIDsJSON: "[]", Status: influencer.SeedStatusActive, UpdatedAt: nowSec,
	}).Error)

	rec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/admin/explore/app/supply/plan?daily_budget=40", 0, nil, nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var env struct {
		Data struct {
			DailyBudget  int                           `json:"daily_budget"`
			Quotas       influencer.DailyCrawlQuotas   `json:"quotas"`
			SeedCreators []model.InfluencerSeedCreator `json:"seed_creators"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &env))
	assert.Empty(t, env.Data.SeedCreators)
	assert.Equal(t, 0, env.Data.Quotas.SeedCreators)
	assert.Equal(t, 10, env.Data.Quotas.ReallocatedSeed)
	assert.Equal(t, env.Data.DailyBudget, env.Data.Quotas.GapDirectives+env.Data.Quotas.Trending+env.Data.Quotas.BaselineRefresh)
}

func ptrInt(v int) *int { return &v }
