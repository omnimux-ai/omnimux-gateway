package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testMinimalPNGBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	return buf.Bytes()
}

func TestReferenceTemplatesHTTPControllerAndTaxonomy(t *testing.T) {
	t.Setenv("REFERENCE_TEMPLATES_DIR", "")
	t.Setenv("REFERENCE_TEMPLATES_MODE", "")
	referencetemplates.ResetCache()
	t.Cleanup(referencetemplates.ResetCache)

	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.GET("/api/influencer/taxonomy", GetInfluencerTaxonomy)
	engine.GET("/api/reference-templates", GetReferenceTemplates)
	engine.GET("/api/reference-templates/:id/asset", GetReferenceTemplateAsset)
	engine.HEAD("/api/reference-templates/:id/asset", GetReferenceTemplateAsset)
	engine.GET("/api/reference-templates/:id/asset/:variant", GetReferenceTemplateAsset)
	engine.HEAD("/api/reference-templates/:id/asset/:variant", GetReferenceTemplateAsset)

	taxRec := httptest.NewRecorder()
	engine.ServeHTTP(taxRec, httptest.NewRequest(http.MethodGet, "/api/influencer/taxonomy", nil))
	require.Equal(t, http.StatusOK, taxRec.Code)
	var taxPayload map[string]any
	require.NoError(t, common.Unmarshal(taxRec.Body.Bytes(), &taxPayload))
	assert.Equal(t, true, taxPayload["success"])
	assert.NotNil(t, taxPayload["data"])
	assert.NotNil(t, taxPayload["styling"])
	assert.NotEmpty(t, taxPayload["styling_etag"])

	listRec := httptest.NewRecorder()
	engine.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/api/reference-templates?slot=pose&variant=depth&posture=sitting", nil))
	require.Equal(t, http.StatusOK, listRec.Code)
	etag := listRec.Header().Get("ETag")
	require.NotEmpty(t, etag)

	var listPayload struct {
		Success bool                           `json:"success"`
		Data    referencetemplates.CatalogView `json:"data"`
	}
	require.NoError(t, common.Unmarshal(listRec.Body.Bytes(), &listPayload))
	require.True(t, listPayload.Success)
	require.Len(t, listPayload.Data.Items, 1)
	assert.Equal(t, "pose-sit-relaxed", listPayload.Data.Items[0].ID)

	notModifiedReq := httptest.NewRequest(http.MethodGet, "/api/reference-templates?slot=pose&variant=depth&posture=sitting", nil)
	notModifiedReq.Header.Set("If-None-Match", "W/"+etag)
	notModifiedRec := httptest.NewRecorder()
	engine.ServeHTTP(notModifiedRec, notModifiedReq)
	assert.Equal(t, http.StatusNotModified, notModifiedRec.Code)

	pagedRec := httptest.NewRecorder()
	engine.ServeHTTP(pagedRec, httptest.NewRequest(http.MethodGet, "/api/reference-templates?slot=costume&page=1&page_size=24", nil))
	require.Equal(t, http.StatusOK, pagedRec.Code)
	var pagedPayload struct {
		Success bool                           `json:"success"`
		Data    referencetemplates.CatalogView `json:"data"`
	}
	require.NoError(t, common.Unmarshal(pagedRec.Body.Bytes(), &pagedPayload))
	assert.Equal(t, 396, pagedPayload.Data.Total)
	assert.Len(t, pagedPayload.Data.Items, 24)
	assert.True(t, pagedPayload.Data.HasMore)
	assert.Equal(t, 863, func() int {
		sum := 0
		for _, n := range pagedPayload.Data.SlotCounts {
			sum += n
		}
		return sum
	}())

	cdnRedirectRec := httptest.NewRecorder()
	engine.ServeHTTP(cdnRedirectRec, httptest.NewRequest(http.MethodGet, "/api/reference-templates/shisei-costume-c115/asset/front", nil))
	require.Equal(t, http.StatusFound, cdnRedirectRec.Code)
	assert.Equal(t, "https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C115_front.webp", cdnRedirectRec.Header().Get("Location"))

	diffQueryReq := httptest.NewRequest(http.MethodGet, "/api/reference-templates?slot=pose&variant=depth", nil)
	diffQueryReq.Header.Set("If-None-Match", etag)
	diffQueryRec := httptest.NewRecorder()
	engine.ServeHTTP(diffQueryRec, diffQueryReq)
	require.Equal(t, http.StatusOK, diffQueryRec.Code)
	assert.NotEqual(t, etag, diffQueryRec.Header().Get("ETag"))

	headRec := httptest.NewRecorder()
	engine.ServeHTTP(headRec, httptest.NewRequest(http.MethodHead, "/api/reference-templates/pose-sit-relaxed/asset/depth", nil))
	require.Equal(t, http.StatusOK, headRec.Code)
	assert.Equal(t, "image/webp", headRec.Header().Get("Content-Type"))
	assert.Equal(t, "nosniff", headRec.Header().Get("X-Content-Type-Options"))
	assert.Empty(t, headRec.Body.Bytes())

	assetRec := httptest.NewRecorder()
	engine.ServeHTTP(assetRec, httptest.NewRequest(http.MethodGet, "/api/reference-templates/pose-sit-relaxed/asset/depth", nil))
	require.Equal(t, http.StatusOK, assetRec.Code)
	assert.Equal(t, "image/webp", assetRec.Header().Get("Content-Type"))
	assert.NotEmpty(t, assetRec.Body.Bytes())

	missingRec := httptest.NewRecorder()
	engine.ServeHTTP(missingRec, httptest.NewRequest(http.MethodGet, "/api/reference-templates/nonexistent/asset", nil))
	assert.Equal(t, http.StatusNotFound, missingRec.Code)
}

func TestInfluencerStylingReusesPinnedIdentityAfterMerge(t *testing.T) {
	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	t.Setenv("ASSET_CATALOG_MEDIA_ORIGINS", "https://media.example")
	t.Setenv("REFERENCE_TEMPLATES_DIR", "")
	driver := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(driver)
	t.Cleanup(storage.ResetGlobalDriver)
	referencetemplates.ResetCache()
	t.Cleanup(referencetemplates.ResetCache)
	upload := func(key string, value any) string {
		t.Helper()
		body, err := common.Marshal(value)
		require.NoError(t, err)
		version := fmt.Sprintf("%x", sha256.Sum256(body))
		_, err = driver.Upload(t.Context(), "asset-catalog/v1/"+strings.ReplaceAll(key, "$hash", version), body, "application/json")
		require.NoError(t, err)
		return version
	}
	release := func(id, revision string, aliases ...string) string {
		t.Helper()
		return upload("releases/$hash.json", referencetemplates.AssetCatalog{
			Schema: 1, Categories: []referencetemplates.Category{{ID: "costume", ZH: "服饰", EN: "Costumes"}},
			Items: []referencetemplates.Asset{{
				TemplateView: referencetemplates.TemplateView{
					ID: id, Title: "Coat", Slot: referencetemplates.SlotCostume, Safety: "sfw", DefaultVariant: "back",
					Variants: []referencetemplates.VariantView{
						{Key: "front", URL: "https://media.example/" + revision + ".webp", Width: 100, Height: 100, Format: "webp"},
						{Key: "back", URL: "https://media.example/back.webp", Width: 100, Height: 100, Format: "webp"},
					},
				},
				Revision: revision, Aliases: aliases, Category: "costume", MediaType: "image", Usages: []string{"costume"}, Surfaces: []string{"web"},
			}},
		})
	}
	past := release("old", "r1")
	current := release("merged", "r2", "old")
	upload("active.json", map[string]any{"version": current, "history": []string{past}})
	upload("revocations.json", map[string]any{"schema": 1, "revoked": []string{}})
	request := influencerStylingRequest{
		SubjectImages: []string{"https://media.example/r2.webp"},
		References:    []influencerStylingRefInput{{Slot: "costume", TemplateID: "old", Revision: "r1"}},
	}
	_, meta, _, err := buildInfluencerStyling(t.Context(), 7, "gpt-image-2.6", "default", request)
	require.NoError(t, err)
	ref := meta["references"].([]influencerStylingMetaRef)[0]
	assert.Equal(t, "old", ref.TemplateID)
	assert.Equal(t, "r1", ref.Revision)
	assert.Equal(t, "back", ref.Variant)
	catalog, err := referencetemplates.CurrentCatalog(t.Context())
	require.NoError(t, err)
	media, ok := catalog.Resolve("web", referencetemplates.AssetRef{AssetID: ref.TemplateID, Revision: ref.Revision, Variant: ref.Variant, Usage: "costume"})
	require.True(t, ok)
	assert.Equal(t, ref.URL, media.URL)
}

