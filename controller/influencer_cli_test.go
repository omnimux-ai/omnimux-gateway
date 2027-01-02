package controller

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/analytics"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/relay/channel/task/sora"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// Public literal storage keeps ownership and frozen-byte validation real while
// every read remains inside the in-memory fixture.
type influencerCLIImageTestDriver struct {
	*influencerPresetTestDriver
	publicOrigin string
}

func (d *influencerCLIImageTestDriver) GetPublicURL(key string) string {
	origin := d.publicOrigin
	if origin == "" {
		origin = "https://8.8.8.8"
	}
	return origin + "/" + strings.TrimPrefix(key, "/")
}

func (d *influencerCLIImageTestDriver) Upload(ctx context.Context, key string, data []byte, contentType string) (string, error) {
	if _, err := d.influencerPresetTestDriver.Upload(ctx, key, data, contentType); err != nil {
		return "", err
	}
	return d.GetPublicURL(key), nil
}

func createInfluencerCLIImageUpload(t *testing.T, userID int, key string, data []byte) string {
	t.Helper()
	driver := storage.GetStorageDriver()
	imageURL, err := driver.Upload(context.Background(), key, data, "image/png")
	require.NoError(t, err)
	require.NoError(t, model.CreateFile(&model.File{FileId: "file_" + strings.ReplaceAll(key, "/", "_"), UserId: userID, FileName: filepath.Base(key), StorageKey: key, UploadPath: filepath.Dir(key), FileUrl: imageURL, MimeType: "image/png", FileSize: int64(len(data)), ExpiresAt: time.Now().Add(time.Hour), Status: model.FileStatusActive}))
	return imageURL
}

func setupInfluencerCLIAPI(t *testing.T) (*gin.Engine, *model.UserAccessToken) {
	t.Helper()
	user := model.User{Id: 41, Username: "cli-owner", AffCode: "cli-owner", Status: common.UserStatusEnabled, Role: common.RoleCommonUser, Group: "default", Quota: 100000}
	return setupInfluencerCLIAPIWithOwner(t, &user)
}

