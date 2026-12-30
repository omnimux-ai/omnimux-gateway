package controller

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/relay"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupInfluencerUpscaleEnv(t *testing.T, ownerQuota int) (*gin.Engine, *model.User, *model.UserAccessToken, *influencerCLIImageTestDriver) {
	t.Helper()
	t.Setenv("TEST_TASK_DB_DIALECT", string(common.DatabaseTypeSQLite))
	db, dialect := openInfluencerCLITestDatabase(
		t,
		&model.Task{},
		&model.InfluencerGenerationRequest{},
		&model.InfluencerVideoReference{},
		&model.User{},
		&model.UserAccessToken{},
		&model.Ability{},
		&model.Channel{},
		&model.SystemTask{},
		&model.SystemTaskLock{},
		&model.File{},
		&model.Log{},
		&model.AuditLog{},
		&model.Option{},
		&model.UserSubscription{},
		&model.SubscriptionPlan{},
	)
	require.NoError(t, i18n.Init())

	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMain, prevLog := common.MainDatabaseType(), common.LogDatabaseType()
	prevStorage := storage.GetStorageDriver()
	prevGroups, prevRatios := setting.UserUsableGroups2JSONString(), ratio_setting.GroupRatio2JSONString()
	prevAuto := setting.AutoGroups2JsonString()
	prevAddress, prevPublic, prevSecret := system_setting.ServerAddress, system_setting.TaskPublicAddress, common.CryptoSecret
	prevRedis, prevMemory, prevBatch, prevConsume := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled
	prevUpscaleClient := influencerUpscaleHTTPClient
	prevTaskFactory := service.GetTaskAdaptorFunc
	prevCompletedHook := service.OnTaskCompletedFunc
	prevBillingCfg := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		if strings.HasPrefix(key, "billing_setting.") {
			prevBillingCfg[key] = value
		}
		return nil
	}))

	driver := &influencerCLIImageTestDriver{influencerPresetTestDriver: newInfluencerPresetTestDriver()}
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(dialect, dialect)
	t.Setenv("LOG_SQL_DSN", "")
	oldMaster := common.IsMasterNode
	common.IsMasterNode = false
	require.NoError(t, model.InitLogDB())
	common.IsMasterNode = oldMaster
	storage.SetGlobalDriver(driver)
	if prevRedis {
		common.RedisEnabled = false
		t.Cleanup(func() { common.RedisEnabled = true })
	}
	if prevMemory {
		common.MemoryCacheEnabled = false
		t.Cleanup(func() { common.MemoryCacheEnabled = true })
	}
	if prevBatch {
		common.BatchUpdateEnabled = false
		t.Cleanup(func() { common.BatchUpdateEnabled = true })
	}
	if !prevConsume {
		common.LogConsumeEnabled = true
		t.Cleanup(func() { common.LogConsumeEnabled = false })
	}
	system_setting.ServerAddress = "https://gateway.example"
	system_setting.TaskPublicAddress = "https://gateway.example"
	common.CryptoSecret = "upscale-controller-test-secret"
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","upscale-group":"Upscale"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"upscale-group":1}`))
	require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default"]`))

	t.Cleanup(func() {
		waitForTaskArtifactPreheatIdle()
		influencerUpscaleHTTPClient = prevUpscaleClient
		service.GetTaskAdaptorFunc = prevTaskFactory
		service.OnTaskCompletedFunc = prevCompletedHook
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
		storage.SetGlobalDriver(prevStorage)
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(prevGroups))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(prevRatios))
		require.NoError(t, setting.UpdateAutoGroupsByJsonString(prevAuto))
		system_setting.ServerAddress, system_setting.TaskPublicAddress, common.CryptoSecret = prevAddress, prevPublic, prevSecret
		require.NoError(t, config.GlobalConfig.LoadFromDB(prevBillingCfg))
		model.InvalidatePricingCache()
	})
	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "true")

	user := model.User{
		Id:          41,
		Username:    "upscale-owner",
		AffCode:     "upscale-owner",
		Status:      common.UserStatusEnabled,
		Role:        common.RoleCommonUser,
		Group:       "default",
		Quota:       ownerQuota,
		AuthVersion: 1,
		Setting:     `{"billing_preference":"wallet_only"}`,
	}
	require.NoError(t, db.Create(&user).Error)

	rawToken := model.AccessTokenPrefix + "upscale-owner-rw"
	pat := &model.UserAccessToken{
		Id:        101,
		UserId:    user.Id,
		Name:      "upscale-rw",
		TokenHash: model.AccessTokenFingerprint(rawToken),
		TokenHint: model.AccessTokenHint(rawToken),
		ExpiresAt: time.Now().Add(time.Hour).Unix(),
	}
	require.NoError(t, pat.SetScopes([]string{"influencer_creation:read", "influencer_creation:write"}))
	require.NoError(t, db.Create(pat).Error)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/influencer/v1", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", user.Group)
		c.Set("user_group", user.Group)
		user.ToBaseUser().WriteContext(c)
		c.Set("use_access_token", true)
		c.Set("access_token_id", pat.Id)
		c.Set("access_token_scopes", []string{"influencer_creation:read", "influencer_creation:write"})
	})
	RegisterInfluencerCLIRoutes(group)
	engine.GET("/v1/tasks/:key/artifacts/:artifact_key/content", middleware.TokenOrTaskArtifactAccessAuth("key", "artifact_key"), TaskArtifactContent)

	return engine, &user, pat, driver
}

func makeTestImageBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.SetNRGBA(0, 0, color.NRGBA{R: 120, G: 200, B: 80, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func generateTestMP4Bytes(t *testing.T, width, height, fps int, durationSec string) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg executable absent")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe executable absent")
	}
	outPath := filepath.Join(t.TempDir(), "sample.mp4")
	cmd := exec.Command(
		"ffmpeg", "-y", "-f", "lavfi",
		"-i", fmt.Sprintf("color=c=blue:s=%dx%d:r=%d:d=%s", width, height, fps, durationSec),
		"-c:v", "libx264", "-pix_fmt", "yuv420p", outPath,
	)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "ffmpeg sample failed: %s", string(out))
	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	return data
}

