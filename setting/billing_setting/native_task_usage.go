package billing_setting

import (
	"strings"

	"github.com/QuantumNous/new-api/pkg/jsplugin"
)

// NativeTaskUsageSpec defines the usage schema and display examples exposed for
// models served by built-in Go task adaptors rather than JS task plugins.
type NativeTaskUsageSpec struct {
	Schema   map[string]jsplugin.UsageFieldSchema
	Examples []jsplugin.UsageExample
}

func videoSecondsField() jsplugin.UsageFieldSchema {
	return jsplugin.UsageFieldSchema{
		Type: "number",
		Unit: "second",
		Description: jsplugin.LocalizedText{
			"en": "Video generation unit price",
			"zh": "视频生成单价",
		},
	}
}

func imageCountField() jsplugin.UsageFieldSchema {
	return jsplugin.UsageFieldSchema{
		Type: "number",
		Unit: "count",
		Description: jsplugin.LocalizedText{
			"en": "Image generation unit price",
			"zh": "图片生成单价",
		},
	}
}

func taskUnitsField(enDesc, zhDesc string) jsplugin.UsageFieldSchema {
	return jsplugin.UsageFieldSchema{
		Type: "number",
		Unit: "count",
		Description: jsplugin.LocalizedText{
			"en": enDesc,
			"zh": zhDesc,
		},
	}
}

func resolutionEnumField(enDesc, zhDesc string, values ...string) jsplugin.UsageFieldSchema {
	labels := make(map[string]jsplugin.LocalizedText, len(values))
	for _, v := range values {
		labels[v] = jsplugin.LocalizedText{"en": v, "zh": v}
	}
	return jsplugin.UsageFieldSchema{
		Enum: append([]string(nil), values...),
		Description: jsplugin.LocalizedText{
			"en": enDesc,
			"zh": zhDesc,
		},
		EnumLabels: labels,
	}
}

func inputMediaEnumField() jsplugin.UsageFieldSchema {
	return jsplugin.UsageFieldSchema{
		Enum: []string{"none", "with_input"},
		Description: jsplugin.LocalizedText{
			"en": "Reference media input",
			"zh": "参考媒体输入",
		},
		EnumLabels: map[string]jsplugin.LocalizedText{
			"none":       {"en": "No reference media", "zh": "无参考媒体"},
			"with_input": {"en": "With reference media", "zh": "含参考媒体"},
		},
	}
}

func seedanceSpec(resolutions ...string) NativeTaskUsageSpec {
	return NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"seconds":     videoSecondsField(),
			"resolution":  resolutionEnumField("Output video resolution", "输出视频分辨率", resolutions...),
			"input_media": inputMediaEnumField(),
		},
		Examples: []jsplugin.UsageExample{
			{Label: resolutions[0] + " 5s", Facts: map[string]any{"seconds": 5, "resolution": resolutions[0], "input_media": "none"}},
		},
	}
}

func flatVideoSecondsSpec() NativeTaskUsageSpec {
	return NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"seconds": videoSecondsField(),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "5s", Facts: map[string]any{"seconds": 5}},
			{Label: "10s", Facts: map[string]any{"seconds": 10}},
		},
	}
}

func flatImageCountSpec() NativeTaskUsageSpec {
	return NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"image_count": imageCountField(),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "1 image", Facts: map[string]any{"image_count": 1}},
		},
	}
}

func perUnitSpec(enDesc, zhDesc string) NativeTaskUsageSpec {
	return NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"units": taskUnitsField(enDesc, zhDesc),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "1 request", Facts: map[string]any{"units": 1}},
		},
	}
}

func stageSettledCreditSpec() NativeTaskUsageSpec {
	return NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"stage": {
				Enum: []string{"estimate", "settled"},
				Description: jsplugin.LocalizedText{
					"en": "Billing stage",
					"zh": "计费阶段",
				},
				EnumLabels: map[string]jsplugin.LocalizedText{
					"estimate": {"en": "Pre-charge estimate", "zh": "提交预扣"},
					"settled":  {"en": "Completion settlement", "zh": "完成结算"},
				},
			},
			"units": taskUnitsField("Estimated task unit price", "任务预估单价"),
			"credits": {
				Type: "number",
				Unit: "credit",
				Description: jsplugin.LocalizedText{
					"en": "Upstream cost unit price",
					"zh": "上游成本单价",
				},
			},
		},
		Examples: []jsplugin.UsageExample{
			{Label: "Pre-charge estimate", Facts: map[string]any{"stage": "estimate", "units": 1, "credits": 0}},
			{Label: "Completion settlement", Facts: map[string]any{"stage": "settled", "units": 1, "credits": 0.02}},
		},
	}
}