func TestInfluencerStylingCatalogInputs(t *testing.T) {
	engine := setupInfluencerCharacterDesignAPI(t)
	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	t.Setenv("ASSET_CATALOG_MEDIA_ORIGINS", "https://8.8.8.8/asset-catalog")
	t.Setenv("REFERENCE_TEMPLATES_DIR", "")
	referencetemplates.ResetCache()
	t.Cleanup(referencetemplates.ResetCache)

	subjectURL := createInfluencerCLIImageUpload(t, 41, "uploads/subject.png", testMinimalPNGBytes(t))
	driver := storage.GetStorageDriver()
	const appCoatURL = "https://8.8.8.8/asset-catalog/media/mobile-coat-back.webp"
	const webPortraitURL = "https://8.8.8.8/asset-catalog/media/portrait-front.webp"
	const appPortraitURL = "https://8.8.8.8/asset-catalog/media/app-portrait-front.webp"
	const appHairURL = "https://8.8.8.8/asset-catalog/media/hair-butterfly-front.png"
	coatRef := referencetemplates.AssetRef{AssetID: "mobile-coat", Revision: "r1", Variant: "back", Usage: "costume"}
	portraitRef := referencetemplates.AssetRef{AssetID: "web-portrait", Revision: "r1", Variant: "front", Usage: "portrait"}
	appPortraitRef := referencetemplates.AssetRef{AssetID: "app-portrait", Revision: "r1", Variant: "front", Usage: "portrait"}
	hairRef := referencetemplates.AssetRef{AssetID: "hair-butterfly-layers", Revision: "r1", Variant: "front", Usage: "hair"}
	fixture := func(pin referencetemplates.AssetRef, category, surface, rawURL string) referencetemplates.Asset {
		return referencetemplates.Asset{
			TemplateView: referencetemplates.TemplateView{
				ID: pin.AssetID, Title: pin.AssetID, Slot: referencetemplates.Slot(pin.Usage), Safety: "sfw",
				DefaultVariant: pin.Variant,
				Variants: []referencetemplates.VariantView{
					{Key: pin.Variant, URL: rawURL, Width: 200, Height: 300, Format: "webp"},
				},
			},
			Revision: pin.Revision, Market: "cn", Category: category, MediaType: "image", Usages: []string{pin.Usage}, Surfaces: []string{surface},
		}
	}
	hairAsset := referencetemplates.Asset{
		TemplateView: referencetemplates.TemplateView{
			ID: hairRef.AssetID, Title: hairRef.AssetID, Safety: "sfw",
			DefaultVariant: hairRef.Variant,
			Variants: []referencetemplates.VariantView{
				{Key: hairRef.Variant, URL: appHairURL, Width: 276, Height: 368, Format: "png"},
			},
		},
		Revision: hairRef.Revision, Market: "cn", Category: "character", SubCategory: "hair",
		MediaType: "image", Usages: []string{"preview", "hair"}, Surfaces: []string{"app"},
	}
	snapshot, err := common.Marshal(referencetemplates.AssetCatalog{
		Schema: 1,
		Categories: []referencetemplates.Category{
			{ID: "costume", ZH: "服饰", EN: "Costumes"},
			{ID: "character", ZH: "角色", EN: "Portraits", SubCategories: []referencetemplates.Category{
				{ID: "hair", ZH: "发型参考", EN: "Hair reference"},
			}},
		},
		Items: []referencetemplates.Asset{
			fixture(coatRef, "costume", "app", appCoatURL),
			fixture(portraitRef, "character", "web", webPortraitURL),
			fixture(appPortraitRef, "character", "app", appPortraitURL),
			hairAsset,
		},
	})
	require.NoError(t, err)
	version := fmt.Sprintf("%x", sha256.Sum256(snapshot))
	_, err = driver.Upload(t.Context(), "asset-catalog/v1/releases/"+version+".json", snapshot, "application/json")
	require.NoError(t, err)
	_, err = driver.Upload(t.Context(), "asset-catalog/v1/active.json", []byte(fmt.Sprintf(`{"version":%q,"history":[]}`, version)), "application/json")
	require.NoError(t, err)
	_, err = driver.Upload(t.Context(), "asset-catalog/v1/revocations.json", []byte(`{"schema":1,"revoked":[]}`), "application/json")
	require.NoError(t, err)

	payload := gin.H{
		"request_id": "app-pin-1", "model": "gpt-image-2.6", "subject_images": []string{subjectURL},
		"references": []influencerStylingRefInput{{Slot: coatRef.Usage, TemplateID: coatRef.AssetID, Revision: coatRef.Revision, Variant: coatRef.Variant}},
	}
	rec, _ := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", payload)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "invalid_reference_image")
	payload["surface"] = "desktop"
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", payload)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "invalid styling asset surface")
	payload["surface"] = "app"
	rec, response := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", payload)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var saved model.Task
	require.NoError(t, model.DB.Where("task_id = ?", response["data"].(map[string]any)["task_id"]).First(&saved).Error)
	queue := saved.PrivateData.GenerationQueue
	require.NotNil(t, queue)
	var body map[string]any
	require.NoError(t, common.Unmarshal(queue.Body, &body))
	assert.Equal(t, []any{subjectURL, appCoatURL}, body["image_urls"])
	meta, ok := parseInfluencerTaskMeta(saved.Properties.Input)
	require.True(t, ok)
	require.Len(t, meta.References, 1)
	assert.Equal(t, "app", meta.AssetSurface)
	assert.Equal(t, coatRef.Revision, meta.References[0].Revision)
	assert.Equal(t, coatRef.Variant, meta.References[0].Variant)
	dispatch, _ := gin.CreateTestContext(httptest.NewRecorder())
	dispatch.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(queue.Body))
	require.True(t, prepareInfluencerStylingDispatch(t.Context(), dispatch, &saved, queue))

	// The same published address sent as an arbitrary URL is an unowned upload.
	payload["request_id"] = "app-url-1"
	payload["references"] = []influencerStylingRefInput{{Slot: coatRef.Usage, URL: appCoatURL}}
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", payload)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "invalid_reference_image")

	// The public web URL is valid on its own, but cannot replace a mobile pin.
	payload["references"] = []influencerStylingRefInput{{Slot: coatRef.Usage, URL: webPortraitURL}}
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", payload)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "mobile catalog references require a revision")
	payload["subject_images"] = []string{appCoatURL + "?size=200"}
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", payload)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "subject_images cannot use reference templates")

	out, metadata, _, err := buildInfluencerStyling(t.Context(), 41, "gpt-image-2.6", "default", influencerStylingRequest{
		SubjectImages: []string{"https://old.example/portrait.webp", subjectURL},
		SubjectPins:   []*referencetemplates.AssetRef{&portraitRef, nil},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{webPortraitURL, subjectURL}, out["image_urls"])
	assert.Equal(t, []string{webPortraitURL, subjectURL}, metadata["subject_images"])
	assert.Equal(t, []*referencetemplates.AssetRef{&portraitRef, nil}, metadata["subject_pins"])
	webTask, err := buildInfluencerGenerationTask(41, "default", "/pg/images/edits", ActionInfluencerSheet, out, metadata, "")
	require.NoError(t, err)
	webQueue := webTask.PrivateData.GenerationQueue
	require.NotNil(t, webQueue)
	webDispatch, _ := gin.CreateTestContext(httptest.NewRecorder())
	webDispatch.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(webQueue.Body))
	assert.True(t, prepareInfluencerStylingDispatch(t.Context(), webDispatch, webTask, webQueue))

	_, _, code, err := buildInfluencerStyling(t.Context(), 41, "gpt-image-2.6", "default", influencerStylingRequest{
		SubjectImages: []string{subjectURL, subjectURL},
		SubjectPins:   []*referencetemplates.AssetRef{&portraitRef},
	})
	require.Error(t, err)
	assert.Equal(t, "invalid_request", code)
	_, _, code, err = buildInfluencerStyling(t.Context(), 41, "gpt-image-2.6", "default", influencerStylingRequest{
		SubjectImages: []string{subjectURL},
		SubjectPins:   []*referencetemplates.AssetRef{&coatRef},
	})
	require.Error(t, err)
	assert.Equal(t, "invalid_reference_image", code)

	hairPayload := gin.H{
		"request_id": "app-hair-pin-1", "surface": "app", "model": "gpt-image-2.6", "subject_images": []string{subjectURL},
		"references": []influencerStylingRefInput{{Slot: "hair", TemplateID: hairRef.AssetID, Revision: hairRef.Revision, Variant: hairRef.Variant}},
	}
	rec, hairResp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", hairPayload)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var hairSaved model.Task
	require.NoError(t, model.DB.Where("task_id = ?", hairResp["data"].(map[string]any)["task_id"]).First(&hairSaved).Error)
	require.NotNil(t, hairSaved.PrivateData.GenerationQueue)
	var hairBody map[string]any
	require.NoError(t, common.Unmarshal(hairSaved.PrivateData.GenerationQueue.Body, &hairBody))
	assert.Equal(t, []any{subjectURL, appHairURL}, hairBody["image_urls"])
	assert.Contains(t, hairBody["prompt"], "apply the hairstyle shape, length, and texture")

	hairPayload["request_id"] = "cli-hair-pin-1"
	hairPayload["surface"] = "cli"
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", hairPayload)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "invalid_reference_image")

	hairPayload["request_id"] = "app-hair-raw-1"
	hairPayload["surface"] = "app"
	hairPayload["references"] = []influencerStylingRefInput{{Slot: "hair", URL: appHairURL}}
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", hairPayload)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "invalid_reference_image")

	// App-only portrait pins must NOT leak into web subject_pins fallback.
	_, _, code, err = buildInfluencerStyling(t.Context(), 41, "gpt-image-2.6", "default", influencerStylingRequest{
		SubjectImages: []string{subjectURL},
		SubjectPins:   []*referencetemplates.AssetRef{&appPortraitRef},
	})
	require.Error(t, err)
	assert.Equal(t, "invalid_reference_image", code)

	// Web styling resolves pinned curated app cloud assets via fallback.
	webPinPayload := gin.H{
		"request_id": "web-coat-pin-1", "surface": "web", "model": "gpt-image-2.6", "subject_images": []string{subjectURL},
		"references": []influencerStylingRefInput{{Slot: coatRef.Usage, TemplateID: coatRef.AssetID, Revision: coatRef.Revision, Variant: coatRef.Variant}},
	}
	rec, webPinResp := influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", webPinPayload)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var webPinSaved model.Task
	require.NoError(t, model.DB.Where("task_id = ?", webPinResp["data"].(map[string]any)["task_id"]).First(&webPinSaved).Error)
	require.NotNil(t, webPinSaved.PrivateData.GenerationQueue)
	var webPinBody map[string]any
	require.NoError(t, common.Unmarshal(webPinSaved.PrivateData.GenerationQueue.Body, &webPinBody))
	assert.Equal(t, []any{subjectURL, appCoatURL}, webPinBody["image_urls"])
	webPinDispatch, _ := gin.CreateTestContext(httptest.NewRecorder())
	webPinDispatch.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(webPinSaved.PrivateData.GenerationQueue.Body))
	assert.True(t, prepareInfluencerStylingDispatch(t.Context(), webPinDispatch, &webPinSaved, webPinSaved.PrivateData.GenerationQueue))

	webBadPin := gin.H{
		"request_id": "web-bad-pin-1", "surface": "web", "model": "gpt-image-2.6", "subject_images": []string{subjectURL},
		"references": []influencerStylingRefInput{{Slot: coatRef.Usage, TemplateID: "nonexistent-asset", Revision: "r1", Variant: "back"}},
	}
	rec, _ = influencerCLIAPIRequest(t, engine, http.MethodPost, "/styling", webBadPin)
	assert.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	assert.Contains(t, rec.Body.String(), "invalid_reference_image")

	_, err = driver.Upload(t.Context(), "asset-catalog/v1/revocations.json", []byte(`{"schema":1,"revoked":["mobile-coat"]}`), "application/json")
	require.NoError(t, err)
	referencetemplates.ResetCache()
	saved.Status = model.TaskStatusClaimed
	require.NoError(t, saved.Update())
	assert.False(t, prepareInfluencerStylingDispatch(t.Context(), dispatch, &saved, queue))
	require.NoError(t, model.DB.Where("task_id = ?", saved.TaskID).First(&saved).Error)
	assert.Equal(t, model.TaskStatus(model.TaskStatusFailure), saved.Status)
}

