package controller

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/research"
	"github.com/QuantumNous/new-api/setting"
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
	common.OptionMapRWMutex.Lock()
	prevOptionMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	common.OptionMapRWMutex.Unlock()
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
		&model.ResearchVideoImportEvent{},
		&model.ResearchVideoLink{},
		&model.AppCreditWallet{},
		&model.AppSubscription{},
		&model.AppQuotaReservation{},
		&model.AppOnboardingGrant{},
		&model.AppBenefitCounter{},
		&model.AppBillingOrder{},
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
	prevMediaClient := researchMediaHTTPClient
	researchMediaHTTPClient = func() *http.Client { return &http.Client{Transport: publicRT} }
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
		researchMediaHTTPClient = prevMediaClient
		_ = sqlDB.Close()
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
		common.RedisEnabled, common.MemoryCacheEnabled = prevRedis, prevMem
		common.IsMasterNode = prevMaster
		common.QuotaPerUnit = prevQuotaPerUnit
		common.LogConsumeEnabled = prevLogConsume
		common.BatchUpdateEnabled = prevBatchUpdate
		common.OptionMapRWMutex.Lock()
		common.OptionMap = prevOptionMap
		common.OptionMapRWMutex.Unlock()
	})

	engine := gin.New()
	group := engine.Group("/api/research/v1", middleware.UserAuth(), middleware.DisableCache())
	group.POST("/transcript", ResearchTranscript)
	group.POST("/search", ResearchSearch)
	group.POST("/channel", ResearchChannel)
	group.POST("/comments", ResearchComments)
	group.POST("/video", ResearchVideo)
	engine.GET("/api/research/v1/media", middleware.DisableCache(), ResearchMedia)
	engine.HEAD("/api/research/v1/media", middleware.DisableCache(), ResearchMedia)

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

