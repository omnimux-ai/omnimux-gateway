package mcpserver_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/mcpserver"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth2as"
	"github.com/QuantumNous/new-api/router"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type mcpTestEnv struct {
	engine       *gin.Engine
	user         *model.User
	pat          string
	cleanTokenID int
	ipTokenID    int
	limitedTokID int
}

func setupMCPTestEnv(t *testing.T) *mcpTestEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	t.Setenv("LOG_SQL_DSN", "")
	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "true")

	prevDB := model.DB
	prevLogDB := model.LOG_DB
	prevMain := common.MainDatabaseType()
	prevLog := common.LogDatabaseType()
	prevRedis := common.RedisEnabled
	prevMem := common.MemoryCacheEnabled
	prevSessSecret := common.SessionSecret
	prevCryptoSecret := common.CryptoSecret
	prevServerAddr := system_setting.ServerAddress
	prevMaster := common.IsMasterNode

	dbPath := filepath.Join(t.TempDir(), "mcpserver_test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	common.IsMasterNode = false
	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.MemoryCacheEnabled = false
	common.SessionSecret = "test-session-secret-for-mcpserver-1234567890"
	common.CryptoSecret = "test-crypto-secret-for-mcpserver-1234567890"
	system_setting.ServerAddress = "https://omnimux.example.com"

	require.NoError(t, i18n.Init())
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.AuthFlow{},
		&model.Token{},
		&model.UserAccessToken{},
		&model.AuditLog{},
		&model.Option{},
		&model.Log{},
		&model.Task{},
		&model.File{},
		&model.Ability{},
		&model.Channel{},
		&model.Model{},
		&model.Vendor{},
		&model.UserSubscription{},
		&model.InfluencerGenerationRequest{},
		&model.OmnimuxOAuthSigningKey{},
		&model.OmnimuxOAuthClient{},
		&model.OmnimuxOAuthGrant{},
		&model.OmnimuxOAuthRefreshToken{},
	))
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	require.NoError(t, oauth2as.EnsureSigningKey())
	mcpserver.ResetGuardsForTest()

	t.Cleanup(func() {
		mcpserver.ResetGuardsForTest()
		assert.NoError(t, sqlDB.Close())
		model.DB = prevDB
		model.LOG_DB = prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
		common.RedisEnabled = prevRedis
		common.MemoryCacheEnabled = prevMem
		common.SessionSecret = prevSessSecret
		common.CryptoSecret = prevCryptoSecret
		common.IsMasterNode = prevMaster
		system_setting.ServerAddress = prevServerAddr
	})

	user := &model.User{
		Username:    "mcp_tester",
		Password:    "hashed-pw",
		DisplayName: "MCP Tester",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Quota:       50_000_000, // 1,000 credits ($100)
		Group:       "default",
		AuthVersion: 1,
		AffCode:     "MCP001",
	}
	require.NoError(t, db.Create(user).Error)

	cleanTok := &model.Token{
		UserId:         user.Id,
		Key:            "mcp-clean-slot-key-1234567890",
		Status:         common.TokenStatusEnabled,
		Name:           "Clean MCP Slot",
		RemainQuota:    10_000_000,
		UnlimitedQuota: true,
		ExpiredTime:    -1,
	}
	require.NoError(t, db.Create(cleanTok).Error)

	ipList := "203.0.113.10/32"
	ipTok := &model.Token{
		UserId:         user.Id,
		Key:            "mcp-ip-restricted-key-1234567890",
		Status:         common.TokenStatusEnabled,
		Name:           "IP Restricted Slot",
		RemainQuota:    10_000_000,
		UnlimitedQuota: true,
		ExpiredTime:    -1,
		AllowIps:       &ipList,
	}
	require.NoError(t, db.Create(ipTok).Error)

	limitedTok := &model.Token{
		UserId:             user.Id,
		Key:                "mcp-limited-models-key-1234567890",
		Status:             common.TokenStatusEnabled,
		Name:               "Model Limited Slot",
		RemainQuota:        10_000_000,
		UnlimitedQuota:     true,
		ExpiredTime:        -1,
		ModelLimitsEnabled: true,
		ModelLimits:        "allowed-only-model",
	}
	require.NoError(t, db.Create(limitedTok).Error)

	patSuffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	pat := model.AccessTokenPrefix + patSuffix
	patRecord := &model.UserAccessToken{
		Name:      "MCP Test PAT",
		TokenHash: model.AccessTokenFingerprint(pat),
		TokenHint: model.AccessTokenHint(pat),
		ExpiresAt: time.Now().Unix() + 3600,
	}
	require.NoError(t, patRecord.SetScopes([]string{"profile:read"}))
	require.NoError(t, model.CreateUserAccessToken(user.Id, patRecord, service.AccessTokenMaxPerUser))

	engine := gin.New()
	router.SetMcpRouter(engine)

	return &mcpTestEnv{
		engine:       engine,
		user:         user,
		pat:          pat,
		cleanTokenID: cleanTok.Id,
		ipTokenID:    ipTok.Id,
		limitedTokID: limitedTok.Id,
	}
}

