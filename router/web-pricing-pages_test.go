package router

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func withStubbedPricingPagesCatalog(t *testing.T, rows []model.Pricing) {
	t.Helper()
	prevCatalog := publicPricingCatalog
	prevExists := webPricingModelExists
	t.Cleanup(func() {
		publicPricingCatalog = prevCatalog
		webPricingModelExists = prevExists
	})
	publicPricingCatalog = func() []model.Pricing {
		return filterPublicPricingRows(rows, map[string]string{"default": "Default group"})
	}
	webPricingModelExists = func(name string) bool {
		for _, row := range rows {
			if row.ModelName == name {
				return true
			}
		}
		return false
	}
}

func pricingTestContract(modelID, brand string, ops ...string) *modelcontracts.Contract {
	if c, ok := modelcontracts.For(modelID); ok {
		return &c
	}
	opList := make([]modelcontracts.Operation, 0, len(ops))
	for _, op := range ops {
		opList = append(opList, modelcontracts.Operation{ID: op, Executable: true})
	}
	return &modelcontracts.Contract{
		ModelID:         modelID,
		SchemaVersion:   modelcontracts.SchemaVersion,
		ExecutionStatus: modelcontracts.ExecutionStatusLive,
		BrandName:       brand,
		OperationIDs:    ops,
		Operations:      opList,
	}
}

