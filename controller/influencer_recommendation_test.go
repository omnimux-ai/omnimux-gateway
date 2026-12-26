package controller

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupInfluencerRecTestEnv(t *testing.T, items []InfluencerExploreItem) (*gin.Engine, *influencerExploreTestDriver) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.IsMasterNode = false
	require.NoError(t, i18n.Init())

	influencerSyncedETagMu.Lock()
	influencerSyncedETag = map[string]string{}
	influencerSyncedETagMu.Unlock()

	dbPath := filepath.Join(t.TempDir(), "rec_ctrl_test.db")
	db, err := gorm.Open(sqlite.Open(dbPath+"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)"), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })

	oldDB, oldLog := model.DB, model.LOG_DB
	model.DB, model.LOG_DB = db, db
	require.NoError(t, model.InitLogDB())
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLog
	})
	require.NoError(t, db.AutoMigrate(
		&model.Task{},
		&model.File{},
		&model.InfluencerTemplateFeature{},
		&model.InfluencerUserProfile{},
		&model.InfluencerUserFavorite{},
		&model.InfluencerFeedEvent{},
		&model.InfluencerRecAttribution{},
		&model.InfluencerEditorialCampaign{},
		&model.InfluencerEditorialExposure{},
	))

	driver := setupInfluencerExploreTest(t, false)

	snapshot := InfluencerExploreSnapshot{
		Version:   1,
		Surface:   "app",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Hero:      []string{},
		Presets:   items,
		Community: []InfluencerExploreItem{},
	}
	raw, err := common.Marshal(snapshot)
	require.NoError(t, err)
	_, err = driver.Upload(context.Background(), influencerExploreManifestKey("app"), raw, "application/json")
	require.NoError(t, err)

	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		if rawUID := c.GetHeader("X-Test-User-ID"); rawUID != "" {
			if uid, pErr := strconv.Atoi(rawUID); pErr == nil && uid > 0 {
				c.Set("id", uid)
			}
		}
		c.Next()
	})
	engine.GET("/api/influencer/v1/explore/feed", GetInfluencerExploreFeed)
	engine.GET("/api/influencer/v1/profile/preferences", GetInfluencerProfilePreferences)
	engine.PUT("/api/influencer/v1/profile/preferences", PutInfluencerProfilePreferences)
	engine.POST("/api/influencer/v1/profile/analyze-screenshot", PostInfluencerAnalyzeScreenshot)
	engine.GET("/api/influencer/v1/explore/favorites", GetInfluencerExploreFavorites)
	engine.PUT("/api/influencer/v1/explore/favorites/:templateId", PutInfluencerExploreFavorite)
	engine.DELETE("/api/influencer/v1/explore/favorites/:templateId", DeleteInfluencerExploreFavorite)
	engine.POST("/api/influencer/v1/events/batch", PostInfluencerFeedEventsBatch)
	engine.PUT("/api/influencer/admin/explore/:surface/editorial", AdminUpsertInfluencerEditorialCampaign)
	engine.POST("/api/influencer/v1/videos", PostInfluencerCLIVideo)
	return engine, driver
}

func makeRecCatalogItems(count int) []InfluencerExploreItem {
	styles := []string{"cool_guofeng", "kpop_idol", "pure_desire", "old_money_gala", "quiet_luxury", "hk_retro"}
	cats := []string{"guofeng", "kpop", "gesture", "vibe_transform", "ootd", "jazz"}
	actions := []string{"slow_lookback", "kpop_beat", "gesture_dance", "outfit_transition", "street_walk", "jazz_groove"}
	items := make([]InfluencerExploreItem, 0, count)
	for i := range count {
		idx := i % len(styles)
		id := fmt.Sprintf("tpl_%02d", i+1)
		items = append(items, InfluencerExploreItem{
			ID:          id,
			Title:       fmt.Sprintf("Template %02d", i+1),
			Mode:        "motion",
			VideoURL:    fmt.Sprintf("https://files.example.com/%s.mp4", id),
			ThumbPath:   fmt.Sprintf("https://files.example.com/%s.webp", id),
			DurationSec: 8 + (i % 6),
			Category:    cats[idx],
			Tags:        []string{styles[idx], actions[idx]},
		})
	}
	return items
}