func TestInfluencerUpscaleValidationIdempotencyOptionsAndFilters(t *testing.T) {
	engine, user, _, driver := setupInfluencerUpscaleEnv(t, 100000)

	// PAT scope table verification
	rule, ok := middleware.AccessTokenRouteRule("POST /api/influencer/v1/upscales")
	require.True(t, ok)
	assert.Equal(t, "influencer_creation:write", rule.Scope())

	// Before any model abilities exist, options must report both upscale capabilities false.
	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	data := resp["data"].(map[string]any)
	avail := data["availability"].(map[string]any)
	assert.Equal(t, false, avail["image_upscale"])
	assert.Equal(t, false, avail["video_upscale"])
	upscaleOpts := data["upscale"].(map[string]any)
	require.NotNil(t, upscaleOpts["image"])
	require.NotNil(t, upscaleOpts["video"])

	// Bind channels/abilities for nano-banana-3, volc-image-upscale, volc-video-upscale-gen/standard/fast.
	chOpenAI := model.Channel{Id: 11, Name: "nb3-ch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "nano-banana-3", Group: "upscale-group", Key: "k"}
	chJimeng := model.Channel{Id: 12, Name: "jimeng-ch", Type: constant.ChannelTypeJimeng, Status: common.ChannelStatusEnabled, Models: "volc-image-upscale", Group: "upscale-group", Key: "ak|sk"}
	chMediaKit := model.Channel{Id: 13, Name: "mk-ch", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Models: "volc-video-upscale-gen,volc-video-upscale-standard,volc-video-upscale-fast", Group: "upscale-group", Key: "mk-key"}
	chMediaKit.SetSetting(relaykitdto.ChannelSettings{TaskPluginKey: "volc-mediakit"})
	require.NoError(t, model.DB.Create(&chOpenAI).Error)
	require.NoError(t, model.DB.Create(&chJimeng).Error)
	require.NoError(t, model.DB.Create(&chMediaKit).Error)
	for _, b := range []model.Ability{
		{Group: "upscale-group", Model: "nano-banana-3", ChannelId: chOpenAI.Id, Enabled: true},
		{Group: "upscale-group", Model: "volc-image-upscale", ChannelId: chJimeng.Id, Enabled: true},
		{Group: "upscale-group", Model: "volc-video-upscale-gen", ChannelId: chMediaKit.Id, Enabled: true},
		{Group: "upscale-group", Model: "volc-video-upscale-standard", ChannelId: chMediaKit.Id, Enabled: true},
		{Group: "upscale-group", Model: "volc-video-upscale-fast", ChannelId: chMediaKit.Id, Enabled: true},
	} {
		require.NoError(t, model.DB.Create(&b).Error)
	}

	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodGet, "/options", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	avail = resp["data"].(map[string]any)["availability"].(map[string]any)
	assert.Equal(t, true, avail["image_upscale"])
	assert.Equal(t, true, avail["video_upscale"])

	// Validation & cross-field rejection matrix
	badCases := []struct {
		name string
		body gin.H
		code string
	}{
		{"invalid media_type", gin.H{"request_id": "upscale-bad-01", "media_type": "audio", "image_url": "https://cdn.example.test/a.png"}, "invalid_request"},
		{"unknown field rejected", gin.H{"request_id": "upscale-bad-02", "media_type": "video", "video_url": "https://cdn.example.test/v.mp4", "callback_url": "https://evil.test"}, "invalid_request"},
		{"image rejects video params", gin.H{"request_id": "upscale-bad-03", "media_type": "image", "image_url": "https://cdn.example.test/a.png", "fps": 60}, "invalid_request"},
		{"video rejects image params", gin.H{"request_id": "upscale-bad-04", "media_type": "video", "video_url": "https://cdn.example.test/v.mp4", "output_format": "png"}, "invalid_request"},
		{"volc-image-upscale rejects resolution", gin.H{"request_id": "upscale-bad-05", "media_type": "image", "model": "volc-image-upscale", "image_url": "https://cdn.example.test/a.png", "resolution": "4K"}, "invalid_request"},
		{"volc-image-upscale rejects multi images", gin.H{"request_id": "upscale-bad-06", "media_type": "image", "model": "volc-image-upscale", "image_urls": []string{"https://cdn.example.test/1.png", "https://cdn.example.test/2.png"}}, "invalid_request"},
		{"gen rejects resolution_limit", gin.H{"request_id": "upscale-bad-07", "media_type": "video", "model": "volc-video-upscale-gen", "video_url": "https://cdn.example.test/v.mp4", "resolution_limit": 1080}, "invalid_request"},
		{"standard rejects resolution + limit both", gin.H{"request_id": "upscale-bad-08", "media_type": "video", "model": "volc-video-upscale-standard", "video_url": "https://cdn.example.test/v.mp4", "resolution": "1080p", "resolution_limit": 1080}, "invalid_request"},
		{"fast rejects scene", gin.H{"request_id": "upscale-bad-09", "media_type": "video", "model": "volc-video-upscale-fast", "video_url": "https://cdn.example.test/v.mp4", "scene": "aigc"}, "invalid_request"},
		{"standard rejects 6k in PR1", gin.H{"request_id": "upscale-bad-10", "media_type": "video", "model": "volc-video-upscale-standard", "video_url": "https://cdn.example.test/v.mp4", "resolution": "6k"}, "invalid_request"},
		{"non-https url rejected", gin.H{"request_id": "upscale-bad-11", "media_type": "video", "model": "volc-video-upscale-fast", "video_url": "vod://space/id"}, "reference_video_invalid"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", tc.body)
			assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			assert.Equal(t, false, resp["success"])
			assert.Equal(t, tc.code, resp["code"])
			if tc.name == "non-https url rejected" {
				assert.Contains(t, resp["message"], "https://")
			}
		})
	}

	// Cross-user source_task_id must return 404 (not 403) so foreign IDs are not enumerable.
	foreignImgTask := &model.Task{
		TaskID: "foreign-img-task", UserId: 999, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess,
		Properties:  model.Properties{Input: `{"tier":"normal"}`, OriginModelName: influencerImageModel},
		PrivateData: model.TaskPrivateData{ResultURL: "https://8.8.8.8/foreign.png"},
	}
	require.NoError(t, model.DB.Create(foreignImgTask).Error)
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "upscale-foreign-img-1", "media_type": "image", "source_task_id": "foreign-img-task",
	})
	require.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "task_not_found", resp["code"])

	// Owned source_task_id image upscale via nano-banana-3 -> freezes bytes & queues /pg/images/generations with task="upscale".
	ownedImgTask := &model.Task{
		TaskID: "owned-char-task", UserId: user.Id, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess,
		Properties:  model.Properties{Input: `{"tier":"normal"}`, OriginModelName: influencerImageModel},
		PrivateData: model.TaskPrivateData{ResultURL: "https://upstream.example/owned.png"},
	}
	require.NoError(t, model.DB.Create(ownedImgTask).Error)
	ownedPNG := makeTestImageBytes(t, 200, 200)
	_, err := service.PersistTaskArtifact(context.Background(), ownedImgTask, "image", "image/png", ownedPNG)
	require.NoError(t, err)

	reqNB3 := gin.H{
		"request_id":     "upscale-nb3-source-1",
		"media_type":     "image",
		"model":          "nano-banana-3",
		"source_task_id": ownedImgTask.TaskID,
		"resolution":     "4K",
		"output_format":  "jpg",
	}
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", reqNB3)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	nb3Data := resp["data"].(map[string]any)
	nb3TaskID := nb3Data["task_id"].(string)
	assert.Equal(t, "image_upscale", nb3Data["kind"])
	assert.Equal(t, false, nb3Data["replayed"])

	var nb3Task model.Task
	require.NoError(t, model.DB.Where("task_id = ?", nb3TaskID).First(&nb3Task).Error)
	assert.Equal(t, ActionInfluencerUpscale, nb3Task.Action)
	require.NotNil(t, nb3Task.PrivateData.GenerationQueue)
	assert.Equal(t, "/pg/images/generations", nb3Task.PrivateData.GenerationQueue.Path)
	var nb3Out map[string]any
	require.NoError(t, common.Unmarshal(nb3Task.PrivateData.GenerationQueue.Body, &nb3Out))
	assert.Equal(t, "upscale", nb3Out["task"])
	assert.Equal(t, "4K", nb3Out["resolution"])
	assert.Equal(t, "jpeg", nb3Out["output_format"])
	assert.NotContains(t, nb3Out, "prompt")
	nb3URLs := nb3Out["image_urls"].([]any)
	require.Len(t, nb3URLs, 1)
	assert.Contains(t, nb3URLs[0].(string), "/influencer-reference/frozen/")
	assert.NotEmpty(t, driver.objects)

	// Plural external public HTTPS image_urls (no model.File record) must pass findOwnedActiveUpscaleFile -> SSRF check.
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "upscale-nb3-ext-urls-1",
		"media_type": "image",
		"model":      "nano-banana-3",
		"image_urls": []string{"https://8.8.8.8/external-1.png", "https://8.8.8.8/external-2.png"},
		"resolution": "2K",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	extImgTaskID := resp["data"].(map[string]any)["task_id"].(string)

	// Negative file-record checks: foreign owner or expired file_url must reject without external fallthrough.
	require.NoError(t, model.CreateFile(&model.File{
		FileId: "file_foreign_active", UserId: 999, FileName: "foreign.png", StorageKey: "uploads/foreign.png",
		UploadPath: "uploads", FileUrl: "https://8.8.8.8/foreign-owned.png", MimeType: "image/png",
		FileSize: 128, ExpiresAt: time.Now().Add(time.Hour), Status: model.FileStatusActive,
	}))
	require.NoError(t, model.CreateFile(&model.File{
		FileId: "file_owned_expired", UserId: user.Id, FileName: "expired.mp4", StorageKey: "uploads/expired.mp4",
		UploadPath: "uploads", FileUrl: "https://8.8.8.8/owned-expired.mp4", MimeType: "video/mp4",
		FileSize: 128, ExpiresAt: time.Now().Add(-time.Minute), Status: model.FileStatusActive,
	}))
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "upscale-foreign-file-url", "media_type": "image", "model": "nano-banana-3",
		"image_urls": []string{"https://8.8.8.8/foreign-owned.png"},
	})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_reference_image", resp["code"])

	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "upscale-expired-video-file-url", "media_type": "video", "model": service.ModelVolcVideoUpscaleGen,
		"video_url": "https://8.8.8.8/owned-expired.mp4",
	})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "reference_video_invalid", resp["code"])

	// Idempotency replay & conflict checks, plus replay surviving INFLUENCER_CLI_CREATION_ENABLED=false.
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "upscale-nb3-source-1", "media_type": "image", "model": "nano-banana-3",
		"source_task_id": ownedImgTask.TaskID, "resolution": "8K",
	})
	require.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, "creation_request_conflict", resp["code"])

	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "false")
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", reqNB3)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, true, resp["data"].(map[string]any)["replayed"])
	assert.Equal(t, nb3TaskID, resp["data"].(map[string]any)["task_id"])

	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "upscale-blocked-when-disabled", "media_type": "image", "image_url": "https://cdn.example.test/x.png",
	})
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "influencer_creation_disabled", resp["code"])
	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "true")

	// Also insert a synthetic video_upscale task row to verify kind filtering in GET /tasks.
	vidTask := &model.Task{
		TaskID: "synthetic-vid-upscale", UserId: user.Id, Action: ActionInfluencerUpscale, Status: model.TaskStatusQueued,
		Properties: model.Properties{Input: `{"media_type":"video","model":"volc-video-upscale-gen"}`, OriginModelName: "volc-video-upscale-gen"},
		SubmitTime: time.Now().Unix(),
	}
	require.NoError(t, model.DB.Create(vidTask).Error)

	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks?kind=image_upscale", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	items := resp["data"].(map[string]any)["items"].([]any)
	require.Len(t, items, 2)
	assert.ElementsMatch(t, []string{nb3TaskID, extImgTaskID}, []string{
		items[0].(map[string]any)["task_id"].(string),
		items[1].(map[string]any)["task_id"].(string),
	})

	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks?kind=video_upscale", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	items = resp["data"].(map[string]any)["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, "synthetic-vid-upscale", items[0].(map[string]any)["task_id"])
}

