package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModelDisplayAliasParsingAndReplacement(t *testing.T) {
	assert.Nil(t, common.ParseModelDisplayAliases(""))
	assert.Nil(t, common.ParseModelDisplayAliases("{invalid json"))
	assert.Nil(t, common.ParseModelDisplayAliases(`{"": "Empty", "valid": "   "}`))

	parsed := common.ParseModelDisplayAliases(`{
		"GPT-Image-2.6": "All-Round Image 2.6",
		"nano-banana-2": "Banana Image 2",
		"nano-banana-2-lite": "Banana Image 2 Lite"
	}`)
	require.Equal(t, map[string]string{
		"gpt-image-2.6":      "All-Round Image 2.6",
		"nano-banana-2":      "Banana Image 2",
		"nano-banana-2-lite": "Banana Image 2 Lite",
	}, parsed)

	restore := common.SetModelDisplayAliasesForTest(parsed)
	t.Cleanup(restore)

	assert.Equal(t, "All-Round Image 2.6", common.ModelDisplayAlias("gpt-image-2.6"))
	assert.Equal(t, "All-Round Image 2.6", common.ModelDisplayAlias(" GPT-IMAGE-2.6 "))
	assert.Equal(t, "", common.ModelDisplayAlias("seedream-5-5"))

	replaced := common.ApplyModelDisplayAliases("Model nano-banana-2-lite rejected; try nano-banana-2 or GPT-Image-2.6")
	assert.Equal(t, "Model Banana Image 2 Lite rejected; try Banana Image 2 or All-Round Image 2.6", replaced)

	// Deterministic collision resolution (sorted ascending before lowercasing).
	colliding := common.ParseModelDisplayAliases(`{"Alpha": "first", "alpha": "second"}`)
	assert.Equal(t, map[string]string{"alpha": "second"}, colliding)
}

func TestModelDisplayAliasUTF8SinglePassAndBoundaries(t *testing.T) {
	restore := common.SetModelDisplayAliasesForTest(map[string]string{
		"gpt-image-2.6": "GPT-Image-2 增强版",
		"gpt-image-2":   "全能生图 2",
		"nano-banana-2": "香蕉生图 2",
		"nano-banana-3": "香蕉生图 3",
	})
	t.Cleanup(restore)

	// Multi-byte UTF-8 case-folding characters must not panic or corrupt output.
	assert.Equal(t, "Ⱥ GPT-Image-2 增强版", common.ApplyModelDisplayAliases("Ⱥ gpt-image-2.6"))
	assert.Equal(t, "İ GPT-Image-2 增强版", common.ApplyModelDisplayAliases("İ gpt-image-2.6"))
	assert.Equal(t, "K 香蕉生图 3", common.ApplyModelDisplayAliases("K nano-banana-3"))

	// Single pass: alias output containing a shorter key is never rescanned.
	assert.Equal(t, "GPT-Image-2 增强版", common.ApplyModelDisplayAliases("gpt-image-2.6"))

	// Token boundaries prevent partially rewriting longer sibling IDs, while allowing sentence punctuation and CJK neighbors.
	assert.Equal(t, "nano-banana-2-1", common.ApplyModelDisplayAliases("nano-banana-2-1"))
	assert.Equal(t, "nano-banana-2.1", common.ApplyModelDisplayAliases("nano-banana-2.1"))
	assert.Equal(t, "Unsupported 香蕉生图 2.", common.ApplyModelDisplayAliases("Unsupported nano-banana-2."))
	assert.Equal(t, "使用香蕉生图 2失败", common.ApplyModelDisplayAliases("使用nano-banana-2失败"))
}

