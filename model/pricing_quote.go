package model

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/shopspring/decimal"
)

const (
	BillingQuoteKindFixed   = "fixed"
	BillingQuoteKindLinear  = "linear"
	BillingQuoteKindTiered  = "tiered"
	BillingQuoteKindToken   = "token"
	BillingQuoteKindDynamic = "dynamic"

	maxBillingQuoteTiers = 64
)

// BillingQuote publishes a read-only machine-readable quote derived solely from
// the configured billing expression, usage schema, and caller group ratios.
type BillingQuote struct {
	Kind          string                       `json:"kind"`
	Unit          string                       `json:"unit,omitempty"`
	QuantityField string                       `json:"quantity_field,omitempty"`
	BaseUSD       *float64                     `json:"base_usd,omitempty"`
	Dimensions    []string                     `json:"dimensions,omitempty"`
	Tiers         []BillingQuoteTier           `json:"tiers,omitempty"`
	TokenRates    *BillingQuoteTokenRates      `json:"token_rates,omitempty"`
	Groups        map[string]BillingQuoteGroup `json:"groups"`
}

// BillingQuoteTier describes one discrete dimension combination and its base USD unit price.
type BillingQuoteTier struct {
	Tier    string         `json:"tier,omitempty"`
	When    map[string]any `json:"when"`
	BaseUSD float64        `json:"base_usd"`
}

// BillingQuoteTokenRates holds base or group-scaled USD rates per 1M tokens.
type BillingQuoteTokenRates struct {
	InputUSDPer1M         *float64 `json:"input_usd_per_1m,omitempty"`
	OutputUSDPer1M        *float64 `json:"output_usd_per_1m,omitempty"`
	CacheReadUSDPer1M     *float64 `json:"cache_read_usd_per_1m,omitempty"`
	CacheCreationUSDPer1M *float64 `json:"cache_creation_usd_per_1m,omitempty"`
	CacheCreation1hPer1M  *float64 `json:"cache_creation_1h_usd_per_1m,omitempty"`
	ImageInputUSDPer1M    *float64 `json:"image_input_usd_per_1m,omitempty"`
	ImageCacheReadPer1M   *float64 `json:"image_cache_read_usd_per_1m,omitempty"`
	ImageOutputUSDPer1M   *float64 `json:"image_output_usd_per_1m,omitempty"`
	AudioInputUSDPer1M    *float64 `json:"audio_input_usd_per_1m,omitempty"`
	AudioOutputUSDPer1M   *float64 `json:"audio_output_usd_per_1m,omitempty"`
}

// BillingQuoteGroup holds caller-visible group ratios and pre-scaled USD rates.
type BillingQuoteGroup struct {
	Ratio      float64                 `json:"ratio"`
	UnitUSD    *float64                `json:"unit_usd,omitempty"`
	Tiers      []BillingQuoteGroupTier `json:"tiers,omitempty"`
	TokenRates *BillingQuoteTokenRates `json:"token_rates,omitempty"`
}

// BillingQuoteGroupTier pairs a tier selector with its group-scaled USD unit rate.
type BillingQuoteGroupTier struct {
	Tier    string         `json:"tier,omitempty"`
	When    map[string]any `json:"when"`
	UnitUSD float64        `json:"unit_usd"`
}

type tokenRateAxis struct {
	varName string
	assign  func(params *billingexpr.TokenParams, val float64)
	setRate func(rates *BillingQuoteTokenRates, rate *float64)
	getRate func(rates *BillingQuoteTokenRates) *float64
}

