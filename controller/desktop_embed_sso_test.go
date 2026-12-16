package controller

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupDesktopEmbedSSOTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousType := common.MainDatabaseType()
	previousRedis := common.RedisEnabled
	previousSecret := common.SessionSecret
	previousCookieSecure := common.SessionCookieSecure
	previousTrustedURLs := common.SessionCookieTrustedURLs

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}, &model.AuthFlow{}, &model.UserAccessToken{}, &model.AuditLog{}, &model.Option{}, &model.Task{}))
	model.DB = db
	model.LOG_DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	common.SessionSecret = "desktop-embed-sso-test-secret"
	common.SessionCookieSecure = false
	common.SessionCookieTrustedURLs = nil
	require.NoError(t, model.EnsureLegacyAccessTokenRetireAt(time.Now().Unix()))

	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.SetMainDatabaseType(previousType)
		common.RedisEnabled = previousRedis
		common.SessionSecret = previousSecret
		common.SessionCookieSecure = previousCookieSecure
		common.SessionCookieTrustedURLs = previousTrustedURLs
		sqlDB, dbErr := db.DB()
		if dbErr == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

func newDesktopEmbedTestRouter() *gin.Engine {
	r := gin.New()
	r.Use(middleware.RequestId(), middleware.AccessTokenAudit())
	user := r.Group("/api/user")
	{
		user.POST("/auth/desktop-embed/ticket", middleware.UserAuth(), CreateDesktopEmbedTicket)
		user.POST("/auth/desktop-embed/exchange", middleware.SessionCookieOriginGuard(), ExchangeDesktopEmbedTicket)
		user.GET("/self", middleware.UserAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
		user.GET("/access_tokens", middleware.UserAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
		user.POST("/access_tokens", middleware.UserAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
		user.GET("/sessions", middleware.UserAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
		user.DELETE("/self", middleware.UserAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
	}
	r.GET("/api/task/self", middleware.UserAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
	r.GET("/api/task/:task_id/artifacts", middleware.UserAuth(), func(c *gin.Context) {
		task, exists, lookupErr := getTaskForArtifactRequest(c, c.Param("task_id"))
		if lookupErr != nil || !exists || task == nil {
			c.Status(http.StatusNotFound)
			return
		}
		c.JSON(http.StatusOK, gin.H{"user_id": task.UserId})
	})
	r.POST("/pg/influencer/sheet", middleware.UserAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
	r.POST("/api/influencer/presets", middleware.AdminAuth(), func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true}) })
	return r
}

func createDesktopEmbedTestUser(t *testing.T, db *gorm.DB, username string, role int) *model.User {
	t.Helper()
	legacy := "legacy-" + username
	user := &model.User{
		Username:    username,
		Password:    "unused-password",
		Role:        role,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AccessToken: &legacy,
		AuthVersion: 1,
		AffCode:     "aff-" + username,
	}
	require.NoError(t, db.Create(user).Error)
	return user
}

func createDesktopEmbedTestPAT(t *testing.T, userID int, scopes ...string) (string, *model.UserAccessToken) {
	t.Helper()
	raw := model.AccessTokenPrefix + common.GetRandomString(32)
	encodedScopes, err := common.Marshal(scopes)
	require.NoError(t, err)
	row := &model.UserAccessToken{
		UserId:    userID,
		Name:      "test-pat",
		TokenHash: model.AccessTokenFingerprint(raw),
		TokenHint: raw[len(raw)-4:],
		Scopes:    string(encodedScopes),
	}
	require.NoError(t, model.DB.Create(row).Error)
	return raw, row
}

func performDesktopEmbedJSON(r *gin.Engine, method, path, body, authHeader string, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestDesktopEmbedSSOLifecycleAndLeastPrivilege(t *testing.T) {
	db := setupDesktopEmbedSSOTestDB(t)
	r := newDesktopEmbedTestRouter()

	adminUser := createDesktopEmbedTestUser(t, db, "embed-admin", common.RoleAdminUser)
	otherUser := createDesktopEmbedTestUser(t, db, "embed-other", common.RoleCommonUser)
	pat, patRow := createDesktopEmbedTestPAT(t, adminUser.Id, desktopEmbedRequiredScopes...)

	// 1. Mint ticket with scoped PAT.
	mintRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{"surface":"influencer"}`, "Bearer "+pat, nil)
	require.Equal(t, http.StatusOK, mintRes.Code, mintRes.Body.String())

	var mintBody struct {
		Success bool `json:"success"`
		Data    struct {
			Ticket    string `json:"ticket"`
			ExpiresIn int    `json:"expires_in"`
			Surface   string `json:"surface"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(mintRes.Body.Bytes(), &mintBody))
	require.True(t, mintBody.Success)
	require.NotEmpty(t, mintBody.Data.Ticket)
	assert.Equal(t, 30, mintBody.Data.ExpiresIn)
	assert.Equal(t, "influencer", mintBody.Data.Surface)

	// 2. Exchange ticket -> AuthBundle + HttpOnly SameSite=Strict refresh cookie + desktop_embed login_method.
	exRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/exchange", fmt.Sprintf(`{"ticket":%q}`, mintBody.Data.Ticket), "", nil)
	require.Equal(t, http.StatusOK, exRes.Code, exRes.Body.String())

	var exBody struct {
		Success bool `json:"success"`
		Data    struct {
			AccessToken string                   `json:"access_token"`
			Session     service.LoginSessionView `json:"session"`
			User        map[string]any           `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(exRes.Body.Bytes(), &exBody))
	require.True(t, exBody.Success)
	require.NotEmpty(t, exBody.Data.AccessToken)
	assert.Equal(t, service.LoginMethodDesktopEmbed, exBody.Data.Session.LoginMethod)

	var refreshCookie *http.Cookie
	for _, ck := range exRes.Result().Cookies() {
		if ck.Name == service.RefreshCookieName {
			refreshCookie = ck
		}
	}
	require.NotNil(t, refreshCookie)
	assert.True(t, refreshCookie.HttpOnly)
	assert.Equal(t, http.SameSiteStrictMode, refreshCookie.SameSite)

	// 3. Replay of the same ticket must fail 401 and record non-secret audit logs.
	replayRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/exchange", fmt.Sprintf(`{"ticket":%q}`, mintBody.Data.Ticket), "", nil)
	assert.Equal(t, http.StatusUnauthorized, replayRes.Code)

	var patAudits []model.AuditLog
	require.NoError(t, db.Where("category = ? AND user_id = ?", model.AuditCategoryAccessToken, adminUser.Id).Find(&patAudits).Error)
	require.NotEmpty(t, patAudits)
	for _, entry := range patAudits {
		rawBytes, err := common.Marshal(entry)
		require.NoError(t, err)
		serialized := string(rawBytes)
		assert.NotContains(t, serialized, pat)
		assert.NotContains(t, serialized, mintBody.Data.Ticket)
	}

	var loginAudits []model.AuditLog
	require.NoError(t, db.Where("category = ? AND action = ?", model.AuditCategoryLogin, "desktop_embed.exchange").Order("id ASC").Find(&loginAudits).Error)
	require.Len(t, loginAudits, 2)
	assert.True(t, loginAudits[0].Success)
	assert.Equal(t, service.LoginMethodDesktopEmbed, loginAudits[0].AuthMethod)
	assert.False(t, loginAudits[1].Success)
	require.NotNil(t, loginAudits[1].Other.Op)
	var failureReason string
	rawFailureReason, ok := loginAudits[1].Other.Op.Params["failure_reason"].(json.RawMessage)
	if ok {
		require.NoError(t, common.Unmarshal(rawFailureReason, &failureReason))
	} else {
		failureReason = fmt.Sprint(loginAudits[1].Other.Op.Params["failure_reason"])
	}
	assert.Equal(t, "replayed_ticket", failureReason)
	for _, entry := range loginAudits {
		rawBytes, err := common.Marshal(entry)
		require.NoError(t, err)
		serialized := string(rawBytes)
		assert.NotContains(t, serialized, mintBody.Data.Ticket)
		assert.NotContains(t, serialized, exBody.Data.AccessToken)
		assert.NotContains(t, serialized, refreshCookie.Value)
	}

	// 4. Allowed routes pass for desktop_embed session.
	embedAuth := "Bearer " + exBody.Data.AccessToken
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/user/self"},
		{http.MethodGet, "/api/task/self"},
		{http.MethodPost, "/pg/influencer/sheet"},
	} {
		okRes := performDesktopEmbedJSON(r, tc.method, tc.path, "", embedAuth, nil)
		assert.Equal(t, http.StatusOK, okRes.Code, "%s %s should be allowed: %s", tc.method, tc.path, okRes.Body.String())
	}

	// 5. Sensitive & admin routes (including /ticket itself) must be denied 403 DESKTOP_EMBED_SESSION_RESTRICTED even if underlying user is Admin.
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/api/user/auth/desktop-embed/ticket"},
		{http.MethodGet, "/api/user/access_tokens"},
		{http.MethodPost, "/api/user/access_tokens"},
		{http.MethodGet, "/api/user/sessions"},
		{http.MethodDelete, "/api/user/self"},
		{http.MethodPost, "/api/influencer/presets"},
	} {
		deniedRes := performDesktopEmbedJSON(r, tc.method, tc.path, "", embedAuth, nil)
		assert.Equal(t, http.StatusForbidden, deniedRes.Code, "%s %s must be denied", tc.method, tc.path)
		assert.Contains(t, deniedRes.Body.String(), "DESKTOP_EMBED_SESSION_RESTRICTED")
	}

	// 5b. Admin user in desktop_embed session must be strictly scoped to own tasks in artifact lookup.
	require.NoError(t, db.Create(&model.Task{TaskID: "task-owned-by-admin", UserId: adminUser.Id, Action: "sheet", Status: model.TaskStatusSuccess}).Error)
	require.NoError(t, db.Create(&model.Task{TaskID: "task-owned-by-other", UserId: otherUser.Id, Action: "sheet", Status: model.TaskStatusSuccess}).Error)
	ownArtifactRes := performDesktopEmbedJSON(r, http.MethodGet, "/api/task/task-owned-by-admin/artifacts", "", embedAuth, nil)
	assert.Equal(t, http.StatusOK, ownArtifactRes.Code)
	otherArtifactRes := performDesktopEmbedJSON(r, http.MethodGet, "/api/task/task-owned-by-other/artifacts", "", embedAuth, nil)
	assert.Equal(t, http.StatusNotFound, otherArtifactRes.Code)
	regularAdminBundle, err := service.CreateLoginSession(adminUser.Id, "password", "127.0.0.1", "browser")
	require.NoError(t, err)
	adminBypassRes := performDesktopEmbedJSON(r, http.MethodGet, "/api/task/task-owned-by-other/artifacts", "", "Bearer "+regularAdminBundle.AccessToken, nil)
	assert.Equal(t, http.StatusOK, adminBypassRes.Code)

	// 6. Exchanging again with previous desktop_embed refresh cookie replaces the previous desktop_embed session.
	mint2 := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{}`, "Bearer "+pat, nil)
	require.Equal(t, http.StatusOK, mint2.Code)
	var mint2Body struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(mint2.Body.Bytes(), &mint2Body))
	ex2 := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/exchange", fmt.Sprintf(`{"ticket":%q}`, mint2Body.Data.Ticket), "", nil, refreshCookie)
	require.Equal(t, http.StatusOK, ex2.Code)
	oldSession, err := model.GetUserSessionBySID(exBody.Data.Session.SID)
	require.NoError(t, err)
	assert.Equal(t, model.UserSessionStatusRevoked, oldSession.Status)

	// 7. Revoked PAT must reject exchange even if ticket was minted earlier.
	mint3 := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{}`, "Bearer "+pat, nil)
	require.Equal(t, http.StatusOK, mint3.Code)
	var mint3Body struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(mint3.Body.Bytes(), &mint3Body))
	require.NoError(t, db.Delete(&model.UserAccessToken{}, patRow.Id).Error)
	revokedRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/exchange", fmt.Sprintf(`{"ticket":%q}`, mint3Body.Data.Ticket), "", nil)
	assert.Equal(t, http.StatusUnauthorized, revokedRes.Code)
}

func TestDesktopEmbedSSORejectsInvalidTicketsOriginsAndGrants(t *testing.T) {
	db := setupDesktopEmbedSSOTestDB(t)
	r := newDesktopEmbedTestRouter()

	user := createDesktopEmbedTestUser(t, db, "embed-user", common.RoleCommonUser)
	patValid, _ := createDesktopEmbedTestPAT(t, user.Id, desktopEmbedRequiredScopes...)
	patReadOnly, _ := createDesktopEmbedTestPAT(t, user.Id, "influencer_creation:read")
	patMissingFilesWrite, patMissingRow := createDesktopEmbedTestPAT(t, user.Id, "influencer_creation:read", "influencer_creation:write", "profile:read", "usage:read", "wallet:read")
	patMissingUsageRead, _ := createDesktopEmbedTestPAT(t, user.Id, "influencer_creation:read", "influencer_creation:write", "files:write", "profile:read", "wallet:read")
	patDowngrade, patDowngradeRow := createDesktopEmbedTestPAT(t, user.Id, desktopEmbedRequiredScopes...)

	// Read-only or partial scopes -> 403.
	readOnlyRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{}`, "Bearer "+patReadOnly, nil)
	assert.Equal(t, http.StatusForbidden, readOnlyRes.Code)

	partialRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{}`, "Bearer "+patMissingFilesWrite, nil)
	assert.Equal(t, http.StatusForbidden, partialRes.Code)
	assert.Contains(t, partialRes.Body.String(), "DESKTOP_EMBED_SCOPE_INSUFFICIENT")

	noUsageRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{}`, "Bearer "+patMissingUsageRead, nil)
	assert.Equal(t, http.StatusForbidden, noUsageRes.Code)
	assert.Contains(t, noUsageRes.Body.String(), "DESKTOP_EMBED_SCOPE_INSUFFICIENT")

	// Downgrading PAT scopes (even losing only usage:read) between /ticket and /exchange -> 401.
	mintDowngrade := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{}`, "Bearer "+patDowngrade, nil)
	require.Equal(t, http.StatusOK, mintDowngrade.Code)
	var downgradeBody struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(mintDowngrade.Body.Bytes(), &downgradeBody))
	require.NoError(t, patDowngradeRow.SetScopes([]string{"influencer_creation:read", "influencer_creation:write", "files:write", "profile:read", "wallet:read"}))
	require.NoError(t, db.Model(patDowngradeRow).Update("scopes", patDowngradeRow.Scopes).Error)
	require.NotZero(t, patMissingRow.Id)
	downgradeEx := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/exchange", fmt.Sprintf(`{"ticket":%q}`, downgradeBody.Data.Ticket), "", nil)
	assert.Equal(t, http.StatusUnauthorized, downgradeEx.Code)

	// Legacy PAT -> 403.
	legacyRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{}`, "Bearer "+*user.AccessToken, nil)
	assert.Equal(t, http.StatusForbidden, legacyRes.Code)

	// Browser session (even non-desktop_embed) cannot mint desktop embed ticket -> 403.
	browserBundle, err := service.CreateLoginSession(user.Id, "password", "127.0.0.1", "browser")
	require.NoError(t, err)
	browserRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{}`, "Bearer "+browserBundle.AccessToken, nil)
	assert.Equal(t, http.StatusForbidden, browserRes.Code)

	// Expired ticket -> 401.
	mintExpired := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{}`, "Bearer "+patValid, nil)
	require.Equal(t, http.StatusOK, mintExpired.Code)
	var expiredBody struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(mintExpired.Body.Bytes(), &expiredBody))
	require.NoError(t, db.Model(&model.AuthFlow{}).Where("purpose = ?", model.AuthFlowPurposeDesktopEmbed).Update("expires_at", time.Now().Add(-time.Minute)).Error)
	expiredRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/exchange", fmt.Sprintf(`{"ticket":%q}`, expiredBody.Data.Ticket), "", nil)
	assert.Equal(t, http.StatusUnauthorized, expiredRes.Code)

	// Bumped AuthVersion -> 401.
	mintBump := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/ticket", `{}`, "Bearer "+patValid, nil)
	require.Equal(t, http.StatusOK, mintBump.Code)
	var bumpBody struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(mintBump.Body.Bytes(), &bumpBody))
	_, err = model.BumpUserAuthVersion(user.Id)
	require.NoError(t, err)
	bumpRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/exchange", fmt.Sprintf(`{"ticket":%q}`, bumpBody.Data.Ticket), "", nil)
	assert.Equal(t, http.StatusUnauthorized, bumpRes.Code)

	// Cross-origin exchange blocked when SessionCookieSecure = true.
	common.SessionCookieSecure = true
	crossRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/exchange", `{"ticket":"any"}`, "", map[string]string{
		"Origin": "https://evil.example",
	})
	assert.Equal(t, http.StatusForbidden, crossRes.Code)
	assert.Contains(t, crossRes.Body.String(), "AUTH_ORIGIN_FORBIDDEN")

	// Ticket in query string (non-empty or empty) rejected.
	common.SessionCookieSecure = false
	queryRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/exchange?ticket=abc", `{"ticket":"abc"}`, "", nil)
	assert.Equal(t, http.StatusBadRequest, queryRes.Code)
	emptyQueryRes := performDesktopEmbedJSON(r, http.MethodPost, "/api/user/auth/desktop-embed/exchange?ticket=", `{"ticket":"abc"}`, "", nil)
	assert.Equal(t, http.StatusBadRequest, emptyQueryRes.Code)
}
