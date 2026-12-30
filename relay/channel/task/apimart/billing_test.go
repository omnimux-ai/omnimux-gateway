package apimart

import (
	"math"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEstimateVideoBilling_DefaultSeconds(t *testing.T) {
	r, err := estimateVideoBilling("kling-v2-6", map[string]any{})
	require.NoError(t, err)
	assert.Equal(t, float64(defaultVideoSeconds), r["seconds"])
	_, hasTier := r["tier"]
	assert.False(t, hasTier)
}

func TestEstimateVideoBilling_DurationField(t *testing.T) {
	r, err := estimateVideoBilling("kling-v3", map[string]any{"duration": 8})
	require.NoError(t, err)
	assert.Equal(t, 8.0, r["seconds"])
}

func TestEstimateVideoBilling_SecondsString(t *testing.T) {
	r, err := estimateVideoBilling("kling-v3", map[string]any{"seconds": "6"})
	require.NoError(t, err)
	assert.Equal(t, 6.0, r["seconds"])
}

func TestEstimateVideoBilling_Seedance720pTier(t *testing.T) {
	r, err := estimateVideoBilling("seedance-2-0", map[string]any{
		"duration":   5,
		"resolution": "720p",
	})
	require.NoError(t, err)
	assert.Equal(t, 5.0, r["seconds"])
	// 0.142 / 0.066
	assert.InDelta(t, 0.142/0.066, r["tier"], 1e-6)
}

func TestEstimateVideoBilling_SeedanceFast480pNoTier(t *testing.T) {
	r, err := estimateVideoBilling("seedance-2-0-fast", map[string]any{"duration": 4})
	require.NoError(t, err)
	assert.Equal(t, 4.0, r["seconds"])
	_, hasTier := r["tier"]
	assert.False(t, hasTier)
}

func TestEstimateVideoBilling_SeedanceMiniUsesLedgerTier(t *testing.T) {
	r, err := estimateVideoBilling("seedance-2-0-mini", map[string]any{
		"duration":   5,
		"resolution": "720P",
	})
	require.NoError(t, err)
	assert.InDelta(t, 0.02288/0.01056, r["tier"], 1e-6)
}

func TestEstimateVideoBilling_UnknownResolution(t *testing.T) {
	_, err := estimateVideoBilling("seedance-2-0", map[string]any{
		"duration":   5,
		"resolution": "999p",
	})
	require.Error(t, err)
}

func TestEstimateVideoBilling_KlingPro(t *testing.T) {
	r, err := estimateVideoBilling("kling-v2-6", map[string]any{
		"duration": 5,
		"mode":     "pro",
	})
	require.NoError(t, err)
	assert.InDelta(t, 0.0625/0.0368, r["tier"], 1e-6)
}

func TestEstimateVideoBilling_PerCallModelsNotUsed(t *testing.T) {
	// music/mj go through units path in EstimateBilling; estimateVideoBilling still works if called
	r, err := estimateVideoBilling("some-unknown-video", map[string]any{"duration": 3})
	require.NoError(t, err)
	assert.Equal(t, 3.0, r["seconds"])
}

func TestEstimateVideoBilling_AutoDurationUsesOfficialThirtySecondHold(t *testing.T) {
	for _, model := range []string{"seedance-2-5", "seedance-2-5-flash", "seedance-2.5-flash", "seedance-2-6", "seedance-2-6-flash", "seedance-2.6-flash", "wan-3.0"} {
		r, err := estimateVideoBilling(model, map[string]any{"duration": -1})
		require.NoError(t, err)
		assert.Equal(t, 30.0, r["seconds"])
	}
	for _, model := range []string{"seedance-2-0", "magi-2"} {
		_, err := estimateVideoBilling(model, map[string]any{"duration": -1})
		require.Error(t, err, model)
	}
}

func TestEstimateVideoBilling_Seedance25FlashAndMagi2(t *testing.T) {
	// Seedance 2.5 Flash must use seedance25FlashRates instead of colliding with seedance25Rates.
	for _, model := range []string{"seedance-2-5-flash", "seedance-2.5-flash-text-to-video"} {
		r720, err := estimateVideoBillingWithRateModel("seedance-2-5-flash", model, map[string]any{"duration": 6, "resolution": "720p"})
		require.NoError(t, err, model)
		assert.Equal(t, 6.0, r720["seconds"])
		_, hasTier := r720["tier"]
		assert.False(t, hasTier, "720p is the 1.0x base tier for %s", model)

		r480, err := estimateVideoBillingWithRateModel("seedance-2-5-flash", model, map[string]any{"duration": 6, "resolution": "480p"})
		require.NoError(t, err, model)
		assert.InDelta(t, 0.06312/0.14192, r480["tier"], 1e-9, model)

		r480Input, err := estimateVideoBillingWithRateModel("seedance-2-5-flash", model, map[string]any{
			"duration":   6,
			"resolution": "480p",
			"video_urls": []any{"https://cdn.example.com/ref.mp4"},
		})
		require.NoError(t, err, model)
		assert.InDelta(t, 0.0384/0.14192, r480Input["tier"], 1e-9, model)

		r720Input, err := estimateVideoBillingWithRateModel("seedance-2-5-flash", model, map[string]any{
			"duration":   6,
			"resolution": "720p",
			"video_urls": []any{"https://cdn.example.com/ref.mp4"},
		})
		require.NoError(t, err, model)
		assert.InDelta(t, 0.0864/0.14192, r720Input["tier"], 1e-9, model)

		// Image-only and audio-only inputs MUST NOT get the video-input discount.
		r720Image, err := estimateVideoBillingWithRateModel("seedance-2-5-flash", model, map[string]any{
			"duration":         6,
			"resolution":       "720p",
			"image_with_roles": []any{map[string]any{"url": "https://cdn.example.com/f.png", "role": "first_frame"}},
		})
		require.NoError(t, err, model)
		_, hasImageTier := r720Image["tier"]
		assert.False(t, hasImageTier, "image-only input must stay at full 720p rate for %s", model)

		r480Audio, err := estimateVideoBillingWithRateModel("seedance-2-5-flash", model, map[string]any{
			"duration":   6,
			"resolution": "480p",
			"audio_urls": []any{"https://cdn.example.com/voice.mp3"},
		})
		require.NoError(t, err, model)
		assert.InDelta(t, 0.06312/0.14192, r480Audio["tier"], 1e-9, "audio-only input must stay at full 480p rate for %s", model)

		_, err = estimateVideoBillingWithRateModel("seedance-2-5-flash", model, map[string]any{"duration": 5, "resolution": "1080p"})
		require.Error(t, err, "1080p must fail closed for %s", model)
		assert.NotContains(t, err.Error(), `video_tier_billing_policy="none"`)
	}

	// MAGI-2 bills flat per second at 1080p and rejects other resolutions and out-of-range durations.
	rMagi, err := estimateVideoBillingWithRateModel("magi-2", "magi-2-text-to-video", map[string]any{"duration": 10, "resolution": "1080p"})
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"seconds": 10}, rMagi)

	_, err = estimateVideoBillingWithRateModel("magi-2", "magi-2-text-to-video", map[string]any{"duration": 10, "quality": "720p"})
	require.Error(t, err)

	_, err = estimateVideoBilling("magi-2", map[string]any{"duration": 3})
	require.Error(t, err)
	_, err = estimateVideoBilling("magi-2", map[string]any{"duration": 31})
	require.Error(t, err)

	// MAGI-2.5 bills flat at 1080p without video input and marks AutoDurationBilling with video input.
	rMagi25Plain, autoPlain, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyNone, "magi-2-5", "magi-2.5-text-to-video", map[string]any{"duration": 4, "resolution": "1080p"})
	require.NoError(t, err)
	assert.False(t, autoPlain)
	assert.Equal(t, map[string]float64{"seconds": 4}, rMagi25Plain)
	factsPlain, err := extractVideoUsageFacts("magi-2-5", "magi-2.5-text-to-video", map[string]any{"duration": 4, "resolution": "1080p"}, 4)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": float64(4), "input_media": "none", "stage": "estimate", "credits": float64(0)}, factsPlain)

	rMagi25Ref, autoRef, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyNone, "magi-2-5", "magi-2.5-reference-to-video", map[string]any{
		"duration":   4,
		"resolution": "1080p",
		"video_urls": []string{"https://cdn.example.com/ref.mp4"},
	})
	require.NoError(t, err)
	assert.True(t, autoRef)
	assert.Equal(t, map[string]float64{"seconds": 4}, rMagi25Ref)
	factsRef, err := extractVideoUsageFacts("magi-2-5", "magi-2.5-reference-to-video", map[string]any{
		"duration":   4,
		"resolution": "1080p",
		"video_urls": []string{"https://cdn.example.com/ref.mp4"},
	}, 4)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": float64(4), "input_media": "with_input", "stage": "estimate", "credits": float64(0)}, factsRef)

	_, _, err = estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyNone, "magi-2-5", "magi-2.5-text-to-video", map[string]any{"duration": 3})
	require.Error(t, err)
	_, _, err = estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyNone, "magi-2-5", "magi-2.5-text-to-video", map[string]any{"duration": 4, "quality": "720p"})
	require.Error(t, err)

	// OmniHuman 2.0 reserves ceil(audioSeconds) + 1 with AutoDurationBilling enabled and rejects out-of-range/missing probe.
	for _, tc := range []struct {
		audio float64
		want  float64
	}{
		{4.0, 5},
		{4.656, 6},
		{60.0, 61},
		{300.0, 301},
	} {
		ratios, autoDur, err := estimateVideoBillingWithPolicyAndAudio(kitdto.VideoTierBillingPolicyNone, "omnihuman-2-0", "omnihuman-2.0", map[string]any{}, tc.audio)
		require.NoError(t, err)
		assert.True(t, autoDur)
		assert.Equal(t, map[string]float64{"seconds": tc.want}, ratios)
	}
	_, _, err = estimateVideoBillingWithPolicyAndAudio(kitdto.VideoTierBillingPolicyNone, "omnihuman-2-0", "omnihuman-2.0", map[string]any{}, 0)
	require.ErrorContains(t, err, "out of range [4, 300]")
	_, _, err = estimateVideoBillingWithPolicyAndAudio(kitdto.VideoTierBillingPolicyNone, "omnihuman-2-0", "omnihuman-2.0", map[string]any{}, 300.1)
	require.ErrorContains(t, err, "out of range [4, 300]")
	ohFacts, err := extractVideoUsageFacts("omnihuman-2-0", "omnihuman-2.0", map[string]any{}, 6)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": float64(6)}, ohFacts)
}