func TestResearchVideoAndMediaController(t *testing.T) {
	const decodeKey uint64 = 817934433
	plainMP4 := make([]byte, int(research.WeChatChannelsEncryptedHeadBytes)+4096)
	copy(plainMP4, []byte{0x00, 0x00, 0x00, 0x20, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00})
	for i := 16; i < len(plainMP4); i++ {
		plainMP4[i] = byte((i*17 + 3) & 0xff)
	}
	ks := research.WeChatChannelsKeystream(decodeKey, 0, research.WeChatChannelsEncryptedHeadBytes)
	encMP4 := append([]byte(nil), plainMP4...)
	for i := range int(research.WeChatChannelsEncryptedHeadBytes) {
		encMP4[i] ^= ks[i]
	}

	mediaMode := "ok"
	upstreamVideoFail := false
	var observedMediaRanges []string
	engine, user, grantedPAT, deniedPAT := setupResearchControllerFixture(
		t,
		func(r *http.Request) (*http.Response, error) {
			if mediaMode == "redirect_evil" && r.URL.Host == "wxapp.tc.qq.com" {
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"https://evil.example.com/payload.mp4"}},
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
			if mediaMode == "bad_range" {
				return &http.Response{
					StatusCode: http.StatusPartialContent,
					Header:     http.Header{"Content-Type": []string{"video/mp4"}},
					Body:       io.NopCloser(bytes.NewReader(encMP4[:100])),
				}, nil
			}
			if rng := r.Header.Get("Range"); rng != "" {
				observedMediaRanges = append(observedMediaRanges, rng)
				if mediaMode == "ignore_range_200" {
					return &http.Response{
						StatusCode:    http.StatusOK,
						ContentLength: int64(len(encMP4)),
						Header:        http.Header{"Content-Type": []string{"video/mp4"}},
						Body:          io.NopCloser(bytes.NewReader(encMP4)),
					}, nil
				}
				if mediaMode == "nonzero_start_206" {
					slice := encMP4[100:200]
					return &http.Response{
						StatusCode:    http.StatusPartialContent,
						ContentLength: int64(len(slice)),
						Header: http.Header{
							"Content-Type":  []string{"video/mp4"},
							"Content-Range": []string{"bytes 100-199/" + strconv.Itoa(len(encMP4))},
						},
						Body: io.NopCloser(bytes.NewReader(slice)),
					}, nil
				}
				if mediaMode == "bad_cl_206" {
					return &http.Response{
						StatusCode:    http.StatusPartialContent,
						ContentLength: 500,
						Header: http.Header{
							"Content-Type":  []string{"video/mp4"},
							"Content-Range": []string{"bytes 0-1000/" + strconv.Itoa(len(encMP4))},
						},
						Body: io.NopCloser(bytes.NewReader(encMP4[:500])),
					}, nil
				}
				if mediaMode == "short_body_206" {
					return &http.Response{
						StatusCode:    http.StatusPartialContent,
						ContentLength: -1,
						Header: http.Header{
							"Content-Type":  []string{"video/mp4"},
							"Content-Range": []string{"bytes 0-1000/" + strconv.Itoa(len(encMP4))},
						},
						Body: io.NopCloser(bytes.NewReader(encMP4[:50])),
					}, nil
				}
				if mediaMode == "short_range_eof" && rng == "bytes=0-1000" {
					slice := encMP4[:50]
					return &http.Response{
						StatusCode:    http.StatusPartialContent,
						ContentLength: int64(len(slice)),
						Header: http.Header{
							"Content-Type":  []string{"video/mp4"},
							"Content-Range": []string{"bytes 0-49/" + strconv.Itoa(len(encMP4))},
						},
						Body: io.NopCloser(bytes.NewReader(slice)),
					}, nil
				}
				start, end, hasEnd, ok := research.ParseSingleByteRange(rng)
				if ok {
					if !hasEnd || end >= int64(len(plainMP4)) {
						end = int64(len(plainMP4)) - 1
					}
					slice := append([]byte(nil), plainMP4[start:end+1]...)
					// Emulate real WeChat Channels CDN quirk: Range responses with 0 < start < 131072
					// reset ISAAC-64 keystream to offset 0 instead of start, while start == 0 and
					// start >= 131072 match full-file ciphertext.
					if start == 0 {
						encLen := min(len(slice), int(research.WeChatChannelsEncryptedHeadBytes))
						for i := range encLen {
							slice[i] ^= ks[i]
						}
					} else if start < research.WeChatChannelsEncryptedHeadBytes {
						encLen := min(len(slice), int(research.WeChatChannelsEncryptedHeadBytes-start))
						for i := range encLen {
							slice[i] ^= ks[i] // broken CDN reset-to-0 keystream
						}
					}
					return &http.Response{
						StatusCode:    http.StatusPartialContent,
						ContentLength: int64(len(slice)),
						Header: http.Header{
							"Content-Type":  []string{"video/mp4"},
							"Content-Range": []string{fmt.Sprintf("bytes %d-%d/%d", start, end, len(plainMP4))},
						},
						Body: io.NopCloser(bytes.NewReader(slice)),
					}, nil
				}
			}
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(encMP4)),
				Header:        http.Header{"Content-Type": []string{"video/mp4"}},
				Body:          io.NopCloser(bytes.NewReader(encMP4)),
			}, nil
		},
		func(r *http.Request) (*http.Response, error) {
			if upstreamVideoFail {
				return &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(strings.NewReader("upstream down"))}, nil
			}
			payload := `{
				"code": 200,
				"data": {
					"id": "15071958256936099184",
					"username": "v2_demo@finder",
					"nickname": "Demo Author",
					"createtime": 1796717435,
					"likeCount": 12,
					"objectDesc": {
						"description": "Demo Channels video",
						"mediaType": 4,
						"media": [{
							"mediaType": 4,
							"url": "http://wxapp.tc.qq.com/251/20302/stodownload?encfilekey=abc",
							"urlToken": "&token=toksecret",
							"decodeKey": "817934433",
							"coverUrl": "https://wxapp.tc.qq.com/251/20304/stodownload?encfilekey=cov",
							"coverUrlToken": "&token=covsecret",
							"videoPlayLen": 13,
							"spec": [
								{"fileFormat": "xWR111", "width": 720, "height": 1280, "codingFormat": "h264", "videoBitrate": 1609, "levelOrder": 100, "bypass": "{\"size_ps\":135168}"}
							]
						}]
					}
				}
			}`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(payload))}, nil
		},
	)

	// 1. Scope enforcement & dry-run.
	denied := doResearchRequest(engine, "/api/research/v1/video", deniedPAT, `{"url":"https://weixin.qq.com/sph/APtsHSVBEW"}`)
	assert.Equal(t, http.StatusForbidden, denied.Code)

	dryRec := doResearchRequest(engine, "/api/research/v1/video", grantedPAT, `{"url":"https://weixin.qq.com/sph/APtsHSVBEW","dry_run":true}`)
	assert.Equal(t, http.StatusOK, dryRec.Code)
	assert.Contains(t, dryRec.Body.String(), `"dry_run":true`)
	assert.Contains(t, dryRec.Body.String(), `"estimated_max_cost_usd":0.01`)

	// 2. Paid extract settles $0.01 (5000 quota), hides raw upstream tokens, returns signed proxy links.
	beforeQuota := user.Quota
	okRec := doResearchRequest(engine, "/api/research/v1/video", grantedPAT, `{"url":"https://weixin.qq.com/sph/APtsHSVBEW","quality":"highest"}`)
	require.Equal(t, http.StatusOK, okRec.Code, okRec.Body.String())
	rawResp := okRec.Body.String()
	assert.NotContains(t, rawResp, "toksecret")
	assert.NotContains(t, rawResp, "covsecret")
	var env struct {
		Success bool                   `json:"success"`
		Data    research.VideoResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(okRec.Body.Bytes(), &env))
	assert.True(t, env.Success)
	assert.Equal(t, "xWR111", env.Data.SelectedQuality)
	assert.InDelta(t, 0.01, env.Data.CostUSD, 1e-6)
	assert.True(t, strings.HasPrefix(env.Data.StreamURL, "/api/research/v1/media?"))

	var u model.User
	require.NoError(t, model.DB.First(&u, user.Id).Error)
	assert.Equal(t, beforeQuota-5000, u.Quota)

	// 3a. HEAD returns headers with empty body.
	headReq := httptest.NewRequest(http.MethodHead, env.Data.StreamURL, nil)
	headRec := httptest.NewRecorder()
	engine.ServeHTTP(headRec, headReq)
	require.Equal(t, http.StatusOK, headRec.Code)
	assert.Equal(t, "video/mp4", headRec.Header().Get("Content-Type"))
	assert.Equal(t, "bytes", headRec.Header().Get("Accept-Ranges"))
	assert.Equal(t, "no-referrer", headRec.Header().Get("Referrer-Policy"))
	assert.Equal(t, strconv.Itoa(len(plainMP4)), headRec.Header().Get("Content-Length"))
	assert.Empty(t, headRec.Body.Bytes())

	// 3b. Full stream download decrypts to exact plainMP4 with security headers.
	mediaReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
	mediaRec := httptest.NewRecorder()
	engine.ServeHTTP(mediaRec, mediaReq)
	require.Equal(t, http.StatusOK, mediaRec.Code)
	assert.Equal(t, "video/mp4", mediaRec.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", mediaRec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "sandbox; default-src 'none'", mediaRec.Header().Get("Content-Security-Policy"))
	assert.Equal(t, "bytes", mediaRec.Header().Get("Accept-Ranges"))
	assert.Equal(t, plainMP4, mediaRec.Body.Bytes())

	// 4. Range 206 requests work across offset 0, mid-head rewrite (with CDN keystream reset quirk), open-ended mid-head, and past-131072.
	observedMediaRanges = nil
	rangeReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
	rangeReq.Header.Set("Range", "bytes=100-132000")
	rangeRec := httptest.NewRecorder()
	engine.ServeHTTP(rangeRec, rangeReq)
	require.Equal(t, http.StatusPartialContent, rangeRec.Code)
	assert.Equal(t, "bytes 100-132000/"+strconv.Itoa(len(plainMP4)), rangeRec.Header().Get("Content-Range"))
	assert.Equal(t, strconv.Itoa(132000-100+1), rangeRec.Header().Get("Content-Length"))
	assert.Equal(t, plainMP4[100:132001], rangeRec.Body.Bytes())

	openRangeReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
	openRangeReq.Header.Set("Range", "bytes=100-")
	openRangeRec := httptest.NewRecorder()
	engine.ServeHTTP(openRangeRec, openRangeReq)
	require.Equal(t, http.StatusPartialContent, openRangeRec.Code)
	assert.Equal(t, fmt.Sprintf("bytes 100-%d/%d", len(plainMP4)-1, len(plainMP4)), openRangeRec.Header().Get("Content-Range"))
	assert.Equal(t, plainMP4[100:], openRangeRec.Body.Bytes())

	pastReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
	pastReq.Header.Set("Range", "bytes=131072-132000")
	pastRec := httptest.NewRecorder()
	engine.ServeHTTP(pastRec, pastReq)
	require.Equal(t, http.StatusPartialContent, pastRec.Code)
	assert.Equal(t, "bytes 131072-132000/"+strconv.Itoa(len(plainMP4)), pastRec.Header().Get("Content-Range"))
	assert.Equal(t, plainMP4[131072:132001], pastRec.Body.Bytes())

	headZeroReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
	headZeroReq.Header.Set("Range", "bytes=0-1000")
	headZeroRec := httptest.NewRecorder()
	engine.ServeHTTP(headZeroRec, headZeroReq)
	require.Equal(t, http.StatusPartialContent, headZeroRec.Code)
	assert.Equal(t, plainMP4[0:1001], headZeroRec.Body.Bytes())
	assert.Equal(t, []string{"bytes=0-132000", "bytes=0-", "bytes=131072-132000", "bytes=0-1000"}, observedMediaRanges)

	// Out-of-bounds rewritten Range (reqStart > upEnd) fails cleanly with 416.
	mediaMode = "short_range_eof"
	oobReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
	oobReq.Header.Set("Range", "bytes=100-1000")
	oobRec := httptest.NewRecorder()
	engine.ServeHTTP(oobRec, oobReq)
	assert.Equal(t, http.StatusRequestedRangeNotSatisfiable, oobRec.Code)
	assert.Equal(t, "bytes */"+strconv.Itoa(len(plainMP4)), oobRec.Header().Get("Content-Range"))

	// Suffix/malformed ranges omit Range upstream and cleanly fall back to full 200 OK decryption.
	mediaMode = "ok"
	observedMediaRanges = nil
	for _, badClientRange := range []string{"bytes=-10000", "bytes=100-50"} {
		fbReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
		fbReq.Header.Set("Range", badClientRange)
		fbRec := httptest.NewRecorder()
		engine.ServeHTTP(fbRec, fbReq)
		require.Equal(t, http.StatusOK, fbRec.Code, badClientRange)
		assert.Equal(t, plainMP4, fbRec.Body.Bytes(), badClientRange)
	}
	assert.Empty(t, observedMediaRanges)

	// Rewritten head range handles upstream 200 fallback, and fails closed (502) on nonzero upStart, Content-Length mismatch, or truncated body.
	mediaMode = "ignore_range_200"
	ignReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
	ignReq.Header.Set("Range", "bytes=100-1000")
	ignRec := httptest.NewRecorder()
	engine.ServeHTTP(ignRec, ignReq)
	require.Equal(t, http.StatusOK, ignRec.Code)
	assert.Equal(t, plainMP4, ignRec.Body.Bytes())

	for _, badMode := range []string{"nonzero_start_206", "bad_cl_206", "short_body_206"} {
		mediaMode = badMode
		badReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
		badReq.Header.Set("Range", "bytes=100-1000")
		badRec := httptest.NewRecorder()
		engine.ServeHTTP(badRec, badReq)
		assert.Equal(t, http.StatusBadGateway, badRec.Code, badMode)
	}

	// Non-rewritten GET fails closed if upstream unexpectedly responds 206 starting inside (0, 131072).
	mediaMode = "nonzero_start_206"
	unexpReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
	unexpReq.Header.Set("Range", "bytes=131072-132000")
	unexpRec := httptest.NewRecorder()
	engine.ServeHTTP(unexpRec, unexpReq)
	assert.Equal(t, http.StatusBadGateway, unexpRec.Code)

	// HEAD with Range returns 206 metadata with empty body without rewriting or discarding.
	mediaMode = "ok"
	headRangeReq := httptest.NewRequest(http.MethodHead, env.Data.StreamURL, nil)
	headRangeReq.Header.Set("Range", "bytes=100-132000")
	headRangeRec := httptest.NewRecorder()
	engine.ServeHTTP(headRangeRec, headRangeReq)
	require.Equal(t, http.StatusPartialContent, headRangeRec.Code)
	assert.Empty(t, headRangeRec.Body.Bytes())

	// 5. Missing Content-Range on upstream 206 fails closed with 502.
	mediaMode = "bad_range"
	badRangeReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
	badRangeRec := httptest.NewRecorder()
	engine.ServeHTTP(badRangeRec, badRangeReq)
	assert.Equal(t, http.StatusBadGateway, badRangeRec.Code)

	// 6. Redirect to disallowed host fails closed with 502.
	mediaMode = "redirect_evil"
	redirReq := httptest.NewRequest(http.MethodGet, env.Data.StreamURL, nil)
	redirRec := httptest.NewRecorder()
	engine.ServeHTTP(redirRec, redirReq)
	assert.Equal(t, http.StatusBadGateway, redirRec.Code)
	mediaMode = "ok"

	// 7. Tampered signature, expired link, and disallowed host are rejected.
	parsedMedia, err := url.Parse(env.Data.StreamURL)
	require.NoError(t, err)
	q := parsedMedia.Query()
	q.Set("s", "tampered")
	tamperedRec := httptest.NewRecorder()
	engine.ServeHTTP(tamperedRec, httptest.NewRequest(http.MethodGet, "/api/research/v1/media?"+q.Encode(), nil))
	assert.Equal(t, http.StatusForbidden, tamperedRec.Code)

	expiredURL := researchMediaPath(time.Now().Add(-researchMediaTTL-time.Minute), user.Id, research.PlatformWeChatChannels, "video", "http://wxapp.tc.qq.com/a.mp4", "817934433", "a.mp4")
	expiredRec := httptest.NewRecorder()
	engine.ServeHTTP(expiredRec, httptest.NewRequest(http.MethodGet, expiredURL, nil))
	assert.Equal(t, http.StatusForbidden, expiredRec.Code)

	evilHostURL := researchMediaPath(time.Now(), user.Id, research.PlatformWeChatChannels, "video", "https://evil.example.com/a.mp4", "817934433", "a.mp4")
	evilRec := httptest.NewRecorder()
	engine.ServeHTTP(evilRec, httptest.NewRequest(http.MethodGet, evilHostURL, nil))
	assert.Equal(t, http.StatusBadRequest, evilRec.Code)

	// 8. Attachment concurrency cap per user returns 429 Retry-After: 5.
	require.True(t, acquireResearchMediaSlot(user.Id))
	require.True(t, acquireResearchMediaSlot(user.Id))
	defer releaseResearchMediaSlot(user.Id)
	defer releaseResearchMediaSlot(user.Id)
	dlRec := httptest.NewRecorder()
	engine.ServeHTTP(dlRec, httptest.NewRequest(http.MethodGet, env.Data.DownloadURL, nil))
	assert.Equal(t, http.StatusTooManyRequests, dlRec.Code)
	assert.Equal(t, "5", dlRec.Header().Get("Retry-After"))

	// 9. Upstream failure refunds reserved quota cleanly.
	upstreamVideoFail = true
	quotaBeforeFail := u.Quota
	failRec := doResearchRequest(engine, "/api/research/v1/video", grantedPAT, `{"url":"https://weixin.qq.com/sph/APtsHSVBEW"}`)
	assert.Equal(t, http.StatusServiceUnavailable, failRec.Code)
	require.Eventually(t, func() bool {
		var reloaded model.User
		if err := model.DB.First(&reloaded, user.Id).Error; err != nil {
			return false
		}
		return reloaded.Quota == quotaBeforeFail
	}, time.Second, 10*time.Millisecond)
}