func TestGetPricingAppliesAliasesAndSanitizesBrandsAndVendors(t *testing.T) {
	withSelfUseModeDisabled(t)
	db := setupModelListControllerTestDB(t)

	originalMemoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() {
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
		model.InvalidatePricingCache()
	})

	restore := common.SetModelDisplayAliasesForTest(map[string]string{
		"gpt-image-2.6": "全能生图 2.6",
		"nano-banana-3": "香蕉生图 3",
	})
	t.Cleanup(restore)

	require.NoError(t, db.Create(&model.Vendor{Id: 42, Name: "OpenAI", Icon: "OpenAI", Status: 1}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-image-2.6", VendorID: 42, Icon: "OpenAI", Status: 1}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id:     821,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "pricing-alias-test-key",
		Status: common.ChannelStatusEnabled,
		Name:   "pricing-alias-test-channel",
		Group:  "default",
	}).Error)
	for _, modelName := range []string{"gpt-image-2.6", "seedance-2-5"} {
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     modelName,
			ChannelId: 821,
			Enabled:   true,
		}).Error)
	}

	model.InitChannelCache()
	model.InvalidatePricingCache()

	type pricingPayload struct {
		Success bool                                `json:"success"`
		Vendors []model.PricingVendor               `json:"vendors"`
		Brands  map[string]modelcontracts.BrandMeta `json:"brands"`
		Data    []struct {
			ModelName   string `json:"model_name"`
			DisplayName string `json:"display_name"`
			VendorID    int    `json:"vendor_id"`
			Icon        string `json:"icon"`
			OwnerBy     string `json:"owner_by"`
			BrandID     string `json:"brand_id"`
			BrandName   string `json:"brand_name"`
			Contract    *struct {
				DisplayName string `json:"display_name"`
				BrandID     string `json:"brand_id"`
				BrandName   string `json:"brand_name"`
			} `json:"contract"`
		} `json:"data"`
	}

	callPricing := func() pricingPayload {
		recorder := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(recorder)
		ctx.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
		GetPricing(ctx)
		require.Equal(t, http.StatusOK, recorder.Code)
		var out pricingPayload
		require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &out))
		require.True(t, out.Success)
		return out
	}

	payload := callPricing()

	assert.Empty(t, payload.Vendors, "orphaned vendor linked only to aliased rows must be excluded")
	assert.NotContains(t, payload.Brands, "openai", "aliased model brand must not leak into top-level brands")
	assert.Contains(t, payload.Brands, "bytedance", "non-aliased model brand must remain intact")

	foundAliased := false
	foundDomestic := false
	for _, row := range payload.Data {
		if row.ModelName == "gpt-image-2.6" {
			foundAliased = true
			assert.Equal(t, "全能生图 2.6", row.DisplayName)
			assert.Equal(t, 0, row.VendorID)
			assert.Equal(t, "", row.Icon)
			assert.Equal(t, "", row.OwnerBy)
			assert.Equal(t, "", row.BrandID)
			assert.Equal(t, "", row.BrandName)
			require.NotNil(t, row.Contract)
			assert.Equal(t, "全能生图 2.6", row.Contract.DisplayName)
			assert.Equal(t, "", row.Contract.BrandID)
			assert.Equal(t, "", row.Contract.BrandName)
		}
		if row.ModelName == "seedance-2-5" {
			foundDomestic = true
			assert.Equal(t, "bytedance", row.BrandID)
			assert.Equal(t, "ByteDance", row.BrandName)
		}
	}
	assert.True(t, foundAliased)
	assert.True(t, foundDomestic)

	// Shared-cache non-mutation: disabling aliases without InvalidatingPricingCache must restore original metadata.
	restore()
	unaliased := callPricing()
	assert.Contains(t, unaliased.Brands, "openai")
	foundVendor42 := false
	for _, v := range unaliased.Vendors {
		if v.ID == 42 {
			foundVendor42 = true
			break
		}
	}
	assert.True(t, foundVendor42)
	for _, row := range unaliased.Data {
		if row.ModelName == "gpt-image-2.6" {
			assert.Equal(t, 42, row.VendorID)
			assert.Equal(t, "openai", row.BrandID)
			assert.Equal(t, "OpenAI", row.BrandName)
			require.NotNil(t, row.Contract)
			assert.Equal(t, "openai", row.Contract.BrandID)
			assert.Equal(t, "OpenAI", row.Contract.BrandName)
		}
	}
}

