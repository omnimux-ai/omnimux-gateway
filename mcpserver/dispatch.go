package mcpserver

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth2as"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

type dispatchCtxKey struct{}

type dispatchSetupFunc func(c *gin.Context)

var (
	internalEngineOnce sync.Once
	internalEngine     *gin.Engine
)

func getInternalDispatchEngine() *gin.Engine {
	internalEngineOnce.Do(func() {
		engine := gin.New()
		engine.Use(gin.Recovery())
		engine.Use(middleware.BodyStorageCleanup())
		engine.Use(func(c *gin.Context) {
			reqID := c.GetHeader("X-Request-Id")
			if reqID == "" {
				reqID = common.GetUUID()
			}
			c.Set(common.RequestIdKey, reqID)
			if setup, ok := c.Request.Context().Value(dispatchCtxKey{}).(dispatchSetupFunc); ok && setup != nil {
				setup(c)
			}
			c.Next()
			if capPtr, ok := c.Request.Context().Value(dispatchCaptureKey{}).(*settlementCapture); ok && capPtr != nil {
				if rawInfo, exists := common.GetContextKey(c, constant.ContextKeySyncSettledInfo); exists {
					if settled, ok := rawInfo.(*model.SyncRelaySettlement); ok && settled != nil {
						capPtr.Settlement = settled
						capPtr.HasSettled = true
					}
				} else if common.GetContextKeyBool(c, constant.ContextKeyCaptureSyncSettlement) {
					capPtr.SettledQuota = common.GetContextKeyInt(c, constant.ContextKeySyncSettledQuota)
				}
			}
		})

		// Internal account, usage, pricing views
		engine.GET("/internal/account/self", controller.GetSelf)
		engine.GET("/internal/account/subscription", controller.GetSubscriptionSelf)
		engine.GET("/internal/account/logs", controller.GetUserLogs)
		engine.GET("/internal/pricing", controller.GetPricing)

		// Files
		engine.GET("/api/v1/files/quota", controller.FileGetQuota)
		engine.POST("/api/v1/files/upload/url", controller.FileUploadURL)
		engine.POST("/api/v1/files/upload/presign", controller.FilePresignUpload)
		engine.POST("/api/v1/files/upload/confirm", controller.FileConfirmUpload)

		// Influencer catalog & CLI creation routes
		engine.GET("/api/influencer/presets", controller.ListInfluencerPresets)
		engine.GET("/api/influencer/styles", controller.GetInfluencerStyles)
		engine.GET("/api/reference-templates", controller.GetReferenceTemplates)
		engine.GET("/api/influencer/v1/options", controller.GetInfluencerCLIOptions)
		engine.GET("/api/influencer/v1/characters", controller.GetInfluencerCLICharacters)
		engine.GET("/api/influencer/v1/characters/:task_id", controller.GetInfluencerCLICharacter)
		engine.POST("/api/influencer/v1/characters", controller.PostInfluencerCLICharacter)
		engine.POST("/api/influencer/v1/characters/:task_id/multiview", controller.PostInfluencerCLIMultiView)
		engine.POST("/api/influencer/v1/styling", controller.PostInfluencerCLIStyling)
		engine.POST("/api/influencer/v1/videos", controller.PostInfluencerCLIVideo)
		engine.POST("/api/influencer/v1/videos/inspect", controller.PostInfluencerCLIVideoInspect)
		engine.POST("/api/influencer/v1/upscales", controller.PostInfluencerCLIUpscale)
		engine.POST("/api/influencer/v1/recreations/analyze", controller.PostInfluencerRecreateAnalyze)
		engine.GET("/api/influencer/v1/recreations/:task_id", controller.GetInfluencerRecreateAnalysis)
		engine.GET("/api/influencer/v1/tasks", controller.GetInfluencerCLITasks)
		engine.GET("/api/influencer/v1/tasks/:task_id", controller.GetInfluencerCLITask)
		engine.GET("/api/influencer/v1/requests/:request_id", controller.GetInfluencerCLIRequest)

		// Inspiration
		engine.GET("/api/inspiration/v1/categories", controller.InspirationListCategories)
		engine.GET("/api/inspiration/v1/inspirations", controller.InspirationList)
		engine.GET("/api/inspiration/v1/inspirations/:id", controller.InspirationGet)
		engine.GET("/api/inspiration/v1/tags", controller.InspirationListTags)
		engine.POST("/api/inspiration/v1/share", controller.InspirationShare)

		// Social (TikTok official draft mode)
		engine.GET("/api/social/v1/accounts", controller.SocialListAccounts)
		engine.GET("/api/social/v1/accounts/:id/creator-info", controller.SocialAccountCreatorInfo)
		engine.POST("/api/social/v1/media/presign", controller.SocialPresignMedia)
		engine.POST("/api/social/v1/posts", controller.SocialCreatePost)
		engine.GET("/api/social/v1/posts/:id", controller.SocialGetPost)

		// Research
		engine.POST("/api/research/v1/transcript", controller.ResearchTranscript)
		engine.POST("/api/research/v1/search", controller.ResearchSearch)
		engine.POST("/api/research/v1/channel", controller.ResearchChannel)
		engine.POST("/api/research/v1/comments", controller.ResearchComments)
		engine.POST("/api/research/v1/video", controller.ResearchVideo)

		// Relay routes (Token Slot Bridge populates Token context before Distribute)
		engine.POST("/v1/chat/completions", middleware.Distribute(), func(c *gin.Context) {
			controller.Relay(c, types.RelayFormatOpenAI)
		})
		engine.POST("/v1/responses",
			middleware.PinTaskPluginEndpoint(),
			middleware.PrepareTaskPluginEndpoint(),
			middleware.Distribute(),
			func(c *gin.Context) {
				controller.RelayTaskPluginEndpoint(c, func(c *gin.Context) {
					controller.Relay(c, types.RelayFormatOpenAIResponses)
				})
			},
		)
		engine.POST("/v1/images/generations",
			middleware.PinTaskPluginEndpoint(),
			middleware.PrepareTaskPluginEndpoint(),
			middleware.Distribute(),
			func(c *gin.Context) {
				controller.RelayTaskPluginEndpoint(c, controller.RelayImage)
			},
		)
		engine.POST("/v1/video/generations",
			middleware.PinTaskPluginEndpoint(),
			middleware.PrepareTaskPluginEndpoint(),
			middleware.SelectVideoTierGroup(),
			middleware.Distribute(),
			func(c *gin.Context) {
				controller.RelayTaskPluginEndpoint(c, controller.RelayTask)
			},
		)
		engine.GET("/v1/video/generations/:task_id", middleware.Distribute(), controller.RelayTaskFetch)

		internalEngine = engine
	})
	return internalEngine
}

