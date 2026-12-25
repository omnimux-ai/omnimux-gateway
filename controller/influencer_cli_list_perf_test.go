package controller

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type countingInspectStorageDriver struct {
	*influencerCLIImageTestDriver
	headCalls atomic.Int32
	getCalls  atomic.Int32
}

func (d *countingInspectStorageDriver) Head(ctx context.Context, key string) (*storage.ObjectMetadata, error) {
	d.headCalls.Add(1)
	reader, ct, size, err := d.influencerCLIImageTestDriver.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	_ = reader.Close()
	return &storage.ObjectMetadata{ContentType: ct, Size: size}, nil
}

func (d *countingInspectStorageDriver) Get(ctx context.Context, key string) (io.ReadCloser, string, int64, error) {
	d.getCalls.Add(1)
	return d.influencerCLIImageTestDriver.Get(ctx, key)
}

func (d *countingInspectStorageDriver) totalProbeCalls() int32 {
	return d.headCalls.Load() + d.getCalls.Load()
}

func seedInfluencerImageTaskWithReceipt(
	t *testing.T,
	userID int,
	taskID string,
	requestID string,
	rawUpstreamURL string,
	inputMeta map[string]any,
	driver storage.StorageDriver,
	storedMime string,
) {
	t.Helper()
	inputBytes, err := json.Marshal(inputMeta)
	require.NoError(t, err)
	now := time.Now().Unix()
	task := &model.Task{
		TaskID:     taskID,
		UserId:     userID,
		Action:     ActionInfluencerSheet,
		Platform:   constant.TaskPlatform("openai"),
		Status:     model.TaskStatusSuccess,
		SubmitTime: now - 30,
		FinishTime: now - 10,
		FailReason: rawUpstreamURL,
		Properties: model.Properties{
			Input:           string(inputBytes),
			OriginModelName: "gpt-image-2.6",
		},
	}
	require.NoError(t, model.DB.Create(task).Error)
	if storedMime != "" {
		_, err = driver.Upload(context.Background(), "task-artifacts/"+taskID+"/image", []byte("img"), storedMime)
		require.NoError(t, err)
	}
	key := sha256.Sum256([]byte(requestID))
	receipt := &model.InfluencerGenerationRequest{
		UserID:            userID,
		RequestKey:        fmt.Sprintf("%x", key),
		RequestID:         requestID,
		PayloadHash:       "hash-" + requestID,
		TaskID:            taskID,
		CreatedAt:         now - 30,
		RecoveryExpiresAt: now + 3600,
	}
	require.NoError(t, model.DB.Create(receipt).Error)
}