func setupInfluencerCLIAPIWithOwner(t *testing.T, user *model.User) (*gin.Engine, *model.UserAccessToken) {
	t.Helper()
	db, dialect := openInfluencerCLITestDatabase(t, &model.Task{}, &model.InfluencerGenerationRequest{}, &model.InfluencerVideoReference{}, &model.User{}, &model.UserAccessToken{}, &model.Ability{}, &model.Channel{}, &model.SystemTask{}, &model.SystemTaskLock{}, &model.File{})
	previousDB, previousMain, previousLog := model.DB, common.MainDatabaseType(), common.LogDatabaseType()
	previousStorage := storage.GetStorageDriver()
	previousGroups, previousRatios := setting.UserUsableGroups2JSONString(), ratio_setting.GroupRatio2JSONString()
	previousAuto := setting.AutoGroups2JsonString()
	previousAddress, previousPublic, previousSecret := system_setting.ServerAddress, system_setting.TaskPublicAddress, common.CryptoSecret
	model.DB = db
	common.SetDatabaseTypes(dialect, dialect)
	storage.SetGlobalDriver(&influencerCLIImageTestDriver{influencerPresetTestDriver: newInfluencerPresetTestDriver()})
	system_setting.ServerAddress, system_setting.TaskPublicAddress, common.CryptoSecret = "https://gateway.example", "", "cli-controller-test-only"
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","gpt-image-2.5-sunburst-image":"anchor","gpt-image-2.5-sunburst-test":"image","seedance-2-5-480p-plus":"video","seedance-2-5-720p-plus":"video","seedance-2-5-1080p-plus":"video"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"gpt-image-2.5-sunburst-image":1,"gpt-image-2.5-sunburst-test":1,"seedance-2-5-480p-plus":1,"seedance-2-5-720p-plus":1,"seedance-2-5-1080p-plus":2}`))
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["gpt-image-2.5-sunburst-test","gpt-image-2.5-sunburst-image"]`))
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetDatabaseTypes(previousMain, previousLog)
		storage.SetGlobalDriver(previousStorage)
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(previousGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(previousRatios))
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(previousAuto))
		system_setting.ServerAddress, system_setting.TaskPublicAddress, common.CryptoSecret = previousAddress, previousPublic, previousSecret
	})
	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "true")
	require.NoError(t, db.Create(user).Error)
	token := &model.UserAccessToken{UserId: user.Id, TokenHash: "test-only-cli-token", ExpiresAt: time.Now().Add(time.Hour).Unix()}
	require.NoError(t, token.SetScopes([]string{"influencer_creation:read", "influencer_creation:write"}))
	require.NoError(t, db.Create(token).Error)
	channel := model.Channel{Id: 1, Name: "test-only", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: influencerImageModel, Group: "gpt-image-2.5-sunburst-test", OtherSettings: `{"image_task_contract":{"protocol":"openai_multipart","modes":["text"],"sizes":["1024x576"]}}`}
	require.NoError(t, db.Create(&channel).Error)
	for _, binding := range []model.Ability{
		{Group: channel.Group, Model: influencerImageModel, ChannelId: channel.Id, Enabled: true},
		{Group: influencerMotionGroups["480p"], Model: influencerMotionModel, ChannelId: channel.Id, Enabled: true},
		{Group: influencerMotionGroups["720p"], Model: influencerMotionModel, ChannelId: channel.Id, Enabled: true},
		{Group: influencerMotionGroups["1080p"], Model: influencerMotionModel, ChannelId: channel.Id, Enabled: true},
	} {
		require.NoError(t, db.Create(&binding).Error)
	}
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/influencer/v1", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", user.Group)
		user.ToBaseUser().WriteContext(c)
		c.Set("use_access_token", true)
		c.Set("access_token_id", token.Id)
		c.Set("access_token_scopes", []string{"influencer_creation:read", "influencer_creation:write"})
	})
	RegisterInfluencerCLIRoutes(group)
	return engine, token
}

func influencerCLIAPIRequest(t *testing.T, engine *gin.Engine, method, path string, input any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	return influencerCreationAPIRequest(t, engine, method, "/api/influencer/v1"+path, input)
}

func influencerCreationAPIRequest(t *testing.T, engine *gin.Engine, method, path string, input any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	body, err := common.Marshal(input)
	require.NoError(t, err)
	request := httptest.NewRequest(method, path, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if strings.HasPrefix(path, "/api/influencer/v1/") {
		request.Header.Set("X-Omnimux-Group", "caller-cannot-choose")
	}
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, request)
	var response map[string]any
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response), recorder.Body.String())
	return recorder, response
}

func TestInfluencerCLIAcceptanceReplaySurvivesSwitchAndExpiredMaterial(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	input := gin.H{"request_id": "character-replay-1", "brief": "person in a red shirt"}
	recorder, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", input)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	data := response["data"].(map[string]any)
	taskID := data["task_id"].(string)
	assert.Equal(t, "waiting", data["status"])
	assert.Equal(t, "pending", data["artifact_status"])
	assert.Equal(t, "character-replay-1", data["request_id"])
	assert.Empty(t, data["artifacts"])
	assert.NotContains(t, data, "credits")
	var accepted model.Task
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&accepted).Error)
	assert.Equal(t, influencerImageGroup, accepted.Group)
	assert.Equal(t, influencerImageModel, accepted.Properties.OriginModelName)
	require.NotNil(t, accepted.PrivateData.GenerationQueue.ImageInputs)
	assert.Equal(t, "text", accepted.PrivateData.GenerationQueue.ImageInputs.Mode)
	assert.NotContains(t, string(accepted.PrivateData.GenerationQueue.Body), "caller-cannot-choose")
	assert.NotContains(t, string(accepted.PrivateData.GenerationQueue.Body), "Authorization")
	require.NotNil(t, accepted.PrivateData.GenerationQueue.Routing)
	// A pre-policy receipt must retain its original pinned route on replay,
	// rather than inheriting the newly prepared native policy.
	accepted.Group = "gpt-image-2.5-legacy"
	accepted.PrivateData.GenerationQueue.Routing = nil
	require.NoError(t, accepted.Update())

	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "false")
	// Replay needs no current route, expired URLs or new scanner task.
	require.NoError(t, model.DB.Model(&model.Ability{}).Where("channel_id = ?", 1).Update("enabled", false).Error)
	recorder, response = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", input)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, taskID, response["data"].(map[string]any)["task_id"])
	assert.Equal(t, true, response["data"].(map[string]any)["replayed"])
	var legacy model.Task
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&legacy).Error)
	assert.Equal(t, "gpt-image-2.5-legacy", legacy.Group)
	assert.Nil(t, legacy.PrivateData.GenerationQueue.Routing)
	input["brief"] = "different person"
	recorder, response = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", input)
	assert.Equal(t, http.StatusConflict, recorder.Code)
	assert.Equal(t, "creation_request_conflict", response["code"])
	input["request_id"] = "character-new-2"
	recorder, response = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", input)
	assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	assert.Equal(t, "influencer_creation_disabled", response["code"])
	recorder, response = influencerCLIAPIRequest(t, engine, http.MethodGet, "/requests/character-replay-1", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, taskID, response["data"].(map[string]any)["task_id"])
	var count int64
	require.NoError(t, model.DB.Model(&model.Task{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestInfluencerCLIReceiptRecoveryAndAuthorizationBarrier(t *testing.T) {
	engine, token := setupInfluencerCLIAPI(t)
	// The guard sees an authenticated request, while the durable barrier sees a revoked token.
	require.NoError(t, model.DB.Delete(token).Error)
	recorder, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{"request_id": "revoked-creation", "brief": "a person"})
	assert.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
	assert.Equal(t, "influencer_creation_scope_denied", response["code"])
	var count int64
	require.NoError(t, model.DB.Model(&model.Task{}).Count(&count).Error)
	assert.Zero(t, count)
	recorder, response = influencerCLIAPIRequest(t, engine, http.MethodGet, "/requests/never-accepted", nil)
	assert.Equal(t, http.StatusNotFound, recorder.Code)
	assert.Equal(t, "creation_request_not_found", response["code"])
}

func TestInfluencerCLIHistoryRemainsOwnedFilteredAndArtifactHonest(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	for _, task := range []*model.Task{
		{TaskID: "main-old", UserId: 41, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess, Properties: model.Properties{Input: `{"tier":"normal","brief":"owner"}`, OriginModelName: "gpt-image-2.5"}, PrivateData: model.TaskPrivateData{ResultURL: "https://upstream-secret.example/result.png"}},
		{TaskID: "child-new", UserId: 41, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess, Properties: model.Properties{Input: `{"kind":"multiview","parent_task_id":"main-old","tier":"normal","brief":"owner"}`, OriginModelName: "gpt-image-2.5"}, PrivateData: model.TaskPrivateData{ResultURL: "https://upstream-secret.example/child.png"}},
		{TaskID: "foreign-main", UserId: 99, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess, Properties: model.Properties{Input: `{"tier":"cats","selection":{}}`, OriginModelName: "gpt-image-2.5"}, PrivateData: model.TaskPrivateData{ResultURL: "https://private-owner.example/cat.png"}},
		{TaskID: "other-business", UserId: 41, Action: "unrelated", Status: model.TaskStatusSuccess},
		{TaskID: "no-artifact", UserId: 41, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess, Properties: model.Properties{Input: `{"tier":"cats","selection":{}}`, OriginModelName: "gpt-image-2.5"}},
		{TaskID: "failed-unknown-refund", UserId: 41, Action: ActionInfluencerMotion, Status: model.TaskStatusFailure, Quota: 5000, FailReason: "private upstream https://secret.example/failed", Properties: model.Properties{Input: `{"kind":"motion","prepared_video_url":"https://secret.example/frozen","prepared_video_sha256":"private"}`}},
	} {
		require.NoError(t, model.DB.Create(task).Error)
	}
	recorder, response := influencerCLIAPIRequest(t, engine, http.MethodGet, "/characters?page=1&page_size=1", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	data := response["data"].(map[string]any)
	assert.Equal(t, float64(1), data["total"])
	items := data["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, "main-old", items[0].(map[string]any)["task_id"])
	assert.NotContains(t, recorder.Body.String(), "upstream-secret")
	assert.NotContains(t, recorder.Body.String(), "foreign-main")
	recorder, response = influencerCLIAPIRequest(t, engine, http.MethodGet, "/characters/main-old", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Len(t, response["data"].(map[string]any)["multiviews"], 1)
	for _, id := range []string{"foreign-main", "other-business"} {
		recorder, _ = influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks/"+id, nil)
		assert.Equal(t, http.StatusNotFound, recorder.Code)
	}
	recorder, response = influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks/no-artifact", nil)
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "succeeded", response["data"].(map[string]any)["status"])
	assert.Equal(t, "unavailable", response["data"].(map[string]any)["artifact_status"])
	recorder, response = influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks/failed-unknown-refund", nil)
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "reconciling", response["data"].(map[string]any)["quota_status"])
	assert.NotContains(t, recorder.Body.String(), "secret.example")
	assert.NotContains(t, recorder.Body.String(), "prepared_video")
	assert.NotContains(t, recorder.Body.String(), "refunded")
}

func TestInfluencerCLIVideoUsesOneInspectionAndPreservesOrderedMaterials(t *testing.T) {
	for _, mode := range []string{"motion", "replace"} {
		t.Run(mode, func(t *testing.T) {
			aspectRatio := "9:16"
			if mode == "replace" {
				aspectRatio = "16:9"
			}
			engine, _ := setupInfluencerCLIAPI(t)
			previous := service.InfluencerVideoInspector
			defer func() { service.InfluencerVideoInspector = previous }()
			var inspected atomic.Int32
			service.InfluencerVideoInspector = func(_ context.Context, _ string, owner int, _ func(string) bool) (service.PreparedInfluencerVideo, error) {
				inspected.Add(1)
				assert.Equal(t, 41, owner)
				return service.PreparedInfluencerVideo{Metadata: service.InfluencerVideoMetadata{Duration: 5.2, Width: 1280, Height: 720, FrameRate: 30, VideoCodec: "h264", AudioCodec: "aac", Container: "mp4"}, URL: motionTestFrozenVideo, SHA256: "accepted-video-bytes"}, nil
			}
			character := model.Task{TaskID: "cat-main", UserId: 41, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess, Properties: model.Properties{Input: `{"tier":"cats","selection":{}}`, OriginModelName: "gpt-image-2.5"}, PrivateData: model.TaskPrivateData{ResultURL: "https://upstream.example/cat.png"}}
			require.NoError(t, model.DB.Create(&character).Error)
			input := gin.H{"mode": mode, "request_id": "video-ordered-1", "character_task_id": character.TaskID, "image_urls": []string{motionTestImage, "https://files.omnimux.ai/images/outfit.png"}, "video_url": motionTestVideo, "aspect_ratio": aspectRatio}
			recorder, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", input)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
			taskID := response["data"].(map[string]any)["task_id"].(string)
			var task model.Task
			require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&task).Error)
			var out, meta map[string]any
			require.NoError(t, common.Unmarshal(task.PrivateData.GenerationQueue.Body, &out))
			require.NoError(t, common.UnmarshalJsonStr(task.Properties.Input, &meta))
			assert.Equal(t, int32(1), inspected.Load())
			assert.Equal(t, "5", out["seconds"])
			assert.Equal(t, "720p", out["resolution"])
			assert.Equal(t, aspectRatio, out["aspect_ratio"])
			assert.NotContains(t, out, "generate_audio")
			if mode == "replace" {
				assert.Contains(t, out["prompt"], "自主确定合理的替换目标与范围")
				assert.Contains(t, out["prompt"], "完整实现替换，消除与参考目标冲突的原有特征")
				assert.Contains(t, out["prompt"], "只修改完成替换所必需的部分，其余画面与原音沿用原片")
				assert.Contains(t, out["prompt"], "允许自然融合所需的透视、遮挡、接触、光影和运动响应调整")
				assert.Contains(t, out["prompt"], "仅用于身份替换时采用其已核实身份：拟人猫身份")
				assert.Contains(t, out["prompt"], "局部引用仅作用对应部分。用户补充的明确意图优先。")
				for _, specific := range []string{"服饰", "衣物", "物品", "袖长", "类别", "同类"} {
					assert.NotContains(t, out["prompt"], specific)
				}
				assert.NotContains(t, out["prompt"], "用户补充：")
				assert.NotContains(t, out["prompt"], "PRIORITY:")
			} else {
				assert.Contains(t, out["prompt"], "anthropomorphic cat")
			}
			images := out["images"].([]any)
			require.Len(t, images, 3)
			assert.Contains(t, images[0], "/v1/tasks/cat-main/artifacts/image/content?access=")
			assert.Equal(t, motionTestImage, images[1])
			assert.Equal(t, "https://files.omnimux.ai/images/outfit.png", images[2])
			assert.Equal(t, []any{motionTestFrozenVideo}, out["video_urls"])
			assert.NotContains(t, out, "duration")
			assert.NotContains(t, out, "image_urls")
			assert.NotContains(t, out, "videos")
			assert.NotContains(t, out, "audios", "no separate audio reference is submitted")
			assert.NotContains(t, meta, "audio_extracted")
			if mode == "replace" {
				assert.Contains(t, out["prompt"], "声音与参考视频1保持一致：保留视频1原音及其与画面的同步，不新增、不替换、不重写任何声音。")
			} else {
				assert.Contains(t, out["prompt"], influencerMotionAudioRule, "the prompt carries the audio-consistency instruction")
			}
			assert.Equal(t, "cat", meta["subject_character_type"])
			assert.Equal(t, "cat-main", meta["source_task_id"])
			// Accepted replay bypasses all material inspection and route work.
			recorder, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", input)
			assert.Equal(t, http.StatusOK, recorder.Code)
			assert.Equal(t, int32(1), inspected.Load())
		})
	}
}

func TestInfluencerCLIVideoFramingDefaultsAndRejections(t *testing.T) {
	for _, test := range []struct {
		name, mode, resolution, explicit, want string
		width, height, status                  int
	}{
		{"motion follows source", "motion", "720p", "", "16:9", 1280, 720, 200},
		{"motion defaults portrait for arbitrary source", "motion", "720p", "", "9:16", 1200, 960, 200},
		{"motion supports 1x1", "motion", "720p", "", "1:1", 1000, 1000, 200},
		{"motion supports 4x3", "motion", "720p", "4:3", "4:3", 1280, 960, 200},
		{"motion supports 21x9", "motion", "720p", "21:9", "21:9", 2520, 1080, 200},
		{"replace follows source", "replace", "720p", "", "16:9", 1280, 720, 200},
		{"replace rejects conflicting ratio", "replace", "720p", "9:16", "", 1280, 720, 400},
		{"replace rejects unsupported source", "replace", "720p", "", "", 1200, 960, 400},
		{"480p accepts 3x4", "motion", "480p", "3:4", "3:4", 960, 1280, 200},
		{"720p accepts 3x4", "motion", "720p", "3:4", "3:4", 960, 1280, 200},
		{"1080p accepts 3x4", "motion", "1080p", "3:4", "3:4", 960, 1280, 200},
		{"360p rejected", "motion", "360p", "", "", 1280, 720, 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine, _ := setupInfluencerCLIAPI(t)
			previous := service.InfluencerVideoInspector
			defer func() { service.InfluencerVideoInspector = previous }()
			service.InfluencerVideoInspector = func(context.Context, string, int, func(string) bool) (service.PreparedInfluencerVideo, error) {
				return service.PreparedInfluencerVideo{Metadata: service.InfluencerVideoMetadata{Duration: 5, Width: test.width, Height: test.height, FrameRate: 24, VideoCodec: "h264", Container: "mp4"}, URL: motionTestFrozenVideo}, nil
			}
			input := gin.H{"request_id": "video-ratio-1", "mode": test.mode, "resolution": test.resolution, "image_urls": []string{motionTestImage}, "video_url": motionTestVideo}
			if test.explicit != "" {
				input["aspect_ratio"] = test.explicit
			}
			recorder, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", input)
			require.Equal(t, test.status, recorder.Code, recorder.Body.String())
			var count int64
			require.NoError(t, model.DB.Model(&model.Task{}).Count(&count).Error)
			if test.status != 200 {
				assert.Zero(t, count, "invalid media never reaches durable generation or billing")
				return
			}
			assert.Equal(t, int64(1), count)
			assert.Equal(t, test.want, response["data"].(map[string]any)["input"].(map[string]any)["aspect_ratio"])
		})
	}
}

func TestInfluencerCLIVideoRejectsShortReferencesBeforeAcceptance(t *testing.T) {
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	media := make(map[int][]byte)
	for _, seconds := range []int{2, 4} {
		path := filepath.Join(t.TempDir(), "reference.mp4")
		output, err := exec.Command("ffmpeg", "-nostdin", "-v", "error", "-f", "lavfi", "-i", "color=c=black:s=720x1280:r=24", "-t", fmt.Sprint(seconds), "-an", "-c:v", "libx264", "-threads", "1", path).CombinedOutput()
		require.NoError(t, err, string(output))
		media[seconds], err = os.ReadFile(path)
		require.NoError(t, err)
	}
	for _, test := range []struct {
		name                string
		mediaSeconds        int
		probedDuration      float64
		probedVideoDuration float64
		status              int
	}{
		{"two seconds", 2, 0, 0, http.StatusBadRequest},
		{"fraction below four seconds", 4, 3.999, 3.999, http.StatusBadRequest},
		{"short visual track inside four seconds", 4, 0, 2, http.StatusBadRequest},
		{"four seconds", 4, 0, 0, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine, _ := setupInfluencerCLIAPI(t)
			require.NoError(t, model.DB.AutoMigrate(&model.File{}, &model.Log{}))
			t.Cleanup(func() { require.NoError(t, model.DB.Migrator().DropTable(&model.File{}, &model.Log{})) })
			previousLogDB := model.LOG_DB
			model.LOG_DB = model.DB
			t.Cleanup(func() { model.LOG_DB = previousLogDB })
			settings := system_setting.GetFetchSetting()
			previousSettings := *settings
			settings.EnableSSRFProtection = false
			t.Cleanup(func() { *settings = previousSettings })
			driver := storage.GetStorageDriver().(*influencerCLIImageTestDriver)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(media[test.mediaSeconds])
			}))
			t.Cleanup(server.Close)
			previousInspector := service.InfluencerVideoInspector
			t.Cleanup(func() { service.InfluencerVideoInspector = previousInspector })
			var inspections int
			service.InfluencerVideoInspector = func(ctx context.Context, _ string, owner int, valid func(string) bool) (service.PreparedInfluencerVideo, error) {
				inspections++
				prepared, err := previousInspector(ctx, server.URL, owner, valid)
				require.NoError(t, err)
				require.Len(t, driver.objects, 1, "execute actual freezing before checking the CLI-only duration policy")
				if test.probedDuration != 0 {
					// Exercise the exact fractional metadata boundary independently
					// of the generated fixture's frame-duration quantization.
					prepared.Metadata.Duration = test.probedDuration
				}
				if test.probedVideoDuration != 0 {
					prepared.Metadata.VideoDuration = test.probedVideoDuration
				}
				return prepared, nil
			}
			recorder, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{"request_id": "video-duration-guard-1", "image_urls": []string{motionTestImage}, "video_url": motionTestVideo})
			require.Equal(t, test.status, recorder.Code, recorder.Body.String())
			assert.Equal(t, 1, inspections, "the CLI must inspect each reference only once")
			var user model.User
			require.NoError(t, model.DB.First(&user, 41).Error)
			assert.Equal(t, 100000, user.Quota, "acceptance and rejection must not charge before queue execution")
			var logs int64
			require.NoError(t, model.LOG_DB.Model(&model.Log{}).Count(&logs).Error)
			assert.Zero(t, logs)
			if test.status == http.StatusBadRequest {
				assert.Equal(t, "reference_video_invalid", response["code"])
				for _, record := range []any{&model.Task{}, &model.InfluencerGenerationRequest{}, &model.File{}, &model.SystemTask{}} {
					var count int64
					require.NoError(t, model.DB.Model(record).Count(&count).Error)
					assert.Zero(t, count, "short references must leave no generation, receipt, frozen file or scanner task")
				}
				assert.Empty(t, driver.objects)
				assert.Len(t, driver.deleted, 1, "rejected frozen media must be discarded")
				return
			}
			var task model.Task
			require.NoError(t, model.DB.First(&task).Error)
			assert.Equal(t, model.TaskStatusWaiting, task.Status)
			assert.Zero(t, task.Quota)
			var out map[string]any
			require.NoError(t, common.Unmarshal(task.PrivateData.GenerationQueue.Body, &out))
			// A 4s source clip is rendered/billed at the 5s Seedance 2.5 output floor.
			assert.Equal(t, "5", out["seconds"])
			assert.NotContains(t, out, "duration")
			assert.Len(t, driver.objects, 1, "accepted tasks retain their frozen reference")
			assert.Empty(t, driver.deleted)
		})
	}
}

func TestInfluencerCLIRejectsConsumerRoutingAndInvalidInput(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	for index, input := range []gin.H{
		{"request_id": "valid-id-123", "model": "caller-model", "brief": "person"},
		{"request_id": "valid-id-123", "group": "caller-group", "brief": "person"},
		{"request_id": "short", "brief": "person"},
		{"request_id": "valid-id-123", "tier": "unsupported", "brief": "person"},
		{"request_id": "valid-id-123", "selection": map[string][]string{"missing": {"missing"}}},
		{"request_id": "valid-id-123", "brief": strings.Repeat("a", 4001)},
	} {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			recorder, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", input)
			assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		})
	}
	recorder, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{"request_id": "video-invalid-duration", "duration_sec": 5})
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	var count int64
	require.NoError(t, model.DB.Model(&model.Task{}).Count(&count).Error)
	assert.Zero(t, count)
}

func TestInfluencerCLIReferenceRejectsUnownedAndExpiredManagedMaterialBeforeAcceptance(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	data := influencerPresetTestPNG(t, 16, 9)
	foreign := createInfluencerCLIImageUpload(t, 99, "uploads/foreign.png", data)
	expired := createInfluencerCLIImageUpload(t, 41, "uploads/expired.png", data)
	require.NoError(t, model.DB.Model(&model.File{}).Where("file_url = ?", expired).Update("expires_at", time.Now().Add(-time.Minute)).Error)
	for index, imageURL := range []string{"https://8.8.8.8/unowned.png", foreign, expired} {
		recorder, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{"request_id": fmt.Sprintf("invalid-reference-%d", index), "image_url": imageURL})
		assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		assert.Equal(t, "invalid_reference_image", response["code"])
	}
	var tasks, receipts, frozen int64
	require.NoError(t, model.DB.Model(&model.Task{}).Count(&tasks).Error)
	require.NoError(t, model.DB.Model(&model.InfluencerGenerationRequest{}).Count(&receipts).Error)
	require.NoError(t, model.DB.Model(&model.File{}).Where("upload_path = ?", "influencer-image/frozen").Count(&frozen).Error)
	assert.Zero(t, tasks)
	assert.Zero(t, receipts)
	assert.Zero(t, frozen)
	var owner model.User
	require.NoError(t, model.DB.First(&owner, 41).Error)
	assert.Equal(t, 100000, owner.Quota)
}

func TestInfluencerCLIReferenceFreezesExternalPublicImageWithoutClaimingSourceOwnership(t *testing.T) {
	engine, _, _ := setupInfluencerCLINativeRoutes(t)
	const sourceURL = "https://8.8.4.4/external-reference.png"
	data := influencerPresetTestPNG(t, 16, 9)
	oldClient := influencerReferenceHTTPClient
	var reads int
	influencerReferenceHTTPClient = &http.Client{Transport: referenceControllerFetchFunc(func(request *http.Request) (*http.Response, error) {
		reads++
		assert.Equal(t, sourceURL, request.URL.String())
		assert.Empty(t, request.Header.Get("Authorization"))
		assert.Empty(t, request.Header.Get("Cookie"))
		return (influencerImageTransport{data}).RoundTrip(request)
	})}
	t.Cleanup(func() { influencerReferenceHTTPClient = oldClient })
	started := time.Now()
	recorder, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{"request_id": "public-reference-character", "image_url": sourceURL})
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, 1, reads, "the validated original bytes are frozen after one bounded fetch")
	var task model.Task
	require.NoError(t, model.DB.Where("task_id = ?", response["data"].(map[string]any)["task_id"]).First(&task).Error)
	require.NotNil(t, task.PrivateData.GenerationQueue.ImageInputs)
	inputs := task.PrivateData.GenerationQueue.ImageInputs
	assert.Equal(t, "reference", inputs.Mode)
	require.NotNil(t, inputs.Source)
	assert.NotEqual(t, sourceURL, inputs.Source.URL)
	assert.Equal(t, 16, inputs.Source.Width)
	assert.Equal(t, 9, inputs.Source.Height)
	assert.Greater(t, inputs.Source.ExpiresAt, started.Unix())
	assert.LessOrEqual(t, inputs.Source.ExpiresAt, started.Add(model.DefaultFileExpireDuration+time.Minute).Unix())
	frozen, err := service.ReadInfluencerFrozenImage(context.Background(), 41, *inputs.Source)
	require.NoError(t, err)
	assert.Equal(t, data, frozen)
	var files []model.File
	require.NoError(t, model.DB.Find(&files).Error)
	require.Len(t, files, 1)
	assert.Equal(t, 41, files[0].UserId, "only the new frozen copy belongs to this caller")
	assert.Equal(t, inputs.Source.URL, files[0].FileUrl)
	assert.NotEqual(t, sourceURL, files[0].FileUrl, "freezing a public image does not create an ownership record for the external URL")
	assert.Zero(t, task.Quota)
	var owner model.User
	require.NoError(t, model.DB.First(&owner, 41).Error)
	assert.Equal(t, 100000, owner.Quota)
}

func TestInfluencerCLIEditedImagesDoNotBecomeOriginalCharacters(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	for _, mode := range []string{"edit", "masked_edit"} {
		metadata, err := common.Marshal(gin.H{"image_mode": mode, "tier": "normal", "edit_instruction": "change the background"})
		require.NoError(t, err)
		task := model.Task{TaskID: "edited-" + mode, UserId: 41, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess, Properties: model.Properties{Input: string(metadata), OriginModelName: influencerImageModel}, PrivateData: model.TaskPrivateData{ResultURL: "https://8.8.8.8/edited.png"}}
		require.NoError(t, model.DB.Create(&task).Error)
		recorder, response := influencerCLIAPIRequest(t, engine, http.MethodGet, "/characters/"+task.TaskID, nil)
		assert.Equal(t, http.StatusNotFound, recorder.Code)
		assert.Equal(t, "character_not_found", response["code"])
		recorder, response = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters/"+task.TaskID+"/multiview", gin.H{"request_id": "not-a-character-" + mode})
		assert.Equal(t, http.StatusBadRequest, recorder.Code)
		assert.Equal(t, "invalid_parent_character", response["code"])
	}
	recorder, response := influencerCLIAPIRequest(t, engine, http.MethodGet, "/characters", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, float64(0), response["data"].(map[string]any)["total"])
}

func TestInfluencerCLIMultiViewUsesParentArtifactAndPreservesRelation(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	// A public literal avoids DNS/network in the real reference-image validator.
	system_setting.ServerAddress = "https://8.8.8.8"
	previousClient := influencerReferenceHTTPClient
	influencerReferenceHTTPClient = &http.Client{Transport: influencerImageTransport{influencerPresetTestPNG(t, 16, 9)}}
	t.Cleanup(func() { influencerReferenceHTTPClient = previousClient })
	ratios := ratio_setting.GetGroupRatioCopy()
	ratios[influencerImageGroup] = 0.5
	encodedRatios, err := common.Marshal(ratios)
	require.NoError(t, err)
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(string(encodedRatios)))
	channel := model.Channel{Id: 2, Name: "reference-only", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: influencerImageModel, Group: influencerImageGroup, OtherSettings: `{"image_task_contract":{"protocol":"openai_multipart","modes":["reference"],"sizes":["1024x576"]}}`}
	require.NoError(t, model.DB.Create(&channel).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: influencerImageGroup, Model: influencerImageModel, ChannelId: channel.Id, Enabled: true}).Error)
	parent := model.Task{TaskID: "parent-original", UserId: 41, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess, Properties: model.Properties{Input: `{"tier":"dogs","selection":{},"brief":"red coat"}`, OriginModelName: "gpt-image-2.5"}, PrivateData: model.TaskPrivateData{ResultURL: "https://upstream.example/dog.png"}}
	require.NoError(t, model.DB.Create(&parent).Error)
	recorder, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters/parent-original/multiview", gin.H{"request_id": "multiview-once-1"})
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	data := response["data"].(map[string]any)
	assert.Equal(t, "multiview", data["kind"])
	assert.Equal(t, parent.TaskID, data["parent_task_id"])
	var child model.Task
	require.NoError(t, model.DB.Where("task_id = ?", data["task_id"]).First(&child).Error)
	assert.Equal(t, influencerImageGroup, child.Group)
	assert.Equal(t, "/pg/images/edits", child.PrivateData.GenerationQueue.Path)
	assert.Contains(t, child.PrivateData.GenerationQueue.ReferencePreflight, "/influencer-image/frozen/")
	require.NotNil(t, child.PrivateData.GenerationQueue.ImageInputs)
	require.NotNil(t, child.PrivateData.GenerationQueue.ImageInputs.Source)
	assert.Equal(t, "reference", child.PrivateData.GenerationQueue.ImageInputs.Mode)
	var out map[string]any
	require.NoError(t, common.Unmarshal(child.PrivateData.GenerationQueue.Body, &out))
	assert.Equal(t, influencerImagePixels, out["size"])
	assert.Equal(t, influencerImageModel, out["model"])
	assert.Equal(t, "reference", out["image_mode"])
	assert.Equal(t, child.PrivateData.GenerationQueue.ImageInputs.Source.URL, out["image"])
	assert.Contains(t, strings.ToLower(out["prompt"].(string)), "dog")
	// No child-of-child, even when the child has finished and has an image.
	child.Status = model.TaskStatusSuccess
	child.PrivateData.ResultURL = "https://upstream.example/child.png"
	require.NoError(t, child.Update())
	recorder, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters/"+child.TaskID+"/multiview", gin.H{"request_id": "multiview-grandchild"})
	assert.Equal(t, http.StatusBadRequest, recorder.Code)
	// The main character detail includes the child request identity, not just its task ID.
	recorder, response = influencerCLIAPIRequest(t, engine, http.MethodGet, "/characters/parent-original", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	children := response["data"].(map[string]any)["multiviews"].([]any)
	require.Len(t, children, 1)
	assert.Equal(t, "multiview-once-1", children[0].(map[string]any)["request_id"])
}

func TestInfluencerCLIExpiredRequestRetainsIdentityAndCannotRebill(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	input := gin.H{"request_id": "expired-character-1", "brief": "a person"}
	recorder, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", input)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	taskID := response["data"].(map[string]any)["task_id"].(string)
	require.NoError(t, model.DB.Model(&model.Task{}).Where("task_id = ?", taskID).Updates(map[string]any{"status": model.TaskStatusFailure, "finish_time": time.Now().Add(-8 * 24 * time.Hour).Unix()}).Error)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		path := "/requests/expired-character-1"
		if method == http.MethodPost {
			path = "/characters"
		}
		recorder, response = influencerCLIAPIRequest(t, engine, method, path, input)
		require.Equal(t, http.StatusGone, recorder.Code, recorder.Body.String())
		assert.Equal(t, "creation_request_expired", response["code"])
		assert.Equal(t, "expired-character-1", response["operation_id"])
		assert.Equal(t, taskID, response["task_id"])
	}
	var count int64
	require.NoError(t, model.DB.Model(&model.Task{}).Count(&count).Error)
	assert.Equal(t, int64(1), count)
}

func TestInfluencerCLICharacterBriefCountsChineseCharacters(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	for _, count := range []int{4000, 4001} {
		recorder, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{"request_id": fmt.Sprintf("chinese-brief-%d", count), "brief": strings.Repeat("字", count)})
		if count == 4000 {
			assert.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		} else {
			assert.Equal(t, http.StatusBadRequest, recorder.Code, recorder.Body.String())
		}
	}
}

func TestInfluencerCLIOptionsReflectAccountRoutesWithoutSupplierControls(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "false")
	recorder, response := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	data := response["data"].(map[string]any)
	assert.Equal(t, false, data["creation_enabled"])
	assert.Equal(t, true, data["availability"].(map[string]any)["character"])
	assert.Equal(t, false, data["availability"].(map[string]any)["reference_image"])
	assert.NotContains(t, recorder.Body.String(), "gpt-image-2.5-sunburst-test")
	assert.NotContains(t, recorder.Body.String(), "seedance-2-5-480p-plus")
	assert.NotContains(t, recorder.Body.String(), "seedance-2-5-720p-plus")
	assert.NotContains(t, recorder.Body.String(), "seedance-2-5-1080p-plus")
	assert.NotContains(t, recorder.Body.String(), `"group"`)
	assert.Equal(t, "720p", data["defaults"].(map[string]any)["resolution"])
	videoOptions := data["video"].(map[string]any)
	assert.Equal(t, true, videoOptions["supports_image_tags"])
	assert.Equal(t, float64(influencerMotionMaxTagLen), videoOptions["max_image_tag_characters"])
	assert.Equal(t, map[string]any{
		"480p": map[string]any{
			"aspect_ratios":      []any{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
			"available":          true,
			"recreate_available": true,
		},
		"720p": map[string]any{
			"aspect_ratios":      []any{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
			"available":          true,
			"recreate_available": true,
		},
		"1080p": map[string]any{
			"aspect_ratios":      []any{"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
			"available":          true,
			"recreate_available": true,
		},
	}, videoOptions["resolutions"])
	assert.Contains(t, data["taxonomy"], "categories")
}

const (
	influencerFundingParentID = "issue89-parent"
	influencerFundedBalance   = 100_000
)

type influencerFundingFixture struct {
	engine   *gin.Engine
	owner    *model.User
	storage  *influencerCLIImageTestDriver
	imageURL string
	videoURL string
	metadata service.InfluencerVideoMetadata
}

func setupInfluencerFundingAPI(t *testing.T, ownerID int, cache *redis.Client) influencerFundingFixture {
	t.Helper()
	alias := fmt.Sprintf("issue89-%d", ownerID)
	owner := &model.User{Id: ownerID, Username: alias, AffCode: alias, Status: common.UserStatusEnabled, Role: common.RoleCommonUser, Group: "default", Setting: `{"billing_preference":"wallet_only"}`}
	engine, _ := setupInfluencerCLIAPIWithOwner(t, owner)
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}))
	oldLogDB, oldMaster := model.LOG_DB, common.IsMasterNode
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = false
	initErr := model.InitLogDB() // Initializes the dialect's reserved column names for distribution.
	common.IsMasterNode = oldMaster
	t.Cleanup(func() { model.LOG_DB = oldLogDB })
	require.NoError(t, initErr)
	oldCache, oldRedis, oldMemory := common.RDB, common.RedisEnabled, common.MemoryCacheEnabled
	common.RDB, common.RedisEnabled, common.MemoryCacheEnabled = cache, cache != nil, false
	fetch := system_setting.GetFetchSetting()
	oldFetch := *fetch
	oldClient, oldBrowser, oldInspector := influencerReferenceHTTPClient, service.InfluencerBrowserVideoPreparer, service.InfluencerVideoInspector
	oldResolver := net.DefaultResolver
	// The only network peers are numeric loopback listeners. The public-looking
	// material URLs are handled by the synthetic transport or the storage driver.
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, fmt.Errorf("unexpected DNS in creation fixture")
	}}
	t.Cleanup(func() {
		requireBackgroundJobsDrained(t)
		common.RDB, common.RedisEnabled, common.MemoryCacheEnabled = oldCache, oldRedis, oldMemory
		*fetch = oldFetch
		net.DefaultResolver = oldResolver
		influencerReferenceHTTPClient, service.InfluencerBrowserVideoPreparer, service.InfluencerVideoInspector = oldClient, oldBrowser, oldInspector
	})
	withTieredBillingConfig(t, map[string]string{influencerImageModel: "tiered_expr", influencerMotionModel: "tiered_expr", service.InfluencerVideoModelSeedance26: "tiered_expr"}, map[string]string{
		influencerImageModel:                   `tier("fixture", fixed(0.01)) * image_count`,
		influencerMotionModel:                  `tier("duration", u("seconds") * 0.01)`,
		service.InfluencerVideoModelSeedance26: `tier("duration", u("seconds") * 0.01)`,
	})
	require.NoError(t, i18n.Init())

	// The browser already supplied the declaration. The local response supplies
	// bytes for native staging and Discard without requiring an ffmpeg install.
	const clip = "synthetic reference bytes"
	metadata := service.InfluencerVideoMetadata{Duration: 5, VideoDuration: 5, Width: 720, Height: 1280, FrameRate: 24, VideoCodec: "h264", Container: "mp4", SizeBytes: int64(len(clip))}
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/reference" {
			_, _ = io.WriteString(w, clip)
			return
		}
		t.Errorf("generation acceptance contacted the provider: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(local.Close)
	fetch.EnableSSRFProtection = false // This fixture downloads exclusively from its local server.
	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}
	service.InfluencerBrowserVideoPreparer = func(ctx context.Context, _ string, userID int, declaration service.InfluencerVideoMetadata, valid func(string) bool) (service.PreparedInfluencerVideo, error) {
		return oldBrowser(ctx, local.URL+"/reference", userID, declaration, valid)
	}
	service.InfluencerVideoInspector = func(ctx context.Context, _ string, userID int, valid func(string) bool) (service.PreparedInfluencerVideo, error) {
		return oldBrowser(ctx, local.URL+"/reference", userID, metadata, valid)
	}
	influencerReferenceHTTPClient = &http.Client{Transport: influencerImageTransport{influencerPresetTestPNG(t, 16, 9)}}

	// Reuse the existing native Sunburst route for text and reference. Video
	// uses the Seedance 2.5 contract across its resolution tier groups.
	require.NoError(t, db.Model(&model.Channel{}).Where("id = ?", 1).Updates(model.Channel{
		Key: "fixture-key", BaseURL: &local.URL,
		OtherSettings: `{"image_task_contract":{"protocol":"openai_multipart","modes":["text","reference"],"sizes":["1024x576"]}}`,
	}).Error)
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","gpt-image-2.5-sunburst-image":"anchor","gpt-image-2.5-sunburst-test":"image","seedance-2-5-480p-plus":"video","seedance-2-5-720p-plus":"video","seedance-2-6-720p-plus":"video","seedance-2-5-1080p-plus":"video"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"gpt-image-2.5-sunburst-image":1,"gpt-image-2.5-sunburst-test":1,"seedance-2-5-480p-plus":1,"seedance-2-5-720p-plus":1,"seedance-2-6-720p-plus":1,"seedance-2-5-1080p-plus":2}`))
	video := model.Channel{Type: constant.ChannelTypeApiMart, Name: "local video", Key: "fixture-key", BaseURL: &local.URL, Status: common.ChannelStatusEnabled, Models: influencerMotionModel, Group: influencerMotionGroups["720p"]}
	require.NoError(t, db.Create(&video).Error)
	require.NoError(t, db.Model(&model.Ability{}).Where("model = ?", influencerMotionModel).UpdateColumn("channel_id", video.Id).Error)
	video26 := model.Channel{Type: constant.ChannelTypeApiMart, Name: "local video 26", Key: "fixture-key", BaseURL: &local.URL, Status: common.ChannelStatusEnabled, Models: service.InfluencerVideoModelSeedance26, Group: "seedance-2-6-720p-plus"}
	require.NoError(t, db.Create(&video26).Error)
	require.NoError(t, db.Create(&model.Ability{Group: "seedance-2-6-720p-plus", Model: service.InfluencerVideoModelSeedance26, ChannelId: video26.Id, Enabled: true}).Error)

	parent := model.Task{TaskID: influencerFundingParentID, UserId: ownerID, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess, Properties: model.Properties{OriginModelName: influencerImageModel, Input: `{"tier":"normal","selection":{},"brief":"a portrait"}`}, PrivateData: model.TaskPrivateData{ResultURL: "https://example.test/parent.png"}}
	require.NoError(t, db.Create(&parent).Error)
	imageURL, err := service.BuildTaskArtifactContentURL(parent.TaskID, "image")
	require.NoError(t, err)
	driver, ok := storage.GetStorageDriver().(*influencerCLIImageTestDriver)
	require.True(t, ok)
	driver.publicOrigin = "https://files.example.test"
	videoURL := driver.GetPublicURL("uploads/reference.mp4")
	require.NoError(t, model.CreateFile(&model.File{FileId: "issue89-reference", UserId: ownerID, FileName: "reference.mp4", StorageKey: "uploads/reference.mp4", UploadPath: "uploads", FileUrl: videoURL, MimeType: "video/mp4", FileSize: metadata.SizeBytes, Status: model.FileStatusActive, ExpiresAt: time.Now().Add(time.Hour)}))

	web := engine.Group("/pg/influencer", func(c *gin.Context) {
		c.Set("id", owner.Id)
		c.Set("group", owner.Group)
		owner.ToBaseUser().WriteContext(c)
	})
	web.POST("/sheet", PrepareInfluencerSheet, middleware.Distribute(), PostInfluencerSheet)
	web.POST("/multiview", PrepareInfluencerMultiView, middleware.Distribute(), PostInfluencerMultiView)
	web.POST("/motion", PrepareInfluencerMotion, middleware.Distribute(), PostInfluencerMotion)
	return influencerFundingFixture{engine: engine, owner: owner, storage: driver, imageURL: imageURL, videoURL: videoURL, metadata: metadata}
}