type upscaleExternalHostTransport struct {
	fakeHost  string
	targetURL string
	base      http.RoundTripper
}

func (rt upscaleExternalHostTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	if clone.URL.Host == rt.fakeHost {
		clone.URL.Host = strings.TrimPrefix(rt.targetURL, "https://")
		clone.Host = clone.URL.Host
	}
	return rt.base.RoundTrip(clone)
}

func TestInfluencerUpscaleSyncVolcImageE2E(t *testing.T) {
	const initialQuota = 10000
	engine, user, _, driver := setupInfluencerUpscaleEnv(t, initialQuota)

	chJimeng := model.Channel{
		Id: 21, Name: "jimeng-sync", Type: constant.ChannelTypeJimeng,
		Status: common.ChannelStatusEnabled, Models: service.ModelVolcImageUpscale, Group: "upscale-group", Key: "test_ak|test_sk",
	}
	require.NoError(t, model.DB.Create(&chJimeng).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "upscale-group", Model: service.ModelVolcImageUpscale, ChannelId: chJimeng.Id, Enabled: true}).Error)

	expr := fmt.Sprintf(`tier("image", fixed(%.17g)) * image_count`, 0.006/6.8)
	modeBytes, _ := common.Marshal(map[string]string{service.ModelVolcImageUpscale: billing_setting.BillingModeTieredExpr})
	exprBytes, _ := common.Marshal(map[string]string{service.ModelVolcImageUpscale: expr})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": string(modeBytes),
		"billing_setting.billing_expr": string(exprBytes),
	}))
	model.InvalidatePricingCache()

	inputPNG := makeTestImageBytes(t, 128, 128)
	outputPNG := makeTestImageBytes(t, 256, 256)
	var failUpstream atomic.Bool
	var badBase64Upstream atomic.Bool
	var upstreamHits atomic.Int32
	var provider *httptest.Server
	provider = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/input.png" || r.URL.Path == "/uploads/upscale-in.png" || r.URL.Path == "/external-input.png"):
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(inputPNG)
		case r.Method == http.MethodPost:
			upstreamHits.Add(1)
			if failUpstream.Load() {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"code":50000,"message":"upstream upscale busy"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			encodedOut := base64.StdEncoding.EncodeToString(outputPNG)
			if badBase64Upstream.Load() {
				encodedOut = "!!!not-valid-base64!!!"
			}
			respBody, _ := common.Marshal(gin.H{
				"code":    10000,
				"message": "Success",
				"data": gin.H{
					"binary_data_base64": []string{encodedOut},
					"request_id":         "jimeng-upscale-ok",
				},
			})
			_, _ = w.Write(respBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)
	driver.publicOrigin = provider.URL

	allowPrivateTaskMediaTest(t)
	extTransport := upscaleExternalHostTransport{
		fakeHost:  "8.8.8.8",
		targetURL: provider.URL,
		base:      provider.Client().Transport,
	}
	influencerUpscaleHTTPClient = &http.Client{Transport: extTransport}
	relayClient, mediaClient := service.GetHttpClient(), service.GetSSRFProtectedHTTPClient()
	oldRelayTransport, oldMediaTransport := relayClient.Transport, mediaClient.Transport
	relayClient.Transport, mediaClient.Transport = extTransport, extTransport
	t.Cleanup(func() {
		relayClient.Transport, mediaClient.Transport = oldRelayTransport, oldMediaTransport
	})
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", chJimeng.Id).Update("base_url", provider.URL).Error)
	chJimeng.BaseURL = &provider.URL

	// Reject < 50x50 image before accepting.
	tinyPNG := makeTestImageBytes(t, 32, 32)
	tinyKey := "uploads/tiny.png"
	tinyURL := createInfluencerCLIImageUpload(t, user.Id, tinyKey, tinyPNG)
	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "volc-img-tiny-reject",
		"media_type": "image",
		"model":      service.ModelVolcImageUpscale,
		"image_url":  tinyURL,
	})
	require.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Equal(t, "invalid_reference_image", resp["code"])

	// 1. Success path (owned upload -> dispatchSyncImageUpscaleTask -> persisted b64 artifact -> single charge 441)
	inURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/upscale-in.png", inputPNG)
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "volc-img-e2e-ok-1",
		"media_type": "image",
		"model":      service.ModelVolcImageUpscale,
		"image_url":  inURL,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	taskID := resp["data"].(map[string]any)["task_id"].(string)

	scanner := &model.SystemTask{TaskID: "scanner-upscale-img"}
	require.NoError(t, model.DB.Create(scanner).Error)
	require.NoError(t, model.DB.Create(&model.SystemTaskLock{Type: model.SystemTaskTypeGenerationQueue, TaskID: scanner.TaskID, LockedBy: "test-runner", LockedUntil: time.Now().Add(time.Minute).Unix()}).Error)

	claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
	require.NoError(t, err)
	require.Len(t, claimed, 1)

	dispatchInfluencerGeneration(service.WithBypassSSRFForTest(context.Background()), claimed[0], scanner, "test-runner")

	var stored model.Task
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&stored).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), stored.Status, "fail_reason=%s", stored.FailReason)
	assert.Equal(t, 441, stored.Quota)
	assert.Nil(t, stored.PrivateData.GenerationQueue)
	assert.Nil(t, stored.PrivateData.BillingContext)
	assert.Equal(t, int32(1), upstreamHits.Load())

	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks/"+taskID, nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	taskProjection := resp["data"].(map[string]any)
	assert.EqualValues(t, 441, taskProjection["raw_quota"])
	assert.Equal(t, "recorded", taskProjection["quota_status"])

	// Quota must be deducted exactly once (441 quota for 0.006 / 6.8 * 500000).
	updatedUser, err := model.GetUserById(user.Id, false)
	require.NoError(t, err)
	assert.Equal(t, initialQuota-441, updatedUser.Quota)

	// Artifacts endpoint must expose persisted image and serve exact output PNG bytes.
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks/"+taskID+"/artifacts", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	taskData := resp["data"].(map[string]any)
	assert.Equal(t, "succeeded", taskData["status"])
	assert.Equal(t, "ready", taskData["artifact_status"])
	artifacts := taskData["artifacts"].([]any)
	require.Len(t, artifacts, 1)
	artMap := artifacts[0].(map[string]any)
	assert.Equal(t, "image", artMap["key"])
	assert.Equal(t, "image", artMap["type"])
	contentURL := artMap["content_url"].(string)

	// Fetch content directly via generated capability URL (no provider call anymore).
	req := httptest.NewRequest(http.MethodGet, strings.TrimPrefix(contentURL, system_setting.ServerAddress), nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, outputPNG, w.Body.Bytes())

	// 2. Failure path (upstream 502 -> FAILURE terminal state + full refund, balance stays initialQuota-441)
	failUpstream.Store(true)
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "volc-img-e2e-fail-1",
		"media_type": "image",
		"model":      service.ModelVolcImageUpscale,
		"image_url":  inURL,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	failTaskID := resp["data"].(map[string]any)["task_id"].(string)

	claimed, err = model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	dispatchInfluencerGeneration(service.WithBypassSSRFForTest(context.Background()), claimed[0], scanner, "test-runner")

	var failedTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", failTaskID).First(&failedTask).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), failedTask.Status)
	assert.Nil(t, failedTask.PrivateData.BillingContext)

	require.Eventually(t, func() bool {
		userAfterFail, lookupErr := model.GetUserById(user.Id, false)
		return lookupErr == nil && userAfterFail.Quota == initialQuota-441
	}, 2*time.Second, 20*time.Millisecond, "failed sync upscale must refund pre-consumed quota")

	// 3. External public HTTPS URL (no model.File record) + post-200 decode failure -> full refund.
	failUpstream.Store(false)
	badBase64Upstream.Store(true)
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "volc-img-ext-post200-fail",
		"media_type": "image",
		"model":      service.ModelVolcImageUpscale,
		"image_url":  "https://8.8.8.8/external-input.png",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	post200FailTaskID := resp["data"].(map[string]any)["task_id"].(string)

	claimed, err = model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	dispatchInfluencerGeneration(service.WithBypassSSRFForTest(context.Background()), claimed[0], scanner, "test-runner")

	var failedPost200 model.Task
	require.NoError(t, model.DB.Where("task_id = ?", post200FailTaskID).First(&failedPost200).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), failedPost200.Status)
	assert.Contains(t, failedPost200.FailReason, "decode upstream image")
	assert.Zero(t, failedPost200.Quota)

	require.Eventually(t, func() bool {
		userAfterPost200Fail, lookupErr := model.GetUserById(user.Id, false)
		if lookupErr != nil || userAfterPost200Fail.Quota != initialQuota-441 {
			return false
		}
		var refundLogCount int64
		if countErr := model.LOG_DB.Model(&model.Log{}).Where("user_id = ? AND type = ? AND quota = ?", user.Id, model.LogTypeRefund, 441).Count(&refundLogCount).Error; countErr != nil {
			return false
		}
		return refundLogCount == 1
	}, 2*time.Second, 20*time.Millisecond, "post-200 decode failure must refund settled quota and emit refund log")
}

