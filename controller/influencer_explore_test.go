package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/QuantumNous/new-api/service/research"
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
	d.mu.RLock()
	obj, ok := d.objects[key]
	d.mu.RUnlock()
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
	engine.POST("/api/influencer/admin/explore/:surface/publish-link", AdminPublishInfluencerExploreFromLink)
	engine.GET("/api/influencer/admin/explore/:surface/publish-link/jobs", AdminListInfluencerExplorePublishJobs)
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

func TestAdminPublishInfluencerExploreFromLinkAndDedupe(t *testing.T) {
	driver := setupInfluencerExploreTest(t, false)
	engine := influencerExploreTestEngine()

	mp4Bytes := append(influencerExploreSampleMP4(), []byte("unique-video-payload-01")...)
	coverBytes := influencerExploreSamplePNG(t, 720, 1280)
	videoSum := sha256.Sum256(mp4Bytes)
	videoDigest16 := hex.EncodeToString(videoSum[:])[:16]

	prevResearch := influencerExploreResearchVideoFn
	prevDownload := influencerExploreDownloadVideoFn
	prevPrep := service.InfluencerTemplateMediaPreparer
	prevRec := service.InfluencerTemplateRecognizer
	t.Cleanup(func() {
		influencerExploreResearchVideoFn = prevResearch
		influencerExploreDownloadVideoFn = prevDownload
		service.InfluencerTemplateMediaPreparer = prevPrep
		service.InfluencerTemplateRecognizer = prevRec
	})

	resolvedID := "export_99887766"
	resolvedPlatform := research.PlatformWeChatChannels
	decodeKeySeen := uint64(0)
	researchCalls := 0
	var recResult service.InfluencerTemplateRecognitionResult

	influencerExploreResearchVideoFn = func(_ context.Context, req research.VideoRequest, _ research.ChargeCallback) (*research.ResolvedVideo, *research.DryRunPreview, *research.ResearchError) {
		researchCalls++
		return &research.ResolvedVideo{
			Platform:    resolvedPlatform,
			ID:          resolvedID,
			URL:         req.URL,
			Title:       "国风旗袍 #穿搭",
			Description: "优雅转身",
			DecodeKey:   "123456789",
			Variants: []research.ResolvedVideoVariant{
				{
					Spec:        "default",
					UpstreamURL: "https://finder.video.qq.com/mock.mp4",
					Codec:       "h264",
				},
			},
		}, nil, nil
	}
	influencerExploreDownloadVideoFn = func(_ context.Context, _ string, _ string, dstPath string, _ int64, decodeKey uint64) (int64, string, []byte, error) {
		decodeKeySeen = decodeKey
		if err := os.WriteFile(dstPath, mp4Bytes, 0o600); err != nil {
			return 0, "", nil, err
		}
		sum := sha256.Sum256(mp4Bytes)
		head := mp4Bytes
		if len(head) > 64 {
			head = head[:64]
		}
		return int64(len(mp4Bytes)), hex.EncodeToString(sum[:]), head, nil
	}
	service.InfluencerTemplateMediaPreparer = func(_ context.Context, _ string, _ []byte) (service.PreparedTemplateMedia, error) {
		return service.PreparedTemplateMedia{
			Probe: dto.VideoUpscaleProbeResult{
				Container: "mp4",
				Width:     1080,
				Height:    1920,
				Duration:  12.4,
				FrameRate: 30,
			},
			CoverBytes:     coverBytes,
			CoverMIME:      "image/png",
			CoverExt:       "png",
			SampledFrames:  [][]byte{{0xff, 0xd8, 0xff}},
			VideoCodec:     "h264",
			AudioCodec:     "aac",
			ContainerLabel: "mp4",
		}, nil
	}
	recResult = service.InfluencerTemplateRecognitionResult{
		IsFemaleSolo:      true,
		Title:             "墨底绣花旗袍",
		Category:          "guofeng",
		ActionTypes:       []string{"slow_lookback"},
		AestheticStyles:   []string{"cool_guofeng"},
		OutfitTags:        []string{"new_chinese"},
		SceneTags:         []string{"garden_courtyard"},
		UseCases:          []string{"viral_transform"},
		Framing:           "full_body",
		MotionIntensity:   "low",
		RemakeFeasibility: 0.9,
		Source:            "vlm",
	}
	service.InfluencerTemplateRecognizer = func(_ context.Context, _ service.InfluencerTemplateRecognitionInput) (service.InfluencerTemplateRecognitionResult, error) {
		return recResult, nil
	}

	// 1. Happy path publishes immediately, decrypts WeChat Channels, and populates catalog.
	pubRec := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"分享自视频号 https://weixin.qq.com/sph/ADkM5PlGnK"}`)
	require.Equal(t, http.StatusOK, pubRec.Code, pubRec.Body.String())
	assert.Equal(t, uint64(123456789), decodeKeySeen)
	assert.Equal(t, 1, researchCalls)
	var pubResp struct {
		Success bool `json:"success"`
		Data    struct {
			Template          InfluencerExploreItem `json:"template"`
			CategoryLabel     string                `json:"category_label"`
			RecognitionSource string                `json:"recognition_source"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(pubRec.Body.Bytes(), &pubResp))
	assert.True(t, pubResp.Success)
	assert.Equal(t, "墨底绣花旗袍", pubResp.Data.Template.Title)
	assert.Equal(t, "guofeng", pubResp.Data.Template.Category)
	assert.Equal(t, 12, pubResp.Data.Template.DurationSec)
	assert.Equal(t, "vlm", pubResp.Data.RecognitionSource)
	assert.Equal(t, "国风", pubResp.Data.CategoryLabel)
	assert.Contains(t, pubResp.Data.Template.VideoURL, videoDigest16+".mp4")

	// 2. Layer 1 dedupe: identical link rejected before calling research upstream again.
	dup1 := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://weixin.qq.com/sph/ADkM5PlGnK"}`)
	require.Equal(t, http.StatusConflict, dup1.Code, dup1.Body.String())
	assert.Equal(t, 1, researchCalls)
	assert.Contains(t, dup1.Body.String(), `"code":"duplicate_template"`)
	assert.Contains(t, dup1.Body.String(), `"duplicate_reason":"canonical_video_id"`)

	// 3. Layer 2 dedupe: different share URL resolving to the same platform:id is rejected.
	dup2 := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://weixin.qq.com/sph/OTHERCODE1"}`)
	require.Equal(t, http.StatusConflict, dup2.Code, dup2.Body.String())
	assert.Equal(t, 2, researchCalls)
	assert.Contains(t, dup2.Body.String(), `"duplicate_reason":"canonical_video_id"`)

	// 4. Layer 3 dedupe: different video ID with identical binary content is rejected.
	resolvedID = "export_different_id"
	dup3 := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://weixin.qq.com/sph/ANOTHERCODE"}`)
	require.Equal(t, http.StatusConflict, dup3.Code, dup3.Body.String())
	assert.Contains(t, dup3.Body.String(), `"duplicate_reason":"video_content"`)

	// 5. Non-female subject is rejected without polluting catalog.
	mp4Bytes = append(influencerExploreSampleMP4(), []byte("unique-male-payload-02")...)
	resolvedID = "export_male_clip"
	recResult = service.InfluencerTemplateRecognitionResult{
		IsFemaleSolo: false,
		RejectReason: "画面包含男性主体，仅支持纯女性视频",
		Source:       "vlm",
	}
	nonFemale := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://weixin.qq.com/sph/MALECODE02"}`)
	require.Equal(t, http.StatusUnprocessableEntity, nonFemale.Code, nonFemale.Body.String())
	assert.Contains(t, nonFemale.Body.String(), `"code":"non_female_subject"`)

	// Catalog still contains exactly the single published template.
	getRec := httptest.NewRecorder()
	engine.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/influencer/explore?surface=app", nil))
	require.Equal(t, http.StatusOK, getRec.Code)
	var snapResp struct {
		Data InfluencerExploreSnapshot `json:"data"`
	}
	require.NoError(t, common.Unmarshal(getRec.Body.Bytes(), &snapResp))
	require.Len(t, snapResp.Data.Community, 1)
	assert.Equal(t, pubResp.Data.Template.ID, snapResp.Data.Community[0].ID)

	// Private dedupe index lives under R2 prefix and is never exposed via explore media route.
	assert.Contains(t, driver.objects, "influencer/catalog/app/publish-link-index.json")
	indexGet := httptest.NewRecorder()
	engine.ServeHTTP(indexGet, httptest.NewRequest(http.MethodGet, "/api/influencer/explore/media/app/publish-link-index.json", nil))
	assert.Equal(t, http.StatusNotFound, indexGet.Code)

	// 6. VLM error fails closed (503) without mutating catalog.
	mp4Bytes = append(influencerExploreSampleMP4(), []byte("unique-vlm-err-payload-03")...)
	resolvedID = "export_vlm_err"
	service.InfluencerTemplateRecognizer = func(_ context.Context, _ service.InfluencerTemplateRecognitionInput) (service.InfluencerTemplateRecognitionResult, error) {
		return service.InfluencerTemplateRecognitionResult{}, errors.New("vlm unavailable")
	}
	vlmErrRec := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://weixin.qq.com/sph/VLMERR0003"}`)
	require.Equal(t, http.StatusServiceUnavailable, vlmErrRec.Code, vlmErrRec.Body.String())
	assert.Contains(t, vlmErrRec.Body.String(), `"code":"recognition_failed"`)

	// Restore healthy recognizer for remaining edge-case checks.
	service.InfluencerTemplateRecognizer = func(_ context.Context, _ service.InfluencerTemplateRecognitionInput) (service.InfluencerTemplateRecognitionResult, error) {
		return recResult, nil
	}
	recResult = service.InfluencerTemplateRecognitionResult{
		IsFemaleSolo:      true,
		Title:             "清新街拍",
		Category:          "ootd",
		ActionTypes:       []string{"street_walk"},
		AestheticStyles:   []string{"french_chic"},
		UseCases:          []string{"outfit_testing"},
		Framing:           "full_body",
		MotionIntensity:   "medium",
		RemakeFeasibility: 0.9,
		Source:            "vlm",
	}

	// 7. Invalid custom category returns 400.
	mp4Bytes = append(influencerExploreSampleMP4(), []byte("unique-bad-cat-04")...)
	resolvedID = "export_bad_cat"
	badCatRec := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://weixin.qq.com/sph/BADCAT0004","category":"unknown_cat"}`)
	require.Equal(t, http.StatusBadRequest, badCatRec.Code, badCatRec.Body.String())

	// 8. Direct URLs with distinct query params do not collide.
	mp4Bytes = append(influencerExploreSampleMP4(), []byte("unique-direct-1")...)
	direct1 := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://cdn.example/video.mp4?id=1"}`)
	require.Equal(t, http.StatusOK, direct1.Code, direct1.Body.String())
	mp4Bytes = append(influencerExploreSampleMP4(), []byte("unique-direct-2")...)
	direct2 := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://cdn.example/video.mp4?id=2"}`)
	require.Equal(t, http.StatusOK, direct2.Code, direct2.Body.String())

	// 9. Bilibili ?p=1 and ?p=2 do not collide.
	resolvedPlatform = research.PlatformBilibili
	resolvedID = "BV1xx411c7mD"
	mp4Bytes = append(influencerExploreSampleMP4(), []byte("unique-bili-p1")...)
	bili1 := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://www.bilibili.com/video/BV1xx411c7mD?p=1"}`)
	require.Equal(t, http.StatusOK, bili1.Code, bili1.Body.String())
	mp4Bytes = append(influencerExploreSampleMP4(), []byte("unique-bili-p2")...)
	bili2 := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://www.bilibili.com/video/BV1xx411c7mD?p=2"}`)
	require.Equal(t, http.StatusOK, bili2.Code, bili2.Body.String())

	// 10. Self-healing: clearing manifest allows re-publishing a previously indexed link.
	clearRec := influencerExploreJSONRequest(t, engine, http.MethodPut, "/api/influencer/admin/explore/app", `{"version":1,"hero":[],"presets":[],"community":[]}`)
	require.Equal(t, http.StatusOK, clearRec.Code, clearRec.Body.String())
	resolvedPlatform = research.PlatformWeChatChannels
	resolvedID = "export_99887766"
	mp4Bytes = append(influencerExploreSampleMP4(), []byte("unique-video-payload-01")...)
	repubRec := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://weixin.qq.com/sph/ADkM5PlGnK"}`)
	require.Equal(t, http.StatusOK, repubRec.Code, repubRec.Body.String())

	// 11. Full presets (len == influencerExploreMaxItems) fails with 409 catalog_full instead of silently dropping item.
	fullPresets := make([]InfluencerExploreItem, influencerExploreMaxItems)
	thumbHex := influencerPresetDigest(coverBytes) + ".png"
	vidHex := influencerPresetDigest(mp4Bytes) + ".mp4"
	for i := range fullPresets {
		fullPresets[i] = InfluencerExploreItem{
			ID:          fmt.Sprintf("preset_%d", i),
			Title:       "满库占位",
			Mode:        "motion",
			VideoURL:    "/api/influencer/explore/media/app/" + vidHex,
			ThumbPath:   "/api/influencer/explore/media/app/" + thumbHex,
			DurationSec: 10,
		}
	}
	fullBytes, err := common.Marshal(InfluencerExploreSnapshot{Version: 1, Surface: "app", Hero: []string{}, Presets: fullPresets, Community: []InfluencerExploreItem{}})
	require.NoError(t, err)
	_, err = driver.Upload(context.Background(), influencerExploreManifestKey("app"), fullBytes, "application/json")
	require.NoError(t, err)
	invalidateInfluencerExploreCache("app")
	mp4Bytes = append(influencerExploreSampleMP4(), []byte("unique-full-catalog-05")...)
	resolvedID = "export_full_cat"
	fullRec := influencerExploreJSONRequest(t, engine, http.MethodPost, "/api/influencer/admin/explore/app/publish-link", `{"url":"https://weixin.qq.com/sph/FULLCAT005"}`)
	require.Equal(t, http.StatusConflict, fullRec.Code, fullRec.Body.String())
	assert.Contains(t, fullRec.Body.String(), `"code":"catalog_full"`)
}

