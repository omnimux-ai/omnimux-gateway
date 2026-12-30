package apimart

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
)

// Video ModelPrice is USD per second for the model base tier (APIMart after_discount / 0.7).
// EstimateBilling multiplies by seconds and optional tier ratio (resolution / mode).
//
// Rate tables: APIMart pricing page after_discount USD/s (2026-08-09).

const (
	defaultVideoSeconds        = 5
	happywanMaxDurationSeconds = 45
)

// seedance-2-0 base = 480P cost 0.066 → sell ModelPrice = 0.066/0.7
// seedance-2-0-fast base = 480P cost 0.05312
// seedance-2-5 base = default 0.216
// kling-v2-6 base = default 0.0368
// kling-v3 base = default 0.0672

var seedance20Rates = map[string]float64{
	"480p":        0.066,
	"480p-input":  0.04,
	"720p":        0.142,
	"720p-input":  0.08584,
	"1080p":       0.3544,
	"1080p-input": 0.21568,
	"4k":          0.722,
	"4k-input":    0.44432,
}

var seedance20FastRates = map[string]float64{
	"480p":       0.05312,
	"480p-input": 0.0316,
	"720p":       0.11416,
	"720p-input": 0.0684,
}

var seedance20MiniRates = map[string]float64{
	"480p":       0.01056,
	"480p-input": 0.0064,
	"720p":       0.02288,
	"720p-input": 0.01384,
}

var seedance25Rates = map[string]float64{
	"default":    0.216,
	"480p":       0.09608,
	"480p-input": 0.0576,
	"720p":       0.216,
	"720p-input": 0.1296,
}

// seedance-2-5-flash base = default (720p) 0.14192
// APIMart pricing page Gold USD/s (2026-11-26): 720p 0.14192 / 720p-input 0.0864 / 480p 0.06312 / 480p-input 0.0384.
var seedance25FlashRates = map[string]float64{
	"default":    0.14192,
	"480p":       0.06312,
	"480p-input": 0.0384,
	"720p":       0.14192,
	"720p-input": 0.0864,
}

var seedance26Rates = map[string]float64{
	"default":     0.25272,
	"720p":        0.25272,
	"720p-input":  0.1512,
	"1080p":       0.62208,
	"1080p-input": 0.37424,
	"4k":          1.01088,
	"4k-input":    0.62208,
}

// seedance-2-6-flash base = default (720p) 0.08122 (pricing table Gold USD/s, 2026-12-30).
var seedance26FlashRates = map[string]float64{
	"default":     0.08122,
	"480p":        0.03994,
	"480p-input":  0.02458,
	"720p":        0.08122,
	"720p-input":  0.04838,
	"1080p":       0.16326,
	"1080p-input": 0.09722,
}

var klingV26Rates = map[string]float64{
	"default":         0.0368,
	"pro":             0.0625,
	"pro-sound":       0.125,
	"pro-sound-voice": 0.15,
}

var klingV3Rates = map[string]float64{
	"default":   0.0672,
	"pro":       0.0896,
	"sound":     0.1008,
	"pro-sound": 0.1344,
	"4k":        0.42856,
	"4k-sound":  0.42856,
}

// kling-4-5 base = default (1080p) 0.19853; APIMart Gold USD/s (2026-12-23): 480p 0.05294 / 1080p 0.19853.
var kling45Rates = map[string]float64{
	"default": 0.19853,
	"480p":    0.05294,
	"1080p":   0.19853,
}

// muse-video-2-0 base = default (720p) 0.012; verified 720p rate 0.012 USD/s.
var muse20Rates = map[string]float64{
	"default": 0.012,
	"720p":    0.012,
}

// wan-3.0 public ModelPrice anchors the official wan3.0-video standard 1080P
// list price (¥1.20/s). EvoLink exposes the same capability across 480P/720P/
// 1080P and bills each resolution at the official Alibaba ratio; the ratios
// below apply to EvoLink's upstream SKUs only. Pidoi's fixed-resolution SKUs
// (wan30-720p / wan30-1080p-fast) deliberately do not match these names and
// keep their existing group-ratio pricing.
// The Prime group reuses this table with a 1.5 group ratio: official Prime is
// exactly 1.5x the Standard list price at every resolution.
var wan30Rates = map[string]float64{
	"480p":  0.25,
	"720p":  0.5,
	"1080p": 1.0,
}