func TestEstimateVideoBilling_AspectSizeIsNotMisreadAsResolution(t *testing.T) {
	r, err := estimateVideoBilling("seedance-2-0", map[string]any{
		"duration": 5,
		"size":     "16:9",
	})
	require.NoError(t, err)
	assert.Equal(t, 5.0, r["seconds"])
}

func TestEstimateVideoBilling_FractionalDurationRejected(t *testing.T) {
	_, err := estimateVideoBilling("wan-3.0", map[string]any{"duration": 4.5})
	require.Error(t, err)
}

func TestEstimateVideoBilling_Wan30EvoLinkResolutionTiers(t *testing.T) {
	for _, tc := range []struct {
		resolution string
		wantTier   float64
	}{
		{"480P", 0.25},
		{"720p", 0.5},
		{"1080P", 1},
		{"", 0.5},
	} {
		body := map[string]any{"duration": 5}
		if tc.resolution != "" {
			body["resolution"] = tc.resolution
		}
		r, err := estimateVideoBillingWithRateModel("wan-3.0", "wan3.0-text-to-video", body)
		require.NoError(t, err, tc.resolution)
		assert.Equal(t, 5.0, r["seconds"], tc.resolution)
		tier := 1.0
		if value, ok := r["tier"]; ok {
			tier = value
		}
		assert.InDelta(t, tc.wantTier, tier, 1e-9, tc.resolution)
	}
}