func TestGetPricingRetainsSharedVendorAndBrandForUnaliasedSibling(t *testing.T) {
	withSelfUseModeDisabled(t)
	db := setupModelListControllerTestDB(t)

	originalMemoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() {
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
		model.InvalidatePricingCache()
	})

	restore := common.SetModelDisplayAliasesForTest(map[string]string{
		"gpt-image-2.6": "全能生图 2.6",
	})
	t.Cleanup(restore)

	require.NoError(t, db.Create(&model.Vendor{Id: 42, Name: "SharedVendor", Icon: "Shared", Status: 1}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-image-2.6", VendorID: 42, Icon: "OpenAI", Status: 1}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "nano-banana-3", VendorID: 42, Icon: "Google", Status: 1}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id:     822,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "pricing-shared-vendor-key",
		Status: common.ChannelStatusEnabled,
		Name:   "pricing-shared-vendor-channel",
		Group:  "default",
	}).Error)
	for _, modelName := range []string{"gpt-image-2.6", "nano-banana-3"} {
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     modelName,
			ChannelId: 822,
			Enabled:   true,
		}).Error)
	}
	model.InitChannelCache()
	model.InvalidatePricingCache()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
	GetPricing(ctx)
	require.Equal(t, http.StatusOK, recorder.Code)

	var payload struct {
		Vendors []model.PricingVendor               `json:"vendors"`
		Brands  map[string]modelcontracts.BrandMeta `json:"brands"`
		Data    []struct {
			ModelName string `json:"model_name"`
			VendorID  int    `json:"vendor_id"`
			BrandID   string `json:"brand_id"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))

	foundVendor42 := false
	for _, v := range payload.Vendors {
		if v.ID == 42 {
			foundVendor42 = true
			break
		}
	}
	assert.True(t, foundVendor42, "vendor shared with unaliased visible sibling must be retained")
	assert.NotContains(t, payload.Brands, "openai", "brand used only by aliased row must be removed")
	assert.Contains(t, payload.Brands, "google", "brand used by unaliased visible sibling must remain")

	foundAliased := false
	foundUnaliased := false
	for _, row := range payload.Data {
		if row.ModelName == "gpt-image-2.6" {
			foundAliased = true
			assert.Equal(t, 0, row.VendorID)
			assert.Equal(t, "", row.BrandID)
		}
		if row.ModelName == "nano-banana-3" {
			foundUnaliased = true
			assert.Equal(t, 42, row.VendorID)
		}
	}
	assert.True(t, foundAliased)
	assert.True(t, foundUnaliased)
}

func TestInfluencerErrorAppliesModelDisplayAliases(t *testing.T) {
	restore := common.SetModelDisplayAliasesForTest(map[string]string{
		"nano-banana-3": "香蕉生图 3",
	})
	t.Cleanup(restore)

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Set("influencer_creation_api", true)
	influencerError(ctx, http.StatusBadRequest, "invalid_request", "nano-banana-3 accepts at most 14 input images")

	require.Equal(t, http.StatusBadRequest, recorder.Code)
	var payload struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.False(t, payload.Success)
	assert.Equal(t, "香蕉生图 3 accepts at most 14 input images", payload.Message)
}

func TestCNModelComplianceWireAliasesAndHostActivation(t *testing.T) {
	restore := common.SetModelComplianceForTest(nil, []string{"cn.example.test"}, false, false)
	t.Cleanup(restore)

	// Inbound wire resolution is always active and preserves @group suffixes.
	assert.Equal(t, "gpt-image-2.6", common.ResolveModelWireAlias("om-image-2.6-cn"))
	assert.Equal(t, "gpt-image-2.6@eco", common.ResolveModelWireAlias("OM-IMAGE-2.6-CN@eco"))
	assert.Equal(t, "nano-banana-3", common.ResolveModelWireAlias("om-banana-3-cn"))
	assert.Equal(t, "gpt-image-2.6", common.ResolveModelWireAlias("gpt-image-2.6"))
	assert.Equal(t, "seedream-5-5", common.ResolveModelWireAlias("seedream-5-5"))

	// Overseas host keeps canonical display and wire names untouched.
	assert.False(t, common.ModelComplianceActiveForHost("omnimux.ai"))
	assert.Equal(t, "", common.ModelDisplayAliasForHost("omnimux.ai", "gpt-image-2.6"))
	assert.False(t, common.ShouldRewriteWireModelNames("omnimux.ai", "", ""))

	// CN host suffix (default omnimux.cn or extra configured host) enables Om display + wire rewrite.
	assert.True(t, common.ModelComplianceActiveForHost("omnimux.cn"))
	assert.True(t, common.ModelComplianceActiveForHost("api.cn.example.test:443"))
	assert.Equal(t, "Om Image 2.6", common.ModelDisplayAliasForHost("omnimux.cn", "gpt-image-2.6"))
	assert.Equal(t, "Om Banana 3", common.ModelDisplayAliasForHost("omnimux.cn", "nano-banana-3"))
	assert.Equal(t, "", common.ModelDisplayAliasForHost("omnimux.cn", "seedream-5-5"))
	assert.True(t, common.ShouldRewriteWireModelNames("omnimux.cn", "", ""))
	assert.True(t, common.ShouldRewriteWireModelNames("omnimux.ai", "1", ""))

	// Error text replacement uses embedded Om table on CN hosts.
	assert.Equal(
		t,
		"Om Banana 3 rejects Om Image 2.6 input",
		common.ApplyModelDisplayAliasesForHost("omnimux.cn", "nano-banana-3 rejects gpt-image-2.6 input"),
	)

	// influencerModelGroup resolves inbound wire alias and preserves group suffix.
	base, group := influencerModelGroup("om-image-2.6-cn@gpt-image-2.6-eco")
	assert.Equal(t, "gpt-image-2.6", base)
	assert.Equal(t, "gpt-image-2.6-eco", group)
}

func TestGetPricingRewritesWireModelNamesOnCNHost(t *testing.T) {
	withSelfUseModeDisabled(t)
	db := setupModelListControllerTestDB(t)

	originalMemoryCacheEnabled := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() {
		common.MemoryCacheEnabled = originalMemoryCacheEnabled
		model.InvalidatePricingCache()
	})

	restore := common.SetModelComplianceForTest(nil, nil, false, false)
	t.Cleanup(restore)

	require.NoError(t, db.Create(&model.Vendor{Id: 77, Name: "OpenAI", Icon: "OpenAI", Status: 1}).Error)
	require.NoError(t, db.Create(&model.Model{ModelName: "gpt-image-2.6", VendorID: 77, Icon: "OpenAI", Status: 1}).Error)
	require.NoError(t, db.Create(&model.Channel{
		Id:     882,
		Type:   constant.ChannelTypeOpenAI,
		Key:    "cn-wire-test-key",
		Status: common.ChannelStatusEnabled,
		Name:   "cn-wire-test-channel",
		Group:  "default",
	}).Error)
	for _, modelName := range []string{"gpt-image-2.6", "seedream-5-5"} {
		require.NoError(t, db.Create(&model.Ability{
			Group:     "default",
			Model:     modelName,
			ChannelId: 882,
			Enabled:   true,
		}).Error)
	}

	model.InitChannelCache()
	model.InvalidatePricingCache()

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	req := httptest.NewRequest(http.MethodGet, "/api/pricing", nil)
	req.Host = "omnimux.cn"
	ctx.Request = req
	GetPricing(ctx)
	require.Equal(t, http.StatusOK, recorder.Code)

	var payload struct {
		Success                bool                                `json:"success"`
		CNWireAliasesSupported bool                                `json:"cn_wire_aliases_supported"`
		Vendors                []model.PricingVendor               `json:"vendors"`
		Brands                 map[string]modelcontracts.BrandMeta `json:"brands"`
		Data                   []struct {
			ModelName     string `json:"model_name"`
			WireModelName string `json:"wire_model_name"`
			DisplayName   string `json:"display_name"`
			VendorID      int    `json:"vendor_id"`
			Icon          string `json:"icon"`
			OwnerBy       string `json:"owner_by"`
			BrandID       string `json:"brand_id"`
			BrandName     string `json:"brand_name"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	assert.True(t, payload.Success)
	assert.True(t, payload.CNWireAliasesSupported)
	assert.Empty(t, payload.Vendors)
	assert.NotContains(t, payload.Brands, "openai")

	seen := map[string]struct{}{}
	for _, row := range payload.Data {
		seen[row.ModelName] = struct{}{}
		if row.ModelName == "om-image-2.6-cn" {
			assert.Equal(t, "om-image-2.6-cn", row.WireModelName)
			assert.Equal(t, "Om Image 2.6", row.DisplayName)
			assert.Equal(t, 0, row.VendorID)
			assert.Equal(t, "", row.Icon)
			assert.Equal(t, "", row.OwnerBy)
			assert.Equal(t, "", row.BrandID)
			assert.Equal(t, "", row.BrandName)
		}
		if row.ModelName == "seedream-5-5" {
			assert.Equal(t, "", row.WireModelName)
			assert.Equal(t, "Seedream 5.5", row.DisplayName)
		}
	}
	assert.Contains(t, seen, "om-image-2.6-cn")
	assert.NotContains(t, seen, "gpt-image-2.6")
	assert.Contains(t, seen, "seedream-5-5")
}
