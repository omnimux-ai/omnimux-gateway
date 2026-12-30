package model

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pricingUsagePluginSource(version, usageSchema string) string {
	return fmt.Sprintf(`
export const meta = {
  apiVersion: 1, key: "pricing-usage-probe", name: "Pricing Usage Probe", version: %q, author: {name: "Test"},
  models: ["pricing-usage-model"], fetchMode: "per_task", usageSchema: %s
};
export function buildSubmitRequest() { return {}; }
export function parseSubmitResponse() { return {}; }
export function buildQueryRequest() { return {}; }
export function parseTaskResult() { return {}; }
`, version, usageSchema)
}

func TestPricingCarriesTaskUsageSchemaAndRefreshesWithPluginGeneration(t *testing.T) {
	resetPricingEndpointTestTables(t)
	const pluginKey = "pricing-usage-probe"
	initialSource := pricingUsagePluginSource("1.0.0", `{
  seconds: {type: "number", unit: "second", description: "Estimated duration."},
  action: {enum:["video"],enumLabels:{video:{en:"Generate video",zh:"生成视频"}}}
}`)
	_, err := jsplugin.DefaultRegistry.Register(initialSource, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister(pluginKey) })

	insertPricingEndpointChannel(t, 901, constant.ChannelTypeTaskPlugin, dto.ChannelOtherSettings{})
	insertPricingEndpointAbility(t, 901, "pricing-usage-model")
	insertPricingEndpointAbility(t, 901, "ordinary-model")

	initialPricing := pricingByModel(GetPricing())
	require.Contains(t, initialPricing, "pricing-usage-model")
	require.Contains(t, initialPricing, "ordinary-model")
	assert.Equal(t, "second", initialPricing["pricing-usage-model"].BillingUsageSchema["seconds"].Unit)
	assert.Equal(t, "Estimated duration.", initialPricing["pricing-usage-model"].BillingUsageSchema["seconds"].Description["en"])
	assert.Equal(t, "生成视频", initialPricing["pricing-usage-model"].BillingUsageSchema["action"].EnumLabels["video"]["zh"])
	assert.Nil(t, initialPricing["ordinary-model"].BillingUsageSchema)

	updatedSource := pricingUsagePluginSource("1.1.0", `{
  seconds: {type: "number", unit: "second", description: "Measured duration."},
  clips: {type: "number", unit: "count", description: "Generated clip count."}
}`)
	_, err = jsplugin.DefaultRegistry.Register(updatedSource, jsplugin.Options{})
	require.NoError(t, err)
	lastGetPricingTime = time.Now().Add(-2 * time.Minute)

	refreshedPricing := pricingByModel(GetPricing())
	require.Len(t, refreshedPricing["pricing-usage-model"].BillingUsageSchema, 2)
	assert.Equal(t, "Measured duration.", refreshedPricing["pricing-usage-model"].BillingUsageSchema["seconds"].Description["en"])
	assert.Equal(t, "count", refreshedPricing["pricing-usage-model"].BillingUsageSchema["clips"].Unit)
}

func TestPricingAliasCarriesPluginUsageSchemaAndTailExpr(t *testing.T) {
	resetPricingEndpointTestTables(t)
	const pluginKey = "pricing-usage-probe"
	source := pricingUsagePluginSource("1.0.0", `{
  seconds: {type: "number", unit: "second", description: "Estimated duration."}
}`)
	_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister(pluginKey) })

	mapping := `{"alias-model":"pricing-usage-model"}`
	channel := &Channel{
		Id:           910,
		Type:         constant.ChannelTypeTaskPlugin,
		Key:          "key-910",
		Status:       1,
		Name:         "channel-910",
		Models:       "alias-model,pricing-usage-model",
		ModelMapping: &mapping,
	}
	require.NoError(t, DB.Create(channel).Error)
	insertPricingEndpointAbility(t, 910, "alias-model")
	insertPricingEndpointAbility(t, 910, "pricing-usage-model")
	InitChannelCache()

	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		saved[key] = value
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
	})
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"pricing-usage-model":"tiered_expr","alias-own-expr":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"pricing-usage-model":"u(\"seconds\")","alias-own-expr":"u(\"seconds\") * 2"}`,
	}))
	InvalidatePricingCache()

	pricing := pricingByModel(GetPricing())
	require.Contains(t, pricing, "alias-model")
	require.Contains(t, pricing, "pricing-usage-model")
	assert.Equal(t, "second", pricing["alias-model"].BillingUsageSchema["seconds"].Unit)
	assert.Equal(t, "Estimated duration.", pricing["alias-model"].BillingUsageSchema["seconds"].Description["en"])
	assert.Equal(t, "tiered_expr", pricing["alias-model"].BillingMode)
	assert.Equal(t, `u("seconds")`, pricing["alias-model"].BillingExpr)
	assert.Equal(t, "tiered_expr", pricing["pricing-usage-model"].BillingMode)
	assert.Equal(t, `u("seconds")`, pricing["pricing-usage-model"].BillingExpr)

	ownMapping := `{"alias-own-expr":"pricing-usage-model"}`
	own := &Channel{
		Id:           911,
		Type:         constant.ChannelTypeTaskPlugin,
		Key:          "key-911",
		Status:       1,
		Name:         "channel-911",
		Models:       "alias-own-expr,pricing-usage-model",
		ModelMapping: &ownMapping,
	}
	require.NoError(t, DB.Create(own).Error)
	insertPricingEndpointAbility(t, 911, "alias-own-expr")
	InitChannelCache()
	InvalidatePricingCache()

	refreshed := pricingByModel(GetPricing())
	assert.Equal(t, `u("seconds") * 2`, refreshed["alias-own-expr"].BillingExpr)
	assert.Equal(t, "second", refreshed["alias-own-expr"].BillingUsageSchema["seconds"].Unit)
}

func pricingByModel(pricings []Pricing) map[string]Pricing {
	result := make(map[string]Pricing, len(pricings))
	for _, pricing := range pricings {
		result[pricing.ModelName] = pricing
	}
	return result
}

func TestPricingUsageProfilesAndAliases(t *testing.T) {
	resetPricingEndpointTestTables(t)
	require.NoError(t, DB.AutoMigrate(&Option{}))
	const key = "pricing-profiles"
	const source = `
