package middleware

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"
	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
)

type encodedAsset struct {
	once         sync.Once
	body         []byte
	etag         string
	uncompressed bool
	err          error
}

// cachedFrontendAsset holds raw bytes and lazy precompressed variants for one
// immutable embedded frontend build file.
type cachedFrontendAsset struct {
	rawOnce     sync.Once
	raw         []byte
	contentType string
	isDir       bool
	rawErr      error

	br encodedAsset
	gz encodedAsset
}

var hashedAssetFilenamePattern = regexp.MustCompile(`(?:^|[.-])[0-9a-f]{8,}\.`)

func isHashedStaticAssetPath(urlPath string) bool {
	return strings.HasPrefix(urlPath, "/static/") &&
		!strings.HasPrefix(urlPath, "/static/guides/") &&
		hashedAssetFilenamePattern.MatchString(path.Base(urlPath))
}

func setStaticAssetCacheControl(header http.Header, urlPath string) {
	if !strings.HasPrefix(urlPath, "/static/") {
		return
	}
	if isHashedStaticAssetPath(urlPath) {
		header.Set("Cache-Control", HashedStaticCacheControl)
		return
	}
	header.Set("Cache-Control", PublicStaticCacheControl)
}

func isPrecompressedAssetExt(ext string) bool {
	switch strings.ToLower(ext) {
	case ".png", ".gif", ".jpeg", ".jpg", ".webp", ".avif", ".ico",
		".woff2", ".woff",
		".mp4", ".webm", ".mov", ".mp3", ".wav", ".ogg",
		".zip", ".gz", ".br", ".zst", ".wasm":
		return true
	default:
		return false
	}
}

func parseEncodingQuality(params string) (float64, bool) {
	seenQ := false
	q := 1.0
	for param := range strings.SplitSeq(params, ";") {
		trimmed := strings.TrimSpace(param)
		if trimmed == "" {
			continue
		}
		key, val, ok := strings.Cut(trimmed, "=")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "q") {
			continue
		}
		if seenQ {
			return 0, false
		}
		seenQ = true
		parsed, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) || parsed < 0 || parsed > 1 {
			return 0, false
		}
		q = parsed
	}
	return q, true
}

func preferredStaticEncoding(acceptEncoding string) string {
	var brQ, gzQ float64
	for token := range strings.SplitSeq(acceptEncoding, ",") {
		name, params, hasParams := strings.Cut(strings.TrimSpace(token), ";")
		name = strings.ToLower(strings.TrimSpace(name))
		if name != "br" && name != "gzip" {
			continue
		}
		q := 1.0
		if hasParams {
			var ok bool
			q, ok = parseEncodingQuality(params)
			if !ok {
				q = 0
			}
		}
		if name == "br" {
			brQ = q
		} else {
			gzQ = q
		}
	}
	if brQ <= 0 && gzQ <= 0 {
		return ""
	}
	if brQ >= gzQ {
		return "br"
	}
	return "gzip"
}

func etagMatches(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" || etag == "" {
		return false
	}
	for candidate := range strings.SplitSeq(ifNoneMatch, ",") {
		trimmed := strings.TrimSpace(candidate)
		if trimmed == "*" || trimmed == etag || strings.TrimPrefix(trimmed, "W/") == etag {
			return true
		}
	}
	return false
}

