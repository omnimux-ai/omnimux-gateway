package router

import (
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	htmlparser "golang.org/x/net/html"
	"gorm.io/gorm"
)

// fork: only pages with public, route-specific content may be indexed.
var publicSearchPagePaths = [...]string{"/", "/ai-influencer-studio", "/about", "/privacy", "/terms", "/refunds", "/acceptable-use", "/pricing", "/inspiration", "/inspiration/tiktok", "/guides", "/guides/create-ai-character", "/guides/recreate-video-with-your-character", "/tools", "/zh/tools", "/zh-tw/tools", "/ja/tools", "/es/tools", "/id/tools", "/tools/synthetic-performer-tagger", "/zh/tools/synthetic-performer-tagger", "/zh-tw/tools/synthetic-performer-tagger", "/ja/tools/synthetic-performer-tagger", "/es/tools/synthetic-performer-tagger", "/id/tools/synthetic-performer-tagger", "/tools/ai-image-generator", "/zh/tools/ai-image-generator", "/zh-tw/tools/ai-image-generator", "/ja/tools/ai-image-generator", "/es/tools/ai-image-generator", "/id/tools/ai-image-generator", "/tools/virtual-try-on", "/zh/tools/virtual-try-on", "/zh-tw/tools/virtual-try-on", "/ja/tools/virtual-try-on", "/es/tools/virtual-try-on", "/id/tools/virtual-try-on", "/tools/tiktok-safe-zone-checker", "/zh/tools/tiktok-safe-zone-checker", "/zh-tw/tools/tiktok-safe-zone-checker", "/ja/tools/tiktok-safe-zone-checker", "/es/tools/tiktok-safe-zone-checker", "/id/tools/tiktok-safe-zone-checker", "/tools/tiktok-video-downloader", "/tools/tiktok-photo-downloader", "/tools/tiktok-transcript-generator", "/tools/tiktok-profile-picture-downloader", "/zh/tools/tiktok-video-downloader", "/zh/tools/tiktok-photo-downloader", "/zh/tools/tiktok-transcript-generator", "/zh/tools/tiktok-profile-picture-downloader", "/zh-tw/tools/tiktok-video-downloader", "/zh-tw/tools/tiktok-photo-downloader", "/zh-tw/tools/tiktok-transcript-generator", "/zh-tw/tools/tiktok-profile-picture-downloader", "/ja/tools/tiktok-video-downloader", "/ja/tools/tiktok-photo-downloader", "/ja/tools/tiktok-transcript-generator", "/ja/tools/tiktok-profile-picture-downloader", "/es/tools/tiktok-video-downloader", "/es/tools/tiktok-photo-downloader", "/es/tools/tiktok-transcript-generator", "/es/tools/tiktok-profile-picture-downloader", "/id/tools/tiktok-video-downloader", "/id/tools/tiktok-photo-downloader", "/id/tools/tiktok-transcript-generator", "/id/tools/tiktok-profile-picture-downloader", "/mcp", "/cli", "/skills", "/zh/mcp", "/zh/cli", "/zh/skills", "/zh-tw/mcp", "/zh-tw/cli", "/zh-tw/skills", "/ja/mcp", "/ja/cli", "/ja/skills", "/es/mcp", "/es/cli", "/es/skills", "/id/mcp", "/id/cli", "/id/skills"}

// fork: these editorial routes must never degrade to a successful application shell.
var staticGuidePagePaths = map[string]bool{
	"/guides": true, "/guides/create-ai-character": true, "/guides/recreate-video-with-your-character": true,
}

type webSearchPage struct {
	Head         string `json:"head"`
	Summary      string `json:"summary"`
	DocumentHTML string `json:"documentHtml,omitempty"`
}

type webSearchManifest struct {
	Pages   map[string]webSearchPage `json:"pages"`
	Private webSearchPage            `json:"private"`
}

// inspirationShareLookup resolves an active share by id; injectable for tests.
var inspirationShareLookup = model.GetInspirationShareByShareId

