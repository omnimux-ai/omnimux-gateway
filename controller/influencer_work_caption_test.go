package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupInfluencerWorkCaptionAPI(t *testing.T) (*gin.Engine, int) {
	t.Helper()
	engine, token := setupInfluencerCLIAPI(t)
	t.Setenv("INFLUENCER_APP_CREATION_ENABLED", "true")
	previousSource, previousRewrite, previousConfigured := influencerWorkCaptionSource, influencerWorkCaptionRewrite, influencerWorkCaptionConfigured
	t.Cleanup(func() {
		influencerWorkCaptionSource, influencerWorkCaptionRewrite, influencerWorkCaptionConfigured = previousSource, previousRewrite, previousConfigured
	})
	influencerWorkCaptionConfigured = func() bool { return true }
	return engine, token.UserId
}

func seedInfluencerWorkCaptionTask(t *testing.T, taskID string, userID int, action string, status model.TaskStatus, input gin.H) {
	t.Helper()
	encoded, err := common.Marshal(input)
	require.NoError(t, err)
	task := model.Task{
		UserId:     userID,
		TaskID:     taskID,
		Action:     action,
		Status:     status,
		Properties: model.Properties{Input: string(encoded)},
	}
	require.NoError(t, model.DB.Create(&task).Error)
}

func TestInfluencerWorkCaptionClickReplayAndFailure(t *testing.T) {
	engine, owner := setupInfluencerWorkCaptionAPI(t)
	const taskID = "task_caption_from_template"
	const ref = "https://media.example/catalog/template.mp4"
	seedInfluencerWorkCaptionTask(t, taskID, owner, ActionInfluencerMotion, model.TaskStatusSuccess, gin.H{
		"video_url": "https://media.example/prepared.mp4", "video_reference_url": ref,
		"prompt": "render request instructions are not caption input",
	})
	loads, calls := 0, 0
	influencerWorkCaptionSource = func(_ context.Context, reference string) (string, error) {
		loads++
		assert.Equal(t, ref, reference)
		return "今天跳得很开心！", nil
	}
	influencerWorkCaptionRewrite = func(_ context.Context, source string) (string, error) {
		calls++
		assert.Equal(t, "今天跳得很开心！", source)
		switch calls {
		case 1:
			return "今天这段跳得真开心！", nil
		case 2, 3:
			return "", errors.New("sensitive provider response")
		default:
			return "今天跳舞真开心！", nil
		}
	}
	path := "/tasks/" + taskID + "/caption"

	w, response := influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks/"+taskID, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.NotContains(t, response["data"], "work_caption")
	assert.Equal(t, 0, calls)
	assert.Equal(t, 0, loads)

	w, response = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-first"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, gin.H{"caption": "今天这段跳得真开心！", "revision": float64(1)}, gin.H(response["data"].(map[string]any)))
	assert.Equal(t, 1, calls)

	w, response = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-reopen"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "今天这段跳得真开心！", response["data"].(map[string]any)["caption"])
	assert.Equal(t, 1, calls)
	assert.Equal(t, 1, loads)

	w, response = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-renew", "previous_revision": 1})
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Equal(t, "caption_generation_failed", response["code"])
	assert.NotContains(t, w.Body.String(), "sensitive")
	w, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-renew", "previous_revision": 1})
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	w, response = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-renew-b", "previous_revision": 1})
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	w, response = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-renew", "previous_revision": 1})
	require.Equal(t, http.StatusBadGateway, w.Code, w.Body.String())
	assert.Equal(t, "caption_generation_failed", response["code"])
	assert.Equal(t, 3, calls, "a delayed request must not invoke the model even after another failure")
	w, response = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-reopen-2"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "今天这段跳得真开心！", response["data"].(map[string]any)["caption"])

	w, response = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-try-again", "previous_revision": 1})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, gin.H{"caption": "今天跳舞真开心！", "revision": float64(2)}, gin.H(response["data"].(map[string]any)))
	w, response = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-renew", "previous_revision": 1})
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	assert.Equal(t, "caption_revision_conflict", response["code"])
	assert.Equal(t, 4, calls)
	assert.Equal(t, 1, loads, "replacements must use the original caption saved for this work")
}

