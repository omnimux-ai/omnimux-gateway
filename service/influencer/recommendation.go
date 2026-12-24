package influencer

import (
	"math"
	"slices"
	"sort"
	"strings"
	"time"
)

// Women-only recommendation taxonomy, aligned with the app surface contracts.
const (
	FeedSurfaceApp = "app"
	FeedSurfaceWeb = "web"

	FeedCategoryRecommended   = "recommended"
	FeedCategoryFavorites     = "favorites"
	FeedCategoryGesture       = "gesture"
	FeedCategoryKpop          = "kpop"
	FeedCategoryGuofeng       = "guofeng"
	FeedCategoryVibeTransform = "vibe_transform"
	FeedCategoryOOTD          = "ootd"
	FeedCategoryJazz          = "jazz"
	FeedCategoryVibe          = "氛围感"
	FeedCategoryBeatTransform = "变装卡点"
	FeedCategorySweetInteract = "甜妹互动"
	FeedCategoryTextureOOTD   = "质感穿搭"
	FeedCategoryMakeupStyle   = "妆造美学"
	FeedCategoryDailyCandid   = "生活随拍"

	SourceChannelPersonalized = "personalized"
	SourceChannelTrending     = "trending"
	SourceChannelLatest       = "latest"
	SourceChannelEditorial    = "editorial"
	SourceChannelExplore      = "explore"

	PoolStageColdStart = "cold_start"
	PoolStageActive    = "active"
	PoolStageDemoted   = "demoted"

	ColdStartScopeNarrowTag       = "narrow_tag"
	ColdStartScopeAestheticBucket = "aesthetic_bucket"
	ColdStartScopeGlobal          = "global"

	FeedModePersonalized    = "personalized"
	FeedModeColdStart       = "cold_start"
	FeedModeFallbackPopular = "fallback_popular"

	OnboardingStatusPending   = "pending"
	OnboardingStatusCompleted = "completed"
	OnboardingStatusSkipped   = "skipped"

	IdentityKindModule      = "module"
	IdentityKindSinglePhoto = "single_photo"
	IdentityKindNone        = "none"

	DurationBucketShort    = "short_le_10s"
	DurationBucketStandard = "standard_11_15s"
	DurationBucketLong     = "long_gt_15s"

	MaxOnboardingStylePicks    = 3
	MaxInferredAestheticStyles = 2
	MaxFeedEventBatchSize      = 30
	MaxSessionSignals          = 10
	MaxExplorePageSize         = 40
	MinExplorePageSize         = 6
	DefaultExplorePageSize     = 20
	DefaultFavoriteLimit       = 200
	DefaultBayesianSmoothM     = 50.0
	DefaultBayesianBaseP0      = 0.03
	DefaultColdStartMinImps    = 15
	DefaultColdStartImps       = 150
	DefaultColdStartWidenH     = 72
	DefaultEditorialMaxPage    = 2
	DefaultEditorialMaxUnck    = 2
	DefaultEditorialMinImps    = 200
	ShortDecayTauDays          = 3.0
	LongDecayTauDays           = 30.0
	MinTemplateDurationSec     = 4
	MaxTemplateDurationSec     = 30
)

var (
	CreatorRoleIDs = []string{
		"live_streamer",
		"beauty_blogger",
		"fashion_commerce",
		"mcn_operator",
	}

	// fork: influencer-onboarding-jev — 6 women-only tracks aligned with app onboarding.
	CreatorTrackIDs = []string{
		"talent_streamer",
		"chat_beauty_streamer",
		"group_streamer",
		"commerce_streamer",
		"short_video_creator",
		"mcn_operator",
	}

	TemplateFramingTags = []string{
		"closeup",
		"half_body",
		"full_body",
	}

	HomeFeedCategoryOrder = []string{
		FeedCategoryRecommended,
		FeedCategoryGesture,
		FeedCategoryKpop,
		FeedCategoryGuofeng,
		FeedCategoryJazz,
		FeedCategoryVibe,
		FeedCategoryBeatTransform,
		FeedCategorySweetInteract,
		FeedCategoryTextureOOTD,
		FeedCategoryMakeupStyle,
		FeedCategoryDailyCandid,
	}

	HomeFeedCategoryLabels = map[string]string{
		FeedCategoryRecommended:   "推荐",
		FeedCategoryGesture:       "手势舞",
		FeedCategoryKpop:          "女团",
		FeedCategoryGuofeng:       "国风",
		FeedCategoryJazz:          "爵士",
		FeedCategoryVibe:          "氛围感",
		FeedCategoryBeatTransform: "变装卡点",
		FeedCategorySweetInteract: "甜妹互动",
		FeedCategoryTextureOOTD:   "质感穿搭",
		FeedCategoryMakeupStyle:   "妆造美学",
		FeedCategoryDailyCandid:   "生活随拍",
		// Legacy read-side compatibility labels.
		FeedCategoryVibeTransform: "氛围变装",
		FeedCategoryOOTD:          "穿搭街拍",
	}

	ActionTypeTags = []string{
		"gesture_dance",
		"kpop_beat",
		"jazz_groove",
		"slow_lookback",
		"outfit_transition",
		"street_walk",
		"seated_tease",
		"lipsync_closeup",
		"makeup_closeup",
		"daily_candid",
	}

	AestheticStyleTags = []string{
		"pure_desire",
		"old_money_gala",
		"kpop_idol",
		"cool_guofeng",
		"hk_retro",
		"quiet_luxury",
		"sweet_spicy_y2k",
		"island_sunset",
		"french_chic",
		"everyday_natural",
	}

	UseCaseTags = []string{
		"pre_live_warmup",
		"viral_transform",
		"fan_reward",
		"outfit_testing",
	}

	FemaleBodyPresetIDs = []string{
		"female_158_petite",
		"female_164_standard",
		"female_164_curvy",
		"female_168_balanced",
		"female_175_tall",
	}

	SourceChannels = []string{
		SourceChannelPersonalized,
		SourceChannelTrending,
		SourceChannelLatest,
		SourceChannelEditorial,
		SourceChannelExplore,
	}

	ValidFeedEventTypes = []string{
		"template_impression",
		"template_open",
		"template_favorite",
		"template_unfavorite",
		"preview_complete",
		"preview_loop_ge2",
		"quick_skip",
		"remake_click",
		"category_select",
		"dislike_template",
		"dislike_tag",
		"work_save",
		"upscale",
	}

	rolePreferredCategories = map[string][]string{
		"live_streamer":    {FeedCategoryGesture, FeedCategoryJazz, FeedCategoryKpop, FeedCategorySweetInteract},
		"beauty_blogger":   {FeedCategoryVibe, FeedCategoryBeatTransform, FeedCategoryMakeupStyle, FeedCategoryGuofeng, FeedCategoryJazz, FeedCategoryDailyCandid},
		"fashion_commerce": {FeedCategoryTextureOOTD, FeedCategoryBeatTransform, FeedCategoryVibe},
		"mcn_operator":     {FeedCategoryKpop, FeedCategoryGesture, FeedCategoryGuofeng, FeedCategoryTextureOOTD, FeedCategorySweetInteract, FeedCategoryDailyCandid},
	}

	roleDefaultUseCases = map[string][]string{
		"live_streamer":    {"pre_live_warmup", "fan_reward"},
		"beauty_blogger":   {"viral_transform"},
		"fashion_commerce": {"outfit_testing", "viral_transform"},
		"mcn_operator":     {"pre_live_warmup", "viral_transform", "outfit_testing"},
	}

	categoryDefaultAction = map[string]string{
		FeedCategoryGesture:       "gesture_dance",
		FeedCategoryKpop:          "kpop_beat",
		FeedCategoryGuofeng:       "slow_lookback",
		FeedCategoryJazz:          "jazz_groove",
		FeedCategoryVibe:          "slow_lookback",
		FeedCategoryBeatTransform: "outfit_transition",
		FeedCategorySweetInteract: "seated_tease",
		FeedCategoryTextureOOTD:   "street_walk",
		FeedCategoryMakeupStyle:   "makeup_closeup",
		FeedCategoryDailyCandid:   "daily_candid",
	}

	categoryDefaultAesthetic = map[string]string{
		FeedCategoryGesture:       "pure_desire",
		FeedCategoryKpop:          "kpop_idol",
		FeedCategoryGuofeng:       "cool_guofeng",
		FeedCategoryJazz:          "hk_retro",
		FeedCategoryVibe:          "french_chic",
		FeedCategoryBeatTransform: "sweet_spicy_y2k",
		FeedCategorySweetInteract: "pure_desire",
		FeedCategoryTextureOOTD:   "quiet_luxury",
		FeedCategoryMakeupStyle:   "old_money_gala",
		FeedCategoryDailyCandid:   "everyday_natural",
	}

	shanghaiTZ = time.FixedZone("Asia/Shanghai", 8*3600)
)

