package router

import (
	"net/http"

	"github.com/QuantumNous/new-api/mcpserver"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/oauth2as"
	"github.com/gin-gonic/gin"
)

func oauthPublicCORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization")
		c.Header("Access-Control-Max-Age", "86400")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func mcpPublicCORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "POST, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, Mcp-Session-Id, MCP-Protocol-Version, Last-Event-ID")
		c.Header("Access-Control-Expose-Headers", "WWW-Authenticate, Mcp-Session-Id, MCP-Protocol-Version")
		c.Header("Access-Control-Max-Age", "86400")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func oauthPreflightOK(c *gin.Context) {
	c.Status(http.StatusNoContent)
}

// SetMcpRouter registers the OAuth 2.1 Authorization Server endpoints and
// user-facing grant management routes.
func SetMcpRouter(router *gin.Engine) {
	wellKnown := router.Group("/.well-known", middleware.RouteTag("api"), middleware.GlobalAPIRateLimit(), oauthPublicCORS())
	{
		for _, p := range []string{"/oauth-protected-resource", "/oauth-protected-resource/api/mcp"} {
			wellKnown.GET(p, oauth2as.HandleProtectedResourceMetadata)
			wellKnown.OPTIONS(p, oauthPreflightOK)
		}
		wellKnown.GET("/oauth-authorization-server", oauth2as.HandleAuthServerMetadata)
		wellKnown.OPTIONS("/oauth-authorization-server", oauthPreflightOK)
	}

	oauthPublic := router.Group("/api/oauth2", middleware.RouteTag("api"), middleware.BodyStorageCleanup(), middleware.GlobalAPIRateLimit(), oauthPublicCORS())
	{
		oauthPublic.GET("/jwks", oauth2as.HandleJWKS)
		oauthPublic.OPTIONS("/jwks", oauthPreflightOK)
		oauthPublic.POST("/register", middleware.DisableCache(), oauth2as.HandleRegister)
		oauthPublic.OPTIONS("/register", oauthPreflightOK)
		oauthPublic.POST("/token", middleware.DisableCache(), oauth2as.HandleToken)
		oauthPublic.OPTIONS("/token", oauthPreflightOK)
		oauthPublic.POST("/revoke", middleware.DisableCache(), oauth2as.HandleRevoke)
		oauthPublic.OPTIONS("/revoke", oauthPreflightOK)
	}

	oauthAuthorize := router.Group("/api/oauth2", middleware.RouteTag("api"), middleware.GlobalAPIRateLimit())
	{
		oauthAuthorize.GET("/authorize", middleware.DisableCache(), oauth2as.HandleAuthorize)
	}

	// Browser-session-only consent & grant management routes (no wildcard CORS,
	// Origin-guarded mutations, PAT rejected via accessTokenSessionRule).
	consent := router.Group("/api/oauth2/consent", middleware.RouteTag("api"), middleware.AccessTokenAudit(), middleware.BodyStorageCleanup(), middleware.GlobalAPIRateLimit(), middleware.UserAuth(), middleware.DisableCache())
	{
		consent.GET("/:flow", oauth2as.HandleGetConsent)
		consent.POST("/:flow", middleware.SessionCookieOriginGuard(), middleware.CriticalRateLimit(), oauth2as.HandleSubmitConsent)
	}

	grants := router.Group("/api/user/oauth_grants", middleware.RouteTag("api"), middleware.AccessTokenAudit(), middleware.BodyStorageCleanup(), middleware.GlobalAPIRateLimit(), middleware.UserAuth(), middleware.DisableCache())
	{
		grants.GET("", oauth2as.HandleListUserGrants)
		grants.PATCH("/:grant_id", middleware.SessionCookieOriginGuard(), middleware.UserCriticalRateLimit("oauth-grants"), oauth2as.HandleUpdateUserGrant)
		grants.DELETE("/:grant_id", middleware.SessionCookieOriginGuard(), middleware.UserCriticalRateLimit("oauth-grants"), oauth2as.HandleRevokeUserGrant)
	}

	// Stateless Streamable HTTP MCP resource server (/api/mcp)
	mcpGroup := router.Group("/api/mcp", middleware.RouteTag("api"), middleware.BodyStorageCleanup(), middleware.GlobalAPIRateLimit(), mcpPublicCORS())
	{
		mcpGroup.POST("", mcpserver.HandleHTTP)
		mcpGroup.OPTIONS("", oauthPreflightOK)
		mcpGroup.GET("", mcpserver.HandleHTTP)
		mcpGroup.DELETE("", mcpserver.HandleHTTP)
	}

	SetAgentDiscoveryRouter(router)
}