func TestInfluencerWorkCaptionOnlyVerifiedTemplateSources(t *testing.T) {
	engine, owner := setupInfluencerWorkCaptionAPI(t)
	for _, tc := range []struct {
		id     string
		userID int
		action string
		status model.TaskStatus
	}{
		{"task_foreign_work", owner + 1, ActionInfluencerMotion, model.TaskStatusSuccess},
		{"task_pending_work", owner, ActionInfluencerMotion, model.TaskStatusInProgress},
		{"task_photo_work", owner, ActionInfluencerSheet, model.TaskStatusSuccess},
		{"task_missing_source", owner, ActionInfluencerMotion, model.TaskStatusSuccess},
		{"task_available_source", owner, ActionInfluencerMotion, model.TaskStatusSuccess},
		{"task_locked_missing", owner, ActionInfluencerMotion, model.TaskStatusSuccess},
		{"task_unverified_draft", owner, ActionInfluencerMotion, model.TaskStatusSuccess},
		{"task_source_error", owner, ActionInfluencerMotion, model.TaskStatusSuccess},
	} {
		seedInfluencerWorkCaptionTask(t, tc.id, tc.userID, tc.action, tc.status, gin.H{"video_url": "https://media.example/" + tc.id})
	}
	// A recorded no-source result cannot be superseded by a later catalog entry.
	require.NoError(t, model.DB.Model(&model.Task{}).Where("task_id = ?", "task_locked_missing").
		UpdateColumn("private_data", model.TaskPrivateData{WorkCaptionSource: &model.InfluencerWorkCaptionSource{}}).Error)
	require.NoError(t, model.DB.Model(&model.Task{}).Where("task_id = ?", "task_unverified_draft").
		UpdateColumn("private_data", model.TaskPrivateData{WorkCaption: &model.InfluencerWorkCaption{
			PastedSource: true, Source: "很少见的未校验输入", Caption: "以前保存的稿子", Revision: 1,
		}}).Error)

	const original = "看这一秒"
	loads, calls := 0, 0
	influencerWorkCaptionSource = func(_ context.Context, ref string) (string, error) {
		loads++
		switch ref {
		case "https://media.example/task_available_source", "https://media.example/task_locked_missing":
			return original, nil
		case "https://media.example/task_source_error":
			return "", errors.New("private storage lookup failed")
		default:
			return " \n ", nil
		}
	}
	influencerWorkCaptionRewrite = func(_ context.Context, source string) (string, error) {
		calls++
		assert.Equal(t, original, source)
		return "就看这一瞬间", nil
	}

	for _, tc := range []struct {
		taskID   string
		status   int
		eligible bool
	}{
		{"task_foreign_work", http.StatusNotFound, false},
		{"task_pending_work", http.StatusOK, false},
		{"task_photo_work", http.StatusOK, false},
		{"task_missing_source", http.StatusOK, false},
		{"task_available_source", http.StatusOK, true},
		{"task_locked_missing", http.StatusOK, false},
		{"task_unverified_draft", http.StatusOK, false},
		{"task_source_error", http.StatusServiceUnavailable, false},
	} {
		t.Run("check/"+tc.taskID, func(t *testing.T) {
			w, response := influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks/"+tc.taskID+"/caption", nil)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			if tc.status == http.StatusOK {
				assert.Equal(t, gin.H{"can_generate": tc.eligible}, gin.H(response["data"].(map[string]any)))
			}
			assert.NotContains(t, w.Body.String(), original)
			assert.NotContains(t, w.Body.String(), "以前保存的稿子")
			assert.NotContains(t, w.Body.String(), "private storage lookup failed")
			assert.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
		})
	}
	assert.Zero(t, calls, "availability never invokes the model")

	for _, tc := range []struct {
		taskID string
		input  gin.H
		status int
		code   string
	}{
		{"task_foreign_work", nil, http.StatusNotFound, "task_not_found"},
		{"task_pending_work", nil, http.StatusUnprocessableEntity, "caption_source_missing"},
		{"task_photo_work", nil, http.StatusUnprocessableEntity, "caption_source_missing"},
		{"task_missing_source", nil, http.StatusUnprocessableEntity, "caption_source_missing"},
		{"task_locked_missing", nil, http.StatusUnprocessableEntity, "caption_source_missing"},
		{"task_unverified_draft", nil, http.StatusUnprocessableEntity, "caption_source_missing"},
		{"task_source_error", nil, http.StatusServiceUnavailable, "caption_unavailable"},
		{"task_available_source", gin.H{"source_caption": "任意文本"}, http.StatusBadRequest, "invalid_request"},
		{"task_missing_source", gin.H{"source_caption": "任意文本"}, http.StatusBadRequest, "invalid_request"},
		{"task_missing_source", gin.H{"model": "arbitrary"}, http.StatusBadRequest, "invalid_request"},
	} {
		t.Run("generate/"+tc.taskID+"_"+tc.code, func(t *testing.T) {
			input := gin.H{"request_id": "caption-invalid"}
			for k, v := range tc.input {
				input[k] = v
			}
			w, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/tasks/"+tc.taskID+"/caption", input)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			assert.Equal(t, tc.code, response["code"])
			assert.NotContains(t, w.Body.String(), "以前保存的稿子")
			assert.NotContains(t, w.Body.String(), "private storage lookup failed")
		})
	}
	assert.Zero(t, calls)
	path := "/tasks/task_available_source/caption"

	influencerWorkCaptionConfigured = func() bool { return false }
	loadsBefore := loads
	w, response := influencerCLIAPIRequest(t, engine, http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, gin.H{"can_generate": false}, gin.H(response["data"].(map[string]any)))
	w, response = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-disabled"})
	require.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
	assert.Equal(t, "caption_unavailable", response["code"])
	assert.Equal(t, loadsBefore, loads)
	assert.Zero(t, calls)

	influencerWorkCaptionConfigured = func() bool { return true }
	w, response = influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-verified"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "就看这一瞬间", response["data"].(map[string]any)["caption"])
	loadsBefore = loads
	w, response = influencerCLIAPIRequest(t, engine, http.MethodGet, path, nil)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, gin.H{"can_generate": true}, gin.H(response["data"].(map[string]any)))
	assert.Equal(t, loadsBefore, loads, "a verified saved draft keeps the pinned source")
	assert.Equal(t, 1, calls)
}

