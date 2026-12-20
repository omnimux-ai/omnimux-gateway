package helper

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	hostreasoning "github.com/QuantumNous/new-api/setting/reasoning"
	hosttypes "github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

// ModelPriceNotConfiguredError builds a localized error when a model has no
// active billing expression configured.
func ModelPriceNotConfiguredError(c *gin.Context, modelName string, userId int) error {
	return modelPriceNotConfiguredError(c, modelName, userId)
}

func modelPriceNotConfiguredError(c *gin.Context, modelName string, userId int) error {
	_ = i18n.Init()
	key := i18n.MsgRelayModelPriceNotConfigured
	if model.IsAdmin(userId) {
		key = i18n.MsgRelayModelPriceNotConfiguredAdmin
	}
	var langCtx *gin.Context
	if c != nil && c.Request != nil {
		langCtx = c
	}
	return errors.New(i18n.T(langCtx, key, map[string]any{"Model": modelName}))
}

// HandleGroupRatio checks for "auto_group" in the context and updates the group ratio and relayInfo.UsingGroup if present
func HandleGroupRatio(ctx *gin.Context, relayInfo *relaycommon.RelayInfo) hosttypes.GroupRatioInfo {
	groupRatioInfo := hosttypes.GroupRatioInfo{
		GroupRatio:        1.0, // default ratio
		GroupSpecialRatio: -1,
	}

	// check auto group
	autoGroup, exists := ctx.Get("auto_group")
	if exists {
		logger.LogDebug(ctx, "final group: %s", autoGroup)
		relayInfo.UsingGroup = autoGroup.(string)
	}

	// Internal billing group override decouples pricing tier from channel routing
	// (e.g. synthesized 1080p routes Stage 1 via 720p while pricing under 1080p).
	ratioGroup := relayInfo.UsingGroup
	if override := strings.TrimSpace(common.GetContextKeyString(ctx, constant.ContextKeyBillingGroupOverride)); override != "" {
		ratioGroup = override
	}

	// check user group special ratio
	userGroupRatio, ok := ratio_setting.GetGroupGroupRatio(relayInfo.UserGroup, ratioGroup)
	if ok {
		// user group special ratio
		groupRatioInfo.GroupSpecialRatio = userGroupRatio
		groupRatioInfo.GroupRatio = userGroupRatio
		groupRatioInfo.HasSpecialRatio = true
	} else {
		// normal group ratio
		groupRatioInfo.GroupRatio = ratio_setting.GetGroupRatio(ratioGroup)
	}

	return groupRatioInfo
}

func resolveTieredExprModel(billingModelName string) (string, bool) {
	if billing_setting.GetBillingMode(billingModelName) == billing_setting.BillingModeTieredExpr {
		return billingModelName, true
	}
	if formatted := ratio_setting.FormatMatchingModelName(billingModelName); formatted != billingModelName &&
		billing_setting.GetBillingMode(formatted) == billing_setting.BillingModeTieredExpr {
		return formatted, true
	}
	return "", false
}

func ModelPriceHelper(c *gin.Context, info *relaycommon.RelayInfo, promptTokens int, meta *types.TokenCountMeta) (hosttypes.PriceData, error) {
	if info != nil {
		if matched := resolveBillingModelName(info.GetOriginModelName()); matched != "" && matched != info.OriginModelName {
			info.BillingModelName = matched
		}
	}
	billingModelName := info.GetBillingModelName()
	groupRatioInfo := HandleGroupRatio(c, info)

	if exprModel, ok := resolveTieredExprModel(billingModelName); ok {
		return modelPriceHelperTiered(c, info, billingModelName, exprModel, promptTokens, groupRatioInfo)
	}

	var userId int
	if info != nil {
		userId = info.UserId
	}
	return hosttypes.PriceData{}, modelPriceNotConfiguredError(c, billingModelName, userId)
}

// ModelPriceHelperPerCall prices non-token per-call requests strictly through
// tiered billing expressions without falling back to legacy ModelPrice/ModelRatio.
func ModelPriceHelperPerCall(c *gin.Context, info *relaycommon.RelayInfo) (hosttypes.PriceData, error) {
	if info != nil {
		if matched := resolveBillingModelName(info.GetOriginModelName()); matched != "" && matched != info.OriginModelName {
			info.BillingModelName = matched
		}
	}
	billingModelName := info.GetBillingModelName()
	groupRatioInfo := HandleGroupRatio(c, info)

	var userId int
	if info != nil {
		userId = info.UserId
	}
	exprModel, ok := resolveTieredExprModel(billingModelName)
	if !ok {
		return hosttypes.PriceData{}, modelPriceNotConfiguredError(c, billingModelName, userId)
	}
	exprStr, ok := billing_setting.GetBillingExpr(exprModel)
	if !ok || strings.TrimSpace(exprStr) == "" {
		return hosttypes.PriceData{}, modelPriceNotConfiguredError(c, billingModelName, userId)
	}
	if billingexpr.UsesTokenVars(exprStr) {
		return hosttypes.PriceData{}, fmt.Errorf("token pricing variables are not supported for per-call model %s", billingModelName)
	}
	priceData, err := modelPriceHelperTiered(c, info, billingModelName, exprModel, 0, groupRatioInfo)
	if err != nil {
		return hosttypes.PriceData{}, err
	}
	priceData.Quota = priceData.QuotaToPreConsume
	if info != nil {
		info.PriceData = priceData
	}
	return priceData, nil
}

func hasPluginBillingExprForModel(modelName string) bool {
	for key, expr := range billing_setting.GetPluginBillingExprCopy() {
		if _, model, ok := billing_setting.SplitPluginBillingExprKey(key); ok && model == modelName && strings.TrimSpace(expr) != "" {
			return true
		}
	}
	return false
}