// NormalizeCreatorRole validates and normalizes a creator role ID.
func NormalizeCreatorRole(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	if slices.Contains(CreatorRoleIDs, key) {
		return key
	}
	return ""
}

// NormalizeCreatorTrack validates and normalizes one of the 6 women-only creator tracks.
func NormalizeCreatorTrack(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	if slices.Contains(CreatorTrackIDs, key) {
		return key
	}
	return ""
}

// ToGatewayCreatorRole maps a creator track or legacy role ID onto one of the 4 Gateway creator roles.
func ToGatewayCreatorRole(trackOrRole string) string {
	switch strings.ToLower(strings.TrimSpace(trackOrRole)) {
	case "talent_streamer", "chat_beauty_streamer", "group_streamer":
		return "live_streamer"
	case "commerce_streamer":
		return "fashion_commerce"
	case "short_video_creator":
		return "beauty_blogger"
	case "mcn_operator":
		return "mcn_operator"
	default:
		return NormalizeCreatorRole(trackOrRole)
	}
}

// NormalizeTemplateFraming validates a framing enum tag (closeup, half_body, full_body).
func NormalizeTemplateFraming(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	if slices.Contains(TemplateFramingTags, key) {
		return key
	}
	return ""
}

// NormalizeInferredStyleTags filters AI-inferred women-only aesthetic tags, deduplicates, and caps at 2.
func NormalizeInferredStyleTags(raw []string) []string {
	out := make([]string, 0, min(len(raw), MaxInferredAestheticStyles))
	for _, entry := range raw {
		key := strings.ToLower(strings.TrimSpace(entry))
		if !slices.Contains(AestheticStyleTags, key) || slices.Contains(out, key) {
			continue
		}
		out = append(out, key)
		if len(out) >= MaxInferredAestheticStyles {
			break
		}
	}
	return out
}

// ComputeOnboardingPriorDecay returns 1 / (1 + 0.65 * n) so soft onboarding priors
// yield smoothly as real interactions accumulate.
func ComputeOnboardingPriorDecay(activeInteractions int) float64 {
	n := max(0, activeInteractions)
	return 1.0 / (1.0 + 0.65*float64(n))
}

// NormalizeAestheticStyleTags filters to valid women-only aesthetic style tags, deduplicates, and caps at 3.
func NormalizeAestheticStyleTags(raw []string) []string {
	out := make([]string, 0, min(len(raw), MaxOnboardingStylePicks))
	for _, entry := range raw {
		key := strings.ToLower(strings.TrimSpace(entry))
		if !slices.Contains(AestheticStyleTags, key) || slices.Contains(out, key) {
			continue
		}
		out = append(out, key)
		if len(out) >= MaxOnboardingStylePicks {
			break
		}
	}
	return out
}

// NormalizeFemaleBodyPresetID validates a women-only body preset ID.
func NormalizeFemaleBodyPresetID(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	if slices.Contains(FemaleBodyPresetIDs, key) {
		return key
	}
	return ""
}

// NormalizeOnboardingStatus returns a valid onboarding status, defaulting to pending.
func NormalizeOnboardingStatus(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	switch key {
	case OnboardingStatusCompleted, OnboardingStatusSkipped, OnboardingStatusPending:
		return key
	default:
		return OnboardingStatusPending
	}
}

// NormalizeIdentityKind validates the structural identity asset completeness enum.
func NormalizeIdentityKind(raw string) string {
	key := strings.ToLower(strings.TrimSpace(raw))
	switch key {
	case IdentityKindModule, IdentityKindSinglePhoto, IdentityKindNone:
		return key
	default:
		return ""
	}
}

// NormalizeExploreTags lowercases, trims, deduplicates, and caps arbitrary catalog tags.
func NormalizeExploreTags(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		key := strings.ToLower(strings.TrimSpace(entry))
		if key == "" || len(key) > 64 || slices.Contains(out, key) {
			continue
		}
		out = append(out, key)
		if len(out) >= 24 {
			break
		}
	}
	return out
}

// IsValidFeedEventType checks whether eventType is one of the 13 client-emitted feed events.
func IsValidFeedEventType(eventType string) bool {
	return slices.Contains(ValidFeedEventTypes, strings.TrimSpace(eventType))
}

// IsValidSourceChannel checks whether ch is one of the 5 recommendation channels.
func IsValidSourceChannel(ch string) bool {
	return slices.Contains(SourceChannels, strings.TrimSpace(ch))
}

// DurationBucketForSeconds buckets clip duration into short/standard/long.
func DurationBucketForSeconds(sec int) string {
	switch {
	case sec <= 10:
		return DurationBucketShort
	case sec <= 15:
		return DurationBucketStandard
	default:
		return DurationBucketLong
	}
}

// InferredTemplateFeatures holds derived metadata for templates ingested from catalog snapshots.
type InferredTemplateFeatures struct {
	Category          string
	ActionTypes       []string
	AestheticStyles   []string
	OutfitTags        []string
	SceneTags         []string
	UseCases          []string
	Framing           string
	MotionIntensity   string
	DurationBucket    string
	IsFemaleSolo      bool
	RemakeFeasibility float64
}