func TestInfluencerWorkCaptionConcurrentClicksUseOneModelCall(t *testing.T) {
	engine, owner := setupInfluencerWorkCaptionAPI(t)
	const taskID = "task_caption_parallel"
	seedInfluencerWorkCaptionTask(t, taskID, owner, ActionInfluencerMotion, model.TaskStatusSuccess, gin.H{"video_url": "https://media.example/template.mp4"})
	influencerWorkCaptionSource = func(context.Context, string) (string, error) { return "今天一起跳舞", nil }

	var calls atomic.Int32
	started, release := make(chan struct{}, 1), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	influencerWorkCaptionRewrite = func(ctx context.Context, _ string) (string, error) {
		if calls.Add(1) == 1 {
			started <- struct{}{}
		}
		select {
		case <-release:
			return "今天和我一起跳舞吧", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	path := "/tasks/" + taskID + "/caption"
	firstRequest := httptest.NewRequest(http.MethodPost, "/api/influencer/v1"+path, strings.NewReader(`{"request_id":"caption-parallel-1"}`))
	firstRequest.Header.Set("Content-Type", "application/json")
	first := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		engine.ServeHTTP(first, firstRequest)
	}()
	defer func() { unblock(); <-done }()
	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatal("first request did not reach provider")
	}

	w, response := influencerCLIAPIRequest(t, engine, http.MethodPost, path, gin.H{"request_id": "caption-parallel-2"})
	require.Equal(t, http.StatusConflict, w.Code, w.Body.String())
	assert.Equal(t, "caption_in_progress", response["code"])
	unblock()
	<-done
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	assert.EqualValues(t, 1, calls.Load())
}

