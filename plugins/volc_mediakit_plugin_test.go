package plugins

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadVolcMediaKitPlugin(t *testing.T) *jsplugin.LoadedPlugin {
	t.Helper()
	source, err := Source("volc-mediakit")
	require.NoError(t, err)
	registry := jsplugin.NewRegistry()
	plugin, err := registry.RegisterFactory(source, jsplugin.Options{Key: "volc-mediakit"})
	require.NoError(t, err)
	return plugin
}

func TestVolcMediaKitPluginDecodeAndValidationMatrix(t *testing.T) {
	plugin := loadVolcMediaKitPlugin(t)
	ctx := t.Context()

	validCases := []struct {
		name      string
		model     string
		body      map[string]any
		wantRes   any
		wantLimit any
		wantTool  any
	}{
		{
			name:    "gen default resolution 720p",
			model:   "volc-video-upscale-gen",
			body:    map[string]any{"model": "volc-video-upscale-gen", "video_url": "https://cdn.example.test/in.mp4"},
			wantRes: "720p",
		},
		{
			name:    "gen explicit 4k and fps",
			model:   "volc-video-upscale-gen",
			body:    map[string]any{"model": "volc-video-upscale-gen", "video_url": "https://cdn.example.test/in.mp4", "resolution": "4K", "fps": 60, "bitrate_level": "high", "client_token": "tok_123"},
			wantRes: "4k",
		},
		{
			name:     "standard injects tool_version standard",
			model:    "volc-video-upscale-standard",
			body:     map[string]any{"model": "volc-video-upscale-standard", "video_url": "https://cdn.example.test/in.mp4", "resolution": "1080p", "scene": "aigc", "enhance_style": "natural"},
			wantRes:  "1080p",
			wantTool: "standard",
		},
		{
			name:      "fast accepts resolution_limit",
			model:     "volc-video-upscale-fast",
			body:      map[string]any{"model": "volc-video-upscale-fast", "video_url": "https://cdn.example.test/in.mp4", "resolution_limit": 1080, "bitrate": 8000},
			wantLimit: float64(1080),
		},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := plugin.Engine.CallPath(ctx, "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
				"model":         tc.model,
				"upstreamModel": tc.model,
				"body":          map[string]any{"kind": "json", "value": tc.body},
			})
			require.NoError(t, err)
			encoded, err := common.Marshal(raw)
			require.NoError(t, err)
			var decoded struct {
				Kind        string         `json:"kind"`
				Model       string         `json:"model"`
				Action      string         `json:"action"`
				RequestBody map[string]any `json:"requestBody"`
			}
			require.NoError(t, common.Unmarshal(encoded, &decoded))
			assert.Equal(t, "submit", decoded.Kind)
			assert.Equal(t, tc.model, decoded.Model)
			assert.Equal(t, "video_upscale", decoded.Action)
			if tc.wantRes != nil {
				assert.Equal(t, tc.wantRes, decoded.RequestBody["resolution"])
			}
			if tc.wantLimit != nil {
				assert.Equal(t, tc.wantLimit, decoded.RequestBody["resolution_limit"])
			}
			if tc.wantTool != nil {
				assert.Equal(t, tc.wantTool, decoded.RequestBody["tool_version"])
			}
		})
	}

	invalidCases := []struct {
		name  string
		model string
		body  map[string]any
		errIn string
	}{
		{"reject http url", "volc-video-upscale-gen", map[string]any{"model": "volc-video-upscale-gen", "video_url": "http://cdn.example.test/in.mp4"}, "https://"},
		{"reject vod scheme", "volc-video-upscale-gen", map[string]any{"model": "volc-video-upscale-gen", "video_url": "vod://space/vid"}, "https://"},
		{"reject tos scheme", "volc-video-upscale-fast", map[string]any{"model": "volc-video-upscale-fast", "video_url": "tos://bucket/obj"}, "https://"},
		{"reject mediakit scheme", "volc-video-upscale-standard", map[string]any{"model": "volc-video-upscale-standard", "video_url": "mediakit://id"}, "https://"},
		{"reject client forged _probe", "volc-video-upscale-gen", map[string]any{"model": "volc-video-upscale-gen", "video_url": "https://cdn.example.test/in.mp4", "_probe": map[string]any{"duration": 1}}, "_probe"},
		{"reject callback_url", "volc-video-upscale-gen", map[string]any{"model": "volc-video-upscale-gen", "video_url": "https://cdn.example.test/in.mp4", "callback_url": "https://evil.test/cb"}, "callback_url"},
		{"reject media_output_destination", "volc-video-upscale-gen", map[string]any{"model": "volc-video-upscale-gen", "video_url": "https://cdn.example.test/in.mp4", "media_output_destination": "tos://b"}, "media_output_destination"},
		{"reject queue_id", "volc-video-upscale-gen", map[string]any{"model": "volc-video-upscale-gen", "video_url": "https://cdn.example.test/in.mp4", "queue_id": "q1"}, "queue_id"},
		{"reject gen resolution 480p", "volc-video-upscale-gen", map[string]any{"model": "volc-video-upscale-gen", "video_url": "https://cdn.example.test/in.mp4", "resolution": "480p"}, "Unsupported resolution"},
		{"reject standard 6k in PR1", "volc-video-upscale-standard", map[string]any{"model": "volc-video-upscale-standard", "video_url": "https://cdn.example.test/in.mp4", "resolution": "6k"}, "Unsupported resolution"},
		{"reject standard tool_version professional", "volc-video-upscale-standard", map[string]any{"model": "volc-video-upscale-standard", "video_url": "https://cdn.example.test/in.mp4", "tool_version": "professional"}, "standard"},
		{"reject standard codec", "volc-video-upscale-standard", map[string]any{"model": "volc-video-upscale-standard", "video_url": "https://cdn.example.test/in.mp4", "codec": "h265"}, "codec"},
		{"reject fast resolution and limit mutually exclusive", "volc-video-upscale-fast", map[string]any{"model": "volc-video-upscale-fast", "video_url": "https://cdn.example.test/in.mp4", "resolution": "1080p", "resolution_limit": 1080}, "mutually exclusive"},
		{"reject fps below 15", "volc-video-upscale-gen", map[string]any{"model": "volc-video-upscale-gen", "video_url": "https://cdn.example.test/in.mp4", "fps": 14}, "fps"},
		{"reject bitrate above 150000", "volc-video-upscale-gen", map[string]any{"model": "volc-video-upscale-gen", "video_url": "https://cdn.example.test/in.mp4", "bitrate": 150001}, "bitrate"},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := plugin.Engine.CallPath(ctx, "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{
				"model":         tc.model,
				"upstreamModel": tc.model,
				"body":          map[string]any{"kind": "json", "value": tc.body},
			})
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.errIn)
		})
	}
}

