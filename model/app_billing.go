package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// fork: app-billing isolated tables. App SKUs, orders, subscriptions, wallets,
// onboarding grants and webhook events never share rows with Gateway web billing
// tables (subscription_plans, user_subscriptions, subscription_orders, top_ups).

const (
	AppProductTypeSubscription = "subscription"
	AppProductTypeAddonPack    = "addon_pack"

	AppBillingPeriodWeekly    = "weekly"
	AppBillingPeriodMonthly   = "monthly"
	AppBillingPeriodQuarterly = "quarterly"
	AppBillingPeriodYearly    = "yearly"
	AppBillingPeriodOnce      = "once"

	AppAllowanceResetWeekly  = "weekly"
	AppAllowanceResetMonthly = "monthly"
	AppAllowanceResetNone    = "none"

	AppProductStatusActive   = "active"
	AppProductStatusInactive = "inactive"
	AppProductStatusArchived = "archived"

	AppBillingProviderAppleIAP   = "apple_iap"
	AppBillingProviderWeChatPay  = "wechat_pay"
	AppBillingProviderAdminGrant = "admin_grant"

	AppOrderStatusPending   = "pending"
	AppOrderStatusPaid      = "paid"
	AppOrderStatusFulfilled = "fulfilled"
	AppOrderStatusRefunded  = "refunded"
	AppOrderStatusRevoked   = "revoked"

	AppSubscriptionStatusActive       = "active"
	AppSubscriptionStatusInGrace      = "in_grace"
	AppSubscriptionStatusBillingRetry = "billing_retry"
	AppSubscriptionStatusExpired      = "expired"
	AppSubscriptionStatusRevoked      = "revoked"

	AppOnboardingGrantKindMultiview2K  = "free_multiview_2k"
	AppOnboardingGrantKindSingleView1K = "free_single_view_1k"
	AppOnboardingStatusEligible        = "eligible"
	AppOnboardingStatusReserved        = "reserved"
	AppOnboardingStatusConsumed        = "consumed"

	AppReservationStatusReserved = "reserved"
	AppReservationStatusSettled  = "settled"
	AppReservationStatusRefunded = "refunded"

	AppWebhookStatusProcessed = "processed"
	AppWebhookStatusIgnored   = "ignored"
	AppWebhookStatusFailed    = "failed"

	AppDefaultImageUpscaleDailySoftCap = 50
)

type AppBillingProduct struct {
	ID                     int64   `json:"id" gorm:"primaryKey;autoIncrement"`
	SKUCode                string  `json:"sku_code" gorm:"type:varchar(64);uniqueIndex;not null"`
	ProductType            string  `json:"product_type" gorm:"type:varchar(32);not null"`
	BillingPeriod          string  `json:"billing_period" gorm:"type:varchar(32);not null"`
	Title                  string  `json:"title" gorm:"type:varchar(128);not null"`
	Subtitle               string  `json:"subtitle" gorm:"type:varchar(191);not null"`
	Currency               string  `json:"currency" gorm:"type:varchar(16);not null"`
	PriceCents             int64   `json:"price_cents" gorm:"not null"`
	IntroPriceCents        int64   `json:"intro_price_cents" gorm:"not null"`
	IntroPeriod            string  `json:"intro_period" gorm:"type:varchar(32);not null"`
	GrantQuota             int64   `json:"grant_quota" gorm:"not null"`
	AllowanceResetInterval string  `json:"allowance_reset_interval" gorm:"type:varchar(32);not null"`
	BenefitsJSON           string  `json:"benefits_json" gorm:"type:text;not null"`
	AppleProductID         *string `json:"apple_product_id,omitempty" gorm:"type:varchar(128);uniqueIndex"`
	WeChatProductCode      *string `json:"wechat_product_code,omitempty" gorm:"type:varchar(128);uniqueIndex"`
	Status                 string  `json:"status" gorm:"type:varchar(32);index;not null"`
	SortOrder              int     `json:"sort_order" gorm:"not null"`
	Version                int     `json:"version" gorm:"not null"`
	CreatedAt              int64   `json:"created_at" gorm:"not null"`
	UpdatedAt              int64   `json:"updated_at" gorm:"not null"`
}

func (AppBillingProduct) TableName() string { return "app_billing_products" }

func (p *AppBillingProduct) ParseBenefits() dto.AppProductBenefits {
	var b dto.AppProductBenefits
	if strings.TrimSpace(p.BenefitsJSON) != "" {
		_ = common.UnmarshalJsonStr(p.BenefitsJSON, &b)
	}
	if b.UnlimitedImageUpscale && b.ImageUpscaleDailySoftCap <= 0 {
		b.ImageUpscaleDailySoftCap = AppDefaultImageUpscaleDailySoftCap
	}
	return b
}