type dispatchCaptureKey struct{}

type settlementCapture struct {
	HasSettled   bool
	SettledQuota int
	Settlement   *model.SyncRelaySettlement
}

type dispatchResult struct {
	Status       int
	Body         []byte
	JSON         map[string]any
	HasSettled   bool
	SettledQuota int
	Settlement   *model.SyncRelaySettlement
}

func injectGrantUserContext(verified *oauth2as.VerifiedGrant, influencerCreation bool) dispatchSetupFunc {
	return func(c *gin.Context) {
		if verified == nil || verified.User == nil {
			return
		}
		c.Set("id", verified.User.Id)
		c.Set("username", verified.User.Username)
		c.Set("role", verified.User.Role)
		c.Set("group", verified.User.Group)
		c.Set("user_group", verified.User.Group)
		verified.User.WriteContext(c)
		c.Set("use_access_token", false)
		c.Set("omnimux_oauth_grant_id", verified.Grant.GrantID)
		c.Set("omnimux_oauth_scopes", verified.Scopes)
		if influencerCreation {
			// Influencer creation APIs expect access_token_id == 0 unless using a PAT
			// in user_access_tokens; OAuth MCP enforces influencer_creation:write here.
			c.Set("influencer_creation_api", true)
			c.Set("access_token_id", 0)
		}
	}
}

func injectRelayTokenContext(verified *oauth2as.VerifiedGrant, token *model.Token, requestedGroup string) dispatchSetupFunc {
	return func(c *gin.Context) {
		if verified == nil || verified.User == nil || token == nil {
			return
		}
		c.Set("id", verified.User.Id)
		c.Set("username", verified.User.Username)
		c.Set("role", verified.User.Role)
		c.Set("group", verified.User.Group)
		c.Set("user_group", verified.User.Group)
		verified.User.WriteContext(c)
		userGroup := verified.User.Group
		tokenGroup := token.Group
		if requestedGroup != "" {
			userGroup = requestedGroup
		} else if tokenGroup != "" {
			if _, ok := service.GetUserUsableGroups(userGroup)[tokenGroup]; ok {
				if ratio_setting.ContainsGroupRatio(tokenGroup) || tokenGroup == "auto" {
					userGroup = tokenGroup
				}
			}
		}
		common.SetContextKey(c, constant.ContextKeyUsingGroup, userGroup)
		common.SetContextKey(c, constant.ContextKeyCaptureSyncSettlement, true)
		_ = middleware.SetupContextForToken(c, token)
	}
}