func TestInfluencerStylingValidationAndBuild(t *testing.T) {
	db := setupInfluencerRoutingTest(t)
	require.NoError(t, db.AutoMigrate(&model.File{}))
	oldClient := influencerReferenceHTTPClient
	fetch := system_setting.GetFetchSetting()
	oldFetch := *fetch
	fetch.EnableSSRFProtection = false
	t.Cleanup(func() {
		influencerReferenceHTTPClient = oldClient
		*fetch = oldFetch
	})

	pngBytes := testMinimalPNGBytes(t)
	influencerReferenceHTTPClient = &http.Client{Transport: influencerImageTransport{data: pngBytes}}

	out, meta, _, err := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: []string{"https://8.8.8.8/me.png"},
		References: []influencerStylingRefInput{
			{Slot: "pose", URL: "/api/reference-templates/pose-stand-front/asset/depth"},
			{Slot: "costume", URL: "/api/reference-templates/costume-new-chinese/asset/back"},
		},
		Selection: influencer.Selection{
			"body_type": {"keep_original"},
			"makeup":    {"fresh_daily"},
		},
		Framing:     "full_body",
		AspectRatio: "3:4",
		UserPrompt:  "Crisp architectural shadow line.",
	})
	require.NoError(t, err)
	assert.Equal(t, "gpt-image-2.6", out["model"])
	assert.Equal(t, 1, out["n"])
	assert.Equal(t, "1k", out["resolution"])
	assert.Equal(t, "flare", out["version"])
	assert.Equal(t, "3:4", out["size"])
	assert.Equal(t, influencer.IdentityViewModePortrait, meta["view_mode"])

	// Multi-view mode auto-resolves default ratio, preserves 1K resolution, and omits framing.
	mvOut, mvMeta, _, mvErr := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: []string{"https://8.8.8.8/me.png"},
		ViewMode:      influencer.IdentityViewModeTurnaround3,
	})
	require.NoError(t, mvErr)
	assert.Equal(t, "1k", mvOut["resolution"])
	assert.Equal(t, "16:9", mvOut["size"])
	assert.Contains(t, mvOut["prompt"], "3-view full-body turnaround sheet")
	assert.Equal(t, influencer.IdentityViewModeTurnaround3, mvMeta["view_mode"])
	assert.NotContains(t, mvMeta, "framing")

	// Rejects invalid view_mode and incompatible aspect_ratio for a fixed-ratio view mode.
	_, _, _, badVMErr := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: []string{"https://8.8.8.8/me.png"},
		ViewMode:      "panoramic",
	})
	assert.Error(t, badVMErr)

	_, _, _, badRatioVMErr := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: []string{"https://8.8.8.8/me.png"},
		ViewMode:      influencer.IdentityViewModeTurnaround3,
		AspectRatio:   "3:4",
	})
	assert.Error(t, badRatioVMErr)

	// New fixed-ratio character card layouts auto-resolve 3:2 / 4:3 / 16:9 and emit HEADLESS anchors.
	for _, tc := range []struct {
		mode      string
		wantRatio string
		wantPart  string
	}{
		{influencer.IdentityViewModeMultiView6, "3:2", "3:2 6-panel character reference sheet"},
		{influencer.IdentityViewModeOutfitSheet, "3:2", "3:2 outfit reference sheet"},
		{influencer.IdentityViewModeGreyStudio4, "3:2", "3:2 4-panel studio casting sheet"},
		{influencer.IdentityViewModeWhiteGrid6, "16:9", "16:9 6-panel vertical character sheet"},
		{influencer.IdentityViewModeClassicSheet, "4:3", "4:3 classic 3-column character sheet"},
	} {
		cardOut, cardMeta, _, cardErr := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
			Model:         "gpt-image-2.6",
			Group:         "default",
			SubjectImages: []string{"https://8.8.8.8/me.png"},
			ViewMode:      tc.mode,
		})
		require.NoError(t, cardErr, tc.mode)
		assert.Equal(t, tc.wantRatio, cardOut["size"], tc.mode)
		assert.Equal(t, tc.mode, cardMeta["view_mode"], tc.mode)
		assert.Contains(t, cardOut["prompt"], tc.wantPart, tc.mode)
		assert.Contains(t, cardOut["prompt"], "HEADLESS", tc.mode)
	}
	_, _, _, badNewRatioErr := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: []string{"https://8.8.8.8/me.png"},
		ViewMode:      influencer.IdentityViewModeClassicSheet,
		AspectRatio:   "3:2",
	})
	assert.Error(t, badNewRatioErr)
	assert.Equal(t, []string{
		"https://8.8.8.8/me.png",
		referencetemplates.TemplateSentinelURL("pose-stand-front", "depth"),
		referencetemplates.TemplateSentinelURL("costume-new-chinese", "back"),
	}, out["image_urls"])
	assert.Equal(t, influencerTaskKindStyling, meta["kind"])
	assert.Contains(t, out["prompt"], "depth map")

	// A pinned catalog pose reference populates its semantic catalog title into the prompt.
	directory, err := referencetemplates.CurrentCatalog(t.Context())
	require.NoError(t, err)
	poseTpl, poseFound := directory.Find("pose-stand-front")
	require.True(t, poseFound)
	poseBody, _, _, err := buildInfluencerStyling(t.Context(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		SubjectImages: []string{"https://8.8.8.8/me.png"},
		References:    []influencerStylingRefInput{{Slot: "pose", TemplateID: poseTpl.ID, Revision: poseTpl.Revision, Variant: "depth"}},
	})
	require.NoError(t, err)
	assert.Contains(t, poseBody["prompt"], "(depth map, Front standing)")
	coat, found := directory.Find("costume-new-chinese")
	require.True(t, found)
	assert.NotContains(t, coat.Usages, "download")
	pinned := influencerStylingRequest{
		SubjectImages: []string{"https://8.8.8.8/me.png"},
		References:    []influencerStylingRefInput{{Slot: "costume", TemplateID: coat.ID, Revision: coat.Revision, Variant: "back"}},
	}
	body, pinnedMeta, _, err := buildInfluencerStyling(t.Context(), 7, "gpt-image-2.6", "default", pinned)
	require.NoError(t, err)
	assert.Equal(t, []string{"https://8.8.8.8/me.png", referencetemplates.TemplateSentinelURL(coat.ID, "back")}, body["image_urls"])
	assert.Contains(t, body["prompt"], "Outfit: apply the outfit, tailoring, neckline, and garment details from Reference image 2")
	refs := pinnedMeta["references"].([]influencerStylingMetaRef)
	require.Len(t, refs, 1)
	assert.Equal(t, coat.Revision, refs[0].Revision)
	assert.Equal(t, "back", refs[0].Variant)
	for _, invalid := range []influencerStylingRefInput{
		{Slot: "costume", TemplateID: coat.ID, Revision: coat.Revision, Variant: "back", URL: referencetemplates.TemplateAssetPath(coat.ID, "front")},
		{Slot: "costume", TemplateID: coat.ID, Revision: "missing", Variant: "back"},
		{Slot: "scene", TemplateID: coat.ID, Revision: coat.Revision, Variant: "back"},
	} {
		pinned.References[0] = invalid
		_, _, code, err := buildInfluencerStyling(t.Context(), 7, "gpt-image-2.6", "default", pinned)
		require.Error(t, err)
		assert.Equal(t, "invalid_reference_image", code)
	}

	cdnCostumeURL := "https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C115_front.webp"
	cdnFurnitureURL := "https://files.omnimux.ai/reference-templates/shisei/v1/furniture/grey/w900/furniture_F024_front.webp"
	cdnAnimalURL := "https://files.omnimux.ai/reference-templates/shisei/v1/animal/plain/w900/animal_A004_front.webp"
	outCDN, metaCDN, _, err := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: []string{"https://8.8.8.8/me.png"},
		References: []influencerStylingRefInput{
			{Slot: "costume", URL: cdnCostumeURL},
			{Slot: "pose", URL: "https://files.omnimux.ai/reference-templates/shisei/v1/line/w900/std_P001_front.webp"},
			{Slot: "furniture", URL: cdnFurnitureURL},
			{Slot: "animal", URL: cdnAnimalURL},
		},
		Framing:     "full_body",
		AspectRatio: "3:4",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{
		"https://8.8.8.8/me.png",
		cdnCostumeURL,
		"https://files.omnimux.ai/reference-templates/shisei/v1/line/w900/std_P001_front.webp",
		cdnFurnitureURL,
		cdnAnimalURL,
	}, outCDN["image_urls"])
	assert.Contains(t, outCDN["prompt"], "line drawing")
	assert.Contains(t, outCDN["prompt"], "Furniture: include the piece")
	assert.Contains(t, outCDN["prompt"], "Animal: include the animal")
	assert.Len(t, metaCDN["references"], 4)

	outNB, _, _, err := buildInfluencerStyling(context.Background(), 7, "nano-banana-3", "default", influencerStylingRequest{
		Model:         "nano-banana-3",
		Group:         "default",
		SubjectImages: []string{"/api/reference-templates/portrait-short-natural/asset/default"},
		Framing:       "half_body",
		AspectRatio:   "9:16",
	})
	require.NoError(t, err)
	assert.Equal(t, "1K", outNB["resolution"])
	assert.Equal(t, "9:16", outNB["aspect_ratio"])
	assert.Equal(t, 1, outNB["n"])

	assert.True(t, validStylingModel("nano-banana-2-lite"))
	assert.False(t, validStylingModel("nano-banana-2-1"))
	outNBLite, _, _, err := buildInfluencerStyling(context.Background(), 7, "nano-banana-2-lite", "default", influencerStylingRequest{
		Model:         "nano-banana-2-lite",
		Group:         "default",
		SubjectImages: []string{"/api/reference-templates/portrait-short-natural/asset/default"},
		Framing:       "half_body",
		AspectRatio:   "3:4",
	})
	require.NoError(t, err)
	assert.Equal(t, "nano-banana-2-lite", outNBLite["model"])
	assert.Equal(t, "3:4", outNBLite["aspect_ratio"])
	assert.Equal(t, 1, outNBLite["n"])
	assert.NotContains(t, outNBLite, "resolution")

	tenSubjects := make([]string, 10)
	for i := range tenSubjects {
		tenSubjects[i] = "/api/reference-templates/portrait-short-natural/asset/default"
	}
	elevenSubjects := append(slices.Clone(tenSubjects), "/api/reference-templates/portrait-short-natural/asset/default")

	outTen, _, _, err := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: tenSubjects,
	})
	require.NoError(t, err)
	assert.Len(t, outTen["image_urls"], 10)
	assert.Contains(t, outTen["prompt"], "Reference images 1 to 10")

	outNB3ExactCap, _, _, err := buildInfluencerStyling(context.Background(), 7, "nano-banana-3", "default", influencerStylingRequest{
		Model:         "nano-banana-3",
		Group:         "default",
		SubjectImages: tenSubjects,
		References: []influencerStylingRefInput{
			{Slot: "costume", URL: "/api/reference-templates/costume-smart-trench/asset/default"},
			{Slot: "pose", URL: "/api/reference-templates/pose-stand-front/asset/mannequin"},
			{Slot: "scene", URL: "/api/reference-templates/scene-sunlit-studio/asset/default"},
			{Slot: "style", URL: "/api/reference-templates/style-film-35mm/asset/default"},
		},
	})
	require.NoError(t, err)
	assert.Len(t, outNB3ExactCap["image_urls"], 14)

	outGPTExactCap, _, _, err := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: tenSubjects,
		References: []influencerStylingRefInput{
			{Slot: "costume", URL: "/api/reference-templates/costume-smart-trench/asset/default"},
			{Slot: "pose", URL: "/api/reference-templates/pose-stand-front/asset/mannequin"},
			{Slot: "scene", URL: "/api/reference-templates/scene-sunlit-studio/asset/default"},
			{Slot: "style", URL: "/api/reference-templates/style-film-35mm/asset/default"},
			{Slot: "accessory", URL: "/api/reference-templates/accessory-metal-sunglasses/asset/default"},
			{Slot: "furniture", URL: cdnFurnitureURL},
		},
	})
	require.NoError(t, err)
	assert.Len(t, outGPTExactCap["image_urls"], 16)

	nineStyleRefs := make([]influencerStylingRefInput, 9)
	for i := range nineStyleRefs {
		nineStyleRefs[i] = influencerStylingRefInput{Slot: "style", URL: "/api/reference-templates/style-film-35mm/asset/default"}
	}
	tenStyleRefs := append(slices.Clone(nineStyleRefs), influencerStylingRefInput{Slot: "style", URL: "/api/reference-templates/style-film-35mm/asset/default"})
	sevenStyleRefs := slices.Clone(nineStyleRefs[:7])

	outRetouchOnePlusNine, _, _, err := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Mode:          influencer.StylingPromptModeRetouch,
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: tenSubjects[:1],
		References:    nineStyleRefs,
	})
	require.NoError(t, err)
	assert.Len(t, outRetouchOnePlusNine["image_urls"], 10)
	assert.Equal(t, "Edit Reference image 1 using the attached reference images as visual guidance.", outRetouchOnePlusNine["prompt"])

	outRetouchThreePlusSeven, _, _, err := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Mode:          influencer.StylingPromptModeRetouch,
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: tenSubjects[:3],
		References:    sevenStyleRefs,
	})
	require.NoError(t, err)
	assert.Len(t, outRetouchThreePlusSeven["image_urls"], 10)
	assert.Equal(t, "Edit Reference images 1 to 3 using the attached reference images as visual guidance.", outRetouchThreePlusSeven["prompt"])

	outRetouchSingleRef, _, _, err := buildInfluencerStyling(context.Background(), 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Mode:          influencer.StylingPromptModeRetouch,
		Model:         "gpt-image-2.6",
		Group:         "default",
		SubjectImages: tenSubjects[:1],
		References:    nineStyleRefs[:1],
	})
	require.NoError(t, err)
	assert.Len(t, outRetouchSingleRef["image_urls"], 2)
	assert.Equal(t, "Edit Reference image 1 using the attached reference image as visual guidance.", outRetouchSingleRef["prompt"])

	cases := []struct {
		name    string
		req     influencerStylingRequest
		mod     string
		wantErr string
	}{
		{"retouch rejects 10 references", influencerStylingRequest{
			Mode:          influencer.StylingPromptModeRetouch,
			Model:         "gpt-image-2.6",
			SubjectImages: tenSubjects[:1],
			References:    tenStyleRefs,
		}, "gpt-image-2.6", "too many retouch reference images"},
		{"retouch rejects total images above 10", influencerStylingRequest{
			Mode:          influencer.StylingPromptModeRetouch,
			Model:         "gpt-image-2.6",
			SubjectImages: tenSubjects[:4],
			References:    sevenStyleRefs,
		}, "gpt-image-2.6", "retouch mode supports at most 10 total images"},
		{"missing subjects", influencerStylingRequest{Model: "gpt-image-2.6"}, "gpt-image-2.6", "subject_images requires 1 to 10 reference images"},
		{"eleven subjects", influencerStylingRequest{Model: "gpt-image-2.6", SubjectImages: elevenSubjects}, "gpt-image-2.6", "subject_images requires 1 to 10 reference images"},
		{"nano-banana-3 total images exceed model cap", influencerStylingRequest{
			Model:         "nano-banana-3",
			SubjectImages: tenSubjects,
			References: []influencerStylingRefInput{
				{Slot: "costume", URL: "/api/reference-templates/costume-smart-trench/asset/default"},
				{Slot: "pose", URL: "/api/reference-templates/pose-stand-front/asset/mannequin"},
				{Slot: "scene", URL: "/api/reference-templates/scene-sunlit-studio/asset/default"},
				{Slot: "style", URL: "/api/reference-templates/style-film-35mm/asset/default"},
				{Slot: "lighting", URL: "/api/reference-templates/style-film-35mm/asset/default"},
				{Slot: "accessory", URL: "/api/reference-templates/accessory-metal-sunglasses/asset/default"},
			},
		}, "nano-banana-3", "total styling images exceeds 14 for nano-banana-3"},
		{"gpt-image-2.6 total images exceed model cap", influencerStylingRequest{
			Model:         "gpt-image-2.6",
			SubjectImages: tenSubjects,
			References: []influencerStylingRefInput{
				{Slot: "costume", URL: "/api/reference-templates/costume-smart-trench/asset/default"},
				{Slot: "pose", URL: "/api/reference-templates/pose-stand-front/asset/mannequin"},
				{Slot: "scene", URL: "/api/reference-templates/scene-sunlit-studio/asset/default"},
				{Slot: "style", URL: "/api/reference-templates/style-film-35mm/asset/default"},
				{Slot: "lighting", URL: "/api/reference-templates/style-film-35mm/asset/default"},
				{Slot: "accessory", URL: "/api/reference-templates/accessory-metal-sunglasses/asset/default"},
				{Slot: "furniture", URL: cdnFurnitureURL},
				{Slot: "animal", URL: cdnAnimalURL},
			},
		}, "gpt-image-2.6", "total styling images exceeds 16 for gpt-image-2.6"},
		{"duplicate slot", influencerStylingRequest{
			Model:         "gpt-image-2.6",
			SubjectImages: []string{"/api/reference-templates/portrait-short-natural/asset/default"},
			References: []influencerStylingRefInput{
				{Slot: "pose", URL: "/api/reference-templates/pose-stand-front/asset/mannequin"},
				{Slot: "pose", URL: "/api/reference-templates/pose-sit-relaxed/asset/mannequin"},
			},
		}, "gpt-image-2.6", ""},
		{"missing template", influencerStylingRequest{
			Model:         "gpt-image-2.6",
			SubjectImages: []string{"/api/reference-templates/portrait-short-natural/asset/default"},
			References: []influencerStylingRefInput{
				{Slot: "pose", URL: "/api/reference-templates/does-not-exist/asset/mannequin"},
			},
		}, "gpt-image-2.6", ""},
		{"unsupported slot", influencerStylingRequest{
			Model:         "gpt-image-2.6",
			SubjectImages: []string{"/api/reference-templates/portrait-short-natural/asset/default"},
			References: []influencerStylingRefInput{
				{Slot: "vehicle", URL: "/api/reference-templates/pose-stand-front/asset/mannequin"},
			},
		}, "gpt-image-2.6", ""},
		{"too many references", influencerStylingRequest{
			Model:         "gpt-image-2.6",
			SubjectImages: []string{"/api/reference-templates/portrait-short-natural/asset/default"},
			References: []influencerStylingRefInput{
				{Slot: "costume", URL: "/api/reference-templates/costume-smart-trench/asset/default"},
				{Slot: "pose", URL: "/api/reference-templates/pose-stand-front/asset/mannequin"},
				{Slot: "scene", URL: "/api/reference-templates/scene-sunlit-studio/asset/default"},
				{Slot: "style", URL: "/api/reference-templates/style-film-35mm/asset/default"},
				{Slot: "lighting", URL: "/api/reference-templates/style-film-35mm/asset/default"},
				{Slot: "accessory", URL: "/api/reference-templates/accessory-metal-sunglasses/asset/default"},
				{Slot: "furniture", URL: cdnFurnitureURL},
				{Slot: "animal", URL: cdnAnimalURL},
				{Slot: "hair", URL: cdnAnimalURL},
				{Slot: "makeup", URL: cdnAnimalURL},
				{Slot: "portrait", URL: "/api/reference-templates/portrait-short-natural/asset/default"},
			},
		}, "gpt-image-2.6", "too many styling reference images"},
		{"prompt too long", influencerStylingRequest{
			Model:         "gpt-image-2.6",
			SubjectImages: []string{"/api/reference-templates/portrait-short-natural/asset/default"},
			UserPrompt:    strings.Repeat("a", maxStylingPromptRunes+1),
		}, "gpt-image-2.6", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, reqErr := buildInfluencerStyling(context.Background(), 7, tc.mod, "default", tc.req)
			require.Error(t, reqErr)
			if tc.wantErr != "" {
				assert.Contains(t, reqErr.Error(), tc.wantErr)
			}
		})
	}

	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/pg/influencer/styling", strings.NewReader(`{"model":"gpt-image-2.5","group":"default","subject_images":["/api/reference-templates/portrait-short-natural/asset/default"]}`))
	c.Request.Header.Set("Content-Type", "application/json")
	PrepareInfluencerStyling(c)
	assert.True(t, c.IsAborted())
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestInfluencerStylingQueueDispatchTemplateExpansion(t *testing.T) {
	db := setupInfluencerRoutingTest(t)
	require.NoError(t, db.AutoMigrate(&model.File{}))
	oldClient := influencerReferenceHTTPClient
	fetch := system_setting.GetFetchSetting()
	oldFetch := *fetch
	fetch.EnableSSRFProtection = false
	t.Cleanup(func() {
		influencerReferenceHTTPClient = oldClient
		*fetch = oldFetch
	})
	influencerReferenceHTTPClient = &http.Client{Transport: influencerImageTransport{data: testMinimalPNGBytes(t)}}

	user := model.User{Username: "styling-dispatch", Group: "default", Status: common.UserStatusEnabled, Quota: 1000}
	require.NoError(t, db.Create(&user).Error)

	rawBody, err := common.Marshal(map[string]any{
		"model":  "gpt-image-2.6",
		"prompt": "editorial look",
		"image_urls": []string{
			"https://8.8.8.8/me.png",
			referencetemplates.TemplateSentinelURL("pose-stand-front", "depth"),
		},
		"n": 1,
	})
	require.NoError(t, err)
	metaJSON, err := common.Marshal(map[string]any{
		"kind":           influencerTaskKindStyling,
		"subject_images": []string{"https://8.8.8.8/me.png"},
	})
	require.NoError(t, err)

	task := model.Task{
		TaskID:     "task-styling-expand",
		UserId:     user.Id,
		Group:      "default",
		Action:     ActionInfluencerSheet,
		Status:     model.TaskStatusClaimed,
		Properties: model.Properties{Input: string(metaJSON), OriginModelName: "gpt-image-2.6"},
		PrivateData: model.TaskPrivateData{
			GenerationQueue: &model.GenerationQueueRequest{
				Path: "/pg/images/edits",
				Body: rawBody,
			},
		},
	}
	require.NoError(t, db.Create(&task).Error)

	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(rawBody))
	require.True(t, prepareInfluencerStylingDispatch(ctx, c, &task, task.PrivateData.GenerationQueue))

	rewrittenBytes, err := io.ReadAll(c.Request.Body)
	require.NoError(t, err)
	var expanded map[string]any
	require.NoError(t, common.Unmarshal(rewrittenBytes, &expanded))
	urls := expanded["image_urls"].([]any)
	require.Len(t, urls, 2)
	assert.Equal(t, "https://8.8.8.8/me.png", urls[0])
	assert.True(t, strings.HasPrefix(urls[1].(string), "data:image/webp;base64,"))

	brokenBody, err := common.Marshal(map[string]any{
		"model":      "gpt-image-2.6",
		"prompt":     "broken",
		"image_urls": []string{referencetemplates.TemplateSentinelURL("missing-template", "depth")},
	})
	require.NoError(t, err)
	brokenTask := model.Task{
		TaskID:      "task-styling-broken",
		UserId:      user.Id,
		Group:       "default",
		Action:      ActionInfluencerSheet,
		Status:      model.TaskStatusClaimed,
		Properties:  model.Properties{Input: string(metaJSON), OriginModelName: "gpt-image-2.6"},
		PrivateData: model.TaskPrivateData{GenerationQueue: &model.GenerationQueueRequest{Path: "/pg/images/edits", Body: brokenBody}},
	}
	require.NoError(t, db.Create(&brokenTask).Error)
	cBroken, _ := gin.CreateTestContext(httptest.NewRecorder())
	cBroken.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(brokenBody))
	assert.False(t, prepareInfluencerStylingDispatch(ctx, cBroken, &brokenTask, brokenTask.PrivateData.GenerationQueue))
}