func addInfluencerFundingCandidate(t *testing.T, modelName, group, mappedModel string, priority int64) {
	t.Helper()
	previousRetries := common.RetryTimes
	common.RetryTimes = 1 // Keep the second candidate within the dispatch budget.
	t.Cleanup(func() { common.RetryTimes = previousRetries })
	db := model.DB
	var alternate model.Channel
	require.NoError(t, db.Where("models = ?", modelName).First(&alternate).Error)
	alternate.Id, alternate.Name, alternate.Group = 0, "alternate "+modelName, group
	// Reuse the fixture listener so either candidate fails the test if it sends anything.
	alternate.BaseURL = common.GetPointer(alternate.GetBaseURL() + "/alternate")
	alternate.Setting = common.GetPointer(`{"http_protocol":"http1"}`)
	alternate.Priority = common.GetPointer(priority)
	if mappedModel != "" {
		alternate.ModelMapping = common.GetPointer(fmt.Sprintf(`{%q:%q}`, modelName, mappedModel))
	}
	require.NoError(t, db.Create(&alternate).Error)
	binding := model.Ability{Group: group, Model: modelName, ChannelId: alternate.Id, Enabled: true, Priority: alternate.Priority}
	require.NoError(t, db.Create(&binding).Error)
	t.Cleanup(func() { require.NoError(t, db.Model(&binding).UpdateColumn("enabled", false).Error) })
}

func (f influencerFundingFixture) setBalance(t *testing.T, quota int) {
	t.Helper()
	require.NoError(t, model.DB.Model(f.owner).UpdateColumn("quota", quota).Error)
	f.owner.Quota = quota
}

func (f influencerFundingFixture) motionInput(mode string) gin.H {
	return gin.H{"mode": mode, "resolution": "720p", "video_url": f.videoURL, "video_metadata": f.metadata, "subject_image_url": "https://example.test/subject.png"}
}

func (f influencerFundingFixture) cliVideoInput() gin.H {
	return gin.H{"video_url": f.videoURL, "image_urls": []string{"https://example.test/subject.png"}}
}

func (f influencerFundingFixture) submissionCounts(t *testing.T) (tasks, receipts int64) {
	t.Helper()
	require.NoError(t, model.DB.Model(&model.Task{}).Where("user_id = ?", f.owner.Id).Count(&tasks).Error)
	require.NoError(t, model.DB.Model(&model.InfluencerGenerationRequest{}).Where("user_id = ?", f.owner.Id).Count(&receipts).Error)
	return tasks, receipts
}

// Exercise the public envelopes and the durable acceptance boundaries together.
func (f influencerFundingFixture) submit(t *testing.T, path string, input gin.H, wantStatus int) string {
	t.Helper()
	tasks, receipts := f.submissionCounts(t)
	recorder, response := influencerCreationAPIRequest(t, f.engine, http.MethodPost, path, input)
	assert.Equal(t, wantStatus, recorder.Code, recorder.Body.String())
	cli := strings.HasPrefix(path, "/api/influencer/v1/")
	switch wantStatus {
	case http.StatusForbidden:
		if cli {
			assert.JSONEq(t, `{"success":false,"code":"insufficient_user_quota","message":"Insufficient user quota"}`, recorder.Body.String())
		} else {
			assert.JSONEq(t, `{"error":{"message":"Insufficient user quota","type":"invalid_request_error","param":null,"code":"insufficient_user_quota"}}`, recorder.Body.String())
		}
	case http.StatusOK:
		tasks++
		if cli {
			receipts++
		}
	}
	gotTasks, gotReceipts := f.submissionCounts(t)
	assert.Equal(t, tasks, gotTasks, "task rows")
	assert.Equal(t, receipts, gotReceipts, "CLI receipt rows")
	var account model.User
	require.NoError(t, model.DB.First(&account, f.owner.Id).Error)
	assert.Equal(t, f.owner.Quota, account.Quota)
	assert.Zero(t, account.UsedQuota)
	if wantStatus != http.StatusOK || recorder.Code != http.StatusOK {
		return ""
	}
	data := response
	if cli {
		assert.Equal(t, true, response["success"])
		assert.NotContains(t, response, "error")
		data, _ = response["data"].(map[string]any)
		require.NotNil(t, data)
		assert.Equal(t, input["request_id"], data["request_id"])
		assert.Equal(t, false, data["replayed"])
		assert.Equal(t, "waiting", data["status"])
	} else {
		assert.NotContains(t, response, "error")
		assert.Equal(t, "queued", data["status"])
		assert.Equal(t, data["task_id"], data["id"])
	}
	id, _ := data["task_id"].(string)
	require.NotEmpty(t, id)
	var task model.Task
	require.NoError(t, model.DB.Where("task_id = ? AND user_id = ?", id, f.owner.Id).Take(&task).Error)
	assert.Equal(t, model.TaskStatusWaiting, task.Status)
	assert.Zero(t, task.Quota)
	return id
}

func TestInfluencerCreationFunding(t *testing.T) {
	f := setupInfluencerFundingAPI(t, 41, nil)
	routes := []struct {
		name string
		path string
		body gin.H
	}{
		{"web_sheet", "/pg/influencer/sheet", gin.H{"model": influencerImageModel, "group": influencerImageGroup, "tier": "normal", "brief": "a portrait"}},
		{"web_multiview", "/pg/influencer/multiview", gin.H{"model": influencerImageModel, "group": influencerImageGroup, "parent_task_id": influencerFundingParentID, "image_url": f.imageURL}},
		{"web_motion", "/pg/influencer/motion", f.motionInput("motion")},
		{"cli_character", "/api/influencer/v1/characters", gin.H{"brief": "a portrait"}},
		{"cli_multiview", "/api/influencer/v1/characters/" + influencerFundingParentID + "/multiview", gin.H{}},
		{"cli_video", "/api/influencer/v1/videos", f.cliVideoInput()},
	}
	for _, route := range routes {
		t.Run(route.name, func(t *testing.T) {
			cli := strings.HasPrefix(route.path, "/api/influencer/v1/")
			for _, quota := range []int{0, 1} {
				t.Run(fmt.Sprintf("wallet_%d", quota), func(t *testing.T) {
					f.setBalance(t, quota)
					if cli {
						route.body["request_id"] = fmt.Sprintf("issue89-%s-%d", route.name, quota)
					}
					deleted, objects := len(f.storage.deleted), len(f.storage.objects)
					f.submit(t, route.path, route.body, http.StatusForbidden)
					if route.name == "web_motion" {
						require.Len(t, f.storage.deleted, deleted+1, "the staged reference must be discarded")
						assert.NotContains(t, f.storage.objects, f.storage.deleted[deleted])
						assert.Len(t, f.storage.objects, objects)
						var rows int64
						require.NoError(t, model.DB.Unscoped().Model(&model.File{}).Where("storage_key = ?", f.storage.deleted[deleted]).Count(&rows).Error)
						assert.Zero(t, rows, "the staged reference record must also be deleted")
					}
				})
			}
			t.Run("funded", func(t *testing.T) {
				f.setBalance(t, influencerFundedBalance)
				if cli {
					route.body["request_id"] = "issue89-accepted-" + route.name
				}
				id := f.submit(t, route.path, route.body, http.StatusOK)
				if !cli {
					return
				}
				require.NotEmpty(t, id)
				f.setBalance(t, 0)
				tasks, receipts := f.submissionCounts(t)
				objects, discarded := len(f.storage.objects), len(f.storage.deleted)
				recorder, response := influencerCreationAPIRequest(t, f.engine, http.MethodPost, route.path, route.body)
				require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
				assert.Equal(t, true, response["success"])
				data, ok := response["data"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, route.body["request_id"], data["request_id"])
				assert.Equal(t, id, data["task_id"])
				assert.Equal(t, true, data["replayed"])
				gotTasks, gotReceipts := f.submissionCounts(t)
				assert.Equal(t, tasks, gotTasks)
				assert.Equal(t, receipts, gotReceipts)
				assert.Len(t, f.storage.objects, objects)
				assert.Len(t, f.storage.deleted, discarded, "replay must not stage media again")
			})
		})
	}

	t.Run("same_price_candidates", func(t *testing.T) {
		addInfluencerFundingCandidate(t, influencerImageModel, "gpt-image-2.5-sunburst-test", "", 0)
		addInfluencerFundingCandidate(t, influencerMotionModel, influencerMotionGroups["720p"], "", 0)
		addInfluencerFundingCandidate(t, service.InfluencerVideoModelSeedance26, "seedance-2-6-720p-plus", "", 0)
		f.setBalance(t, 0)
		for _, route := range routes {
			t.Run(route.name, func(t *testing.T) {
				if strings.HasPrefix(route.path, "/api/influencer/v1/") {
					route.body["request_id"] = "issue92-same-price-" + route.name
				}
				f.submit(t, route.path, route.body, http.StatusForbidden)
			})
		}
	})

	t.Run("subscription_with_empty_wallet", func(t *testing.T) {
		f.setBalance(t, 0)
		f.owner.Setting = `{"billing_preference":"subscription_only"}`
		require.NoError(t, model.DB.Model(f.owner).UpdateColumn("setting", f.owner.Setting).Error)
		plan := model.SubscriptionPlan{Title: "funding fixture", TotalAmount: influencerFundedBalance}
		require.NoError(t, model.DB.Create(&plan).Error)
		now := common.GetTimestamp()
		subscription := model.UserSubscription{UserId: f.owner.Id, PlanId: plan.Id, AmountTotal: plan.TotalAmount, Status: "active", StartTime: now - 60, EndTime: now + 3600}
		require.NoError(t, model.DB.Create(&subscription).Error)
		f.submit(t, "/pg/influencer/sheet", gin.H{"model": influencerImageModel, "group": influencerImageGroup, "tier": "normal", "brief": "a portrait"}, http.StatusOK)
		f.submit(t, "/api/influencer/v1/characters", gin.H{"request_id": "issue89-subscription", "brief": "a portrait"}, http.StatusOK)
		require.NoError(t, model.DB.First(&subscription, subscription.Id).Error)
		assert.Zero(t, subscription.AmountUsed)
		var reservations int64
		require.NoError(t, model.DB.Model(&model.SubscriptionPreConsumeRecord{}).Count(&reservations).Error)
		assert.Zero(t, reservations)
	})
}

func TestInfluencerCreationFundingQuoteBoundaries(t *testing.T) {
	f := setupInfluencerFundingAPI(t, 41, nil)
	const motion = "/pg/influencer/motion"
	t.Run("resolution_group_and_duration", func(t *testing.T) {
		input := f.motionInput("motion")
		input["resolution"] = "720p"
		// The fixture price is 5000 raw quota per second, with Seedance tier ratio 1, 5s, and 720p group ratio 1.
		f.setBalance(t, 24_999)
		f.submit(t, motion, input, http.StatusForbidden)
		f.setBalance(t, 25_000)
		f.submit(t, motion, input, http.StatusOK)

		ratios := ratio_setting.GroupRatio2JSONString()
		t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(ratios)) })
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"gpt-image-2.5-sunburst-image":1,"gpt-image-2.5-sunburst-test":1,"seedance-2-5-720p-plus":2,"seedance-2-6-720p-plus":2,"seedance-2-5-1080p-plus":2}`))
		f.setBalance(t, 49_999)
		f.submit(t, motion, input, http.StatusForbidden)
		f.setBalance(t, 50_000)
		f.submit(t, motion, input, http.StatusOK)
	})
	t.Run("free_model_with_empty_wallet", func(t *testing.T) {
		quotaSettings := operation_setting.GetQuotaSetting()
		previous := quotaSettings.EnableFreeModelPreConsume
		quotaSettings.EnableFreeModelPreConsume = false
		t.Cleanup(func() {
			quotaSettings.EnableFreeModelPreConsume = previous
		})
		withTieredBillingConfig(t, map[string]string{influencerImageModel: "tiered_expr", influencerMotionModel: "tiered_expr", service.InfluencerVideoModelSeedance26: "tiered_expr"}, map[string]string{
			influencerImageModel:                   `tier("fixture", fixed(0.01)) * image_count`,
			influencerMotionModel:                  `tier("free", u("seconds") * 0)`,
			service.InfluencerVideoModelSeedance26: `tier("free", u("seconds") * 0)`,
		})
		f.setBalance(t, 0)
		f.submit(t, motion, f.motionInput("motion"), http.StatusOK)
	})
	for _, tc := range []struct {
		name, condition string
		status          int
	}{
		{"declared_recreation_inputs_are_priced", `param("seconds") == "5" && param("resolution") == "720p" && param("aspect_ratio") == "9:16"`, http.StatusForbidden},
		{"planned_prompt_price_is_deferred", `param("prompt") != ""`, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expression := tc.condition + ` ? tier("request", fixed(0.01)) : tier("other", fixed(0.02))`
			withTieredBillingConfig(t, map[string]string{influencerMotionModel: "tiered_expr", service.InfluencerVideoModelSeedance26: "tiered_expr"}, map[string]string{influencerMotionModel: expression, service.InfluencerVideoModelSeedance26: expression})
			f.setBalance(t, 4999)
			f.submit(t, motion, f.motionInput("recreate"), tc.status)
		})
	}
	t.Run("channel_preparation_does_not_rotate_keys_or_repair_settings", func(t *testing.T) {
		var channel model.Channel
		require.NoError(t, model.DB.Where("type = ?", constant.ChannelTypeApiMart).First(&channel).Error)
		require.NoError(t, model.DB.Model(&channel).Updates(map[string]any{
			"key": "fixture-a\nfixture-b", "setting": "{", "settings": "{",
			"channel_info": model.ChannelInfo{IsMultiKey: true, MultiKeySize: 2, MultiKeyMode: constant.MultiKeyModePolling},
		}).Error)
		f.setBalance(t, 0)
		f.submit(t, motion, f.motionInput("motion"), http.StatusForbidden)
		var stored model.Channel
		require.NoError(t, model.DB.First(&stored, channel.Id).Error)
		assert.Equal(t, "fixture-a\nfixture-b", stored.Key)
		assert.Zero(t, stored.ChannelInfo.MultiKeyPollingIndex)
		require.NotNil(t, stored.Setting)
		assert.Equal(t, "{", *stored.Setting)
		assert.Equal(t, "{", stored.OtherSettings)
	})
	t.Run("alias_projection_does_not_repair_settings", func(t *testing.T) {
		previous := jsplugin.DefaultRegistry
		jsplugin.DefaultRegistry = jsplugin.NewRegistry()
		t.Cleanup(func() { jsplugin.DefaultRegistry = previous })
		const source = `