var nativeTaskUsageSpecs = func() map[string]NativeTaskUsageSpec {
	specs := make(map[string]NativeTaskUsageSpec)
	register := func(spec NativeTaskUsageSpec, models ...string) {
		for _, model := range models {
			specs[strings.ToLower(strings.TrimSpace(model))] = spec
		}
	}

	// Video per-second models.
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"seconds":     videoSecondsField(),
			"input_media": inputMediaEnumField(),
			"stage": {
				Enum: []string{"estimate", "settled"},
				Description: jsplugin.LocalizedText{
					"en": "Billing stage",
					"zh": "计费阶段",
				},
				EnumLabels: map[string]jsplugin.LocalizedText{
					"estimate": {"en": "Pre-charge estimate", "zh": "提交预扣"},
					"settled":  {"en": "Completion settlement", "zh": "完成结算"},
				},
			},
			"credits": {
				Type: "number",
				Unit: "credit",
				Description: jsplugin.LocalizedText{
					"en": "Upstream cost unit price",
					"zh": "上游成本单价",
				},
			},
		},
		Examples: []jsplugin.UsageExample{
			{Label: "1080p 5s", Facts: map[string]any{"seconds": 5, "input_media": "none", "stage": "estimate", "credits": 0}},
			{Label: "1080p 5s (video ref pre-charge)", Facts: map[string]any{"seconds": 5, "input_media": "with_input", "stage": "estimate", "credits": 0}},
			{Label: "1080p 5s (video ref settled)", Facts: map[string]any{"seconds": 5, "input_media": "with_input", "stage": "settled", "credits": 0.806}},
		},
	}, "magi-2-5", "magi-2.5")
	register(flatVideoSecondsSpec(),
		"magi-2",
		"omnihuman-2-0",
		"omnihuman-2.0",
		"minimax-h3",
		"minimax/h3-max",
		"minimax/h3-max/text-to-video",
		"minimax/h3-max/image-to-video",
		"minimax/h3-max/reference-to-video",
		"minimax/h3-max-turbo",
		"minimax/h3-max-turbo/text-to-video",
		"minimax/h3-max-turbo/image-to-video",
		"minimax/h3-max/lip-sync/image-to-video",
	)
	register(seedanceSpec("480p", "720p", "1080p"),
		"seedance-2-5",
		"seedance-2.5",
	)
	register(seedanceSpec("720p", "1080p", "4k"),
		"seedance-2-6",
		"seedance-2.6",
		"doubao-seedance-2-6",
		"doubao-seedance-2-6-261215",
	)
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"seconds":     videoSecondsField(),
			"resolution":  resolutionEnumField("Output video resolution", "输出视频分辨率", "480p", "720p", "1080p"),
			"input_media": inputMediaEnumField(),
			"stage": {
				Enum: []string{"estimate", "settled"},
				Description: jsplugin.LocalizedText{
					"en": "Billing stage",
					"zh": "计费阶段",
				},
				EnumLabels: map[string]jsplugin.LocalizedText{
					"estimate": {"en": "Pre-charge estimate", "zh": "提交预扣"},
					"settled":  {"en": "Completion settlement", "zh": "完成结算"},
				},
			},
			"credits": {
				Type: "number",
				Unit: "credit",
				Description: jsplugin.LocalizedText{
					"en": "Upstream cost unit price",
					"zh": "上游成本单价",
				},
			},
		},
		Examples: []jsplugin.UsageExample{
			{Label: "480p 5s", Facts: map[string]any{"seconds": 5, "resolution": "480p", "input_media": "none", "stage": "estimate", "credits": 0}},
			{Label: "720p 5s", Facts: map[string]any{"seconds": 5, "resolution": "720p", "input_media": "none", "stage": "estimate", "credits": 0}},
			{Label: "1080p 5s", Facts: map[string]any{"seconds": 5, "resolution": "1080p", "input_media": "none", "stage": "estimate", "credits": 0}},
			{Label: "480p 5s (video ref pre-charge)", Facts: map[string]any{"seconds": 5, "resolution": "480p", "input_media": "with_input", "stage": "estimate", "credits": 0}},
			{Label: "480p 5s (video ref settled)", Facts: map[string]any{"seconds": 5, "resolution": "480p", "input_media": "with_input", "stage": "settled", "credits": 0.303}},
		},
	},
		"seedance-2-6-flash",
		"seedance-2.6-flash",
		"doubao-seedance-2-6-flash",
		"doubao-seedance-2-6-flash-261215",
	)
	register(seedanceSpec("480p", "720p", "1080p", "4k"),
		"seedance-2-0",
		"seedance-2.0",
		"doubao-seedance-2.0",
	)
	register(seedanceSpec("480p", "720p"),
		"seedance-2-5-flash",
		"seedance-2.5-flash",
		"seedance-2-0-fast",
		"seedance-2.0-fast",
		"seedance-2-0-mini",
		"seedance-2.0-mini",
	)
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"seconds":    videoSecondsField(),
			"resolution": resolutionEnumField("Output video resolution", "输出视频分辨率", "480P", "720P", "1080P"),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "720P 5s", Facts: map[string]any{"seconds": 5, "resolution": "720P"}},
		},
	}, "wan-3.0", "wan3.0")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"seconds":    videoSecondsField(),
			"resolution": resolutionEnumField("Output video resolution", "输出视频分辨率", "480P", "720P", "1080P"),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "1080P 5s", Facts: map[string]any{"seconds": 5, "resolution": "1080P"}},
		},
	}, "happywan")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"units":      taskUnitsField("Video generation unit price", "视频生成单价"),
			"resolution": resolutionEnumField("Output video resolution", "输出视频分辨率", "480P", "720P", "1080P"),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "720P 1 request", Facts: map[string]any{"units": 1, "resolution": "720P"}},
		},
	}, "happywan-task")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"seconds": videoSecondsField(),
			"mode": {
				Enum: []string{"default", "pro", "pro-sound", "pro-sound-voice"},
				Description: jsplugin.LocalizedText{
					"en": "Generation mode",
					"zh": "生成模式",
				},
				EnumLabels: map[string]jsplugin.LocalizedText{
					"default":         {"en": "Default", "zh": "默认"},
					"pro":             {"en": "Pro", "zh": "高质"},
					"pro-sound":       {"en": "Pro with audio", "zh": "高质含音频"},
					"pro-sound-voice": {"en": "Pro with audio and voice", "zh": "高质含音频与人声"},
				},
			},
		},
		Examples: []jsplugin.UsageExample{
			{Label: "Default 5s", Facts: map[string]any{"seconds": 5, "mode": "default"}},
		},
	}, "kling-v2-6", "kling-v2.6")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"seconds": videoSecondsField(),
			"mode": {
				Enum: []string{"default", "pro", "sound", "pro-sound", "4k", "4k-sound"},
				Description: jsplugin.LocalizedText{
					"en": "Generation mode",
					"zh": "生成模式",
				},
				EnumLabels: map[string]jsplugin.LocalizedText{
					"default":   {"en": "Default", "zh": "默认"},
					"pro":       {"en": "Pro", "zh": "高质"},
					"sound":     {"en": "With audio", "zh": "含音频"},
					"pro-sound": {"en": "Pro with audio", "zh": "高质含音频"},
					"4k":        {"en": "4K", "zh": "4K"},
					"4k-sound":  {"en": "4K with audio", "zh": "4K 含音频"},
				},
			},
		},
		Examples: []jsplugin.UsageExample{
			{Label: "Default 5s", Facts: map[string]any{"seconds": 5, "mode": "default"}},
		},
	}, "kling-v3")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"seconds":    videoSecondsField(),
			"resolution": resolutionEnumField("Output video resolution", "输出视频分辨率", "480p", "1080p"),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "480p 10s", Facts: map[string]any{"seconds": 10, "resolution": "480p"}},
			{Label: "1080p 10s", Facts: map[string]any{"seconds": 10, "resolution": "1080p"}},
		},
	}, "kling-4-5", "kling-4.5", "kling-v4.5-preview", "kling-4.5-preview")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"seconds":    videoSecondsField(),
			"resolution": resolutionEnumField("Output video resolution", "输出视频分辨率", "720p"),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "720p 5s", Facts: map[string]any{"seconds": 5, "resolution": "720p"}},
		},
	}, "muse-video-2-0", "muse-video-2.0", "muse-video-2-ext")

	// Async image models.
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"image_count": imageCountField(),
			"resolution":  resolutionEnumField("Output image resolution", "输出图片分辨率", "1K", "2K", "4K"),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "2K 1 image", Facts: map[string]any{"image_count": 1, "resolution": "2K"}},
		},
	}, "nano-banana-2-1")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"image_count": imageCountField(),
			"resolution":  resolutionEnumField("Output image resolution", "输出图片分辨率", "1K", "2K", "4K", "8K"),
			"route": {
				Enum: []string{"ext", "official"},
				Description: jsplugin.LocalizedText{
					"en": "Serving route",
					"zh": "服务线路",
				},
				EnumLabels: map[string]jsplugin.LocalizedText{
					"ext":      {"en": "Standard", "zh": "标准档"},
					"official": {"en": "Official", "zh": "官方档"},
				},
			},
			"mode": {
				Enum: []string{"standard", "layer_decomposition"},
				Description: jsplugin.LocalizedText{
					"en": "Generation mode",
					"zh": "生成模式",
				},
				EnumLabels: map[string]jsplugin.LocalizedText{
					"standard":            {"en": "Standard", "zh": "标准模式"},
					"layer_decomposition": {"en": "Layer decomposition", "zh": "图层分离"},
				},
			},
			"stage": {
				Enum: []string{"estimate", "settled"},
				Description: jsplugin.LocalizedText{
					"en": "Billing stage",
					"zh": "计费阶段",
				},
				EnumLabels: map[string]jsplugin.LocalizedText{
					"estimate": {"en": "Pre-charge estimate", "zh": "提交预扣"},
					"settled":  {"en": "Completion settlement", "zh": "完成结算"},
				},
			},
			"credits": {
				Type: "number",
				Unit: "credit",
				Description: jsplugin.LocalizedText{
					"en": "Upstream cost unit price",
					"zh": "上游成本单价",
				},
			},
		},
		Examples: []jsplugin.UsageExample{
			{Label: "Standard 1K 1 image", Facts: map[string]any{"image_count": 1, "resolution": "1K", "route": "ext"}},
			{Label: "Official 2K 1 image", Facts: map[string]any{"image_count": 1, "resolution": "2K", "route": "official"}},
			{Label: "Layer decomposition 1K hold", Facts: map[string]any{"image_count": 1, "resolution": "1K", "route": "official", "mode": "layer_decomposition", "stage": "estimate", "credits": 0}},
			{Label: "Layer decomposition settled", Facts: map[string]any{"image_count": 3, "resolution": "1K", "route": "official", "mode": "layer_decomposition", "stage": "settled", "credits": 0.16}},
		},
	}, "nano-banana-3", "nano-banana-3-ext", "gemini-nano-banana-3")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"image_count": imageCountField(),
			"version": {
				Enum: []string{"flare", "sunburst"},
				Description: jsplugin.LocalizedText{
					"en": "Model version",
					"zh": "模型版本",
				},
				EnumLabels: map[string]jsplugin.LocalizedText{
					"flare":    {"en": "Flare", "zh": "Flare"},
					"sunburst": {"en": "Sunburst", "zh": "Sunburst"},
				},
			},
			"resolution": resolutionEnumField("Output image resolution", "输出图片分辨率", "1K", "2K", "4K"),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "Flare 1K 1 image", Facts: map[string]any{"image_count": 1, "version": "flare", "resolution": "1K"}},
			{Label: "Sunburst 4K 1 image", Facts: map[string]any{"image_count": 1, "version": "sunburst", "resolution": "4K"}},
		},
	}, "gpt-image-2.6", "gpt-image-2.6-ext")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"image_count": imageCountField(),
			"resolution":  resolutionEnumField("Output image resolution", "输出图片分辨率", "1K", "2K", "4K"),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "1K 1 image", Facts: map[string]any{"image_count": 1, "resolution": "1K"}},
			{Label: "4K 1 image", Facts: map[string]any{"image_count": 1, "resolution": "4K"}},
		},
	}, "gpt-image-2.6-flare", "gpt-image-2.6-sunburst")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"image_count": imageCountField(),
			"size":        resolutionEnumField("Output image size tier", "输出图片尺寸档位", "1K", "1.5K", "2K"),
		},
		Examples: []jsplugin.UsageExample{
			{Label: "2K 1 image", Facts: map[string]any{"image_count": 1, "size": "2K"}},
		},
	}, "seedream-5-5")
	register(flatImageCountSpec(),
		"nano-banana-2-lite",
		"nano-banana-2",
		"nano-banana-pro",
		"nano-banana-2-pro",
		"seedream-5-0-pro",
		"grok-imagine-image",
		"grok-imagine-image-pro",
		"grok-imagine-image-2-0",
		"grok-imagine-image-lite",
		"mj-v8-2",
		"midjourney-mj-v8.2",
	)
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"image_count": imageCountField(),
			"quality": {
				Enum: []string{"standard", "hd"},
				Description: jsplugin.LocalizedText{
					"en": "Output image quality",
					"zh": "输出图片画质",
				},
				EnumLabels: map[string]jsplugin.LocalizedText{
					"standard": {"en": "Standard", "zh": "标准"},
					"hd":       {"en": "HD", "zh": "高清"},
				},
			},
		},
		Examples: []jsplugin.UsageExample{
			{Label: "Standard 1 image", Facts: map[string]any{"image_count": 1, "quality": "standard"}},
		},
	}, "gpt-image-2.5-async", "image2.5-pro-async")

	// Per-unit native tasks.
	register(perUnitSpec("Music generation unit price", "音乐生成单价"), "suno")
	register(perUnitSpec("Sound effect unit price", "音效生成单价"), "suno-sounds")
	register(perUnitSpec("Image generation unit price", "图片生成单价"), "midjourney")
	register(perUnitSpec("Video generation unit price", "视频生成单价"), "grok-imagine-video-1-5")
	register(perUnitSpec("Voice clone unit price", "音色克隆单价"), "volc-voice-clone")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"units": {
				Type: "number",
				Unit: "count",
				UnitLabel: jsplugin.LocalizedText{
					"en": "voice",
					"zh": "个",
				},
				Description: jsplugin.LocalizedText{
					"en": "Voice clone unit price",
					"zh": "音色复刻单价",
				},
			},
			"characters": {
				Type: "number",
				Unit: "token",
				Description: jsplugin.LocalizedText{
					"en": "Preview speech unit price",
					"zh": "试听语音合成单价",
				},
			},
		},
		Examples: []jsplugin.UsageExample{
			{Label: "Voice only", Facts: map[string]any{"units": 1, "characters": 0}},
			{Label: "Voice with 100-char preview", Facts: map[string]any{"units": 1, "characters": 100}},
		},
	}, "minimax-voice-clone")
	register(NativeTaskUsageSpec{
		Schema: map[string]jsplugin.UsageFieldSchema{
			"units": {
				Type: "number",
				Unit: "count",
				UnitLabel: jsplugin.LocalizedText{
					"en": "voice",
					"zh": "个",
				},
				Description: jsplugin.LocalizedText{
					"en": "Voice design unit price",
					"zh": "音色设计单价",
				},
			},
			"characters": {
				Type: "number",
				Unit: "token",
				Description: jsplugin.LocalizedText{
					"en": "Preview speech unit price",
					"zh": "试听语音合成单价",
				},
			},
		},
		Examples: []jsplugin.UsageExample{
			{Label: "Voice with 100-char preview", Facts: map[string]any{"units": 1, "characters": 100}},
		},
	}, "minimax-voice-design")

	// Stage-settled credit tasks.
	register(stageSettledCreditSpec(),
		"zimage-makeup",
		"zimage-makeup-async",
		"ltx2.3-kj",
		"ltx2.3-kj-async",
	)

	return specs
}()