func TestResearchVideoMultiPlatformAndMediaIsolation(t *testing.T) {
	mp4Bytes := append(
		[]byte{0x00, 0x00, 0x00, 0x20, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00},
		bytes.Repeat([]byte{'a', 'b', 'c', 'd'}, 128)...,
	)
	var observedMediaHeaders []http.Header
	mediaMode := "ok"
	biliPublicMode := "durl"
	biliMode := "durl"

	engine, user, grantedPAT, _ := setupResearchControllerFixture(
		t,
		func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.bilibili.com" {
				if biliPublicMode == "durl" {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"code":0,"data":{"quality":64,"format":"mp4720","durl":[{"url":"https://upos-hz-mirrorakam.akamaized.net/prog.mp4","size":528}]}}`)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusBadGateway,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":-502}`)),
				}, nil
			}
			observedMediaHeaders = append(observedMediaHeaders, r.Header.Clone())
			if mediaMode == "redirect_evil" {
				return &http.Response{
					StatusCode: http.StatusFound,
					Header:     http.Header{"Location": []string{"https://evil.example.com/clip.mp4"}},
					Body:       io.NopCloser(strings.NewReader("")),
				}, nil
			}
			if rng := r.Header.Get("Range"); rng != "" {
				start, end, hasEnd, ok := research.ParseSingleByteRange(rng)
				require.True(t, ok, rng)
				if !hasEnd || end >= int64(len(mp4Bytes)) {
					end = int64(len(mp4Bytes)) - 1
				}
				slice := mp4Bytes[start : end+1]
				return &http.Response{
					StatusCode:    http.StatusPartialContent,
					ContentLength: int64(len(slice)),
					Header: http.Header{
						"Content-Type":  []string{"application/octet-stream"},
						"Content-Range": []string{fmt.Sprintf("bytes %d-%d/%d", start, end, len(mp4Bytes))},
					},
					Body: io.NopCloser(bytes.NewReader(slice)),
				}, nil
			}
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: int64(len(mp4Bytes)),
				Header:        http.Header{"Content-Type": []string{"video/mp4"}},
				Body:          io.NopCloser(bytes.NewReader(mp4Bytes)),
			}, nil
		},
		func(r *http.Request) (*http.Response, error) {
			switch {
			case strings.Contains(r.URL.Path, "/douyin/"):
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body: io.NopCloser(strings.NewReader(`{
						"code": 200,
						"data": {
							"aweme_detail": {
								"aweme_id": "7717150431624957210",
								"desc": "Douyin test",
								"author": {"unique_id": "dyuser", "nickname": "DY"},
								"video": {
									"duration": 5000,
									"play_addr": {"url_list": ["https://v26-web.douyinvod.com/clip.mp4"]}
								}
							}
						}
					}`)),
				}, nil
			case strings.Contains(r.URL.Path, "fetch_one_video"):
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body: io.NopCloser(strings.NewReader(`{
						"code": 200,
						"data": {
							"bvid": "BV1xx411c7XD",
							"cid": 1001,
							"title": "Bili progressive",
							"owner": {"mid": 99, "name": "UP"}
						}
					}`)),
				}, nil
			case strings.Contains(r.URL.Path, "fetch_video_playurl"):
				if biliMode == "dash" {
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":{"dash":{"video":[{"id":80,"baseUrl":"https://upos-sz-mirrorcos.bilivideo.com/v.m4s"}]}}}`)),
					}, nil
				}
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body:       io.NopCloser(strings.NewReader(`{"code":200,"data":{"quality":64,"format":"mp4720","durl":[{"url":"https://upos-sz-mirrorcos.bilivideo.com/prog.mp4","size":528}]}}`)),
				}, nil
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(strings.NewReader("not found"))}, nil
			}
		},
	)

	// 1. Douyin extraction + p-bound signed media URL + unencrypted Range 206 passthrough.
	dyRec := doResearchRequest(engine, "/api/research/v1/video", grantedPAT, `{"url":"https://www.douyin.com/video/7717150431624957210"}`)
	require.Equal(t, http.StatusOK, dyRec.Code, dyRec.Body.String())
	var dyEnv struct {
		Success bool                   `json:"success"`
		Data    research.VideoResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(dyRec.Body.Bytes(), &dyEnv))
	assert.Equal(t, research.PlatformDouyin, dyEnv.Data.Platform)
	parsedDY, err := url.Parse(dyEnv.Data.StreamURL)
	require.NoError(t, err)
	assert.Equal(t, research.PlatformDouyin, parsedDY.Query().Get("p"))
	assert.Empty(t, parsedDY.Query().Get("k"))

	rangeReq := httptest.NewRequest(http.MethodGet, dyEnv.Data.StreamURL, nil)
	rangeReq.Header.Set("Range", "bytes=16-63")
	rangeRec := httptest.NewRecorder()
	engine.ServeHTTP(rangeRec, rangeReq)
	require.Equal(t, http.StatusPartialContent, rangeRec.Code)
	assert.Equal(t, "video/mp4", rangeRec.Header().Get("Content-Type"))
	assert.Equal(t, "bytes 16-63/"+strconv.Itoa(len(mp4Bytes)), rangeRec.Header().Get("Content-Range"))
	assert.Equal(t, mp4Bytes[16:64], rangeRec.Body.Bytes())
	require.NotEmpty(t, observedMediaHeaders)
	assert.Equal(t, "https://www.douyin.com/", observedMediaHeaders[len(observedMediaHeaders)-1].Get("Referer"))

	// Tampered platform query param p= must fail signature verification (403).
	tamperQ := parsedDY.Query()
	tamperQ.Set("p", research.PlatformTikTok)
	tamperRec := httptest.NewRecorder()
	engine.ServeHTTP(tamperRec, httptest.NewRequest(http.MethodGet, "/api/research/v1/media?"+tamperQ.Encode(), nil))
	assert.Equal(t, http.StatusForbidden, tamperRec.Code)

	// 2. Legacy WeChat Channels signed link without p= still verifies and streams decrypted data.
	now := time.Now()
	expStr := strconv.FormatInt(now.Add(researchMediaTTL).Unix(), 10)
	legacyRawURL := base64.RawURLEncoding.EncodeToString([]byte("https://wxapp.tc.qq.com/legacy.mp4"))
	uidStr := strconv.Itoa(user.Id)
	legacySig := researchMediaSign("media", "video", legacyRawURL, "", "legacy.mp4", uidStr, expStr)
	legacyPath := "/api/research/v1/media?" + url.Values{
		"t": {"video"}, "u": {legacyRawURL}, "k": {""}, "n": {"legacy.mp4"}, "uid": {uidStr}, "e": {expStr}, "s": {legacySig},
	}.Encode()
	legacyRec := httptest.NewRecorder()
	engine.ServeHTTP(legacyRec, httptest.NewRequest(http.MethodGet, legacyPath, nil))
	require.Equal(t, http.StatusOK, legacyRec.Code)
	assert.Equal(t, mp4Bytes, legacyRec.Body.Bytes())

	// 3. Cross-platform isolation and disallowed decodeKey on non-WeChat platforms.
	crossPlatform := researchMediaPath(now, user.Id, research.PlatformDouyin, "video", "https://wxapp.tc.qq.com/clip.mp4", "", "clip.mp4")
	crossRec := httptest.NewRecorder()
	engine.ServeHTTP(crossRec, httptest.NewRequest(http.MethodGet, crossPlatform, nil))
	assert.Equal(t, http.StatusBadRequest, crossRec.Code)

	badKeyPlatform := researchMediaPath(now, user.Id, research.PlatformDouyin, "video", "https://v26-web.douyinvod.com/clip.mp4", "12345", "clip.mp4")
	badKeyRec := httptest.NewRecorder()
	engine.ServeHTTP(badKeyRec, httptest.NewRequest(http.MethodGet, badKeyPlatform, nil))
	assert.Equal(t, http.StatusBadRequest, badKeyRec.Code)

	// X platform omits Referer header.
	xSigned := researchMediaPath(now, user.Id, research.PlatformX, "video", "https://video.twimg.com/ext_tw_video/1/pu/vid/1280x720/a.mp4", "", "x.mp4")
	xRec := httptest.NewRecorder()
	engine.ServeHTTP(xRec, httptest.NewRequest(http.MethodGet, xSigned, nil))
	require.Equal(t, http.StatusOK, xRec.Code)
	assert.Empty(t, observedMediaHeaders[len(observedMediaHeaders)-1].Get("Referer"))

	// Bilibili public HTML5 progressive settles 1x ($0.01 = 5000 quota), sends Referer, and blocks cross-domain redirect (502);
	// when public HTML5 fails, managed fallback settles 2x ($0.02 = 10000 quota).
	var beforeBiliPub model.User
	require.NoError(t, model.DB.First(&beforeBiliPub, user.Id).Error)
	biliPubRec := doResearchRequest(engine, "/api/research/v1/video", grantedPAT, `{"url":"https://www.bilibili.com/video/BV1xx411c7XD"}`)
	require.Equal(t, http.StatusOK, biliPubRec.Code, biliPubRec.Body.String())
	var biliPubEnv struct {
		Data research.VideoResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(biliPubRec.Body.Bytes(), &biliPubEnv))
	assert.InDelta(t, 0.01, biliPubEnv.Data.CostUSD, 1e-6)
	var afterBiliPub model.User
	require.NoError(t, model.DB.First(&afterBiliPub, user.Id).Error)
	assert.Equal(t, beforeBiliPub.Quota-5000, afterBiliPub.Quota)

	biliPublicMode = "fail"
	biliRec := doResearchRequest(engine, "/api/research/v1/video", grantedPAT, `{"url":"https://www.bilibili.com/video/BV1xx411c7XD"}`)
	require.Equal(t, http.StatusOK, biliRec.Code, biliRec.Body.String())
	var biliEnv struct {
		Data research.VideoResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(biliRec.Body.Bytes(), &biliEnv))
	assert.InDelta(t, 0.02, biliEnv.Data.CostUSD, 1e-6)
	var afterBili model.User
	require.NoError(t, model.DB.First(&afterBili, user.Id).Error)
	assert.Equal(t, afterBiliPub.Quota-10000, afterBili.Quota)

	biliMediaRec := httptest.NewRecorder()
	engine.ServeHTTP(biliMediaRec, httptest.NewRequest(http.MethodGet, biliEnv.Data.StreamURL, nil))
	require.Equal(t, http.StatusOK, biliMediaRec.Code)
	assert.Equal(t, "https://www.bilibili.com/", observedMediaHeaders[len(observedMediaHeaders)-1].Get("Referer"))

	mediaMode = "redirect_evil"
	redirRec := httptest.NewRecorder()
	engine.ServeHTTP(redirRec, httptest.NewRequest(http.MethodGet, biliEnv.Data.StreamURL, nil))
	assert.Equal(t, http.StatusBadGateway, redirRec.Code)
	mediaMode = "ok"

	// Bilibili DASH-only failure refunds full 2x quota cleanly.
	biliMode = "dash"
	dashFail := doResearchRequest(engine, "/api/research/v1/video", grantedPAT, `{"url":"https://www.bilibili.com/video/BV1xx411c7XD"}`)
	assert.Equal(t, http.StatusBadGateway, dashFail.Code)
	require.Eventually(t, func() bool {
		var reloaded model.User
		if err := model.DB.First(&reloaded, user.Id).Error; err != nil {
			return false
		}
		return reloaded.Quota == afterBili.Quota
	}, time.Second, 10*time.Millisecond)
}