export const meta = {apiVersion:1,key:"quote-alias",name:"Alias fixture",version:"1.0.0",author:{name:"Test"},models:["alias-target"],fetchMode:"per_task"};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {taskId:"fixture-id"}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {status:"SUCCESS"}; }
`
		// Prime the empty generation so registration forces a rebuild in the quote.
		model.InitChannelCache()
		_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
		require.NoError(t, err)
		alias := model.Channel{Status: common.ChannelStatusEnabled, Type: constant.ChannelTypeTaskPlugin,
			Name: "fixture alias", Key: "fixture-alias-key", Models: "alias-model",
			ModelMapping: common.GetPointer(`{"alias-model":"alias-target"}`), Setting: common.GetPointer("{")}
		require.NoError(t, model.DB.Create(&alias).Error)
		f.setBalance(t, 0)
		f.submit(t, motion, f.motionInput("motion"), http.StatusForbidden)
		var stored model.Channel
		require.NoError(t, model.DB.First(&stored, alias.Id).Error)
		assert.Equal(t, alias.Key, stored.Key)
		assert.Equal(t, alias.Setting, stored.Setting)
	})
	t.Run("different_channel_rates_use_cheapest_quote", func(t *testing.T) {
		const cheaper, expensive = "fixture-cheaper-video", "fixture-expensive-video"
		modelName := service.InfluencerVideoModelSeedance26
		group := "seedance-2-6-720p-plus"
		withTieredBillingConfig(t, map[string]string{modelName: "ratio", cheaper: "tiered_expr", expensive: "tiered_expr"},
			map[string]string{cheaper: `tier("fixture", fixed(0.01))`, expensive: `tier("fixture", fixed(0.02))`})
		var primary model.Channel
		require.NoError(t, model.DB.Where("name = ?", "local video 26").First(&primary).Error)
		channel := model.DB.Model(&model.Channel{}).Where("id = ?", primary.Id)
		require.NoError(t, channel.UpdateColumn("model_mapping", fmt.Sprintf(`{%q:%q}`, modelName, cheaper)).Error)
		t.Cleanup(func() { require.NoError(t, channel.UpdateColumn("model_mapping", primary.ModelMapping).Error) })
		// The expensive candidate sorts first in both the channel and ability lists.
		addInfluencerFundingCandidate(t, modelName, group, expensive, 10)
		t.Run("neither_candidate_funded", func(t *testing.T) {
			f.setBalance(t, 4_999)
			f.submit(t, motion, f.motionInput("motion"), http.StatusForbidden)
		})
		t.Run("only_cheaper_candidate_funded", func(t *testing.T) {
			f.setBalance(t, 5_000)
			f.submit(t, motion, f.motionInput("motion"), http.StatusOK)
		})
		t.Run("expensive_candidate_alone", func(t *testing.T) {
			binding := model.Ability{Group: group, Model: modelName, ChannelId: primary.Id}
			require.NoError(t, model.DB.Model(&binding).UpdateColumn("enabled", false).Error)
			t.Cleanup(func() { require.NoError(t, model.DB.Model(&binding).UpdateColumn("enabled", true).Error) })
			f.setBalance(t, 5_000)
			f.submit(t, motion, f.motionInput("motion"), http.StatusForbidden)
			f.setBalance(t, 10_000)
			f.submit(t, motion, f.motionInput("motion"), http.StatusOK)
		})
	})
	t.Run("auto_quotes_stay_within_the_frozen_groups", func(t *testing.T) {
		const modelName, cheapGroup, expensiveGroup, cheapModel, expensiveModel = "gpt-image-2.5", influencerReferenceGroup, "gpt-image-2.5-test", "gpt-image-2.5-cheap", "gpt-image-2.5-expensive"
		usableGroups := setting.UserUsableGroups2JSONString()
		groupRatios := ratio_setting.GroupRatio2JSONString()
		autoGroups := setting.AutoGroups2JsonString()
		t.Cleanup(func() {
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(usableGroups))
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(groupRatios))
			require.NoError(t, setting.UpdateAutoGroupsByJsonString(autoGroups))
		})
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"default","gpt-image-2.5-economy":"economy","gpt-image-2.5-test":"test"}`))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"gpt-image-2.5-economy":1,"gpt-image-2.5-test":1}`))
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["gpt-image-2.5-test","gpt-image-2.5-economy"]`))

		withTieredBillingConfig(t,
			map[string]string{modelName: "ratio", cheapModel: "tiered_expr", expensiveModel: "tiered_expr"},
			map[string]string{
				cheapModel:     `tier("fixture", fixed(0.01))`,
				expensiveModel: `tier("fixture", fixed(0.02))`,
			},
		)

		var primary model.Channel
		require.NoError(t, model.DB.Where("id = ?", 1).First(&primary).Error)
		expensiveCh := model.Channel{
			Name:         "auto-quote-expensive",
			Type:         constant.ChannelTypeGoEasyAPI,
			Status:       common.ChannelStatusEnabled,
			Key:          "fixture-key",
			BaseURL:      primary.BaseURL,
			Models:       modelName,
			Group:        expensiveGroup,
			ModelMapping: common.GetPointer(fmt.Sprintf(`{%q:%q}`, modelName, expensiveModel)),
			Setting:      common.GetPointer(`{"http_protocol":"http1"}`),
		}
		require.NoError(t, model.DB.Create(&expensiveCh).Error)
		expensiveAbility := model.Ability{Group: expensiveGroup, Model: modelName, ChannelId: expensiveCh.Id, Enabled: true}
		require.NoError(t, model.DB.Create(&expensiveAbility).Error)

		cheapCh := model.Channel{
			Name:         "auto-quote-cheap",
			Type:         constant.ChannelTypeGoEasyAPI,
			Status:       common.ChannelStatusEnabled,
			Key:          "fixture-key",
			BaseURL:      primary.BaseURL,
			Models:       modelName,
			Group:        cheapGroup,
			ModelMapping: common.GetPointer(fmt.Sprintf(`{%q:%q}`, modelName, cheapModel)),
			Setting:      common.GetPointer(`{"http_protocol":"http1"}`),
		}
		require.NoError(t, model.DB.Create(&cheapCh).Error)
		cheapAbility := model.Ability{Group: cheapGroup, Model: modelName, ChannelId: cheapCh.Id, Enabled: true}
		require.NoError(t, model.DB.Create(&cheapAbility).Error)
		t.Cleanup(func() {
			require.NoError(t, model.DB.Model(&expensiveAbility).UpdateColumn("enabled", false).Error)
			require.NoError(t, model.DB.Model(&cheapAbility).UpdateColumn("enabled", false).Error)
		})

		f.setBalance(t, 5_000)
		const path = "/pg/influencer/sheet"
		body := gin.H{"model": modelName, "group": cheapGroup, "tier": "normal", "brief": "a portrait"}
		f.submit(t, path, body, http.StatusOK)

		require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["gpt-image-2.5-test"]`))
		f.submit(t, path, body, http.StatusForbidden)
	})
	t.Run("plugin_quote_uses_mapped_usage_and_ignores_caught_fetch_fallback", func(t *testing.T) {
		previous := jsplugin.DefaultRegistry
		jsplugin.DefaultRegistry = jsplugin.NewRegistry()
		t.Cleanup(func() { jsplugin.DefaultRegistry = previous })
		source := fmt.Sprintf(`
export const meta = {apiVersion:1,key:"sora",name:"Quote fixture",version:"1.0.0",author:{name:"Test"},models:[%q],fetchMode:"per_task",usageSchema:{units:{type:"number",unit:"count"}}};
export function buildSubmitRequest(ctx) {
  if (ctx.requestBody.seconds === "6" && !ctx.baseUrl.endsWith("/alternate")) {
    try { utils.fetch({url: ctx.baseUrl + "/price-input"}); } catch (e) {}
  }
  return {url:ctx.baseUrl+"/submit",rewriteModel:"fixture-mapped-video",body:ctx.requestBody};
}
export function extractUsage(ctx) { return {units:ctx.upstreamModel === "fixture-mapped-video" ? 2 : 1}; }
export function parseSubmitResponse() { return {taskId:"fixture-id"}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {status:"SUCCESS"}; }
`, influencerMotionModel)
		_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
		require.NoError(t, err)
		var channel model.Channel
		require.NoError(t, model.DB.Where("type = ? AND name = ?", constant.ChannelTypeApiMart, "local video").First(&channel).Error)
		require.NoError(t, model.DB.Model(&channel).Update("type", constant.ChannelTypeSora).Error)
		withTieredBillingConfig(t, map[string]string{influencerMotionModel: "tiered_expr"}, map[string]string{influencerMotionModel: `u("units") * 0.01`})
		const path = "/api/influencer/v1/videos"
		input := gin.H{"mode": "recreate", "duration_sec": 5, "prompt": validRecreatePrompt(), "image_urls": []string{"https://example.test/subject.png"}}
		f.setBalance(t, 9999)
		input["request_id"] = "issue89-mapped-short"
		f.submit(t, path, input, http.StatusForbidden)
		f.setBalance(t, 10_000)
		input["request_id"] = "issue89-mapped-funded"
		f.submit(t, path, input, http.StatusOK)
		f.setBalance(t, 0)
		input["request_id"], input["duration_sec"] = "issue89-deferred-fetch", 6
		f.submit(t, path, input, http.StatusOK)

		group := influencerMotionGroups["720p"]
		addInfluencerFundingCandidate(t, influencerMotionModel, group, "", 10)
		t.Run("known_unaffordable_and_unknown", func(t *testing.T) {
			input["request_id"] = "issue92-known-and-unknown"
			f.submit(t, path, input, http.StatusOK)
		})
		t.Run("known_unaffordable_alone", func(t *testing.T) {
			binding := model.Ability{Group: group, Model: influencerMotionModel, ChannelId: channel.Id}
			require.NoError(t, model.DB.Model(&binding).UpdateColumn("enabled", false).Error)
			t.Cleanup(func() { require.NoError(t, model.DB.Model(&binding).UpdateColumn("enabled", true).Error) })
			input["request_id"] = "issue92-known-alone"
			f.submit(t, path, input, http.StatusForbidden)
		})
	})
}

func TestInfluencerCreationFundingRechecksConcurrentAcceptance(t *testing.T) {
	f := setupInfluencerFundingAPI(t, 41, nil)
	f.setBalance(t, influencerFundedBalance)
	const path = "/api/influencer/v1/characters"
	input := gin.H{"request_id": "issue89-concurrent-replay", "brief": "a portrait"}
	body, err := common.Marshal(input)
	require.NoError(t, err)

	// Pause the first request on its channel read after its initial receipt miss.
	type pausedQuote struct{}
	arrived, proceed := make(chan struct{}), make(chan struct{})
	var paused atomic.Bool
	queries := model.DB.Callback().Query()
	const callback = "test:pause_influencer_quote"
	require.NoError(t, queries.After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "channels" && tx.Statement.Context.Value(pausedQuote{}) != nil && paused.CompareAndSwap(false, true) {
			close(arrived)
			select {
			case <-proceed:
			case <-tx.Statement.Context.Done():
			}
		}
	}))
	t.Cleanup(func() { require.NoError(t, queries.Remove(callback)) })
	ctx, cancel := context.WithTimeout(context.WithValue(t.Context(), pausedQuote{}, true), 10*time.Second)
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	first := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.engine.ServeHTTP(first, request)
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-arrived:
	case <-ctx.Done():
		require.FailNow(t, "first request did not reach the quote")
	}
	id := f.submit(t, path, input, http.StatusOK)
	f.setBalance(t, 0)
	close(proceed)
	<-done
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	var response struct {
		Data struct {
			Replayed bool   `json:"replayed"`
			TaskID   string `json:"task_id"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(first.Body.Bytes(), &response))
	assert.True(t, response.Data.Replayed)
	assert.Equal(t, id, response.Data.TaskID)
	tasks, receipts := f.submissionCounts(t)
	assert.Equal(t, int64(2), tasks, "one new task plus the fixture parent")
	assert.Equal(t, int64(1), receipts)
}

func TestInfluencerCreationFundingRedis(t *testing.T) {
	const redisEnv = "OMNIMUX_TEST_INFLUENCER_REDIS_ADDR"
	const childEnv = "OMNIMUX_TEST_INFLUENCER_REDIS_CHILD"
	addr := os.Getenv(redisEnv)
	if addr == "" {
		t.Skip("set " + redisEnv + " to a dedicated loopback Redis fixture")
	}
	// The analytics collector is initialized once per process. This test runs
	// in a fresh process so it can install its own local collector and site ID.
	if os.Getenv(childEnv) != "1" {
		binary, err := os.Executable()
		require.NoError(t, err)
		child := exec.CommandContext(t.Context(), binary, "-test.run=^TestInfluencerCreationFundingRedis$", "-test.v")
		child.Env = append(os.Environ(), childEnv+"=1")
		out, err := child.CombinedOutput()
		t.Log(string(out))
		require.NoError(t, err)
		return
	}
	host, port, err := net.SplitHostPort(addr)
	require.True(t, err == nil && net.ParseIP(host).IsLoopback(), "Redis fixture address must be a numeric loopback address")
	portNumber, err := strconv.Atoi(port)
	require.True(t, err == nil && portNumber >= 49152 && portNumber <= 65535, "Redis fixture must use a dedicated high port")
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { assert.NoError(t, client.Close()) })
	require.NoError(t, client.Ping(t.Context()).Err())

	type videoStart struct {
		Website string `json:"website"`
		Name    string `json:"name"`
		Data    struct {
			Entry  string `json:"entry"`
			TaskID string `json:"task_id"`
		} `json:"data"`
	}
	events := make(chan videoStart, 8)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event struct {
			Payload videoStart `json:"payload"`
		}
		if assert.NoError(t, common.DecodeJson(r.Body, &event)) {
			select {
			case events <- event.Payload:
			default:
				t.Error("unexpected analytics events")
			}
		}
		_, _ = io.WriteString(w, `{"cache":"local-fixture"}`)
	}))
	t.Cleanup(collector.Close)
	site := uuid.NewString()
	t.Setenv("ANALYTICS_ENDPOINT", collector.URL)
	t.Setenv("UMAMI_WEBSITE_ID", site)
	t.Setenv("ANALYTICS_SITE_URL", "")
	t.Setenv("ANALYTICS_USER_KEY_SECRET", "issue89-local-analytics-fixture")
	t.Setenv("INFLUENCER_RECREATE_DAILY_ANALYSES", "1")

	for i, tc := range []struct {
		name, entry, mode string
		quota, code       int
		samePrice         bool
	}{
		{"accepted_web", "workbench", "motion", influencerFundedBalance, http.StatusOK, false},
		{"accepted_cli", "cli", "motion", influencerFundedBalance, http.StatusOK, false},
		{"rejected_web", "workbench", "motion", 0, http.StatusForbidden, false},
		{"rejected_cli", "cli", "motion", 0, http.StatusForbidden, false},
		{"rejected_cached_wallet", "cli", "motion", influencerFundedBalance, http.StatusForbidden, false},
		{"accepted_recreation", "workbench", "recreate", influencerFundedBalance, http.StatusOK, false},
		{"rejected_recreation", "workbench", "recreate", 0, http.StatusForbidden, false},
		{"same_price_accepted_recreation", "workbench", "recreate", influencerFundedBalance, http.StatusOK, true},
		{"same_price_rejected_recreation", "workbench", "recreate", 0, http.StatusForbidden, true},
		{"same_price_rejected_cli", "cli", "motion", 0, http.StatusForbidden, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Isolate both the site-scoped milestone and Redis keys keyed only
			// by account (the daily budget and user cache).
			userID := 1_000_000 + 100*os.Getpid() + i
			key := fmt.Sprintf("analytics:e03:%s:%s:%d", site, analytics.EventFirstVideoStart, userID)
			day := time.Now()
			budgetKeys := []string{
				fmt.Sprintf("influencer:recreate:analysis:%d:%s", userID, day.Format("20060102")),
				fmt.Sprintf("influencer:recreate:analysis:%d:%s", userID, day.AddDate(0, 0, 1).Format("20060102")),
			}
			keys := append([]string{
				key,
				fmt.Sprintf("user:%d", userID),
				fmt.Sprintf("auth:user:version:%d", userID),
				fmt.Sprintf("auth:user:fence:%d", userID),
			}, budgetKeys...)
			count, err := client.Exists(t.Context(), keys...).Result()
			require.NoError(t, err)
			require.Zero(t, count, "Redis account must be isolated")
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				assert.NoError(t, client.Del(ctx, keys...).Err())
			})
			f := setupInfluencerFundingAPI(t, userID, client)
			if tc.samePrice {
				addInfluencerFundingCandidate(t, influencerMotionModel, influencerMotionGroups["720p"], "", 0)
			}
			f.setBalance(t, tc.quota)
			cacheKey := fmt.Sprintf("user:%d", userID)
			if tc.name == "rejected_cached_wallet" {
				_, err := model.GetUserCache(userID)
				require.NoError(t, err)
				require.NoError(t, client.HSet(t.Context(), cacheKey, "Quota", 0).Err())
			}
			path, input := "/pg/influencer/motion", f.motionInput(tc.mode)
			if tc.entry == "cli" {
				path, input = "/api/influencer/v1/videos", f.cliVideoInput()
				input["request_id"] = "issue89-redis-" + tc.name
			}
			id := f.submit(t, path, input, tc.code)
			if tc.name == "rejected_cached_wallet" {
				quota, err := client.HGet(t.Context(), cacheKey, "Quota").Result()
				require.NoError(t, err)
				assert.Equal(t, "0", quota)
			} else {
				count, err := client.Exists(t.Context(), cacheKey).Result()
				require.NoError(t, err)
				assert.Zero(t, count, "a cache miss must stay read-only")
			}
			drainInfluencerFundingAnalytics(t)
			received := make([]videoStart, 0, len(events))
			for range len(events) {
				received = append(received, <-events)
			}
			claim, err := client.Get(t.Context(), key).Result()
			if tc.mode == "recreate" {
				balances, err := client.MGet(t.Context(), budgetKeys...).Result()
				require.NoError(t, err)
				if tc.code == http.StatusOK {
					assert.ElementsMatch(t, []any{"1", nil}, balances, "accepted recreation consumes one unit of analysis budget")
				} else {
					assert.Equal(t, []any{nil, nil}, balances, "a funding rejection must not consume the recreation analysis budget")
				}
			}
			if tc.code == http.StatusOK {
				require.NoError(t, err)
				assert.Equal(t, "1", claim)
				require.Len(t, received, 1)
				assert.Equal(t, site, received[0].Website)
				assert.Equal(t, analytics.EventFirstVideoStart, received[0].Name)
				assert.Equal(t, tc.entry, received[0].Data.Entry)
				assert.Equal(t, id, received[0].Data.TaskID)
			} else {
				assert.ErrorIs(t, err, redis.Nil, "a 403 must not leave a video milestone claim")
				assert.Empty(t, received, "a 403 must not send an analytics event")
				if tc.samePrice {
					remaining, err := client.Exists(t.Context(), keys...).Result()
					require.NoError(t, err)
					assert.Zero(t, remaining, "a funding rejection must leave the account and milestone keys absent")
				}
			}
		})
	}
}

// Place a FIFO barrier on both analytics workers after the handler returns.
// Once both arrive, all earlier milestone attempts and sends have finished.
func drainInfluencerFundingAnalytics(t *testing.T) {
	t.Helper()
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	defer close(release)
	for range cap(arrived) {
		analytics.Enqueue(func(context.Context) (analytics.Event, bool) {
			arrived <- struct{}{}
			<-release
			return analytics.Event{}, false
		})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for range cap(arrived) {
		select {
		case <-arrived:
		case <-ctx.Done():
			require.FailNow(t, "analytics workers did not drain before the Redis check")
		}
	}
}

func setupInfluencerCharacterDesignAPI(t *testing.T) *gin.Engine {
	t.Helper()
	engine, _ := setupInfluencerCLIAPI(t)
	db := model.DB
	require.NoError(t, db.AutoMigrate(&model.SubscriptionPlan{}, &model.UserSubscription{}, &model.SubscriptionPreConsumeRecord{}))
	oldLogDB, oldMaster := model.LOG_DB, common.IsMasterNode
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = false
	initErr := model.InitLogDB()
	common.IsMasterNode = oldMaster
	t.Cleanup(func() { model.LOG_DB = oldLogDB })
	require.NoError(t, initErr)
	require.NoError(t, i18n.Init())

	oldCache, oldRedis, oldMemory := common.RDB, common.RedisEnabled, common.MemoryCacheEnabled
	common.RDB, common.RedisEnabled, common.MemoryCacheEnabled = nil, false, false
	fetch := system_setting.GetFetchSetting()
	oldFetch := *fetch
	fetch.EnableSSRFProtection = false
	oldClient := influencerReferenceHTTPClient
	pngData := influencerPresetTestPNG(t, 16, 9)
	influencerReferenceHTTPClient = &http.Client{Transport: influencerImageTransport{data: pngData}}
	t.Cleanup(func() {
		requireBackgroundJobsDrained(t)
		common.RDB, common.RedisEnabled, common.MemoryCacheEnabled = oldCache, oldRedis, oldMemory
		*fetch = oldFetch
		influencerReferenceHTTPClient = oldClient
	})

	if service.GetHttpClient() == nil {
		service.InitHttpClient()
	}

	designChannel := model.Channel{
		Id:            2,
		Name:          "design-test-channel",
		Type:          constant.ChannelTypeOpenAI,
		Status:        common.ChannelStatusEnabled,
		Models:        "nano-banana-3,gpt-image-2.6,seedream-5-5",
		Group:         "default",
		OtherSettings: `{"image_capabilities":{"nano-banana-3":{"operations":["text_to_image","image_to_image","image_upscale"],"edits_protocol":"image_urls_json","size_mode":"ratio"},"gpt-image-2.6":{"operations":["text_to_image","image_to_image"],"edits_protocol":"image_urls_json","size_mode":"ratio"},"seedream-5-5":{"operations":["text_to_image"],"edits_protocol":"none","size_mode":"tier_only"}}}`,
	}
	require.NoError(t, db.Create(&designChannel).Error)
	for _, modelName := range []string{"nano-banana-3", "gpt-image-2.6", "seedream-5-5"} {
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     modelName,
			ChannelId: designChannel.Id,
			Enabled:   true,
		}).Error)
	}
	withTieredBillingConfig(t, map[string]string{
		"nano-banana-3": "tiered_expr",
		"gpt-image-2.6": "tiered_expr",
		"seedream-5-5":  "tiered_expr",
	}, map[string]string{
		"nano-banana-3": `tier("ext", u("resolution") == "2K" ? 0.08 : 0.04) * u("image_count")`,
		"gpt-image-2.6": `tier("flare", u("resolution") == "2K" ? 0.08 : 0.04) * u("image_count")`,
		"seedream-5-5":  `tier("default", u("size") == "2K" ? 0.035 : 0.02) * u("image_count")`,
	})
	return engine
}

