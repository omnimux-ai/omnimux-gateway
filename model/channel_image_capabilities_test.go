package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageCapabilityRoutingFailClosedAndFallback(t *testing.T) {
	for _, cached := range []bool{false, true} {
		name := "db"
		if cached {
			name = "cache"
		}
		t.Run(name, func(t *testing.T) {
			truncateTables(t)
			previous := common.MemoryCacheEnabled
			common.MemoryCacheEnabled = cached
			t.Cleanup(func() { common.MemoryCacheEnabled = previous })

			t.Run("strict mode rejects undeclared channel", func(t *testing.T) {
				t.Setenv(ImageCapabilityEnforcementEnv, "")
				p := int64(30)
				ch := &Channel{Id: 920001, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Group: "img-strict", Models: "nano-banana-3", Priority: &p}
				require.NoError(t, DB.Create(ch).Error)
				require.NoError(t, ch.AddAbilities(DB))
				InitChannelCache()

				selected, err := GetRandomSatisfiedChannel("img-strict", "nano-banana-3", 0, []dto.ChannelFilter{{
					Kind:         dto.FilterImageCapability,
					ImageRequest: &modelcontracts.ImageRouteIntent{Model: "nano-banana-3", Operation: kitdto.ImageOpTextToImage},
				}})
				assert.NoError(t, err)
				assert.Nil(t, selected)
			})

			t.Run("t2i hits high priority while i2i and upscale skip directly to capable backup", func(t *testing.T) {
				t.Setenv(ImageCapabilityEnforcementEnv, "")
				pHigh, pLow := int64(30), int64(20)
				t2iSettings := `{"image_capabilities":{"nano-banana-3":{"operations":["text_to_image"],"edits_protocol":"none","size_mode":"gemini_pixel","resolutions":["1k","2k","4k"]}}}`
				fullSettings := `{"image_capabilities":{"nano-banana-3":{"operations":["text_to_image","image_to_image","image_upscale"],"edits_protocol":"image_urls_json","size_mode":"ratio","resolutions":["1k","2k","4k","8k"]}}}`
				chHigh := &Channel{Id: 920011, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Group: "img-mix", Models: "nano-banana-3", Priority: &pHigh, OtherSettings: t2iSettings}
				chLow := &Channel{Id: 920012, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Group: "img-mix", Models: "nano-banana-3", Priority: &pLow, OtherSettings: fullSettings}
				require.NoError(t, DB.Create(chHigh).Error)
				require.NoError(t, chHigh.AddAbilities(DB))
				require.NoError(t, DB.Create(chLow).Error)
				require.NoError(t, chLow.AddAbilities(DB))
				InitChannelCache()

				gotT2I, err := GetRandomSatisfiedChannel("img-mix", "nano-banana-3", 0, []dto.ChannelFilter{{
					Kind:         dto.FilterImageCapability,
					ImageRequest: &modelcontracts.ImageRouteIntent{Model: "nano-banana-3", Operation: kitdto.ImageOpTextToImage, Resolution: "1k"},
				}})
				require.NoError(t, err)
				require.NotNil(t, gotT2I)
				assert.Equal(t, 920011, gotT2I.Id)

				gotI2I, err := GetRandomSatisfiedChannel("img-mix", "nano-banana-3", 0, []dto.ChannelFilter{{
					Kind:         dto.FilterImageCapability,
					ImageRequest: &modelcontracts.ImageRouteIntent{Model: "nano-banana-3", Operation: kitdto.ImageOpImageToImage, Resolution: "1k", ReferenceCount: 1},
				}})
				require.NoError(t, err)
				require.NotNil(t, gotI2I)
				assert.Equal(t, 920012, gotI2I.Id)

				gotUpscale, err := GetRandomSatisfiedChannel("img-mix", "nano-banana-3", 0, []dto.ChannelFilter{{
					Kind:         dto.FilterImageCapability,
					ImageRequest: &modelcontracts.ImageRouteIntent{Model: "nano-banana-3", Operation: kitdto.ImageOpImageUpscale, Resolution: "2k", ReferenceCount: 1},
				}})
				require.NoError(t, err)
				require.NotNil(t, gotUpscale)
				assert.Equal(t, 920012, gotUpscale.Id)
			})

			t.Run("declared t2i-only group returns ErrImageCapabilityMismatch for i2i", func(t *testing.T) {
				t.Setenv(ImageCapabilityEnforcementEnv, "")
				p := int64(30)
				t2iSettings := `{"image_capabilities":{"nano-banana-3":{"operations":["text_to_image"],"edits_protocol":"none"}}}`
				ch := &Channel{Id: 920021, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Group: "img-t2i-only", Models: "nano-banana-3", Priority: &p, OtherSettings: t2iSettings}
				require.NoError(t, DB.Create(ch).Error)
				require.NoError(t, ch.AddAbilities(DB))
				InitChannelCache()

				selected, err := GetRandomSatisfiedChannel("img-t2i-only", "nano-banana-3", 0, []dto.ChannelFilter{{
					Kind:         dto.FilterImageCapability,
					ImageRequest: &modelcontracts.ImageRouteIntent{Model: "nano-banana-3", Operation: kitdto.ImageOpImageToImage, ReferenceCount: 1},
				}})
				assert.Nil(t, selected)
				assert.ErrorIs(t, err, ErrImageCapabilityMismatch)
			})
		})
	}
}

