package modelcontracts

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testVideoRuleDocument(model string, channel int, profile, variants string) string {
	channelType := constant.ChannelTypeOpenAI
	if profile == "apimart_video" {
		channelType = constant.ChannelTypeApiMart
	}
	return fmt.Sprintf(`{"models":{%q:[{
		"channel_id":%d,"channel_type":%d,"profile":%q,"upstream_model":%q,
		"base_url":"https://example.com/video/","evidence":"verified fixture",
		"operations":[%s]
	}]}}`, model, channel, channelType, profile, model, variants)
}

func TestVideoCapabilitiesPreserveReferenceModeAcrossChannelLimits(t *testing.T) {
	const variants = `{"id":"video_multi_ref","inputs":[{"slot":"reference_images","max":2},{"slot":"prompt"}]}`
	rules, err := ReadVideoCapabilities(strings.NewReader(testVideoRuleDocument("muse-video", 7, "openai_video", variants)))
	require.NoError(t, err)
	require.True(t, rules.Managed("muse-video"))
	assert.False(t, rules.Managed("seedance-2-5"))
	assert.True(t, rules.HasProtocol("muse-video", VideoProtocolOpenAI))
	assert.False(t, rules.HasProtocol("muse-video", VideoProtocolGenerations))
	assert.True(t, rules.UsesChannel(7))
	assert.False(t, rules.UsesChannel(8))
	assert.Equal(t, []int{7}, rules.ChannelIDs())

	identity, found := rules.ChannelIdentity("muse-video", 7)
	require.True(t, found)
	assert.Equal(t, VideoChannelIdentity{
		ChannelType: constant.ChannelTypeOpenAI, Profile: "openai_video", UpstreamModel: "muse-video",
		BaseURL: "https://example.com/video", Protocol: VideoProtocolOpenAI,
	}, identity)

	rule, found := rules.ChannelRule("muse-video", 7)
	require.True(t, found)
	require.Len(t, rule.Operations, 1)
	operation := rule.Operations[0]
	assert.Empty(t, operation.GatewayProtocol, "same-model protocol inherits the model contract")
	require.Len(t, operation.Inputs, 2)
	assert.Equal(t, "image_reference", operation.ModeKind)
	assert.Equal(t, "prompt", operation.Inputs[0].Slot)
	assert.Equal(t, "first_frame", operation.Inputs[1].FirstItemRole)
	require.NotNil(t, operation.Inputs[1].Max)
	assert.Equal(t, 2, *operation.Inputs[1].Max)

	for _, tc := range []struct {
		images   int
		accepted bool
	}{{1, false}, {2, true}, {10, false}} {
		request := VideoRequest{Operation: "video_multi_ref", Slots: map[string]int{"prompt": 1, "reference_images": tc.images}}
		assert.Equal(t, tc.accepted, rules.Accepts("muse-video", 7, request))
	}

	*rule.Operations[0].Inputs[1].Max = 10
	rule.Operations[0].Inputs[1].AllowedMimes[0] = "text/plain"
	rule.Operations[0].Parameters[1].Enum[0] = "bad"
	original, found := rules.ChannelRule("muse-video", 7)
	require.True(t, found)
	assert.Equal(t, 2, *original.Operations[0].Inputs[1].Max)
	assert.NotContains(t, original.Operations[0].Inputs[1].AllowedMimes, "text/plain")
	assert.NotContains(t, original.Operations[0].Parameters[1].Enum, "bad")

	fullMuseRules, err := ReadVideoCapabilities(strings.NewReader(testVideoRuleDocument("muse-video", 8, "openai_video", `{"id":"video_multi_ref"}`)))
	require.NoError(t, err)
	fullRule, found := fullMuseRules.ChannelRule("muse-video", 8)
	require.True(t, found)
	require.Len(t, fullRule.Operations, 1)
	fullOp := fullRule.Operations[0]
	assert.Equal(t, "multimodal_reference", fullOp.ModeKind)
	require.Len(t, fullOp.Inputs, 4)
	assert.Empty(t, fullOp.Inputs[1].FirstItemRole)
	assert.Equal(t, 10, *fullOp.Inputs[2].Max)
	assert.Equal(t, 10, *fullOp.Inputs[3].Max)
	assert.True(t, fullMuseRules.Accepts("muse-video", 8, VideoRequest{
		Operation: "video_multi_ref",
		Slots:     map[string]int{"prompt": 1, "reference_videos": 1},
	}))
	assert.True(t, fullMuseRules.Accepts("muse-video", 8, VideoRequest{
		Operation: "video_multi_ref",
		Slots:     map[string]int{"prompt": 1, "reference_images": 1, "reference_videos": 1, "reference_audios": 1},
	}))
	assert.False(t, fullMuseRules.Accepts("muse-video", 8, VideoRequest{
		Operation: "video_multi_ref",
		Slots:     map[string]int{"prompt": 1, "reference_videos": 11},
	}))
	assert.False(t, fullMuseRules.Accepts("muse-video", 8, VideoRequest{
		Operation: "video_multi_ref",
		Slots:     map[string]int{"prompt": 1},
	}))

	_, err = ReadVideoCapabilities(strings.NewReader(testVideoRuleDocument("muse-video", 9, "openai_video", `{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","min":1,"max":2}]}`)))
	require.Error(t, err, "explicit min=1 single-slot image override must remain rejected")
	_, err = ReadVideoCapabilities(strings.NewReader(testVideoRuleDocument("muse-video", 9, "openai_video", `{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"max":2}]}`)))
	require.Error(t, err, "explicit required=false single-slot image override must remain rejected")

	empty, err := ReadVideoCapabilities(strings.NewReader(`{"models":{"seedance-2.5":[]}}`))
	require.NoError(t, err)
	assert.True(t, empty.Managed("seedance-2-5"))
	assert.True(t, empty.Managed("SEEDANCE-2.5"))
	assert.False(t, empty.HasProtocol("seedance-2-5", VideoProtocolGenerations))
	assert.Empty(t, empty.NativeRequestModel("seedance-2-5"))
	_, found = empty.ChannelRule("seedance-2-5", 7)
	assert.False(t, found)
}

func TestVideoCapabilitiesMatchCompleteSeedanceVariants(t *testing.T) {
	const variants = `
		{
			"id":"video_multi_ref",
			"inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true}],
			"parameters":[{"name":"duration","fixed":-1},{"name":"resolution","fixed":"480p"},{"name":"generate_audio","fixed":false},{"name":"output_format","enum":["mov"]}]
		},
		{
			"id":"video_multi_ref",
			"inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":2}],
			"parameters":[{"name":"duration"},{"name":"resolution","fixed":"720p","default":"720p"},{"name":"generate_audio"}]
		},
		{"id":"text_to_video","parameters":[{"name":"output_format","fixed":"mov","default":"mov"}]}`
	rules, err := ReadVideoCapabilities(strings.NewReader(testVideoRuleDocument("seedance-2-5", 7, "apimart_video", variants)))
	require.NoError(t, err)
	rule, found := rules.ChannelRule("seedance-2.5", 7)
	require.True(t, found)
	assert.Equal(t, "seedance-2-5", rules.NativeRequestModel("seedance-2.5"))
	assert.Equal(t, VideoProtocolGenerations, rule.Operations[0].GatewayProtocol)
	assert.Equal(t, "multimodal_reference", rule.Operations[0].ModeKind)
	assert.True(t, rule.Operations[0].Parameters[0].Required)
	assert.True(t, rule.Operations[0].Parameters[1].Required)
	assert.True(t, rule.Operations[0].Parameters[2].Required, "static UI default must not authorize omission")
	assert.Equal(t, []string{"mov"}, rule.Operations[0].Output.Formats)
	assert.ElementsMatch(t, []string{"mp4", "mov"}, rule.Operations[1].Output.Formats)
	assert.Equal(t, []string{"mov"}, rule.Operations[2].Output.Formats)
	assert.True(t, rules.Accepts("seedance-2.5", 7, VideoRequest{
		Operation: "text_to_video",
		Slots:     map[string]int{"prompt": 1},
	}), "a verified default permits format omission")

	for _, tc := range []struct {
		name       string
		images     int
		parameters map[string]any
		accepted   bool
	}{
		{"auto with explicit false and allowed format", 10, map[string]any{"duration": -1, "resolution": "480p", "generate_audio": false, "output_format": "mov"}, true},
		{"wrong format", 10, map[string]any{"duration": -1, "resolution": "480p", "generate_audio": false, "output_format": "mp4"}, false},
		{"missing narrowed format", 10, map[string]any{"duration": -1, "resolution": "480p", "generate_audio": false}, false},
		{"duration gap", 10, map[string]any{"duration": 0, "resolution": "480p", "generate_audio": false, "output_format": "mov"}, false},
		{"mixed channel axes", 10, map[string]any{"duration": 10, "resolution": "720p"}, false},
		{"missing narrowed boolean", 10, map[string]any{"duration": -1, "resolution": "480p", "output_format": "mov"}, false},
		{"missing all references", 0, map[string]any{"duration": 10, "resolution": "720p"}, false},
		{"verified omitted resolution", 2, map[string]any{"duration": 10, "output_format": "mov"}, true},
		{"fallback format stays available", 2, map[string]any{"duration": 10, "output_format": "mp4"}, true},
		{"omission with no format restriction", 2, map[string]any{"duration": 10}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := VideoRequest{
				Operation:  "video_multi_ref",
				Slots:      map[string]int{"prompt": 1, "reference_images": tc.images},
				Parameters: tc.parameters,
			}
			assert.Equal(t, tc.accepted, rules.Accepts("seedance-2.5", 7, request))
		})
	}
}