type AppBillingOrder struct {
	ID                   int64   `json:"id" gorm:"primaryKey;autoIncrement"`
	OrderNo              string  `json:"order_no" gorm:"type:varchar(64);uniqueIndex;not null"`
	UserID               int     `json:"user_id" gorm:"index;not null"`
	ProductID            int64   `json:"product_id" gorm:"index;not null"`
	SKUCode              string  `json:"sku_code" gorm:"type:varchar(64);not null"`
	Provider             string  `json:"provider" gorm:"type:varchar(32);index;not null"`
	ProviderTxID         *string `json:"provider_tx_id,omitempty" gorm:"type:varchar(191);uniqueIndex"`
	ProviderOriginalTxID string  `json:"provider_original_tx_id,omitempty" gorm:"type:varchar(191);index;not null"`
	Environment          string  `json:"environment" gorm:"type:varchar(32);not null"`
	AmountCents          int64   `json:"amount_cents" gorm:"not null"`
	Currency             string  `json:"currency" gorm:"type:varchar(16);not null"`
	GrantedQuota         int64   `json:"granted_quota" gorm:"not null"`
	Status               string  `json:"status" gorm:"type:varchar(32);index;not null"`
	RawPayloadHash       string  `json:"raw_payload_hash,omitempty" gorm:"type:varchar(64);not null"`
	CreatedAt            int64   `json:"created_at" gorm:"not null"`
	UpdatedAt            int64   `json:"updated_at" gorm:"not null"`
	FulfilledAt          int64   `json:"fulfilled_at" gorm:"not null"`
	RefundedAt           int64   `json:"refunded_at" gorm:"not null"`
}

func (AppBillingOrder) TableName() string { return "app_billing_orders" }

type AppSubscription struct {
	ID                   int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID               int    `json:"user_id" gorm:"index;not null"`
	ProductID            int64  `json:"product_id" gorm:"not null"`
	SKUCode              string `json:"sku_code" gorm:"type:varchar(64);not null"`
	Provider             string `json:"provider" gorm:"type:varchar(32);not null"`
	OriginalTxID         string `json:"original_tx_id" gorm:"type:varchar(191);uniqueIndex;not null"`
	LatestTxID           string `json:"latest_tx_id" gorm:"type:varchar(191);not null"`
	Environment          string `json:"environment" gorm:"type:varchar(32);not null"`
	Status               string `json:"status" gorm:"type:varchar(32);index;not null"`
	AutoRenew            bool   `json:"auto_renew" gorm:"not null"`
	IsIntroOffer         bool   `json:"is_intro_offer" gorm:"not null"`
	CurrentPeriodStart   int64  `json:"current_period_start" gorm:"not null"`
	CurrentPeriodEnd     int64  `json:"current_period_end" gorm:"index;not null"`
	AllowanceTotal       int64  `json:"allowance_total" gorm:"not null"`
	AllowanceUsed        int64  `json:"allowance_used" gorm:"not null"`
	AllowanceEpoch       int64  `json:"allowance_epoch" gorm:"not null"`
	NextAllowanceResetAt int64  `json:"next_allowance_reset_at" gorm:"index;not null"`
	BenefitsJSON         string `json:"benefits_json" gorm:"type:text;not null"`
	CreatedAt            int64  `json:"created_at" gorm:"not null"`
	UpdatedAt            int64  `json:"updated_at" gorm:"not null"`
}

func (AppSubscription) TableName() string { return "app_subscriptions" }

func (s *AppSubscription) ParseBenefits() dto.AppProductBenefits {
	var b dto.AppProductBenefits
	if strings.TrimSpace(s.BenefitsJSON) != "" {
		_ = common.UnmarshalJsonStr(s.BenefitsJSON, &b)
	}
	if b.UnlimitedImageUpscale && b.ImageUpscaleDailySoftCap <= 0 {
		b.ImageUpscaleDailySoftCap = AppDefaultImageUpscaleDailySoftCap
	}
	return b
}

func (s *AppSubscription) RemainingAllowance() int64 {
	if s == nil {
		return 0
	}
	rem := s.AllowanceTotal - s.AllowanceUsed
	if rem < 0 {
		return 0
	}
	return rem
}

