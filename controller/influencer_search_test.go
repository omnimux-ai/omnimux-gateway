package controller

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInfluencerSearchAndSupplyLoop(t *testing.T) {
	items := []InfluencerExploreItem{
		{
			ID:          "tpl_guofeng_1",
			Title:       "清冷新中式回眸",
			Mode:        "motion",
			VideoURL:    "https://files.example.com/tpl_guofeng_1.mp4",
			ThumbPath:   "https://files.example.com/tpl_guofeng_1.webp",
			DurationSec: 12,
			Category:    "guofeng",
			Tags:        []string{"cool_guofeng", "slow_lookback", "hanfu"},
			UseCases:    []string{"viral_transform"},
		},
		{
			ID:          "tpl_gala_1",
			Title:       "财阀千金晚宴回眸",
			Mode:        "motion",
			VideoURL:    "https://files.example.com/tpl_gala_1.mp4",
			ThumbPath:   "https://files.example.com/tpl_gala_1.webp",
			DurationSec: 12,
			Category:    "jazz",
			Tags:        []string{"old_money_gala", "slow_lookback", "velvet"},
			UseCases:    []string{"viral_transform"},
		},
		{
			ID:          "tpl_knit_1",
			Title:       "纯欲针织手势舞",
			Mode:        "motion",
			VideoURL:    "https://files.example.com/tpl_knit_1.mp4",
			ThumbPath:   "https://files.example.com/tpl_knit_1.webp",
			DurationSec: 10,
			Category:    "gesture",
			Tags:        []string{"pure_desire", "gesture_dance", "knit"},
		},
		{
			ID:          "tpl_kpop_1",
			Title:       "韩系女团卡点热舞",
			Mode:        "motion",
			VideoURL:    "https://files.example.com/tpl_kpop_1.mp4",
			ThumbPath:   "https://files.example.com/tpl_kpop_1.webp",
			DurationSec: 15,
			Category:    "kpop",
			Tags:        []string{"kpop_idol", "kpop_beat"},
		},
		{
			ID:          "tpl_kpop_2",
			Title:       "甜酷女团舞台",
			Mode:        "motion",
			VideoURL:    "https://files.example.com/tpl_kpop_2.mp4",
			ThumbPath:   "https://files.example.com/tpl_kpop_2.webp",
			DurationSec: 15,
			Category:    "kpop",
			Tags:        []string{"kpop_idol", "kpop_beat"},
		},
		{
			ID:          "tpl_kpop_3",
			Title:       "女团直拍律动",
			Mode:        "motion",
			VideoURL:    "https://files.example.com/tpl_kpop_3.mp4",
			ThumbPath:   "https://files.example.com/tpl_kpop_3.webp",
			DurationSec: 15,
			Category:    "kpop",
			Tags:        []string{"kpop_idol", "kpop_beat"},
		},
		{
			ID:          "tpl_kpop_4",
			Title:       "女团练习室",
			Mode:        "motion",
			VideoURL:    "https://files.example.com/tpl_kpop_4.mp4",
			ThumbPath:   "https://files.example.com/tpl_kpop_4.webp",
			DurationSec: 15,
			Category:    "kpop",
			Tags:        []string{"kpop_idol", "kpop_beat"},
		},
	}

	engine, _ := setupInfluencerRecTestEnv(t, items)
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

	engine.GET("/api/influencer/v1/explore/search", GetInfluencerExploreSearch)
	engine.GET("/api/influencer/v1/explore/search/hot", GetInfluencerExploreSearchHot)
	engine.POST("/api/influencer/v1/explore/search/queries", PostInfluencerExploreSearchQuery)

	// 1. Search matching (title + pagination + synonym alias + use_cases exclusion + disliked exclusion).
	searchRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/search?surface=app&q="+url.QueryEscape("回眸")+"&page_size=1", 0, nil, nil)
	require.Equal(t, http.StatusOK, searchRec.Code)
	var searchEnv struct {
		Data struct {
			Query      string                  `json:"query"`
			Total      int                     `json:"total"`
			Items      []InfluencerExploreItem `json:"items"`
			NextCursor string                  `json:"next_cursor"`
			HasMore    bool                    `json:"has_more"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(searchRec.Body.Bytes(), &searchEnv))
	assert.Equal(t, "回眸", searchEnv.Data.Query)
	assert.Equal(t, 2, searchEnv.Data.Total)
	require.Len(t, searchEnv.Data.Items, 1)
	assert.True(t, searchEnv.Data.HasMore)
	assert.Equal(t, "1", searchEnv.Data.NextCursor)

	page2Rec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/search?surface=app&q="+url.QueryEscape("回眸")+"&page_size=1&cursor=1", 0, nil, nil)
	require.Equal(t, http.StatusOK, page2Rec.Code)
	searchEnv.Data.Items = nil
	require.NoError(t, common.Unmarshal(page2Rec.Body.Bytes(), &searchEnv))
	require.Len(t, searchEnv.Data.Items, 1)
	assert.False(t, searchEnv.Data.HasMore)

	// Pure synonym match: title "清冷新中式回眸" does not contain "汉服".
	synRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/search?surface=app&q="+url.QueryEscape("汉服"), 0, nil, nil)
	require.Equal(t, http.StatusOK, synRec.Code)
	searchEnv.Data.Items = nil
	require.NoError(t, common.Unmarshal(synRec.Body.Bytes(), &searchEnv))
	require.Len(t, searchEnv.Data.Items, 1)
	assert.Equal(t, "tpl_guofeng_1", searchEnv.Data.Items[0].ID)

	// Generic use_cases values must NOT match search queries.
	useCaseRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/search?surface=app&q=viral_transform", 0, nil, nil)
	require.Equal(t, http.StatusOK, useCaseRec.Code)
	searchEnv.Data.Items = nil
	require.NoError(t, common.Unmarshal(useCaseRec.Body.Bytes(), &searchEnv))
	assert.Equal(t, 0, searchEnv.Data.Total)

	// Disliked template is excluded for that user.
	require.NoError(t, model.MutateInfluencerUserProfile(context.Background(), 501, func(p *model.InfluencerUserProfile) error {
		p.DislikedTemplatesJSON = model.EncodeInt64MapJSON(map[string]int64{
			"tpl_guofeng_1": time.Now().Unix() + 3600,
		})
		return nil
	}))
	filteredRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/search?surface=app&q="+url.QueryEscape("回眸"), 501, nil, nil)
	require.Equal(t, http.StatusOK, filteredRec.Code)
	searchEnv.Data.Items = nil
	require.NoError(t, common.Unmarshal(filteredRec.Body.Bytes(), &searchEnv))
	assert.Equal(t, 1, searchEnv.Data.Total)
	assert.Equal(t, "tpl_gala_1", searchEnv.Data.Items[0].ID)

	// 2. Valid women-only English terms must NOT be falsely rejected by substring filters.
	for _, allowed := range []string{"womenswear", "womens dress", "women s fashion", "dimensions"} {
		_, _, safe, reason := influencer.EvaluateSearchQuerySafety(allowed)
		assert.True(t, safe, "term %q must be allowed, got reason %q", allowed, reason)
	}

	// Non-female (including separator obfuscation), URL, and short terms rejected without consuming quota or writing DB.
	for _, blocked := range []string{
		"男模街拍", "男·模", "男-模", "男•模", "男神", "小哥",
		"mens", "menswear", "m·e·n·s", "m-e-n-s", "women mens",
		"https://www.douyin.com/video/123", "a",
	} {
		rec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/explore/search/queries", 601, map[string]any{
			"surface":      "app",
			"query":        blocked,
			"result_count": 0,
			"source":       "input",
		}, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp struct {
			Data struct {
				Recorded       bool   `json:"recorded"`
				QueuedForCrawl bool   `json:"queued_for_crawl"`
				Reason         string `json:"reason"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		assert.False(t, resp.Data.Recorded, "term %q must not be stored", blocked)
		assert.False(t, resp.Data.QueuedForCrawl, "term %q must never enter crawl queue", blocked)
		assert.NotEmpty(t, resp.Data.Reason)
	}
	var blockedCnt int64
	require.NoError(t, model.DB.Model(&model.InfluencerSearchQueryEvent{}).Where("user_id = ?", 601).Count(&blockedCnt).Error)
	assert.Equal(t, int64(0), blockedCnt)

	// Opt-out header returns 204 and writes nothing.
	optOutRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/explore/search/queries", 601, map[string]any{
		"surface": "app", "query": "新中式旗袍", "result_count": 0, "source": "input",
	}, map[string]string{"X-Telemetry-Opt-Out": "true"})
	assert.Equal(t, http.StatusNoContent, optOutRec.Code)
	require.NoError(t, model.DB.Model(&model.InfluencerSearchQueryEvent{}).Where("user_id = ?", 601).Count(&blockedCnt).Error)
	assert.Equal(t, int64(0), blockedCnt)

	// 3. Server-verified result_count overrides spoofed result_count=0 (4 kpop items exist -> P2, not P0).
	spoofRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/explore/search/queries", 650, map[string]any{
		"surface": "app", "query": "女团", "result_count": 0, "source": "input",
	}, nil)
	require.Equal(t, http.StatusOK, spoofRec.Code)
	var spoofOut struct {
		Data model.InfluencerSearchRecordResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(spoofRec.Body.Bytes(), &spoofOut))
	assert.Equal(t, influencer.SearchCrawlPriorityP2UserSearch, spoofOut.Data.Priority)

	// 4. Hybrid tiered crawl admission: zero-result term enters P0 immediately; same-day duplicate is ignored for anti-spam.
	zeroRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/explore/search/queries", 701, map[string]any{
		"surface": "app", "query": "港风复古回眸", "result_count": 0, "source": "input",
	}, nil)
	require.Equal(t, http.StatusOK, zeroRec.Code)
	var recResp struct {
		Data model.InfluencerSearchRecordResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(zeroRec.Body.Bytes(), &recResp))
	assert.True(t, recResp.Data.Recorded)
	assert.True(t, recResp.Data.QueuedForCrawl)
	assert.Equal(t, influencer.SearchCrawlPriorityP0ZeroResult, recResp.Data.Priority)
	queryID := recResp.Data.QueryID
	require.NotEmpty(t, queryID)
	// Brand-new authenticated user gets a seeded profile row for FOR UPDATE serialization.
	var seededProfile model.InfluencerUserProfile
	require.NoError(t, model.DB.Where("user_id = ?", 701).First(&seededProfile).Error)
	assert.Equal(t, 701, seededProfile.UserID)

	// Repeat submission by the same actor on the same day must not double-boost weights or trending counts.
	for range 3 {
		dupRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/explore/search/queries", 701, map[string]any{
			"surface": "app", "query": "港风复古回眸", "result_count": 0, "source": "input",
		}, nil)
		require.Equal(t, http.StatusOK, dupRec.Code)
		var dupOut struct {
			Data model.InfluencerSearchRecordResult `json:"data"`
		}
		require.NoError(t, common.Unmarshal(dupRec.Body.Bytes(), &dupOut))
		assert.False(t, dupOut.Data.Recorded)
		assert.True(t, dupOut.Data.DuplicateToday)
	}
	p701, err := model.GetOrInitInfluencerUserProfile(context.Background(), 701)
	require.NoError(t, err)
	assert.Equal(t, influencerSearchTagBoostWeight, model.DecodeFloatMapJSON(p701.ShortTagWeightsJSON)["hk_retro"])

	// Single user repeating a query does NOT promote it to "大家在搜" trending.
	hotSingleRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/search/hot?surface=app&limit=8", 0, nil, nil)
	require.Equal(t, http.StatusOK, hotSingleRec.Code)
	var hotEnv struct {
		Data struct {
			Items []influencer.SearchHotItem `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(hotSingleRec.Body.Bytes(), &hotEnv))
	assert.Equal(t, "curated", hotEnv.Data.Items[0].Source)

	// Second distinct user promotes the query in "大家在搜" trending and appends pushback target.
	recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/explore/search/queries", 702, map[string]any{
		"surface": "app", "query": "港风复古回眸", "result_count": 0, "source": "input",
	}, nil)
	hotRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/search/hot?surface=app&limit=8", 0, nil, nil)
	require.Equal(t, http.StatusOK, hotRec.Code)
	require.NoError(t, common.Unmarshal(hotRec.Body.Bytes(), &hotEnv))
	require.Len(t, hotEnv.Data.Items, 8)
	assert.Equal(t, "港风复古回眸", hotEnv.Data.Items[0].Query)
	assert.Equal(t, "trending", hotEnv.Data.Items[0].Source)

	// 5. Per-actor UTC+8 daily cap of 5 distinct queries.
	for _, term := range []string{"法式茶歇裙", "缎面鱼尾裙", "森系草帽拍", "芭蕾风穿搭", "美拉德风衣"} {
		r := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/explore/search/queries", 801, map[string]any{
			"surface": "app", "query": term, "result_count": 6, "source": "input",
		}, nil)
		require.Equal(t, http.StatusOK, r.Code)
		var out struct {
			Data model.InfluencerSearchRecordResult `json:"data"`
		}
		require.NoError(t, common.Unmarshal(r.Body.Bytes(), &out))
		assert.True(t, out.Data.Recorded, "query %s within cap=5 must succeed", term)
	}
	cappedRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/explore/search/queries", 801, map[string]any{
		"surface": "app", "query": "第六个新词", "result_count": 0, "source": "input",
	}, nil)
	require.Equal(t, http.StatusOK, cappedRec.Code)
	var cappedOut struct {
		Data model.InfluencerSearchRecordResult `json:"data"`
	}
	require.NoError(t, common.Unmarshal(cappedRec.Body.Bytes(), &cappedOut))
	assert.False(t, cappedOut.Data.Recorded)
	assert.True(t, cappedOut.Data.Capped)

	// 6. P0 zero-result target stays ranked ahead of 55 higher-score P1 targets.
	nowSec := time.Now().Unix()
	for i := range 55 {
		require.NoError(t, model.DB.Create(&model.InfluencerSearchCrawlTarget{
			QueryID:             fmt.Sprintf("sq_app_p1_%02d", i),
			Surface:             "app",
			NormalizedQuery:     fmt.Sprintf("hot_term_%02d", i),
			DisplayQuery:        fmt.Sprintf("热门词%02d", i),
			Priority:            influencer.SearchCrawlPriorityP1HighDemand,
			DemandScore:         50.0 + float64(i),
			SearchCount14d:      10,
			UniqueActors14d:     5,
			MinResultCount:      10,
			TargetPlatformsJSON: `["douyin"]`,
			TargetUserIDsJSON:   "[]",
			TargetCount:         4,
			Status:              influencer.SearchCrawlStatusPending,
			LastSearchedAt:      nowSec,
			ExpiresAt:           nowSec + 3600,
			CreatedAt:           nowSec,
			UpdatedAt:           nowSec,
		}).Error)
	}
	activeTargets, err := model.ListActiveSearchCrawlTargets(context.Background(), "app", nowSec, 5)
	require.NoError(t, err)
	require.Len(t, activeTargets, 5)
	assert.Equal(t, queryID, activeTargets[0].QueryID)
	assert.Equal(t, influencer.SearchCrawlPriorityP0ZeroResult, activeTargets[0].Priority)

	// 7. Cross-surface ingest isolation: web ingest carrying app query_id must NOT fulfill app target.
	crossIng := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/web/supply/ingest", 0, map[string]any{
		"template_id": "sup_web_cross", "category": "vibe_transform",
		"tags": []string{"hk_retro", "slow_lookback"}, "action_types": []string{"slow_lookback"},
		"aesthetic_styles": []string{"hk_retro"}, "duration_sec": 12, "width": 1080, "height": 1920,
		"is_female_solo": true, "remake_feasibility": 0.9, "search_query_id": queryID,
	}, nil)
	require.Equal(t, http.StatusOK, crossIng.Code)
	var afterCross model.InfluencerSearchCrawlTarget
	require.NoError(t, model.DB.Where("query_id = ?", queryID).First(&afterCross).Error)
	assert.Equal(t, 0, afterCross.CollectedCount)

	// 8. App ingest fulfills target, recompute preserves fulfilled status, and searchers get pushback.
	for i := range 4 {
		tplID := "sup_search_hk_" + string(rune('a'+i))
		ingRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/ingest", 0, map[string]any{
			"template_id": tplID, "category": "vibe_transform",
			"tags": []string{"hk_retro", "slow_lookback"}, "action_types": []string{"slow_lookback"},
			"aesthetic_styles": []string{"hk_retro"}, "duration_sec": 12, "width": 1080, "height": 1920,
			"is_female_solo": true, "remake_feasibility": 0.9, "search_query_id": queryID,
		}, nil)
		require.Equal(t, http.StatusOK, ingRec.Code)
	}
	recomputeRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/supply/recompute", 0, map[string]any{}, nil)
	require.Equal(t, http.StatusOK, recomputeRec.Code)

	var updatedTarget model.InfluencerSearchCrawlTarget
	require.NoError(t, model.DB.Where("query_id = ?", queryID).First(&updatedTarget).Error)
	assert.Equal(t, 4, updatedTarget.CollectedCount)
	assert.Equal(t, influencer.SearchCrawlStatusFulfilled, updatedTarget.Status)

	p701After, err := model.GetOrInitInfluencerUserProfile(context.Background(), 701)
	require.NoError(t, err)
	assert.Contains(t, model.DecodeStringSliceJSON(p701After.PendingPushbackJSON), "sup_search_hk_a")
}

func TestInfluencerExploreSearchAndHotQueriesSharedAcrossWebAndApp(t *testing.T) {
	items := []InfluencerExploreItem{
		{
			ID:          "shared_search_01",
			Title:       "清冷新中式回眸",
			Mode:        "motion",
			VideoURL:    "https://files.example.com/shared_search_01.mp4",
			ThumbPath:   "https://files.example.com/shared_search_01.webp",
			DurationSec: 12,
			Category:    "guofeng",
			Tags:        []string{"cool_guofeng", "slow_lookback"},
		},
	}
	engine, _ := setupInfluencerRecTestEnv(t, items)
	engine.GET("/api/influencer/v1/explore/search", GetInfluencerExploreSearch)
	engine.GET("/api/influencer/v1/explore/search/hot", GetInfluencerExploreSearchHot)
	engine.POST("/api/influencer/v1/explore/search/queries", PostInfluencerExploreSearchQuery)
	require.NoError(t, model.DB.AutoMigrate(&model.InfluencerSearchQueryEvent{}, &model.InfluencerSearchCrawlTarget{}))

	// Web search reads the shared live app manifest while echoing surface=web.
	searchRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/search?surface=web&q="+url.QueryEscape("新中式"), 0, nil, nil)
	require.Equal(t, http.StatusOK, searchRec.Code, searchRec.Body.String())
	var searchResp struct {
		Success bool `json:"success"`
		Data    struct {
			Surface string                  `json:"surface"`
			Total   int                     `json:"total"`
			Items   []InfluencerExploreItem `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(searchRec.Body.Bytes(), &searchResp))
	assert.True(t, searchResp.Success)
	assert.Equal(t, "web", searchResp.Data.Surface)
	require.Equal(t, 1, searchResp.Data.Total)
	assert.Equal(t, "shared_search_01", searchResp.Data.Items[0].ID)

	// Queries submitted from web by multiple distinct actors meet the hot-list threshold (>=2 unique actors)
	// and populate the shared hot-queries list visible to both app and web.
	for _, uid := range []int{801, 802, 803} {
		postRec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/explore/search/queries", uid, map[string]any{
			"surface":      "web",
			"query":        "新中式",
			"result_count": 0,
			"source":       "manual",
		}, nil)
		require.Equal(t, http.StatusOK, postRec.Code, postRec.Body.String())
		var ev model.InfluencerSearchQueryEvent
		require.NoError(t, model.DB.Where("user_id = ?", uid).First(&ev).Error)
		assert.Equal(t, "web", ev.Surface)
	}
	var target model.InfluencerSearchCrawlTarget
	require.NoError(t, model.DB.Where("normalized_query = ?", "新中式").First(&target).Error)
	assert.Equal(t, "app", target.Surface)
	assert.Equal(t, 3, target.UniqueActors14d)

	for _, surf := range []string{"app", "web"} {
		hotRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/search/hot?surface="+surf+"&limit=5", 0, nil, nil)
		require.Equal(t, http.StatusOK, hotRec.Code, hotRec.Body.String())
		var hotResp struct {
			Data struct {
				Surface string `json:"surface"`
				Items   []struct {
					Query string `json:"query"`
				} `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(hotRec.Body.Bytes(), &hotResp))
		assert.Equal(t, surf, hotResp.Data.Surface)
		queries := make([]string, 0, len(hotResp.Data.Items))
		for _, it := range hotResp.Data.Items {
			queries = append(queries, it.Query)
		}
		assert.Contains(t, queries, "新中式")
	}
}