// ServeFrontendFiles serves files from the embedded frontend build. The build
// never changes while the process runs, so each compressible file is read once
// and lazily precompressed as Brotli (preferred) or gzip and reused across
// requests. Already-compressed media/font/wasm extensions, Range requests,
// directories, non-shrinking outputs, and index.html redirects keep using
// http.FileServer while preserving Vary: Accept-Encoding for compressible assets.
func ServeFrontendFiles(frontendFS static.ServeFileSystem) gin.HandlerFunc {
	fileServer := http.FileServer(frontendFS)
	var cache sync.Map // URL path -> *cachedFrontendAsset
	return func(c *gin.Context) {
		urlPath := c.Request.URL.Path
		if !frontendFS.Exists("/", urlPath) {
			return
		}
		c.Abort()
		header := c.Writer.Header()
		isIndexHTML := strings.HasSuffix(urlPath, "/index.html")
		compressible := !isPrecompressedAssetExt(path.Ext(urlPath)) && !isIndexHTML
		encoding := preferredStaticEncoding(c.GetHeader("Accept-Encoding"))
		if encoding == "" || !compressible || c.GetHeader("Range") != "" {
			if !isIndexHTML {
				f, err := frontendFS.Open(urlPath)
				if err == nil {
					info, statErr := f.Stat()
					_ = f.Close()
					if statErr == nil && !info.IsDir() {
						if compressible {
							AddVaryHeader(header, "Accept-Encoding")
						}
						setStaticAssetCacheControl(header, urlPath)
					}
				}
			}
			fileServer.ServeHTTP(c.Writer, c.Request)
			return
		}

		value, ok := cache.Load(urlPath)
		if !ok {
			value, _ = cache.LoadOrStore(urlPath, &cachedFrontendAsset{})
		}
		asset := value.(*cachedFrontendAsset)
		asset.rawOnce.Do(func() {
			f, err := frontendFS.Open(urlPath)
			if err != nil {
				asset.rawErr = err
				return
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				asset.rawErr = err
				return
			}
			if info.IsDir() {
				asset.isDir = true
				asset.rawErr = errors.New("directory")
				return
			}
			raw, err := io.ReadAll(f)
			if err != nil {
				asset.rawErr = err
				return
			}
			asset.raw = raw
			// Match http.FileServer: extension first, then content sniffing.
			asset.contentType = mime.TypeByExtension(path.Ext(urlPath))
			if asset.contentType == "" {
				asset.contentType = http.DetectContentType(raw)
			}
		})
		if asset.rawErr != nil {
			if !asset.isDir {
				AddVaryHeader(header, "Accept-Encoding")
			}
			fileServer.ServeHTTP(c.Writer, c.Request)
			return
		}

		var target *encodedAsset
		if encoding == "br" {
			target = &asset.br
		} else {
			target = &asset.gz
		}
		target.once.Do(func() {
			var compressed bytes.Buffer
			if encoding == "br" {
				writer := brotli.NewWriterLevel(&compressed, 5)
				if _, err := writer.Write(asset.raw); err != nil {
					target.err = err
					return
				}
				if err := writer.Close(); err != nil {
					target.err = err
					return
				}
			} else {
				writer := gzip.NewWriter(&compressed)
				if _, err := writer.Write(asset.raw); err != nil {
					target.err = err
					return
				}
				if err := writer.Close(); err != nil {
					target.err = err
					return
				}
			}
			if compressed.Len() >= len(asset.raw) {
				target.uncompressed = true
				return
			}
			target.body = bytes.Clone(compressed.Bytes())
			sum := sha256.Sum256(target.body)
			target.etag = `"` + hex.EncodeToString(sum[:16]) + `-` + encoding + `"`
		})
		if target.err != nil {
			AddVaryHeader(header, "Accept-Encoding")
			fileServer.ServeHTTP(c.Writer, c.Request)
			return
		}

		AddVaryHeader(header, "Accept-Encoding")
		setStaticAssetCacheControl(header, urlPath)
		if target.uncompressed {
			fileServer.ServeHTTP(c.Writer, c.Request)
			return
		}
		header.Set("ETag", target.etag)
		if etagMatches(c.GetHeader("If-None-Match"), target.etag) {
			c.Writer.WriteHeader(http.StatusNotModified)
			return
		}
		header.Set("Content-Encoding", encoding)
		header.Set("Content-Type", asset.contentType)
		header.Set("Content-Length", strconv.Itoa(len(target.body)))
		c.Writer.WriteHeader(http.StatusOK)
		if c.Request.Method != http.MethodHead {
			_, _ = c.Writer.Write(target.body)
		}
	}
}
