package controller

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type controllerRoundTripFunc func(*http.Request) (*http.Response, error)

func (f controllerRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func setupResearchControllerFixture(t *testing.T, publicRT, upstreamRT controllerRoundTripFunc) (*gin.Engine, *model.User, string, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMain, prevLog := common.MainDatabaseType(), common.LogDatabaseType()
	prevRedis, prevMem := common.RedisEnabled, common.MemoryCacheEnabled
	prevMaster := common.IsMasterNode
	prevQuotaPerUnit := common.QuotaPerUnit
	prevLogConsume := common.LogConsumeEnabled
	prevBatchUpdate := common.BatchUpdateEnabled

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled, common.MemoryCacheEnabled = false, false
	common.IsMasterNode = false
	common.QuotaPerUnit = 500000
	common.LogConsumeEnabled = true
	common.BatchUpdateEnabled = false
	t.Setenv("LOG_SQL_DSN", "")

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.UserAccessToken{},
		&model.Option{},
		&model.AuditLog{},
		&model.Log{},
		&model.Channel{},
		&model.Ability{},
		&model.UserSubscription{},
		&model.SubscriptionPlan{},
		&model.SubscriptionPreConsumeRecord{},
	))
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	require.NoError(t, model.InitLogDB())
	require.NoError(t, i18n.Init())

	user := &model.User{
		Username:    "research_tester",
		Password:    "placeholder",
		AffCode:     "research-aff-01",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		Quota:       int(common.QuotaPerUnit), // $1.00
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)

	issuePAT := func(name string, scopes ...string) string {
		suffix, genErr := common.GenerateRandomCharsKey(43)
		require.NoError(t, genErr)
		raw := model.AccessTokenPrefix + suffix
		pat := &model.UserAccessToken{
			Name:      name,
			TokenHash: model.AccessTokenFingerprint(raw),
			TokenHint: model.AccessTokenHint(raw),
		}
		require.NoError(t, pat.SetScopes(scopes))
		require.NoError(t, model.CreateUserAccessToken(user.Id, pat, service.AccessTokenMaxPerUser))
		return raw
	}

	grantedPAT := issuePAT("research-ok", "research:read")
	deniedPAT := issuePAT("research-denied", "profile:read")

	prevFactory := researchServiceFactory
	researchServiceFactory = func() *research.Service {
		svc := research.NewService()
		svc.Config.RetryBackoff = 0
		svc.Config.UpstreamBaseURL = "https://managed.example.invalid"
		svc.Config.UpstreamAPIKey = "sk-upstream-fix-01"
		svc.Config.UpstreamUnitPriceUSD = 0.01 // 5000 quota
		svc.Cache = research.NewCaptionCache(5*time.Minute, time.Now)
		svc.PublicHTTPClient = func() *http.Client { return &http.Client{Transport: publicRT} }
		svc.UpstreamHTTPClient = func() *http.Client { return &http.Client{Transport: upstreamRT} }
		svc.ResolveUpstream = func(string) (*research.ManagedUpstream, error) {
			return &research.ManagedUpstream{
				BaseURL:      "https://managed.example.invalid",
				APIKey:       "sk-upstream-fix-01",
				AuthName:     "Authorization",
				AuthTemplate: "Bearer {api_key}",
			}, nil
		}
		svc.ResolveASRChannel = func(string, string) (string, string, int, error) {
			return "https://asr.example.invalid", "sk-asr-fix-01", 88, nil
		}
		svc.AudioClipper = func(context.Context, string, int) ([]byte, error) {
			return []byte("mp3-head-bytes"), nil
		}
		return svc
	}

	t.Cleanup(func() {
		researchServiceFactory = prevFactory
		_ = sqlDB.Close()
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
		common.RedisEnabled, common.MemoryCacheEnabled = prevRedis, prevMem
		common.IsMasterNode = prevMaster
		common.QuotaPerUnit = prevQuotaPerUnit
		common.LogConsumeEnabled = prevLogConsume
		common.BatchUpdateEnabled = prevBatchUpdate
	})

	engine := gin.New()
	group := engine.Group("/api/research/v1", middleware.UserAuth(), middleware.DisableCache())
	group.POST("/transcript", ResearchTranscript)
	group.POST("/search", ResearchSearch)
	group.POST("/channel", ResearchChannel)
	group.POST("/comments", ResearchComments)

	return engine, user, grantedPAT, deniedPAT
}