func TestInfluencerStylingIsolationFromMultiViewPresetAndCLI(t *testing.T) {
	metaJSON, err := common.Marshal(map[string]any{
		"kind":           influencerTaskKindStyling,
		"subject_images": []string{"https://8.8.8.8/me.png"},
	})
	require.NoError(t, err)

	task := &model.Task{
		TaskID:     "task-styling-cli",
		Action:     ActionInfluencerSheet,
		Status:     model.TaskStatusSuccess,
		Properties: model.Properties{Input: string(metaJSON)},
	}
	assert.Equal(t, "styling", influencerCLITaskKind(task))
	assert.False(t, influencerCLIOriginalCharacter(task))

	parsed, ok := parseInfluencerTaskMeta(string(metaJSON))
	require.True(t, ok)
	assert.Equal(t, influencerTaskKindStyling, parsed.Kind)
}

func TestAssetCatalogHTTPAndLegacyReferences(t *testing.T) {
	t.Setenv("ASSET_CATALOG_ENABLED", "false")
	t.Setenv("REFERENCE_TEMPLATES_DIR", "")
	t.Setenv("REFERENCE_TEMPLATES_DISABLE_SHISEI", "false")
	referencetemplates.ResetCache()
	t.Cleanup(referencetemplates.ResetCache)
	engine := gin.New()
	engine.GET("/catalog", GetAssetCatalog)
	engine.GET("/collections", GetAssetCollections)
	engine.GET("/items", GetAssetItems)
	engine.GET("/items/:id", GetAssetItem)
	engine.GET("/snapshot", GetAssetSnapshot)
	engine.POST("/resolve", ResolveAssets)
	request := func(target, tag, body string) *httptest.ResponseRecorder {
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("If-None-Match", tag)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}
	// Older seed packs have no explicit language assignment.
	app := request("/items?surface=app", "", "")
	require.Equal(t, 200, app.Code)
	var empty struct {
		Data referencetemplates.AssetPage `json:"data"`
	}
	require.NoError(t, common.Unmarshal(app.Body.Bytes(), &empty))
	require.Zero(t, empty.Data.Total)
	assert.Empty(t, empty.Data.Items)
	assert.Equal(t, 404, request("/items/costume-new-chinese?surface=app&market=cn", "", "").Code)
	assert.Equal(t, 400, request("/items?surface=app&market=non-cn", "", "").Code)
	assert.Equal(t, 400, request("/items?market=other", "", "").Code)
	assert.Equal(t, 400, request("/items?surface=app&market=cn&market=non-cn", "", "").Code)
	list := request("/items?surface=web&usage=costume&media_type=image&facet.gender=female", "", "")
	require.Equal(t, 200, list.Code)
	var page struct {
		Data referencetemplates.AssetPage `json:"data"`
	}
	require.NoError(t, common.Unmarshal(list.Body.Bytes(), &page))
	assert.Len(t, page.Data.Items, 24)
	assert.True(t, page.Data.HasMore)
	for _, item := range page.Data.Items {
		assert.Equal(t, "female", item.Facets["gender"])
		assert.Contains(t, item.Usages, "costume")
	}
	require.NotEmpty(t, page.Data.Version)
	etag := list.Header().Get("ETag")
	require.NotEmpty(t, etag)
	assert.Equal(t, 304, request("/items?surface=web&usage=costume&media_type=image&facet.gender=female", etag, "").Code)
	assert.Equal(t, 200, request("/items?surface=web&usage=costume&media_type=image&facet.gender=female&page=2&version="+page.Data.Version, etag, "").Code)
	assert.Equal(t, 409, request("/items?version=stale", etag, "").Code)
	assert.Equal(t, 400, request("/items?page_size=61", "", "").Code)
	t.Run("shuffle only changes browse order across the entire result", func(t *testing.T) {
		const target = "/items?surface=web&usage=costume&media_type=image&facet.gender=female"
		for _, value := range []string{"", "a&shuffle_seed=b", "%20", "a%2Fb", strings.Repeat("s", 65), "%ZZ", "a;b", "a&shuffle_seed=%ZZ"} {
			assert.Equal(t, 400, request(target+"&shuffle_seed="+value, "*", "").Code, value)
		}
		const seed = "&shuffle_seed=Open_1-a"
		// Before shuffle support, the same URI returned catalog order.
		oldHash := sha256.Sum256([]byte("market-v1\x00" + page.Data.Version + "\x00" + target + seed))
		first := request(target+seed, fmt.Sprintf(`W/"%x"`, oldHash[:16]), "")
		require.Equal(t, 200, first.Code)
		firstTag := first.Header().Get("ETag")
		require.NotEmpty(t, firstTag)
		assert.Equal(t, 304, request(target+seed, firstTag, "").Code)
		assert.Equal(t, 409, request(target+seed+"&version=old", firstTag, "").Code)

		ids := func(query string, size int) []string {
			t.Helper()
			var result []string
			for p := 1; p <= (page.Data.Total+size-1)/size; p++ {
				url := fmt.Sprintf("%s%s&page=%d&page_size=%d&version=%s", target, query, p, size, page.Data.Version)
				rec := request(url, firstTag, "")
				require.Equal(t, 200, rec.Code)
				var response struct {
					Data referencetemplates.AssetPage `json:"data"`
				}
				require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
				require.Equal(t, page.Data.Total, response.Data.Total)
				for _, item := range response.Data.Items {
					result = append(result, item.ID)
				}
				require.Equal(t, len(result) < page.Data.Total, response.Data.HasMore)
			}
			require.Len(t, result, page.Data.Total)
			return result
		}
		original := ids("", 60)
		shuffled := ids(seed, 24)
		assert.ElementsMatch(t, original, shuffled)
		assert.NotElementsMatch(t, original[:24], shuffled[:24])
		assert.NotEqual(t, shuffled, ids("&shuffle_seed=Open_2", 60))
		assert.Equal(t, shuffled, ids(seed, 60))
		assert.Equal(t, original, ids(seed+"&q=female", 60))
		assert.Equal(t, original, ids("", 60))
	})
	assert.Equal(t, 400, request("/catalog?surface=unknown", "", "").Code)
	assert.Equal(t, 200, request("/catalog?surface=web", "", "").Code)
	assert.Equal(t, 400, request("/snapshot?surface=app", "", "").Code)
	assert.Equal(t, 200, request("/snapshot?surface=desktop", "", "").Code)
	assert.Equal(t, 200, request("/collections?surface=app", "", "").Code)
	assert.Equal(t, 404, request("/items/missing", "*", "").Code)
	detail := request("/items/costume-new-chinese?surface=web", "", "")
	require.Equal(t, 200, detail.Code)
	var result struct {
		Data struct {
			Item referencetemplates.Asset `json:"item"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(detail.Body.Bytes(), &result))
	coat := result.Data.Item
	refs := []referencetemplates.AssetRef{
		{AssetID: coat.ID, Revision: coat.Revision, Usage: "costume", Variant: "back"},
		{AssetID: coat.ID, Revision: coat.Revision, Usage: "costume", Variant: "front"},
	}
	body, err := common.Marshal(gin.H{"items": refs, "surface": "app"})
	require.NoError(t, err)
	assert.Equal(t, 404, request("/resolve", "", string(body)).Code)
	body, err = common.Marshal(gin.H{"items": refs, "surface": "web"})
	require.NoError(t, err)
	assert.Equal(t, 400, request("/resolve?surface=app", "", string(body)).Code)
	resolved := request("/resolve", "", string(body))
	require.Equal(t, 200, resolved.Code)
	assert.Equal(t, "no-store", resolved.Header().Get("Cache-Control"))
	var response struct {
		Data struct {
			Items []referencetemplates.ResolvedAsset `json:"items"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(resolved.Body.Bytes(), &response))
	require.Len(t, response.Data.Items, 2)
	assert.Equal(t, referencetemplates.TemplateAssetPath(coat.ID, "back"), response.Data.Items[0].URL)
	assert.Equal(t, referencetemplates.TemplateAssetPath(coat.ID, "front"), response.Data.Items[1].URL)
	failed := request("/resolve", "", strings.Replace(string(body), `"front"`, `"missing"`, 1))
	assert.Equal(t, 404, failed.Code)
	assert.NotContains(t, failed.Body.String(), "/asset/back")
	assert.Equal(t, 400, request("/resolve", "", `{"items":[]}`).Code)
	assert.Equal(t, 400, request("/resolve", "", strings.Repeat(" ", 1<<16)+string(body)).Code)
}

func TestAssetCatalogHTTPWeightedAppCostumeBrowse(t *testing.T) {
	testStorage := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(testStorage)
	t.Cleanup(storage.ResetGlobalDriver)
	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	t.Setenv("ASSET_CATALOG_MEDIA_ORIGINS", "https://media.example")
	referencetemplates.ResetCache()
	t.Cleanup(referencetemplates.ResetCache)

	publishJSON := func(path string, obj any) string {
		t.Helper()
		data, err := common.Marshal(obj)
		require.NoError(t, err)
		digest := fmt.Sprintf("%x", sha256.Sum256(data))
		_, err = testStorage.Upload(t.Context(), "asset-catalog/v1/"+strings.ReplaceAll(path, "$hash", digest), data, "application/json")
		require.NoError(t, err)
		return digest
	}
	costume := func(id, subcategory, weight string) referencetemplates.Asset {
		return referencetemplates.Asset{
			TemplateView: referencetemplates.TemplateView{
				ID: id, Title: "Coat " + id, Slot: referencetemplates.SlotCostume, Safety: "sfw",
				Origin: "approved-import", DefaultVariant: "front",
				Facets: map[string]string{"app_browse_weight": weight, "gender": "female"},
				Variants: []referencetemplates.VariantView{{
					Key: "front", URL: "https://media.example/asset-catalog/v1/media/" + id + ".png",
					Width: 600, Height: 800, Format: "png", SHA256: strings.Repeat("a", 64),
				}},
			},
			Revision: "rev1", Market: referencetemplates.MarketCN, Category: "costume", SubCategory: subcategory,
			MediaType: "image", Usages: []string{"preview", "costume"}, Surfaces: []string{"app", "web"},
		}
	}
	nonCN := costume("coat-non-cn", "modern", "3")
	nonCN.Market = referencetemplates.MarketNonCN
	snapshot := referencetemplates.AssetCatalog{
		Schema: 1,
		Categories: []referencetemplates.Category{{ID: "costume", ZH: "服饰", EN: "Costume", SubCategories: []referencetemplates.Category{
			{ID: "modern", ZH: "现代日常", EN: "Modern"},
			{ID: "formal", ZH: "正装礼服", EN: "Formal"},
		}}},
		Items: []referencetemplates.Asset{
			costume("coat-standard-a", "modern", ""), costume("coat-standard-b", "modern", "9"),
			costume("coat-weighted-a", "modern", "3"), costume("coat-weighted-b", "modern", "3"),
			costume("coat-formal", "formal", "3"), nonCN,
		},
		Collections: []referencetemplates.Collection{{
			ID: "staff", Title: "Staff choices", Surfaces: []string{"app"},
			Items: []referencetemplates.CollectionItem{
				{AssetID: "coat-standard-b", Usage: "costume"},
				{AssetID: "coat-weighted-b", Usage: "costume"},
			},
		}},
	}
	version := publishJSON("releases/$hash.json", snapshot)
	publishJSON("revocations.json", map[string]any{"schema": 1, "revoked": []string{}, "sources": []string{}})
	publishJSON("active.json", map[string]any{"version": version, "history": []string{}})

	engine := gin.New()
	engine.GET("/api/assets/v1/items", GetAssetItems)
	engine.GET("/api/assets/v1/catalog", GetAssetCatalog)
	engine.GET("/api/reference-templates", GetReferenceTemplates)
	request := func(uri, tag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, uri, nil)
		req.Header.Set("If-None-Match", tag)
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}
	read := func(uri string) ([]string, referencetemplates.AssetPage) {
		t.Helper()
		res := request(uri, "")
		require.Equal(t, http.StatusOK, res.Code, res.Body.String())
		var body struct {
			Data referencetemplates.AssetPage
		}
		require.NoError(t, common.Unmarshal(res.Body.Bytes(), &body))
		require.Equal(t, version, body.Data.Version)
		ids := make([]string, 0, len(body.Data.Items))
		for _, asset := range body.Data.Items {
			ids = append(ids, asset.ID)
		}
		return ids, body.Data
	}
	const endpoint = "/api/assets/v1/items?usage=costume&media_type=image"
	app := endpoint + "&surface=app&market=cn"
	web := endpoint + "&surface=web&market=cn"
	for _, target := range []string{app, web} {
		_, listing := read(target)
		for _, slot := range listing.Slots {
			assert.False(t, slices.ContainsFunc(slot.Facets, func(group referencetemplates.FacetGroup) bool {
				return group.Key == "app_browse_weight"
			}))
		}
		_, search := read(target + "&q=3")
		assert.Empty(t, search.Items)
		_, facet := read(target + "&facet.app_browse_weight=3")
		assert.Empty(t, facet.Items)
	}
	modern := app + "&subcategory=modern"
	seed := "&shuffle_seed=browse-case-1&version=" + version
	original, _ := read(modern)
	require.Equal(t, []string{"coat-standard-a", "coat-standard-b", "coat-weighted-a", "coat-weighted-b"}, original)
	weighted, _ := read(modern + seed)
	all, _ := read(app + seed)
	assert.Equal(t, weighted, slices.DeleteFunc(all, func(id string) bool { return id == "coat-formal" }))
	first, firstPage := read(modern + seed + "&page_size=2")
	second, secondPage := read(modern + seed + "&page_size=2&page=2")
	assert.True(t, firstPage.HasMore)
	assert.False(t, secondPage.HasMore)
	assert.Equal(t, 4, secondPage.Total)
	assert.Equal(t, weighted, append(first, second...))
	assert.ElementsMatch(t, original, weighted)
	search, _ := read(modern + seed + "&q=coat")
	assert.Equal(t, original, search)
	curated, _ := read(app + seed + "&collection=staff")
	assert.Equal(t, []string{"coat-standard-b", "coat-weighted-b"}, curated)

	oldAssetTag := func(uri, cacheVersion string) string {
		sum := sha256.Sum256([]byte("market-v1\x00" + cacheVersion + "\x00" + uri))
		return fmt.Sprintf(`W/"%x"`, sum[:16])
	}
	cacheCases := []struct {
		uri     string
		version string
	}{
		{modern + seed, "shuffle-v1\x00" + version},
		{web + "&subcategory=modern" + seed, "shuffle-v1\x00" + version},
		{strings.Replace(modern, "usage=costume", "usage=preview", 1) + seed, "shuffle-v1\x00" + version},
		{web + "&q=3", version},
		{web + "&facet.app_browse_weight=3", version},
		{"/api/assets/v1/catalog?surface=web", version},
		{"/api/assets/v1/catalog?surface=app&market=cn", version},
	}
	for _, tc := range cacheCases {
		fresh := request(tc.uri, oldAssetTag(tc.uri, tc.version))
		assert.Equal(t, http.StatusOK, fresh.Code, tc.uri)
		require.NotEmpty(t, fresh.Header().Get("ETag"))
		assert.Equal(t, http.StatusNotModified, request(tc.uri, fresh.Header().Get("ETag")).Code, tc.uri)
	}
	const legacyURI = "/api/reference-templates?slot=costume&q=3"
	legacyList := request(legacyURI, "")
	require.Equal(t, http.StatusOK, legacyList.Code)
	var legacy struct {
		Data referencetemplates.CatalogView
	}
	require.NoError(t, common.Unmarshal(legacyList.Body.Bytes(), &legacy))
	assert.Empty(t, legacy.Data.Items)
	assert.Equal(t, version, legacy.Data.ETag)
	oldLegacyDigest := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s\x00%s\x00%s\x00%s\x00%d\x00%d", version, "costume", "", "", "3", legacy.Data.Page, legacy.Data.PageSize))
	assert.Equal(t, http.StatusOK, request(legacyURI, fmt.Sprintf(`"%s-%x"`, version, oldLegacyDigest[:4])).Code)
	assert.Equal(t, http.StatusNotModified, request(legacyURI, legacyList.Header().Get("ETag")).Code)

	// Two equally sized groups distinguish a 3:1 preference from uniform
	// shuffle and fixed pinning. The chosen seeds are stable across runs.
	const samples = 128
	var weightedFirst int
	leaders := make(map[string]bool)
	for i := range samples {
		ids, _ := read(fmt.Sprintf("%s&shuffle_seed=case-%d&page_size=1", modern, i))
		require.Len(t, ids, 1)
		leaders[ids[0]] = true
		if strings.HasPrefix(ids[0], "coat-weighted-") {
			weightedFirst++
		}
	}
	t.Logf("weighted first result in %d of %d seeded requests", weightedFirst, samples)
	assert.GreaterOrEqual(t, weightedFirst, 84)
	assert.LessOrEqual(t, weightedFirst, 108)
	assert.Len(t, leaders, 4)
}