func resetInfluencerPublishAsyncStateForTest() {
	influencerPublishJobMu.Lock()
	influencerPublishJobsMem = map[string]InfluencerExplorePublishJob{}
	influencerPublishJobOrderMem = map[string][]string{}
	influencerPublishJobMu.Unlock()
	influencerExploreInFlightMu.Lock()
	influencerExploreInFlightKeys = map[string]struct{}{}
	influencerExploreInFlightMu.Unlock()
}

func influencerExploreAsyncTestEngine(userID int) *gin.Engine {
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		if raw := c.GetHeader("X-Test-User-ID"); raw != "" {
			var parsed int
			_, _ = fmt.Sscanf(raw, "%d", &parsed)
			c.Set("id", parsed)
		} else {
			c.Set("id", userID)
		}
		c.Next()
	})
	engine.GET("/api/influencer/explore", GetInfluencerExplore)
	engine.POST("/api/influencer/admin/explore/:surface/publish-link", AdminPublishInfluencerExploreFromLink)
	engine.GET("/api/influencer/admin/explore/:surface/publish-link/jobs", AdminListInfluencerExplorePublishJobs)
	return engine
}

func waitForPublishJobTerminal(t *testing.T, engine *gin.Engine, userHeader, surface, jobID string) InfluencerExplorePublishJob {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		req := httptest.NewRequest(http.MethodGet, "/api/influencer/admin/explore/"+surface+"/publish-link/jobs?limit=20", nil)
		if userHeader != "" {
			req.Header.Set("X-Test-User-ID", userHeader)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				Surface string                        `json:"surface"`
				Jobs    []InfluencerExplorePublishJob `json:"jobs"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		for _, job := range resp.Data.Jobs {
			if job.ID == jobID && job.Status != InfluencerExplorePublishJobQueued && job.Status != InfluencerExplorePublishJobRunning {
				return job
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for async publish job %s", jobID)
	return InfluencerExplorePublishJob{}
}

func TestAdminPublishInfluencerExploreAsyncLifecycle(t *testing.T) {
	setupInfluencerExploreTest(t, false)
	resetInfluencerPublishAsyncStateForTest()
	t.Cleanup(resetInfluencerPublishAsyncStateForTest)
	engine := influencerExploreAsyncTestEngine(7)

	coverBytes := influencerExploreSamplePNG(t, 720, 1280)
	prevResearch := influencerExploreResearchVideoFn
	prevDownload := influencerExploreDownloadVideoFn
	prevPrep := service.InfluencerTemplateMediaPreparer
	prevRec := service.InfluencerTemplateRecognizer
	t.Cleanup(func() {
		influencerExploreResearchVideoFn = prevResearch
		influencerExploreDownloadVideoFn = prevDownload
		service.InfluencerTemplateMediaPreparer = prevPrep
		service.InfluencerTemplateRecognizer = prevRec
	})

	type mockClip struct {
		resolvedID string
		payload    []byte
		title      string
		femaleSolo bool
		reject     string
		blockCh    chan struct{}
		startedCh  chan struct{}
	}
	var mockMu sync.Mutex
	clips := map[string]*mockClip{
		"https://weixin.qq.com/sph/ASYNC00001": {
			resolvedID: "exp_async_1",
			payload:    append(influencerExploreSampleMP4(), []byte("async-payload-1")...),
			title:      "后台模板一",
			femaleSolo: true,
		},
		"https://weixin.qq.com/sph/ASYNC00002": {
			resolvedID: "exp_async_2",
			payload:    append(influencerExploreSampleMP4(), []byte("async-payload-2")...),
			title:      "后台模板二",
			femaleSolo: true,
		},
		"https://weixin.qq.com/sph/ASYNC_DUP2": {
			resolvedID: "exp_async_1",
			payload:    append(influencerExploreSampleMP4(), []byte("async-payload-1")...),
			title:      "重复短链",
			femaleSolo: true,
		},
		"https://weixin.qq.com/sph/ASYNC_MALE": {
			resolvedID: "exp_async_male",
			payload:    append(influencerExploreSampleMP4(), []byte("async-payload-male")...),
			title:      "非女性视频",
			femaleSolo: false,
			reject:     "仅支持单人女性创作者视频",
		},
	}

	influencerExploreResearchVideoFn = func(_ context.Context, req research.VideoRequest, _ research.ChargeCallback) (*research.ResolvedVideo, *research.DryRunPreview, *research.ResearchError) {
		mockMu.Lock()
		clip := clips[req.URL]
		mockMu.Unlock()
		if clip == nil {
			return nil, nil, &research.ResearchError{Code: research.ErrCodeInvalidRequest, HTTPStatus: http.StatusBadRequest, Message: "unknown mock link"}
		}
		if clip.startedCh != nil {
			select {
			case <-clip.startedCh:
			default:
				close(clip.startedCh)
			}
		}
		if clip.blockCh != nil {
			<-clip.blockCh
		}
		return &research.ResolvedVideo{
			Platform: research.PlatformWeChatChannels,
			ID:       clip.resolvedID,
			URL:      req.URL,
			Title:    clip.title,
			Variants: []research.ResolvedVideoVariant{
				{Spec: "default", UpstreamURL: "https://finder.video.qq.com/" + clip.resolvedID + ".mp4", Codec: "h264"},
			},
		}, nil, nil
	}
	influencerExploreDownloadVideoFn = func(_ context.Context, _ string, rawURL string, dstPath string, _ int64, _ uint64) (int64, string, []byte, error) {
		mockMu.Lock()
		var data []byte
		for _, clip := range clips {
			if strings.Contains(rawURL, clip.resolvedID+".mp4") {
				data = clip.payload
				break
			}
		}
		mockMu.Unlock()
		if len(data) == 0 {
			return 0, "", nil, errors.New("missing mock video")
		}
		if err := os.WriteFile(dstPath, data, 0o600); err != nil {
			return 0, "", nil, err
		}
		sum := sha256.Sum256(data)
		head := data
		if len(head) > 64 {
			head = head[:64]
		}
		return int64(len(data)), hex.EncodeToString(sum[:]), head, nil
	}
	service.InfluencerTemplateMediaPreparer = func(_ context.Context, videoPath string, _ []byte) (service.PreparedTemplateMedia, error) {
		raw, err := os.ReadFile(videoPath)
		if err != nil {
			return service.PreparedTemplateMedia{}, err
		}
		return service.PreparedTemplateMedia{
			Probe:          dto.VideoUpscaleProbeResult{Container: "mp4", Width: 1080, Height: 1920, Duration: 10.2, FrameRate: 30},
			CoverBytes:     coverBytes,
			CoverMIME:      "image/png",
			CoverExt:       "png",
			SampledFrames:  [][]byte{raw[:min(8, len(raw))]},
			VideoCodec:     "h264",
			AudioCodec:     "aac",
			ContainerLabel: "mp4",
		}, nil
	}
	service.InfluencerTemplateRecognizer = func(_ context.Context, in service.InfluencerTemplateRecognitionInput) (service.InfluencerTemplateRecognitionResult, error) {
		mockMu.Lock()
		var matched *mockClip
		for _, clip := range clips {
			if clip.title == in.RawTitle {
				matched = clip
				break
			}
		}
		mockMu.Unlock()
		if matched != nil && !matched.femaleSolo {
			return service.InfluencerTemplateRecognitionResult{IsFemaleSolo: false, RejectReason: matched.reject, Source: "vlm"}, nil
		}
		title := in.RawTitle
		if title == "" {
			title = "默认标题"
		}
		return service.InfluencerTemplateRecognitionResult{
			IsFemaleSolo:      true,
			Title:             title,
			Category:          "guofeng",
			ActionTypes:       []string{"slow_lookback"},
			AestheticStyles:   []string{"cool_guofeng"},
			UseCases:          []string{"viral_transform"},
			Framing:           "full_body",
			MotionIntensity:   "low",
			RemakeFeasibility: 0.9,
			Source:            "vlm",
		}, nil
	}

	enqueue := func(userHeader, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/influencer/admin/explore/app/publish-link", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if userHeader != "" {
			req.Header.Set("X-Test-User-ID", userHeader)
		}
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}

	// 1. Invalid category fails fast synchronously without enqueueing a job.
	badCat := enqueue("7", `{"url":"https://weixin.qq.com/sph/ASYNC00001","category":"unknown_cat","async":true}`)
	require.Equal(t, http.StatusBadRequest, badCat.Code, badCat.Body.String())

	// 2. Async enqueue returns 202 Accepted and completes into catalog + jobs GET.
	enq1 := enqueue("7", `{"url":"https://weixin.qq.com/sph/ASYNC00001","async":true}`)
	require.Equal(t, http.StatusAccepted, enq1.Code, enq1.Body.String())
	var enqResp1 struct {
		Success bool `json:"success"`
		Data    struct {
			Surface string                      `json:"surface"`
			Job     InfluencerExplorePublishJob `json:"job"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(enq1.Body.Bytes(), &enqResp1))
	assert.True(t, enqResp1.Success)
	assert.Equal(t, InfluencerExplorePublishJobQueued, enqResp1.Data.Job.Status)
	done1 := waitForPublishJobTerminal(t, engine, "7", "app", enqResp1.Data.Job.ID)
	assert.Equal(t, InfluencerExplorePublishJobSucceeded, done1.Status)
	require.NotNil(t, done1.Template)
	assert.Equal(t, "后台模板一", done1.Template.Title)
	assert.Equal(t, "国风", done1.CategoryLabel)

	// 3. Pre-resolve duplicate returns 409 synchronously without creating a job.
	dupSync := enqueue("7", `{"url":"https://weixin.qq.com/sph/ASYNC00001","async":true}`)
	require.Equal(t, http.StatusConflict, dupSync.Code, dupSync.Body.String())
	assert.Contains(t, dupSync.Body.String(), `"code":"duplicate_template"`)

	// 4. Post-resolve duplicate marks job status as duplicate and releases locks.
	enqDup := enqueue("7", `{"url":"https://weixin.qq.com/sph/ASYNC_DUP2","async":true}`)
	require.Equal(t, http.StatusAccepted, enqDup.Code, enqDup.Body.String())
	var dupResp struct {
		Data struct {
			Job InfluencerExplorePublishJob `json:"job"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(enqDup.Body.Bytes(), &dupResp))
	doneDup := waitForPublishJobTerminal(t, engine, "7", "app", dupResp.Data.Job.ID)
	assert.Equal(t, InfluencerExplorePublishJobDuplicate, doneDup.Status)
	require.NotNil(t, doneDup.ExistingTemplate)
	assert.Equal(t, done1.Template.ID, doneDup.ExistingTemplate.ID)

	// 5. Non-female clip fails asynchronously and releases locks.
	enqMale := enqueue("7", `{"url":"https://weixin.qq.com/sph/ASYNC_MALE","async":true}`)
	require.Equal(t, http.StatusAccepted, enqMale.Code, enqMale.Body.String())
	var maleResp struct {
		Data struct {
			Job InfluencerExplorePublishJob `json:"job"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(enqMale.Body.Bytes(), &maleResp))
	doneMale := waitForPublishJobTerminal(t, engine, "7", "app", maleResp.Data.Job.ID)
	assert.Equal(t, InfluencerExplorePublishJobFailed, doneMale.Status)
	assert.Equal(t, "non_female_subject", doneMale.ErrorCode)
	influencerExploreInFlightMu.Lock()
	assert.Empty(t, influencerExploreInFlightKeys)
	influencerExploreInFlightMu.Unlock()

	// 6. Two concurrent async publishes persist both items and reject duplicate in-flight key with 409.
	blockA := make(chan struct{})
	startedA := make(chan struct{})
	mockMu.Lock()
	clips["https://weixin.qq.com/sph/ASYNC_LOCK"] = &mockClip{
		resolvedID: "exp_async_lock",
		payload:    append(influencerExploreSampleMP4(), []byte("async-payload-lock")...),
		title:      "并发模板甲",
		femaleSolo: true,
		blockCh:    blockA,
		startedCh:  startedA,
	}
	mockMu.Unlock()

	enqLock := enqueue("7", `{"url":"https://weixin.qq.com/sph/ASYNC_LOCK","async":true}`)
	require.Equal(t, http.StatusAccepted, enqLock.Code, enqLock.Body.String())
	var lockResp struct {
		Data struct {
			Job InfluencerExplorePublishJob `json:"job"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(enqLock.Body.Bytes(), &lockResp))
	<-startedA

	inFlight := enqueue("7", `{"url":"https://weixin.qq.com/sph/ASYNC_LOCK","async":true}`)
	require.Equal(t, http.StatusConflict, inFlight.Code, inFlight.Body.String())
	assert.Contains(t, inFlight.Body.String(), `"code":"duplicate_in_progress"`)

	enq2 := enqueue("7", `{"url":"https://weixin.qq.com/sph/ASYNC00002","async":true}`)
	require.Equal(t, http.StatusAccepted, enq2.Code, enq2.Body.String())
	var enqResp2 struct {
		Data struct {
			Job InfluencerExplorePublishJob `json:"job"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(enq2.Body.Bytes(), &enqResp2))
	close(blockA)

	doneLock := waitForPublishJobTerminal(t, engine, "7", "app", lockResp.Data.Job.ID)
	done2 := waitForPublishJobTerminal(t, engine, "7", "app", enqResp2.Data.Job.ID)
	assert.Equal(t, InfluencerExplorePublishJobSucceeded, doneLock.Status)
	assert.Equal(t, InfluencerExplorePublishJobSucceeded, done2.Status)
	influencerExploreInFlightMu.Lock()
	assert.Empty(t, influencerExploreInFlightKeys)
	influencerExploreInFlightMu.Unlock()

	getRec := httptest.NewRecorder()
	engine.ServeHTTP(getRec, httptest.NewRequest(http.MethodGet, "/api/influencer/explore?surface=app", nil))
	require.Equal(t, http.StatusOK, getRec.Code)
	var snapResp struct {
		Data InfluencerExploreSnapshot `json:"data"`
	}
	require.NoError(t, common.Unmarshal(getRec.Body.Bytes(), &snapResp))
	assert.Len(t, snapResp.Data.Community, 3)

	// 7. Job list isolates by user_id and surface, and rejects invalid surface with 400.
	otherUserReq := httptest.NewRequest(http.MethodGet, "/api/influencer/admin/explore/app/publish-link/jobs", nil)
	otherUserReq.Header.Set("X-Test-User-ID", "99")
	otherUserRec := httptest.NewRecorder()
	engine.ServeHTTP(otherUserRec, otherUserReq)
	require.Equal(t, http.StatusOK, otherUserRec.Code)
	assert.Contains(t, otherUserRec.Body.String(), `"jobs":[]`)

	webReq := httptest.NewRequest(http.MethodGet, "/api/influencer/admin/explore/web/publish-link/jobs", nil)
	webReq.Header.Set("X-Test-User-ID", "7")
	webRec := httptest.NewRecorder()
	engine.ServeHTTP(webRec, webReq)
	require.Equal(t, http.StatusOK, webRec.Code)
	assert.Contains(t, webRec.Body.String(), `"jobs":[]`)

	badSurfaceRec := httptest.NewRecorder()
	engine.ServeHTTP(badSurfaceRec, httptest.NewRequest(http.MethodGet, "/api/influencer/admin/explore/desktop/publish-link/jobs", nil))
	assert.Equal(t, http.StatusBadRequest, badSurfaceRec.Code)

	// 8. Queue-full returns 429 and releases in-flight lock.
	for range influencerPublishAsyncMaxQueued {
		influencerPublishAsyncQueueSlots <- struct{}{}
	}
	fullQueueRec := enqueue("7", `{"url":"https://weixin.qq.com/sph/ASYNC_FULL","async":true}`)
	require.Equal(t, http.StatusTooManyRequests, fullQueueRec.Code, fullQueueRec.Body.String())
	assert.Contains(t, fullQueueRec.Body.String(), `"code":"queue_full"`)
	influencerExploreInFlightMu.Lock()
	assert.Empty(t, influencerExploreInFlightKeys)
	influencerExploreInFlightMu.Unlock()
	for range influencerPublishAsyncMaxQueued {
		<-influencerPublishAsyncQueueSlots
	}

	// 9. Panic recovery inside async job persists failed/internal_error and releases locks/slots.
	mockMu.Lock()
	clips["https://weixin.qq.com/sph/ASYNC_PANIC"] = &mockClip{
		resolvedID: "exp_async_panic",
		payload:    append(influencerExploreSampleMP4(), []byte("async-payload-panic")...),
		title:      "panic_clip",
		femaleSolo: true,
	}
	mockMu.Unlock()
	origRecFn := service.InfluencerTemplateRecognizer
	service.InfluencerTemplateRecognizer = func(ctx context.Context, in service.InfluencerTemplateRecognitionInput) (service.InfluencerTemplateRecognitionResult, error) {
		if in.RawTitle == "panic_clip" {
			panic("simulated async recognizer panic")
		}
		return origRecFn(ctx, in)
	}
	panicRec := enqueue("7", `{"url":"https://weixin.qq.com/sph/ASYNC_PANIC","async":true}`)
	require.Equal(t, http.StatusAccepted, panicRec.Code, panicRec.Body.String())
	var panicResp struct {
		Data struct {
			Job InfluencerExplorePublishJob `json:"job"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(panicRec.Body.Bytes(), &panicResp))
	donePanic := waitForPublishJobTerminal(t, engine, "7", "app", panicResp.Data.Job.ID)
	assert.Equal(t, InfluencerExplorePublishJobFailed, donePanic.Status)
	assert.Equal(t, "internal_error", donePanic.ErrorCode)
	assert.Empty(t, influencerPublishAsyncQueueSlots)
	assert.Empty(t, influencerPublishAsyncWorkerSem)
	influencerExploreInFlightMu.Lock()
	assert.Empty(t, influencerExploreInFlightKeys)
	influencerExploreInFlightMu.Unlock()
	service.InfluencerTemplateRecognizer = origRecFn

	// 10. Detached context drops credentials, audit/token pointers, and body, while preserving engine for ClientIP().
	probeEngine := gin.New()
	var detached *gin.Context
	probeEngine.POST("/probe", func(srcCtx *gin.Context) {
		srcCtx.Set("id", 7)
		srcCtx.Set(common.RequestIdKey, "req-123")
		srcCtx.Set("access_token_audit", "should-not-copy")
		srcCtx.Set("access_token_lookup", "should-not-copy")
		detached = newDetachedPublishGinContext(context.Background(), srcCtx)
		srcCtx.Status(http.StatusOK)
	})
	rawReq := httptest.NewRequest(http.MethodPost, "/probe", strings.NewReader(`{"url":"https://example.com"}`))
	rawReq.Header.Set("Authorization", "Bearer secret-token")
	rawReq.Header.Set("Cookie", "session=secret-cookie")
	rawReq.Header.Set("X-Forwarded-Proto", "https")
	rawReq.Header.Set("Accept-Language", "zh-CN")
	rawReq.Header.Set("X-Forwarded-For", "203.0.113.10")
	probeEngine.ServeHTTP(httptest.NewRecorder(), rawReq)
	require.NotNil(t, detached)
	assert.Equal(t, http.NoBody, detached.Request.Body)
	assert.Equal(t, int64(0), detached.Request.ContentLength)
	assert.Empty(t, detached.Request.Header.Get("Authorization"))
	assert.Empty(t, detached.Request.Header.Get("Cookie"))
	assert.Equal(t, "https", detached.Request.Header.Get("X-Forwarded-Proto"))
	assert.Equal(t, "zh-CN", detached.Request.Header.Get("Accept-Language"))
	assert.Equal(t, "203.0.113.10", detached.Request.Header.Get("X-Forwarded-For"))
	assert.NotPanics(t, func() { _ = detached.ClientIP() })
	assert.Equal(t, 7, detached.GetInt("id"))
	assert.Equal(t, "req-123", detached.GetString(common.RequestIdKey))
	_, hasAudit := detached.Get("access_token_audit")
	_, hasLookup := detached.Get("access_token_lookup")
	assert.False(t, hasAudit)
	assert.False(t, hasLookup)

	// 11. In-memory store caps job list at influencerPublishAsyncMaxJobList (30).
	for i := range influencerPublishAsyncMaxJobList + 5 {
		_, err := saveInfluencerExplorePublishJob(context.Background(), InfluencerExplorePublishJob{
			ID:        fmt.Sprintf("pub_cap_%02d", i),
			Surface:   "app",
			UserID:    42,
			SourceURL: "https://weixin.qq.com/sph/CAP",
			Platform:  "wechat_channels",
			Status:    InfluencerExplorePublishJobSucceeded,
		}, true)
		require.NoError(t, err)
	}
	capped, err := listInfluencerExplorePublishJobs(context.Background(), "app", 42, 50)
	require.NoError(t, err)
	assert.Len(t, capped, influencerPublishAsyncMaxJobList)
	assert.Equal(t, "pub_cap_34", capped[0].ID)
}

func TestAdminPublishExploreWithElementExtraction(t *testing.T) {
	resetInfluencerPublishAsyncStateForTest()
	t.Cleanup(resetInfluencerPublishAsyncStateForTest)
	engine := influencerExploreAsyncTestEngine(9)
	engine.GET("/api/assets/v1/items", GetAssetItems)

	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	t.Setenv("ASSET_CATALOG_MEDIA_ORIGINS", "https://files.example")
	referencetemplates.ResetCache()
	t.Cleanup(referencetemplates.ResetCache)

	// Seed a minimal managed asset catalog so dynamic overlay merges into /api/assets/v1/items.
	driver := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(driver)
	t.Cleanup(storage.ResetGlobalDriver)
	ctx := t.Context()
	uploadJSON := func(rel string, obj any) string {
		data, err := common.Marshal(obj)
		require.NoError(t, err)
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		_, err = driver.Upload(ctx, "asset-catalog/v1/"+strings.ReplaceAll(rel, "$hash", hash), data, "application/json")
		require.NoError(t, err)
		return hash
	}
	baseHash := uploadJSON("releases/$hash.json", referencetemplates.AssetCatalog{
		Schema:      1,
		Categories:  []referencetemplates.Category{{ID: "hair", ZH: "发型", EN: "Hairstyle"}},
		Collections: []referencetemplates.Collection{},
		Items:       []referencetemplates.Asset{},
	})
	uploadJSON("revocations.json", map[string]any{"schema": 1, "revoked": []string{}, "sources": []string{}})
	uploadJSON("active.json", map[string]any{"version": baseHash, "history": []string{}})

	// 1. Unsupported extract_elements value is rejected with 400.
	badReq := httptest.NewRequest(
		http.MethodPost,
		"/api/influencer/admin/explore/app/publish-link",
		strings.NewReader(`{"url":"https://weixin.qq.com/sph/EXTBAD01","extract_elements":["hair","unknown_slot"],"async":true}`),
	)
	badReq.Header.Set("Content-Type", "application/json")
	badReq.Header.Set("X-Test-User-ID", "9")
	badRec := httptest.NewRecorder()
	engine.ServeHTTP(badRec, badReq)
	require.Equal(t, http.StatusBadRequest, badRec.Code, badRec.Body.String())

	// 2. Async publish with ["hair", "makeup", "furniture"]: hair succeeds & ingests, makeup fails, furniture skipped.
	coverBytes := influencerExploreSamplePNG(t, 720, 1280)
	validHairPNG := influencerExploreSamplePNG(t, 512, 682)
	prevResearch := influencerExploreResearchVideoFn
	prevDownload := influencerExploreDownloadVideoFn
	prevPrep := service.InfluencerTemplateMediaPreparer
	prevRec := service.InfluencerTemplateRecognizer
	prevExtract := influencerPublishExtractElementImageFn
	t.Cleanup(func() {
		influencerExploreResearchVideoFn = prevResearch
		influencerExploreDownloadVideoFn = prevDownload
		service.InfluencerTemplateMediaPreparer = prevPrep
		service.InfluencerTemplateRecognizer = prevRec
		influencerPublishExtractElementImageFn = prevExtract
	})

	mp4Bytes := append(influencerExploreSampleMP4(), []byte("extract-payload-1")...)
	influencerExploreResearchVideoFn = func(_ context.Context, req research.VideoRequest, _ research.ChargeCallback) (*research.ResolvedVideo, *research.DryRunPreview, *research.ResearchError) {
		return &research.ResolvedVideo{
			Platform: research.PlatformWeChatChannels,
			ID:       "exp_extract_1",
			URL:      req.URL,
			Title:    "提取测试视频",
			Variants: []research.ResolvedVideoVariant{
				{Spec: "default", UpstreamURL: "https://finder.video.qq.com/exp_extract_1.mp4", Codec: "h264"},
			},
		}, nil, nil
	}
	influencerExploreDownloadVideoFn = func(_ context.Context, _ string, _ string, dstPath string, _ int64, _ uint64) (int64, string, []byte, error) {
		require.NoError(t, os.WriteFile(dstPath, mp4Bytes, 0o600))
		sum := sha256.Sum256(mp4Bytes)
		return int64(len(mp4Bytes)), hex.EncodeToString(sum[:]), mp4Bytes[:min(64, len(mp4Bytes))], nil
	}
	service.InfluencerTemplateMediaPreparer = func(_ context.Context, _ string, _ []byte) (service.PreparedTemplateMedia, error) {
		return service.PreparedTemplateMedia{
			Probe:             dto.VideoUpscaleProbeResult{Container: "mp4", Width: 1080, Height: 1920, Duration: 10, FrameRate: 30},
			CoverBytes:        coverBytes,
			CoverMIME:         "image/png",
			CoverExt:          "png",
			SampledFrames:     [][]byte{coverBytes},
			SampledFrameTimes: []float64{1.5},
			VideoCodec:        "h264",
			AudioCodec:        "aac",
			ContainerLabel:    "mp4",
		}, nil
	}
	service.InfluencerTemplateRecognizer = func(_ context.Context, in service.InfluencerTemplateRecognitionInput) (service.InfluencerTemplateRecognitionResult, error) {
		assert.Equal(t, []string{"hair", "makeup", "furniture"}, in.ExtractElements)
		return service.InfluencerTemplateRecognitionResult{
			IsFemaleSolo:      true,
			Title:             "清冷感长发模板",
			Category:          "vibe",
			ActionTypes:       []string{"slow_lookback"},
			AestheticStyles:   []string{"cool_guofeng"},
			UseCases:          []string{"viral_transform"},
			Framing:           "half_body",
			MotionIntensity:   "low",
			RemakeFeasibility: 0.9,
			Source:            "vlm",
			Elements: []service.RecognizedTemplateElement{
				{Element: "hair", Visible: true, BestFrameIndex: 1, TitleZH: "法式微卷长发", TitleEN: "French wavy hair", Tags: []string{"wavy", "long"}},
				{Element: "makeup", Visible: true, BestFrameIndex: 1, TitleZH: "清透淡妆", TitleEN: "Fresh makeup", Tags: []string{"fresh"}},
				{Element: "furniture", Visible: false, SkipReason: "画面未出现清晰道具"},
			},
		}, nil
	}
	influencerPublishExtractElementImageFn = func(_ context.Context, req publishElementExtractRequest) ([]byte, error) {
		if req.Slot == "hair" {
			return validHairPNG, nil
		}
		return nil, errors.New("模拟妆容提取失败")
	}

	req := httptest.NewRequest(
		http.MethodPost,
		"/api/influencer/admin/explore/app/publish-link",
		strings.NewReader(`{"url":"https://weixin.qq.com/sph/EXTRACT01","extract_elements":["hair","makeup","prop"],"async":true}`),
	)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User-ID", "9")
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())

	var accepted struct {
		Data struct {
			Job InfluencerExplorePublishJob `json:"job"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &accepted))
	done := waitForPublishJobTerminal(t, engine, "9", "app", accepted.Data.Job.ID)

	// Template publish stays succeeded despite partial extraction failure/skip.
	assert.Equal(t, InfluencerExplorePublishJobSucceeded, done.Status)
	require.NotNil(t, done.Template)
	require.Len(t, done.ExtractedElements, 3)

	byElem := map[string]InfluencerPublishExtractedElement{}
	for _, el := range done.ExtractedElements {
		byElem[el.Element] = el
	}
	assert.Equal(t, "ingested", byElem["hair"].Status)
	assert.Equal(t, "法式微卷长发", byElem["hair"].Title)
	assert.NotEmpty(t, byElem["hair"].AssetID)
	assert.Equal(t, "failed", byElem["makeup"].Status)
	assert.Equal(t, "skipped", byElem["furniture"].Status)
	assert.Equal(t, "画面未出现清晰道具", byElem["furniture"].Reason)

	// Newly ingested hair asset is immediately queryable across all four surfaces.
	for _, srf := range []string{"app", "web", "desktop", "cli"} {
		q := "/api/assets/v1/items?surface=" + srf + "&usage=hair"
		if srf == "app" {
			q += "&market=cn"
		}
		listRec := httptest.NewRecorder()
		engine.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, q, nil))
		require.Equal(t, http.StatusOK, listRec.Code, "surface %s failed: %s", srf, listRec.Body.String())
		assert.Contains(t, listRec.Body.String(), byElem["hair"].AssetID, "surface %s missing ingested hair asset", srf)
	}
}
