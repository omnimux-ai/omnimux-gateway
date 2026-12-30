package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrAppBillingInsufficientQuota   = errors.New("app billing quota insufficient")
	ErrAppBenefitNotEligible         = errors.New("app free benefit is not eligible")
	ErrAppBillingReservationNotFound = errors.New("app billing reservation not found")
)

var appBillingCST = time.FixedZone("CST", 8*3600)

func AppBillingDayKeyUTC8(now time.Time) string {
	return now.In(appBillingCST).Format("2006-01-02")
}

func AppBillingQuarterKeyUTC8(now time.Time) string {
	t := now.In(appBillingCST)
	q := (int(t.Month())-1)/3 + 1
	return fmt.Sprintf("%04d-Q%d", t.Year(), q)
}

func AppBillingNextMonthlyReset(fromUnix, periodEndUnix int64) int64 {
	if fromUnix <= 0 || periodEndUnix <= fromUnix {
		return 0
	}
	next := time.Unix(fromUnix, 0).In(appBillingCST).AddDate(0, 1, 0).Unix()
	if next >= periodEndUnix {
		return 0
	}
	return next
}

type AppBillingPreConsumeRequest struct {
	ReservationKey      string
	UserID              int
	TaskID              string
	ModelName           string
	Amount              int64
	AllowWalletFallback bool
	BenefitCandidate    *dto.AppBenefitCandidate
	DeviceMaxGrants     int
	NowUnix             int64
}

type AppBillingPreConsumeResult struct {
	ReservationKey    string
	BenefitApplied    string
	TotalQuota        int64
	SubID             int64
	SubAllowanceEpoch int64
	SubConsumed       int64
	PackConsumed      int64
	WalletConsumed    int64
	AlreadyReserved   bool
}

func appBillingSQLiteWriteLock(tx *gorm.DB, userID int) error {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return tx.Model(&User{}).Where("id = ?", userID).UpdateColumn("status", gorm.Expr("status")).Error
	}
	return nil
}

func appBillingActiveSubForBenefit(tx *gorm.DB, userID int, nowUnix int64, benefitKind string) (*AppSubscription, int, string, error) {
	var subs []AppSubscription
	if err := lockForUpdate(tx).
		Where("user_id = ? AND status = ? AND current_period_end > ?", userID, AppSubscriptionStatusActive, nowUnix).
		Order("current_period_end ASC, id ASC").
		Find(&subs).Error; err != nil {
		return nil, 0, "", err
	}
	nowTime := time.Unix(nowUnix, 0)
	for i := range subs {
		b := subs[i].ParseBenefits()
		switch benefitKind {
		case dto.AppBenefitDailyStyling1K:
			if b.DailyFreeStyling1K > 0 {
				return &subs[i], b.DailyFreeStyling1K, AppBillingDayKeyUTC8(nowTime), nil
			}
		case dto.AppBenefitUnlimitedImageUpscale:
			if b.UnlimitedImageUpscale {
				limit := b.ImageUpscaleDailySoftCap
				if limit <= 0 {
					limit = AppDefaultImageUpscaleDailySoftCap
				}
				return &subs[i], limit, AppBillingDayKeyUTC8(nowTime), nil
			}
		case dto.AppBenefitQuarterly2KMultiview:
			if b.QuarterlyFreeMultiview > 0 {
				return &subs[i], b.QuarterlyFreeMultiview, AppBillingQuarterKeyUTC8(nowTime), nil
			}
		}
	}
	return nil, 0, "", nil
}

func appBillingCheckOnboardingDeviceCap(tx *gorm.DB, userID int, deviceHash string, maxGrants int, nowUnix int64) (bool, error) {
	if deviceHash == "" {
		return true, nil
	}
	if maxGrants <= 0 {
		maxGrants = 2
	}
	cutoff := nowUnix - 30*24*3600
	var count int64
	if err := tx.Model(&AppOnboardingGrant{}).
		Where("device_hash = ? AND user_id <> ? AND status IN ? AND created_at >= ?",
			deviceHash, userID, []string{AppOnboardingStatusReserved, AppOnboardingStatusConsumed}, cutoff).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count < int64(maxGrants), nil
}

// selectAppSubscriptionForQuota picks the soonest-expiring active subscription
// that covers required in full; otherwise falls back to the active subscription
// with the largest remaining allowance so an upgraded plan is not blocked by a
// nearly depleted starter pass.
func selectAppSubscriptionForQuota(subs []AppSubscription, required int64) *AppSubscription {
	var maxSub *AppSubscription
	var maxRem int64
	for i := range subs {
		rem := subs[i].RemainingAllowance()
		if rem <= 0 {
			continue
		}
		if required > 0 && rem >= required {
			return &subs[i]
		}
		if maxSub == nil || rem > maxRem {
			maxSub = &subs[i]
			maxRem = rem
		}
	}
	return maxSub
}