// happywan Standard bills input and output video seconds symmetrically at
// output resolution rates in 0.25 : 0.5 : 1.0 (default 1080P = 1.0).
var happywanRates = map[string]float64{
	"480p":  0.25,
	"720p":  0.5,
	"1080p": 1.0,
}

// EstimateVideoBilling exposes the adapter's own duration and resolution tier
// factors so a product surface can show the same amount the pre-charge will use
// instead of duplicating the rate tables. It does not mutate billing state.
func EstimateVideoBilling(modelName string, raw map[string]any) (map[string]float64, error) {
	return estimateVideoBilling(modelName, raw)
}

func estimateVideoBilling(modelName string, raw map[string]any) (map[string]float64, error) {
	return estimateVideoBillingWithRateModel(modelName, modelName, raw)
}

func estimateVideoBillingWithRateModel(modelName, rateModel string, raw map[string]any) (map[string]float64, error) {
	ratios, _, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, modelName, rateModel, raw)
	return ratios, err
}

// estimateVideoBillingWithPolicy validates the channel tier billing policy and
// duration bounds, then optionally applies the built-in tier table for preset
// channels. Channels configured with video_tier_billing_policy="none" bill by
// duration only (tier=1) so group pricing never double-discounts.
func estimateVideoBillingWithPolicy(policy, modelName, rateModel string, raw map[string]any) (map[string]float64, bool, error) {
	return estimateVideoBillingWithPolicyAndAudio(policy, modelName, rateModel, raw, 0)
}

func omniHumanReserveSeconds(audioSec float64) (float64, error) {
	if math.IsNaN(audioSec) || math.IsInf(audioSec, 0) || audioSec < 4 || audioSec > 300 {
		return 0, fmt.Errorf("audio duration %.2fs is out of range [4, 300] for omnihuman-2-0", audioSec)
	}
	return math.Ceil(audioSec) + 1, nil
}