type webSearchPages struct {
	public      map[string][]byte
	private     []byte
	notFound    []byte
	unavailable []byte
	catalog     *inspirationCatalogStore
}

func (pages webSearchPages) notFoundPage() []byte {
	if len(pages.notFound) > 0 {
		return pages.notFound
	}
	return pages.private
}

func buildWebSearchPages(indexPage, manifestData []byte) (webSearchPages, error) {
	pages := webSearchPages{
		public: make(map[string][]byte), private: indexPage, notFound: indexPage,
		catalog: newInspirationCatalogStore(),
		unavailable: []byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Guide temporarily unavailable | OmniMux</title><meta name="robots" content="noindex,follow"><!--umami-->
</head><body><main><h1>Guide temporarily unavailable</h1><p>Please try again later.</p><a href="/">Back to OmniMux</a></main></body></html>`),
	}
	index := string(indexPage)
	var problems []string
	privatePage, err := renderWebSearchPage(index, webSearchPage{
		Head: `<meta name="robots" content="noindex,follow" />`,
	})
	if err != nil {
		// Older shells remain usable, but the response header still excludes them.
		problems = append(problems, err.Error())
	} else {
		pages.private = privatePage
		pages.notFound = privatePage
	}
	var manifest webSearchManifest
	if err := common.Unmarshal(manifestData, &manifest); err != nil {
		return pages, err
	}
	if manifest.Private.Head != "" && err == nil {
		privatePage, err = renderWebSearchPage(index, webSearchPage{Head: manifest.Private.Head})
		if err != nil {
			return pages, err
		}
		pages.private = privatePage
		pages.notFound = privatePage
	}
	for _, path := range publicSearchPagePaths {
		page, ok := manifest.Pages[path]
		if staticGuidePagePaths[path] {
			if !ok || strings.TrimSpace(page.Head) == "" {
				problems = append(problems, "missing static document metadata: "+path)
				continue
			}
			body, docErr := renderWebGuideDocument(page.DocumentHTML)
			if docErr != nil {
				problems = append(problems, path+": "+docErr.Error())
				continue
			}
			pages.public[path] = body
			continue
		}
		if !ok || strings.TrimSpace(page.Head) == "" || strings.TrimSpace(page.Summary) == "" {
			problems = append(problems, "missing public page metadata: "+path)
			continue
		}
		body, err := renderWebSearchPage(index, page)
		if err != nil {
			problems = append(problems, path+": "+err.Error())
			continue
		}
		// fork: the desktop landing page is the omnimux.ai homepage, so every
		// public page carries the desktop surface marker and pricing group.
		body = desktopSurfaceShell(body)
		// fork: localized public pages share the English shell; override the root
		// language from the URL prefix so <html lang> matches hreflang.
		for _, loc := range []struct {
			prefix string
			lang   string
		}{
			{"/zh/", "zh-Hans"},
			{"/zh-tw/", "zh-Hant"},
			{"/ja/", "ja"},
			{"/es/", "es"},
			{"/id/", "id"},
		} {
			if strings.HasPrefix(path, loc.prefix) {
				body = []byte(strings.Replace(string(body), `<html lang="en"`, `<html lang="`+loc.lang+`"`, 1))
				break
			}
		}
		pages.public[path] = body
	}
	if len(problems) > 0 {
		return pages, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	// fork: `d.omnimux.ai` is retired and redirects here, so the request host no
	// longer selects a surface; the private shell gets the same marker.
	pages.private = desktopSurfaceShell(pages.private)
	pages.notFound = pages.private
	return pages, nil
}

func renderWebGuideDocument(document string) ([]byte, error) {
	lower := strings.ToLower(document)
	for _, marker := range []string{"<!doctype html>", "<html", "</html>", "<head", "</head>", "<body", "</body>"} {
		if !strings.Contains(lower, marker) {
			return nil, fmt.Errorf("incomplete static document")
		}
	}
	doc, err := htmlparser.Parse(strings.NewReader(document))
	if err != nil {
		return nil, fmt.Errorf("invalid static document: %w", err)
	}
	// A complete shell or noscript summary is not an editorial document.
	var hasMainContent func(*htmlparser.Node, bool) bool
	hasMainContent = func(node *htmlparser.Node, inMain bool) bool {
		if node.Type == htmlparser.ElementNode {
			switch node.Data {
			case "noscript", "script", "style", "template":
				return false
			case "main":
				inMain = true
			}
		}
		if inMain && node.Type == htmlparser.TextNode && strings.TrimSpace(node.Data) != "" {
			return true
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if hasMainContent(child, inMain) {
				return true
			}
		}
		return false
	}
	if !hasMainContent(doc, false) {
		return nil, fmt.Errorf("static document has no visible main content")
	}
	return []byte(document), nil
}

func renderWebSearchPage(index string, page webSearchPage) ([]byte, error) {
	for _, block := range []struct {
		name    string
		content string
	}{{"head", page.Head}, {"summary", page.Summary}} {
		start := "<!--omnimux-page-" + block.name + "-->"
		end := "<!--/omnimux-page-" + block.name + "-->"
		if strings.Count(index, start) != 1 || strings.Count(index, end) != 1 {
			return nil, fmt.Errorf("missing or duplicate search-page %s markers", block.name)
		}
		before, after, _ := strings.Cut(index, start)
		_, remainder, found := strings.Cut(after, end)
		if !found {
			return nil, fmt.Errorf("invalid search-page %s markers", block.name)
		}
		index = before + start + block.content + end + remainder
	}
	return []byte(index), nil
}

// searchPageCanonicalHost returns the public site URL recorded in the landing
// head (the build-time VITE_SITE_URL), so share-page canonical links stay on
// omnimux.ai regardless of the request host.
func searchPageCanonicalHost(home []byte) string {
	marker := `rel="canonical" href="`
	index := strings.Index(string(home), marker)
	if index < 0 {
		return ""
	}
	url := string(home)[index+len(marker):]
	end := strings.Index(url, `"`)
	if end < 0 {
		return ""
	}
	return strings.TrimSuffix(url[:end], "/")
}

// isAPISubdomainHost reports whether requestHost targets the `api.` subdomain
// of canonicalSiteURL so gateway API hosts never compete in web search results.
func isAPISubdomainHost(requestHost, canonicalSiteURL string) bool {
	reqHost := strings.ToLower(strings.TrimSpace(requestHost))
	if host, _, err := net.SplitHostPort(reqHost); err == nil {
		reqHost = host
	}
	reqHost = strings.Trim(reqHost, "[]")
	parsed, err := url.Parse(strings.TrimSpace(canonicalSiteURL))
	if err != nil {
		return false
	}
	siteHost := strings.ToLower(strings.TrimSpace(parsed.Hostname()))
	siteHost = strings.TrimPrefix(siteHost, "www.")
	if reqHost == "" || siteHost == "" {
		return false
	}
	return reqHost == "api."+siteHost
}

// applyAPISubdomainNoindex aligns the HTML meta robots directive with the
// X-Robots-Tag header on api. subdomains so crawlers never see conflicting signals.
var apiSubdomainMetaRobotsPattern = regexp.MustCompile(`(?i)<meta\s+name="robots"\s+content="index,\s*follow"\s*/?>`)

func applyAPISubdomainNoindex(page []byte) []byte {
	return apiSubdomainMetaRobotsPattern.ReplaceAll(page, []byte(`<meta name="robots" content="noindex,follow" />`))
}

// fork: inspiration share pages get their own indexable head only when the
// share is a durable, complete record. Ephemeral (72h) and incomplete shares
// stay noindex so temporary links never enter the index.
func inspirationShareIndexable(share *model.InspirationShare) bool {
	return share != nil &&
		share.ExpiresAt == nil &&
		strings.TrimSpace(share.Title) != "" &&
		strings.TrimSpace(share.Description) != "" &&
		strings.TrimSpace(share.CoverUrl) != ""
}

var htmlEscaper = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;",
)

