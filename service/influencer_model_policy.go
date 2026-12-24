package service

import (
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

// InfluencerModality identifies the three billing and routing execution planes
// governed by the unified Influencer control plane.
type InfluencerModality string

const (
	InfluencerModalityImage     InfluencerModality = "image"
	InfluencerModalityVideo     InfluencerModality = "video"
	InfluencerModalityReasoning InfluencerModality = "reasoning"
)

// InfluencerCapabilitySlot identifies a product capability served by the
// hosted Influencer workbench (Web, App, and CLI).
type InfluencerCapabilitySlot string

const (
	SlotImageCharacter    InfluencerCapabilitySlot = "image.character"
	SlotImageStyling      InfluencerCapabilitySlot = "image.styling"
	SlotImageMultiView    InfluencerCapabilitySlot = "image.multiview"
	SlotImageStyleExtract InfluencerCapabilitySlot = "image.style_extract"
	SlotImageUpscale      InfluencerCapabilitySlot = "image.upscale"
	SlotVideoMotion       InfluencerCapabilitySlot = "video.motion"
	SlotVideoReplace      InfluencerCapabilitySlot = "video.replace"
	SlotVideoRecreate     InfluencerCapabilitySlot = "video.recreate"
	SlotVideoUpscale      InfluencerCapabilitySlot = "video.upscale"
	SlotReasoningMotion   InfluencerCapabilitySlot = "reasoning.motion_plan"
	SlotReasoningRecreate InfluencerCapabilitySlot = "reasoning.recreate_analyze"
	SlotReasoningObjSwap  InfluencerCapabilitySlot = "reasoning.object_swap"
)

// InfluencerPrivateGroupPrefix marks internal billing/routing groups reserved
// exclusively for hosted Influencer endpoints and hidden from public /api/pricing
// and /v1/* token selectors.
const InfluencerPrivateGroupPrefix = "inf-"

// InfluencerSurface identifies the client surface calling /api/influencer/v1/*.
type InfluencerSurface string

const (
	InfluencerSurfaceApp InfluencerSurface = "app"
	InfluencerSurfaceWeb InfluencerSurface = "web"
	InfluencerSurfaceCLI InfluencerSurface = "cli"
)

// InfluencerSurfacePolicy holds surface-specific constraints while sharing a
// single backend API, model control plane, and pricing authority.
type InfluencerSurfacePolicy struct {
	Surface               InfluencerSurface
	AllowedCharacterTypes []string
	VideoMinInputSeconds  float64
	WriteSwitchEnv        string
	WriteDefaultEnabled   bool
}

var influencerSurfacePolicies = map[InfluencerSurface]InfluencerSurfacePolicy{
	InfluencerSurfaceApp: {
		Surface:               InfluencerSurfaceApp,
		AllowedCharacterTypes: []string{"normal", "freak", "total"},
		VideoMinInputSeconds:  4,
		WriteSwitchEnv:        "INFLUENCER_APP_CREATION_ENABLED",
		WriteDefaultEnabled:   true,
	},
	InfluencerSurfaceWeb: {
		Surface:               InfluencerSurfaceWeb,
		AllowedCharacterTypes: []string{"normal", "freak", "total", "cats", "dogs"},
		VideoMinInputSeconds:  4,
		WriteSwitchEnv:        "INFLUENCER_WEB_CREATION_ENABLED",
		WriteDefaultEnabled:   true,
	},
	InfluencerSurfaceCLI: {
		Surface:               InfluencerSurfaceCLI,
		AllowedCharacterTypes: []string{"normal", "freak", "total", "cats", "dogs"},
		VideoMinInputSeconds:  4,
		WriteSwitchEnv:        "INFLUENCER_CLI_CREATION_ENABLED",
		WriteDefaultEnabled:   false,
	},
}

// ParseInfluencerSurface parses an explicit client surface identifier.
func ParseInfluencerSurface(raw string) (InfluencerSurface, bool) {
	switch InfluencerSurface(strings.ToLower(strings.TrimSpace(raw))) {
	case InfluencerSurfaceApp:
		return InfluencerSurfaceApp, true
	case InfluencerSurfaceWeb:
		return InfluencerSurfaceWeb, true
	case InfluencerSurfaceCLI:
		return InfluencerSurfaceCLI, true
	default:
		return "", false
	}
}

// GetInfluencerSurfacePolicy returns a safe copy of the policy for the given
// surface, defaulting to CLI when an unknown surface is passed.
func GetInfluencerSurfacePolicy(surface InfluencerSurface) InfluencerSurfacePolicy {
	policy, ok := influencerSurfacePolicies[surface]
	if !ok {
		policy = influencerSurfacePolicies[InfluencerSurfaceCLI]
	}
	policy.AllowedCharacterTypes = slices.Clone(policy.AllowedCharacterTypes)
	return policy
}

// IsInfluencerSurfaceWriteEnabled checks the surface-specific write gate env
// variable and falls back to the surface default when unset.
func IsInfluencerSurfaceWriteEnabled(surface InfluencerSurface) bool {
	policy := GetInfluencerSurfacePolicy(surface)
	raw := strings.TrimSpace(os.Getenv(policy.WriteSwitchEnv))
	if raw == "" {
		return policy.WriteDefaultEnabled
	}
	enabled, err := strconv.ParseBool(raw)
	if err != nil {
		return false
	}
	return enabled
}

// IsInfluencerInternalGroup reports whether a group belongs to the private
// hosted Influencer namespace (inf-*).
func IsInfluencerInternalGroup(group string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(group)), InfluencerPrivateGroupPrefix)
}

