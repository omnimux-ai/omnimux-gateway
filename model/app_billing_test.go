package model

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func openAppBillingTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "app-billing.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)
	prevDB, prevMain, prevLog := DB, common.MainDatabaseType(), common.LogDatabaseType()
	DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		DB = prevDB
		common.SetDatabaseTypes(prevMain, prevLog)
	})
	models := []any{
		&User{},
		&AppBillingProduct{},
		&AppBillingOrder{},
		&AppSubscription{},
		&AppCreditWallet{},
		&AppQuotaReservation{},
		&AppOnboardingGrant{},
		&AppBenefitCounter{},
		&AppWebhookEvent{},
	}
	require.NoError(t, db.AutoMigrate(models...))
	// Verify migrations are idempotent on re-run.
	require.NoError(t, db.AutoMigrate(models...))
	return db
}

func TestAppBillingWaterfallSplitSettleAndEpochRefundGuard(t *testing.T) {
	db := openAppBillingTestDB(t)
	ctx := context.Background()
	nowUnix := time.Now().Unix()

	user := &User{Id: 101, Username: "female-creator-1", AffCode: "fc1", Status: common.UserStatusEnabled, Quota: 150000}
	require.NoError(t, db.Create(user).Error)

	sub := &AppSubscription{
		UserID:               user.Id,
		SKUCode:              "starmiro_quarterly_pro",
		Provider:             AppBillingProviderAppleIAP,
		OriginalTxID:         "orig-101",
		LatestTxID:           "tx-101",
		Environment:          "Production",
		Status:               AppSubscriptionStatusActive,
		AutoRenew:            true,
		CurrentPeriodStart:   nowUnix - 3600,
		CurrentPeriodEnd:     nowUnix + 60*24*3600,
		AllowanceTotal:       100000,
		AllowanceUsed:        0,
		AllowanceEpoch:       1,
		NextAllowanceResetAt: nowUnix + 30*24*3600,
		BenefitsJSON:         `{"daily_free_styling_1k":5,"unlimited_image_upscale":true,"image_upscale_daily_soft_cap":50}`,
		CreatedAt:            nowUnix,
		UpdatedAt:            nowUnix,
	}
	require.NoError(t, db.Create(sub).Error)

	wallet := &AppCreditWallet{UserID: user.Id, PermanentQuota: 200000, UpdatedAt: nowUnix}
	require.NoError(t, db.Create(wallet).Error)

	// Charge 350,000 across Layer 1 (100,000) + Layer 2 (200,000) + Layer 3 (50,000).
	res, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:      "resv-split-1",
		UserID:              user.Id,
		TaskID:              "task-split-1",
		ModelName:           "inf-seedance-2-5-720p",
		Amount:              350000,
		AllowWalletFallback: true,
		NowUnix:             nowUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(100000), res.SubConsumed)
	assert.Equal(t, int64(200000), res.PackConsumed)
	assert.Equal(t, int64(50000), res.WalletConsumed)

	// Idempotent replay returns same reservation without double-debiting.
	replay, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:      "resv-split-1",
		UserID:              user.Id,
		Amount:              350000,
		AllowWalletFallback: true,
		NowUnix:             nowUnix,
	})
	require.NoError(t, err)
	assert.True(t, replay.AlreadyReserved)

	// Partial refund (delta -120,000): Layer 3 (50,000) -> Layer 2 (70,000) -> Layer 1 (0).
	delta, err := SettleAppBillingReservation(ctx, "resv-split-1", 230000, true)
	require.NoError(t, err)
	assert.Equal(t, int64(-120000), delta)

	var afterSettleUser User
	require.NoError(t, db.First(&afterSettleUser, user.Id).Error)
	assert.Equal(t, 150000, afterSettleUser.Quota)

	var afterSettleWallet AppCreditWallet
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&afterSettleWallet).Error)
	assert.Equal(t, int64(70000), afterSettleWallet.PermanentQuota)

	// Advance allowance epoch via ResetDueAppSubscriptions before late full refund.
	require.NoError(t, db.Model(&AppSubscription{}).Where("id = ?", sub.ID).
		Update("next_allowance_reset_at", nowUnix-10).Error)
	resetCount, err := ResetDueAppSubscriptions(50)
	require.NoError(t, err)
	assert.Equal(t, 1, resetCount)

	var afterResetSub AppSubscription
	require.NoError(t, db.First(&afterResetSub, sub.ID).Error)
	assert.Equal(t, int64(2), afterResetSub.AllowanceEpoch)
	assert.Equal(t, int64(0), afterResetSub.AllowanceUsed)

	// Late full refund restores Layer 2 (remaining 130,000) and does NOT alter new epoch allowance.
	_, err = RefundAppBillingReservation(ctx, "resv-split-1")
	require.NoError(t, err)
	// Second refund call is an idempotent no-op.
	secondRefund, err := RefundAppBillingReservation(ctx, "resv-split-1")
	require.NoError(t, err)
	assert.Equal(t, int64(0), secondRefund)

	var finalWallet AppCreditWallet
	require.NoError(t, db.Where("user_id = ?", user.Id).First(&finalWallet).Error)
	assert.Equal(t, int64(200000), finalWallet.PermanentQuota)

	var finalSub AppSubscription
	require.NoError(t, db.First(&finalSub, sub.ID).Error)
	assert.Equal(t, int64(0), finalSub.AllowanceUsed)

	// Overdue subscription expires cleanly.
	require.NoError(t, db.Model(&AppSubscription{}).Where("id = ?", sub.ID).
		Update("current_period_end", nowUnix-1).Error)
	expiredCount, err := ExpireDueAppSubscriptions(50)
	require.NoError(t, err)
	assert.Equal(t, 1, expiredCount)
	require.NoError(t, db.First(&finalSub, sub.ID).Error)
	assert.Equal(t, AppSubscriptionStatusExpired, finalSub.Status)
}