func recJSONReq(t *testing.T, engine *gin.Engine, method, path string, userID int, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		raw, err := common.Marshal(body)
		require.NoError(t, err)
		buf.Write(raw)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if userID > 0 {
		req.Header.Set("X-Test-User-ID", strconv.Itoa(userID))
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

type feedCategoryResp struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type feedRespEnvelope struct {
	Success bool `json:"success"`
	Data    struct {
		FeedMode   string                  `json:"feed_mode"`
		RecTraceID string                  `json:"rec_trace_id"`
		Categories []feedCategoryResp      `json:"categories"`
		Items      []InfluencerExploreItem `json:"items"`
		NextCursor *string                 `json:"next_cursor"`
		HasMore    bool                    `json:"has_more"`
	} `json:"data"`
}

func TestInfluencerRecommendationControllerAcceptance(t *testing.T) {
	items := makeRecCatalogItems(36)
	items = append(items,
		InfluencerExploreItem{ID: "bad_mode", Title: "Replace", Mode: "replace", VideoURL: "https://files.example.com/b.mp4", ThumbPath: "https://files.example.com/b.webp", DurationSec: 8, Category: "guofeng"},
		InfluencerExploreItem{ID: "bad_dur", Title: "TooShort", Mode: "motion", VideoURL: "https://files.example.com/s.mp4", ThumbPath: "https://files.example.com/s.webp", DurationSec: 2, Category: "guofeng"},
		InfluencerExploreItem{ID: "bad_proto_rel", Title: "ProtoRel", Mode: "motion", VideoURL: "//evil.example/v.mp4", ThumbPath: "https://files.example.com/s.webp", DurationSec: 8, Category: "guofeng"},
	)
	engine, _ := setupInfluencerRecTestEnv(t, items)
	ctx := context.Background()

	// TC-M4-01: Anonymous guest gets 200 (never 401), valid motion items, zero guest attribution writes.
	recGuest := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20", 0, nil, nil)
	require.Equal(t, http.StatusOK, recGuest.Code)
	var guestEnv feedRespEnvelope
	require.NoError(t, common.Unmarshal(recGuest.Body.Bytes(), &guestEnv))
	assert.Equal(t, influencer.FeedModeFallbackPopular, guestEnv.Data.FeedMode)
	assert.Len(t, guestEnv.Data.Items, 20)
	for _, it := range guestEnv.Data.Items {
		assert.Equal(t, "motion", it.Mode)
		assert.GreaterOrEqual(t, it.DurationSec, 4)
		assert.LessOrEqual(t, it.DurationSec, 30)
		assert.Contains(t, influencer.SourceChannels, it.SourceChannel)
	}
	var guestAttrCount int64
	require.NoError(t, model.DB.Model(&model.InfluencerRecAttribution{}).Where("user_id = 0").Count(&guestAttrCount).Error)
	assert.Equal(t, int64(0), guestAttrCount)

	// TC-M4-02: Cursor pagination yields zero duplicates and terminates cleanly with has_more=false, next_cursor=null.
	seen := map[string]bool{}
	for _, it := range guestEnv.Data.Items {
		assert.False(t, seen[it.ID])
		seen[it.ID] = true
	}
	require.True(t, guestEnv.Data.HasMore)
	require.NotNil(t, guestEnv.Data.NextCursor)
	recPage2 := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20&cursor="+url.QueryEscape(*guestEnv.Data.NextCursor), 0, nil, nil)
	require.Equal(t, http.StatusOK, recPage2.Code)
	var page2Env feedRespEnvelope
	require.NoError(t, common.Unmarshal(recPage2.Body.Bytes(), &page2Env))
	assert.Len(t, page2Env.Data.Items, 16)
	for _, it := range page2Env.Data.Items {
		assert.False(t, seen[it.ID])
		seen[it.ID] = true
	}
	assert.False(t, page2Env.Data.HasMore)
	assert.Nil(t, page2Env.Data.NextCursor)

	// TC-M4-03: Preferences PUT sanitizes invalid/male tags, caps at 3, and grants +6 prior strictly once on first completion.
	prefPut := recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/profile/preferences", 1, map[string]any{
		"creator_role":      "beauty_blogger",
		"style_tags":        []string{"cool_guofeng", "male_street", "pure_desire", "cool_guofeng", "hk_retro", "french_chic"},
		"body_preset_id":    "female_164_standard",
		"onboarding_status": "completed",
	}, nil)
	require.Equal(t, http.StatusOK, prefPut.Code)
	p1AfterFirst, err := model.GetOrInitInfluencerUserProfile(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, 6.0, model.DecodeFloatMapJSON(p1AfterFirst.ShortTagWeightsJSON)["cool_guofeng"])

	// Removing and re-adding cool_guofeng must NOT grant another +6 prior.
	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/profile/preferences", 1, map[string]any{
		"creator_role": "beauty_blogger", "style_tags": []string{"pure_desire"}, "onboarding_status": "completed",
	}, nil).Code)
	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/profile/preferences", 1, map[string]any{
		"creator_role": "beauty_blogger", "style_tags": []string{"cool_guofeng", "pure_desire", "hk_retro"}, "onboarding_status": "completed",
	}, nil).Code)
	p1AfterRepeat, err := model.GetOrInitInfluencerUserProfile(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, 6.0, model.DecodeFloatMapJSON(p1AfterRepeat.ShortTagWeightsJSON)["cool_guofeng"])

	// TC-M4-04: Favorites net-state idempotency (+7 credited once, rolled back once), invalid surface rejected with 400.
	assert.Equal(t, http.StatusBadRequest, recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/explore/favorites/tpl_01", 2, map[string]any{"surface": "invalid"}, nil).Code)
	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/explore/favorites/tpl_01", 2, map[string]any{"surface": "app"}, nil).Code)
	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/explore/favorites/tpl_01", 2, map[string]any{"surface": "app"}, nil).Code)
	p2, err := model.GetOrInitInfluencerUserProfile(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, 7.0, model.DecodeFloatMapJSON(p2.ShortTagWeightsJSON)["cool_guofeng"])
	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/explore/favorites/tpl_02", 2, map[string]any{"surface": "app"}, nil).Code)
	favListRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/favorites?surface=app", 2, nil, nil)
	require.Equal(t, http.StatusOK, favListRec.Code)
	var favEnv struct {
		Data struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(favListRec.Body.Bytes(), &favEnv))
	require.Len(t, favEnv.Data.Items, 2)
	assert.Equal(t, "tpl_02", favEnv.Data.Items[0].ID)
	assert.Equal(t, "tpl_01", favEnv.Data.Items[1].ID)
	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodDelete, "/api/influencer/v1/explore/favorites/tpl_01?surface=app", 2, nil, nil).Code)
	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodDelete, "/api/influencer/v1/explore/favorites/tpl_01?surface=app", 2, nil, nil).Code)
	p2After, err := model.GetOrInitInfluencerUserProfile(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, 0.0, model.DecodeFloatMapJSON(p2After.ShortTagWeightsJSON)["cool_guofeng"])

	// TC-M4-05: Events batch idempotency, category_select daily cap = 2, clamped ts_ms, and X-Telemetry-Opt-Out = 1 zero-write 204.
	nowMs := time.Now().UnixMilli()
	dupEv := map[string]any{
		"session_id": "ses_ev",
		"events": []map[string]any{
			{"event_id": "ev_dup_1", "event_type": "preview_complete", "ts_ms": nowMs, "template_id": "tpl_01", "tags": []string{"cool_guofeng"}},
		},
	}
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 3, dupEv, nil).Code)
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 3, dupEv, nil).Code)
	p3, err := model.GetOrInitInfluencerUserProfile(ctx, 3)
	require.NoError(t, err)
	assert.Equal(t, 3.0, model.DecodeFloatMapJSON(p3.ShortTagWeightsJSON)["cool_guofeng"])

	capEvents := make([]map[string]any, 0, 5)
	for i := range 5 {
		capEvents = append(capEvents, map[string]any{
			"event_id": fmt.Sprintf("ev_cat_%d", i), "event_type": "category_select",
			"ts_ms": nowMs, "category": "kpop", "tags": []string{"kpop_idol"},
		})
	}
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 3, map[string]any{"session_id": "ses_cat", "events": capEvents}, nil).Code)
	p3Cat, err := model.GetOrInitInfluencerUserProfile(ctx, 3)
	require.NoError(t, err)
	assert.Equal(t, 3.0, model.DecodeFloatMapJSON(p3Cat.ShortTagWeightsJSON)["kpop_idol"])

	// Backdated yesterday ts_ms on category_select (within -24h skew) must neither credit weight nor reset today's cap.
	yesterdayMs := (model.InfluencerDayStartUTC8(time.Now()) - 60) * 1000
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 3, map[string]any{
		"session_id": "ses_cat_backdate",
		"events": []map[string]any{
			{"event_id": "ev_cat_yest_1", "event_type": "category_select", "ts_ms": yesterdayMs, "category": "kpop", "tags": []string{"kpop_idol"}},
			{"event_id": "ev_cat_today_extra", "event_type": "category_select", "ts_ms": nowMs, "category": "kpop", "tags": []string{"kpop_idol"}},
		},
	}, nil).Code)
	p3CatAfter, err := model.GetOrInitInfluencerUserProfile(ctx, 3)
	require.NoError(t, err)
	assert.Equal(t, 3.0, model.DecodeFloatMapJSON(p3CatAfter.ShortTagWeightsJSON)["kpop_idol"])

	// Backdated category_select alone on a fresh user must not grant +1.5 weight.
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 5, map[string]any{
		"session_id": "ses_cat_yest_fresh",
		"events": []map[string]any{
			{"event_id": "ev_cat_yest_fresh", "event_type": "category_select", "ts_ms": yesterdayMs, "category": "kpop", "tags": []string{"kpop_idol"}},
		},
	}, nil).Code)
	p5After, err := model.GetOrInitInfluencerUserProfile(ctx, 5)
	require.NoError(t, err)
	assert.Equal(t, 0.0, model.DecodeFloatMapJSON(p5After.ShortTagWeightsJSON)["kpop_idol"])

	// Keyless category_select with template_id must not credit feature tags, and varying category cannot bypass tag cap = 2.
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 6, map[string]any{
		"session_id": "ses_cat_bypass",
		"events": []map[string]any{
			{"event_id": "ev_cat_keyless", "event_type": "category_select", "ts_ms": nowMs, "template_id": "tpl_01"},
			{"event_id": "ev_cat_var_1", "event_type": "category_select", "ts_ms": nowMs, "category": "fake_cat_1", "tags": []string{"kpop_idol"}},
			{"event_id": "ev_cat_var_2", "event_type": "category_select", "ts_ms": nowMs, "category": "fake_cat_2", "tags": []string{"kpop_idol"}},
			{"event_id": "ev_cat_var_3", "event_type": "category_select", "ts_ms": nowMs, "category": "fake_cat_3", "tags": []string{"kpop_idol"}},
		},
	}, nil).Code)
	p6After, err := model.GetOrInitInfluencerUserProfile(ctx, 6)
	require.NoError(t, err)
	p6Weights := model.DecodeFloatMapJSON(p6After.ShortTagWeightsJSON)
	assert.Equal(t, 0.0, p6Weights["cool_guofeng"])
	assert.Equal(t, 3.0, p6Weights["kpop_idol"])

	// Forged old ts_ms (10 days ago) must be clamped within [-24h, +5m] so 90d retention & daily cap stay intact.
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 3, map[string]any{
		"session_id": "ses_skew",
		"events": []map[string]any{
			{"event_id": "ev_skew_past", "event_type": "template_open", "ts_ms": (time.Now().Unix() - 10*86400) * 1000, "template_id": "tpl_01"},
		},
	}, nil).Code)
	var skewEv model.InfluencerFeedEvent
	require.NoError(t, model.DB.Where("user_id = ? AND event_id = ?", 3, "ev_skew_past").First(&skewEv).Error)
	assert.GreaterOrEqual(t, skewEv.CreatedAt, time.Now().Unix()-influencerEventMaxPastSkewSec-5)

	optOutEv := map[string]any{
		"session_id": "ses_opt",
		"events": []map[string]any{
			{"event_id": "ev_opt_1", "event_type": "template_open", "ts_ms": nowMs, "template_id": "tpl_01", "tags": []string{"pure_desire"}},
		},
	}
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 4, optOutEv, map[string]string{"X-Telemetry-Opt-Out": "1"}).Code)
	var optCount int64
	require.NoError(t, model.DB.Model(&model.InfluencerFeedEvent{}).Where("event_id = ?", "ev_opt_1").Count(&optCount).Error)
	assert.Equal(t, int64(0), optCount)

	// TC-M4-06: Authenticated attribution + remake_submit idempotency + cross-user hijacking blocked.
	recUser3 := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20", 3, nil, nil)
	var user3Env feedRespEnvelope
	require.NoError(t, common.Unmarshal(recUser3.Body.Bytes(), &user3Env))
	recordInfluencerRemakeSubmitAttribution(ctx, 3, user3Env.Data.RecTraceID, user3Env.Data.Items[0].ID, "task_remake_01", "")
	recordInfluencerRemakeSubmitAttribution(ctx, 3, user3Env.Data.RecTraceID, user3Env.Data.Items[0].ID, "task_remake_01", "")
	var remEv model.InfluencerFeedEvent
	require.NoError(t, model.DB.Where("user_id = ? AND event_id = ?", 3, "remake_task_remake_01").First(&remEv).Error)
	assert.Equal(t, user3Env.Data.Items[0].SourceChannel, remEv.SourceChannel)
	p3Rem, err := model.GetOrInitInfluencerUserProfile(ctx, 3)
	require.NoError(t, err)
	assert.Equal(t, 1, p3Rem.TotalRemakeSubmits, "duplicate taskID must not double-increment remake submits")

	// Cross-user spoofed rec_trace_id resolves to empty source_channel.
	recordInfluencerRemakeSubmitAttribution(ctx, 9, user3Env.Data.RecTraceID, user3Env.Data.Items[0].ID, "task_spoof_9", "")
	var spoofEv model.InfluencerFeedEvent
	require.NoError(t, model.DB.Where("user_id = ? AND event_id = ?", 9, "remake_task_spoof_9").First(&spoofEv).Error)
	assert.Empty(t, spoofEv.SourceChannel)

	// Mismatched or empty templateID must NOT fall back to an unrelated template on the same trace.
	recordInfluencerRemakeSubmitAttribution(ctx, 3, user3Env.Data.RecTraceID, "tpl_unrelated_missing", "task_mismatch_3", "")
	var mismatchAttrEv model.InfluencerFeedEvent
	require.NoError(t, model.DB.Where("user_id = ? AND event_id = ?", 3, "remake_task_mismatch_3").First(&mismatchAttrEv).Error)
	assert.Empty(t, mismatchAttrEv.SourceChannel)
	recordInfluencerRemakeSubmitAttribution(ctx, 3, user3Env.Data.RecTraceID, "", "task_empty_tpl_3", "")
	var emptyTplEv model.InfluencerFeedEvent
	require.NoError(t, model.DB.Where("user_id = ? AND event_id = ?", 3, "remake_task_empty_tpl_3").First(&emptyTplEv).Error)
	assert.Empty(t, emptyTplEv.SourceChannel)

	// PostInfluencerCLIVideo rejects oversized rec_trace_id (> 64 bytes) with HTTP 400.
	badTraceResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/videos", 3, map[string]any{
		"request_id":   "req_trace_too_long_01",
		"mode":         "motion",
		"video_url":    "https://files.example.com/tpl_01.mp4",
		"rec_trace_id": strings.Repeat("x", 65),
	}, nil)
	assert.Equal(t, http.StatusBadRequest, badTraceResp.Code)

	// TC-M4-08 & TC-M4-11: Editorial slots stay out of organic pools, never occupy index 0, max 2/page, exit after 2 unclicked, and dedupe impressions per trace.
	for _, eid := range []string{"tpl_01", "tpl_02", "tpl_03", "tpl_04"} {
		require.NoError(t, model.UpsertInfluencerEditorialCampaign(ctx, &model.InfluencerEditorialCampaign{
			CampaignID: "c_" + eid, Surface: "app", TemplateID: eid, Title: eid, Priority: 100, Status: "active",
		}))
	}
	recEd := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20", 10, nil, nil)
	var edEnv feedRespEnvelope
	require.NoError(t, common.Unmarshal(recEd.Body.Bytes(), &edEnv))
	assert.NotEqual(t, influencer.SourceChannelEditorial, edEnv.Data.Items[0].SourceChannel)
	edCount := 0
	var shownEdIDs []string
	for _, it := range edEnv.Data.Items {
		if it.SourceChannel == influencer.SourceChannelEditorial {
			edCount++
			shownEdIDs = append(shownEdIDs, it.ID)
		}
	}
	require.Greater(t, edCount, 0, "editorial slots must actually be served when campaigns are active")
	require.LessOrEqual(t, edCount, 2)

	// Concurrent impressions with distinct event_ids on the same (user, trace, template) must increment impressions_total strictly once.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 10, map[string]any{
				"session_id": "ses_ed_race",
				"events": []map[string]any{
					{
						"event_id": fmt.Sprintf("ed_race_%d", idx), "event_type": "template_impression",
						"ts_ms": nowMs, "template_id": shownEdIDs[0], "rec_trace_id": edEnv.Data.RecTraceID,
					},
				},
			}, nil)
			codes[idx] = rec.Code
		}(i)
	}
	wg.Wait()
	assert.Equal(t, http.StatusNoContent, codes[0])
	assert.Equal(t, http.StatusNoContent, codes[1])
	var campCheck model.InfluencerEditorialCampaign
	require.NoError(t, model.DB.Where("campaign_id = ?", "c_"+shownEdIDs[0]).First(&campCheck).Error)
	assert.Equal(t, int64(1), campCheck.ImpressionsTotal)

	// Submitting 5 more impressions for the same (user, trace, template) keeps impressions_total at 1.
	edSpam := make([]map[string]any, 0, 5)
	for i := range 5 {
		edSpam = append(edSpam, map[string]any{
			"event_id": fmt.Sprintf("ed_spam_%d", i), "event_type": "template_impression",
			"ts_ms": nowMs, "template_id": shownEdIDs[0], "rec_trace_id": edEnv.Data.RecTraceID,
		})
	}
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 10, map[string]any{"session_id": "ses_ed", "events": edSpam}, nil).Code)
	require.NoError(t, model.DB.Where("campaign_id = ?", "c_"+shownEdIDs[0]).First(&campCheck).Error)
	assert.Equal(t, int64(1), campCheck.ImpressionsTotal)

	// template_open on an editorial item resets unclicked_count via POST /events/batch without nested SQLite locking.
	require.NoError(t, model.RecordEditorialExposureEvent(ctx, 10, "app", shownEdIDs[0], false))
	require.NoError(t, model.RecordEditorialExposureEvent(ctx, 10, "app", shownEdIDs[0], false))
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 10, map[string]any{
		"session_id": "ses_ed_click",
		"events": []map[string]any{
			{"event_id": "ed_open_reset_1", "event_type": "template_open", "ts_ms": nowMs, "template_id": shownEdIDs[0], "rec_trace_id": edEnv.Data.RecTraceID},
		},
	}, nil).Code)
	var expAfterClick model.InfluencerEditorialExposure
	require.NoError(t, model.DB.Where("user_id = ? AND surface = ? AND template_id = ?", 10, "app", shownEdIDs[0]).First(&expAfterClick).Error)
	assert.Equal(t, 0, expAfterClick.UnclickedCount)

	for _, eid := range shownEdIDs {
		require.NoError(t, model.RecordEditorialExposureEvent(ctx, 10, "app", eid, false))
		require.NoError(t, model.RecordEditorialExposureEvent(ctx, 10, "app", eid, false))
	}
	recEdAfter := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20", 10, nil, nil)
	var edEnvAfter feedRespEnvelope
	require.NoError(t, common.Unmarshal(recEdAfter.Body.Bytes(), &edEnvAfter))
	for _, it := range edEnvAfter.Data.Items {
		assert.NotContains(t, shownEdIDs, it.ID, "exhausted editorial item must exit both editorial and organic pools")
	}

	// Simultaneous PoolStageColdStart + IsEditorial template must stay strictly SourceChannelEditorial, never index 0, never pushback/latest, capped <= 2.
	coldEdCandidates := make([]influencer.FeedCandidate, 0, 20)
	for i := range 16 {
		coldEdCandidates = append(coldEdCandidates, influencer.FeedCandidate{
			ID: fmt.Sprintf("org_%02d", i), Category: "guofeng", AestheticStyles: []string{"cool_guofeng"}, ActionTypes: []string{"slow_lookback"},
			IsFemaleSolo: true, PoolStage: influencer.PoolStageActive, BayesianCVR: 0.05, CreatedAt: time.Now().Unix() - int64(i*60),
		})
	}
	for i := range 3 {
		coldEdCandidates = append(coldEdCandidates, influencer.FeedCandidate{
			ID: fmt.Sprintf("cold_ed_%d", i), Category: "kpop", AestheticStyles: []string{"kpop_idol"}, ActionTypes: []string{"kpop_beat"},
			IsFemaleSolo: true, PoolStage: influencer.PoolStageColdStart, ColdStartScopeType: influencer.ColdStartScopeGlobal,
			IsEditorial: true, EditorialPriority: 100 - i, BayesianCVR: 0.03, CreatedAt: time.Now().Unix(),
		})
	}
	coldEdRes := influencer.AssembleExploreFeedPage(influencer.FeedAssemblyInput{
		UserID: 55, Category: influencer.FeedCategoryRecommended, PageSize: 20,
		Candidates: coldEdCandidates, PendingPushbackIDs: []string{"cold_ed_0"},
		EditorialMaxPerPage: 2, EditorialMatureTargetPct: 10, Now: time.Now(),
	})
	require.NotEmpty(t, coldEdRes.Items)
	assert.NotEqual(t, influencer.SourceChannelEditorial, coldEdRes.Items[0].SourceChannel)
	assert.False(t, strings.HasPrefix(coldEdRes.Items[0].Candidate.ID, "cold_ed_"))
	coldEdServed := 0
	for _, entry := range coldEdRes.Items {
		if strings.HasPrefix(entry.Candidate.ID, "cold_ed_") {
			assert.Equal(t, influencer.SourceChannelEditorial, entry.SourceChannel)
			coldEdServed++
		}
	}
	assert.LessOrEqual(t, coldEdServed, 2)
	assert.Empty(t, coldEdRes.ConsumedPushbackIDs)

	// Pause all campaigns -> zero editorial items, full page preserved.
	require.NoError(t, model.DB.Model(&model.InfluencerEditorialCampaign{}).Where("surface = ?", "app").Update("status", "paused").Error)
	recNoEd := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20", 11, nil, nil)
	var noEdEnv feedRespEnvelope
	require.NoError(t, common.Unmarshal(recNoEd.Body.Bytes(), &noEdEnv))
	assert.Len(t, noEdEnv.Data.Items, 20)
	for _, it := range noEdEnv.Data.Items {
		assert.NotEqual(t, influencer.SourceChannelEditorial, it.SourceChannel)
	}

	// TC-M4-09 & TC-M4-10: Personalization differentiation + 4-card diversity + <= 1 same source creator per page.
	require.NoError(t, model.DB.Model(&model.InfluencerTemplateFeature{}).
		Where("template_id IN ?", []string{"tpl_01", "tpl_07", "tpl_13", "tpl_19", "tpl_25"}).
		Update("source_creator_key", "social:creator_same").Error)
	recA := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20", 1, nil, nil)
	var envA feedRespEnvelope
	require.NoError(t, common.Unmarshal(recA.Body.Bytes(), &envA))
	sameCreatorCount := 0
	guofengTop10 := 0
	for i, it := range envA.Data.Items {
		if i < 10 && it.AestheticStyle == "cool_guofeng" {
			guofengTop10++
		}
		if it.ID == "tpl_01" || it.ID == "tpl_07" || it.ID == "tpl_13" || it.ID == "tpl_19" || it.ID == "tpl_25" {
			sameCreatorCount++
		}
	}
	assert.LessOrEqual(t, sameCreatorCount, 1)
	assert.GreaterOrEqual(t, guofengTop10, 1)

	// TC-M4-12: Server-side S_identity_fit differentiation without query params.
	require.NoError(t, model.SaveInfluencerUserProfile(ctx, &model.InfluencerUserProfile{UserID: 20, BodyPresetID: "female_158_petite", OnboardingStatus: "completed"}))
	require.NoError(t, model.SaveInfluencerUserProfile(ctx, &model.InfluencerUserProfile{UserID: 21, BodyPresetID: "female_175_tall", OnboardingStatus: "completed"}))
	require.NoError(t, model.DB.Create(&model.Task{TaskID: "task_mv_21", UserId: 21, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess, Properties: model.Properties{Input: `{"kind":"multiview"}`}}).Error)
	assert.Equal(t, influencer.IdentityKindModule, inferUserIdentityKind(ctx, 21))
	assert.Equal(t, influencer.IdentityKindNone, inferUserIdentityKind(ctx, 20))
	assert.Greater(t,
		influencer.ComputeIdentityFitScore(influencer.IdentityFitInput{BodyPresetID: "female_175_tall", IdentityKind: influencer.IdentityKindModule, Framing: "full_body", MotionIntensity: "high", RemakeFeasibility: 0.78}),
		influencer.ComputeIdentityFitScore(influencer.IdentityFitInput{BodyPresetID: "female_158_petite", IdentityKind: influencer.IdentityKindSinglePhoto, Framing: "full_body", MotionIntensity: "high", RemakeFeasibility: 0.72}),
	)
	assert.Equal(t, 0.5, influencer.ComputeIdentityFitScore(influencer.IdentityFitInput{}))

	// TC-M4-13: Dislike blocks template for 30 days.
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 1, map[string]any{
		"session_id": "ses_dislike",
		"events": []map[string]any{
			{"event_id": "ev_dislike_1", "event_type": "dislike_template", "ts_ms": nowMs, "template_id": "tpl_02"},
		},
	}, nil).Code)
	recAfterDislike := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20", 1, nil, nil)
	var afterDislikeEnv feedRespEnvelope
	require.NoError(t, common.Unmarshal(recAfterDislike.Body.Bytes(), &afterDislikeEnv))
	for _, it := range afterDislikeEnv.Data.Items {
		assert.NotEqual(t, "tpl_02", it.ID)
	}

	// TC-M4-15: Targeted cold-start isolation + one-time Top 6 pushback consumption without wiping decay UpdatedAt.
	require.NoError(t, model.DB.Model(&model.InfluencerTemplateFeature{}).Where("template_id = ?", "tpl_36").Updates(map[string]any{
		"pool_stage":                   influencer.PoolStageColdStart,
		"cold_start_scope_type":        influencer.ColdStartScopeNarrowTag,
		"cold_start_target_users_json": `[30]`,
		"cold_start_target_tags_json":  `["cool_guofeng"]`,
		"cold_start_started_at":        time.Now().Unix(),
	}).Error)
	require.NoError(t, model.SaveInfluencerUserProfile(ctx, &model.InfluencerUserProfile{UserID: 31, OnboardingStatus: "completed", OnboardingTagsJSON: `["kpop_idol"]`}))
	recMismatch := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=40", 31, nil, nil)
	var mismatchEnv feedRespEnvelope
	require.NoError(t, common.Unmarshal(recMismatch.Body.Bytes(), &mismatchEnv))
	for _, it := range mismatchEnv.Data.Items {
		assert.NotEqual(t, "tpl_36", it.ID)
	}
	oldTS := time.Now().Unix() - 4*86400
	require.NoError(t, model.DB.Create(&model.InfluencerUserProfile{
		UserID: 30, OnboardingStatus: "completed", OnboardingTagsJSON: "[]",
		ShortTagWeightsJSON: `{"cool_guofeng":5}`, LongTagWeightsJSON: "{}", ImportTagBoostJSON: "{}",
		StylingPrefTagsJSON: "[]", DislikedTemplatesJSON: "{}", DislikedTagsJSON: "{}",
		PendingPushbackJSON: `["tpl_36"]`, UpdatedAt: oldTS,
	}).Error)
	recTrigger := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20", 30, nil, nil)
	var triggerEnv feedRespEnvelope
	require.NoError(t, common.Unmarshal(recTrigger.Body.Bytes(), &triggerEnv))
	foundTop6 := false
	for i := range min(6, len(triggerEnv.Data.Items)) {
		if triggerEnv.Data.Items[i].ID == "tpl_36" {
			foundTop6 = true
		}
	}
	assert.True(t, foundTop6, "target user must see pending pushback item in Top 6")
	p30, err := model.GetOrInitInfluencerUserProfile(ctx, 30)
	require.NoError(t, err)
	assert.Empty(t, model.DecodeStringSliceJSON(p30.PendingPushbackJSON))
	assert.Equal(t, oldTS, p30.UpdatedAt, "consuming pushback must not reset UpdatedAt")

	// Editorial time-window validation (400), length validation (400), and cross-surface conflict (409).
	assert.Equal(t, http.StatusBadRequest, recJSONReq(t, engine, http.MethodPut, "/api/influencer/admin/explore/app/editorial", 0, map[string]any{
		"campaign_id": "camp_bad_window", "template_id": "tpl_01", "start_at": 2000, "end_at": 1000,
	}, nil).Code)
	assert.Equal(t, http.StatusBadRequest, recJSONReq(t, engine, http.MethodPut, "/api/influencer/admin/explore/app/editorial", 0, map[string]any{
		"campaign_id": strings.Repeat("c", 65), "template_id": "tpl_01",
	}, nil).Code)
	assert.Equal(t, http.StatusConflict, recJSONReq(t, engine, http.MethodPut, "/api/influencer/admin/explore/web/editorial", 0, map[string]any{
		"campaign_id": "c_tpl_01", "template_id": "tpl_01",
	}, nil).Code)

	// Double-track decay runs before applying new event deltas after a 10-day gap.
	nowSec := time.Now().Unix()
	require.NoError(t, model.DB.Create(&model.InfluencerUserProfile{
		UserID: 42, OnboardingStatus: influencer.OnboardingStatusCompleted,
		OnboardingTagsJSON: "[]", ShortTagWeightsJSON: `{"cool_guofeng":10}`, LongTagWeightsJSON: `{"cool_guofeng":10}`,
		ImportTagBoostJSON: "{}", StylingPrefTagsJSON: "[]", DislikedTemplatesJSON: "{}",
		DislikedTagsJSON: "{}", PendingPushbackJSON: "[]", UpdatedAt: nowSec - 10*86400,
	}).Error)
	assert.Equal(t, http.StatusNoContent, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 42, map[string]any{
		"session_id": "ses_decay",
		"events": []map[string]any{
			{"event_id": "ev_decay_1", "event_type": "preview_complete", "ts_ms": nowSec * 1000, "template_id": "tpl_01", "tags": []string{"cool_guofeng"}},
		},
	}, nil).Code)
	p42, err := model.GetOrInitInfluencerUserProfile(ctx, 42)
	require.NoError(t, err)
	short42 := model.DecodeFloatMapJSON(p42.ShortTagWeightsJSON)["cool_guofeng"]
	long42 := model.DecodeFloatMapJSON(p42.LongTagWeightsJSON)["cool_guofeng"]
	assert.Less(t, short42, 4.0)
	assert.Greater(t, long42, short42)

	// TC-M4-14: Small-pool fallback runs last because setupInfluencerRecTestEnv swaps the global DB.
	smallEngine, _ := setupInfluencerRecTestEnv(t, makeRecCatalogItems(6))
	recSmall := recJSONReq(t, smallEngine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=recommended&page_size=20", 1, nil, nil)
	require.Equal(t, http.StatusOK, recSmall.Code)
	var smallEnv feedRespEnvelope
	require.NoError(t, common.Unmarshal(recSmall.Body.Bytes(), &smallEnv))
	assert.Len(t, smallEnv.Data.Items, 6)
	assert.False(t, smallEnv.Data.HasMore)
	assert.Nil(t, smallEnv.Data.NextCursor)
}