func estimateVideoBillingWithPolicyAndAudio(policy, modelName, rateModel string, raw map[string]any, probedAudioSec float64) (map[string]float64, bool, error) {
	effectivePolicy, err := (&kitdto.ChannelOtherSettings{VideoTierBillingPolicy: policy}).EffectiveVideoTierBillingPolicy()
	if err != nil {
		return nil, false, err
	}

	canonical, hasCanonical := canonicalPhaseOneVideoModel(modelName)
	rateCanonical, hasRateCanonical := canonicalPhaseOneVideoModel(rateModel)
	if (hasCanonical && canonical == "omnihuman-2-0") || (hasRateCanonical && rateCanonical == "omnihuman-2-0") {
		reserveSec, err := omniHumanReserveSeconds(probedAudioSec)
		if err != nil {
			return nil, false, err
		}
		if reserveSec > float64(relaycommon.MaxTaskDurationSeconds) {
			return nil, false, fmt.Errorf("duration must be -1 or between 1 and %d", relaycommon.MaxTaskDurationSeconds)
		}
		return map[string]float64{"seconds": reserveSec}, true, nil
	}

	sec, err := parseDurationSeconds(raw)
	if err != nil {
		return nil, false, err
	}
	autoDuration := false
	isHappyWan := hasCanonical && canonical == "happywan"
	isSeedance26Flash := hasCanonical && canonical == "seedance-2-6-flash"
	if isHappyWan && sec == 0 {
		// HappyWan's documented upstream default when duration is omitted is -1
		// (smart duration up to 45s), so omitted-duration requests hold the 45s
		// cap (or 90s with video input) with AutoDurationBilling enabled.
		sec = -1
	} else if isSeedance26Flash && sec == 0 && isSeedanceVideoEditRequest(raw) {
		// Video edit follows source video duration up to 30s; hold the cap when
		// duration is omitted and settle from actual upstream cost on completion.
		sec = -1
	}
	if sec == -1 {
		if !hasCanonical || (canonical != "seedance-2-5" && canonical != "seedance-2-5-flash" && canonical != "seedance-2-6" && canonical != "seedance-2-6-flash" && canonical != "wan-3.0" && canonical != "happywan") {
			return nil, false, fmt.Errorf("duration -1 is not supported by %s", modelName)
		}
		// Seedance/Wan pre-authorize their documented 30s cap; HappyWan caps output at 45s.
		if isHappyWan {
			sec = happywanMaxDurationSeconds
		} else {
			sec = 30
		}
		autoDuration = true
	} else if sec <= 0 {
		sec = defaultVideoSeconds
	} else if isHappyWan && (sec < 2 || sec > happywanMaxDurationSeconds) {
		return nil, false, fmt.Errorf("duration must be -1 or an integer from 2 to %d for %s", happywanMaxDurationSeconds, modelName)
	} else if hasCanonical && (canonical == "magi-2" || canonical == "magi-2-5") && (sec < 4 || sec > 30) {
		return nil, false, fmt.Errorf("duration must be an integer from 4 to 30 for %s", modelName)
	} else if hasCanonical && canonical == "kling-4-5" && (sec < 3 || sec > 45) {
		return nil, false, fmt.Errorf("duration must be an integer from 3 to 45 for %s", modelName)
	} else if hasCanonical && canonical == "muse-video-2-0" && (sec < 4 || sec > 30) {
		return nil, false, fmt.Errorf("duration must be an integer from 4 to 30 for %s", modelName)
	}
	if isHappyWan && hasVideoInput(raw) {
		sec += happywanMaxDurationSeconds
		autoDuration = true
	} else if hasCanonical && (canonical == "magi-2-5" || canonical == "seedance-2-6-flash") && hasVideoInput(raw) {
		autoDuration = true
	}
	if sec > relaycommon.MaxTaskDurationSeconds {
		return nil, false, fmt.Errorf("duration must be -1 or between 1 and %d", relaycommon.MaxTaskDurationSeconds)
	}

	out := map[string]float64{"seconds": float64(sec)}
	if effectivePolicy == kitdto.VideoTierBillingPolicyNone {
		if _, err := extractVideoUsageFacts(modelName, rateModel, raw, float64(sec)); err != nil {
			return nil, false, err
		}
		return out, autoDuration, nil
	}

	tier, err := resolveTierRatio(rateModel, raw)
	if err != nil {
		return nil, false, err
	}
	if tier != 1 {
		out["tier"] = tier
	}
	return out, autoDuration, nil
}

func isSeedanceVideoEditRequest(raw map[string]any) bool {
	if raw == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(asString(raw["operation"])), opVideoEdit) ||
		strings.EqualFold(strings.TrimSpace(asString(raw["omni_reference_task_type"])), "edit")
}

func parseDurationSeconds(raw map[string]any) (int, error) {
	if raw == nil {
		return 0, nil
	}
	for _, key := range []string{"duration", "seconds"} {
		if v, ok := raw[key]; ok && v != nil {
			n, err := anyToInt(v)
			if err != nil {
				return 0, fmt.Errorf("%s must be a positive integer: %w", key, err)
			}
			if n < -1 || n > relaycommon.MaxTaskDurationSeconds {
				return 0, fmt.Errorf("%s must be -1 or between 1 and %d", key, relaycommon.MaxTaskDurationSeconds)
			}
			return n, nil
		}
	}
	return 0, nil
}

func anyToInt(v any) (int, error) {
	switch t := v.(type) {
	case int:
		return t, nil
	case int64:
		if t < math.MinInt || t > math.MaxInt {
			return 0, fmt.Errorf("integer out of range")
		}
		return int(t), nil
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) || t != math.Trunc(t) {
			return 0, fmt.Errorf("must be an integer")
		}
		if t < -1e15 || t > 1e15 {
			return 0, fmt.Errorf("integer out of range")
		}
		return int(t), nil
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, nil
		}
		return strconv.Atoi(s)
	default:
		return 0, fmt.Errorf("unsupported type %T", v)
	}
}

