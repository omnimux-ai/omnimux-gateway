package oauth2as

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

type oauthTestEnv struct {
	engine       *gin.Engine
	user         *model.User
	browserJWT   string
	pat          string
	cleanTokenID int
	ipTokenID    int
}

func setupOAuthTestEnv(t *testing.T) *oauthTestEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)

	prevDB := model.DB
	prevLogDB := model.LOG_DB
	prevMain := common.MainDatabaseType()
	prevLog := common.LogDatabaseType()
	prevRedis := common.RedisEnabled
	prevMem := common.MemoryCacheEnabled
	prevSessSecret := common.SessionSecret
	prevCryptoSecret := common.CryptoSecret
	prevServerAddr := system_setting.ServerAddress
	prevCookieSecure := common.SessionCookieSecure

	dbPath := filepath.Join(t.TempDir(), "oauth2as_test.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.MemoryCacheEnabled = false
	common.SessionSecret = "test-session-secret-for-oauth2as-1234567890"
	common.CryptoSecret = "test-crypto-secret-for-oauth2as-1234567890"
	common.SessionCookieSecure = false
	system_setting.ServerAddress = "https://omnimux.example.com"
	resetJWKSCacheForTest()
	resetDCRRateLimiterForTest()

	t.Cleanup(func() {
		resetJWKSCacheForTest()
		resetDCRRateLimiterForTest()
		assert.NoError(t, sqlDB.Close())
		model.DB = prevDB
		model.LOG_DB = prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
		common.RedisEnabled = prevRedis
		common.MemoryCacheEnabled = prevMem
		common.SessionSecret = prevSessSecret
		common.CryptoSecret = prevCryptoSecret
		common.SessionCookieSecure = prevCookieSecure
		system_setting.ServerAddress = prevServerAddr
	})

	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserSession{},
		&model.AuthFlow{},
		&model.Token{},
		&model.UserAccessToken{},
		&model.AuditLog{},
		&model.Option{},
		&model.OmnimuxOAuthSigningKey{},
		&model.OmnimuxOAuthClient{},
		&model.OmnimuxOAuthGrant{},
		&model.OmnimuxOAuthRefreshToken{},
	))
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))
	require.NoError(t, EnsureSigningKey())

	user := &model.User{
		Username:    "oauth_tester",
		Password:    "hashed-pw",
		DisplayName: "OAuth Tester",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Quota:       50_000_000,
		Group:       "default",
		AuthVersion: 1,
		AffCode:     "OAUTH01",
	}
	require.NoError(t, db.Create(user).Error)

	now := time.Now().Unix()
	sid := "sess-oauth-test-001"
	require.NoError(t, model.CreateUserSession(&model.UserSession{
		SID:             sid,
		UserID:          user.Id,
		Version:         1,
		UserAuthVersion: 1,
		Status:          model.UserSessionStatusActive,
		RefreshHash:     "refresh-" + sid,
		LoginMethod:     "password",
		LastActiveAt:    now,
		ExpiresAt:       now + 3600,
	}))
	identity := service.AuthIdentity{
		UserID:          user.Id,
		SessionID:       sid,
		UserAuthVersion: 1,
		SessionVersion:  1,
	}
	browserJWT, _, err := service.IssueAccessToken(identity)
	require.NoError(t, err)

	patSuffix, err := common.GenerateRandomCharsKey(43)
	require.NoError(t, err)
	pat := model.AccessTokenPrefix + patSuffix
	patRecord := &model.UserAccessToken{
		Name:      "Test PAT",
		TokenHash: model.AccessTokenFingerprint(pat),
		TokenHint: model.AccessTokenHint(pat),
		ExpiresAt: now + 3600,
	}
	require.NoError(t, patRecord.SetScopes([]string{"profile:read"}))
	require.NoError(t, model.CreateUserAccessToken(user.Id, patRecord, service.AccessTokenMaxPerUser))

	emptyIP := ""
	restrictedIP := "203.0.113.10"
	cleanTok := &model.Token{
		UserId:      user.Id,
		Key:         "clean-relay-token-secret-1234567890",
		Name:        "Clean Relay Slot",
		Group:       "default",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 1_000_000,
		AllowIps:    &emptyIP,
		CreatedTime: now,
	}
	ipTok := &model.Token{
		UserId:      user.Id,
		Key:         "ip-restricted-secret-1234567890",
		Name:        "IP Locked Slot",
		Group:       "default",
		Status:      common.TokenStatusEnabled,
		ExpiredTime: -1,
		RemainQuota: 1_000_000,
		AllowIps:    &restrictedIP,
		CreatedTime: now,
	}
	require.NoError(t, db.Create(cleanTok).Error)
	require.NoError(t, db.Create(ipTok).Error)

	engine := gin.New()
	engine.GET("/.well-known/oauth-protected-resource", HandleProtectedResourceMetadata)
	engine.GET("/.well-known/oauth-protected-resource/api/mcp", HandleProtectedResourceMetadata)
	engine.GET("/.well-known/oauth-authorization-server", HandleAuthServerMetadata)
	engine.GET("/api/oauth2/jwks", HandleJWKS)
	engine.POST("/api/oauth2/register", HandleRegister)
	engine.GET("/api/oauth2/authorize", HandleAuthorize)
	engine.POST("/api/oauth2/token", HandleToken)
	engine.POST("/api/oauth2/revoke", HandleRevoke)

	consent := engine.Group("/api/oauth2/consent")
	consent.Use(middleware.UserAuth(), middleware.DisableCache())
	consent.GET("/:flow", HandleGetConsent)
	consent.POST("/:flow", middleware.SessionCookieOriginGuard(), HandleSubmitConsent)

	grants := engine.Group("/api/user/oauth_grants")
	grants.Use(middleware.UserAuth(), middleware.DisableCache())
	grants.GET("", HandleListUserGrants)
	grants.PATCH("/:grant_id", middleware.SessionCookieOriginGuard(), HandleUpdateUserGrant)
	grants.DELETE("/:grant_id", middleware.SessionCookieOriginGuard(), HandleRevokeUserGrant)

	return &oauthTestEnv{
		engine:       engine,
		user:         user,
		browserJWT:   browserJWT,
		pat:          pat,
		cleanTokenID: cleanTok.Id,
		ipTokenID:    ipTok.Id,
	}
}

