package controller

import (
	"context"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	appRawQuotaPerCredit = int64(50000)
	appMaxRestoreBatch   = 50
)

func rawQuotaToCreditsRounded(raw int64) float64 {
	return math.Round(float64(raw)/float64(appRawQuotaPerCredit)*100) / 100
}

func serializeAppBillingProduct(p model.AppBillingProduct) gin.H {
	item := gin.H{
		"id":                       p.ID,
		"sku_code":                 p.SKUCode,
		"product_type":             p.ProductType,
		"billing_period":           p.BillingPeriod,
		"title":                    p.Title,
		"subtitle":                 p.Subtitle,
		"currency":                 p.Currency,
		"price_cents":              p.PriceCents,
		"intro_price_cents":        p.IntroPriceCents,
		"intro_period":             p.IntroPeriod,
		"grant_quota":              p.GrantQuota,
		"grant_credits":            rawQuotaToCreditsRounded(p.GrantQuota),
		"allowance_reset_interval": p.AllowanceResetInterval,
		"benefits":                 p.ParseBenefits(),
		"status":                   p.Status,
		"sort_order":               p.SortOrder,
		"version":                  p.Version,
	}
	if p.AppleProductID != nil && *p.AppleProductID != "" {
		item["apple_product_id"] = *p.AppleProductID
	}
	if p.WeChatProductCode != nil && *p.WeChatProductCode != "" {
		item["wechat_product_code"] = *p.WeChatProductCode
	}
	return item
}