func parseFiniteSeconds(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		if !math.IsNaN(t) && !math.IsInf(t, 0) {
			return t, true
		}
	case float32:
		f := float64(t)
		if !math.IsNaN(f) && !math.IsInf(f, 0) {
			return f, true
		}
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	case uint:
		return float64(t), true
	case uint64:
		return float64(t), true
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, false
		}
		if parsed, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(parsed) && !math.IsInf(parsed, 0) {
			return parsed, true
		}
	}
	return 0, false
}

// parseBoundedPositiveSeconds parses a completion-reported duration in seconds
// and accepts only finite values in (0, relaycommon.MaxTaskDurationSeconds].
func parseBoundedPositiveSeconds(v any) (float64, bool) {
	sec, ok := parseFiniteSeconds(v)
	if !ok || sec <= 0 || sec > float64(relaycommon.MaxTaskDurationSeconds) {
		return 0, false
	}
	return sec, true
}

func parseNonNegativeBoundedSeconds(v any, maxSec float64) (float64, bool) {
	sec, ok := parseFiniteSeconds(v)
	if !ok || sec < 0 || sec > maxSec {
		return 0, false
	}
	return sec, true
}

func resolveTierRatio(modelName string, raw map[string]any) (float64, error) {
	m := strings.ToLower(strings.TrimSpace(modelName))
	switch {
	case strings.Contains(m, "seedance-2-6-flash") || strings.Contains(m, "seedance-2.6-flash"):
		return seedanceTierRatio(seedance26FlashRates, "default", raw, false, true)
	case strings.Contains(m, "seedance-2-6") || strings.Contains(m, "seedance-2.6"):
		return seedanceTierRatio(seedance26Rates, "default", raw, false, true)
	case strings.Contains(m, "seedance-2-5-flash") || strings.Contains(m, "seedance-2.5-flash"):
		return seedanceTierRatio(seedance25FlashRates, "default", raw, false, true)
	case strings.Contains(m, "seedance-2-5") || strings.Contains(m, "seedance-2.5"):
		return seedanceTierRatio(seedance25Rates, "default", raw, true, false)
	case strings.Contains(m, "seedance-2-0-fast") || strings.Contains(m, "seedance-2.0-fast"):
		return seedanceTierRatio(seedance20FastRates, "480p", raw, false, false)
	case strings.Contains(m, "seedance-2-0-mini") || strings.Contains(m, "seedance-2.0-mini"):
		return seedanceTierRatio(seedance20MiniRates, "480p", raw, false, false)
	case strings.Contains(m, "seedance-2-0") || strings.Contains(m, "seedance-2.0") || strings.Contains(m, "doubao-seedance-2.0"):
		return seedanceTierRatio(seedance20Rates, "480p", raw, false, false)
	case strings.Contains(m, "magi-2-5") || strings.Contains(m, "magi-2.5"):
		return magi2TierRatio(raw)
	case strings.Contains(m, "magi-2"):
		return magi2TierRatio(raw)
	case strings.Contains(m, "kling-v2-6") || strings.Contains(m, "kling-v2.6"):
		return klingTierRatio(klingV26Rates, "default", raw)
	case strings.Contains(m, "kling-v3"):
		return klingTierRatio(klingV3Rates, "default", raw)
	case strings.Contains(m, "kling-4-5") || strings.Contains(m, "kling-4.5") || strings.Contains(m, "kling-v4.5-preview"):
		return kling45TierRatio(raw)
	case strings.Contains(m, "muse-video-2-0") || strings.Contains(m, "muse-video-2.0") || strings.Contains(m, "muse-video-2-ext"):
		return muse20TierRatio(raw)
	case strings.Contains(m, "wan3.0") || strings.Contains(m, "wan-3.0"):
		return wan30TierRatio(raw)
	case m == "happywan":
		return happywanTierRatio(raw)
	default:
		// Unknown video model: charge duration only (tier=1). Safer than inventing rates.
		return 1, nil
	}
}