func TestEstimateVideoBilling_Wan30PrimeUpstreamUsesStandardTable(t *testing.T) {
	r, err := estimateVideoBillingWithRateModel("wan-3.0", "wan3.0-prime-text-to-video", map[string]any{
		"duration":   5,
		"resolution": "720P",
	})
	require.NoError(t, err)
	// The Prime group applies its 1.5 group ratio; the resolution tier itself
	// is the same official Standard table.
	assert.InDelta(t, 0.5, r["tier"], 1e-9)
}

func TestEstimateVideoBilling_PidoiWanSkuKeepsNoTier(t *testing.T) {
	r, err := estimateVideoBillingWithRateModel("wan-3.0", "wan30-720p", map[string]any{
		"duration":   5,
		"resolution": "720P",
	})
	require.NoError(t, err)
	_, hasTier := r["tier"]
	assert.False(t, hasTier)
}

func TestEstimateVideoBilling_Wan30UnknownResolutionRejected(t *testing.T) {
	_, err := estimateVideoBillingWithRateModel("wan-3.0", "wan3.0-text-to-video", map[string]any{
		"duration":   5,
		"resolution": "2K",
	})
	require.Error(t, err)
}

func TestHasMediaInput_RecognizesRoleAudioAndDocumentFields(t *testing.T) {
	for _, body := range []map[string]any{
		{"image_with_roles": []any{map[string]any{"url": "asset://a", "role": "first_frame"}}},
		{"audio_urls": []any{"asset://a"}},
		{"file_url": "https://example.com/a.pdf"},
		{"link_url": "https://example.com/page"},
	} {
		assert.True(t, hasMediaInput(body))
	}
}

