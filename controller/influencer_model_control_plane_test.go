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
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/relay"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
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

	gpt26FullCaps := `{"image_capabilities":{"gpt-image-2.6":{"operations":["text_to_image","image_to_image"],"edits_protocol":"image_urls_json","size_mode":"ratio"}}}`
	upscaleCaps := `{"image_capabilities":{"` + service.ModelVolcImageUpscale + `":{"operations":["image_upscale"],"edits_protocol":"none"}}}`
	chPrivateImgPrimary := model.Channel{
		Id: 21, Name: "inf-img-primary", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: "gpt-image-2.6",
		Group: "gpt-image-2.6-eco,inf-gpt-image-2.6", Key: "k-img-1", Priority: common.GetPointer(int64(30)),
		OtherSettings: gpt26FullCaps,
	}
	chPrivateImgBackup := model.Channel{
		Id: 22, Name: "inf-img-backup", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: "gpt-image-2.6",
		Group: "inf-gpt-image-2.6", Key: "k-img-2", Priority: common.GetPointer(int64(20)),
		OtherSettings: gpt26FullCaps,
	}
	chPublicImg := model.Channel{
		Id: 23, Name: "desktop-public-img", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: "gpt-image-2.6",
		Group: "default", Key: "k-pub-1", Priority: common.GetPointer(int64(20)),
		OtherSettings: gpt26FullCaps,
	}
	chUpscale := model.Channel{
		Id: 24, Name: "upscale-sync-line", Type: constant.ChannelTypeJimeng,
		Status: common.ChannelStatusEnabled, Models: service.ModelVolcImageUpscale,
		Group: "default,inf-volc-image-upscale", Key: "test_ak|test_sk",
		OtherSettings: upscaleCaps,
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

	// Web surface: aligned 4s video floor while retaining full character types.
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface=web", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	webData := resp["data"].(map[string]any)
	assert.EqualValues(t, 4, webData["video"].(map[string]any)["min_seconds"])
	assert.Contains(t, webData["character"].(map[string]any)["types"], "cats")

	// Unknown surface fails closed with 400.
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface=desktop", nil)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestInfluencerVideoPrivateControlPlaneAndFallback(t *testing.T) {
	engine, user, _ := seedPrivateInfControlPlaneFixture(t)
	allowPrivateTaskMediaTest(t)

	prevGroupRatio := ratio_setting.GetGroupRatioCopy()
	prevCapabilities := modelcontracts.ActiveVideoCapabilities()
	prevInspector := service.InfluencerVideoInspector
	prevPreparer := service.InfluencerBrowserVideoPreparer
	t.Cleanup(func() {
		rawPrev, _ := common.Marshal(prevGroupRatio)
		_ = ratio_setting.UpdateGroupRatioByJSONString(string(rawPrev))
		modelcontracts.SetVideoCapabilities(prevCapabilities)
		service.InfluencerVideoInspector = prevInspector
		service.InfluencerBrowserVideoPreparer = prevPreparer
	})

	withTieredBillingConfig(t, map[string]string{
		influencerMotionModel:                  billing_setting.BillingModeTieredExpr,
		service.InfluencerVideoModelSeedance26: billing_setting.BillingModeTieredExpr,
		service.ModelVolcVideoUpscaleGen:       billing_setting.BillingModeTieredExpr,
	}, map[string]string{
		influencerMotionModel:                  `tier("base", u("seconds") * 0.8)`,
		service.InfluencerVideoModelSeedance26: `tier("720p", u("seconds") * 0.8)`,
		service.ModelVolcVideoUpscaleGen:       `u("resolution") == "1080p" && u("fps_tier") == "lte30" ? tier("1080p_30", u("seconds") * 0.01) : tier("720p_30", u("seconds") * 0.005)`,
	})

	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"gpt-image-2.6-eco":0.5,"seedance-2-5-480p-plus":0.9,"seedance-2-5-720p-plus":1.1,"seedance-2-6-720p-plus":1.1,"inf-gpt-image-2.6":0.8,"inf-volc-image-upscale":2,"inf-planner-multimodal":1,"inf-volc-video-upscale":1.2,"inf-seedance-2-5-480p":0.5,"inf-seedance-2-5-480p-recreate":0.4,"inf-seedance-2-5-720p":0.7,"inf-seedance-2-6-720p":0.7,"inf-seedance-2-6-720p-recreate":0.6}`))

	videoBaseURL := "https://video.example.invalid"
	chVideoPrivate720 := model.Channel{
		Id: 27, Name: "inf-video-720p", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: influencerMotionModel,
		Group: "inf-seedance-2-5-720p", Key: "k-vid-720",
		BaseURL: &videoBaseURL, ModelMapping: common.GetPointer(`{"seedance-2-5":"sd-2.5-720p-a"}`),
	}
	chVideoPrivate720V26 := model.Channel{
		Id: 31, Name: "inf-video-26-720p", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: service.InfluencerVideoModelSeedance26,
		Group: "inf-seedance-2-6-720p", Key: "k-vid-26-720",
		BaseURL: &videoBaseURL, ModelMapping: common.GetPointer(`{"seedance-2-6":"sd2.6-m9-720p"}`),
	}
	chVideoRecreate480 := model.Channel{
		Id: 28, Name: "inf-video-480p-recreate", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: influencerMotionModel,
		Group: "inf-seedance-2-5-480p-recreate", Key: "k-vid-480-r",
		BaseURL: &videoBaseURL, ModelMapping: common.GetPointer(`{"seedance-2-5":"sd-2.5-480p-a"}`),
	}
	chVideoPrivate480 := model.Channel{
		Id: 29, Name: "inf-video-480p", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: influencerMotionModel,
		Group: "inf-seedance-2-5-480p", Key: "k-vid-480",
		BaseURL: &videoBaseURL, ModelMapping: common.GetPointer(`{"seedance-2-5":"sd-2.5-480p-b"}`),
	}
	chVideoUpscale := model.Channel{
		Id: 30, Name: "inf-video-upscale", Type: constant.ChannelTypeTaskPlugin,
		Status: common.ChannelStatusEnabled, Models: service.ModelVolcVideoUpscaleGen,
		Group: "inf-volc-video-upscale", Key: "mk-key",
	}
	chVideoUpscale.SetSetting(relaykitdto.ChannelSettings{TaskPluginKey: "volc-mediakit"})

	for _, ch := range []*model.Channel{&chVideoPrivate720, &chVideoPrivate720V26, &chVideoRecreate480, &chVideoPrivate480, &chVideoUpscale} {
		require.NoError(t, model.DB.Create(ch).Error)
	}
	for _, b := range []model.Ability{
		{Group: "inf-seedance-2-5-720p", Model: influencerMotionModel, ChannelId: chVideoPrivate720.Id, Enabled: true},
		{Group: "inf-seedance-2-6-720p", Model: service.InfluencerVideoModelSeedance26, ChannelId: chVideoPrivate720V26.Id, Enabled: true},
		{Group: "inf-seedance-2-5-480p-recreate", Model: influencerMotionModel, ChannelId: chVideoRecreate480.Id, Enabled: true},
		{Group: "inf-seedance-2-5-480p", Model: influencerMotionModel, ChannelId: chVideoPrivate480.Id, Enabled: true},
		{Group: "inf-volc-video-upscale", Model: service.ModelVolcVideoUpscaleGen, ChannelId: chVideoUpscale.Id, Enabled: true},
	} {
		require.NoError(t, model.DB.Create(&b).Error)
	}
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", int64(50_000_000)).Error)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	rulesDoc := fmt.Sprintf(`{"models":{"seedance-2-5":[{"channel_id":%d,"channel_type":%d,"profile":"seedance_openai_video","upstream_model":"sd-2.5-720p-a","base_url":"https://video.example.invalid","evidence":"fixture","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":30},{"slot":"reference_videos","max":10}],"parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["9:16"]}]}]},{"channel_id":%d,"channel_type":%d,"profile":"seedance_openai_video","upstream_model":"sd-2.5-480p-a","base_url":"https://video.example.invalid","evidence":"fixture","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":30}],"parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio","type":"enum","enum":["9:16"]}]}]},{"channel_id":%d,"channel_type":%d,"profile":"seedance_openai_video","upstream_model":"sd-2.5-480p-b","base_url":"https://video.example.invalid","evidence":"fixture","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":30},{"slot":"reference_videos","max":10}],"parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio","type":"enum","enum":["9:16"]}]}]}],"seedance-2-6":[{"channel_id":%d,"channel_type":%d,"profile":"seedance_openai_video","upstream_model":"sd2.6-m9-720p","base_url":"https://video.example.invalid","evidence":"fixture","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":30},{"slot":"reference_videos","max":10}],"parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["9:16"]}]}]}]}}`,
		chVideoPrivate720.Id, constant.ChannelTypeOpenAI,
		chVideoRecreate480.Id, constant.ChannelTypeOpenAI,
		chVideoPrivate480.Id, constant.ChannelTypeOpenAI,
		chVideoPrivate720V26.Id, constant.ChannelTypeOpenAI,
	)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)

	// 1. /options?surface={app,web} quotes inf-seedance-2-5-* and inf-volc-video-upscale without leaking "inf-".
	for _, surface := range []string{"app", "web"} {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface="+surface, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.NotContains(t, rec.Body.String(), "inf-")

		data := resp["data"].(map[string]any)
		videoRes := data["video"].(map[string]any)["resolutions"].(map[string]any)
		assert.Equal(t, true, videoRes["480p"].(map[string]any)["available"])
		assert.Equal(t, true, videoRes["720p"].(map[string]any)["available"])

		q720 := videoRes["720p"].(map[string]any)["billing_quote"].(map[string]any)["groups"].(map[string]any)["default"].(map[string]any)
		assert.InDelta(t, 0.7, q720["ratio"].(float64), 1e-9)

		q480 := videoRes["480p"].(map[string]any)["billing_quote"].(map[string]any)["groups"].(map[string]any)["default"].(map[string]any)
		assert.InDelta(t, 0.5, q480["ratio"].(float64), 1e-9)

		assert.Equal(t, true, data["availability"].(map[string]any)["video_upscale"])
		upVidModels := data["upscale"].(map[string]any)["video"].(map[string]any)["models"].([]any)
		var volcVidGen map[string]any
		for _, raw := range upVidModels {
			m := raw.(map[string]any)
			if m["id"] == service.ModelVolcVideoUpscaleGen {
				volcVidGen = m
				break
			}
		}
		require.NotNil(t, volcVidGen)
		assert.Equal(t, true, volcVidGen["available"])
		uvQuote := volcVidGen["billing_quote"].(map[string]any)["groups"].(map[string]any)["default"].(map[string]any)
		assert.InDelta(t, 1.2, uvQuote["ratio"].(float64), 1e-9)
	}

	// 2. /api/pricing must hide video/upscale inf-* groups, and /v1/videos with X-Omnimux-Group inf-* must return 403.
	pricingRouter := gin.New()
	pricingRouter.GET("/api/pricing", func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", user.Group)
		c.Set("user_group", user.Group)
		user.ToBaseUser().WriteContext(c)
		GetPricing(c)
	})
	pRec := httptest.NewRecorder()
	pricingRouter.ServeHTTP(pRec, httptest.NewRequest(http.MethodGet, "/api/pricing", nil))
	require.Equal(t, http.StatusOK, pRec.Code)
	assert.NotContains(t, pRec.Body.String(), "inf-")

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
	v1Router.POST("/v1/videos", middleware.Distribute(), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	for _, blockedGroup := range []string{"inf-seedance-2-5-720p", "inf-seedance-2-6-720p", "inf-volc-video-upscale"} {
		v1Req := httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"seedance-2-5","prompt":"test"}`))
		v1Req.Header.Set("Content-Type", "application/json")
		v1Req.Header.Set("X-Omnimux-Group", blockedGroup)
		v1Rec := httptest.NewRecorder()
		v1Router.ServeHTTP(v1Rec, v1Req)
		assert.Equal(t, http.StatusForbidden, v1Rec.Code, blockedGroup)
	}

	// 3. Motion, recreate-only preference + backup, /pg/influencer/motion Distribute(), and video upscale private routing.
	pngBytes := makeTestImageBytes(t, 128, 128)
	stubControlPlaneReferenceServer(t, pngBytes)
	subjectURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/vid-subject.png", pngBytes)

	preparedVid := func(raw string) service.PreparedInfluencerVideo {
		return service.PreparedInfluencerVideo{
			URL: raw,
			Metadata: service.InfluencerVideoMetadata{
				Duration:      6.0,
				VideoDuration: 6.0,
				FrameRate:     30,
				Width:         720,
				Height:        1280,
				Container:     "mp4",
				VideoCodec:    "h264",
				AudioCodec:    "aac",
				SizeBytes:     2048,
			},
		}
	}
	service.InfluencerVideoInspector = func(_ context.Context, raw string, _ int, _ func(string) bool) (service.PreparedInfluencerVideo, error) {
		return preparedVid(raw), nil
	}
	service.InfluencerBrowserVideoPreparer = func(_ context.Context, raw string, _ int, _ service.InfluencerVideoMetadata, _ func(string) bool) (service.PreparedInfluencerVideo, error) {
		return preparedVid(raw), nil
	}

	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{
		"request_id": "vid-cp-motion-720p",
		"surface":    "app",
		"mode":       "motion",
		"image_urls": []string{subjectURL},
		"video_url":  "https://8.8.8.8/motion.mp4",
		"resolution": "720p",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var motionTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", resp["data"].(map[string]any)["task_id"].(string)).First(&motionTask).Error)
	assert.Equal(t, "inf-seedance-2-6-720p", motionTask.Group)
	require.NotNil(t, motionTask.PrivateData.GenerationQueue)
	var motionBody map[string]any
	require.NoError(t, common.Unmarshal(motionTask.PrivateData.GenerationQueue.Body, &motionBody))
	assert.Equal(t, service.InfluencerVideoModelSeedance26, motionBody["model"])

	t.Run("app work pins the unique official caption source", func(t *testing.T) {
		const surface = influencerExploreSurfaceApp
		const original = "跟着跳一遍。"
		const publicRef = "https://8.8.8.8/already-published-video.mp4"
		const relativeRef = "/api/influencer/explore/media/app/a987654321abcdef.mp4"
		const firstID = "approved-template-one"
		const secondID = "approved-template-two"
		driver := storage.GetStorageDriver()
		key := influencerExploreManifestKey(surface)
		defer func() {
			require.NoError(t, driver.Delete(t.Context(), key))
			invalidateInfluencerExploreCache(surface)
		}()
		require.NoError(t, model.DB.AutoMigrate(&model.InfluencerExploreOriginalCaption{}))
		saveCatalog := func(items ...InfluencerExploreItem) {
			t.Helper()
			raw, err := common.Marshal(InfluencerExploreSnapshot{Version: 1, Surface: surface, Presets: items})
			require.NoError(t, err)
			_, err = driver.Upload(t.Context(), key, raw, "application/json")
			require.NoError(t, err)
			invalidateInfluencerExploreCache(surface)
		}
		submit := func(requestID, reference string) model.Task {
			t.Helper()
			w, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{
				"request_id": requestID, "surface": "app", "mode": "motion", "resolution": "720p",
				"image_urls": []string{subjectURL}, "video_url": reference,
			})
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var task model.Task
			require.NoError(t, model.DB.Where("task_id = ?", response["data"].(map[string]any)["task_id"]).First(&task).Error)
			return task
		}
		first := InfluencerExploreItem{ID: firstID, VideoURL: publicRef}
		second := InfluencerExploreItem{ID: secondID, VideoURL: relativeRef}
		saveCatalog(first, second)
		task := submit("caption-lock-https", publicRef)
		require.Equal(t, &model.InfluencerWorkCaptionSource{TemplateID: firstID, VideoRef: publicRef}, task.PrivateData.WorkCaptionSource)

		storageRef := driver.GetPublicURL(influencerExploreMediaKey(surface, "a987654321abcdef.mp4"))
		taskRelative := submit("caption-lock-relative", storageRef)
		require.Equal(t, &model.InfluencerWorkCaptionSource{TemplateID: secondID, VideoRef: relativeRef}, taskRelative.PrivateData.WorkCaptionSource)

		assetTask := submit("caption-lock-own-upload", "https://8.8.8.8/my-video.mp4")
		require.Equal(t, &model.InfluencerWorkCaptionSource{}, assetTask.PrivateData.WorkCaptionSource)

		alias := InfluencerExploreItem{ID: "another-template", VideoURL: publicRef}
		saveCatalog(first, alias)
		ambiguousTask := submit("caption-lock-ambiguous", publicRef)
		require.Equal(t, &model.InfluencerWorkCaptionSource{}, ambiguousTask.PrivateData.WorkCaptionSource)

		require.NoError(t, driver.Delete(t.Context(), key))
		invalidateInfluencerExploreCache(surface)
		unresolvedTask := submit("caption-lock-outage", publicRef)
		require.Nil(t, unresolvedTask.PrivateData.WorkCaptionSource)

		inserted, err := model.InsertInfluencerExploreOriginalCaption(t.Context(), model.InfluencerExploreOriginalCaption{
			Surface: surface, TemplateID: firstID, VideoRef: publicRef, SourcePlatform: "douyin", SourcePostID: "7000000000000000001", Caption: original,
		})
		require.NoError(t, err)
		require.True(t, inserted)
		saveCatalog(first)
		unresolvedTask.Status = model.TaskStatusSuccess
		pendingOriginal, err := loadInfluencerWorkCaptionOriginal(t.Context(), &unresolvedTask)
		require.NoError(t, err)
		assert.Equal(t, original, pendingOriginal, "an outage may be retried after the catalog recovers")

		saveCatalog(alias)
		task.Status = model.TaskStatusSuccess
		pinnedOriginal, err := loadInfluencerWorkCaptionOriginal(t.Context(), &task)
		require.NoError(t, err)
		assert.Equal(t, original, pinnedOriginal, "changing the catalog cannot change the accepted work source")
	})

	// Recreate 480p prefers inf-seedance-2-5-480p-recreate (even without reference_videos slot).
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{
		"request_id":   "vid-cp-recreate-480p-1",
		"surface":      "app",
		"mode":         "recreate",
		"image_urls":   []string{subjectURL},
		"prompt":       validRecreatePrompt(),
		"duration_sec": 6,
		"resolution":   "480p",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var recTask1 model.Task
	require.NoError(t, model.DB.Where("task_id = ?", resp["data"].(map[string]any)["task_id"].(string)).First(&recTask1).Error)
	assert.Equal(t, "inf-seedance-2-5-480p-recreate", recTask1.Group)

	// Disable recreate-only channel -> silently falls back to inf-seedance-2-5-480p.
	require.NoError(t, model.DB.Model(&chVideoRecreate480).Update("status", common.ChannelStatusManuallyDisabled).Error)
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", gin.H{
		"request_id":   "vid-cp-recreate-480p-2",
		"surface":      "app",
		"mode":         "recreate",
		"image_urls":   []string{subjectURL},
		"prompt":       validRecreatePrompt(),
		"duration_sec": 6,
		"resolution":   "480p",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var recTask2 model.Task
	require.NoError(t, model.DB.Where("task_id = ?", resp["data"].(map[string]any)["task_id"].(string)).First(&recTask2).Error)
	assert.Equal(t, "inf-seedance-2-5-480p", recTask2.Group)

	// Web /pg/influencer/motion PrepareInfluencerMotion + middleware.Distribute() passes with inf-seedance-2-5-720p.
	pgRouter := gin.New()
	pgRouter.Use(func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", user.Group)
		c.Set("user_group", user.Group)
		c.Set("token_group", "default")
		c.Set("use_access_token", false)
		user.ToBaseUser().WriteContext(c)
		c.Next()
	})
	pgRouter.POST("/pg/influencer/motion", PrepareInfluencerMotion, middleware.Distribute(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"using_group": common.GetContextKeyString(c, constant.ContextKeyUsingGroup),
			"header":      c.GetHeader("X-Omnimux-Group"),
		})
	})
	pgReqBody := func(vidURL string) []byte {
		b, _ := common.Marshal(gin.H{
			"mode":               "motion",
			"resolution":         "720p",
			"subject_image_urls": []string{subjectURL},
			"video_url":          vidURL,
			"video_metadata": map[string]any{
				"duration":       6.0,
				"video_duration": 6.0,
				"frame_rate":     30.0,
				"width":          720,
				"height":         1280,
				"container":      "mp4",
				"video_codec":    "h264",
				"audio_codec":    "aac",
				"size_bytes":     2048,
			},
		})
		return b
	}
	pgVideoURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/pg-motion.mp4", []byte("mp4-bytes"))
	pgBody := pgReqBody(pgVideoURL)
	pgReq := httptest.NewRequest(http.MethodPost, "/pg/influencer/motion", strings.NewReader(string(pgBody)))
	pgReq.Header.Set("Content-Type", "application/json")
	pgRec := httptest.NewRecorder()
	pgRouter.ServeHTTP(pgRec, pgReq)
	require.Equal(t, http.StatusOK, pgRec.Code, pgRec.Body.String())
	assert.Contains(t, pgRec.Body.String(), `"using_group":"inf-seedance-2-6-720p"`)
	assert.Contains(t, pgRec.Body.String(), `"header":"inf-seedance-2-6-720p"`)

	// Recreate quote helper uses inf-seedance-2-5-480p (since recreate-only was disabled) and falls back cleanly when inf-* ratios are removed.
	recreateQuote := influencerRecreatePricingFor(10, user.Group)
	require.NotNil(t, recreateQuote)
	assert.InDelta(t, 40.0, recreateQuote["480p"], 1e-6)
	assert.InDelta(t, 56.0, recreateQuote["720p"], 1e-6)

	// App surface quotes 720p against seedance-2-6 (no recreate-only channel in fixture, so falls back to inf-seedance-2-6-720p=0.7 -> 56.0), while 480p stays on seedance-2-5 (0.5 -> 40.0).
	appRecreateQuote := influencerRecreatePricingFor(10, user.Group, service.InfluencerSurfaceApp)
	require.NotNil(t, appRecreateQuote)
	assert.InDelta(t, 40.0, appRecreateQuote["480p"], 1e-6)
	assert.InDelta(t, 56.0, appRecreateQuote["720p"], 1e-6)

	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"seedance-2-5-480p-plus":0.9,"seedance-2-5-720p-plus":1.1,"seedance-2-6-720p-plus":1.1}`))
	fallbackPricing := influencerRecreatePricingFor(10, user.Group)
	require.NotNil(t, fallbackPricing)
	assert.InDelta(t, 72.0, fallbackPricing["480p"], 1e-6)
	assert.InDelta(t, 88.0, fallbackPricing["720p"], 1e-6)

	gCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
	gCtx.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	assert.Equal(t, "seedance-2-6-720p-plus", resolveInfluencerVideoRouteGroup(gCtx, "720p", "motion", service.InfluencerSurfaceApp, true))
	assert.Equal(t, "seedance-2-6-720p-plus", resolveInfluencerVideoRouteGroup(gCtx, "720p", "motion", service.InfluencerSurfaceWeb, true))
	assert.Equal(t, "seedance-2-5-720p-plus", resolveInfluencerVideoRouteGroup(gCtx, "720p", "motion", service.InfluencerSurfaceCLI, true))
	assert.Equal(t, "seedance-2-5-1080p-plus", resolveInfluencerVideoRouteGroup(gCtx, "1080p", "motion", service.InfluencerSurfaceApp, true))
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
	outfitPrompt, ok := body["prompt"].(string)
	require.True(t, ok)
	assert.Contains(t, outfitPrompt, "invisible 3D form presentation")
	assert.Contains(t, outfitPrompt, "light neutral grey studio background")
	assert.Contains(t, outfitPrompt, "never extend an upper-body top into a dress")
	assert.Contains(t, outfitPrompt, "never extrapolate a cropped dress into a floor-length gown")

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