type AppCreditWallet struct {
	ID              int64   `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID          int     `json:"user_id" gorm:"uniqueIndex;not null"`
	AppAccountToken *string `json:"app_account_token,omitempty" gorm:"type:varchar(64);uniqueIndex"`
	PermanentQuota  int64   `json:"permanent_quota" gorm:"not null"`
	TotalPurchased  int64   `json:"total_purchased" gorm:"not null"`
	TotalConsumed   int64   `json:"total_consumed" gorm:"not null"`
	TotalRefunded   int64   `json:"total_refunded" gorm:"not null"`
	UpdatedAt       int64   `json:"updated_at" gorm:"not null"`
}

func (AppCreditWallet) TableName() string { return "app_credit_wallets" }

type AppQuotaReservation struct {
	ID                int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	ReservationKey    string `json:"reservation_key" gorm:"type:varchar(128);uniqueIndex;not null"`
	UserID            int    `json:"user_id" gorm:"index;not null"`
	TaskID            string `json:"task_id,omitempty" gorm:"type:varchar(191);index;not null"`
	ModelName         string `json:"model_name,omitempty" gorm:"type:varchar(128);not null"`
	BenefitKind       string `json:"benefit_kind,omitempty" gorm:"type:varchar(64);not null"`
	BenefitPeriodKey  string `json:"benefit_period_key,omitempty" gorm:"type:varchar(64);not null"`
	TotalQuota        int64  `json:"total_quota" gorm:"not null"`
	SubID             int64  `json:"sub_id" gorm:"not null"`
	SubAllowanceEpoch int64  `json:"sub_allowance_epoch" gorm:"not null"`
	SubConsumed       int64  `json:"sub_consumed" gorm:"not null"`
	PackConsumed      int64  `json:"pack_consumed" gorm:"not null"`
	WalletConsumed    int64  `json:"wallet_consumed" gorm:"not null"`
	Status            string `json:"status" gorm:"type:varchar(32);index;not null"`
	CreatedAt         int64  `json:"created_at" gorm:"not null"`
	UpdatedAt         int64  `json:"updated_at" gorm:"not null"`
}

func (AppQuotaReservation) TableName() string { return "app_quota_reservations" }

type AppOnboardingGrant struct {
	ID             int64   `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID         int     `json:"user_id" gorm:"uniqueIndex;not null"`
	GrantKind      string  `json:"grant_kind" gorm:"type:varchar(64);not null"`
	Status         string  `json:"status" gorm:"type:varchar(32);index;not null"`
	DeviceHash     string  `json:"device_hash,omitempty" gorm:"type:varchar(64);index;not null"`
	ReservationKey *string `json:"reservation_key,omitempty" gorm:"type:varchar(128);uniqueIndex"`
	TaskID         string  `json:"task_id,omitempty" gorm:"type:varchar(191);not null"`
	ConsumedAt     int64   `json:"consumed_at" gorm:"not null"`
	CreatedAt      int64   `json:"created_at" gorm:"not null"`
	UpdatedAt      int64   `json:"updated_at" gorm:"not null"`
}

func (AppOnboardingGrant) TableName() string { return "app_onboarding_grants" }

type AppBenefitCounter struct {
	ID          int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID      int    `json:"user_id" gorm:"uniqueIndex:idx_app_benefit_user_kind_period;not null"`
	BenefitKind string `json:"benefit_kind" gorm:"type:varchar(64);uniqueIndex:idx_app_benefit_user_kind_period;not null"`
	PeriodKey   string `json:"period_key" gorm:"type:varchar(32);uniqueIndex:idx_app_benefit_user_kind_period;not null"`
	UsedCount   int    `json:"used_count" gorm:"not null"`
	LimitCount  int    `json:"limit_count" gorm:"not null"`
	UpdatedAt   int64  `json:"updated_at" gorm:"not null"`
}

func (AppBenefitCounter) TableName() string { return "app_benefit_counters" }

type AppWebhookEvent struct {
	ID           int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	Provider     string `json:"provider" gorm:"type:varchar(32);uniqueIndex:idx_app_webhook_provider_event;not null"`
	EventID      string `json:"event_id" gorm:"type:varchar(128);uniqueIndex:idx_app_webhook_provider_event;not null"`
	EventType    string `json:"event_type" gorm:"type:varchar(64);not null"`
	Subtype      string `json:"subtype" gorm:"type:varchar(64);not null"`
	OriginalTxID string `json:"original_tx_id,omitempty" gorm:"type:varchar(191);index;not null"`
	Status       string `json:"status" gorm:"type:varchar(32);not null"`
	ProcessedAt  int64  `json:"processed_at" gorm:"not null"`
	CreatedAt    int64  `json:"created_at" gorm:"not null"`
}

