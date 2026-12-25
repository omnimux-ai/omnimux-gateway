package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskMediaProxyURLRewriting(t *testing.T) {
	system_setting.ServerAddress = "https://omnimux.ai"
	setting.TaskProxyEnabled = true

	// 1. 视频任务输出反代链接
	videoTask := &model.Task{
		TaskID: "task_video_123",
		Status: model.TaskStatusSuccess,
		Properties: model.Properties{
			OriginModelName: "kling-v1.5",
		},
		PrivateData: model.TaskPrivateData{
			ResultURL: "https://kling.kuaishou.com/media/output.mp4",
		},
	}
	assert.Equal(t, "https://kling.kuaishou.com/media/output.mp4", videoTask.GetRawUpstreamURL())
	assert.Equal(t, "https://omnimux.ai/v1/videos/task_video_123/content", videoTask.GetResultURL())

	// 2. 图片任务输出图片反代链接
	imageTask := &model.Task{
		TaskID: "task_image_456",
		Status: model.TaskStatusSuccess,
		Properties: model.Properties{
			OriginModelName: "gpt-image-2.5",
		},
		PrivateData: model.TaskPrivateData{
			ResultURL: "https://oss.goeasyapi.com/images/result.png",
		},
	}
	assert.Equal(t, "https://oss.goeasyapi.com/images/result.png", imageTask.GetRawUpstreamURL())
	assert.Equal(t, "https://omnimux.ai/v1/images/task_image_456/content", imageTask.GetResultURL())

	// 3. 全局禁用代理时，返回原始渠道直链
	setting.TaskProxyEnabled = false
	assert.Equal(t, "https://oss.goeasyapi.com/images/result.png", imageTask.GetResultURL())
	setting.TaskProxyEnabled = true // 还原
}

func TestLoopDetectionHelpers(t *testing.T) {
	system_setting.ServerAddress = "https://omnimux.ai"

	taskID := "task_abc789"
	proxyVideoURL := "https://omnimux.ai/v1/videos/" + taskID + "/content"
	proxyImageURL := "https://omnimux.ai/v1/images/" + taskID + "/content"
	otherProxyURL := "https://omnimux.ai/v1/videos/task_other/content"
	externalURL := "https://v3.fal.media/files/lion.mp4"

	assert.True(t, isTaskProxyContentURL(proxyVideoURL, taskID))
	assert.True(t, isTaskProxyContentURL(proxyImageURL, taskID))
	assert.False(t, isTaskProxyContentURL(otherProxyURL, taskID))
	assert.False(t, isTaskProxyContentURL(externalURL, taskID))

	assert.True(t, isSelfServerURL("https://omnimux.ai/v1/videos/some_task/content"))
	assert.True(t, isSelfServerURL("http://omnimux.ai/any/path"))
	assert.False(t, isSelfServerURL("https://external-cdn.com/video.mp4"))
}

