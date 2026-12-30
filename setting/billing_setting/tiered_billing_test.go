package billing_setting

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSmokeTestTaskExprValidatesDeclaredUsageVectors(t *testing.T) {
	videoSchema := map[string]jsplugin.UsageFieldSchema{
		"seconds": {Type: "number", Unit: "second"},
		"mode":    {Enum: []string{"std", "pro"}},
		"quality": {Enum: []string{"sd", "hd"}},
	}

	tests := []struct {
		name          string
		schema        map[string]jsplugin.UsageFieldSchema
		expression    string
		expectedError string
	}{
		{
			name:          "fixed prices are not task usage prices",
			schema:        videoSchema,
			expression:    `true ? tier("normal", u("seconds") * 0.4) : tier("fixed", fixed(0.01))`,
			expectedError: "fixed pricing is not supported for task usage expressions",
		},
		{
			name:       "request-scoped fixed price is a task price",
			schema:     videoSchema,
			expression: `tier("request", fixed(0.3781))`,
		},
		{
			name:       "per-image fixed price is a task price",
			schema:     videoSchema,
			expression: `tier("image", fixed(0.013072)) * image_count`,
		},
		{
			name:       "declared numeric and enum facts",
			schema:     videoSchema,
			expression: `u("mode") == "pro" ? tier("pro", u("seconds") * 0.8) : tier("std", u("seconds") * 0.4)`,
		},
		{
			name:          "undeclared literal key",
			schema:        videoSchema,
			expression:    `tier("base", u("clips") * 0.1)`,
			expectedError: `usage key "clips" is not declared`,
		},
		{
			name:          "negative duration boundary",
			schema:        videoSchema,
			expression:    fmt.Sprintf(`u("seconds") == %d ? -1 : 0`, relaycommon.MaxTaskDurationSeconds),
			expectedError: "result must be finite and non-negative",
		},
		{
			name:          "negative at the long recording limit",
			schema:        map[string]jsplugin.UsageFieldSchema{"seconds": {Type: "number", Unit: "second", MaxSeconds: 43200}},
			expression:    `u("seconds") == 43200 ? -1 : 0`,
			expectedError: "result must be finite and non-negative",
		},
		{
			name:          "negative count boundary",
			schema:        map[string]jsplugin.UsageFieldSchema{"clips": {Type: "number", Unit: "count"}},
			expression:    fmt.Sprintf(`u("clips") == %d ? -1 : 0`, dto.MaxImageN),
			expectedError: "result must be finite and non-negative",
		},
		{
			name:          "negative token boundary",
			schema:        map[string]jsplugin.UsageFieldSchema{"tokens": {Type: "number", Unit: "token"}},
			expression:    fmt.Sprintf(`u("tokens") == %d ? -1 : 0`, common.MaxQuota),
			expectedError: "result must be finite and non-negative",
		},
		{
			name:          "negative credit boundary",
			schema:        map[string]jsplugin.UsageFieldSchema{"units": {Type: "number", Unit: "credit"}},
			expression:    fmt.Sprintf(`u("units") == %d ? -1 : 0`, common.MaxQuota),
			expectedError: "result must be finite and non-negative",
		},
		{
			name:          "negative enum combination",
			schema:        videoSchema,
			expression:    `u("mode") == "pro" && u("quality") == "hd" ? -1 : 0`,
			expectedError: "result must be finite and non-negative",
		},
	}

	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			err := SmokeTestTaskExpr(testCase.expression, testCase.schema)
			if testCase.expectedError == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, testCase.expectedError)
		})
	}
}

func TestSmokeTestTaskExprCapsOversizedEnumProductsAtLastCombination(t *testing.T) {
	schema := make(map[string]jsplugin.UsageFieldSchema, 7)
	condition := ""
	for index := range 7 {
		schema[fmt.Sprintf("enum_%d", index)] = jsplugin.UsageFieldSchema{Enum: []string{"first", "middle", "last"}}
		if condition != "" {
			condition += " && "
		}
		condition += fmt.Sprintf(`u("enum_%d") == "last"`, index)
	}

	err := SmokeTestTaskExpr(condition+" ? -1 : 0", schema)
	require.ErrorContains(t, err, "result must be finite and non-negative")
}