func TestEstimateVideoBillingWithPolicy_NoneDisablesTierAndKeepsBounds(t *testing.T) {
	cases := []struct {
		name        string
		originModel string
		rateModel   string
		body        map[string]any
		wantSeconds float64
		wantAuto    bool
	}{
		{
			name:        "seedance-2-5 480p with media input has no tier discount",
			originModel: "seedance-2-5",
			rateModel:   "seedance-2.5",
			body:        map[string]any{"duration": 5, "resolution": "480p", "image_urls": []any{"https://cdn.example/a.png"}},
			wantSeconds: 5,
		},
		{
			name:        "seedance-2-5 1080p allowed under group pricing",
			originModel: "seedance-2-5",
			rateModel:   "seedance-2.5",
			body:        map[string]any{"duration": 6, "resolution": "1080p"},
			wantSeconds: 6,
		},
		{
			name:        "seedance-2-5 auto duration marks autoDuration and holds 30s",
			originModel: "seedance-2-5",
			rateModel:   "seedance-2.5",
			body:        map[string]any{"duration": -1, "resolution": "1080p"},
			wantSeconds: 30,
			wantAuto:    true,
		},
		{
			name:        "kling-v2-6 pro-sound skips preset tier",
			originModel: "kling-v2-6",
			rateModel:   "kling-v2-6",
			body:        map[string]any{"duration": 8, "mode": "pro", "sound": true},
			wantSeconds: 8,
		},
		{
			name:        "wan-3.0 skips preset tier",
			originModel: "wan-3.0",
			rateModel:   "wan-3.0",
			body:        map[string]any{"duration": 5, "resolution": "480P"},
			wantSeconds: 5,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ratios, auto, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyNone, tc.originModel, tc.rateModel, tc.body)
			require.NoError(t, err)
			assert.Equal(t, map[string]float64{"seconds": tc.wantSeconds}, ratios)
			assert.Equal(t, tc.wantAuto, auto)
		})
	}

	// Duration bounds and model auto-duration eligibility remain enforced under "none".
	for _, invalid := range []struct {
		name  string
		model string
		body  map[string]any
	}{
		{"above max task duration", "kling-v3", map[string]any{"duration": relaycommon.MaxTaskDurationSeconds + 1}},
		{"negative below -1", "seedance-2-5", map[string]any{"duration": -2}},
		{"fractional duration", "seedance-2-5", map[string]any{"duration": 4.5}},
		{"NaN duration", "seedance-2-5", map[string]any{"duration": math.NaN()}},
		{"Inf duration", "seedance-2-5", map[string]any{"duration": math.Inf(1)}},
		{"unsupported auto duration model", "seedance-2-0", map[string]any{"duration": -1}},
	} {
		t.Run("rejects "+invalid.name, func(t *testing.T) {
			_, _, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyNone, invalid.model, invalid.model, invalid.body)
			require.Error(t, err)
		})
	}
}