// CanRouteInfluencerPrivateGroup reports whether an inf-* private group has
// a configured ratio and may bypass UserSelectableGroups inside Influencer routes.
func CanRouteInfluencerPrivateGroup(group string) bool {
	return IsInfluencerInternalGroup(group) && ratio_setting.ContainsGroupRatio(group)
}

// InfluencerQuoteGroupRatios returns all configured GroupRatio entries overlaid
// with any user-group-specific overrides, including hidden inf-* private groups
// excluded from public /api/pricing views.
func InfluencerQuoteGroupRatios(userGroup string) map[string]float64 {
	ratios := ratio_setting.GetGroupRatioCopy()
	trimmed := strings.TrimSpace(userGroup)
	if trimmed == "" {
		return ratios
	}
	for groupName := range ratios {
		if specialRatio, ok := ratio_setting.GetGroupGroupRatio(trimmed, groupName); ok {
			ratios[groupName] = specialRatio
		}
	}
	return ratios
}

// InfluencerModelPolicyEntry binds a capability slot (and model) to its
// dedicated private group while allowing safe public fallback in test/dev
// environments where the private group is not provisioned.
type InfluencerModelPolicyEntry struct {
	Slot                  InfluencerCapabilitySlot
	Modality              InfluencerModality
	DefaultModel          string
	PrimaryGroup          string
	SurfaceGroupOverrides map[InfluencerSurface]string
	AllowFallbackToPublic bool
}