export const meta = {
 apiVersion:1,key:"pricing-profiles",name:"Pricing Profiles",version:"1.0.0",author:{name:"Test"},
 models:["profile-image","profile-video"],fetchMode:"per_task",
 usageSchema:{fallback:{type:"number",unit:"count"}},
 usageExamples:[{label:"default",facts:{fallback:1}}],
 usageProfiles:[
  {models:["profile-image"],schema:{image_count:{type:"number",unit:"count"}}},
  {models:["profile-video"],schema:{seconds:{type:"number",unit:"second"}},examples:[{label:"5 seconds",facts:{seconds:5}}]}
 ]
};
export function buildSubmitRequest(){return {};}
export function parseSubmitResponse(){return {};}
export function buildQueryRequest(){return {};}
export function parseTaskResult(){return {};}
`
	_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister(key) })
	for index, mapping := range []string{
		`{"image-alias":"profile-image","video-alias":"profile-video","ambiguous-alias":"profile-image"}`,
		`{"ambiguous-alias":"profile-video"}`,
	} {
		id := 920 + index
		require.NoError(t, DB.Create(&Channel{
			Id: id, Type: constant.ChannelTypeTaskPlugin, Status: 1, Name: fmt.Sprintf("channel-%d", id),
			Models: "profile-image,profile-video,image-alias,video-alias,ambiguous-alias", ModelMapping: &mapping,
		}).Error)
		for _, name := range []string{"profile-image", "profile-video", "image-alias", "video-alias", "ambiguous-alias"} {
			insertPricingEndpointAbility(t, id, name)
		}
	}
	InitChannelCache()
	pricing := pricingByModel(GetPricing())
	names := []string{"profile-image", "profile-video", "image-alias", "video-alias", "ambiguous-alias"}
	snapshot, err := GetModelPricingSnapshot(names)
	require.NoError(t, err)
	entries := make(map[string]ModelPricingEntry, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		entries[entry.ModelName] = entry
	}
	for _, tc := range []struct {
		name, field, unit string
		wantExamples      int
	}{
		{"profile-image", "image_count", "count", 0},
		{"profile-video", "seconds", "second", 1},
		{"image-alias", "image_count", "count", 0},
		{"video-alias", "seconds", "second", 1},
		{"ambiguous-alias", "fallback", "count", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expected := map[string]jsplugin.UsageFieldSchema{tc.field: {Type: "number", Unit: tc.unit}}
			assert.Equal(t, expected, pricing[tc.name].BillingUsageSchema)
			assert.Equal(t, expected, entries[tc.name].UsageSchema)
			assert.Len(t, pricing[tc.name].BillingUsageExamples, tc.wantExamples)
			require.NoError(t, ValidateModelPricing(tc.name, PricingValues{"billing_setting.billing_expr": `u("` + tc.field + `")`}))
			require.ErrorContains(t, ValidateModelPricing(tc.name, PricingValues{"billing_setting.billing_expr": `u("missing")`}), "not declared")
		})
	}
	require.ErrorContains(t, ValidateModelPricing("profile-image", PricingValues{"billing_setting.billing_expr": `u("seconds")`}), "not declared")
	require.ErrorContains(t, ValidateModelPricing("video-alias", PricingValues{"billing_setting.billing_expr": `u("image_count")`}), "not declared")

	saved := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_expr":          `{"profile-image":"u(\"image_count\")"}`,
		billing_setting.PluginBillingExprOption: `{"pricing-profiles::profile-image":"u(\"image_count\") * 2"}`,
	}))
	updated := strings.Replace(source, `version:"1.0.0"`, `version:"1.1.0"`, 1)
	updated = strings.Replace(updated, `image_count:{type:"number",unit:"count"}`, `images:{type:"number",unit:"count"}`, 1)
	_, err = jsplugin.DefaultRegistry.Register(updated, jsplugin.Options{})
	require.NoError(t, err)
	// Stored prices that read a fact the narrowed profile dropped stay saveable
	// while unchanged; edited ones must follow the new profile.
	stored := PricingValues{"billing_setting.billing_expr": `u("image_count")`, billing_setting.PluginBillingExprOption: map[string]any{key: `u("image_count") * 2`}}
	require.NoError(t, ValidateModelPricing("profile-image", stored))
	require.ErrorContains(t, ValidateModelPricing("profile-image", PricingValues{"billing_setting.billing_expr": `u("image_count") * 3`}), "not declared")
	stored[billing_setting.PluginBillingExprOption] = map[string]any{key: `u("image_count") * 3`}
	require.ErrorContains(t, ValidateModelPricing("profile-image", stored), "not declared")
	InvalidatePricingCache()
	refreshed := pricingByModel(GetPricing())
	assert.Equal(t, map[string]jsplugin.UsageFieldSchema{"images": {Type: "number", Unit: "count"}}, refreshed["image-alias"].BillingUsageSchema)
	assert.Equal(t, "second", refreshed["profile-video"].BillingUsageSchema["seconds"].Unit)
}

func TestPricingSharedPluginVariantsUseEachSchemaAndExpression(t *testing.T) {
	resetPricingEndpointTestTables(t)
	saved := config.GlobalConfig.ExportAllConfigs()
	t.Cleanup(func() { require.NoError(t, config.GlobalConfig.LoadFromDB(saved)) })
	for _, spec := range []struct{ key, field, unit string }{{"pricing-alpha", "seconds", "second"}, {"pricing-beta", "credits", "credit"}} {
		source := strings.ReplaceAll(pricingUsagePluginSource("1.0.0", `{`+spec.field+`:{type:"number",unit:"`+spec.unit+`"}}`), "pricing-usage-probe", spec.key)
		_, err := jsplugin.DefaultRegistry.Register(source, jsplugin.Options{})
		require.NoError(t, err)
		t.Cleanup(func() { jsplugin.DefaultRegistry.Unregister(spec.key) })
	}
	insertPricingEndpointChannel(t, 930, constant.ChannelTypeTaskPlugin, dto.ChannelOtherSettings{})
	insertPricingEndpointAbility(t, 930, "pricing-usage-model")
	const expression = `tier("base", u("seconds") * 0.4)`
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":          `{"pricing-usage-model":"tiered_expr"}`,
		"billing_setting.billing_expr":          `{"pricing-usage-model":"tier(\"base\", u(\"seconds\") * 0.4)"}`,
		billing_setting.PluginBillingExprOption: `{}`,
	}))
	prices := pricingByModel(GetPricing())
	variants := prices["pricing-usage-model"].BillingPluginVariants
	require.Len(t, variants, 2)
	assert.Equal(t, "pricing-alpha", variants[0].PluginKey)
	assert.Equal(t, "pricing-beta", variants[1].PluginKey)
	assert.Equal(t, expression, variants[0].BillingExpr)
	assert.Empty(t, variants[1].BillingExpr)
	assert.Equal(t, "credit", variants[1].BillingUsageSchema["credits"].Unit)
	assert.Equal(t, expression, prices["pricing-usage-model"].BillingExpr)
	assert.Contains(t, prices["pricing-usage-model"].BillingUsageSchema, "seconds")
	draft := PricingValues{"billing_setting.billing_expr": expression}
	require.ErrorContains(t, ValidateModelPricing("pricing-usage-model", draft), "plugin pricing-beta")
	draft[billing_setting.PluginBillingExprOption] = map[string]any{"pricing-beta": `tier("beta", u("credits") * 2)`}
	require.NoError(t, ValidateModelPricing("pricing-usage-model", draft))
	for _, invalid := range []any{map[string]any{"missing": "1"}, map[string]any{"pricing-beta": float64(1)}, map[string]any{"pricing-beta": `u("seconds")`}, map[string]any(nil), []any{}, "invalid"} {
		draft[billing_setting.PluginBillingExprOption] = invalid
		assert.Error(t, ValidateModelPricing("pricing-usage-model", draft))
	}
	draft = PricingValues{
		"billing_setting.billing_expr":          "invalid expression(",
		billing_setting.PluginBillingExprOption: map[string]any{"pricing-alpha": expression, "pricing-beta": `u("credits")`},
	}
	require.ErrorContains(t, ValidateModelPricing("pricing-usage-model", draft), "compile")
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		billing_setting.PluginBillingExprOption: `{"pricing-beta::pricing-usage-model":"tier(\"beta\", u(\"credits\") * 2)"}`,
	}))
	InvalidatePricingCache()
	priced := pricingByModel(GetPricing())["pricing-usage-model"].BillingPluginVariants
	require.Len(t, priced, 2)
	assert.Equal(t, `tier("beta", u("credits") * 2)`, priced[1].BillingExpr)
	previousPrice := ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(previousPrice)) })
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"pricing-usage-model":0.25}`))
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{"billing_setting.billing_mode": `{"pricing-usage-model":"ratio"}`}))
	InvalidatePricingCache()
	mixed := pricingByModel(GetPricing())["pricing-usage-model"].BillingPluginVariants
	require.Len(t, mixed, 2)
	assert.Equal(t, billing_setting.BillingModeRatio, mixed[0].BillingMode)
	assert.Equal(t, billing_setting.BillingModeTieredExpr, mixed[1].BillingMode)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{billing_setting.PluginBillingExprOption: `{}`}))
	InvalidatePricingCache()
	perCall := pricingByModel(GetPricing())["pricing-usage-model"]
	assert.Empty(t, perCall.BillingPluginVariants)
	assert.Equal(t, 0, perCall.QuotaType)
	assert.Zero(t, perCall.ModelPrice)
	assert.Zero(t, perCall.ModelRatio)
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		billing_setting.PluginBillingExprOption: `{"pricing-beta::pricing-usage-model":"tier(\"beta\", u(\"credits\") * 2)"}`,
	}))
	require.NoError(t, jsplugin.DefaultRegistry.Unregister("pricing-alpha"))
	InvalidatePricingCache()
	single := pricingByModel(GetPricing())["pricing-usage-model"]
	require.Len(t, single.BillingPluginVariants, 1)
	assert.Equal(t, "pricing-beta", single.BillingPluginVariants[0].PluginKey)
	assert.Equal(t, `tier("beta", u("credits") * 2)`, single.BillingPluginVariants[0].BillingExpr)
	assert.Equal(t, billing_setting.BillingModeTieredExpr, single.BillingMode)
	assert.Equal(t, `tier("beta", u("credits") * 2)`, single.BillingExpr)
	quote := single.BillingQuoteForGroups(map[string]float64{"default": 0.5, "auto": 1})
	require.NotNil(t, quote)
	assert.Equal(t, BillingQuoteKindLinear, quote.Kind)
	assert.Equal(t, "credit", quote.Unit)
	assert.Equal(t, "credits", quote.QuantityField)
	require.NotNil(t, quote.BaseUSD)
	assert.Equal(t, float64(2), *quote.BaseUSD)
	require.Contains(t, quote.Groups, "default")
	assert.NotContains(t, quote.Groups, "auto")
	require.NotNil(t, quote.Groups["default"].UnitUSD)
	assert.Equal(t, float64(1), *quote.Groups["default"].UnitUSD)
	encoded, err := common.Marshal(single)
	require.NoError(t, err)
	assert.Contains(t, string(encoded), "billing_plugin_variants")
	assert.Contains(t, string(encoded), "billing_expr")

	// When a single active plugin overrides a non-empty top-level tiered expression,
	// GetPricing retains both expressions and BillingQuoteForGroups falls back to dynamic.
	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode":          `{"pricing-usage-model":"tiered_expr"}`,
		"billing_setting.billing_expr":          `{"pricing-usage-model":"tier(\"credits\", u(\"credits\") * 0.4)"}`,
		billing_setting.PluginBillingExprOption: `{"pricing-beta::pricing-usage-model":"tier(\"beta\", u(\"credits\") * 2)"}`,
	}))
	InvalidatePricingCache()
	overridden := pricingByModel(GetPricing())["pricing-usage-model"]
	require.Len(t, overridden.BillingPluginVariants, 1)
	assert.Equal(t, `tier("credits", u("credits") * 0.4)`, overridden.BillingExpr)
	assert.Equal(t, `tier("beta", u("credits") * 2)`, overridden.BillingPluginVariants[0].BillingExpr)
	overriddenQuote := overridden.BillingQuoteForGroups(map[string]float64{"default": 1})
	require.NotNil(t, overriddenQuote)
	assert.Equal(t, BillingQuoteKindDynamic, overriddenQuote.Kind)
}