func TestEstimateVideoBillingWithPolicy_EmptyDefaultsToPresetAndInvalidFailsClosed(t *testing.T) {
	body := map[string]any{"duration": 5, "resolution": "480p", "image_urls": []any{"https://cdn.example/a.png"}}

	emptyRatios, emptyAuto, err := estimateVideoBillingWithPolicy("", "seedance-2-5", "seedance-2.5", body)
	require.NoError(t, err)
	presetRatios, presetAuto, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "seedance-2-5", "seedance-2.5", body)
	require.NoError(t, err)
	assert.Equal(t, presetRatios, emptyRatios)
	assert.Equal(t, presetAuto, emptyAuto)
	assert.InDelta(t, 0.0576/0.216, presetRatios["tier"], 1e-9)

	// seedance-2-5 1080p remains fail-closed in preset / empty mode with guidance.
	for _, policy := range []string{"", kitdto.VideoTierBillingPolicyPreset} {
		_, _, err := estimateVideoBillingWithPolicy(policy, "seedance-2-5", "seedance-2.5", map[string]any{
			"duration":   5,
			"resolution": "1080p",
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), `video_tier_billing_policy="none"`)
	}

	// Unknown policy values fail closed.
	for _, invalid := range []string{"custom", "flat", "NONE", " "} {
		_, _, err := estimateVideoBillingWithPolicy(invalid, "seedance-2-5", "seedance-2.5", map[string]any{"duration": 5})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "video_tier_billing_policy")
	}
}

func TestEstimateVideoBilling_Wan30HyphenAndDotParityAndFixedSKU(t *testing.T) {
	for _, tc := range []struct {
		resolution string
		wantTier   float64
	}{
		{"480P", 0.25},
		{"720p", 0.5},
		{"1080P", 1},
		{"", 0.5},
	} {
		body := map[string]any{"duration": 5}
		if tc.resolution != "" {
			body["resolution"] = tc.resolution
		}
		hyphenRatios, _, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "wan-3.0", "wan-3.0", body)
		require.NoError(t, err, tc.resolution)
		dotRatios, _, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "wan-3.0", "wan3.0-text-to-video", body)
		require.NoError(t, err, tc.resolution)
		assert.Equal(t, dotRatios, hyphenRatios, tc.resolution)

		tier := 1.0
		if v, ok := hyphenRatios["tier"]; ok {
			tier = v
		}
		assert.InDelta(t, tc.wantTier, tier, 1e-9, tc.resolution)
	}

	// Unknown resolution rejected for public wan-3.0 just like wan3.0-*.
	_, _, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "wan-3.0", "wan-3.0", map[string]any{
		"duration":   5,
		"resolution": "2K",
	})
	require.Error(t, err)

	// Fixed-resolution SKUs without dot/hyphen keep no tier.
	for _, fixedSKU := range []string{"wan30-720p", "wan30-1080p-fast"} {
		ratios, _, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "wan-3.0", fixedSKU, map[string]any{
			"duration":   5,
			"resolution": "720P",
		})
		require.NoError(t, err, fixedSKU)
		assert.Equal(t, map[string]float64{"seconds": 5}, ratios, fixedSKU)
	}
}

func TestParseBoundedPositiveSeconds(t *testing.T) {
	for _, valid := range []struct {
		in   any
		want float64
	}{
		{8, 8},
		{int64(12), 12},
		{float64(8.5), 8.5},
		{"15", 15},
		{" 7.25 ", 7.25},
		{float64(relaycommon.MaxTaskDurationSeconds), float64(relaycommon.MaxTaskDurationSeconds)},
	} {
		got, ok := parseBoundedPositiveSeconds(valid.in)
		require.True(t, ok, "%v", valid.in)
		assert.Equal(t, valid.want, got)
	}

	for _, invalid := range []any{
		nil, "", "   ", "abc", 0, -1, -5.5, "0", "-3",
		math.NaN(), math.Inf(1), math.Inf(-1), "NaN", "Infinity",
		relaycommon.MaxTaskDurationSeconds + 1,
		float64(relaycommon.MaxTaskDurationSeconds) + 0.1,
		uint64(18446744073686646784),
	} {
		_, ok := parseBoundedPositiveSeconds(invalid)
		assert.False(t, ok, "%v", invalid)
	}
}