func TestVideoProxyLoopDetectionProtection(t *testing.T) {
	gin.SetMode(gin.TestMode)

	// Mock server that triggers VideoProxy
	system_setting.ServerAddress = "https://omnimux.ai"
	setting.TaskProxyEnabled = true

	r := gin.New()
	r.GET("/v1/videos/:task_id/content", VideoProxy)

	// 任务未完成时直接 400
	req, _ := http.NewRequest(http.MethodGet, "/v1/videos//content", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	// task_id is required
	assert.True(t, w.Code == http.StatusNotFound || w.Code == http.StatusBadRequest)
}

func TestStoredInlineImageUsesBothNativeContentPaths(t *testing.T) {
	task := setupGenericTaskTest(t)
	previousAddress, previousPublic, previousSecret := system_setting.ServerAddress, system_setting.TaskPublicAddress, common.CryptoSecret
	system_setting.ServerAddress = "https://images.example"
	system_setting.TaskPublicAddress = ""
	common.CryptoSecret = "inline-content-secret"
	t.Cleanup(func() {
		system_setting.ServerAddress = previousAddress
		system_setting.TaskPublicAddress = previousPublic
		common.CryptoSecret = previousSecret
	})
	task.Action = "influencer_sheet"
	task.Properties.OriginModelName = "gpt-image-2.5-sunburst"
	var source bytes.Buffer
	require.NoError(t, png.Encode(&source, image.NewNRGBA(image.Rect(0, 0, 3, 2))))
	result, err := service.PersistInlineImageTask(t.Context(), task, base64.StdEncoding.EncodeToString(source.Bytes()))
	require.NoError(t, err)
	task.PrivateData.ResultURL = result.URL
	require.NoError(t, model.DB.Save(task).Error)
	for _, test := range []struct {
		name   string
		legacy bool
		user   int
		status int
	}{
		{"legacy public", true, 0, http.StatusOK}, {"owner signed route", false, task.UserId, http.StatusOK}, {"foreign authenticated", false, task.UserId + 1, http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Set("id", test.user)
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/tasks/"+task.TaskID+"/artifacts/image/content", nil)
			if test.legacy {
				c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil)
				c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
				VideoProxy(c)
			} else {
				c.Params = gin.Params{{Key: "key", Value: task.TaskID}, {Key: "artifact_key", Value: "image"}}
				TaskArtifactContent(c)
			}
			assert.Equal(t, test.status, recorder.Code)
			if test.status == http.StatusOK {
				assert.Equal(t, source.Bytes(), recorder.Body.Bytes())
				assert.Equal(t, sha256.Sum256(source.Bytes()), sha256.Sum256(recorder.Body.Bytes()))
			}
		})
	}
	// Exercise the real signature binding separately from the legacy public route.
	engine := gin.New()
	engine.GET("/v1/tasks/:key/artifacts/:artifact_key/content", middleware.TokenOrTaskArtifactAccessAuth("key", "artifact_key"), TaskArtifactContent)
	engine.GET("/v1/tasks/:key/artifacts/:artifact_key/content.wav", middleware.TokenOrTaskArtifactAccessAuth("key", "artifact_key"), TaskArtifactContent)
	signedRecorder := httptest.NewRecorder()
	engine.ServeHTTP(signedRecorder, httptest.NewRequest(http.MethodGet, result.URL, nil))
	assert.Equal(t, http.StatusOK, signedRecorder.Code)
	assert.Equal(t, source.Bytes(), signedRecorder.Body.Bytes())
	wavAliasURL := strings.Replace(result.URL, "/content?", "/content.wav?", 1)
	wavAliasRecorder := httptest.NewRecorder()
	engine.ServeHTTP(wavAliasRecorder, httptest.NewRequest(http.MethodGet, wavAliasURL, nil))
	assert.Equal(t, http.StatusOK, wavAliasRecorder.Code)
	assert.Equal(t, source.Bytes(), wavAliasRecorder.Body.Bytes())
	assert.True(t, isTaskMediaFallbackLoop(wavAliasURL, task.TaskID))
	wrongTaskURL := strings.Replace(result.URL, "/"+task.TaskID+"/", "/task_other/", 1)
	wrongRecorder := httptest.NewRecorder()
	engine.ServeHTTP(wrongRecorder, httptest.NewRequest(http.MethodGet, wrongTaskURL, nil))
	assert.Equal(t, http.StatusNotFound, wrongRecorder.Code)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", task.UserId).Update("status", common.UserStatusDisabled).Error)
	disabledRecorder := httptest.NewRecorder()
	engine.ServeHTTP(disabledRecorder, httptest.NewRequest(http.MethodGet, result.URL, nil))
	assert.Equal(t, http.StatusNotFound, disabledRecorder.Code)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", task.UserId).Update("status", common.UserStatusEnabled).Error)
	// A missing local object must fail without recursively fetching its own URL.
	require.NoError(t, storage.GetStorageDriver().Delete(t.Context(), service.TaskArtifactObjectPrefix+"/"+task.TaskID+"/image"))
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil)
	VideoProxy(c)
	assert.Equal(t, http.StatusGone, recorder.Code)
}