func TestInfluencerUpscaleVideoVolcMediaKitE2E(t *testing.T) {
	mp4Bytes := generateTestMP4Bytes(t, 1280, 720, 30, "2.0")
	upscaledMP4Bytes := generateTestMP4Bytes(t, 1920, 1080, 60, "2.0")

	const initialQuota = 200000
	engine, user, _, driver := setupInfluencerUpscaleEnv(t, initialQuota)

	oldPollLimit := constant.TaskQueryLimit
	constant.TaskQueryLimit = 100
	t.Cleanup(func() { constant.TaskQueryLimit = oldPollLimit })
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		return relay.GetTaskAdaptor(platform)
	}
	service.OnTaskCompletedFunc = ScheduleCompletedTaskArtifactPersist

	chMediaKit := model.Channel{
		Id: 31, Name: "mediakit-e2e", Type: constant.ChannelTypeTaskPlugin,
		Status: common.ChannelStatusEnabled, Models: service.ModelVolcVideoUpscaleGen, Group: "upscale-group", Key: "mk-vendor-secret",
	}
	chMediaKit.SetSetting(relaykitdto.ChannelSettings{TaskPluginKey: "volc-mediakit"})
	require.NoError(t, model.DB.Create(&chMediaKit).Error)
	require.NoError(t, model.DB.Create(&model.Ability{Group: "upscale-group", Model: service.ModelVolcVideoUpscaleGen, ChannelId: chMediaKit.Id, Enabled: true}).Error)

	mkExpr := `u("resolution") == "720p" && u("fps_tier") == "lte30" ? tier("720p_30", u("seconds") * 0.006127) : u("resolution") == "720p" && u("fps_tier") == "30_60" ? tier("720p_60", u("seconds") * 0.012255) : u("resolution") == "720p" && u("fps_tier") == "60_120" ? tier("720p_120", u("seconds") * 0.024510) : u("resolution") == "1080p" && u("fps_tier") == "lte30" ? tier("1080p_30", u("seconds") * 0.012255) : u("resolution") == "1080p" && u("fps_tier") == "30_60" ? tier("1080p_60", u("seconds") * 0.024510) : u("resolution") == "1080p" && u("fps_tier") == "60_120" ? tier("1080p_120", u("seconds") * 0.049020) : u("resolution") == "2k" && u("fps_tier") == "lte30" ? tier("2k_30", u("seconds") * 0.024510) : u("resolution") == "2k" && u("fps_tier") == "30_60" ? tier("2k_60", u("seconds") * 0.049020) : u("resolution") == "2k" && u("fps_tier") == "60_120" ? tier("2k_120", u("seconds") * 0.098039) : u("resolution") == "4k" && u("fps_tier") == "lte30" ? tier("4k_30", u("seconds") * 0.049020) : u("resolution") == "4k" && u("fps_tier") == "30_60" ? tier("4k_60", u("seconds") * 0.098039) : tier("4k_120", u("seconds") * 0.196078)`
	plugExprBytes, _ := common.Marshal(map[string]string{
		billing_setting.PluginBillingExprKey("volc-mediakit", service.ModelVolcVideoUpscaleGen): mkExpr,
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		billing_setting.PluginBillingExprOption: string(plugExprBytes),
	}))
	model.InvalidatePricingCache()

	var failPoll atomic.Bool
	var submitAuthHeader string
	var submitBody map[string]any
	var outputFetchCount atomic.Int32
	var provider *httptest.Server
	provider = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && (r.URL.Path == "/source.mp4" || r.URL.Path == "/external-clip.mp4"):
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(mp4Bytes)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/tools/enhance-video-generative":
			submitAuthHeader = r.Header.Get("Authorization")
			require.NoError(t, common.DecodeJson(r.Body, &submitBody))
			taskIDUpstream := "mk-job-ok"
			if failPoll.Load() {
				taskIDUpstream = "mk-job-fail"
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(fmt.Sprintf(`{"success":true,"task_id":%q,"status":"queued"}`, taskIDUpstream)))
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v1/tasks/"):
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, "mk-job-fail") {
				_, _ = w.Write([]byte(`{"success":true,"task_id":"mk-job-fail","status":"failed","error":{"code":"EnhanceFailed","message":"upstream video decode error"}}`))
				return
			}
			_, _ = w.Write([]byte(fmt.Sprintf(`{"success":true,"task_id":"mk-job-ok","status":"completed","result":{"video_url":"%s/output.mp4","duration":2.0,"fps":60,"resolution":"1920x1080"}}`, provider.URL)))
		case r.Method == http.MethodGet && r.URL.Path == "/output.mp4":
			outputFetchCount.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write(upscaledMP4Bytes)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(provider.Close)

	allowPrivateTaskMediaTest(t)
	extVideoTransport := upscaleExternalHostTransport{
		fakeHost:  "8.8.8.8",
		targetURL: provider.URL,
		base:      provider.Client().Transport,
	}
	influencerUpscaleHTTPClient = &http.Client{Transport: extVideoTransport}
	relayClient, mediaClient := service.GetHttpClient(), service.GetSSRFProtectedHTTPClient()
	oldRelayTransport, oldMediaTransport := relayClient.Transport, mediaClient.Transport
	relayClient.Transport, mediaClient.Transport = extVideoTransport, extVideoTransport
	t.Cleanup(func() {
		relayClient.Transport, mediaClient.Transport = oldRelayTransport, oldMediaTransport
	})
	require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", chMediaKit.Id).Update("base_url", provider.URL).Error)
	chMediaKit.BaseURL = &provider.URL

	// 1. Upload/create source video & submit via /api/influencer/v1/upscales
	inVideoKey := "uploads/in-sample.mp4"
	inVideoURL, err := driver.Upload(context.Background(), inVideoKey, mp4Bytes, "video/mp4")
	require.NoError(t, err)
	require.NoError(t, model.CreateFile(&model.File{
		FileId:     "file_in_sample_mp4",
		UserId:     user.Id,
		FileName:   "in-sample.mp4",
		StorageKey: inVideoKey,
		UploadPath: "uploads",
		FileUrl:    inVideoURL,
		MimeType:   "video/mp4",
		FileSize:   int64(len(mp4Bytes)),
		ExpiresAt:  time.Now().Add(time.Hour),
		Status:     model.FileStatusActive,
	}))

	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "volc-vid-e2e-ok-1",
		"media_type": "video",
		"model":      service.ModelVolcVideoUpscaleGen,
		"video_url":  inVideoURL,
		"resolution": "1080p",
		"fps":        60,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	taskID := resp["data"].(map[string]any)["task_id"].(string)

	// Verify frozen probe saved and input file frozen
	var waiting model.Task
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&waiting).Error)
	require.NotNil(t, waiting.PrivateData.GenerationQueue)
	require.NotNil(t, waiting.PrivateData.GenerationQueue.VideoUpscaleProbe)
	assert.Equal(t, 1280, waiting.PrivateData.GenerationQueue.VideoUpscaleProbe.Width)
	assert.Equal(t, 720, waiting.PrivateData.GenerationQueue.VideoUpscaleProbe.Height)
	assert.True(t, waiting.PrivateData.GenerationQueue.VideoUpscaleProbe.IsSDR)
	assert.Contains(t, waiting.PrivateData.GenerationQueue.VideoUpscaleProbe.SourceURL, "/influencer-reference/frozen/")

	scanner := &model.SystemTask{TaskID: "scanner-upscale-vid"}
	require.NoError(t, model.DB.Create(scanner).Error)
	require.NoError(t, model.DB.Create(&model.SystemTaskLock{Type: model.SystemTaskTypeGenerationQueue, TaskID: scanner.TaskID, LockedBy: "test-runner", LockedUntil: time.Now().Add(time.Minute).Unix()}).Error)

	claimed, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
	require.NoError(t, err)
	require.Len(t, claimed, 1)

	dispatchInfluencerGeneration(context.Background(), claimed[0], scanner, "test-runner")

	// Submit assertions: _probe stripped, Bearer header present, frozen URL sent upstream.
	assert.Equal(t, "Bearer mk-vendor-secret", submitAuthHeader)
	assert.NotContains(t, submitBody, "_probe")
	assert.NotContains(t, submitBody, "model")
	assert.Contains(t, submitBody["video_url"], "/influencer-reference/frozen/")
	assert.Equal(t, "1080p", submitBody["resolution"])
	assert.EqualValues(t, 60, submitBody["fps"])

	var submitted model.Task
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&submitted).Error)
	assert.Equal(t, model.TaskStatusNotStart, submitted.Status, "fail_reason=%s", submitted.FailReason)
	assert.Equal(t, "mk-job-ok", submitted.PrivateData.UpstreamTaskID)

	// Poll completion -> settlement + OnTaskCompletedFunc -> background persistence.
	service.RunTaskPollingOnce(context.Background(), nil)

	var completed model.Task
	require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&completed).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), completed.Status)
	assert.NotNil(t, completed.PrivateData.BillingContext)
	assert.Positive(t, completed.Quota)
	settledQuota := completed.Quota
	userAfterOK, err := model.GetUserById(user.Id, false)
	require.NoError(t, err)
	assert.Equal(t, initialQuota-settledQuota, userAfterOK.Quota)

	// Wait for OnTaskCompletedFunc background preheat worker (video + derived cover) to finish before next step / cleanup.
	require.Eventually(t, func() bool {
		return service.IsTaskArtifactStored(&completed, "video")
	}, 10*time.Second, 20*time.Millisecond, "completed video artifact must persist automatically on task completion")
	waitForTaskArtifactPreheatIdle()
	assert.GreaterOrEqual(t, outputFetchCount.Load(), int32(1))

	// 2. Failure poll -> FAILURE terminal state & full refund of pre-consumed quota.
	failPoll.Store(true)
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "volc-vid-e2e-fail-1",
		"media_type": "video",
		"model":      service.ModelVolcVideoUpscaleGen,
		"video_url":  inVideoURL,
		"resolution": "1080p",
		"fps":        60,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	failTaskID := resp["data"].(map[string]any)["task_id"].(string)

	claimedFail, err := model.ClaimGenerationTasks(context.Background(), user.Id, scanner.TaskID)
	require.NoError(t, err)
	require.Len(t, claimedFail, 1)
	dispatchInfluencerGeneration(context.Background(), claimedFail[0], scanner, "test-runner")

	service.RunTaskPollingOnce(context.Background(), nil)
	var failed model.Task
	require.NoError(t, model.DB.Where("task_id = ?", failTaskID).First(&failed).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), failed.Status)
	assert.Contains(t, failed.FailReason, "upstream video decode error")
	userAfterFail, err := model.GetUserById(user.Id, false)
	require.NoError(t, err)
	assert.Equal(t, initialQuota-settledQuota, userAfterFail.Quota, "failed video upscale poll must refund pre-consumed quota")

	// 3. External public HTTPS video URL (no model.File record) must pass validation, probe, and freeze.
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
		"request_id": "volc-vid-ext-url-1",
		"media_type": "video",
		"model":      service.ModelVolcVideoUpscaleGen,
		"video_url":  "https://8.8.8.8/external-clip.mp4",
		"resolution": "1080p",
		"fps":        60,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	extVidTaskID := resp["data"].(map[string]any)["task_id"].(string)
	var extVidWaiting model.Task
	require.NoError(t, model.DB.Where("task_id = ?", extVidTaskID).First(&extVidWaiting).Error)
	require.NotNil(t, extVidWaiting.PrivateData.GenerationQueue)
	require.NotNil(t, extVidWaiting.PrivateData.GenerationQueue.VideoUpscaleProbe)
	assert.Equal(t, 1280, extVidWaiting.PrivateData.GenerationQueue.VideoUpscaleProbe.Width)
	assert.Contains(t, extVidWaiting.PrivateData.GenerationQueue.VideoUpscaleProbe.SourceURL, "/influencer-reference/frozen/")

	// Close upstream server and confirm playback still serves persisted MP4 from object store.
	provider.Close()
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks/"+taskID+"/artifacts", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	artifacts := resp["data"].(map[string]any)["artifacts"].([]any)
	require.Len(t, artifacts, 1)
	contentURL := artifacts[0].(map[string]any)["content_url"].(string)

	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, strings.TrimPrefix(contentURL, system_setting.ServerAddress), nil))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, upscaledMP4Bytes, w.Body.Bytes())
}