func TestNativeTaskUsageSchemaInPricingSnapshotAndValidation(t *testing.T) {
	resetPricingEndpointTestTables(t)
	require.NoError(t, DB.AutoMigrate(&Option{}))
	insertPricingEndpointChannel(t, 940, constant.ChannelTypeSora, dto.ChannelOtherSettings{})
	for _, m := range []string{"magi-2", "nano-banana-2-1", "gpt-image-2.5", "gpt-image-2.6", "seedance-2-5-flash"} {
		insertPricingEndpointAbility(t, 940, m)
	}
	InitChannelCache()

	snapshot, err := GetModelPricingSnapshot([]string{"magi-2", "nano-banana-2-1", "gpt-image-2.6", "seedance-2-5-flash"})
	require.NoError(t, err)
	entries := make(map[string]ModelPricingEntry, len(snapshot.Entries))
	for _, entry := range snapshot.Entries {
		entries[entry.ModelName] = entry
	}
	require.Contains(t, entries, "magi-2")
	require.Contains(t, entries, "nano-banana-2-1")
	require.Contains(t, entries, "gpt-image-2.6")
	assert.Contains(t, entries["magi-2"].UsageSchema, "seconds")
	assert.Contains(t, entries["nano-banana-2-1"].UsageSchema, "image_count")
	assert.Contains(t, entries["nano-banana-2-1"].UsageSchema, "resolution")
	assert.Contains(t, entries["gpt-image-2.6"].UsageSchema, "image_count")
	assert.Contains(t, entries["gpt-image-2.6"].UsageSchema, "version")
	assert.Contains(t, entries["gpt-image-2.6"].UsageSchema, "resolution")

	InvalidatePricingCache()
	pricing := pricingByModel(GetPricing())
	require.Contains(t, pricing, "magi-2")
	require.Contains(t, pricing, "nano-banana-2-1")
	require.Contains(t, pricing, "gpt-image-2.6")
	assert.Equal(t, "second", pricing["magi-2"].BillingUsageSchema["seconds"].Unit)
	assert.NotEmpty(t, pricing["magi-2"].BillingUsageExamples)
	assert.Equal(t, "count", pricing["nano-banana-2-1"].BillingUsageSchema["image_count"].Unit)
	assert.Equal(t, []string{"1K", "2K", "4K"}, pricing["nano-banana-2-1"].BillingUsageSchema["resolution"].Enum)
	assert.NotEmpty(t, pricing["nano-banana-2-1"].BillingUsageExamples)
	assert.Equal(t, "count", pricing["gpt-image-2.6"].BillingUsageSchema["image_count"].Unit)
	assert.Equal(t, []string{"flare", "sunburst"}, pricing["gpt-image-2.6"].BillingUsageSchema["version"].Enum)
	assert.Equal(t, []string{"1K", "2K", "4K"}, pricing["gpt-image-2.6"].BillingUsageSchema["resolution"].Enum)
	assert.NotEmpty(t, pricing["gpt-image-2.6"].BillingUsageExamples)
	require.Contains(t, pricing, "seedance-2-5-flash")
	assert.Equal(t, []string{"480p", "720p"}, pricing["seedance-2-5-flash"].BillingUsageSchema["resolution"].Enum)

	require.NoError(t, ValidateModelPricing("magi-2", PricingValues{
		"billing_setting.billing_expr": `u("seconds") * 0.11`,
	}))
	require.NoError(t, ValidateModelPricing("nano-banana-2-1", PricingValues{
		"billing_setting.billing_expr": `(u("resolution") == "4K" ? 0.12 : 0.08) * u("image_count")`,
	}))
	require.NoError(t, ValidateModelPricing("gpt-image-2.6", PricingValues{
		"billing_setting.billing_expr": `(u("version") == "sunburst" ? (u("resolution") == "4K" ? 0.05 : 0.015) : (u("resolution") == "4K" ? 0.04 : 0.011)) * u("image_count")`,
	}))
	require.ErrorContains(t, ValidateModelPricing("gpt-image-2.6", PricingValues{
		"billing_setting.billing_expr": `u("bogus") * 1`,
	}), "not declared")
	require.ErrorContains(t, ValidateModelPricing("magi-2", PricingValues{
		"billing_setting.billing_expr": `u("bogus") * 1`,
	}), "not declared")
	require.NoError(t, ValidateModelPricing("gpt-image-2.5", PricingValues{
		"billing_setting.billing_expr": `tier("image", fixed(0.013072)) * image_count`,
	}))
}