func TestQueuedVideoAssetPreflight(t *testing.T) {
	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	storage.SetGlobalDriver(storage.NewLocalStorageDriver(t.TempDir()))
	t.Cleanup(storage.ResetGlobalDriver)
	referencetemplates.ResetCache()
	t.Cleanup(referencetemplates.ResetCache)
	for _, field := range []string{"images", "image_urls"} {
		input := map[string]any{field: []any{"https://user.example/photo.png"}}
		require.NoError(t, preflightInfluencerFrozenMedia(t.Context(), 1, input))
		input[field] = []string{"https://user.example/photo.png", "https://cdn.example/asset-catalog/v1/media/unavailable.webp"}
		require.Error(t, preflightInfluencerFrozenMedia(t.Context(), 1, input))
	}
}

func TestInfluencerStylingOrthogonalStyleAndLighting(t *testing.T) {
	ctx := t.Context()
	testStorage := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(testStorage)
	t.Cleanup(storage.ResetGlobalDriver)
	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	t.Setenv("ASSET_CATALOG_MEDIA_ORIGINS", "https://media.example")
	referencetemplates.ResetCache()
	t.Cleanup(referencetemplates.ResetCache)

	uploadJSON := func(path string, obj any) string {
		data, err := common.Marshal(obj)
		require.NoError(t, err)
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		_, err = testStorage.Upload(ctx, "asset-catalog/v1/"+strings.ReplaceAll(path, "$hash", hash), data, "application/json")
		require.NoError(t, err)
		return hash
	}
	artURL := "https://media.example/asset-catalog/v1/media/style-art-cel/front.png"
	lightURL := "https://media.example/asset-catalog/v1/media/shisei-light-l038/front.png"
	portraitURL := "https://media.example/asset-catalog/v1/media/portrait-short-natural/front.png"
	snapHash := uploadJSON("releases/$hash.json", map[string]any{
		"schema": 1,
		"categories": []map[string]any{
			{"id": "style", "zh": "风格", "en": "Style", "sub_categories": []map[string]any{{"id": "anime_illustration", "zh": "二次元", "en": "Anime"}}},
			{"id": "lighting", "zh": "灯光", "en": "Lighting", "sub_categories": []map[string]any{{"id": "portrait_light", "zh": "人像光", "en": "Portrait light"}}},
			{"id": "character", "zh": "角色", "en": "Character", "sub_categories": []map[string]any{{"id": "portrait", "zh": "人像", "en": "Portrait"}}},
		},
		"items": []map[string]any{
			{
				"id": "portrait-short-natural", "revision": "revport1", "slot": "portrait",
				"category": "character", "sub_category": "portrait",
				"title": "Natural Portrait", "market": "cn",
				"safety": "sfw", "origin": "approved-import", "media_type": "image",
				"usages": []string{"preview", "portrait"}, "surfaces": []string{"web", "app"},
				"default_variant": "front",
				"variants": []map[string]any{
					{"key": "front", "url": portraitURL, "width": 512, "height": 512, "format": "png", "sha256": strings.Repeat("c", 64)},
				},
			},
			{
				"id": "style-art-cel", "revision": "revart1", "slot": "style",
				"category": "style", "sub_category": "anime_illustration",
				"title": "Cel Anime", "description": "Japanese cel anime line art", "market": "cn",
				"facets": map[string]string{"style_kind": "art_style"},
				"safety": "sfw", "origin": "approved-import", "media_type": "image",
				"usages": []string{"preview", "style"}, "surfaces": []string{"web", "app"},
				"default_variant": "front",
				"variants": []map[string]any{
					{"key": "front", "url": artURL, "width": 512, "height": 512, "format": "png", "sha256": strings.Repeat("a", 64)},
				},
			},
			{
				"id": "shisei-light-l038", "revision": "revlight1", "slot": "lighting",
				"category": "lighting", "sub_category": "portrait_light",
				"title": "Rembrandt light", "market": "cn",
				"facets": map[string]string{"style_kind": "lighting"},
				"safety": "sfw", "origin": "approved-import", "media_type": "image",
				"usages": []string{"preview", "lighting", "style"}, "surfaces": []string{"web", "app"},
				"default_variant": "front",
				"variants": []map[string]any{
					{"key": "front", "url": lightURL, "width": 512, "height": 512, "format": "png", "sha256": strings.Repeat("b", 64)},
				},
			},
		},
	})
	uploadJSON("revocations.json", map[string]any{"schema": 1, "revoked": []string{}, "sources": []string{}})
	uploadJSON("active.json", map[string]any{"version": snapHash, "history": []string{}})

	// Orthogonal submission: prompt-only art style + visual lighting image.
	out, meta, code, err := buildInfluencerStyling(ctx, 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Model:         "gpt-image-2.6",
		SubjectImages: []string{portraitURL},
		References: []influencerStylingRefInput{
			{Slot: "style", TemplateID: "style-art-cel", Revision: "revart1", Variant: "front", Title: "Cel Anime"},
			{Slot: "lighting", TemplateID: "shisei-light-l038", Revision: "revlight1", Variant: "front", Title: "Rembrandt light"},
		},
	})
	require.NoError(t, err, "code=%s", code)
	urls := out["image_urls"].([]string)
	require.Len(t, urls, 2, "prompt-only art style must not occupy an image slot")
	assert.Equal(t, lightURL, urls[1])
	assert.Contains(t, out["prompt"].(string), "- Visual style: Japanese cel anime line art.")
	assert.Contains(t, out["prompt"].(string), "- Lighting: match the light direction")
	assert.Contains(t, out["prompt"].(string), "harmonize with the chosen visual style's rendering medium")

	metaRefs := meta["references"].([]influencerStylingMetaRef)
	require.Len(t, metaRefs, 2)
	assert.True(t, metaRefs[0].PromptOnly)
	assert.False(t, metaRefs[1].PromptOnly)

	// Queue dispatch skips prompt-only refs cleanly when validating image_urls length & pins.
	metaBytes, err := common.Marshal(meta)
	require.NoError(t, err)
	bodyBytes, err := common.Marshal(out)
	require.NoError(t, err)
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/pg/images/edits", nil)
	task := &model.Task{
		UserId:     7,
		Action:     ActionInfluencerSheet,
		Properties: model.Properties{Input: string(metaBytes)},
	}
	req := &model.GenerationQueueRequest{Body: bodyBytes}
	assert.True(t, prepareInfluencerStylingDispatch(ctx, c, task, req))

	// Legacy pin sending lighting item under slot "style" remains accepted and still compiles as lighting.
	legacyOut, legacyMeta, _, err := buildInfluencerStyling(ctx, 7, "gpt-image-2.6", "default", influencerStylingRequest{
		Model:         "gpt-image-2.6",
		SubjectImages: []string{portraitURL},
		References: []influencerStylingRefInput{
			{Slot: "style", TemplateID: "shisei-light-l038", Revision: "revlight1", Variant: "front"},
		},
	})
	require.NoError(t, err)
	assert.Len(t, legacyMeta["references"].([]influencerStylingMetaRef), 1)
	assert.Contains(t, legacyOut["prompt"].(string), "- Lighting: match the light direction")
	assert.Contains(t, legacyOut["prompt"].(string), "do not copy the mannequin, gray sphere, or studio backdrop.")
}