func TestEstimateVideoBilling_HappyWan(t *testing.T) {
	// Default resolution is 1080P (tier=1.0), 720p is 0.5, 480P is 0.25.
	for _, tc := range []struct {
		res      string
		wantTier float64
	}{
		{"", 1},
		{"1080P", 1},
		{"720p", 0.5},
		{"480P", 0.25},
	} {
		body := map[string]any{"duration": 5}
		if tc.res != "" {
			body["resolution"] = tc.res
		}
		r, err := estimateVideoBilling("happywan", body)
		require.NoError(t, err, tc.res)
		assert.Equal(t, 5.0, r["seconds"])
		tier := 1.0
		if v, ok := r["tier"]; ok {
			tier = v
		}
		assert.InDelta(t, tc.wantTier, tier, 1e-9, tc.res)
	}

	// Valid duration range [2, 45], auto -1 -> 45s hold, omitted duration on any op -> -1 auto hold (45s or 90s with video input).
	for _, sec := range []int{2, 45} {
		r, auto, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "happywan", "happywan", map[string]any{"duration": sec})
		require.NoError(t, err)
		assert.False(t, auto)
		assert.Equal(t, float64(sec), r["seconds"])
	}
	for _, bad := range []int{1, 46} {
		_, _, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "happywan", "happywan", map[string]any{"duration": bad})
		require.Error(t, err)
	}

	autoRes, autoFlag, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "happywan", "happywan", map[string]any{"duration": -1})
	require.NoError(t, err)
	assert.True(t, autoFlag)
	assert.Equal(t, 45.0, autoRes["seconds"])

	omittedNoVideo, omittedNoVideoAuto, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "happywan", "happywan", map[string]any{
		"operation": opTextToVideo,
		"prompt":    "omitted duration defaults to upstream -1 smart duration",
	})
	require.NoError(t, err)
	assert.True(t, omittedNoVideoAuto)
	assert.Equal(t, 45.0, omittedNoVideo["seconds"])

	omittedWithVideo, omittedWithVideoAuto, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "happywan", "happywan", map[string]any{
		"operation":  opVideoExtend,
		"video_urls": []any{"https://cdn.example.com/src.mp4"},
	})
	require.NoError(t, err)
	assert.True(t, omittedWithVideoAuto)
	assert.Equal(t, 90.0, omittedWithVideo["seconds"])

	// Conservative video-input pre-consume adds 45s input ceiling; image/audio inputs do not.
	videoExplicit, videoAuto, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "happywan", "happywan", map[string]any{
		"duration":   5,
		"resolution": "480P",
		"video_urls": []any{"https://cdn.example.com/src.mp4"},
	})
	require.NoError(t, err)
	assert.True(t, videoAuto)
	assert.Equal(t, 50.0, videoExplicit["seconds"])
	assert.InDelta(t, 0.25, videoExplicit["tier"], 1e-9)

	videoEditHold, editAuto, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyNone, "happywan", "happywan", map[string]any{
		"operation":  opVideoEdit,
		"video_urls": []any{"https://cdn.example.com/src.mp4"},
	})
	require.NoError(t, err)
	assert.True(t, editAuto)
	assert.Equal(t, map[string]float64{"seconds": 90}, videoEditHold)

	imgOnly, imgAuto, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "happywan", "happywan", map[string]any{
		"duration":   5,
		"image_urls": []any{"https://cdn.example.com/ref.png"},
		"audio_urls": []any{"https://cdn.example.com/a.mp3"},
	})
	require.NoError(t, err)
	assert.False(t, imgAuto)
	assert.Equal(t, 5.0, imgOnly["seconds"])

	// happywan-prime must not collide with happywan's symmetric tier or usage schema tables.
	primeRatios, _, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyPreset, "happywan-prime", "happywan-prime", map[string]any{
		"duration":   5,
		"resolution": "480P",
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"seconds": 5}, primeRatios)
}