func TestAppBillingLayer0BenefitsAndDeviceAntiAbuse(t *testing.T) {
	db := openAppBillingTestDB(t)
	ctx := context.Background()
	nowUnix := time.Now().Unix()

	for _, uid := range []int{201, 202, 203} {
		require.NoError(t, db.Create(&User{
			Id:       uid,
			Username: fmt.Sprintf("creator-%d", uid),
			AffCode:  fmt.Sprintf("fc-%d", uid),
			Status:   common.UserStatusEnabled,
			Quota:    0,
		}).Error)
	}

	// Onboarding free 2K multiview: reserve -> failure refund -> consume -> duplicate rejected.
	r1, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "onb-1",
		UserID:         201,
		TaskID:         "t-onb-1",
		Amount:         10200,
		BenefitCandidate: &dto.AppBenefitCandidate{
			Kind:       dto.AppBenefitFreeMultiview,
			Strict:     true,
			DeviceHash: "dev-hash-same",
		},
		DeviceMaxGrants: 2,
		NowUnix:         nowUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, dto.AppBenefitFreeMultiview, r1.BenefitApplied)
	assert.Equal(t, int64(0), r1.TotalQuota)

	// Failure restores eligibility.
	_, err = RefundAppBillingReservation(ctx, "onb-1")
	require.NoError(t, err)
	eligible, err := CanCoverAppBilling(ctx, 201, 10200, false, &dto.AppBenefitCandidate{
		Kind:       dto.AppBenefitFreeMultiview,
		Strict:     true,
		DeviceHash: "dev-hash-same",
	}, 2)
	require.NoError(t, err)
	assert.True(t, eligible)

	// Re-reserve and settle consumes permanently.
	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "onb-2",
		UserID:         201,
		Amount:         10200,
		BenefitCandidate: &dto.AppBenefitCandidate{
			Kind:       dto.AppBenefitFreeMultiview,
			Strict:     true,
			DeviceHash: "dev-hash-same",
		},
		DeviceMaxGrants: 2,
		NowUnix:         nowUnix,
	})
	require.NoError(t, err)
	_, err = SettleAppBillingReservation(ctx, "onb-2", 0, false)
	require.NoError(t, err)

	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "onb-3",
		UserID:         201,
		Amount:         10200,
		BenefitCandidate: &dto.AppBenefitCandidate{
			Kind:       dto.AppBenefitFreeMultiview,
			Strict:     true,
			DeviceHash: "dev-hash-same",
		},
		DeviceMaxGrants: 2,
		NowUnix:         nowUnix,
	})
	assert.ErrorIs(t, err, ErrAppBenefitNotEligible)

	// Second account on same device succeeds; third account hits device cap (2).
	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "onb-202",
		UserID:           202,
		Amount:           10200,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeMultiview, Strict: true, DeviceHash: "dev-hash-same"},
		DeviceMaxGrants:  2,
		NowUnix:          nowUnix,
	})
	require.NoError(t, err)

	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "onb-203",
		UserID:           203,
		Amount:           10200,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeMultiview, Strict: true, DeviceHash: "dev-hash-same"},
		DeviceMaxGrants:  2,
		NowUnix:          nowUnix,
	})
	assert.ErrorIs(t, err, ErrAppBenefitNotEligible)

	// Daily styling 1K cap (2/day test fixture): 3rd falls back to paid waterfall.
	require.NoError(t, db.Create(&AppSubscription{
		UserID:             201,
		SKUCode:            "starmiro_weekly_pro",
		Provider:           AppBillingProviderAppleIAP,
		OriginalTxID:       "orig-201-sub",
		LatestTxID:         "tx-201-sub",
		Environment:        "Production",
		Status:             AppSubscriptionStatusActive,
		AutoRenew:          true,
		CurrentPeriodStart: nowUnix - 10,
		CurrentPeriodEnd:   nowUnix + 7*24*3600,
		AllowanceTotal:     50000,
		AllowanceEpoch:     1,
		BenefitsJSON:       `{"daily_free_styling_1k":2,"unlimited_image_upscale":true,"image_upscale_daily_soft_cap":1}`,
		CreatedAt:          nowUnix,
		UpdatedAt:          nowUnix,
	}).Error)

	for i, key := range []string{"sty-1", "sty-2"} {
		res, sErr := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
			ReservationKey:   key,
			UserID:           201,
			Amount:           3000,
			BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitDailyStyling1K},
			NowUnix:          nowUnix,
		})
		require.NoError(t, sErr, "attempt %d", i)
		assert.Equal(t, dto.AppBenefitDailyStyling1K, res.BenefitApplied)
		assert.Equal(t, int64(0), res.TotalQuota)
	}
	// Failure on sty-2 refunds daily counter so next call is free again.
	_, err = RefundAppBillingReservation(ctx, "sty-2")
	require.NoError(t, err)
	styRetry, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "sty-2-retry",
		UserID:           201,
		Amount:           3000,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitDailyStyling1K},
		NowUnix:          nowUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, dto.AppBenefitDailyStyling1K, styRetry.BenefitApplied)

	// 3rd active styling call falls through to paid subscription allowance.
	styPaid, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "sty-3",
		UserID:           201,
		Amount:           3000,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitDailyStyling1K},
		NowUnix:          nowUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, "", styPaid.BenefitApplied)
	assert.Equal(t, int64(3000), styPaid.SubConsumed)

	// UTC+8 day boundary resets daily styling allowance automatically.
	nextDayUnix := nowUnix + 24*3600
	styNextDay, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "sty-next-day",
		UserID:           201,
		Amount:           3000,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitDailyStyling1K},
		NowUnix:          nextDayUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, dto.AppBenefitDailyStyling1K, styNextDay.BenefitApplied)

	// Unlimited image upscale soft cap = 1: 2nd falls back to paid subscription.
	up1, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "up-1",
		UserID:           201,
		Amount:           1000,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitUnlimitedImageUpscale},
		NowUnix:          nowUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, dto.AppBenefitUnlimitedImageUpscale, up1.BenefitApplied)

	up2, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "up-2",
		UserID:           201,
		Amount:           1000,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitUnlimitedImageUpscale},
		NowUnix:          nowUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, "", up2.BenefitApplied)
	assert.Equal(t, int64(1000), up2.SubConsumed)

	// Multi-subscription check: CanCoverAppBilling matches single-subscription PreConsumeAppBilling.
	require.NoError(t, db.Create(&AppSubscription{
		UserID:             202,
		SKUCode:            "sub-a",
		Provider:           AppBillingProviderAppleIAP,
		OriginalTxID:       "orig-202-a",
		LatestTxID:         "tx-202-a",
		Environment:        "Production",
		Status:             AppSubscriptionStatusActive,
		CurrentPeriodStart: nowUnix - 10,
		CurrentPeriodEnd:   nowUnix + 5*24*3600,
		AllowanceTotal:     3000,
		AllowanceEpoch:     1,
		BenefitsJSON:       `{}`,
		CreatedAt:          nowUnix,
		UpdatedAt:          nowUnix,
	}).Error)
	require.NoError(t, db.Create(&AppSubscription{
		UserID:             202,
		SKUCode:            "sub-b",
		Provider:           AppBillingProviderAdminGrant,
		OriginalTxID:       "orig-202-b",
		LatestTxID:         "tx-202-b",
		Environment:        "Admin",
		Status:             AppSubscriptionStatusActive,
		CurrentPeriodStart: nowUnix - 10,
		CurrentPeriodEnd:   nowUnix + 10*24*3600,
		AllowanceTotal:     3000,
		AllowanceEpoch:     1,
		BenefitsJSON:       `{}`,
		CreatedAt:          nowUnix,
		UpdatedAt:          nowUnix,
	}).Error)
	fitsMulti, err := CanCoverAppBilling(ctx, 202, 5000, false, nil, 2)
	require.NoError(t, err)
	assert.False(t, fitsMulti)

	// ReserveAppBillingDelta fails closed when funds cannot cover delta and keeps reservation open.
	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:      "rsv-delta-1",
		UserID:              202,
		Amount:              2000,
		AllowWalletFallback: false,
		NowUnix:             nowUnix,
	})
	require.NoError(t, err)
	_, err = ReserveAppBillingDelta(ctx, "rsv-delta-1", 5000, false)
	assert.ErrorIs(t, err, ErrAppBillingInsufficientQuota)
	var openResv AppQuotaReservation
	require.NoError(t, db.Where("reservation_key = ?", "rsv-delta-1").First(&openResv).Error)
	assert.Equal(t, AppReservationStatusReserved, openResv.Status)
	assert.Equal(t, int64(2000), openResv.TotalQuota)

	// RollbackAppBillingDelta reduces open reservation while keeping status="reserved" so later ReserveAppBillingDelta succeeds.
	rolledDelta, err := RollbackAppBillingDelta(ctx, "rsv-delta-1", 1000, false)
	require.NoError(t, err)
	assert.Equal(t, int64(-1000), rolledDelta)
	require.NoError(t, db.Where("reservation_key = ?", "rsv-delta-1").First(&openResv).Error)
	assert.Equal(t, AppReservationStatusReserved, openResv.Status)
	assert.Equal(t, int64(1000), openResv.TotalQuota)
	_, err = ReserveAppBillingDelta(ctx, "rsv-delta-1", 500, false)
	require.NoError(t, err)

	// Cross-epoch positive delta must NOT overwrite SubAllowanceEpoch or refund old epoch quota into new epoch.
	var sub202A AppSubscription
	require.NoError(t, db.Where("original_tx_id = ?", "orig-202-a").First(&sub202A).Error)
	require.NoError(t, db.Model(&AppSubscription{}).Where("id = ?", sub202A.ID).Updates(map[string]any{
		"allowance_epoch": 2,
		"allowance_used":  0,
	}).Error)
	require.NoError(t, db.Model(&AppCreditWallet{}).Where("user_id = ?", 202).Update("permanent_quota", 5000).Error)
	_, err = SettleAppBillingReservation(ctx, "rsv-delta-1", 2500, false)
	require.NoError(t, err)
	require.NoError(t, db.Where("reservation_key = ?", "rsv-delta-1").First(&openResv).Error)
	assert.Equal(t, int64(1), openResv.SubAllowanceEpoch)
	assert.Equal(t, int64(1000), openResv.PackConsumed)
	require.NoError(t, db.First(&sub202A, sub202A.ID).Error)
	assert.Equal(t, int64(0), sub202A.AllowanceUsed)
}

