package router

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestWebUmamiInjectionPreservesSingleScriptAndAttribution(t *testing.T) {
	for name, document := range map[string]string{
		"placeholder":           `<html><head><!--umami--></head><body></body></html>`,
		"duplicate placeholder": `<html><head><!--umami--><!--umami--></head><body></body></html>`,
		"no placeholder":        `<html><head></head><body>Older document</body></html>`,
		"legacy fallback":       `legacy dashboard`,
	} {
		t.Run(name, func(t *testing.T) {
			body := injectWebUmami([]byte(document), "website-id", "", "")
			body = injectWebUmami(body, "website-id", "", "")
			html := string(body)
			assert.Equal(t, 1, strings.Count(html, `src="https://analytics.umami.is/script.js"`))
			assert.Contains(t, html, `<script async src="https://analytics.umami.is/script.js"`)
			assert.NotContains(t, html, `<script defer src="`)
			assert.Equal(t, 1, strings.Count(html, `data-website-id="website-id"`))
			assert.Equal(t, 1, strings.Count(html, `data-before-send="__omnimuxUmamiBeforeSend"`))
			assert.Equal(t, 1, strings.Count(html, "window.__omnimuxUmamiBeforeSend"))
			assert.NotContains(t, html, `data-domains=`)
			assert.Equal(t, 1, strings.Count(html, "<!--Umami QuantumNous-->"))
			assert.NotContains(t, html, "<!--umami-->")
			inlineIdx := strings.Index(html, "window.__omnimuxUmamiBeforeSend")
			umamiIdx := strings.Index(html, `src="https://analytics.umami.is/script.js"`)
			assert.Greater(t, umamiIdx, inlineIdx)
		})
	}
	assert.Empty(t, regexp.MustCompile(`['"]/[A-Za-z0-9_./-]+['"]`).FindAllString(umamiBeforeSendScript, -1))
	assert.Empty(t, regexp.MustCompile(`['"][A-Za-z0-9_-]+/[A-Za-z0-9_/-]+['"]`).FindAllString(umamiBeforeSendScript, -1))
	body := string(injectWebUmami([]byte(`<head><!--umami--></head>`), "", "https://ignored.example/script.js", "example.com"))
	assert.NotContains(t, body, "<script")
	assert.Contains(t, body, "<!--Umami QuantumNous-->")
}

func TestWebUmamiDomainsNormalizationAndInjection(t *testing.T) {
	cases := []struct {
		name        string
		rawDomains  string
		wantDomains string
	}{
		{
			name:        "single domain",
			rawDomains:  "omnimux.example",
			wantDomains: "omnimux.example",
		},
		{
			name:        "multiple normalized and deduplicated",
			rawDomains:  " OmniMux.Example , docs.omnimux.example., omnimux.example ",
			wantDomains: "omnimux.example,docs.omnimux.example",
		},
		{
			name:        "strips invalid entries and keeps valid ones",
			rawDomains:  `https://bad.example, bad.example/path, bad.example:443, bad"onclick=x, valid.example`,
			wantDomains: "valid.example",
		},
		{
			name:        "all invalid omits attribute",
			rawDomains:  `https://bad.example, bad.example/path, bad.example:443, bad"onclick=x`,
			wantDomains: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			html := string(injectWebUmami([]byte(`<head><!--umami--></head>`), "website-id", "https://analytics.example/script.js", tc.rawDomains))
			if tc.wantDomains == "" {
				assert.NotContains(t, html, `data-domains=`)
			} else {
				assert.Contains(t, html, fmt.Sprintf(`data-domains="%s"`, tc.wantDomains))
			}
			assert.Contains(t, html, `data-before-send="__omnimuxUmamiBeforeSend"`)
		})
	}
}

func TestWebRouterUmamiIncludesManifestFailureAndGuide503(t *testing.T) {
	t.Setenv("UMAMI_WEBSITE_ID", "fallback-website-id")
	t.Setenv("UMAMI_SCRIPT_URL", "https://analytics.example/script.js")
	t.Setenv("UMAMI_DOMAINS", "gateway.example, docs.gateway.example")
	outer := gin.New()
	SetWebRouter(outer, WebAssets{IndexPage: []byte(searchPageTestShell)}, func(c *gin.Context) { c.Next() })
	for path, status := range map[string]int{"/influencer": http.StatusOK, "/guides": http.StatusServiceUnavailable} {
		response := performPluginRequest(outer, http.MethodGet, path)
		assert.Equal(t, status, response.Code)
		assert.Equal(t, "noindex, follow", response.Header().Get("X-Robots-Tag"))
		body := response.Body.String()
		assert.Equal(t, 1, strings.Count(body, `data-website-id="fallback-website-id"`))
		assert.Equal(t, 1, strings.Count(body, `data-domains="gateway.example,docs.gateway.example"`))
		assert.Equal(t, 1, strings.Count(body, `data-before-send="__omnimuxUmamiBeforeSend"`))
		assert.Equal(t, 1, strings.Count(body, "<!--Umami QuantumNous-->"))
	}
}