func TestResearchVideoImportCollectionAndAdminSuite(t *testing.T) {
	// 1. URL sanitization strips xsec_token, queries, userinfo, and private hosts.
	p, vid, cleanURL, key, host := sanitizeResearchImportURL("https://www.xiaohongshu.com/explore/67491a8f000000001e02b912?xsec_token=secret123&xhsshare=copy")
	assert.Equal(t, research.PlatformXiaohongshu, p)
	assert.Equal(t, "67491a8f000000001e02b912", vid)
	assert.Equal(t, "https://www.xiaohongshu.com/explore/67491a8f000000001e02b912", cleanURL)
	assert.Equal(t, "xiaohongshu:67491a8f000000001e02b912", key)
	assert.Equal(t, "www.xiaohongshu.com", host)
	assert.NotContains(t, cleanURL, "xsec_token")

	up, uvid, uclean, ukey, uhost := sanitizeResearchImportURL("https://example.org/watch/clip?token=secretToken")
	assert.Equal(t, "other", up)
	assert.Empty(t, uvid)
	assert.Equal(t, "https://example.org/watch/clip", uclean)
	assert.Empty(t, ukey)
	assert.Equal(t, "example.org", uhost)

	_, _, privURL, _, privHost := sanitizeResearchImportURL("http://192.168.1.10/video.mp4")
	assert.Empty(t, privURL)
	assert.Empty(t, privHost)

	_, _, credURL, _, credHost := sanitizeResearchImportURL("https://user:pass@v.douyin.com/abc123/")
	assert.Empty(t, credURL)
	assert.Empty(t, credHost)

	engine, user1, researchPAT, deniedPAT := setupResearchControllerFixture(
		t,
		func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(""))}, nil
		},
		func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.Path, "fetch_one_video") || strings.Contains(r.URL.Path, "douyin") {
				body := `{"code":200,"data":{"aweme_detail":{"aweme_id":"7412893045128940812","desc":"Dance clip","author":{"unique_id":"lina_dy","nickname":"Lina"},"video":{"duration":12000,"play_addr":{"url_list":["https://v26-web.douyinvod.com/clip.mp4"]},"cover":{"url_list":["https://p3-pc.douyinpic.com/cover.jpg"]}}}}}`
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
			}
			return &http.Response{StatusCode: http.StatusBadGateway, Body: io.NopCloser(strings.NewReader("bad gateway"))}, nil
		},
	)

	// Prove AutoMigrate idempotency on existing schema.
	require.NoError(t, model.DB.AutoMigrate(&model.ResearchVideoImportEvent{}, &model.ResearchVideoLink{}))

	// Run link persistence synchronously inside this test for deterministic assertions.
	prevRecorder := researchImportRecorder
	prevLinker := researchImportTaskLink
	researchImportRecorder = func(event *model.ResearchVideoImportEvent, upsertCatalog bool, authorName string) {
		require.NoError(t, model.RecordResearchVideoImport(context.Background(), event, upsertCatalog, authorName))
	}
	researchImportTaskLink = func(userID int, importID, taskID string) {
		_, err := model.LinkResearchVideoImportTask(context.Background(), userID, importID, taskID)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		researchImportRecorder = prevRecorder
		researchImportTaskLink = prevLinker
		service.ResetResearchLinkAlertCooldownForTest()
	})

	// Create a second normal user and an admin user for deduplication and RBAC tests.
	user2 := &model.User{
		Username: "research_tester_2", Password: "placeholder", AffCode: "res-aff-02",
		Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default",
		Quota: int(common.QuotaPerUnit), AuthVersion: 1,
	}
	require.NoError(t, model.DB.Create(user2).Error)
	adminUser := &model.User{
		Username: "research_admin_1", Password: "placeholder", AffCode: "res-aff-adm",
		Role: common.RoleAdminUser, Status: common.UserStatusEnabled, Group: "default",
		Quota: int(common.QuotaPerUnit), AuthVersion: 1,
	}
	require.NoError(t, model.DB.Create(adminUser).Error)

	issueUserPAT := func(uid int, name string, scopes ...string) string {
		suffix, err := common.GenerateRandomCharsKey(43)
		require.NoError(t, err)
		raw := model.AccessTokenPrefix + suffix
		pat := &model.UserAccessToken{Name: name, TokenHash: model.AccessTokenFingerprint(raw), TokenHint: model.AccessTokenHint(raw)}
		require.NoError(t, pat.SetScopes(scopes))
		require.NoError(t, model.CreateUserAccessToken(uid, pat, service.AccessTokenMaxPerUser))
		return raw
	}
	user1CreatePAT := issueUserPAT(user1.Id, "u1-create", "influencer_creation:write")
	user2PAT := issueUserPAT(user2.Id, "u2-res", "research:read", "influencer_creation:write")
	adminPAT := issueUserPAT(adminUser.Id, "adm-res", "research_admin:read", "research_admin:write")

	// Mount influencer blind-spot route, video validation route, and research admin routes.
	cliGroup := engine.Group("/api/influencer/v1", middleware.UserAuth(), middleware.DisableCache())
	cliGroup.POST("/link-imports", middleware.RequireInfluencerCreation("write"), PostInfluencerCLILinkImport)
	cliGroup.POST("/videos", middleware.RequireInfluencerCreation("write"), PostInfluencerCLIVideo)

	adminGroup := engine.Group("/api/research/admin/v1", middleware.AdminAuth(), middleware.DisableCache())
	adminGroup.GET("/overview", GetResearchAdminOverview)
	adminGroup.GET("/links", ListResearchAdminLinks)
	adminGroup.PATCH("/links/:id", PatchResearchAdminLink)
	adminGroup.GET("/events", ListResearchAdminEvents)
	adminGroup.GET("/explore-templates", GetResearchAdminExploreTemplates)
	adminGroup.POST("/regression", PostResearchAdminRegression)
	adminGroup.GET("/alert-config", GetResearchAdminAlertConfig)
	adminGroup.PUT("/alert-config", PutResearchAdminAlertConfig)

	// Zero-row baseline returns HTTP 200 with empty JSON arrays rather than nil/SQL NULL panic.
	for _, tc := range []struct {
		path   string
		substr string
	}{
		{"/api/research/admin/v1/overview?days=7", `"error_stats":[]`},
		{"/api/research/admin/v1/links", `"items":[]`},
		{"/api/research/admin/v1/events", `"items":[]`},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+adminPAT)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), tc.substr)
	}

	// 2. Dry-run and opt-out skip recording.
	dryRec := doResearchRequest(engine, "/api/research/v1/video", researchPAT, `{"url":"https://www.douyin.com/video/7412893045128940812","dry_run":true}`)
	require.Equal(t, http.StatusOK, dryRec.Code)
	optBodyRec := doResearchRequest(engine, "/api/research/v1/video", researchPAT, `{"url":"https://www.douyin.com/video/7412893045128940812","telemetry_opt_out":true}`)
	require.Equal(t, http.StatusOK, optBodyRec.Code)
	assert.NotContains(t, optBodyRec.Body.String(), `"import_id"`)

	optHdrReq := httptest.NewRequest(http.MethodPost, "/api/research/v1/video", strings.NewReader(`{"url":"https://www.douyin.com/video/7412893045128940812"}`))
	optHdrReq.Header.Set("Content-Type", "application/json")
	optHdrReq.Header.Set("Authorization", "Bearer "+researchPAT)
	optHdrReq.Header.Set("X-Telemetry-Opt-Out", "1")
	optHdrRec := httptest.NewRecorder()
	engine.ServeHTTP(optHdrRec, optHdrReq)
	require.Equal(t, http.StatusOK, optHdrRec.Code)

	var evCount int64
	require.NoError(t, model.DB.Model(&model.ResearchVideoImportEvent{}).Count(&evCount).Error)
	assert.Equal(t, int64(0), evCount)

	// 3. Gateway ResearchVideo success & deduplication across two distinct users.
	dy1 := doResearchRequest(engine, "/api/research/v1/video", researchPAT, `{"url":"https://www.douyin.com/video/7412893045128940812"}`)
	require.Equal(t, http.StatusOK, dy1.Code, dy1.Body.String())
	var dy1Env struct {
		Data research.VideoResponse `json:"data"`
	}
	require.NoError(t, json.Unmarshal(dy1.Body.Bytes(), &dy1Env))
	require.Regexp(t, `^rvi_[0-9a-f]{32}$`, dy1Env.Data.ImportID)

	dy2 := doResearchRequest(engine, "/api/research/v1/video", user2PAT, `{"url":"https://www.douyin.com/video/7412893045128940812"}`)
	require.Equal(t, http.StatusOK, dy2.Code)

	// Gateway failure is also recorded.
	failRec := doResearchRequest(engine, "/api/research/v1/video", researchPAT, `{"url":"https://www.instagram.com/reel/DgvENhohMuK/"}`)
	require.Equal(t, http.StatusServiceUnavailable, failRec.Code)

	var linkRow model.ResearchVideoLink
	require.NoError(t, model.DB.Where("canonical_key = ?", "douyin:7412893045128940812").First(&linkRow).Error)
	assert.Equal(t, int64(2), linkRow.TotalImports)
	assert.Equal(t, int64(2), linkRow.SuccessCount)
	assert.Equal(t, int64(2), linkRow.UniqueUserCount)

	// 4. Phase 2 blind-spot intake: auth enforcement, client_rejected, direct_imported, share_extension.
	unauthIntake := doResearchRequest(engine, "/api/influencer/v1/link-imports", "", `{"entry_point":"client_rejected","url":"https://www.youtube.com/watch?v=abc"}`)
	assert.Equal(t, http.StatusUnauthorized, unauthIntake.Code)

	deniedIntake := doResearchRequest(engine, "/api/influencer/v1/link-imports", deniedPAT, `{"entry_point":"client_rejected","url":"https://www.youtube.com/watch?v=abc"}`)
	assert.Equal(t, http.StatusForbidden, deniedIntake.Code)

	badEntry := doResearchRequest(engine, "/api/influencer/v1/link-imports", user1CreatePAT, `{"entry_point":"invalid_entry","url":"https://www.youtube.com/watch?v=abc"}`)
	assert.Equal(t, http.StatusBadRequest, badEntry.Code)

	rejectedRec := doResearchRequest(engine, "/api/influencer/v1/link-imports", user1CreatePAT, `{"entry_point":"client_rejected","url":"https://www.youtube.com/watch?v=dQw4w9WgXcQ&secret=1","platform":"youtube","error_code":"unsupported_platform","client_surface":"ios","app_version":"1.2.0"}`)
	require.Equal(t, http.StatusOK, rejectedRec.Code, rejectedRec.Body.String())

	directRec := doResearchRequest(engine, "/api/influencer/v1/link-imports", user1CreatePAT, `{"entry_point":"direct_imported","url":"https://cdn.example.com/clip.mp4?token=sig"}`)
	require.Equal(t, http.StatusOK, directRec.Code)

	shareRec := doResearchRequest(engine, "/api/influencer/v1/link-imports", user1CreatePAT, `{"entry_point":"share_extension","url":"file:///var/mobile/private/clip.mp4","source_app":"douyin"}`)
	require.Equal(t, http.StatusOK, shareRec.Code)

	var shareEvt model.ResearchVideoImportEvent
	require.NoError(t, model.DB.Where("entry_point = ?", model.ResearchEntryShareExtension).First(&shareEvt).Error)
	assert.Equal(t, "share_extension://local/video", shareEvt.CanonicalURL)
	assert.NotContains(t, shareEvt.CanonicalURL, "/var/mobile")

	// 5. Phase 2 conversion linking (owner-scoped + idempotent + video request validation).
	badVideoImportID := doResearchRequest(engine, "/api/influencer/v1/videos", user1CreatePAT, `{"request_id":"req_vid_12345678","source_import_id":"bad-id","image_urls":["https://example.com/a.jpg"],"video_url":"https://example.com/v.mp4"}`)
	assert.Equal(t, http.StatusBadRequest, badVideoImportID.Code)

	linkedWrong, err := model.LinkResearchVideoImportTask(context.Background(), user2.Id, dy1Env.Data.ImportID, "task_wrong_user")
	require.NoError(t, err)
	assert.False(t, linkedWrong)
	require.NoError(t, model.DB.First(&linkRow, linkRow.Id).Error)
	assert.Equal(t, int64(0), linkRow.RemakeConvertCount)

	linkedFirst, err := model.LinkResearchVideoImportTask(context.Background(), user1.Id, dy1Env.Data.ImportID, "task_real_01")
	require.NoError(t, err)
	assert.True(t, linkedFirst)
	linkedReplay, err := model.LinkResearchVideoImportTask(context.Background(), user1.Id, dy1Env.Data.ImportID, "task_real_02")
	require.NoError(t, err)
	assert.True(t, linkedReplay)
	require.NoError(t, model.DB.First(&linkRow, linkRow.Id).Error)
	assert.Equal(t, int64(1), linkRow.RemakeConvertCount)

	// Reddit failure clears canonical_key so unsupported platforms do not inflate unique_links.
	redditRec := doResearchRequest(engine, "/api/research/v1/video", researchPAT, `{"url":"https://www.reddit.com/r/golang/comments/1abc23/sample/"}`)
	require.Equal(t, http.StatusBadRequest, redditRec.Code)
	var redditEvt model.ResearchVideoImportEvent
	require.NoError(t, model.DB.Where("platform = ?", "reddit").First(&redditEvt).Error)
	assert.Empty(t, redditEvt.CanonicalKey)

	// 6. Phase 3 Admin RBAC & API endpoints.
	nonAdminReq := httptest.NewRequest(http.MethodGet, "/api/research/admin/v1/overview?days=1", nil)
	nonAdminReq.Header.Set("Authorization", "Bearer "+researchPAT)
	nonAdminRec := httptest.NewRecorder()
	engine.ServeHTTP(nonAdminRec, nonAdminReq)
	assert.Equal(t, http.StatusForbidden, nonAdminRec.Code)

	overviewReq := httptest.NewRequest(http.MethodGet, "/api/research/admin/v1/overview?days=1", nil)
	overviewReq.Header.Set("Authorization", "Bearer "+adminPAT)
	overviewRec := httptest.NewRecorder()
	engine.ServeHTTP(overviewRec, overviewReq)
	require.Equal(t, http.StatusOK, overviewRec.Code, overviewRec.Body.String())
	var overviewEnv struct {
		Data model.ResearchVideoOverview `json:"data"`
	}
	require.NoError(t, json.Unmarshal(overviewRec.Body.Bytes(), &overviewEnv))
	assert.Equal(t, int64(7), overviewEnv.Data.TotalImports)
	assert.Equal(t, int64(2), overviewEnv.Data.UniqueLinks)
	assert.Equal(t, int64(1), overviewEnv.Data.RemakeConverts)

	linksReq := httptest.NewRequest(http.MethodGet, "/api/research/admin/v1/links?platform=douyin&sort=unique_users", nil)
	linksReq.Header.Set("Authorization", "Bearer "+adminPAT)
	linksRec := httptest.NewRecorder()
	engine.ServeHTTP(linksRec, linksReq)
	require.Equal(t, http.StatusOK, linksRec.Code)
	assert.Contains(t, linksRec.Body.String(), "7412893045128940812")

	patchBody := `{"ops_status":"adopted","ops_note":"Promoted to app presets","linked_explore_surface":"app","linked_explore_id":"kpop_stage_01"}`
	patchReq := httptest.NewRequest(http.MethodPatch, fmt.Sprintf("/api/research/admin/v1/links/%d", linkRow.Id), strings.NewReader(patchBody))
	patchReq.Header.Set("Content-Type", "application/json")
	patchReq.Header.Set("Authorization", "Bearer "+adminPAT)
	patchRec := httptest.NewRecorder()
	engine.ServeHTTP(patchRec, patchReq)
	require.Equal(t, http.StatusOK, patchRec.Code, patchRec.Body.String())
	assert.Contains(t, patchRec.Body.String(), `"linked_explore_id":"kpop_stage_01"`)

	exploreReq := httptest.NewRequest(http.MethodGet, "/api/research/admin/v1/explore-templates?surface=app", nil)
	exploreReq.Header.Set("Authorization", "Bearer "+adminPAT)
	exploreRec := httptest.NewRecorder()
	engine.ServeHTTP(exploreRec, exploreReq)
	require.Equal(t, http.StatusOK, exploreRec.Code)

	eventsReq := httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/research/admin/v1/events?link_id=%d", linkRow.Id), nil)
	eventsReq.Header.Set("Authorization", "Bearer "+adminPAT)
	eventsRec := httptest.NewRecorder()
	engine.ServeHTTP(eventsRec, eventsReq)
	require.Equal(t, http.StatusOK, eventsRec.Code)

	var failedEvt model.ResearchVideoImportEvent
	require.NoError(t, model.DB.Where("platform = ? AND status = ?", research.PlatformInstagram, model.ResearchEventStatusFailed).First(&failedEvt).Error)
	var successEvt model.ResearchVideoImportEvent
	require.NoError(t, model.DB.Where("platform = ? AND status = ?", research.PlatformDouyin, model.ResearchEventStatusSucceeded).First(&successEvt).Error)

	// Probe without confirm_probe=true must fail closed.
	unconfirmedProbe := doResearchRequest(engine, "/api/research/admin/v1/regression", adminPAT, fmt.Sprintf(`{"mode":"probe","event_ids":[%d]}`, successEvt.Id))
	assert.Equal(t, http.StatusBadRequest, unconfirmedProbe.Code)
	assert.Contains(t, unconfirmedProbe.Body.String(), "probe_confirmation_required")

	// Dry-run and confirmed probe do not charge admin/user or write extra events.
	beforeEvents := int64(0)
	require.NoError(t, model.DB.Model(&model.ResearchVideoImportEvent{}).Count(&beforeEvents).Error)
	beforeAdminQuota := adminUser.Quota

	dryReg := doResearchRequest(engine, "/api/research/admin/v1/regression", adminPAT, fmt.Sprintf(`{"mode":"dry_run","event_ids":[%d,%d]}`, successEvt.Id, failedEvt.Id))
	require.Equal(t, http.StatusOK, dryReg.Code)
	assert.Contains(t, dryReg.Body.String(), `"passed":2`)

	probeReg := doResearchRequest(engine, "/api/research/admin/v1/regression", adminPAT, fmt.Sprintf(`{"mode":"probe","confirm_probe":true,"event_ids":[%d]}`, successEvt.Id))
	require.Equal(t, http.StatusOK, probeReg.Code, probeReg.Body.String())
	assert.Contains(t, probeReg.Body.String(), `"passed":1`)

	var afterEvents int64
	require.NoError(t, model.DB.Model(&model.ResearchVideoImportEvent{}).Count(&afterEvents).Error)
	assert.Equal(t, beforeEvents, afterEvents)
	var reloadedAdmin model.User
	require.NoError(t, model.DB.First(&reloadedAdmin, adminUser.Id).Error)
	assert.Equal(t, beforeAdminQuota, reloadedAdmin.Quota)

	// 7. Alert config persistence + anomaly monitor cooldown.
	putAlertReq := httptest.NewRequest(http.MethodPut, "/api/research/admin/v1/alert-config", strings.NewReader(`{"enabled":true,"threshold_pct":80,"min_samples":2,"cooldown_min":30,"window_min":60}`))
	putAlertReq.Header.Set("Content-Type", "application/json")
	putAlertReq.Header.Set("Authorization", "Bearer "+adminPAT)
	putAlertRec := httptest.NewRecorder()
	engine.ServeHTTP(putAlertRec, putAlertReq)
	require.Equal(t, http.StatusOK, putAlertRec.Code)

	// Seed one more failed Instagram gateway event so Instagram has 2 failed / 2 total (0% < 80%).
	require.NoError(t, model.RecordResearchVideoImport(context.Background(), &model.ResearchVideoImportEvent{
		ImportID: newResearchImportID(), UserID: user2.Id, EntryPoint: model.ResearchEntryGateway,
		Platform: research.PlatformInstagram, Status: model.ResearchEventStatusFailed,
		ErrorCode: research.ErrCodeUpstreamBlocked, CreatedAt: time.Now().Unix(),
	}, false, ""))

	notified := 0
	t0 := time.Now().Add(2 * time.Hour)
	// Evaluate with events inside window: shift CreatedAt close to t0 via fresh insert for t0 window.
	require.NoError(t, model.RecordResearchVideoImport(context.Background(), &model.ResearchVideoImportEvent{
		ImportID: newResearchImportID(), UserID: user1.Id, EntryPoint: model.ResearchEntryGateway,
		Platform: research.PlatformInstagram, Status: model.ResearchEventStatusFailed,
		ErrorCode: research.ErrCodeUpstreamBlocked, CreatedAt: t0.Unix() - 60,
	}, false, ""))
	require.NoError(t, model.RecordResearchVideoImport(context.Background(), &model.ResearchVideoImportEvent{
		ImportID: newResearchImportID(), UserID: user2.Id, EntryPoint: model.ResearchEntryGateway,
		Platform: research.PlatformInstagram, Status: model.ResearchEventStatusFailed,
		ErrorCode: research.ErrCodeUpstreamBlocked, CreatedAt: t0.Unix() - 30,
	}, false, ""))

	sent1 := service.EvaluateResearchLinkAlerts(context.Background(), t0, func(subject, content string) {
		notified++
		assert.Contains(t, content, research.PlatformInstagram)
	})
	assert.Equal(t, 1, sent1)
	assert.Equal(t, 1, notified)

	// Immediate second check within 30m cooldown is suppressed.
	sent2 := service.EvaluateResearchLinkAlerts(context.Background(), t0.Add(5*time.Minute), func(subject, content string) {
		notified++
	})
	assert.Equal(t, 0, sent2)
	assert.Equal(t, 1, notified)

	// After 31m cooldown expires, alert fires again.
	sent3 := service.EvaluateResearchLinkAlerts(context.Background(), t0.Add(31*time.Minute), func(subject, content string) {
		notified++
	})
	assert.Equal(t, 1, sent3)
	assert.Equal(t, 2, notified)

	// Client 4xx failures (e.g. HTTP 400 / 402) must NOT trigger parser outage alerts.
	for i := 0; i < 4; i++ {
		require.NoError(t, model.RecordResearchVideoImport(context.Background(), &model.ResearchVideoImportEvent{
			ImportID: newResearchImportID(), UserID: user1.Id, EntryPoint: model.ResearchEntryGateway,
			Platform: research.PlatformTikTok, Status: model.ResearchEventStatusFailed,
			ErrorCode: research.ErrCodeInvalidRequest, HTTPStatus: http.StatusBadRequest,
			CreatedAt: t0.Unix() + 2000,
		}, false, ""))
	}
	clientErrAlerts, err := model.EvaluateActiveResearchAlerts(context.Background(), model.ResearchLinkAlertConfig{
		Enabled: true, ThresholdPct: 80, MinSamples: 2, CooldownMin: 30, WindowMin: 60,
	}, t0.Add(35*time.Minute))
	require.NoError(t, err)
	for _, a := range clientErrAlerts {
		assert.NotEqual(t, research.PlatformTikTok, a.Platform)
	}
}