func TestPricingModelPagesRoutingMetadataAndSitemap(t *testing.T) {
	seedanceContract := pricingTestContract("seedance-2-5", "ByteDance", "text_to_video")
	gptImageContract := pricingTestContract("gpt-image-2.6", "OpenAI", "text_to_image")
	gptImage25Contract := pricingTestContract("gpt-image-2.5", "OpenAI", "text_to_image")
	jevContract := pricingTestContract("jev", "TypeSafe AI", "judgment")

	rows := []model.Pricing{
		{
			ModelName:   "seedance-2-5",
			BrandName:   "ByteDance",
			Description: "字节跳动豆包 Seedance 2.5 视频模型，中文描述不能泄漏到英文页面",
			EnableGroup: []string{"default"},
			UpdatedTime: 1795824000, // 2026-11-28 UTC
			Contract:    seedanceContract,
		},
		{
			ModelName:   "gpt-image-2.6",
			BrandName:   "OpenAI",
			Description: "GPT Image 2.6 image service billed per request.",
			EnableGroup: []string{"all"},
			Contract:    gptImageContract,
		},
		{
			ModelName:   "gpt-image-2.5",
			BrandName:   "OpenAI",
			Description: "GPT Image 2.5 image service billed per request.",
			EnableGroup: []string{"all"},
			Contract:    gptImage25Contract,
		},
		{
			ModelName:   "jev",
			BrandName:   "TypeSafe AI",
			EnableGroup: []string{"default"},
			Contract:    jevContract,
		},
		{
			ModelName:   "jev-1.16.0",
			BrandName:   "TypeSafe AI",
			EnableGroup: []string{"default"},
			Contract:    jevContract,
		},
		{
			ModelName:   "jev-1.13.0",
			BrandName:   "TypeSafe AI",
			EnableGroup: []string{"default"},
			Contract:    jevContract,
		},
		{
			ModelName:   "jev-latest",
			BrandName:   "TypeSafe AI",
			EnableGroup: []string{"default"},
			Contract:    jevContract,
		},
		{
			ModelName:   "jev-preview",
			BrandName:   "TypeSafe AI",
			EnableGroup: []string{"default"},
			Contract:    jevContract,
		},
		{
			ModelName:   "vendor/model",
			BrandName:   "OmniMux",
			EnableGroup: []string{"default"},
			Contract:    pricingTestContract("vendor/model", "OmniMux", "chat"),
		},
		{
			ModelName:   "tiktok-video",
			BrandName:   "OmniMux",
			EnableGroup: []string{"default"},
			Contract: &modelcontracts.Contract{
				ModelID:         "tiktok-video",
				SchemaVersion:   modelcontracts.SchemaVersion,
				ExecutionStatus: modelcontracts.ExecutionStatusLive,
				Family:          "data",
				BrandName:       "OmniMux",
				Operations:      []modelcontracts.Operation{{ID: "query", Executable: true}},
				Billing:         &modelcontracts.Billing{Unit: "call"},
			},
		},
		{
			ModelName:   "internal-vip-only",
			BrandName:   "OmniMux",
			EnableGroup: []string{"vip-internal"},
			Contract:    pricingTestContract("internal-vip-only", "OmniMux", "chat"),
		},
		{
			ModelName:   "uncontracted-legacy",
			BrandName:   "OmniMux",
			EnableGroup: []string{"default"},
			Contract:    nil,
		},
	}

	withStubbedPricingPagesCatalog(t, rows)
	pages, err := buildWebSearchPages([]byte(searchPageTestShell), searchPageTestManifest(t))
	require.NoError(t, err)
	routes, err := buildWebAppRoutes([]byte(appRouteTestManifest))
	require.NoError(t, err)
	outer := gin.New()
	outer.NoRoute(routes.serve(pages))

	// Canonical public live model renders indexable head + specs + cross-links without CJK leakage.
	resp := performHostRequest(outer, http.MethodGet, "/pricing/seedance-2-5", "omnimux.ai")
	require.Equal(t, http.StatusOK, resp.Code)
	assert.Empty(t, resp.Header().Get("X-Robots-Tag"))
	assert.Equal(t, middleware.PublicHTMLCacheControl, resp.Header().Get("Cache-Control"))
	body := resp.Body.String()
	assert.False(t, containsCJK(body), "English pricing model page must not leak Chinese DB description")
	assert.NotContains(t, body, "\u00b7")

	titleMatch := regexp.MustCompile(`<title>([^<]+)</title>`).FindStringSubmatch(body)
	require.Len(t, titleMatch, 2)
	assert.LessOrEqual(t, len(titleMatch[1]), 60)
	assert.Contains(t, titleMatch[1], "Seedance 2.5")

	descMatch := regexp.MustCompile(`<meta name="description" content="([^"]+)"`).FindStringSubmatch(body)
	require.Len(t, descMatch, 2)
	assert.LessOrEqual(t, len([]rune(descMatch[1])), 160)
	assert.Contains(t, descMatch[1], "no subscription")

	assert.Contains(t, body, `<meta name="omnimux-server-head-path" content="/pricing/seedance-2-5" />`)
	assert.Contains(t, body, `<link rel="canonical" href="https://omnimux.ai/pricing/seedance-2-5" />`)
	assert.Contains(t, body, `<meta name="robots" content="index,follow" />`)
	assert.Contains(t, body, `"@type":"SoftwareApplication"`)
	assert.Contains(t, body, `"@type":"BreadcrumbList"`)
	assert.Contains(t, body, `<noscript><div id="geo-ssr">`)
	assert.Contains(t, body, `https://omnimux.ai/inspiration/models/seedance-2.5`)
	assert.Contains(t, body, `https://omnimux.ai/blog/seedance-2-5-prompting-timestamps-and-camera-guide`)
	assert.Contains(t, body, `Text-to-Video`)

	// Trailing slash on model URL redirects 301 cleanly.
	trailing := performHostRequest(outer, http.MethodGet, "/pricing/seedance-2-5/?utm=1", "omnimux.ai")
	assert.Equal(t, http.StatusMovedPermanently, trailing.Code)
	assert.Equal(t, "/pricing/seedance-2-5?utm=1", trailing.Header().Get("Location"))

	// Version snapshot, non-public group, encoded slash, and uncontracted models stay 200 noindex.
	for _, path := range []string{"/pricing/jev-1.16.0", "/pricing/jev-1.13.0", "/pricing/jev-latest", "/pricing/jev-preview", "/pricing/vendor%2Fmodel", "/pricing/internal-vip-only", "/pricing/uncontracted-legacy"} {
		res := performHostRequest(outer, http.MethodGet, path, "omnimux.ai")
		assert.Equal(t, http.StatusOK, res.Code, path)
		assert.Equal(t, "noindex, follow", res.Header().Get("X-Robots-Tag"), path)
		assert.Contains(t, res.Body.String(), "<title>Workspace | OmniMux</title>", path)
	}

	// Data-family model with billing.unit="call" renders "Data API" without duplicate "API API" and "Billed per call".
	dataResp := performHostRequest(outer, http.MethodGet, "/pricing/tiktok-video", "omnimux.ai")
	require.Equal(t, http.StatusOK, dataResp.Code)
	assert.Contains(t, dataResp.Body.String(), "Data API pricing and specs on OmniMux")
	assert.NotContains(t, dataResp.Body.String(), "API API")
	assert.Contains(t, dataResp.Body.String(), "Billed per call using pay-per-generation credits")

	// Table check verifying Data API avoids duplicate "API API" while other modalities keep "API".
	for _, tc := range []struct {
		name string
		row  model.Pricing
		want string
	}{
		{
			name: "data family",
			row: model.Pricing{
				ModelName: "instagram-user",
				BrandName: "Instagram",
				Contract: &modelcontracts.Contract{
					ModelID:         "instagram-user",
					SchemaVersion:   modelcontracts.SchemaVersion,
					ExecutionStatus: modelcontracts.ExecutionStatusLive,
					Family:          "data",
					BrandName:       "Instagram",
				},
			},
			want: "Instagram User Data API pricing and specs on OmniMux.",
		},
		{
			name: "video family",
			row: model.Pricing{
				ModelName: "sample-video",
				BrandName: "Acme",
				Contract: &modelcontracts.Contract{
					ModelID:         "sample-video",
					SchemaVersion:   modelcontracts.SchemaVersion,
					ExecutionStatus: modelcontracts.ExecutionStatusLive,
					Family:          "video",
					BrandName:       "Acme",
				},
			},
			want: "Sample Video by Acme Video Generation API pricing and specs on OmniMux.",
		},
		{
			name: "image family",
			row: model.Pricing{
				ModelName: "sample-image",
				BrandName: "Acme",
				Contract: &modelcontracts.Contract{
					ModelID:         "sample-image",
					SchemaVersion:   modelcontracts.SchemaVersion,
					ExecutionStatus: modelcontracts.ExecutionStatusLive,
					Family:          "image",
					BrandName:       "Acme",
				},
			},
			want: "Sample Image by Acme Image Generation API pricing and specs on OmniMux.",
		},
		{
			name: "audio family",
			row: model.Pricing{
				ModelName: "sample-audio",
				BrandName: "Acme",
				Contract: &modelcontracts.Contract{
					ModelID:         "sample-audio",
					SchemaVersion:   modelcontracts.SchemaVersion,
					ExecutionStatus: modelcontracts.ExecutionStatusLive,
					Family:          "audio",
					BrandName:       "Acme",
				},
			},
			want: "Sample Audio by Acme Audio & Speech AI API pricing and specs on OmniMux.",
		},
		{
			name: "text default",
			row: model.Pricing{
				ModelName: "sample-chat",
				BrandName: "Acme",
			},
			want: "Sample Chat by Acme Text & Multimodal AI API pricing and specs on OmniMux.",
		},
	} {
		desc := pricingModelMetaDescription(tc.row)
		assert.Contains(t, desc, tc.want, tc.name)
		assert.NotContains(t, desc, "API API", tc.name)
	}

	// Non-existent model returns real 404.
	missing := performHostRequest(outer, http.MethodGet, "/pricing/no-such-model", "omnimux.ai")
	assert.Equal(t, http.StatusNotFound, missing.Code)
	assert.Equal(t, "noindex, follow", missing.Header().Get("X-Robots-Tag"))

	// Canonical jev model renders Structured Judgment capability label cleanly.
	jevResp := performHostRequest(outer, http.MethodGet, "/pricing/jev", "omnimux.ai")
	require.Equal(t, http.StatusOK, jevResp.Code)
	assert.Empty(t, jevResp.Header().Get("X-Robots-Tag"))
	assert.Contains(t, jevResp.Body.String(), "Structured Judgment")

	// Canonical gpt-image-2.6 pricing page indexes cleanly and cross-links prompt & guide hubs.
	gpt26Resp := performHostRequest(outer, http.MethodGet, "/pricing/gpt-image-2.6", "omnimux.ai")
	require.Equal(t, http.StatusOK, gpt26Resp.Code)
	assert.Empty(t, gpt26Resp.Header().Get("X-Robots-Tag"))
	assert.Contains(t, gpt26Resp.Body.String(), `https://omnimux.ai/inspiration/models/gpt-image-2.5`)

	// api. subdomain never indexes public model pages.
	apiResp := performHostRequest(outer, http.MethodGet, "/pricing/gpt-image-2.6", "api.omnimux.ai")
	assert.Equal(t, http.StatusOK, apiResp.Code)
	assert.Equal(t, "noindex, follow", apiResp.Header().Get("X-Robots-Tag"))
	assert.Equal(t, middleware.PrivateHTMLCacheControl, apiResp.Header().Get("Cache-Control"))
	assert.Contains(t, apiResp.Body.String(), `<meta name="robots" content="noindex,follow" />`)
	assert.NotContains(t, apiResp.Body.String(), `<meta name="robots" content="index,follow" />`)

	// Decoupled dynamic sitemap appends indexable pricing models even when inspiration snapshot is nil,
	// preserving xmlns:xhtml and excluding aliases, private models, and uncontracted models.
	staticXML := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">
  <url><loc>https://omnimux.ai/</loc><lastmod>2026-11-28</lastmod></url>
</urlset>
`)
	merged := string(renderDynamicSitemapWithModels(staticXML, "https://omnimux.ai", nil, indexablePricingModels()))
	assert.Contains(t, merged, `xmlns:xhtml="http://www.w3.org/1999/xhtml"`)
	assert.Contains(t, merged, `<url><loc>https://omnimux.ai/pricing/seedance-2-5</loc><lastmod>2026-11-28</lastmod></url>`)
	assert.Contains(t, merged, `<url><loc>https://omnimux.ai/pricing/gpt-image-2.6</loc><lastmod>2026-11-28</lastmod></url>`)
	assert.Equal(t, "Structured Judgment", formatPricingOperationLabel("judgment"))
	assert.Equal(t, "Sound Effects", formatPricingOperationLabel("sound_effect_generation"))
	assert.NotContains(t, merged, "gpt-image-2.5")
	assert.NotContains(t, merged, "jev-1.16.0")
	assert.NotContains(t, merged, "jev-1.13.0")
	assert.NotContains(t, merged, "jev-latest")
	assert.NotContains(t, merged, "jev-preview")
	assert.NotContains(t, merged, "vendor%2Fmodel")
	assert.NotContains(t, merged, "internal-vip-only")
	assert.NotContains(t, merged, "uncontracted-legacy")
}