func TestVideoCapabilitiesPublishMuseGatewayDuration(t *testing.T) {
	const variants = `
		{"id":"video_multi_ref","parameters":[{"name":"duration","minimum":5}]},
		{"id":"first_frame","parameters":[{"name":"duration","fixed":10}]}
	`
	rules, err := ReadVideoCapabilities(strings.NewReader(testVideoRuleDocument("muse-video", 7, "openai_video", variants)))
	require.NoError(t, err)
	rule, found := rules.ChannelRule("muse-video", 7)
	require.True(t, found)
	inherited := rule.Operations[0].Parameters[0]
	assert.Equal(t, 5, inherited.Default)
	assert.False(t, inherited.Required)
	fixed := rule.Operations[1].Parameters[0]
	assert.Nil(t, fixed.Default)
	assert.True(t, fixed.Required)

	for _, tc := range []struct{ variant, message string }{
		{`{"id":"text_to_video","parameters":[{"name":"aspect_ratio"}]}`, "requires a duration parameter"},
		{`{"id":"text_to_video","parameters":[{"name":"duration","default":6}]}`, "duration default conflicts"},
	} {
		_, err = ReadVideoCapabilities(strings.NewReader(testVideoRuleDocument("muse-video", 7, "openai_video", tc.variant)))
		require.ErrorContains(t, err, tc.message)
	}
}

func TestVideoCapabilitiesRejectUnverifiedClaims(t *testing.T) {
	const validMuse = `{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","max":2}]}`
	museFixture := testVideoRuleDocument("muse-video", 7, "openai_video", validMuse)
	const validEconomy = `{
		"id":"video_multi_ref",
		"inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"min":1,"max":1}],
		"parameters":[{"name":"duration","fixed":30},{"name":"aspect_ratio","fixed":"9:16"},{"name":"resolution","fixed":"480p"}]
	}`
	economyFixture := testVideoRuleDocument("seedance-2-5", 7, VideoProfileSeedance25OpenAI, validEconomy)
	for _, tc := range []struct {
		name      string
		document  string
		errorText string
	}{
		{"empty channel decision", testVideoRuleDocument("muse-video", 7, "openai_video", ""), "at least one operation"},
		{"missing native decoder", testVideoRuleDocument("muse-video", 7, "apimart_video", validMuse), "request_model must name a verified native request dialect"},
		{"unverified link credentials", strings.Replace(museFixture, "https://example.com/video/", "https://test@example.com/", 1), "base_url must be"},
		{"query string", strings.Replace(museFixture, "https://example.com/video/", "https://example.com/?", 1), "base_url must be"},
		{"unknown field", strings.Replace(museFixture, `"max":2`, `"maximum":2`, 1), "unrecognized field"},
		{"slot can exceed static cap", strings.Replace(museFixture, `"max":2`, `"max":11`, 1), "invalid upper count"},
		{"first item has a different role", strings.Replace(museFixture, `"max":2`, `"max":2,"firstItemRole":"last_frame"`, 1), "media semantics"},
		{"line MIME restriction cannot be enforced at selection", strings.Replace(museFixture, `"max":2`, `"max":2,"allowedMimes":["image/jpeg"]`, 1), "media semantics"},
		{"incompatible operation meaning", strings.Replace(museFixture, `"id":"video_multi_ref"`, `"id":"video_multi_ref","modeKind":"first_frame"`, 1), "conflicts with its model contract"},
		{"redundant format override", strings.Replace(museFixture, `"id":"video_multi_ref"`, `"id":"video_multi_ref","output":{"formats":["mp4"]}`, 1), "unrecognized field"},
		{"reference variant accepts zero assets", testVideoRuleDocument("seedance-2-5", 7, "apimart_video", `{"id":"video_multi_ref","inputs":[{"slot":"prompt"}]}`), "requires a reference slot"},
		{"single optional reference slot rejected", testVideoRuleDocument("seedance-2-5", 7, "apimart_video", `{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":2}]}`), "requires a reference slot"},
		{"unsupported model protocol", `{"models":{"grok-imagine-video-1-5":[]}}`, "no verified video protocol"},
		{"non-video model", `{"models":{"gemini-3-flash":[]}}`, "no live video contract"},
		{"stub model", `{"models":{"kling-v3":[]}}`, "no live video contract"},
		{"unknown model", `{"models":{"unknown-video":[]}}`, "no live video contract"},
		{"unsupported channel profile", testVideoRuleDocument("muse-video", 7, "unknown", validMuse), "identify a verified video route"},
		{"economy cannot use an unrelated public model", testVideoRuleDocument("muse-video", 7, VideoProfileSeedance25OpenAI, validEconomy), "identify a verified video route"},
		{"economy cannot use the native channel type", strings.Replace(economyFixture, `"channel_type":1`, `"channel_type":63`, 1), "identify a verified video route"},
		{"economy cannot publish more than one reference", strings.Replace(economyFixture, `"max":1`, `"max":2`, 1), "exactly one reference image"},
		{"economy fixes one resolution", strings.Replace(economyFixture, `,"fixed":"480p"`, "", 1), "one fixed 480p or 720p resolution"},
		{"economy cannot mix resolutions on a channel", testVideoRuleDocument("seedance-2-5", 7, VideoProfileSeedance25OpenAI, validEconomy+","+strings.Replace(validEconomy, "480p", "720p", 1)), "same fixed resolution"},
		{"duplicate aliases", `{"models":{"seedance-2-5":[],"seedance-2.5":[]}}`, "one channel array"},
		{"null is not an empty array", `{"models":{"seedance-2-5":null}}`, "one channel array"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadVideoCapabilities(strings.NewReader(tc.document))
			require.ErrorContains(t, err, tc.errorText)
		})
	}
}

func TestVideoCapabilitiesEnrollNewModelThroughVerifiedProtocols(t *testing.T) {
	restore := All()
	t.Cleanup(func() { loaded, loadErr = restore, nil })
	const mixedID = "synthetic-mixed-video"
	const nativeID = "synthetic-native-video"
	document := buildSpecDir(t, map[string]string{
		mixedID + ".json": `{
			"model_id":"synthetic-mixed-video","family":"video","status":"documented",
			"gateway":{"profile":"openai_video","operations":["text_to_video","video_multi_ref"],
				"mode_kinds":{"text_to_video":"text_to_video","video_multi_ref":"image_reference"}},
			"reference_images":{"min":2,"max":6},"durations_seconds":{"min":4,"max":30,"allowed":[4,5,10,12,30]},
			"aspect_ratios":["16:9","9:16"],"output_formats":["mp4"]
		}`,
		nativeID + ".json": `{
			"model_id":"synthetic-native-video","family":"video","status":"documented",
			"gateway":{"profile":"apimart_video","request_model":"seedance-2-5","operations":["video_multi_ref"],
				"mode_kinds":{"video_multi_ref":"image_reference"}},
			"reference_images":{"min":1,"max":6},"durations_seconds":{"min":4,"max":30},
			"resolutions":["480p","720p"],"aspect_ratios":["16:9","9:16"],"output_formats":["mp4"]
		}`,
	})
	loaded, loadErr = *document, nil
	assert.Equal(t, VideoProtocolOpenAI, document.Models[mixedID].GatewayProtocol)
	assert.Equal(t, VideoProtocolGenerations, document.Models[nativeID].GatewayProtocol)
	assert.Contains(t, document.Models[nativeID].Operations[0].Parameters, Parameter{
		Name: "duration", Type: "integer", Required: true,
		Minimum: float64Pointer(4), Maximum: float64Pointer(30), Step: float64Pointer(1),
	})

	const mixedRules = `{"models":{"synthetic-mixed-video":[
		{"channel_id":10,"channel_type":%d,"profile":"openai_video","upstream_model":"muse-video",
			"base_url":"https://example.com/video","evidence":"openai fixture","operations":[{"id":"text_to_video"}]},
		{"channel_id":20,"channel_type":%d,"profile":"apimart_video","request_model":"seedance-2-5",
			"upstream_model":"synthetic-wire-model","base_url":"https://example.com/native",
			"evidence":"native fixture","operations":[{"id":"text_to_video","parameters":[{"name":"duration","fixed":10}]}]}
	]}}`
	config := fmt.Sprintf(mixedRules, constant.ChannelTypeOpenAI, constant.ChannelTypeApiMart)
	rules, err := ReadVideoCapabilities(strings.NewReader(config))
	require.NoError(t, err)
	assert.True(t, rules.Managed(mixedID))
	assert.True(t, rules.HasProtocol(mixedID, VideoProtocolOpenAI))
	assert.True(t, rules.HasProtocol(mixedID, VideoProtocolGenerations))
	assert.Equal(t, "seedance-2-5", rules.NativeRequestModel(mixedID))
	for id, protocol := range map[int]string{10: VideoProtocolOpenAI, 20: VideoProtocolGenerations} {
		rule, found := rules.ChannelRule(mixedID, id)
		require.True(t, found)
		require.Len(t, rule.Operations, 1)
		operation := rule.Operations[0]
		assert.Equal(t, protocol, operation.GatewayProtocol)
		encoded, err := common.Marshal(operation)
		require.NoError(t, err)
		assert.Contains(t, string(encoded), fmt.Sprintf(`"gateway_protocol":%q`, protocol))
		for _, privateField := range []string{"request_model", "upstream_model", "base_url", "evidence"} {
			assert.NotContains(t, string(encoded), privateField)
		}
	}
	request := VideoRequest{
		Operation: "text_to_video", Protocol: VideoProtocolOpenAI,
		Slots: map[string]int{"prompt": 1}, Parameters: map[string]any{"duration": 10},
	}
	assert.True(t, rules.Accepts(mixedID, 10, request))
	assert.False(t, rules.Accepts(mixedID, 20, request))
	request.Parameters["duration"] = 11
	assert.False(t, rules.Accepts(mixedID, 10, request))
	request.Parameters["duration"] = 10
	request.Protocol = VideoProtocolGenerations
	assert.False(t, rules.Accepts(mixedID, 10, request))
	assert.True(t, rules.Accepts(mixedID, 20, request))
	request.Parameters["duration"] = 12
	assert.False(t, rules.Accepts(mixedID, 20, request))
	delete(request.Parameters, "duration")
	assert.False(t, rules.Accepts(mixedID, 20, request))

	nativeRules := testVideoRuleDocument(nativeID, 30, "apimart_video", `{
		"id":"video_multi_ref",
		"inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":4}],
		"parameters":[{"name":"resolution","fixed":"720p"},{"name":"duration"}]
	}`)
	rules, err = ReadVideoCapabilities(strings.NewReader(nativeRules))
	require.NoError(t, err)
	rule, found := rules.ChannelRule(nativeID, 30)
	require.True(t, found)
	require.Len(t, rule.Operations, 1)
	assert.Empty(t, rule.Operations[0].GatewayProtocol, "same-model protocol inherits the model contract")

	for _, tc := range []struct{ name, config, message string }{
		{
			"native cannot claim ordered first image",
			strings.Replace(config, `{"id":"text_to_video","parameters":[{"name":"duration","fixed":10}]}`,
				`{"id":"video_multi_ref"}`, 1),
			"incompatible media semantics",
		},
		{
			"new alias cannot claim auto billing",
			strings.Replace(config, `"fixed":10`, `"fixed":-1`, 1),
			"fixed value is outside",
		},
		{
			"native variant cannot omit duration",
			strings.Replace(config, `[{"name":"duration","fixed":10}]`, `[]`, 1),
			"requires a duration parameter",
		},
		{
			"native variant cannot default duration",
			strings.Replace(config, `"fixed":10`, `"default":10`, 1),
			"duration requires an explicit value",
		},
		{
			"unverified native dialect",
			strings.Replace(config, `"request_model":"seedance-2-5"`, `"request_model":"unknown"`, 1),
			"request_model must name a verified native request dialect",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadVideoCapabilities(strings.NewReader(tc.config))
			require.ErrorContains(t, err, tc.message)
		})
	}
}