// CanCoverAppBilling performs a read-only solvency check across Layer 0 free
// entitlements and the 3-tier paid waterfall (subscription -> addon pack ->
// optional Gateway wallet fallback).
func CanCoverAppBilling(ctx context.Context, userID int, requiredQuota int64, allowWalletFallback bool, candidate *dto.AppBenefitCandidate, deviceMaxGrants int) (bool, error) {
	if userID <= 0 {
		return false, errors.New("invalid user id")
	}
	if requiredQuota < 0 {
		return false, errors.New("required quota cannot be negative")
	}
	nowUnix := time.Now().Unix()
	if candidate != nil && candidate.Kind != "" {
		eligible, err := checkAppBenefitEligibleReadOnly(ctx, userID, candidate, deviceMaxGrants, nowUnix)
		if err != nil {
			return false, err
		}
		if eligible {
			return true, nil
		}
		if candidate.Strict {
			return false, ErrAppBenefitNotEligible
		}
	}
	if requiredQuota == 0 {
		return true, nil
	}

	var subs []AppSubscription
	if err := DB.WithContext(ctx).
		Where("user_id = ? AND status = ? AND current_period_end > ?", userID, AppSubscriptionStatusActive, nowUnix).
		Order("current_period_end ASC, id ASC").
		Find(&subs).Error; err != nil {
		return false, err
	}
	// Match PreConsumeAppBilling single-subscription allocation semantics.
	var available int64
	if chosen := selectAppSubscriptionForQuota(subs, requiredQuota); chosen != nil {
		available = chosen.RemainingAllowance()
	}

	var wallet AppCreditWallet
	err := DB.WithContext(ctx).Select("permanent_quota").Where("user_id = ?", userID).First(&wallet).Error
	if err == nil && wallet.PermanentQuota > 0 {
		available += wallet.PermanentQuota
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}

	if allowWalletFallback {
		gwQuota, gwErr := ReadWalletFundingQuota(userID)
		if gwErr != nil {
			return false, gwErr
		}
		if gwQuota > 0 {
			available += int64(gwQuota)
		}
	}
	return available >= requiredQuota && available > 0, nil
}

func checkAppBenefitEligibleReadOnly(ctx context.Context, userID int, candidate *dto.AppBenefitCandidate, deviceMaxGrants int, nowUnix int64) (bool, error) {
	switch candidate.Kind {
	case dto.AppBenefitFreeMultiview, dto.AppBenefitFreeSingleView1K:
		var grant AppOnboardingGrant
		err := DB.WithContext(ctx).Where("user_id = ?", userID).First(&grant).Error
		if err == nil && grant.Status != AppOnboardingStatusEligible {
			return false, nil
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return false, err
		}
		if candidate.DeviceHash != "" {
			limit := deviceMaxGrants
			if limit <= 0 {
				limit = 2
			}
			cutoff := nowUnix - 30*24*3600
			var count int64
			if err := DB.WithContext(ctx).Model(&AppOnboardingGrant{}).
				Where("device_hash = ? AND user_id <> ? AND status IN ? AND created_at >= ?",
					candidate.DeviceHash, userID, []string{AppOnboardingStatusReserved, AppOnboardingStatusConsumed}, cutoff).
				Count(&count).Error; err != nil {
				return false, err
			}
			if count >= int64(limit) {
				return false, nil
			}
		}
		return true, nil
	case dto.AppBenefitDailyStyling1K, dto.AppBenefitUnlimitedImageUpscale, dto.AppBenefitQuarterly2KMultiview:
		var subs []AppSubscription
		if err := DB.WithContext(ctx).
			Where("user_id = ? AND status = ? AND current_period_end > ?", userID, AppSubscriptionStatusActive, nowUnix).
			Find(&subs).Error; err != nil {
			return false, err
		}
		limit := 0
		periodKey := ""
		nowTime := time.Unix(nowUnix, 0)
		for i := range subs {
			b := subs[i].ParseBenefits()
			switch candidate.Kind {
			case dto.AppBenefitDailyStyling1K:
				if b.DailyFreeStyling1K > limit {
					limit = b.DailyFreeStyling1K
					periodKey = AppBillingDayKeyUTC8(nowTime)
				}
			case dto.AppBenefitUnlimitedImageUpscale:
				if b.UnlimitedImageUpscale {
					capVal := b.ImageUpscaleDailySoftCap
					if capVal <= 0 {
						capVal = AppDefaultImageUpscaleDailySoftCap
					}
					if capVal > limit {
						limit = capVal
						periodKey = AppBillingDayKeyUTC8(nowTime)
					}
				}
			case dto.AppBenefitQuarterly2KMultiview:
				if b.QuarterlyFreeMultiview > limit {
					limit = b.QuarterlyFreeMultiview
					periodKey = AppBillingQuarterKeyUTC8(nowTime)
				}
			}
		}
		if limit <= 0 {
			return false, nil
		}
		var counter AppBenefitCounter
		err := DB.WithContext(ctx).
			Where("user_id = ? AND benefit_kind = ? AND period_key = ?", userID, candidate.Kind, periodKey).
			First(&counter).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return counter.UsedCount < limit, nil
	default:
		return false, nil
	}
}