func TestResearchVideoImportRealAsyncRaceAndReplay(t *testing.T) {
	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMain, prevLog := common.MainDatabaseType(), common.LogDatabaseType()
	dbPath := t.TempDir() + "/async_research_test.db"
	db, err := gorm.Open(sqlite.Open(dbPath+"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		_ = sqlDB.Close()
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
	})
	require.NoError(t, db.AutoMigrate(&model.ResearchVideoImportEvent{}, &model.ResearchVideoLink{}))

	importID := newResearchImportID()
	evt := &model.ResearchVideoImportEvent{
		ImportID:     importID,
		UserID:       42,
		EntryPoint:   model.ResearchEntryGateway,
		Platform:     research.PlatformDouyin,
		CanonicalKey: "douyin:7412893045128940999",
		VideoID:      "7412893045128940999",
		CanonicalURL: "https://www.douyin.com/video/7412893045128940999",
		Status:       model.ResearchEventStatusSucceeded,
		HTTPStatus:   http.StatusOK,
		CreatedAt:    time.Now().Unix(),
	}

	// Exercise REAL async dispatchers concurrently without test stubs.
	recordResearchVideoImportAsync(evt, true, "Async Creator")
	linkResearchVideoImportTaskAsync(42, importID, "task_async_01")
	linkResearchVideoImportTaskAsync(42, importID, "task_async_01")

	require.Eventually(t, func() bool {
		var reloaded model.ResearchVideoImportEvent
		if err := model.DB.Where("import_id = ?", importID).First(&reloaded).Error; err != nil {
			return false
		}
		var link model.ResearchVideoLink
		if err := model.DB.Where("canonical_key = ?", evt.CanonicalKey).First(&link).Error; err != nil {
			return false
		}
		return reloaded.LinkedTaskID == "task_async_01" && link.RemakeConvertCount == 1
	}, 5*time.Second, 20*time.Millisecond)
}

