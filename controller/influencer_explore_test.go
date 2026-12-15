package controller

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type influencerExploreTestDriver struct {
	*influencerPresetTestDriver
	r2           bool
	presignURL   string
	presignErr   error
	forceHeadErr error
}

func (d *influencerExploreTestDriver) IsR2() bool {
	return d.r2
}

func (d *influencerExploreTestDriver) Head(_ context.Context, key string) (*storage.ObjectMetadata, error) {
	if d.forceHeadErr != nil {
		return nil, d.forceHeadErr
	}
	obj, ok := d.objects[key]
	if !ok {
		return nil, storage.ErrObjectNotFound
	}
	return &storage.ObjectMetadata{ContentType: obj.contentType, Size: int64(len(obj.body))}, nil
}

func (d *influencerExploreTestDriver) PresignPut(_ context.Context, key, contentType string, contentLength int64, ttl time.Duration) (*storage.PresignResult, error) {
	if d.presignErr != nil {
		return nil, d.presignErr
	}
	return &storage.PresignResult{
		URL:       d.presignURL + "/" + strings.TrimPrefix(key, "/"),
		Method:    http.MethodPut,
		Headers:   map[string]string{"Content-Type": contentType, "Content-Length": fmt.Sprintf("%d", contentLength)},
		ExpiresAt: time.Now().Add(ttl),
	}, nil
}

func setupInfluencerExploreTest(t *testing.T, r2 bool) *influencerExploreTestDriver {
	t.Helper()
	gin.SetMode(gin.TestMode)
	driver := &influencerExploreTestDriver{
		influencerPresetTestDriver: newInfluencerPresetTestDriver(),
		r2:                         r2,
		presignURL:                 "https://r2-upload.example/bucket",
	}
	previousDriver := storage.GetStorageDriver()
	storage.SetGlobalDriver(driver)
	invalidateInfluencerExploreCache(influencerExploreSurfaceWeb)
	invalidateInfluencerExploreCache(influencerExploreSurfaceApp)
	t.Cleanup(func() {
		storage.SetGlobalDriver(previousDriver)
		invalidateInfluencerExploreCache(influencerExploreSurfaceWeb)
		invalidateInfluencerExploreCache(influencerExploreSurfaceApp)
	})
	return driver
}

func influencerExploreTestEngine() *gin.Engine {
	engine := gin.New()
	engine.GET("/api/influencer/explore", GetInfluencerExplore)
	engine.GET("/api/influencer/explore/media/:surface/:filename", GetInfluencerExploreMedia)
	engine.PUT("/api/influencer/admin/explore/:surface", AdminPutInfluencerExplore)
	engine.POST("/api/influencer/admin/explore/:surface/assets", AdminUploadInfluencerExploreAsset)
	engine.POST("/api/influencer/admin/explore/:surface/assets/presign", AdminPresignInfluencerExploreAsset)
	return engine
}