func TestSmokeTestExprRejectsTaskUsageWithoutSchema(t *testing.T) {
	err := SmokeTestExpr(`u("mode") == "std" ? 1 : 2`)
	require.Error(t, err)
	assert.ErrorContains(t, err, "mode")
	assert.ErrorContains(t, err, "no task plugin usage schema")

	require.NoError(t, SmokeTestExpr(`tier("base", p * 2 + c * 8)`))
}

func TestLookupNativeTaskUsageClonesAndMatchesCaseInsensitive(t *testing.T) {
	assert.True(t, HasNativeTaskUsage(" MAGI-2 "))
	assert.True(t, HasNativeTaskUsage("happywan"))
	assert.True(t, HasNativeTaskUsage("happywan-task"))
	assert.True(t, HasNativeTaskUsage("nano-banana-2-1"))
	assert.True(t, HasNativeTaskUsage("nano-banana-3"))
	assert.True(t, HasNativeTaskUsage("mj-v8-2"))
	assert.True(t, HasNativeTaskUsage("midjourney-mj-v8.2"))
	assert.True(t, HasGroupRouteDimension("nano-banana-3"))
	assert.False(t, HasGroupRouteDimension("gpt-image-2.6"))
	assert.Equal(t, "ext", NanoBanana3RouteForUpstreamModel("nano-banana-3-ext"))
	assert.Equal(t, "official", NanoBanana3RouteForUpstreamModel("gemini-nano-banana-3"))
	assert.Equal(t, "official", NanoBanana3RouteForUpstreamModel(""))

	hwSchema, hwExamples, ok := LookupNativeTaskUsage("HAPPYwan")
	require.True(t, ok)
	assert.Equal(t, []string{"480P", "720P", "1080P"}, hwSchema["resolution"].Enum)
	require.NotEmpty(t, hwExamples)
	assert.Equal(t, "1080P 5s", hwExamples[0].Label)
	assert.False(t, HasNativeTaskUsage("gpt-image-2.5"))
	assert.False(t, HasNativeTaskUsage("muse-image"))
	assert.False(t, HasNativeTaskUsage("sora-2"))

	schema, examples, ok := LookupNativeTaskUsage("  SEEDANCE-2-0 ")
	require.True(t, ok)
	require.Contains(t, schema, "seconds")
	require.Contains(t, schema, "resolution")
	require.Contains(t, schema, "input_media")
	require.NotEmpty(t, examples)

	// Mutating returned copies must not pollute future lookups.
	schema["seconds"] = jsplugin.UsageFieldSchema{Type: "number", Unit: "token"}
	delete(schema, "resolution")
	examples[0].Label = "mutated"
	examples[0].Facts["seconds"] = 99

	freshSchema, freshExamples, ok := LookupNativeTaskUsage("seedance-2-0")
	require.True(t, ok)
	assert.Equal(t, "second", freshSchema["seconds"].Unit)
	assert.Contains(t, freshSchema, "resolution")
	assert.Equal(t, "480p 5s", freshExamples[0].Label)
	assert.Equal(t, 5, freshExamples[0].Facts["seconds"])
}