func TestAppBillingV3MultiSubUpgradeAndNewUserEligibility(t *testing.T) {
	db := openAppBillingTestDB(t)
	ctx := context.Background()
	nowUnix := time.Now().Unix()

	starterAppleID := "app.xingjingpai.pass.weekly.newuser"
	dailyAppleID := "app.xingjingpai.sub.daily_cadence.monthly"
	packAppleID := "app.xingjingpai.pack.90"
	require.NoError(t, db.Create(&AppBillingProduct{
		SKUCode:                "starmiro_new_user_weekly",
		ProductType:            AppProductTypeSubscription,
		BillingPeriod:          AppBillingPeriodOnce,
		Title:                  "新人专享周卡",
		Currency:               "CNY",
		PriceCents:             3800,
		GrantQuota:             5000000,
		AllowanceResetInterval: AppAllowanceResetNone,
		BenefitsJSON:           `{"daily_free_styling_1k":5,"unlimited_image_upscale":true,"max_identities":3,"tier_code":"starter","new_user_only":true,"non_renewing":true,"duration_days":7}`,
		AppleProductID:         &starterAppleID,
		Status:                 AppProductStatusActive,
		Version:                1,
		CreatedAt:              nowUnix,
		UpdatedAt:              nowUnix,
	}).Error)
	require.NoError(t, db.Create(&AppBillingProduct{
		SKUCode:                "starmiro_daily_cadence_monthly",
		ProductType:            AppProductTypeSubscription,
		BillingPeriod:          AppBillingPeriodMonthly,
		Title:                  "日更版 包月",
		Currency:               "CNY",
		PriceCents:             24800,
		GrantQuota:             30000000,
		AllowanceResetInterval: AppAllowanceResetNone,
		BenefitsJSON:           `{"daily_free_styling_1k":10,"unlimited_image_upscale":true,"max_identities":30,"priority_queue":true,"tier_code":"daily"}`,
		AppleProductID:         &dailyAppleID,
		Status:                 AppProductStatusActive,
		Version:                1,
		CreatedAt:              nowUnix,
		UpdatedAt:              nowUnix,
	}).Error)
	pack := &AppBillingProduct{
		SKUCode:                "starmiro_pack_90",
		ProductType:            AppProductTypeAddonPack,
		BillingPeriod:          AppBillingPeriodOnce,
		Title:                  "90 星钻加油包",
		Currency:               "CNY",
		PriceCents:             4800,
		GrantQuota:             4500000,
		AllowanceResetInterval: AppAllowanceResetNone,
		BenefitsJSON:           `{}`,
		AppleProductID:         &packAppleID,
		Status:                 AppProductStatusActive,
		Version:                1,
		CreatedAt:              nowUnix,
		UpdatedAt:              nowUnix,
	}
	require.NoError(t, db.Create(pack).Error)

	require.NoError(t, db.Create(&User{Id: 210, Username: "u210", AffCode: "u210", Status: common.UserStatusEnabled}).Error)
	require.NoError(t, db.Create(&User{Id: 211, Username: "u211", AffCode: "u211", Status: common.UserStatusEnabled}).Error)

	// Fresh user is eligible, and add-on pack order alone keeps eligibility true.
	eligible, err := IsUserEligibleForNewUserAppPass(ctx, 210)
	require.NoError(t, err)
	assert.True(t, eligible)
	require.NoError(t, db.Create(&AppBillingOrder{
		OrderNo:      "ORD-PACK-210",
		UserID:       210,
		ProductID:    pack.ID,
		SKUCode:      pack.SKUCode,
		Provider:     AppBillingProviderAppleIAP,
		Environment:  "Production",
		Currency:     "CNY",
		GrantedQuota: pack.GrantQuota,
		Status:       AppOrderStatusFulfilled,
		CreatedAt:    nowUnix,
		UpdatedAt:    nowUnix,
		FulfilledAt:  nowUnix,
	}).Error)
	eligible, err = IsUserEligibleForNewUserAppPass(ctx, 210)
	require.NoError(t, err)
	assert.True(t, eligible)

	// Overlapping active starter pass (5 credits left) + upgraded daily sub (600 credits).
	starterSub := &AppSubscription{
		UserID:             210,
		SKUCode:            "starmiro_new_user_weekly",
		Provider:           AppBillingProviderAppleIAP,
		OriginalTxID:       "orig-210-starter",
		LatestTxID:         "tx-210-starter",
		Environment:        "Production",
		Status:             AppSubscriptionStatusActive,
		AutoRenew:          false,
		CurrentPeriodStart: nowUnix - 86400,
		CurrentPeriodEnd:   nowUnix + 6*86400,
		AllowanceTotal:     5_000_000,
		AllowanceUsed:      4_750_000,
		AllowanceEpoch:     1,
		BenefitsJSON:       `{"daily_free_styling_1k":5,"unlimited_image_upscale":true,"max_identities":3,"tier_code":"starter","new_user_only":true,"non_renewing":true,"duration_days":7}`,
		CreatedAt:          nowUnix,
		UpdatedAt:          nowUnix,
	}
	dailySub := &AppSubscription{
		UserID:             210,
		SKUCode:            "starmiro_daily_cadence_monthly",
		Provider:           AppBillingProviderAppleIAP,
		OriginalTxID:       "orig-210-daily",
		LatestTxID:         "tx-210-daily",
		Environment:        "Production",
		Status:             AppSubscriptionStatusActive,
		AutoRenew:          true,
		CurrentPeriodStart: nowUnix - 60,
		CurrentPeriodEnd:   nowUnix + 30*86400,
		AllowanceTotal:     30_000_000,
		AllowanceUsed:      0,
		AllowanceEpoch:     1,
		BenefitsJSON:       `{"daily_free_styling_1k":10,"unlimited_image_upscale":true,"max_identities":30,"priority_queue":true,"tier_code":"daily"}`,
		CreatedAt:          nowUnix,
		UpdatedAt:          nowUnix,
	}
	require.NoError(t, db.Create(starterSub).Error)
	require.NoError(t, db.Create(dailySub).Error)

	// Subscription presence immediately revokes new-user weekly eligibility.
	eligible, err = IsUserEligibleForNewUserAppPass(ctx, 210)
	require.NoError(t, err)
	assert.False(t, eligible)

	// Primary active subscription prefers recurring daily plan over earlier-expiring starter pass.
	primary, err := GetActiveAppSubscription(ctx, 210, nowUnix)
	require.NoError(t, err)
	require.NotNil(t, primary)
	assert.Equal(t, "starmiro_daily_cadence_monthly", primary.SKUCode)

	// 21-credit task is coverable and routes to daily sub; 4-credit task drains starter pass first.
	canCover21, err := CanCoverAppBilling(ctx, 210, 1_050_000, false, nil, 2)
	require.NoError(t, err)
	assert.True(t, canCover21)

	res21, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "rsv-210-big",
		UserID:         210,
		Amount:         1_050_000,
		NowUnix:        nowUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, dailySub.ID, res21.SubID)
	assert.Equal(t, int64(1_050_000), res21.SubConsumed)

	res4, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "rsv-210-small",
		UserID:         210,
		Amount:         200_000,
		NowUnix:        nowUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, starterSub.ID, res4.SubID)
	assert.Equal(t, int64(200_000), res4.SubConsumed)

	// Pre-fulfillment tombstone order with product_id=0 and matching Apple product ID blocks new-user pass.
	eligible, err = IsUserEligibleForNewUserAppPass(ctx, 211)
	require.NoError(t, err)
	assert.True(t, eligible)
	require.NoError(t, db.Create(&AppBillingOrder{
		OrderNo:     "TMB-211-PASS",
		UserID:      211,
		ProductID:   0,
		SKUCode:     starterAppleID,
		Provider:    AppBillingProviderAppleIAP,
		Environment: "Production",
		Currency:    "CNY",
		Status:      AppOrderStatusRefunded,
		CreatedAt:   nowUnix,
		UpdatedAt:   nowUnix,
		RefundedAt:  nowUnix,
	}).Error)
	eligible, err = IsUserEligibleForNewUserAppPass(ctx, 211)
	require.NoError(t, err)
	assert.False(t, eligible)
}