func (AppWebhookEvent) TableName() string { return "app_webhook_events" }

// EnsureAppCreditWallet creates the user's App credit wallet if missing and
// attaches the deterministic app_account_token when provided.
func EnsureAppCreditWallet(ctx context.Context, userID int, appAccountToken string) (*AppCreditWallet, error) {
	if userID <= 0 {
		return nil, errors.New("invalid user id")
	}
	now := time.Now().Unix()
	var tokenPtr *string
	if trimmed := strings.TrimSpace(appAccountToken); trimmed != "" {
		tokenPtr = &trimmed
	}
	var wallet AppCreditWallet
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&AppCreditWallet{
			UserID:          userID,
			AppAccountToken: tokenPtr,
			UpdatedAt:       now,
		}).Error; err != nil {
			return err
		}
		if err := lockForUpdate(tx).Where("user_id = ?", userID).First(&wallet).Error; err != nil {
			return err
		}
		if tokenPtr != nil && (wallet.AppAccountToken == nil || *wallet.AppAccountToken == "") {
			if err := tx.Model(&AppCreditWallet{}).Where("id = ?", wallet.ID).Updates(map[string]any{
				"app_account_token": *tokenPtr,
				"updated_at":        now,
			}).Error; err != nil {
				return err
			}
			wallet.AppAccountToken = tokenPtr
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &wallet, nil
}

// GetAppBillingProductByAppleID looks up an App billing product by Apple product identifier.
func GetAppBillingProductByAppleID(ctx context.Context, appleProductID string, activeOnly bool) (*AppBillingProduct, error) {
	trimmed := strings.TrimSpace(appleProductID)
	if trimmed == "" {
		return nil, gorm.ErrRecordNotFound
	}
	q := DB.WithContext(ctx).Where("apple_product_id = ?", trimmed)
	if activeOnly {
		q = q.Where("status = ?", AppProductStatusActive)
	}
	var product AppBillingProduct
	if err := q.First(&product).Error; err != nil {
		return nil, err
	}
	return &product, nil
}

// ListAppBillingProducts lists products sorted by sort_order ASC, id ASC.
func ListAppBillingProducts(ctx context.Context, activeOnly bool) ([]AppBillingProduct, error) {
	q := DB.WithContext(ctx).Order("sort_order ASC, id ASC")
	if activeOnly {
		q = q.Where("status = ?", AppProductStatusActive)
	}
	var products []AppBillingProduct
	if err := q.Find(&products).Error; err != nil {
		return nil, err
	}
	return products, nil
}

// ListActiveAppSubscriptions returns all active, unexpired subscriptions for a
// user ordered by earliest expiration first.
func ListActiveAppSubscriptions(ctx context.Context, userID int, nowUnix int64) ([]AppSubscription, error) {
	var subs []AppSubscription
	if err := DB.WithContext(ctx).
		Where("user_id = ? AND status = ? AND current_period_end > ?", userID, AppSubscriptionStatusActive, nowUnix).
		Order("current_period_end ASC, id ASC").
		Find(&subs).Error; err != nil {
		return nil, err
	}
	return subs, nil
}

// GetActiveAppSubscription returns the user's primary active subscription,
// preferring recurring subscriptions over non-renewing starter passes so a
// mid-period upgrade is never shadowed by an earlier-expiring trial pass.
// Falls back to the latest in_grace / billing_retry row when none are active.
func GetActiveAppSubscription(ctx context.Context, userID int, nowUnix int64) (*AppSubscription, error) {
	activeSubs, err := ListActiveAppSubscriptions(ctx, userID, nowUnix)
	if err != nil {
		return nil, err
	}
	if len(activeSubs) > 0 {
		best := &activeSubs[0]
		bestRecurring := !best.ParseBenefits().NonRenewing
		for i := 1; i < len(activeSubs); i++ {
			cand := &activeSubs[i]
			candRecurring := !cand.ParseBenefits().NonRenewing
			if candRecurring != bestRecurring {
				if candRecurring {
					best = cand
					bestRecurring = true
				}
				continue
			}
			if cand.AllowanceTotal != best.AllowanceTotal {
				if cand.AllowanceTotal > best.AllowanceTotal {
					best = cand
				}
				continue
			}
			if cand.CurrentPeriodEnd != best.CurrentPeriodEnd {
				if cand.CurrentPeriodEnd > best.CurrentPeriodEnd {
					best = cand
				}
				continue
			}
			if cand.ID > best.ID {
				best = cand
			}
		}
		return best, nil
	}
	var sub AppSubscription
	err = DB.WithContext(ctx).
		Where("user_id = ? AND status IN ? AND current_period_end > ?", userID, []string{AppSubscriptionStatusInGrace, AppSubscriptionStatusBillingRetry}, nowUnix).
		Order("current_period_end DESC, id DESC").
		First(&sub).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &sub, nil
}