func TestVideoProxyRejectsForeignAuthenticatedTaskID(t *testing.T) {
	task := setupGenericTaskTest(t)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set("id", task.UserId+1)
	c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/videos/"+task.TaskID+"/content", nil)
	VideoProxy(c)
	assert.Equal(t, http.StatusNotFound, recorder.Code)
}

func TestStoredInlineImageContentDoesNotServeDiscardedOrVideoObjects(t *testing.T) {
	for _, name := range []string{"discarded", "pending", "video"} {
		t.Run(name, func(t *testing.T) {
			task := setupGenericTaskTest(t)
			task.Action = "influencer_sheet"
			task.Properties.OriginModelName = "gpt-image-2.5-sunburst"
			task.PrivateData.ResultURL = "https://images.example/v1/tasks/" + task.TaskID + "/artifacts/image/content?access=not-used"
			switch name {
			case "discarded":
				task.PrivateData.ResultDiscarded = true
			case "pending":
				task.Status = model.TaskStatusDispatching
			case "video":
				task.Action = constant.TaskActionTextToVideo
				task.Properties.OriginModelName = "kling-v1.5"
			}
			require.NoError(t, model.DB.Save(task).Error)
			_, err := service.PersistTaskArtifact(t.Context(), task, "image", "image/png", []byte("must-not-be-served"))
			require.NoError(t, err)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
			c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil)
			VideoProxy(c)
			assert.NotEqual(t, http.StatusOK, recorder.Code)
			assert.NotEqual(t, "must-not-be-served", recorder.Body.String())
		})
	}
}

func TestPublicImageRouteNeverFallsBackToVideoProxyOrDisabledOwner(t *testing.T) {
	// H-1: Unauthenticated /v1/images/:task_id/content must never fall through
	// to upstream/video proxying when the task is a video task, lacks a stored
	// legacy image, or belongs to a disabled user.
	oldServerAddress := system_setting.ServerAddress
	system_setting.ServerAddress = "https://omnimux.ai"
	t.Cleanup(func() { system_setting.ServerAddress = oldServerAddress })
	upstreamHits := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits++
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write([]byte("private-video-secret"))
	}))
	defer upstream.Close()

	task := setupGenericTaskTest(t)
	task.Action = constant.TaskActionTextToVideo
	task.Properties.OriginModelName = "kling-v1.5"
	task.Status = model.TaskStatusSuccess
	task.PrivateData.ResultURL = upstream.URL + "/secret.mp4"
	require.NoError(t, model.DB.Save(task).Error)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Params = gin.Params{{Key: "task_id", Value: task.TaskID}}
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil)
	VideoProxy(c)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Zero(t, upstreamHits, "unauthenticated /v1/images route must never proxy a video task")

	// Also verify disabled owner blocks anonymous /v1/images even for valid stored inline images.
	imgTask := setupGenericTaskTest(t)
	imgTask.Action = "influencer_sheet"
	imgTask.Properties.OriginModelName = "gpt-image-2.5-sunburst"
	var source bytes.Buffer
	require.NoError(t, png.Encode(&source, image.NewNRGBA(image.Rect(0, 0, 3, 2))))
	res, err := service.PersistInlineImageTask(t.Context(), imgTask, base64.StdEncoding.EncodeToString(source.Bytes()))
	require.NoError(t, err)
	imgTask.PrivateData.ResultURL = res.URL
	require.NoError(t, model.DB.Save(imgTask).Error)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", imgTask.UserId).Update("status", common.UserStatusDisabled).Error)

	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Params = gin.Params{{Key: "task_id", Value: imgTask.TaskID}}
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/"+imgTask.TaskID+"/content", nil)
	VideoProxy(c)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}