var tokenRateAxes = []tokenRateAxis{
	{
		varName: "p",
		assign:  func(p *billingexpr.TokenParams, v float64) { p.P = v },
		setRate: func(r *BillingQuoteTokenRates, v *float64) { r.InputUSDPer1M = v },
		getRate: func(r *BillingQuoteTokenRates) *float64 { return r.InputUSDPer1M },
	},
	{
		varName: "c",
		assign:  func(p *billingexpr.TokenParams, v float64) { p.C = v },
		setRate: func(r *BillingQuoteTokenRates, v *float64) { r.OutputUSDPer1M = v },
		getRate: func(r *BillingQuoteTokenRates) *float64 { return r.OutputUSDPer1M },
	},
	{
		varName: "cr",
		assign:  func(p *billingexpr.TokenParams, v float64) { p.CR = v },
		setRate: func(r *BillingQuoteTokenRates, v *float64) { r.CacheReadUSDPer1M = v },
		getRate: func(r *BillingQuoteTokenRates) *float64 { return r.CacheReadUSDPer1M },
	},
	{
		varName: "cc",
		assign:  func(p *billingexpr.TokenParams, v float64) { p.CC = v },
		setRate: func(r *BillingQuoteTokenRates, v *float64) { r.CacheCreationUSDPer1M = v },
		getRate: func(r *BillingQuoteTokenRates) *float64 { return r.CacheCreationUSDPer1M },
	},
	{
		varName: "cc1h",
		assign:  func(p *billingexpr.TokenParams, v float64) { p.CC1h = v },
		setRate: func(r *BillingQuoteTokenRates, v *float64) { r.CacheCreation1hPer1M = v },
		getRate: func(r *BillingQuoteTokenRates) *float64 { return r.CacheCreation1hPer1M },
	},
	{
		varName: "img",
		assign:  func(p *billingexpr.TokenParams, v float64) { p.Img = v },
		setRate: func(r *BillingQuoteTokenRates, v *float64) { r.ImageInputUSDPer1M = v },
		getRate: func(r *BillingQuoteTokenRates) *float64 { return r.ImageInputUSDPer1M },
	},
	{
		varName: "img_cr",
		assign:  func(p *billingexpr.TokenParams, v float64) { p.ImgCR = v },
		setRate: func(r *BillingQuoteTokenRates, v *float64) { r.ImageCacheReadPer1M = v },
		getRate: func(r *BillingQuoteTokenRates) *float64 { return r.ImageCacheReadPer1M },
	},
	{
		varName: "img_o",
		assign:  func(p *billingexpr.TokenParams, v float64) { p.ImgO = v },
		setRate: func(r *BillingQuoteTokenRates, v *float64) { r.ImageOutputUSDPer1M = v },
		getRate: func(r *BillingQuoteTokenRates) *float64 { return r.ImageOutputUSDPer1M },
	},
	{
		varName: "ai",
		assign:  func(p *billingexpr.TokenParams, v float64) { p.AI = v },
		setRate: func(r *BillingQuoteTokenRates, v *float64) { r.AudioInputUSDPer1M = v },
		getRate: func(r *BillingQuoteTokenRates) *float64 { return r.AudioInputUSDPer1M },
	},
	{
		varName: "ao",
		assign:  func(p *billingexpr.TokenParams, v float64) { p.AO = v },
		setRate: func(r *BillingQuoteTokenRates, v *float64) { r.AudioOutputUSDPer1M = v },
		getRate: func(r *BillingQuoteTokenRates) *float64 { return r.AudioOutputUSDPer1M },
	},
}