func TestWebAppRoutes404OmitsUmamiScript(t *testing.T) {
	prevPricingExists := webPricingModelExists
	t.Cleanup(func() { webPricingModelExists = prevPricingExists })
	webPricingModelExists = func(name string) bool { return name == "seedance-2-5" }

	prevShareLookup := inspirationShareLookup
	t.Cleanup(func() { inspirationShareLookup = prevShareLookup })
	inspirationShareLookup = func(string) (*model.InspirationShare, error) {
		return nil, gorm.ErrRecordNotFound
	}

	pages, err := buildWebSearchPages([]byte(searchPageTestShell), searchPageTestManifest(t))
	require.NoError(t, err)
	pages.injectUmami("test-website-id", "https://analytics.example/script.js", "gateway.example")
	pages.injectChatwoot("https://chat.example.com", "cw-public-token", "dark")
	routes, err := buildWebAppRoutes([]byte(appRouteTestManifest))
	require.NoError(t, err)

	outer := gin.New()
	outer.NoRoute(routes.serve(pages))

	pagesOnly := gin.New()
	pagesOnly.NoRoute(pages.serve)

	for _, tc := range []struct {
		name   string
		engine *gin.Engine
		path   string
	}{
		{name: "unknown app route", engine: outer, path: "/does-not-exist-404"},
		{name: "missing pricing model", engine: outer, path: "/pricing/missing-model-audit"},
		{name: "missing share page", engine: outer, path: "/s/missing-share-audit"},
		{name: "missing inspiration model", engine: pagesOnly, path: "/inspiration/models/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notFoundResp := performPluginRequest(tc.engine, http.MethodGet, tc.path)
			require.Equal(t, http.StatusNotFound, notFoundResp.Code)
			notFoundBody := notFoundResp.Body.String()
			assert.NotContains(t, notFoundBody, "https://analytics.example/script.js")
			assert.NotContains(t, notFoundBody, "window.__omnimuxUmamiBeforeSend")
			assert.NotContains(t, notFoundBody, "data-before-send=")
			assert.NotContains(t, notFoundBody, "data-domains=")
			assert.NotContains(t, notFoundBody, `data-website-id="test-website-id"`)
			assert.NotContains(t, notFoundBody, "<!--umami-->")
			assert.Contains(t, notFoundBody, "<!--Umami QuantumNous-->")
			assert.NotContains(t, notFoundBody, `id="omnimux-chatwoot-config"`)
			assert.NotContains(t, notFoundBody, "<!--chatwoot-->")
		})
	}

	for _, okPath := range []string{"/pricing", "/influencer"} {
		okResp := performPluginRequest(outer, http.MethodGet, okPath)
		require.Equal(t, http.StatusOK, okResp.Code, okPath)
		okBody := okResp.Body.String()
		assert.Equal(t, 1, strings.Count(okBody, `data-website-id="test-website-id"`), okPath)
		assert.Equal(t, 1, strings.Count(okBody, `data-domains="gateway.example"`), okPath)
		assert.Equal(t, 1, strings.Count(okBody, `data-before-send="__omnimuxUmamiBeforeSend"`), okPath)
		assert.Equal(t, 1, strings.Count(okBody, `id="omnimux-chatwoot-config"`), okPath)
	}
}