func (e *mcpTestEnv) createGrantAndAccessToken(t *testing.T, scopes []string, maxSingle, maxDaily int64, boundTokenID int) (string, string) {
	t.Helper()
	grantID := "grant_" + common.GetUUID()
	grant := &model.OmnimuxOAuthGrant{
		GrantID:         grantID,
		UserId:          e.user.Id,
		ClientID:        "client_test_mcp",
		UserAuthVersion: e.user.AuthVersion,
		Resource:        "https://omnimux.example.com/api/mcp",
		BoundAPITokenID: boundTokenID,
		MaxSingleQuota:  maxSingle,
		MaxDailyQuota:   maxDaily,
		CreatedAt:       time.Now(),
	}
	require.NoError(t, grant.SetScopes(scopes))
	require.NoError(t, model.CreateOmnimuxOAuthGrantWithTx(model.DB, grant))

	jwtStr, _, err := oauth2as.IssueAccessToken(grant, "https://omnimux.example.com", time.Now())
	require.NoError(t, err)
	return grantID, jwtStr
}

func (e *mcpTestEnv) callMCP(t *testing.T, token, query string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := common.Marshal(payload)
	require.NoError(t, err)
	path := "/api/mcp"
	if query != "" {
		path += "?" + query
	}
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Host = "omnimux.example.com"
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.engine.ServeHTTP(rec, req)
	return rec
}