func TestExtractVideoUsageFacts_Wan30UppercaseResolution(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"480p", "480P"},
		{"480P", "480P"},
		{"720p", "720P"},
		{"720P", "720P"},
		{"1080p", "1080P"},
		{"1080P", "1080P"},
		{"", "720P"},
	} {
		raw := map[string]any{"duration": 5}
		if tc.input != "" {
			raw["resolution"] = tc.input
		}
		facts, err := extractVideoUsageFacts("wan-3.0", "wan3.0-text-to-video", raw, 5)
		require.NoError(t, err, tc.input)
		assert.Equal(t, map[string]any{"seconds": 5.0, "resolution": tc.want}, facts, tc.input)
	}
}

func TestSeedance26AndFlashBillingTiersAndUsageFacts(t *testing.T) {
	r26_720, err := estimateVideoBilling("seedance-2-6", map[string]any{"duration": 5, "resolution": "720p"})
	require.NoError(t, err)
	assert.Equal(t, 5.0, r26_720["seconds"])
	_, hasTier := r26_720["tier"]
	assert.False(t, hasTier)

	r26_1080In, err := estimateVideoBilling("seedance-2-6", map[string]any{"duration": 5, "resolution": "1080p", "video_urls": []any{"https://cdn.example.com/v.mp4"}})
	require.NoError(t, err)
	assert.InDelta(t, 0.37424/0.25272, r26_1080In["tier"], 1e-9)

	r26_4k, err := estimateVideoBilling("seedance-2-6", map[string]any{"duration": 5, "resolution": "4k"})
	require.NoError(t, err)
	assert.InDelta(t, 1.01088/0.25272, r26_4k["tier"], 1e-9)

	_, err = estimateVideoBilling("seedance-2-6", map[string]any{"duration": 5, "resolution": "480p"})
	require.Error(t, err)

	rFlash1080, err := estimateVideoBilling("seedance-2-6-flash", map[string]any{"duration": 5, "resolution": "1080p"})
	require.NoError(t, err)
	assert.InDelta(t, 0.16326/0.08122, rFlash1080["tier"], 1e-9)

	_, err = estimateVideoBilling("seedance-2-6-flash", map[string]any{"duration": 5, "resolution": "4k"})
	require.Error(t, err)
	rFlash480, err := estimateVideoBilling("seedance-2-6-flash", map[string]any{"duration": 5, "resolution": "480p"})
	require.NoError(t, err)
	assert.InDelta(t, 0.03994/0.08122, rFlash480["tier"], 1e-9)

	facts26, err := extractVideoUsageFacts("seedance-2-6", "seedance-2.6-reference-to-video", map[string]any{"duration": 5, "resolution": "4k", "video_urls": []any{"https://cdn.example.com/v.mp4"}}, 5)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": 5.0, "resolution": "4k", "input_media": "with_input"}, facts26)

	factsFlash, err := extractVideoUsageFacts("seedance-2-6-flash", "seedance-2.6-flash-text-to-video", map[string]any{"duration": 5, "resolution": "1080p"}, 5)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": 5.0, "resolution": "1080p", "input_media": "none", "stage": "estimate", "credits": float64(0)}, factsFlash)

	factsFlash480, err := extractVideoUsageFacts("seedance-2-6-flash", "seedance-2-6-flash", map[string]any{"duration": 4, "resolution": "480p"}, 4)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": 4.0, "resolution": "480p", "input_media": "none", "stage": "estimate", "credits": float64(0)}, factsFlash480)

	factsFlashVideoRef, err := extractVideoUsageFacts("seedance-2-6-flash", "seedance-2-6-flash", map[string]any{"duration": 4, "resolution": "480p", "video_urls": []any{"https://cdn.example.com/in.mp4"}}, 4)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": 4.0, "resolution": "480p", "input_media": "with_input", "stage": "estimate", "credits": float64(0)}, factsFlashVideoRef)

	rEditHold, autoEditHold, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyNone, "seedance-2-6-flash", "seedance-2-6-flash", map[string]any{
		"operation":  opVideoEdit,
		"resolution": "480p",
		"video_urls": []any{"https://cdn.example.com/src.mp4"},
	})
	require.NoError(t, err)
	assert.True(t, autoEditHold)
	assert.Equal(t, map[string]float64{"seconds": 30}, rEditHold)

	rRefHold, autoRefHold, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyNone, "seedance-2-6-flash", "seedance-2-6-flash", map[string]any{
		"duration":   4,
		"resolution": "480p",
		"video_urls": []any{"https://cdn.example.com/src.mp4"},
	})
	require.NoError(t, err)
	assert.True(t, autoRefHold)
	assert.Equal(t, map[string]float64{"seconds": 4}, rRefHold)

	rPlain, autoPlain, err := estimateVideoBillingWithPolicy(kitdto.VideoTierBillingPolicyNone, "seedance-2-6-flash", "seedance-2-6-flash", map[string]any{
		"duration":   4,
		"resolution": "480p",
		"image_urls": []any{"https://cdn.example.com/img.png"},
	})
	require.NoError(t, err)
	assert.False(t, autoPlain)
	assert.Equal(t, map[string]float64{"seconds": 4}, rPlain)

	r480Preset, err := estimateVideoBillingWithRateModel("seedance-2-6-flash", "seedance-2-6-flash", map[string]any{"duration": 4, "resolution": "480p"})
	require.NoError(t, err)
	assert.InDelta(t, 0.03994/0.08122, r480Preset["tier"], 1e-9)

	r480InPreset, err := estimateVideoBillingWithRateModel("seedance-2-6-flash", "seedance-2-6-flash", map[string]any{
		"duration":   4,
		"resolution": "480p",
		"video_urls": []any{"https://cdn.example.com/src.mp4"},
	})
	require.NoError(t, err)
	assert.InDelta(t, 0.02458/0.08122, r480InPreset["tier"], 1e-9)

	_, err = extractVideoUsageFacts("seedance-2-6", "seedance-2-6", map[string]any{"resolution": "480p"}, 5)
	require.Error(t, err)
	_, err = extractVideoUsageFacts("seedance-2-6-flash", "seedance-2-6-flash", map[string]any{"resolution": "4k"}, 5)
	require.Error(t, err)
}