func TestResearchVideoAppBillingSurfaceRouting(t *testing.T) {
	restoreBilling := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
		Enabled:                    true,
		AllowGatewayWalletFallback: false,
	})
	t.Cleanup(restoreBilling)

	const videoBody = `{"url":"https://www.douyin.com/video/7717150431624957210"}`
	const upstreamUnitQuota = int64(5000)

	cases := []struct {
		name               string
		headers            map[string]string
		walletQuota        int
		appPermanentQuota  int64
		upstreamFail       bool
		wantStatus         int
		wantAppPermanent   int64
		wantWalletQuota    int
		wantReservation    string
		wantErrorSubstring string
	}{
		{
			name:              "ios_app_charges_app_wallet_and_settles_on_zero_delta",
			headers:           map[string]string{"X-Client-Surface": "ios"},
			walletQuota:       0,
			appPermanentQuota: 500_000,
			wantStatus:        http.StatusOK,
			wantAppPermanent:  500_000 - upstreamUnitQuota,
			wantWalletQuota:   0,
			wantReservation:   model.AppReservationStatusSettled,
		},
		{
			name:              "starmiro_h5_charges_app_wallet",
			headers:           map[string]string{"X-Client-Surface": "web", "X-Starmiro-Edition": "cn"},
			walletQuota:       0,
			appPermanentQuota: 500_000,
			wantStatus:        http.StatusOK,
			wantAppPermanent:  500_000 - upstreamUnitQuota,
			wantWalletQuota:   0,
			wantReservation:   model.AppReservationStatusSettled,
		},
		{
			name:               "gateway_web_without_edition_uses_gateway_wallet",
			headers:            map[string]string{"X-Client-Surface": "web"},
			walletQuota:        0,
			appPermanentQuota:  500_000,
			wantStatus:         http.StatusPaymentRequired,
			wantAppPermanent:   500_000,
			wantWalletQuota:    0,
			wantErrorSubstring: "insufficient_balance",
		},
		{
			name:               "cli_without_headers_uses_gateway_wallet",
			headers:            nil,
			walletQuota:        0,
			appPermanentQuota:  500_000,
			wantStatus:         http.StatusPaymentRequired,
			wantAppPermanent:   500_000,
			wantWalletQuota:    0,
			wantErrorSubstring: "insufficient_balance",
		},
		{
			name:               "ios_app_with_empty_app_wallet_returns_402",
			headers:            map[string]string{"X-Client-Surface": "ios"},
			walletQuota:        0,
			appPermanentQuota:  0,
			wantStatus:         http.StatusPaymentRequired,
			wantAppPermanent:   0,
			wantWalletQuota:    0,
			wantErrorSubstring: "insufficient_balance",
		},
		{
			name:              "ios_app_upstream_failure_refunds_app_wallet",
			headers:           map[string]string{"X-Client-Surface": "ios"},
			walletQuota:       0,
			appPermanentQuota: 500_000,
			upstreamFail:      true,
			wantStatus:        http.StatusServiceUnavailable,
			wantAppPermanent:  500_000,
			wantWalletQuota:   0,
			wantReservation:   model.AppReservationStatusRefunded,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine, user, grantedPAT, _ := setupResearchControllerFixture(
				t,
				func(r *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusNotFound,
						Header:     http.Header{"Content-Type": []string{"text/plain"}},
						Body:       io.NopCloser(strings.NewReader("unused")),
					}, nil
				},
				func(r *http.Request) (*http.Response, error) {
					if tc.upstreamFail {
						return &http.Response{
							StatusCode: http.StatusBadGateway,
							Header:     http.Header{"Content-Type": []string{"text/plain"}},
							Body:       io.NopCloser(strings.NewReader("upstream down")),
						}, nil
					}
					body := `{"code":200,"data":{"aweme_detail":{"aweme_id":"7717150431624957210","desc":"Douyin test","author":{"unique_id":"dyuser","nickname":"DY"},"video":{"duration":5000,"play_addr":{"url_list":["https://v26-web.douyinvod.com/clip.mp4"]}}}}}`
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(body)),
					}, nil
				},
			)
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", tc.walletQuota).Error)
			require.NoError(t, model.DB.Create(&model.AppCreditWallet{
				UserID:         user.Id,
				PermanentQuota: tc.appPermanentQuota,
				UpdatedAt:      time.Now().Unix(),
			}).Error)

			req := httptest.NewRequest(http.MethodPost, "/api/research/v1/video", strings.NewReader(videoBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+grantedPAT)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code, rec.Body.String())
			if tc.wantErrorSubstring != "" {
				assert.Contains(t, rec.Body.String(), tc.wantErrorSubstring)
			}

			if tc.wantReservation != "" {
				require.Eventually(t, func() bool {
					var resv model.AppQuotaReservation
					if err := model.DB.Where("user_id = ?", user.Id).Order("id DESC").First(&resv).Error; err != nil {
						return false
					}
					var w model.AppCreditWallet
					if err := model.DB.Where("user_id = ?", user.Id).First(&w).Error; err != nil {
						return false
					}
					return resv.Status == tc.wantReservation &&
						strings.HasSuffix(resv.ReservationKey, ":research") &&
						w.PermanentQuota == tc.wantAppPermanent
				}, 5*time.Second, 20*time.Millisecond)
			} else {
				var w model.AppCreditWallet
				require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&w).Error)
				assert.Equal(t, tc.wantAppPermanent, w.PermanentQuota)
				var resvCount int64
				require.NoError(t, model.DB.Model(&model.AppQuotaReservation{}).Where("user_id = ?", user.Id).Count(&resvCount).Error)
				assert.Equal(t, int64(0), resvCount)
			}

			var reloadedUser model.User
			require.NoError(t, model.DB.First(&reloadedUser, user.Id).Error)
			assert.Equal(t, tc.wantWalletQuota, reloadedUser.Quota)
		})
	}

	t.Run("zero_delta_settlement_ignores_canceled_request_context", func(t *testing.T) {
		_, user, _, _ := setupResearchControllerFixture(
			t,
			func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("unused"))}, nil
			},
			func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("unused"))}, nil
			},
		)
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 0).Error)
		require.NoError(t, model.DB.Create(&model.AppCreditWallet{
			UserID:         user.Id,
			PermanentQuota: 500_000,
			UpdatedAt:      time.Now().Unix(),
		}).Error)

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		reqCtx, cancel := context.WithCancel(context.Background())
		req := httptest.NewRequest(http.MethodPost, "/api/research/v1/video", nil).WithContext(reqCtx)
		req.Header.Set("X-Client-Surface", "ios")
		c.Request = req
		c.Set(common.RequestIdKey, "req-cancel-zero-delta")

		charge := makeResearchChargeCallback(c, user.Id)
		commit, _, rErr := charge(context.Background(), "douyin-video", 0.01)
		require.Nil(t, rErr)

		// Cancel the client HTTP context after upstream work succeeded but before commit runs.
		cancel()
		require.NoError(t, commit(0.01))

		var resv model.AppQuotaReservation
		require.NoError(t, model.DB.Where("reservation_key = ?", "req-cancel-zero-delta:research").First(&resv).Error)
		assert.Equal(t, model.AppReservationStatusSettled, resv.Status)
		var w model.AppCreditWallet
		require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&w).Error)
		assert.Equal(t, int64(500_000-upstreamUnitQuota), w.PermanentQuota)
	})

	t.Run("unknown_edition_header_does_not_route_to_app_billing", func(t *testing.T) {
		engine, user, grantedPAT, _ := setupResearchControllerFixture(
			t,
			func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("unused"))}, nil
			},
			func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("unused"))}, nil
			},
		)
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 0).Error)
		require.NoError(t, model.DB.Create(&model.AppCreditWallet{
			UserID:         user.Id,
			PermanentQuota: 500_000,
			UpdatedAt:      time.Now().Unix(),
		}).Error)

		req := httptest.NewRequest(http.MethodPost, "/api/research/v1/video", strings.NewReader(videoBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+grantedPAT)
		req.Header.Set("X-Client-Surface", "web")
		req.Header.Set("X-Starmiro-Edition", "invalid-edition")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)

		require.Equal(t, http.StatusPaymentRequired, rec.Code, rec.Body.String())
		assert.Contains(t, rec.Body.String(), "insufficient_balance")
	})

	t.Run("ios_app_fallback_charges_gateway_wallet", func(t *testing.T) {
		restoreFallback := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
			Enabled:                    true,
			AllowGatewayWalletFallback: true,
		})
		t.Cleanup(restoreFallback)

		engine, user, grantedPAT, _ := setupResearchControllerFixture(
			t,
			func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Header:     http.Header{"Content-Type": []string{"text/plain"}},
					Body:       io.NopCloser(strings.NewReader("unused")),
				}, nil
			},
			func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": []string{"application/json"}},
					Body: io.NopCloser(strings.NewReader(`{
						"code": 0,
						"data": {
							"aweme_detail": {
								"aweme_id": "7717150431624957210",
								"desc": "fallback test",
								"video": {"play_addr": {"url_list": ["https://v26-web.douyinvod.com/clip.mp4"]}}
							}
						}
					}`)),
				}, nil
			},
		)
		require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 500_000).Error)
		require.NoError(t, model.DB.Create(&model.AppCreditWallet{
			UserID:         user.Id,
			PermanentQuota: 0,
			UpdatedAt:      time.Now().Unix(),
		}).Error)

		req := httptest.NewRequest(http.MethodPost, "/api/research/v1/video", strings.NewReader(videoBody))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+grantedPAT)
		req.Header.Set("X-Client-Surface", "ios")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

		var reloadedUser model.User
		require.NoError(t, model.DB.First(&reloadedUser, user.Id).Error)
		assert.Equal(t, int(500_000-upstreamUnitQuota), reloadedUser.Quota)

		var w model.AppCreditWallet
		require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&w).Error)
		assert.Equal(t, int64(0), w.PermanentQuota)

		var resv model.AppQuotaReservation
		require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&resv).Error)
		assert.Equal(t, model.AppReservationStatusSettled, resv.Status)
	})
}