// PreConsumeAppBilling executes atomic Layer 0 benefit reservation or 3-tier
// split-bucket deduction in strict lock order:
// User -> AppSubscription -> AppCreditWallet -> Onboarding/Benefit -> Reservation.
func PreConsumeAppBilling(ctx context.Context, req AppBillingPreConsumeRequest) (*AppBillingPreConsumeResult, error) {
	if req.UserID <= 0 || req.ReservationKey == "" {
		return nil, errors.New("invalid app billing pre-consume request")
	}
	if req.Amount < 0 || req.Amount > common.MaxQuota {
		return nil, errors.New("app billing pre-consume quota out of range")
	}
	nowUnix := req.NowUnix
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}

	var result *AppBillingPreConsumeResult
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := appBillingSQLiteWriteLock(tx, req.UserID); err != nil {
			return err
		}
		var user User
		if err := lockForUpdate(tx).Select("id", "quota", "status").First(&user, req.UserID).Error; err != nil {
			return err
		}

		// Idempotency check on reservation_key.
		var existing AppQuotaReservation
		if err := lockForUpdate(tx).Where("reservation_key = ?", req.ReservationKey).First(&existing).Error; err == nil {
			if existing.UserID != req.UserID {
				return errors.New("app billing reservation key ownership mismatch")
			}
			result = &AppBillingPreConsumeResult{
				ReservationKey:    existing.ReservationKey,
				BenefitApplied:    existing.BenefitKind,
				TotalQuota:        existing.TotalQuota,
				SubID:             existing.SubID,
				SubAllowanceEpoch: existing.SubAllowanceEpoch,
				SubConsumed:       existing.SubConsumed,
				PackConsumed:      existing.PackConsumed,
				WalletConsumed:    existing.WalletConsumed,
				AlreadyReserved:   true,
			}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// Ensure wallet row exists before locking so lock ordering stays stable.
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&AppCreditWallet{
			UserID:    req.UserID,
			UpdatedAt: nowUnix,
		}).Error; err != nil {
			return err
		}

		// Lock subscriptions, then wallet.
		var activeSubs []AppSubscription
		if err := lockForUpdate(tx).
			Where("user_id = ? AND status = ? AND current_period_end > ?", req.UserID, AppSubscriptionStatusActive, nowUnix).
			Order("current_period_end ASC, id ASC").
			Find(&activeSubs).Error; err != nil {
			return err
		}
		var wallet AppCreditWallet
		if err := lockForUpdate(tx).Where("user_id = ?", req.UserID).First(&wallet).Error; err != nil {
			return err
		}

		// Layer 0: Free onboarding or subscription daily/quarterly benefits.
		if req.BenefitCandidate != nil && req.BenefitCandidate.Kind != "" {
			applied, periodKey, err := tryReserveAppBenefitTx(tx, req, activeSubs, nowUnix)
			if err != nil {
				return err
			}
			if applied != "" {
				reservation := &AppQuotaReservation{
					ReservationKey:   req.ReservationKey,
					UserID:           req.UserID,
					TaskID:           req.TaskID,
					ModelName:        req.ModelName,
					BenefitKind:      applied,
					BenefitPeriodKey: periodKey,
					TotalQuota:       0,
					Status:           AppReservationStatusReserved,
					CreatedAt:        nowUnix,
					UpdatedAt:        nowUnix,
				}
				if err := tx.Create(reservation).Error; err != nil {
					return err
				}
				result = &AppBillingPreConsumeResult{
					ReservationKey: req.ReservationKey,
					BenefitApplied: applied,
					TotalQuota:     0,
				}
				return nil
			}
			if req.BenefitCandidate.Strict {
				return ErrAppBenefitNotEligible
			}
		}

		// Paid 3-tier waterfall: Layer 1 (AppSubscription) -> Layer 2 (AppCreditWallet) -> Layer 3 (users.quota).
		remaining := req.Amount
		var subID, subEpoch, subShare int64
		if chosen := selectAppSubscriptionForQuota(activeSubs, remaining); chosen != nil {
			take := min(remaining, chosen.RemainingAllowance())
			subID = chosen.ID
			subEpoch = chosen.AllowanceEpoch
			subShare = take
			remaining -= take
		}
		var packShare int64
		if remaining > 0 && wallet.PermanentQuota > 0 {
			packShare = min(remaining, wallet.PermanentQuota)
			remaining -= packShare
		}
		var walletShare int64
		if remaining > 0 && req.AllowWalletFallback && user.Quota > 0 && int64(user.Quota) >= remaining {
			walletShare = remaining
			remaining -= walletShare
		}
		if remaining > 0 {
			return ErrAppBillingInsufficientQuota
		}

		if subShare > 0 {
			if err := tx.Model(&AppSubscription{}).Where("id = ?", subID).Updates(map[string]any{
				"allowance_used": gorm.Expr("allowance_used + ?", subShare),
				"updated_at":     nowUnix,
			}).Error; err != nil {
				return err
			}
		}
		if packShare > 0 {
			if err := tx.Model(&AppCreditWallet{}).Where("id = ?", wallet.ID).Updates(map[string]any{
				"permanent_quota": gorm.Expr("permanent_quota - ?", packShare),
				"total_consumed":  gorm.Expr("total_consumed + ?", packShare),
				"updated_at":      nowUnix,
			}).Error; err != nil {
				return err
			}
		}
		if walletShare > 0 {
			res := tx.Model(&User{}).Where("id = ? AND quota >= ?", req.UserID, walletShare).
				Update("quota", gorm.Expr("quota - ?", walletShare))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return ErrAppBillingInsufficientQuota
			}
		}

		reservation := &AppQuotaReservation{
			ReservationKey:    req.ReservationKey,
			UserID:            req.UserID,
			TaskID:            req.TaskID,
			ModelName:         req.ModelName,
			TotalQuota:        req.Amount,
			SubID:             subID,
			SubAllowanceEpoch: subEpoch,
			SubConsumed:       subShare,
			PackConsumed:      packShare,
			WalletConsumed:    walletShare,
			Status:            AppReservationStatusReserved,
			CreatedAt:         nowUnix,
			UpdatedAt:         nowUnix,
		}
		if err := tx.Create(reservation).Error; err != nil {
			return err
		}
		result = &AppBillingPreConsumeResult{
			ReservationKey:    req.ReservationKey,
			TotalQuota:        req.Amount,
			SubID:             subID,
			SubAllowanceEpoch: subEpoch,
			SubConsumed:       subShare,
			PackConsumed:      packShare,
			WalletConsumed:    walletShare,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !result.AlreadyReserved && result.WalletConsumed > 0 {
		syncSubscriptionSettlementCache(req.UserID, result.WalletConsumed)
	}
	return result, nil
}

