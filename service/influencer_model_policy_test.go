package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInfluencerSurfacePoliciesAndWriteSwitches(t *testing.T) {
	for _, raw := range []string{"app", "APP", "web", "cli"} {
		surface, ok := ParseInfluencerSurface(raw)
		assert.True(t, ok, raw)
		assert.NotEmpty(t, surface)
	}
	_, bad := ParseInfluencerSurface("desktop")
	assert.False(t, bad)

	appPolicy := GetInfluencerSurfacePolicy(InfluencerSurfaceApp)
	assert.Equal(t, []string{"normal", "freak", "total"}, appPolicy.AllowedCharacterTypes)
	assert.NotContains(t, appPolicy.AllowedCharacterTypes, "cats")
	assert.NotContains(t, appPolicy.AllowedCharacterTypes, "dogs")
	assert.Equal(t, 4.0, appPolicy.VideoMinInputSeconds)

	// Mutating returned slice must not mutate global policy.
	appPolicy.AllowedCharacterTypes[0] = "mutated"
	assert.Equal(t, []string{"normal", "freak", "total"}, GetInfluencerSurfacePolicy(InfluencerSurfaceApp).AllowedCharacterTypes)

	webPolicy := GetInfluencerSurfacePolicy(InfluencerSurfaceWeb)
	assert.Equal(t, 4.0, webPolicy.VideoMinInputSeconds)
	assert.Contains(t, webPolicy.AllowedCharacterTypes, "cats")

	assert.True(t, UsesSharedAppBilling(InfluencerSurfaceApp))
	assert.True(t, UsesSharedAppBilling(InfluencerSurfaceWeb))
	assert.False(t, UsesSharedAppBilling(InfluencerSurfaceCLI))

	cliPolicy := GetInfluencerSurfacePolicy(InfluencerSurfaceCLI)
	assert.Equal(t, 4.0, cliPolicy.VideoMinInputSeconds)

	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "")
	t.Setenv("INFLUENCER_APP_CREATION_ENABLED", "")
	t.Setenv("INFLUENCER_WEB_CREATION_ENABLED", "")
	assert.False(t, IsInfluencerSurfaceWriteEnabled(InfluencerSurfaceCLI))
	assert.True(t, IsInfluencerSurfaceWriteEnabled(InfluencerSurfaceApp))
	assert.True(t, IsInfluencerSurfaceWriteEnabled(InfluencerSurfaceWeb))

	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "false")
	assert.False(t, IsInfluencerSurfaceWriteEnabled(InfluencerSurfaceCLI))
	assert.True(t, IsInfluencerSurfaceWriteEnabled(InfluencerSurfaceApp))
	assert.True(t, IsInfluencerSurfaceWriteEnabled(InfluencerSurfaceWeb))

	t.Setenv("INFLUENCER_APP_CREATION_ENABLED", "false")
	assert.False(t, IsInfluencerSurfaceWriteEnabled(InfluencerSurfaceApp))
	assert.True(t, IsInfluencerSurfaceWriteEnabled(InfluencerSurfaceWeb))

	t.Setenv("INFLUENCER_CLI_CREATION_ENABLED", "true")
	assert.True(t, IsInfluencerSurfaceWriteEnabled(InfluencerSurfaceCLI))
}

