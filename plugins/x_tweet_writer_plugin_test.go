package plugins_test

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadXTweetWriterPlugin(t *testing.T) *jsplugin.LoadedPlugin {
	t.Helper()
	source, err := builtinplugins.Source("x-tweet-writer")
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().RegisterFactory(source, jsplugin.Options{Key: "x-tweet-writer"})
	require.NoError(t, err)
	return plugin
}

func roundTripPluginMap(t *testing.T, value any) map[string]any {
	t.Helper()
	encoded, err := common.Marshal(value)
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, common.Unmarshal(encoded, &out))
	return out
}

func TestEmbeddedXTweetWriterPluginContract(t *testing.T) {
	plugin := loadXTweetWriterPlugin(t)

	assert.Equal(t, "x-tweet-writer", plugin.Meta.Key)
	assert.Equal(t, []string{"x-tweet-writer"}, plugin.Meta.Models)
	assert.Empty(t, plugin.Meta.ChannelTypes)
	assert.Empty(t, plugin.Meta.BaseURL)
	assert.True(t, plugin.Meta.SupportsUpstream(jsplugin.UpstreamKindVendor))
	assert.True(t, plugin.Meta.SupportsUpstream(jsplugin.UpstreamKindNewAPI))

	itemSchema, ok := plugin.Meta.UsageSchema["item_count"]
	require.True(t, ok)
	assert.Equal(t, "number", itemSchema.Type)
	assert.Equal(t, "count", itemSchema.Unit)
	assert.Equal(t, "Tweet writing item unit price", itemSchema.Description["en"])
	assert.Equal(t, "推文写作条目单价", itemSchema.Description["zh"])

	rankSchema, ok := plugin.Meta.UsageSchema["rank_enabled"]
	require.True(t, ok)
	assert.Equal(t, "boolean", rankSchema.Type)
	assert.Equal(t, "Whether follower-conversion ranking is enabled", rankSchema.Description["en"])

	t.Run("native createJob validation rejects invalid payloads and scraping URLs", func(t *testing.T) {
		badBodies := []map[string]any{
			{"items": []any{}},
			{"items": make([]any, 21)},
			{"items": []any{map[string]any{"item_id": "a", "mode": "reply", "source_text": "   "}}},
			{"items": []any{map[string]any{"item_id": "a", "mode": "unknown", "source_text": "hello"}}},
			{"items": []any{
				map[string]any{"item_id": "dup", "mode": "remake", "source_text": "hello"},
				map[string]any{"item_id": "dup", "mode": "reply", "source_text": "world"},
			}},
			{"post_url": "https://x.com/u/status/1", "items": []any{map[string]any{"item_id": "a", "mode": "reply", "source_text": "hello"}}},
			{"items": []any{map[string]any{"item_id": "a", "mode": "reply", "source_text": "hello", "source_url": "https://x.com/u/status/1"}}},
			{"items": []any{map[string]any{"item_id": "a", "mode": "reply", "source_text": "hello", "quote_url": "https://x.com/u/status/1"}}},
		}
		for i := range badBodies {
			if i == 1 {
				items := make([]any, 21)
				for j := range 21 {
					items[j] = map[string]any{"item_id": string(rune('a' + j)), "mode": "remake", "source_text": "valid"}
				}
				badBodies[i] = map[string]any{"items": items}
			}
			_, err := plugin.Engine.CallPath(t.Context(), "native", []string{"createJob"}, map[string]any{
				"body": map[string]any{"kind": "json", "value": badBodies[i]},
			})
			require.Error(t, err, "case %d", i)
		}

		intentVal, err := plugin.Engine.CallPath(t.Context(), "native", []string{"createJob"}, map[string]any{
			"body": map[string]any{
				"kind": "json",
				"value": map[string]any{
					"idempotency_key": "idem-123",
					"defaults":        map[string]any{"candidate_count": 3, "enable_rank": true},
					"items": []any{
						map[string]any{"item_id": "t1", "mode": "remake", "lang": "en", "source_text": "real eval beats benchmark"},
						map[string]any{"item_id": "t2", "mode": "reply", "lang": "zh", "source_text": "原帖正文", "spark": "反驳要点"},
					},
				},
			},
		})
		require.NoError(t, err)
		intent := roundTripPluginMap(t, intentVal)
		assert.Equal(t, "submit", intent["kind"])
		assert.Equal(t, "x-tweet-writer", intent["model"])
		assert.Equal(t, "idem-123", intent["idempotencyKey"])

		factsVal, err := plugin.Engine.Call(t.Context(), "extractUsage", map[string]any{
			"usagePurpose": "facts",
			"requestBody":  intent["requestBody"],
		})
		require.NoError(t, err)
		facts := roundTripPluginMap(t, factsVal)
		assert.EqualValues(t, 2, facts["item_count"])
		assert.Equal(t, true, facts["rank_enabled"])

		submitReqVal, err := plugin.Engine.Call(t.Context(), "buildSubmitRequest", map[string]any{
			"baseUrl":      "https://sidecar.example",
			"apiKey":       "secret-token",
			"publicTaskId": "task_gateway_scoped_999",
			"requestBody":  intent["requestBody"],
		})
		require.NoError(t, err)
		submitReq := roundTripPluginMap(t, submitReqVal)
		submitBody := submitReq["body"].(map[string]any)
		assert.Equal(t, "task_gateway_scoped_999", submitBody["idempotency_key"])
	})

	t.Run("parseTaskResult and extractUsageOnComplete handle partial_failed and unknown statuses", func(t *testing.T) {
		partialBody := map[string]any{
			"task_id": "xtw_upstream",
			"status":  "partial_failed",
			"results": []any{
				map[string]any{"item_id": "t1", "status": "succeeded", "winner": "ok"},
				map[string]any{"item_id": "t2", "status": "failed", "error": "timeout"},
			},
			"usage": map[string]any{"item_count": 1, "failed_count": 1, "rank_enabled": true},
		}
		parsedVal, err := plugin.Engine.Call(t.Context(), "parseTaskResult", map[string]any{"taskId": "xtw_upstream"}, partialBody)
		require.NoError(t, err)
		parsed := roundTripPluginMap(t, parsedVal)
		assert.Equal(t, "SUCCESS", parsed["status"])

		usageVal, err := plugin.Engine.Call(t.Context(), "extractUsageOnComplete", map[string]any{}, parsed, partialBody)
		require.NoError(t, err)
		usage := roundTripPluginMap(t, usageVal)
		assert.EqualValues(t, 1, usage["item_count"])
		assert.Equal(t, true, usage["rank_enabled"])

		allZeroPartial := map[string]any{
			"task_id": "xtw_upstream",
			"status":  "partial_failed",
			"usage":   map[string]any{"item_count": 0, "failed_count": 2, "rank_enabled": false},
		}
		zeroParsedVal, err := plugin.Engine.Call(t.Context(), "parseTaskResult", map[string]any{"taskId": "xtw_upstream"}, allZeroPartial)
		require.NoError(t, err)
		assert.Equal(t, "FAILURE", roundTripPluginMap(t, zeroParsedVal)["status"])

		overBoundPartial := map[string]any{
			"task_id": "xtw_upstream",
			"status":  "partial_failed",
			"usage":   map[string]any{"item_count": 21, "failed_count": 0, "rank_enabled": false},
		}
		overBoundVal, err := plugin.Engine.Call(t.Context(), "parseTaskResult", map[string]any{"taskId": "xtw_upstream"}, overBoundPartial)
		require.NoError(t, err)
		assert.Equal(t, "FAILURE", roundTripPluginMap(t, overBoundVal)["status"])

		unknownVal, err := plugin.Engine.Call(t.Context(), "parseTaskResult", map[string]any{"taskId": "xtw_upstream"}, map[string]any{"status": "mystery_state"})
		require.NoError(t, err)
		assert.Equal(t, "UNKNOWN", roundTripPluginMap(t, unknownVal)["status"])

		_, err = plugin.Engine.Call(t.Context(), "extractUsageOnComplete", map[string]any{}, parsed, map[string]any{"status": "succeeded"})
		require.Error(t, err)

		presentedVal, err := plugin.Engine.CallPath(t.Context(), "native", []string{"jobStatus"}, map[string]any{}, map[string]any{
			"task_id": "task_public_1",
			"status":  "SUCCESS",
			"data":    partialBody,
		})
		require.NoError(t, err)
		presented := roundTripPluginMap(t, presentedVal)
		assert.Equal(t, "task_public_1", presented["task_id"])
		assert.Equal(t, "partial_failed", presented["status"])
	})

	t.Run("openai_responses renders final output and stream events", func(t *testing.T) {
		taskView := map[string]any{
			"task_id": "task_pub",
			"status":  "SUCCESS",
			"data": map[string]any{
				"status": "succeeded",
				"results": []any{
					map[string]any{"item_id": "item_1", "mode": "remake", "status": "succeeded", "winner": "50 bugs in an eval beats benchmarks."},
				},
				"usage": map[string]any{"item_count": 1, "failed_count": 0, "rank_enabled": true},
			},
		}
		finalVal, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_responses", "renderFinal"}, map[string]any{}, taskView)
		require.NoError(t, err)
		final := roundTripPluginMap(t, finalVal)
		output := final["output"].([]any)[0].(map[string]any)
		content := output["content"].([]any)[0].(map[string]any)
		assert.Contains(t, content["text"], "50 bugs in an eval beats benchmarks.")

		evVal, err := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_responses", "renderEvents"}, map[string]any{}, taskView, nil)
		require.NoError(t, err)
		ev := roundTripPluginMap(t, evVal)
		assert.Equal(t, true, ev["done"])
		assert.NotEmpty(t, ev["events"])

		_, badMetaDefaultsErr := plugin.Engine.CallPath(t.Context(), "protocols", []string{"openai_responses", "decodeRequest"}, map[string]any{
			"protocol": "openai_responses",
			"model":    "x-tweet-writer",
			"body": map[string]any{
				"kind": "json",
				"value": map[string]any{
					"model":    "x-tweet-writer",
					"input":    "hello world post",
					"metadata": map[string]any{"defaults": "bad-string"},
				},
			},
		})
		require.Error(t, badMetaDefaultsErr)
	})
}