// NormalizeHomeFeedCategory maps legacy category IDs and Chinese labels to the canonical 10-category ID.
// Returns the trimmed lowercased value when unrecognized.
func NormalizeHomeFeedCategory(raw string, actionTypes []string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	lower := strings.ToLower(trimmed)
	switch lower {
	case FeedCategoryVibeTransform, "氛围变装":
		if slices.Contains(actionTypes, "outfit_transition") {
			return FeedCategoryBeatTransform
		}
		return FeedCategoryVibe
	case FeedCategoryOOTD, "穿搭街拍":
		return FeedCategoryTextureOOTD
	case FeedCategoryGesture, "手势舞":
		return FeedCategoryGesture
	case FeedCategoryKpop, "女团", "女团舞":
		return FeedCategoryKpop
	case FeedCategoryGuofeng, "国风":
		return FeedCategoryGuofeng
	case FeedCategoryJazz, "爵士", "爵士舞":
		return FeedCategoryJazz
	case FeedCategoryVibe, FeedCategoryBeatTransform, FeedCategorySweetInteract,
		FeedCategoryTextureOOTD, FeedCategoryMakeupStyle, FeedCategoryDailyCandid:
		return trimmed
	default:
		return lower
	}
}

// ResolveHomeCategory maps normalized action and aesthetic tags to the canonical 10-category ID.
func ResolveHomeCategory(actionTypes, aestheticStyles []string) string {
	switch {
	case slices.Contains(actionTypes, "gesture_dance"):
		return FeedCategoryGesture
	case slices.Contains(actionTypes, "kpop_beat"), slices.Contains(aestheticStyles, "kpop_idol"):
		return FeedCategoryKpop
	case slices.Contains(aestheticStyles, "cool_guofeng"):
		return FeedCategoryGuofeng
	case slices.Contains(actionTypes, "jazz_groove"):
		return FeedCategoryJazz
	case slices.Contains(actionTypes, "outfit_transition"):
		return FeedCategoryBeatTransform
	case slices.Contains(actionTypes, "makeup_closeup"):
		return FeedCategoryMakeupStyle
	case slices.Contains(actionTypes, "street_walk"), slices.Contains(aestheticStyles, "quiet_luxury"):
		return FeedCategoryTextureOOTD
	case slices.Contains(actionTypes, "seated_tease"), slices.Contains(actionTypes, "lipsync_closeup"):
		return FeedCategorySweetInteract
	case slices.Contains(actionTypes, "daily_candid"), slices.Contains(aestheticStyles, "everyday_natural"):
		return FeedCategoryDailyCandid
	case slices.Contains(actionTypes, "slow_lookback"),
		slices.Contains(aestheticStyles, "old_money_gala"),
		slices.Contains(aestheticStyles, "hk_retro"),
		slices.Contains(aestheticStyles, "french_chic"),
		slices.Contains(aestheticStyles, "island_sunset"),
		slices.Contains(aestheticStyles, "pure_desire"):
		return FeedCategoryVibe
	default:
		return FeedCategoryDailyCandid
	}
}

// InferExploreFeatureMetadata normalizes catalog snapshot attributes into the locked taxonomy.
func InferExploreFeatureMetadata(category string, tags []string, durationSec, width, height int) InferredTemplateFeatures {
	normTags := NormalizeExploreTags(tags)

	var actions []string
	var aesthetics []string
	var outfits []string
	var scenes []string
	var useCases []string
	framing := "half_body"
	motion := "medium"

	for _, tag := range normTags {
		if slices.Contains(ActionTypeTags, tag) && !slices.Contains(actions, tag) {
			actions = append(actions, tag)
		}
		if slices.Contains(AestheticStyleTags, tag) && !slices.Contains(aesthetics, tag) {
			aesthetics = append(aesthetics, tag)
		}
		if slices.Contains(UseCaseTags, tag) && !slices.Contains(useCases, tag) {
			useCases = append(useCases, tag)
		}
		switch tag {
		case "knit", "velvet", "kpop", "silk", "hanfu", "suit", "smart_casual", "minimal_office", "streetwear", "new_chinese", "chinese_classic", "evening_gown", "sporty_athleisure", "vintage_denim":
			outfits = appendUnique(outfits, tag)
		case "warm_home", "gala_hall", "stage", "beach", "garden", "street", "cafe", "clean_studio", "sunlit_cafe", "city_street", "garden_courtyard", "art_gallery", "golden_beach":
			scenes = appendUnique(scenes, tag)
		case "closeup", "half_body", "full_body":
			framing = tag
		case "low_motion":
			motion = "low"
		case "high_motion":
			motion = "high"
		}
	}

	cat := NormalizeHomeFeedCategory(category, actions)
	if len(actions) == 0 {
		if defAction, ok := categoryDefaultAction[cat]; ok {
			actions = []string{defAction}
		} else {
			actions = []string{"gesture_dance"}
		}
	}
	if len(aesthetics) == 0 {
		if defAesthetic, ok := categoryDefaultAesthetic[cat]; ok {
			aesthetics = []string{defAesthetic}
		} else {
			aesthetics = []string{"pure_desire"}
		}
	}
	if len(useCases) == 0 {
		switch cat {
		case FeedCategoryGesture, FeedCategoryJazz:
			useCases = []string{"pre_live_warmup", "fan_reward"}
		case FeedCategoryTextureOOTD:
			useCases = []string{"outfit_testing", "viral_transform"}
		default:
			useCases = []string{"viral_transform"}
		}
	}
	if slices.Contains(actions, "street_walk") || slices.Contains(actions, "outfit_transition") {
		if !slices.Contains(normTags, "closeup") && !slices.Contains(normTags, "half_body") {
			framing = "full_body"
		}
	}
	if slices.Contains(actions, "lipsync_closeup") || slices.Contains(actions, "seated_tease") || slices.Contains(actions, "makeup_closeup") {
		framing = "closeup"
		motion = "low"
	}
	if slices.Contains(actions, "kpop_beat") {
		motion = "high"
	}

	// Curated app templates default to female solo unless explicitly tagged otherwise.
	isFemaleSolo := true
	for _, tag := range normTags {
		if tag == "male" || tag == "multi_person" || tag == "pet_only" || tag == "non_female" {
			isFemaleSolo = false
			break
		}
	}

	feasibility := 0.82
	if width > 0 && height > 0 && height < width {
		feasibility = 0.72
	}
	if motion == "high" && framing == "full_body" {
		feasibility = min(feasibility, 0.74)
	}

	return InferredTemplateFeatures{
		Category:          cat,
		ActionTypes:       actions,
		AestheticStyles:   aesthetics,
		OutfitTags:        outfits,
		SceneTags:         scenes,
		UseCases:          useCases,
		Framing:           framing,
		MotionIntensity:   motion,
		DurationBucket:    DurationBucketForSeconds(durationSec),
		IsFemaleSolo:      isFemaleSolo,
		RemakeFeasibility: feasibility,
	}
}

func appendUnique(dst []string, val string) []string {
	if slices.Contains(dst, val) {
		return dst
	}
	return append(dst, val)
}

