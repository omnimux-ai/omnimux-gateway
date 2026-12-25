package router

import (
	"embed"
	"net/http"
	"os"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/gin-contrib/gzip"
	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
)

// WebAssets holds the embedded dashboard frontend assets.
type WebAssets struct {
	BuildFS   embed.FS
	IndexPage []byte
}

func SetWebRouter(router *gin.Engine, assets WebAssets, pluginDispatcher gin.HandlerFunc) {
	frontendFS := common.EmbedFolder(assets.BuildFS, "web/dist")
	setWebRouterWithFrontendFS(router, assets, frontendFS, pluginDispatcher)
}

func setWebRouterWithFrontendFS(router *gin.Engine, assets WebAssets, frontendFS static.ServeFileSystem, pluginDispatcher gin.HandlerFunc) {
	compress := gzip.Gzip(gzip.DefaultCompression)
	// fork: assemble all page types before injecting the existing Umami script.
	searchManifest, manifestErr := assets.BuildFS.ReadFile("web/dist/search-pages.json")
	entryManifest, entryManifestErr := assets.BuildFS.ReadFile("web/dist/entry-manifest.json")
	staticSitemap, _ := assets.BuildFS.ReadFile("web/dist/sitemap.xml")
	searchPages, pageErr := buildWebSearchPages(assets.IndexPage, searchManifest)
	entryErr := searchPages.injectEntryAssets(entryManifest)
	if entryManifestErr != nil {
		common.SysError(common.LogText("frontend entry manifest unavailable; falling back to client entry loading: %s", entryManifestErr.Error()))
	} else if entryErr != nil {
		common.SysError(common.LogText("frontend entry manifest invalid; falling back to client entry loading: %s", entryErr.Error()))
	}
	searchPages.injectUmami(os.Getenv("UMAMI_WEBSITE_ID"), os.Getenv("UMAMI_SCRIPT_URL"), os.Getenv("UMAMI_DOMAINS"))
	searchPages.injectChatwoot(
		os.Getenv("CHATWOOT_BASE_URL"),
		os.Getenv("CHATWOOT_WEBSITE_TOKEN"),
		os.Getenv("CHATWOOT_DARK_MODE"),
	)
	if manifestErr != nil {
		common.SysError(common.LogText("frontend search-page manifest unavailable; SPA pages are noindex: %s", manifestErr.Error()))
	} else if pageErr != nil {
		common.SysError(common.LogText("frontend search-page manifest invalid; unavailable pages are noindex: %s", pageErr.Error()))
	}
	appManifest, appManifestErr := assets.BuildFS.ReadFile("web/dist/app-routes.json")
	appRoutes, appRoutesErr := buildWebAppRoutes(appManifest)
	if appManifestErr != nil {
		common.SysError(common.LogText("frontend application-route manifest unavailable; retaining noindex SPA fallback: %s", appManifestErr.Error()))
	} else if appRoutesErr != nil {
		common.SysError(common.LogText("frontend application-route manifest invalid; retaining noindex SPA fallback: %s", appRoutesErr.Error()))
	}
	servePage := appRoutes.serve(searchPages)

	// CLI install one-liner and agent onboarding guide: serve from embedded
	// frontend public assets when present; otherwise redirect to raw GitHub
	// copies so direct curl requests work even when SPA NoRoute would otherwise
	// swallow the path.
	router.GET("/install.sh", serveEmbeddedAssetOrRaw(
		assets.BuildFS.ReadFile,
		"web/dist/install.sh",
		"https://raw.githubusercontent.com/omnimux-ai/omnimux-gateway/main/web/public/install.sh",
		"text/x-shellscript; charset=utf-8",
	))
	router.GET("/install.ps1", serveEmbeddedAssetOrRaw(
		assets.BuildFS.ReadFile,
		"web/dist/install.ps1",
		"https://raw.githubusercontent.com/omnimux-ai/omnimux-gateway/main/web/public/install.ps1",
		"text/plain; charset=utf-8",
	))

	serveAgentsGuide := serveEmbeddedAssetOrRaw(
		assets.BuildFS.ReadFile,
		"web/dist/agents.md",
		"https://raw.githubusercontent.com/omnimux-ai/omnimux-gateway/main/web/public/agents.md",
		"text/markdown; charset=utf-8",
	)
	router.GET("/agents.md", serveAgentsGuide)
	router.HEAD("/agents.md", serveAgentsGuide)

	// fork: seo-audit-batch1 — there is no Chinese marketing homepage, so the
	// bare language prefix goes to the homepage in one permanent hop. Both
	// spellings are registered routes: the relay's /:mode/mj group makes gin
	// answer an unregistered GET /zh/ with its own trailing-slash redirect to
	// /zh before NoRoute runs, which would add a second hop.
	zhRoot := func(c *gin.Context) {
		c.Set(middleware.RouteTagKey, "web")
		location := "/"
		if c.Request.URL.RawQuery != "" {
			location += "?" + c.Request.URL.RawQuery
		}
		c.Header("Cache-Control", "no-cache")
		c.Redirect(http.StatusMovedPermanently, location)
	}
	for _, path := range []string{"/zh", "/zh/"} {
		router.GET(path, zhRoot)
		router.HEAD(path, zhRoot)
	}

	// Redirect legacy /docs paths on the marketing host to the docs subdomain.
	docsRoot := func(c *gin.Context) {
		c.Set(middleware.RouteTagKey, "web")
		location := "https://docs.omnimux.ai/"
		if c.Request.URL.RawQuery != "" {
			location += "?" + c.Request.URL.RawQuery
		}
		c.Header("Cache-Control", "no-cache")
		c.Redirect(http.StatusMovedPermanently, location)
	}
	for _, path := range []string{"/docs", "/docs/"} {
		router.GET(path, docsRoot)
		router.HEAD(path, docsRoot)
	}

	router.NoRoute(
		pluginDispatcher,
		middleware.RouteTag("web"),
		func(c *gin.Context) {
			// ServeFrontendFiles sends build files already compressed.
			if !frontendFS.Exists("/", c.Request.URL.Path) {
				compress(c)
			}
		},
		middleware.AccessTokenAudit(),
		middleware.GlobalWebRateLimit(frontendFS),
		middleware.Cache(),
		func(c *gin.Context) {
			c.Header("X-Content-Type-Options", "nosniff")
			switch c.Request.URL.Path {
			case "/index.html":
				location := "/"
				if c.Request.URL.RawQuery != "" {
					location += "?" + c.Request.URL.RawQuery
				}
				c.Header("Cache-Control", "no-cache")
				c.Redirect(http.StatusMovedPermanently, location)
				c.Abort()
			case "/search-pages.json", "/app-routes.json", "/entry-manifest.json":
				c.Header("Cache-Control", "no-cache")
				c.Header("X-Robots-Tag", "noindex, follow")
				c.AbortWithStatus(http.StatusNotFound)
			case "/robots.txt":
				canonicalSiteURL := searchPageCanonicalHost(searchPages.public["/"])
				if canonicalSiteURL == "" {
					canonicalSiteURL = searchPageCanonicalHost(assets.IndexPage)
				}
				c.Header("Cache-Control", "no-cache")
				if isAPISubdomainHost(c.Request.Host, canonicalSiteURL) && (c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead) {
					c.Header("X-Robots-Tag", "noindex, nofollow")
					if c.Request.Method == http.MethodHead {
						c.Header("Content-Type", "text/plain; charset=utf-8")
						c.Status(http.StatusOK)
						c.Abort()
						return
					}
					c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte("User-agent: *\nDisallow: /\n"))
					c.Abort()
				}
			case "/sitemap.xml":
				canonicalSiteURL := searchPageCanonicalHost(searchPages.public["/"])
				if canonicalSiteURL == "" {
					canonicalSiteURL = searchPageCanonicalHost(assets.IndexPage)
				}
				c.Header("Cache-Control", "no-cache")
				if isAPISubdomainHost(c.Request.Host, canonicalSiteURL) {
					c.Header("X-Robots-Tag", "noindex, follow")
					c.AbortWithStatus(http.StatusNotFound)
				} else if len(staticSitemap) > 0 && (c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead) {
					serveDynamicSitemapWithModels(c, staticSitemap, canonicalSiteURL, searchPages.catalog.get(canonicalSiteURL), indexablePricingModels())
					c.Abort()
				}
			default:
				if strings.HasSuffix(c.Request.URL.Path, ".html") {
					c.Header("X-Robots-Tag", "noindex, follow")
				}
			}
		},
		middleware.ServeFrontendFiles(frontendFS),
		func(c *gin.Context) {
			if strings.HasPrefix(c.Request.RequestURI, "/v1") || strings.HasPrefix(c.Request.RequestURI, "/api") || strings.HasPrefix(c.Request.RequestURI, "/assets") {
				controller.RelayNotFound(c)
				return
			}
			if strings.HasPrefix(c.Request.URL.Path, "/static/") {
				c.Header("Cache-Control", middleware.PrivateHTMLCacheControl)
				c.Header("X-Robots-Tag", "noindex, follow")
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			servePage(c)
		},
	)
}

func serveEmbeddedAssetOrRaw(readFile func(string) ([]byte, error), distPath, rawURL, contentType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Set(middleware.RouteTagKey, "web")
		data, err := readFile(distPath)
		if err != nil {
			c.Redirect(http.StatusFound, rawURL)
			return
		}
		c.Header("Cache-Control", "no-cache")
		c.Header("X-Content-Type-Options", "nosniff")
		if c.Request.Method == http.MethodHead {
			c.Header("Content-Type", contentType)
			c.Status(http.StatusOK)
			return
		}
		c.Data(http.StatusOK, contentType, data)
	}
}