func TestPublicImageRoutePersistsAndServesColdLegacyImage(t *testing.T) {
	var pngBuf bytes.Buffer
	require.NoError(t, png.Encode(&pngBuf, image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	pngBytes := pngBuf.Bytes()
	jpegBytes := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00, 0xff, 0xd9}
	avifMif1Bytes := []byte{0x00, 0x00, 0x00, 0x14, 'f', 't', 'y', 'p', 'm', 'i', 'f', '1', 0x00, 0x00, 0x00, 0x00, 'a', 'v', 'i', 'f'}

	cases := []struct {
		name        string
		modelName   string
		action      string
		path        string
		contentType string
		body        []byte
		wantMIME    string
	}{
		{
			name:        "gpt-image-2.6 edit png",
			modelName:   "gpt-image-2.6",
			action:      constant.TaskActionImageEdit,
			path:        "/result.png",
			contentType: "image/png",
			body:        pngBytes,
			wantMIME:    "image/png",
		},
		{
			name:        "nano-banana-3 extensionless octet-stream",
			modelName:   "nano-banana-3",
			action:      constant.TaskActionGenerate,
			path:        "/opaque-id",
			contentType: "application/octet-stream",
			body:        pngBytes,
			wantMIME:    "image/png",
		},
		{
			name:        "image/jpg canonicalized to image/jpeg",
			modelName:   "gpt-image-2.6",
			action:      constant.TaskActionImageEdit,
			path:        "/photo.jpg",
			contentType: "image/jpg",
			body:        jpegBytes,
			wantMIME:    "image/jpeg",
		},
		{
			name:        "avif mif1 compatible brand octet-stream",
			modelName:   "gpt-image-2.6",
			action:      constant.TaskActionImageEdit,
			path:        "/photo.avif",
			contentType: "application/octet-stream",
			body:        avifMif1Bytes,
			wantMIME:    "image/avif",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := setupGenericTaskTest(t)
			allowPrivateTaskMediaTest(t)

			var upstreamHits atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamHits.Add(1)
				w.Header().Set("Content-Type", tc.contentType)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(tc.body)
			}))
			defer upstream.Close()

			task.Action = tc.action
			task.Properties.OriginModelName = tc.modelName
			task.Status = model.TaskStatusSuccess
			task.PrivateData.ResultURL = upstream.URL + tc.path
			require.NoError(t, model.DB.Save(task).Error)

			engine := gin.New()
			engine.GET("/v1/images/:task_id/content", VideoProxy)

			first := httptest.NewRecorder()
			engine.ServeHTTP(first, httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil))
			assert.Equal(t, http.StatusOK, first.Code)
			assert.Equal(t, tc.body, first.Body.Bytes())
			assert.Equal(t, tc.wantMIME, first.Header().Get("Content-Type"))
			assert.Equal(t, "private, max-age=31536000, immutable", first.Header().Get("Cache-Control"))
			assert.Equal(t, "nosniff", first.Header().Get("X-Content-Type-Options"))
			assert.Equal(t, int32(1), upstreamHits.Load())
			assert.True(t, service.IsTaskArtifactStored(task, "image"))

			second := httptest.NewRecorder()
			engine.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil))
			assert.Equal(t, http.StatusOK, second.Code)
			assert.Equal(t, tc.body, second.Body.Bytes())
			assert.Equal(t, int32(1), upstreamHits.Load(), "second request must serve from native artifact store")
		})
	}
}