func findTestOp(t *testing.T, ops []modelcontracts.Operation, id string) modelcontracts.Operation {
	t.Helper()
	for _, op := range ops {
		if op.ID == id {
			return op
		}
	}
	t.Fatalf("operation %q not found", id)
	return modelcontracts.Operation{}
}

func findTestParam(t *testing.T, op modelcontracts.Operation, name string) modelcontracts.Parameter {
	t.Helper()
	for _, p := range op.Parameters {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("parameter %q not found on operation %q", name, op.ID)
	return modelcontracts.Parameter{}
}

func TestPricingImageCapabilitiesProjection(t *testing.T) {
	contract, ok := modelcontracts.For("nano-banana-3")
	require.True(t, ok)

	t2iOp := findTestOp(t, contract.Operations, kitdto.ImageOpTextToImage)
	row := Pricing{
		ModelName: "nano-banana-3",
		Contract:  &contract,
		imageOperationsByGroup: map[string][]modelcontracts.Operation{
			"default": {t2iOp},
		},
	}
	eff := row.ImageCapabilitiesForGroups(map[string]float64{"default": 1})
	require.NotNil(t, eff)
	require.Len(t, eff.Groups["default"], 1)
	assert.Equal(t, kitdto.ImageOpTextToImage, eff.Groups["default"][0].ID)
	assert.Len(t, eff.Version, 16)

	projected := row.ProjectImageContractForGroups(eff)
	require.NotNil(t, projected)
	assert.Equal(t, []string{"text_to_image"}, projected.OperationIDs)
	assert.Greater(t, len(contract.OperationIDs), 1, "projection must not mutate original contract")

	mixed := Pricing{
		ModelName:   "nano-banana-3",
		EnableGroup: []string{"default", "legacy-compat"},
		Contract:    &contract,
		imageOperationsByGroup: map[string][]modelcontracts.Operation{
			"default": {t2iOp},
		},
	}
	mixedEff := mixed.ImageCapabilitiesForGroups(map[string]float64{"default": 1, "legacy-compat": 1})
	require.NotNil(t, mixedEff)
	mixedProjected := mixed.ProjectImageContractForGroups(mixedEff)
	assert.Equal(t, contract.OperationIDs, mixedProjected.OperationIDs, "mixed declared and undeclared visible groups must not narrow contract")
}

func TestLoadPricingImageOperationsPerGroup(t *testing.T) {
	for _, cached := range []bool{false, true} {
		name := "db"
		if cached {
			name = "cache"
		}
		t.Run(name, func(t *testing.T) {
			truncateTables(t)
			previous := common.MemoryCacheEnabled
			common.MemoryCacheEnabled = cached
			t.Cleanup(func() { common.MemoryCacheEnabled = previous })

			pHigh, pLow := int64(30), int64(20)
			ratioSettings := `{"image_capabilities":{"gpt-image-2.6":{"operations":["text_to_image","image_to_image"],"edits_protocol":"image_urls_json","size_mode":"ratio","resolutions":["1k","2k","4k"],"versions":["flare","sunburst"],"max_references":16}}}`
			pixelSettings := `{"image_capabilities":{"gpt-image-2.6":{"operations":["text_to_image","image_to_image"],"edits_protocol":"openai_json_edits","size_mode":"pixel","resolutions":["1k","2k","4k"],"versions":["flare","sunburst"],"max_references":16}}}`
			chStd := &Channel{Id: 920101, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-image-2.6", Priority: &pHigh, OtherSettings: ratioSettings}
			chEco := &Channel{Id: 920102, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Group: "gpt-image-2.6-eco", Models: "gpt-image-2.6", Priority: &pLow, OtherSettings: pixelSettings}
			require.NoError(t, DB.Create(chStd).Error)
			require.NoError(t, chStd.AddAbilities(DB))
			require.NoError(t, DB.Create(chEco).Error)
			require.NoError(t, chEco.AddAbilities(DB))
			InitChannelCache()

			enableAbilities, err := getAllEnableAbilityWithChannels(DB)
			require.NoError(t, err)
			opsByModel, err := loadPricingImageOperations(DB, enableAbilities, cached)
			require.NoError(t, err)
			require.Contains(t, opsByModel, "gpt-image-2.6")

			stdI2I := findTestOp(t, opsByModel["gpt-image-2.6"]["default"], kitdto.ImageOpImageToImage)
			stdAspect := findTestParam(t, stdI2I, "aspect_ratio")
			assert.Contains(t, stdAspect.Enum, "auto")
			assert.Equal(t, "auto", stdAspect.Default)

			ecoI2I := findTestOp(t, opsByModel["gpt-image-2.6"]["gpt-image-2.6-eco"], kitdto.ImageOpImageToImage)
			ecoAspect := findTestParam(t, ecoI2I, "aspect_ratio")
			assert.NotContains(t, ecoAspect.Enum, "auto")
			assert.Equal(t, "1:1", ecoAspect.Default)
		})
	}
}

func TestBillingQuoteFiltersByEffectiveImage(t *testing.T) {
	contract, ok := modelcontracts.For("gpt-image-2.6-flare")
	require.True(t, ok)
	origOp := findTestOp(t, contract.Operations, kitdto.ImageOpImageToImage)
	only2K, ok := modelcontracts.ProjectImageOperationForCapabilities(origOp, []kitdto.ImageModelCapability{
		{
			Operations:    []string{kitdto.ImageOpImageToImage},
			EditsProtocol: kitdto.ImageEditsProtocolImageURLsJSON,
			SizeMode:      kitdto.ImageSizeModePixel,
			Resolutions:   []string{"2k"},
			Versions:      []string{"flare"},
			MaxReferences: 16,
		},
	})
	require.True(t, ok)

	quote := (Pricing{
		ModelName:   "gpt-image-2.6-flare",
		Contract:    &contract,
		BillingMode: billing_setting.BillingModeTieredExpr,
		BillingExpr: `u("resolution") == "4K" ? tier("4k", u("image_count") * 0.05) : u("resolution") == "2K" ? tier("2k", u("image_count") * 0.03) : tier("1k", u("image_count") * 0.01)`,
		EnableGroup: []string{"default", "only-2k"},
		BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
			"resolution":  {Type: "string", Enum: []string{"1K", "2K", "4K"}},
			"image_count": {Type: "number", Unit: "image"},
		},
		EffectiveImage: &EffectiveImage{
			Version: "test0123456789ab",
			Groups: map[string][]modelcontracts.Operation{
				"default": {origOp},
				"only-2k": {only2K},
			},
		},
	}).BillingQuoteForGroups(map[string]float64{"default": 1, "only-2k": 0.5})

	require.NotNil(t, quote)
	assert.Len(t, quote.Groups["default"].Tiers, 3)
	require.Len(t, quote.Groups["only-2k"].Tiers, 1)
	assert.Equal(t, "2k", quote.Groups["only-2k"].Tiers[0].Tier)
	assert.Equal(t, 0.015, quote.Groups["only-2k"].Tiers[0].UnitUSD)
}