// fork: render the share-specific head inside the private application shell so
// the SPA still hydrates PromptGallery while crawlers read real metadata.
func inspirationShareHead(siteUrl, shareId string, share *model.InspirationShare) string {
	esc := htmlEscaper.Replace
	title := fmt.Sprintf("%s | OmniMux Inspiration", esc(share.Title))
	description := strings.TrimSpace(share.Description)
	if len(description) > 160 {
		description = strings.TrimSpace(description[:160])
	}
	description = esc(description)
	canonical := fmt.Sprintf("%s/s/%s", siteUrl, esc(shareId))
	cover := esc(share.CoverUrl)
	return strings.Join([]string{
		`<title>` + title + `</title>`,
		`<meta name="title" content="` + title + `" />`,
		`<meta name="omnimux-seo-title" content="` + title + `" />`,
		`<meta name="description" content="` + description + `" />`,
		`<meta name="robots" content="index,follow" />`,
		`<link rel="canonical" href="` + canonical + `" />`,
		`<meta property="og:type" content="article" />`,
		`<meta property="og:url" content="` + canonical + `" />`,
		`<meta property="og:title" content="` + title + `" />`,
		`<meta property="og:description" content="` + description + `" />`,
		`<meta property="og:site_name" content="OmniMux" />`,
		`<meta property="og:image" content="` + cover + `" />`,
		`<meta name="twitter:card" content="summary_large_image" />`,
		`<meta name="twitter:title" content="` + title + `" />`,
		`<meta name="twitter:description" content="` + description + `" />`,
		`<meta name="twitter:image" content="` + cover + `" />`,
	}, "\n")
}