func TestInfluencerCLIOptionsIncludesDesignModelsAndViewModes(t *testing.T) {
	engine := setupInfluencerCharacterDesignAPI(t)
	recorder, response := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options", nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), `"group"`)
	assert.NotContains(t, recorder.Body.String(), "gpt-image-2.5-sunburst-test")

	data := response["data"].(map[string]any)
	availability := data["availability"].(map[string]any)
	assert.Equal(t, true, availability["character"])
	assert.Equal(t, true, availability["reference_image"])

	character := data["character"].(map[string]any)
	assert.Equal(t, "gpt-image-2.6", character["default_model"])
	assert.Equal(t, "dual_sheet", character["default_view_mode"])
	assert.Equal(t, float64(4), character["max_reference_images"])
	assert.Equal(t, []any{
		"portrait",
		"multiview_6",
		"outfit_sheet",
		"grey_studio_4",
		"white_grid_6",
		"classic_sheet",
		"dual_sheet",
		"turnaround_3",
		"multiview_8",
		"expression_4",
	}, character["view_modes"])
	assert.Equal(t, []any{"front", "half", "full", "side_full"}, character["reference_slots"])
	assert.Equal(t, []any{"closeup", "half_body", "full_body"}, character["framings"])

	modelsRaw := character["models"].([]any)
	require.NotEmpty(t, modelsRaw)
	assert.Equal(t, "gpt-image-2.6", modelsRaw[0].(map[string]any)["id"])
	modelByID := map[string]map[string]any{}
	for _, entry := range modelsRaw {
		item := entry.(map[string]any)
		modelByID[item["id"].(string)] = item
	}
	assert.Equal(t, true, modelByID["nano-banana-3"]["available"])
	assert.Equal(t, true, modelByID["gpt-image-2.6"]["available"])
	assert.Equal(t, []any{"flare", "sunburst"}, modelByID["gpt-image-2.6"]["versions"])
	assert.Equal(t, "flare", modelByID["gpt-image-2.6"]["default_version"])
	assert.Equal(t, true, modelByID["seedream-5-5"]["available"])
	assert.Equal(t, false, modelByID["nano-banana-2"]["available"])
	assert.Equal(t, false, modelByID["nano-banana-pro"]["available"])
}

func TestInfluencerCLICharacterDesignViewsModelsReferencesAndReplay(t *testing.T) {
	engine := setupInfluencerCharacterDesignAPI(t)
	pngData := influencerPresetTestPNG(t, 16, 9)
	frontURL := createInfluencerCLIImageUpload(t, 41, "uploads/design-front.png", pngData)
	halfURL := createInfluencerCLIImageUpload(t, 41, "uploads/design-half.png", pngData)
	fullURL := createInfluencerCLIImageUpload(t, 41, "uploads/design-full.png", pngData)
	sideFullURL := createInfluencerCLIImageUpload(t, 41, "uploads/design-side-full.png", pngData)

	t.Run("all five view modes and models", func(t *testing.T) {
		cases := []struct {
			name           string
			payload        gin.H
			wantModel      string
			wantResolution string
			wantPath       string
			wantPromptPart string
			checkBody      func(t *testing.T, out map[string]any)
		}{
			{
				name: "portrait with framing and ratio",
				payload: gin.H{
					"request_id":   "design-portrait-1",
					"model":        "nano-banana-3",
					"view_mode":    "portrait",
					"aspect_ratio": "9:16",
					"framing":      "full_body",
					"resolution":   "1K",
					"prompt":       "cool minimalist creator in tailored coat",
				},
				wantModel:      "nano-banana-3",
				wantResolution: "1K",
				wantPath:       "/pg/images/generations",
				wantPromptPart: "head-to-toe full-body fashion portrait framing",
				checkBody: func(t *testing.T, out map[string]any) {
					assert.Equal(t, "9:16", out["aspect_ratio"])
					assert.Equal(t, "1K", out["resolution"])
					assert.Equal(t, float64(1), out["n"])
				},
			},
			{
				name: "dual_sheet with gpt-image-2.6 2K",
				payload: gin.H{
					"request_id": "design-dual-2",
					"model":      "gpt-image-2.6",
					"view_mode":  "dual_sheet",
					"resolution": "2k",
					"prompt":     "studio portrait of sweet streamer",
				},
				wantModel:      "gpt-image-2.6",
				wantResolution: "2K",
				wantPath:       "/pg/images/generations",
				wantPromptPart: "2 side-by-side views",
				checkBody: func(t *testing.T, out map[string]any) {
					assert.Equal(t, "16:9", out["size"])
					assert.Equal(t, "2k", out["resolution"])
					assert.Equal(t, "flare", out["version"])
					assert.Equal(t, float64(1), out["n"])
				},
			},
			{
				name: "turnaround_3 defaults to 2K",
				payload: gin.H{
					"request_id": "design-turn3-3",
					"model":      "nano-banana-3",
					"view_mode":  "turnaround_3",
					"prompt":     "streetwear dancer",
				},
				wantModel:      "nano-banana-3",
				wantResolution: "2K",
				wantPath:       "/pg/images/generations",
				wantPromptPart: "3-view full-body turnaround",
				checkBody: func(t *testing.T, out map[string]any) {
					assert.Equal(t, "16:9", out["aspect_ratio"])
					assert.Equal(t, "2K", out["resolution"])
				},
			},
			{
				name: "expression_4 on seedream-5-5",
				payload: gin.H{
					"request_id": "design-expr4-4",
					"model":      "seedream-5-5",
					"view_mode":  "expression_4",
					"prompt":     "radiant studio host",
				},
				wantModel:      "seedream-5-5",
				wantResolution: "2K",
				wantPath:       "/pg/images/generations",
				wantPromptPart: "2x2 chest-up expression grid",
				checkBody: func(t *testing.T, out map[string]any) {
					assert.Equal(t, "2K", out["size"])
					assert.Equal(t, float64(1), out["n"])
					assert.NotContains(t, out, "image_urls")
				},
			},
			{
				name: "multiview_8 auto-picks gpt-image-2.6 at 2K",
				payload: gin.H{
					"request_id": "design-mv8-5",
					"view_mode":  "multiview_8",
					"prompt":     "silk evening look",
				},
				wantModel:      "gpt-image-2.6",
				wantResolution: "2K",
				wantPath:       "/pg/images/generations",
				wantPromptPart: "8-panel 360-degree",
				checkBody: func(t *testing.T, out map[string]any) {
					assert.Equal(t, "16:9", out["size"])
					assert.Equal(t, "2k", out["resolution"])
					assert.Equal(t, "flare", out["version"])
					assert.Contains(t, out["prompt"], "HEADLESS")
				},
			},
			{
				name: "multiview_6 defaults to 3:2 and 2K with headless bottom row",
				payload: gin.H{
					"request_id": "design-mv6-5b",
					"model":      "gpt-image-2.6",
					"view_mode":  "multiview_6",
					"prompt":     "tailored jacket",
				},
				wantModel:      "gpt-image-2.6",
				wantResolution: "2K",
				wantPath:       "/pg/images/generations",
				wantPromptPart: "3:2 6-panel character reference sheet",
				checkBody: func(t *testing.T, out map[string]any) {
					assert.Equal(t, "3:2", out["size"])
					assert.Equal(t, "2k", out["resolution"])
					assert.Contains(t, out["prompt"], "ALL HEADLESS")
				},
			},
			{
				name: "classic_sheet defaults to 4:3 and 2K with headless center row",
				payload: gin.H{
					"request_id": "design-cls-5c",
					"model":      "nano-banana-3",
					"view_mode":  "classic_sheet",
					"prompt":     "studio coat",
				},
				wantModel:      "nano-banana-3",
				wantResolution: "2K",
				wantPath:       "/pg/images/generations",
				wantPromptPart: "4:3 classic 3-column character sheet",
				checkBody: func(t *testing.T, out map[string]any) {
					assert.Equal(t, "4:3", out["aspect_ratio"])
					assert.Equal(t, "2K", out["resolution"])
					assert.Contains(t, out["prompt"], "ALL HEADLESS")
				},
			},
			{
				name: "4-angle reference_images with side_full and identity lock",
				payload: gin.H{
					"request_id":    "design-refs-6",
					"model":         "nano-banana-3",
					"view_mode":     "turnaround_3",
					"identity_lock": true,
					"prompt":        "preserve face and outfit",
					"reference_images": []gin.H{
						{"url": frontURL, "slot": "front"},
						{"url": halfURL, "slot": "half"},
						{"url": fullURL, "slot": "full"},
						{"url": sideFullURL, "slot": "side_full"},
					},
				},
				wantModel:      "nano-banana-3",
				wantResolution: "2K",
				wantPath:       "/pg/images/edits",
				wantPromptPart: "side-profile full-body posture",
				checkBody: func(t *testing.T, out map[string]any) {
					assert.Equal(t, []any{frontURL, halfURL, fullURL, sideFullURL}, out["image_urls"])
					assert.Contains(t, out["prompt"], "identity lock")
				},
			},
			{
				name: "reference_images style inspiration mode without identity lock",
				payload: gin.H{
					"request_id":    "design-style-7",
					"model":         "gpt-image-2.6",
					"view_mode":     "dual_sheet",
					"identity_lock": false,
					"reference_images": []gin.H{
						{"url": frontURL, "slot": "front"},
						{"url": sideFullURL, "slot": "side_full"},
					},
				},
				wantModel:      "gpt-image-2.6",
				wantResolution: "1K",
				wantPath:       "/pg/images/edits",
				wantPromptPart: "style inspiration only",
				checkBody: func(t *testing.T, out map[string]any) {
					assert.NotContains(t, out["prompt"], "identity lock")
					assert.Equal(t, []any{frontURL, sideFullURL}, out["image_urls"])
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				recorder, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", tc.payload)
				require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
				data := response["data"].(map[string]any)
				taskID := data["task_id"].(string)

				input := data["input"].(map[string]any)
				assert.Equal(t, tc.wantModel, input["model"])
				assert.Equal(t, tc.wantResolution, input["resolution"])

				var saved model.Task
				require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&saved).Error)
				assert.Equal(t, tc.wantModel, saved.Properties.OriginModelName)
				assert.Equal(t, tc.wantPath, saved.PrivateData.GenerationQueue.Path)
				require.NotNil(t, saved.PrivateData.GenerationQueue.Routing)
				assert.Equal(t, model.GenerationRoutingGroup, saved.PrivateData.GenerationQueue.Routing.Mode)
				assert.Equal(t, []string{"default"}, saved.PrivateData.GenerationQueue.Routing.Groups)

				var body map[string]any
				require.NoError(t, common.Unmarshal(saved.PrivateData.GenerationQueue.Body, &body))
				assert.Contains(t, body["prompt"], tc.wantPromptPart)
				tc.checkBody(t, body)

				_, taskResp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks/"+taskID, nil)
				fetchedInput := taskResp["data"].(map[string]any)["input"].(map[string]any)
				assert.Equal(t, tc.wantModel, fetchedInput["model"])
				assert.Equal(t, tc.wantResolution, fetchedInput["resolution"])
			})
		}
	})

	t.Run("idempotency replay and conflict", func(t *testing.T) {
		payload := gin.H{
			"request_id": "design-replay-check",
			"model":      "nano-banana-3",
			"view_mode":  "dual_sheet",
			"prompt":     "first prompt",
		}
		rec1, resp1 := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", payload)
		require.Equal(t, http.StatusOK, rec1.Code, rec1.Body.String())
		taskID := resp1["data"].(map[string]any)["task_id"]

		rec2, resp2 := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", payload)
		require.Equal(t, http.StatusOK, rec2.Code, rec2.Body.String())
		assert.Equal(t, taskID, resp2["data"].(map[string]any)["task_id"])
		assert.Equal(t, true, resp2["data"].(map[string]any)["replayed"])

		payload["prompt"] = "changed prompt"
		rec3, resp3 := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", payload)
		assert.Equal(t, http.StatusConflict, rec3.Code)
		assert.Equal(t, "creation_request_conflict", resp3["code"])
	})

	t.Run("validation rejects invalid inputs", func(t *testing.T) {
		invalidCases := []struct {
			name    string
			payload gin.H
		}{
			{
				name: "more than 4 reference images",
				payload: gin.H{
					"request_id": "invalid-5refs-1",
					"model":      "nano-banana-3",
					"reference_images": []gin.H{
						{"url": frontURL, "slot": "front"},
						{"url": halfURL, "slot": "half"},
						{"url": fullURL, "slot": "full"},
						{"url": sideFullURL, "slot": "side_full"},
						{"url": frontURL},
					},
				},
			},
			{
				name: "duplicate slot",
				payload: gin.H{
					"request_id": "invalid-dupslot-2",
					"model":      "nano-banana-3",
					"reference_images": []gin.H{
						{"url": sideFullURL, "slot": "side_full"},
						{"url": fullURL, "slot": "side_full"},
					},
				},
			},
			{
				name: "unsupported slot",
				payload: gin.H{
					"request_id": "invalid-badslot-3",
					"model":      "nano-banana-3",
					"reference_images": []gin.H{
						{"url": frontURL, "slot": "back"},
					},
				},
			},
			{
				name: "seedream-5-5 rejects reference images",
				payload: gin.H{
					"request_id": "invalid-seedream-ref-4",
					"model":      "seedream-5-5",
					"prompt":     "host portrait",
					"reference_images": []gin.H{
						{"url": frontURL, "slot": "front"},
					},
				},
			},
			{
				name: "unsupported resolution 4K",
				payload: gin.H{
					"request_id": "invalid-res-4k-5",
					"model":      "nano-banana-3",
					"resolution": "4K",
					"prompt":     "host portrait",
				},
			},
			{
				name: "mismatched aspect_ratio for turnaround_3",
				payload: gin.H{
					"request_id":   "invalid-ratio-6",
					"model":        "nano-banana-3",
					"view_mode":    "turnaround_3",
					"aspect_ratio": "3:4",
					"prompt":       "host portrait",
				},
			},
			{
				name: "framing rejected on dual_sheet",
				payload: gin.H{
					"request_id": "invalid-framing-7",
					"model":      "nano-banana-3",
					"view_mode":  "dual_sheet",
					"framing":    "full_body",
					"prompt":     "host portrait",
				},
			},
			{
				name: "conflicting prompt and brief",
				payload: gin.H{
					"request_id": "invalid-conflict-8",
					"model":      "nano-banana-3",
					"prompt":     "one",
					"brief":      "two",
				},
			},
			{
				name: "both image_url and reference_images",
				payload: gin.H{
					"request_id": "invalid-both-img-9",
					"model":      "nano-banana-3",
					"image_url":  frontURL,
					"reference_images": []gin.H{
						{"url": halfURL, "slot": "half"},
					},
				},
			},
		}

		for _, tc := range invalidCases {
			t.Run(tc.name, func(t *testing.T) {
				rec, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", tc.payload)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			})
		}
	})
}

func TestInfluencerDesignDispatchRejectsExpiredReference(t *testing.T) {
	engine := setupInfluencerCharacterDesignAPI(t)
	pngData := influencerPresetTestPNG(t, 16, 9)
	refURL := createInfluencerCLIImageUpload(t, 41, "uploads/design-expire.png", pngData)

	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
		"request_id": "design-dispatch-expire-1",
		"model":      "nano-banana-3",
		"view_mode":  "dual_sheet",
		"reference_images": []gin.H{
			{"url": refURL, "slot": "side_full"},
		},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	taskID := resp["data"].(map[string]any)["task_id"].(string)

	var task model.Task
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&task).Error)
	task.Status = model.TaskStatusClaimed
	require.NoError(t, task.Update())

	require.NoError(t, model.DB.Model(&model.File{}).Where("file_url = ?", refURL).Update("expires_at", time.Now().Add(-time.Minute)).Error)

	ok := prepareInfluencerDesignDispatch(context.Background(), nil, &task, task.PrivateData.GenerationQueue)
	assert.False(t, ok)

	var failed model.Task
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&failed).Error)
	assert.EqualValues(t, model.TaskStatusFailure, failed.Status)
	assert.Contains(t, failed.FailReason, "参考照片已过期或不可用")
}

func TestInfluencerCLILiveNanoBananaModelsOptionsAndDispatch(t *testing.T) {
	engine := setupInfluencerCharacterDesignAPI(t)

	// Replace default test bindings with the live Nano Banana lineup:
	// nano-banana-2-lite + nano-banana-2-1 enabled; nano-banana-3/2/pro disabled.
	require.NoError(t, model.DB.Where("model IN ?", []string{"nano-banana-3", "nano-banana-2", "nano-banana-pro"}).Delete(&model.Ability{}).Error)
	liveChannel := model.Channel{
		Id:            3,
		Name:          "live-nano-banana-channel",
		Type:          constant.ChannelTypeOpenAI,
		Status:        common.ChannelStatusEnabled,
		Models:        "nano-banana-2-lite,nano-banana-2-1",
		Group:         "default",
		OtherSettings: `{"image_capabilities":{"nano-banana-2-lite":{"operations":["text_to_image","image_to_image"],"edits_protocol":"image_urls_json","size_mode":"ratio"},"nano-banana-2-1":{"operations":["text_to_image"],"edits_protocol":"none","size_mode":"ratio"}}}`,
	}
	require.NoError(t, model.DB.Create(&liveChannel).Error)
	for _, modelName := range []string{"nano-banana-2-lite", "nano-banana-2-1"} {
		require.NoError(t, model.DB.Create(&model.Ability{
			Group:     "default",
			Model:     modelName,
			ChannelId: liveChannel.Id,
			Enabled:   true,
		}).Error)
	}
	withTieredBillingConfig(t, map[string]string{
		"gpt-image-2.6":   "tiered_expr",
		"nano-banana-2-1": "tiered_expr",
		"seedream-5-5":    "tiered_expr",
	}, map[string]string{
		"gpt-image-2.6":   `tier("flare", u("resolution") == "2K" ? 0.08 : 0.04) * u("image_count")`,
		"nano-banana-2-1": `tier("ext", u("resolution") == "2K" ? 0.051 : 0.034) * u("image_count")`,
		"seedream-5-5":    `tier("default", u("size") == "2K" ? 0.035 : 0.02) * u("image_count")`,
	})

	recOpt, respOpt := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options", nil)
	require.Equal(t, http.StatusOK, recOpt.Code, recOpt.Body.String())
	charData := respOpt["data"].(map[string]any)["character"].(map[string]any)
	modelsByID := map[string]map[string]any{}
	for _, entry := range charData["models"].([]any) {
		item := entry.(map[string]any)
		modelsByID[item["id"].(string)] = item
	}

	nbLite := modelsByID["nano-banana-2-lite"]
	require.NotNil(t, nbLite)
	assert.Equal(t, true, nbLite["available"])
	assert.Equal(t, true, nbLite["supports_reference"])
	assert.Equal(t, float64(4), nbLite["max_reference_images"])
	assert.Equal(t, []any{"1K"}, nbLite["resolutions"])
	assert.Equal(t, "1K", nbLite["default_resolution"])

	nb21 := modelsByID["nano-banana-2-1"]
	require.NotNil(t, nb21)
	assert.Equal(t, true, nb21["available"])
	assert.Equal(t, false, nb21["supports_reference"])
	assert.Equal(t, float64(0), nb21["max_reference_images"])
	assert.Equal(t, []any{"1K", "2K"}, nb21["resolutions"])
	assert.Equal(t, "2K", nb21["default_resolution"])

	assert.Equal(t, false, modelsByID["nano-banana-3"]["available"])
	assert.Equal(t, false, modelsByID["nano-banana-2"]["available"])
	assert.Equal(t, false, modelsByID["nano-banana-pro"]["available"])

	pngData := influencerPresetTestPNG(t, 16, 9)
	frontURL := createInfluencerCLIImageUpload(t, 41, "uploads/nb-front.png", pngData)
	sideFullURL := createInfluencerCLIImageUpload(t, 41, "uploads/nb-side-full.png", pngData)

	adaptor := &sora.TaskAdaptor{}
	verifyRelayValidate := func(t *testing.T, modelName, reqPath string, rawBody []byte) {
		t.Helper()
		relayPath := strings.Replace(reqPath, "/pg/", "/v1/", 1)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, relayPath, bytes.NewReader(rawBody))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			OriginModelName: modelName,
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		taskErr := adaptor.ValidateRequestAndSetAction(c, info)
		require.Nil(t, taskErr, "sora adaptor rejected %s %s payload: %s", modelName, relayPath, string(rawBody))
	}

	t.Run("nano-banana-2-lite text turnaround_3 omits resolution and settles to 1K", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id": "live-nb-lite-text-1",
			"model":      "nano-banana-2-lite",
			"view_mode":  "turnaround_3",
			"prompt":     "minimalist studio streamer",
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		data := resp["data"].(map[string]any)
		assert.Equal(t, "1K", data["input"].(map[string]any)["resolution"])

		var saved model.Task
		require.NoError(t, model.DB.Where("task_id = ?", data["task_id"]).First(&saved).Error)
		assert.Equal(t, "/pg/images/generations", saved.PrivateData.GenerationQueue.Path)

		var body map[string]any
		require.NoError(t, common.Unmarshal(saved.PrivateData.GenerationQueue.Body, &body))
		assert.Equal(t, "nano-banana-2-lite", body["model"])
		assert.Equal(t, "16:9", body["aspect_ratio"])
		assert.NotContains(t, body, "resolution")
		verifyRelayValidate(t, "nano-banana-2-lite", saved.PrivateData.GenerationQueue.Path, saved.PrivateData.GenerationQueue.Body)
	})

	t.Run("nano-banana-2-lite reference dual_sheet routes to edits with image_urls", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id":    "live-nb-lite-ref-2",
			"model":         "nano-banana-2-lite",
			"view_mode":     "dual_sheet",
			"identity_lock": true,
			"prompt":        "clean studio portrait",
			"reference_images": []gin.H{
				{"url": frontURL, "slot": "front"},
				{"url": sideFullURL, "slot": "side_full"},
			},
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		data := resp["data"].(map[string]any)

		var saved model.Task
		require.NoError(t, model.DB.Where("task_id = ?", data["task_id"]).First(&saved).Error)
		assert.Equal(t, "/pg/images/edits", saved.PrivateData.GenerationQueue.Path)

		var body map[string]any
		require.NoError(t, common.Unmarshal(saved.PrivateData.GenerationQueue.Body, &body))
		assert.Equal(t, []any{frontURL, sideFullURL}, body["image_urls"])
		assert.Equal(t, "16:9", body["aspect_ratio"])
		assert.NotContains(t, body, "resolution")
		verifyRelayValidate(t, "nano-banana-2-lite", saved.PrivateData.GenerationQueue.Path, saved.PrivateData.GenerationQueue.Body)
	})

	t.Run("nano-banana-2-1 dispatches 1K dual_sheet and 2K expression_4 with size and resolution", func(t *testing.T) {
		rec1K, resp1K := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id": "live-nb-21-1k-1",
			"model":      "nano-banana-2-1",
			"view_mode":  "dual_sheet",
			"prompt":     "radiant studio host",
		})
		require.Equal(t, http.StatusOK, rec1K.Code, rec1K.Body.String())
		data1K := resp1K["data"].(map[string]any)
		assert.Equal(t, "1K", data1K["input"].(map[string]any)["resolution"])

		var saved1K model.Task
		require.NoError(t, model.DB.Where("task_id = ?", data1K["task_id"]).First(&saved1K).Error)
		assert.Equal(t, "/pg/images/generations", saved1K.PrivateData.GenerationQueue.Path)

		var body1K map[string]any
		require.NoError(t, common.Unmarshal(saved1K.PrivateData.GenerationQueue.Body, &body1K))
		assert.Equal(t, "nano-banana-2-1", body1K["model"])
		assert.Equal(t, "16:9", body1K["size"])
		assert.Equal(t, "1K", body1K["resolution"])
		assert.NotContains(t, body1K, "aspect_ratio")
		assert.NotContains(t, body1K, "image_urls")
		verifyRelayValidate(t, "nano-banana-2-1", saved1K.PrivateData.GenerationQueue.Path, saved1K.PrivateData.GenerationQueue.Body)

		rec2K, resp2K := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id": "live-nb-21-2k-2",
			"model":      "nano-banana-2-1",
			"view_mode":  "expression_4",
			"prompt":     "playful studio expressions",
		})
		require.Equal(t, http.StatusOK, rec2K.Code, rec2K.Body.String())
		data2K := resp2K["data"].(map[string]any)
		assert.Equal(t, "2K", data2K["input"].(map[string]any)["resolution"])

		var saved2K model.Task
		require.NoError(t, model.DB.Where("task_id = ?", data2K["task_id"]).First(&saved2K).Error)
		var body2K map[string]any
		require.NoError(t, common.Unmarshal(saved2K.PrivateData.GenerationQueue.Body, &body2K))
		assert.Equal(t, "1:1", body2K["size"])
		assert.Equal(t, "2K", body2K["resolution"])
		verifyRelayValidate(t, "nano-banana-2-1", saved2K.PrivateData.GenerationQueue.Path, saved2K.PrivateData.GenerationQueue.Body)
	})

	t.Run("rejects incompatible resolutions and references", func(t *testing.T) {
		recLiteRes, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id": "live-nb-lite-bad-res",
			"model":      "nano-banana-2-lite",
			"resolution": "2K",
			"prompt":     "studio portrait",
		})
		assert.Equal(t, http.StatusBadRequest, recLiteRes.Code)

		rec21Ref, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id": "live-nb-21-bad-ref",
			"model":      "nano-banana-2-1",
			"prompt":     "studio portrait",
			"reference_images": []gin.H{
				{"url": frontURL, "slot": "front"},
			},
		})
		assert.Equal(t, http.StatusBadRequest, rec21Ref.Code)
	})
}