// FeedEventWeight returns the signed weight delta for a single event type.
func FeedEventWeight(eventType string) float64 {
	switch strings.TrimSpace(eventType) {
	case "work_save", "upscale":
		return 12.0
	case "remake_submit":
		return 10.0
	case "import_video_tag":
		return 8.0
	case "template_favorite":
		return 7.0
	case "onboarding_prior":
		return 6.0
	case "styling_or_remake_override", "preview_loop_ge2":
		return 5.0
	case "remake_click":
		return 4.0
	case "preview_complete":
		return 3.0
	case "template_open":
		return 2.0
	case "category_select":
		return 1.5
	case "quick_skip":
		return -1.5
	case "dislike_tag":
		return -4.0
	case "dislike_template":
		return -6.0
	default:
		return 0.0
	}
}

// DecayTagWeights applies exponential decay exp(-deltaDays / tauDays) in place and prunes negligible entries.
func DecayTagWeights(weights map[string]float64, deltaDays, tauDays float64) {
	if len(weights) == 0 || deltaDays <= 0 || tauDays <= 0 {
		return
	}
	factor := math.Exp(-deltaDays / tauDays)
	for k, v := range weights {
		next := v * factor
		if math.Abs(next) < 0.01 {
			delete(weights, k)
		} else {
			weights[k] = next
		}
	}
}

// CombineDoubleTrackWeight computes clip(0.55*tanh(short/15) + 0.45*tanh(long/25), -1, 1).
func CombineDoubleTrackWeight(shortW, longW float64) float64 {
	raw := 0.55*math.Tanh(shortW/15.0) + 0.45*math.Tanh(longW/25.0)
	return max(-1.0, min(1.0, raw))
}

// ComputeBayesianCVR computes smoothed remake conversion rate (submits + m*p0) / (imps + m).
func ComputeBayesianCVR(remakeSubmits, impressions int64, baselineP0 float64) float64 {
	if baselineP0 <= 0 || math.IsNaN(baselineP0) || math.IsInf(baselineP0, 0) {
		baselineP0 = DefaultBayesianBaseP0
	}
	sub := max(int64(0), remakeSubmits)
	imp := max(int64(0), impressions)
	return (float64(sub) + DefaultBayesianSmoothM*baselineP0) / (float64(imp) + DefaultBayesianSmoothM)
}

// ComputeAdaptiveColdStartImps scales the cold-start graduation impression threshold
// to surface traffic volume, clamped within [DefaultColdStartMinImps, maxTargetImps].
func ComputeAdaptiveColdStartImps(totalSurfaceImps7d int64, templateCount int, maxTargetImps int64) int64 {
	if maxTargetImps <= 0 {
		maxTargetImps = DefaultColdStartImps
	}
	if maxTargetImps <= DefaultColdStartMinImps {
		return maxTargetImps
	}
	avgPerTpl := float64(max(int64(0), totalSurfaceImps7d)) / float64(max(1, templateCount))
	adaptive := int64(math.Round(avgPerTpl * 3.0))
	return max(int64(DefaultColdStartMinImps), min(maxTargetImps, adaptive))
}

// ComputeColdStartShallowEngagementRate returns a bounded [0, 1] shallow-engagement proxy
// from high-signal non-conversion interactions during low-traffic cold-start evaluation.
func ComputeColdStartShallowEngagementRate(impressions, opens, previewCompletes, previewLoops, remakeClicks, favorites int64) float64 {
	if impressions <= 0 {
		return 0
	}
	weighted := float64(max(int64(0), remakeClicks))*1.0 +
		float64(max(int64(0), favorites))*0.8 +
		float64(max(int64(0), previewLoops))*0.6 +
		float64(max(int64(0), previewCompletes))*0.4 +
		float64(max(int64(0), opens))*0.25
	return min(1.0, max(0.0, weighted/float64(impressions)))
}

// ComputeCVRConversionFactor converts a bucket CVR relative to baseline into a bounded
// [0.75, 1.50] supply-priority multiplier so exploration buckets never drop to zero.
func ComputeCVRConversionFactor(bucketCVR, baselineCVR float64) float64 {
	if baselineCVR <= 0 || math.IsNaN(baselineCVR) || math.IsInf(baselineCVR, 0) {
		baselineCVR = DefaultBayesianBaseP0
	}
	if bucketCVR <= 0 || math.IsNaN(bucketCVR) || math.IsInf(bucketCVR, 0) {
		return 0.75
	}
	return max(0.75, min(1.50, bucketCVR/baselineCVR))
}

// IdentityFitInput describes first-party structured asset traits used to score S_identity_fit.
type IdentityFitInput struct {
	BodyPresetID      string
	IdentityKind      string
	DetectedFraming   string
	StylingPrefTags   []string
	Framing           string
	MotionIntensity   string
	RemakeFeasibility float64
	AestheticStyles   []string
	OutfitTags        []string
	SceneTags         []string
}

// ComputeIdentityFitScore returns first-party template suitability in [0, 1].
// Returns neutral 0.5 when no structured body preset, identity asset, framing, or styling history is present.
func ComputeIdentityFitScore(in IdentityFitInput) float64 {
	body := NormalizeFemaleBodyPresetID(in.BodyPresetID)
	kind := NormalizeIdentityKind(in.IdentityKind)
	detectedFraming := NormalizeTemplateFraming(in.DetectedFraming)
	if body == "" && (kind == "" || kind == IdentityKindNone) && detectedFraming == "" && len(in.StylingPrefTags) == 0 {
		return 0.5
	}

	score := 0.5
	framing := strings.ToLower(strings.TrimSpace(in.Framing))
	motion := strings.ToLower(strings.TrimSpace(in.MotionIntensity))
	feas := in.RemakeFeasibility
	if feas <= 0 {
		feas = 0.80
	}

	// Objective non-decaying framing match from uploaded creator screenshot.
	normFraming := NormalizeTemplateFraming(framing)
	if detectedFraming != "" && normFraming != "" {
		if detectedFraming == normFraming {
			score += 0.12
		} else if (detectedFraming == "half_body" && normFraming == "closeup") || (detectedFraming == "closeup" && normFraming == "half_body") {
			score += 0.04
		} else if (detectedFraming == "closeup" && normFraming == "full_body") || (detectedFraming == "full_body" && normFraming == "closeup") {
			score -= 0.08
		}
	}

	// Dimension 1: body preset vs framing and motion intensity.
	switch body {
	case "female_158_petite":
		if framing == "closeup" || framing == "half_body" {
			score += 0.16
		} else if framing == "full_body" && motion == "high" {
			score -= 0.14
		}
	case "female_175_tall":
		if framing == "full_body" {
			score += 0.18
		} else if framing == "closeup" {
			score -= 0.04
		}
	case "female_164_curvy":
		if framing == "half_body" && motion != "high" {
			score += 0.14
		} else if motion == "high" && framing == "full_body" {
			score -= 0.08
		}
	case "female_164_standard", "female_168_balanced":
		if framing == "half_body" || framing == "full_body" {
			score += 0.08
		}
	}

	// Dimension 2: asset completeness vs remake feasibility.
	switch kind {
	case IdentityKindSinglePhoto:
		if feas >= 0.80 && !(framing == "full_body" && motion == "high") {
			score += 0.14
		} else if framing == "full_body" && motion == "high" {
			score -= 0.18
		} else if feas < 0.75 {
			score -= 0.12
		}
	case IdentityKindModule:
		if framing == "full_body" || motion == "high" {
			score += 0.14
		} else {
			score += 0.06
		}
	}

	// Dimension 3: in-app styling tag affinity.
	if len(in.StylingPrefTags) > 0 {
		prefSet := make(map[string]bool, len(in.StylingPrefTags))
		for _, tag := range NormalizeExploreTags(in.StylingPrefTags) {
			prefSet[tag] = true
		}
		hits := 0
		for _, candidate := range in.AestheticStyles {
			if prefSet[candidate] {
				hits++
			}
		}
		for _, candidate := range in.OutfitTags {
			if prefSet[candidate] {
				hits++
			}
		}
		for _, candidate := range in.SceneTags {
			if prefSet[candidate] {
				hits++
			}
		}
		if hits > 0 {
			score += min(0.18, float64(hits)*0.07)
		}
	}

	return max(0.0, min(1.0, score))
}