func dispatchRequest(ctx context.Context, method, pathWithQuery string, bodyObj any, headers map[string]string, setup dispatchSetupFunc) (*dispatchResult, error) {
	var bodyReader *bytes.Reader
	if bodyObj != nil {
		raw, err := common.Marshal(bodyObj)
		if err != nil {
			return nil, err
		}
		bodyReader = bytes.NewReader(raw)
	} else {
		bodyReader = bytes.NewReader(nil)
	}
	capture := &settlementCapture{}
	reqCtx := context.WithValue(ctx, dispatchCtxKey{}, setup)
	reqCtx = context.WithValue(reqCtx, dispatchCaptureKey{}, capture)
	req, err := http.NewRequestWithContext(reqCtx, method, pathWithQuery, bodyReader)
	if err != nil {
		return nil, err
	}
	if bodyObj != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	getInternalDispatchEngine().ServeHTTP(rec, req)

	rawBody := rec.Body.Bytes()
	res := &dispatchResult{
		Status:       rec.Code,
		Body:         rawBody,
		HasSettled:   capture.HasSettled,
		SettledQuota: capture.SettledQuota,
		Settlement:   capture.Settlement,
	}
	if len(rawBody) > 0 {
		var parsed map[string]any
		if err := common.Unmarshal(rawBody, &parsed); err == nil {
			res.JSON = parsed
		}
	}
	return res, nil
}

// Per-grant rate limiter & concurrency bulkhead.
const (
	grantWindowLimit      = 120
	grantHeavyWindowLimit = 30
	grantWindowDuration   = time.Minute
	grantMaxHeavyInFlight = 4
)

type grantLimiterState struct {
	mu           sync.Mutex
	calls        []time.Time
	heavyCalls   []time.Time
	heavyInUse   int
	windowLimit  int
	heavyLimit   int
	heavyMaxConc int
}

var grantLimiters struct {
	mu sync.Mutex
	m  map[string]*grantLimiterState
}

// ResetGuardsForTest clears in-process rate limiters and task caches (test helper).
func ResetGuardsForTest() {
	grantLimiters.mu.Lock()
	grantLimiters.m = nil
	grantLimiters.mu.Unlock()

	taskGetCache.mu.Lock()
	taskGetCache.entries = nil
	taskGetCache.mu.Unlock()
}

func getGrantLimiter(grantID string) *grantLimiterState {
	grantLimiters.mu.Lock()
	defer grantLimiters.mu.Unlock()
	if grantLimiters.m == nil {
		grantLimiters.m = make(map[string]*grantLimiterState)
	}
	st, ok := grantLimiters.m[grantID]
	if !ok {
		st = &grantLimiterState{
			windowLimit:  grantWindowLimit,
			heavyLimit:   grantHeavyWindowLimit,
			heavyMaxConc: grantMaxHeavyInFlight,
		}
		grantLimiters.m[grantID] = st
	}
	return st
}

func acquireGrantSlot(grantID string, heavy bool) (release func(), failure *toolFailure) {
	st := getGrantLimiter(grantID)
	st.mu.Lock()
	defer st.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-grantWindowDuration)
	st.calls = pruneTimes(st.calls, cutoff)
	if len(st.calls) >= st.windowLimit {
		return nil, &toolFailure{
			Code:    "rate_limited",
			Status:  http.StatusTooManyRequests,
			Message: "Rate limit exceeded for this OAuth grant; retry shortly.",
			Details: map[string]any{"retry_after_seconds": 5},
		}
	}
	if heavy {
		st.heavyCalls = pruneTimes(st.heavyCalls, cutoff)
		if len(st.heavyCalls) >= st.heavyLimit {
			return nil, &toolFailure{
				Code:    "heavy_rate_limited",
				Status:  http.StatusTooManyRequests,
				Message: "Heavy execution rate limit exceeded for this OAuth grant; retry shortly.",
				Details: map[string]any{"retry_after_seconds": 10},
			}
		}
		if st.heavyInUse >= st.heavyMaxConc {
			return nil, &toolFailure{
				Code:    "concurrency_limit_exceeded",
				Status:  http.StatusTooManyRequests,
				Message: fmt.Sprintf("Maximum concurrent executions (%d) reached for this OAuth grant.", st.heavyMaxConc),
				Details: map[string]any{"retry_after_seconds": 2},
			}
		}
		st.heavyCalls = append(st.heavyCalls, now)
		st.heavyInUse++
	}
	st.calls = append(st.calls, now)

	return func() {
		if !heavy {
			return
		}
		st.mu.Lock()
		if st.heavyInUse > 0 {
			st.heavyInUse--
		}
		st.mu.Unlock()
	}, nil
}