func TestKling45BillingTiersAndUsageFacts(t *testing.T) {
	r1080, err := estimateVideoBilling("kling-4-5", map[string]any{"duration": 10})
	require.NoError(t, err)
	assert.Equal(t, 10.0, r1080["seconds"])
	_, hasTier := r1080["tier"]
	assert.False(t, hasTier)

	r480, err := estimateVideoBilling("kling-4-5", map[string]any{"duration": 3, "resolution": "480P"})
	require.NoError(t, err)
	assert.Equal(t, 3.0, r480["seconds"])
	assert.InDelta(t, 0.05294/0.19853, r480["tier"], 1e-9)

	for _, bad := range []map[string]any{
		{"duration": -1},
		{"duration": 2},
		{"duration": 46},
		{"duration": 5, "resolution": "720p"},
	} {
		_, err := estimateVideoBilling("kling-4-5", bad)
		require.Error(t, err)
	}

	facts, err := extractVideoUsageFacts("kling-4-5", "kling-v4.5-preview", map[string]any{"duration": 10, "resolution": "480P"}, 10)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": 10.0, "resolution": "480p"}, facts)

	factsDefault, err := extractVideoUsageFacts("kling-4-5", "kling-v4.5-preview", map[string]any{"duration": 3}, 3)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": 3.0, "resolution": "1080p"}, factsDefault)
}

func TestMuse20BillingTiersAndUsageFacts(t *testing.T) {
	r720, err := estimateVideoBilling("muse-video-2-0", map[string]any{"duration": 4, "resolution": "720p"})
	require.NoError(t, err)
	assert.Equal(t, 4.0, r720["seconds"])
	_, hasTier := r720["tier"]
	assert.False(t, hasTier)

	for _, bad := range []map[string]any{
		{"duration": -1},
		{"duration": 2},
		{"duration": 31},
		{"duration": 4, "resolution": "1080p"},
	} {
		_, err := estimateVideoBilling("muse-video-2-0", bad)
		require.Error(t, err)
	}

	facts, err := extractVideoUsageFacts("muse-video-2-0", "muse-video-2-ext", map[string]any{"duration": 4}, 4)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": 4.0, "resolution": "720p"}, facts)
}