func TestInfluencerWebPGImagePrivateRoutingAndFallback(t *testing.T) {
	engine, user, _ := seedPrivateInfControlPlaneFixture(t)
	allowPrivateTaskMediaTest(t)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", int64(50_000_000)).Error)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	pngBytes := makeTestImageBytes(t, 128, 128)
	stubControlPlaneReferenceServer(t, pngBytes)
	uploadURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/pg-web-ref.png", pngBytes)

	system_setting.ServerAddress = "https://8.8.8.8"
	system_setting.TaskPublicAddress = "https://8.8.8.8"
	parent := model.Task{
		TaskID: "pg-mv-parent-1",
		UserId: user.Id,
		Action: ActionInfluencerSheet,
		Status: model.TaskStatusSuccess,
		Properties: model.Properties{
			Input:           `{"tier":"normal","selection":{"gender":["female"]}}`,
			OriginModelName: "gpt-image-2.6",
		},
		PrivateData: model.TaskPrivateData{ResultURL: "https://8.8.8.8/result.png"},
	}
	require.NoError(t, model.DB.Create(&parent).Error)
	_, err := service.PersistTaskArtifact(context.Background(), &parent, "image", "image/png", pngBytes)
	require.NoError(t, err)
	parentArtifacts, _, err := resolveTaskArtifacts(&parent)
	require.NoError(t, err)
	require.NotEmpty(t, parentArtifacts)
	parentArtifactURL := parentArtifacts[0].ContentURL

	var lastUsingGroup, lastRewrittenGroup string
	var lastRouting *model.GenerationRoutingPolicy
	captureProbe := func(c *gin.Context) {
		lastUsingGroup = common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
		var body map[string]any
		if common.UnmarshalBodyReusable(c, &body) == nil {
			lastRewrittenGroup, _ = body["group"].(string)
		}
		if rawRouting, ok := c.Get(ctxInfluencerRouting); ok {
			if r, ok := rawRouting.(*model.GenerationRoutingPolicy); ok {
				lastRouting = r
			}
		}
	}

	pgRouter := gin.New()
	pgRouter.Use(func(c *gin.Context) {
		c.Set("id", user.Id)
		c.Set("group", user.Group)
		c.Set("user_group", user.Group)
		c.Set("token_group", "default")
		c.Set("use_access_token", false)
		c.Set("session_id", "web-pg-sess-1")
		c.Set("auth_version", int64(1))
		c.Set("session_version", int64(1))
		user.ToBaseUser().WriteContext(c)
		c.Next()
	})
	pgRouter.POST("/pg/influencer/sheet", PrepareInfluencerSheet, middleware.Distribute(), func(c *gin.Context) {
		captureProbe(c)
		PostInfluencerSheet(c)
	})
	pgRouter.POST("/pg/influencer/styling", PrepareInfluencerStyling, middleware.Distribute(), func(c *gin.Context) {
		captureProbe(c)
		PostInfluencerStyling(c)
	})
	pgRouter.POST("/pg/influencer/multiview", PrepareInfluencerMultiView, middleware.Distribute(), func(c *gin.Context) {
		captureProbe(c)
		PostInfluencerMultiView(c)
	})

	doPGRequest := func(path string, body gin.H, headers map[string]string) (*httptest.ResponseRecorder, map[string]any) {
		raw, marshalErr := common.Marshal(body)
		require.NoError(t, marshalErr)
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		pgRouter.ServeHTTP(rec, req)
		var resp map[string]any
		_ = common.Unmarshal(rec.Body.Bytes(), &resp)
		return rec, resp
	}

	// 1. /pg/influencer/{sheet,styling,multiview} with omitted group and stale "default" both route to inf-gpt-image-2.6 (MaxAttempts=2).
	for _, variant := range []struct {
		name    string
		group   string
		headers map[string]string
	}{
		{name: "omitted_group"},
		{name: "stale_default", group: "default", headers: map[string]string{"X-Omnimux-Group": "default"}},
	} {
		t.Run("sheet_"+variant.name, func(t *testing.T) {
			lastUsingGroup, lastRewrittenGroup, lastRouting = "", "", nil
			body := gin.H{"model": "gpt-image-2.6", "tier": "normal", "selection": gin.H{"gender": []string{"female"}}}
			if variant.group != "" {
				body["group"] = variant.group
			}
			rec, resp := doPGRequest("/pg/influencer/sheet", body, variant.headers)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Equal(t, "inf-gpt-image-2.6", lastUsingGroup)
			assert.Equal(t, "inf-gpt-image-2.6", lastRewrittenGroup)
			require.NotNil(t, lastRouting)
			assert.Equal(t, 2, lastRouting.MaxAttempts)
			assert.Equal(t, []string{"inf-gpt-image-2.6"}, lastRouting.Groups)

			taskID, _ := resp["task_id"].(string)
			require.NotEmpty(t, taskID)
			var task model.Task
			require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&task).Error)
			assert.Equal(t, "inf-gpt-image-2.6", task.Group)
			require.NotNil(t, task.PrivateData.GenerationQueue.Routing)
			assert.Equal(t, 2, task.PrivateData.GenerationQueue.Routing.MaxAttempts)
			assert.Equal(t, []string{"inf-gpt-image-2.6"}, task.PrivateData.GenerationQueue.Routing.Groups)
			var queueBody map[string]any
			require.NoError(t, common.Unmarshal(task.PrivateData.GenerationQueue.Body, &queueBody))
			_, hasInternalGroup := queueBody["group"]
			assert.False(t, hasInternalGroup)
		})

		t.Run("styling_"+variant.name, func(t *testing.T) {
			lastUsingGroup, lastRewrittenGroup, lastRouting = "", "", nil
			body := gin.H{"model": "gpt-image-2.6", "subject_images": []string{uploadURL}, "aspect_ratio": "3:4"}
			if variant.group != "" {
				body["group"] = variant.group
			}
			rec, resp := doPGRequest("/pg/influencer/styling", body, variant.headers)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Equal(t, "inf-gpt-image-2.6", lastUsingGroup)
			assert.Equal(t, "inf-gpt-image-2.6", lastRewrittenGroup)
			require.NotNil(t, lastRouting)
			assert.Equal(t, 2, lastRouting.MaxAttempts)
			assert.Equal(t, []string{"inf-gpt-image-2.6"}, lastRouting.Groups)

			taskID, _ := resp["task_id"].(string)
			require.NotEmpty(t, taskID)
			var task model.Task
			require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&task).Error)
			assert.Equal(t, "inf-gpt-image-2.6", task.Group)
			require.NotNil(t, task.PrivateData.GenerationQueue.Routing)
			assert.Equal(t, 2, task.PrivateData.GenerationQueue.Routing.MaxAttempts)
			assert.Equal(t, []string{"inf-gpt-image-2.6"}, task.PrivateData.GenerationQueue.Routing.Groups)
			var queueBody map[string]any
			require.NoError(t, common.Unmarshal(task.PrivateData.GenerationQueue.Body, &queueBody))
			_, hasInternalGroup := queueBody["group"]
			assert.False(t, hasInternalGroup)
		})

		t.Run("multiview_"+variant.name, func(t *testing.T) {
			lastUsingGroup, lastRewrittenGroup, lastRouting = "", "", nil
			body := gin.H{"model": "gpt-image-2.6", "parent_task_id": parent.TaskID, "image_url": parentArtifactURL, "size": "16:9"}
			if variant.group != "" {
				body["group"] = variant.group
			}
			rec, resp := doPGRequest("/pg/influencer/multiview", body, variant.headers)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			assert.Equal(t, "inf-gpt-image-2.6", lastUsingGroup)
			assert.Equal(t, "inf-gpt-image-2.6", lastRewrittenGroup)
			require.NotNil(t, lastRouting)
			assert.Equal(t, 2, lastRouting.MaxAttempts)
			assert.Equal(t, []string{"inf-gpt-image-2.6"}, lastRouting.Groups)

			taskID, _ := resp["task_id"].(string)
			require.NotEmpty(t, taskID)
			var task model.Task
			require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&task).Error)
			assert.Equal(t, "inf-gpt-image-2.6", task.Group)
			require.NotNil(t, task.PrivateData.GenerationQueue.Routing)
			assert.Equal(t, 2, task.PrivateData.GenerationQueue.Routing.MaxAttempts)
			assert.Equal(t, []string{"inf-gpt-image-2.6"}, task.PrivateData.GenerationQueue.Routing.Groups)
			var queueBody map[string]any
			require.NoError(t, common.Unmarshal(task.PrivateData.GenerationQueue.Body, &queueBody))
			_, hasInternalGroup := queueBody["group"]
			assert.False(t, hasInternalGroup)
		})
	}

	// 2. gpt-image-2.5 with explicit inf-gpt-image-2.6 is forbidden by middleware.Distribute().
	rec, _ := doPGRequest("/pg/influencer/sheet", gin.H{
		"model":     "gpt-image-2.5",
		"group":     "inf-gpt-image-2.6",
		"tier":      "normal",
		"selection": gin.H{"gender": []string{"female"}},
	}, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())

	// 3. gpt-image-2.6 with mismatched inf-volc-image-upscale is also forbidden by middleware.Distribute().
	rec, _ = doPGRequest("/pg/influencer/sheet", gin.H{
		"model":     "gpt-image-2.6",
		"group":     "inf-volc-image-upscale",
		"tier":      "normal",
		"selection": gin.H{"gender": []string{"female"}},
	}, nil)
	assert.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())

	// 4. Conflicting group sources reject immediately with 400 group_conflict.
	rec, resp := doPGRequest("/pg/influencer/sheet", gin.H{
		"model":     "gpt-image-2.6",
		"group":     "default",
		"tier":      "normal",
		"selection": gin.H{"gender": []string{"female"}},
	}, map[string]string{"X-Omnimux-Group": "gpt-image-2.6-eco"})
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	errObj, _ := resp["error"].(map[string]any)
	assert.Equal(t, "group_conflict", errObj["code"])

	// 5. GET /api/influencer/v1/options?surface=web exposes recreate_available & sanitized recreate_billing_quote with zero inf- leak.
	prevGroupRatio := ratio_setting.GetGroupRatioCopy()
	prevCapabilities := modelcontracts.ActiveVideoCapabilities()
	t.Cleanup(func() {
		rawPrev, _ := common.Marshal(prevGroupRatio)
		_ = ratio_setting.UpdateGroupRatioByJSONString(string(rawPrev))
		modelcontracts.SetVideoCapabilities(prevCapabilities)
		model.InvalidatePricingCache()
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"gpt-image-2.6-eco":0.5,"seedance-2-5-720p-plus":1,"inf-gpt-image-2.6":0.8,"inf-volc-image-upscale":2,"inf-planner-multimodal":1,"inf-seedance-2-5-480p-recreate":0.4}`))
	videoBaseURL := "https://video.example.invalid"
	chRecreate480 := model.Channel{
		Id: 31, Name: "web-options-recreate-480p", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: influencerMotionModel,
		Group: "inf-seedance-2-5-480p-recreate", Key: "k-recreate-480",
		BaseURL: &videoBaseURL, ModelMapping: common.GetPointer(`{"seedance-2-5":"sd-2.5-480p-rec"}`),
	}
	require.NoError(t, model.DB.Create(&chRecreate480).Error)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group: "inf-seedance-2-5-480p-recreate", Model: influencerMotionModel, ChannelId: chRecreate480.Id, Enabled: true,
	}).Error)
	model.InitChannelCache()
	model.InvalidatePricingCache()

	recRulesDoc := fmt.Sprintf(`{"models":{"seedance-2-5":[{"channel_id":%d,"channel_type":%d,"profile":"seedance_openai_video","upstream_model":"sd-2.5-480p-rec","base_url":"https://video.example.invalid","evidence":"fixture","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":30}],"parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio","type":"enum","enum":["9:16"]}]}]}]}}`,
		chRecreate480.Id, constant.ChannelTypeOpenAI,
	)
	recRules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(recRulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(recRules)

	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface=web", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "inf-")
	webRes := resp["data"].(map[string]any)["video"].(map[string]any)["resolutions"].(map[string]any)["480p"].(map[string]any)
	assert.Equal(t, true, webRes["recreate_available"])
	recQuote := webRes["recreate_billing_quote"].(map[string]any)["groups"].(map[string]any)["default"].(map[string]any)
	assert.InDelta(t, 0.4, recQuote["ratio"].(float64), 1e-9)
	assert.InDelta(t, 0.32, recQuote["unit_usd"].(float64), 1e-9)
}

func TestInfluencerAppAndWeb720pRouteToSeedance26(t *testing.T) {
	assert.Equal(t, "seedance-2-6", service.ResolveInfluencerVideoModel("720p", service.InfluencerSurfaceApp))
	assert.Equal(t, "seedance-2-5", service.ResolveInfluencerVideoModel("480p", service.InfluencerSurfaceApp))
	assert.Equal(t, "seedance-2-5", service.ResolveInfluencerVideoModel("1080p", service.InfluencerSurfaceApp))
	assert.Equal(t, "seedance-2-6", service.ResolveInfluencerVideoModel("720p", service.InfluencerSurfaceWeb))
	assert.Equal(t, "seedance-2-5", service.ResolveInfluencerVideoModel("480p", service.InfluencerSurfaceWeb))
	assert.Equal(t, "seedance-2-5", service.ResolveInfluencerVideoModel("1080p", service.InfluencerSurfaceWeb))
	assert.Equal(t, "seedance-2-5", service.ResolveInfluencerVideoModel("720p", service.InfluencerSurfaceCLI))

	assert.Equal(t, []string{"inf-seedance-2-6-720p"}, service.ResolveInfluencerVideoPrivateGroups("720p", "motion", service.InfluencerSurfaceApp))
	assert.Equal(t, []string{"inf-seedance-2-6-720p-recreate", "inf-seedance-2-6-720p"}, service.ResolveInfluencerVideoPrivateGroups("720p", "recreate", service.InfluencerSurfaceApp))
	assert.Equal(t, []string{"inf-seedance-2-5-480p"}, service.ResolveInfluencerVideoPrivateGroups("480p", "motion", service.InfluencerSurfaceApp))
	assert.Equal(t, []string{"inf-seedance-2-5-1080p"}, service.ResolveInfluencerVideoPrivateGroups("1080p", "motion", service.InfluencerSurfaceApp))
	assert.Equal(t, []string{"inf-seedance-2-6-720p"}, service.ResolveInfluencerVideoPrivateGroups("720p", "motion", service.InfluencerSurfaceWeb))
	assert.Equal(t, []string{"inf-seedance-2-5-720p"}, service.ResolveInfluencerVideoPrivateGroups("720p", "motion", service.InfluencerSurfaceCLI))
	assert.Equal(t, "seedance-2-6-720p-plus", service.ResolveInfluencerVideoFallbackGroup("720p", service.InfluencerSurfaceApp))
	assert.Equal(t, "seedance-2-6-720p-plus", service.ResolveInfluencerVideoFallbackGroup("720p", service.InfluencerSurfaceWeb))
	assert.Equal(t, "seedance-2-5-720p-plus", service.ResolveInfluencerVideoFallbackGroup("720p", service.InfluencerSurfaceCLI))

	engine, _, _ := seedPrivateInfControlPlaneFixture(t)
	prevGroupRatio := ratio_setting.GetGroupRatioCopy()
	prevCapabilities := modelcontracts.ActiveVideoCapabilities()
	t.Cleanup(func() {
		rawPrev, _ := common.Marshal(prevGroupRatio)
		_ = ratio_setting.UpdateGroupRatioByJSONString(string(rawPrev))
		modelcontracts.SetVideoCapabilities(prevCapabilities)
		model.InvalidatePricingCache()
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"gpt-image-2.6-eco":0.5,"seedance-2-5-720p-plus":1,"inf-gpt-image-2.6":0.8,"inf-volc-image-upscale":2,"inf-planner-multimodal":1,"inf-seedance-2-6-720p":0.682673,"inf-seedance-2-6-720p-recreate":0.682673}`))

	modeBytes, err := common.Marshal(map[string]string{
		"gpt-image-2.6":               billing_setting.BillingModeTieredExpr,
		service.ModelVolcImageUpscale: billing_setting.BillingModeTieredExpr,
		influencerMotionModel:         billing_setting.BillingModeTieredExpr,
		"seedance-2-6":                billing_setting.BillingModeTieredExpr,
	})
	require.NoError(t, err)
	exprBytes, err := common.Marshal(map[string]string{
		"gpt-image-2.6":               `u("resolution") == "4K" ? tier("4k", u("image_count") * 0.052) : u("resolution") == "2K" ? tier("2k", u("image_count") * 0.039) : tier("1k", u("image_count") * 0.011)`,
		service.ModelVolcImageUpscale: fmt.Sprintf(`tier("image", fixed(%.17g)) * image_count`, 0.006/6.8),
		influencerMotionModel:         `tier("base", u("seconds") * 0.8)`,
		"seedance-2-6":                `u("resolution") == "4k" ? tier("4k", u("seconds") * 1.1232) : u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.6912) : tier("720p", u("seconds") * 0.312353)`,
	})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": string(modeBytes),
		"billing_setting.billing_expr": string(exprBytes),
	}))

	videoBaseURL := "https://video.example.invalid"
	ch26 := model.Channel{
		Id: 40, Name: "app-720p-sd26", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: "seedance-2-6",
		Group: "inf-seedance-2-6-720p,inf-seedance-2-6-720p-recreate", Key: "k-sd26",
		BaseURL: &videoBaseURL, ModelMapping: common.GetPointer(`{"seedance-2-6":"sd2.6-m9-720p"}`),
	}
	require.NoError(t, model.DB.Create(&ch26).Error)
	for _, grp := range []string{"inf-seedance-2-6-720p", "inf-seedance-2-6-720p-recreate"} {
		require.NoError(t, model.DB.Create(&model.Ability{
			Group: grp, Model: "seedance-2-6", ChannelId: ch26.Id, Enabled: true,
		}).Error)
	}
	model.InitChannelCache()
	model.InvalidatePricingCache()

	rulesDoc := fmt.Sprintf(`{"models":{"seedance-2-6":[{"channel_id":%d,"channel_type":%d,"profile":"seedance_openai_video","upstream_model":"sd2.6-m9-720p","base_url":"https://video.example.invalid","evidence":"fixture","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":30},{"slot":"reference_videos","max":10}],"parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["9:16"]}]}]}]}}`, ch26.Id, constant.ChannelTypeOpenAI)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)

	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface=app", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.NotContains(t, rec.Body.String(), "inf-")
	app720 := resp["data"].(map[string]any)["video"].(map[string]any)["resolutions"].(map[string]any)["720p"].(map[string]any)
	assert.Equal(t, true, app720["available"])
	assert.Equal(t, true, app720["recreate_available"])
	app720Quote := app720["billing_quote"].(map[string]any)["groups"].(map[string]any)["default"].(map[string]any)
	assert.InDelta(t, 0.682673, app720Quote["ratio"].(float64), 1e-6)

	webRec, webResp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface=web", nil)
	require.Equal(t, http.StatusOK, webRec.Code, webRec.Body.String())
	assert.NotContains(t, webRec.Body.String(), "inf-")
	web720 := webResp["data"].(map[string]any)["video"].(map[string]any)["resolutions"].(map[string]any)["720p"].(map[string]any)
	assert.Equal(t, true, web720["available"])
	assert.Equal(t, true, web720["recreate_available"])
	web720Quote := web720["billing_quote"].(map[string]any)["groups"].(map[string]any)["default"].(map[string]any)
	assert.InDelta(t, app720Quote["ratio"].(float64), web720Quote["ratio"].(float64), 1e-9)
	assert.Equal(t, app720Quote["tiers"], web720Quote["tiers"])

	// Recreate payload builder writes seedance-2-6 when routed via app 720p model.
	validPrompt := "A continuous vertical 9:16 shot where @image1 stands in the sunlit cafe and slowly turns toward the camera with relaxed natural posture, soft fabric movement, steady framing, warm daylight, and subtle ambient room tone. No subtitles, no captions, no text, no watermarks."
	out26, _, _, reason := influencerRecreateGenerationOutForModelAndGroup(influencerMotionRequest{DurationSec: 5}, "seedance-2-6", "720p", "inf-seedance-2-6-720p-recreate", validPrompt, []string{"https://cdn.example/hero.png"}, nil)
	assert.Empty(t, reason)
	assert.Equal(t, "seedance-2-6", out26["model"])
	assert.Equal(t, "inf-seedance-2-6-720p-recreate", out26["group"])

	// Object swap rewrite applies to seedance-2-6 and seedance-2-6-flash identically to seedance-2-5.
	for _, mdl := range []string{"seedance-2-6", "seedance-2-6-flash"} {
		swapOut := map[string]any{"model": mdl, "duration": 5, "image_urls": []string{"https://cdn.example/a.png"}, "generate_audio": true}
		applyInfluencerRecreatePlanToOut(swapOut, influencerVideoPlanMetadata{SubjectImageURLs: []string{"https://cdn.example/a.png"}}, "rewrite prompt", 5)
		assert.Equal(t, "5", swapOut["seconds"], mdl)
		assert.Equal(t, []string{"https://cdn.example/a.png"}, swapOut["images"], mdl)
		_, hasDuration := swapOut["duration"]
		assert.False(t, hasDuration, mdl)
		_, hasLegacyURLs := swapOut["image_urls"]
		assert.False(t, hasLegacyURLs, mdl)
	}
}

