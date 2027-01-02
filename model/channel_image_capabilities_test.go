package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/modelcontracts"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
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

func TestPricingImageCapabilitiesProjection(t *testing.T) {
	contract, ok := modelcontracts.For("nano-banana-3")
	require.True(t, ok)

	row := Pricing{
		ModelName: "nano-banana-3",
		Contract:  &contract,
		imageOperationsByGroup: map[string][]string{
			"default": {"text_to_image"},
		},
	}
	eff := row.ImageCapabilitiesForGroups(map[string]float64{"default": 1})
	require.NotNil(t, eff)
	assert.Equal(t, []string{"text_to_image"}, eff.Groups["default"])

	projected := row.ProjectImageContractForGroups(eff)
	require.NotNil(t, projected)
	assert.Equal(t, []string{"text_to_image"}, projected.OperationIDs)
	assert.Greater(t, len(contract.OperationIDs), 1, "projection must not mutate original contract")

	mixed := Pricing{
		ModelName:   "nano-banana-3",
		EnableGroup: []string{"default", "legacy-compat"},
		Contract:    &contract,
		imageOperationsByGroup: map[string][]string{
			"default": {"text_to_image"},
		},
	}
	mixedEff := mixed.ImageCapabilitiesForGroups(map[string]float64{"default": 1, "legacy-compat": 1})
	require.NotNil(t, mixedEff)
	mixedProjected := mixed.ProjectImageContractForGroups(mixedEff)
	assert.Equal(t, contract.OperationIDs, mixedProjected.OperationIDs, "mixed declared and undeclared visible groups must not narrow contract")
}