func TestAppBillingSingleViewOnboardingMutualExclusionAndRefund(t *testing.T) {
	db := openAppBillingTestDB(t)
	ctx := context.Background()
	nowUnix := time.Now().Unix()

	for _, uid := range []int{301, 302, 303} {
		require.NoError(t, db.Create(&User{
			Id:       uid,
			Username: fmt.Sprintf("single-onb-%d", uid),
			AffCode:  fmt.Sprintf("so-%d", uid),
			Status:   common.UserStatusEnabled,
			Quota:    0,
		}).Error)
	}

	// User 301 consumes free_single_view_1k -> free_multiview_2k becomes ineligible on the shared row.
	r1, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "single-onb-301",
		UserID:           301,
		TaskID:           "t-single-301",
		Amount:           3000,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeSingleView1K, Strict: true, DeviceHash: "dev-shared-sv"},
		DeviceMaxGrants:  2,
		NowUnix:          nowUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, dto.AppBenefitFreeSingleView1K, r1.BenefitApplied)
	assert.Equal(t, int64(0), r1.TotalQuota)
	_, err = SettleAppBillingReservation(ctx, "single-onb-301", 0, false)
	require.NoError(t, err)

	var grant301 AppOnboardingGrant
	require.NoError(t, db.Where("user_id = ?", 301).First(&grant301).Error)
	assert.Equal(t, AppOnboardingGrantKindSingleView1K, grant301.GrantKind)
	assert.Equal(t, AppOnboardingStatusConsumed, grant301.Status)

	okMulti, err := CanCoverAppBilling(ctx, 301, 10200, false, &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeMultiview, Strict: true, DeviceHash: "dev-shared-sv"}, 2)
	assert.ErrorIs(t, err, ErrAppBenefitNotEligible)
	assert.False(t, okMulti)

	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "multi-after-single-301",
		UserID:           301,
		Amount:           10200,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeMultiview, Strict: true, DeviceHash: "dev-shared-sv"},
		DeviceMaxGrants:  2,
		NowUnix:          nowUnix,
	})
	assert.ErrorIs(t, err, ErrAppBenefitNotEligible)

	// User 302 reserves free_single_view_1k -> refund restores eligible -> consumes free_multiview_2k -> single_view_1k blocked.
	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "single-onb-302",
		UserID:           302,
		TaskID:           "t-single-302",
		Amount:           3000,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeSingleView1K, Strict: true, DeviceHash: "dev-shared-sv"},
		DeviceMaxGrants:  2,
		NowUnix:          nowUnix,
	})
	require.NoError(t, err)
	_, err = RefundAppBillingReservation(ctx, "single-onb-302")
	require.NoError(t, err)

	var grant302Refunded AppOnboardingGrant
	require.NoError(t, db.Where("user_id = ?", 302).First(&grant302Refunded).Error)
	assert.Equal(t, AppOnboardingStatusEligible, grant302Refunded.Status)
	assert.Nil(t, grant302Refunded.ReservationKey)

	rMulti, err := PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "multi-onb-302",
		UserID:           302,
		TaskID:           "t-multi-302",
		Amount:           10200,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeMultiview, Strict: true, DeviceHash: "dev-shared-sv"},
		DeviceMaxGrants:  2,
		NowUnix:          nowUnix,
	})
	require.NoError(t, err)
	assert.Equal(t, dto.AppBenefitFreeMultiview, rMulti.BenefitApplied)
	_, err = SettleAppBillingReservation(ctx, "multi-onb-302", 0, false)
	require.NoError(t, err)

	var grant302Consumed AppOnboardingGrant
	require.NoError(t, db.Where("user_id = ?", 302).First(&grant302Consumed).Error)
	assert.Equal(t, AppOnboardingGrantKindMultiview2K, grant302Consumed.GrantKind)
	assert.Equal(t, AppOnboardingStatusConsumed, grant302Consumed.Status)

	okSingle, err := CanCoverAppBilling(ctx, 302, 3000, false, &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeSingleView1K, Strict: true, DeviceHash: "dev-shared-sv"}, 2)
	assert.ErrorIs(t, err, ErrAppBenefitNotEligible)
	assert.False(t, okSingle)

	// Shared device cap (2) across single_view_1k (301) and multiview_2k (302) blocks user 303.
	ok303, err := CanCoverAppBilling(ctx, 303, 3000, false, &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeSingleView1K, Strict: true, DeviceHash: "dev-shared-sv"}, 2)
	assert.ErrorIs(t, err, ErrAppBenefitNotEligible)
	assert.False(t, ok303)
	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey:   "single-onb-303",
		UserID:           303,
		Amount:           3000,
		BenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeSingleView1K, Strict: true, DeviceHash: "dev-shared-sv"},
		DeviceMaxGrants:  2,
		NowUnix:          nowUnix,
	})
	assert.ErrorIs(t, err, ErrAppBenefitNotEligible)
}