func TestGatewaySpecRejectsUnsupportedNativeDecoder(t *testing.T) {
	_, err := buildSpecDirResult(t, map[string]string{
		"synthetic-video.json": `{
			"model_id":"synthetic-video","family":"video","status":"documented",
			"gateway":{"profile":"apimart_video","request_model":"wan-3.0","operations":["text_to_video"]}
		}`,
	})
	require.ErrorContains(t, err, "not a verified request dialect")
}

func TestGatewaySpecRejectsIncompatibleNativeOperations(t *testing.T) {
	const template = `{
		"model_id":%q,"family":"video","status":"documented",
		"gateway":{"profile":"apimart_video","request_model":"seedance-2-5","operations":[%q]}
		%s
	}`
	const nonAdaptive = `,"parameters":[{"name":"aspect_ratio","type":"enum","enum":["16:9"]}]`
	for _, tc := range []struct {
		name, model, operation, fields, message string
	}{
		{"missing duration", "synthetic-video", "text_to_video", "", "requires a duration parameter"},
		{"default duration", "synthetic-video", "text_to_video", `,"durations_seconds":{"min":4,"max":30,"default":10}`, "duration requires an explicit value"},
		{"extend ratio", "synthetic-video", "video_extend", `,"durations_seconds":{"min":4,"max":30}` + nonAdaptive, `parameter "aspect_ratio" exceeds`},
		{"legacy edit ratio", "seedance-2-5", "video_edit", nonAdaptive, `parameter "aspect_ratio" exceeds`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildSpecDirResult(t, map[string]string{
				tc.model + ".json": fmt.Sprintf(template, tc.model, tc.operation, tc.fields),
			})
			require.ErrorContains(t, err, tc.message)
		})
	}
}

