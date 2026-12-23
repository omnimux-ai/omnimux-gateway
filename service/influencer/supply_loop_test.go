package influencer

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeAndResolveHomeFeedCategories(t *testing.T) {
	assert.Len(t, HomeFeedCategoryOrder, 11)

	cases := []struct {
		name    string
		raw     string
		actions []string
		want    string
	}{
		{"legacy_vibe_transform_default", "vibe_transform", []string{"slow_lookback"}, FeedCategoryVibe},
		{"legacy_vibe_transform_outfit", "vibe_transform", []string{"outfit_transition"}, FeedCategoryBeatTransform},
		{"legacy_vibe_label", "氛围变装", nil, FeedCategoryVibe},
		{"legacy_ootd", "ootd", nil, FeedCategoryTextureOOTD},
		{"legacy_ootd_label", "穿搭街拍", nil, FeedCategoryTextureOOTD},
		{"cn_label_guofeng", "国风", nil, FeedCategoryGuofeng},
		{"cn_label_gesture", "手势舞", nil, FeedCategoryGesture},
		{"canonical_daily", "生活随拍", nil, FeedCategoryDailyCandid},
		{"canonical_makeup", "妆造美学", nil, FeedCategoryMakeupStyle},
		{"canonical_sweet", "甜妹互动", nil, FeedCategorySweetInteract},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, NormalizeHomeFeedCategory(tc.raw, tc.actions))
		})
	}

	assert.Equal(t, FeedCategoryMakeupStyle, ResolveHomeCategory([]string{"makeup_closeup"}, []string{"old_money_gala"}))
	assert.Equal(t, FeedCategoryDailyCandid, ResolveHomeCategory([]string{"daily_candid"}, []string{"everyday_natural"}))
	assert.Equal(t, FeedCategoryBeatTransform, ResolveHomeCategory([]string{"outfit_transition"}, []string{"pure_desire"}))
	assert.Equal(t, FeedCategorySweetInteract, ResolveHomeCategory([]string{"seated_tease"}, []string{"pure_desire"}))
	assert.Equal(t, FeedCategoryVibe, ResolveHomeCategory([]string{"slow_lookback"}, []string{"french_chic"}))
	assert.Equal(t, FeedCategoryTextureOOTD, ResolveHomeCategory([]string{"street_walk"}, []string{"quiet_luxury"}))

	inferred := InferExploreFeatureMetadata("ootd", []string{"street_walk", "quiet_luxury"}, 12, 720, 1280)
	assert.Equal(t, FeedCategoryTextureOOTD, inferred.Category)
	makeup := InferExploreFeatureMetadata("妆造美学", nil, 10, 720, 1280)
	assert.Equal(t, []string{"makeup_closeup"}, makeup.ActionTypes)
	assert.Equal(t, "closeup", makeup.Framing)
	assert.Equal(t, "low", makeup.MotionIntensity)
}

func TestValidateTemplateQualityGatesUnifiedPortraitAndDuration(t *testing.T) {
	base := TemplateQualityGateInput{
		IsFemaleSolo:      true,
		ActionTypes:       []string{"daily_candid"},
		AestheticStyles:   []string{"everyday_natural"},
		DurationSec:       30,
		Width:             540,
		Height:            960,
		RemakeFeasibility: 0.85,
	}
	assert.True(t, ValidateTemplateQualityGates(base, nil).Passed, "540x960 30s vertical video must pass")

	cases := []struct {
		name string
		mod  func(*TemplateQualityGateInput)
		gate string
		sub  string
	}{
		{"too_short", func(in *TemplateQualityGateInput) { in.DurationSec = 3 }, GatePhysicalFeasibility, "4 and 30"},
		{"too_long", func(in *TemplateQualityGateInput) { in.DurationSec = 31 }, GatePhysicalFeasibility, "4 and 30"},
		{"short_edge_below_540", func(in *TemplateQualityGateInput) { in.Width, in.Height = 480, 854 }, GatePhysicalFeasibility, "540px"},
		{"landscape", func(in *TemplateQualityGateInput) { in.Width, in.Height = 1280, 720 }, GatePhysicalFeasibility, "vertical portrait"},
		{"square", func(in *TemplateQualityGateInput) { in.Width, in.Height = 720, 720 }, GatePhysicalFeasibility, "vertical portrait"},
		{"too_narrow", func(in *TemplateQualityGateInput) { in.Width, in.Height = 540, 1600 }, GatePhysicalFeasibility, "0.40 and 0.85"},
		{"too_wide_portrait", func(in *TemplateQualityGateInput) { in.Width, in.Height = 900, 1000 }, GatePhysicalFeasibility, "0.40 and 0.85"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base
			tc.mod(&in)
			res := ValidateTemplateQualityGates(in, nil)
			require.False(t, res.Passed)
			assert.Equal(t, tc.gate, res.FailedGate)
			assert.Contains(t, res.Reason, tc.sub)
		})
	}

	l1 := ClassifyImportVideoL1("日常自然 生活随拍 咖啡馆", "xiaohongshu", 28)
	assert.True(t, l1.IsFemaleSolo)
	assert.Contains(t, l1.ActionTypes, "daily_candid")
	assert.Contains(t, l1.AestheticStyles, "everyday_natural")
	assert.True(t, l1.L1Sufficient)
}