func TestInfluencerModelPolicyLookupAndPrivateGroups(t *testing.T) {
	assert.True(t, IsInfluencerInternalGroup("inf-gpt-image-2.6"))
	assert.True(t, IsInfluencerInternalGroup("INF-planner-multimodal"))
	assert.False(t, IsInfluencerInternalGroup("gpt-image-2.6-eco"))
	assert.False(t, IsInfluencerInternalGroup("gemini-4-multimodal"))

	group, ok := ResolveInfluencerModelPrivateGroup("gpt-image-2.6", InfluencerSurfaceApp)
	require.True(t, ok)
	assert.Equal(t, "inf-gpt-image-2.6", group)

	upscaleGroup, ok := ResolveInfluencerModelPrivateGroup(ModelVolcImageUpscale, InfluencerSurfaceWeb)
	require.True(t, ok)
	assert.Equal(t, "inf-volc-image-upscale", upscaleGroup)

	for _, vidUpscaleModel := range []string{ModelVolcVideoUpscaleGen, ModelVolcVideoUpscaleStandard, ModelVolcVideoUpscaleFast} {
		g, exists := ResolveInfluencerModelPrivateGroup(vidUpscaleModel, InfluencerSurfaceApp)
		require.True(t, exists, vidUpscaleModel)
		assert.Equal(t, "inf-volc-video-upscale", g)
	}

	assert.Equal(t, []string{"inf-seedance-2-6-720p"}, ResolveInfluencerVideoPrivateGroups("720p", "motion", InfluencerSurfaceApp))
	assert.Equal(t, []string{"inf-seedance-2-6-720p-recreate", "inf-seedance-2-6-720p"}, ResolveInfluencerVideoPrivateGroups("720p", "recreate", InfluencerSurfaceApp))
	assert.Equal(t, []string{"inf-seedance-2-6-720p"}, ResolveInfluencerVideoPrivateGroups("720p", "motion", InfluencerSurfaceWeb))
	assert.Equal(t, []string{"inf-seedance-2-5-720p"}, ResolveInfluencerVideoPrivateGroups("720p", "motion", InfluencerSurfaceCLI))
	assert.Equal(t, []string{"inf-seedance-2-5-1080p"}, ResolveInfluencerVideoPrivateGroups("1080p", "motion", InfluencerSurfaceApp))
	assert.Equal(t, []string{"inf-seedance-2-5-480p"}, ResolveInfluencerVideoPrivateGroups("480P", "replace", InfluencerSurfaceWeb))
	assert.Equal(t, []string{"inf-seedance-2-5-480p-recreate", "inf-seedance-2-5-480p"}, ResolveInfluencerVideoPrivateGroups("480p", "recreate", InfluencerSurfaceApp))
	assert.Nil(t, ResolveInfluencerVideoPrivateGroups("4k", "motion", InfluencerSurfaceApp))

	_, hasSeedreamPriv := ResolveInfluencerModelPrivateGroup("seedream-5-5", InfluencerSurfaceApp)
	assert.False(t, hasSeedreamPriv)

	for _, slot := range []InfluencerCapabilitySlot{SlotReasoningMotion, SlotReasoningRecreate, SlotReasoningObjSwap} {
		entry, exists := LookupInfluencerModelPolicy(slot)
		require.True(t, exists, slot)
		assert.Equal(t, InfluencerModalityReasoning, entry.Modality)
		assert.Equal(t, "inf-planner-multimodal", entry.PrimaryGroup)
		resolved, ok := ResolveInfluencerSlotPrivateGroup(slot, InfluencerSurfaceCLI)
		require.True(t, ok)
		assert.Equal(t, "inf-planner-multimodal", resolved)
	}
}

func TestInfluencerVideoQualityTierPolicy(t *testing.T) {
	for raw, want := range map[string]string{
		"":      "",
		"  ":    "",
		"fast":  InfluencerVideoQualityTierFast,
		"FAST":  InfluencerVideoQualityTierFast,
		"pro":   InfluencerVideoQualityTierPro,
		" Pro ": InfluencerVideoQualityTierPro,
	} {
		got, ok := NormalizeInfluencerVideoQualityTier(raw)
		assert.True(t, ok, raw)
		assert.Equal(t, want, got, raw)
	}
	_, bad := NormalizeInfluencerVideoQualityTier("ultra")
	assert.False(t, bad)

	assert.Equal(t, "seedance-2-6-flash", ResolveInfluencerVideoModelForTier("720p", "fast", InfluencerSurfaceApp))
	assert.Equal(t, "seedance-2-6-flash", ResolveInfluencerVideoModelForTier("720p", "fast", InfluencerSurfaceWeb))
	assert.Equal(t, "seedance-2-6", ResolveInfluencerVideoModelForTier("720p", "pro", InfluencerSurfaceApp))
	assert.Equal(t, "seedance-2-6", ResolveInfluencerVideoModelForTier("720p", "", InfluencerSurfaceApp))
	assert.Equal(t, "seedance-2-5", ResolveInfluencerVideoModelForTier("720p", "fast", InfluencerSurfaceCLI))
	assert.Equal(t, "seedance-2-5", ResolveInfluencerVideoModelForTier("480p", "fast", InfluencerSurfaceApp))
	assert.Equal(t, "seedance-2-5", ResolveInfluencerVideoModelForTier("1080p", "pro", InfluencerSurfaceApp))

	assert.Equal(t, "seedance-2-6-flash-720p", ResolveInfluencerVideoFallbackGroupForTier("720p", "fast", InfluencerSurfaceApp))
	assert.Equal(t, "seedance-2-6-720p-plus", ResolveInfluencerVideoFallbackGroupForTier("720p", "pro", InfluencerSurfaceApp))
	assert.Equal(t, "seedance-2-5-720p-plus", ResolveInfluencerVideoFallbackGroupForTier("720p", "fast", InfluencerSurfaceCLI))
	assert.Equal(t, []string{"inf-seedance-2-6-flash-720p"}, ResolveInfluencerVideoPrivateGroupsForTier("720p", "motion", "fast", InfluencerSurfaceApp))
	assert.Equal(t, []string{"inf-seedance-2-6-flash-720p-recreate", "inf-seedance-2-6-flash-720p"}, ResolveInfluencerVideoPrivateGroupsForTier("720p", "recreate", "fast", InfluencerSurfaceWeb))
	assert.Equal(t, []string{"inf-seedance-2-6-720p"}, ResolveInfluencerVideoPrivateGroupsForTier("720p", "motion", "pro", InfluencerSurfaceApp))
}