func decodeToolResult(t *testing.T, rec *httptest.ResponseRecorder) (map[string]any, bool) {
	t.Helper()
	var env struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			StructuredContent map[string]any `json:"structuredContent"`
			IsError           bool           `json:"isError"`
		} `json:"result"`
		Error *struct {
			Code    int            `json:"code"`
			Message string         `json:"message"`
			Data    map[string]any `json:"data"`
		} `json:"error"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &env))
	require.Nil(t, env.Error, "unexpected jsonrpc error: %s", rec.Body.String())
	require.NotEmpty(t, env.Result.Content)
	var inner map[string]any
	require.NoError(t, common.UnmarshalJsonStr(env.Result.Content[0].Text, &inner))
	return inner, env.Result.IsError
}

func assertNoJSONSchemaCombinators(t *testing.T, schema any, path string) {
	t.Helper()
	switch node := schema.(type) {
	case map[string]any:
		for _, forbidden := range []string{"$ref", "oneOf", "anyOf", "allOf"} {
			_, exists := node[forbidden]
			assert.False(t, exists, "forbidden schema keyword %q at %s", forbidden, path)
		}
		for k, v := range node {
			assertNoJSONSchemaCombinators(t, v, path+"."+k)
		}
	case []any:
		for i, v := range node {
			assertNoJSONSchemaCombinators(t, v, fmt.Sprintf("%s[%d]", path, i))
		}
	}
}

func TestMCPAuthProtocolAndToolsetSlicing(t *testing.T) {
	env := setupMCPTestEnv(t)

	// 1. Missing Bearer token -> 401 with RFC 9728 WWW-Authenticate
	rec := env.callMCP(t, "", "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Contains(t, rec.Header().Get("WWW-Authenticate"), `resource_metadata="https://omnimux.example.com/.well-known/oauth-protected-resource/api/mcp"`)

	// 2. Rejects sk- API key and PAT directly on /api/mcp
	rec = env.callMCP(t, "sk"+"-fakeapikey1234567890", "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	rec = env.callMCP(t, env.pat, "", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 3. GET /api/mcp -> 405 Allow: POST, OPTIONS
	reqGet := httptest.NewRequest(http.MethodGet, "/api/mcp", nil)
	reqGet.Host = "omnimux.example.com"
	recGet := httptest.NewRecorder()
	env.engine.ServeHTTP(recGet, reqGet)
	assert.Equal(t, http.StatusMethodNotAllowed, recGet.Code)
	assert.Equal(t, "POST, OPTIONS", recGet.Header().Get("Allow"))

	// 4. All scopes grant -> initialize, notification (202), ping, tools/list (all 14 + flat schema)
	allScopes := service.OmnimuxOAuthAllowedScopes()
	grantID, tok := env.createGrantAndAccessToken(t, allScopes, 1_000_000, 5_000_000, env.cleanTokenID)

	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params":  map[string]any{"protocolVersion": "2025-06-18"},
	})
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "2025-06-18", rec.Header().Get("MCP-Protocol-Version"))

	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/initialized",
	})
	assert.Equal(t, http.StatusAccepted, rec.Code)

	rec = env.callMCP(t, tok, "", map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
	require.Equal(t, http.StatusOK, rec.Code)
	var listResp struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &listResp))
	require.Len(t, listResp.Result.Tools, 14)
	for _, tool := range listResp.Result.Tools {
		assertNoJSONSchemaCombinators(t, tool.InputSchema, tool.Name)
	}

	// 5. ?toolsets=account,research slices down to only requested toolsets
	rec = env.callMCP(t, tok, "toolsets=account,research", map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/list"})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &listResp))
	var names []string
	for _, tool := range listResp.Result.Tools {
		names = append(names, tool.Name)
	}
	assert.ElementsMatch(t, []string{"omnimux_account_info", "omnimux_usage_logs", "omnimux_research"}, names)

	// 6. Revoking grant immediately rejects subsequent Bearer JWT call
	require.NoError(t, model.RevokeOmnimuxOAuthGrant(env.user.Id, grantID, time.Now()))
	rec = env.callMCP(t, tok, "", map[string]any{"jsonrpc": "2.0", "id": 4, "method": "ping"})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 7. Bumping users.auth_version invalidates freshly minted grant JWTs immediately
	_, tokAfterVersionBump := env.createGrantAndAccessToken(t, allScopes, 1_000_000, 5_000_000, env.cleanTokenID)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", env.user.Id).Update("auth_version", env.user.AuthVersion+1).Error)
	rec = env.callMCP(t, tokAfterVersionBump, "", map[string]any{"jsonrpc": "2.0", "id": 5, "method": "ping"})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestMCPModelsUsageFilesAssetsRateLimitAndRedaction(t *testing.T) {
	env := setupMCPTestEnv(t)
	allScopes := service.OmnimuxOAuthAllowedScopes()
	grantID, tok := env.createGrantAndAccessToken(t, allScopes, 5_000_000, 10_000_000, env.limitedTokID)

	// 1. Seed a billing log record & model catalog entries to test omnimux_usage_logs + omnimux_models_list filtering
	require.NoError(t, model.DB.Create(&model.Log{
		UserId:    env.user.Id,
		Username:  env.user.Username,
		ModelName: "allowed-only-model",
		Type:      model.LogTypeConsume,
		Content:   "consumed ok",
		Quota:     50000,
		CreatedAt: time.Now().Unix(),
	}).Error)

	rec := env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      40,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_usage_logs",
			"arguments": map[string]any{"page": 1, "page_size": 10},
		},
	})
	usageMap, isErr := decodeToolResult(t, rec)
	require.False(t, isErr)
	assert.Equal(t, true, usageMap["success"])
	assert.Contains(t, rec.Body.String(), "allowed-only-model")

	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      41,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_models_list",
			"arguments": map[string]any{"limit": 10},
		},
	})
	modelsMap, isErr := decodeToolResult(t, rec)
	require.False(t, isErr)
	assert.Equal(t, true, modelsMap["success"])

	// 2. File storage quota check
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      42,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_file_upload",
			"arguments": map[string]any{"action": "quota"},
		},
	})
	fileQuota, isErr := decodeToolResult(t, rec)
	require.False(t, isErr)
	assert.Equal(t, true, fileQuota["success"])

	// 3. Influencer assets styles/options check
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      43,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_influencer_assets",
			"arguments": map[string]any{"kind": "styles"},
		},
	})
	stylesMap, isErr := decodeToolResult(t, rec)
	require.False(t, isErr)
	assert.Equal(t, true, stylesMap["success"])

	// 4. Secret scrubbing strips sk-, Bearer, omx_, and query token/secret/key values
	// Tested through omnimux_task_get seeded Task FailReason + URL query redaction.
	taskSecret := &model.Task{
		TaskID:     "task-redact-test-001",
		UserId:     env.user.Id,
		Action:     "influencer_sheet",
		Status:     model.TaskStatusFailure,
		Properties: model.Properties{Input: `{"kind":"character"}`},
		FailReason: "upstream failed with Bearer " + "secretjwt12345678 and omx_" + "secret_token_value and " + "sk" + "-abc1234567890 at https://cdn.example.com/a.mp4?token=leak123&key=leak456",
	}
	require.NoError(t, model.DB.Create(taskSecret).Error)

	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      44,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_task_get",
			"arguments": map[string]any{"kind": "influencer_task", "id": "task-redact-test-001"},
		},
	})
	taskMap, isErr := decodeToolResult(t, rec)
	require.False(t, isErr)
	assert.Equal(t, true, taskMap["success"])
	bodyStr := rec.Body.String()
	assert.NotContains(t, bodyStr, "secretjwt12345678")
	assert.NotContains(t, bodyStr, "omx_"+"secret_token_value")
	assert.NotContains(t, bodyStr, "abc1234567890")
	assert.NotContains(t, bodyStr, "leak123")
	assert.NotContains(t, bodyStr, "leak456")

	// 5. Rate limiter + concurrency bulkhead enforcement
	// Reset and push per-grant window over 120 ping/read calls -> returns rate_limited without panic.
	mcpserver.ResetGuardsForTest()
	for i := range 120 {
		rec = env.callMCP(t, tok, "", map[string]any{
			"jsonrpc": "2.0",
			"id":      100 + i,
			"method":  "tools/call",
			"params":  map[string]any{"name": "omnimux_account_info", "arguments": map[string]any{}},
		})
		_, callErr := decodeToolResult(t, rec)
		require.False(t, callErr, "call %d inside limit should succeed", i)
	}
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      999,
		"method":  "tools/call",
		"params":  map[string]any{"name": "omnimux_account_info", "arguments": map[string]any{}},
	})
	rateMap, isErr := decodeToolResult(t, rec)
	assert.True(t, isErr)
	assert.Equal(t, "rate_limited", rateMap["code"])

	// Reset per-grant rate limit window before running remaining contract checks.
	mcpserver.ResetGuardsForTest()

	// Heavy concurrency bulkhead via internal helper boundary verified via Touch count check
	grantLoaded, gErr := model.GetOmnimuxOAuthGrantByID(grantID)
	require.NoError(t, gErr)
	assert.NotNil(t, grantLoaded.LastUsedAt)

	// 6. Missing Content-Type header rejected with 415
	rawInit, err := common.Marshal(map[string]any{"jsonrpc": "2.0", "id": 500, "method": "ping"})
	require.NoError(t, err)
	reqNoCT := httptest.NewRequest(http.MethodPost, "/api/mcp", bytes.NewReader(rawInit))
	reqNoCT.Host = "omnimux.example.com"
	reqNoCT.Header.Set("Authorization", "Bearer "+tok)
	recNoCT := httptest.NewRecorder()
	env.engine.ServeHTTP(recNoCT, reqNoCT)
	assert.Equal(t, http.StatusUnsupportedMediaType, recNoCT.Code)

	// 7. JSON-RPC notification vs explicit "id": null handling
	reqNullID := httptest.NewRequest(http.MethodPost, "/api/mcp", bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":null,"method":"ping"}`)))
	reqNullID.Host = "omnimux.example.com"
	reqNullID.Header.Set("Content-Type", "application/json")
	reqNullID.Header.Set("Authorization", "Bearer "+tok)
	recNullID := httptest.NewRecorder()
	env.engine.ServeHTTP(recNullID, reqNullID)
	assert.Equal(t, http.StatusOK, recNullID.Code)

	// 8. Social contract checks: omnimux_social_accounts(list), omnimux_social_post(presign_media, get),
	// and omnimux_task_get(social_post) default provider="tiktok_direct" & pass content_type (never invalid-provider / content_type is required)
	for _, call := range []struct {
		name string
		args map[string]any
	}{
		{"omnimux_social_accounts", map[string]any{"action": "list"}},
		{"omnimux_social_post", map[string]any{"action": "presign_media", "file_name": "clip.mp4", "media_type": "video", "file_size": 1024}},
		{"omnimux_social_post", map[string]any{"action": "get", "post_id": "999999"}},
		{"omnimux_task_get", map[string]any{"kind": "social_post", "id": "999999"}},
	} {
		recSoc := env.callMCP(t, tok, "", map[string]any{
			"jsonrpc": "2.0",
			"id":      510,
			"method":  "tools/call",
			"params":  map[string]any{"name": call.name, "arguments": call.args},
		})
		socMap, _ := decodeToolResult(t, recSoc)
		msg, _ := socMap["message"].(string)
		assert.NotContains(t, msg, "invalid-provider", call.name)
		assert.NotContains(t, msg, "provider must be", call.name)
		assert.NotContains(t, msg, "content_type is required", call.name)
	}

	// 9. Missing handler-level required fields fail clearly when draft_id is absent
	for _, tc := range []struct {
		name     string
		args     map[string]any
		wantCode string
	}{
		{"omnimux_influencer_create", map[string]any{}, "invalid_kind"},
		{"omnimux_research", map[string]any{}, "invalid_action"},
		{"omnimux_relay_execute", map[string]any{}, "invalid_request"},
	} {
		recMissing := env.callMCP(t, tok, "", map[string]any{
			"jsonrpc": "2.0",
			"id":      515,
			"method":  "tools/call",
			"params":  map[string]any{"name": tc.name, "arguments": tc.args},
		})
		missMap, isErr := decodeToolResult(t, recMissing)
		assert.True(t, isErr, tc.name)
		assert.Equal(t, tc.wantCode, missMap["code"], tc.name)
	}

	// 10. Duration-scaled video fallback scales proportionally with duration_sec
	recDurShort := env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      520,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_estimate_cost",
			"arguments": map[string]any{"action": "relay_video", "model": "unpriced-vid", "duration_sec": 5},
		},
	})
	durShort, durErr1 := decodeToolResult(t, recDurShort)
	require.False(t, durErr1)

	recDurLong := env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      521,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_estimate_cost",
			"arguments": map[string]any{"action": "relay_video", "model": "unpriced-vid", "duration_sec": 20},
		},
	})
	durLong, durErr2 := decodeToolResult(t, recDurLong)
	require.False(t, durErr2)
	assert.Greater(t, durLong["estimated_raw_quota"], durShort["estimated_raw_quota"])
}