// IsUserEligibleForNewUserAppPass reports whether userID has never held any
// App subscription or subscription/pass order (including tombstones).
func IsUserEligibleForNewUserAppPass(ctx context.Context, userID int) (bool, error) {
	return IsUserEligibleForNewUserAppPassTx(DB.WithContext(ctx), userID)
}

// IsUserEligibleForNewUserAppPassTx performs the new-user pass eligibility
// check within the caller's DB handle or transaction.
func IsUserEligibleForNewUserAppPassTx(db *gorm.DB, userID int, extraSKUOrProductIDs ...string) (bool, error) {
	if userID <= 0 {
		return false, nil
	}
	var subCount int64
	if err := db.Model(&AppSubscription{}).Where("user_id = ?", userID).Count(&subCount).Error; err != nil {
		return false, err
	}
	if subCount > 0 {
		return false, nil
	}

	var subProducts []AppBillingProduct
	if err := db.Select("id", "sku_code", "apple_product_id").
		Where("product_type = ?", AppProductTypeSubscription).
		Find(&subProducts).Error; err != nil {
		return false, err
	}
	subProductIDs := make([]int64, 0, len(subProducts))
	seenCodes := make(map[string]struct{}, len(subProducts)*2+len(extraSKUOrProductIDs))
	matchCodes := make([]string, 0, len(subProducts)*2+len(extraSKUOrProductIDs))
	addCode := func(raw string) {
		code := strings.TrimSpace(raw)
		if code == "" {
			return
		}
		if _, exists := seenCodes[code]; exists {
			return
		}
		seenCodes[code] = struct{}{}
		matchCodes = append(matchCodes, code)
	}
	for i := range subProducts {
		subProductIDs = append(subProductIDs, subProducts[i].ID)
		addCode(subProducts[i].SKUCode)
		if subProducts[i].AppleProductID != nil {
			addCode(*subProducts[i].AppleProductID)
		}
	}
	for _, extra := range extraSKUOrProductIDs {
		addCode(extra)
	}

	if len(subProductIDs) > 0 {
		var orderCount int64
		if err := db.Model(&AppBillingOrder{}).
			Where("user_id = ? AND product_id IN ?", userID, subProductIDs).
			Count(&orderCount).Error; err != nil {
			return false, err
		}
		if orderCount > 0 {
			return false, nil
		}
	}
	if len(matchCodes) > 0 {
		var codeOrderCount int64
		if err := db.Model(&AppBillingOrder{}).
			Where("user_id = ? AND sku_code IN ?", userID, matchCodes).
			Count(&codeOrderCount).Error; err != nil {
			return false, err
		}
		if codeOrderCount > 0 {
			return false, nil
		}
	}
	return true, nil
}

// ResolveAppUserIDByAccountToken looks up user_id from app_credit_wallets.app_account_token.
func ResolveAppUserIDByAccountToken(ctx context.Context, appAccountToken string) (int, error) {
	trimmed := strings.TrimSpace(appAccountToken)
	if trimmed == "" {
		return 0, gorm.ErrRecordNotFound
	}
	var wallet AppCreditWallet
	if err := DB.WithContext(ctx).Select("user_id").Where("app_account_token = ?", trimmed).First(&wallet).Error; err != nil {
		return 0, err
	}
	return wallet.UserID, nil
}

// ResolveAppUserIDByOriginalTxID looks up user_id from app_subscriptions or app_billing_orders.
func ResolveAppUserIDByOriginalTxID(ctx context.Context, originalTxID string) (int, error) {
	trimmed := strings.TrimSpace(originalTxID)
	if trimmed == "" {
		return 0, gorm.ErrRecordNotFound
	}
	var sub AppSubscription
	if err := DB.WithContext(ctx).Select("user_id").Where("original_tx_id = ?", trimmed).First(&sub).Error; err == nil {
		return sub.UserID, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, err
	}
	var order AppBillingOrder
	if err := DB.WithContext(ctx).Select("user_id").Where("provider_original_tx_id = ?", trimmed).Order("id DESC").First(&order).Error; err != nil {
		return 0, err
	}
	return order.UserID, nil
}