func TestInfluencerVideoQualityTiersOptionsAndValidation(t *testing.T) {
	engine, _, _ := seedPrivateInfControlPlaneFixture(t)
	prevGroupRatio := ratio_setting.GetGroupRatioCopy()
	prevCapabilities := modelcontracts.ActiveVideoCapabilities()
	t.Cleanup(func() {
		rawPrev, _ := common.Marshal(prevGroupRatio)
		_ = ratio_setting.UpdateGroupRatioByJSONString(string(rawPrev))
		modelcontracts.SetVideoCapabilities(prevCapabilities)
		model.InvalidatePricingCache()
	})
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"gpt-image-2.6-eco":0.5,"seedance-2-5-720p-plus":1,"inf-gpt-image-2.6":0.8,"inf-volc-image-upscale":2,"inf-planner-multimodal":1,"inf-seedance-2-6-720p":0.682673,"inf-seedance-2-6-720p-recreate":0.682673,"inf-seedance-2-6-flash-720p":0.625,"inf-seedance-2-6-flash-720p-recreate":0.625}`))

	modeBytes, err := common.Marshal(map[string]string{
		"gpt-image-2.6":               billing_setting.BillingModeTieredExpr,
		service.ModelVolcImageUpscale: billing_setting.BillingModeTieredExpr,
		influencerMotionModel:         billing_setting.BillingModeTieredExpr,
		"seedance-2-6":                billing_setting.BillingModeTieredExpr,
		"seedance-2-6-flash":          billing_setting.BillingModeTieredExpr,
	})
	require.NoError(t, err)
	exprBytes, err := common.Marshal(map[string]string{
		"gpt-image-2.6":               `u("resolution") == "4K" ? tier("4k", u("image_count") * 0.052) : u("resolution") == "2K" ? tier("2k", u("image_count") * 0.039) : tier("1k", u("image_count") * 0.011)`,
		service.ModelVolcImageUpscale: fmt.Sprintf(`tier("image", fixed(%.17g)) * image_count`, 0.006/6.8),
		influencerMotionModel:         `tier("base", u("seconds") * 0.8)`,
		"seedance-2-6":                `u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.6912) : tier("720p", u("seconds") * 0.312353)`,
		"seedance-2-6-flash":          `u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.4) : tier("720p", u("seconds") * 0.2)`,
	})
	require.NoError(t, err)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": string(modeBytes),
		"billing_setting.billing_expr": string(exprBytes),
	}))

	videoBaseURL := "https://video.example.invalid"
	ch26 := model.Channel{
		Id: 40, Name: "app-720p-sd26", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: "seedance-2-6",
		Group: "inf-seedance-2-6-720p,inf-seedance-2-6-720p-recreate", Key: "k-sd26",
		BaseURL: &videoBaseURL, ModelMapping: common.GetPointer(`{"seedance-2-6":"sd2.6-m9-720p"}`),
	}
	ch26f := model.Channel{
		Id: 45, Name: "app-720p-sd26f", Type: constant.ChannelTypeOpenAI,
		Status: common.ChannelStatusEnabled, Models: "seedance-2-6-flash",
		Group: "inf-seedance-2-6-flash-720p,inf-seedance-2-6-flash-720p-recreate", Key: "k-sd26f",
		BaseURL: &videoBaseURL, ModelMapping: common.GetPointer(`{"seedance-2-6-flash":"sd2.6-flash-m9-720p"}`),
	}
	require.NoError(t, model.DB.Create(&ch26).Error)
	require.NoError(t, model.DB.Create(&ch26f).Error)
	for _, grp := range []string{"inf-seedance-2-6-720p", "inf-seedance-2-6-720p-recreate"} {
		require.NoError(t, model.DB.Create(&model.Ability{Group: grp, Model: "seedance-2-6", ChannelId: ch26.Id, Enabled: true}).Error)
	}
	for _, grp := range []string{"inf-seedance-2-6-flash-720p", "inf-seedance-2-6-flash-720p-recreate"} {
		require.NoError(t, model.DB.Create(&model.Ability{Group: grp, Model: "seedance-2-6-flash", ChannelId: ch26f.Id, Enabled: true}).Error)
	}
	model.InitChannelCache()
	model.InvalidatePricingCache()

	rulesDoc := fmt.Sprintf(`{"models":{"seedance-2-6":[{"channel_id":%d,"channel_type":%d,"profile":"seedance_openai_video","upstream_model":"sd2.6-m9-720p","base_url":"https://video.example.invalid","evidence":"fixture","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":30},{"slot":"reference_videos","max":10}],"parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["9:16"]}]}]}],"seedance-2-6-flash":[{"channel_id":%d,"channel_type":%d,"profile":"seedance_openai_video","upstream_model":"sd2.6-flash-m9-720p","base_url":"https://video.example.invalid","evidence":"fixture","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":10},{"slot":"reference_videos","max":5}],"parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["9:16"]}]}]}]}}`, ch26.Id, constant.ChannelTypeOpenAI, ch26f.Id, constant.ChannelTypeOpenAI)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(rulesDoc))
	require.NoError(t, err)
	modelcontracts.SetVideoCapabilities(rules)

	// App and Web options include quality_tiers with fast default and sanitized quotes.
	for _, surf := range []string{"app", "web"} {
		rec, resp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface="+surf, nil)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		assert.NotContains(t, rec.Body.String(), "inf-")
		data := resp["data"].(map[string]any)
		assert.Equal(t, "fast", data["defaults"].(map[string]any)["quality_tier"])
		video := data["video"].(map[string]any)
		assert.Equal(t, "fast", video["default_quality_tier"])
		qt := video["quality_tiers"].(map[string]any)
		fast := qt["fast"].(map[string]any)
		pro := qt["pro"].(map[string]any)
		assert.Equal(t, "720p", fast["resolution"])
		assert.Equal(t, true, fast["available"])
		assert.Equal(t, true, fast["recreate_available"])
		assert.Equal(t, float64(10), fast["max_images"])
		assert.InDelta(t, 0.625, fast["billing_quote"].(map[string]any)["groups"].(map[string]any)["default"].(map[string]any)["ratio"].(float64), 1e-6)
		assert.Equal(t, "720p", pro["resolution"])
		assert.Equal(t, true, pro["available"])
		assert.Equal(t, true, pro["recreate_available"])
		assert.Equal(t, float64(30), pro["max_images"])
		assert.InDelta(t, 0.682673, pro["billing_quote"].(map[string]any)["groups"].(map[string]any)["default"].(map[string]any)["ratio"].(float64), 1e-6)
	}

	// CLI options omit quality_tiers for backwards compatibility.
	cliRec, cliResp := influencerCLIAPIRequest(t, engine, http.MethodGet, "/options?surface=cli", nil)
	require.Equal(t, http.StatusOK, cliRec.Code, cliRec.Body.String())
	_, cliHasQT := cliResp["data"].(map[string]any)["video"].(map[string]any)["quality_tiers"]
	assert.False(t, cliHasQT)

	// Invalid quality_tier, non-720p resolution with quality_tier, and CLI surface with quality_tier return 400.
	base := map[string]any{
		"mode":       "motion",
		"image_urls": []string{"https://cdn.example/hero.png"},
		"video_url":  "https://cdn.example/ref.mp4",
	}
	for name, patch := range map[string]map[string]any{
		"invalid_tier": {"request_id": "req-qt-invalid-1", "surface": "app", "resolution": "720p", "quality_tier": "ultra"},
		"non_720p":     {"request_id": "req-qt-480p-1234", "surface": "app", "resolution": "480p", "quality_tier": "fast"},
		"cli_surface":  {"request_id": "req-qt-cli-12345", "surface": "cli", "resolution": "720p", "quality_tier": "fast"},
	} {
		payload := map[string]any{}
		for k, v := range base {
			payload[k] = v
		}
		for k, v := range patch {
			payload[k] = v
		}
		r, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/videos", payload)
		assert.Equal(t, http.StatusBadRequest, r.Code, "%s: %s", name, r.Body.String())
	}
}

func TestInfluencerWebUsesSharedAppBillingAndRecurringBenefits(t *testing.T) {
	engine, user, _ := seedPrivateInfControlPlaneFixture(t)
	allowPrivateTaskMediaTest(t)
	subjectBytes := makeTestImageBytes(t, 128, 128)
	stubControlPlaneReferenceServer(t, subjectBytes)

	require.NoError(t, model.DB.AutoMigrate(
		&model.AppBillingProduct{},
		&model.AppBillingOrder{},
		&model.AppSubscription{},
		&model.AppCreditWallet{},
		&model.AppQuotaReservation{},
		&model.AppOnboardingGrant{},
		&model.AppBenefitCounter{},
		&model.AppWebhookEvent{},
	))
	restoreCfg := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
		Enabled:                    true,
		AllowGatewayWalletFallback: true,
		AppleBundleID:              "app.xingjingpai",
		AccountTokenSalt:           "ctrl-test-salt-only",
		OnboardingDeviceMaxGrants:  2,
	})
	t.Cleanup(restoreCfg)

	subjectURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/web-billing-subject.png", subjectBytes)

	// Web styling 1K sets shared app billing surface and daily recurring styling benefit.
	rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", map[string]any{
		"request_id":     "web-shared-styling-1",
		"surface":        "web",
		"model":          "gpt-image-2.6",
		"model_version":  "flare",
		"resolution":     "1K",
		"view_mode":      "portrait",
		"subject_images": []string{subjectURL},
		"prompt":         "clean studio light",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var stylingTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", resp["data"].(map[string]any)["task_id"]).First(&stylingTask).Error)
	require.NotNil(t, stylingTask.PrivateData.GenerationQueue)
	assert.Equal(t, "app", stylingTask.PrivateData.GenerationQueue.BillingSurface)
	require.NotNil(t, stylingTask.PrivateData.GenerationQueue.AppBenefitCandidate)
	assert.Equal(t, dto.AppBenefitDailyStyling1K, stylingTask.PrivateData.GenerationQueue.AppBenefitCandidate.Kind)
	assert.False(t, stylingTask.PrivateData.GenerationQueue.AppBenefitCandidate.Strict)

	// Web character turnaround_3 2K flare enables quarterly recurring multiview benefit,
	// while one-time mobile onboarding multiview remains rejected on web.
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", map[string]any{
		"request_id":                    "web-onboard-mv-blocked-1",
		"surface":                       "web",
		"model":                         "gpt-image-2.6",
		"model_version":                 "flare",
		"view_mode":                     "turnaround_3",
		"resolution":                    "2K",
		"reference_images":              []map[string]any{{"slot": "front", "url": subjectURL}},
		"use_free_onboarding_multiview": true,
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())

	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/characters", map[string]any{
		"request_id":       "web-shared-mv-1",
		"surface":          "web",
		"model":            "gpt-image-2.6",
		"model_version":    "flare",
		"view_mode":        "turnaround_3",
		"resolution":       "2K",
		"reference_images": []map[string]any{{"slot": "front", "url": subjectURL}},
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var charTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", resp["data"].(map[string]any)["task_id"]).First(&charTask).Error)
	require.NotNil(t, charTask.PrivateData.GenerationQueue)
	assert.Equal(t, "app", charTask.PrivateData.GenerationQueue.BillingSurface)
	require.NotNil(t, charTask.PrivateData.GenerationQueue.AppBenefitCandidate)
	assert.Equal(t, dto.AppBenefitQuarterly2KMultiview, charTask.PrivateData.GenerationQueue.AppBenefitCandidate.Kind)
	assert.False(t, charTask.PrivateData.GenerationQueue.AppBenefitCandidate.Strict)

	// Web image upscale with volc-image-upscale sets shared app billing surface and unlimited benefit.
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/upscales", map[string]any{
		"request_id": "web-shared-upscale-1",
		"surface":    "web",
		"media_type": "image",
		"model":      service.ModelVolcImageUpscale,
		"image_url":  subjectURL,
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var upscaleTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", resp["data"].(map[string]any)["task_id"]).First(&upscaleTask).Error)
	require.NotNil(t, upscaleTask.PrivateData.GenerationQueue)
	assert.Equal(t, "app", upscaleTask.PrivateData.GenerationQueue.BillingSurface)
	require.NotNil(t, upscaleTask.PrivateData.GenerationQueue.AppBenefitCandidate)
	assert.Equal(t, dto.AppBenefitUnlimitedImageUpscale, upscaleTask.PrivateData.GenerationQueue.AppBenefitCandidate.Kind)
	assert.False(t, upscaleTask.PrivateData.GenerationQueue.AppBenefitCandidate.Strict)

	// CLI surface stays isolated from the shared App billing ledger.
	rec, resp = influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", map[string]any{
		"request_id":     "cli-isolated-styling-1",
		"surface":        "cli",
		"model":          "gpt-image-2.6",
		"model_version":  "flare",
		"resolution":     "1K",
		"view_mode":      "portrait",
		"subject_images": []string{subjectURL},
		"prompt":         "clean studio light",
	})
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var cliTask model.Task
	require.NoError(t, model.DB.Where("task_id = ?", resp["data"].(map[string]any)["task_id"]).First(&cliTask).Error)
	require.NotNil(t, cliTask.PrivateData.GenerationQueue)
	assert.Empty(t, cliTask.PrivateData.GenerationQueue.BillingSurface)
	assert.Nil(t, cliTask.PrivateData.GenerationQueue.AppBenefitCandidate)
}
