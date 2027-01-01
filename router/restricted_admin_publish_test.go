package router

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/service/authz"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAppTemplatePublishRoutesKeepPublishPermissionAndScopes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	require.NotPanics(t, func() { SetApiRouter(gin.New()) })

	for _, route := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/influencer/admin/explore/:surface/publish-link"},
		{http.MethodGet, "/api/influencer/admin/explore/:surface/publish-link/jobs"},
	} {
		permission, ok := middleware.RoutePermission(route.method, route.path)
		require.True(t, ok, "%s %s must declare a route permission", route.method, route.path)
		assert.Equal(t, authz.InfluencerPresetPublish, permission)

		rule, ok := middleware.AccessTokenRouteRule(route.method + " " + route.path)
		require.True(t, ok, "%s %s must keep an access token rule", route.method, route.path)
		assert.ElementsMatch(t, []string{"influencer_preset:publish", "influencer_admin:write"}, rule.Scopes())
	}
}