func TestPricingBillingQuoteForGroups(t *testing.T) {
	flashSpec, _, ok := billing_setting.LookupNativeTaskUsage("seedance-2-5-flash")
	require.True(t, ok)
	seedance20Spec, _, ok := billing_setting.LookupNativeTaskUsage("seedance-2-0")
	require.True(t, ok)
	gptImageSpec, _, ok := billing_setting.LookupNativeTaskUsage("gpt-image-2.6")
	require.True(t, ok)

	t.Run("unconfigured or ratio returns nil", func(t *testing.T) {
		assert.Nil(t, (Pricing{EnableGroup: []string{"default"}}).BillingQuoteForGroups(map[string]float64{"default": 1}))
		assert.Nil(t, (Pricing{BillingMode: billing_setting.BillingModeRatio, EnableGroup: []string{"default"}}).BillingQuoteForGroups(map[string]float64{"default": 1}))
	})

	t.Run("fixed per request and explicit zero", func(t *testing.T) {
		q := (Pricing{
			BillingMode: billing_setting.BillingModeTieredExpr,
			BillingExpr: `tier("request", fixed(0.002857))`,
			EnableGroup: []string{"default", "vip"},
		}).BillingQuoteForGroups(map[string]float64{"default": 1, "vip": 0.5})
		require.NotNil(t, q)
		assert.Equal(t, BillingQuoteKindFixed, q.Kind)
		assert.Equal(t, "request", q.Unit)
		require.NotNil(t, q.BaseUSD)
		assert.InDelta(t, 0.002857, *q.BaseUSD, 1e-12)
		assert.InDelta(t, 0.0014285, *q.Groups["vip"].UnitUSD, 1e-12)

		free := (Pricing{
			BillingMode: billing_setting.BillingModeTieredExpr,
			BillingExpr: `tier("free", fixed(0))`,
			EnableGroup: []string{"default"},
		}).BillingQuoteForGroups(map[string]float64{"default": 1})
		require.NotNil(t, free)
		assert.Equal(t, BillingQuoteKindFixed, free.Kind)
		require.NotNil(t, free.BaseUSD)
		assert.Equal(t, float64(0), *free.BaseUSD)
		require.NotNil(t, free.Groups["default"].UnitUSD)
		assert.Equal(t, float64(0), *free.Groups["default"].UnitUSD)
		raw, err := common.Marshal(free)
		require.NoError(t, err)
		assert.Contains(t, string(raw), `"base_usd":0`)
		assert.Contains(t, string(raw), `"unit_usd":0`)
	})

	t.Run("fixed image count produces linear image quote", func(t *testing.T) {
		q := (Pricing{
			BillingMode: billing_setting.BillingModeTieredExpr,
			BillingExpr: `tier("image", fixed(0.005147)) * image_count`,
			EnableGroup: []string{"default", "vip"},
		}).BillingQuoteForGroups(map[string]float64{"default": 1, "vip": 0.5})
		require.NotNil(t, q)
		assert.Equal(t, BillingQuoteKindLinear, q.Kind)
		assert.Equal(t, "image", q.Unit)
		assert.Equal(t, "image_count", q.QuantityField)
		require.NotNil(t, q.BaseUSD)
		assert.InDelta(t, 0.005147, *q.BaseUSD, 1e-12)
		assert.InDelta(t, 0.0025735, *q.Groups["vip"].UnitUSD, 1e-12)
	})

	t.Run("linear task with decimal precision and caller-scoped group filtering", func(t *testing.T) {
		q := (Pricing{
			BillingMode: billing_setting.BillingModeTieredExpr,
			BillingExpr: `tier("base", u("seconds") * 0.8)`,
			EnableGroup: []string{"auto", "hidden", "seedance-2-5-480p", "seedance-2-5-720p"},
			BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
				"seconds": {Type: "number", Unit: "second"},
			},
		}).BillingQuoteForGroups(map[string]float64{
			"auto":              1,
			"seedance-2-5-480p": 0.145,
			"seedance-2-5-720p": 0.25,
		})
		require.NotNil(t, q)
		assert.Equal(t, BillingQuoteKindLinear, q.Kind)
		assert.Equal(t, "second", q.Unit)
		assert.Equal(t, "seconds", q.QuantityField)
		assert.Equal(t, float64(0.8), *q.BaseUSD)
		assert.Len(t, q.Groups, 2)
		assert.NotContains(t, q.Groups, "auto")
		assert.NotContains(t, q.Groups, "hidden")
		assert.Equal(t, 0.116, *q.Groups["seedance-2-5-480p"].UnitUSD)
		assert.Equal(t, 0.2, *q.Groups["seedance-2-5-720p"].UnitUSD)
	})

	t.Run("schema-less single-key task fallback and all group expansion", func(t *testing.T) {
		q := (Pricing{
			BillingMode: billing_setting.BillingModeTieredExpr,
			BillingExpr: `tier("duration", u("seconds") * 0.001)`,
			EnableGroup: []string{"all"},
		}).BillingQuoteForGroups(map[string]float64{"default": 1, "narrow": 0.5, "auto": 1})
		require.NotNil(t, q)
		assert.Equal(t, BillingQuoteKindLinear, q.Kind)
		assert.Equal(t, "second", q.Unit)
		assert.Equal(t, "seconds", q.QuantityField)
		assert.Len(t, q.Groups, 2)
		assert.NotContains(t, q.Groups, "auto")
		assert.InDelta(t, 0.0005, *q.Groups["narrow"].UnitUSD, 1e-12)
	})

	t.Run("tiered image and video schemas ignore unused enum axes", func(t *testing.T) {
		imgQuote := (Pricing{
			BillingMode:        billing_setting.BillingModeTieredExpr,
			BillingExpr:        `u("resolution") == "4K" ? tier("4k", u("image_count") * 0.052) : u("resolution") == "2K" ? tier("2k", u("image_count") * 0.039) : tier("1k", u("image_count") * 0.011)`,
			EnableGroup:        []string{"default"},
			BillingUsageSchema: gptImageSpec,
		}).BillingQuoteForGroups(map[string]float64{"default": 1})
		require.NotNil(t, imgQuote)
		assert.Equal(t, BillingQuoteKindTiered, imgQuote.Kind)
		assert.Equal(t, "image", imgQuote.Unit)
		assert.Equal(t, "image_count", imgQuote.QuantityField)
		assert.Equal(t, []string{"resolution"}, imgQuote.Dimensions)
		require.Len(t, imgQuote.Tiers, 3)
		assert.Equal(t, "1k", imgQuote.Tiers[0].Tier)
		assert.Equal(t, map[string]any{"resolution": "1K"}, imgQuote.Tiers[0].When)
		assert.Equal(t, 0.052, imgQuote.Tiers[2].BaseUSD)

		flashQuote := (Pricing{
			BillingMode:        billing_setting.BillingModeTieredExpr,
			BillingExpr:        `u("resolution") == "480p" ? tier("480p", u("seconds") * 0.080056) : tier("720p", u("seconds") * 0.18)`,
			EnableGroup:        []string{"default"},
			BillingUsageSchema: flashSpec,
		}).BillingQuoteForGroups(map[string]float64{"default": 0.5})
		require.NotNil(t, flashQuote)
		assert.Equal(t, BillingQuoteKindTiered, flashQuote.Kind)
		assert.Equal(t, []string{"resolution"}, flashQuote.Dimensions)
		require.Len(t, flashQuote.Tiers, 2)
		assert.Equal(t, "480p", flashQuote.Tiers[0].When["resolution"])
		assert.Equal(t, "720p", flashQuote.Tiers[1].When["resolution"])
		assert.Equal(t, 0.09, flashQuote.Groups["default"].Tiers[1].UnitUSD)

		s20Quote := (Pricing{
			BillingMode:        billing_setting.BillingModeTieredExpr,
			BillingExpr:        `u("resolution") == "4k" ? (u("input_media") == "with_input" ? tier("4k_input", u("seconds") * 0.653689) : tier("4k", u("seconds") * 1.062215)) : u("resolution") == "1080p" ? (u("input_media") == "with_input" ? tier("1080p_input", u("seconds") * 0.317311) : tier("1080p", u("seconds") * 0.5214)) : u("resolution") == "720p" ? (u("input_media") == "with_input" ? tier("720p_input", u("seconds") * 0.126289) : tier("720p", u("seconds") * 0.208912)) : (u("input_media") == "with_input" ? tier("480p_input", u("seconds") * 0.058848) : tier("480p", u("seconds") * 0.0971))`,
			EnableGroup:        []string{"default"},
			BillingUsageSchema: seedance20Spec,
		}).BillingQuoteForGroups(map[string]float64{"default": 1})
		require.NotNil(t, s20Quote)
		assert.Equal(t, BillingQuoteKindTiered, s20Quote.Kind)
		assert.Equal(t, []string{"input_media", "resolution"}, s20Quote.Dimensions)
		require.Len(t, s20Quote.Tiers, 8)
		assert.Equal(t, "480p", s20Quote.Tiers[0].Tier)
		assert.Equal(t, "4k_input", s20Quote.Tiers[7].Tier)
		assert.Equal(t, 0.653689, s20Quote.Tiers[7].BaseUSD)
	})

	t.Run("tiered boolean dimension", func(t *testing.T) {
		q := (Pricing{
			BillingMode: billing_setting.BillingModeTieredExpr,
			BillingExpr: `u("hd") == true ? tier("hd", u("seconds") * 0.2) : tier("sd", u("seconds") * 0.1)`,
			EnableGroup: []string{"default"},
			BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
				"hd":      {Type: "boolean"},
				"seconds": {Type: "number", Unit: "second"},
			},
		}).BillingQuoteForGroups(map[string]float64{"default": 1})
		require.NotNil(t, q)
		assert.Equal(t, BillingQuoteKindTiered, q.Kind)
		assert.Equal(t, []string{"hd"}, q.Dimensions)
		require.Len(t, q.Tiers, 2)
		assert.Equal(t, map[string]any{"hd": false}, q.Tiers[0].When)
		assert.Equal(t, 0.1, q.Tiers[0].BaseUSD)
		assert.Equal(t, map[string]any{"hd": true}, q.Tiers[1].When)
		assert.Equal(t, 0.2, q.Tiers[1].BaseUSD)
	})

	t.Run("token LLM and task input_tokens", func(t *testing.T) {
		llm := (Pricing{
			BillingMode: billing_setting.BillingModeTieredExpr,
			BillingExpr: `tier("standard", p * 4 + c * 20 + cr * 0.2)`,
			EnableGroup: []string{"default", "half"},
		}).BillingQuoteForGroups(map[string]float64{"default": 1, "half": 0.5})
		require.NotNil(t, llm)
		assert.Equal(t, BillingQuoteKindToken, llm.Kind)
		assert.Equal(t, "1m_tokens", llm.Unit)
		require.NotNil(t, llm.TokenRates)
		assert.Equal(t, float64(4), *llm.TokenRates.InputUSDPer1M)
		assert.Equal(t, float64(20), *llm.TokenRates.OutputUSDPer1M)
		assert.Equal(t, 0.2, *llm.TokenRates.CacheReadUSDPer1M)
		assert.Nil(t, llm.TokenRates.AudioInputUSDPer1M)
		assert.Equal(t, float64(2), *llm.Groups["half"].TokenRates.InputUSDPer1M)

		taskTok := (Pricing{
			BillingMode: billing_setting.BillingModeTieredExpr,
			BillingExpr: `tier("base", u("input_tokens") * 0.042 / 1000000)`,
			EnableGroup: []string{"default"},
			BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
				"input_tokens": {Type: "number", Unit: "token"},
			},
		}).BillingQuoteForGroups(map[string]float64{"default": 2})
		require.NotNil(t, taskTok)
		assert.Equal(t, BillingQuoteKindToken, taskTok.Kind)
		assert.Equal(t, "1m_tokens", taskTok.Unit)
		assert.Equal(t, "input_tokens", taskTok.QuantityField)
		assert.InDelta(t, 0.042, *taskTok.TokenRates.InputUSDPer1M, 1e-12)
		assert.InDelta(t, 0.084, *taskTok.Groups["default"].TokenRates.InputUSDPer1M, 1e-12)
	})

	t.Run("dynamic fallbacks keep visible group ratios", func(t *testing.T) {
		bigEnum := make([]string, 65)
		for i := range bigEnum {
			bigEnum[i] = fmt.Sprintf("v%d", i)
		}
		for _, tc := range []struct {
			name    string
			pricing Pricing
		}{
			{
				name: "mixed token and fixed floor",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `p * 1.7 + c * 8.5 + cr * 0.086 < 10000.0 / 68 ? tier("min", fixed(0.000147)) : tier("tok", p * 1.7 + c * 8.5 + cr * 0.086)`,
					EnableGroup: []string{"default"},
				},
			},
			{
				name: "time of day probe",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `hour("Asia/Shanghai") >= 9 ? tier("peak", p * 2) : tier("off", p * 1)`,
					EnableGroup: []string{"default"},
				},
			},
			{
				name: "request body param probe",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `param("service_tier") == "flex" ? tier("flex", p * 1) : tier("std", p * 2)`,
					EnableGroup: []string{"default"},
				},
			},
			{
				name: "header probe",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `header("x-tier") == "fast" ? tier("fast", p * 2) : tier("std", p * 1)`,
					EnableGroup: []string{"default"},
				},
			},
			{
				name: "quantity threshold conditional",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `u("seconds") > 10 ? tier("long", u("seconds") * 0.2) : tier("short", u("seconds") * 0.1)`,
					EnableGroup: []string{"default"},
					BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
						"seconds": {Type: "number", Unit: "second"},
					},
				},
			},
			{
				name: "non-linear max floor",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `tier("base", max(u("seconds") * 0.1, 0.5))`,
					EnableGroup: []string{"default"},
					BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
						"seconds": {Type: "number", Unit: "second"},
					},
				},
			},
			{
				name: "non-linear ceil",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `tier("base", ceil(u("seconds")) * 0.1)`,
					EnableGroup: []string{"default"},
					BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
						"seconds": {Type: "number", Unit: "second"},
					},
				},
			},
			{
				name: "non-additive token max",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `tier("base", max(p * 1, c * 2))`,
					EnableGroup: []string{"default"},
				},
			},
			{
				name: "conflicting multi-plugin variants",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `tier("a", u("seconds") * 0.1)`,
					EnableGroup: []string{"default"},
					BillingPluginVariants: []PricingPluginVariant{
						{PluginKey: "p1", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: `tier("a", u("seconds") * 0.1)`},
						{PluginKey: "p2", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: `tier("b", u("seconds") * 0.2)`},
					},
				},
			},
			{
				name: "single-plugin override conflicting with top-level expression",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `tier("a", u("seconds") * 0.1)`,
					EnableGroup: []string{"default"},
					BillingPluginVariants: []PricingPluginVariant{
						{PluginKey: "p1", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: `tier("b", u("seconds") * 0.2)`},
					},
				},
			},
			{
				name: "single-plugin cleared expression alongside top-level expression",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `tier("a", u("seconds") * 0.1)`,
					EnableGroup: []string{"default"},
					BillingPluginVariants: []PricingPluginVariant{
						{PluginKey: "p1", BillingMode: billing_setting.BillingModeTieredExpr, BillingExpr: ""},
					},
				},
			},
			{
				name: "exceeds 64 tiers",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `u("mode") == "v0" ? tier("v0", u("seconds") * 0.2) : tier("rest", u("seconds") * 0.1)`,
					EnableGroup: []string{"default"},
					BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
						"mode":    {Enum: bigEnum},
						"seconds": {Type: "number", Unit: "second"},
					},
				},
			},
			{
				name: "undeclared usage dimension",
				pricing: Pricing{
					BillingMode: billing_setting.BillingModeTieredExpr,
					BillingExpr: `tier("base", u("unknown_dim") * 0.1)`,
					EnableGroup: []string{"default"},
					BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
						"seconds": {Type: "number", Unit: "second"},
					},
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				q := tc.pricing.BillingQuoteForGroups(map[string]float64{"default": 0.75, "auto": 1})
				require.NotNil(t, q)
				assert.Equal(t, BillingQuoteKindDynamic, q.Kind)
				assert.Len(t, q.Groups, 1)
				assert.Equal(t, 0.75, q.Groups["default"].Ratio)
				assert.Nil(t, q.Groups["default"].UnitUSD)
				assert.Nil(t, q.Groups["default"].Tiers)
				assert.Nil(t, q.Groups["default"].TokenRates)
			})
		}
	})

	t.Run("effective_video prunes per-group tiers and falls back on empty", func(t *testing.T) {
		p := Pricing{
			ModelName:   "wan-3.0",
			BillingMode: billing_setting.BillingModeTieredExpr,
			BillingExpr: `u("resolution") == "480P" ? tier("480p", u("seconds") * 0.044118) : u("resolution") == "1080P" ? tier("1080p", u("seconds") * 0.176471) : tier("720p", u("seconds") * 0.088235)`,
			EnableGroup: []string{"wan-3.0-720p", "wan-3.0-standard", "wan-3.0-empty-mismatch"},
			BillingUsageSchema: map[string]jsplugin.UsageFieldSchema{
				"seconds":    {Type: "number", Unit: "second"},
				"resolution": {Type: "string", Enum: []string{"480P", "720P", "1080P"}},
			},
			EffectiveVideo: &EffectiveVideo{
				Groups: map[string][]modelcontracts.Operation{
					"wan-3.0-720p": {{
						ID: "text_to_video",
						Parameters: []modelcontracts.Parameter{{
							Name: "resolution", Type: "enum", Enum: []any{"720P"}, Fixed: "720P",
						}},
					}},
					"wan-3.0-standard": {{
						ID: "text_to_video",
						Parameters: []modelcontracts.Parameter{{
							Name: "resolution", Type: "enum", Enum: []any{"480P", "720P", "1080P"},
						}},
					}},
					"wan-3.0-empty-mismatch": {{
						ID: "text_to_video",
						Parameters: []modelcontracts.Parameter{{
							Name: "resolution", Type: "enum", Enum: []any{"2K"}, Fixed: "2K",
						}},
					}},
				},
			},
		}
		q := p.BillingQuoteForGroups(map[string]float64{
			"wan-3.0-720p":           1,
			"wan-3.0-standard":       1,
			"wan-3.0-empty-mismatch": 1,
		})
		require.NotNil(t, q)
		require.Equal(t, BillingQuoteKindTiered, q.Kind)
		require.Len(t, q.Tiers, 3)

		group720 := q.Groups["wan-3.0-720p"]
		require.Len(t, group720.Tiers, 1)
		assert.Equal(t, "720P", group720.Tiers[0].When["resolution"])
		assert.Equal(t, 0.088235, group720.Tiers[0].UnitUSD)

		assert.Len(t, q.Groups["wan-3.0-standard"].Tiers, 3)
		assert.Len(t, q.Groups["wan-3.0-empty-mismatch"].Tiers, 3, "empty intersection safely falls back to all tiers")
	})

	t.Run("happywan projects uppercase resolution tiers and prunes with effective_video", func(t *testing.T) {
		schema, _, ok := billing_setting.LookupNativeTaskUsage("happywan")
		require.True(t, ok)
		p := Pricing{
			ModelName:          "happywan",
			BillingMode:        billing_setting.BillingModeTieredExpr,
			BillingExpr:        `u("resolution") == "480P" ? tier("480P", u("seconds") * 0.06) : u("resolution") == "720P" ? tier("720P", u("seconds") * 0.12) : tier("1080P", u("seconds") * 0.24)`,
			EnableGroup:        []string{"default", "happywan-720p"},
			BillingUsageSchema: schema,
			EffectiveVideo: &EffectiveVideo{
				Groups: map[string][]modelcontracts.Operation{
					"default": {{
						ID:         "text_to_video",
						Parameters: []modelcontracts.Parameter{{Name: "resolution", Type: "enum", Enum: []any{"480P", "720P", "1080P"}}},
					}},
					"happywan-720p": {{
						ID:         "text_to_video",
						Parameters: []modelcontracts.Parameter{{Name: "resolution", Type: "enum", Enum: []any{"720P"}, Fixed: "720P"}},
					}},
				},
			},
		}
		q := p.BillingQuoteForGroups(map[string]float64{"default": 1, "happywan-720p": 1})
		require.NotNil(t, q)
		require.Equal(t, BillingQuoteKindTiered, q.Kind)
		require.Len(t, q.Tiers, 3)
		require.Len(t, q.Groups["default"].Tiers, 3)
		require.Len(t, q.Groups["happywan-720p"].Tiers, 1)
		assert.Equal(t, "720P", q.Groups["happywan-720p"].Tiers[0].When["resolution"])
		assert.Equal(t, 0.12, q.Groups["happywan-720p"].Tiers[0].UnitUSD)
	})

	t.Run("happywan-task projects per-request unit tiers and prunes with effective_video", func(t *testing.T) {
		schema, _, ok := billing_setting.LookupNativeTaskUsage("happywan-task")
		require.True(t, ok)
		p := Pricing{
			ModelName:          "happywan-task",
			BillingMode:        billing_setting.BillingModeTieredExpr,
			BillingExpr:        `u("resolution") == "480P" ? tier("480P", u("units") * 0.915033) : u("resolution") == "720P" ? tier("720P", u("units") * 1.715686) : tier("1080P", u("units") * 2.859477)`,
			EnableGroup:        []string{"happywan-task-480p", "happywan-task-720p", "happywan-task-1080p"},
			BillingUsageSchema: schema,
			EffectiveVideo: &EffectiveVideo{
				Groups: map[string][]modelcontracts.Operation{
					"happywan-task-480p":  {{ID: "text_to_video", Parameters: []modelcontracts.Parameter{{Name: "resolution", Type: "enum", Enum: []any{"480P"}, Fixed: "480P"}}}},
					"happywan-task-720p":  {{ID: "text_to_video", Parameters: []modelcontracts.Parameter{{Name: "resolution", Type: "enum", Enum: []any{"720P"}, Fixed: "720P"}}}},
					"happywan-task-1080p": {{ID: "text_to_video", Parameters: []modelcontracts.Parameter{{Name: "resolution", Type: "enum", Enum: []any{"1080P"}, Fixed: "1080P"}}}},
				},
			},
		}
		q := p.BillingQuoteForGroups(map[string]float64{"happywan-task-480p": 1, "happywan-task-720p": 1, "happywan-task-1080p": 1})
		require.NotNil(t, q)
		require.Equal(t, BillingQuoteKindTiered, q.Kind)
		assert.Equal(t, "count", q.Unit)
		assert.Equal(t, "units", q.QuantityField)
		require.Len(t, q.Tiers, 3)
		for _, tc := range []struct {
			group, res string
			unitUSD    float64
		}{
			{"happywan-task-480p", "480P", 0.915033},
			{"happywan-task-720p", "720P", 1.715686},
			{"happywan-task-1080p", "1080P", 2.859477},
		} {
			groupTiers := q.Groups[tc.group].Tiers
			require.Len(t, groupTiers, 1)
			assert.Equal(t, tc.res, groupTiers[0].When["resolution"])
			assert.Equal(t, tc.unitUSD, groupTiers[0].UnitUSD)
		}
	})

	t.Run("nano-banana-3 filters route tiers per group", func(t *testing.T) {
		schema, _, ok := billing_setting.LookupNativeTaskUsage("nano-banana-3")
		require.True(t, ok)
		p := Pricing{
			ModelName:          "nano-banana-3",
			BillingMode:        billing_setting.BillingModeTieredExpr,
			BillingExpr:        `u("route") == "official" && u("resolution") == "8K" ? tier("official_8k", u("image_count") * 0.360) : u("route") == "official" && u("resolution") == "4K" ? tier("official_4k", u("image_count") * 0.130) : u("route") == "official" && u("resolution") == "2K" ? tier("official_2k", u("image_count") * 0.060) : u("route") == "official" && u("resolution") == "1K" ? tier("official_1k", u("image_count") * 0.042) : u("route") == "ext" && u("resolution") == "8K" ? tier("ext_8k", u("image_count") * 0.028) : u("route") == "ext" && u("resolution") == "4K" ? tier("ext_4k", u("image_count") * 0.025) : u("route") == "ext" && u("resolution") == "2K" ? tier("ext_2k", u("image_count") * 0.019) : tier("ext_1k", u("image_count") * 0.016)`,
			EnableGroup:        []string{"nano-banana-3-ext", "nano-banana-3-official"},
			BillingUsageSchema: schema,
			groupBillingDimensions: map[string]map[string]map[string]struct{}{
				"nano-banana-3-ext":      {"route": {"ext": {}}},
				"nano-banana-3-official": {"route": {"official": {}}},
			},
		}
		q := p.BillingQuoteForGroups(map[string]float64{"nano-banana-3-ext": 1, "nano-banana-3-official": 1})
		require.NotNil(t, q)
		require.Equal(t, BillingQuoteKindTiered, q.Kind)
		require.Len(t, q.Tiers, 8)

		extTiers := q.Groups["nano-banana-3-ext"].Tiers
		require.Len(t, extTiers, 4)
		for _, tier := range extTiers {
			assert.Equal(t, "ext", tier.When["route"])
		}
		assert.Equal(t, "ext_1k", extTiers[0].Tier)
		assert.Equal(t, 0.016, extTiers[0].UnitUSD)

		officialTiers := q.Groups["nano-banana-3-official"].Tiers
		require.Len(t, officialTiers, 4)
		for _, tier := range officialTiers {
			assert.Equal(t, "official", tier.When["route"])
		}
		assert.Equal(t, "official_8k", officialTiers[3].Tier)
		assert.Equal(t, 0.36, officialTiers[3].UnitUSD)

		// Dual-mode expression adding layer_decomposition stage-settled credits preserves
		// standard per-image tiered quotes while zimage-makeup remains dynamic.
		pDual := p
		pDual.BillingExpr = `u("mode") == "layer_decomposition" && u("stage") == "settled" ? tier("layer_decomp_settled", u("credits") * 1.5) : u("mode") == "layer_decomposition" && u("resolution") == "2K" ? tier("layer_decomp_2k_hold", u("image_count") * 0.50) : u("mode") == "layer_decomposition" ? tier("layer_decomp_1k_hold", u("image_count") * 0.35) : ` + p.BillingExpr
		qDual := pDual.BillingQuoteForGroups(map[string]float64{"nano-banana-3-ext": 1, "nano-banana-3-official": 1})
		require.NotNil(t, qDual)
		assert.Equal(t, BillingQuoteKindTiered, qDual.Kind)
		assert.Equal(t, "image", qDual.Unit)
		assert.Equal(t, "image_count", qDual.QuantityField)
		assert.Equal(t, []string{"resolution", "route"}, qDual.Dimensions)
		assert.Equal(t, q.Tiers, qDual.Tiers)
		assert.Equal(t, q.Groups["nano-banana-3-ext"].Tiers, qDual.Groups["nano-banana-3-ext"].Tiers)
		assert.Equal(t, q.Groups["nano-banana-3-official"].Tiers, qDual.Groups["nano-banana-3-official"].Tiers)

		// Dual-mode expression whose standard branch depends on credits must remain dynamic.
		pDualCredits := p
		pDualCredits.BillingExpr = `u("mode") == "layer_decomposition" && u("stage") == "settled" ? tier("layer_decomp_settled", u("credits") * 1.5) : u("mode") == "layer_decomposition" ? tier("layer_decomp_hold", u("image_count") * 0.35) : u("stage") == "settled" ? tier("std_settled", u("credits") * 1.2) : tier("std_est", u("image_count") * 0.02)`
		qDualCredits := pDualCredits.BillingQuoteForGroups(map[string]float64{"nano-banana-3-ext": 1, "nano-banana-3-official": 1})
		require.NotNil(t, qDualCredits)
		assert.Equal(t, BillingQuoteKindDynamic, qDualCredits.Kind)

		zSchema, _, zOK := billing_setting.LookupNativeTaskUsage("zimage-makeup")
		require.True(t, zOK)
		qZ := (Pricing{
			ModelName:          "zimage-makeup",
			BillingMode:        billing_setting.BillingModeTieredExpr,
			BillingExpr:        `u("stage") == "settled" ? u("credits") * 2 : u("units") * 0.05`,
			EnableGroup:        []string{"default"},
			BillingUsageSchema: zSchema,
		}).BillingQuoteForGroups(map[string]float64{"default": 1})
		require.NotNil(t, qZ)
		assert.Equal(t, BillingQuoteKindDynamic, qZ.Kind)

		// Seedance 2.6 Flash collapses input_media="none" + stage + credits into structured per-group quotes.
		s26fSchema, _, s26fOK := billing_setting.LookupNativeTaskUsage("seedance-2-6-flash")
		require.True(t, s26fOK)
		qS26F := (Pricing{
			ModelName:          "seedance-2-6-flash",
			BillingMode:        billing_setting.BillingModeTieredExpr,
			BillingExpr:        `u("input_media") == "with_input" ? (u("stage") == "settled" ? tier("video_ref_settled", u("credits") * 1.5) : (u("resolution") == "1080p" ? tier("1080p_ref_hold", 7.5 + u("seconds") * 0.4) : u("resolution") == "720p" ? tier("720p_ref_hold", 3.75 + u("seconds") * 0.2) : tier("480p_ref_hold", 2.0 + u("seconds") * 0.1))) : (u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.4) : u("resolution") == "720p" ? tier("720p", u("seconds") * 0.2) : tier("480p", u("seconds") * 0.1))`,
			EnableGroup:        []string{"default", "seedance-2-6-flash-480p", "seedance-2-6-flash-720p", "seedance-2-6-flash-1080p"},
			BillingUsageSchema: s26fSchema,
		}).BillingQuoteForGroups(map[string]float64{
			"default":                  1,
			"seedance-2-6-flash-480p":  0.36,
			"seedance-2-6-flash-720p":  0.33,
			"seedance-2-6-flash-1080p": 1,
		})
		require.NotNil(t, qS26F)
		assert.Equal(t, BillingQuoteKindTiered, qS26F.Kind)
		assert.Equal(t, "second", qS26F.Unit)
		assert.Equal(t, "seconds", qS26F.QuantityField)
		assert.Equal(t, []string{"resolution"}, qS26F.Dimensions)
		require.Len(t, qS26F.Tiers, 3)
		assert.Equal(t, "480p", qS26F.Tiers[0].Tier)
		assert.InDelta(t, 0.1, qS26F.Tiers[0].BaseUSD, 1e-9)
		assert.Equal(t, "720p", qS26F.Tiers[1].Tier)
		assert.InDelta(t, 0.2, qS26F.Tiers[1].BaseUSD, 1e-9)
		assert.Equal(t, "1080p", qS26F.Tiers[2].Tier)
		assert.InDelta(t, 0.4, qS26F.Tiers[2].BaseUSD, 1e-9)
		assert.InDelta(t, 0.036, qS26F.Groups["seedance-2-6-flash-480p"].Tiers[0].UnitUSD, 1e-9)
	})
}