func buildAppBillingMePayload(ctx context.Context, userID int) (gin.H, error) {
	nowTime := time.Now()
	nowUnix := nowTime.Unix()
	appToken := ""
	if computed, err := service.ComputeAppAccountToken(userID); err == nil {
		appToken = computed
	}
	wallet, err := model.EnsureAppCreditWallet(ctx, userID, appToken)
	if err != nil {
		return nil, err
	}
	if appToken == "" && wallet.AppAccountToken != nil {
		appToken = *wallet.AppAccountToken
	}
	activeSubs, err := model.ListActiveAppSubscriptions(ctx, userID, nowUnix)
	if err != nil {
		return nil, err
	}
	sub, err := model.GetActiveAppSubscription(ctx, userID, nowUnix)
	if err != nil {
		return nil, err
	}
	newUserEligible, err := model.IsUserEligibleForNewUserAppPass(ctx, userID)
	if err != nil {
		return nil, err
	}
	var subQuota int64
	var subResetsAt int64
	var subPayload any
	var benefits dto.AppProductBenefits
	if len(activeSubs) > 0 {
		for i := range activeSubs {
			subQuota += activeSubs[i].RemainingAllowance()
			b := activeSubs[i].ParseBenefits()
			benefits.DailyFreeStyling1K = max(benefits.DailyFreeStyling1K, b.DailyFreeStyling1K)
			benefits.UnlimitedImageUpscale = benefits.UnlimitedImageUpscale || b.UnlimitedImageUpscale
			benefits.ImageUpscaleDailySoftCap = max(benefits.ImageUpscaleDailySoftCap, b.ImageUpscaleDailySoftCap)
			benefits.QuarterlyFreeMultiview = max(benefits.QuarterlyFreeMultiview, b.QuarterlyFreeMultiview)
			benefits.MaxIdentities = max(benefits.MaxIdentities, b.MaxIdentities)
			benefits.PriorityQueue = benefits.PriorityQueue || b.PriorityQueue
		}
	}
	if sub != nil {
		if len(activeSubs) == 0 {
			benefits = sub.ParseBenefits()
		}
		if sub.Status == model.AppSubscriptionStatusActive && sub.CurrentPeriodEnd > nowUnix {
			if sub.NextAllowanceResetAt > 0 {
				subResetsAt = sub.NextAllowanceResetAt
			} else {
				subResetsAt = sub.CurrentPeriodEnd
			}
		}
		subPayload = gin.H{
			"id":                      sub.ID,
			"sku_code":                sub.SKUCode,
			"provider":                sub.Provider,
			"status":                  sub.Status,
			"auto_renew":              sub.AutoRenew,
			"is_intro_offer":          sub.IsIntroOffer,
			"current_period_start":    sub.CurrentPeriodStart,
			"current_period_end":      sub.CurrentPeriodEnd,
			"allowance_total":         sub.AllowanceTotal,
			"allowance_used":          sub.AllowanceUsed,
			"allowance_remaining":     sub.RemainingAllowance(),
			"allowance_credits":       rawQuotaToCreditsRounded(sub.RemainingAllowance()),
			"next_allowance_reset_at": sub.NextAllowanceResetAt,
			"benefits":                sub.ParseBenefits(),
		}
	}

	allowFallback := setting.AppBillingAllowGatewayWalletFallback()
	var gwQuota int64
	if allowFallback {
		if readQ, qErr := model.ReadWalletFundingQuota(userID); qErr == nil && readQ > 0 {
			gwQuota = int64(readQ)
		}
	}
	permQuota := max(wallet.PermanentQuota, 0)
	totalQuota := subQuota + permQuota + gwQuota

	onboardingStatus := model.AppOnboardingStatusEligible
	var grant model.AppOnboardingGrant
	if gErr := model.DB.WithContext(ctx).Where("user_id = ?", userID).First(&grant).Error; gErr == nil {
		onboardingStatus = grant.Status
	} else if !errors.Is(gErr, gorm.ErrRecordNotFound) {
		return nil, gErr
	}

	dayKey := model.AppBillingDayKeyUTC8(nowTime)
	quarterKey := model.AppBillingQuarterKeyUTC8(nowTime)
	stylingUsed := readAppBenefitCounterUsed(ctx, userID, dto.AppBenefitDailyStyling1K, dayKey)
	upscaleUsed := readAppBenefitCounterUsed(ctx, userID, dto.AppBenefitUnlimitedImageUpscale, dayKey)
	quarterlyUsed := readAppBenefitCounterUsed(ctx, userID, dto.AppBenefitQuarterly2KMultiview, quarterKey)

	upscaleCap := 0
	if benefits.UnlimitedImageUpscale {
		upscaleCap = benefits.ImageUpscaleDailySoftCap
		if upscaleCap <= 0 {
			upscaleCap = model.AppDefaultImageUpscaleDailySoftCap
		}
	}

	return gin.H{
		"enabled":                       setting.IsAppBillingEnabled(),
		"app_account_token":             appToken,
		"allow_gateway_wallet_fallback": allowFallback,
		"balances": gin.H{
			"subscription_quota":      subQuota,
			"subscription_credits":    rawQuotaToCreditsRounded(subQuota),
			"subscription_resets_at":  subResetsAt,
			"permanent_quota":         permQuota,
			"permanent_credits":       rawQuotaToCreditsRounded(permQuota),
			"gateway_wallet_quota":    gwQuota,
			"gateway_wallet_credits":  rawQuotaToCreditsRounded(gwQuota),
			"total_available_quota":   totalQuota,
			"total_available_credits": rawQuotaToCreditsRounded(totalQuota),
		},
		"subscription": subPayload,
		"onboarding": gin.H{
			"free_multiview_2k_available":   onboardingStatus == model.AppOnboardingStatusEligible,
			"free_single_view_1k_available": onboardingStatus == model.AppOnboardingStatusEligible,
			"status":                        onboardingStatus,
		},
		"eligibility": gin.H{
			"new_user_weekly_available": newUserEligible,
		},
		"benefits": gin.H{
			"daily_styling_1k_used":            stylingUsed,
			"daily_styling_1k_limit":           benefits.DailyFreeStyling1K,
			"daily_styling_1k_remaining":       max(benefits.DailyFreeStyling1K-stylingUsed, 0),
			"unlimited_image_upscale":          benefits.UnlimitedImageUpscale,
			"image_upscale_daily_used":         upscaleUsed,
			"image_upscale_daily_soft_cap":     upscaleCap,
			"quarterly_2k_multiview_remaining": max(benefits.QuarterlyFreeMultiview-quarterlyUsed, 0),
		},
	}, nil
}

func readAppBenefitCounterUsed(ctx context.Context, userID int, kind, periodKey string) int {
	var counter model.AppBenefitCounter
	if err := model.DB.WithContext(ctx).
		Where("user_id = ? AND benefit_kind = ? AND period_key = ?", userID, kind, periodKey).
		First(&counter).Error; err != nil {
		return 0
	}
	return counter.UsedCount
}

func writeAppBillingServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrAppleJWSInvalid):
		influencerError(c, http.StatusBadRequest, "invalid_apple_jws", err.Error())
	case errors.Is(err, service.ErrAppleBundleIDMismatch):
		influencerError(c, http.StatusForbidden, "apple_bundle_mismatch", err.Error())
	case errors.Is(err, service.ErrAppleEnvDisallowed):
		influencerError(c, http.StatusForbidden, "apple_environment_disallowed", err.Error())
	case errors.Is(err, service.ErrAppleAccountMismatch):
		influencerError(c, http.StatusConflict, "apple_account_mismatch", err.Error())
	case errors.Is(err, service.ErrAppleProductNotFound):
		influencerError(c, http.StatusNotFound, "billing_product_not_found", err.Error())
	case errors.Is(err, service.ErrAppleNewUserOfferIneligible):
		influencerError(c, http.StatusConflict, "new_user_offer_ineligible", err.Error())
	case errors.Is(err, service.ErrAppleConfigMissing), errors.Is(err, service.ErrAppBillingSaltMissing):
		influencerError(c, http.StatusServiceUnavailable, "app_billing_not_configured", err.Error())
	case errors.Is(err, service.ErrAppBillingProviderNotConfigured):
		influencerError(c, http.StatusNotImplemented, "provider_not_configured", err.Error())
	default:
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to process app billing request")
	}
}

func GetInfluencerBillingCatalog(c *gin.Context) {
	products, err := model.ListAppBillingProducts(c.Request.Context(), true)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to load billing catalog")
		return
	}
	newUserEligible := true
	if userID := c.GetInt("id"); userID > 0 {
		eligible, eligErr := model.IsUserEligibleForNewUserAppPass(c.Request.Context(), userID)
		if eligErr != nil {
			influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to evaluate product eligibility")
			return
		}
		newUserEligible = eligible
	}
	subs := make([]gin.H, 0)
	packs := make([]gin.H, 0)
	for _, p := range products {
		entry := serializeAppBillingProduct(p)
		entry["eligible"] = !p.ParseBenefits().NewUserOnly || newUserEligible
		if p.ProductType == model.AppProductTypeSubscription {
			subs = append(subs, entry)
		} else {
			packs = append(packs, entry)
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"enabled":                       setting.IsAppBillingEnabled(),
			"allow_gateway_wallet_fallback": setting.AppBillingAllowGatewayWalletFallback(),
			"subscriptions":                 subs,
			"addon_packs":                   packs,
		},
	})
}

func GetInfluencerBillingMe(c *gin.Context) {
	userID := c.GetInt("id")
	payload, err := buildAppBillingMePayload(c.Request.Context(), userID)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to load billing status")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": payload})
}

func PostInfluencerBillingAppleVerify(c *gin.Context) {
	if !setting.IsAppBillingEnabled() {
		influencerError(c, http.StatusServiceUnavailable, "app_billing_disabled", "app billing is currently disabled")
		return
	}
	var req struct {
		SignedTransactionInfo string `json:"signed_transaction_info"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil || strings.TrimSpace(req.SignedTransactionInfo) == "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "signed_transaction_info is required")
		return
	}
	userID := c.GetInt("id")
	res, err := service.VerifyAndFulfillAppleTransaction(c.Request.Context(), userID, req.SignedTransactionInfo)
	if err != nil {
		writeAppBillingServiceError(c, err)
		return
	}
	me, meErr := buildAppBillingMePayload(c.Request.Context(), userID)
	if meErr != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "transaction verified but failed to refresh balance")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"replayed": res.Replayed,
			"order":    res.Order,
			"billing":  me,
		},
	})
}

var verifyAndFulfillAppleTransaction = service.VerifyAndFulfillAppleTransaction

func PostInfluencerBillingAppleRestore(c *gin.Context) {
	if !setting.IsAppBillingEnabled() {
		influencerError(c, http.StatusServiceUnavailable, "app_billing_disabled", "app billing is currently disabled")
		return
	}
	var req struct {
		SignedTransactions []string `json:"signed_transactions"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid JSON payload")
		return
	}
	if len(req.SignedTransactions) > appMaxRestoreBatch {
		influencerError(c, http.StatusBadRequest, "invalid_request", "too many transactions in restore batch")
		return
	}
	userID := c.GetInt("id")
	restoredCount := 0
	replayedCount := 0
	failedCount := 0
	verifiedTxIDs := make([]string, 0, len(req.SignedTransactions))
	seenVerifiedTxIDs := make(map[string]struct{}, len(req.SignedTransactions))
	for _, signedTx := range req.SignedTransactions {
		if strings.TrimSpace(signedTx) == "" {
			continue
		}
		res, err := verifyAndFulfillAppleTransaction(c.Request.Context(), userID, signedTx)
		if err != nil {
			failedCount++
			continue
		}
		if res.Replayed {
			replayedCount++
		} else {
			restoredCount++
		}
		if res != nil && res.Order != nil && res.Order.ProviderTxID != nil {
			txID := strings.TrimSpace(*res.Order.ProviderTxID)
			if txID != "" {
				if _, seen := seenVerifiedTxIDs[txID]; !seen {
					seenVerifiedTxIDs[txID] = struct{}{}
					verifiedTxIDs = append(verifiedTxIDs, txID)
				}
			}
		}
	}
	me, err := buildAppBillingMePayload(c.Request.Context(), userID)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to refresh billing status")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"restored_count":           restoredCount,
			"replayed_count":           replayedCount,
			"failed_count":             failedCount,
			"verified_transaction_ids": verifiedTxIDs,
			"billing":                  me,
		},
	})
}