// FeedCandidate represents one validated explore template with recommendation features.
type FeedCandidate struct {
	ID                     string
	Title                  string
	Description            string
	Prompt                 string
	Mode                   string
	VideoURL               string
	ThumbPath              string
	ThumbKey               string
	DurationSec            int
	Category               string
	Tags                   []string
	ActionTypes            []string
	AestheticStyles        []string
	OutfitTags             []string
	SceneTags              []string
	UseCases               []string
	Framing                string
	MotionIntensity        string
	DurationBucket         string
	IsFemaleSolo           bool
	RemakeFeasibility      float64
	SourceCreatorKey       string
	PoolStage              string
	ColdStartScopeType     string
	ColdStartTargetUserIDs []int
	ColdStartTargetTags    []string
	BayesianCVR            float64
	Impressions7d          int64
	RemakeSubmits7d        int64
	CreatedAt              int64
	UpdatedAt              int64
	IsEditorial            bool
	EditorialPriority      int
	VideoMetaJSON          string
}

// SessionRealtimeSignal mirrors client-sent recent interaction signals for in-session reranking.
type SessionRealtimeSignal struct {
	EventType  string   `json:"event_type"`
	TsMs       int64    `json:"ts_ms"`
	TemplateID string   `json:"template_id,omitempty"`
	Category   string   `json:"category,omitempty"`
	Tags       []string `json:"tags,omitempty"`
}

// FeedAssemblyInput contains all user and catalog state needed to produce one explore feed page.
type FeedAssemblyInput struct {
	UserID                   int
	IsGuest                  bool
	Category                 string
	PageSize                 int
	SeenIDs                  map[string]bool
	CreatorRole              string
	CreatorTrack             string
	BodyPresetID             string
	IdentityKind             string
	DetectedFraming          string
	OnboardingTags           []string
	InferredStyleTags        []string
	CombinedTagWeights       map[string]float64
	ImportTagBoost           map[string]float64
	StylingPrefTags          []string
	FavoriteTemplateIDs      map[string]bool
	DislikedTemplateIDs      map[string]bool
	DislikedTags             map[string]bool
	Remade7dTemplateIDs      map[string]bool
	Fatigued72hTemplateIDs   map[string]bool
	PendingPushbackIDs       []string
	ExhaustedEditorialIDs    map[string]bool
	TotalRemakeSubmits       int
	ActiveInteractions30d    int
	SessionSignals           []SessionRealtimeSignal
	Candidates               []FeedCandidate
	BaselineCVR              float64
	EditorialMaxPerPage      int
	EditorialMatureTargetPct int
	Now                      time.Time
}

// FeedAssemblyItem is one ranked output item annotated with its serving channel.
type FeedAssemblyItem struct {
	Candidate     FeedCandidate
	SourceChannel string
	Score         float64
}

// FeedAssemblyResult holds the assembled page and bookkeeping for attribution & one-time pushback.
type FeedAssemblyResult struct {
	FeedMode            string
	Items               []FeedAssemblyItem
	HasMore             bool
	ConsumedPushbackIDs []string
}