func TestListInfluencerCLITasksSkipsArtifactStoreResolveAndBatchesReceipts(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	counting := &countingInspectStorageDriver{
		influencerCLIImageTestDriver: &influencerCLIImageTestDriver{
			influencerPresetTestDriver: newInfluencerPresetTestDriver(),
		},
	}
	storage.SetGlobalDriver(counting)

	seedInfluencerImageTaskWithReceipt(
		t, 41, "task_list_jpg", "req-list-jpg",
		"https://cdn.example/out/a.jpg?sig=1",
		map[string]any{"kind": "character", "mode": "text", "brief": "female portrait"},
		counting, "image/jpeg",
	)
	seedInfluencerImageTaskWithReceipt(
		t, 41, "task_list_webp", "req-list-webp",
		"https://cdn.example/out/b.webp",
		map[string]any{"kind": "character", "mode": "text", "brief": "female portrait"},
		counting, "image/webp",
	)
	seedInfluencerImageTaskWithReceipt(
		t, 41, "task_list_png", "req-list-png",
		"https://cdn.example/out/c",
		map[string]any{"kind": "character", "mode": "text", "brief": "female portrait"},
		counting, "image/avif",
	)
	now := time.Now().Unix()
	imgUpscaleInput, err := json.Marshal(map[string]any{"media_type": "image"})
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.Task{
		TaskID:     "task_list_img_upscale_b64",
		UserId:     41,
		Action:     ActionInfluencerUpscale,
		Platform:   constant.TaskPlatform("volcengine"),
		Status:     model.TaskStatusSuccess,
		SubmitTime: now - 25,
		FinishTime: now - 5,
		Properties: model.Properties{Input: string(imgUpscaleInput)},
	}).Error)
	_, err = counting.Upload(context.Background(), "task-artifacts/task_list_img_upscale_b64/image", []byte("img"), "image/png")
	require.NoError(t, err)
	imgUpscaleKey := sha256.Sum256([]byte("req-list-img-upscale"))
	require.NoError(t, model.DB.Create(&model.InfluencerGenerationRequest{
		UserID:            41,
		RequestKey:        fmt.Sprintf("%x", imgUpscaleKey),
		RequestID:         "req-list-img-upscale",
		PayloadHash:       "hash-req-list-img-upscale",
		TaskID:            "task_list_img_upscale_b64",
		CreatedAt:         now - 25,
		RecoveryExpiresAt: now + 3600,
	}).Error)

	vidUpscaleInput, err := json.Marshal(map[string]any{"media_type": "video"})
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.Task{
		TaskID:     "task_list_vid_upscale_empty",
		UserId:     41,
		Action:     ActionInfluencerUpscale,
		Platform:   constant.TaskPlatform("volcengine"),
		Status:     model.TaskStatusSuccess,
		SubmitTime: now - 20,
		FinishTime: now - 4,
		Properties: model.Properties{Input: string(vidUpscaleInput)},
	}).Error)
	vidUpscaleKey := sha256.Sum256([]byte("req-list-vid-upscale"))
	require.NoError(t, model.DB.Create(&model.InfluencerGenerationRequest{
		UserID:            41,
		RequestKey:        fmt.Sprintf("%x", vidUpscaleKey),
		RequestID:         "req-list-vid-upscale",
		PayloadHash:       "hash-req-list-vid-upscale",
		TaskID:            "task_list_vid_upscale_empty",
		CreatedAt:         now - 20,
		RecoveryExpiresAt: now + 3600,
	}).Error)

	// Listing /tasks must never invoke synchronous storage HEAD/GET probes.
	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks?page=1&page_size=30", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, int32(0), counting.totalProbeCalls(), "GET /tasks must not probe object store per item")

	data := resp["data"].(map[string]any)
	items := data["items"].([]any)
	require.Len(t, items, 5)

	byTask := map[string]map[string]any{}
	for _, raw := range items {
		item := raw.(map[string]any)
		byTask[item["task_id"].(string)] = item
	}
	assert.Equal(t, "req-list-jpg", byTask["task_list_jpg"]["request_id"])
	assert.Equal(t, "image/jpeg", byTask["task_list_jpg"]["artifacts"].([]any)[0].(map[string]any)["mime_type"])
	assert.Equal(t, "req-list-webp", byTask["task_list_webp"]["request_id"])
	assert.Equal(t, "image/webp", byTask["task_list_webp"]["artifacts"].([]any)[0].(map[string]any)["mime_type"])
	assert.Equal(t, "req-list-png", byTask["task_list_png"]["request_id"])
	assert.Equal(t, "image/png", byTask["task_list_png"]["artifacts"].([]any)[0].(map[string]any)["mime_type"])
	assert.Equal(t, "req-list-img-upscale", byTask["task_list_img_upscale_b64"]["request_id"])
	imgUpscaleArtifacts := byTask["task_list_img_upscale_b64"]["artifacts"].([]any)
	require.Len(t, imgUpscaleArtifacts, 1)
	assert.Equal(t, "image", imgUpscaleArtifacts[0].(map[string]any)["type"])
	assert.Equal(t, "req-list-vid-upscale", byTask["task_list_vid_upscale_empty"]["request_id"])
	assert.Empty(t, byTask["task_list_vid_upscale_empty"]["artifacts"].([]any))

	// Listing /characters must also avoid synchronous storage HEAD/GET probes and preserve receipts.
	recChars, respChars := influencerCLIAPIRequest(t, engine, http.MethodGet, "/characters?page=1&page_size=30", nil)
	require.Equal(t, http.StatusOK, recChars.Code, recChars.Body.String())
	assert.Equal(t, int32(0), counting.totalProbeCalls(), "GET /characters must not probe object store per item")
	charItems := respChars["data"].(map[string]any)["items"].([]any)
	require.Len(t, charItems, 3)
	charReqIDs := map[string]string{}
	for _, raw := range charItems {
		item := raw.(map[string]any)
		charReqIDs[item["task_id"].(string)] = item["request_id"].(string)
	}
	assert.Equal(t, map[string]string{
		"task_list_jpg":  "req-list-jpg",
		"task_list_webp": "req-list-webp",
		"task_list_png":  "req-list-png",
	}, charReqIDs)

	// Single-task read retains exact stored MIME probe behavior.
	recSingle, respSingle := influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks/task_list_png", nil)
	require.Equal(t, http.StatusOK, recSingle.Code, recSingle.Body.String())
	assert.GreaterOrEqual(t, counting.totalProbeCalls(), int32(1))
	singleArtifacts := respSingle["data"].(map[string]any)["artifacts"].([]any)
	require.Len(t, singleArtifacts, 1)
	assert.Equal(t, "image/avif", singleArtifacts[0].(map[string]any)["mime_type"])
}