func doReq(engine *gin.Engine, method, path, body, contentType, authHeader string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func pkcePair(verifier string) (string, string) {
	sum := sha256.Sum256([]byte(verifier))
	return verifier, base64.RawURLEncoding.EncodeToString(sum[:])
}

func TestOAuthMetadataAndJWKSConvergence(t *testing.T) {
	env := setupOAuthTestEnv(t)

	// Calling EnsureSigningKey concurrently/repeatedly converges to one JWKS key.
	resetJWKSCacheForTest()
	require.NoError(t, EnsureSigningKey())

	res1 := doReq(env.engine, http.MethodGet, "/.well-known/oauth-protected-resource/api/mcp", "", "", "")
	require.Equal(t, http.StatusOK, res1.Code)
	var prm map[string]any
	require.NoError(t, common.Unmarshal(res1.Body.Bytes(), &prm))
	assert.Equal(t, "https://omnimux.example.com/api/mcp", prm["resource"])
	assert.Equal(t, []any{"https://omnimux.example.com"}, prm["authorization_servers"])

	res2 := doReq(env.engine, http.MethodGet, "/.well-known/oauth-authorization-server", "", "", "")
	require.Equal(t, http.StatusOK, res2.Code)
	var asm map[string]any
	require.NoError(t, common.Unmarshal(res2.Body.Bytes(), &asm))
	assert.Equal(t, "https://omnimux.example.com", asm["issuer"])
	assert.Equal(t, []any{"S256"}, asm["code_challenge_methods_supported"])
	assert.Equal(t, true, asm["authorization_response_iss_parameter_supported"])

	jwksRes := doReq(env.engine, http.MethodGet, "/api/oauth2/jwks", "", "", "")
	require.Equal(t, http.StatusOK, jwksRes.Code)
	var jwks struct {
		Keys []jwkPublic `json:"keys"`
	}
	require.NoError(t, common.Unmarshal(jwksRes.Body.Bytes(), &jwks))
	require.Len(t, jwks.Keys, 1)
	assert.Equal(t, "OKP", jwks.Keys[0].Kty)
	assert.Equal(t, "Ed25519", jwks.Keys[0].Crv)
	assert.Equal(t, "EdDSA", jwks.Keys[0].Alg)
}

func TestOAuthDCRValidationAndSSRFProtection(t *testing.T) {
	env := setupOAuthTestEnv(t)

	validBodies := []string{
		`{"client_name":"Codex CLI","redirect_uris":["http://127.0.0.1:43210/callback"],"token_endpoint_auth_method":"none"}`,
		`{"client_name":"Localhost","redirect_uris":["http://localhost:8080/cb"]}`,
		`{"client_name":"IPv6 Loopback","redirect_uris":["http://[::1]:8080/cb"]}`,
		`{"client_name":"Cloud Host","redirect_uris":["https://chatgpt.com/connector_platform_oauth_redirect"],"token_endpoint_auth_method":"client_secret_basic"}`,
	}
	for _, body := range validBodies {
		res := doReq(env.engine, http.MethodPost, "/api/oauth2/register", body, "application/json", "")
		assert.Equal(t, http.StatusCreated, res.Code, body)
	}

	invalidCases := []struct {
		name string
		body string
	}{
		{"https_loopback_ip", `{"redirect_uris":["https://127.0.0.1/cb"]}`},
		{"https_localhost", `{"redirect_uris":["https://localhost/cb"]}`},
		{"https_private_10", `{"redirect_uris":["https://10.0.0.5/cb"]}`},
		{"https_private_192", `{"redirect_uris":["https://192.168.1.10/cb"]}`},
		{"https_link_local", `{"redirect_uris":["https://169.254.169.254/latest"]}`},
		{"https_cgnat", `{"redirect_uris":["https://100.64.0.1/cb"]}`},
		{"http_non_loopback", `{"redirect_uris":["http://example.com/cb"]}`},
		{"wildcard_host", `{"redirect_uris":["https://*.example.com/cb"]}`},
		{"fragment", `{"redirect_uris":["https://example.com/cb#frag"]}`},
		{"userinfo", `{"redirect_uris":["https://user:pass@example.com/cb"]}`},
		{"ssrf_jwks_uri", `{"redirect_uris":["https://example.com/cb"],"jwks_uri":"http://169.254.169.254/jwks"}`},
		{"ssrf_sector_uri", `{"redirect_uris":["https://example.com/cb"],"sector_identifier_uri":"https://evil.example/sec.json"}`},
		{"single_label_internal", `{"redirect_uris":["https://metadata/cb"]}`},
		{"integer_ip_literal", `{"redirect_uris":["https://2130706433/cb"]}`},
		{"octal_ip_literal", `{"redirect_uris":["https://0177.0.0.1/cb"]}`},
		{"short_ip_literal", `{"redirect_uris":["https://127.1/cb"]}`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			res := doReq(env.engine, http.MethodPost, "/api/oauth2/register", tc.body, "application/json", "")
			assert.Equal(t, http.StatusBadRequest, res.Code)
		})
	}

	t.Run("rate_limit_blocks_hostname_rotation_from_same_ip", func(t *testing.T) {
		resetDCRRateLimiterForTest()
		for i := range dcrIPWindowLimit {
			body := fmt.Sprintf(`{"redirect_uris":["https://rot-%d.example.com/cb"]}`, i)
			req := httptest.NewRequest(http.MethodPost, "/api/oauth2/register", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.RemoteAddr = "198.51.100.7:12345"
			rec := httptest.NewRecorder()
			env.engine.ServeHTTP(rec, req)
			require.Equal(t, http.StatusCreated, rec.Code)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/oauth2/register", strings.NewReader(`{"redirect_uris":["https://rot-over.example.com/cb"]}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100.7:12345"
		rec := httptest.NewRecorder()
		env.engine.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
		assert.Contains(t, rec.Body.String(), "too_many_requests")
	})
}

func registerTestClient(t *testing.T, env *oauthTestEnv, authMethod string, redirectURI string) (string, string) {
	t.Helper()
	payload, err := common.Marshal(map[string]any{
		"client_name":                "Test Agent",
		"redirect_uris":              []string{redirectURI},
		"token_endpoint_auth_method": authMethod,
	})
	require.NoError(t, err)
	res := doReq(env.engine, http.MethodPost, "/api/oauth2/register", string(payload), "application/json", "")
	require.Equal(t, http.StatusCreated, res.Code)
	var out struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	require.NoError(t, common.Unmarshal(res.Body.Bytes(), &out))
	return out.ClientID, out.ClientSecret
}

func completePKCEAuth(t *testing.T, env *oauthTestEnv, clientID, redirectURI, verifier, challenge, scope string, boundTokenID int) (string, string) {
	t.Helper()
	authPath := fmt.Sprintf(
		"/api/oauth2/authorize?response_type=code&client_id=%s&redirect_uri=%s&state=xyz-state&code_challenge=%s&code_challenge_method=S256&scope=%s",
		url.QueryEscape(clientID),
		url.QueryEscape(redirectURI),
		url.QueryEscape(challenge),
		url.QueryEscape(scope),
	)
	authRes := doReq(env.engine, http.MethodGet, authPath, "", "", "")
	require.Equal(t, http.StatusFound, authRes.Code)
	loc, err := url.Parse(authRes.Header().Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "/oauth/consent", loc.Path)
	flow := loc.Query().Get("flow")
	require.NotEmpty(t, flow)

	// Load consent data as browser session.
	getConsent := doReq(env.engine, http.MethodGet, "/api/oauth2/consent/"+flow, "", "", "Bearer "+env.browserJWT)
	require.Equal(t, http.StatusOK, getConsent.Code)
	// Never return secret token Key on consent view.
	assert.NotContains(t, getConsent.Body.String(), "clean-relay-token-secret")
	assert.NotContains(t, getConsent.Body.String(), "IP Locked Slot")

	approveBody, err := common.Marshal(map[string]any{
		"decision":           "approve",
		"scopes":             []string{"profile:read", "research:read", "model_relay:execute"},
		"bound_api_token_id": boundTokenID,
	})
	require.NoError(t, err)
	submitRes := doReq(env.engine, http.MethodPost, "/api/oauth2/consent/"+flow, string(approveBody), "application/json", "Bearer "+env.browserJWT)
	require.Equal(t, http.StatusOK, submitRes.Code)
	var approved struct {
		Data struct {
			RedirectURL string `json:"redirect_url"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(submitRes.Body.Bytes(), &approved))
	cbURL, err := url.Parse(approved.Data.RedirectURL)
	require.NoError(t, err)
	assert.Equal(t, "xyz-state", cbURL.Query().Get("state"))
	assert.Equal(t, "https://omnimux.example.com", cbURL.Query().Get("iss"))
	return cbURL.Query().Get("code"), verifier
}

func TestOAuthFullFlowPKCEAuthVersionAndReplayRevocation(t *testing.T) {
	env := setupOAuthTestEnv(t)
	redirectURI := "http://127.0.0.1:45678/callback"
	clientID, _ := registerTestClient(t, env, "none", redirectURI)
	verifier, challenge := pkcePair("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_~.-")

	code, ver := completePKCEAuth(t, env, clientID, redirectURI, verifier, challenge, "mcp", env.cleanTokenID)

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	form.Set("code_verifier", ver)

	tokRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", form.Encode(), "application/x-www-form-urlencoded", "")
	require.Equal(t, http.StatusOK, tokRes.Code)
	assert.Equal(t, "no-store", tokRes.Header().Get("Cache-Control"))
	var tokOut struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int    `json:"expires_in"`
	}
	require.NoError(t, common.Unmarshal(tokRes.Body.Bytes(), &tokOut))
	assert.Equal(t, "Bearer", tokOut.TokenType)
	assert.Equal(t, AccessTokenTTLSeconds, tokOut.ExpiresIn)

	// Verify EdDSA Access Token against canonical issuer & resource.
	vg, err := VerifyAccessToken(tokOut.AccessToken, "https://omnimux.example.com", "https://omnimux.example.com/api/mcp")
	require.NoError(t, err)
	assert.Equal(t, env.user.Id, vg.User.Id)
	assert.Equal(t, env.cleanTokenID, vg.Grant.BoundAPITokenID)
	assert.Equal(t, DefaultMaxSingleQuota, vg.Grant.MaxSingleQuota)
	assert.Equal(t, DefaultMaxDailyQuota, vg.Grant.MaxDailyQuota)

	// Audience mismatch is rejected.
	_, err = VerifyAccessToken(tokOut.AccessToken, "https://omnimux.example.com", "https://other.example.com/api/mcp")
	require.Error(t, err)

	// Code replay must fail.
	replayCodeRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", form.Encode(), "application/x-www-form-urlencoded", "")
	assert.Equal(t, http.StatusBadRequest, replayCodeRes.Code)

	// Refresh rotation succeeds and issues new refresh token.
	refForm := url.Values{}
	refForm.Set("grant_type", "refresh_token")
	refForm.Set("refresh_token", tokOut.RefreshToken)
	refForm.Set("client_id", clientID)
	rotRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", refForm.Encode(), "application/x-www-form-urlencoded", "")
	require.Equal(t, http.StatusOK, rotRes.Code)
	var rotOut struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	require.NoError(t, common.Unmarshal(rotRes.Body.Bytes(), &rotOut))
	assert.NotEqual(t, tokOut.RefreshToken, rotOut.RefreshToken)

	// Refresh token replay attack MUST revoke the ENTIRE grant and reject both old & new tokens!
	replayRefreshRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", refForm.Encode(), "application/x-www-form-urlencoded", "")
	assert.Equal(t, http.StatusBadRequest, replayRefreshRes.Code)

	_, err = VerifyAccessToken(rotOut.AccessToken, "https://omnimux.example.com", "https://omnimux.example.com/api/mcp")
	require.Error(t, err, "access token must be invalidated when refresh replay revokes grant")

	newRefForm := url.Values{}
	newRefForm.Set("grant_type", "refresh_token")
	newRefForm.Set("refresh_token", rotOut.RefreshToken)
	newRefForm.Set("client_id", clientID)
	revokedNewRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", newRefForm.Encode(), "application/x-www-form-urlencoded", "")
	assert.Equal(t, http.StatusBadRequest, revokedNewRes.Code)
}

func TestOAuthAuthVersionInvalidation(t *testing.T) {
	env := setupOAuthTestEnv(t)
	redirectURI := "http://127.0.0.1:45679/callback"
	clientID, _ := registerTestClient(t, env, "none", redirectURI)
	verifier, challenge := pkcePair("verifier-auth-version-test-0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	code, ver := completePKCEAuth(t, env, clientID, redirectURI, verifier, challenge, "mcp", 0)

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	form.Set("code_verifier", ver)
	tokRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", form.Encode(), "application/x-www-form-urlencoded", "")
	require.Equal(t, http.StatusOK, tokRes.Code)
	var tokOut struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	require.NoError(t, common.Unmarshal(tokRes.Body.Bytes(), &tokOut))

	// Incrementing users.auth_version (password change / revoke all sessions) invalidates immediately.
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", env.user.Id).Update("auth_version", 2).Error)

	_, err := VerifyAccessToken(tokOut.AccessToken, "https://omnimux.example.com", "https://omnimux.example.com/api/mcp")
	require.Error(t, err)

	refForm := url.Values{}
	refForm.Set("grant_type", "refresh_token")
	refForm.Set("refresh_token", tokOut.RefreshToken)
	refForm.Set("client_id", clientID)
	refRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", refForm.Encode(), "application/x-www-form-urlencoded", "")
	assert.Equal(t, http.StatusBadRequest, refRes.Code)
}

func TestOAuthSecurityRejectionsScopesAllowIPsAndPAT(t *testing.T) {
	env := setupOAuthTestEnv(t)
	redirectURI := "http://127.0.0.1:45680/callback"
	clientID, _ := registerTestClient(t, env, "none", redirectURI)
	clientB, clientBSecret := registerTestClient(t, env, "client_secret_basic", "https://client-b.example.com/cb")
	verifier, challenge := pkcePair("security-rejections-verifier-0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")

	// Unknown client or mismatched redirect_uri must NEVER redirect (return 400).
	noRedir1 := doReq(env.engine, http.MethodGet, "/api/oauth2/authorize?response_type=code&client_id=missing&redirect_uri="+url.QueryEscape(redirectURI)+"&code_challenge="+challenge+"&code_challenge_method=S256", "", "", "")
	assert.Equal(t, http.StatusBadRequest, noRedir1.Code)
	assert.Empty(t, noRedir1.Header().Get("Location"))

	noRedir2 := doReq(env.engine, http.MethodGet, "/api/oauth2/authorize?response_type=code&client_id="+clientID+"&redirect_uri="+url.QueryEscape("https://evil.example.com/cb")+"&code_challenge="+challenge+"&code_challenge_method=S256", "", "", "")
	assert.Equal(t, http.StatusBadRequest, noRedir2.Code)
	assert.Empty(t, noRedir2.Header().Get("Location"))

	// PKCE plain or missing must redirect error (not issue code).
	plainRes := doReq(env.engine, http.MethodGet, "/api/oauth2/authorize?response_type=code&client_id="+clientID+"&redirect_uri="+url.QueryEscape(redirectURI)+"&code_challenge="+challenge+"&code_challenge_method=plain", "", "", "")
	require.Equal(t, http.StatusFound, plainRes.Code)
	assert.Contains(t, plainRes.Header().Get("Location"), "error=invalid_request")

	// Disallowed high-privilege scopes rejected at authorize & consent.
	for _, badScope := range []string{"api_key:reveal", "wallet:write", "account_security:write", "user:write", "option:write"} {
		badAuth := doReq(env.engine, http.MethodGet, "/api/oauth2/authorize?response_type=code&client_id="+clientID+"&redirect_uri="+url.QueryEscape(redirectURI)+"&code_challenge="+challenge+"&code_challenge_method=S256&scope="+url.QueryEscape(badScope), "", "", "")
		require.Equal(t, http.StatusFound, badAuth.Code)
		assert.Contains(t, badAuth.Header().Get("Location"), "error=invalid_scope")
	}

	// Start valid authorize flow to test consent rejections & cross-client exchange.
	authRes := doReq(env.engine, http.MethodGet, "/api/oauth2/authorize?response_type=code&client_id="+clientID+"&redirect_uri="+url.QueryEscape(redirectURI)+"&state=st&code_challenge="+challenge+"&code_challenge_method=S256&scope=mcp", "", "", "")
	require.Equal(t, http.StatusFound, authRes.Code)
	loc, _ := url.Parse(authRes.Header().Get("Location"))
	flow := loc.Query().Get("flow")

	// PAT cannot call consent or oauth_grants endpoints.
	patConsent := doReq(env.engine, http.MethodGet, "/api/oauth2/consent/"+flow, "", "", "Bearer "+env.pat)
	assert.Equal(t, http.StatusForbidden, patConsent.Code)
	assert.Contains(t, patConsent.Body.String(), "AUTH_SESSION_REQUIRED")

	patGrants := doReq(env.engine, http.MethodGet, "/api/user/oauth_grants", "", "", "Bearer "+env.pat)
	assert.Equal(t, http.StatusForbidden, patGrants.Code)

	// Binding an API token with AllowIps non-empty must fail with TOKEN_ALLOW_IPS_INCOMPATIBLE.
	ipBindBody, _ := common.Marshal(map[string]any{
		"decision":           "approve",
		"scopes":             []string{"profile:read", "model_relay:execute"},
		"bound_api_token_id": env.ipTokenID,
	})
	ipBindRes := doReq(env.engine, http.MethodPost, "/api/oauth2/consent/"+flow, string(ipBindBody), "application/json", "Bearer "+env.browserJWT)
	require.Equal(t, http.StatusBadRequest, ipBindRes.Code)
	assert.Contains(t, ipBindRes.Body.String(), "TOKEN_ALLOW_IPS_INCOMPATIBLE")

	// Disallowed scope at consent submission must fail.
	badScopeBody, _ := common.Marshal(map[string]any{
		"decision": "approve",
		"scopes":   []string{"api_key:reveal"},
	})
	badScopeRes := doReq(env.engine, http.MethodPost, "/api/oauth2/consent/"+flow, string(badScopeBody), "application/json", "Bearer "+env.browserJWT)
	require.Equal(t, http.StatusBadRequest, badScopeRes.Code)
	assert.Contains(t, badScopeRes.Body.String(), "OAUTH_SCOPE_FORBIDDEN")

	// Approve cleanly, then test wrong verifier & cross-client exchange fail.
	approveBody, _ := common.Marshal(map[string]any{
		"decision": "approve",
		"scopes":   []string{"profile:read"},
	})
	okRes := doReq(env.engine, http.MethodPost, "/api/oauth2/consent/"+flow, string(approveBody), "application/json", "Bearer "+env.browserJWT)
	require.Equal(t, http.StatusOK, okRes.Code)
	var approved struct {
		Data struct {
			RedirectURL string `json:"redirect_url"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(okRes.Body.Bytes(), &approved))
	cbURL, _ := url.Parse(approved.Data.RedirectURL)
	code := cbURL.Query().Get("code")

	wrongVerForm := url.Values{}
	wrongVerForm.Set("grant_type", "authorization_code")
	wrongVerForm.Set("code", code)
	wrongVerForm.Set("redirect_uri", redirectURI)
	wrongVerForm.Set("client_id", clientID)
	wrongVerForm.Set("code_verifier", "wrong-verifier-0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456")
	wrongVerRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", wrongVerForm.Encode(), "application/x-www-form-urlencoded", "")
	assert.Equal(t, http.StatusBadRequest, wrongVerRes.Code)

	// Retrying the same code with the valid verifier MUST still fail (single-use burn on failed PKCE).
	retryValidVerForm := url.Values{}
	retryValidVerForm.Set("grant_type", "authorization_code")
	retryValidVerForm.Set("code", code)
	retryValidVerForm.Set("redirect_uri", redirectURI)
	retryValidVerForm.Set("client_id", clientID)
	retryValidVerForm.Set("code_verifier", verifier)
	retryValidRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", retryValidVerForm.Encode(), "application/x-www-form-urlencoded", "")
	assert.Equal(t, http.StatusBadRequest, retryValidRes.Code)

	// Issue a fresh authorization code and verify cross-client code exchange with confidential client B fails.
	freshCode, _ := completePKCEAuth(t, env, clientID, redirectURI, verifier, challenge, "mcp", env.cleanTokenID)
	crossForm := url.Values{}
	crossForm.Set("grant_type", "authorization_code")
	crossForm.Set("code", freshCode)
	crossForm.Set("redirect_uri", redirectURI)
	crossForm.Set("code_verifier", verifier)
	basicCred := base64.StdEncoding.EncodeToString([]byte(clientB + ":" + clientBSecret))
	crossRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", crossForm.Encode(), "application/x-www-form-urlencoded", "Basic "+basicCred)
	assert.Equal(t, http.StatusBadRequest, crossRes.Code)
	assert.NotContains(t, crossRes.Body.String(), freshCode)
	assert.NotContains(t, crossRes.Body.String(), clientBSecret)
}

func TestOAuthSpendCapAndUserGrantManagement(t *testing.T) {
	env := setupOAuthTestEnv(t)
	redirectURI := "http://127.0.0.1:45681/callback"
	clientID, _ := registerTestClient(t, env, "none", redirectURI)
	verifier, challenge := pkcePair("spend-cap-verifier-0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	code, ver := completePKCEAuth(t, env, clientID, redirectURI, verifier, challenge, "mcp", env.cleanTokenID)

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", clientID)
	form.Set("code_verifier", ver)
	tokRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", form.Encode(), "application/x-www-form-urlencoded", "")
	require.Equal(t, http.StatusOK, tokRes.Code)
	var tokOut struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	require.NoError(t, common.Unmarshal(tokRes.Body.Bytes(), &tokOut))
	vg, err := VerifyAccessToken(tokOut.AccessToken, "https://omnimux.example.com", "https://omnimux.example.com/api/mcp")
	require.NoError(t, err)

	day1 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	_, err = model.ReserveOmnimuxOAuthGrantSpend(vg.Grant.GrantID, DefaultMaxSingleQuota+1, day1)
	require.ErrorIs(t, err, model.ErrOAuthGrantSingleQuotaExceeded)

	spentDay, err := model.ReserveOmnimuxOAuthGrantSpend(vg.Grant.GrantID, DefaultMaxSingleQuota, day1)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-15", spentDay)

	require.NoError(t, model.RefundOmnimuxOAuthGrantSpend(vg.Grant.GrantID, 500_000, spentDay, day1))
	reloaded, err := model.GetOmnimuxOAuthGrantByID(vg.Grant.GrantID)
	require.NoError(t, err)
	assert.Equal(t, DefaultMaxSingleQuota-500_000, reloaded.DailySpentQuota)

	// Next UTC day resets daily counter.
	day2 := day1.Add(24 * time.Hour)
	spentDay2, err := model.ReserveOmnimuxOAuthGrantSpend(vg.Grant.GrantID, DefaultMaxSingleQuota, day2)
	require.NoError(t, err)
	assert.Equal(t, "2026-12-16", spentDay2)

	// List, update (tighten to 0 = read-only), and revoke via browser API.
	listRes := doReq(env.engine, http.MethodGet, "/api/user/oauth_grants", "", "", "Bearer "+env.browserJWT)
	require.Equal(t, http.StatusOK, listRes.Code)
	assert.Contains(t, listRes.Body.String(), vg.Grant.GrantID)
	assert.NotContains(t, listRes.Body.String(), "clean-relay-token-secret")

	// Reject AllowIps token and invalid spend-cap boundaries on PATCH /api/user/oauth_grants/:grant_id.
	ipPatchBody, _ := common.Marshal(map[string]any{"bound_api_token_id": env.ipTokenID})
	ipPatchRes := doReq(env.engine, http.MethodPatch, "/api/user/oauth_grants/"+vg.Grant.GrantID, string(ipPatchBody), "application/json", "Bearer "+env.browserJWT)
	require.Equal(t, http.StatusBadRequest, ipPatchRes.Code)
	assert.Contains(t, ipPatchRes.Body.String(), "TOKEN_ALLOW_IPS_INCOMPATIBLE")

	invalidPatches := []string{
		`{"max_single_quota":-1,"max_daily_quota":100}`,
		fmt.Sprintf(`{"max_single_quota":%d,"max_daily_quota":%d}`, int64(common.MaxWalletQuota)+1, int64(common.MaxWalletQuota)+1),
		`{"max_single_quota":1,"max_daily_quota":0}`,
		`{"max_single_quota":200,"max_daily_quota":100}`,
	}
	for _, badBody := range invalidPatches {
		badPatchRes := doReq(env.engine, http.MethodPatch, "/api/user/oauth_grants/"+vg.Grant.GrantID, badBody, "application/json", "Bearer "+env.browserJWT)
		assert.Equal(t, http.StatusBadRequest, badPatchRes.Code, badBody)
		assert.Contains(t, badPatchRes.Body.String(), "OAUTH_QUOTA_INVALID")
	}

	// Direct model-layer guards must reject maxDaily == 0 && maxSingle > 0.
	_, err = model.UpdateOmnimuxOAuthGrant(env.user.Id, vg.Grant.GrantID, 1, 0, env.cleanTokenID)
	require.ErrorIs(t, err, model.ErrOAuthGrantInvalidQuota)
	badGrant := &model.OmnimuxOAuthGrant{
		GrantID:          "omg_invalid_cap",
		UserId:           env.user.Id,
		ClientID:         clientID,
		UserAuthVersion:  1,
		Resource:         "https://omnimux.example.com/api/mcp",
		Scopes:           `["profile:read"]`,
		MaxSingleQuota:   1,
		MaxDailyQuota:    0,
		DailySpentDayUTC: "2026-12-15",
	}
	require.ErrorIs(t, model.CreateOmnimuxOAuthGrantWithTx(model.DB, badGrant), model.ErrOAuthGrantInvalidQuota)

	patchBody := `{"max_single_quota":0,"max_daily_quota":0}`
	patchRes := doReq(env.engine, http.MethodPatch, "/api/user/oauth_grants/"+vg.Grant.GrantID, patchBody, "application/json", "Bearer "+env.browserJWT)
	require.Equal(t, http.StatusOK, patchRes.Code)

	_, err = model.ReserveOmnimuxOAuthGrantSpend(vg.Grant.GrantID, 1, day2)
	require.ErrorIs(t, err, model.ErrOAuthGrantSingleQuotaExceeded)

	delRes := doReq(env.engine, http.MethodDelete, "/api/user/oauth_grants/"+vg.Grant.GrantID, "", "", "Bearer "+env.browserJWT)
	require.Equal(t, http.StatusOK, delRes.Code)

	_, err = VerifyAccessToken(tokOut.AccessToken, "https://omnimux.example.com", "https://omnimux.example.com/api/mcp")
	require.Error(t, err)
}

func TestOAuthRevokeConfidentialDenyOriginAndJWTGuards(t *testing.T) {
	env := setupOAuthTestEnv(t)

	// 1. Register public client A, confidential basic client B, confidential post client C, and auth-code-only client D.
	clientA, _ := registerTestClient(t, env, "none", "http://127.0.0.1:45701/cb")
	clientB, secretB := registerTestClient(t, env, "client_secret_basic", "https://client-b.example.com/cb")
	clientC, secretC := registerTestClient(t, env, "client_secret_post", "https://client-c.example.com/cb")

	regDRes := doReq(env.engine, http.MethodPost, "/api/oauth2/register", `{
		"client_name": "No Refresh Client",
		"redirect_uris": ["http://127.0.0.1:45704/cb"],
		"grant_types": ["authorization_code"],
		"token_endpoint_auth_method": "none"
	}`, "application/json", "")
	require.Equal(t, http.StatusCreated, regDRes.Code)
	var clientDOut struct {
		ClientID string `json:"client_id"`
	}
	require.NoError(t, common.Unmarshal(regDRes.Body.Bytes(), &clientDOut))

	// Exchange for auth-code-only client D must NOT issue refresh_token.
	verD, chD := pkcePair("no-refresh-client-verifier-0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ")
	codeD, _ := completePKCEAuth(t, env, clientDOut.ClientID, "http://127.0.0.1:45704/cb", verD, chD, "mcp", 0)
	formD := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {codeD},
		"redirect_uri":  {"http://127.0.0.1:45704/cb"},
		"client_id":     {clientDOut.ClientID},
		"code_verifier": {verD},
	}
	tokDRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", formD.Encode(), "application/x-www-form-urlencoded", "")
	require.Equal(t, http.StatusOK, tokDRes.Code)
	var tokDMap map[string]any
	require.NoError(t, common.Unmarshal(tokDRes.Body.Bytes(), &tokDMap))
	assert.Nil(t, tokDMap["refresh_token"])

	// 2. Confidential client_secret_basic & client_secret_post code exchange, refresh rotation, and 401 WWW-Authenticate.
	verB, chB := pkcePair("conf-basic-verifier-0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0123")
	codeB, _ := completePKCEAuth(t, env, clientB, "https://client-b.example.com/cb", verB, chB, "mcp", 0)
	basicB := "Basic " + base64.StdEncoding.EncodeToString([]byte(clientB+":"+secretB))
	formB := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {codeB},
		"redirect_uri":  {"https://client-b.example.com/cb"},
		"code_verifier": {verB},
	}
	tokBRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", formB.Encode(), "application/x-www-form-urlencoded", basicB)
	require.Equal(t, http.StatusOK, tokBRes.Code)
	var tokB struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	require.NoError(t, common.Unmarshal(tokBRes.Body.Bytes(), &tokB))

	// Unauthenticated refresh on confidential client B must return 401 + WWW-Authenticate without rotating.
	unauthRef := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokB.RefreshToken}}
	unauthRefRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", unauthRef.Encode(), "application/x-www-form-urlencoded", "")
	assert.Equal(t, http.StatusUnauthorized, unauthRefRes.Code)
	assert.Contains(t, unauthRefRes.Header().Get("WWW-Authenticate"), "Basic")

	// Authenticated refresh on confidential client B succeeds.
	authRefB := doReq(env.engine, http.MethodPost, "/api/oauth2/token", unauthRef.Encode(), "application/x-www-form-urlencoded", basicB)
	require.Equal(t, http.StatusOK, authRefB.Code)
	var tokBRot struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	require.NoError(t, common.Unmarshal(authRefB.Body.Bytes(), &tokBRot))

	verC, chC := pkcePair("conf-post-verifier-0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ01234")
	codeC, _ := completePKCEAuth(t, env, clientC, "https://client-c.example.com/cb", verC, chC, "mcp", 0)
	formC := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {codeC},
		"redirect_uri":  {"https://client-c.example.com/cb"},
		"client_id":     {clientC},
		"client_secret": {secretC},
		"code_verifier": {verC},
	}
	tokCRes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", formC.Encode(), "application/x-www-form-urlencoded", "")
	require.Equal(t, http.StatusOK, tokCRes.Code)

	// 3. RFC 7009 /api/oauth2/revoke ownership & confidential-client auth checks.
	verA, chA := pkcePair("public-revoke-verifier-0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ01")
	codeA, _ := completePKCEAuth(t, env, clientA, "http://127.0.0.1:45701/cb", verA, chA, "mcp", 0)
	formA := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {codeA},
		"redirect_uri":  {"http://127.0.0.1:45701/cb"},
		"client_id":     {clientA},
		"code_verifier": {verA},
	}
	tokARes := doReq(env.engine, http.MethodPost, "/api/oauth2/token", formA.Encode(), "application/x-www-form-urlencoded", "")
	require.Equal(t, http.StatusOK, tokARes.Code)
	var tokA struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	require.NoError(t, common.Unmarshal(tokARes.Body.Bytes(), &tokA))

	// Invalid client secret on /revoke -> 401 + WWW-Authenticate.
	badRevoke := doReq(env.engine, http.MethodPost, "/api/oauth2/revoke", url.Values{"token": {tokB.RefreshToken}}.Encode(), "application/x-www-form-urlencoded", "Basic "+base64.StdEncoding.EncodeToString([]byte(clientB+":wrong-secret")))
	assert.Equal(t, http.StatusUnauthorized, badRevoke.Code)
	assert.Contains(t, badRevoke.Header().Get("WWW-Authenticate"), "Basic")

	// Cross-client clientB cannot revoke clientA's grant.
	crossRevoke := doReq(env.engine, http.MethodPost, "/api/oauth2/revoke", url.Values{"token": {tokA.RefreshToken}}.Encode(), "application/x-www-form-urlencoded", basicB)
	assert.Equal(t, http.StatusOK, crossRevoke.Code)
	_, err := VerifyAccessToken(tokA.AccessToken, "https://omnimux.example.com", "https://omnimux.example.com/api/mcp")
	require.NoError(t, err)

	// Unauthenticated caller omitting client_id/auth cannot revoke confidential clientB's token.
	unauthRevokeB := doReq(env.engine, http.MethodPost, "/api/oauth2/revoke", url.Values{"token": {tokBRot.RefreshToken}}.Encode(), "application/x-www-form-urlencoded", "")
	assert.Equal(t, http.StatusOK, unauthRevokeB.Code)
	_, err = VerifyAccessToken(tokBRot.AccessToken, "https://omnimux.example.com", "https://omnimux.example.com/api/mcp")
	require.NoError(t, err)

	// Owning public clientA revoking its own refresh token invalidates access & refresh tokens.
	ownRevokeA := doReq(env.engine, http.MethodPost, "/api/oauth2/revoke", url.Values{"token": {tokA.RefreshToken}, "client_id": {clientA}}.Encode(), "application/x-www-form-urlencoded", "")
	assert.Equal(t, http.StatusOK, ownRevokeA.Code)
	_, err = VerifyAccessToken(tokA.AccessToken, "https://omnimux.example.com", "https://omnimux.example.com/api/mcp")
	require.Error(t, err)
	revokedRefA := doReq(env.engine, http.MethodPost, "/api/oauth2/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokA.RefreshToken}, "client_id": {clientA}}.Encode(), "application/x-www-form-urlencoded", "")
	assert.Equal(t, http.StatusBadRequest, revokedRefA.Code)

	// 4. VerifyAccessToken rejects empty issuer/resource and signed EdDSA JWT missing exp.
	_, err = VerifyAccessToken(tokBRot.AccessToken, "", "https://omnimux.example.com/api/mcp")
	require.ErrorIs(t, err, ErrAccessTokenInvalid)
	_, err = VerifyAccessToken(tokBRot.AccessToken, "https://omnimux.example.com", "")
	require.ErrorIs(t, err, ErrAccessTokenInvalid)

	vgB, err := VerifyAccessToken(tokBRot.AccessToken, "https://omnimux.example.com", "https://omnimux.example.com/api/mcp")
	require.NoError(t, err)
	key, err := activeSigningKey()
	require.NoError(t, err)
	noExpClaims := AccessTokenClaims{
		GrantID:     vgB.Grant.GrantID,
		AuthVersion: vgB.Grant.UserAuthVersion,
		Scopes:      []string{"profile:read"},
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:   "https://omnimux.example.com",
			Subject:  fmt.Sprintf("%d", env.user.Id),
			Audience: jwt.ClaimStrings{"https://omnimux.example.com/api/mcp"},
		},
	}
	noExpTok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, noExpClaims)
	noExpTok.Header["kid"] = key.kid
	noExpRaw, err := noExpTok.SignedString(key.priv)
	require.NoError(t, err)
	_, err = VerifyAccessToken(noExpRaw, "https://omnimux.example.com", "https://omnimux.example.com/api/mcp")
	require.Error(t, err)

	// 5. Consent deny + one-time flow burn, and SessionCookieOriginGuard under SessionCookieSecure=true.
	authDenyRes := doReq(env.engine, http.MethodGet, "/api/oauth2/authorize?response_type=code&client_id="+clientA+"&redirect_uri="+url.QueryEscape("http://127.0.0.1:45701/cb")+"&state=deny1&code_challenge="+chA+"&code_challenge_method=S256", "", "", "")
	require.Equal(t, http.StatusFound, authDenyRes.Code)
	denyLoc, _ := url.Parse(authDenyRes.Header().Get("Location"))
	denyFlow := denyLoc.Query().Get("flow")

	denyRes := doReq(env.engine, http.MethodPost, "/api/oauth2/consent/"+denyFlow, `{"decision":"deny"}`, "application/json", "Bearer "+env.browserJWT)
	require.Equal(t, http.StatusOK, denyRes.Code)
	assert.Contains(t, denyRes.Body.String(), "error=access_denied")
	retryDenyRes := doReq(env.engine, http.MethodPost, "/api/oauth2/consent/"+denyFlow, `{"decision":"deny"}`, "application/json", "Bearer "+env.browserJWT)
	assert.Equal(t, http.StatusBadRequest, retryDenyRes.Code)

	common.SessionCookieSecure = true
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/oauth2/consent/" + denyFlow, `{"decision":"deny"}`},
		{http.MethodPatch, "/api/user/oauth_grants/" + vgB.Grant.GrantID, `{"max_single_quota":0,"max_daily_quota":0}`},
		{http.MethodDelete, "/api/user/oauth_grants/" + vgB.Grant.GrantID, ""},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Host = "omnimux.example.com"
		req.Header.Set("Origin", "https://evil.example.com")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+env.browserJWT)
		rec := httptest.NewRecorder()
		env.engine.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code, tc.method+" "+tc.path)
		assert.Contains(t, rec.Body.String(), "AUTH_ORIGIN_FORBIDDEN")
	}
}