func TestInfluencerCLIOptionsIncludesStyling(t *testing.T) {
	engine := setupInfluencerCharacterDesignAPI(t)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group:     "default",
		Model:     "nano-banana-2-lite",
		ChannelId: 2,
		Enabled:   true,
	}).Error)

	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), `"group"`)

	data := resp["data"].(map[string]any)
	availability := data["availability"].(map[string]any)
	assert.Equal(t, true, availability["styling"])

	styling := data["styling"].(map[string]any)
	stylingTax, okTax := styling["taxonomy"].(map[string]any)
	require.True(t, okTax)
	assert.NotEmpty(t, stylingTax["categories"])
	assert.Equal(t, influencer.StylingETag(), styling["taxonomy_etag"])
	assert.Equal(t, "gpt-image-2.6", styling["default_model"])
	assert.Equal(t, []any{"styling", "retouch"}, styling["modes"])
	assert.Equal(t, []any{"auto", "1:1", "3:2", "2:3", "4:3", "3:4", "5:4", "4:5", "16:9", "9:16", "21:9"}, styling["aspect_ratios"])
	assert.Equal(t, "auto", styling["default_aspect_ratio"])
	assert.Equal(t, "half_body", styling["default_framing"])
	assert.Equal(t, float64(10), styling["max_subject_images"])
	assert.Equal(t, float64(len(stylingAllowedRefSlots)), styling["max_reference_images"])
	assert.Equal(t, true, styling["retouch_supports_multiple_references"])
	assert.Equal(t, float64(maxStylingRetouchReferences), styling["retouch_max_reference_images"])
	assert.Equal(t, float64(maxStylingRetouchTotalImages), styling["retouch_max_total_images"])
	assert.Equal(t, float64(maxStylingPromptRunes), styling["max_prompt_characters"])
	assert.Equal(t, []any{"costume", "pose", "scene", "style", "lighting", "accessory", "furniture", "animal", "hair", "makeup"}, styling["reference_slots"])

	modelsByID := map[string]map[string]any{}
	for _, raw := range styling["models"].([]any) {
		item := raw.(map[string]any)
		modelsByID[item["id"].(string)] = item
	}
	gpt26 := modelsByID["gpt-image-2.6"]
	require.NotNil(t, gpt26)
	assert.Equal(t, true, gpt26["available"])
	assert.Equal(t, []any{"flare", "sunburst"}, gpt26["versions"])
	assert.Equal(t, "flare", gpt26["default_version"])
	assert.Equal(t, []any{"1K", "2K"}, gpt26["resolutions"])
	assert.Equal(t, []any{"auto", "1:1", "3:2", "2:3", "4:3", "3:4", "5:4", "4:5", "16:9", "9:16", "21:9"}, gpt26["aspect_ratios"])
	assert.Equal(t, float64(16), gpt26["max_reference_images"])

	assert.Equal(t, true, modelsByID["nano-banana-3"]["available"])
	assert.Equal(t, []any{"1K", "2K"}, modelsByID["nano-banana-3"]["resolutions"])
	assert.Equal(t, []any{"auto", "1:1", "3:2", "2:3", "4:3", "3:4", "5:4", "4:5", "16:9", "9:16", "21:9"}, modelsByID["nano-banana-3"]["aspect_ratios"])
	assert.Equal(t, true, modelsByID["nano-banana-2-lite"]["available"])
	assert.Equal(t, []any{"1K"}, modelsByID["nano-banana-2-lite"]["resolutions"])
	assert.Equal(t, []any{"auto", "3:4", "9:16", "1:1", "16:9"}, modelsByID["nano-banana-2-lite"]["aspect_ratios"])
	assert.Equal(t, false, modelsByID["nano-banana-2"]["available"])
	assert.Equal(t, false, modelsByID["nano-banana-pro"]["available"])
}

