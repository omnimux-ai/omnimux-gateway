package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAgentDiscoveryEndpointsAndContentNegotiation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetAgentDiscoveryRouter(engine)

	pages, err := buildWebSearchPages([]byte(searchPageTestShell), searchPageTestManifest(t))
	require.NoError(t, err)
	engine.NoRoute(pages.serve)

	// 1. Direct machine-readable discovery paths return 200 without HTML
	for _, tc := range []struct {
		path string
		ct   string
		sub  string
	}{
		{"/llms.txt", "text/plain; charset=utf-8", "/api/mcp"},
		{"/mcp.md", "text/markdown; charset=utf-8", "omnimux_estimate_cost"},
		{"/mcp.md", "text/markdown; charset=utf-8", "18 curated tools"},
		{"/mcp.md", "text/markdown; charset=utf-8", "replaces default groups"},
		{"/cli.md", "text/markdown; charset=utf-8", "@omnimux/cli"},
		{"/cli.md", "text/markdown; charset=utf-8", "18 curated tools"},
		{"/skills.md", "text/markdown; charset=utf-8", "omnimux skill install"},
		{"/skills.md", "text/markdown; charset=utf-8", "omnimux://skills/*"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Host = "omnimux.ai"
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, tc.path)
		assert.Equal(t, tc.ct, rec.Header().Get("Content-Type"), tc.path)
		assert.Contains(t, rec.Body.String(), tc.sub, tc.path)

		headReq := httptest.NewRequest(http.MethodHead, tc.path, nil)
		headReq.Host = "omnimux.ai"
		headRec := httptest.NewRecorder()
		engine.ServeHTTP(headRec, headReq)
		assert.Equal(t, http.StatusOK, headRec.Code, "HEAD "+tc.path)
		assert.Equal(t, tc.ct, headRec.Header().Get("Content-Type"), "HEAD "+tc.path)
		assert.Empty(t, headRec.Body.String(), "HEAD "+tc.path)
	}

	// 2. Explicit Accept: text/markdown negotiates Markdown with Vary: Accept
	for _, tc := range []struct {
		path string
		sub  string
	}{
		{"/", "# OmniMux"},
		{"/mcp", "# OmniMux Remote MCP Server"},
		{"/cli", "# OmniMux CLI"},
		{"/zh/cli", "# OmniMux CLI"},
		{"/skills", "# OmniMux Agent Skills"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Host = "omnimux.ai"
		req.Header.Set("Accept", "text/markdown, text/html;q=0.5")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, tc.path)
		assert.Equal(t, "text/markdown; charset=utf-8", rec.Header().Get("Content-Type"), tc.path)
		assert.Equal(t, "Accept", rec.Header().Get("Vary"), tc.path)
		assert.Contains(t, rec.Body.String(), tc.sub, tc.path)
	}

	// 3. Production webAppRoutes{available: true} with web/dist/app-routes.json active
	// must still negotiate Accept: text/markdown on /mcp and /zh/mcp without returning 404.
	appRoutes, err := buildWebAppRoutes([]byte(appRouteTestManifest))
	require.NoError(t, err)
	require.True(t, appRoutes.available)
	prodEngine := gin.New()
	prodEngine.NoRoute(appRoutes.serve(pages))
	for _, path := range []string{"/mcp", "/zh/mcp", "/", "/cli"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "omnimux.ai"
		req.Header.Set("Accept", "text/markdown, text/html;q=0.5")
		rec := httptest.NewRecorder()
		prodEngine.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, "prod Accept markdown "+path)
		assert.Equal(t, "text/markdown; charset=utf-8", rec.Header().Get("Content-Type"), path)
		assert.Contains(t, rec.Header().Get("Vary"), "Accept", path)
	}

	// 4. Normal browser Accept headers MUST still receive HTML with Vary: Accept on negotiable paths
	for _, accept := range []string{
		"",
		"*/*",
		"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"text/html;q=0.9, text/markdown;q=0.1",
	} {
		req := httptest.NewRequest(http.MethodGet, "/cli", nil)
		req.Host = "omnimux.ai"
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		rec := httptest.NewRecorder()
		prodEngine.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, accept)
		assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"), accept)
		assert.Equal(t, "Accept-Encoding, Accept", rec.Header().Get("Vary"), accept)
		assert.Contains(t, rec.Body.String(), "<!doctype html>", accept)
	}
}