func TestInfluencerExploreFeedExposesExpandedCategories(t *testing.T) {
	baseItems := []InfluencerExploreItem{
		{ID: "tpl_gesture", Title: "Gesture", Mode: "motion", VideoURL: "https://files.example.com/g.mp4", ThumbPath: "https://files.example.com/g.webp", DurationSec: 10, Category: "gesture"},
		{ID: "tpl_kpop", Title: "Kpop", Mode: "motion", VideoURL: "https://files.example.com/k.mp4", ThumbPath: "https://files.example.com/k.webp", DurationSec: 12, Category: "kpop"},
		{ID: "tpl_guofeng", Title: "Guofeng", Mode: "motion", VideoURL: "https://files.example.com/f.mp4", ThumbPath: "https://files.example.com/f.webp", DurationSec: 11, Category: "guofeng"},
		{ID: "tpl_jazz", Title: "Jazz", Mode: "motion", VideoURL: "https://files.example.com/j.mp4", ThumbPath: "https://files.example.com/j.webp", DurationSec: 13, Category: "jazz"},
		{ID: "tpl_texture", Title: "Texture", Mode: "motion", VideoURL: "https://files.example.com/t.mp4", ThumbPath: "https://files.example.com/t.webp", DurationSec: 10, Category: "质感穿搭"},
		{ID: "tpl_makeup", Title: "Makeup", Mode: "motion", VideoURL: "https://files.example.com/m.mp4", ThumbPath: "https://files.example.com/m.webp", DurationSec: 9, Category: "妆造美学"},
		{ID: "tpl_candid", Title: "Candid", Mode: "motion", VideoURL: "https://files.example.com/c.mp4", ThumbPath: "https://files.example.com/c.webp", DurationSec: 11, Category: "生活随拍"},
	}

	t.Run("exposes expanded categories in order and omits absent legacy categories", func(t *testing.T) {
		engine, _ := setupInfluencerRecTestEnv(t, baseItems)
		rec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app", 0, nil, nil)
		require.Equal(t, http.StatusOK, rec.Code)

		var env feedRespEnvelope
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &env))
		assert.Equal(t, []feedCategoryResp{
			{ID: "recommended", Label: "推荐"},
			{ID: "gesture", Label: "手势舞"},
			{ID: "kpop", Label: "女团"},
			{ID: "guofeng", Label: "国风"},
			{ID: "jazz", Label: "爵士"},
			{ID: "质感穿搭", Label: "质感穿搭"},
			{ID: "妆造美学", Label: "妆造美学"},
			{ID: "生活随拍", Label: "生活随拍"},
		}, env.Data.Categories)
	})

	t.Run("filters each expanded category and applies default action and aesthetic", func(t *testing.T) {
		engine, _ := setupInfluencerRecTestEnv(t, baseItems)
		cases := []struct {
			category      string
			wantAction    string
			wantAesthetic string
			wantUseCases  []string
		}{
			{category: "质感穿搭", wantAction: "street_walk", wantAesthetic: "quiet_luxury", wantUseCases: []string{"outfit_testing", "viral_transform"}},
			{category: "妆造美学", wantAction: "makeup_closeup", wantAesthetic: "old_money_gala", wantUseCases: []string{"viral_transform"}},
			{category: "生活随拍", wantAction: "daily_candid", wantAesthetic: "everyday_natural", wantUseCases: []string{"viral_transform"}},
		}
		for _, tc := range cases {
			t.Run(tc.category, func(t *testing.T) {
				rec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category="+url.QueryEscape(tc.category), 0, nil, nil)
				require.Equal(t, http.StatusOK, rec.Code)

				var env feedRespEnvelope
				require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &env))
				require.Len(t, env.Data.Items, 1)
				assert.Equal(t, tc.category, env.Data.Items[0].Category)
				assert.Equal(t, tc.wantAction, env.Data.Items[0].ActionType)
				assert.Equal(t, tc.wantAesthetic, env.Data.Items[0].AestheticStyle)
				assert.Equal(t, tc.wantUseCases, env.Data.Items[0].UseCases)
			})
		}
	})

	t.Run("omits 生活随拍 pill when no templates exist for it", func(t *testing.T) {
		withoutCandid := baseItems[:len(baseItems)-1]
		engine, _ := setupInfluencerRecTestEnv(t, withoutCandid)
		rec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app", 0, nil, nil)
		require.Equal(t, http.StatusOK, rec.Code)

		var env feedRespEnvelope
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &env))
		assert.NotContains(t, env.Data.Categories, feedCategoryResp{ID: "生活随拍", Label: "生活随拍"})
		assert.Contains(t, env.Data.Categories, feedCategoryResp{ID: "质感穿搭", Label: "质感穿搭"})
		assert.Contains(t, env.Data.Categories, feedCategoryResp{ID: "妆造美学", Label: "妆造美学"})
	})

	t.Run("normalizes legacy vibe_transform and ootd categories on read", func(t *testing.T) {
		legacyItems := []InfluencerExploreItem{
			{ID: "leg_vibe", Title: "Vibe", Mode: "motion", VideoURL: "https://files.example.com/v.mp4", ThumbPath: "https://files.example.com/v.webp", DurationSec: 12, Category: "vibe_transform", Tags: []string{"slow_lookback"}},
			{ID: "leg_beat", Title: "Beat", Mode: "motion", VideoURL: "https://files.example.com/b.mp4", ThumbPath: "https://files.example.com/b.webp", DurationSec: 12, Category: "vibe_transform", Tags: []string{"outfit_transition"}},
			{ID: "leg_ootd", Title: "OOTD", Mode: "motion", VideoURL: "https://files.example.com/o.mp4", ThumbPath: "https://files.example.com/o.webp", DurationSec: 12, Category: "ootd", Tags: []string{"street_walk"}},
		}
		engine, _ := setupInfluencerRecTestEnv(t, legacyItems)
		rec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app&category=ootd", 0, nil, nil)
		require.Equal(t, http.StatusOK, rec.Code)
		var env feedRespEnvelope
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &env))
		assert.Contains(t, env.Data.Categories, feedCategoryResp{ID: "氛围感", Label: "氛围感"})
		assert.Contains(t, env.Data.Categories, feedCategoryResp{ID: "变装卡点", Label: "变装卡点"})
		assert.Contains(t, env.Data.Categories, feedCategoryResp{ID: "质感穿搭", Label: "质感穿搭"})
		require.Len(t, env.Data.Items, 1)
		assert.Equal(t, "leg_ootd", env.Data.Items[0].ID)
		assert.Equal(t, "质感穿搭", env.Data.Items[0].Category)
	})
}