func TestInfluencerCLIStylingSubmitReplayTasksDispatchAndHandoff(t *testing.T) {
	engine := setupInfluencerCharacterDesignAPI(t)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group:     "default",
		Model:     "nano-banana-2-lite",
		ChannelId: 2,
		Enabled:   true,
	}).Error)

	pngData := influencerPresetTestPNG(t, 16, 9)
	subjectURL := createInfluencerCLIImageUpload(t, 41, "uploads/styling-bare-face.png", pngData)
	cdnFurnitureURL := "https://files.omnimux.ai/reference-templates/shisei/v1/furniture/grey/w900/furniture_F024_front.webp"
	cdnAnimalURL := "https://files.omnimux.ai/reference-templates/shisei/v1/animal/plain/w900/animal_A004_front.webp"

	adaptor := &sora.TaskAdaptor{}
	verifyRelayValidateAndBuild := func(t *testing.T, modelName, reqPath string, rawBody []byte) map[string]any {
		t.Helper()
		relayPath := strings.Replace(reqPath, "/pg/", "/v1/", 1)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, relayPath, bytes.NewReader(rawBody))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			OriginModelName: modelName,
			RequestURLPath:  relayPath,
			ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: modelName},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		taskErr := adaptor.ValidateRequestAndSetAction(c, info)
		require.Nil(t, taskErr, "sora adaptor rejected %s %s payload: %s", modelName, relayPath, string(rawBody))

		reader, buildErr := adaptor.BuildRequestBody(c, info)
		require.NoError(t, buildErr, "sora adaptor BuildRequestBody failed for %s", modelName)
		var buf bytes.Buffer
		_, readErr := buf.ReadFrom(reader)
		require.NoError(t, readErr)
		var built map[string]any
		require.NoError(t, common.Unmarshal(buf.Bytes(), &built))
		_, hasGroup := built["group"]
		assert.False(t, hasGroup, "upstream built payload must omit gateway group for %s", modelName)
		return built
	}

	var stylingTaskID string
	submitPayload := gin.H{
		"request_id":     "cli-styling-sunburst-1",
		"model":          "gpt-image-2.6",
		"model_version":  "sunburst",
		"resolution":     "2K",
		"aspect_ratio":   "3:4",
		"framing":        "half_body",
		"preset_id":      "styling-new-chinese-chic",
		"subject_images": []string{subjectURL},
		"references": []gin.H{
			{"slot": "costume", "url": "/api/reference-templates/costume-new-chinese/asset/front", "title": "New Chinese silk"},
			{"slot": "furniture", "url": cdnFurnitureURL},
			{"slot": "animal", "url": cdnAnimalURL},
		},
		"selection": gin.H{"makeup": []string{"soft_glam"}},
		"prompt":    "Preserve mole under left eye.",
	}

	t.Run("submit sunburst 2K, tasks filter, idempotent replay & dispatch expansion", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", submitPayload)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		data := resp["data"].(map[string]any)
		stylingTaskID = data["task_id"].(string)
		assert.Equal(t, "styling", data["kind"])

		input := data["input"].(map[string]any)
		assert.Equal(t, "gpt-image-2.6", input["model"])
		assert.Equal(t, "sunburst", input["model_version"])
		assert.Equal(t, "2K", input["resolution"])
		assert.Equal(t, "3:4", input["aspect_ratio"])
		assert.Equal(t, "half_body", input["framing"])
		assert.Equal(t, "styling-new-chinese-chic", input["preset_id"])
		assert.Equal(t, "Preserve mole under left eye.", input["prompt"])
		assert.Equal(t, []any{subjectURL}, input["subject_images"])
		assert.Len(t, input["references"], 3)

		var saved model.Task
		require.NoError(t, model.DB.Where("task_id = ?", stylingTaskID).First(&saved).Error)
		assert.Equal(t, ActionInfluencerSheet, saved.Action)
		assert.Equal(t, "/pg/images/edits", saved.PrivateData.GenerationQueue.Path)

		var out map[string]any
		require.NoError(t, common.Unmarshal(saved.PrivateData.GenerationQueue.Body, &out))
		_, hasQueueGroup := out["group"]
		assert.False(t, hasQueueGroup)
		assert.Equal(t, "gpt-image-2.6", out["model"])
		assert.Equal(t, "sunburst", out["version"])
		assert.Equal(t, "2k", out["resolution"])
		assert.Equal(t, "3:4", out["size"])
		assert.Equal(t, float64(1), out["n"])
		assert.Equal(t, []any{
			subjectURL,
			referencetemplates.TemplateSentinelURL("costume-new-chinese", "front"),
			cdnFurnitureURL,
			cdnAnimalURL,
		}, out["image_urls"])
		assert.Contains(t, out["prompt"], "Furniture: include the piece")
		assert.Contains(t, out["prompt"], "Animal: include the animal")
		verifyRelayValidateAndBuild(t, "gpt-image-2.6", saved.PrivateData.GenerationQueue.Path, saved.PrivateData.GenerationQueue.Body)

		// Replay returns same task_id; mismatched payload triggers 409 conflict.
		recReplay, respReplay := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", submitPayload)
		require.Equal(t, http.StatusOK, recReplay.Code, recReplay.Body.String())
		assert.Equal(t, stylingTaskID, respReplay["data"].(map[string]any)["task_id"])

		conflictPayload := gin.H{
			"request_id":     "cli-styling-sunburst-1",
			"model":          "gpt-image-2.6",
			"subject_images": []string{subjectURL},
			"prompt":         "Changed prompt triggers conflict.",
		}
		recConflict, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", conflictPayload)
		assert.Equal(t, http.StatusConflict, recConflict.Code)

		// GET /tasks?kind=styling lists it; GET /characters excludes styling tasks.
		recTasks, respTasks := influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks?kind=styling", nil)
		require.Equal(t, http.StatusOK, recTasks.Code, recTasks.Body.String())
		taskItems := respTasks["data"].(map[string]any)["items"].([]any)
		require.Len(t, taskItems, 1)
		assert.Equal(t, stylingTaskID, taskItems[0].(map[string]any)["task_id"])

		recChars, respChars := influencerCLIAPIRequest(t, engine, http.MethodGet, "/characters", nil)
		require.Equal(t, http.StatusOK, recChars.Code)
		assert.Empty(t, respChars["data"].(map[string]any)["items"])

		// Queue pre-dispatch expands sentinel URI to data URL and preserves trusted CDN URLs.
		saved.Status = model.TaskStatusClaimed
		require.NoError(t, saved.Update())
		cDispatch, _ := gin.CreateTestContext(httptest.NewRecorder())
		cDispatch.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(saved.PrivateData.GenerationQueue.Body))
		require.True(t, prepareInfluencerStylingDispatch(context.Background(), cDispatch, &saved, saved.PrivateData.GenerationQueue))

		var expanded map[string]any
		require.NoError(t, common.Unmarshal(saved.PrivateData.GenerationQueue.Body, &expanded))
		expandedURLs := expanded["image_urls"].([]any)
		require.Len(t, expandedURLs, 4)
		assert.Equal(t, subjectURL, expandedURLs[0])
		assert.True(t, strings.HasPrefix(expandedURLs[1].(string), "data:image/webp;base64,"))
		assert.Equal(t, cdnFurnitureURL, expandedURLs[2])
		assert.Equal(t, cdnAnimalURL, expandedURLs[3])
	})

	t.Run("all non-gpt styling models wire mapping, tiered billing, and no group leak", func(t *testing.T) {
		for _, extraModel := range []string{"nano-banana-2", "nano-banana-pro"} {
			require.NoError(t, model.DB.Create(&model.Ability{
				Group:     "default",
				Model:     extraModel,
				ChannelId: 2,
				Enabled:   true,
			}).Error)
		}
		withTieredBillingConfig(t, map[string]string{
			"nano-banana-3":      "tiered_expr",
			"gpt-image-2.6":      "tiered_expr",
			"nano-banana-2-lite": "tiered_expr",
			"nano-banana-2":      "tiered_expr",
			"nano-banana-pro":    "tiered_expr",
		}, map[string]string{
			"nano-banana-3":      `tier("ext", u("resolution") == "2K" ? 0.08 : 0.04) * u("image_count")`,
			"gpt-image-2.6":      `tier("flare", u("resolution") == "2K" ? 0.08 : 0.04) * u("image_count")`,
			"nano-banana-2-lite": `tier("default", 0.02) * u("image_count")`,
			"nano-banana-2":      `tier("default", u("resolution") == "2K" ? 0.06 : 0.03) * u("image_count")`,
			"nano-banana-pro":    `tier("default", u("resolution") == "2K" ? 0.08 : 0.04) * u("image_count")`,
		})

		recNB3, respNB3 := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "cli-styling-nb3-1",
			"model":          "nano-banana-3",
			"resolution":     "2K",
			"aspect_ratio":   "9:16",
			"subject_images": []string{subjectURL},
			"selection":      gin.H{"makeup": []string{"fresh_daily"}},
		})
		require.Equal(t, http.StatusOK, recNB3.Code, recNB3.Body.String())
		nb3ID := respNB3["data"].(map[string]any)["task_id"].(string)
		var nb3Task model.Task
		require.NoError(t, model.DB.Where("task_id = ?", nb3ID).First(&nb3Task).Error)
		var nb3Out map[string]any
		require.NoError(t, common.Unmarshal(nb3Task.PrivateData.GenerationQueue.Body, &nb3Out))
		_, hasNB3Group := nb3Out["group"]
		assert.False(t, hasNB3Group)
		assert.Equal(t, "2K", nb3Out["resolution"])
		assert.Equal(t, "9:16", nb3Out["aspect_ratio"])
		verifyRelayValidateAndBuild(t, "nano-banana-3", nb3Task.PrivateData.GenerationQueue.Path, nb3Task.PrivateData.GenerationQueue.Body)

		recLite, respLite := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "cli-styling-lite-1",
			"model":          "nano-banana-2-lite",
			"resolution":     "1K",
			"aspect_ratio":   "3:4",
			"subject_images": []string{subjectURL},
			"prompt":         "Natural indoor window glow",
		})
		require.Equal(t, http.StatusOK, recLite.Code, recLite.Body.String())
		liteID := respLite["data"].(map[string]any)["task_id"].(string)
		var liteTask model.Task
		require.NoError(t, model.DB.Where("task_id = ?", liteID).First(&liteTask).Error)
		var liteOut map[string]any
		require.NoError(t, common.Unmarshal(liteTask.PrivateData.GenerationQueue.Body, &liteOut))
		_, hasLiteGroup := liteOut["group"]
		assert.False(t, hasLiteGroup)
		assert.Equal(t, "3:4", liteOut["aspect_ratio"])
		assert.NotContains(t, liteOut, "resolution")
		verifyRelayValidateAndBuild(t, "nano-banana-2-lite", liteTask.PrivateData.GenerationQueue.Path, liteTask.PrivateData.GenerationQueue.Body)

		for _, m := range []string{"nano-banana-2", "nano-banana-pro"} {
			recM, respM := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
				"request_id":     "cli-styling-" + m + "-1",
				"model":          m,
				"resolution":     "2K",
				"aspect_ratio":   "3:4",
				"subject_images": []string{subjectURL},
				"prompt":         "Warm studio beauty key light",
			})
			require.Equal(t, http.StatusOK, recM.Code, recM.Body.String())
			taskID := respM["data"].(map[string]any)["task_id"].(string)
			var task model.Task
			require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&task).Error)
			var outMap map[string]any
			require.NoError(t, common.Unmarshal(task.PrivateData.GenerationQueue.Body, &outMap))
			_, hasGroup := outMap["group"]
			assert.False(t, hasGroup, "%s queue body must not contain gateway group", m)
			assert.Equal(t, "2K", outMap["resolution"])
			assert.Equal(t, "3:4", outMap["aspect_ratio"])
			verifyRelayValidateAndBuild(t, m, task.PrivateData.GenerationQueue.Path, task.PrivateData.GenerationQueue.Body)
		}
		tenSubjects := []string{
			subjectURL, subjectURL, subjectURL, subjectURL, subjectURL,
			subjectURL, subjectURL, subjectURL, subjectURL, subjectURL,
		}
		recTen, respTen := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "cli-styling-ten-subjects",
			"model":          "gpt-image-2.6",
			"subject_images": tenSubjects,
			"prompt":         "Warm studio beauty key light",
		})
		require.Equal(t, http.StatusOK, recTen.Code, recTen.Body.String())
		tenTaskID := respTen["data"].(map[string]any)["task_id"].(string)
		var tenTask model.Task
		require.NoError(t, model.DB.Where("task_id = ?", tenTaskID).First(&tenTask).Error)
		var tenOut map[string]any
		require.NoError(t, common.Unmarshal(tenTask.PrivateData.GenerationQueue.Body, &tenOut))
		assert.Len(t, tenOut["image_urls"], 10)
		assert.Contains(t, tenOut["prompt"], "Reference images 1 to 10")
		verifyRelayValidateAndBuild(t, "gpt-image-2.6", tenTask.PrivateData.GenerationQueue.Path, tenTask.PrivateData.GenerationQueue.Body)

		recAuto15, respAuto15 := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "cli-styling-auto-15-images",
			"subject_images": tenSubjects,
			"references": []gin.H{
				{"slot": "costume", "url": "/api/reference-templates/costume-smart-trench/asset/default"},
				{"slot": "pose", "url": "/api/reference-templates/pose-stand-front/asset/mannequin"},
				{"slot": "scene", "url": "/api/reference-templates/scene-sunlit-studio/asset/default"},
				{"slot": "style", "url": "/api/reference-templates/style-film-35mm/asset/default"},
				{"slot": "accessory", "url": "/api/reference-templates/accessory-metal-sunglasses/asset/default"},
			},
		})
		require.Equal(t, http.StatusOK, recAuto15.Code, recAuto15.Body.String())
		auto15TaskID := respAuto15["data"].(map[string]any)["task_id"].(string)
		var auto15Task model.Task
		require.NoError(t, model.DB.Where("task_id = ?", auto15TaskID).First(&auto15Task).Error)
		var auto15Out map[string]any
		require.NoError(t, common.Unmarshal(auto15Task.PrivateData.GenerationQueue.Body, &auto15Out))
		assert.Equal(t, "gpt-image-2.6", auto15Out["model"])
		assert.Len(t, auto15Out["image_urls"], 15)
		verifyRelayValidateAndBuild(t, "gpt-image-2.6", auto15Task.PrivateData.GenerationQueue.Path, auto15Task.PrivateData.GenerationQueue.Body)
	})

	t.Run("validation and billing-bound rejections", func(t *testing.T) {
		tenSubjects := []string{
			subjectURL, subjectURL, subjectURL, subjectURL, subjectURL,
			subjectURL, subjectURL, subjectURL, subjectURL, subjectURL,
		}
		elevenSubjects := append(slices.Clone(tenSubjects), subjectURL)
		badCases := []struct {
			name    string
			payload gin.H
			wantErr string
		}{
			{
				name: "rejects group field",
				payload: gin.H{
					"request_id":     "cli-styling-bad-group",
					"model":          "gpt-image-2.6",
					"group":          "default",
					"subject_images": []string{subjectURL},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects template URL in subject_images",
				payload: gin.H{
					"request_id":     "cli-styling-bad-tpl-subj",
					"subject_images": []string{"/api/reference-templates/portrait-short-natural/asset/default"},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects Shisei CDN URL in subject_images",
				payload: gin.H{
					"request_id":     "cli-styling-bad-cdn-subj",
					"subject_images": []string{cdnFurnitureURL},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects model_version on nano-banana-3",
				payload: gin.H{
					"request_id":     "cli-styling-bad-ver-nb3",
					"model":          "nano-banana-3",
					"model_version":  "sunburst",
					"subject_images": []string{subjectURL},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects unsupported model_version",
				payload: gin.H{
					"request_id":     "cli-styling-bad-ver-val",
					"model":          "gpt-image-2.6",
					"model_version":  "ultra",
					"subject_images": []string{subjectURL},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects 2K on nano-banana-2-lite",
				payload: gin.H{
					"request_id":     "cli-styling-bad-lite-2k",
					"model":          "nano-banana-2-lite",
					"resolution":     "2K",
					"subject_images": []string{subjectURL},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects unsupported 4K resolution",
				payload: gin.H{
					"request_id":     "cli-styling-bad-4k",
					"model":          "gpt-image-2.6",
					"resolution":     "4K",
					"subject_images": []string{subjectURL},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects duplicate reference slot",
				payload: gin.H{
					"request_id":     "cli-styling-bad-dup-slot",
					"subject_images": []string{subjectURL},
					"references": []gin.H{
						{"slot": "costume", "url": "/api/reference-templates/costume-new-chinese/asset/front"},
						{"slot": "costume", "url": "/api/reference-templates/costume-smart-trench/asset/default"},
					},
				},
			},
			{
				name: "rejects unsupported reference slot",
				payload: gin.H{
					"request_id":     "cli-styling-bad-slot",
					"subject_images": []string{subjectURL},
					"references": []gin.H{
						{"slot": "unknown_slot", "url": cdnFurnitureURL},
					},
				},
			},
			{
				name: "rejects empty styling change",
				payload: gin.H{
					"request_id":     "cli-styling-bad-noop",
					"subject_images": []string{subjectURL},
					"selection":      gin.H{"makeup": []string{"keep_original"}},
				},
			},
			{
				name: "rejects more than 10 subject images",
				payload: gin.H{
					"request_id":     "cli-styling-bad-11subj",
					"subject_images": elevenSubjects,
					"prompt":         "Studio look",
				},
				wantErr: "subject_images requires 1 to 10 reference images",
			},
			{
				name: "rejects total images exceeding nano-banana-3 cap",
				payload: gin.H{
					"request_id":     "cli-styling-bad-nb3-total",
					"model":          "nano-banana-3",
					"subject_images": tenSubjects,
					"references": []gin.H{
						{"slot": "costume", "url": "/api/reference-templates/costume-smart-trench/asset/default"},
						{"slot": "pose", "url": "/api/reference-templates/pose-stand-front/asset/mannequin"},
						{"slot": "scene", "url": "/api/reference-templates/scene-sunlit-studio/asset/default"},
						{"slot": "style", "url": "/api/reference-templates/style-film-35mm/asset/default"},
						{"slot": "accessory", "url": "/api/reference-templates/accessory-metal-sunglasses/asset/default"},
					},
				},
				wantErr: "selected model does not support the requested resolution, model_version, aspect_ratio, or reference images",
			},
			{
				name: "rejects invalid aspect_ratio",
				payload: gin.H{
					"request_id":     "cli-styling-bad-ratio",
					"aspect_ratio":   "7:5",
					"subject_images": []string{subjectURL},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects invalid mode",
				payload: gin.H{
					"request_id":     "cli-styling-bad-mode",
					"mode":           "paint",
					"subject_images": []string{subjectURL},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects retouch mode without prompt or reference",
				payload: gin.H{
					"request_id":     "cli-styling-bad-retouch-empty",
					"mode":           "retouch",
					"subject_images": []string{subjectURL},
					"selection":      gin.H{"makeup": []string{"fresh_daily"}},
				},
			},
			{
				name: "rejects retouch mode with non-portrait view_mode",
				payload: gin.H{
					"request_id":     "cli-styling-bad-retouch-vm",
					"mode":           "retouch",
					"view_mode":      "turnaround_3",
					"subject_images": []string{subjectURL},
					"prompt":         "提取服饰",
				},
			},
			{
				name: "rejects invalid framing",
				payload: gin.H{
					"request_id":     "cli-styling-bad-framing",
					"framing":        "knee_up",
					"subject_images": []string{subjectURL},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects preset_id over 64 runes",
				payload: gin.H{
					"request_id":     "cli-styling-bad-preset",
					"preset_id":      strings.Repeat("a", 65),
					"subject_images": []string{subjectURL},
					"prompt":         "Studio look",
				},
			},
			{
				name: "rejects invalid selection",
				payload: gin.H{
					"request_id":     "cli-styling-bad-selection",
					"subject_images": []string{subjectURL},
					"selection":      gin.H{"makeup": []string{"unknown_makeup_option"}},
				},
			},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				rec, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", tc.payload)
				assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
				if tc.wantErr != "" {
					assert.Contains(t, rec.Body.String(), tc.wantErr)
				}
			})
		}

		t.Run("write switch false rejects new styling writes while preserving idempotent replay", func(t *testing.T) {
			t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "false")
			recDisabled, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
				"request_id":     "cli-styling-disabled-new",
				"subject_images": []string{subjectURL},
				"prompt":         "Studio look",
			})
			assert.Equal(t, http.StatusServiceUnavailable, recDisabled.Code)

			recReplay, respReplay := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", submitPayload)
			require.Equal(t, http.StatusOK, recReplay.Code, recReplay.Body.String())
			assert.Equal(t, stylingTaskID, respReplay["data"].(map[string]any)["task_id"])
		})
	})

	t.Run("styling output artifact hands off cleanly to multiview_8 characters with sunburst", func(t *testing.T) {
		var completedStyling model.Task
		require.NoError(t, model.DB.Where("task_id = ?", stylingTaskID).First(&completedStyling).Error)
		completedStyling.Status = model.TaskStatusSuccess
		completedStyling.PrivateData.ResultURL = "https://example.test/styled-result.webp"
		require.NoError(t, completedStyling.Update())

		styledArtifactURL, err := service.BuildTaskArtifactContentURL(stylingTaskID, "image")
		require.NoError(t, err)

		recMV, respMV := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id":    "cli-styling-to-360-1",
			"model":         "gpt-image-2.6",
			"model_version": "sunburst",
			"view_mode":     "multiview_8",
			"resolution":    "2K",
			"identity_lock": true,
			"reference_images": []gin.H{
				{"slot": "front", "url": styledArtifactURL},
			},
		})
		require.Equal(t, http.StatusOK, recMV.Code, recMV.Body.String())
		mvID := respMV["data"].(map[string]any)["task_id"].(string)

		var mvTask model.Task
		require.NoError(t, model.DB.Where("task_id = ?", mvID).First(&mvTask).Error)
		var mvOut map[string]any
		require.NoError(t, common.Unmarshal(mvTask.PrivateData.GenerationQueue.Body, &mvOut))
		assert.Equal(t, "sunburst", mvOut["version"])
		assert.Equal(t, "2k", mvOut["resolution"])
		assert.Equal(t, []any{styledArtifactURL}, mvOut["image_urls"])
		verifyRelayValidateAndBuild(t, "gpt-image-2.6", mvTask.PrivateData.GenerationQueue.Path, mvTask.PrivateData.GenerationQueue.Body)

		// Omitting model_version on /characters preserves pre-PR idempotent payload_hash parity.
		const legacyReqID = "cli-char-pre-pr-hash-parity-1"
		recNoVer, respNoVer := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id": legacyReqID,
			"model":      "gpt-image-2.6",
			"view_mode":  "dual_sheet",
			"prompt":     "clean studio portrait",
		})
		require.Equal(t, http.StatusOK, recNoVer.Code, recNoVer.Body.String())
		noVerTaskID := respNoVer["data"].(map[string]any)["task_id"].(string)

		var receipt model.InfluencerGenerationRequest
		require.NoError(t, model.DB.Where("task_id = ?", noVerTaskID).First(&receipt).Error)
		cHash, _ := gin.CreateTestContext(httptest.NewRecorder())
		prePRHash, okHash := influencerCLIHash(cHash, legacyReqID, gin.H{
			"kind":             "character_design",
			"tier":             "normal",
			"selection":        influencer.Selection{},
			"prompt":           "clean studio portrait",
			"model":            "gpt-image-2.6",
			"view_mode":        "dual_sheet",
			"aspect_ratio":     "16:9",
			"framing":          "",
			"resolution":       "",
			"reference_images": []influencerCLIReferenceImage{},
			"identity_lock":    false,
		})
		require.True(t, okHash)
		assert.Equal(t, prePRHash, receipt.PayloadHash)

		// Unsupported model_version on non-gpt-image-2.6 character request returns 400.
		recBadVer, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id":    "cli-char-bad-ver-1",
			"model":         "nano-banana-3",
			"model_version": "sunburst",
			"view_mode":     "dual_sheet",
			"prompt":        "clean studio portrait",
		})
		assert.Equal(t, http.StatusBadRequest, recBadVer.Code)
	})

	t.Run("retouch direct prompt mode and extended gpt-image-2.6 ratios", func(t *testing.T) {
		recRetouch, respRetouch := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "cli-styling-retouch-extract-1",
			"mode":           "retouch",
			"model":          "gpt-image-2.6",
			"resolution":     "1K",
			"aspect_ratio":   "auto",
			"subject_images": []string{subjectURL},
			"prompt":         "提取服饰",
		})
		require.Equal(t, http.StatusOK, recRetouch.Code, recRetouch.Body.String())
		retouchData := respRetouch["data"].(map[string]any)
		retouchID := retouchData["task_id"].(string)
		retouchInput := retouchData["input"].(map[string]any)
		assert.Equal(t, "retouch", retouchInput["mode"])
		assert.Equal(t, "auto", retouchInput["aspect_ratio"])
		assert.NotContains(t, retouchInput, "framing")

		var retouchTask model.Task
		require.NoError(t, model.DB.Where("task_id = ?", retouchID).First(&retouchTask).Error)
		var retouchOut map[string]any
		require.NoError(t, common.Unmarshal(retouchTask.PrivateData.GenerationQueue.Body, &retouchOut))
		assert.Equal(t, "提取服饰", retouchOut["prompt"])
		assert.Equal(t, "auto", retouchOut["size"])
		verifyRelayValidateAndBuild(t, "gpt-image-2.6", retouchTask.PrivateData.GenerationQueue.Path, retouchTask.PrivateData.GenerationQueue.Body)

		styleRef := gin.H{"slot": "style", "url": "/api/reference-templates/style-film-35mm/asset/default"}
		sevenStyleRefs := make([]gin.H, 7)
		for i := range sevenStyleRefs {
			sevenStyleRefs[i] = styleRef
		}
		recRetouchMulti, respRetouchMulti := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "cli-styling-retouch-multi-1",
			"mode":           "retouch",
			"model":          "gpt-image-2.6",
			"resolution":     "1K",
			"aspect_ratio":   "auto",
			"subject_images": []string{subjectURL, subjectURL, subjectURL},
			"references":     sevenStyleRefs,
		})
		require.Equal(t, http.StatusOK, recRetouchMulti.Code, recRetouchMulti.Body.String())
		multiID := respRetouchMulti["data"].(map[string]any)["task_id"].(string)
		var multiTask model.Task
		require.NoError(t, model.DB.Where("task_id = ?", multiID).First(&multiTask).Error)
		var multiOut map[string]any
		require.NoError(t, common.Unmarshal(multiTask.PrivateData.GenerationQueue.Body, &multiOut))
		assert.Len(t, multiOut["image_urls"], 10)
		assert.Equal(t, "Edit Reference images 1 to 3 using the attached reference images as visual guidance.", multiOut["prompt"])
		verifyRelayValidateAndBuild(t, "gpt-image-2.6", multiTask.PrivateData.GenerationQueue.Path, multiTask.PrivateData.GenerationQueue.Body)

		recRetouchOverCap, respRetouchOverCap := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "cli-styling-retouch-over-11",
			"mode":           "retouch",
			"model":          "gpt-image-2.6",
			"subject_images": []string{subjectURL, subjectURL, subjectURL, subjectURL},
			"references":     sevenStyleRefs,
		})
		assert.Equal(t, http.StatusBadRequest, recRetouchOverCap.Code)
		assert.Contains(t, fmt.Sprint(respRetouchOverCap["message"]), "retouch mode supports at most 10 total images")

		recRetouchTenRefs, respRetouchTenRefs := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "cli-styling-retouch-10refs",
			"mode":           "retouch",
			"model":          "gpt-image-2.6",
			"subject_images": []string{subjectURL},
			"references":     append(slices.Clone(sevenStyleRefs), styleRef, styleRef, styleRef),
		})
		assert.Equal(t, http.StatusBadRequest, recRetouchTenRefs.Code)
		assert.Contains(t, fmt.Sprint(respRetouchTenRefs["message"]), "too many retouch reference images")

		for _, ratio := range []string{"4:5", "21:9"} {
			for _, m := range []string{"gpt-image-2.6", "nano-banana-3"} {
				recExt, respExt := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
					"request_id":     "cli-styling-ext-" + m + "-" + strings.ReplaceAll(ratio, ":", "x"),
					"model":          m,
					"aspect_ratio":   ratio,
					"subject_images": []string{subjectURL},
					"prompt":         "Clean studio look",
				})
				require.Equal(t, http.StatusOK, recExt.Code, recExt.Body.String())
				extID := respExt["data"].(map[string]any)["task_id"].(string)
				var extTask model.Task
				require.NoError(t, model.DB.Where("task_id = ?", extID).First(&extTask).Error)
				var extOut map[string]any
				require.NoError(t, common.Unmarshal(extTask.PrivateData.GenerationQueue.Body, &extOut))
				if m == "gpt-image-2.6" {
					assert.Equal(t, ratio, extOut["size"])
				} else {
					assert.Equal(t, ratio, extOut["aspect_ratio"])
				}
				verifyRelayValidateAndBuild(t, m, extTask.PrivateData.GenerationQueue.Path, extTask.PrivateData.GenerationQueue.Body)
			}
		}

		recLiteAuto, respLiteAuto := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "cli-styling-lite-auto-1",
			"model":          "nano-banana-2-lite",
			"aspect_ratio":   "auto",
			"subject_images": []string{subjectURL},
			"prompt":         "Warm daylight",
		})
		require.Equal(t, http.StatusOK, recLiteAuto.Code, recLiteAuto.Body.String())
		liteAutoID := respLiteAuto["data"].(map[string]any)["task_id"].(string)
		var liteAutoTask model.Task
		require.NoError(t, model.DB.Where("task_id = ?", liteAutoID).First(&liteAutoTask).Error)
		var liteAutoOut map[string]any
		require.NoError(t, common.Unmarshal(liteAutoTask.PrivateData.GenerationQueue.Body, &liteAutoOut))
		assert.NotContains(t, liteAutoOut, "aspect_ratio")
		verifyRelayValidateAndBuild(t, "nano-banana-2-lite", liteAutoTask.PrivateData.GenerationQueue.Path, liteAutoTask.PrivateData.GenerationQueue.Body)
	})
}