func TestGetInfluencerCLICharacterBatchesChildReceipts(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	counting := &countingInspectStorageDriver{
		influencerCLIImageTestDriver: &influencerCLIImageTestDriver{
			influencerPresetTestDriver: newInfluencerPresetTestDriver(),
		},
	}
	storage.SetGlobalDriver(counting)

	seedInfluencerImageTaskWithReceipt(
		t, 41, "task_parent_char", "req-parent-char",
		"https://cdn.example/out/parent.jpg",
		map[string]any{"kind": "character", "mode": "text", "brief": "female portrait"},
		counting, "image/jpeg",
	)
	seedInfluencerImageTaskWithReceipt(
		t, 41, "task_child_mv_1", "req-child-mv-1",
		"https://cdn.example/out/mv1.webp",
		map[string]any{"kind": influencerTaskKindMultiView, "parent_task_id": "task_parent_char"},
		counting, "image/webp",
	)
	seedInfluencerImageTaskWithReceipt(
		t, 41, "task_child_mv_2", "req-child-mv-2",
		"https://cdn.example/out/mv2.png",
		map[string]any{"kind": influencerTaskKindMultiView, "parent_task_id": "task_parent_char"},
		counting, "image/png",
	)

	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/characters/task_parent_char", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, int32(1), counting.totalProbeCalls(), "GET /characters/:id must probe parent only once and never probe child multiviews")
	data := resp["data"].(map[string]any)
	multiviews := data["multiviews"].([]any)
	require.Len(t, multiviews, 2)

	gotReqIDs := map[string]string{}
	for _, raw := range multiviews {
		mv := raw.(map[string]any)
		gotReqIDs[mv["task_id"].(string)] = mv["request_id"].(string)
	}
	assert.Equal(t, map[string]string{
		"task_child_mv_1": "req-child-mv-1",
		"task_child_mv_2": "req-child-mv-2",
	}, gotReqIDs)
}

func TestListInfluencerCLITasksCanceledContextReturns408Not503(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/influencer/v1/tasks?page=1&page_size=30", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusRequestTimeout, rec.Code, rec.Body.String())
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "request_cancelled", body["code"])
}

func TestInferLegacyImageMimeType(t *testing.T) {
	cases := []struct {
		rawURL string
		want   string
	}{
		{"https://example.jpg?a=1", "image/png"},
		{"https://cdn.example/out/A.JPEG#frag", "image/jpeg"},
		{"https://cdn.example/out/pic.avif", "image/avif"},
		{"https://cdn.example/out/pic.webp?sig=1", "image/webp"},
		{"https://cdn.example/out/pic.gif", "image/gif"},
		{"", "image/png"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, inferLegacyImageMimeType(tc.rawURL), "rawURL=%q", tc.rawURL)
	}
}
