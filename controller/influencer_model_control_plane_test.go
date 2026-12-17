package controller

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func stubControlPlaneReferenceServer(t *testing.T, payload []byte) {
	t.Helper()
	prevRefClient := influencerReferenceHTTPClient
	t.Cleanup(func() { influencerReferenceHTTPClient = prevRefClient })
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(payload)
	}))
	t.Cleanup(srv.Close)
	tr := upscaleExternalHostTransport{fakeHost: "8.8.8.8", targetURL: srv.URL, base: srv.Client().Transport}
	influencerReferenceHTTPClient = &http.Client{Transport: tr}
}

func seedPrivateInfControlPlaneFixture(t *testing.T) (*gin.Engine, *model.User, *model.UserAccessToken) {
	t.Helper()
	engine, user, _, _ := setupInfluencerUpscaleEnv(t, 500000)

	prevRetry := common.RetryTimes
	common.RetryTimes = 1
	t.Cleanup(func() { common.RetryTimes = prevRetry })

	var token model.UserAccessToken
	require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&token).Error)

	// Public groups remain clean desktop selectors; inf-* private groups only exist in GroupRatio.
	require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","gpt-image-2.6-eco":"Standard Eco","seedance-2-5-720p-plus":"Video 720p"}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"gpt-image-2.6-eco":0.5,"seedance-2-5-720p-plus":1,"inf-gpt-image-2.6":0.8,"inf-volc-image-upscale":2,"inf-planner-multimodal":1}`))

	chPrivateImgPrimary := model.Channel{
		Id: 21, Name: "inf-img-primary", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: "gpt-image-2.6",
		Group: "gpt-image-2.6-eco,inf-gpt-image-2.6", Key: "k-img-1", Priority: common.GetPointer(int64(30)),
	}
	chPrivateImgBackup := model.Channel{
		Id: 22, Name: "inf-img-backup", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: "gpt-image-2.6",
		Group: "inf-gpt-image-2.6", Key: "k-img-2", Priority: common.GetPointer(int64(20)),
	}
	chPublicImg := model.Channel{
		Id: 23, Name: "desktop-public-img", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: "gpt-image-2.6",
		Group: "default", Key: "k-pub-1", Priority: common.GetPointer(int64(20)),
	}
	chUpscale := model.Channel{
		Id: 24, Name: "upscale-sync-line", Type: constant.ChannelTypeJimeng,
		Status: common.ChannelStatusEnabled, Models: service.ModelVolcImageUpscale,
		Group: "default,inf-volc-image-upscale", Key: "test_ak|test_sk",
	}
	chVideo := model.Channel{
		Id: 25, Name: "video-720p-line", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: influencerMotionModel,
		Group: "seedance-2-5-720p-plus", Key: "k-vid",
	}
	for _, ch := range []model.Channel{chPrivateImgPrimary, chPrivateImgBackup, chPublicImg, chUpscale, chVideo} {
		require.NoError(t, model.DB.Create(&ch).Error)
	}
	for _, ab := range []model.Ability{
		{Group: "gpt-image-2.6-eco", Model: "gpt-image-2.6", ChannelId: chPrivateImgPrimary.Id, Enabled: true, Priority: chPrivateImgPrimary.Priority},
		{Group: "inf-gpt-image-2.6", Model: "gpt-image-2.6", ChannelId: chPrivateImgPrimary.Id, Enabled: true, Priority: chPrivateImgPrimary.Priority},
		{Group: "inf-gpt-image-2.6", Model: "gpt-image-2.6", ChannelId: chPrivateImgBackup.Id, Enabled: true, Priority: chPrivateImgBackup.Priority},
		{Group: "default", Model: "gpt-image-2.6", ChannelId: chPublicImg.Id, Enabled: true, Priority: chPublicImg.Priority},
		{Group: "default", Model: service.ModelVolcImageUpscale, ChannelId: chUpscale.Id, Enabled: true},
		{Group: "inf-volc-image-upscale", Model: service.ModelVolcImageUpscale, ChannelId: chUpscale.Id, Enabled: true},
		{Group: "seedance-2-5-720p-plus", Model: influencerMotionModel, ChannelId: chVideo.Id, Enabled: true},
	} {
		require.NoError(t, model.DB.Create(&ab).Error)
	}

	volcExpr := fmt.Sprintf(`tier("image", fixed(%.17g)) * image_count`, 0.006/6.8)
	modeBytes, err := common.Marshal(map[string]string{
		"gpt-image-2.6":               billing_setting.BillingModeTieredExpr,
		service.ModelVolcImageUpscale: billing_setting.BillingModeTieredExpr,
		influencerMotionModel:         billing_setting.BillingModeTieredExpr,
	})
	require.NoError(t, err)
	exprBytes, err := common.Marshal(map[string]string{
		"gpt-image-2.6":               `u("resolution") == "4K" ? tier("4k", u("image_count") * 0.052) : u("resolution") == "2K" ? tier("2k", u("image_count") * 0.039) : tier("1k", u("image_count") * 0.011)`,
		service.ModelVolcImageUpscale: volcExpr,
		influencerMotionModel:         `tier("base", u("seconds") * 0.8)`,
	})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": string(modeBytes),
		"billing_setting.billing_expr": string(exprBytes),
	}))
	model.InvalidatePricingCache()
	return engine, user, &token
}