// BillingQuoteForGroups computes a read-only structured price projection scoped
// to the caller's visible groups and ratios. Never consults model contracts.
func (p Pricing) BillingQuoteForGroups(groupRatios map[string]float64) *BillingQuote {
	trimmedExpr := strings.TrimSpace(p.BillingExpr)
	hasTopTiered := p.BillingMode == billing_setting.BillingModeTieredExpr && trimmedExpr != ""
	hasVariantTiered := slices.ContainsFunc(p.BillingPluginVariants, func(variant PricingPluginVariant) bool {
		return variant.BillingMode == billing_setting.BillingModeTieredExpr && strings.TrimSpace(variant.BillingExpr) != ""
	})
	if !hasTopTiered && !hasVariantTiered {
		return nil
	}

	visible := visibleQuoteGroups(p.EnableGroup, groupRatios)
	if !hasTopTiered || hasConflictingPluginVariants(trimmedExpr, p.BillingPluginVariants) {
		return dynamicBillingQuote(visible)
	}

	features, err := billingexpr.InspectExpr(p.BillingExpr)
	if err != nil {
		return dynamicBillingQuote(visible)
	}

	switch {
	case features.FixedPricing:
		return deriveFixedOrImageLinearQuote(p.BillingExpr, features, visible)
	case features.UsesTokenVars:
		return deriveTokenQuote(p.BillingExpr, features, visible)
	case len(features.UsedUsageKeys) > 0:
		return p.deriveTaskUsageQuote(features, visible)
	default:
		return dynamicBillingQuote(visible)
	}
}

// ResolveModelBillingQuoteForGroup computes a read-only structured quote for
// a single (modelName, group) pair directly from billing settings and task
// plugin metadata, allowing workbench endpoints to quote models hidden from the
// public pricing catalog. Returns nil when unpriced, unauthorized, or dynamic.
func ResolveModelBillingQuoteForGroup(modelName, group string, groupRatios map[string]float64) *BillingQuote {
	if modelName == "" || group == "" {
		return nil
	}
	ratio, ok := groupRatios[group]
	if !ok || !quoteFiniteNonNeg(ratio) {
		return nil
	}
	pricing := Pricing{
		ModelName:   modelName,
		EnableGroup: []string{group},
	}
	if !populatePricingBillingMetadata(&pricing, modelName, jsplugin.DefaultRegistry.Generation(), true) {
		return nil
	}
	if billing_setting.HasGroupRouteDimension(modelName) && DB != nil {
		for _, row := range GetPricing() {
			if row.ModelName == modelName && len(row.groupBillingDimensions[group]) > 0 {
				pricing.groupBillingDimensions = row.groupBillingDimensions
				break
			}
		}
		if len(pricing.groupBillingDimensions[group]) == 0 {
			if abilities, err := getAllEnableAbilityWithChannels(DB); err == nil {
				var matched []AbilityWithChannel
				for _, a := range abilities {
					if a.Model == modelName && a.Group == group {
						matched = append(matched, a)
					}
				}
				if len(matched) > 0 {
					if dims, err := loadPricingGroupDimensions(DB, matched, common.MemoryCacheEnabled); err == nil {
						pricing.groupBillingDimensions = dims[modelName]
					}
				}
			}
		}
	}
	quote := pricing.BillingQuoteForGroups(map[string]float64{group: ratio})
	if quote == nil || quote.Kind == BillingQuoteKindDynamic {
		return nil
	}
	return quote
}

func visibleQuoteGroups(enableGroups []string, groupRatios map[string]float64) map[string]float64 {
	visible := make(map[string]float64)
	if slices.Contains(enableGroups, "all") {
		for group, ratio := range groupRatios {
			if group != "" && group != "auto" && quoteFiniteNonNeg(ratio) {
				visible[group] = ratio
			}
		}
		return visible
	}
	for _, group := range enableGroups {
		if group == "" || group == "auto" {
			continue
		}
		if ratio, ok := groupRatios[group]; ok && quoteFiniteNonNeg(ratio) {
			visible[group] = ratio
		}
	}
	return visible
}

func hasConflictingPluginVariants(trimmedTopExpr string, variants []PricingPluginVariant) bool {
	if len(variants) == 0 {
		return false
	}
	return slices.ContainsFunc(variants, func(variant PricingPluginVariant) bool {
		return variant.BillingMode != billing_setting.BillingModeTieredExpr ||
			strings.TrimSpace(variant.BillingExpr) != trimmedTopExpr
	})
}