func TestWebChatwootInjectionAndSafety(t *testing.T) {
	for name, document := range map[string]string{
		"placeholder":           `<html><head><!--chatwoot--></head><body></body></html>`,
		"duplicate placeholder": `<html><head><!--chatwoot--><!--chatwoot--></head><body></body></html>`,
		"static guide no tag":   `<!doctype html><html lang="en"><head><title>Guide</title></head><body><main>hi</main></body></html>`,
		"legacy fallback":       `legacy dashboard`,
	} {
		t.Run(name, func(t *testing.T) {
			body := injectWebChatwoot([]byte(document), "https://support.example.com/", "cw_token_123", "")
			body = injectWebChatwoot(body, "https://support.example.com/", "cw_token_123", "")
			text := string(body)
			assert.Equal(t, 1, strings.Count(text, `id="omnimux-chatwoot-config"`))
			assert.NotContains(t, text, "<!--chatwoot-->")
			assert.Contains(t, text, `"baseUrl":"https://support.example.com"`)
			assert.Contains(t, text, `"websiteToken":"cw_token_123"`)
			assert.Contains(t, text, `"darkMode":"dark"`)
		})
	}

	disabledCases := []struct {
		name  string
		url   string
		token string
	}{
		{"missing url", "", "cw_token"},
		{"missing token", "https://support.example.com", "  "},
		{"javascript scheme", "javascript:alert(1)", "cw_token"},
		{"ftp scheme", "ftp://support.example.com", "cw_token"},
		{"url with query", "https://support.example.com?foo=1", "cw_token"},
		{"url with userinfo", "https://user@support.example.com", "cw_token"},
		{"token with whitespace", "https://support.example.com", "bad token"},
	}
	for _, tc := range disabledCases {
		t.Run(tc.name, func(t *testing.T) {
			body := string(injectWebChatwoot([]byte(`<html><head><!--chatwoot--></head><body></body></html>`), tc.url, tc.token, "dark"))
			assert.NotContains(t, body, `id="omnimux-chatwoot-config"`)
			assert.NotContains(t, body, "<!--chatwoot-->")
			assert.NotContains(t, body, "<script")
		})
	}

	// Verify darkMode normalization and script breakout escaping.
	escapedBody := string(injectWebChatwoot([]byte(`<head><!--chatwoot--></head>`), "https://support.example.com", `tok</script><script>alert(1)`, "auto"))
	assert.Contains(t, escapedBody, `\u003c/script\u003e`)
	assert.Contains(t, escapedBody, `"darkMode":"auto"`)
	assert.Equal(t, 1, strings.Count(escapedBody, `</script>`))

	defaultModeBody := string(injectWebChatwoot([]byte(`<head><!--chatwoot--></head>`), "https://support.example.com", "tok", "invalid"))
	assert.Contains(t, defaultModeBody, `"darkMode":"dark"`)
}

func TestWebRouterChatwootEnvContract(t *testing.T) {
	t.Setenv("CHATWOOT_BASE_URL", "https://chat.example.com/")
	t.Setenv("CHATWOOT_WEBSITE_TOKEN", "site-token-abc")
	t.Setenv("CHATWOOT_DARK_MODE", "light")
	outer := gin.New()
	SetWebRouter(outer, WebAssets{IndexPage: []byte(searchPageTestShell)}, func(c *gin.Context) { c.Next() })

	okResp := performPluginRequest(outer, http.MethodGet, "/influencer")
	require.Equal(t, http.StatusOK, okResp.Code)
	assert.Equal(t, 1, strings.Count(okResp.Body.String(), `id="omnimux-chatwoot-config"`))
	assert.Contains(t, okResp.Body.String(), `"baseUrl":"https://chat.example.com"`)
	assert.Contains(t, okResp.Body.String(), `"websiteToken":"site-token-abc"`)
	assert.Contains(t, okResp.Body.String(), `"darkMode":"light"`)

	var parsed struct {
		BaseURL      string `json:"baseUrl"`
		WebsiteToken string `json:"websiteToken"`
		DarkMode     string `json:"darkMode"`
	}
	_, after, found := strings.Cut(okResp.Body.String(), `<script id="omnimux-chatwoot-config" type="application/json">`)
	require.True(t, found)
	jsonBody, _, foundEnd := strings.Cut(after, `</script>`)
	require.True(t, foundEnd)
	require.NoError(t, common.Unmarshal([]byte(jsonBody), &parsed))
	assert.Equal(t, "https://chat.example.com", parsed.BaseURL)
	assert.Equal(t, "site-token-abc", parsed.WebsiteToken)
	assert.Equal(t, "light", parsed.DarkMode)

	guideUnavailableResp := performPluginRequest(outer, http.MethodGet, "/guides")
	require.Equal(t, http.StatusServiceUnavailable, guideUnavailableResp.Code)
	assert.NotContains(t, guideUnavailableResp.Body.String(), `id="omnimux-chatwoot-config"`)
}

func TestWebSearchPagesChatwootIsInjectedAfterEveryPageAssembly(t *testing.T) {
	for _, configured := range []bool{false, true} {
		t.Run(fmt.Sprint(configured), func(t *testing.T) {
			pages, err := buildWebSearchPages([]byte(searchPageTestShell), searchPageTestManifest(t))
			require.NoError(t, err)
			baseURL, token := "", ""
			if configured {
				baseURL = "https://chat.example.com/"
				token = "public-token-xyz"
			}
			pages.injectChatwoot(baseURL, token, "dark")
			outer := gin.New()
			outer.NoRoute(pages.serve)
			for _, path := range []string{"/", "/pricing", "/guides", "/guides/create-ai-character", "/influencer", "/unknown"} {
				resp := performPluginRequest(outer, http.MethodGet, path)
				require.Equal(t, http.StatusOK, resp.Code, path)
				body := resp.Body.String()
				wantTags := 0
				if configured {
					wantTags = 1
				}
				assert.Equal(t, wantTags, strings.Count(body, `id="omnimux-chatwoot-config"`), path)
				assert.NotContains(t, body, "<!--chatwoot-->", path)
			}
		})
	}
}