func TestInfluencerOnboardingJevScreenshotAndDecayingPriors(t *testing.T) {
	t.Run("taxonomy normalization, decay, and non-decaying framing fit", func(t *testing.T) {
		assert.Equal(t, "chat_beauty_streamer", influencer.NormalizeCreatorTrack("CHAT_BEAUTY_STREAMER"))
		assert.Equal(t, "", influencer.NormalizeCreatorTrack("unknown_track"))
		assert.Equal(t, "live_streamer", influencer.ToGatewayCreatorRole("talent_streamer"))
		assert.Equal(t, "live_streamer", influencer.ToGatewayCreatorRole("chat_beauty_streamer"))
		assert.Equal(t, "live_streamer", influencer.ToGatewayCreatorRole("group_streamer"))
		assert.Equal(t, "fashion_commerce", influencer.ToGatewayCreatorRole("commerce_streamer"))
		assert.Equal(t, "beauty_blogger", influencer.ToGatewayCreatorRole("short_video_creator"))
		assert.Equal(t, "mcn_operator", influencer.ToGatewayCreatorRole("mcn_operator"))
		assert.Equal(t, "half_body", influencer.NormalizeTemplateFraming("half_body"))
		assert.Equal(t, "", influencer.NormalizeTemplateFraming("aerial"))
		assert.Equal(t, []string{"pure_desire", "cool_guofeng"}, influencer.NormalizeInferredStyleTags([]string{"pure_desire", "male", "pure_desire", "cool_guofeng", "kpop_idol"}))
		assert.Equal(t, 1.0, influencer.ComputeOnboardingPriorDecay(0))
		assert.InDelta(t, 1.0/1.65, influencer.ComputeOnboardingPriorDecay(1), 1e-6)
		assert.Less(t, influencer.ComputeOnboardingPriorDecay(4), influencer.ComputeOnboardingPriorDecay(1))

		exact := influencer.ComputeIdentityFitScore(influencer.IdentityFitInput{DetectedFraming: "half_body", Framing: "half_body"})
		adjacent := influencer.ComputeIdentityFitScore(influencer.IdentityFitInput{DetectedFraming: "half_body", Framing: "closeup"})
		mismatch := influencer.ComputeIdentityFitScore(influencer.IdentityFitInput{DetectedFraming: "closeup", Framing: "full_body"})
		assert.Greater(t, exact, adjacent)
		assert.Greater(t, adjacent, mismatch)

		cand := influencer.FeedCandidate{ID: "c1", AestheticStyles: []string{"pure_desire"}, Framing: "half_body", CreatedAt: time.Now().Unix()}
		scoreCold := influencer.ComputeRankScore(cand, influencer.FeedAssemblyInput{InferredStyleTags: []string{"pure_desire"}, ActiveInteractions30d: 0, Now: time.Now()}, nil, nil)
		scoreWarm := influencer.ComputeRankScore(cand, influencer.FeedAssemblyInput{InferredStyleTags: []string{"pure_desire"}, ActiveInteractions30d: 10, Now: time.Now()}, nil, nil)
		assert.Greater(t, scoreCold, scoreWarm)
	})

	t.Run("preferences preserve inferred tags separately and expose framing on feed", func(t *testing.T) {
		items := []InfluencerExploreItem{
			{ID: "tpl_half", Title: "Half", Mode: "motion", VideoURL: "https://files.example.com/h.mp4", ThumbPath: "https://files.example.com/h.webp", DurationSec: 10, Category: "gesture", Tags: []string{"pure_desire", "half_body"}},
			{ID: "tpl_full", Title: "Full", Mode: "motion", VideoURL: "https://files.example.com/f.mp4", ThumbPath: "https://files.example.com/f.webp", DurationSec: 12, Category: "kpop", Tags: []string{"kpop_idol", "full_body"}},
		}
		engine, _ := setupInfluencerRecTestEnv(t, items)

		putResp := recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/profile/preferences", 42, map[string]any{
			"creator_track":       "chat_beauty_streamer",
			"style_tags":          []string{},
			"inferred_style_tags": []string{"pure_desire", "invalid_tag"},
			"detected_framing":    "half_body",
			"onboarding_status":   "completed",
		}, nil)
		require.Equal(t, http.StatusOK, putResp.Code)
		var prefEnv struct {
			Success bool                     `json:"success"`
			Data    influencerPreferencesDTO `json:"data"`
		}
		require.NoError(t, common.Unmarshal(putResp.Body.Bytes(), &prefEnv))
		assert.True(t, prefEnv.Success)
		require.NotNil(t, prefEnv.Data.CreatorRole)
		assert.Equal(t, "live_streamer", *prefEnv.Data.CreatorRole)
		require.NotNil(t, prefEnv.Data.CreatorTrack)
		assert.Equal(t, "chat_beauty_streamer", *prefEnv.Data.CreatorTrack)
		assert.Empty(t, prefEnv.Data.StyleTags, "inferred tags must never be promoted into style_tags")
		assert.Equal(t, []string{"pure_desire"}, prefEnv.Data.InferredStyleTags)
		require.NotNil(t, prefEnv.Data.DetectedFraming)
		assert.Equal(t, "half_body", *prefEnv.Data.DetectedFraming)

		// Legacy client omitting inferred_style_tags and detected_framing must preserve them.
		legacyPut := recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/profile/preferences", 42, map[string]any{
			"creator_role":      "live_streamer",
			"style_tags":        []string{},
			"onboarding_status": "completed",
		}, nil)
		require.Equal(t, http.StatusOK, legacyPut.Code)
		getResp := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/profile/preferences", 42, nil, nil)
		require.Equal(t, http.StatusOK, getResp.Code)
		require.NoError(t, common.Unmarshal(getResp.Body.Bytes(), &prefEnv))
		assert.Equal(t, []string{"pure_desire"}, prefEnv.Data.InferredStyleTags)
		require.NotNil(t, prefEnv.Data.DetectedFraming)
		assert.Equal(t, "half_body", *prefEnv.Data.DetectedFraming)
		require.NotNil(t, prefEnv.Data.CreatorTrack)
		assert.Equal(t, "chat_beauty_streamer", *prefEnv.Data.CreatorTrack)

		feedResp := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=app", 42, nil, nil)
		require.Equal(t, http.StatusOK, feedResp.Code)
		var feedEnv feedRespEnvelope
		require.NoError(t, common.Unmarshal(feedResp.Body.Bytes(), &feedEnv))
		require.Len(t, feedEnv.Data.Items, 2)
		assert.Equal(t, "tpl_half", feedEnv.Data.Items[0].ID)
		assert.Equal(t, "half_body", feedEnv.Data.Items[0].Framing)

		// Switching creator_role without creator_track clears incompatible stale creator_track.
		switchRolePut := recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/profile/preferences", 42, map[string]any{
			"creator_role":      "beauty_blogger",
			"style_tags":        []string{},
			"onboarding_status": "completed",
		}, nil)
		require.Equal(t, http.StatusOK, switchRolePut.Code)
		var switchEnv struct {
			Success bool                     `json:"success"`
			Data    influencerPreferencesDTO `json:"data"`
		}
		require.NoError(t, common.Unmarshal(switchRolePut.Body.Bytes(), &switchEnv))
		require.NotNil(t, switchEnv.Data.CreatorRole)
		assert.Equal(t, "beauty_blogger", *switchEnv.Data.CreatorRole)
		assert.Nil(t, switchEnv.Data.CreatorTrack)
		assert.Equal(t, []string{"pure_desire"}, switchEnv.Data.InferredStyleTags)
		require.NotNil(t, switchEnv.Data.DetectedFraming)
		assert.Equal(t, "half_body", *switchEnv.Data.DetectedFraming)

		// Clearing creator_role to null without creator_track clears both while preserving inferred priors.
		clearRolePut := recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/profile/preferences", 42, map[string]any{
			"creator_role":      nil,
			"style_tags":        []string{},
			"onboarding_status": "completed",
		}, nil)
		require.Equal(t, http.StatusOK, clearRolePut.Code)
		var clearEnv struct {
			Success bool                     `json:"success"`
			Data    influencerPreferencesDTO `json:"data"`
		}
		require.NoError(t, common.Unmarshal(clearRolePut.Body.Bytes(), &clearEnv))
		assert.Nil(t, clearEnv.Data.CreatorRole)
		assert.Nil(t, clearEnv.Data.CreatorTrack)
		assert.Equal(t, []string{"pure_desire"}, clearEnv.Data.InferredStyleTags)
		require.NotNil(t, clearEnv.Data.DetectedFraming)
		assert.Equal(t, "half_body", *clearEnv.Data.DetectedFraming)
	})

	t.Run("analyze-screenshot validates SSRF, calls Jev /v1/systemone, and handles unusable or 503 states", func(t *testing.T) {
		engine, _ := setupInfluencerRecTestEnv(t, makeRecCatalogItems(2))
		emptyResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 7, map[string]any{"image_url": ""}, nil)
		assert.Equal(t, http.StatusBadRequest, emptyResp.Code)
		ssrfResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 7, map[string]any{"image_url": "https://127.0.0.1/shot.jpg"}, nil)
		assert.Equal(t, http.StatusBadRequest, ssrfResp.Code)

		var gotModel, gotImagesHeader, gotAuth string
		var gotBody map[string]any
		serverMode := "ok"
		mockTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/v1/systemone", r.URL.Path)
			gotImagesHeader = r.Header.Get("TypeSafe-Danger-Zone-Images")
			gotAuth = r.Header.Get("Authorization")
			require.NoError(t, common.DecodeJson(r.Body, &gotBody))
			gotModel, _ = gotBody["model"].(string)
			w.Header().Set("Content-Type", "application/json")
			switch serverMode {
			case "unusable":
				_, _ = w.Write([]byte(`{"model":"jev-1.16.0","answers":{"usable_female_subject":{"type":"noul","noul":0.22}}}`))
			case "error":
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"detail":"upstream down"}`))
			default:
				_, _ = w.Write([]byte(`{"model":"jev-1.16.0","answers":{"usable_female_subject":{"type":"noul","noul":0.94},"framing":{"type":"choice","choice":"half_body","probabilities":{"closeup":0.12,"half_body":0.81,"full_body":0.07}},"aesthetic_style":{"type":"choice","choice":"quiet_luxury","probabilities":{"quiet_luxury":0.62,"french_chic":0.21,"pure_desire":0.09}}}}`))
			}
		}))
		defer mockTS.Close()

		t.Setenv("INFLUENCER_SCREENSHOT_ANALYZER_MODEL", "jev")
		t.Setenv("INFLUENCER_SCREENSHOT_ANALYZER_GROUP", "default")
		oldSelect := service.InfluencerScreenshotSelectChannel
		oldFetch := service.InfluencerScreenshotFetchJPEG
		t.Cleanup(func() {
			service.InfluencerScreenshotSelectChannel = oldSelect
			service.InfluencerScreenshotFetchJPEG = oldFetch
		})
		keyStr := "ts-test-key"
		mapping := `{"jev":"jev-1.16.0"}`
		base := mockTS.URL
		service.InfluencerScreenshotSelectChannel = func(group, modelName string, retry int, filters []dto.ChannelFilter) (*model.Channel, error) {
			if len(filters) > 0 {
				return nil, nil
			}
			assert.Equal(t, "default", group)
			assert.Equal(t, "jev", modelName)
			return &model.Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin, Key: keyStr, BaseURL: &base, ModelMapping: &mapping}, nil
		}
		service.InfluencerScreenshotFetchJPEG = func(ctx context.Context, rawURL string, base *http.Client, maxEdge int) ([]byte, error) {
			return []byte{0xff, 0xd8, 0xff, 0xd9}, nil
		}

		okResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 7, map[string]any{
			"image_url":     "https://cdn.example.com/live-shot.jpg",
			"creator_track": "chat_beauty_streamer",
			"creator_role":  "live_streamer",
			"surface":       "app",
		}, nil)
		require.Equal(t, http.StatusOK, okResp.Code)
		assert.Equal(t, "jev-1.16.0", gotModel)
		assert.Equal(t, "true", gotImagesHeader)
		assert.Equal(t, "Bearer ts-test-key", gotAuth)
		var okEnv struct {
			Success bool                                       `json:"success"`
			Data    service.InfluencerScreenshotAnalysisResult `json:"data"`
		}
		require.NoError(t, common.Unmarshal(okResp.Body.Bytes(), &okEnv))
		assert.True(t, okEnv.Success)
		assert.True(t, okEnv.Data.UsableFemaleSubject)
		require.NotNil(t, okEnv.Data.Framing)
		assert.Equal(t, "half_body", *okEnv.Data.Framing)
		assert.Equal(t, []string{"quiet_luxury", "french_chic"}, okEnv.Data.AestheticStyles)
		assert.Equal(t, "jev-1.16.0", okEnv.Data.Model)

		// Unusable subject fails closed with empty styles and null framing.
		serverMode = "unusable"
		unusableResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 7, map[string]any{
			"image_url": "https://cdn.example.com/blank.jpg",
			"surface":   "app",
		}, nil)
		require.Equal(t, http.StatusOK, unusableResp.Code)
		var unusableEnv struct {
			Success bool                                       `json:"success"`
			Data    service.InfluencerScreenshotAnalysisResult `json:"data"`
		}
		require.NoError(t, common.Unmarshal(unusableResp.Body.Bytes(), &unusableEnv))
		assert.False(t, unusableEnv.Data.UsableFemaleSubject)
		assert.Nil(t, unusableEnv.Data.Framing)
		assert.Empty(t, unusableEnv.Data.AestheticStyles)

		// Upstream 503 returns 503 cleanly.
		serverMode = "error"
		errResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 7, map[string]any{
			"image_url": "https://cdn.example.com/err.jpg",
			"surface":   "app",
		}, nil)
		assert.Equal(t, http.StatusServiceUnavailable, errResp.Code)
	})

	t.Run("analyze-screenshot enforces configurable per-user and global daily limits without charging failures", func(t *testing.T) {
		prevCounters := tiktokToolCounters
		tiktokToolCounters = &tiktokToolCounter{values: map[string]tiktokToolCount{}}
		t.Cleanup(func() {
			tiktokToolCounters = prevCounters
		})

		t.Setenv("INFLUENCER_SCREENSHOT_DAILY_LIMIT", "")
		t.Setenv("INFLUENCER_SCREENSHOT_GLOBAL_DAILY_LIMIT", "")
		assert.Equal(t, 5, influencerScreenshotDailyLimit())
		assert.Equal(t, 50, influencerScreenshotGlobalDailyLimit())

		engine, _ := setupInfluencerRecTestEnv(t, makeRecCatalogItems(2))
		serverMode := "error"
		mockTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if serverMode == "error" {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"detail":"upstream down"}`))
				return
			}
			_, _ = w.Write([]byte(`{"model":"jev-1.16.0","answers":{"usable_female_subject":{"type":"noul","noul":0.91},"framing":{"type":"choice","choice":"half_body","probabilities":{"closeup":0.1,"half_body":0.8,"full_body":0.1}}}}`))
		}))
		defer mockTS.Close()

		t.Setenv("INFLUENCER_SCREENSHOT_ANALYZER_MODEL", "jev")
		t.Setenv("INFLUENCER_SCREENSHOT_ANALYZER_GROUP", "default")
		t.Setenv("INFLUENCER_SCREENSHOT_DAILY_LIMIT", "2")
		t.Setenv("INFLUENCER_SCREENSHOT_GLOBAL_DAILY_LIMIT", "3")
		oldSelect := service.InfluencerScreenshotSelectChannel
		oldFetch := service.InfluencerScreenshotFetchJPEG
		t.Cleanup(func() {
			service.InfluencerScreenshotSelectChannel = oldSelect
			service.InfluencerScreenshotFetchJPEG = oldFetch
		})
		keyStr := "ts-test-key"
		mapping := `{"jev":"jev-1.16.0"}`
		base := mockTS.URL
		service.InfluencerScreenshotSelectChannel = func(group, modelName string, retry int, filters []dto.ChannelFilter) (*model.Channel, error) {
			if len(filters) > 0 {
				return nil, nil
			}
			return &model.Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin, Key: keyStr, BaseURL: &base, ModelMapping: &mapping}, nil
		}
		service.InfluencerScreenshotFetchJPEG = func(ctx context.Context, rawURL string, base *http.Client, maxEdge int) ([]byte, error) {
			return []byte{0xff, 0xd8, 0xff, 0xd9}, nil
		}

		// Validation error and upstream 503 must not consume daily allowance.
		badResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 50, map[string]any{"image_url": ""}, nil)
		assert.Equal(t, http.StatusBadRequest, badResp.Code)
		failResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 50, map[string]any{"image_url": "https://cdn.example.com/a.jpg", "surface": "app"}, nil)
		assert.Equal(t, http.StatusServiceUnavailable, failResp.Code)

		serverMode = "ok"
		assert.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 50, map[string]any{"image_url": "https://cdn.example.com/a.jpg", "surface": "app"}, nil).Code)
		assert.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 50, map[string]any{"image_url": "https://cdn.example.com/b.jpg", "surface": "app"}, nil).Code)
		userCapResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 50, map[string]any{"image_url": "https://cdn.example.com/c.jpg", "surface": "app"}, nil)
		assert.Equal(t, http.StatusTooManyRequests, userCapResp.Code)
		assert.NotEmpty(t, userCapResp.Header().Get("Retry-After"))
		assert.Contains(t, userCapResp.Body.String(), "screenshot_analysis_limit")

		// Fresh user 51 consumes the 3rd and final global slot; user 52 is blocked by global cap.
		assert.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 51, map[string]any{"image_url": "https://cdn.example.com/d.jpg", "surface": "app"}, nil).Code)
		globalCapResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/profile/analyze-screenshot", 52, map[string]any{"image_url": "https://cdn.example.com/e.jpg", "surface": "app"}, nil)
		assert.Equal(t, http.StatusTooManyRequests, globalCapResp.Code)
		assert.NotEmpty(t, globalCapResp.Header().Get("Retry-After"))
		assert.Contains(t, globalCapResp.Body.String(), "screenshot_analysis_limit")
	})
}