func TestInfluencerWebUpscaleSessionRoutes(t *testing.T) {
	mp4Bytes := generateTestMP4Bytes(t, 1280, 720, 30, "2.0")
	cliEngine, user, _, _ := setupInfluencerUpscaleEnv(t, 100000)
	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "false")

	chOpenAI := model.Channel{Id: 31, Name: "web-nb3-ch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "nano-banana-3", Group: "upscale-group", Key: "k"}
	chMediaKit := model.Channel{Id: 32, Name: "web-mk-ch", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Models: "volc-video-upscale-gen,volc-video-upscale-standard,volc-video-upscale-fast", Group: "upscale-group", Key: "mk-key"}
	chMediaKit.SetSetting(relaykitdto.ChannelSettings{TaskPluginKey: "volc-mediakit"})
	require.NoError(t, model.DB.Create(&chOpenAI).Error)
	require.NoError(t, model.DB.Create(&chMediaKit).Error)
	for _, b := range []model.Ability{
		{Group: "upscale-group", Model: "nano-banana-3", ChannelId: chOpenAI.Id, Enabled: true},
		{Group: "upscale-group", Model: "volc-video-upscale-gen", ChannelId: chMediaKit.Id, Enabled: true},
	} {
		require.NoError(t, model.DB.Create(&b).Error)
	}

	// Register browser-session /pg/influencer/upscale* routes without PAT flags.
	sessionEngine := gin.New()
	pgGroup := sessionEngine.Group("/pg", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", user.Group)
		c.Set("user_group", user.Group)
		user.ToBaseUser().WriteContext(c)
		c.Set("use_access_token", false)
	})
	pgGroup.GET("/influencer/upscale/options", GetInfluencerUpscaleOptions)
	pgGroup.POST("/influencer/upscale", PostInfluencerUpscale)

	// 1. Options succeed for session even when CLI creation switch is disabled.
	optReq := httptest.NewRequest(http.MethodGet, "/pg/influencer/upscale/options", nil)
	optRec := httptest.NewRecorder()
	sessionEngine.ServeHTTP(optRec, optReq)
	require.Equal(t, http.StatusOK, optRec.Code, optRec.Body.String())
	var optResp map[string]any
	require.NoError(t, common.Unmarshal(optRec.Body.Bytes(), &optResp))
	optData := optResp["data"].(map[string]any)
	optAvail := optData["availability"].(map[string]any)
	assert.Equal(t, true, optAvail["image_upscale"])
	assert.Equal(t, true, optAvail["video_upscale"])

	// 2. Rejects PAT access token usage.
	patEngine := gin.New()
	patEngine.POST("/pg/influencer/upscale", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("use_access_token", true)
		c.Next()
	}, PostInfluencerUpscale)
	patReq := httptest.NewRequest(http.MethodPost, "/pg/influencer/upscale", strings.NewReader(`{"media_type":"image","image_url":"https://8.8.8.8/in.png"}`))
	patReq.Header.Set("Content-Type", "application/json")
	patRec := httptest.NewRecorder()
	patEngine.ServeHTTP(patRec, patReq)
	assert.Equal(t, http.StatusUnauthorized, patRec.Code)

	// 3. Rejects unknown request_id field on session endpoint.
	badBody := []byte(`{"request_id":"should-not-accept","media_type":"image","image_url":"https://8.8.8.8/in.png"}`)
	badReq := httptest.NewRequest(http.MethodPost, "/pg/influencer/upscale", bytes.NewReader(badBody))
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	sessionEngine.ServeHTTP(badRec, badReq)
	assert.Equal(t, http.StatusBadRequest, badRec.Code)

	// 4. Image upscale submission succeeds without request_id and enqueues ActionInfluencerUpscale.
	imgURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/web-img.png", makeTestImageBytes(t, 128, 128))
	imgBody := []byte(fmt.Sprintf(`{"media_type":"image","model":"nano-banana-3","image_url":%q,"resolution":"4K","output_format":"png"}`, imgURL))
	imgReq := httptest.NewRequest(http.MethodPost, "/pg/influencer/upscale", bytes.NewReader(imgBody))
	imgReq.Header.Set("Content-Type", "application/json")
	imgRec := httptest.NewRecorder()
	sessionEngine.ServeHTTP(imgRec, imgReq)
	require.Equal(t, http.StatusOK, imgRec.Code, imgRec.Body.String())
	var imgResp map[string]any
	require.NoError(t, common.Unmarshal(imgRec.Body.Bytes(), &imgResp))
	imgTaskID, _ := imgResp["task_id"].(string)
	require.NotEmpty(t, imgTaskID)
	assert.Equal(t, "queued", imgResp["status"])

	var imgTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", imgTaskID).First(&imgTask).Error)
	assert.Equal(t, ActionInfluencerUpscale, imgTask.Action)
	assert.Equal(t, "nano-banana-3", imgTask.Properties.OriginModelName)

	// 5. Video upscale submission works with owned MP4 upload and writes VideoUpscaleProbe.
	vidURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/web-vid.mp4", mp4Bytes)
	vidBody := []byte(fmt.Sprintf(`{"media_type":"video","model":"volc-video-upscale-gen","video_url":%q,"resolution":"1080p","fps":60}`, vidURL))
	vidReq := httptest.NewRequest(http.MethodPost, "/pg/influencer/upscale", bytes.NewReader(vidBody))
	vidReq.Header.Set("Content-Type", "application/json")
	vidRec := httptest.NewRecorder()
	sessionEngine.ServeHTTP(vidRec, vidReq)
	require.Equal(t, http.StatusOK, vidRec.Code, vidRec.Body.String())
	var vidResp map[string]any
	require.NoError(t, common.Unmarshal(vidRec.Body.Bytes(), &vidResp))
	vidTaskID, _ := vidResp["task_id"].(string)
	require.NotEmpty(t, vidTaskID)

	var vidTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", vidTaskID).First(&vidTask).Error)
	assert.Equal(t, ActionInfluencerUpscale, vidTask.Action)
	require.NotNil(t, vidTask.PrivateData.GenerationQueue)
	require.NotNil(t, vidTask.PrivateData.GenerationQueue.VideoUpscaleProbe)
	assert.Equal(t, 1280, vidTask.PrivateData.GenerationQueue.VideoUpscaleProbe.Width)
	assert.Contains(t, vidTask.PrivateData.GenerationQueue.VideoUpscaleProbe.SourceURL, "/influencer-reference/frozen/")

	// 6. Keep CLI engine reference valid & confirm CLI remains blocked when switch is false.
	cliRec, _ := influencerCLIAPIRequest(t, cliEngine, http.MethodPost, "/upscales", gin.H{
		"request_id": "cli-disabled-check-1",
		"media_type": "image",
		"image_url":  imgURL,
	})
	assert.Equal(t, http.StatusServiceUnavailable, cliRec.Code)
}