func TestSmokeTestTaskExprForNativeTaskModels(t *testing.T) {
	cases := []struct {
		model string
		expr  string
	}{
		{"magi-2", `u("seconds") * 0.11`},
		{"magi-2-5", `u("input_media") == "with_input" ? (u("stage") == "settled" ? tier("video_ref_settled", u("credits") * 1.5) : tier("video_ref_hold", 2.25 + u("seconds") * 0.12)) : tier("base", u("seconds") * 0.12)`},
		{"omnihuman-2-0", `tier("base", u("seconds") * 0.11)`},
		{"seedance-2-5", `u("seconds") * 0.096`},
		{"seedance-2-0", `(u("resolution") == "720p" ? 0.142 : 0.066) * u("seconds")`},
		{"wan-3.0", `(u("resolution") == "1080P" ? 0.16 : 0.08) * u("seconds")`},
		{"happywan", `(u("resolution") == "480P" ? 0.06 : u("resolution") == "720P" ? 0.12 : 0.24) * u("seconds")`},
		{"happywan-task", `(u("resolution") == "480P" ? 0.91 : u("resolution") == "720P" ? 1.71 : 2.86) * u("units")`},
		{"kling-v3", `(u("mode") == "pro-sound" ? 0.1344 : 0.0672) * u("seconds")`},
		{"nano-banana-2-1", `(u("resolution") == "4K" ? 0.12 : u("resolution") == "2K" ? 0.08 : 0.05) * u("image_count")`},
		{"nano-banana-3", `u("route") == "official" && u("resolution") == "8K" ? tier("official_8k", u("image_count") * 0.360) : u("route") == "official" && u("resolution") == "4K" ? tier("official_4k", u("image_count") * 0.130) : u("route") == "official" && u("resolution") == "2K" ? tier("official_2k", u("image_count") * 0.060) : u("route") == "official" && u("resolution") == "1K" ? tier("official_1k", u("image_count") * 0.042) : u("route") == "ext" && u("resolution") == "8K" ? tier("ext_8k", u("image_count") * 0.028) : u("route") == "ext" && u("resolution") == "4K" ? tier("ext_4k", u("image_count") * 0.025) : u("route") == "ext" && u("resolution") == "2K" ? tier("ext_2k", u("image_count") * 0.019) : tier("ext_1k", u("image_count") * 0.016)`},
		{"nano-banana-3", `u("mode") == "layer_decomposition" && u("stage") == "settled" ? tier("layer_decomp_settled", u("credits") * 1.5) : u("mode") == "layer_decomposition" && u("resolution") == "2K" ? tier("layer_decomp_2k_hold", u("image_count") * 0.50) : u("mode") == "layer_decomposition" ? tier("layer_decomp_1k_hold", u("image_count") * 0.35) : u("route") == "official" && u("resolution") == "8K" ? tier("official_8k", u("image_count") * 0.360) : u("route") == "official" && u("resolution") == "4K" ? tier("official_4k", u("image_count") * 0.130) : u("route") == "official" && u("resolution") == "2K" ? tier("official_2k", u("image_count") * 0.060) : u("route") == "official" && u("resolution") == "1K" ? tier("official_1k", u("image_count") * 0.042) : u("route") == "ext" && u("resolution") == "8K" ? tier("ext_8k", u("image_count") * 0.028) : u("route") == "ext" && u("resolution") == "4K" ? tier("ext_4k", u("image_count") * 0.025) : u("route") == "ext" && u("resolution") == "2K" ? tier("ext_2k", u("image_count") * 0.019) : tier("ext_1k", u("image_count") * 0.016)`},
		{"seedream-5-5", `(u("size") == "2K" ? 0.035 : 0.02) * u("image_count")`},
		{"mj-v8-2", `tier("image", u("image_count") * 0.025)`},
		{"nano-banana-2-lite", `u("image_count") * 0.03`},
		{"gpt-image-2.5-async", `(u("quality") == "hd" ? 0.12 : 0.04) * u("image_count")`},
		{"minimax/h3-max", `u("seconds") * 0.05`},
		{"suno", `u("units") * 0.05`},
		{"volc-voice-clone", `u("units") * 0.5`},
		{"volc-voice-clone", `tier("clone", fixed(0.5))`},
		{"zimage-makeup", `u("stage") == "settled" ? u("credits") * 2 : u("units") * 0.05`},
	}

	for _, tc := range cases {
		t.Run(tc.model+"/"+tc.expr, func(t *testing.T) {
			schema, _, ok := LookupNativeTaskUsage(tc.model)
			require.True(t, ok)
			require.NoError(t, SmokeTestTaskExpr(tc.expr, schema))
		})
	}

	magiSchema, _, ok := LookupNativeTaskUsage("magi-2")
	require.True(t, ok)
	err := SmokeTestTaskExpr(`u("bogus") * 1`, magiSchema)
	require.ErrorContains(t, err, `usage key "bogus" is not declared`)

	const tokenExpr = `tier("standard", p * 5 + c * 30)`
	require.ErrorContains(t, SmokeTestTaskExpr(tokenExpr, magiSchema), "token pricing variables")
	assert.False(t, TaskExprCompatible(tokenExpr, magiSchema))
	assert.True(t, TaskExprCompatible(`u("seconds") * 0.11`, magiSchema))
}