func TestVolcMediaKitPluginLifecycleAndBillingFacts(t *testing.T) {
	plugin := loadVolcMediaKitPlugin(t)
	ctx := t.Context()

	reqBody := map[string]any{
		"video_url":  "https://cdn.example.test/in.mp4",
		"resolution": "1080p",
		"fps":        48,
		"_probe": map[string]any{
			"duration": 10.25,
			"width":    1280,
			"height":   720,
			"fps":      24,
			"is_sdr":   true,
		},
	}

	// extractUsage fails closed without _probe.
	_, err := plugin.Engine.Call(ctx, "extractUsage", map[string]any{
		"model":         "volc-video-upscale-gen",
		"upstreamModel": "volc-video-upscale-gen",
		"requestBody":   map[string]any{"video_url": "https://cdn.example.test/in.mp4", "resolution": "1080p"},
	})
	require.Error(t, err)

	// extractUsage reads verified _probe.
	usageVal, err := plugin.Engine.Call(ctx, "extractUsage", map[string]any{
		"model":         "volc-video-upscale-gen",
		"upstreamModel": "volc-video-upscale-gen",
		"requestBody":   reqBody,
	})
	require.NoError(t, err)
	usageEncoded, err := common.Marshal(usageVal)
	require.NoError(t, err)
	var facts map[string]any
	require.NoError(t, common.Unmarshal(usageEncoded, &facts))
	assert.InDelta(t, 10.25, facts["seconds"], 0.0001)
	assert.Equal(t, "1080p", facts["resolution"])
	assert.Equal(t, "30_60", facts["fps_tier"])

	// buildSubmitRequest strips internal _probe and routes standard -> enhance-video with tool_version=standard.
	subVal, err := plugin.Engine.Call(ctx, "buildSubmitRequest", map[string]any{
		"baseUrl":       "https://mediakit.cn-beijing.volces.com",
		"apiKey":        "mk-secret",
		"model":         "volc-video-upscale-standard",
		"upstreamModel": "volc-video-upscale-standard",
		"upstream":      map[string]any{"kind": "vendor"},
		"requestBody":   reqBody,
	})
	require.NoError(t, err)
	subEncoded, err := common.Marshal(subVal)
	require.NoError(t, err)
	var subDesc struct {
		URL     string            `json:"url"`
		Method  string            `json:"method"`
		Headers map[string]string `json:"headers"`
		Body    map[string]any    `json:"body"`
	}
	require.NoError(t, common.Unmarshal(subEncoded, &subDesc))
	assert.Equal(t, "https://mediakit.cn-beijing.volces.com/api/v1/tools/enhance-video", subDesc.URL)
	assert.Equal(t, "Bearer mk-secret", subDesc.Headers["Authorization"])
	assert.Equal(t, "standard", subDesc.Body["tool_version"])
	assert.NotContains(t, subDesc.Body, "_probe")
	assert.NotContains(t, subDesc.Body, "model")

	// Authoritative ctx.model beats body.model and responses metadata.model even when upstreamModel is a custom alias.
	respDecodedVal, err := plugin.Engine.CallPath(ctx, "protocols", []string{"openai_responses", "decodeRequest"}, map[string]any{
		"model":         "volc-video-upscale-standard",
		"upstreamModel": "custom-alias-name",
		"body": map[string]any{
			"kind": "json",
			"value": map[string]any{
				"model": "volc-video-upscale-standard",
				"metadata": map[string]any{
					"model":      "volc-video-upscale-gen",
					"video_url":  "https://cdn.example.test/in.mp4",
					"resolution": "1080p",
					"scene":      "aigc",
				},
			},
		},
	})
	require.NoError(t, err)
	respDecodedBytes, err := common.Marshal(respDecodedVal)
	require.NoError(t, err)
	var respDecoded struct {
		Model       string         `json:"model"`
		RequestBody map[string]any `json:"requestBody"`
	}
	require.NoError(t, common.Unmarshal(respDecodedBytes, &respDecoded))
	assert.Equal(t, "volc-video-upscale-standard", respDecoded.Model)
	assert.Equal(t, "aigc", respDecoded.RequestBody["scene"])
	assert.NotContains(t, respDecoded.RequestBody, "model")

	_, err = plugin.Engine.CallPath(ctx, "protocols", []string{"openai_responses", "decodeRequest"}, map[string]any{
		"model":         "volc-video-upscale-gen",
		"upstreamModel": "custom-alias-name",
		"body": map[string]any{
			"kind": "json",
			"value": map[string]any{
				"model": "volc-video-upscale-gen",
				"metadata": map[string]any{
					"model":      "volc-video-upscale-standard",
					"video_url":  "https://cdn.example.test/in.mp4",
					"resolution": "1080p",
					"scene":      "aigc",
				},
			},
		},
	})
	require.ErrorContains(t, err, "Unsupported parameter scene for model volc-video-upscale-gen")

	overrideSubVal, err := plugin.Engine.Call(ctx, "buildSubmitRequest", map[string]any{
		"baseUrl":       "https://mediakit.cn-beijing.volces.com",
		"apiKey":        "mk-secret",
		"model":         "volc-video-upscale-standard",
		"upstreamModel": "custom-alias-name",
		"upstream":      map[string]any{"kind": "vendor"},
		"requestBody": map[string]any{
			"model":      "volc-video-upscale-gen",
			"video_url":  "https://cdn.example.test/in.mp4",
			"resolution": "1080p",
			"_probe":     reqBody["_probe"],
		},
	})
	require.NoError(t, err)
	overrideBytes, err := common.Marshal(overrideSubVal)
	require.NoError(t, err)
	var overrideSub struct {
		URL  string         `json:"url"`
		Body map[string]any `json:"body"`
	}
	require.NoError(t, common.Unmarshal(overrideBytes, &overrideSub))
	assert.Equal(t, "https://mediakit.cn-beijing.volces.com/api/v1/tools/enhance-video", overrideSub.URL)
	assert.Equal(t, "standard", overrideSub.Body["tool_version"])

	// parseSubmitResponse maps InvalidParameter to statusCode=400 and preserves state on success.
	_, err = plugin.Engine.Call(ctx, "parseSubmitResponse", map[string]any{
		"model":         "volc-video-upscale-gen",
		"upstreamModel": "volc-video-upscale-gen",
		"requestBody":   reqBody,
	}, map[string]any{
		"statusCode": 200,
		"body":       map[string]any{"success": false, "error": map[string]any{"code": "InvalidParameter", "message": "bad resolution"}},
	})
	require.Error(t, err)

	submitParsed, err := plugin.Engine.Call(ctx, "parseSubmitResponse", map[string]any{
		"model":         "volc-video-upscale-gen",
		"upstreamModel": "volc-video-upscale-gen",
		"requestBody":   reqBody,
	}, map[string]any{
		"statusCode": 200,
		"body":       map[string]any{"success": true, "task_id": "mk_task_1"},
	})
	require.NoError(t, err)
	parsedEncoded, err := common.Marshal(submitParsed)
	require.NoError(t, err)
	var submitOut struct {
		TaskID string         `json:"taskId"`
		State  map[string]any `json:"state"`
	}
	require.NoError(t, common.Unmarshal(parsedEncoded, &submitOut))
	assert.Equal(t, "mk_task_1", submitOut.TaskID)
	assert.Equal(t, "1080p", submitOut.State["resolution"])
	assert.Equal(t, "30_60", submitOut.State["fps_tier"])

	// parseTaskResult covers queued / running / completed / failed / canceled / unknown.
	for _, tc := range []struct {
		body       map[string]any
		wantStatus string
	}{
		{map[string]any{"task_id": "mk_task_1", "status": "queued"}, "QUEUED"},
		{map[string]any{"task_id": "mk_task_1", "status": "running"}, "IN_PROGRESS"},
		{map[string]any{"task_id": "mk_task_1", "status": "completed", "result": map[string]any{"video_url": "https://tos.example.test/out.mp4", "duration": 10.5, "resolution": "2k", "fps": 60}}, "SUCCESS"},
		{map[string]any{"task_id": "mk_task_1", "status": "completed", "result": map[string]any{}}, "FAILURE"},
		{map[string]any{"task_id": "mk_task_1", "status": "failed", "error": map[string]any{"message": "boom"}}, "FAILURE"},
		{map[string]any{"task_id": "mk_task_1", "status": "cancelled"}, "FAILURE"},
		{map[string]any{"task_id": "mk_task_1", "status": "mystery"}, "UNKNOWN"},
	} {
		resVal, callErr := plugin.Engine.Call(ctx, "parseTaskResult", map[string]any{"taskId": "mk_task_1"}, tc.body)
		require.NoError(t, callErr)
		resBytes, _ := common.Marshal(resVal)
		var parsed map[string]any
		require.NoError(t, common.Unmarshal(resBytes, &parsed))
		assert.Equal(t, tc.wantStatus, parsed["status"])
	}

	// extractUsageOnComplete supports enum strings, WxH short-edge strings, and falls back to state on invalid values.
	for _, tc := range []struct {
		name    string
		body    map[string]any
		wantSec float64
		wantRes string
		wantFPS string
	}{
		{
			name:    "measured WxH and 90fps overrides submission",
			body:    map[string]any{"status": "completed", "result": map[string]any{"video_url": "https://tos.example.test/out.mp4", "duration": 9.6, "resolution": "2560x1440", "fps": 90}},
			wantSec: 9.6,
			wantRes: "2k",
			wantFPS: "60_120",
		},
		{
			name:    "invalid or missing completion fields fallback cleanly to submission state",
			body:    map[string]any{"status": "completed", "result": map[string]any{"video_url": "https://tos.example.test/out.mp4", "duration": -1, "resolution": "bad", "fps": 999}},
			wantSec: 10.25,
			wantRes: "1080p",
			wantFPS: "30_60",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			val, callErr := plugin.Engine.Call(ctx, "extractUsageOnComplete", map[string]any{
				"taskId": "mk_task_1",
				"state":  submitOut.State,
			}, map[string]any{"status": "SUCCESS"}, tc.body)
			require.NoError(t, callErr)
			b, _ := common.Marshal(val)
			var out map[string]any
			require.NoError(t, common.Unmarshal(b, &out))
			assert.InDelta(t, tc.wantSec, out["seconds"], 0.0001)
			assert.Equal(t, tc.wantRes, out["resolution"])
			assert.Equal(t, tc.wantFPS, out["fps_tier"])
		})
	}

	// Verify artifacts & credentialless content descriptor.
	taskSnap := map[string]any{
		"status": "SUCCESS",
		"data": map[string]any{
			"status": "completed",
			"result": map[string]any{"video_url": "https://tos.example.test/out.mp4"},
		},
	}
	artVal, err := plugin.Engine.Call(ctx, "listArtifacts", taskSnap)
	require.NoError(t, err)
	artBytes, _ := common.Marshal(artVal)
	var arts []map[string]any
	require.NoError(t, common.Unmarshal(artBytes, &arts))
	require.Len(t, arts, 1)
	assert.Equal(t, "video", arts[0]["key"])

	contentVal, err := plugin.Engine.Call(ctx, "buildContentRequest", map[string]any{
		"artifactKey":   "video",
		"data":          taskSnap["data"],
		"clientRequest": map[string]any{"method": "GET"},
	})
	require.NoError(t, err)
	contentBytes, _ := common.Marshal(contentVal)
	var contentDesc map[string]any
	require.NoError(t, common.Unmarshal(contentBytes, &contentDesc))
	assert.Equal(t, "https://tos.example.test/out.mp4", contentDesc["url"])
	assert.Equal(t, true, contentDesc["credentialless"])

	// Verify the 12-tier task billing expression compiles and passes billing_setting smoke test against usageSchema.
	expr := `u("resolution") == "720p" && u("fps_tier") == "lte30" ? tier("720p_30", u("seconds") * 0.006127) : u("resolution") == "720p" && u("fps_tier") == "30_60" ? tier("720p_60", u("seconds") * 0.012255) : u("resolution") == "720p" && u("fps_tier") == "60_120" ? tier("720p_120", u("seconds") * 0.024510) : u("resolution") == "1080p" && u("fps_tier") == "lte30" ? tier("1080p_30", u("seconds") * 0.012255) : u("resolution") == "1080p" && u("fps_tier") == "30_60" ? tier("1080p_60", u("seconds") * 0.024510) : u("resolution") == "1080p" && u("fps_tier") == "60_120" ? tier("1080p_120", u("seconds") * 0.049020) : u("resolution") == "2k" && u("fps_tier") == "lte30" ? tier("2k_30", u("seconds") * 0.024510) : u("resolution") == "2k" && u("fps_tier") == "30_60" ? tier("2k_60", u("seconds") * 0.049020) : u("resolution") == "2k" && u("fps_tier") == "60_120" ? tier("2k_120", u("seconds") * 0.098039) : u("resolution") == "4k" && u("fps_tier") == "lte30" ? tier("4k_30", u("seconds") * 0.049020) : u("resolution") == "4k" && u("fps_tier") == "30_60" ? tier("4k_60", u("seconds") * 0.098039) : tier("4k_120", u("seconds") * 0.196078)`
	require.NoError(t, billing_setting.SmokeTestTaskExpr(expr, plugin.Meta.UsageSchema))
}