func TestPricingLoadGroupDimensionsFromChannels(t *testing.T) {
	resetPricingEndpointTestTables(t)
	require.NoError(t, DB.Create(&Channel{
		Id: 941, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
		Group: "nano-banana-3-ext", Key: "k941", Name: "ch-ext",
		Models: "nano-banana-3", ModelMapping: common.GetPointer(`{"nano-banana-3":"nano-banana-3-ext"}`),
	}).Error)
	insertPricingEndpointAbilityWithGroup(t, 941, "nano-banana-3", "nano-banana-3-ext")

	require.NoError(t, DB.Create(&Channel{
		Id: 942, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled,
		Group: "nano-banana-3-official", Key: "k942", Name: "ch-off",
		Models: "nano-banana-3", ModelMapping: common.GetPointer(`{"nano-banana-3":"gemini-nano-banana-3"}`),
	}).Error)
	insertPricingEndpointAbilityWithGroup(t, 942, "nano-banana-3", "nano-banana-3-official")

	abilities, err := getAllEnableAbilityWithChannels(DB)
	require.NoError(t, err)
	dims, err := loadPricingGroupDimensions(DB, abilities, false)
	require.NoError(t, err)
	require.Contains(t, dims, "nano-banana-3")
	assert.Contains(t, dims["nano-banana-3"]["nano-banana-3-ext"]["route"], "ext")
	assert.NotContains(t, dims["nano-banana-3"]["nano-banana-3-ext"]["route"], "official")
	assert.Contains(t, dims["nano-banana-3"]["nano-banana-3-official"]["route"], "official")
	assert.NotContains(t, dims["nano-banana-3"]["nano-banana-3-official"]["route"], "ext")
}

func insertPricingEndpointAbilityWithGroup(t *testing.T, channelID int, modelName, groupName string) {
	t.Helper()
	require.NoError(t, DB.Create(&Ability{
		Group:     groupName,
		Model:     modelName,
		ChannelId: channelID,
		Enabled:   true,
	}).Error)
}