func TestInfluencerWorkCaptionVideoUpscaleUsesOnlyOwnedOriginalSource(t *testing.T) {
	engine, owner := setupInfluencerWorkCaptionAPI(t)
	const ref = "https://media.example/original"
	seedInfluencerWorkCaptionTask(t, "task_original", owner, ActionInfluencerMotion, model.TaskStatusSuccess, gin.H{"video_url": ref})
	seedInfluencerWorkCaptionTask(t, "task_foreign", owner+1, ActionInfluencerMotion, model.TaskStatusSuccess, gin.H{"video_url": ref})
	seedInfluencerWorkCaptionTask(t, "task_unfinished", owner, ActionInfluencerMotion, model.TaskStatusInProgress, gin.H{"video_url": ref})
	for _, tc := range []struct {
		id, parent, media string
	}{
		{"task_hd_parent", "task_original", "video"},
		{"task_hd_child", "task_hd_parent", "video"},
		{"task_hd_other_account", "task_foreign", "video"},
		{"task_hd_waiting_parent", "task_unfinished", "video"},
		{"task_hd_photo", "task_original", "image"},
		{"task_hd_photo_parent", "task_hd_photo", "video"},
		{"task_hd_cycle_a", "task_hd_cycle_b", "video"},
		{"task_hd_cycle_b", "task_hd_cycle_a", "video"},
	} {
		seedInfluencerWorkCaptionTask(t, tc.id, owner, ActionInfluencerUpscale, model.TaskStatusSuccess,
			gin.H{"media_type": tc.media, "source_task_id": tc.parent, "video_url": "https://media.example/not-the-original"})
	}
	deepest := "task_original"
	for hop := range influencerWorkCaptionMaxSourceHops + 1 {
		id := fmt.Sprintf("task_hd_depth_%d", hop+1)
		seedInfluencerWorkCaptionTask(t, id, owner, ActionInfluencerUpscale, model.TaskStatusSuccess,
			gin.H{"media_type": "video", "source_task_id": deepest})
		deepest = id
	}
	loads, calls := 0, 0
	influencerWorkCaptionSource = func(_ context.Context, url string) (string, error) {
		loads++
		assert.Equal(t, ref, url)
		return "一起练习这个动作", nil
	}
	influencerWorkCaptionRewrite = func(_ context.Context, source string) (string, error) {
		calls++
		assert.Equal(t, "一起练习这个动作", source)
		return fmt.Sprintf("一起学第 %d 招", calls), nil
	}

	for _, id := range []string{"task_hd_other_account", "task_hd_waiting_parent", "task_hd_photo", "task_hd_photo_parent", "task_hd_cycle_a", deepest} {
		w, reply := influencerCLIAPIRequest(t, engine, http.MethodPost, "/tasks/"+id+"/caption", gin.H{"request_id": "caption-hd-absent"})
		require.Equal(t, http.StatusUnprocessableEntity, w.Code, w.Body.String())
		assert.Equal(t, "caption_source_missing", reply["code"])
	}
	assert.Zero(t, loads)
	assert.Zero(t, calls)

	w, reply := influencerCLIAPIRequest(t, engine, http.MethodPost, "/tasks/task_original/caption", gin.H{"request_id": "caption-original"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "一起学第 1 招", reply["data"].(map[string]any)["caption"])
	w, reply = influencerCLIAPIRequest(t, engine, http.MethodPost, "/tasks/task_hd_child/caption", gin.H{"request_id": "caption-hd-first"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "一起学第 2 招", reply["data"].(map[string]any)["caption"])
	assert.Equal(t, float64(1), reply["data"].(map[string]any)["revision"])
	w, reply = influencerCLIAPIRequest(t, engine, http.MethodPost, "/tasks/task_hd_child/caption", gin.H{"request_id": "caption-hd-replace", "previous_revision": 1})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "一起学第 3 招", reply["data"].(map[string]any)["caption"])
	assert.Equal(t, float64(2), reply["data"].(map[string]any)["revision"])
	w, reply = influencerCLIAPIRequest(t, engine, http.MethodPost, "/tasks/task_original/caption", gin.H{"request_id": "caption-origin-reopen"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, "一起学第 1 招", reply["data"].(map[string]any)["caption"])
	assert.Equal(t, float64(1), reply["data"].(map[string]any)["revision"])
	assert.Equal(t, 2, loads, "replacement uses the pinned source for the requesting work")
	assert.Equal(t, 3, calls)
}