type ddlRecorder struct {
	gormlogger.Interface
	mutations []string
}

func (r *ddlRecorder) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	return r
}
func (r *ddlRecorder) Info(_ context.Context, _ string, _ ...any)  {}
func (r *ddlRecorder) Warn(_ context.Context, _ string, _ ...any)  {}
func (r *ddlRecorder) Error(_ context.Context, _ string, _ ...any) {}
func (r *ddlRecorder) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	sql, _ := fc()
	upper := strings.ToUpper(strings.TrimSpace(sql))
	if strings.HasPrefix(upper, "CREATE ") || strings.HasPrefix(upper, "ALTER ") || strings.HasPrefix(upper, "DROP ") {
		r.mutations = append(r.mutations, sql)
	}
}

func TestOmnimuxOAuthThreeDatabaseCompatibility(t *testing.T) {
	prevDB := model.DB
	prevMain := common.MainDatabaseType()
	prevCrypto := common.CryptoSecret
	prevSess := common.SessionSecret
	prevSQLitePath := common.SQLitePath
	t.Cleanup(func() {
		resetJWKSCacheForTest()
		model.DB = prevDB
		common.SetDatabaseTypes(prevMain, common.LogDatabaseType())
		common.CryptoSecret = prevCrypto
		common.SessionSecret = prevSess
		common.SQLitePath = prevSQLitePath
	})

	common.CryptoSecret = "three-db-compat-crypto-secret-1234567890"
	common.SessionSecret = "three-db-compat-session-secret-1234567890"

	dialects := []struct {
		name   string
		dbType common.DatabaseType
		envVar string
	}{
		{"sqlite", common.DatabaseTypeSQLite, ""},
		{"mysql", common.DatabaseTypeMySQL, "TEST_MYSQL_DSN"},
		{"postgres", common.DatabaseTypePostgreSQL, "TEST_POSTGRES_DSN"},
	}

	for _, d := range dialects {
		t.Run(d.name, func(t *testing.T) {
			var db *gorm.DB
			var openedType common.DatabaseType
			var err error
			var verSQL string
			switch d.dbType {
			case common.DatabaseTypeSQLite:
				common.SQLitePath = filepath.Join(t.TempDir(), "compat.db")
				db, openedType, err = model.OpenDatabaseDSN("local", false)
				verSQL = "SELECT sqlite_version()"
			case common.DatabaseTypeMySQL:
				dsn := strings.TrimSpace(os.Getenv(d.envVar))
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				appendMySQLParam := func(raw, key, val string) string {
					if strings.Contains(raw, key+"=") {
						return raw
					}
					sep := "?"
					if strings.Contains(raw, "?") {
						sep = "&"
					}
					return raw + sep + key + "=" + val
				}
				dsn = appendMySQLParam(dsn, "charset", "utf8mb4")
				dsn = appendMySQLParam(dsn, "parseTime", "true")
				dsn = appendMySQLParam(dsn, "loc", "UTC")
				db, openedType, err = model.OpenDatabaseDSN(dsn, false)
				verSQL = "SELECT VERSION()"
			case common.DatabaseTypePostgreSQL:
				dsn := strings.TrimSpace(os.Getenv(d.envVar))
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				db, openedType, err = model.OpenDatabaseDSN(dsn, false)
				verSQL = "SELECT version()"
			}
			require.NoError(t, err)
			require.Equal(t, d.dbType, openedType)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			if d.dbType == common.DatabaseTypeSQLite {
				sqlDB.SetMaxOpenConns(1)
			}

			var dbVersion string
			require.NoError(t, db.Raw(verSQL).Scan(&dbVersion).Error)
			t.Logf("%s version: %s", d.name, dbVersion)

			preModels := []any{
				&model.User{},
				&model.Token{},
				&model.AuthFlow{},
			}
			oauthModels := []any{
				&model.OmnimuxOAuthSigningKey{},
				&model.OmnimuxOAuthClient{},
				&model.OmnimuxOAuthGrant{},
				&model.OmnimuxOAuthRefreshToken{},
			}
			allModels := append(append([]any{}, oauthModels...), preModels...)
			if d.dbType != common.DatabaseTypeSQLite {
				_ = db.Migrator().DropTable(allModels...)
				t.Cleanup(func() { _ = db.Migrator().DropTable(allModels...) })
			}

			// Upgrade-path check: create representative pre-PR-2 tables and seed rows first.
			require.NoError(t, db.AutoMigrate(preModels...))
			seedNow := time.Now().UTC()
			preUser := &model.User{
				Username:    "pre_" + d.name,
				Password:    "hashed-pw-upgrade-check",
				DisplayName: "Upgrade User",
				Role:        common.RoleCommonUser,
				Status:      common.UserStatusEnabled,
				Group:       "default",
				AuthVersion: 3,
				AffCode:     "AFF3DB" + d.name,
			}
			require.NoError(t, db.Create(preUser).Error)
			preEmptyIP := ""
			preToken := &model.Token{
				UserId:      preUser.Id,
				Key:         "tok_3db_" + d.name,
				Name:        "Upgrade Token",
				Group:       "default",
				Status:      common.TokenStatusEnabled,
				ExpiredTime: -1,
				AllowIps:    &preEmptyIP,
				CreatedTime: seedNow.Unix(),
			}
			require.NoError(t, db.Create(preToken).Error)
			preFlow := &model.AuthFlow{
				TokenHash: hashTokenSHA256("flow_3db_" + d.name),
				Purpose:   model.AuthFlowPurposeOAuthRequest,
				Intent:    model.AuthFlowIntentPending,
				UserId:    preUser.Id,
				Payload:   "{}",
				ExpiresAt: seedNow.Add(10 * time.Minute),
			}
			require.NoError(t, db.Create(preFlow).Error)

			require.NoError(t, db.AutoMigrate(oauthModels...))
			recorder := &ddlRecorder{}
			require.NoError(t, db.Session(&gorm.Session{Logger: recorder}).AutoMigrate(oauthModels...))
			assert.Empty(t, recorder.mutations, "second AutoMigrate on %s must emit zero DDL statements", d.name)

			var gotUser model.User
			require.NoError(t, db.First(&gotUser, preUser.Id).Error)
			assert.Equal(t, preUser.Username, gotUser.Username)
			assert.Equal(t, int64(3), gotUser.AuthVersion)
			var gotToken model.Token
			require.NoError(t, db.First(&gotToken, preToken.Id).Error)
			assert.Equal(t, preToken.Key, gotToken.Key)
			var gotFlow model.AuthFlow
			require.NoError(t, db.First(&gotFlow, preFlow.Id).Error)
			assert.Equal(t, preFlow.TokenHash, gotFlow.TokenHash)

			model.DB = db
			common.SetDatabaseTypes(d.dbType, common.DatabaseTypeSQLite)
			resetJWKSCacheForTest()

			require.NoError(t, EnsureSigningKey())
			now := time.Now().UTC()
			client := &model.OmnimuxOAuthClient{
				ClientID:                "omc_3db_" + d.name,
				ClientName:              "Three DB Test Client",
				TokenEndpointAuthMethod: "none",
				IsDynamic:               true,
				CreatedAt:               now.Add(-48 * time.Hour),
			}
			require.NoError(t, client.SetRedirectURIs([]string{"http://127.0.0.1:9999/cb"}))
			require.NoError(t, client.SetGrantTypes([]string{"authorization_code", "refresh_token"}))
			require.NoError(t, model.CreateOmnimuxOAuthClient(client))

			err = db.Transaction(func(tx *gorm.DB) error {
				grant := &model.OmnimuxOAuthGrant{
					GrantID:          "omg_3db_" + d.name,
					UserId:           101,
					ClientID:         client.ClientID,
					UserAuthVersion:  1,
					Resource:         "https://omnimux.example.com/api/mcp",
					BoundAPITokenID:  0,
					MaxSingleQuota:   500_000,
					MaxDailyQuota:    1_000_000,
					DailySpentQuota:  0,
					DailySpentDayUTC: now.Format("2006-01-02"),
					CreatedAt:        now,
				}
				if err := grant.SetScopes([]string{"profile:read"}); err != nil {
					return err
				}
				if err := model.CreateOmnimuxOAuthGrantWithTx(tx, grant); err != nil {
					return err
				}
				if err := model.TouchOmnimuxOAuthClientAuthorizedWithTx(tx, client.ClientID, now); err != nil {
					return err
				}
				return model.CreateOmnimuxOAuthRefreshTokenWithTx(tx, &model.OmnimuxOAuthRefreshToken{
					TokenHash: hashTokenSHA256("rt_1_" + d.name),
					GrantID:   grant.GrantID,
					FamilyID:  "fam_" + d.name,
					ExpiresAt: now.Add(time.Hour),
					CreatedAt: now,
				})
			})
			require.NoError(t, err)

			// Spend reservation + LockForUpdate + refund
			day, err := model.ReserveOmnimuxOAuthGrantSpend("omg_3db_"+d.name, 400_000, now)
			require.NoError(t, err)
			require.NoError(t, model.RefundOmnimuxOAuthGrantSpend("omg_3db_"+d.name, 100_000, day, now))

			// Rotation + replay detection on real dialect
			_, err = model.RotateOmnimuxOAuthRefreshToken(hashTokenSHA256("rt_1_"+d.name), hashTokenSHA256("rt_2_"+d.name), now.Add(2*time.Hour), now, nil)
			require.NoError(t, err)
			_, err = model.RotateOmnimuxOAuthRefreshToken(hashTokenSHA256("rt_1_"+d.name), hashTokenSHA256("rt_3_"+d.name), now.Add(2*time.Hour), now, nil)
			require.ErrorIs(t, err, model.ErrOAuthRefreshReplay)

			reloadedGrant, err := model.GetOmnimuxOAuthGrantByID("omg_3db_" + d.name)
			require.NoError(t, err)
			assert.NotNil(t, reloadedGrant.RevokedAt, "replay must commit grant revocation on %s", d.name)

			// Authorized dynamic client must NOT be purged by orphan cleanup; an unauthorized one must be purged.
			orphan := &model.OmnimuxOAuthClient{
				ClientID:                "omc_orphan_" + d.name,
				ClientName:              "Orphan",
				TokenEndpointAuthMethod: "none",
				IsDynamic:               true,
				CreatedAt:               now.Add(-48 * time.Hour),
			}
			require.NoError(t, orphan.SetRedirectURIs([]string{"http://127.0.0.1:9999/cb"}))
			require.NoError(t, orphan.SetGrantTypes([]string{"authorization_code"}))
			require.NoError(t, model.CreateOmnimuxOAuthClient(orphan))
			require.NoError(t, model.DeleteOrphanDynamicOAuthClients(now.Add(-24*time.Hour)))

			_, err = model.GetOmnimuxOAuthClientByID(client.ClientID)
			require.NoError(t, err)
			_, err = model.GetOmnimuxOAuthClientByID(orphan.ClientID)
			require.ErrorIs(t, err, model.ErrOAuthClientNotFound)

			// Uniqueness constraints must reject duplicate ClientID, GrantID, and TokenHash.
			dupClient := &model.OmnimuxOAuthClient{
				ClientID:                client.ClientID,
				ClientName:              "Dup Client",
				RedirectURIs:            `["http://127.0.0.1:9999/cb"]`,
				GrantTypes:              `["authorization_code"]`,
				TokenEndpointAuthMethod: "none",
				CreatedAt:               now,
			}
			require.Error(t, db.Create(dupClient).Error)

			dupGrant := &model.OmnimuxOAuthGrant{
				GrantID:          "omg_3db_" + d.name,
				UserId:           101,
				ClientID:         client.ClientID,
				UserAuthVersion:  1,
				Resource:         "https://omnimux.example.com/api/mcp",
				Scopes:           `["profile:read"]`,
				DailySpentDayUTC: now.Format("2006-01-02"),
				CreatedAt:        now,
			}
			require.Error(t, db.Create(dupGrant).Error)

			dupRefresh := &model.OmnimuxOAuthRefreshToken{
				TokenHash: hashTokenSHA256("rt_1_" + d.name),
				GrantID:   "omg_3db_" + d.name,
				FamilyID:  "fam_dup_" + d.name,
				ExpiresAt: now.Add(time.Hour),
				CreatedAt: now,
			}
			require.Error(t, db.Create(dupRefresh).Error)
		})
	}
}