func HasModelBillingConfig(modelName string) bool {
	if billing_setting.GetBillingMode(modelName) == billing_setting.BillingModeTieredExpr {
		expr, ok := billing_setting.GetBillingExpr(modelName)
		if ok && strings.TrimSpace(expr) != "" {
			return true
		}
	}
	return hasPluginBillingExprForModel(modelName)
}

// HasPriceOrRatioEntry reports whether name has a configured tiered_expr
// billing entry after wildcard normalization.
func HasPriceOrRatioEntry(name string) bool {
	if billing_setting.GetBillingMode(name) == billing_setting.BillingModeTieredExpr || hasPluginBillingExprForModel(name) {
		return true
	}
	formatted := ratio_setting.FormatMatchingModelName(name)
	return billing_setting.GetBillingMode(formatted) == billing_setting.BillingModeTieredExpr || hasPluginBillingExprForModel(formatted)
}

func resolveBillingModelName(origin string) string {
	var candidates []string
	if !reasoning.ParseModelModifiers(origin).HasModifiers() {
		candidates = append(candidates, origin)
	}
	candidates = append(candidates, hostreasoning.CanonicalBillingModelNames(origin)...)
	base := hostreasoning.BaseModelName(origin)
	candidates = append(candidates, base)

	seen := make(map[string]struct{}, len(candidates))
	matched := ""
	for _, name := range candidates {
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		if HasPriceOrRatioEntry(name) {
			matched = name
			break
		}
	}
	if matched == "" {
		matched = base
	}
	return matched
}

func modelPriceHelperTiered(c *gin.Context, info *relaycommon.RelayInfo, billingModelName, exprModelName string, promptTokens int, groupRatioInfo hosttypes.GroupRatioInfo) (hosttypes.PriceData, error) {
	exprStr, ok := billing_setting.GetBillingExpr(exprModelName)
	if !ok {
		return hosttypes.PriceData{}, fmt.Errorf("model %s is configured as tiered_expr but has no billing expression", billingModelName)
	}
	exprHash := billingexpr.ExprHashString(exprStr)
	if info.RelayFormat == types.RelayFormatOpenAIRealtime && billingexpr.UsesFixedPricingByHash(exprStr, exprHash) {
		return hosttypes.PriceData{}, fmt.Errorf("fixed pricing is not supported for Realtime requests")
	}

	preConsumeMultiplier, err := operation_setting.InputPreConsumeMultiplier()
	if err != nil {
		return hosttypes.PriceData{}, err
	}

	requestInput, err := ResolveIncomingBillingExprRequestInput(c, info)
	if err != nil {
		return hosttypes.PriceData{}, err
	}
	if billingexpr.UsedVarsByHash(exprStr, exprHash)["image_count"] {
		requestInput, err = ResolveImageBillingRequestInput(c, info, requestInput)
		if err != nil {
			return hosttypes.PriceData{}, err
		}
	}

	rawCost, trace, err := billingexpr.RunExprByHashWithRequest(exprStr, exprHash, billingexpr.TokenParams{
		P:   float64(promptTokens),
		C:   0,
		Len: float64(promptTokens),
	}, requestInput)
	if err != nil {
		return hosttypes.PriceData{}, fmt.Errorf("model %s tiered expr run failed: %w", billingModelName, err)
	}

	// Expression coefficients are $/1M tokens prices; convert to quota the same way per-call billing does.
	quotaBeforeGroup := rawCost / 1_000_000 * common.QuotaPerUnit
	// Scale the reservation, preserving the expression's context-length tier
	// and leaving actual settlement and fixed request prices unchanged.
	if trace.BillingUnit != billingexpr.BillingUnitRequest {
		quotaBeforeGroup *= preConsumeMultiplier
	}
	preConsumedQuota, err := billingexpr.QuotaRoundStrict(quotaBeforeGroup * groupRatioInfo.GroupRatio)
	if err != nil {
		return hosttypes.PriceData{}, err
	}

	freeModel := false
	if !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
		if groupRatioInfo.GroupRatio == 0 {
			preConsumedQuota = 0
			freeModel = true
		}
	}

	snapshot := &billingexpr.BillingSnapshot{
		EstimatedImageCount:       trace.ImageCount,
		BillingMode:               billing_setting.BillingModeTieredExpr,
		ModelName:                 billingModelName,
		ExprString:                exprStr,
		ExprHash:                  exprHash,
		GroupRatio:                groupRatioInfo.GroupRatio,
		EstimatedPromptTokens:     promptTokens,
		EstimatedCompletionTokens: 0,
		PreConsumeMultiplier:      preConsumeMultiplier,
		EstimatedQuotaBeforeGroup: quotaBeforeGroup,
		EstimatedQuotaAfterGroup:  preConsumedQuota,
		EstimatedTier:             trace.MatchedTier,
		EstimatedBillingUnit:      trace.BillingUnit,
		EstimatedFixedPrice:       trace.FixedPrice,
		QuotaPerUnit:              common.QuotaPerUnit,
		ExprVersion:               billingexpr.ExprVersion(exprStr),
	}
	info.TieredBillingSnapshot = snapshot
	info.BillingRequestInput = &requestInput

	priceData := hosttypes.PriceData{
		FreeModel:         freeModel,
		GroupRatioInfo:    groupRatioInfo,
		QuotaToPreConsume: preConsumedQuota,
	}

	logger.LogDebug(c, "model_price_helper_tiered result: model=%s preConsume=%d quotaBeforeGroup=%.2f groupRatio=%.2f tier=%s", billingModelName, preConsumedQuota, quotaBeforeGroup, groupRatioInfo.GroupRatio, trace.MatchedTier)

	info.PriceData = priceData
	return priceData, nil
}