func tryReserveAppBenefitTx(tx *gorm.DB, req AppBillingPreConsumeRequest, activeSubs []AppSubscription, nowUnix int64) (string, string, error) {
	cand := req.BenefitCandidate
	switch cand.Kind {
	case dto.AppBenefitFreeMultiview, dto.AppBenefitFreeSingleView1K:
		grantKind := AppOnboardingGrantKindMultiview2K
		if cand.Kind == dto.AppBenefitFreeSingleView1K {
			grantKind = AppOnboardingGrantKindSingleView1K
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&AppOnboardingGrant{
			UserID:    req.UserID,
			GrantKind: grantKind,
			Status:    AppOnboardingStatusEligible,
			CreatedAt: nowUnix,
			UpdatedAt: nowUnix,
		}).Error; err != nil {
			return "", "", err
		}
		var grant AppOnboardingGrant
		if err := lockForUpdate(tx).Where("user_id = ?", req.UserID).First(&grant).Error; err != nil {
			return "", "", err
		}
		if grant.Status != AppOnboardingStatusEligible {
			return "", "", nil
		}
		allowed, err := appBillingCheckOnboardingDeviceCap(tx, req.UserID, cand.DeviceHash, req.DeviceMaxGrants, nowUnix)
		if err != nil {
			return "", "", err
		}
		if !allowed {
			return "", "", nil
		}
		resKey := req.ReservationKey
		if err := tx.Model(&AppOnboardingGrant{}).Where("id = ?", grant.ID).Updates(map[string]any{
			"grant_kind":      grantKind,
			"status":          AppOnboardingStatusReserved,
			"device_hash":     cand.DeviceHash,
			"reservation_key": resKey,
			"task_id":         req.TaskID,
			"updated_at":      nowUnix,
		}).Error; err != nil {
			return "", "", err
		}
		return cand.Kind, "once", nil

	case dto.AppBenefitDailyStyling1K, dto.AppBenefitUnlimitedImageUpscale, dto.AppBenefitQuarterly2KMultiview:
		limit := 0
		periodKey := ""
		nowTime := time.Unix(nowUnix, 0)
		for i := range activeSubs {
			b := activeSubs[i].ParseBenefits()
			switch cand.Kind {
			case dto.AppBenefitDailyStyling1K:
				if b.DailyFreeStyling1K > limit {
					limit = b.DailyFreeStyling1K
					periodKey = AppBillingDayKeyUTC8(nowTime)
				}
			case dto.AppBenefitUnlimitedImageUpscale:
				if b.UnlimitedImageUpscale {
					capVal := b.ImageUpscaleDailySoftCap
					if capVal <= 0 {
						capVal = AppDefaultImageUpscaleDailySoftCap
					}
					if capVal > limit {
						limit = capVal
						periodKey = AppBillingDayKeyUTC8(nowTime)
					}
				}
			case dto.AppBenefitQuarterly2KMultiview:
				if b.QuarterlyFreeMultiview > limit {
					limit = b.QuarterlyFreeMultiview
					periodKey = AppBillingQuarterKeyUTC8(nowTime)
				}
			}
		}
		if limit <= 0 {
			return "", "", nil
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&AppBenefitCounter{
			UserID:      req.UserID,
			BenefitKind: cand.Kind,
			PeriodKey:   periodKey,
			UsedCount:   0,
			LimitCount:  limit,
			UpdatedAt:   nowUnix,
		}).Error; err != nil {
			return "", "", err
		}
		var counter AppBenefitCounter
		if err := lockForUpdate(tx).
			Where("user_id = ? AND benefit_kind = ? AND period_key = ?", req.UserID, cand.Kind, periodKey).
			First(&counter).Error; err != nil {
			return "", "", err
		}
		if counter.UsedCount >= limit {
			return "", "", nil
		}
		if err := tx.Model(&AppBenefitCounter{}).Where("id = ?", counter.ID).Updates(map[string]any{
			"used_count":  gorm.Expr("used_count + 1"),
			"limit_count": limit,
			"updated_at":  nowUnix,
		}).Error; err != nil {
			return "", "", err
		}
		return cand.Kind, periodKey, nil
	default:
		return "", "", nil
	}
}

// SettleAppBillingReservation reconciles a reservation with actualQuota and closes it.
// Negative deltas refund strictly in reverse waterfall order (Layer 3 -> 2 -> 1
// guarded by SubAllowanceEpoch). Positive deltas consume in forward order.
func SettleAppBillingReservation(ctx context.Context, reservationKey string, actualQuota int64, allowWalletFallback bool) (int64, error) {
	return settleAppBillingReservation(ctx, reservationKey, actualQuota, allowWalletFallback, true)
}