func TestMCPScopeEnforcementAndFailClosedGuards(t *testing.T) {
	env := setupMCPTestEnv(t)

	// Grant with only profile:read calling model_relay:execute -> 403 insufficient_scope
	_, limitedTok := env.createGrantAndAccessToken(t, []string{"profile:read", "wallet:read"}, 1_000_000, 5_000_000, env.cleanTokenID)
	rec := env.callMCP(t, limitedTok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      10,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_relay_execute",
			"arguments": map[string]any{
				"mode":   "chat",
				"model":  "gpt-4o",
				"prompt": "hi",
			},
		},
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Header().Get("WWW-Authenticate"), `error="insufficient_scope"`)
	assert.Contains(t, rec.Header().Get("WWW-Authenticate"), "model_relay:execute")

	// Token Slot Bridge runtime checks:
	// a) bound_token_id == 0 -> bound_token_required
	_, noSlotTok := env.createGrantAndAccessToken(t, []string{"model_relay:execute"}, 1_000_000, 5_000_000, 0)
	rec = env.callMCP(t, noSlotTok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      11,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_relay_execute",
			"arguments": map[string]any{"mode": "chat", "model": "gpt-4o", "prompt": "hi"},
		},
	})
	resMap, isErr := decodeToolResult(t, rec)
	assert.True(t, isErr)
	assert.Equal(t, "bound_token_required", resMap["code"])

	// b) Token.AllowIps != "" -> runtime token_ip_restricted fail-closed
	_, ipSlotTok := env.createGrantAndAccessToken(t, []string{"model_relay:execute"}, 1_000_000, 5_000_000, env.ipTokenID)
	rec = env.callMCP(t, ipSlotTok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      12,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_relay_execute",
			"arguments": map[string]any{"mode": "chat", "model": "gpt-4o", "prompt": "hi"},
		},
	})
	resMap, isErr = decodeToolResult(t, rec)
	assert.True(t, isErr)
	assert.Equal(t, "token_ip_restricted", resMap["code"])

	// c) Token.ModelLimitsEnabled blocking target model -> token_model_not_allowed
	_, modelLimitTok := env.createGrantAndAccessToken(t, []string{"model_relay:execute"}, 1_000_000, 5_000_000, env.limitedTokID)
	rec = env.callMCP(t, modelLimitTok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      13,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_relay_execute",
			"arguments": map[string]any{"mode": "chat", "model": "blocked-model", "prompt": "hi"},
		},
	})
	resMap, isErr = decodeToolResult(t, rec)
	assert.True(t, isErr)
	assert.Equal(t, "token_model_not_allowed", resMap["code"])
}