// ComputeRankScore evaluates the locked Phase 1 linear scoring formula.
func ComputeRankScore(cand FeedCandidate, in FeedAssemblyInput, sessionTagShift map[string]float64, sessionCatShift map[string]float64) float64 {
	// Weighted tag affinity S_tag divided by sqrt(|T_i|).
	tagWeightSum := 0.0
	tagCount := 0
	for _, a := range cand.AestheticStyles {
		tagCount++
		tagWeightSum += 1.2 * in.CombinedTagWeights[a]
	}
	for _, act := range cand.ActionTypes {
		tagCount++
		tagWeightSum += 1.1 * in.CombinedTagWeights[act]
	}
	for _, o := range cand.OutfitTags {
		tagCount++
		tagWeightSum += 0.8 * in.CombinedTagWeights[o]
	}
	for _, s := range cand.SceneTags {
		tagCount++
		tagWeightSum += 0.8 * in.CombinedTagWeights[s]
	}
	sTag := 0.0
	if tagCount > 0 {
		sTag = tagWeightSum / math.Sqrt(float64(tagCount))
	}
	// Soft onboarding style prior decays smoothly as real interactions accumulate.
	priorDecay := ComputeOnboardingPriorDecay(in.ActiveInteractions30d)
	matchedExplicitPrior := false
	for _, ob := range in.OnboardingTags {
		if slices.Contains(cand.AestheticStyles, ob) || slices.Contains(cand.Tags, ob) {
			sTag += 0.35 * priorDecay
			matchedExplicitPrior = true
			break
		}
	}
	if !matchedExplicitPrior {
		for _, inf := range in.InferredStyleTags {
			if slices.Contains(cand.AestheticStyles, inf) || slices.Contains(cand.Tags, inf) {
				sTag += 0.25 * priorDecay
				break
			}
		}
	}

	// Import boost S_import.
	sImport := 0.0
	if len(in.ImportTagBoost) > 0 {
		for _, tag := range allCandidateTags(cand) {
			if w := in.ImportTagBoost[tag]; w > sImport {
				sImport = min(1.0, w/14.0)
			}
		}
	}

	// Bayesian smoothed conversion S_conv.
	sConv := cand.BayesianCVR
	if sConv <= 0 {
		sConv = ComputeBayesianCVR(cand.RemakeSubmits7d, cand.Impressions7d, in.BaselineCVR)
	}
	// Normalize CVR into roughly [0, 1] relative to 15% high benchmark.
	sConvNorm := min(1.0, sConv/0.15)

	// First-party S_identity_fit.
	sIdentity := ComputeIdentityFitScore(IdentityFitInput{
		BodyPresetID:      in.BodyPresetID,
		IdentityKind:      in.IdentityKind,
		DetectedFraming:   in.DetectedFraming,
		StylingPrefTags:   in.StylingPrefTags,
		Framing:           cand.Framing,
		MotionIntensity:   cand.MotionIntensity,
		RemakeFeasibility: cand.RemakeFeasibility,
		AestheticStyles:   cand.AestheticStyles,
		OutfitTags:        cand.OutfitTags,
		SceneTags:         cand.SceneTags,
	})

	// Freshness S_fresh decays over 14 days.
	nowSec := in.Now.Unix()
	ageHours := 0.0
	if cand.CreatedAt > 0 && nowSec > cand.CreatedAt {
		ageHours = float64(nowSec-cand.CreatedAt) / 3600.0
	}
	sFresh := math.Exp(-ageHours / (24.0 * 7.0))

	// Time-of-day and creator-role context S_ctx.
	sCtx := 0.0
	if roleCats, ok := rolePreferredCategories[in.CreatorRole]; ok && slices.Contains(roleCats, cand.Category) {
		sCtx += 0.35
	}
	if roleUses, ok := roleDefaultUseCases[in.CreatorRole]; ok {
		for _, uc := range cand.UseCases {
			if slices.Contains(roleUses, uc) {
				sCtx += 0.25
				break
			}
		}
	}
	local := in.Now.In(shanghaiTZ)
	minuteOfDay := local.Hour()*60 + local.Minute()
	if in.CreatorRole == "live_streamer" && minuteOfDay >= 16*60 && minuteOfDay <= 19*60+30 {
		if cand.DurationBucket == DurationBucketShort || slices.Contains(cand.UseCases, "pre_live_warmup") {
			sCtx += 0.40
		}
	}
	sCtx = min(1.0, sCtx)

	// Fatigue and negative feedback penalties P_fatigue.
	pFatigue := 0.0
	if in.Remade7dTemplateIDs[cand.ID] {
		pFatigue += 0.8
	}
	if in.Fatigued72hTemplateIDs[cand.ID] {
		pFatigue += 0.5
	}
	if in.FavoriteTemplateIDs[cand.ID] && (in.Category == "" || in.Category == FeedCategoryRecommended) {
		pFatigue += 0.4
	}
	for _, tag := range allCandidateTags(cand) {
		if in.DislikedTags[tag] {
			pFatigue += 0.35
			break
		}
	}

	// Real-time session signal shift.
	sSession := sessionCatShift[cand.Category]
	for _, tag := range allCandidateTags(cand) {
		sSession += sessionTagShift[tag]
	}
	sSession = max(-0.8, min(0.8, sSession))

	bExplore := 0.0
	if len(in.CombinedTagWeights) > 0 && cand.BayesianCVR >= in.BaselineCVR {
		touched := false
		for _, a := range cand.AestheticStyles {
			if in.CombinedTagWeights[a] > 0.15 {
				touched = true
				break
			}
		}
		if !touched {
			bExplore = 0.08
		}
	}

	return 0.30*sTag + 0.22*sImport + 0.18*sConvNorm + 0.12*sIdentity + 0.08*sFresh + 0.10*sCtx + bExplore - pFatigue + sSession
}

func allCandidateTags(c FeedCandidate) []string {
	out := make([]string, 0, len(c.Tags)+len(c.ActionTypes)+len(c.AestheticStyles)+len(c.OutfitTags)+len(c.SceneTags))
	out = append(out, c.Tags...)
	out = append(out, c.ActionTypes...)
	out = append(out, c.AestheticStyles...)
	out = append(out, c.OutfitTags...)
	out = append(out, c.SceneTags...)
	return out
}

func userMatchesColdStartScope(cand FeedCandidate, userID int, userTags map[string]bool, userRole string) bool {
	if cand.PoolStage != PoolStageColdStart {
		return true
	}
	if userID > 0 && slices.Contains(cand.ColdStartTargetUserIDs, userID) {
		return true
	}
	switch cand.ColdStartScopeType {
	case ColdStartScopeGlobal:
		return true
	case ColdStartScopeAestheticBucket:
		if len(userTags) == 0 && userRole == "" {
			return false
		}
		for _, a := range cand.AestheticStyles {
			if userTags[a] {
				return true
			}
		}
		if roleCats, ok := rolePreferredCategories[userRole]; ok && slices.Contains(roleCats, cand.Category) {
			return true
		}
		return false
	default: // narrow_tag
		if len(cand.ColdStartTargetTags) == 0 {
			return false
		}
		for _, t := range cand.ColdStartTargetTags {
			if userTags[t] {
				return true
			}
		}
		return false
	}
}

func buildSessionShifts(signals []SessionRealtimeSignal) (tagShift, catShift map[string]float64, disliked map[string]bool) {
	tagShift = map[string]float64{}
	catShift = map[string]float64{}
	disliked = map[string]bool{}
	limit := min(len(signals), MaxSessionSignals)
	start := len(signals) - limit
	for _, sig := range signals[start:] {
		if sig.EventType == "dislike_template" && sig.TemplateID != "" {
			disliked[strings.TrimSpace(sig.TemplateID)] = true
			continue
		}
		var delta float64
		switch sig.EventType {
		case "remake_click", "preview_loop_ge2":
			delta = 0.25
		case "preview_complete":
			delta = 0.15
		case "template_open":
			delta = 0.08
		case "category_select":
			delta = 0.06
		case "quick_skip":
			delta = -0.22
		case "dislike_tag":
			delta = -0.45
		default:
			continue
		}
		if cat := strings.ToLower(strings.TrimSpace(sig.Category)); cat != "" {
			catShift[cat] += delta
		}
		for _, rawTag := range sig.Tags {
			if t := strings.ToLower(strings.TrimSpace(rawTag)); t != "" {
				tagShift[t] += delta
			}
		}
	}
	return tagShift, catShift, disliked
}

func computeChannelQuotas(pageSize int, isColdStart bool, editorialMaxPerPage, editorialMaturePct int, availableEditorial int) map[string]int {
	if pageSize <= 0 {
		pageSize = DefaultExplorePageSize
	}
	if editorialMaxPerPage <= 0 {
		editorialMaxPerPage = DefaultEditorialMaxPage
	}
	if editorialMaturePct <= 0 || editorialMaturePct > 10 {
		editorialMaturePct = 10
	}

	var pPct, tPct, lPct, ePct, xPct int
	if isColdStart {
		pPct, tPct, lPct, ePct, xPct = 30, 35, 15, 10, 10
	} else {
		ePct = editorialMaturePct
		pPct = 45 + (10 - ePct)
		tPct, lPct, xPct = 20, 15, 10
	}

	edTarget := int(math.Round(float64(pageSize) * float64(ePct) / 100.0))
	edTarget = min(edTarget, editorialMaxPerPage)
	edTarget = min(edTarget, availableEditorial)
	if edTarget < 0 {
		edTarget = 0
	}

	// Reallocate unused editorial quota 2:1 to personalized and trending.
	fullEdTarget := min(int(math.Round(float64(pageSize)*float64(ePct)/100.0)), editorialMaxPerPage)
	unusedEd := max(0, fullEdTarget-edTarget)
	pBonus := (unusedEd * 2) / 3
	tBonus := unusedEd - pBonus

	quotas := map[string]int{
		SourceChannelPersonalized: int(math.Round(float64(pageSize)*float64(pPct)/100.0)) + pBonus,
		SourceChannelTrending:     int(math.Round(float64(pageSize)*float64(tPct)/100.0)) + tBonus,
		SourceChannelLatest:       int(math.Round(float64(pageSize) * float64(lPct) / 100.0)),
		SourceChannelEditorial:    edTarget,
		SourceChannelExplore:      int(math.Round(float64(pageSize) * float64(xPct) / 100.0)),
	}
	// Adjust personalized to make the total match pageSize exactly.
	total := 0
	for _, v := range quotas {
		total += v
	}
	quotas[SourceChannelPersonalized] = max(0, quotas[SourceChannelPersonalized]+(pageSize-total))
	return quotas
}

