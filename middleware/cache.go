package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

const (
	// PublicHTMLCacheControl allows shared caches to keep a short public HTML
	// copy while browsers revalidate. The edge TTL is intentionally short so a
	// deploy is visible after at most one window; ops may tune s-maxage.
	PublicHTMLCacheControl = "public, max-age=0, s-maxage=300, stale-while-revalidate=86400"
	// PrivateHTMLCacheControl keeps application shells and private pages out of
	// shared caches. API handlers use the stronger DisableCache policy.
	PrivateHTMLCacheControl = "no-cache"
	// HashedStaticCacheControl applies to content-hashed build assets under /static/.
	HashedStaticCacheControl = "public, max-age=31536000, immutable"
	// PublicStaticCacheControl keeps non-hashed public static assets cached for one week.
	PublicStaticCacheControl = "public, max-age=604800"
	// PublicStatusCacheControl allows short edge caching for global, non-user /api/status.
	PublicStatusCacheControl = "public, max-age=30, s-maxage=60, stale-while-revalidate=300"
)

// AddVaryHeader appends value to the Vary header without discarding existing
// tokens and emits a single comma-separated header value for consistent lookups.
func AddVaryHeader(header http.Header, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	var tokens []string
	found := false
	for _, existing := range header.Values("Vary") {
		for token := range strings.SplitSeq(existing, ",") {
			trimmed := strings.TrimSpace(token)
			if trimmed == "" {
				continue
			}
			if strings.EqualFold(trimmed, value) {
				found = true
			}
			tokens = append(tokens, trimmed)
		}
	}
	if !found {
		tokens = append(tokens, value)
	}
	header.Set("Vary", strings.Join(tokens, ", "))
}

// SetHTMLCacheHeaders applies the public/private HTML cache boundary and keeps
// the content-encoding variant explicit for shared caches.
func SetHTMLCacheHeaders(c *gin.Context, public bool) {
	if public {
		c.Header("Cache-Control", PublicHTMLCacheControl)
	} else {
		c.Header("Cache-Control", PrivateHTMLCacheControl)
	}
	AddVaryHeader(c.Writer.Header(), "Accept-Encoding")
}

func Cache() func(c *gin.Context) {
	return func(c *gin.Context) {
		switch {
		case c.Request.URL.Path == "/":
			SetHTMLCacheHeaders(c, true)
		case strings.HasPrefix(c.Request.URL.Path, "/static/"):
			// ServeFrontendFiles assigns Cache-Control only after confirming the
			// asset exists, so missing or error responses never become immutable.
		default:
			// HTML handlers below override this with the public/private policy.
			c.Header("Cache-Control", PublicStaticCacheControl)
		}
		c.Header("Cache-Version", "b688f2fb5be447c25e5aa3bd063087a83db32a288bf6a4f35f2d8db310e40b14")
		c.Next()
	}
}