func TestInfluencerPrivateGroupsHiddenFromPricingAndBlockedOnPublicV1(t *testing.T) {
	_, user, _ := seedPrivateInfControlPlaneFixture(t)

	// 1. /api/pricing must never disclose inf-* private groups.
	pricingRouter := gin.New()
	pricingRouter.GET("/api/pricing", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", user.Group)
		c.Set("user_group", user.Group)
		user.ToBaseUser().WriteContext(c)
		GetPricing(c)
	})
	rec := httptest.NewRecorder()
	pricingRouter.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/pricing", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "inf-")
	assert.NotContains(t, rec.Body.String(), "inf-gpt-image-2.6")
	assert.NotContains(t, rec.Body.String(), "inf-volc-image-upscale")

	// 2. Public /v1/images/edits with X-Omnimux-Group: inf-gpt-image-2.6 must return 403.
	v1Router := gin.New()
	v1Router.Use(func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", user.Group)
		c.Set("user_group", user.Group)
		c.Set("token_group", "default")
		c.Set("use_access_token", true)
		user.ToBaseUser().WriteContext(c)
		c.Next()
	})
	v1Router.POST("/v1/images/edits", middleware.Distribute(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/images/edits", strings.NewReader(`{"model":"gpt-image-2.6","prompt":"portrait"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Omnimux-Group", "inf-gpt-image-2.6")
	v1Rec := httptest.NewRecorder()
	v1Router.ServeHTTP(v1Rec, req)
	assert.Equal(t, http.StatusForbidden, v1Rec.Code, v1Rec.Body.String())
}