// AssembleExploreFeedPage builds one deterministic, diverse, guardrailed explore feed page.
func AssembleExploreFeedPage(in FeedAssemblyInput) FeedAssemblyResult {
	if in.Now.IsZero() {
		in.Now = time.Now()
	}
	if in.PageSize <= 0 {
		in.PageSize = DefaultExplorePageSize
	}
	in.PageSize = max(MinExplorePageSize, min(MaxExplorePageSize, in.PageSize))
	if in.BaselineCVR <= 0 {
		in.BaselineCVR = DefaultBayesianBaseP0
	}
	if in.EditorialMaxPerPage <= 0 {
		in.EditorialMaxPerPage = DefaultEditorialMaxPage
	}
	if in.EditorialMatureTargetPct <= 0 {
		in.EditorialMatureTargetPct = 10
	}
	cat := strings.ToLower(strings.TrimSpace(in.Category))
	if cat == "" || cat == "all" {
		cat = FeedCategoryRecommended
	}

	sessionTagShift, sessionCatShift, sessionDisliked := buildSessionShifts(in.SessionSignals)
	isColdStart := in.IsGuest || (in.TotalRemakeSubmits == 0 && in.ActiveInteractions30d < 10)
	feedMode := FeedModePersonalized
	if in.IsGuest && len(in.SessionSignals) == 0 && len(in.CombinedTagWeights) == 0 {
		feedMode = FeedModeFallbackPopular
	} else if isColdStart {
		feedMode = FeedModeColdStart
	}

	userTags := make(map[string]bool)
	for _, t := range in.OnboardingTags {
		userTags[t] = true
	}
	for _, t := range in.InferredStyleTags {
		userTags[t] = true
	}
	for t, w := range in.CombinedTagWeights {
		if w > 0.05 {
			userTags[t] = true
		}
	}
	for t, w := range in.ImportTagBoost {
		if w > 0 {
			userTags[t] = true
		}
	}

	type scoredCand struct {
		cand  FeedCandidate
		score float64
	}
	eligible := make([]scoredCand, 0, len(in.Candidates))
	coldStartEligible := make([]scoredCand, 0)
	editorialEligible := make([]scoredCand, 0)
	pushbackSet := make(map[string]bool, len(in.PendingPushbackIDs))
	for _, id := range in.PendingPushbackIDs {
		pushbackSet[id] = true
	}

	for _, c := range in.Candidates {
		if !c.IsFemaleSolo || c.PoolStage == PoolStageDemoted {
			continue
		}
		if in.SeenIDs[c.ID] || in.DislikedTemplateIDs[c.ID] || sessionDisliked[c.ID] || in.ExhaustedEditorialIDs[c.ID] {
			continue
		}
		if cat != FeedCategoryRecommended && strings.ToLower(strings.TrimSpace(c.Category)) != cat {
			continue
		}
		if c.IsEditorial && cat == FeedCategoryRecommended {
			// Active editorial campaigns stay exclusively in editorialEligible so organic and
			// cold-start pools cannot bypass index-0 exclusion, the per-page cap, or exhaustion accounting.
			sc := ComputeRankScore(c, in, sessionTagShift, sessionCatShift)
			editorialEligible = append(editorialEligible, scoredCand{cand: c, score: sc})
			continue
		}
		if c.PoolStage == PoolStageColdStart {
			if !userMatchesColdStartScope(c, in.UserID, userTags, in.CreatorRole) && !pushbackSet[c.ID] {
				continue
			}
			sc := ComputeRankScore(c, in, sessionTagShift, sessionCatShift)
			coldStartEligible = append(coldStartEligible, scoredCand{cand: c, score: sc})
			continue
		}
		sc := ComputeRankScore(c, in, sessionTagShift, sessionCatShift)
		eligible = append(eligible, scoredCand{cand: c, score: sc})
	}

	sort.SliceStable(eligible, func(i, j int) bool {
		if eligible[i].score != eligible[j].score {
			return eligible[i].score > eligible[j].score
		}
		if eligible[i].cand.CreatedAt != eligible[j].cand.CreatedAt {
			return eligible[i].cand.CreatedAt > eligible[j].cand.CreatedAt
		}
		return eligible[i].cand.ID < eligible[j].cand.ID
	})
	sort.SliceStable(coldStartEligible, func(i, j int) bool {
		if pushbackSet[coldStartEligible[i].cand.ID] != pushbackSet[coldStartEligible[j].cand.ID] {
			return pushbackSet[coldStartEligible[i].cand.ID]
		}
		if coldStartEligible[i].score != coldStartEligible[j].score {
			return coldStartEligible[i].score > coldStartEligible[j].score
		}
		return coldStartEligible[i].cand.CreatedAt > coldStartEligible[j].cand.CreatedAt
	})
	sort.SliceStable(editorialEligible, func(i, j int) bool {
		if editorialEligible[i].cand.EditorialPriority != editorialEligible[j].cand.EditorialPriority {
			return editorialEligible[i].cand.EditorialPriority > editorialEligible[j].cand.EditorialPriority
		}
		return editorialEligible[i].score > editorialEligible[j].score
	})

	// Build channel pools for 5-dim recommended recall (up to Top 150 total).
	trendingPool := slices.Clone(eligible)
	sort.SliceStable(trendingPool, func(i, j int) bool {
		if trendingPool[i].cand.BayesianCVR != trendingPool[j].cand.BayesianCVR {
			return trendingPool[i].cand.BayesianCVR > trendingPool[j].cand.BayesianCVR
		}
		return trendingPool[i].score > trendingPool[j].score
	})

	latestPool := slices.Clone(eligible)
	sort.SliceStable(latestPool, func(i, j int) bool {
		if latestPool[i].cand.CreatedAt != latestPool[j].cand.CreatedAt {
			return latestPool[i].cand.CreatedAt > latestPool[j].cand.CreatedAt
		}
		return latestPool[i].score > latestPool[j].score
	})

	explorePool := make([]scoredCand, 0, len(eligible))
	for _, sc := range eligible {
		touched := false
		for _, a := range sc.cand.AestheticStyles {
			if in.CombinedTagWeights[a] > 0.15 || slices.Contains(in.OnboardingTags, a) || slices.Contains(in.InferredStyleTags, a) {
				touched = true
				break
			}
		}
		if !touched {
			explorePool = append(explorePool, sc)
		}
	}
	sort.SliceStable(explorePool, func(i, j int) bool {
		if explorePool[i].cand.BayesianCVR != explorePool[j].cand.BayesianCVR {
			return explorePool[i].cand.BayesianCVR > explorePool[j].cand.BayesianCVR
		}
		return explorePool[i].score > explorePool[j].score
	})

	usedIDs := map[string]bool{}
	creatorCounts := map[string]int{}
	editorialUsed := 0
	consumedPushback := make([]string, 0)
	selected := make([]FeedAssemblyItem, 0, in.PageSize)

	canTakeDiversity := func(cand FeedCandidate, strictCreator, strictWindow bool) bool {
		creatorKey := strings.ToLower(strings.TrimSpace(cand.SourceCreatorKey))
		if strictCreator && creatorKey != "" && creatorCounts[creatorKey] >= 1 {
			return false
		}
		if strictWindow {
			winStart := max(0, len(selected)-3)
			aCounts := map[string]int{}
			actCounts := map[string]int{}
			for _, prev := range selected[winStart:] {
				for _, a := range prev.Candidate.AestheticStyles {
					aCounts[a]++
				}
				for _, act := range prev.Candidate.ActionTypes {
					actCounts[act]++
				}
			}
			for _, a := range cand.AestheticStyles {
				if aCounts[a] >= 2 {
					return false
				}
			}
			for _, act := range cand.ActionTypes {
				if actCounts[act] >= 2 {
					return false
				}
			}
		}
		return true
	}

	pickFromPool := func(pool []scoredCand, ch string, allowIndex0 bool) bool {
		if ch == SourceChannelEditorial && editorialUsed >= in.EditorialMaxPerPage {
			return false
		}
		if ch == SourceChannelEditorial && len(selected) == 0 && !allowIndex0 {
			return false
		}
		for _, mode := range []struct {
			strictCreator bool
			strictWindow  bool
		}{
			{true, true},
			{true, false},
			{false, false},
		} {
			for _, sc := range pool {
				if usedIDs[sc.cand.ID] {
					continue
				}
				// Never leak an editorial-only item at index 0 even via fallback loops.
				if ch == SourceChannelEditorial && len(selected) == 0 && !allowIndex0 {
					continue
				}
				if !canTakeDiversity(sc.cand, mode.strictCreator, mode.strictWindow) {
					continue
				}
				usedIDs[sc.cand.ID] = true
				if creatorKey := strings.ToLower(strings.TrimSpace(sc.cand.SourceCreatorKey)); creatorKey != "" {
					creatorCounts[creatorKey]++
				}
				if ch == SourceChannelEditorial {
					editorialUsed++
				}
				selected = append(selected, FeedAssemblyItem{
					Candidate:     sc.cand,
					SourceChannel: ch,
					Score:         sc.score,
				})
				return true
			}
		}
		return false
	}

	// Step 1: One-time pushback items into Top 6 (indices 0..5).
	pushbackPool := make([]scoredCand, 0)
	for _, sc := range coldStartEligible {
		if pushbackSet[sc.cand.ID] {
			pushbackPool = append(pushbackPool, sc)
		}
	}
	for _, sc := range eligible {
		if pushbackSet[sc.cand.ID] {
			pushbackPool = append(pushbackPool, sc)
		}
	}
	for len(selected) < min(6, in.PageSize) && len(pushbackPool) > 0 {
		before := len(selected)
		if !pickFromPool(pushbackPool, SourceChannelLatest, true) {
			break
		}
		if len(selected) > before {
			consumedPushback = append(consumedPushback, selected[len(selected)-1].Candidate.ID)
		}
	}

	if cat != FeedCategoryRecommended {
		// Category tab: fill with personalized, then trending, then latest, then matching cold-start.
		for len(selected) < in.PageSize {
			if pickFromPool(eligible, SourceChannelPersonalized, true) {
				continue
			}
			if pickFromPool(coldStartEligible, SourceChannelLatest, true) {
				continue
			}
			break
		}
	} else {
		quotas := computeChannelQuotas(in.PageSize, isColdStart, in.EditorialMaxPerPage, in.EditorialMatureTargetPct, len(editorialEligible))
		taken := map[string]int{
			SourceChannelLatest: len(selected),
		}
		if len(selected) == 0 {
			// Guarantee position 1 (index 0) is never editorial.
			if quotas[SourceChannelPersonalized] > 0 && pickFromPool(eligible, SourceChannelPersonalized, false) {
				taken[SourceChannelPersonalized]++
			} else if !pickFromPool(trendingPool, SourceChannelTrending, false) {
				pickFromPool(latestPool, SourceChannelLatest, false)
			} else {
				taken[SourceChannelTrending]++
			}
		}

		// Schedule remaining slots in balanced order; cold-start items enter slots 5-12 (indices 4..11).
		channelOrder := []struct {
			ch   string
			pool []scoredCand
		}{
			{SourceChannelPersonalized, eligible},
			{SourceChannelTrending, trendingPool},
			{SourceChannelLatest, latestPool},
			{SourceChannelExplore, explorePool},
			{SourceChannelEditorial, editorialEligible},
		}

		coldInserted := 0
		for len(selected) < in.PageSize {
			pos := len(selected)
			// Targeted cold-start slot placement strictly in positions 5-12 (indices 4..11).
			if pos >= 4 && pos <= 11 && coldInserted < 2 && len(coldStartEligible) > 0 {
				if pickFromPool(coldStartEligible, SourceChannelLatest, true) {
					coldInserted++
					taken[SourceChannelLatest]++
					continue
				}
			}
			progressed := false
			for _, entry := range channelOrder {
				if taken[entry.ch] >= quotas[entry.ch] {
					continue
				}
				if entry.ch == SourceChannelEditorial && pos == 0 {
					continue
				}
				if pickFromPool(entry.pool, entry.ch, false) {
					taken[entry.ch]++
					progressed = true
					if len(selected) >= in.PageSize {
						break
					}
				}
			}
			if !progressed {
				break
			}
		}

		// Small-pool tiered fallback: fill any unfilled slots with remaining eligible non-editorial items.
		for len(selected) < in.PageSize {
			if pickFromPool(eligible, SourceChannelPersonalized, true) {
				continue
			}
			if pickFromPool(trendingPool, SourceChannelTrending, true) {
				continue
			}
			if pickFromPool(coldStartEligible, SourceChannelLatest, true) {
				continue
			}
			break
		}
	}

	remaining := 0
	for _, sc := range eligible {
		if !usedIDs[sc.cand.ID] {
			remaining++
		}
	}
	for _, sc := range coldStartEligible {
		if !usedIDs[sc.cand.ID] {
			remaining++
		}
	}

	return FeedAssemblyResult{
		FeedMode:            feedMode,
		Items:               selected,
		HasMore:             remaining > 0,
		ConsumedPushbackIDs: consumedPushback,
	}
}