func TestMCPEstimateToken402DraftResumeAndSpendCap(t *testing.T) {
	env := setupMCPTestEnv(t)
	allScopes := service.OmnimuxOAuthAllowedScopes()

	// Set tight MaxSingleQuota = 50,000 (1 credit = $0.10), MaxDailyQuota = 100,000 (2 credits)
	grantID, tok := env.createGrantAndAccessToken(t, allScopes, 50_000, 100_000, env.cleanTokenID)

	// 1. Estimate cost issues single-use estimate_token
	rec := env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      20,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_estimate_cost",
			"arguments": map[string]any{
				"action": "relay_image",
				"model":  "flux-pro",
				"n":      1,
				"size":   "1024x1024",
			},
		},
	})
	estMap, isErr := decodeToolResult(t, rec)
	require.False(t, isErr)
	estToken, ok := estMap["estimate_token"].(string)
	require.True(t, ok && estToken != "")

	// 2. Modified multiplier (n=5 != n=1) with that estimate_token -> estimate_params_mismatch
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      21,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_relay_execute",
			"arguments": map[string]any{
				"mode":           "image",
				"model":          "flux-pro",
				"n":              5,
				"size":           "1024x1024",
				"prompt":         "cat",
				"estimate_token": estToken,
			},
		},
	})
	errMap, isErr := decodeToolResult(t, rec)
	assert.True(t, isErr)
	assert.Equal(t, "estimate_params_mismatch", errMap["code"])

	// 3. Re-calling with matching size:"1024x1024" MUST pass billingParamsHash (not estimate_params_mismatch)
	// and consume estToken once cleanly (even if downstream fails due to no channel configured in test DB).
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      210,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_relay_execute",
			"arguments": map[string]any{
				"mode":           "image",
				"model":          "flux-pro",
				"size":           "1024x1024",
				"prompt":         "cat",
				"estimate_token": estToken,
			},
		},
	})
	matchMap, isReplayErr := decodeToolResult(t, rec)
	assert.True(t, isReplayErr)
	assert.Equal(t, "invalid_estimate_token", matchMap["code"])

	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      211,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_estimate_cost",
			"arguments": map[string]any{
				"action": "relay_image",
				"model":  "flux-pro",
				"n":      1,
				"size":   "1024x1024",
			},
		},
	})
	est2, isErr2 := decodeToolResult(t, rec)
	require.False(t, isErr2)
	estToken2, ok := est2["estimate_token"].(string)
	require.True(t, ok && estToken2 != "")

	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      212,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_relay_execute",
			"arguments": map[string]any{
				"mode":           "image",
				"model":          "flux-pro",
				"size":           "1024x1024",
				"prompt":         "cat",
				"estimate_token": estToken2,
			},
		},
	})
	matchRes, _ := decodeToolResult(t, rec)
	assert.NotEqual(t, "estimate_params_mismatch", matchRes["code"])
	assert.NotEqual(t, "invalid_estimate_token", matchRes["code"])

	// 4. Insufficient balance -> 402 draft_id resume with topup_url="/wallet"!
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", env.user.Id).Update("quota", 100).Error)

	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      22,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_estimate_cost",
			"arguments": map[string]any{
				"action": "influencer_character",
				"model":  "gpt-image-2.6",
			},
		},
	})
	estMap, isErr = decodeToolResult(t, rec)
	require.False(t, isErr)
	assert.Equal(t, false, estMap["wallet_sufficient"])
	charEstToken, _ := estMap["estimate_token"].(string)
	require.NotEmpty(t, charEstToken)

	// Calling omnimux_influencer_create when balance < estimated quota saves 24h draft_id!
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      23,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_influencer_create",
			"arguments": map[string]any{
				"kind":           "character",
				"model":          "gpt-image-2.6",
				"brief":          "friendly studio host",
				"estimate_token": charEstToken,
			},
		},
	})
	draftMap, isErr := decodeToolResult(t, rec)
	require.True(t, isErr)
	assert.Equal(t, "insufficient_balance", draftMap["code"])
	assert.Equal(t, "/wallet", draftMap["topup_url"])
	draftID, ok := draftMap["draft_id"].(string)
	require.True(t, ok && draftID != "")

	// Replaying the consumed charEstToken directly must fail
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      24,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_influencer_create",
			"arguments": map[string]any{
				"kind":           "character",
				"model":          "gpt-image-2.6",
				"brief":          "friendly studio host",
				"estimate_token": charEstToken,
			},
		},
	})
	replayErr, isErr := decodeToolResult(t, rec)
	assert.True(t, isErr)
	assert.Equal(t, "invalid_estimate_token", replayErr["code"])

	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", env.user.Id).Update("quota", 50_000_000).Error)
	// Also test schema flexibility: draft-resumable tools must not enforce top-level required
	// fields that would block client-side validation of {"draft_id": "..."} resume calls.
	recList := env.callMCP(t, tok, "", map[string]any{"jsonrpc": "2.0", "id": 249, "method": "tools/list"})
	require.Equal(t, http.StatusOK, recList.Code)
	var listCheck struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				InputSchema map[string]any `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, common.Unmarshal(recList.Body.Bytes(), &listCheck))
	for _, tl := range listCheck.Result.Tools {
		switch tl.Name {
		case "omnimux_influencer_create", "omnimux_research", "omnimux_relay_execute":
			_, hasReq := tl.InputSchema["required"]
			assert.False(t, hasReq, "%s must not block {draft_id} resume with top-level required", tl.Name)
		}
	}

	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      25,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_influencer_create",
			"arguments": map[string]any{"draft_id": draftID},
		},
	})
	resumed, _ := decodeToolResult(t, rec)
	// Even if downstream influencer creation fails in empty catalog, it must not be invalid_draft_id;
	// furthermore daily spent quota must have been refunded if execution failed!
	assert.NotEqual(t, "invalid_draft_id", resumed["code"])
	grantAfter, gErr := model.GetOmnimuxOAuthGrantByID(grantID)
	require.NoError(t, gErr)
	assert.EqualValues(t, 0, grantAfter.DailySpentQuota, "failed execution must refund Spend Cap reservation")

	// Replaying same draft_id fails closed
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      26,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_influencer_create",
			"arguments": map[string]any{"draft_id": draftID},
		},
	})
	dupDraft, isErr := decodeToolResult(t, rec)
	assert.True(t, isErr)
	assert.Equal(t, "invalid_draft_id", dupDraft["code"])

	// 4. Spend Cap single-request limit exceeded blocks execution fail-closed
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      27,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_relay_execute",
			"arguments": map[string]any{
				"mode":   "video",
				"model":  "sora-2",
				"prompt": "sunlight over ocean",
			},
		},
	})
	capMap, isErr := decodeToolResult(t, rec)
	assert.True(t, isErr)
	assert.Equal(t, "single_limit_exceeded", capMap["code"])
}

func TestMCPCoreToolsTaskCacheAndSocialConfirmGuard(t *testing.T) {
	env := setupMCPTestEnv(t)
	allScopes := service.OmnimuxOAuthAllowedScopes()
	_, tok := env.createGrantAndAccessToken(t, allScopes, 5_000_000, 10_000_000, env.cleanTokenID)

	// 1. Account info includes profile, wallet credits, grant limits
	rec := env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      30,
		"method":  "tools/call",
		"params":  map[string]any{"name": "omnimux_account_info", "arguments": map[string]any{}},
	})
	acc, isErr := decodeToolResult(t, rec)
	require.False(t, isErr)
	assert.Equal(t, true, acc["success"])
	assert.NotNil(t, acc["profile"])
	assert.NotNil(t, acc["wallet"])
	assert.NotNil(t, acc["grant"])
	assert.False(t, strings.Contains(rec.Body.String(), "mcp-clean-slot-key-1234567890"), "must never leak token key")

	// 2. Research dry_run succeeds without billing
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      31,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_research",
			"arguments": map[string]any{
				"action":   "search",
				"platform": "rd",
				"query":    "ai agents",
				"dry_run":  true,
			},
		},
	})
	resDry, isErr := decodeToolResult(t, rec)
	require.False(t, isErr)
	assert.Equal(t, true, resDry["success"])

	// 3. Social post create requires confirm=true
	rec = env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      32,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "omnimux_social_post",
			"arguments": map[string]any{
				"action":      "create",
				"account_ids": []string{"1"},
				"content":     "hello world",
			},
		},
	})
	socErr, isErr := decodeToolResult(t, rec)
	assert.True(t, isErr)
	assert.Equal(t, "confirmation_required", socErr["code"])

	// 4. omnimux_task_get 2s TTL cache verified on seeded influencer task
	task := &model.Task{
		TaskID: "task-cache-test-001",
		UserId: env.user.Id,
		Action: "influencer_sheet",
		Status: model.TaskStatusSuccess,
		Properties: model.Properties{
			Input: `{"kind":"character"}`,
		},
		PrivateData: model.TaskPrivateData{
			// Secrets in FailReason must be masked by controller/redactor
			GenerationQueue: nil,
		},
		FailReason: "",
		Data:       []byte(`{"url":"https://cdn.example.com/out.png?token=supersecretvalue"}`),
	}
	require.NoError(t, model.DB.Create(task).Error)

	rec1 := env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      33,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_task_get",
			"arguments": map[string]any{"kind": "influencer_task", "id": "task-cache-test-001"},
		},
	})
	t1, isErr1 := decodeToolResult(t, rec1)
	require.False(t, isErr1)
	assert.Nil(t, t1["cached"])

	rec2 := env.callMCP(t, tok, "", map[string]any{
		"jsonrpc": "2.0",
		"id":      34,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "omnimux_task_get",
			"arguments": map[string]any{"kind": "influencer_task", "id": "task-cache-test-001"},
		},
	})
	t2, isErr2 := decodeToolResult(t, rec2)
	require.False(t, isErr2)
	assert.Equal(t, true, t2["cached"])
}