func influencerExploreJSONRequest(t *testing.T, engine *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

func influencerExploreSamplePNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	img.Set(0, 0, color.RGBA{R: 200, G: 100, B: 150, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func influencerExploreSampleMP4() []byte {
	// Minimal valid ftyp + moov header recognized by detectInfluencerExploreVideoContainer.
	return []byte{
		0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p',
		'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00,
		'i', 's', 'o', 'm', 'm', 'p', '4', '1',
		0x00, 0x00, 0x00, 0x08, 'm', 'd', 'a', 't',
	}
}

func TestInfluencerExploreSurfaceIsolationAndCache(t *testing.T) {
	driver := setupInfluencerExploreTest(t, false)
	engine := influencerExploreTestEngine()

	// Empty initial manifests return canonical empty lists rather than 404.
	appGet := httptest.NewRecorder()
	engine.ServeHTTP(appGet, httptest.NewRequest(http.MethodGet, "/api/influencer/explore?surface=app", nil))
	require.Equal(t, http.StatusOK, appGet.Code)
	assert.Equal(t, "private, max-age=60", appGet.Header().Get("Cache-Control"))
	var emptyResp struct {
		Success bool                      `json:"success"`
		ETag    string                    `json:"etag"`
		Data    InfluencerExploreSnapshot `json:"data"`
	}
	require.NoError(t, common.Unmarshal(appGet.Body.Bytes(), &emptyResp))
	assert.True(t, emptyResp.Success)
	assert.Equal(t, "app", emptyResp.Data.Surface)
	assert.Empty(t, emptyResp.Data.Presets)
	assert.Empty(t, emptyResp.Data.Community)

	// Invalid surface fails closed with 400.
	badSurface := httptest.NewRecorder()
	engine.ServeHTTP(badSurface, httptest.NewRequest(http.MethodGet, "/api/influencer/explore?surface=desktop", nil))
	assert.Equal(t, http.StatusBadRequest, badSurface.Code)

	// Publish one template exclusively to surface=app.
	appPayload := `{
		"version": 1,
		"hero": [],
		"presets": [],
		"community": [{
			"id": "tpl_jazz_01",
			"title": "爵士舞 J-01",
			"mode": "motion",
			"videoUrl": "/api/influencer/explore/media/app/0123456789abcdef.mp4",
			"thumbPath": "/api/influencer/explore/media/app/fedcba9876543210.png",
			"durationSec": 8,
			"category": "jazz"
		}]
	}`
	putApp := influencerExploreJSONRequest(t, engine, http.MethodPut, "/api/influencer/admin/explore/app", appPayload)
	require.Equal(t, http.StatusOK, putApp.Code, putApp.Body.String())
	assert.Contains(t, driver.objects, "influencer/catalog/app/motion-explore.json")
	assert.NotContains(t, driver.objects, "influencer/catalog/web/motion-explore.json")

	// Publish a separate template to surface=web.
	webPayload := `{
		"version": 1,
		"hero": ["web-1"],
		"presets": [{
			"id": "web-1",
			"title": "Web Preset",
			"mode": "replace",
			"videoUrl": "https://files.omnimux.ai/influencer/motion/741a2220a4c89289.mp4",
			"thumbPath": "/influencer-motion/ca33413469f4b566.webp",
			"durationSec": 14
		}],
		"community": []
	}`
	putWeb := influencerExploreJSONRequest(t, engine, http.MethodPut, "/api/influencer/admin/explore/web", webPayload)
	require.Equal(t, http.StatusOK, putWeb.Code, putWeb.Body.String())

	// Reading default (web) sees only web items; reading app sees only app items.
	readWeb := httptest.NewRecorder()
	engine.ServeHTTP(readWeb, httptest.NewRequest(http.MethodGet, "/api/influencer/explore", nil))
	require.Equal(t, http.StatusOK, readWeb.Code)
	var webResp struct {
		ETag string                    `json:"etag"`
		Data InfluencerExploreSnapshot `json:"data"`
	}
	require.NoError(t, common.Unmarshal(readWeb.Body.Bytes(), &webResp))
	require.Len(t, webResp.Data.Presets, 1)
	assert.Equal(t, "web-1", webResp.Data.Presets[0].ID)
	assert.Empty(t, webResp.Data.Community)

	readApp := httptest.NewRecorder()
	engine.ServeHTTP(readApp, httptest.NewRequest(http.MethodGet, "/api/influencer/explore?surface=app", nil))
	require.Equal(t, http.StatusOK, readApp.Code)
	var appResp struct {
		ETag string                    `json:"etag"`
		Data InfluencerExploreSnapshot `json:"data"`
	}
	require.NoError(t, common.Unmarshal(readApp.Body.Bytes(), &appResp))
	require.Len(t, appResp.Data.Community, 1)
	assert.Equal(t, "tpl_jazz_01", appResp.Data.Community[0].ID)
	assert.Empty(t, appResp.Data.Presets)

	// Conditional ETag check yields 304 Not Modified (both exact strong ETag and CDN-weakened W/ prefix).
	conditionalReq := httptest.NewRequest(http.MethodGet, "/api/influencer/explore?surface=app", nil)
	conditionalReq.Header.Set("If-None-Match", appResp.ETag)
	conditionalRec := httptest.NewRecorder()
	engine.ServeHTTP(conditionalRec, conditionalReq)
	assert.Equal(t, http.StatusNotModified, conditionalRec.Code)

	weakReq := httptest.NewRequest(http.MethodGet, "/api/influencer/explore?surface=app", nil)
	weakReq.Header.Set("If-None-Match", "W/"+appResp.ETag)
	weakRec := httptest.NewRecorder()
	engine.ServeHTTP(weakRec, weakReq)
	assert.Equal(t, http.StatusNotModified, weakRec.Code)
}

func TestInfluencerExploreManifestValidation(t *testing.T) {
	setupInfluencerExploreTest(t, false)
	engine := influencerExploreTestEngine()

	cases := []struct {
		name string
		path string
		body string
	}{
		{
			name: "invalid target surface",
			path: "/api/influencer/admin/explore/cli",
			body: `{"version":1,"hero":[],"presets":[],"community":[]}`,
		},
		{
			name: "cross-surface relative media ref blocked",
			path: "/api/influencer/admin/explore/app",
			body: `{"version":1,"hero":[],"presets":[],"community":[{"id":"t1","title":"Dance","mode":"motion","videoUrl":"/api/influencer/explore/media/web/0123456789abcdef.mp4","thumbPath":"/api/influencer/explore/media/app/0123456789abcdef.png","durationSec":8}]}`,
		},
		{
			name: "http videoUrl blocked",
			path: "/api/influencer/admin/explore/app",
			body: `{"version":1,"hero":[],"presets":[],"community":[{"id":"t1","title":"Dance","mode":"motion","videoUrl":"http://insecure.example/v.mp4","thumbPath":"/api/influencer/explore/media/app/0123456789abcdef.png","durationSec":8}]}`,
		},
		{
			name: "duplicate ids in shelf",
			path: "/api/influencer/admin/explore/app",
			body: `{"version":1,"hero":[],"presets":[],"community":[{"id":"dup","title":"A","mode":"motion","videoUrl":"https://cdn.example/a.mp4","thumbPath":"https://cdn.example/a.png","durationSec":8},{"id":"dup","title":"B","mode":"motion","videoUrl":"https://cdn.example/b.mp4","thumbPath":"https://cdn.example/b.png","durationSec":8}]}`,
		},
		{
			name: "duration out of bounds",
			path: "/api/influencer/admin/explore/app",
			body: `{"version":1,"hero":[],"presets":[],"community":[{"id":"t1","title":"Dance","mode":"motion","videoUrl":"https://cdn.example/a.mp4","thumbPath":"https://cdn.example/a.png","durationSec":0}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := influencerExploreJSONRequest(t, engine, http.MethodPut, tc.path, tc.body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
		})
	}
}

func TestInfluencerExploreAssetUploadPresignAndRangeServing(t *testing.T) {
	localDriver := storage.NewLocalStorageDriver(t.TempDir())
	previousDriver := storage.GetStorageDriver()
	storage.SetGlobalDriver(localDriver)
	t.Cleanup(func() { storage.SetGlobalDriver(previousDriver) })
	gin.SetMode(gin.TestMode)
	engine := influencerExploreTestEngine()

	// Local storage returns 501 for presign so clients fall back to multipart upload.
	presignBody := fmt.Sprintf(`{"sha256":%q,"mime_type":"video/mp4","file_size":32}`, strings.Repeat("a", 64))
	presignRec := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/assets/presign", presignBody)
	assert.Equal(t, http.StatusNotImplemented, presignRec.Code)

	// Upload PNG + MP4 via multipart and reject SVG.
	uploadFile := func(filename string, data []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("file", filename)
		require.NoError(t, err)
		_, err = part.Write(data)
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		req := httptest.NewRequest(http.MethodPost, "/api/influencer/admin/explore/app/assets", &body)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	svgRec := uploadFile("bad.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`))
	assert.Equal(t, http.StatusBadRequest, svgRec.Code)

	pngData := influencerExploreSamplePNG(t, 4, 6)
	pngRec := uploadFile("cover.png", pngData)
	require.Equal(t, http.StatusOK, pngRec.Code, pngRec.Body.String())
	var pngResp struct {
		Success bool `json:"success"`
		Data    struct {
			Path   string `json:"path"`
			URL    string `json:"url"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
			Key    string `json:"key"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(pngRec.Body.Bytes(), &pngResp))
	assert.True(t, pngResp.Success)
	assert.Equal(t, 4, pngResp.Data.Width)
	assert.Equal(t, 6, pngResp.Data.Height)
	assert.True(t, strings.HasPrefix(pngResp.Data.Path, "/api/influencer/explore/media/app/"))
	assert.Equal(t, pngResp.Data.Path, pngResp.Data.URL)

	mp4Data := influencerExploreSampleMP4()
	mp4Rec := uploadFile("dance.mp4", mp4Data)
	require.Equal(t, http.StatusOK, mp4Rec.Code, mp4Rec.Body.String())
	var mp4Resp struct {
		Data struct {
			Path string `json:"path"`
			Key  string `json:"key"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(mp4Rec.Body.Bytes(), &mp4Resp))
	assert.True(t, strings.HasSuffix(mp4Resp.Data.Path, ".mp4"))

	// Serve full PNG and Range MP4 over local storage driver.
	getPNG := httptest.NewRecorder()
	engine.ServeHTTP(getPNG, httptest.NewRequest(http.MethodGet, pngResp.Data.Path, nil))
	require.Equal(t, http.StatusOK, getPNG.Code)
	assert.Equal(t, "nosniff", getPNG.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, pngData, getPNG.Body.Bytes())

	rangeReq := httptest.NewRequest(http.MethodGet, mp4Resp.Data.Path, nil)
	rangeReq.Header.Set("Range", "bytes=0-11")
	rangeRec := httptest.NewRecorder()
	engine.ServeHTTP(rangeRec, rangeReq)
	require.Equal(t, http.StatusPartialContent, rangeRec.Code)
	assert.Equal(t, mp4Data[:12], rangeRec.Body.Bytes())

	// Cross-surface access to app media via web path returns 404.
	crossPath := strings.Replace(mp4Resp.Data.Path, "/media/app/", "/media/web/", 1)
	crossRec := httptest.NewRecorder()
	engine.ServeHTTP(crossRec, httptest.NewRequest(http.MethodGet, crossPath, nil))
	assert.Equal(t, http.StatusNotFound, crossRec.Code)

	// Invalid filenames and path traversal are rejected.
	badRec := httptest.NewRecorder()
	engine.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, "/api/influencer/explore/media/app/not-hex.mp4", nil))
	assert.Equal(t, http.StatusNotFound, badRec.Code)

	// Verify R2 presign + redirect delivery.
	r2Driver := setupInfluencerExploreTest(t, true)
	r2PresignRec := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/assets/presign", presignBody)
	require.Equal(t, http.StatusOK, r2PresignRec.Code, r2PresignRec.Body.String())
	var ticketResp struct {
		Data struct {
			URL          string `json:"url"`
			UploadURL    string `json:"upload_url"`
			UploadMethod string `json:"upload_method"`
			Key          string `json:"key"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(r2PresignRec.Body.Bytes(), &ticketResp))
	assert.Equal(t, http.MethodPut, ticketResp.Data.UploadMethod)
	assert.Equal(t, "https://cdn.example/"+ticketResp.Data.Key, ticketResp.Data.URL)
	assert.Contains(t, ticketResp.Data.UploadURL, r2Driver.presignURL+"/"+ticketResp.Data.Key)

	// R2 media GET redirects to the isolated storage domain.
	r2Driver.objects[ticketResp.Data.Key] = influencerPresetTestObject{body: mp4Data, contentType: "video/mp4"}
	redirectReq := httptest.NewRequest(http.MethodGet, "/api/influencer/explore/media/app/"+strings.Repeat("a", 16)+".mp4", nil)
	redirectReq.Host = "omnimux.ai"
	redirectRec := httptest.NewRecorder()
	engine.ServeHTTP(redirectRec, redirectReq)
	assert.Equal(t, http.StatusFound, redirectRec.Code)
	assert.Equal(t, "https://cdn.example/"+ticketResp.Data.Key, redirectRec.Header().Get("Location"))

	// Explore catalog reference allowlist requires exact public R2 match AND active manifest membership.
	referenceInspectionTestDB(t)
	hexA := strings.Repeat("a", 16) + ".mp4"
	hexB := strings.Repeat("b", 16) + ".mp4"
	hexThumb := strings.Repeat("c", 16) + ".webp"
	absURLA := "https://cdn.example/influencer/catalog/app/media/" + hexA
	absURLB := "https://cdn.example/influencer/catalog/app/media/" + hexB

	// Unlisted URLs (neither in manifest nor matching R2 public base) are rejected.
	for _, rejected := range []string{
		"https://files.omnimux.ai/influencer/catalog/app/media/" + hexA,
		absURLA,
	} {
		allowed, refErr := influencerVideoReferenceSource(context.Background(), rejected, 41)
		require.NoError(t, refErr)
		assert.False(t, allowed, rejected)
	}

	publishBody := fmt.Sprintf(`{
		"version": 1,
		"hero": ["tpl_abs", "tpl_rel"],
		"presets": [],
		"community": [
			{
				"id": "tpl_abs",
				"title": "绝对地址模板",
				"mode": "motion",
				"videoUrl": %q,
				"thumbPath": %q,
				"durationSec": 12
			},
			{
				"id": "tpl_rel",
				"title": "相对地址模板",
				"mode": "motion",
				"videoUrl": %q,
				"thumbPath": %q,
				"durationSec": 10
			}
		]
	}`, absURLA, "https://cdn.example/influencer/catalog/app/media/"+hexThumb, "/api/influencer/explore/media/app/"+hexB, "/api/influencer/explore/media/app/"+hexThumb)
	putRec := influencerExploreJSONRequest(t, engine, http.MethodPut, "/api/influencer/admin/explore/app", publishBody)
	require.Equal(t, http.StatusOK, putRec.Code, putRec.Body.String())

	for _, allowedURL := range []string{absURLA, absURLB} {
		allowed, refErr := influencerVideoReferenceSource(context.Background(), allowedURL, 41)
		require.NoError(t, refErr)
		assert.True(t, allowed, allowedURL)
	}

	// Spoofed host, query string, or wrong surface remain rejected.
	for _, blockedURL := range []string{
		"https://cdn.example.evil/influencer/catalog/app/media/" + hexA,
		absURLA + "?token=1",
		"https://cdn.example/influencer/catalog/web/media/" + hexA,
	} {
		allowed, refErr := influencerVideoReferenceSource(context.Background(), blockedURL, 41)
		require.NoError(t, refErr)
		assert.False(t, allowed, blockedURL)
	}

	// Removing item from manifest revokes permission immediately.
	clearRec := influencerExploreJSONRequest(t, engine, http.MethodPut, "/api/influencer/admin/explore/app", `{"version":1,"hero":[],"presets":[],"community":[]}`)
	require.Equal(t, http.StatusOK, clearRec.Code)
	allowedAfterClear, refErr := influencerVideoReferenceSource(context.Background(), absURLA, 41)
	require.NoError(t, refErr)
	assert.False(t, allowedAfterClear)

	// Storage errors fail closed.
	invalidateInfluencerExploreCache(influencerExploreSurfaceApp)
	r2Driver.forceHeadErr = errors.New("boom")
	allowedOnErr, refErr := influencerVideoReferenceSource(context.Background(), absURLA, 41)
	require.Error(t, refErr)
	assert.False(t, allowedOnErr)
}

func TestInfluencerExploreWebBuiltinFallbackAndR2Override(t *testing.T) {
	setupInfluencerExploreTest(t, false)
	engine := influencerExploreTestEngine()

	// When R2/storage has no web manifest, GET /api/influencer/explore?surface=web falls back to embedded web catalog.
	fallbackRec := httptest.NewRecorder()
	engine.ServeHTTP(fallbackRec, httptest.NewRequest(http.MethodGet, "/api/influencer/explore?surface=web", nil))
	require.Equal(t, http.StatusOK, fallbackRec.Code, fallbackRec.Body.String())
	var fallbackResp struct {
		Success bool                      `json:"success"`
		Data    InfluencerExploreSnapshot `json:"data"`
	}
	require.NoError(t, common.Unmarshal(fallbackRec.Body.Bytes(), &fallbackResp))
	assert.True(t, fallbackResp.Success)
	assert.Equal(t, "web", fallbackResp.Data.Surface)
	assert.Len(t, fallbackResp.Data.Hero, 5)
	assert.Len(t, fallbackResp.Data.Presets, 35)
	assert.Len(t, fallbackResp.Data.Community, 24)

	// Publishing an empty web manifest overrides the built-in fallback (no silent fallback to embedded).
	emptyPut := influencerExploreJSONRequest(t, engine, http.MethodPut, "/api/influencer/admin/explore/web", `{"version":1,"hero":[],"presets":[],"community":[]}`)
	require.Equal(t, http.StatusOK, emptyPut.Code, emptyPut.Body.String())

	overriddenRec := httptest.NewRecorder()
	engine.ServeHTTP(overriddenRec, httptest.NewRequest(http.MethodGet, "/api/influencer/explore?surface=web", nil))
	require.Equal(t, http.StatusOK, overriddenRec.Code)
	var overriddenResp struct {
		Success bool                      `json:"success"`
		Data    InfluencerExploreSnapshot `json:"data"`
	}
	require.NoError(t, common.Unmarshal(overriddenRec.Body.Bytes(), &overriddenResp))
	assert.Empty(t, overriddenResp.Data.Hero)
	assert.Empty(t, overriddenResp.Data.Presets)
	assert.Empty(t, overriddenResp.Data.Community)
}