var influencerSlotPolicies = map[InfluencerCapabilitySlot]InfluencerModelPolicyEntry{
	SlotImageCharacter: {
		Slot:                  SlotImageCharacter,
		Modality:              InfluencerModalityImage,
		DefaultModel:          "gpt-image-2.6",
		PrimaryGroup:          "inf-gpt-image-2.6",
		AllowFallbackToPublic: true,
	},
	SlotImageStyling: {
		Slot:                  SlotImageStyling,
		Modality:              InfluencerModalityImage,
		DefaultModel:          "gpt-image-2.6",
		PrimaryGroup:          "inf-gpt-image-2.6",
		AllowFallbackToPublic: true,
	},
	SlotImageMultiView: {
		Slot:                  SlotImageMultiView,
		Modality:              InfluencerModalityImage,
		DefaultModel:          "gpt-image-2.6",
		PrimaryGroup:          "inf-gpt-image-2.6",
		AllowFallbackToPublic: true,
	},
	SlotImageStyleExtract: {
		Slot:                  SlotImageStyleExtract,
		Modality:              InfluencerModalityImage,
		DefaultModel:          "gpt-image-2.6",
		PrimaryGroup:          "inf-gpt-image-2.6",
		AllowFallbackToPublic: true,
	},
	SlotImageUpscale: {
		Slot:                  SlotImageUpscale,
		Modality:              InfluencerModalityImage,
		DefaultModel:          ModelVolcImageUpscale,
		PrimaryGroup:          "inf-volc-image-upscale",
		AllowFallbackToPublic: true,
	},
	SlotVideoMotion: {
		Slot:                  SlotVideoMotion,
		Modality:              InfluencerModalityVideo,
		DefaultModel:          "seedance-2-5",
		AllowFallbackToPublic: true,
	},
	SlotVideoReplace: {
		Slot:                  SlotVideoReplace,
		Modality:              InfluencerModalityVideo,
		DefaultModel:          "seedance-2-5",
		AllowFallbackToPublic: true,
	},
	SlotVideoRecreate: {
		Slot:                  SlotVideoRecreate,
		Modality:              InfluencerModalityVideo,
		DefaultModel:          "seedance-2-5",
		AllowFallbackToPublic: true,
	},
	SlotVideoUpscale: {
		Slot:                  SlotVideoUpscale,
		Modality:              InfluencerModalityVideo,
		DefaultModel:          ModelVolcVideoUpscaleGen,
		PrimaryGroup:          "inf-volc-video-upscale",
		AllowFallbackToPublic: true,
	},
	SlotReasoningMotion: {
		Slot:                  SlotReasoningMotion,
		Modality:              InfluencerModalityReasoning,
		DefaultModel:          "gemini-4-hydrogen",
		PrimaryGroup:          "inf-planner-multimodal",
		AllowFallbackToPublic: true,
	},
	SlotReasoningRecreate: {
		Slot:                  SlotReasoningRecreate,
		Modality:              InfluencerModalityReasoning,
		DefaultModel:          "gemini-4-hydrogen",
		PrimaryGroup:          "inf-planner-multimodal",
		AllowFallbackToPublic: true,
	},
	SlotReasoningObjSwap: {
		Slot:                  SlotReasoningObjSwap,
		Modality:              InfluencerModalityReasoning,
		DefaultModel:          "gemini-4-hydrogen",
		PrimaryGroup:          "inf-planner-multimodal",
		AllowFallbackToPublic: true,
	},
}

var influencerModelPrivateGroups = map[string]InfluencerModelPolicyEntry{
	"gpt-image-2.6":               influencerSlotPolicies[SlotImageStyling],
	ModelVolcImageUpscale:         influencerSlotPolicies[SlotImageUpscale],
	ModelVolcVideoUpscaleGen:      influencerSlotPolicies[SlotVideoUpscale],
	ModelVolcVideoUpscaleStandard: influencerSlotPolicies[SlotVideoUpscale],
	ModelVolcVideoUpscaleFast:     influencerSlotPolicies[SlotVideoUpscale],
}

const (
	// InfluencerVideoModelSeedance25 serves legacy/default Influencer video tiers.
	InfluencerVideoModelSeedance25 = "seedance-2-5"
	// InfluencerVideoModelSeedance26 serves App and Web 720p pro/default Influencer video tiers.
	InfluencerVideoModelSeedance26 = "seedance-2-6"
	// InfluencerVideoModelSeedance26Flash serves App and Web 720p fast Influencer video tier.
	InfluencerVideoModelSeedance26Flash = "seedance-2-6-flash"

	// InfluencerVideoQualityTierFast selects the 720p fast video generation tier.
	InfluencerVideoQualityTierFast = "fast"
	// InfluencerVideoQualityTierPro selects the 720p pro video generation tier.
	InfluencerVideoQualityTierPro = "pro"
)

// NormalizeInfluencerVideoQualityTier normalizes an optional video quality tier.
// Empty string, "fast", and "pro" are accepted; any other value returns ok=false.
func NormalizeInfluencerVideoQualityTier(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return "", true
	case InfluencerVideoQualityTierFast:
		return InfluencerVideoQualityTierFast, true
	case InfluencerVideoQualityTierPro:
		return InfluencerVideoQualityTierPro, true
	default:
		return "", false
	}
}

// ResolveInfluencerVideoModelForTier returns the public video model assigned to
// the requested resolution, optional quality tier, and client surface.
// On App/Web 720p, "fast" routes to seedance-2-6-flash while "pro" and empty
// remain on seedance-2-6 for backwards compatibility.
func ResolveInfluencerVideoModelForTier(resolution, qualityTier string, surface InfluencerSurface) string {
	if (surface == InfluencerSurfaceApp || surface == InfluencerSurfaceWeb) && strings.EqualFold(strings.TrimSpace(resolution), "720p") {
		if tier, ok := NormalizeInfluencerVideoQualityTier(qualityTier); ok && tier == InfluencerVideoQualityTierFast {
			return InfluencerVideoModelSeedance26Flash
		}
		return InfluencerVideoModelSeedance26
	}
	return InfluencerVideoModelSeedance25
}