func TestInfluencerOptionsBillingQuoteAndSurfaceIsolation(t *testing.T) {
	engine, _, _ := seedPrivateInfControlPlaneFixture(t)

	// App surface: 0.80x / 2.0x synthetic test billing_quote, zero inf-* group leak, women-only character types, 4s video floor.
	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface=app", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rawBody := rec.Body.String()
	assert.NotContains(t, rawBody, "inf-")

	data := resp["data"].(map[string]any)
	avail := data["availability"].(map[string]any)
	assert.Equal(t, true, avail["character"])
	assert.Equal(t, true, avail["styling"])
	assert.Equal(t, true, avail["style_extract"])
	assert.Equal(t, true, avail["image_upscale"])

	character := data["character"].(map[string]any)
	assert.Equal(t, []any{"normal", "freak", "total"}, character["types"])

	video := data["video"].(map[string]any)
	assert.EqualValues(t, 4, video["min_seconds"])

	charModels := character["models"].([]any)
	var gptChar map[string]any
	for _, raw := range charModels {
		m := raw.(map[string]any)
		if m["id"] == "gpt-image-2.6" {
			gptChar = m
			break
		}
	}
	require.NotNil(t, gptChar)
	charQuote := gptChar["billing_quote"].(map[string]any)
	charGroups := charQuote["groups"].(map[string]any)
	charDefaultGroup := charGroups["default"].(map[string]any)
	assert.InDelta(t, 0.8, charDefaultGroup["ratio"].(float64), 1e-9)
	tiers := charDefaultGroup["tiers"].([]any)
	tierUSD := map[string]float64{}
	for _, rawTier := range tiers {
		tier := rawTier.(map[string]any)
		tierUSD[tier["tier"].(string)] = tier["unit_usd"].(float64)
	}
	assert.InDelta(t, 0.0088, tierUSD["1k"], 1e-9)
	assert.InDelta(t, 0.0312, tierUSD["2k"], 1e-9)

	// Style extract block inherits 0.80x 1K pricing.
	styleExtract := data["style_extract"].(map[string]any)
	assert.Equal(t, true, styleExtract["available"])
	assert.Equal(t, "gpt-image-2.6", styleExtract["model"])
	assert.InDelta(t, 0.0088, styleExtract["unit_price_usd"].(float64), 1e-9)
	assert.InDelta(t, 0.09, styleExtract["credits_per_extract"].(float64), 1e-9)
	assert.NotNil(t, styleExtract["billing_quote"])

	// Upscale image block quotes volc-image-upscale at 2.0x while hiding inf-* slug under "default".
	upscaleImgModels := data["upscale"].(map[string]any)["image"].(map[string]any)["models"].([]any)
	var volcImg map[string]any
	for _, raw := range upscaleImgModels {
		m := raw.(map[string]any)
		if m["id"] == service.ModelVolcImageUpscale {
			volcImg = m
			break
		}
	}
	require.NotNil(t, volcImg)
	upscaleGroup := volcImg["billing_quote"].(map[string]any)["groups"].(map[string]any)["default"].(map[string]any)
	assert.InDelta(t, 2.0, upscaleGroup["ratio"].(float64), 1e-9)
	assert.InDelta(t, 2.0*(0.006/6.8), upscaleGroup["unit_usd"].(float64), 1e-12)

	// Web surface: 2s video floor and full types.
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface=web", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	webData := resp["data"].(map[string]any)
	assert.EqualValues(t, 2, webData["video"].(map[string]any)["min_seconds"])
	assert.Contains(t, webData["character"].(map[string]any)["types"], "cats")

	// Unknown surface fails closed with 400.
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface=desktop", nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestInfluencerStyleExtractReferenceFailoverAndUpscaleDispatch(t *testing.T) {
	engine, user, _ := seedPrivateInfControlPlaneFixture(t)
	allowPrivateTaskMediaTest(t)

	pngBytes := makeTestImageBytes(t, 128, 128)
	stubControlPlaneReferenceServer(t, pngBytes)
	inputURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/control-plane-in.png", pngBytes)

	// 1. Style extract enqueues on inf-gpt-image-2.6 with MaxAttempts=2 and valid gpt-image-2.6 payload.
	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/style-extracts", gin.H{
		"request_id":      "style-extract-cp-1",
		"surface":         "app",
		"dimension":       "outfit",
		"image_url":       inputURL,
		"source_kind":     "video_frame",
		"source_time_sec": 3.5,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	extractTaskID := resp["data"].(map[string]any)["task_id"].(string)

	var extractTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", extractTaskID).First(&extractTask).Error)
	assert.Equal(t, "inf-gpt-image-2.6", extractTask.Group)
	require.NotNil(t, extractTask.PrivateData.GenerationQueue)
	require.NotNil(t, extractTask.PrivateData.GenerationQueue.Routing)
	assert.Equal(t, 2, extractTask.PrivateData.GenerationQueue.Routing.MaxAttempts)
	assert.Equal(t, []string{"inf-gpt-image-2.6"}, extractTask.PrivateData.GenerationQueue.Routing.Groups)

	var body map[string]any
	require.NoError(t, common.Unmarshal(extractTask.PrivateData.GenerationQueue.Body, &body))
	assert.Equal(t, "gpt-image-2.6", body["model"])
	assert.Equal(t, "3:4", body["size"])
	assert.Equal(t, "1k", body["resolution"])
	assert.Equal(t, "flare", body["version"])
	assert.EqualValues(t, 1, body["n"])
	_, hasLegacyAspect := body["aspect_ratio"]
	assert.False(t, hasLegacyAspect)

	// Style extract task appears in GET /tasks?kind=style_extract with projected input fields, and not GET /characters.
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodGet, "/tasks?kind=style_extract", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	tasksData := resp["data"].(map[string]any)
	assert.EqualValues(t, 1, tasksData["total"])
	seItems := tasksData["items"].([]any)
	require.Len(t, seItems, 1)
	seInput := seItems[0].(map[string]any)["input"].(map[string]any)
	assert.Equal(t, "outfit", seInput["dimension"])
	assert.Equal(t, "video_frame", seInput["source_kind"])
	assert.InDelta(t, 3.5, seInput["source_time_sec"].(float64), 1e-9)
	assert.Equal(t, "3:4", seInput["aspect_ratio"])

	// Style extract accepts embedded template sentinel URL and expands it cleanly in prepareInfluencerDesignDispatch.
	t.Setenv("ASSET_CATALOG_ENABLED", "false")
	t.Setenv("REFERENCE_TEMPLATES_DIR", "")
	t.Setenv("REFERENCE_TEMPLATES_MODE", "")
	referencetemplates.ResetCache()
	t.Cleanup(referencetemplates.ResetCache)
	tplPath := referencetemplates.TemplateAssetPath("pose-stand-front", "mannequin")
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/style-extracts", gin.H{
		"request_id":  "style-extract-tpl-1",
		"surface":     "app",
		"dimension":   "outfit",
		"image_url":   tplPath,
		"source_kind": "preset",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var tplExtractTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", resp["data"].(map[string]any)["task_id"]).First(&tplExtractTask).Error)
	tplCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	tplCtx.Request = httptest.NewRequest(http.MethodPost, "/pg/images/edits", nil)
	assert.True(t, prepareInfluencerDesignDispatch(context.Background(), tplCtx, &tplExtractTask, tplExtractTask.PrivateData.GenerationQueue))
	var expandedBody map[string]any
	require.NoError(t, common.Unmarshal(tplExtractTask.PrivateData.GenerationQueue.Body, &expandedBody))
	expandedURLs := expandedBody["image_urls"].([]any)
	require.Len(t, expandedURLs, 1)
	assert.NotContains(t, expandedURLs[0].(string), "template.omnimux.invalid")

	// App surface blocks animal character tiers across both legacy and design flows.
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
		"request_id": "app-block-cat-1",
		"surface":    "app",
		"tier":       "cats",
		"selection":  gin.H{"hair": []string{"hair_short"}},
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
		"request_id": "app-block-cat-design-1",
		"surface":    "app",
		"tier":       "cats",
		"model":      "gpt-image-2.6",
		"view_mode":  "portrait",
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Design flow normalizes surface case cleanly in idempotency hashes ("App" replays "app").
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
		"request_id": "char-norm-surface-1",
		"surface":    "app",
		"model":      "gpt-image-2.6",
		"view_mode":  "portrait",
		"prompt":     "soft editorial studio portrait",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	rec, replayResp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
		"request_id": "char-norm-surface-1",
		"surface":    "App",
		"model":      "gpt-image-2.6",
		"view_mode":  "portrait",
		"prompt":     "soft editorial studio portrait",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, true, replayResp["data"].(map[string]any)["replayed"])

	// Reference character design & styling (app + web) route to inf-gpt-image-2.6 with MaxAttempts=2.
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", gin.H{
		"request_id":       "char-ref-cp-1",
		"surface":          "app",
		"model":            "gpt-image-2.6",
		"view_mode":        "portrait",
		"resolution":       "1K",
		"reference_images": []gin.H{{"url": inputURL, "slot": "front"}},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var charTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", resp["data"].(map[string]any)["task_id"]).First(&charTask).Error)
	assert.Equal(t, "inf-gpt-image-2.6", charTask.Group)
	assert.Equal(t, 2, charTask.PrivateData.GenerationQueue.Routing.MaxAttempts)

	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", gin.H{
		"request_id":     "styling-web-cp-1",
		"surface":        "web",
		"model":          "gpt-image-2.6",
		"subject_images": []string{inputURL},
		"prompt":         "studio editorial portrait",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var styleTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", resp["data"].(map[string]any)["task_id"]).First(&styleTask).Error)
	assert.Equal(t, "inf-gpt-image-2.6", styleTask.Group)
	assert.Equal(t, 2, styleTask.PrivateData.GenerationQueue.Routing.MaxAttempts)

	// Style extract normalizes surface case cleanly in idempotency replay ("App" replays "app").
	rec, replayExtractResp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/style-extracts", gin.H{
		"request_id":      "style-extract-cp-1",
		"surface":         "App",
		"dimension":       "outfit",
		"image_url":       inputURL,
		"source_kind":     "video_frame",
		"source_time_sec": 3.5,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Equal(t, true, replayExtractResp["data"].(map[string]any)["replayed"])

	// 2. Sync Volc image upscale executes inside inf-volc-image-upscale and bills 2.0x (also checks App/app idempotency).
	t.Run("sync_volc_image_upscale_in_private_group", func(t *testing.T) {
		upscaleEngine, upscaleUser, _ := seedPrivateInfControlPlaneFixture(t)
		outPNG := makeTestImageBytes(t, 256, 256)
		var provider *httptest.Server
		provider = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "upscale-in.png"):
				w.Header().Set("Content-Type", "image/png")
				_, _ = w.Write(pngBytes)
			case r.Method == http.MethodPost:
				w.Header().Set("Content-Type", "application/json")
				respBody, _ := common.Marshal(gin.H{
					"code": 10000,
					"data": gin.H{"binary_data_base64": []string{base64.StdEncoding.EncodeToString(outPNG)}},
				})
				_, _ = w.Write(respBody)
			default:
				http.NotFound(w, r)
			}
		}))
		defer provider.Close()
		extTransport := upscaleExternalHostTransport{fakeHost: "8.8.8.8", targetURL: provider.URL, base: provider.Client().Transport}
		oldUpscaleClient := influencerUpscaleHTTPClient
		influencerUpscaleHTTPClient = &http.Client{Transport: extTransport}
		defer func() { influencerUpscaleHTTPClient = oldUpscaleClient }()
		relayClient, mediaClient := service.GetHttpClient(), service.GetSSRFProtectedHTTPClient()
		oldRelayT, oldMediaT := relayClient.Transport, mediaClient.Transport
		relayClient.Transport, mediaClient.Transport = extTransport, extTransport
		defer func() { relayClient.Transport, mediaClient.Transport = oldRelayT, oldMediaT }()
		require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", 24).Update("base_url", provider.URL).Error)

		upscaleInURL := createInfluencerCLIImageUpload(t, upscaleUser.Id, "uploads/upscale-in.png", pngBytes)
		beforeQuota := upscaleUser.Quota
		rec, resp := influencerCLIAPIRequest(t, upscaleEngine, http.MethodPost, "/upscales", gin.H{
			"request_id": "upscale-inf-priv-1",
			"surface":    "app",
			"media_type": "image",
			"model":      service.ModelVolcImageUpscale,
			"image_url":  upscaleInURL,
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		upscaleTaskID := resp["data"].(map[string]any)["task_id"].(string)

		rec, replayUpResp := influencerCLIAPIRequest(t, upscaleEngine, http.MethodPost, "/upscales", gin.H{
			"request_id": "upscale-inf-priv-1",
			"surface":    "App",
			"media_type": "image",
			"model":      service.ModelVolcImageUpscale,
			"image_url":  upscaleInURL,
		})
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.Equal(t, true, replayUpResp["data"].(map[string]any)["replayed"])

		scanner := &model.SystemTask{TaskID: "scanner-inf-upscale"}
		require.NoError(t, model.DB.Create(scanner).Error)
		require.NoError(t, model.DB.Create(&model.SystemTaskLock{Type: model.SystemTaskTypeGenerationQueue, TaskID: scanner.TaskID, LockedBy: "test-runner", LockedUntil: time.Now().Add(time.Minute).Unix()}).Error)
		claimed, err := model.ClaimGenerationTasks(context.Background(), upscaleUser.Id, scanner.TaskID)
		require.NoError(t, err)
		for _, item := range claimed {
			if item.TaskID == upscaleTaskID {
				dispatchInfluencerGeneration(service.WithBypassSSRFForTest(context.Background()), item, scanner, "test-runner")
			}
		}
		var storedUpscale model.Task
		require.NoError(t, model.DB.Where("task_id = ?", upscaleTaskID).First(&storedUpscale).Error)
		assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), storedUpscale.Status, "fail=%s", storedUpscale.FailReason)
		assert.Equal(t, "inf-volc-image-upscale", storedUpscale.Group)
		wantQuota := int(math.Round((0.006 / 6.8) * 2.0 * 500000))
		assert.Equal(t, wantQuota, storedUpscale.Quota)
		var updatedUser model.User
		require.NoError(t, model.DB.First(&updatedUser, upscaleUser.Id).Error)
		assert.Equal(t, beforeQuota-wantQuota, updatedUser.Quota)
	})

	// 3. Deterministic 402/429 fails over to backup on MaxAttempts=2; 502 locks without resend.
	for _, tc := range []struct {
		status       int
		expectBackup bool
	}{
		{status: http.StatusPaymentRequired, expectBackup: true},
		{status: http.StatusTooManyRequests, expectBackup: true},
		{status: http.StatusBadGateway, expectBackup: false},
	} {
		t.Run(fmt.Sprintf("edit_failover_http_%d", tc.status), func(t *testing.T) {
			var primaryCalls, backupCalls atomic.Int32
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				primaryCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, `{"error":{"message":"upstream reject"}}`)
			}))
			defer primary.Close()
			var backup *httptest.Server
			backup = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				backupCalls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"id":"edit-backup-ok","url":%q}`, backup.URL+"/ok.png")
			}))
			defer backup.Close()

			f := newNativeFailoverFixture(t, primary.URL, backup.URL, true)
			outcome, taskErr := executeTaskSubmissionWith(f.c, f.info, relay.RelayTaskSubmit)
			assert.Equal(t, int32(1), primaryCalls.Load())
			if tc.expectBackup {
				require.Nil(t, taskErr)
				require.NotNil(t, outcome)
				assert.Equal(t, int32(1), backupCalls.Load())
			} else {
				require.Nil(t, outcome)
				require.NotNil(t, taskErr)
				assert.False(t, taskErr.NoTaskCreated)
				assert.Zero(t, backupCalls.Load())
			}
		})
	}
}

func TestInfluencerPlannersUsePrivateGroupAndPersistRecreateTraces(t *testing.T) {
	t.Setenv("INFLUENCER_PLANNER_GROUP", "")
	t.Setenv("INFLUENCER_MOTION_PLANNER_GROUP", "")
	t.Setenv("INFLUENCER_RECREATE_PLANNER_GROUP", "")
	t.Setenv("INFLUENCER_OBJECT_SWAP_PLANNER_GROUP", "")
	t.Setenv("TIKTOK_TOOL_AI_GROUP", "")

	motionGroup, err := service.ResolveInfluencerMotionPlannerGroup()
	require.NoError(t, err)
	assert.Equal(t, "inf-planner-multimodal", motionGroup)
	assert.Equal(t, "inf-planner-multimodal", service.InfluencerRecreatePlannerDefaultGroup)
	assert.Equal(t, "inf-planner-multimodal", service.InfluencerObjectSwapPlannerGroup)

	// TikTok public tool remains isolated on gemini-4-multimodal even if INFLUENCER_PLANNER_GROUP is overridden.
	t.Setenv("INFLUENCER_PLANNER_GROUP", "inf-planner-multimodal")
	tiktokGroup, err := service.ResolveTikTokToolAIGroup()
	require.NoError(t, err)
	assert.Equal(t, "gemini-4-multimodal", tiktokGroup)

	// Recreate analysis and queued recreate prompt persistence retain PlannerTraces privately.
	prevPlanner := influencerRecreatePlanner
	t.Cleanup(func() { influencerRecreatePlanner = prevPlanner })
	influencerRecreatePlanner = func(_ context.Context, _ service.InfluencerRecreatePlanInput) (service.InfluencerRecreatePlan, error) {
		return service.InfluencerRecreatePlan{
			Prompt:           "composed recreate prompt",
			AnalysisJSON:     `{"shots":[]}`,
			ImageJSON:        `[]`,
			DurationSec:      8,
			ReferenceSeconds: 8,
			Traces: []service.InfluencerPlannerTrace{
				{Model: "gemini-4-hydrogen", Group: "inf-planner-multimodal", ChannelID: 26, Outcome: "succeeded", Usage: []byte(`{"totalTokenCount":120}`)},
			},
		}, nil
	}

	task := &model.Task{
		TaskID: "recreate-trace-queued",
		Action: ActionInfluencerMotion,
		Properties: model.Properties{
			Input: `{"mode":"recreate","resolution":"720p","video_url":"https://cdn.example.com/ref.mp4","subject_image_urls":["https://cdn.example.com/sub.png"]}`,
		},
	}
	out := map[string]any{"model": "seedance-2-5", "prompt": ""}
	require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), task, out, nil, ""))
	assert.NotEmpty(t, task.PrivateData.PlannerTraces)
	var savedTraces []service.InfluencerPlannerTrace
	require.NoError(t, common.Unmarshal(task.PrivateData.PlannerTraces, &savedTraces))
	require.Len(t, savedTraces, 1)
	assert.Equal(t, 26, savedTraces[0].ChannelID)
	assert.Equal(t, "inf-planner-multimodal", savedTraces[0].Group)
	assert.NotContains(t, string(task.Data), "planner_traces")

	// Verify TaskPrivateData.Value() serializes PlannerTraces alone and PersistGenerationSubmission preserves them.
	onlyTrace := model.TaskPrivateData{PlannerTraces: task.PrivateData.PlannerTraces}
	val, valErr := onlyTrace.Value()
	require.NoError(t, valErr)
	require.NotNil(t, val)

	engine, user, _ := seedPrivateInfControlPlaneFixture(t)
	reserved := &model.Task{
		TaskID: "recreate-persist-traces-1",
		UserId: user.Id,
		Group:  "seedance-2-5-720p-plus",
		Action: ActionInfluencerMotion,
		Status: model.TaskStatusDispatching,
		Properties: model.Properties{
			OriginModelName: influencerMotionModel,
			Input:           `{"mode":"recreate","resolution":"720p","video_url":"https://cdn.example.com/ref.mp4","subject_image_urls":["https://cdn.example.com/sub.png"]}`,
		},
		PrivateData: model.TaskPrivateData{
			GenerationQueue: &model.GenerationQueueRequest{
				Path:       "/pg/video/generations",
				Body:       []byte(`{"model":"seedance-2-5","prompt":""}`),
				ClaimOwner: "runner-trace",
				Routing:    &model.GenerationRoutingPolicy{Mode: model.GenerationRoutingGroup, Groups: []string{"seedance-2-5-720p-plus"}, MaxAttempts: 2},
			},
		},
	}
	require.NoError(t, reserved.Insert())
	outQueued := map[string]any{"model": "seedance-2-5", "prompt": ""}
	require.NoError(t, prepareInfluencerVideoPrompt(context.Background(), reserved, outQueued, nil, ""))
	require.NotEmpty(t, reserved.PrivateData.PlannerTraces)

	submitted := &model.Task{
		UserId:     user.Id,
		Group:      "seedance-2-5-720p-plus",
		ChannelId:  25,
		Status:     model.TaskStatusSubmitted,
		Properties: model.Properties{OriginModelName: influencerMotionModel},
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "upstream-recreate-1",
		},
	}
	require.NoError(t, model.PersistGenerationSubmission(context.Background(), submitted, reserved))
	var reloaded model.Task
	require.NoError(t, model.DB.Where("task_id = ?", reserved.TaskID).First(&reloaded).Error)
	require.NotEmpty(t, reloaded.PrivateData.PlannerTraces)
	var persistedTraces []service.InfluencerPlannerTrace
	require.NoError(t, common.Unmarshal(reloaded.PrivateData.PlannerTraces, &persistedTraces))
	require.Len(t, persistedTraces, 1)
	assert.Equal(t, 26, persistedTraces[0].ChannelID)
	assert.Equal(t, "inf-planner-multimodal", persistedTraces[0].Group)
	_ = engine
}

func TestInfluencerSplitWriteSwitchesIsolateCLIAppAndWeb(t *testing.T) {
	engine, user, _ := seedPrivateInfControlPlaneFixture(t)
	allowPrivateTaskMediaTest(t)

	pngBytes := makeTestImageBytes(t, 128, 128)
	stubControlPlaneReferenceServer(t, pngBytes)
	uploadURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/split-write-in.png", pngBytes)

	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "false")
	t.Setenv("INFLUENCER_APP_CREATION_ENABLED", "")
	t.Setenv("INFLUENCER_WEB_CREATION_ENABLED", "")

	// 1. CLI (empty surface or "cli") is blocked across endpoints.
	for _, tc := range []struct {
		path string
		body gin.H
	}{
		{"/characters", gin.H{"request_id": "cli-blocked-char-1", "tier": "normal", "selection": gin.H{}}},
		{"/styling", gin.H{"request_id": "cli-blocked-style-1", "model": "gpt-image-2.6", "subject_images": []string{uploadURL}, "prompt": "studio editorial portrait"}},
		{"/style-extracts", gin.H{"request_id": "cli-blocked-se-1", "dimension": "outfit", "image_url": uploadURL}},
		{"/upscales", gin.H{"request_id": "cli-blocked-up-1", "media_type": "image", "model": service.ModelVolcImageUpscale, "image_url": uploadURL}},
	} {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, tc.path, tc.body)
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code, "path=%s body=%s", tc.path, rec.Body.String())
		assert.Equal(t, "influencer_creation_disabled", resp["code"])
	}

	// Recreate analyze respects CLI switch when surface is omitted, and opens for surface="app".
	analyzeBody := func(extra map[string]any) map[string]any {
		payload := map[string]any{
			"video_url":  "https://cdn.example.com/ref.mp4",
			"image_urls": []string{uploadURL},
			"prompt":     "match movement",
			"resolution": "720p",
		}
		for k, v := range extra {
			payload[k] = v
		}
		return payload
	}
	cCLI, recCLI := recreateAnalyzeContext(t, analyzeBody(nil))
	cCLI.Set("influencer_creation_api", true)
	cCLI.Set("use_access_token", true)
	PostInfluencerRecreateAnalyze(cCLI)
	assert.Equal(t, http.StatusServiceUnavailable, recCLI.Code)

	cApp, recApp := recreateAnalyzeContext(t, analyzeBody(map[string]any{"surface": "app"}))
	cApp.Set("influencer_creation_api", true)
	cApp.Set("use_access_token", true)
	PostInfluencerRecreateAnalyze(cApp)
	assert.NotEqual(t, http.StatusServiceUnavailable, recApp.Code, recApp.Body.String())

	// 2. App & Web surfaces remain enabled even when CLI creation is disabled.
	rec, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/style-extracts", gin.H{
		"request_id": "app-allowed-se-1",
		"surface":    "app",
		"dimension":  "hair",
		"image_url":  uploadURL,
	})
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// 3. Disabling INFLUENCER_APP_CREATION_ENABLED blocks app while leaving web intact.
	t.Setenv("INFLUENCER_APP_CREATION_ENABLED", "false")
	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/style-extracts", gin.H{
		"request_id": "app-disabled-se-1",
		"surface":    "app",
		"dimension":  "hair",
		"image_url":  uploadURL,
	})
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "influencer_creation_disabled", resp["code"])

	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/style-extracts", gin.H{
		"request_id": "web-allowed-se-1",
		"surface":    "web",
		"dimension":  "scene",
		"image_url":  uploadURL,
	})
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	// 4. Browser session requests (!use_access_token with SessionAuthIdentity) also default to web and bypass CLI block.
	sessionEngine := gin.New()
	sessionGroup := sessionEngine.Group("/api/influencer/v1", func(c *gin.Context) {
		c.Set("influencer_creation_api", true)
		c.Set("id", user.Id)
		c.Set("username", user.Username)
		c.Set("role", user.Role)
		c.Set("group", user.Group)
		c.Set("user_group", user.Group)
		c.Set("use_access_token", false)
		c.Set("session_id", "browser-sess-1")
		c.Set("auth_version", int64(1))
		c.Set("session_version", int64(1))
		user.ToBaseUser().WriteContext(c)
	})
	sessionGroup.POST("/style-extracts", PostInfluencerCLIStyleExtract)
	rec, _ = influencerCLIAPIRequest(t, sessionEngine, http.MethodPost, "/style-extracts", gin.H{
		"request_id": "session-allowed-se-1",
		"dimension":  "style",
		"image_url":  uploadURL,
	})
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
}