func TestRetiredPricingModelRedirects(t *testing.T) {
	liveRows := []model.Pricing{
		{ModelName: "gpt-image-2.6", BrandName: "OpenAI", EnableGroup: []string{"all"}, Contract: pricingTestContract("gpt-image-2.6", "OpenAI", "text_to_image")},
		{ModelName: "seedream-5-5", BrandName: "ByteDance", EnableGroup: []string{"all"}, Contract: pricingTestContract("seedream-5-5", "ByteDance", "text_to_image")},
	}
	pages, err := buildWebSearchPages([]byte(searchPageTestShell), searchPageTestManifest(t))
	require.NoError(t, err)
	routes, err := buildWebAppRoutes([]byte(appRouteTestManifest))
	require.NoError(t, err)
	outer := gin.New()
	outer.NoRoute(routes.serve(pages))
	pagesOnly := gin.New()
	pagesOnly.NoRoute(pages.serve)

	t.Run("redirects retired slugs when successor is live", func(t *testing.T) {
		withStubbedPricingPagesCatalog(t, liveRows)
		for _, tc := range []struct {
			path string
			want string
		}{
			{path: "/pricing/gpt-image-2.5?utm_source=test", want: "/pricing/gpt-image-2.6?utm_source=test"},
			{path: "/pricing/seedream-5-0-pro", want: "/pricing/seedream-5-5"},
		} {
			resp := performHostRequest(outer, http.MethodGet, tc.path, "omnimux.ai")
			assert.Equal(t, http.StatusMovedPermanently, resp.Code, tc.path)
			assert.Equal(t, tc.want, resp.Header().Get("Location"), tc.path)
			direct := performHostRequest(pagesOnly, http.MethodGet, tc.path, "omnimux.ai")
			assert.Equal(t, http.StatusMovedPermanently, direct.Code, tc.path)
			assert.Equal(t, tc.want, direct.Header().Get("Location"), tc.path)
		}
	})

	t.Run("returns 404 when successor is missing, private-only, or double-encoded", func(t *testing.T) {
		withStubbedPricingPagesCatalog(t, nil)
		resp := performHostRequest(outer, http.MethodGet, "/pricing/gpt-image-2.5", "omnimux.ai")
		assert.Equal(t, http.StatusNotFound, resp.Code)

		withStubbedPricingPagesCatalog(t, []model.Pricing{
			{ModelName: "gpt-image-2.6", BrandName: "OpenAI", EnableGroup: []string{"vip-internal"}, Contract: pricingTestContract("gpt-image-2.6", "OpenAI", "text_to_image")},
		})
		privResp := performHostRequest(outer, http.MethodGet, "/pricing/gpt-image-2.5", "omnimux.ai")
		assert.Equal(t, http.StatusNotFound, privResp.Code)

		withStubbedPricingPagesCatalog(t, liveRows)
		doubleEnc := performHostRequest(pagesOnly, http.MethodGet, "/pricing/gpt-image-2%252e5", "omnimux.ai")
		assert.Equal(t, http.StatusOK, doubleEnc.Code)
		assert.Equal(t, "noindex, follow", doubleEnc.Header().Get("X-Robots-Tag"))
		assert.Empty(t, doubleEnc.Header().Get("Location"))
	})

	t.Run("serves normally when old slug is live", func(t *testing.T) {
		withStubbedPricingPagesCatalog(t, append([]model.Pricing{
			{ModelName: "gpt-image-2.5", BrandName: "OpenAI", EnableGroup: []string{"all"}, Contract: pricingTestContract("gpt-image-2.5", "OpenAI", "text_to_image")},
		}, liveRows...))
		resp := performHostRequest(outer, http.MethodGet, "/pricing/gpt-image-2.5", "omnimux.ai")
		assert.Equal(t, http.StatusOK, resp.Code)
		assert.Empty(t, resp.Header().Get("Location"))
	})
}