// serveSharePage handles /s/<share_id>. Eligible permanent shares get an
// indexable head; everything else falls back to the noindex application shell.
func (pages webSearchPages) serveSharePage(c *gin.Context, index string) {
	servePrivate := func() {
		middleware.SetHTMLCacheHeaders(c, false)
		c.Header("X-Robots-Tag", "noindex, follow")
		c.Data(http.StatusOK, "text/html; charset=utf-8", pages.private)
	}
	shareId := strings.TrimPrefix(index, "/s/")
	if shareId == "" || strings.Contains(shareId, "/") {
		servePrivate()
		return
	}
	share, err := inspirationShareLookup(shareId)
	// fork: seo-audit-batch2 — a missing or expired share is a real 404; other
	// lookup failures keep the noindex shell so an outage is not a 404.
	if errors.Is(err, gorm.ErrRecordNotFound) {
		middleware.SetHTMLCacheHeaders(c, false)
		c.Header("X-Robots-Tag", "noindex, follow")
		c.Data(http.StatusNotFound, "text/html; charset=utf-8", pages.notFoundPage())
		return
	}
	if err != nil || !inspirationShareIndexable(share) {
		servePrivate()
		return
	}
	siteUrl := searchPageCanonicalHost(pages.public["/"])
	head := inspirationShareHead(siteUrl, shareId, share)
	page, renderErr := renderWebSearchPage(string(pages.private), webSearchPage{Head: head, Summary: ""})
	if renderErr != nil {
		servePrivate()
		return
	}
	if isAPISubdomainHost(c.Request.Host, siteUrl) {
		middleware.SetHTMLCacheHeaders(c, false)
		c.Header("X-Robots-Tag", "noindex, follow")
		page = applyAPISubdomainNoindex(page)
	} else {
		middleware.SetHTMLCacheHeaders(c, true)
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", page)
}

const entryAssetsPlaceholder = "<!--omnimux-entry-assets-->"

type webEntryManifest struct {
	Landing []string `json:"landing"`
	App     []string `json:"app"`
}

func renderEntryAssetTags(entryName string, files []string) string {
	if entryName != "landing" && entryName != "app" {
		return ""
	}
	var b strings.Builder
	for _, file := range files {
		if !strings.HasPrefix(file, "/static/") {
			continue
		}
		escaped := html.EscapeString(file)
		if strings.HasSuffix(file, ".css") {
			b.WriteString(`<link rel="stylesheet" href="`)
			b.WriteString(escaped)
			b.WriteString(`" />`)
		} else if strings.HasSuffix(file, ".js") {
			b.WriteString(`<script defer src="`)
			b.WriteString(escaped)
			b.WriteString(`"></script>`)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	b.WriteString(`<script>window.__OMNIMUX_BOOTSTRAPPED_ENTRY__="`)
	b.WriteString(entryName)
	b.WriteString(`"</script>`)
	return b.String()
}

func replaceEntryAssets(page []byte, snippet string) []byte {
	doc := string(page)
	if !strings.Contains(doc, entryAssetsPlaceholder) {
		return page
	}
	replaced := strings.Replace(doc, entryAssetsPlaceholder, snippet, 1)
	return []byte(strings.ReplaceAll(replaced, entryAssetsPlaceholder, ""))
}

// injectEntryAssets embeds route-appropriate landing/app entry tags into the
// HTML shell so browsers discover and fetch critical assets in parallel with
// index.js instead of waiting for dynamic DOM script insertion.
func (pages *webSearchPages) injectEntryAssets(manifestData []byte) error {
	var manifest webEntryManifest
	var unmarshalErr error
	landingTags := ""
	appTags := ""
	if len(manifestData) > 0 {
		if err := common.Unmarshal(manifestData, &manifest); err != nil {
			unmarshalErr = err
		} else {
			landingTags = renderEntryAssetTags("landing", manifest.Landing)
			appTags = renderEntryAssetTags("app", manifest.App)
		}
	}
	for path, page := range pages.public {
		snippet := appTags
		if path == "/" {
			snippet = landingTags
		}
		pages.public[path] = replaceEntryAssets(page, snippet)
	}
	pages.private = replaceEntryAssets(pages.private, appTags)
	if len(pages.notFound) > 0 {
		pages.notFound = replaceEntryAssets(pages.notFound, appTags)
	}
	return unmarshalErr
}

func (pages webSearchPages) serve(c *gin.Context) {
	urlPath := c.Request.URL.Path
	if tryServeAgentMarkdown(c, urlPath) {
		return
	}
	if strings.HasPrefix(urlPath, "/s/") {
		pages.serveSharePage(c, urlPath)
		return
	}
	if strings.HasPrefix(urlPath, inspirationModelsPrefix) {
		pages.serveInspirationModelPage(c, urlPath)
		return
	}
	if strings.HasPrefix(urlPath, pricingModelsPrefix) && urlPath != pricingModelsPrefix {
		pages.servePricingModelPage(c)
		return
	}
	if urlPath != "/" && strings.HasSuffix(urlPath, "/") {
		canonicalPath := strings.TrimSuffix(urlPath, "/")
		_, public := pages.public[canonicalPath]
		if public || staticGuidePagePaths[canonicalPath] {
			location := strings.TrimSuffix(urlPath, "/")
			if c.Request.URL.RawQuery != "" {
				location += "?" + c.Request.URL.RawQuery
			}
			c.Header("Cache-Control", "no-cache")
			c.Redirect(http.StatusMovedPermanently, location)
			return
		}
	}
	page, public := pages.public[urlPath]
	status := http.StatusOK
	if public {
		if isAPISubdomainHost(c.Request.Host, searchPageCanonicalHost(pages.public["/"])) {
			middleware.SetHTMLCacheHeaders(c, false)
			c.Header("X-Robots-Tag", "noindex, follow")
			page = applyAPISubdomainNoindex(page)
		} else {
			middleware.SetHTMLCacheHeaders(c, true)
		}
	} else {
		page = pages.private
		if staticGuidePagePaths[urlPath] {
			page = pages.unavailable
			status = http.StatusServiceUnavailable
		}
		middleware.SetHTMLCacheHeaders(c, false)
		c.Header("X-Robots-Tag", "noindex, follow")
	}
	if isMarkdownNegotiablePath(urlPath) {
		middleware.AddVaryHeader(c.Writer.Header(), "Accept")
	}
	c.Data(status, "text/html; charset=utf-8", page)
}