// RollbackAppBillingDelta reduces an open reservation by delta without closing
// it, so subsequent ReserveAppBillingDelta calls on the same session still succeed.
func RollbackAppBillingDelta(ctx context.Context, reservationKey string, delta int64, allowWalletFallback bool) (int64, error) {
	if reservationKey == "" || delta <= 0 || delta > common.MaxQuota {
		return 0, errors.New("invalid app billing rollback delta")
	}
	var resv AppQuotaReservation
	if err := DB.WithContext(ctx).Select("total_quota").Where("reservation_key = ?", reservationKey).First(&resv).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, ErrAppBillingReservationNotFound
		}
		return 0, err
	}
	target := max(resv.TotalQuota-delta, 0)
	return settleAppBillingReservation(ctx, reservationKey, target, allowWalletFallback, false)
}

// isAppBillingResearchReservation identifies read/import research link charges
// so they do not satisfy the paid-creation referral activation trigger.
func isAppBillingResearchReservation(reservationKey string) bool {
	return strings.HasSuffix(strings.TrimSpace(reservationKey), ":research")
}

func settleAppBillingReservation(ctx context.Context, reservationKey string, actualQuota int64, allowWalletFallback, closeStatus bool) (int64, error) {
	if reservationKey == "" || actualQuota < 0 || actualQuota > common.MaxQuota {
		return 0, errors.New("invalid app billing settlement")
	}
	nowUnix := time.Now().Unix()
	var appliedDelta int64
	var walletDelta int64
	var userID int
	var settledTriggerKind string

	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var probe AppQuotaReservation
		if err := tx.Select("id", "user_id").Where("reservation_key = ?", reservationKey).First(&probe).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAppBillingReservationNotFound
			}
			return err
		}
		userID = probe.UserID
		if err := appBillingSQLiteWriteLock(tx, userID); err != nil {
			return err
		}
		var user User
		if err := lockForUpdate(tx).Select("id", "quota").First(&user, userID).Error; err != nil {
			return err
		}
		var resv AppQuotaReservation
		if err := lockForUpdate(tx).Where("reservation_key = ?", reservationKey).First(&resv).Error; err != nil {
			return err
		}
		if resv.Status == AppReservationStatusRefunded {
			return nil
		}
		if resv.BenefitKind != "" {
			if resv.BenefitKind == dto.AppBenefitFreeMultiview || resv.BenefitKind == dto.AppBenefitFreeSingleView1K {
				if err := tx.Model(&AppOnboardingGrant{}).
					Where("user_id = ? AND reservation_key = ?", resv.UserID, resv.ReservationKey).
					Updates(map[string]any{
						"status":      AppOnboardingStatusConsumed,
						"consumed_at": nowUnix,
						"updated_at":  nowUnix,
					}).Error; err != nil {
					return err
				}
				if closeStatus && resv.Status != AppReservationStatusSettled {
					settledTriggerKind = AppReferralTriggerOnboardingPortrait
				}
			}
			if resv.Status != AppReservationStatusSettled {
				return tx.Model(&AppQuotaReservation{}).Where("id = ?", resv.ID).Updates(map[string]any{
					"status":     AppReservationStatusSettled,
					"updated_at": nowUnix,
				}).Error
			}
			return nil
		}

		delta := actualQuota - resv.TotalQuota
		if delta == 0 {
			if closeStatus && resv.Status != AppReservationStatusSettled && resv.TotalQuota > 0 && actualQuota > 0 && !isAppBillingResearchReservation(resv.ReservationKey) {
				settledTriggerKind = AppReferralTriggerFirstPaidTask
			}
			if resv.Status != AppReservationStatusSettled && closeStatus {
				return tx.Model(&AppQuotaReservation{}).Where("id = ?", resv.ID).Updates(map[string]any{
					"status":     AppReservationStatusSettled,
					"updated_at": nowUnix,
				}).Error
			}
			return nil
		}

		subConsumed := resv.SubConsumed
		packConsumed := resv.PackConsumed
		walletConsumed := resv.WalletConsumed
		subID := resv.SubID
		subEpoch := resv.SubAllowanceEpoch

		if delta > 0 {
			remaining := delta
			var subAdd, packAdd, walletAdd int64
			if subID > 0 {
				var sub AppSubscription
				if err := lockForUpdate(tx).First(&sub, subID).Error; err == nil &&
					sub.Status == AppSubscriptionStatusActive &&
					sub.CurrentPeriodEnd > nowUnix &&
					(subConsumed == 0 || sub.AllowanceEpoch == subEpoch) {
					avail := sub.RemainingAllowance()
					if avail > 0 {
						take := min(remaining, avail)
						subAdd = take
						remaining -= take
						if subConsumed == 0 {
							subEpoch = sub.AllowanceEpoch
						}
						if err := tx.Model(&AppSubscription{}).Where("id = ?", sub.ID).Updates(map[string]any{
							"allowance_used": gorm.Expr("allowance_used + ?", take),
							"updated_at":     nowUnix,
						}).Error; err != nil {
							return err
						}
					}
				}
			}
			if remaining > 0 {
				var wallet AppCreditWallet
				if err := lockForUpdate(tx).Where("user_id = ?", userID).First(&wallet).Error; err == nil && wallet.PermanentQuota > 0 {
					take := min(remaining, wallet.PermanentQuota)
					packAdd = take
					remaining -= take
					if err := tx.Model(&AppCreditWallet{}).Where("id = ?", wallet.ID).Updates(map[string]any{
						"permanent_quota": gorm.Expr("permanent_quota - ?", take),
						"total_consumed":  gorm.Expr("total_consumed + ?", take),
						"updated_at":      nowUnix,
					}).Error; err != nil {
						return err
					}
				}
			}
			if remaining > 0 && allowWalletFallback {
				walletAdd = remaining
				remaining = 0
				if err := tx.Model(&User{}).Where("id = ?", userID).
					Update("quota", gorm.Expr("quota - ?", walletAdd)).Error; err != nil {
					return err
				}
			}
			subConsumed += subAdd
			packConsumed += packAdd
			walletConsumed += walletAdd
			appliedDelta = subAdd + packAdd + walletAdd
			walletDelta = walletAdd
		} else {
			// Global lock order: acquire AppSubscription before mutating AppCreditWallet.
			var lockedSub *AppSubscription
			if subConsumed > 0 && subID > 0 {
				var sub AppSubscription
				if err := lockForUpdate(tx).First(&sub, subID).Error; err == nil {
					lockedSub = &sub
				}
			}
			toRefund := -delta
			var walletRefund, packRefund, subRefund int64
			if walletConsumed > 0 && toRefund > 0 {
				walletRefund = min(toRefund, walletConsumed)
				toRefund -= walletRefund
				walletConsumed -= walletRefund
				if err := tx.Model(&User{}).Where("id = ?", userID).
					Update("quota", gorm.Expr("quota + ?", walletRefund)).Error; err != nil {
					return err
				}
			}
			if packConsumed > 0 && toRefund > 0 {
				packRefund = min(toRefund, packConsumed)
				toRefund -= packRefund
				packConsumed -= packRefund
				if err := tx.Model(&AppCreditWallet{}).Where("user_id = ?", userID).Updates(map[string]any{
					"permanent_quota": gorm.Expr("permanent_quota + ?", packRefund),
					"total_refunded":  gorm.Expr("total_refunded + ?", packRefund),
					"updated_at":      nowUnix,
				}).Error; err != nil {
					return err
				}
			}
			if lockedSub != nil && subConsumed > 0 && toRefund > 0 && lockedSub.AllowanceEpoch == subEpoch {
				subRefund = min(toRefund, subConsumed)
				subConsumed -= subRefund
				newUsed := max(lockedSub.AllowanceUsed-subRefund, 0)
				if err := tx.Model(&AppSubscription{}).Where("id = ?", lockedSub.ID).Updates(map[string]any{
					"allowance_used": newUsed,
					"updated_at":     nowUnix,
				}).Error; err != nil {
					return err
				}
			}
			appliedDelta = -(walletRefund + packRefund + subRefund)
			walletDelta = -walletRefund
		}

		nextStatus := resv.Status
		if closeStatus {
			nextStatus = AppReservationStatusSettled
			if resv.Status != AppReservationStatusSettled && actualQuota > 0 && resv.TotalQuota+appliedDelta > 0 && !isAppBillingResearchReservation(resv.ReservationKey) {
				settledTriggerKind = AppReferralTriggerFirstPaidTask
			}
		}
		return tx.Model(&AppQuotaReservation{}).Where("id = ?", resv.ID).Updates(map[string]any{
			"total_quota":         resv.TotalQuota + appliedDelta,
			"sub_allowance_epoch": subEpoch,
			"sub_consumed":        subConsumed,
			"pack_consumed":       packConsumed,
			"wallet_consumed":     walletConsumed,
			"status":              nextStatus,
			"updated_at":          nowUnix,
		}).Error
	})
	if err != nil {
		return 0, err
	}
	if walletDelta != 0 {
		syncSubscriptionSettlementCache(userID, walletDelta)
	}
	if settledTriggerKind != "" {
		TrySettlePendingAppReferral(ctx, userID, settledTriggerKind, reservationKey)
	}
	return appliedDelta, nil
}