func quoteFiniteNonNeg(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

func quoteApproxEqual(a, b float64) bool {
	if !quoteFiniteNonNeg(a) || !quoteFiniteNonNeg(b) {
		return false
	}
	return math.Abs(a-b) <= 1e-9*max(1.0, math.Abs(a), math.Abs(b))
}

func multiplyQuoteUSD(base, ratio float64) float64 {
	return decimal.NewFromFloat(base).Mul(decimal.NewFromFloat(ratio)).InexactFloat64()
}

func hasNonLinearMath(usedVars map[string]bool) bool {
	for _, fn := range []string{"max", "min", "abs", "ceil", "floor"} {
		if usedVars[fn] {
			return true
		}
	}
	return false
}

func dynamicBillingQuote(visible map[string]float64) *BillingQuote {
	groups := make(map[string]BillingQuoteGroup, len(visible))
	for group, ratio := range visible {
		groups[group] = BillingQuoteGroup{Ratio: ratio}
	}
	return &BillingQuote{
		Kind:   BillingQuoteKindDynamic,
		Groups: groups,
	}
}

func buildScalarQuote(kind, unit, qtyField string, baseUSD float64, visible map[string]float64) *BillingQuote {
	groups := make(map[string]BillingQuoteGroup, len(visible))
	for group, ratio := range visible {
		groups[group] = BillingQuoteGroup{
			Ratio:   ratio,
			UnitUSD: common.GetPointer(multiplyQuoteUSD(baseUSD, ratio)),
		}
	}
	return &BillingQuote{
		Kind:          kind,
		Unit:          unit,
		QuantityField: qtyField,
		BaseUSD:       common.GetPointer(baseUSD),
		Groups:        groups,
	}
}

func buildTokenQuote(qtyField string, baseRates *BillingQuoteTokenRates, visible map[string]float64) *BillingQuote {
	groups := make(map[string]BillingQuoteGroup, len(visible))
	for group, ratio := range visible {
		scaled := &BillingQuoteTokenRates{}
		for _, axis := range tokenRateAxes {
			if base := axis.getRate(baseRates); base != nil {
				axis.setRate(scaled, common.GetPointer(multiplyQuoteUSD(*base, ratio)))
			}
		}
		groups[group] = BillingQuoteGroup{
			Ratio:      ratio,
			TokenRates: scaled,
		}
	}
	return &BillingQuote{
		Kind:          BillingQuoteKindToken,
		Unit:          "1m_tokens",
		QuantityField: qtyField,
		TokenRates:    baseRates,
		Groups:        groups,
	}
}

func deriveFixedOrImageLinearQuote(exprStr string, features billingexpr.ExprFeatures, visible map[string]float64) *BillingQuote {
	if features.HasConditionals || features.UsesRequestProbes || features.UsesTokenVars ||
		len(features.UsedUsageKeys) > 0 || features.HasDynamicUsageKey || hasNonLinearMath(features.UsedVars) {
		return dynamicBillingQuote(visible)
	}
	if !features.UsedVars["image_count"] {
		out, trace, err := billingexpr.RunExprWithRequest(exprStr, billingexpr.TokenParams{}, billingexpr.RequestInput{})
		if err != nil || trace.BillingUnit != billingexpr.BillingUnitRequest || trace.FixedPrice == nil ||
			!quoteApproxEqual(out, (*trace.FixedPrice)*1_000_000) {
			return dynamicBillingQuote(visible)
		}
		return buildScalarQuote(BillingQuoteKindFixed, "request", "", *trace.FixedPrice, visible)
	}
	n1, n2 := 1, 2
	out1, trace1, err1 := billingexpr.RunExprWithRequest(exprStr, billingexpr.TokenParams{}, billingexpr.RequestInput{ImageCount: &n1})
	out2, trace2, err2 := billingexpr.RunExprWithRequest(exprStr, billingexpr.TokenParams{}, billingexpr.RequestInput{ImageCount: &n2})
	if err1 != nil || err2 != nil || trace1.BillingUnit != billingexpr.BillingUnitRequest || trace2.BillingUnit != billingexpr.BillingUnitRequest ||
		trace1.FixedPrice == nil || trace2.FixedPrice == nil ||
		!quoteApproxEqual(*trace1.FixedPrice, *trace2.FixedPrice) ||
		!quoteApproxEqual(out1, (*trace1.FixedPrice)*1_000_000) ||
		!quoteApproxEqual(out2, out1*2) {
		return dynamicBillingQuote(visible)
	}
	return buildScalarQuote(BillingQuoteKindLinear, "image", "image_count", *trace1.FixedPrice, visible)
}

func deriveTokenQuote(exprStr string, features billingexpr.ExprFeatures, visible map[string]float64) *BillingQuote {
	if features.UsesRequestProbes || features.HasConditionals || len(features.UsedUsageKeys) > 0 ||
		features.HasDynamicUsageKey || features.UsedVars["image_count"] || features.UsedVars["len"] ||
		hasNonLinearMath(features.UsedVars) {
		return dynamicBillingQuote(visible)
	}
	out0, tr0, err0 := billingexpr.RunExpr(exprStr, billingexpr.TokenParams{})
	if err0 != nil || tr0.BillingUnit == billingexpr.BillingUnitRequest || !quoteApproxEqual(out0, 0) {
		return dynamicBillingQuote(visible)
	}

	baseRates := &BillingQuoteTokenRates{}
	combined := billingexpr.TokenParams{}
	sumRates := 0.0
	anySet := false
	for _, axis := range tokenRateAxes {
		if !features.UsedVars[axis.varName] {
			continue
		}
		anySet = true
		var p1, p2 billingexpr.TokenParams
		axis.assign(&p1, 1)
		axis.assign(&p2, 2)
		r1, tr1, err1 := billingexpr.RunExpr(exprStr, p1)
		r2, tr2, err2 := billingexpr.RunExpr(exprStr, p2)
		if err1 != nil || err2 != nil || tr1.BillingUnit == billingexpr.BillingUnitRequest || tr2.BillingUnit == billingexpr.BillingUnitRequest ||
			!quoteApproxEqual(r2, r1*2) {
			return dynamicBillingQuote(visible)
		}
		axis.assign(&combined, 1)
		axis.setRate(baseRates, common.GetPointer(r1))
		sumRates += r1
	}
	if !anySet {
		return dynamicBillingQuote(visible)
	}
	combinedOut, combinedTrace, err := billingexpr.RunExpr(exprStr, combined)
	if err != nil || combinedTrace.BillingUnit == billingexpr.BillingUnitRequest || !quoteApproxEqual(combinedOut, sumRates) {
		return dynamicBillingQuote(visible)
	}
	return buildTokenQuote("", baseRates, visible)
}

func (p Pricing) deriveTaskUsageQuote(features billingexpr.ExprFeatures, visible map[string]float64) *BillingQuote {
	if features.UsesRequestProbes || features.HasDynamicUsageKey || features.UsedVars["image_count"] || hasNonLinearMath(features.UsedVars) {
		return dynamicBillingQuote(visible)
	}

	qtyKey, unit, dimValues, fixedDims, ok := p.resolveTaskQuoteSchema(features)
	if !ok {
		return dynamicBillingQuote(visible)
	}

	if len(dimValues) == 0 {
		if features.HasConditionals {
			return dynamicBillingQuote(visible)
		}
		if qtyKey == "input_tokens" && unit == "token" {
			_, rate, probeOK := probeTaskUsageRate(p.BillingExpr, fixedDims, qtyKey, 1_000_000)
			if !probeOK {
				return dynamicBillingQuote(visible)
			}
			return buildTokenQuote(qtyKey, &BillingQuoteTokenRates{
				InputUSDPer1M: common.GetPointer(rate),
			}, visible)
		}
		_, rate, probeOK := probeTaskUsageRate(p.BillingExpr, fixedDims, qtyKey, 1)
		if !probeOK {
			return dynamicBillingQuote(visible)
		}
		return buildScalarQuote(BillingQuoteKindLinear, unit, qtyKey, rate, visible)
	}

	dimKeys := make([]string, 0, len(dimValues))
	for key := range dimValues {
		dimKeys = append(dimKeys, key)
	}
	slices.Sort(dimKeys)

	combinations, ok := buildDimensionCombinations(dimKeys, dimValues, maxBillingQuoteTiers)
	if !ok {
		return dynamicBillingQuote(visible)
	}

	tiers := make([]BillingQuoteTier, 0, len(combinations))
	for _, when := range combinations {
		probeDims := when
		if len(fixedDims) > 0 {
			probeDims = make(map[string]any, len(fixedDims)+len(when))
			maps.Copy(probeDims, fixedDims)
			maps.Copy(probeDims, when)
		}
		matchedTier, rate, probeOK := probeTaskUsageRate(p.BillingExpr, probeDims, qtyKey, 1)
		if !probeOK {
			return dynamicBillingQuote(visible)
		}
		if fixedDims["mode"] == "standard" || fixedDims["input_media"] == "none" {
			settledDims := make(map[string]any, len(probeDims))
			maps.Copy(settledDims, probeDims)
			settledDims["stage"] = "settled"
			settledDims["credits"] = float64(1)
			settledTier, settledRate, settledOK := probeTaskUsageRate(p.BillingExpr, settledDims, qtyKey, 1)
			if !settledOK || settledTier != matchedTier || !quoteApproxEqual(settledRate, rate) {
				return dynamicBillingQuote(visible)
			}
		}
		tiers = append(tiers, BillingQuoteTier{
			Tier:    matchedTier,
			When:    when,
			BaseUSD: rate,
		})
	}

	allowedByGroup := make(map[string]map[string]map[string]struct{}, len(visible))
	for group := range visible {
		var variants []modelcontracts.Operation
		if p.EffectiveVideo != nil {
			variants = p.EffectiveVideo.Groups[group]
		} else if p.EffectiveImage != nil {
			variants = p.EffectiveImage.Groups[group]
		}
		allowed := effectiveOperationsAllowedDimensionValues(variants, dimKeys)
		if groupDims := p.groupBillingDimensions[group]; len(groupDims) > 0 {
			if allowed == nil {
				allowed = make(map[string]map[string]struct{}, len(dimKeys))
			}
			for _, dimKey := range dimKeys {
				if values := groupDims[dimKey]; len(values) > 0 {
					merged := make(map[string]struct{}, len(values))
					for value := range values {
						merged[strings.ToLower(strings.TrimSpace(value))] = struct{}{}
					}
					allowed[dimKey] = merged
				}
			}
		}
		if len(allowed) > 0 {
			allowedByGroup[group] = allowed
		}
	}

	groups := make(map[string]BillingQuoteGroup, len(visible))
	for group, ratio := range visible {
		allowed := allowedByGroup[group]
		groupTiers := make([]BillingQuoteGroupTier, 0, len(tiers))
		for _, tier := range tiers {
			if !tierMatchesDimensionValues(tier.When, allowed) {
				continue
			}
			groupTiers = append(groupTiers, BillingQuoteGroupTier{
				Tier:    tier.Tier,
				When:    maps.Clone(tier.When),
				UnitUSD: multiplyQuoteUSD(tier.BaseUSD, ratio),
			})
		}
		if len(groupTiers) == 0 && len(allowed) > 0 {
			for _, tier := range tiers {
				groupTiers = append(groupTiers, BillingQuoteGroupTier{
					Tier:    tier.Tier,
					When:    maps.Clone(tier.When),
					UnitUSD: multiplyQuoteUSD(tier.BaseUSD, ratio),
				})
			}
		}
		groups[group] = BillingQuoteGroup{
			Ratio: ratio,
			Tiers: groupTiers,
		}
	}

	return &BillingQuote{
		Kind:          BillingQuoteKindTiered,
		Unit:          unit,
		QuantityField: qtyKey,
		Dimensions:    dimKeys,
		Tiers:         tiers,
		Groups:        groups,
	}
}

func effectiveOperationsAllowedDimensionValues(variants []modelcontracts.Operation, dimKeys []string) map[string]map[string]struct{} {
	if len(variants) == 0 || len(dimKeys) == 0 {
		return nil
	}
	allowedByDim := make(map[string]map[string]struct{})
	for _, dimKey := range dimKeys {
		values := make(map[string]struct{})
		allConstrained := true
		for _, variant := range variants {
			paramIndex := slices.IndexFunc(variant.Parameters, func(param modelcontracts.Parameter) bool {
				return param.Name == dimKey
			})
			if paramIndex < 0 {
				allConstrained = false
				break
			}
			param := variant.Parameters[paramIndex]
			if param.Fixed != nil {
				values[strings.ToLower(strings.TrimSpace(fmt.Sprint(param.Fixed)))] = struct{}{}
				continue
			}
			if len(param.Enum) == 0 {
				allConstrained = false
				break
			}
			for _, choice := range param.Enum {
				values[strings.ToLower(strings.TrimSpace(fmt.Sprint(choice)))] = struct{}{}
			}
		}
		if allConstrained && len(values) > 0 {
			allowedByDim[dimKey] = values
		}
	}
	return allowedByDim
}

func tierMatchesDimensionValues(when map[string]any, allowed map[string]map[string]struct{}) bool {
	if len(allowed) == 0 {
		return true
	}
	for dimKey, validSet := range allowed {
		val, present := when[dimKey]
		if !present {
			return false
		}
		if _, ok := validSet[strings.ToLower(strings.TrimSpace(fmt.Sprint(val)))]; !ok {
			return false
		}
	}
	return true
}

func (p Pricing) resolveTaskQuoteSchema(features billingexpr.ExprFeatures) (qtyKey, unit string, dimValues map[string][]any, fixedDims map[string]any, ok bool) {
	if len(p.BillingUsageSchema) == 0 {
		if len(features.UsedUsageKeys) != 1 || features.HasConditionals {
			return "", "", nil, nil, false
		}
		for key := range features.UsedUsageKeys {
			qtyKey = key
		}
		switch qtyKey {
		case "seconds":
			return qtyKey, "second", nil, nil, true
		case "image_count":
			return qtyKey, "image", nil, nil, true
		case "units":
			return qtyKey, "count", nil, nil, true
		default:
			return "", "", nil, nil, false
		}
	}

	dimValues = make(map[string][]any)
	var qtyKeys []string
	for key := range features.UsedUsageKeys {
		field, exists := p.BillingUsageSchema[key]
		if !exists {
			return "", "", nil, nil, false
		}
		switch {
		case len(field.Enum) > 0:
			seen := make(map[string]struct{}, len(field.Enum))
			values := make([]any, 0, len(field.Enum))
			for _, item := range field.Enum {
				if _, dup := seen[item]; dup {
					return "", "", nil, nil, false
				}
				seen[item] = struct{}{}
				values = append(values, item)
			}
			dimValues[key] = values
		case strings.EqualFold(field.Type, "boolean"):
			dimValues[key] = []any{false, true}
		case strings.EqualFold(field.Type, "number") || strings.EqualFold(field.Type, "integer"):
			qtyKeys = append(qtyKeys, key)
		default:
			return "", "", nil, nil, false
		}
	}
	_, hasModeDim := dimValues["mode"]
	_, hasInputMediaDim := dimValues["input_media"]
	_, hasStageDim := dimValues["stage"]
	if len(qtyKeys) == 2 &&
		hasStageDim &&
		slices.Contains(qtyKeys, "credits") &&
		p.BillingUsageSchema["credits"].Unit == "credit" &&
		slices.Contains(p.BillingUsageSchema["stage"].Enum, "estimate") &&
		slices.Contains(p.BillingUsageSchema["stage"].Enum, "settled") {
		primary := qtyKeys[0]
		if primary == "credits" {
			primary = qtyKeys[1]
		}
		if hasModeDim && slices.Contains(p.BillingUsageSchema["mode"].Enum, "standard") {
			qtyKeys = []string{primary}
			fixedDims = map[string]any{
				"mode":    "standard",
				"stage":   "estimate",
				"credits": float64(0),
			}
			delete(dimValues, "mode")
			delete(dimValues, "stage")
		} else if hasInputMediaDim && slices.Contains(p.BillingUsageSchema["input_media"].Enum, "none") {
			qtyKeys = []string{primary}
			fixedDims = map[string]any{
				"input_media": "none",
				"stage":       "estimate",
				"credits":     float64(0),
			}
			delete(dimValues, "input_media")
			delete(dimValues, "stage")
		}
	}
	if len(qtyKeys) != 1 {
		return "", "", nil, nil, false
	}
	qtyKey = qtyKeys[0]
	if features.ConditionalUsageKeys[qtyKey] {
		return "", "", nil, nil, false
	}
	unit = p.BillingUsageSchema[qtyKey].Unit
	if qtyKey == "image_count" && (unit == "" || unit == "count") {
		unit = "image"
	} else if unit == "" {
		unit = qtyKey
	}
	return qtyKey, unit, dimValues, fixedDims, true
}

func buildDimensionCombinations(dimKeys []string, dimValues map[string][]any, limit int) ([]map[string]any, bool) {
	total := 1
	for _, key := range dimKeys {
		n := len(dimValues[key])
		if n == 0 || total > limit/n {
			return nil, false
		}
		total *= n
	}
	combinations := make([]map[string]any, 0, total)
	indices := make([]int, len(dimKeys))
	for {
		when := make(map[string]any, len(dimKeys))
		for i, key := range dimKeys {
			when[key] = dimValues[key][indices[i]]
		}
		combinations = append(combinations, when)
		pos := len(dimKeys) - 1
		for pos >= 0 {
			indices[pos]++
			if indices[pos] < len(dimValues[dimKeys[pos]]) {
				break
			}
			indices[pos] = 0
			pos--
		}
		if pos < 0 {
			break
		}
	}
	return combinations, true
}

func probeTaskUsageRate(exprStr string, dimensions map[string]any, qtyKey string, scale float64) (matchedTier string, rate float64, ok bool) {
	runAt := func(qty float64) (float64, billingexpr.TraceResult, error) {
		usage := make(map[string]any, len(dimensions)+1)
		maps.Copy(usage, dimensions)
		usage[qtyKey] = qty
		return billingexpr.RunExprWithRequest(exprStr, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: usage})
	}
	out0, tr0, err0 := runAt(0)
	out1, tr1, err1 := runAt(scale)
	out2, tr2, err2 := runAt(2 * scale)
	out5, tr5, err5 := runAt(5 * scale)
	if err0 != nil || err1 != nil || err2 != nil || err5 != nil ||
		tr0.BillingUnit == billingexpr.BillingUnitRequest ||
		tr1.BillingUnit == billingexpr.BillingUnitRequest ||
		tr2.BillingUnit == billingexpr.BillingUnitRequest ||
		tr5.BillingUnit == billingexpr.BillingUnitRequest ||
		tr1.MatchedTier != tr2.MatchedTier ||
		tr1.MatchedTier != tr5.MatchedTier ||
		!quoteApproxEqual(out0, 0) ||
		!quoteFiniteNonNeg(out1) ||
		!quoteApproxEqual(out2, out1*2) ||
		!quoteApproxEqual(out5, out1*5) {
		return "", 0, false
	}
	return tr1.MatchedTier, out1, true
}