func extractVideoUsageFacts(originModel, rateModel string, raw map[string]any, seconds float64) (map[string]any, error) {
	facts := map[string]any{"seconds": seconds}
	modelID := strings.ToLower(strings.TrimSpace(rateModel))
	fallback := strings.ToLower(strings.TrimSpace(originModel))

	matchFamily := func(candidates ...string) bool {
		for _, c := range candidates {
			if strings.Contains(modelID, c) {
				return true
			}
		}
		for _, c := range candidates {
			if strings.Contains(fallback, c) {
				return true
			}
		}
		return false
	}

	res, _ := parseResolution(raw)
	inputLabel := func(videoOnly bool) string {
		has := hasMediaInput(raw)
		if videoOnly {
			has = hasVideoInput(raw)
		}
		if has {
			return "with_input"
		}
		return "none"
	}

	switch {
	case matchFamily("magi-2-5", "magi-2.5"):
		if res != "" && res != "1080p" {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["input_media"] = inputLabel(true)
		facts["stage"] = "estimate"
		facts["credits"] = float64(0)
	case matchFamily("magi-2"):
		// Single 1080p tier; seconds alone drives billing.
	case matchFamily("omnihuman-2-0", "omnihuman-2.0"):
		// Single per-second tier driven by audio/output duration.
	case matchFamily("seedance-2-6-flash", "seedance-2.6-flash"):
		if res == "" || res == "default" {
			res = "720p"
		}
		if !slices.Contains([]string{"480p", "720p", "1080p"}, res) {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["resolution"] = res
		facts["input_media"] = inputLabel(true)
		facts["stage"] = "estimate"
		facts["credits"] = float64(0)
	case matchFamily("seedance-2-6", "seedance-2.6"):
		if res == "" || res == "default" {
			res = "720p"
		}
		if !slices.Contains([]string{"720p", "1080p", "4k"}, res) {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["resolution"] = res
		facts["input_media"] = inputLabel(true)
	case matchFamily("seedance-2-5-flash", "seedance-2.5-flash"):
		if res == "" || res == "default" {
			res = "720p"
		}
		if !slices.Contains([]string{"480p", "720p", "1080p"}, res) {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["resolution"] = res
		facts["input_media"] = inputLabel(true)
	case matchFamily("seedance-2-5", "seedance-2.5"):
		if res == "" || res == "default" {
			res = "720p"
		}
		if !slices.Contains([]string{"480p", "720p", "1080p"}, res) {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["resolution"] = res
		facts["input_media"] = inputLabel(false)
	case matchFamily("seedance-2-0-fast", "seedance-2.0-fast", "seedance-2-0-mini", "seedance-2.0-mini"):
		if res == "" || res == "default" {
			res = "480p"
		}
		if !slices.Contains([]string{"480p", "720p"}, res) {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["resolution"] = res
		facts["input_media"] = inputLabel(false)
	case matchFamily("seedance-2-0", "seedance-2.0", "doubao-seedance-2.0"):
		if res == "" || res == "default" {
			res = "480p"
		}
		if !slices.Contains([]string{"480p", "720p", "1080p", "4k"}, res) {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["resolution"] = res
		facts["input_media"] = inputLabel(false)
	case matchFamily("wan3.0", "wan-3.0"):
		if res == "" || res == "default" {
			res = "720p"
		}
		upper, ok := uppercaseVideoResolution(res)
		if !ok {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["resolution"] = upper
	case modelID == "happywan" || fallback == "happywan":
		if res == "" {
			res = "1080p"
		}
		upper, ok := uppercaseVideoResolution(res)
		if !ok {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["resolution"] = upper
	case matchFamily("kling-v2-6", "kling-v2.6"):
		mode := parseKlingMode(raw)
		if mode == "sound" {
			mode = "pro-sound"
		}
		if _, ok := klingV26Rates[mode]; !ok {
			return nil, fmt.Errorf("unsupported kling mode/quality %q", mode)
		}
		facts["mode"] = mode
	case matchFamily("kling-v3"):
		mode := parseKlingMode(raw)
		if _, ok := klingV3Rates[mode]; !ok {
			return nil, fmt.Errorf("unsupported kling mode/quality %q", mode)
		}
		facts["mode"] = mode
	case matchFamily("kling-4-5", "kling-4.5", "kling-v4.5-preview"):
		if res == "" || res == "default" {
			res = "1080p"
		}
		if res != "480p" && res != "1080p" {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["resolution"] = res
	case matchFamily("muse-video-2-0", "muse-video-2.0", "muse-video-2-ext"):
		if res == "" || res == "default" {
			res = "720p"
		}
		if res != "720p" {
			return nil, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		facts["resolution"] = res
	}
	return facts, nil
}

func magi2TierRatio(raw map[string]any) (float64, error) {
	res, explicit := parseResolution(raw)
	if explicit && res != "1080p" {
		return 0, fmt.Errorf("unsupported resolution %q for this model", res)
	}
	return 1, nil
}

func wan30TierRatio(raw map[string]any) (float64, error) {
	resolution, explicit := parseResolution(raw)
	key := resolution
	if key == "" {
		// EvoLink defaults an omitted quality to 720p. Charging the 1080P base
		// here would overcharge every default request.
		key = "720p"
	}
	rate, ok := wan30Rates[key]
	if !ok {
		if explicit {
			return 0, fmt.Errorf("unsupported resolution %q for this model", resolution)
		}
		rate = wan30Rates["720p"]
	}
	return rate, nil
}

func kling45TierRatio(raw map[string]any) (float64, error) {
	resolution, explicit := parseResolution(raw)
	key := resolution
	if key == "" || key == "default" {
		key = "1080p"
	}
	rate, ok := kling45Rates[key]
	if !ok {
		if explicit {
			return 0, fmt.Errorf("unsupported resolution %q for this model", resolution)
		}
		rate = kling45Rates["1080p"]
	}
	return rate / kling45Rates["default"], nil
}

func muse20TierRatio(raw map[string]any) (float64, error) {
	resolution, explicit := parseResolution(raw)
	if explicit && resolution != "720p" && resolution != "default" {
		return 0, fmt.Errorf("unsupported resolution %q for this model", resolution)
	}
	return muse20Rates["720p"] / muse20Rates["default"], nil
}

func happywanTierRatio(raw map[string]any) (float64, error) {
	resolution, explicit := parseResolution(raw)
	key := resolution
	if key == "" {
		// Official HappyWan defaults omitted resolution to 1080P.
		key = "1080p"
	}
	rate, ok := happywanRates[key]
	if !ok {
		if explicit {
			return 0, fmt.Errorf("unsupported resolution %q for this model", resolution)
		}
		rate = happywanRates["1080p"]
	}
	return rate, nil
}

func seedanceTierRatio(rates map[string]float64, baseKey string, raw map[string]any, suggestGroupPricingOn1080p, videoInputOnly bool) (float64, error) {
	base, ok := rates[baseKey]
	if !ok || base <= 0 {
		return 1, nil
	}
	res, explicit := parseResolution(raw)
	hasInput := hasMediaInput(raw)
	if videoInputOnly {
		hasInput = hasVideoInput(raw)
	}
	key := res
	if key == "" {
		key = baseKey
	}
	if hasInput && !strings.HasSuffix(key, "-input") {
		// only apply -input when that tier exists
		if _, ok := rates[key+"-input"]; ok {
			key = key + "-input"
		}
	}
	rate, ok := rates[key]
	if !ok {
		if explicit {
			if suggestGroupPricingOn1080p && res == "1080p" {
				return 0, fmt.Errorf("unsupported resolution %q for preset tier billing on this model; configure group pricing with video_tier_billing_policy=%q", res, kitdto.VideoTierBillingPolicyNone)
			}
			return 0, fmt.Errorf("unsupported resolution %q for this model", res)
		}
		rate = base
	}
	return rate / base, nil
}

func klingTierRatio(rates map[string]float64, baseKey string, raw map[string]any) (float64, error) {
	base, ok := rates[baseKey]
	if !ok || base <= 0 {
		return 1, nil
	}
	key := parseKlingMode(raw)
	rate, ok := rates[key]
	if !ok {
		// v2-6 has pro-sound but not plain "sound"
		if key == "sound" {
			if r, ok2 := rates["pro-sound"]; ok2 {
				rate, ok = r, true
			}
		}
	}
	if !ok {
		return 0, fmt.Errorf("unsupported kling mode/quality %q", key)
	}
	return rate / base, nil
}

func parseResolution(raw map[string]any) (res string, explicit bool) {
	if raw == nil {
		return "", false
	}
	for _, key := range []string{"resolution", "quality"} {
		if v, ok := raw[key]; ok && v != nil {
			s := strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
			if s == "" {
				continue
			}
			explicit = true
			s = strings.ReplaceAll(s, " ", "")
			switch {
			case strings.Contains(s, "4k") || s == "2160p" || s == "2160":
				return "4k", true
			case strings.Contains(s, "1080"):
				return "1080p", true
			case strings.Contains(s, "720"):
				return "720p", true
			case strings.Contains(s, "480"):
				return "480p", true
			case s == "default":
				return "default", true
			default:
				// unknown non-empty value
				return s, true
			}
		}
	}
	return "", false
}

func hasVideoInput(raw map[string]any) bool {
	if raw == nil {
		return false
	}
	for _, key := range []string{"video_urls", "videos", "reference_video_urls"} {
		if v, ok := raw[key]; ok && v != nil {
			switch t := v.(type) {
			case string:
				if strings.TrimSpace(t) != "" {
					return true
				}
			case []any:
				if len(t) > 0 {
					return true
				}
			case []string:
				if len(t) > 0 {
					return true
				}
			default:
				return true
			}
		}
	}
	return false
}

func hasMediaInput(raw map[string]any) bool {
	if raw == nil {
		return false
	}
	for _, key := range []string{
		"image_urls", "image_with_roles", "video_urls", "audio_urls",
		"file_url", "link_url", "images", "image", "input_reference",
	} {
		if v, ok := raw[key]; ok && v != nil {
			switch t := v.(type) {
			case string:
				if strings.TrimSpace(t) != "" {
					return true
				}
			case []any:
				if len(t) > 0 {
					return true
				}
			case []string:
				if len(t) > 0 {
					return true
				}
			default:
				return true
			}
		}
	}
	return false
}

func parseKlingMode(raw map[string]any) string {
	if raw == nil {
		return "default"
	}
	// explicit mode string
	for _, key := range []string{"mode", "quality", "model_mode"} {
		if v, ok := raw[key]; ok && v != nil {
			s := strings.ToLower(strings.TrimSpace(fmt.Sprint(v)))
			s = strings.ReplaceAll(s, "_", "-")
			if s == "" || s == "std" || s == "standard" || s == "default" {
				return "default"
			}
			if s == "pro" || s == "professional" {
				// may combine with sound
				if truthy(raw["sound"]) || truthy(raw["with_audio"]) || truthy(raw["audio"]) {
					if truthy(raw["voice"]) {
						return "pro-sound-voice"
					}
					return "pro-sound"
				}
				return "pro"
			}
			if s == "pro-sound" || s == "pro-sound-voice" || s == "sound" || s == "4k" || s == "4k-sound" {
				return s
			}
		}
	}
	// flags only
	if truthy(raw["4k"]) || strings.Contains(strings.ToLower(fmt.Sprint(raw["resolution"])), "4k") {
		if truthy(raw["sound"]) || truthy(raw["with_audio"]) {
			return "4k-sound"
		}
		return "4k"
	}
	if truthy(raw["sound"]) || truthy(raw["with_audio"]) || truthy(raw["audio"]) {
		return "sound"
	}
	return "default"
}

func uppercaseVideoResolution(res string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(res)) {
	case "480p":
		return "480P", true
	case "720p":
		return "720P", true
	case "1080p":
		return "1080P", true
	default:
		return "", false
	}
}

func truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		s := strings.ToLower(strings.TrimSpace(t))
		return s == "1" || s == "true" || s == "yes" || s == "on"
	case float64:
		return t != 0
	case int:
		return t != 0
	default:
		return false
	}
}