func TestInfluencerUpscaleOptionsBillingQuote(t *testing.T) {
	cliEngine, user, _, _ := setupInfluencerUpscaleEnv(t, 100000)
	require.NoError(t, model.DB.AutoMigrate(&model.Model{}, &model.Vendor{}))

	prevGroupSpecial := ratio_setting.GroupGroupRatio2JSONString()
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(prevGroupSpecial))
		model.InvalidatePricingCache()
	})
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","vip":"VIP","upscale-group":"Upscale"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"vip":1,"upscale-group":1}`))
	require.NoError(t, ratio_setting.UpdateGroupGroupRatioByJSONString(`{"vip":{"upscale-group":0.5}}`))
	require.NoError(t, model.DB.Model(user).Update("group", "vip").Error)
	user.Group = "vip"

	// Register real volc-mediakit plugin metadata for tiered task usage schema.
	pluginSrc, err := os.ReadFile(filepath.Join("..", "plugins", "tasks", "volc-mediakit", "plugin.js"))
	require.NoError(t, err)
	_, err = jsplugin.DefaultRegistry.Register(string(pluginSrc), jsplugin.Options{Key: "volc-mediakit"})
	require.NoError(t, err)
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister("volc-mediakit") })

	// Bind channels & abilities for all 5 upscale models; keep nano-banana-3 enabled without billing expr,
	// and disable volc-video-upscale-fast to assert unavailable models omit billing_quote.
	chOpenAI := model.Channel{Id: 21, Name: "nb3-ch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: "nano-banana-3", Group: "upscale-group", Key: "k"}
	chJimeng := model.Channel{Id: 22, Name: "jimeng-ch", Type: constant.ChannelTypeJimeng, Status: common.ChannelStatusEnabled, Models: "volc-image-upscale", Group: "upscale-group", Key: "ak|sk"}
	chMediaKit := model.Channel{Id: 23, Name: "mk-ch", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Models: "volc-video-upscale-gen,volc-video-upscale-standard,volc-video-upscale-fast", Group: "upscale-group", Key: "mk-key"}
	chMediaKit.SetSetting(relaykitdto.ChannelSettings{TaskPluginKey: "volc-mediakit"})
	require.NoError(t, model.DB.Create(&chOpenAI).Error)
	require.NoError(t, model.DB.Create(&chJimeng).Error)
	require.NoError(t, model.DB.Create(&chMediaKit).Error)
	for _, b := range []model.Ability{
		{Group: "upscale-group", Model: "nano-banana-3", ChannelId: chOpenAI.Id, Enabled: true},
		{Group: "upscale-group", Model: "volc-image-upscale", ChannelId: chJimeng.Id, Enabled: true},
		{Group: "upscale-group", Model: "volc-video-upscale-gen", ChannelId: chMediaKit.Id, Enabled: true},
		{Group: "upscale-group", Model: "volc-video-upscale-standard", ChannelId: chMediaKit.Id, Enabled: true},
		{Group: "upscale-group", Model: "volc-video-upscale-fast", ChannelId: chMediaKit.Id, Enabled: false},
	} {
		require.NoError(t, model.DB.Create(&b).Error)
	}

	// Hide models from public /api/pricing catalog via status = 0 (non-deleted).
	for _, hiddenName := range []string{service.ModelVolcImageUpscale, service.ModelVolcVideoUpscaleGen} {
		m := model.Model{ModelName: hiddenName, Status: 0}
		require.NoError(t, model.DB.Create(&m).Error)
		require.NoError(t, model.DB.Model(&m).Update("status", 0).Error)
	}

	const genVideoExpr = `u("resolution") == "720p" && u("fps_tier") == "lte30" ? tier("720p_30", u("seconds") * 0.006127) : u("resolution") == "720p" && u("fps_tier") == "30_60" ? tier("720p_60", u("seconds") * 0.012255) : u("resolution") == "720p" && u("fps_tier") == "60_120" ? tier("720p_120", u("seconds") * 0.024510) : u("resolution") == "1080p" && u("fps_tier") == "lte30" ? tier("1080p_30", u("seconds") * 0.012255) : u("resolution") == "1080p" && u("fps_tier") == "30_60" ? tier("1080p_60", u("seconds") * 0.024510) : u("resolution") == "1080p" && u("fps_tier") == "60_120" ? tier("1080p_120", u("seconds") * 0.049020) : u("resolution") == "2k" && u("fps_tier") == "lte30" ? tier("2k_30", u("seconds") * 0.024510) : u("resolution") == "2k" && u("fps_tier") == "30_60" ? tier("2k_60", u("seconds") * 0.049020) : u("resolution") == "2k" && u("fps_tier") == "60_120" ? tier("2k_120", u("seconds") * 0.098039) : u("resolution") == "4k" && u("fps_tier") == "lte30" ? tier("4k_30", u("seconds") * 0.049020) : u("resolution") == "4k" && u("fps_tier") == "30_60" ? tier("4k_60", u("seconds") * 0.098039) : tier("4k_120", u("seconds") * 0.196078)`
	modeBytes, err := common.Marshal(map[string]string{
		service.ModelVolcImageUpscale:         billing_setting.BillingModeTieredExpr,
		service.ModelVolcVideoUpscaleGen:      billing_setting.BillingModeTieredExpr,
		service.ModelVolcVideoUpscaleStandard: billing_setting.BillingModeTieredExpr,
		service.ModelVolcVideoUpscaleFast:     billing_setting.BillingModeTieredExpr,
	})
	require.NoError(t, err)
	exprBytes, err := common.Marshal(map[string]string{
		service.ModelVolcImageUpscale:         fmt.Sprintf(`tier("image", fixed(%.17g)) * image_count`, 0.006/6.8),
		service.ModelVolcVideoUpscaleGen:      genVideoExpr,
		service.ModelVolcVideoUpscaleStandard: genVideoExpr,
		service.ModelVolcVideoUpscaleFast:     genVideoExpr,
	})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": string(modeBytes),
		"billing_setting.billing_expr": string(exprBytes),
	}))

	// Verify hidden models stay absent from public /api/pricing catalog.
	model.InvalidatePricingCache()
	for _, row := range model.GetCatalogPricing() {
		assert.NotEqual(t, service.ModelVolcImageUpscale, row.ModelName)
		assert.NotEqual(t, service.ModelVolcVideoUpscaleGen, row.ModelName)
	}

	sessionEngine := gin.New()
	pgGroup := sessionEngine.Group("/pg", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", user.Group)
		c.Set("user_group", user.Group)
		user.ToBaseUser().WriteContext(c)
	})
	pgGroup.GET("/influencer/upscale/options", GetInfluencerUpscaleOptions)

	findModel := func(t *testing.T, items []any, id string) map[string]any {
		t.Helper()
		for _, raw := range items {
			m := raw.(map[string]any)
			if m["id"] == id {
				return m
			}
		}
		t.Fatalf("model %s not found in options", id)
		return nil
	}

	assertOptionsPayload := func(t *testing.T, data map[string]any) {
		t.Helper()
		upscaleOpts := data["upscale"].(map[string]any)
		imgModels := upscaleOpts["image"].(map[string]any)["models"].([]any)
		vidModels := upscaleOpts["video"].(map[string]any)["models"].([]any)

		nb3 := findModel(t, imgModels, nanoBanana3ModelName)
		assert.Equal(t, true, nb3["available"])
		_, nb3HasQuote := nb3["billing_quote"]
		assert.False(t, nb3HasQuote, "unpriced model must omit billing_quote")

		volcImg := findModel(t, imgModels, service.ModelVolcImageUpscale)
		assert.Equal(t, true, volcImg["available"])
		imgQuote := volcImg["billing_quote"].(map[string]any)
		assert.Equal(t, model.BillingQuoteKindLinear, imgQuote["kind"])
		assert.Equal(t, "image", imgQuote["unit"])
		assert.Equal(t, "image_count", imgQuote["quantity_field"])
		assert.InDelta(t, 0.006/6.8, imgQuote["base_usd"].(float64), 1e-12)
		imgGroupQuote := imgQuote["groups"].(map[string]any)["upscale-group"].(map[string]any)
		assert.InDelta(t, 0.5, imgGroupQuote["ratio"].(float64), 1e-9)
		assert.InDelta(t, 0.5*(0.006/6.8), imgGroupQuote["unit_usd"].(float64), 1e-12)

		gen := findModel(t, vidModels, service.ModelVolcVideoUpscaleGen)
		assert.Equal(t, true, gen["available"])
		genQuote := gen["billing_quote"].(map[string]any)
		assert.Equal(t, model.BillingQuoteKindTiered, genQuote["kind"])
		assert.Equal(t, "second", genQuote["unit"])
		assert.Equal(t, "seconds", genQuote["quantity_field"])
		assert.ElementsMatch(t, []string{"fps_tier", "resolution"}, genQuote["dimensions"].([]any))
		genTiers := genQuote["tiers"].([]any)
		assert.Len(t, genTiers, 12)
		genGroupQuote := genQuote["groups"].(map[string]any)["upscale-group"].(map[string]any)
		assert.InDelta(t, 0.5, genGroupQuote["ratio"].(float64), 1e-9)
		genGroupTiers := genGroupQuote["tiers"].([]any)
		assert.Len(t, genGroupTiers, 12)

		fast := findModel(t, vidModels, service.ModelVolcVideoUpscaleFast)
		assert.Equal(t, false, fast["available"])
		_, fastHasQuote := fast["billing_quote"]
		assert.False(t, fastHasQuote, "unavailable model must omit billing_quote")
	}

	t.Run("CLI options endpoint", func(t *testing.T) {
		rec, resp := influencerCLIAPIRequest(t, cliEngine, http.MethodGet, "/options", nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assertOptionsPayload(t, resp["data"].(map[string]any))
	})

	t.Run("PG session options endpoint", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/pg/influencer/upscale/options", nil)
		rec := httptest.NewRecorder()
		sessionEngine.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp map[string]any
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		assertOptionsPayload(t, resp["data"].(map[string]any))
	})

	t.Run("nano-banana-3 scopes route dimension to channel model mapping", func(t *testing.T) {
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", chOpenAI.Id).
			Update("model_mapping", `{"nano-banana-3":"nano-banana-3-ext"}`).Error)
		const nb3Expr = `u("route") == "official" && u("resolution") == "8K" ? tier("official_8k", u("image_count") * 0.360) : u("route") == "official" && u("resolution") == "4K" ? tier("official_4k", u("image_count") * 0.130) : u("route") == "official" && u("resolution") == "2K" ? tier("official_2k", u("image_count") * 0.060) : u("route") == "official" && u("resolution") == "1K" ? tier("official_1k", u("image_count") * 0.042) : u("route") == "ext" && u("resolution") == "8K" ? tier("ext_8k", u("image_count") * 0.028) : u("route") == "ext" && u("resolution") == "4K" ? tier("ext_4k", u("image_count") * 0.025) : u("route") == "ext" && u("resolution") == "2K" ? tier("ext_2k", u("image_count") * 0.019) : tier("ext_1k", u("image_count") * 0.016)`
		extModes, err := common.Marshal(map[string]string{
			nanoBanana3ModelName:             billing_setting.BillingModeTieredExpr,
			service.ModelVolcImageUpscale:    billing_setting.BillingModeTieredExpr,
			service.ModelVolcVideoUpscaleGen: billing_setting.BillingModeTieredExpr,
		})
		require.NoError(t, err)
		extExprs, err := common.Marshal(map[string]string{
			nanoBanana3ModelName:             nb3Expr,
			service.ModelVolcImageUpscale:    fmt.Sprintf(`tier("image", fixed(%.17g)) * image_count`, 0.006/6.8),
			service.ModelVolcVideoUpscaleGen: genVideoExpr,
		})
		require.NoError(t, err)
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"billing_setting.billing_mode": string(extModes),
			"billing_setting.billing_expr": string(extExprs),
		}))
		model.InvalidatePricingCache()

		rec, resp := influencerCLIAPIRequest(t, cliEngine, http.MethodGet, "/options", nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		upscaleOpts := resp["data"].(map[string]any)["upscale"].(map[string]any)
		imgModels := upscaleOpts["image"].(map[string]any)["models"].([]any)
		nb3 := findModel(t, imgModels, nanoBanana3ModelName)
		nb3Quote := nb3["billing_quote"].(map[string]any)
		assert.Equal(t, model.BillingQuoteKindTiered, nb3Quote["kind"])
		groupTiers := nb3Quote["groups"].(map[string]any)["upscale-group"].(map[string]any)["tiers"].([]any)
		require.Len(t, groupTiers, 4)
		for _, rawTier := range groupTiers {
			tierObj := rawTier.(map[string]any)
			tierName := tierObj["tier"].(string)
			assert.True(t, strings.HasPrefix(tierName, "ext_"), "expected ext route tier only, got %s", tierName)
			assert.Equal(t, "ext", tierObj["when"].(map[string]any)["route"])
			if tierName == "ext_2k" {
				assert.InDelta(t, 0.5*0.019, tierObj["unit_usd"].(float64), 1e-12)
			}
		}
	})
}