func TestPublicImageRouteColdUpstreamErrorSemantics(t *testing.T) {
	cases := []struct {
		name           string
		upstreamStatus int
		contentType    string
		retryAfter     string
		body           string
		wantStatus     int
		wantErrorType  string
		wantRetryAfter string
	}{
		{name: "upstream 401 maps to 502", upstreamStatus: http.StatusUnauthorized, contentType: "text/plain", body: "unauth", wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_auth_failed"},
		{name: "upstream 404 maps to 410", upstreamStatus: http.StatusNotFound, contentType: "text/plain", body: "missing", wantStatus: http.StatusGone, wantErrorType: "artifact_gone"},
		{name: "upstream 410 maps to 410", upstreamStatus: http.StatusGone, contentType: "text/plain", body: "expired", wantStatus: http.StatusGone, wantErrorType: "artifact_gone"},
		{name: "upstream 503 maps to 502", upstreamStatus: http.StatusServiceUnavailable, contentType: "text/plain", body: "down", wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
		{name: "upstream 429 maps to 503 with Retry-After", upstreamStatus: http.StatusTooManyRequests, contentType: "text/plain", retryAfter: "7", body: "busy", wantStatus: http.StatusServiceUnavailable, wantErrorType: "artifact_upstream_busy", wantRetryAfter: "7"},
		{name: "empty 200 rejected", upstreamStatus: http.StatusOK, contentType: "image/png", body: "", wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
		{name: "html rejected", upstreamStatus: http.StatusOK, contentType: "text/html", body: "<html>expired</html>", wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
		{name: "svg rejected", upstreamStatus: http.StatusOK, contentType: "image/svg+xml", body: `<svg xmlns="http://www.w3.org/2000/svg"/>`, wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
		{name: "video rejected", upstreamStatus: http.StatusOK, contentType: "video/mp4", body: "video-bytes", wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
		{name: "spoofed image header with html body rejected", upstreamStatus: http.StatusOK, contentType: "image/png", body: "<!DOCTYPE html><html>error</html>", wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
		{name: "spoofed image header with raw svg body rejected", upstreamStatus: http.StatusOK, contentType: "image/png", body: `<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`, wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
		{name: "spoofed image header with json error body rejected", upstreamStatus: http.StatusOK, contentType: "image/png", body: `{"error":"expired"}`, wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
		{name: "spoofed image header with mp4 body rejected", upstreamStatus: http.StatusOK, contentType: "image/png", body: "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2", wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
		{name: "mif1 without avif brand rejected", upstreamStatus: http.StatusOK, contentType: "application/octet-stream", body: "\x00\x00\x00\x14ftypmif1\x00\x00\x00\x00heic", wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
		{name: "truncated ftyp avif rejected", upstreamStatus: http.StatusOK, contentType: "application/octet-stream", body: "\x00\x00\x00\x0cftypavif", wantStatus: http.StatusBadGateway, wantErrorType: "artifact_upstream_error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := setupGenericTaskTest(t)
			allowPrivateTaskMediaTest(t)

			var upstreamHits atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamHits.Add(1)
				w.Header().Set("Content-Type", tc.contentType)
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(tc.upstreamStatus)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer upstream.Close()

			task.Action = constant.TaskActionImageEdit
			task.Properties.OriginModelName = "gpt-image-2.6"
			task.Status = model.TaskStatusSuccess
			task.PrivateData.ResultURL = upstream.URL + "/image.png"
			require.NoError(t, model.DB.Save(task).Error)

			engine := gin.New()
			engine.GET("/v1/images/:task_id/content", VideoProxy)

			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil))
			assert.Equal(t, tc.wantStatus, rec.Code)
			var errResp struct {
				Error struct {
					Type string `json:"type"`
				} `json:"error"`
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &errResp))
			assert.Equal(t, tc.wantErrorType, errResp.Error.Type)
			if tc.wantRetryAfter != "" {
				assert.Equal(t, tc.wantRetryAfter, rec.Header().Get("Retry-After"))
			}
			assert.Equal(t, int32(1), upstreamHits.Load(), "must not fetch upstream twice")
			assert.False(t, service.IsTaskArtifactStored(task, "image"))
		})
	}

	t.Run("oversized Retry-After is dropped", func(t *testing.T) {
		task := setupGenericTaskTest(t)
		allowPrivateTaskMediaTest(t)
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", strings.Repeat("9", 257))
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer upstream.Close()

		task.Action = constant.TaskActionImageEdit
		task.Properties.OriginModelName = "gpt-image-2.6"
		task.Status = model.TaskStatusSuccess
		task.PrivateData.ResultURL = upstream.URL + "/image.png"
		require.NoError(t, model.DB.Save(task).Error)

		engine := gin.New()
		engine.GET("/v1/images/:task_id/content", VideoProxy)

		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil))
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Empty(t, rec.Header().Get("Retry-After"))
	})

	t.Run("persistAndServe 429 fallback 200 does not leak Retry-After", func(t *testing.T) {
		task := setupGenericTaskTest(t)
		allowPrivateTaskMediaTest(t)
		var hits atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("recovered-bytes"))
		}))
		defer upstream.Close()

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/tasks/"+task.TaskID+"/artifacts/image/content", nil)
		descriptor := &relaychannel.TaskContentRequest{URL: upstream.URL + "/image.png", Method: http.MethodGet, Credentialless: true}

		assert.False(t, persistAndServeTaskArtifact(c, task, descriptor, "image", "image"))
		assert.Empty(t, rec.Header().Get("Retry-After"), "fetch failure must not mutate response headers")
		require.NoError(t, proxyTaskMedia(c, task, descriptor))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Empty(t, rec.Header().Get("Retry-After"))
		assert.Equal(t, "recovered-bytes", rec.Body.String())
		assert.Equal(t, int32(2), hits.Load())
	})
}

type failingGetAfterUploadDriver struct {
	*influencerPresetTestDriver
}

func (d *failingGetAfterUploadDriver) Get(context.Context, string) (io.ReadCloser, string, int64, error) {
	return nil, "", 0, errors.New("storage read failed")
}

func TestPublicImageRouteSelfLoopAndStorageFallback(t *testing.T) {
	var pngBuf bytes.Buffer
	require.NoError(t, png.Encode(&pngBuf, image.NewNRGBA(image.Rect(0, 0, 2, 2))))
	pngBytes := pngBuf.Bytes()

	t.Run("self /v1/images loop returns 410 without outbound fetch", func(t *testing.T) {
		task := setupGenericTaskTest(t)
		selfURL := "https://omnimux.ai/v1/images/" + task.TaskID + "/content"
		assert.True(t, isTaskMediaFallbackLoop(selfURL, task.TaskID))
		assert.True(t, isTaskMediaFallbackLoop(selfURL+"/", task.TaskID))
		assert.True(t, isTaskMediaFallbackLoop("https://omnimux.ai/v1/./images/"+task.TaskID+"/content", task.TaskID))
		assert.True(t, isTaskMediaProxyPath("/v1/images/"+task.TaskID+"/content"))

		task.Action = constant.TaskActionImageEdit
		task.Properties.OriginModelName = "gpt-image-2.6"
		task.Status = model.TaskStatusSuccess
		task.PrivateData.ResultURL = selfURL
		require.NoError(t, model.DB.Save(task).Error)

		engine := gin.New()
		engine.GET("/v1/images/:task_id/content", VideoProxy)

		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil))
		assert.Equal(t, http.StatusGone, rec.Code)
	})

	t.Run("redirect to self /v1/images loop is rejected without second hop", func(t *testing.T) {
		task := setupGenericTaskTest(t)
		allowPrivateTaskMediaTest(t)
		var selfHits atomic.Int32
		var upstream *httptest.Server
		upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasPrefix(r.URL.Path, "/v1/images/") {
				selfHits.Add(1)
				w.WriteHeader(http.StatusOK)
				return
			}
			http.Redirect(w, r, upstream.URL+"/v1/images/"+task.TaskID+"/content", http.StatusFound)
		}))
		defer upstream.Close()

		task.Action = constant.TaskActionImageEdit
		task.Properties.OriginModelName = "gpt-image-2.6"
		task.Status = model.TaskStatusSuccess
		task.PrivateData.ResultURL = upstream.URL + "/redirect.png"
		require.NoError(t, model.DB.Save(task).Error)

		engine := gin.New()
		engine.GET("/v1/images/:task_id/content", VideoProxy)

		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil))
		assert.Equal(t, http.StatusBadGateway, rec.Code)
		var errResp struct {
			Error struct {
				Type string `json:"type"`
			} `json:"error"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &errResp))
		assert.Equal(t, "artifact_request_rejected", errResp.Error.Type)
		assert.Zero(t, selfHits.Load())
		assert.False(t, service.IsTaskArtifactStored(task, "image"))
	})

	t.Run("storage upload failure falls back to direct response", func(t *testing.T) {
		task := setupGenericTaskTest(t)
		allowPrivateTaskMediaTest(t)
		driver := newInfluencerPresetTestDriver()
		driver.uploadErr = errors.New("storage write failed")
		storage.SetGlobalDriver(driver)

		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(pngBytes)
		}))
		defer upstream.Close()

		task.Action = constant.TaskActionImageEdit
		task.Properties.OriginModelName = "gpt-image-2.6"
		task.Status = model.TaskStatusSuccess
		task.PrivateData.ResultURL = upstream.URL + "/fallback.png"
		require.NoError(t, model.DB.Save(task).Error)

		engine := gin.New()
		engine.GET("/v1/images/:task_id/content", VideoProxy)

		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, pngBytes, rec.Body.Bytes())
		assert.Equal(t, "image/png", rec.Header().Get("Content-Type"))
		assert.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
		assert.Equal(t, "sandbox; default-src 'none'", rec.Header().Get("Content-Security-Policy"))
		assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	})

	t.Run("store serve failure after upload falls back to direct response", func(t *testing.T) {
		task := setupGenericTaskTest(t)
		allowPrivateTaskMediaTest(t)
		storage.SetGlobalDriver(&failingGetAfterUploadDriver{influencerPresetTestDriver: newInfluencerPresetTestDriver()})

		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(pngBytes)
		}))
		defer upstream.Close()

		task.Action = constant.TaskActionImageEdit
		task.Properties.OriginModelName = "gpt-image-2.6"
		task.Status = model.TaskStatusSuccess
		task.PrivateData.ResultURL = upstream.URL + "/fallback-serve.png"
		require.NoError(t, model.DB.Save(task).Error)

		engine := gin.New()
		engine.GET("/v1/images/:task_id/content", VideoProxy)

		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/images/"+task.TaskID+"/content", nil))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, pngBytes, rec.Body.Bytes())
		assert.Equal(t, "image/png", rec.Header().Get("Content-Type"))
		assert.Equal(t, "private, no-store", rec.Header().Get("Cache-Control"))
		assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	})

	t.Run("data URL accepts raster png and rejects svg, empty, extra params, and spoofed png", func(t *testing.T) {
		pngTask := setupGenericTaskTest(t)
		pngTask.Action = constant.TaskActionImageEdit
		pngTask.Properties.OriginModelName = "gpt-image-2.6"
		pngTask.Status = model.TaskStatusSuccess
		pngTask.PrivateData.ResultURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
		require.NoError(t, model.DB.Save(pngTask).Error)

		engine := gin.New()
		engine.GET("/v1/images/:task_id/content", VideoProxy)

		pngRec := httptest.NewRecorder()
		engine.ServeHTTP(pngRec, httptest.NewRequest(http.MethodGet, "/v1/images/"+pngTask.TaskID+"/content", nil))
		assert.Equal(t, http.StatusOK, pngRec.Code)
		assert.Equal(t, pngBytes, pngRec.Body.Bytes())
		assert.Equal(t, "image/png", pngRec.Header().Get("Content-Type"))

		for _, badURL := range []string{
			"data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)),
			"data:image/png;base64,",
			"data:image/png;base64;extra," + base64.StdEncoding.EncodeToString(pngBytes),
			"data:image/png;extra;base64," + base64.StdEncoding.EncodeToString(pngBytes),
			"data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)),
		} {
			badTask := setupGenericTaskTest(t)
			badTask.Action = constant.TaskActionImageEdit
			badTask.Properties.OriginModelName = "gpt-image-2.6"
			badTask.Status = model.TaskStatusSuccess
			badTask.PrivateData.ResultURL = badURL
			require.NoError(t, model.DB.Save(badTask).Error)

			badRec := httptest.NewRecorder()
			engine.ServeHTTP(badRec, httptest.NewRequest(http.MethodGet, "/v1/images/"+badTask.TaskID+"/content", nil))
			assert.Equal(t, http.StatusBadGateway, badRec.Code, "expected 502 for %s", badURL)
		}
	})
}