func doResearchRequest(engine *gin.Engine, path, pat, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if pat != "" {
		req.Header.Set("Authorization", "Bearer "+pat)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func TestResearchControllerScopeBillingDryRunAndRedaction(t *testing.T) {
	httpCalls := 0
	upstreamMode := "ok"
	signedCaptionURL := "https://v16m.tiktokcdn.com/cap.vtt?x-expires=1800000000&x-signature=secretSig"

	engine, user, grantedPAT, deniedPAT := setupResearchControllerFixture(
		t,
		func(r *http.Request) (*http.Response, error) {
			httpCalls++
			if r.URL.Host == "www.tiktok.com" {
				if upstreamMode == "l2_asr_ok" || upstreamMode == "l2_asr_fail" {
					return &http.Response{StatusCode: http.StatusForbidden, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader("captcha"))}, nil
				}
				html := `<html><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__" type="application/json">{"__DEFAULT_SCOPE__":{"webapp.video-detail":{"statusCode":0,"itemInfo":{"itemStruct":{"id":"7717060767236902158","video":{"subtitleInfos":[{"Format":"webvtt","LanguageCodeName":"eng-US","Url":"` + signedCaptionURL + `"}]}}}}}}</script></html>`
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader(html))}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"text/vtt"}}, Body: io.NopCloser(strings.NewReader("WEBVTT\n\n00:00.000 --> 00:02.000\nHook text\n"))}, nil
		},
		func(r *http.Request) (*http.Response, error) {
			httpCalls++
			if upstreamMode == "fail" {
				return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(strings.NewReader("bad gateway sk-upstream-leak"))}, nil
			}
			if strings.Contains(r.URL.Path, "fetch_one_video") {
				body := `{"code":200,"data":{"aweme_detail":{"aweme_id":"7717060767236902159","video":{"play_addr":{"url_list":["https://v16m-default.tiktokcdn.com/video/clip.mp4?x-signature=abc&x-expires=999"]}}}}}`
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			if strings.Contains(r.URL.Path, "/v1/audio/transcriptions") {
				if upstreamMode == "l2_asr_fail" {
					return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(strings.NewReader("asr failed"))}, nil
				}
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"language":"en","duration":10,"segments":[{"start":0,"end":2,"text":"ASR subscription hook"}]}`))}, nil
			}
			if strings.Contains(r.URL.Path, "comments") {
				body := `{"code":200,"data":{"comments":[{"comment_id":"c1","author":{"name":"Alice"},"content":"First comment","like_count":25},{"comment_id":"c2","author":{"name":"Bob"},"content":"Top comment","like_count":90}]}}`
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			if strings.Contains(r.URL.Path, "get_channel_id") {
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"code":200,"data":{"channel_id":"UCtest1234567890123456"}}`))}, nil
			}
			if strings.Contains(r.URL.Path, "get_channel_videos") {
				body := `{"code":200,"data":{"videos":[{"video_id":"v1","title":"Short Clip","author_handle":"@demo","length_seconds":120,"view_count":500},{"video_id":"v2","title":"Long Deep Dive","author_handle":"@demo","length_seconds":900,"view_count":1500}]}}`
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			body := `{"code":200,"data":{"videos":[{"video_id":"abc12345678","title":"Viral AI sk-leak-test","author_handle":"@creator","length_seconds":60,"view_count":12000}]}}`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		},
	)

	// 1. Scope enforcement: PAT without research:read is rejected.
	denied := doResearchRequest(engine, "/api/research/v1/search", deniedPAT, `{"platform":"yt","query":"ai"}`)
	assert.Equal(t, http.StatusForbidden, denied.Code)
	assert.Contains(t, denied.Body.String(), "ACCESS_TOKEN_SCOPE_DENIED")

	// 2. Dry-run makes zero HTTP calls and leaves wallet unchanged.
	beforeQuota := user.Quota
	dryRec := doResearchRequest(engine, "/api/research/v1/search", grantedPAT, `{"platform":"dy","query":"ai","dry_run":true}`)
	assert.Equal(t, http.StatusOK, dryRec.Code)
	assert.Contains(t, dryRec.Body.String(), `"dry_run":true`)
	assert.Contains(t, dryRec.Body.String(), `"estimated_max_cost_usd":0.01`)
	assert.Equal(t, 0, httpCalls)
	var u model.User
	require.NoError(t, model.DB.First(&u, user.Id).Error)
	assert.Equal(t, beforeQuota, u.Quota)

	// 3. Free L1 transcript succeeds at cost_usd=0, leaves balance untouched, and leaks no signed CDN URL.
	l1Rec := doResearchRequest(engine, "/api/research/v1/transcript", grantedPAT, `{"url":"https://www.tiktok.com/@mason.automate/video/7717060767236902158"}`)
	assert.Equal(t, http.StatusOK, l1Rec.Code)
	assert.Contains(t, l1Rec.Body.String(), `"source_tier":"web_direct"`)
	assert.Contains(t, l1Rec.Body.String(), `"cost_usd":0`)
	assert.NotContains(t, l1Rec.Body.String(), "secretSig")
	assert.NotContains(t, l1Rec.Body.String(), "tiktokcdn.com")
	require.NoError(t, model.DB.First(&u, user.Id).Error)
	assert.Equal(t, beforeQuota, u.Quota)

	// 4. Paid search deducts quota ($0.01 = 5000 quota), records consume log & user stats, and scrubs sk- secrets.
	paidRec := doResearchRequest(engine, "/api/research/v1/search", grantedPAT, `{"platform":"yt","query":"ai"}`)
	assert.Equal(t, http.StatusOK, paidRec.Code)
	assert.Contains(t, paidRec.Body.String(), `"cost_usd":0.01`)
	assert.NotContains(t, paidRec.Body.String(), "sk-leak-test")
	require.NoError(t, model.DB.First(&u, user.Id).Error)
	assert.Equal(t, beforeQuota-5000, u.Quota)
	assert.Equal(t, 5000, u.UsedQuota)
	assert.Equal(t, 1, u.RequestCount)
	var logCount int64
	require.NoError(t, model.LOG_DB.Model(&model.Log{}).Where("user_id = ? AND model_name = ?", user.Id, "youtube-search").Count(&logCount).Error)
	assert.Equal(t, int64(1), logCount)

	// 4b. Channel endpoint settles exact callsMade cost (2 * $0.01 = 10000 quota) & returns duration_split.
	chRec := doResearchRequest(engine, "/api/research/v1/channel", grantedPAT, `{"platform":"yt","handle":"@demo","limit":10}`)
	assert.Equal(t, http.StatusOK, chRec.Code)
	assert.Contains(t, chRec.Body.String(), `"duration_split"`)
	assert.Contains(t, chRec.Body.String(), `"cost_usd":0.02`)
	require.NoError(t, model.DB.First(&u, user.Id).Error)
	assert.Equal(t, beforeQuota-15000, u.Quota)

	// 4c. Comments endpoint returns target_id and top comments sorted by likes desc.
	cmtRec := doResearchRequest(engine, "/api/research/v1/comments", grantedPAT, `{"url":"https://www.youtube.com/watch?v=dQw4w9WgXcQ","top":1}`)
	assert.Equal(t, http.StatusOK, cmtRec.Code)
	assert.Contains(t, cmtRec.Body.String(), `"target_id":"dQw4w9WgXcQ"`)
	assert.Contains(t, cmtRec.Body.String(), `"Top comment"`)
	assert.NotContains(t, cmtRec.Body.String(), `"First comment"`)
	require.NoError(t, model.DB.First(&u, user.Id).Error)
	assert.Equal(t, beforeQuota-20000, u.Quota)

	// 5. Upstream failure refunds reserved quota cleanly and leaks no upstream key.
	upstreamMode = "fail"
	callsBeforeFail := httpCalls
	quotaBeforeFail := u.Quota
	failRec := doResearchRequest(engine, "/api/research/v1/search", grantedPAT, `{"platform":"yt","query":"ai"}`)
	assert.Equal(t, http.StatusServiceUnavailable, failRec.Code)
	assert.Contains(t, failRec.Body.String(), `"code":"upstream_unavailable"`)
	assert.NotContains(t, failRec.Body.String(), "sk-upstream-leak")
	assert.Greater(t, httpCalls, callsBeforeFail)
	require.Eventually(t, func() bool {
		var reloaded model.User
		if err := model.DB.First(&reloaded, user.Id).Error; err != nil {
			return false
		}
		return reloaded.Quota == quotaBeforeFail
	}, time.Second, 10*time.Millisecond)

	// 6. Insufficient balance returns HTTP 402 insufficient_balance without hitting upstream.
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).UpdateColumn("quota", 100).Error)
	callsBefore402 := httpCalls
	poorRec := doResearchRequest(engine, "/api/research/v1/search", grantedPAT, `{"platform":"yt","query":"ai"}`)
	assert.Equal(t, http.StatusPaymentRequired, poorRec.Code)
	assert.Contains(t, poorRec.Body.String(), `"code":"insufficient_balance"`)
	assert.Equal(t, callsBefore402, httpCalls)

	// 7. Subscription two-phase billing (L2 + L3 ASR) uses distinct session RequestIds even when RequestIdKey is empty.
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).UpdateColumn("setting", `{"billing_preference":"subscription_only"}`).Error)
	plan := model.SubscriptionPlan{Title: "research-sub", TotalAmount: 100000}
	require.NoError(t, model.DB.Create(&plan).Error)
	now := common.GetTimestamp()
	sub := model.UserSubscription{
		UserId:      user.Id,
		PlanId:      plan.Id,
		AmountTotal: 100000,
		Status:      "active",
		StartTime:   now - 60,
		EndTime:     now + 3600,
	}
	require.NoError(t, model.DB.Create(&sub).Error)

	upstreamMode = "l2_asr_ok"
	subOKRec := doResearchRequest(engine, "/api/research/v1/transcript", grantedPAT, `{"url":"https://www.tiktok.com/@mason.automate/video/7717060767236902159","head_sec":15,"asr_fallback":true}`)
	assert.Equal(t, http.StatusOK, subOKRec.Code, subOKRec.Body.String())
	assert.Contains(t, subOKRec.Body.String(), `"source_tier":"asr_head"`)
	require.NoError(t, model.DB.First(&sub, sub.Id).Error)
	assert.Equal(t, int64(6000), sub.AmountUsed, "L2 ($0.01=5000) + ASR 20s ($0.002=1000) must both charge subscription")

	// When ASR fails after L2 already committed, ONLY ASR is refunded while L2 stays charged.
	upstreamMode = "l2_asr_fail"
	subFailRec := doResearchRequest(engine, "/api/research/v1/transcript", grantedPAT, `{"url":"https://www.tiktok.com/@mason.automate/video/7717060767236902160","head_sec":15,"asr_fallback":true}`)
	assert.Equal(t, http.StatusServiceUnavailable, subFailRec.Code)
	assert.Contains(t, subFailRec.Body.String(), `"code":"upstream_unavailable"`)
	require.Eventually(t, func() bool {
		var reloaded model.UserSubscription
		if err := model.DB.First(&reloaded, sub.Id).Error; err != nil {
			return false
		}
		var refundedCount int64
		_ = model.DB.Model(&model.SubscriptionPreConsumeRecord{}).Where("user_id = ? AND status = ?", user.Id, "refunded").Count(&refundedCount).Error
		return reloaded.AmountUsed == 11000 && refundedCount == 1
	}, 2*time.Second, 20*time.Millisecond)
}