// RefundAppBillingReservation idempotently restores a reservation in reverse
// waterfall order (Layer 3 -> Layer 2 -> Layer 1 with AllowanceEpoch guard),
// or restores Layer 0 free-benefit counters/onboarding eligibility.
func RefundAppBillingReservation(ctx context.Context, reservationKey string) (int64, error) {
	if reservationKey == "" {
		return 0, errors.New("reservation key is required")
	}
	nowUnix := time.Now().Unix()
	var refundedTotal int64
	var walletRefund int64
	var userID int

	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var probe AppQuotaReservation
		if err := tx.Select("id", "user_id").Where("reservation_key = ?", reservationKey).First(&probe).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAppBillingReservationNotFound
			}
			return err
		}
		userID = probe.UserID
		if err := appBillingSQLiteWriteLock(tx, userID); err != nil {
			return err
		}
		var user User
		if err := lockForUpdate(tx).Select("id", "quota").First(&user, userID).Error; err != nil {
			return err
		}
		var resv AppQuotaReservation
		if err := lockForUpdate(tx).Where("reservation_key = ?", reservationKey).First(&resv).Error; err != nil {
			return err
		}
		if resv.Status == AppReservationStatusRefunded {
			return nil
		}

		if resv.BenefitKind == dto.AppBenefitFreeMultiview || resv.BenefitKind == dto.AppBenefitFreeSingleView1K {
			if err := tx.Model(&AppOnboardingGrant{}).
				Where("user_id = ? AND reservation_key = ?", resv.UserID, resv.ReservationKey).
				Updates(map[string]any{
					"status":          AppOnboardingStatusEligible,
					"reservation_key": nil,
					"task_id":         "",
					"consumed_at":     0,
					"updated_at":      nowUnix,
				}).Error; err != nil {
				return err
			}
		} else if resv.BenefitKind != "" && resv.BenefitPeriodKey != "" {
			var counter AppBenefitCounter
			if err := lockForUpdate(tx).
				Where("user_id = ? AND benefit_kind = ? AND period_key = ?", resv.UserID, resv.BenefitKind, resv.BenefitPeriodKey).
				First(&counter).Error; err == nil && counter.UsedCount > 0 {
				if err := tx.Model(&AppBenefitCounter{}).Where("id = ?", counter.ID).Updates(map[string]any{
					"used_count": counter.UsedCount - 1,
					"updated_at": nowUnix,
				}).Error; err != nil {
					return err
				}
			}
		}

		// Global lock order: lock AppSubscription before mutating AppCreditWallet.
		var lockedSub *AppSubscription
		if resv.SubConsumed > 0 && resv.SubID > 0 {
			var sub AppSubscription
			if err := lockForUpdate(tx).First(&sub, resv.SubID).Error; err == nil {
				lockedSub = &sub
			}
		}

		// Reverse waterfall refund: Layer 3 -> Layer 2 -> Layer 1 (epoch-guarded).
		if resv.WalletConsumed > 0 {
			if err := tx.Model(&User{}).Where("id = ?", userID).
				Update("quota", gorm.Expr("quota + ?", resv.WalletConsumed)).Error; err != nil {
				return err
			}
			walletRefund = resv.WalletConsumed
			refundedTotal += resv.WalletConsumed
		}
		if resv.PackConsumed > 0 {
			if err := tx.Model(&AppCreditWallet{}).Where("user_id = ?", userID).Updates(map[string]any{
				"permanent_quota": gorm.Expr("permanent_quota + ?", resv.PackConsumed),
				"total_refunded":  gorm.Expr("total_refunded + ?", resv.PackConsumed),
				"updated_at":      nowUnix,
			}).Error; err != nil {
				return err
			}
			refundedTotal += resv.PackConsumed
		}
		if lockedSub != nil && resv.SubConsumed > 0 && lockedSub.AllowanceEpoch == resv.SubAllowanceEpoch {
			newUsed := max(lockedSub.AllowanceUsed-resv.SubConsumed, 0)
			if err := tx.Model(&AppSubscription{}).Where("id = ?", lockedSub.ID).Updates(map[string]any{
				"allowance_used": newUsed,
				"updated_at":     nowUnix,
			}).Error; err != nil {
				return err
			}
			refundedTotal += resv.SubConsumed
		}

		return tx.Model(&AppQuotaReservation{}).Where("id = ?", resv.ID).Updates(map[string]any{
			"status":     AppReservationStatusRefunded,
			"updated_at": nowUnix,
		}).Error
	})
	if err != nil {
		return 0, err
	}
	if walletRefund > 0 {
		syncSubscriptionSettlementCache(userID, -walletRefund)
	}
	return -refundedTotal, nil
}

