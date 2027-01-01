package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createRestrictedAdminTestSession(t *testing.T, username string) (*model.User, string) {
	t.Helper()
	user := createMiddlewarePATUser(t, username, username+"-legacy")
	require.NoError(t, model.DB.Model(user).Update("role", common.RoleAdminUser).Error)
	now := time.Now().Unix()
	session := &model.UserSession{
		SID:             username + "-session",
		UserID:          user.Id,
		Version:         1,
		UserAuthVersion: user.AuthVersion,
		Status:          model.UserSessionStatusActive,
		RefreshHash:     username + "-refresh",
		LoginMethod:     "password",
		LastActiveAt:    now,
		ExpiresAt:       now + 3600,
	}
	require.NoError(t, model.CreateUserSession(session))
	token, _, err := service.IssueAccessToken(service.AuthIdentity{
		UserID:          user.Id,
		SessionID:       session.SID,
		UserAuthVersion: session.UserAuthVersion,
		SessionVersion:  session.Version,
	})
	require.NoError(t, err)
	return user, token
}

func TestAdminAuthRestrictedAdminConsole(t *testing.T) {
	setupDashboardAuthMiddlewareTest(t)
	gin.SetMode(gin.TestMode)
	wasMaster := common.IsMasterNode
	common.IsMasterNode = true
	t.Cleanup(func() { common.IsMasterNode = wasMaster })
	require.NoError(t, model.DB.AutoMigrate(&model.CasbinRule{}, &model.AuthzRole{}))
	require.NoError(t, authz.Init(model.DB))

	admin, token := createRestrictedAdminTestSession(t, "restricted-admin")
	DeclareRoutePermission(http.MethodPost, "/api/influencer/presets", authz.InfluencerPresetPublish)
	DeclareAccessTokenPermissionRoute(http.MethodGet, "/api/channel/", authz.ChannelRead)

	rule, ok := AccessTokenRouteRule("POST /api/influencer/presets")
	require.True(t, ok)
	assert.Equal(t, "scope", rule.Kind())
	assert.Equal(t, "influencer_preset:publish", rule.Scope())
	assert.ElementsMatch(t, []string{"influencer_preset:publish", "influencer_admin:write"}, rule.Scopes())

	okHandler := func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"ok": true}) }
	router := gin.New()
	router.POST("/api/influencer/presets", AdminAuth(), RequirePermission(authz.InfluencerPresetPublish), okHandler)
	router.GET("/api/channel/", AdminAuth(), RequirePermission(authz.ChannelRead), okHandler)
	router.GET("/api/option/", AdminAuth(), okHandler)

	call := func(method, path, credential string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, nil)
		request.Header.Set("Authorization", "Bearer "+credential)
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		return recorder
	}

	// The administrator baseline keeps the console and preset publishing.
	assert.Equal(t, http.StatusOK, call(http.MethodGet, "/api/option/", token).Code)
	assert.Equal(t, http.StatusOK, call(http.MethodGet, "/api/channel/", token).Code)
	assert.Equal(t, http.StatusOK, call(http.MethodPost, "/api/influencer/presets", token).Code)

	// Publishing tokens accept the explicit permission scope and the legacy
	// administrator scope.
	explicitPAT, _ := createMiddlewareScopedToken(t, admin.Id, 0, "influencer_preset:publish")
	legacyPAT, _ := createMiddlewareScopedToken(t, admin.Id, 0, "influencer_admin:write")
	unrelatedPAT, _ := createMiddlewareScopedToken(t, admin.Id, 0, "profile:read")
	assert.Equal(t, http.StatusOK, call(http.MethodPost, "/api/influencer/presets", explicitPAT).Code)
	assert.Equal(t, http.StatusOK, call(http.MethodPost, "/api/influencer/presets", legacyPAT).Code)
	unrelated := call(http.MethodPost, "/api/influencer/presets", unrelatedPAT)
	assert.Equal(t, http.StatusForbidden, unrelated.Code)
	assert.Contains(t, unrelated.Body.String(), `"code":"ACCESS_TOKEN_SCOPE_DENIED"`)

	// Turning full console access off leaves the account only its granted
	// preset publishing permission.
	require.NoError(t, authz.SetUserPermissions(admin.Id, authz.PermissionsMap{
		authz.ResourceAdminConsole:     {authz.ActionFullAccess: false},
		authz.ResourceInfluencerPreset: {authz.ActionPublish: true},
	}))
	assert.Equal(t, http.StatusOK, call(http.MethodPost, "/api/influencer/presets", token).Code)
	for _, path := range []string{"/api/option/", "/api/channel/"} {
		response := call(http.MethodGet, path, token)
		assert.Equal(t, http.StatusForbidden, response.Code, response.Body.String())
		assert.Contains(t, response.Body.String(), `"code":"AUTH_INSUFFICIENT_PRIVILEGE"`)
	}

	// Without the explicit grant the restricted administrator cannot publish.
	ungranted, ungrantedToken := createRestrictedAdminTestSession(t, "restricted-without-publish")
	require.NoError(t, authz.SetUserPermissions(ungranted.Id, authz.PermissionsMap{
		authz.ResourceAdminConsole:     {authz.ActionFullAccess: false},
		authz.ResourceInfluencerPreset: {authz.ActionPublish: false},
	}))
	assert.Equal(t, http.StatusForbidden, call(http.MethodPost, "/api/influencer/presets", ungrantedToken).Code)

	// Another administrator keeps full console access.
	_, otherToken := createRestrictedAdminTestSession(t, "other-admin")
	assert.Equal(t, http.StatusOK, call(http.MethodGet, "/api/option/", otherToken).Code)
	assert.Equal(t, http.StatusOK, call(http.MethodGet, "/api/channel/", otherToken).Code)
}