func TestInfluencerCLIVideoInspect(t *testing.T) {
	oldCache, oldRedis, oldMemory := common.RDB, common.RedisEnabled, common.MemoryCacheEnabled
	oldUploadNum, oldCriticalNum := common.UploadRateLimitNum, common.CriticalRateLimitNum
	common.RDB, common.RedisEnabled, common.MemoryCacheEnabled = nil, false, false
	common.UploadRateLimitNum, common.CriticalRateLimitNum = 100, 100
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled, common.MemoryCacheEnabled = oldCache, oldRedis, oldMemory
		common.UploadRateLimitNum, common.CriticalRateLimitNum = oldUploadNum, oldCriticalNum
	})
	engine, token := setupInfluencerCLIAPI(t)
	system_setting.ServerAddress = "https://1.1.1.1"
	prevInspector := influencerVideoReferenceInspector
	t.Cleanup(func() { influencerVideoReferenceInspector = prevInspector })

	driver := storage.GetStorageDriver()
	ownedKey := "videos/41/clip.mp4"
	ownedURL, err := driver.Upload(context.Background(), ownedKey, []byte("mp4-bytes"), "video/mp4")
	require.NoError(t, err)
	require.NoError(t, model.CreateFile(&model.File{
		FileId:     "file_owned_clip_41",
		UserId:     41,
		FileName:   "clip.mp4",
		StorageKey: ownedKey,
		UploadPath: "videos/41",
		FileUrl:    ownedURL,
		MimeType:   "video/mp4",
		FileSize:   9,
		ExpiresAt:  time.Now().Add(time.Hour),
		Status:     model.FileStatusActive,
	}))

	foreignKey := "videos/99/other.mp4"
	foreignURL, err := driver.Upload(context.Background(), foreignKey, []byte("mp4-other"), "video/mp4")
	require.NoError(t, err)
	require.NoError(t, model.CreateFile(&model.File{
		FileId:     "file_foreign_clip_99",
		UserId:     99,
		FileName:   "other.mp4",
		StorageKey: foreignKey,
		UploadPath: "videos/99",
		FileUrl:    foreignURL,
		MimeType:   "video/mp4",
		FileSize:   9,
		ExpiresAt:  time.Now().Add(time.Hour),
		Status:     model.FileStatusActive,
	}))

	ownedVideoTask := &model.Task{
		TaskID:    "cli-owned-video-task",
		UserId:    41,
		Action:    ActionInfluencerMotion,
		Status:    model.TaskStatusSuccess,
		CreatedAt: time.Now().Unix(),
	}
	ownedVideoTask.PrivateData.ResultURL = "https://cdn.example.test/owned-result.mp4"
	require.NoError(t, model.DB.Create(ownedVideoTask).Error)

	ownedCharTask := &model.Task{
		TaskID:    "cli-owned-char-task",
		UserId:    41,
		Action:    ActionInfluencerSheet,
		Status:    model.TaskStatusSuccess,
		CreatedAt: time.Now().Unix(),
	}
	ownedCharTask.PrivateData.ResultURL = "https://cdn.example.test/owned-char.png"
	require.NoError(t, model.DB.Create(ownedCharTask).Error)

	foreignVideoTask := &model.Task{
		TaskID:    "cli-foreign-video-task",
		UserId:    99,
		Action:    ActionInfluencerMotion,
		Status:    model.TaskStatusSuccess,
		CreatedAt: time.Now().Unix(),
	}
	foreignVideoTask.PrivateData.ResultURL = "https://cdn.example.test/foreign-result.mp4"
	require.NoError(t, model.DB.Create(foreignVideoTask).Error)

	var seenSources []string
	var seenModes []string
	influencerVideoReferenceInspector = func(_ context.Context, source, mode string) (service.InfluencerVideoMetadata, error) {
		seenSources = append(seenSources, source)
		seenModes = append(seenModes, mode)
		return service.InfluencerVideoMetadata{
			Duration:      12,
			VideoDuration: 12,
			Width:         1080,
			Height:        1920,
			FrameRate:     30,
			VideoCodec:    "h264",
			AudioCodec:    "aac",
			Container:     "mp4",
			SizeBytes:     9,
		}, nil
	}

	t.Run("owned uploaded video_url succeeds with default motion mode", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"video_url": ownedURL,
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		data := resp["data"].(map[string]any)
		assert.Equal(t, float64(12), data["duration"])
		assert.Equal(t, float64(1080), data["width"])
		assert.Equal(t, float64(1920), data["height"])
		assert.Equal(t, float64(30), data["frame_rate"])
		assert.Equal(t, "h264", data["video_codec"])
		assert.Equal(t, "aac", data["audio_codec"])
		assert.Equal(t, ownedURL, seenSources[len(seenSources)-1])
		assert.Equal(t, "motion", seenModes[len(seenModes)-1])
	})

	t.Run("owned completed video_task_id succeeds with recreate mode", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"mode":          "recreate",
			"video_task_id": ownedVideoTask.TaskID,
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		data := resp["data"].(map[string]any)
		assert.Equal(t, float64(12), data["duration"])
		assert.Equal(t, "recreate", seenModes[len(seenModes)-1])
	})

	t.Run("enforces 4-second CLI minimum on motion inspect while keeping exact 4s valid", func(t *testing.T) {
		savedInspector := influencerVideoReferenceInspector
		defer func() { influencerVideoReferenceInspector = savedInspector }()

		influencerVideoReferenceInspector = func(_ context.Context, _ string, _ string) (service.InfluencerVideoMetadata, error) {
			return service.InfluencerVideoMetadata{
				Duration: 3.5, VideoDuration: 3.5, Width: 1080, Height: 1920,
				FrameRate: 30, VideoCodec: "h264", AudioCodec: "aac", Container: "mp4", SizeBytes: 9,
			}, nil
		}
		recShort, respShort := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"mode":      "motion",
			"video_url": ownedURL,
		})
		require.Equal(t, http.StatusBadRequest, recShort.Code, recShort.Body.String())
		assert.Equal(t, "reference_video_invalid", respShort["code"])

		influencerVideoReferenceInspector = func(_ context.Context, _ string, _ string) (service.InfluencerVideoMetadata, error) {
			return service.InfluencerVideoMetadata{
				Duration: 6, VideoDuration: 3.5, Width: 1080, Height: 1920,
				FrameRate: 30, VideoCodec: "h264", AudioCodec: "aac", Container: "mp4", SizeBytes: 9,
			}, nil
		}
		recShortVisual, respShortVisual := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"video_url": ownedURL,
		})
		require.Equal(t, http.StatusBadRequest, recShortVisual.Code, recShortVisual.Body.String())
		assert.Equal(t, "reference_video_invalid", respShortVisual["code"])

		influencerVideoReferenceInspector = func(_ context.Context, _ string, _ string) (service.InfluencerVideoMetadata, error) {
			return service.InfluencerVideoMetadata{
				Duration: 4, VideoDuration: 4, Width: 1080, Height: 1920,
				FrameRate: 30, VideoCodec: "h264", AudioCodec: "aac", Container: "mp4", SizeBytes: 9,
			}, nil
		}
		recExact, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"mode":      "motion",
			"video_url": ownedURL,
		})
		require.Equal(t, http.StatusOK, recExact.Code, recExact.Body.String())
	})

	t.Run("rejects invalid payloads, wrong source kind, foreign assets, and insufficient scope", func(t *testing.T) {
		recBoth, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"video_url":     ownedURL,
			"video_task_id": ownedVideoTask.TaskID,
		})
		assert.Equal(t, http.StatusBadRequest, recBoth.Code)

		recNeither, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"mode": "motion",
		})
		assert.Equal(t, http.StatusBadRequest, recNeither.Code)

		recBadField, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"video_url": ownedURL,
			"extra":     true,
		})
		assert.Equal(t, http.StatusBadRequest, recBadField.Code)

		recBadMode, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"mode":      "unknown",
			"video_url": ownedURL,
		})
		assert.Equal(t, http.StatusBadRequest, recBadMode.Code)

		recPrivateIP, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"video_url": "https://127.0.0.1/clip.mp4",
		})
		assert.Equal(t, http.StatusBadRequest, recPrivateIP.Code)

		recWrongKind, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"video_task_id": ownedCharTask.TaskID,
		})
		assert.Equal(t, http.StatusBadRequest, recWrongKind.Code)

		recForeignTask, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"video_task_id": foreignVideoTask.TaskID,
		})
		assert.Equal(t, http.StatusNotFound, recForeignTask.Code)

		recForeignURL, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos/inspect", gin.H{
			"video_url": foreignURL,
		})
		assert.Equal(t, http.StatusForbidden, recForeignURL.Code)

		// Token without influencer_creation:read is rejected via RequireInfluencerCreation.
		rule, okRule := middleware.AccessTokenRouteRule("POST /api/influencer/v1/videos/inspect")
		require.True(t, okRule)
		assert.Equal(t, "scope", rule.Kind())
		assert.Equal(t, "influencer_creation:read", rule.Scope())

		restrictedEngine := gin.New()
		restrictedGroup := restrictedEngine.Group("/api/influencer/v1", func(c *gin.Context) {
			c.Set("id", token.UserId)
			c.Set("use_access_token", true)
			c.Set("access_token_scopes", []string{"profile:read"})
		})
		RegisterInfluencerCLIRoutes(restrictedGroup)
		recForbidden, _ := influencerCLIAPIRequest(t, restrictedEngine, http.MethodPost, "/videos/inspect", gin.H{
			"video_url": ownedURL,
		})
		assert.Equal(t, http.StatusForbidden, recForbidden.Code)
	})
}

func TestInfluencerCLIOptionsAndVideoRespectVideoCapabilities(t *testing.T) {
	oldRedis, oldMemory := common.RedisEnabled, common.MemoryCacheEnabled
	common.RedisEnabled, common.MemoryCacheEnabled = false, false
	t.Cleanup(func() {
		common.RedisEnabled, common.MemoryCacheEnabled = oldRedis, oldMemory
	})

	engine, _ := setupInfluencerCLIAPI(t)
	oldLogDB, oldMaster := model.LOG_DB, common.IsMasterNode
	t.Setenv("LOG_SQL_DSN", "")
	common.IsMasterNode = false
	initErr := model.InitLogDB()
	common.IsMasterNode = oldMaster
	t.Cleanup(func() { model.LOG_DB = oldLogDB })
	require.NoError(t, initErr)
	require.NoError(t, i18n.Init())

	// Setup binds channel 1 to 480p, 720p, and 1080p Seedance groups.
	// Load capability rules where 720p accepts reference_videos while 1080p rejects them.
	rulesDoc := fmt.Sprintf(`{
		"models": {
			"seedance-2-5": [
				{
					"channel_id": 1,
					"channel_type": %d,
					"profile": "seedance_openai_video",
					"upstream_model": "sd2.5-ca720p",
					"base_url": "https://upstream.example",
					"evidence": "fixture",
					"operations": [
						{
							"id": "video_multi_ref",
							"inputs": [
								{"slot": "prompt"},
								{"slot": "reference_images", "required": false, "min": 0, "max": 30},
								{"slot": "reference_videos", "max": 10},
								{"slot": "reference_audios", "max": 10}
							],
							"parameters": [
								{"name": "duration", "type": "integer", "minimum": 4, "maximum": 30},
								{"name": "resolution", "type": "enum", "enum": ["720p"], "fixed": "720p"},
								{"name": "aspect_ratio", "type": "enum", "enum": ["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"]}
							]
						}
					]
				},
				{
					"channel_id": 2,
					"channel_type": %d,
					"profile": "seedance_openai_video",
					"upstream_model": "sd-2.5-1080p-plus",
					"base_url": "https://upstream.example",
					"evidence": "fixture",
					"operations": [
						{
							"id": "video_multi_ref",
							"inputs": [
								{"slot": "prompt"},
								{"slot": "reference_images", "required": true, "max": 30},
								{"slot": "reference_audios", "max": 10}
							],
							"parameters": [
								{"name": "duration", "type": "integer", "minimum": 5, "maximum": 30},
								{"name": "resolution", "type": "enum", "enum": ["1080p"], "fixed": "1080p"},
								{"name": "aspect_ratio", "type": "enum", "enum": ["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"]}
							]
						}
					]
				}
			]
		}
	}`, constant.ChannelTypeOpenAI, constant.ChannelTypeOpenAI)

	ch2 := model.Channel{Id: 2, Name: "test-1080p", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: influencerMotionModel, Group: influencerMotionGroups["1080p"], BaseURL: common.GetPointer("https://upstream.example")}
	require.NoError(t, model.DB.Create(&ch2).Error)
	require.NoError(t, model.DB.Where(&model.Ability{Group: influencerMotionGroups["1080p"], Model: influencerMotionModel}).Delete(&model.Ability{}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: influencerMotionGroups["1080p"], Model: influencerMotionModel, ChannelId: ch2.Id, Enabled: true}).Error)

	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	oldCaps := modelcontracts.SetVideoCapabilities(rules)
	t.Cleanup(func() { modelcontracts.SetVideoCapabilities(oldCaps) })

	recOpt, respOpt := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options", nil)
	require.Equal(t, http.StatusOK, recOpt.Code, recOpt.Body.String())
	optData := respOpt["data"].(map[string]any)
	assert.Equal(t, "720p", optData["defaults"].(map[string]any)["resolution"])
	resMap := optData["video"].(map[string]any)["resolutions"].(map[string]any)
	assert.Equal(t, true, resMap["720p"].(map[string]any)["available"])
	assert.Equal(t, false, resMap["480p"].(map[string]any)["available"])
	assert.Equal(t, false, resMap["1080p"].(map[string]any)["available"])

	prevInspector := service.InfluencerVideoInspector
	defer func() { service.InfluencerVideoInspector = prevInspector }()
	var inspected atomic.Int32
	service.InfluencerVideoInspector = func(context.Context, string, int, func(string) bool) (service.PreparedInfluencerVideo, error) {
		inspected.Add(1)
		return service.PreparedInfluencerVideo{Metadata: service.InfluencerVideoMetadata{Duration: 5, Width: 1024, Height: 576, FrameRate: 30, VideoCodec: "h264", Container: "mp4"}, URL: motionTestFrozenVideo}, nil
	}

	// motion at 1080p requires reference_videos and must be rejected with 503 before inspection or task creation.
	rec1080, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{
		"request_id": "cap-reject-1080p-motion",
		"mode":       "motion",
		"resolution": "1080p",
		"image_urls": []string{motionTestImage},
		"video_url":  motionTestVideo,
	})
	assert.Equal(t, http.StatusServiceUnavailable, rec1080.Code, rec1080.Body.String())
	assert.Zero(t, inspected.Load())
	var taskCount int64
	require.NoError(t, model.DB.Model(&model.Task{}).Count(&taskCount).Error)
	assert.Zero(t, taskCount)

	// Invalid mode must still fail with 400 before capability checks even when 1080p lacks reference_videos.
	recBadMode, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{
		"request_id": "cap-bad-mode-1080p",
		"mode":       "edit",
		"resolution": "1080p",
		"image_urls": []string{motionTestImage},
		"video_url":  motionTestVideo,
	})
	assert.Equal(t, http.StatusBadRequest, recBadMode.Code, recBadMode.Body.String())

	// recreate sends only reference_images without video_url, so 1080p stays usable.
	recRecreate, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{
		"request_id":   "cap-allow-1080p-recreate",
		"mode":         "recreate",
		"resolution":   "1080p",
		"duration_sec": 6,
		"image_urls":   []string{motionTestImage},
		"prompt":       validRecreatePrompt(),
	})
	assert.Equal(t, http.StatusOK, recRecreate.Code, recRecreate.Body.String())
}

func TestInfluencerCLIVideoImageTagsAndEmptyPrompt(t *testing.T) {
	engine, _ := setupInfluencerCLIAPI(t)
	prevInspector := service.InfluencerVideoInspector
	defer func() { service.InfluencerVideoInspector = prevInspector }()
	service.InfluencerVideoInspector = func(_ context.Context, _ string, _ int, _ func(string) bool) (service.PreparedInfluencerVideo, error) {
		return service.PreparedInfluencerVideo{
			Metadata: service.InfluencerVideoMetadata{
				Duration:   5.0,
				Width:      720,
				Height:     1280,
				FrameRate:  30,
				VideoCodec: "h264",
				Container:  "mp4",
			},
			URL:    motionTestFrozenVideo,
			SHA256: "accepted-video-tags",
		}, nil
	}

	character := model.Task{
		TaskID:      "char-tags-main",
		UserId:      41,
		Action:      ActionInfluencerSheet,
		Status:      model.TaskStatusSuccess,
		Properties:  model.Properties{Input: `{"tier":"normal","selection":{}}`, OriginModelName: "gpt-image-2.5"},
		PrivateData: model.TaskPrivateData{ResultURL: "https://upstream.example/char.png"},
	}
	require.NoError(t, model.DB.Create(&character).Error)

	// 1. Empty prompt with trimmed image_tags succeeds and persists 1:1 aligned tags.
	firstInput := gin.H{
		"request_id": "video-tags-empty-1",
		"mode":       "motion",
		"prompt":     "",
		"image_urls": []string{motionTestImage, "https://files.omnimux.ai/images/fullbody.png"},
		"image_tags": []string{"  人脸标准卡  ", " 素衣全身卡 "},
		"video_url":  motionTestVideo,
	}
	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", firstInput)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	taskID := resp["data"].(map[string]any)["task_id"].(string)
	var task model.Task
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&task).Error)
	var meta map[string]any
	require.NoError(t, common.UnmarshalJsonStr(task.Properties.Input, &meta))
	assert.Equal(t, "", meta["prompt"])
	assert.Equal(t, []any{"人脸标准卡", "素衣全身卡"}, meta["subject_image_tags"])

	// Exact replay after trimming succeeds; changing image_tags under same request_id conflicts.
	replayInput := gin.H{
		"request_id": "video-tags-empty-1",
		"mode":       "motion",
		"prompt":     "",
		"image_urls": []string{motionTestImage, "https://files.omnimux.ai/images/fullbody.png"},
		"image_tags": []string{"人脸标准卡", "素衣全身卡"},
		"video_url":  motionTestVideo,
	}
	recReplay, respReplay := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", replayInput)
	require.Equal(t, http.StatusOK, recReplay.Code, recReplay.Body.String())
	assert.Equal(t, taskID, respReplay["data"].(map[string]any)["task_id"])
	assert.Equal(t, true, respReplay["data"].(map[string]any)["replayed"])

	conflictInput := gin.H{
		"request_id": "video-tags-empty-1",
		"mode":       "motion",
		"prompt":     "",
		"image_urls": []string{motionTestImage, "https://files.omnimux.ai/images/fullbody.png"},
		"image_tags": []string{"人脸标准卡", "服装参考"},
		"video_url":  motionTestVideo,
	}
	recConflict, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", conflictInput)
	assert.Equal(t, http.StatusConflict, recConflict.Code, recConflict.Body.String())

	// 2. character_task_id prepends "角色" so image_tags stay aligned with prepended image URL.
	charInput := gin.H{
		"request_id":        "video-tags-char-1",
		"mode":              "motion",
		"character_task_id": character.TaskID,
		"image_urls":        []string{"https://files.omnimux.ai/images/outfit.png"},
		"image_tags":        []string{"服装参考"},
		"video_url":         motionTestVideo,
	}
	recChar, respChar := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", charInput)
	require.Equal(t, http.StatusOK, recChar.Code, recChar.Body.String())
	charVideoTaskID := respChar["data"].(map[string]any)["task_id"].(string)
	var charVideoTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", charVideoTaskID).First(&charVideoTask).Error)
	var charMeta map[string]any
	require.NoError(t, common.UnmarshalJsonStr(charVideoTask.Properties.Input, &charMeta))
	assert.Equal(t, []any{"角色", "服装参考"}, charMeta["subject_image_tags"])
	charURLs := charMeta["subject_image_urls"].([]any)
	require.Len(t, charURLs, 2)
	assert.Contains(t, charURLs[0], "/v1/tasks/char-tags-main/artifacts/image/content?access=")
	assert.Equal(t, "https://files.omnimux.ai/images/outfit.png", charURLs[1])

	// Exact 20-rune tag boundary succeeds.
	exactTag := strings.Repeat("饰", influencerMotionMaxTagLen)
	recExact, respExact := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{
		"request_id": "video-tags-exact-20",
		"mode":       "motion",
		"image_urls": []string{motionTestImage},
		"image_tags": []string{exactTag},
		"video_url":  motionTestVideo,
	})
	require.Equal(t, http.StatusOK, recExact.Code, recExact.Body.String())
	var exactTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", respExact["data"].(map[string]any)["task_id"]).First(&exactTask).Error)
	var exactMeta map[string]any
	require.NoError(t, common.UnmarshalJsonStr(exactTask.Properties.Input, &exactMeta))
	assert.Equal(t, []any{exactTag}, exactMeta["subject_image_tags"])

	// 3. Rejects more tags than image_urls and tags exceeding 20 runes.
	recTooMany, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{
		"request_id": "video-tags-too-many",
		"mode":       "motion",
		"image_urls": []string{motionTestImage},
		"image_tags": []string{"角色", "服装参考"},
		"video_url":  motionTestVideo,
	})
	assert.Equal(t, http.StatusBadRequest, recTooMany.Code, recTooMany.Body.String())

	recTooLong, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{
		"request_id": "video-tags-too-long",
		"mode":       "motion",
		"image_urls": []string{motionTestImage},
		"image_tags": []string{strings.Repeat("饰", influencerMotionMaxTagLen+1)},
		"video_url":  motionTestVideo,
	})
	assert.Equal(t, http.StatusBadRequest, recTooLong.Code, recTooLong.Body.String())
}

func TestInfluencerCLIDefaultModelNeverFallsBackToNanoBanana(t *testing.T) {
	engine := setupInfluencerCharacterDesignAPI(t)
	require.NoError(t, model.DB.Where("model = ?", "gpt-image-2.6").Delete(&model.Ability{}).Error)
	for _, nanoModel := range []string{"nano-banana-2-lite", "nano-banana-2", "nano-banana-pro"} {
		require.NoError(t, model.DB.Create(&model.Ability{
			Group:     "default",
			Model:     nanoModel,
			ChannelId: 2,
			Enabled:   true,
		}).Error)
	}
	pngData := influencerPresetTestPNG(t, 16, 9)
	subjectURL := createInfluencerCLIImageUpload(t, 41, "uploads/no-nano-fallback.png", pngData)

	t.Run("character design without model returns 503 instead of falling back to nano-banana", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id": "char-no-nano-fallback-1",
			"view_mode":  "multiview_8",
			"prompt":     "studio evening look",
		})
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
		assert.Equal(t, "generation_route_unavailable", resp["code"])

		recRef, respRef := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id": "char-no-nano-fallback-ref",
			"view_mode":  "turnaround_3",
			"reference_images": []gin.H{
				{"url": subjectURL, "slot": "front"},
			},
			"prompt": "studio evening look",
		})
		assert.Equal(t, http.StatusServiceUnavailable, recRef.Code, recRef.Body.String())
		assert.Equal(t, "reference_route_unavailable", respRef["code"])
	})

	t.Run("character design resolution uncovered by gpt-image-2.6 still auto-picks non-nano seedream-5-5", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id": "char-uncovered-res-seedream",
			"view_mode":  "portrait",
			"resolution": "1.5K",
			"prompt":     "studio portrait",
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		input := resp["data"].(map[string]any)["input"].(map[string]any)
		assert.Equal(t, "seedream-5-5", input["model"])
		assert.Equal(t, "1.5K", input["resolution"])
	})

	t.Run("explicit nano-banana-3 character design request still succeeds", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
			"request_id": "char-explicit-nb3",
			"model":      "nano-banana-3",
			"view_mode":  "multiview_8",
			"prompt":     "studio evening look",
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		input := resp["data"].(map[string]any)["input"].(map[string]any)
		assert.Equal(t, "nano-banana-3", input["model"])
	})

	t.Run("styling without model returns 503 instead of falling back to nano-banana", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "styling-no-nano-fallback",
			"subject_images": []string{subjectURL},
			"prompt":         "Soft warm studio lighting",
		})
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
		assert.Equal(t, "reference_route_unavailable", resp["code"])
	})

	t.Run("explicit nano-banana-3 styling request still succeeds", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
			"request_id":     "styling-explicit-nb3",
			"model":          "nano-banana-3",
			"subject_images": []string{subjectURL},
			"prompt":         "Soft warm studio lighting",
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		input := resp["data"].(map[string]any)["input"].(map[string]any)
		assert.Equal(t, "nano-banana-3", input["model"])
	})
}