// ReserveAppBillingDelta atomically reserves an additional positive delta on an
// existing open reservation (keeping status="reserved"), failing closed with
// ErrAppBillingInsufficientQuota when available buckets cannot cover delta.
func ReserveAppBillingDelta(ctx context.Context, reservationKey string, delta int64, allowWalletFallback bool) (int64, error) {
	if reservationKey == "" || delta <= 0 || delta > common.MaxQuota {
		return 0, errors.New("invalid app billing reserve delta")
	}
	nowUnix := time.Now().Unix()
	var walletDelta int64
	var userID int

	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var probe AppQuotaReservation
		if err := tx.Select("id", "user_id").Where("reservation_key = ?", reservationKey).First(&probe).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAppBillingReservationNotFound
			}
			return err
		}
		userID = probe.UserID
		if err := appBillingSQLiteWriteLock(tx, userID); err != nil {
			return err
		}
		var user User
		if err := lockForUpdate(tx).Select("id", "quota").First(&user, userID).Error; err != nil {
			return err
		}
		var resv AppQuotaReservation
		if err := lockForUpdate(tx).Where("reservation_key = ?", reservationKey).First(&resv).Error; err != nil {
			return err
		}
		if resv.Status != AppReservationStatusReserved {
			return errors.New("app billing reservation is closed")
		}
		if resv.BenefitKind != "" {
			return nil
		}

		subConsumed := resv.SubConsumed
		packConsumed := resv.PackConsumed
		walletConsumed := resv.WalletConsumed
		subID := resv.SubID
		subEpoch := resv.SubAllowanceEpoch
		remaining := delta

		var subAdd, packAdd, walletAdd int64
		var lockedSub *AppSubscription
		if subID > 0 {
			var sub AppSubscription
			if err := lockForUpdate(tx).First(&sub, subID).Error; err == nil &&
				sub.Status == AppSubscriptionStatusActive &&
				sub.CurrentPeriodEnd > nowUnix &&
				(subConsumed == 0 || sub.AllowanceEpoch == subEpoch) {
				lockedSub = &sub
				avail := sub.RemainingAllowance()
				if avail > 0 {
					subAdd = min(remaining, avail)
					remaining -= subAdd
					if subConsumed == 0 {
						subEpoch = sub.AllowanceEpoch
					}
				}
			}
		}
		var lockedWallet *AppCreditWallet
		if remaining > 0 {
			var wallet AppCreditWallet
			if err := lockForUpdate(tx).Where("user_id = ?", userID).First(&wallet).Error; err == nil && wallet.PermanentQuota > 0 {
				lockedWallet = &wallet
				packAdd = min(remaining, wallet.PermanentQuota)
				remaining -= packAdd
			}
		}
		if remaining > 0 && allowWalletFallback && user.Quota > 0 && int64(user.Quota) >= remaining {
			walletAdd = remaining
			remaining = 0
		}
		if remaining > 0 {
			return ErrAppBillingInsufficientQuota
		}

		if subAdd > 0 && lockedSub != nil {
			if err := tx.Model(&AppSubscription{}).Where("id = ?", lockedSub.ID).Updates(map[string]any{
				"allowance_used": gorm.Expr("allowance_used + ?", subAdd),
				"updated_at":     nowUnix,
			}).Error; err != nil {
				return err
			}
		}
		if packAdd > 0 && lockedWallet != nil {
			if err := tx.Model(&AppCreditWallet{}).Where("id = ?", lockedWallet.ID).Updates(map[string]any{
				"permanent_quota": gorm.Expr("permanent_quota - ?", packAdd),
				"total_consumed":  gorm.Expr("total_consumed + ?", packAdd),
				"updated_at":      nowUnix,
			}).Error; err != nil {
				return err
			}
		}
		if walletAdd > 0 {
			res := tx.Model(&User{}).Where("id = ? AND quota >= ?", userID, walletAdd).
				Update("quota", gorm.Expr("quota - ?", walletAdd))
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return ErrAppBillingInsufficientQuota
			}
		}
		subConsumed += subAdd
		packConsumed += packAdd
		walletConsumed += walletAdd
		walletDelta = walletAdd

		return tx.Model(&AppQuotaReservation{}).Where("id = ?", resv.ID).Updates(map[string]any{
			"total_quota":         resv.TotalQuota + delta,
			"sub_allowance_epoch": subEpoch,
			"sub_consumed":        subConsumed,
			"pack_consumed":       packConsumed,
			"wallet_consumed":     walletConsumed,
			"updated_at":          nowUnix,
		}).Error
	})
	if err != nil {
		return 0, err
	}
	if walletDelta > 0 {
		syncSubscriptionSettlementCache(userID, walletDelta)
	}
	return delta, nil
}