func pruneTimes(items []time.Time, cutoff time.Time) []time.Time {
	idx := 0
	for _, ts := range items {
		if ts.After(cutoff) {
			items[idx] = ts
			idx++
		}
	}
	return items[:idx]
}

// 2-second TTL short cache strictly for omnimux_task_get polling.
const taskGetCacheTTL = 2 * time.Second

type cachedTaskEntry struct {
	payload   map[string]any
	expiresAt time.Time
}

var taskGetCache struct {
	mu      sync.Mutex
	entries map[string]cachedTaskEntry
}

func getCachedTask(userID int, kind, id string) (map[string]any, bool) {
	key := fmt.Sprintf("%d|%s|%s", userID, kind, id)
	now := time.Now()
	taskGetCache.mu.Lock()
	defer taskGetCache.mu.Unlock()
	if taskGetCache.entries == nil {
		return nil, false
	}
	entry, ok := taskGetCache.entries[key]
	if !ok || !entry.expiresAt.After(now) {
		delete(taskGetCache.entries, key)
		return nil, false
	}
	return entry.payload, true
}

func setCachedTask(userID int, kind, id string, payload map[string]any) {
	if payload == nil {
		return
	}
	key := fmt.Sprintf("%d|%s|%s", userID, kind, id)
	now := time.Now()
	taskGetCache.mu.Lock()
	if taskGetCache.entries == nil {
		taskGetCache.entries = make(map[string]cachedTaskEntry)
	}
	// Keep cache bounded without needing background goroutines.
	if len(taskGetCache.entries) > 1024 {
		for k, v := range taskGetCache.entries {
			if !v.expiresAt.After(now) {
				delete(taskGetCache.entries, k)
			}
		}
	}
	taskGetCache.entries[key] = cachedTaskEntry{
		payload:   payload,
		expiresAt: now.Add(taskGetCacheTTL),
	}
	taskGetCache.mu.Unlock()
}

// Secret scrubbing before returning payloads or errors to external agents.
var (
	secretSKPattern     = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}\b`)
	secretOMXPattern    = regexp.MustCompile(`\bomx_[A-Za-z0-9_.-]{8,}\b`)
	secretBearerPattern = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9._~+/=-]{12,}`)
	secretQueryPattern  = regexp.MustCompile(`(?i)([?&](?:token|key|secret|signature|x-amz-signature|x-amz-security-token|access_token|api_key)=)[^&\s"'<>]+`)
)

func redactString(raw string, scrubQuery bool) string {
	if raw == "" {
		return raw
	}
	s := secretSKPattern.ReplaceAllString(raw, "sk-***")
	s = secretOMXPattern.ReplaceAllString(s, "omx_***")
	s = secretBearerPattern.ReplaceAllString(s, "Bearer ***")
	if scrubQuery {
		s = secretQueryPattern.ReplaceAllString(s, "${1}***")
	}
	return s
}

func redactSecrets(raw string) string {
	return redactString(raw, true)
}

func redactValue(v any, scrubQuery bool) any {
	switch val := v.(type) {
	case string:
		return redactString(val, scrubQuery)
	case []string:
		out := make([]string, len(val))
		for i, elem := range val {
			out[i] = redactString(elem, scrubQuery)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(val))
		for i, elem := range val {
			if cleaned, ok := redactValue(elem, scrubQuery).(map[string]any); ok {
				out[i] = cleaned
			}
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = redactValue(elem, scrubQuery)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, elem := range val {
			out[k] = redactValue(elem, scrubQuery)
		}
		return out
	default:
		return v
	}
}

func buildQueryPath(base string, params url.Values) string {
	if len(params) == 0 {
		return base
	}
	encoded := params.Encode()
	if encoded == "" {
		return base
	}
	return base + "?" + encoded
}