func TestGetInfluencerStylingQuickPicksEndpoint(t *testing.T) {
	ctx := t.Context()
	setupTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Task{}))
	testStorage := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(testStorage)
	t.Cleanup(storage.ResetGlobalDriver)
	referencetemplates.ResetCache()
	resetStylingQuickPicksCacheForTest()
	t.Cleanup(func() {
		referencetemplates.ResetCache()
		resetStylingQuickPicksCacheForTest()
	})
	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	t.Setenv("ASSET_CATALOG_MEDIA_ORIGINS", "https://files.example")

	uploadJSON := func(path string, obj any) string {
		data, err := common.Marshal(obj)
		require.NoError(t, err)
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		_, err = testStorage.Upload(ctx, "asset-catalog/v1/"+strings.ReplaceAll(path, "$hash", hash), data, "application/json")
		require.NoError(t, err)
		return hash
	}

	var items []map[string]any
	for _, slot := range referencetemplates.StylingQuickPickSlots {
		for i := range 9 {
			id := fmt.Sprintf("%s-item-%02d", slot, i)
			if slot == referencetemplates.SlotLighting && i == 0 {
				id = "shisei-light-l038"
			}
			usages := []string{"preview", string(slot)}
			facets := map[string]string{}
			desc := ""
			if slot == referencetemplates.SlotStyle {
				facets["style_kind"] = "art_style"
				desc = "editorial style description"
			}
			if slot == referencetemplates.SlotLighting {
				facets["style_kind"] = "lighting"
				usages = append(usages, "style")
			}
			items = append(items, map[string]any{
				"id": id, "revision": fmt.Sprintf("rev-%s", id), "slot": string(slot),
				"category": string(slot), "sub_category": fmt.Sprintf("sub-%d", i%3),
				"title": id, "market": "cn", "description": desc, "facets": facets,
				"safety": "sfw", "origin": "approved-import", "media_type": "image",
				"usages": usages, "surfaces": []string{"web", "app"},
				"default_variant": "front",
				"thumb_url":       fmt.Sprintf("https://files.example/thumbs/%s.webp", id),
				"variants": []map[string]any{
					{"key": "front", "url": fmt.Sprintf("https://files.example/media/%s.png", id), "width": 512, "height": 512, "format": "png", "sha256": strings.Repeat("c", 64)},
				},
			})
		}
	}

	categories := make([]map[string]any, 0, len(referencetemplates.StylingQuickPickSlots))
	for _, slot := range referencetemplates.StylingQuickPickSlots {
		categories = append(categories, map[string]any{
			"id": string(slot), "zh": string(slot), "en": string(slot),
			"sub_categories": []map[string]any{
				{"id": "sub-0", "zh": "s0", "en": "s0"},
				{"id": "sub-1", "zh": "s1", "en": "s1"},
				{"id": "sub-2", "zh": "s2", "en": "s2"},
			},
		})
	}
	snapHash := uploadJSON("releases/$hash.json", map[string]any{
		"schema": 1, "categories": categories, "items": items, "collections": []any{}, "presets": []any{},
	})
	uploadJSON("revocations.json", map[string]any{"schema": 1, "revoked": []string{}, "sources": []string{}})
	uploadJSON("active.json", map[string]any{"version": snapHash, "history": []string{}})

	now := time.Now().Unix()
	require.NoError(t, model.DB.Create(&model.Task{
		TaskID: "qp-u7-1", UserId: 7, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess,
		CreatedAt: now - 3600,
		Properties: model.Properties{
			Input: `{"kind":"styling","references":[{"slot":"scene","template_id":"scene-item-08","url":"https://files.example/media/scene-item-08.png"},{"slot":"style","template_id":"shisei-light-l038","url":"https://files.example/media/shisei-light-l038.png"}]}`,
		},
	}).Error)

	gin.SetMode(gin.TestMode)
	call := func(userID int, surface string) referencetemplates.StylingQuickPickSnapshot {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/influencer/styling/quick-picks?surface="+surface, nil)
		if userID > 0 {
			c.Set("id", userID)
		}
		GetInfluencerStylingQuickPicks(c)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var resp struct {
			Success bool                                        `json:"success"`
			Data    referencetemplates.StylingQuickPickSnapshot `json:"data"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		return resp.Data
	}

	userSnap := call(7, "web")
	assert.Equal(t, snapHash, userSnap.CatalogVersion)
	for _, slot := range referencetemplates.StylingQuickPickSlots {
		assert.Len(t, userSnap.Slots[string(slot)], 8, "slot %s must have 8 quick picks", slot)
	}
	assert.Equal(t, "scene-item-08", userSnap.Slots["scene"][0].ID)
	assert.Equal(t, "personal", userSnap.Slots["scene"][0].Source)
	assert.Equal(t, "shisei-light-l038", userSnap.Slots["lighting"][0].ID)
	assert.Equal(t, "personal", userSnap.Slots["lighting"][0].Source)

	guestSnap := call(0, "web")
	assert.NotEqual(t, "personal", guestSnap.Slots["scene"][0].Source)

	// Adding two distinct tasks refreshes user 7 cache; duplicate refs inside one retouch task count once.
	require.NoError(t, model.DB.Create(&model.Task{
		TaskID: "qp-u7-2a", UserId: 7, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess,
		CreatedAt: now - 60,
		Properties: model.Properties{
			Input: `{"kind":"styling","references":[{"slot":"scene","template_id":"scene-item-07","url":"https://files.example/media/scene-item-07.png"}]}`,
		},
	}).Error)
	require.NoError(t, model.DB.Create(&model.Task{
		TaskID: "qp-u7-2b", UserId: 7, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess,
		CreatedAt: now - 30,
		Properties: model.Properties{
			Input: `{"kind":"styling","references":[{"slot":"scene","template_id":"scene-item-07","url":"https://files.example/media/scene-item-07.png"}]}`,
		},
	}).Error)
	require.NoError(t, model.DB.Create(&model.Task{
		TaskID: "qp-u7-dup-retouch", UserId: 7, Action: ActionInfluencerSheet, Status: model.TaskStatusSuccess,
		CreatedAt: now - 10,
		Properties: model.Properties{
			Input: `{"kind":"styling","references":[{"slot":"scene","template_id":"scene-item-06","url":"https://files.example/media/scene-item-06.png"},{"slot":"scene","template_id":"scene-item-06","url":"https://files.example/media/scene-item-06.png"},{"slot":"scene","template_id":"scene-item-06","url":"https://files.example/media/scene-item-06.png"}]}`,
		},
	}).Error)
	invalidateUserStylingQuickPicks(7)
	refreshed := call(7, "web")
	assert.Equal(t, "scene-item-07", refreshed.Slots["scene"][0].ID)
}

func TestMakeupReferenceSlotAcceptedAndCompiled(t *testing.T) {
	_, allowed := stylingAllowedRefSlots["makeup"]
	assert.True(t, allowed)

	prompt := influencer.BuildStylingPrompt(influencer.StylingPromptInput{
		Mode:         influencer.StylingPromptModeStyling,
		SubjectCount: 1,
		References: []influencer.StylingReferenceSlot{
			{Slot: "makeup", TemplateID: "dyn-makeup-1", Variant: "front", Title: "Fresh Makeup"},
		},
		ViewMode:    influencer.IdentityViewModePortrait,
		Framing:     "half_body",
		AspectRatio: "3:4",
	})
	assert.Contains(t, prompt, "- Makeup: apply ONLY the facial makeup look")
	assert.Contains(t, prompt, "aegyo-sal")
	assert.Contains(t, prompt, "without copying the reference person's face, hair, clothing, or jewelry.")
	assert.Contains(t, prompt, "Reference image 2")
}