// ResolveInfluencerVideoModel returns the public video model assigned to the
// requested resolution and client surface. App and Web 720p route to Seedance 2.6;
// 480p, 1080p, and CLI remain on Seedance 2.5.
func ResolveInfluencerVideoModel(resolution string, surface InfluencerSurface) string {
	return ResolveInfluencerVideoModelForTier(resolution, "", surface)
}

// UsesSharedAppBilling reports whether surface participates in the shared
// App subscription/pack billing ledger with gateway wallet fallback.
func UsesSharedAppBilling(surface InfluencerSurface) bool {
	return surface == InfluencerSurfaceApp || surface == InfluencerSurfaceWeb
}

// ResolveInfluencerVideoFallbackGroupForTier returns the public tier group used
// when no private inf-* group is provisioned for the requested resolution,
// optional quality tier, and surface.
func ResolveInfluencerVideoFallbackGroupForTier(resolution, qualityTier string, surface InfluencerSurface) string {
	res := strings.ToLower(strings.TrimSpace(resolution))
	switch res {
	case "480p", "720p", "1080p":
	default:
		return ""
	}
	modelName := ResolveInfluencerVideoModelForTier(res, qualityTier, surface)
	if modelName == InfluencerVideoModelSeedance26Flash {
		return modelName + "-" + res
	}
	return modelName + "-" + res + "-plus"
}

// ResolveInfluencerVideoFallbackGroup returns the public tier group used when
// no private inf-* group is provisioned for the requested resolution and surface.
func ResolveInfluencerVideoFallbackGroup(resolution string, surface InfluencerSurface) string {
	return ResolveInfluencerVideoFallbackGroupForTier(resolution, "", surface)
}

// ResolveInfluencerVideoPrivateGroupsForTier returns ordered private inf-*
// candidate groups for the given video generation resolution, mode, optional
// quality tier, and client surface.
func ResolveInfluencerVideoPrivateGroupsForTier(resolution, mode, qualityTier string, surface InfluencerSurface) []string {
	res := strings.ToLower(strings.TrimSpace(resolution))
	switch res {
	case "480p", "720p", "1080p":
	default:
		return nil
	}
	base := InfluencerPrivateGroupPrefix + ResolveInfluencerVideoModelForTier(res, qualityTier, surface) + "-" + res
	if strings.ToLower(strings.TrimSpace(mode)) == "recreate" {
		return []string{base + "-recreate", base}
	}
	return []string{base}
}

// ResolveInfluencerVideoPrivateGroups returns ordered private inf-* candidate
// groups for the given video generation resolution, mode, and client surface.
func ResolveInfluencerVideoPrivateGroups(resolution, mode string, surface InfluencerSurface) []string {
	return ResolveInfluencerVideoPrivateGroupsForTier(resolution, mode, "", surface)
}

// LookupInfluencerModelPolicy returns the declared policy entry for a slot.
func LookupInfluencerModelPolicy(slot InfluencerCapabilitySlot) (InfluencerModelPolicyEntry, bool) {
	entry, ok := influencerSlotPolicies[slot]
	return entry, ok
}

func resolvePolicyGroup(entry InfluencerModelPolicyEntry, surface InfluencerSurface) (string, bool) {
	if override := strings.TrimSpace(entry.SurfaceGroupOverrides[surface]); override != "" {
		return override, true
	}
	if primary := strings.TrimSpace(entry.PrimaryGroup); primary != "" {
		return primary, true
	}
	return "", false
}

// ResolveInfluencerSlotPrivateGroup returns the preferred private group for a
// capability slot and client surface when configured.
func ResolveInfluencerSlotPrivateGroup(slot InfluencerCapabilitySlot, surface InfluencerSurface) (string, bool) {
	entry, ok := influencerSlotPolicies[slot]
	if !ok {
		return "", false
	}
	return resolvePolicyGroup(entry, surface)
}

// ResolveInfluencerModelPrivateGroup returns the dedicated private group for a
// hosted Influencer model and client surface when one is assigned.
func ResolveInfluencerModelPrivateGroup(modelName string, surface InfluencerSurface) (string, bool) {
	entry, ok := influencerModelPrivateGroups[strings.TrimSpace(modelName)]
	if !ok {
		return "", false
	}
	return resolvePolicyGroup(entry, surface)
}