// LookupNativeTaskUsage returns a cloned usage schema and example list for a
// model handled by a native Go task adaptor, when registered.
func LookupNativeTaskUsage(model string) (map[string]jsplugin.UsageFieldSchema, []jsplugin.UsageExample, bool) {
	spec, ok := nativeTaskUsageSpecs[strings.ToLower(strings.TrimSpace(model))]
	if !ok {
		return nil, nil, false
	}
	return jsplugin.CloneUsageSchema(spec.Schema), jsplugin.CloneUsageExamples(spec.Examples), true
}

// HasNativeTaskUsage reports whether model has a native Go task usage schema.
func HasNativeTaskUsage(model string) bool {
	_, ok := nativeTaskUsageSpecs[strings.ToLower(strings.TrimSpace(model))]
	return ok
}

// HasGroupRouteDimension reports whether model scopes its billing route
// dimension per enabled group via channel model mapping.
func HasGroupRouteDimension(model string) bool {
	return strings.EqualFold(strings.TrimSpace(model), "nano-banana-3")
}

// NanoBanana3RouteForUpstreamModel maps an upstream model name onto the canonical
// billing route dimension for nano-banana-3.
func NanoBanana3RouteForUpstreamModel(upstreamModel string) string {
	trimmed := strings.ToLower(strings.TrimSpace(upstreamModel))
	if trimmed == "nano-banana-3-ext" || strings.HasSuffix(trimmed, "-ext") {
		return "ext"
	}
	return "official"
}