func TestVideoCapabilitiesSeedanceMultimodalOpenAIAndFlash(t *testing.T) {
	seedanceOpenAIRule := func(id int, upstream, res, resLine, refLine string) string {
		const ratios = `["16:9","9:16","1:1","4:3","3:4","21:9"]`
		const duration = `{"name":"duration","type":"integer","minimum":5,"maximum":30}`
		resParam := fmt.Sprintf(`{"name":"resolution","type":"enum","enum":[%q],"fixed":%q}`, res, res)
		if resLine != "" {
			resParam = resLine
		}
		multiRefInputs := `[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":30},{"slot":"reference_audios","max":10}]`
		if refLine != "" {
			multiRefInputs = refLine
		}
		return fmt.Sprintf(`{
			"channel_id":%d,"channel_type":%d,"profile":%q,"upstream_model":%q,
			"base_url":"https://example.com/v1","evidence":"verified test fixture",
			"operations":[
				{"id":"text_to_video","parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":%s}]},
				{"id":"first_frame","parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
				{"id":"first_last_frame","parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
				{"id":"video_multi_ref","inputs":%s,"parameters":[%s,%s,{"name":"aspect_ratio","type":"enum","enum":%s}]}
			]
		}`, id, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI, upstream,
			duration, resParam, ratios,
			duration, resParam,
			duration, resParam,
			multiRefInputs, duration, resParam, ratios)
	}

	const plusRefs = `[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":30},{"slot":"reference_videos","max":10},{"slot":"reference_audios","max":10}]`
	const imgOnlyRefs = `[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":30}]`
	doc := fmt.Sprintf(`{"models":{"seedance-2-5":[%s,%s,%s,%s]}}`,
		seedanceOpenAIRule(101, "BT-2.5-480p", "480p", "", ""),
		seedanceOpenAIRule(102, "sd-2.5-720p-pro", "720p", "", ""),
		seedanceOpenAIRule(103, "sd-2.5-1080p-plus", "1080p", "", plusRefs),
		seedanceOpenAIRule(104, "sd-2.5-720p-img", "720p", "", imgOnlyRefs),
	)
	rules, err := ReadVideoCapabilities(strings.NewReader(doc))
	require.NoError(t, err)
	assert.True(t, rules.HasSeedanceMultimodalOpenAI("seedance-2-5"))
	assert.False(t, rules.HasSeedance25OpenAI("seedance-2-5"))
	assert.True(t, rules.HasProtocol("seedance-2-5", VideoProtocolOpenAI))

	ecoRule, found := rules.ChannelRule("seedance-2-5", 101)
	require.True(t, found)
	assert.Equal(t, "multimodal_reference", ecoRule.Operations[3].ModeKind, "images + audio sets multimodal_reference")
	imgOnlyRule, found := rules.ChannelRule("seedance-2-5", 104)
	require.True(t, found)
	assert.Equal(t, "image_reference", imgOnlyRule.Operations[3].ModeKind, "images-only sets image_reference")
	assert.True(t, rules.Accepts("seedance-2-5", 101, VideoRequest{
		Operation:  "first_frame",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "first_frame": 1},
		Parameters: map[string]any{"duration": 5, "resolution": "480p"},
	}), "first_frame with default adaptive accepts omitted aspect_ratio")
	assert.False(t, rules.Accepts("seedance-2-5", 101, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "reference_images": 1, "reference_videos": 1},
		Parameters: map[string]any{"duration": 5, "resolution": "480p", "aspect_ratio": "16:9"},
	}), "30-0-10 channel must reject reference_videos")
	assert.False(t, rules.Accepts("seedance-2-5", 101, VideoRequest{
		Operation:  "text_to_video",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1},
		Parameters: map[string]any{"duration": 4, "resolution": "480p", "aspect_ratio": "16:9"},
	}), "channel minimum 5 rejects duration 4")

	plusRule, found := rules.ChannelRule("seedance-2-5", 103)
	require.True(t, found)
	assert.Equal(t, "multimodal_reference", plusRule.Operations[3].ModeKind, "reference_videos promotes modeKind to multimodal_reference")
	assert.True(t, rules.Accepts("seedance-2-5", 103, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "reference_images": 3, "reference_videos": 2, "reference_audios": 1},
		Parameters: map[string]any{"duration": 12, "resolution": "1080p", "aspect_ratio": "16:9"},
	}))
	assert.True(t, rules.Accepts("seedance-2-5", 103, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "reference_videos": 1},
		Parameters: map[string]any{"duration": 12, "resolution": "1080p", "aspect_ratio": "16:9"},
	}), "multimodal plus variant must accept pure-video reference without images")
	assert.True(t, rules.Accepts("seedance-2-5", 103, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "reference_images": 1},
		Parameters: map[string]any{"duration": 12, "resolution": "1080p", "aspect_ratio": "16:9"},
	}), "multimodal plus variant must accept pure-image reference without video/audio")
	assert.False(t, rules.Accepts("seedance-2-5", 103, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1},
		Parameters: map[string]any{"duration": 12, "resolution": "1080p", "aspect_ratio": "16:9"},
	}), "multimodal variant must still reject zero reference assets")

	// Mixed native + OpenAI Flash configuration, including omitted vs explicit request_model.
	flashRefs := `[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":10},{"slot":"reference_audios","max":5}]`
	for _, explicitReqModel := range []string{"", `"request_model":"seedance-2-5-flash",`} {
		flashDoc := fmt.Sprintf(`{"models":{"seedance-2-5-flash":[
			{"channel_id":201,"channel_type":%d,"profile":"apimart_video",%s"upstream_model":"seedance-2-5-flash",
			 "base_url":"https://example.com/native","evidence":"verified native",
			 "operations":[{"id":"text_to_video"},{"id":"first_frame"},{"id":"first_last_frame"},{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true}]},{"id":"video_edit"},{"id":"video_extend"}]},
			{"channel_id":202,"channel_type":%d,"profile":%q,"upstream_model":"jiuyue-sd25-flash-480p",
			 "base_url":"https://example.com/openai","evidence":"verified eco",
			 "operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]},
				{"id":"video_multi_ref","inputs":%s,"parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			 ]}
		]}}`, constant.ChannelTypeApiMart, explicitReqModel, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI, flashRefs)
		flashRules, err := ReadVideoCapabilities(strings.NewReader(flashDoc))
		require.NoError(t, err)
		assert.Equal(t, "seedance-2-5-flash", flashRules.NativeRequestModel("seedance-2-5-flash"))
		assert.True(t, flashRules.HasProtocol("seedance-2-5-flash", VideoProtocolGenerations))
		assert.True(t, flashRules.HasProtocol("seedance-2-5-flash", VideoProtocolOpenAI))
		assert.True(t, flashRules.HasSeedanceMultimodalOpenAI("seedance-2-5-flash"))
	}

	// Reject invalid seedance_openai_video declarations.
	for _, tc := range []struct {
		name, doc, wantErr string
	}{
		{
			"video_edit non-executable on seedance-2-5",
			fmt.Sprintf(`{"models":{"seedance-2-5":[{"channel_id":1,"channel_type":%d,"profile":%q,"upstream_model":"x","base_url":"https://example.com","evidence":"e","operations":[{"id":"video_edit","parameters":[{"name":"duration","type":"integer","fixed":-1},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI),
			"is not executable",
		},
		{
			"duration fixed -1 rejected on OpenAI profile",
			fmt.Sprintf(`{"models":{"seedance-2-5":[{"channel_id":1,"channel_type":%d,"profile":%q,"upstream_model":"x","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","fixed":-1},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI),
			"outside the parameter's choices",
		},
		{
			"mixed resolutions on single channel rejected",
			fmt.Sprintf(`{"models":{"seedance-2-5":[{"channel_id":1,"channel_type":%d,"profile":%q,"upstream_model":"x","base_url":"https://example.com","evidence":"e","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"}]},
				{"id":"first_frame","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"}]}
			]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI),
			"same fixed resolution",
		},
		{
			"missing fixed resolution rejected",
			fmt.Sprintf(`{"models":{"seedance-2-5":[{"channel_id":1,"channel_type":%d,"profile":%q,"upstream_model":"x","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"]}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI),
			"one fixed resolution",
		},
		{
			"flash OpenAI rejects 1080p",
			fmt.Sprintf(`{"models":{"seedance-2-5-flash":[{"channel_id":1,"channel_type":%d,"profile":%q,"upstream_model":"x","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["1080p"],"fixed":"1080p"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI),
			"unsupported or repeated values",
		},
		{
			"flash OpenAI rejects >10 reference images",
			fmt.Sprintf(`{"models":{"seedance-2-5-flash":[{"channel_id":1,"channel_type":%d,"profile":%q,"upstream_model":"x","base_url":"https://example.com","evidence":"e","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":11}],"parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI),
			"invalid upper count",
		},
		{
			"flash OpenAI rejects video_edit",
			fmt.Sprintf(`{"models":{"seedance-2-5-flash":[{"channel_id":1,"channel_type":%d,"profile":%q,"upstream_model":"x","base_url":"https://example.com","evidence":"e","operations":[{"id":"video_edit"}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI),
			"is not supported",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadVideoCapabilities(strings.NewReader(tc.doc))
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestVideoCapabilitiesInputGroupsAndMultiVideoProfiles(t *testing.T) {
	// 1. Optional multimodal slots emit inputGroups and reject 0-media requests,
	// whereas a required single reference slot omits inputGroups.
	seedanceDoc := fmt.Sprintf(`{"models":{"seedance-2-5":[
		{"channel_id":98,"channel_type":%d,"profile":%q,"upstream_model":"sd-2.5-720p-plus","base_url":"https://example.com/openai","evidence":"e","operations":[
			{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":30},{"slot":"reference_videos","max":10},{"slot":"reference_audios","max":10}],
			 "parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio"}]}
		]},
		{"channel_id":79,"channel_type":%d,"profile":%q,"upstream_model":"sd-2.5-480p-pro","base_url":"https://example.com/openai","evidence":"e","operations":[
			{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"min":1,"max":30},{"slot":"reference_audios","max":10}],
			 "parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio"}]}
		]}
	]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI)
	seedanceRules, err := ReadVideoCapabilities(strings.NewReader(seedanceDoc))
	require.NoError(t, err)

	plusRule, ok := seedanceRules.ChannelRule("seedance-2-5", 98)
	require.True(t, ok)
	assert.Equal(t, []InputGroup{{
		Slots:    []string{"reference_images", "reference_videos", "reference_audios"},
		MinTotal: 1,
	}}, plusRule.Operations[0].InputGroups)
	assert.False(t, seedanceRules.Accepts("seedance-2-5", 98, VideoRequest{
		Operation: "video_multi_ref", Protocol: VideoProtocolOpenAI,
		Slots: map[string]int{"prompt": 1}, Parameters: map[string]any{"duration": 5, "resolution": "720p"},
	}))
	assert.True(t, seedanceRules.Accepts("seedance-2-5", 98, VideoRequest{
		Operation: "video_multi_ref", Protocol: VideoProtocolOpenAI,
		Slots: map[string]int{"prompt": 1, "reference_videos": 1}, Parameters: map[string]any{"duration": 5, "resolution": "720p"},
	}))

	proRule, ok := seedanceRules.ChannelRule("seedance-2-5", 79)
	require.True(t, ok)
	assert.Empty(t, proRule.Operations[0].InputGroups)

	// 2. wan-3.0 compiles both wan_openai_video and native apimart_video (including
	// file/url slots), while minimax-h3-video compiles autodl_h3_video (including
	// promptless digital_human).
	multiDoc := fmt.Sprintf(`{"models":{
		"wan-3.0":[
			{"channel_id":90,"channel_type":%d,"profile":%q,"upstream_model":"wan30-720p","base_url":"https://example.com/openai","evidence":"e","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]},
				{"id":"first_frame","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","min":0,"max":10},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],
				 "parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]}
			]},
			{"channel_id":101,"channel_type":%d,"profile":"apimart_video","upstream_model":"wan3.0-text-to-video","base_url":"https://example.com/native","evidence":"e","operations":[
				{"id":"text_to_video"},
				{"id":"first_frame"},
				{"id":"first_last_frame"},
				{"id":"video_multi_ref"},
				{"id":"document_to_video"},
				{"id":"webpage_to_video"}
			]}
		],
		"minimax-h3-video":[
			{"channel_id":104,"channel_type":%d,"profile":%q,"upstream_model":"minimax_h3_image_audio_to_video","base_url":"https://example.com/autodl","evidence":"e","operations":[
				{"id":"digital_human","parameters":[{"name":"duration","minimum":1,"maximum":15},{"name":"resolution","enum":["480p","768p"]},{"name":"aspect_ratio","enum":["16:9","9:16"]}]}
			]}
		]
	}}`, constant.ChannelTypeOpenAI, VideoProfileWanOpenAI, constant.ChannelTypeApiMart, constant.ChannelTypeTaskPlugin, VideoProfileAutoDLH3Video)

	multiRules, err := ReadVideoCapabilities(strings.NewReader(multiDoc))
	require.NoError(t, err)
	assert.True(t, multiRules.HasWanOpenAI("wan-3.0"))
	assert.True(t, multiRules.HasAutoDLH3Video("minimax-h3-video"))
	assert.Equal(t, "wan-3.0", multiRules.NativeRequestModel("wan-3.0"))
	assert.True(t, multiRules.Accepts("wan-3.0", 101, VideoRequest{
		Operation: "document_to_video", Protocol: VideoProtocolGenerations,
		Slots: map[string]int{"prompt": 1, "file": 1}, Parameters: map[string]any{"resolution": "720P", "duration": 5},
	}))
	assert.True(t, multiRules.Accepts("minimax-h3-video", 104, VideoRequest{
		Operation: "digital_human", Protocol: VideoProtocolOpenAI,
		Slots: map[string]int{"reference_image": 1, "reference_audio": 1}, Parameters: map[string]any{"resolution": "480p", "aspect_ratio": "9:16"},
	}))
	h3Rule, ok := multiRules.ChannelRule("minimax-h3-video", 104)
	require.True(t, ok)
	assert.Equal(t, VideoProtocolOpenAI, h3Rule.Operations[0].GatewayProtocol)

	for _, badDoc := range []string{
		fmt.Sprintf(`{"models":{"wan-3.0":[{"channel_id":90,"channel_type":%d,"profile":%q,"upstream_model":"wan30-720p","base_url":"https://example.com","evidence":"e","operations":[{"id":"first_last_frame","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720P"],"fixed":"720P"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileWanOpenAI),
		fmt.Sprintf(`{"models":{"minimax-h3-video":[{"channel_id":104,"channel_type":%d,"profile":%q,"upstream_model":"x","base_url":"https://example.com","evidence":"e","operations":[{"id":"digital_human","parameters":[{"name":"resolution","enum":["1080p"]}]}]}]}}`, constant.ChannelTypeTaskPlugin, VideoProfileAutoDLH3Video),
	} {
		_, err := ReadVideoCapabilities(strings.NewReader(badDoc))
		require.Error(t, err)
	}
}

func TestVideoCapabilitiesHappyWanRules(t *testing.T) {
	// Non-video-input rollout subset and full 7-operation rule both compile under apimart_video.
	subsetDoc := fmt.Sprintf(`{"models":{"happywan":[
		{"channel_id":201,"channel_type":%d,"profile":"apimart_video","upstream_model":"happywan","base_url":"https://example.com/native","evidence":"initial rollout without video inputs","operations":[
			{"id":"text_to_video"},
			{"id":"first_frame"},
			{"id":"end_frame"},
			{"id":"first_last_frame"},
			{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","min":0,"max":50},{"slot":"reference_audios","min":0,"max":10}]}
		]}
	]}}`, constant.ChannelTypeApiMart)
	subsetRules, err := ReadVideoCapabilities(strings.NewReader(subsetDoc))
	require.NoError(t, err)
	assert.Equal(t, "happywan", subsetRules.NativeRequestModel("happywan"))
	assert.True(t, subsetRules.Accepts("happywan", 201, VideoRequest{
		Operation:  "end_frame",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1, "last_frame": 1},
		Parameters: map[string]any{"duration": 45, "resolution": "1080P", "aspect_ratio": "16:9", "generate_audio": true},
	}))
	assert.False(t, subsetRules.Accepts("happywan", 201, VideoRequest{
		Operation: "video_multi_ref",
		Protocol:  VideoProtocolGenerations,
		Slots:     map[string]int{"prompt": 1, "reference_videos": 1},
	}))

	fullDoc := fmt.Sprintf(`{"models":{"happywan":[
		{"channel_id":202,"channel_type":%d,"profile":"apimart_video","upstream_model":"happywan","base_url":"https://example.com/native","evidence":"full 7-op fixture","operations":[
			{"id":"text_to_video"},
			{"id":"first_frame"},
			{"id":"end_frame"},
			{"id":"first_last_frame"},
			{"id":"video_multi_ref"},
			{"id":"video_edit","parameters":[{"name":"duration","fixed":-1},{"name":"resolution"},{"name":"aspect_ratio"},{"name":"generate_audio"}]},
			{"id":"video_extend"}
		]}
	]}}`, constant.ChannelTypeApiMart)
	fullRules, err := ReadVideoCapabilities(strings.NewReader(fullDoc))
	require.NoError(t, err)
	assert.True(t, fullRules.Accepts("happywan", 202, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1, "reference_images": 50},
		Parameters: map[string]any{"duration": 45, "resolution": "480P", "aspect_ratio": "adaptive"},
	}))
	assert.True(t, fullRules.Accepts("happywan", 202, VideoRequest{
		Operation:  "video_edit",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1, "source_videos": 1},
		Parameters: map[string]any{"duration": -1, "aspect_ratio": "adaptive"},
	}))

	for _, badDoc := range []string{
		fmt.Sprintf(`{"models":{"happywan":[{"channel_id":203,"channel_type":%d,"profile":%q,"upstream_model":"hw","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["1080p"],"fixed":"1080p"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI),
		fmt.Sprintf(`{"models":{"happywan":[{"channel_id":203,"channel_type":%d,"profile":"apimart_video","upstream_model":"happywan","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","minimum":1,"maximum":45}]}]}]}}`, constant.ChannelTypeApiMart),
		fmt.Sprintf(`{"models":{"happywan":[{"channel_id":203,"channel_type":%d,"profile":"apimart_video","upstream_model":"happywan","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","minimum":2,"maximum":46}]}]}]}}`, constant.ChannelTypeApiMart),
		fmt.Sprintf(`{"models":{"happywan":[{"channel_id":203,"channel_type":%d,"profile":"apimart_video","upstream_model":"happywan","base_url":"https://example.com","evidence":"e","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","max":51}]}]}]}}`, constant.ChannelTypeApiMart),
	} {
		_, err := ReadVideoCapabilities(strings.NewReader(badDoc))
		require.Error(t, err)
	}

	// Dual-protocol happywan (native apimart_video + happywan_openai_video) and happywan-task compile cleanly.
	openAIDoc := fmt.Sprintf(`{"models":{
		"happywan":[
			{"channel_id":202,"channel_type":%d,"profile":"apimart_video","upstream_model":"happywan","base_url":"https://example.com/native","evidence":"native fixture","operations":[{"id":"text_to_video"}]},
			{"channel_id":204,"channel_type":%d,"profile":%q,"upstream_model":"happywan-480-nv","base_url":"https://example.com/openai","evidence":"openai 480p","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["480P"],"fixed":"480P"},{"name":"aspect_ratio","enum":["21:9","16:9","4:3","1:1","3:4","9:16"]}]},
				{"id":"first_frame","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["480P"],"fixed":"480P"},{"name":"aspect_ratio"}]},
				{"id":"first_last_frame","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["480P"],"fixed":"480P"},{"name":"aspect_ratio"}]},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","min":0,"max":50},{"slot":"reference_audios","min":0,"max":10}],"parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["480P"],"fixed":"480P"},{"name":"aspect_ratio","enum":["21:9","16:9","4:3","1:1","3:4","9:16"]}]}
			]}
		],
		"happywan-task":[
			{"channel_id":205,"channel_type":%d,"profile":%q,"upstream_model":"happywan-720-fixed-nv","base_url":"https://example.com/openai","evidence":"openai fixed 720p","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]},
				{"id":"first_frame","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]},
				{"id":"first_last_frame","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","min":0,"max":50},{"slot":"reference_audios","min":0,"max":10}],"parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]}
			]}
		]
	}}`, constant.ChannelTypeApiMart, constant.ChannelTypeOpenAI, VideoProfileHappyWanOpenAI, constant.ChannelTypeOpenAI, VideoProfileHappyWanOpenAI)

	hwOpenAIRules, err := ReadVideoCapabilities(strings.NewReader(openAIDoc))
	require.NoError(t, err)
	assert.True(t, hwOpenAIRules.HasHappyWanOpenAI("happywan"))
	assert.True(t, hwOpenAIRules.HasHappyWanOpenAI("happywan-task"))
	assert.True(t, hwOpenAIRules.HasProtocol("happywan", VideoProtocolGenerations))
	assert.True(t, hwOpenAIRules.HasProtocol("happywan", VideoProtocolOpenAI))
	assert.True(t, hwOpenAIRules.Accepts("happywan", 204, VideoRequest{
		Operation:  "first_frame",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "first_frame": 1},
		Parameters: map[string]any{"duration": 4, "resolution": "480P", "aspect_ratio": "adaptive"},
	}))
	assert.False(t, hwOpenAIRules.Accepts("happywan", 204, VideoRequest{
		Operation:  "text_to_video",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1},
		Parameters: map[string]any{"duration": 4, "resolution": "480P", "aspect_ratio": "adaptive"},
	}))
	assert.True(t, hwOpenAIRules.Accepts("happywan-task", 205, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "reference_images": 2, "reference_audios": 1},
		Parameters: map[string]any{"duration": 5, "resolution": "720P", "aspect_ratio": "16:9"},
	}))

	// Reject adaptive ratio on T2V, duration < 4, and reference_videos on happywan_openai_video.
	for _, badOpenAI := range []string{
		fmt.Sprintf(`{"models":{"happywan":[{"channel_id":206,"channel_type":%d,"profile":%q,"upstream_model":"hw","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["480P"],"fixed":"480P"},{"name":"aspect_ratio"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileHappyWanOpenAI),
		fmt.Sprintf(`{"models":{"happywan-task":[{"channel_id":206,"channel_type":%d,"profile":%q,"upstream_model":"hw","base_url":"https://example.com","evidence":"e","operations":[{"id":"end_frame","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileHappyWanOpenAI),
		fmt.Sprintf(`{"models":{"happywan":[{"channel_id":206,"channel_type":%d,"profile":%q,"upstream_model":"hw","base_url":"https://example.com","evidence":"e","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_videos","min":0,"max":1}],"parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["480P"],"fixed":"480P"},{"name":"aspect_ratio","enum":["16:9"]}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileHappyWanOpenAI),
		fmt.Sprintf(`{"models":{"happywan-task":[{"channel_id":206,"channel_type":%d,"profile":%q,"upstream_model":"hw","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","minimum":3,"maximum":45},{"name":"resolution","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileHappyWanOpenAI),
		fmt.Sprintf(`{"models":{"happywan-task":[{"channel_id":206,"channel_type":%d,"profile":%q,"upstream_model":"hw","base_url":"https://example.com","evidence":"e","operations":[
			{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["480P"],"fixed":"480P"},{"name":"aspect_ratio"}]},
			{"id":"first_frame","parameters":[{"name":"duration","minimum":4,"maximum":45},{"name":"resolution","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio"}]}
		]}]}}`, constant.ChannelTypeOpenAI, VideoProfileHappyWanOpenAI),
	} {
		_, err := ReadVideoCapabilities(strings.NewReader(badOpenAI))
		require.Error(t, err)
	}
}

func TestVideoCapabilitiesKling45Rules(t *testing.T) {
	doc := fmt.Sprintf(`{"models":{
		"kling-4-5":[
			{"channel_id":32,"channel_type":%d,"profile":"apimart_video","upstream_model":"kling-v4.5-preview","base_url":"https://example.com/native","evidence":"native","operations":[
				{"id":"text_to_video"},
				{"id":"first_frame"},
				{"id":"first_last_frame"}
			]},
			{"channel_id":151,"channel_type":%d,"profile":%q,"upstream_model":"kling-4.5","base_url":"https://example.com/openai","evidence":"openai 480p","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":10,"maximum":45},{"name":"resolution","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio","enum":["21:9","16:9","4:3","1:1","3:4","9:16"]}]},
				{"id":"first_frame","parameters":[{"name":"duration","minimum":10,"maximum":45},{"name":"resolution","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio"}]},
				{"id":"first_last_frame","parameters":[{"name":"duration","minimum":10,"maximum":45},{"name":"resolution","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio"}]}
			]}
		]
	}}`, constant.ChannelTypeApiMart, constant.ChannelTypeOpenAI, VideoProfileKling45OpenAI)

	rules, err := ReadVideoCapabilities(strings.NewReader(doc))
	require.NoError(t, err)
	assert.True(t, rules.HasKling45OpenAI("kling-4-5"))
	assert.True(t, rules.HasProtocol("kling-4-5", VideoProtocolGenerations))
	assert.True(t, rules.HasProtocol("kling-4-5", VideoProtocolOpenAI))
	assert.True(t, rules.Accepts("kling-4-5", 151, VideoRequest{
		Operation:  "first_last_frame",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "first_frame": 1, "last_frame": 1},
		Parameters: map[string]any{"duration": 10, "resolution": "480p", "aspect_ratio": "adaptive"},
	}))
	assert.False(t, rules.Accepts("kling-4-5", 151, VideoRequest{
		Operation:  "text_to_video",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1},
		Parameters: map[string]any{"duration": 5, "resolution": "480p"},
	}))
	bad := fmt.Sprintf(`{"models":{"kling-4-5":[{"channel_id":151,"channel_type":%d,"profile":%q,"upstream_model":"kling-4.5","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","minimum":3,"maximum":45},{"name":"resolution","enum":["480p"],"fixed":"480p"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileKling45OpenAI)
	_, err = ReadVideoCapabilities(strings.NewReader(bad))
	require.Error(t, err)
}

func TestVideoCapabilitiesMuse20Rules(t *testing.T) {
	doc := fmt.Sprintf(`{"models":{
		"muse-video-2-0":[
			{"channel_id":201,"channel_type":%d,"profile":%q,"upstream_model":"muse-video-2.0","base_url":"https://example.com/eco","evidence":"eco","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["1:1","16:9","9:16","4:3","3:4","2:3","3:2"]}]},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt","required":true},{"slot":"reference_images","min":0,"max":20},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],"parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["1:1","16:9","9:16","4:3","3:4","2:3","3:2"]}]}
			]},
			{"channel_id":202,"channel_type":%d,"profile":"apimart_video","upstream_model":"muse-video-2-ext","base_url":"https://example.com/plus","evidence":"plus","operations":[
				{"id":"text_to_video"},
				{"id":"first_frame"},
				{"id":"first_last_frame"},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt","required":true},{"slot":"reference_images","min":0,"max":10},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}]}
			]},
			{"channel_id":203,"channel_type":%d,"profile":%q,"upstream_model":"muse-2.0-m9-720p","base_url":"https://example.com/pro","evidence":"pro","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["1:1","16:9","9:16","4:3","3:4","2:3","3:2"]}]},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt","required":true},{"slot":"reference_images","min":0,"max":20},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],"parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["1:1","16:9","9:16","4:3","3:4","2:3","3:2"]}]}
			]},
			{"channel_id":204,"channel_type":%d,"profile":%q,"upstream_model":"muse-video","base_url":"https://example.com/pool","evidence":"pool","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["16:9","9:16","1:1"]}]},
				{"id":"first_frame","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["adaptive"],"fixed":"adaptive"}]},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt","required":true},{"slot":"reference_images","min":0,"max":10},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],"parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","enum":["16:9","9:16","1:1"]}]}
			]}
		]
	}}`, constant.ChannelTypeOpenAI, VideoProfileMuse20OpenAI, constant.ChannelTypeApiMart, constant.ChannelTypeOpenAI, VideoProfileMuse20OpenAI, constant.ChannelTypeOpenAI, VideoProfileMuse20OpenAI)

	rules, err := ReadVideoCapabilities(strings.NewReader(doc))
	require.NoError(t, err)
	assert.True(t, rules.HasMuse20OpenAI("muse-video-2-0"))
	assert.False(t, rules.HasMuse20OpenAI("muse-video"))
	assert.True(t, rules.HasProtocol("muse-video-2-0", VideoProtocolGenerations))
	assert.True(t, rules.HasProtocol("muse-video-2-0", VideoProtocolOpenAI))
	assert.True(t, rules.Accepts("muse-video-2-0", 201, VideoRequest{
		Operation: "video_multi_ref", Protocol: VideoProtocolOpenAI,
		Slots: map[string]int{"prompt": 1, "reference_images": 1}, Parameters: map[string]any{"duration": 4, "resolution": "720p", "aspect_ratio": "16:9"},
	}))
	assert.False(t, rules.Accepts("muse-video-2-0", 201, VideoRequest{
		Operation: "first_frame", Protocol: VideoProtocolOpenAI,
		Slots: map[string]int{"prompt": 1, "first_frame": 1}, Parameters: map[string]any{"duration": 4, "resolution": "720p"},
	}))
	assert.False(t, rules.Accepts("muse-video-2-0", 203, VideoRequest{
		Operation: "text_to_video", Protocol: VideoProtocolOpenAI,
		Slots: map[string]int{"prompt": 1}, Parameters: map[string]any{"duration": 4, "resolution": "720p", "aspect_ratio": "21:9"},
	}))
	assert.False(t, rules.Accepts("muse-video-2-0", 203, VideoRequest{
		Operation: "text_to_video", Protocol: VideoProtocolOpenAI,
		Slots: map[string]int{"prompt": 1}, Parameters: map[string]any{"duration": 45, "resolution": "720p"},
	}))
	assert.True(t, rules.Accepts("muse-video-2-0", 203, VideoRequest{
		Operation: "text_to_video", Protocol: VideoProtocolOpenAI,
		Slots: map[string]int{"prompt": 1}, Parameters: map[string]any{"duration": 30, "resolution": "720p", "aspect_ratio": "16:9"},
	}))
	assert.False(t, rules.Accepts("muse-video-2-0", 203, VideoRequest{
		Operation: "text_to_video", Protocol: VideoProtocolOpenAI,
		Slots: map[string]int{"prompt": 1}, Parameters: map[string]any{"duration": 30, "resolution": "720p"},
	}))
	assert.True(t, rules.Accepts("muse-video-2-0", 202, VideoRequest{
		Operation: "first_last_frame", Protocol: VideoProtocolGenerations,
		Slots: map[string]int{"prompt": 1, "first_frame": 1, "last_frame": 1}, Parameters: map[string]any{"duration": 4, "resolution": "720p", "aspect_ratio": "adaptive"},
	}))
	assert.False(t, rules.Accepts("muse-video-2-0", 202, VideoRequest{
		Operation: "video_multi_ref", Protocol: VideoProtocolGenerations,
		Slots: map[string]int{"prompt": 1, "reference_images": 11}, Parameters: map[string]any{"duration": 4, "resolution": "720p"},
	}))
	badAPIMartRef := fmt.Sprintf(`{"models":{"muse-video-2-0":[{"channel_id":202,"channel_type":%d,"profile":"apimart_video","upstream_model":"muse-video-2-ext","base_url":"https://example.com","evidence":"e","operations":[{"id":"video_multi_ref"}]}]}}`, constant.ChannelTypeApiMart)
	_, err = ReadVideoCapabilities(strings.NewReader(badAPIMartRef))
	require.Error(t, err)
	badMax := fmt.Sprintf(`{"models":{"muse-video-2-0":[{"channel_id":203,"channel_type":%d,"profile":%q,"upstream_model":"muse-2.0-m9-720p","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":60},{"name":"resolution","enum":["720p"],"fixed":"720p"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileMuse20OpenAI)
	_, err = ReadVideoCapabilities(strings.NewReader(badMax))
	require.Error(t, err)
	badVideos := fmt.Sprintf(`{"models":{"muse-video-2-0":[{"channel_id":201,"channel_type":%d,"profile":%q,"upstream_model":"muse-video-2.0","base_url":"https://example.com","evidence":"e","operations":[{"id":"video_multi_ref","inputs":[{"slot":"prompt","required":true},{"slot":"reference_videos","min":0,"max":6}],"parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["720p"],"fixed":"720p"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileMuse20OpenAI)
	_, err = ReadVideoCapabilities(strings.NewReader(badVideos))
	require.Error(t, err)
	badRes := fmt.Sprintf(`{"models":{"muse-video-2-0":[{"channel_id":201,"channel_type":%d,"profile":%q,"upstream_model":"muse-video-2.0","base_url":"https://example.com","evidence":"e","operations":[{"id":"text_to_video","parameters":[{"name":"duration","minimum":4,"maximum":30},{"name":"resolution","enum":["1080p"],"fixed":"1080p"}]}]}]}}`, constant.ChannelTypeOpenAI, VideoProfileMuse20OpenAI)
	_, err = ReadVideoCapabilities(strings.NewReader(badRes))
	require.Error(t, err)
}

func TestPruneSubsumedVideoOperationsDropsStrictSubsets(t *testing.T) {
	floatPtr := func(v float64) *float64 { return &v }
	wide := Operation{
		ID:              "video_multi_ref",
		ModeKind:        "multimodal_reference",
		Executable:      true,
		GatewayProtocol: VideoProtocolOpenAI,
		Inputs:          []Input{{Slot: "prompt", Type: "text", Required: true}},
		Parameters: []Parameter{
			{Name: "resolution", Type: "enum", Enum: []any{"480p", "768p", "1088p", "1440p"}},
			{Name: "duration", Type: "integer", Minimum: floatPtr(1), Maximum: floatPtr(15)},
		},
		Output: OperationOutput{Type: "video"},
	}
	subset := Operation{
		ID:              "video_multi_ref",
		ModeKind:        "multimodal_reference",
		Executable:      true,
		GatewayProtocol: VideoProtocolOpenAI,
		Inputs:          []Input{{Slot: "prompt", Type: "text", Required: true}},
		Parameters: []Parameter{
			{Name: "resolution", Type: "enum", Enum: []any{"480p", "768p"}},
			{Name: "duration", Type: "integer", Minimum: floatPtr(1), Maximum: floatPtr(15)},
		},
		Output: OperationOutput{Type: "video"},
	}
	shorterDuration := Operation{
		ID:              "video_multi_ref",
		ModeKind:        "multimodal_reference",
		Executable:      true,
		GatewayProtocol: VideoProtocolOpenAI,
		Inputs:          []Input{{Slot: "prompt", Type: "text", Required: true}},
		Parameters: []Parameter{
			{Name: "resolution", Type: "enum", Enum: []any{"480p", "768p", "1088p", "1440p"}},
			{Name: "duration", Type: "integer", Minimum: floatPtr(1), Maximum: floatPtr(12)},
		},
		Output: OperationOutput{Type: "video"},
	}
	differentMode := Operation{
		ID:              "video_multi_ref",
		ModeKind:        "image_reference",
		Executable:      true,
		GatewayProtocol: VideoProtocolOpenAI,
		Inputs:          []Input{{Slot: "prompt", Type: "text", Required: true}},
		Parameters: []Parameter{
			{Name: "resolution", Type: "enum", Enum: []any{"480p", "768p"}},
		},
		Output: OperationOutput{Type: "video"},
	}

	pruned := PruneSubsumedVideoOperations([]Operation{wide, subset, shorterDuration, differentMode})
	require.Len(t, pruned, 2, "strictly subsumed resolution and duration subsets must be pruned while keeping distinct modeKind")
	assert.Equal(t, []any{"480p", "768p", "1088p", "1440p"}, pruned[0].Parameters[0].Enum)
	assert.Equal(t, "image_reference", pruned[1].ModeKind)

	// Reversed order still keeps only wide and differentMode.
	reversed := PruneSubsumedVideoOperations([]Operation{subset, wide})
	require.Len(t, reversed, 1)
	assert.Equal(t, []any{"480p", "768p", "1088p", "1440p"}, reversed[0].Parameters[0].Enum)
}

func TestVideoCapabilitiesMagi2AndSeedance20Rules(t *testing.T) {
	doc := fmt.Sprintf(`{"models":{
		"magi-2":[
			{"channel_id":301,"channel_type":%d,"profile":"apimart_video","upstream_model":"magi-2-text-to-video","base_url":"https://example.com/native","evidence":"e","operations":[
				{"id":"text_to_video"},
				{"id":"first_frame"},
				{"id":"first_last_frame"},
				{"id":"video_multi_ref"}
			]}
		],
		"magi-2-5":[
			{"channel_id":303,"channel_type":%d,"profile":"apimart_video","upstream_model":"magi-2.5-text-to-video","base_url":"https://example.com/native","evidence":"e","operations":[
				{"id":"text_to_video"},
				{"id":"first_frame"},
				{"id":"first_last_frame"},
				{"id":"video_multi_ref"}
			]}
		],
		"omnihuman-2-0":[
			{"channel_id":304,"channel_type":%d,"profile":"apimart_video","upstream_model":"omnihuman-2.0","base_url":"https://example.com/native","evidence":"e","operations":[
				{"id":"digital_human"}
			]}
		],
		"seedance-2-0":[
			{"channel_id":302,"channel_type":%d,"profile":"apimart_video","upstream_model":"seedance-2.0","base_url":"https://example.com/native","evidence":"e","operations":[
				{"id":"text_to_video"},
				{"id":"first_frame"},
				{"id":"first_last_frame"},
				{"id":"video_multi_ref"}
			]}
		]
	}}`, constant.ChannelTypeApiMart, constant.ChannelTypeApiMart, constant.ChannelTypeApiMart, constant.ChannelTypeApiMart)

	rules, err := ReadVideoCapabilities(strings.NewReader(doc))
	require.NoError(t, err)
	assert.Equal(t, "magi-2", rules.NativeRequestModel("magi-2"))
	assert.Equal(t, "magi-2-5", rules.NativeRequestModel("magi-2-5"))
	assert.Equal(t, "omnihuman-2-0", rules.NativeRequestModel("omnihuman-2-0"))
	assert.Equal(t, "seedance-2-0", rules.NativeRequestModel("seedance-2-0"))
	assert.True(t, rules.Accepts("omnihuman-2-0", 304, VideoRequest{
		Operation:  "digital_human",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"reference_image": 1, "reference_audio": 1, "prompt": 1},
		Parameters: map[string]any{},
	}))
	assert.True(t, rules.Accepts("omnihuman-2-0", 304, VideoRequest{
		Operation:  "digital_human",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"reference_image": 1, "reference_audio": 1},
		Parameters: map[string]any{},
	}))
	assert.False(t, rules.Accepts("omnihuman-2-0", 304, VideoRequest{
		Operation:  "digital_human",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"reference_image": 2, "reference_audio": 1},
		Parameters: map[string]any{},
	}))
	assert.False(t, rules.Accepts("omnihuman-2-0", 304, VideoRequest{
		Operation:  "text_to_video",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1},
		Parameters: map[string]any{},
	}))
	assert.True(t, rules.Accepts("magi-2-5", 303, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1, "reference_images": 50, "reference_videos": 10, "reference_audios": 10},
		Parameters: map[string]any{"resolution": "1080p", "duration": 10, "aspect_ratio": "auto"},
	}))
	assert.False(t, rules.Accepts("magi-2-5", 303, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1, "reference_images": 51},
		Parameters: map[string]any{"resolution": "1080p", "duration": 10},
	}))
	assert.False(t, rules.Accepts("magi-2-5", 303, VideoRequest{
		Operation:  "text_to_video",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1},
		Parameters: map[string]any{"resolution": "720p", "duration": 10},
	}))
	assert.True(t, rules.Accepts("magi-2", 301, VideoRequest{
		Operation:  "text_to_video",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1},
		Parameters: map[string]any{"resolution": "1080p", "duration": 10, "aspect_ratio": "16:9"},
	}))
	assert.False(t, rules.Accepts("magi-2", 301, VideoRequest{
		Operation:  "text_to_video",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1},
		Parameters: map[string]any{"resolution": "720p", "duration": 10},
	}))
	assert.True(t, rules.Accepts("seedance-2-0", 302, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1, "reference_images": 9, "reference_videos": 3},
		Parameters: map[string]any{"resolution": "4k", "duration": 15, "aspect_ratio": "21:9"},
	}))
	assert.False(t, rules.Accepts("seedance-2-0", 302, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolGenerations,
		Slots:      map[string]int{"prompt": 1, "reference_images": 10},
		Parameters: map[string]any{"resolution": "4k", "duration": 15},
	}))
}

func TestSeedanceMetadataOpenAIVideoProfile(t *testing.T) {
	validDoc := fmt.Sprintf(`{"models":{"seedance-2-6-flash":[
		{"channel_id":401,"channel_type":%d,"profile":%q,"upstream_model":"fixture-top-level-flash-720p","base_url":"https://provider-a.example","evidence":"e","operations":[
			{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]},
			{"id":"first_frame","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
			{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":10},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],"parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
		]},
		{"channel_id":402,"channel_type":%d,"profile":%q,"upstream_model":"fixture-metadata-flash-720p","base_url":"https://provider-b.example","evidence":"e","operations":[
			{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]},
			{"id":"first_frame","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
			{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":10},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],"parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
		]}
	]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI, constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI)

	rules, err := ReadVideoCapabilities(strings.NewReader(validDoc))
	require.NoError(t, err)
	assert.True(t, rules.HasSeedanceMultimodalOpenAI("seedance-2-6-flash"))
	id402, ok := rules.ChannelIdentity("seedance-2-6-flash", 402)
	require.True(t, ok)
	assert.Equal(t, VideoProfileSeedanceMetadataOpenAI, id402.Profile)
	assert.Equal(t, "720p", id402.FixedResolution)
	assert.Equal(t, VideoProtocolOpenAI, id402.Protocol)
	assert.True(t, rules.Accepts("seedance-2-6-flash", 402, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "reference_images": 1, "reference_videos": 1},
		Parameters: map[string]any{"duration": 5, "resolution": "720p", "aspect_ratio": "9:16"},
	}))

	// Reject first_last_frame and missing fixed resolution on metadata profile.
	invalidOpsDoc := fmt.Sprintf(`{"models":{"seedance-2-6-flash":[
		{"channel_id":403,"channel_type":%d,"profile":%q,"upstream_model":"fixture-meta","base_url":"https://provider-b.example","evidence":"e","operations":[
			{"id":"first_last_frame","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"}]}
		]}
	]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI)
	_, err = ReadVideoCapabilities(strings.NewReader(invalidOpsDoc))
	require.ErrorContains(t, err, "is not supported by the verified seedance_metadata_openai_video decoder")

	missingResDoc := fmt.Sprintf(`{"models":{"seedance-2-6-flash":[
		{"channel_id":404,"channel_type":%d,"profile":%q,"upstream_model":"fixture-meta","base_url":"https://provider-b.example","evidence":"e","operations":[
			{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"]}]}
		]}
	]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI)
	_, err = ReadVideoCapabilities(strings.NewReader(missingResDoc))
	require.ErrorContains(t, err, "one fixed resolution")

	// Metadata profile caps reference media at 10/5/5 even on seedance-2-5 and seedance-2-6.
	overLimitDoc := fmt.Sprintf(`{"models":{"seedance-2-5":[
		{"channel_id":405,"channel_type":%d,"profile":%q,"upstream_model":"fixture-meta-25","base_url":"https://provider-b.example","evidence":"e","operations":[
			{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":true,"max":11}],"parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"}]}
		]}
	]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI)
	_, err = ReadVideoCapabilities(strings.NewReader(overLimitDoc))
	require.ErrorContains(t, err, "incompatible media semantics")

	wrongTypeDoc := fmt.Sprintf(`{"models":{"seedance-2-6-flash":[
		{"channel_id":406,"channel_type":%d,"profile":%q,"upstream_model":"fixture-meta","base_url":"https://provider-b.example","evidence":"e","operations":[
			{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"}]}
		]}
	]}}`, constant.ChannelTypeApiMart, VideoProfileSeedanceMetadataOpenAI)
	_, err = ReadVideoCapabilities(strings.NewReader(wrongTypeDoc))
	require.ErrorContains(t, err, "verified video route")

	// Metadata profile also supports happywan and muse-video-2-0 with their own constraints.
	extendedDoc := fmt.Sprintf(`{"models":{
		"happywan":[
			{"channel_id":407,"channel_type":%d,"profile":%q,"upstream_model":"fixture-hw-meta","base_url":"https://provider-b.example","evidence":"e","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":45},{"name":"resolution","type":"enum","enum":["1080P"],"fixed":"1080P"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]}
		],
		"muse-video-2-0":[
			{"channel_id":408,"channel_type":%d,"profile":%q,"upstream_model":"fixture-muse-meta","base_url":"https://provider-b.example","evidence":"e","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16","1:1","4:3","3:4"]}]},
				{"id":"first_frame","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]}
			]}
		]
	}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI, constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI)
	extRules, err := ReadVideoCapabilities(strings.NewReader(extendedDoc))
	require.NoError(t, err)
	assert.True(t, extRules.HasHappyWanOpenAI("happywan"))
	assert.True(t, extRules.HasMuse20OpenAI("muse-video-2-0"))
	assert.False(t, extRules.HasSeedanceMultimodalOpenAI("happywan"))
	assert.False(t, extRules.HasSeedanceMultimodalOpenAI("muse-video-2-0"))
	assert.True(t, extRules.Accepts("happywan", 407, VideoRequest{
		Operation: "text_to_video", Protocol: VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1},
		Parameters: map[string]any{"duration": 45, "resolution": "1080P", "aspect_ratio": "16:9"},
	}))
	assert.True(t, extRules.Accepts("muse-video-2-0", 408, VideoRequest{
		Operation: "first_frame", Protocol: VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "first_frame": 1},
		Parameters: map[string]any{"duration": 5, "resolution": "720p", "aspect_ratio": "adaptive"},
	}))

	// Reject unsupported ops, reference_videos on happywan, and 2:3/3:2 ratios on muse-video-2-0 metadata profile.
	for _, tc := range []struct {
		name    string
		doc     string
		wantErr string
	}{
		{
			name: "happywan rejects first_last_frame",
			doc: fmt.Sprintf(`{"models":{"happywan":[{"channel_id":409,"channel_type":%d,"profile":%q,"upstream_model":"fixture-hw","base_url":"https://provider-b.example","evidence":"e","operations":[
				{"id":"first_last_frame","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":45},{"name":"resolution","type":"enum","enum":["720P"],"fixed":"720P"},{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive"}]}
			]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI),
			wantErr: "is not supported by the verified seedance_metadata_openai_video decoder",
		},
		{
			name: "happywan rejects reference_videos",
			doc: fmt.Sprintf(`{"models":{"happywan":[{"channel_id":410,"channel_type":%d,"profile":%q,"upstream_model":"fixture-hw","base_url":"https://provider-b.example","evidence":"e","operations":[
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_videos","required":true,"min":1,"max":2}],"parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":45},{"name":"resolution","type":"enum","enum":["720P"],"fixed":"720P"}]}
			]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI),
			wantErr: "incompatible media semantics",
		},
		{
			name: "muse rejects first_last_frame",
			doc: fmt.Sprintf(`{"models":{"muse-video-2-0":[{"channel_id":411,"channel_type":%d,"profile":%q,"upstream_model":"fixture-muse","base_url":"https://provider-b.example","evidence":"e","operations":[
				{"id":"first_last_frame","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive"}]}
			]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI),
			wantErr: "is not supported by the verified seedance_metadata_openai_video decoder",
		},
		{
			name: "muse rejects 2:3 ratio",
			doc: fmt.Sprintf(`{"models":{"muse-video-2-0":[{"channel_id":412,"channel_type":%d,"profile":%q,"upstream_model":"fixture-muse","base_url":"https://provider-b.example","evidence":"e","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":5,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["2:3"]}]}
			]}]}}`, constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI),
			wantErr: "aspect_ratio is invalid",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ReadVideoCapabilities(strings.NewReader(tc.doc))
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestSeedance26Flash480pAnd25FlashNoVideoRefFence(t *testing.T) {
	doc := fmt.Sprintf(`{"models":{
		"seedance-2-6-flash":[
			{"channel_id":501,"channel_type":%d,"profile":%q,"upstream_model":"fixture-s26f-480p","base_url":"https://provider-a.example","evidence":"e","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]},
			{"channel_id":502,"channel_type":%d,"profile":%q,"upstream_model":"fixture-s26f-meta-480p","base_url":"https://provider-b.example","evidence":"e","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["480p"],"fixed":"480p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]}
		],
		"seedance-2-5-flash":[
			{"channel_id":503,"channel_type":%d,"profile":%q,"upstream_model":"fixture-s25f-720p-novid","base_url":"https://provider-c.example","evidence":"e","operations":[
				{"id":"video_multi_ref",
				 "inputs":[
					{"slot":"prompt"},
					{"slot":"reference_images","required":false,"min":0,"max":10},
					{"slot":"reference_audios","min":0,"max":5}
				 ],
				 "parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]}
		]
	}}`,
		constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI,
		constant.ChannelTypeOpenAI, VideoProfileSeedanceMetadataOpenAI,
		constant.ChannelTypeOpenAI, VideoProfileSeedanceOpenAI,
	)

	rules, err := ReadVideoCapabilities(strings.NewReader(doc))
	require.NoError(t, err)

	for _, chID := range []int{501, 502} {
		assert.True(t, rules.Accepts("seedance-2-6-flash", chID, VideoRequest{
			Operation:  "text_to_video",
			Protocol:   VideoProtocolOpenAI,
			Slots:      map[string]int{"prompt": 1},
			Parameters: map[string]any{"duration": 4, "resolution": "480p", "aspect_ratio": "16:9"},
		}), "channel %d must accept 480p", chID)
		assert.False(t, rules.Accepts("seedance-2-6-flash", chID, VideoRequest{
			Operation:  "text_to_video",
			Protocol:   VideoProtocolOpenAI,
			Slots:      map[string]int{"prompt": 1},
			Parameters: map[string]any{"duration": 4, "resolution": "720p", "aspect_ratio": "16:9"},
		}), "channel %d must reject 720p", chID)
	}

	assert.True(t, rules.Accepts("seedance-2-5-flash", 503, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "reference_images": 1, "reference_audios": 1},
		Parameters: map[string]any{"duration": 5, "resolution": "720p", "aspect_ratio": "16:9"},
	}), "channel 503 must accept image and audio references without reference_videos")
	assert.False(t, rules.Accepts("seedance-2-5-flash", 503, VideoRequest{
		Operation:  "video_multi_ref",
		Protocol:   VideoProtocolOpenAI,
		Slots:      map[string]int{"prompt": 1, "reference_videos": 1},
		Parameters: map[string]any{"duration": 5, "resolution": "720p", "aspect_ratio": "16:9"},
	}), "channel 503 must reject reference_videos when omitted from channel rule")
}