func TestInfluencerExploreFeedAndFavoritesSharedAcrossWebAndApp(t *testing.T) {
	items := []InfluencerExploreItem{
		{
			ID:          "shared_tpl_01",
			Title:       "共享测试模板一",
			Mode:        "motion",
			VideoURL:    "https://files.example.com/shared_tpl_01.mp4",
			ThumbPath:   "https://files.example.com/shared_tpl_01.webp",
			DurationSec: 10,
			Category:    "guofeng",
			Tags:        []string{"cool_guofeng"},
		},
		{
			ID:          "shared_tpl_02",
			Title:       "共享测试模板二",
			Mode:        "motion",
			VideoURL:    "https://files.example.com/shared_tpl_02.mp4",
			ThumbPath:   "https://files.example.com/shared_tpl_02.webp",
			DurationSec: 12,
			Category:    "kpop",
			Tags:        []string{"kpop_idol"},
		},
	}
	engine, _ := setupInfluencerRecTestEnv(t, items)
	ctx := context.Background()
	require.NoError(t, model.UpsertInfluencerEditorialCampaign(ctx, &model.InfluencerEditorialCampaign{
		CampaignID: "camp_shared_web_01",
		Surface:    "app",
		TemplateID: "shared_tpl_01",
		Title:      "Shared Editorial Campaign",
		Priority:   10,
		Status:     "active",
	}))

	// Web feed reads the shared live app pool while echoing surface=web and recording surface=web attributions.
	webFeedRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/feed?surface=web&page_size=2", 42, nil, nil)
	require.Equal(t, http.StatusOK, webFeedRec.Code, webFeedRec.Body.String())
	var webFeed struct {
		Success bool `json:"success"`
		Data    struct {
			Surface    string                  `json:"surface"`
			RecTraceID string                  `json:"rec_trace_id"`
			Items      []InfluencerExploreItem `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(webFeedRec.Body.Bytes(), &webFeed))
	assert.True(t, webFeed.Success)
	assert.Equal(t, "web", webFeed.Data.Surface)
	require.Len(t, webFeed.Data.Items, 2)
	ids := []string{webFeed.Data.Items[0].ID, webFeed.Data.Items[1].ID}
	assert.ElementsMatch(t, []string{"shared_tpl_01", "shared_tpl_02"}, ids)

	var webAttrs []model.InfluencerRecAttribution
	require.NoError(t, model.DB.Where("rec_trace_id = ? AND user_id = ?", webFeed.Data.RecTraceID, 42).Find(&webAttrs).Error)
	require.Len(t, webAttrs, 2)
	for _, attr := range webAttrs {
		assert.Equal(t, "web", attr.Surface)
	}

	// Attributed and unattributed web events both persist surface=web while aggregating into the app pool.
	nowMs := time.Now().UnixMilli()
	evResp := recJSONReq(t, engine, http.MethodPost, "/api/influencer/v1/events/batch", 42, map[string]any{
		"surface":    "web",
		"session_id": "ses_web_shared",
		"events": []map[string]any{
			{
				"event_id":     "ev_web_imp_shared_01",
				"event_type":   "template_impression",
				"ts_ms":        nowMs,
				"template_id":  "shared_tpl_01",
				"rec_trace_id": webFeed.Data.RecTraceID,
			},
			{
				"event_id":   "ev_web_cat_shared_01",
				"event_type": "category_select",
				"ts_ms":      nowMs,
				"category":   "guofeng",
				"tags":       []string{"cool_guofeng"},
			},
		},
	}, nil)
	require.Equal(t, http.StatusNoContent, evResp.Code)
	for _, evID := range []string{"ev_web_imp_shared_01", "ev_web_cat_shared_01"} {
		var row model.InfluencerFeedEvent
		require.NoError(t, model.DB.Where("user_id = ? AND event_id = ?", 42, evID).First(&row).Error)
		assert.Equal(t, "web", row.Surface)
	}

	recordInfluencerRemakeSubmitAttribution(ctx, 42, webFeed.Data.RecTraceID, "shared_tpl_01", "task_web_remake_1", "web")
	var remakeRow model.InfluencerFeedEvent
	require.NoError(t, model.DB.Where("user_id = ? AND event_id = ?", 42, "remake_task_web_remake_1").First(&remakeRow).Error)
	assert.Equal(t, "web", remakeRow.Surface)

	servedEditorial := false
	for _, item := range webFeed.Data.Items {
		if item.ID == "shared_tpl_01" && item.SourceChannel == "editorial" {
			servedEditorial = true
		}
	}
	if servedEditorial {
		var camp model.InfluencerEditorialCampaign
		require.NoError(t, model.DB.Where("campaign_id = ?", "camp_shared_web_01").First(&camp).Error)
		assert.Equal(t, int64(1), camp.ImpressionsTotal)
		assert.Equal(t, int64(1), camp.RemakeSubmitsTotal)
	}

	_, err := model.RunInfluencerRecMaintenancePass(ctx, time.Now().Unix(), model.InfluencerRecMaintenanceOptions{Surface: "app"})
	require.NoError(t, err)
	appFeatures, err := model.ListInfluencerTemplateFeatures(ctx, "app")
	require.NoError(t, err)
	require.Contains(t, appFeatures, "shared_tpl_01")
	assert.GreaterOrEqual(t, appFeatures["shared_tpl_01"].Impressions7d, int64(1))
	assert.GreaterOrEqual(t, appFeatures["shared_tpl_01"].RemakeSubmits7d, int64(1))

	// Favorite saved on app appears in web favorites, and deleting via web removes it on app.
	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodPut, "/api/influencer/v1/explore/favorites/shared_tpl_01", 42, map[string]any{"surface": "app"}, nil).Code)

	webFavRec := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/favorites?surface=web", 42, nil, nil)
	require.Equal(t, http.StatusOK, webFavRec.Code, webFavRec.Body.String())
	var favResp struct {
		Data struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(webFavRec.Body.Bytes(), &favResp))
	require.Len(t, favResp.Data.Items, 1)
	assert.Equal(t, "shared_tpl_01", favResp.Data.Items[0].ID)

	require.Equal(t, http.StatusOK, recJSONReq(t, engine, http.MethodDelete, "/api/influencer/v1/explore/favorites/shared_tpl_01?surface=web", 42, nil, nil).Code)
	appFavAfter := recJSONReq(t, engine, http.MethodGet, "/api/influencer/v1/explore/favorites?surface=app", 42, nil, nil)
	require.Equal(t, http.StatusOK, appFavAfter.Code)
	require.NoError(t, common.Unmarshal(appFavAfter.Body.Bytes(), &favResp))
	assert.Empty(t, favResp.Data.Items)
}