func GetInfluencerBillingOrders(c *gin.Context) {
	userID := c.GetInt("id")
	page := 1
	pageSize := 20
	if p, err := strconv.Atoi(c.Query("page")); err == nil && p > 0 {
		page = p
	}
	if ps, err := strconv.Atoi(c.Query("page_size")); err == nil && ps > 0 && ps <= 50 {
		pageSize = ps
	}
	var total int64
	if err := model.DB.WithContext(c.Request.Context()).Model(&model.AppBillingOrder{}).
		Where("user_id = ?", userID).Count(&total).Error; err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to load orders")
		return
	}
	var orders []model.AppBillingOrder
	if err := model.DB.WithContext(c.Request.Context()).
		Where("user_id = ?", userID).
		Order("id DESC").
		Offset((page - 1) * pageSize).
		Limit(pageSize).
		Find(&orders).Error; err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to load orders")
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"items":     orders,
			"total":     total,
			"page":      page,
			"page_size": pageSize,
		},
	})
}

// Public webhook handlers (signature-verified, zero UserAuth required).
func PostInfluencerBillingWebhookApple(c *gin.Context) {
	if !setting.IsAppBillingEnabled() {
		influencerError(c, http.StatusServiceUnavailable, "app_billing_disabled", "app billing is currently disabled")
		return
	}
	var req struct {
		SignedPayload string `json:"signedPayload"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil || strings.TrimSpace(req.SignedPayload) == "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "signedPayload is required")
		return
	}
	if err := service.HandleAppleServerNotification(c.Request.Context(), req.SignedPayload); err != nil {
		writeAppBillingServiceError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func PostInfluencerBillingWebhookWeChat(c *gin.Context) {
	influencerError(c, http.StatusNotImplemented, "provider_not_configured", "wechat pay webhook is not configured yet")
}

// ---------------------------------------------------------------------------
// Hidden Admin API (/api/influencer/admin/v1/billing/*) — zero Gateway Web UI
// ---------------------------------------------------------------------------

func RegisterInfluencerBillingAdminRoutes(group *gin.RouterGroup) {
	group.Use(middleware.AdminAuth(), middleware.DisableCache())
	group.GET("/products", AdminListAppBillingProducts)
	group.POST("/products", AdminUpsertAppBillingProduct)
	group.PUT("/products/:id", AdminUpdateAppBillingProduct)
	group.GET("/orders", AdminListAppBillingOrders)
	group.POST("/users/:id/grant", middleware.CriticalRateLimit(), AdminGrantAppBillingEntitlement)
	group.GET("/users/:id/entitlements", AdminGetAppBillingUserEntitlements)
}

type adminAppBillingProductPayload struct {
	SKUCode                string                 `json:"sku_code"`
	ProductType            string                 `json:"product_type"`
	BillingPeriod          string                 `json:"billing_period"`
	Title                  string                 `json:"title"`
	Subtitle               string                 `json:"subtitle"`
	Currency               string                 `json:"currency"`
	PriceCents             int64                  `json:"price_cents"`
	IntroPriceCents        int64                  `json:"intro_price_cents"`
	IntroPeriod            string                 `json:"intro_period"`
	GrantQuota             int64                  `json:"grant_quota"`
	AllowanceResetInterval string                 `json:"allowance_reset_interval"`
	Benefits               dto.AppProductBenefits `json:"benefits"`
	AppleProductID         *string                `json:"apple_product_id"`
	WeChatProductCode      *string                `json:"wechat_product_code"`
	Status                 string                 `json:"status"`
	SortOrder              int                    `json:"sort_order"`
}

func validateAdminAppProductPayload(p *adminAppBillingProductPayload) error {
	p.SKUCode = strings.TrimSpace(p.SKUCode)
	p.ProductType = strings.TrimSpace(p.ProductType)
	p.BillingPeriod = strings.TrimSpace(p.BillingPeriod)
	p.Title = strings.TrimSpace(p.Title)
	p.Subtitle = strings.TrimSpace(p.Subtitle)
	p.Currency = strings.ToUpper(strings.TrimSpace(p.Currency))
	p.IntroPeriod = strings.TrimSpace(p.IntroPeriod)
	p.AllowanceResetInterval = strings.TrimSpace(p.AllowanceResetInterval)
	p.Status = strings.TrimSpace(p.Status)
	if p.Currency == "" {
		p.Currency = "CNY"
	}
	if p.AllowanceResetInterval == "" {
		p.AllowanceResetInterval = model.AppAllowanceResetNone
	}
	if p.Status == "" {
		p.Status = model.AppProductStatusActive
	}
	if p.SKUCode == "" || len(p.SKUCode) > 64 {
		return errors.New("sku_code is required (<= 64 chars)")
	}
	if p.Title == "" || len(p.Title) > 128 {
		return errors.New("title is required (<= 128 chars)")
	}
	if p.ProductType != model.AppProductTypeSubscription && p.ProductType != model.AppProductTypeAddonPack {
		return errors.New("product_type must be subscription or addon_pack")
	}
	if !slices.Contains([]string{
		model.AppBillingPeriodWeekly,
		model.AppBillingPeriodMonthly,
		model.AppBillingPeriodQuarterly,
		model.AppBillingPeriodYearly,
		model.AppBillingPeriodOnce,
	}, p.BillingPeriod) {
		return errors.New("unsupported billing_period")
	}
	if !slices.Contains([]string{model.AppAllowanceResetWeekly, model.AppAllowanceResetMonthly, model.AppAllowanceResetNone}, p.AllowanceResetInterval) {
		return errors.New("unsupported allowance_reset_interval")
	}
	if !slices.Contains([]string{model.AppProductStatusActive, model.AppProductStatusInactive, model.AppProductStatusArchived}, p.Status) {
		return errors.New("unsupported status")
	}
	if p.PriceCents < 0 || p.IntroPriceCents < 0 || p.GrantQuota <= 0 || p.GrantQuota > common.MaxQuota {
		return errors.New("price_cents/intro_price_cents must be >= 0 and grant_quota must be positive and bounded")
	}
	p.Benefits.TierCode = strings.TrimSpace(p.Benefits.TierCode)
	if p.Benefits.TierCode != "" && !slices.Contains([]string{dto.AppTierStarter, dto.AppTierWeekly, dto.AppTierDaily}, p.Benefits.TierCode) {
		return errors.New("unsupported benefits.tier_code")
	}
	if p.Benefits.DurationDays < 0 || p.Benefits.DurationDays > 400 {
		return errors.New("benefits.duration_days must be between 0 and 400")
	}
	if p.ProductType == model.AppProductTypeSubscription && p.Benefits.NonRenewing {
		if p.BillingPeriod != model.AppBillingPeriodOnce || p.Benefits.DurationDays <= 0 {
			return errors.New("non_renewing subscription requires billing_period once and positive benefits.duration_days")
		}
	}
	if p.AppleProductID != nil {
		trimmed := strings.TrimSpace(*p.AppleProductID)
		if trimmed == "" {
			p.AppleProductID = nil
		} else {
			p.AppleProductID = &trimmed
		}
	}
	if p.WeChatProductCode != nil {
		trimmed := strings.TrimSpace(*p.WeChatProductCode)
		if trimmed == "" {
			p.WeChatProductCode = nil
		} else {
			p.WeChatProductCode = &trimmed
		}
	}
	return nil
}

func AdminListAppBillingProducts(c *gin.Context) {
	products, err := model.ListAppBillingProducts(c.Request.Context(), false)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to list products")
		return
	}
	items := make([]gin.H, 0, len(products))
	for _, p := range products {
		items = append(items, serializeAppBillingProduct(p))
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": items}})
}

func AdminUpsertAppBillingProduct(c *gin.Context) {
	var payload adminAppBillingProductPayload
	if err := common.DecodeJson(c.Request.Body, &payload); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid JSON payload")
		return
	}
	if err := validateAdminAppProductPayload(&payload); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	benefitsBytes, err := common.Marshal(payload.Benefits)
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid benefits payload")
		return
	}
	nowUnix := time.Now().Unix()
	var existing model.AppBillingProduct
	err = model.DB.WithContext(c.Request.Context()).Where("sku_code = ?", payload.SKUCode).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		record := &model.AppBillingProduct{
			SKUCode:                payload.SKUCode,
			ProductType:            payload.ProductType,
			BillingPeriod:          payload.BillingPeriod,
			Title:                  payload.Title,
			Subtitle:               payload.Subtitle,
			Currency:               payload.Currency,
			PriceCents:             payload.PriceCents,
			IntroPriceCents:        payload.IntroPriceCents,
			IntroPeriod:            payload.IntroPeriod,
			GrantQuota:             payload.GrantQuota,
			AllowanceResetInterval: payload.AllowanceResetInterval,
			BenefitsJSON:           string(benefitsBytes),
			AppleProductID:         payload.AppleProductID,
			WeChatProductCode:      payload.WeChatProductCode,
			Status:                 payload.Status,
			SortOrder:              payload.SortOrder,
			Version:                1,
			CreatedAt:              nowUnix,
			UpdatedAt:              nowUnix,
		}
		if createErr := model.DB.WithContext(c.Request.Context()).Create(record).Error; createErr != nil {
			influencerError(c, http.StatusConflict, "billing_product_conflict", "failed to create product")
			return
		}
		c.JSON(http.StatusCreated, gin.H{"success": true, "data": serializeAppBillingProduct(*record)})
		return
	}
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to query product")
		return
	}
	updated := existing
	updated.ProductType = payload.ProductType
	updated.BillingPeriod = payload.BillingPeriod
	updated.Title = payload.Title
	updated.Subtitle = payload.Subtitle
	updated.Currency = payload.Currency
	updated.PriceCents = payload.PriceCents
	updated.IntroPriceCents = payload.IntroPriceCents
	updated.IntroPeriod = payload.IntroPeriod
	updated.GrantQuota = payload.GrantQuota
	updated.AllowanceResetInterval = payload.AllowanceResetInterval
	updated.BenefitsJSON = string(benefitsBytes)
	updated.AppleProductID = payload.AppleProductID
	updated.WeChatProductCode = payload.WeChatProductCode
	updated.Status = payload.Status
	updated.SortOrder = payload.SortOrder
	updated.Version = existing.Version + 1
	updated.UpdatedAt = nowUnix
	if err := model.DB.WithContext(c.Request.Context()).Model(&existing).Select(
		"ProductType",
		"BillingPeriod",
		"Title",
		"Subtitle",
		"Currency",
		"PriceCents",
		"IntroPriceCents",
		"IntroPeriod",
		"GrantQuota",
		"AllowanceResetInterval",
		"BenefitsJSON",
		"AppleProductID",
		"WeChatProductCode",
		"Status",
		"SortOrder",
		"Version",
		"UpdatedAt",
	).Updates(&updated).Error; err != nil {
		influencerError(c, http.StatusConflict, "billing_product_conflict", "failed to update product")
		return
	}
	if err := model.DB.WithContext(c.Request.Context()).First(&existing, existing.ID).Error; err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to reload product")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": serializeAppBillingProduct(existing)})
}

func AdminUpdateAppBillingProduct(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid product id")
		return
	}
	var payload adminAppBillingProductPayload
	if err := common.DecodeJson(c.Request.Body, &payload); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid JSON payload")
		return
	}
	var existing model.AppBillingProduct
	if err := model.DB.WithContext(c.Request.Context()).First(&existing, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			influencerError(c, http.StatusNotFound, "billing_product_not_found", "product not found")
			return
		}
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to load product")
		return
	}
	if strings.TrimSpace(payload.SKUCode) == "" {
		payload.SKUCode = existing.SKUCode
	}
	if err := validateAdminAppProductPayload(&payload); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	benefitsBytes, err := common.Marshal(payload.Benefits)
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid benefits payload")
		return
	}
	updated := existing
	updated.SKUCode = payload.SKUCode
	updated.ProductType = payload.ProductType
	updated.BillingPeriod = payload.BillingPeriod
	updated.Title = payload.Title
	updated.Subtitle = payload.Subtitle
	updated.Currency = payload.Currency
	updated.PriceCents = payload.PriceCents
	updated.IntroPriceCents = payload.IntroPriceCents
	updated.IntroPeriod = payload.IntroPeriod
	updated.GrantQuota = payload.GrantQuota
	updated.AllowanceResetInterval = payload.AllowanceResetInterval
	updated.BenefitsJSON = string(benefitsBytes)
	updated.AppleProductID = payload.AppleProductID
	updated.WeChatProductCode = payload.WeChatProductCode
	updated.Status = payload.Status
	updated.SortOrder = payload.SortOrder
	updated.Version = existing.Version + 1
	updated.UpdatedAt = time.Now().Unix()
	if err := model.DB.WithContext(c.Request.Context()).Model(&existing).Select(
		"SKUCode",
		"ProductType",
		"BillingPeriod",
		"Title",
		"Subtitle",
		"Currency",
		"PriceCents",
		"IntroPriceCents",
		"IntroPeriod",
		"GrantQuota",
		"AllowanceResetInterval",
		"BenefitsJSON",
		"AppleProductID",
		"WeChatProductCode",
		"Status",
		"SortOrder",
		"Version",
		"UpdatedAt",
	).Updates(&updated).Error; err != nil {
		influencerError(c, http.StatusConflict, "billing_product_conflict", "failed to update product")
		return
	}
	_ = model.DB.WithContext(c.Request.Context()).First(&existing, existing.ID).Error
	c.JSON(http.StatusOK, gin.H{"success": true, "data": serializeAppBillingProduct(existing)})
}

func AdminListAppBillingOrders(c *gin.Context) {
	q := model.DB.WithContext(c.Request.Context()).Model(&model.AppBillingOrder{})
	if rawUID := strings.TrimSpace(c.Query("user_id")); rawUID != "" {
		uid, err := strconv.Atoi(rawUID)
		if err != nil || uid <= 0 {
			influencerError(c, http.StatusBadRequest, "invalid_request", "invalid user_id filter")
			return
		}
		q = q.Where("user_id = ?", uid)
	}
	if provider := strings.TrimSpace(c.Query("provider")); provider != "" {
		q = q.Where("provider = ?", provider)
	}
	if status := strings.TrimSpace(c.Query("status")); status != "" {
		q = q.Where("status = ?", status)
	}
	if sku := strings.TrimSpace(c.Query("sku_code")); sku != "" {
		q = q.Where("sku_code = ?", sku)
	}
	page := 1
	pageSize := 20
	if p, err := strconv.Atoi(c.Query("page")); err == nil && p > 0 {
		page = p
	}
	if ps, err := strconv.Atoi(c.Query("page_size")); err == nil && ps > 0 && ps <= 100 {
		pageSize = ps
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to count orders")
		return
	}
	var orders []model.AppBillingOrder
	if err := q.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&orders).Error; err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to list orders")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": orders, "total": total, "page": page, "page_size": pageSize}})
}

func AdminGrantAppBillingEntitlement(c *gin.Context) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil || userID <= 0 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid user id")
		return
	}
	var req struct {
		Kind         string  `json:"kind"`
		Credits      float64 `json:"credits"`
		SKUCode      string  `json:"sku_code"`
		DurationDays int     `json:"duration_days"`
		Reason       string  `json:"reason"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid JSON payload")
		return
	}
	nowUnix := time.Now().Unix()
	switch strings.TrimSpace(req.Kind) {
	case "permanent_credits":
		if req.Credits <= 0 || req.Credits > 1000000 {
			influencerError(c, http.StatusBadRequest, "invalid_request", "credits must be between 0 and 1000000")
			return
		}
		grantQuota, clamp := common.QuotaFromFloatChecked(req.Credits * float64(appRawQuotaPerCredit))
		if clamp != nil || grantQuota <= 0 {
			influencerError(c, http.StatusBadRequest, "invalid_request", "credits quota out of bounds")
			return
		}
		orderNo := "ADM" + strings.ReplaceAll(uuid.NewString(), "-", "")[:24]
		if err := model.DB.WithContext(c.Request.Context()).Transaction(func(db *gorm.DB) error {
			if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&model.AppCreditWallet{
				UserID:    userID,
				UpdatedAt: nowUnix,
			}).Error; err != nil {
				return err
			}
			if err := db.Model(&model.AppCreditWallet{}).Where("user_id = ?", userID).Updates(map[string]any{
				"permanent_quota": gorm.Expr("permanent_quota + ?", grantQuota),
				"total_purchased": gorm.Expr("total_purchased + ?", grantQuota),
				"updated_at":      nowUnix,
			}).Error; err != nil {
				return err
			}
			return db.Create(&model.AppBillingOrder{
				OrderNo:      orderNo,
				UserID:       userID,
				SKUCode:      "admin_grant_credits",
				Provider:     model.AppBillingProviderAdminGrant,
				Environment:  "Admin",
				Currency:     "CNY",
				GrantedQuota: int64(grantQuota),
				Status:       model.AppOrderStatusFulfilled,
				CreatedAt:    nowUnix,
				UpdatedAt:    nowUnix,
				FulfilledAt:  nowUnix,
			}).Error
		}); err != nil {
			influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to grant credits")
			return
		}
	case "subscription":
		var product model.AppBillingProduct
		if err := model.DB.WithContext(c.Request.Context()).Where("sku_code = ?", strings.TrimSpace(req.SKUCode)).First(&product).Error; err != nil {
			influencerError(c, http.StatusNotFound, "billing_product_not_found", "sku_code not found")
			return
		}
		if product.ProductType != model.AppProductTypeSubscription {
			influencerError(c, http.StatusBadRequest, "invalid_request", "sku_code must refer to a subscription product")
			return
		}
		days := req.DurationDays
		if days <= 0 || days > 400 {
			if b := product.ParseBenefits(); b.DurationDays > 0 {
				days = b.DurationDays
			} else {
				switch product.BillingPeriod {
				case model.AppBillingPeriodWeekly, model.AppBillingPeriodOnce:
					days = 7
				case model.AppBillingPeriodQuarterly:
					days = 90
				case model.AppBillingPeriodYearly:
					days = 365
				default:
					days = 30
				}
			}
		}
		endUnix := nowUnix + int64(days)*24*3600
		nextReset := int64(0)
		if product.AllowanceResetInterval == model.AppAllowanceResetMonthly {
			nextReset = model.AppBillingNextMonthlyReset(nowUnix, endUnix)
		}
		origTxID := "admin_sub_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:20]
		orderNo := "ADM" + strings.ReplaceAll(uuid.NewString(), "-", "")[:24]
		if err := model.DB.WithContext(c.Request.Context()).Transaction(func(db *gorm.DB) error {
			if err := db.Create(&model.AppSubscription{
				UserID:               userID,
				ProductID:            product.ID,
				SKUCode:              product.SKUCode,
				Provider:             model.AppBillingProviderAdminGrant,
				OriginalTxID:         origTxID,
				LatestTxID:           origTxID,
				Environment:          "Admin",
				Status:               model.AppSubscriptionStatusActive,
				AutoRenew:            false,
				CurrentPeriodStart:   nowUnix,
				CurrentPeriodEnd:     endUnix,
				AllowanceTotal:       product.GrantQuota,
				AllowanceUsed:        0,
				AllowanceEpoch:       1,
				NextAllowanceResetAt: nextReset,
				BenefitsJSON:         product.BenefitsJSON,
				CreatedAt:            nowUnix,
				UpdatedAt:            nowUnix,
			}).Error; err != nil {
				return err
			}
			return db.Create(&model.AppBillingOrder{
				OrderNo:              orderNo,
				UserID:               userID,
				ProductID:            product.ID,
				SKUCode:              product.SKUCode,
				Provider:             model.AppBillingProviderAdminGrant,
				ProviderOriginalTxID: origTxID,
				Environment:          "Admin",
				Currency:             product.Currency,
				GrantedQuota:         product.GrantQuota,
				Status:               model.AppOrderStatusFulfilled,
				CreatedAt:            nowUnix,
				UpdatedAt:            nowUnix,
				FulfilledAt:          nowUnix,
			}).Error
		}); err != nil {
			influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to grant subscription")
			return
		}
	case "reset_onboarding_multiview":
		if err := model.DB.WithContext(c.Request.Context()).
			Where("user_id = ?", userID).
			Delete(&model.AppOnboardingGrant{}).Error; err != nil {
			influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to reset onboarding grant")
			return
		}
	default:
		influencerError(c, http.StatusBadRequest, "invalid_request", "kind must be permanent_credits, subscription, or reset_onboarding_multiview")
		return
	}
	payload, err := buildAppBillingMePayload(c.Request.Context(), userID)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "grant succeeded but failed to reload entitlements")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": payload})
}

func AdminGetAppBillingUserEntitlements(c *gin.Context) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil || userID <= 0 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid user id")
		return
	}
	payload, err := buildAppBillingMePayload(c.Request.Context(), userID)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "app_billing_error", "failed to load entitlements")
		return
	}
	var orders []model.AppBillingOrder
	_ = model.DB.WithContext(c.Request.Context()).Where("user_id = ?", userID).Order("id DESC").Limit(20).Find(&orders).Error
	payload["recent_orders"] = orders
	c.JSON(http.StatusOK, gin.H{"success": true, "data": payload})
}
