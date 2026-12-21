package middleware

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingFrontendFS struct {
	static.ServeFileSystem
	opens atomic.Int32
}

func (f *countingFrontendFS) Open(name string) (http.File, error) {
	f.opens.Add(1)
	return f.ServeFileSystem.Open(name)
}

func performFrontendRequest(router http.Handler, method, target, acceptEncoding string, extraHeaders ...[2]string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, target, nil)
	if acceptEncoding != "" {
		request.Header.Set("Accept-Encoding", acceptEncoding)
	}
	for _, h := range extraHeaders {
		request.Header.Set(h[0], h[1])
	}
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestServeFrontendFilesCompressesEachFileOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	frontendDir := t.TempDir()
	script := []byte(strings.Repeat("export const answer = 42;\n", 400))
	image := []byte("\x89PNG\r\n\x1a\nnot-really-an-image")
	woff2 := []byte("wOF2fakefontpayload")
	webp := []byte("RIFF\x00\x00\x00\x00WEBPVP8 ")
	mp4 := []byte("0123456789abcdef")

	require.NoError(t, os.MkdirAll(filepath.Join(frontendDir, "static", "js"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(frontendDir, "static", "guides"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(frontendDir, "static", "font"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(frontendDir, "static", "media"), 0o755))
	tinyScript := []byte("export {};")
	require.NoError(t, os.WriteFile(filepath.Join(frontendDir, "static", "js", "app.1234abcd.js"), script, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(frontendDir, "static", "js", "tiny.1234abcd.js"), tinyScript, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(frontendDir, "static", "guides", "guide.webp"), webp, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(frontendDir, "logo.png"), image, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(frontendDir, "static", "font", "display.1234abcd.woff2"), woff2, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(frontendDir, "logo.webp"), webp, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(frontendDir, "static", "media", "clip.1234abcd.mp4"), mp4, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(frontendDir, "index.html"), []byte("<html></html>"), 0o644))
	frontendFS := &countingFrontendFS{ServeFileSystem: static.LocalFile(frontendDir, false)}

	router := gin.New()
	router.NoRoute(Cache(), ServeFrontendFiles(frontendFS), func(c *gin.Context) {
		c.String(http.StatusTeapot, "fallback")
	})

	plain := performFrontendRequest(router, http.MethodGet, "/static/js/app.1234abcd.js", "")
	require.Equal(t, http.StatusOK, plain.Code)
	assert.Empty(t, plain.Header().Get("Content-Encoding"))
	assert.Equal(t, "Accept-Encoding", plain.Header().Get("Vary"))
	assert.Equal(t, HashedStaticCacheControl, plain.Header().Get("Cache-Control"))
	assert.Equal(t, script, plain.Body.Bytes())
	// Tiny compressible file skips retaining a larger compressed body and keeps Vary.
	tinyBr := performFrontendRequest(router, http.MethodGet, "/static/js/tiny.1234abcd.js", "br")
	require.Equal(t, http.StatusOK, tinyBr.Code)
	assert.Empty(t, tinyBr.Header().Get("Content-Encoding"))
	assert.Equal(t, "Accept-Encoding", tinyBr.Header().Get("Vary"))
	assert.Equal(t, HashedStaticCacheControl, tinyBr.Header().Get("Cache-Control"))
	assert.Equal(t, tinyScript, tinyBr.Body.Bytes())
	frontendFS.opens.Store(0)

	// Browser header prefers Brotli over gzip.
	brResponses := make([]*httptest.ResponseRecorder, 8)
	var wg sync.WaitGroup
	for i := range brResponses {
		wg.Go(func() {
			brResponses[i] = performFrontendRequest(router, http.MethodGet, "/static/js/app.1234abcd.js", "gzip, deflate, br, zstd")
		})
	}
	wg.Wait()
	brETag := brResponses[0].Header().Get("ETag")
	require.NotEmpty(t, brETag)
	assert.Len(t, brETag, 37) // `"` + 32 hex (16 bytes) + `-br"`
	for _, response := range brResponses {
		require.Equal(t, http.StatusOK, response.Code)
		assert.Equal(t, "br", response.Header().Get("Content-Encoding"))
		assert.Equal(t, "Accept-Encoding", response.Header().Get("Vary"))
		assert.Equal(t, HashedStaticCacheControl, response.Header().Get("Cache-Control"))
		assert.Equal(t, brETag, response.Header().Get("ETag"))
		assert.Equal(t, plain.Header().Get("Content-Type"), response.Header().Get("Content-Type"))
		assert.Equal(t, strconv.Itoa(response.Body.Len()), response.Header().Get("Content-Length"))
		assert.Equal(t, brResponses[0].Body.Bytes(), response.Body.Bytes())
	}
	brDecoded, err := io.ReadAll(brotli.NewReader(bytes.NewReader(brResponses[0].Body.Bytes())))
	require.NoError(t, err)
	assert.Equal(t, script, brDecoded)

	// If-None-Match handles exact, weak, wildcard, HEAD, and encoding mismatch.
	notMod := performFrontendRequest(router, http.MethodGet, "/static/js/app.1234abcd.js", "gzip, br", [2]string{"If-None-Match", brETag})
	assert.Equal(t, http.StatusNotModified, notMod.Code)
	assert.Empty(t, notMod.Body.Bytes())
	weakNotMod := performFrontendRequest(router, http.MethodGet, "/static/js/app.1234abcd.js", "br", [2]string{"If-None-Match", "W/" + brETag})
	assert.Equal(t, http.StatusNotModified, weakNotMod.Code)
	wildcardNotMod := performFrontendRequest(router, http.MethodGet, "/static/js/app.1234abcd.js", "br", [2]string{"If-None-Match", "*"})
	assert.Equal(t, http.StatusNotModified, wildcardNotMod.Code)
	headNotMod := performFrontendRequest(router, http.MethodHead, "/static/js/app.1234abcd.js", "br", [2]string{"If-None-Match", brETag})
	assert.Equal(t, http.StatusNotModified, headNotMod.Code)
	mismatch := performFrontendRequest(router, http.MethodGet, "/static/js/app.1234abcd.js", "br", [2]string{"If-None-Match", `"deadbeef-gzip"`})
	assert.Equal(t, http.StatusOK, mismatch.Code)
	assert.Equal(t, "br", mismatch.Header().Get("Content-Encoding"))

	// br;q=0 falls back cleanly to gzip, without re-opening the underlying file.
	gzResp := performFrontendRequest(router, http.MethodGet, "/static/js/app.1234abcd.js", "br;q=0, gzip")
	require.Equal(t, http.StatusOK, gzResp.Code)
	assert.Equal(t, "gzip", gzResp.Header().Get("Content-Encoding"))
	assert.Equal(t, "Accept-Encoding", gzResp.Header().Get("Vary"))
	assert.Equal(t, strconv.Itoa(gzResp.Body.Len()), gzResp.Header().Get("Content-Length"))
	gzReader, err := gzip.NewReader(bytes.NewReader(gzResp.Body.Bytes()))
	require.NoError(t, err)
	gzDecoded, err := io.ReadAll(gzReader)
	require.NoError(t, err)
	assert.Equal(t, script, gzDecoded)

	head := performFrontendRequest(router, http.MethodHead, "/static/js/app.1234abcd.js", "gzip")
	assert.Equal(t, http.StatusOK, head.Code)
	assert.Equal(t, "gzip", head.Header().Get("Content-Encoding"))
	assert.Equal(t, strconv.Itoa(gzResp.Body.Len()), head.Header().Get("Content-Length"))
	assert.Empty(t, head.Body.Bytes())
	assert.Equal(t, int32(1), frontendFS.opens.Load(), "the file must be read once across br and gzip")

	// Precompressed media/font/image assets must never be re-compressed or carry Vary: Accept-Encoding.
	for _, tc := range []struct {
		path             string
		body             []byte
		wantCacheControl string
	}{
		{path: "/logo.png", body: image, wantCacheControl: PublicStaticCacheControl},
		{path: "/static/font/display.1234abcd.woff2", body: woff2, wantCacheControl: HashedStaticCacheControl},
		{path: "/static/guides/guide.webp", body: webp, wantCacheControl: PublicStaticCacheControl},
		{path: "/logo.webp", body: webp, wantCacheControl: PublicStaticCacheControl},
		{path: "/static/media/clip.1234abcd.mp4", body: mp4, wantCacheControl: HashedStaticCacheControl},
	} {
		t.Run(tc.path, func(t *testing.T) {
			resp := performFrontendRequest(router, http.MethodGet, tc.path, "gzip, deflate, br")
			require.Equal(t, http.StatusOK, resp.Code)
			assert.Empty(t, resp.Header().Get("Content-Encoding"))
			assert.Empty(t, resp.Header().Get("Vary"))
			assert.Equal(t, tc.wantCacheControl, resp.Header().Get("Cache-Control"))
			assert.Equal(t, tc.body, resp.Body.Bytes())
		})
	}

	// Range requests pass through to http.FileServer for 206 Partial Content and keep Vary.
	rangeResp := performFrontendRequest(router, http.MethodGet, "/static/js/app.1234abcd.js", "gzip, br", [2]string{"Range", "bytes=0-15"})
	assert.Equal(t, http.StatusPartialContent, rangeResp.Code)
	assert.Empty(t, rangeResp.Header().Get("Content-Encoding"))
	assert.Equal(t, "Accept-Encoding", rangeResp.Header().Get("Vary"))
	assert.Equal(t, HashedStaticCacheControl, rangeResp.Header().Get("Cache-Control"))
	assert.Equal(t, script[:16], rangeResp.Body.Bytes())

	// Query strings on "/" still match public HTML caching.
	rootQuery := performFrontendRequest(router, http.MethodGet, "/?from=test", "gzip")
	assert.Equal(t, PublicHTMLCacheControl, rootQuery.Header().Get("Cache-Control"))
	assert.Equal(t, "Accept-Encoding", rootQuery.Header().Get("Vary"))

	index := performFrontendRequest(router, http.MethodGet, "/index.html", "gzip")
	assert.Equal(t, http.StatusMovedPermanently, index.Code)
	assert.Equal(t, "./", index.Header().Get("Location"))

	missing := performFrontendRequest(router, http.MethodGet, "/static/js/missing.1234abcd.js", "gzip")
	assert.Equal(t, http.StatusTeapot, missing.Code)
	assert.Empty(t, missing.Header().Get("Cache-Control"))
	assert.Equal(t, "fallback", missing.Body.String())
}

func TestPreferredStaticEncoding(t *testing.T) {
	cases := []struct {
		header string
		want   string
	}{
		{header: "", want: ""},
		{header: "identity", want: ""},
		{header: "x-br, deflate", want: ""},
		{header: "gzip, deflate, br, zstd", want: "br"},
		{header: "gzip", want: "gzip"},
		{header: "br;q=0, gzip;q=0.8", want: "gzip"},
		{header: "br;q=0.1, gzip;q=1.0", want: "gzip"},
		{header: "br, br;q=0, gzip", want: "gzip"},
		{header: "br;q=abc, gzip", want: "gzip"},
		{header: "br;q=NaN, gzip", want: "gzip"},
		{header: "br;q=1.5, gzip", want: "gzip"},
		{header: "br;q=0.5;q=0, gzip", want: "gzip"},
		{header: "br;q=0.8, gzip;q=0.8", want: "br"},
		{header: "br;q=0, gzip;q=0", want: ""},
		{header: "BR;q=1.0", want: "br"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, preferredStaticEncoding(tc.header), tc.header)
	}
}

func TestAddVaryHeader(t *testing.T) {
	header := http.Header{}
	AddVaryHeader(header, "Accept-Encoding")
	assert.Equal(t, "Accept-Encoding", header.Get("Vary"))

	header.Set("Vary", "Origin")
	AddVaryHeader(header, "Accept-Encoding")
	assert.Equal(t, "Origin, Accept-Encoding", header.Get("Vary"))

	AddVaryHeader(header, "accept-encoding")
	assert.Equal(t, "Origin, Accept-Encoding", header.Get("Vary"))

	header.Add("Vary", "Accept")
	AddVaryHeader(header, "Accept-Language")
	assert.Equal(t, "Origin, Accept-Encoding, Accept, Accept-Language", header.Get("Vary"))
}