func TestDynamicDailyCrawlBudgetAndQuotas(t *testing.T) {
	zero := ComputeDynamicDailyCrawlBudget(DynamicBudgetInput{ActiveUsers: 0})
	assert.Equal(t, 6, zero.EffectiveBudget)
	assert.Equal(t, 0, zero.UserDrivenBudget)

	three := ComputeDynamicDailyCrawlBudget(DynamicBudgetInput{ActiveUsers: 3, MergedBucketTargetSum: 6})
	assert.Equal(t, 10, three.EffectiveBudget)
	assert.Equal(t, 6, three.UserDrivenBudget)

	twenty := ComputeDynamicDailyCrawlBudget(DynamicBudgetInput{ActiveUsers: 20, MergedBucketTargetSum: 32})
	assert.Equal(t, 36, twenty.EffectiveBudget)
	assert.Equal(t, 40, twenty.UserBudgetCap)

	hundred := ComputeDynamicDailyCrawlBudget(DynamicBudgetInput{ActiveUsers: 100, MergedBucketTargetSum: 200})
	assert.Equal(t, 60, hundred.EffectiveBudget, "hard ceiling must cap runaway DAU demand")

	explicitZero := ComputeDynamicDailyCrawlBudget(DynamicBudgetInput{ActiveUsers: 10, MergedBucketTargetSum: 0, HasExplicitDemand: true})
	assert.Equal(t, 6, explicitZero.EffectiveBudget, "explicit zero remaining demand must not fall back to per-user cap")
	assert.Equal(t, 0, explicitZero.UserDrivenBudget)

	qUser := ComputeDynamicCrawlQuotas(20, 16, []string{"douyin", "xiaohongshu"}, nil)
	assert.Equal(t, 11, qUser.GapDirectives)
	assert.Equal(t, 5, qUser.SeedCreators)
	assert.Equal(t, 2, qUser.Trending)
	assert.Equal(t, 2, qUser.BaselineRefresh)

	qBreaker := ComputeDynamicCrawlQuotas(20, 16, []string{"xiaohongshu"}, []string{"xiaohongshu"})
	assert.Equal(t, 14, qBreaker.GapDirectives)
	assert.Equal(t, 0, qBreaker.SeedCreators)
	assert.Equal(t, 4, qBreaker.Trending)
	assert.Equal(t, 2, qBreaker.BaselineRefresh)
}

func TestNormalizeSourceCreatorKeyPreservesSecUIDCase(t *testing.T) {
	cases := []struct {
		platform string
		handle   string
		want     string
	}{
		{platform: "douyin", handle: "@MS4wLjABAAAA_AbCd", want: "douyin:MS4wLjABAAAA_AbCd"},
		{platform: "tiktok", handle: "MS4wLjABAAAA_XyZ", want: "tiktok:MS4wLjABAAAA_XyZ"},
		{platform: "tiktok", handle: "@MixedUser", want: "tiktok:mixeduser"},
		{platform: "xiaohongshu", handle: "5E51F545", want: "xiaohongshu:5e51f545"},
		{platform: "douyin", handle: "   ", want: ""},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, NormalizeSourceCreatorKey(tc.platform, tc.handle))
	}
}

func TestAssembleFeedCreatorDiversityCaseInsensitive(t *testing.T) {
	now := time.Now()
	makeCand := func(id, creatorKey string, cvr float64, ageSec int64, style string) FeedCandidate {
		return FeedCandidate{
			ID:                id,
			Category:          FeedCategoryGesture,
			ActionTypes:       []string{"gesture_dance"},
			AestheticStyles:   []string{style},
			IsFemaleSolo:      true,
			RemakeFeasibility: 0.9,
			SourceCreatorKey:  creatorKey,
			PoolStage:         PoolStageActive,
			BayesianCVR:       cvr,
			Impressions7d:     100,
			CreatedAt:         now.Unix() - ageSec,
		}
	}
	res := AssembleExploreFeedPage(FeedAssemblyInput{
		UserID:   1,
		IsGuest:  true,
		Category: FeedCategoryRecommended,
		PageSize: MinExplorePageSize,
		Now:      now,
		Candidates: []FeedCandidate{
			makeCand("tpl_same_lower", "douyin:ms4wljabaaaa_same99", 0.50, 10, "pure_desire"),
			makeCand("tpl_same_mixed", "douyin:MS4wLjABAAAA_Same99", 0.49, 20, "sweet_spicy_y2k"),
			makeCand("tpl_other_1", "douyin:MS4wLjABAAAA_Other1", 0.30, 30, "hk_retro"),
			makeCand("tpl_other_2", "douyin:MS4wLjABAAAA_Other2", 0.29, 40, "french_chic"),
			makeCand("tpl_other_3", "douyin:MS4wLjABAAAA_Other3", 0.28, 50, "cool_guofeng"),
			makeCand("tpl_other_4", "douyin:MS4wLjABAAAA_Other4", 0.27, 60, "kpop_idol"),
			makeCand("tpl_other_5", "douyin:MS4wLjABAAAA_Other5", 0.26, 70, "everyday_natural"),
		},
	})
	require.Len(t, res.Items, MinExplorePageSize)
	sameCount := 0
	for _, it := range res.Items {
		if strings.EqualFold(it.Candidate.SourceCreatorKey, "douyin:MS4wLjABAAAA_Same99") {
			sameCount++
		}
	}
	assert.Equal(t, 1, sameCount, "mixed-case and lowercased Douyin source_creator_key must share creator diversity quota")
}