// ExpireDueAppSubscriptions transitions overdue active/grace/retry App
// subscriptions to expired without altering Gateway subscriptions.
func ExpireDueAppSubscriptions(batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = 200
	}
	nowUnix := time.Now().Unix()
	var ids []int64
	if err := DB.Model(&AppSubscription{}).
		Where("status IN ? AND current_period_end <= ?",
			[]string{AppSubscriptionStatusActive, AppSubscriptionStatusInGrace, AppSubscriptionStatusBillingRetry}, nowUnix).
		Order("current_period_end ASC").
		Limit(batchSize).
		Pluck("id", &ids).Error; err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	res := DB.Model(&AppSubscription{}).
		Where("id IN ? AND status IN ? AND current_period_end <= ?", ids,
			[]string{AppSubscriptionStatusActive, AppSubscriptionStatusInGrace, AppSubscriptionStatusBillingRetry}, nowUnix).
		Updates(map[string]any{
			"status":     AppSubscriptionStatusExpired,
			"updated_at": nowUnix,
		})
	return int(res.RowsAffected), res.Error
}

// ResetDueAppSubscriptions resets monthly allowance buckets on quarterly/annual
// App subscriptions with no rollover and bumps allowance_epoch so late refunds
// from prior periods cannot replenish the new period.
func ResetDueAppSubscriptions(batchSize int) (int, error) {
	if batchSize <= 0 {
		batchSize = 200
	}
	nowUnix := time.Now().Unix()
	var subs []AppSubscription
	if err := DB.Where("status = ? AND next_allowance_reset_at > 0 AND next_allowance_reset_at <= ? AND current_period_end > ?",
		AppSubscriptionStatusActive, nowUnix, nowUnix).
		Order("next_allowance_reset_at ASC").
		Limit(batchSize).
		Find(&subs).Error; err != nil {
		return 0, err
	}
	resetCount := 0
	for i := range subs {
		subID := subs[i].ID
		err := DB.Transaction(func(tx *gorm.DB) error {
			var locked AppSubscription
			if err := lockForUpdate(tx).First(&locked, subID).Error; err != nil {
				return err
			}
			if locked.Status != AppSubscriptionStatusActive || locked.NextAllowanceResetAt <= 0 || locked.NextAllowanceResetAt > nowUnix || locked.CurrentPeriodEnd <= nowUnix {
				return nil
			}
			nextReset := locked.NextAllowanceResetAt
			for nextReset > 0 && nextReset <= nowUnix {
				nextReset = AppBillingNextMonthlyReset(nextReset, locked.CurrentPeriodEnd)
			}
			if err := tx.Model(&AppSubscription{}).Where("id = ?", locked.ID).Updates(map[string]any{
				"allowance_used":          0,
				"allowance_epoch":         gorm.Expr("allowance_epoch + 1"),
				"next_allowance_reset_at": nextReset,
				"updated_at":              nowUnix,
			}).Error; err != nil {
				return err
			}
			resetCount++
			return nil
		})
		if err != nil {
			return resetCount, err
		}
	}
	return resetCount, nil
}