func TestInfluencerImageUpscaleDefaultModelSelection(t *testing.T) {
	t.Run("both available prefers volc-image-upscale and infers nano-banana-3 for nb3 params", func(t *testing.T) {
		engine, user, _, _ := setupInfluencerUpscaleEnv(t, 100000)
		chNB3 := model.Channel{Id: 61, Name: "nb3-ch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: nanoBanana3ModelName, Group: "upscale-group", Key: "k"}
		chVolc := model.Channel{Id: 62, Name: "volc-ch", Type: constant.ChannelTypeJimeng, Status: common.ChannelStatusEnabled, Models: service.ModelVolcImageUpscale, Group: "upscale-group", Key: "ak|sk"}
		require.NoError(t, model.DB.Create(&chNB3).Error)
		require.NoError(t, model.DB.Create(&chVolc).Error)
		require.NoError(t, model.DB.Create(&model.Ability{Group: "upscale-group", Model: nanoBanana3ModelName, ChannelId: chNB3.Id, Enabled: true}).Error)
		require.NoError(t, model.DB.Create(&model.Ability{Group: "upscale-group", Model: service.ModelVolcImageUpscale, ChannelId: chVolc.Id, Enabled: true}).Error)

		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options", nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		imgOpts := resp["data"].(map[string]any)["upscale"].(map[string]any)["image"].(map[string]any)
		assert.Equal(t, service.ModelVolcImageUpscale, imgOpts["default_model"])
		models := imgOpts["models"].([]any)
		require.Len(t, models, 2)
		assert.Equal(t, service.ModelVolcImageUpscale, models[0].(map[string]any)["id"])
		assert.Equal(t, nanoBanana3ModelName, models[1].(map[string]any)["id"])

		imgURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/default-both-1.png", makeTestImageBytes(t, 128, 128))
		rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
			"request_id": "upscale-default-both-single",
			"media_type": "image",
			"image_url":  imgURL,
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		taskID := resp["data"].(map[string]any)["task_id"].(string)
		var stored model.Task
		require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&stored).Error)
		assert.Equal(t, service.ModelVolcImageUpscale, stored.Properties.OriginModelName)
		require.NotNil(t, stored.PrivateData.GenerationQueue)
		assert.Equal(t, "/pg/images/edits", stored.PrivateData.GenerationQueue.Path)

		rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
			"request_id": "upscale-default-both-res",
			"media_type": "image",
			"image_url":  imgURL,
			"resolution": "4K",
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		resTaskID := resp["data"].(map[string]any)["task_id"].(string)
		var resTask model.Task
		require.NoError(t, model.DB.Where("task_id = ?", resTaskID).First(&resTask).Error)
		assert.Equal(t, nanoBanana3ModelName, resTask.Properties.OriginModelName)
		require.NotNil(t, resTask.PrivateData.GenerationQueue)
		assert.Equal(t, "/pg/images/generations", resTask.PrivateData.GenerationQueue.Path)

		imgURL2 := createInfluencerCLIImageUpload(t, user.Id, "uploads/default-both-2.png", makeTestImageBytes(t, 128, 128))
		rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
			"request_id": "upscale-default-both-multi",
			"media_type": "image",
			"image_urls": []string{imgURL, imgURL2},
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		multiTaskID := resp["data"].(map[string]any)["task_id"].(string)
		var multiTask model.Task
		require.NoError(t, model.DB.Where("task_id = ?", multiTaskID).First(&multiTask).Error)
		assert.Equal(t, nanoBanana3ModelName, multiTask.Properties.OriginModelName)
	})

	t.Run("only volc-image-upscale available uses volc-image-upscale", func(t *testing.T) {
		engine, user, _, _ := setupInfluencerUpscaleEnv(t, 100000)
		chVolc := model.Channel{Id: 63, Name: "volc-only-ch", Type: constant.ChannelTypeJimeng, Status: common.ChannelStatusEnabled, Models: service.ModelVolcImageUpscale, Group: "upscale-group", Key: "ak|sk"}
		require.NoError(t, model.DB.Create(&chVolc).Error)
		require.NoError(t, model.DB.Create(&model.Ability{Group: "upscale-group", Model: service.ModelVolcImageUpscale, ChannelId: chVolc.Id, Enabled: true}).Error)

		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options", nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		imgOpts := resp["data"].(map[string]any)["upscale"].(map[string]any)["image"].(map[string]any)
		assert.Equal(t, service.ModelVolcImageUpscale, imgOpts["default_model"])

		imgURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/default-volc-only.png", makeTestImageBytes(t, 128, 128))
		rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
			"request_id": "upscale-default-volc-only",
			"media_type": "image",
			"image_url":  imgURL,
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		taskID := resp["data"].(map[string]any)["task_id"].(string)
		var stored model.Task
		require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&stored).Error)
		assert.Equal(t, service.ModelVolcImageUpscale, stored.Properties.OriginModelName)
		require.NotNil(t, stored.PrivateData.GenerationQueue)
		assert.Equal(t, "/pg/images/edits", stored.PrivateData.GenerationQueue.Path)
	})

	t.Run("only nano-banana-3 available returns 503 when model omitted instead of falling back to nano-banana-3", func(t *testing.T) {
		engine, user, _, _ := setupInfluencerUpscaleEnv(t, 100000)
		chNB3 := model.Channel{Id: 64, Name: "nb3-only-ch", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Models: nanoBanana3ModelName, Group: "upscale-group", Key: "k"}
		require.NoError(t, model.DB.Create(&chNB3).Error)
		require.NoError(t, model.DB.Create(&model.Ability{Group: "upscale-group", Model: nanoBanana3ModelName, ChannelId: chNB3.Id, Enabled: true}).Error)

		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options", nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		imgOpts := resp["data"].(map[string]any)["upscale"].(map[string]any)["image"].(map[string]any)
		assert.Equal(t, service.ModelVolcImageUpscale, imgOpts["default_model"])
		imgModels := imgOpts["models"].([]any)
		require.Len(t, imgModels, 2)
		assert.Equal(t, false, imgModels[0].(map[string]any)["available"])
		assert.Equal(t, true, imgModels[1].(map[string]any)["available"])

		imgURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/default-nb3-only.png", makeTestImageBytes(t, 128, 128))
		rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
			"request_id": "upscale-default-nb3-only",
			"media_type": "image",
			"image_url":  imgURL,
		})
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
		assert.Equal(t, "creation_route_unavailable", resp["code"])

		rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
			"request_id": "upscale-explicit-nb3-only",
			"media_type": "image",
			"model":      nanoBanana3ModelName,
			"image_url":  imgURL,
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		explicitTaskID := resp["data"].(map[string]any)["task_id"].(string)
		var explicitStored model.Task
		require.NoError(t, model.DB.Where("task_id = ?", explicitTaskID).First(&explicitStored).Error)
		assert.Equal(t, nanoBanana3ModelName, explicitStored.Properties.OriginModelName)

		rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", gin.H{
			"request_id": "upscale-nb3-params-only",
			"media_type": "image",
			"image_url":  imgURL,
			"resolution": "4K",
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		paramTaskID := resp["data"].(map[string]any)["task_id"].(string)
		var paramStored model.Task
		require.NoError(t, model.DB.Where("task_id = ?", paramTaskID).First(&paramStored).Error)
		assert.Equal(t, nanoBanana3ModelName, paramStored.Properties.OriginModelName)
	})
}
