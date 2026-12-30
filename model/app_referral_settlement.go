package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrAppReferralDisabled          = errors.New("app referral campaign is disabled")
	ErrAppReferralNoActiveCampaign  = errors.New("no active app referral campaign")
	ErrAppReferralCodeInvalid       = errors.New("invalid referral code format")
	ErrAppReferralCodeNotFound      = errors.New("referral code not found")
	ErrAppReferralSelfInvite        = errors.New("cannot bind your own referral code")
	ErrAppReferralMutualInvite      = errors.New("mutual referral binding is not allowed")
	ErrAppReferralAlreadyBound      = errors.New("account has already bound a referral code")
	ErrAppReferralBindWindowExpired = errors.New("referral bind window has expired")
	ErrAppReferralIdentityReused    = errors.New("identity has already participated in this campaign")
	ErrAppReferralDeviceAbuse       = errors.New("device is not eligible for referral reward")
	errReferralClaimConflict        = errors.New("referral identity claim conflict")
)

type BindAppReferralRequest struct {
	InviteeUserID     int
	Code              string
	InviteeDeviceHash string
	NowUnix           int64
}

type AppReferralSettleResult struct {
	Binding            *AppReferralBinding
	Rewarded           bool
	Rejected           bool
	RejectReason       string
	InviterRewardQuota int64
	InviteeRewardQuota int64
}

type appReferralIdentityDigest struct {
	Provider string
	Hash     string
}

func loadUserReferralIdentityDigests(tx *gorm.DB, userID int, salt string) ([]appReferralIdentityDigest, error) {
	var identities []UserAuthIdentity
	if err := tx.Select("provider", "subject").Where("user_id = ?", userID).Find(&identities).Error; err != nil {
		return nil, err
	}
	digests := make([]appReferralIdentityDigest, 0, len(identities))
	seen := make(map[string]struct{}, len(identities))
	for _, ident := range identities {
		h, err := HashAppReferralIdentity(salt, ident.Provider, ident.Subject)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		digests = append(digests, appReferralIdentityDigest{
			Provider: ident.Provider,
			Hash:     h,
		})
	}
	return digests, nil
}

func checkIdentityDigestsUnclaimed(tx *gorm.DB, campaignCode string, digests []appReferralIdentityDigest, excludeBindingID int64) (bool, error) {
	if len(digests) == 0 {
		return true, nil
	}
	hashes := make([]string, len(digests))
	for i := range digests {
		hashes[i] = digests[i].Hash
	}
	q := tx.Model(&AppReferralIdentityClaim{}).
		Where("campaign_code = ? AND identity_hash IN ?", campaignCode, hashes)
	if excludeBindingID > 0 {
		q = q.Where("binding_id <> ?", excludeBindingID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count == 0, nil
}

func lookupInviterDeviceHash(tx *gorm.DB, inviterUserID int) (string, error) {
	var code AppReferralCode
	if err := tx.Select("last_device_hash").Where("user_id = ?", inviterUserID).First(&code).Error; err == nil {
		if strings.TrimSpace(code.LastDeviceHash) != "" {
			return strings.TrimSpace(code.LastDeviceHash), nil
		}
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	var grant AppOnboardingGrant
	if err := tx.Select("device_hash").
		Where("user_id = ? AND device_hash <> ''", inviterUserID).
		Order("updated_at DESC").
		First(&grant).Error; err == nil {
		return strings.TrimSpace(grant.DeviceHash), nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	return "", nil
}

func checkReferralDeviceEligible(tx *gorm.DB, campaignCode string, inviterUserID, inviteeUserID int, inviterDeviceHash, inviteeDeviceHash string, nowUnix int64) (bool, error) {
	cleanInvitee := strings.TrimSpace(inviteeDeviceHash)
	if cleanInvitee == "" {
		return true, nil
	}
	cleanInviter := strings.TrimSpace(inviterDeviceHash)
	if cleanInviter != "" && cleanInviter == cleanInvitee {
		return false, nil
	}
	if inviterUserID > 0 {
		var inviterGrantCount int64
		if err := tx.Model(&AppOnboardingGrant{}).
			Where("user_id = ? AND device_hash = ?", inviterUserID, cleanInvitee).
			Count(&inviterGrantCount).Error; err != nil {
			return false, err
		}
		if inviterGrantCount > 0 {
			return false, nil
		}
	}
	windowDays := setting.AppReferralDeviceWindowDays()
	cutoff := nowUnix - int64(windowDays)*24*3600
	var count int64
	if err := tx.Model(&AppReferralBinding{}).
		Where("campaign_code = ? AND invitee_user_id <> ? AND invitee_device_hash = ? AND status = ? AND rewarded_at >= ?",
			campaignCode, inviteeUserID, cleanInvitee, AppReferralBindingStatusRewarded, cutoff).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count == 0, nil
}

func findExistingActivationForInvitee(ctx context.Context, inviteeUserID int) (string, string, bool, error) {
	var grant AppOnboardingGrant
	err := DB.WithContext(ctx).
		Where("user_id = ? AND status = ?", inviteeUserID, AppOnboardingStatusConsumed).
		Order("consumed_at ASC, id ASC").
		First(&grant).Error
	if err == nil {
		ref := ""
		if grant.ReservationKey != nil {
			ref = *grant.ReservationKey
		}
		return AppReferralTriggerOnboardingPortrait, ref, true, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", "", false, err
	}
	var resv AppQuotaReservation
	err = DB.WithContext(ctx).
		Where("user_id = ? AND status = ? AND total_quota > 0 AND reservation_key NOT LIKE ?", inviteeUserID, AppReservationStatusSettled, "%:research").
		Order("updated_at ASC, id ASC").
		First(&resv).Error
	if err == nil {
		return AppReferralTriggerFirstPaidTask, resv.ReservationKey, true, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", "", false, err
	}
	return "", "", false, nil
}

func BindAppReferralCode(ctx context.Context, req BindAppReferralRequest) (*AppReferralBinding, *AppReferralSettleResult, error) {
	if !setting.IsAppReferralEnabled() {
		return nil, nil, ErrAppReferralDisabled
	}
	salt := setting.AppReferralIdentityHashSalt()
	if salt == "" {
		return nil, nil, ErrAppReferralSaltMissing
	}
	nowUnix := req.NowUnix
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	if req.InviteeUserID <= 0 {
		return nil, nil, errors.New("invalid invitee user id")
	}
	normalizedCode, ok := NormalizeAppReferralCode(req.Code)
	if !ok {
		return nil, nil, ErrAppReferralCodeInvalid
	}

	campaign, err := GetActiveAppReferralCampaign(ctx, nowUnix)
	if err != nil {
		return nil, nil, err
	}
	if campaign == nil {
		return nil, nil, ErrAppReferralNoActiveCampaign
	}

	var refCode AppReferralCode
	if err := DB.WithContext(ctx).Where("code = ?", normalizedCode).First(&refCode).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil, ErrAppReferralCodeNotFound
		}
		return nil, nil, err
	}
	if refCode.UserID == req.InviteeUserID {
		return nil, nil, ErrAppReferralSelfInvite
	}

	var binding AppReferralBinding
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock both users in ascending order BEFORE any plain reads so MySQL
		// REPEATABLE READ snapshots and PostgreSQL locks serialize mutual invites.
		firstLockID := min(req.InviteeUserID, refCode.UserID)
		secondLockID := max(req.InviteeUserID, refCode.UserID)
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := appBillingSQLiteWriteLock(tx, firstLockID); err != nil {
				return err
			}
			if secondLockID != firstLockID {
				if err := appBillingSQLiteWriteLock(tx, secondLockID); err != nil {
					return err
				}
			}
		} else {
			var lockUsers []User
			if err := lockForUpdate(tx).Select("id").Where("id IN ?", []int{firstLockID, secondLockID}).Order("id ASC").Find(&lockUsers).Error; err != nil {
				return err
			}
		}

		var invitee User
		if err := lockForUpdate(tx).Select("id", "created_at", "status").First(&invitee, req.InviteeUserID).Error; err != nil {
			return err
		}
		bindWindow := campaign.BindWindowSeconds
		if bindWindow <= 0 {
			bindWindow = int64(setting.AppReferralDefaultBindWindowHours()) * 3600
		}
		if invitee.CreatedAt <= 0 || nowUnix-invitee.CreatedAt > bindWindow {
			return ErrAppReferralBindWindowExpired
		}

		var existingRows []AppReferralBinding
		if err := lockForUpdate(tx).Select("id").
			Where("campaign_code = ? AND invitee_user_id = ?", campaign.Code, req.InviteeUserID).
			Limit(1).Find(&existingRows).Error; err != nil {
			return err
		}
		if len(existingRows) > 0 {
			return ErrAppReferralAlreadyBound
		}

		var reverseRows []AppReferralBinding
		if err := lockForUpdate(tx).Select("id").
			Where("campaign_code = ? AND inviter_user_id = ? AND invitee_user_id = ?", campaign.Code, req.InviteeUserID, refCode.UserID).
			Limit(1).Find(&reverseRows).Error; err != nil {
			return err
		}
		if len(reverseRows) > 0 {
			return ErrAppReferralMutualInvite
		}

		digests, err := loadUserReferralIdentityDigests(tx, req.InviteeUserID, salt)
		if err != nil {
			return err
		}
		unclaimed, err := checkIdentityDigestsUnclaimed(tx, campaign.Code, digests, 0)
		if err != nil {
			return err
		}
		if !unclaimed {
			return ErrAppReferralIdentityReused
		}

		inviterDeviceHash := strings.TrimSpace(refCode.LastDeviceHash)
		if inviterDeviceHash == "" {
			inviterDeviceHash, err = lookupInviterDeviceHash(tx, refCode.UserID)
			if err != nil {
				return err
			}
		}
		inviteeDeviceHash := strings.TrimSpace(req.InviteeDeviceHash)
		deviceOK, err := checkReferralDeviceEligible(tx, campaign.Code, refCode.UserID, req.InviteeUserID, inviterDeviceHash, inviteeDeviceHash, nowUnix)
		if err != nil {
			return err
		}
		if !deviceOK {
			return ErrAppReferralDeviceAbuse
		}

		binding = AppReferralBinding{
			CampaignCode:      campaign.Code,
			InviterUserID:     refCode.UserID,
			InviteeUserID:     req.InviteeUserID,
			ReferralCode:      normalizedCode,
			Status:            AppReferralBindingStatusPending,
			InviterDeviceHash: inviterDeviceHash,
			InviteeDeviceHash: inviteeDeviceHash,
			BoundAt:           nowUnix,
			CreatedAt:         nowUnix,
			UpdatedAt:         nowUnix,
		}
		createRes := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&binding)
		if createRes.Error != nil {
			return createRes.Error
		}
		if createRes.RowsAffected == 0 {
			return ErrAppReferralAlreadyBound
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	// Reverse-order activation: if the new user already completed their first
	// portrait or paid task before binding inside the 24h window, settle now.
	triggerKind, triggerRef, activated, actErr := findExistingActivationForInvitee(ctx, req.InviteeUserID)
	if actErr != nil {
		common.SysError("app referral activation probe failed after bind: " + actErr.Error())
		return &binding, nil, nil
	}
	if !activated {
		return &binding, nil, nil
	}
	settleRes, settleErr := SettlePendingAppReferralForInvitee(ctx, req.InviteeUserID, triggerKind, triggerRef)
	if settleErr != nil {
		common.SysError("app referral immediate settlement failed after bind: " + settleErr.Error())
		return &binding, nil, nil
	}
	if settleRes != nil && settleRes.Binding != nil {
		return settleRes.Binding, settleRes, nil
	}
	return &binding, settleRes, nil
}

func SettlePendingAppReferralForInvitee(ctx context.Context, inviteeUserID int, triggerKind, triggerRef string) (*AppReferralSettleResult, error) {
	if !setting.IsAppReferralEnabled() || inviteeUserID <= 0 {
		return nil, nil
	}
	salt := setting.AppReferralIdentityHashSalt()
	if salt == "" {
		return nil, ErrAppReferralSaltMissing
	}
	var probe AppReferralBinding
	if err := DB.WithContext(ctx).
		Select("id", "campaign_code", "inviter_user_id", "invitee_user_id").
		Where("invitee_user_id = ? AND status = ?", inviteeUserID, AppReferralBindingStatusPending).
		Order("id DESC").
		First(&probe).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}

	nowUnix := time.Now().Unix()
	var result AppReferralSettleResult

	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Deterministic lock ordering: campaign -> binding -> wallets (ascending user_id).
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			firstID := min(probe.InviterUserID, probe.InviteeUserID)
			secondID := max(probe.InviterUserID, probe.InviteeUserID)
			if err := appBillingSQLiteWriteLock(tx, firstID); err != nil {
				return err
			}
			if secondID != firstID {
				if err := appBillingSQLiteWriteLock(tx, secondID); err != nil {
					return err
				}
			}
		}

		var campaign AppReferralCampaign
		if err := lockForUpdate(tx).Where("code = ?", probe.CampaignCode).First(&campaign).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}

		var binding AppReferralBinding
		if err := lockForUpdate(tx).Where("id = ?", probe.ID).First(&binding).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if binding.Status != AppReferralBindingStatusPending {
			result.Binding = &binding
			return nil
		}

		rejectBinding := func(reason string) error {
			binding.Status = AppReferralBindingStatusRejected
			binding.RejectReason = reason
			binding.TriggerKind = triggerKind
			binding.TriggerRef = triggerRef
			binding.UpdatedAt = nowUnix
			if err := tx.Model(&AppReferralBinding{}).Where("id = ?", binding.ID).Updates(map[string]any{
				"status":        binding.Status,
				"reject_reason": binding.RejectReason,
				"trigger_kind":  binding.TriggerKind,
				"trigger_ref":   binding.TriggerRef,
				"updated_at":    binding.UpdatedAt,
			}).Error; err != nil {
				return err
			}
			result.Binding = &binding
			result.Rejected = true
			result.RejectReason = reason
			return nil
		}

		if binding.InviterUserID == binding.InviteeUserID {
			return rejectBinding(AppReferralRejectSelfOrMutual)
		}
		var reverseRows []AppReferralBinding
		if err := lockForUpdate(tx).Select("id").
			Where("campaign_code = ? AND inviter_user_id = ? AND invitee_user_id = ?",
				campaign.Code, binding.InviteeUserID, binding.InviterUserID).
			Limit(1).Find(&reverseRows).Error; err != nil {
			return err
		}
		if len(reverseRows) > 0 {
			return rejectBinding(AppReferralRejectSelfOrMutual)
		}
		if !campaign.IsWithinSchedule(nowUnix) {
			return rejectBinding(AppReferralRejectCampaignInactive)
		}
		if !campaign.HasBudgetForPair() {
			return rejectBinding(AppReferralRejectBudgetExhausted)
		}
		if campaign.MaxRewardsPerInviter > 0 {
			var inviterRewarded int64
			if err := tx.Model(&AppReferralBinding{}).
				Where("campaign_code = ? AND inviter_user_id = ? AND status = ?", campaign.Code, binding.InviterUserID, AppReferralBindingStatusRewarded).
				Count(&inviterRewarded).Error; err != nil {
				return err
			}
			if inviterRewarded >= int64(campaign.MaxRewardsPerInviter) {
				return rejectBinding(AppReferralRejectInviterCapReached)
			}
		}

		digests, err := loadUserReferralIdentityDigests(tx, binding.InviteeUserID, salt)
		if err != nil {
			return err
		}
		unclaimed, err := checkIdentityDigestsUnclaimed(tx, campaign.Code, digests, binding.ID)
		if err != nil {
			return err
		}
		if !unclaimed {
			return rejectBinding(AppReferralRejectIdentityReused)
		}

		inviterDeviceHash := strings.TrimSpace(binding.InviterDeviceHash)
		if inviterDeviceHash == "" {
			inviterDeviceHash, err = lookupInviterDeviceHash(tx, binding.InviterUserID)
			if err != nil {
				return err
			}
		}
		deviceOK, err := checkReferralDeviceEligible(tx, campaign.Code, binding.InviterUserID, binding.InviteeUserID, inviterDeviceHash, binding.InviteeDeviceHash, nowUnix)
		if err != nil {
			return err
		}
		if !deviceOK {
			return rejectBinding(AppReferralRejectDeviceAbuse)
		}

		// Claim identity digests BEFORE mutating wallets or campaign budget so a
		// concurrent unique violation rolls back cleanly without partial credits
		// or aborting a PostgreSQL transaction.
		for _, digest := range digests {
			claim := AppReferralIdentityClaim{
				CampaignCode: campaign.Code,
				IdentityHash: digest.Hash,
				Provider:     digest.Provider,
				FirstUserID:  binding.InviteeUserID,
				BindingID:    binding.ID,
				CreatedAt:    nowUnix,
			}
			claimRes := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&claim)
			if claimRes.Error != nil {
				return claimRes.Error
			}
			if claimRes.RowsAffected == 0 {
				return errReferralClaimConflict
			}
		}

		// Lock and credit both AppCreditWallets in canonical ascending user_id order.
		firstID := min(binding.InviterUserID, binding.InviteeUserID)
		secondID := max(binding.InviterUserID, binding.InviteeUserID)
		for _, uid := range []int{firstID, secondID} {
			if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&AppCreditWallet{
				UserID:    uid,
				UpdatedAt: nowUnix,
			}).Error; err != nil {
				return err
			}
			var wallet AppCreditWallet
			if err := lockForUpdate(tx).Where("user_id = ?", uid).First(&wallet).Error; err != nil {
				return err
			}
			credit := campaign.InviteeRewardQuota
			if uid == binding.InviterUserID {
				credit = campaign.InviterRewardQuota
			}
			if credit > 0 {
				if err := tx.Model(&AppCreditWallet{}).Where("id = ?", wallet.ID).Updates(map[string]any{
					"permanent_quota": gorm.Expr("permanent_quota + ?", credit),
					"updated_at":      nowUnix,
				}).Error; err != nil {
					return err
				}
			}
		}

		pairQuota := campaign.PairRewardQuota()
		if pairQuota > 0 {
			if err := tx.Model(&AppReferralCampaign{}).Where("id = ?", campaign.ID).Updates(map[string]any{
				"spent_budget_quota": gorm.Expr("spent_budget_quota + ?", pairQuota),
				"updated_at":         nowUnix,
			}).Error; err != nil {
				return err
			}
		}

		binding.Status = AppReferralBindingStatusRewarded
		binding.TriggerKind = triggerKind
		binding.TriggerRef = triggerRef
		binding.InviterRewardQuota = campaign.InviterRewardQuota
		binding.InviteeRewardQuota = campaign.InviteeRewardQuota
		binding.InviterDeviceHash = inviterDeviceHash
		binding.RewardedAt = nowUnix
		binding.UpdatedAt = nowUnix
		if err := tx.Model(&AppReferralBinding{}).Where("id = ?", binding.ID).Updates(map[string]any{
			"status":               binding.Status,
			"trigger_kind":         binding.TriggerKind,
			"trigger_ref":          binding.TriggerRef,
			"inviter_reward_quota": binding.InviterRewardQuota,
			"invitee_reward_quota": binding.InviteeRewardQuota,
			"inviter_device_hash":  binding.InviterDeviceHash,
			"rewarded_at":          binding.RewardedAt,
			"updated_at":           binding.UpdatedAt,
		}).Error; err != nil {
			return err
		}

		result.Binding = &binding
		result.Rewarded = true
		result.InviterRewardQuota = campaign.InviterRewardQuota
		result.InviteeRewardQuota = campaign.InviteeRewardQuota
		return nil
	})
	if errors.Is(err, errReferralClaimConflict) {
		var rejected AppReferralBinding
		if updateErr := DB.WithContext(ctx).Model(&AppReferralBinding{}).
			Where("id = ? AND status = ?", probe.ID, AppReferralBindingStatusPending).
			Updates(map[string]any{
				"status":        AppReferralBindingStatusRejected,
				"reject_reason": AppReferralRejectIdentityReused,
				"trigger_kind":  triggerKind,
				"trigger_ref":   triggerRef,
				"updated_at":    nowUnix,
			}).Error; updateErr != nil {
			return nil, updateErr
		}
		if findErr := DB.WithContext(ctx).First(&rejected, probe.ID).Error; findErr != nil {
			return nil, findErr
		}
		return &AppReferralSettleResult{
			Binding:      &rejected,
			Rejected:     rejected.Status == AppReferralBindingStatusRejected,
			RejectReason: rejected.RejectReason,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	if result.Binding == nil {
		return nil, nil
	}
	return &result, nil
}

// TrySettlePendingAppReferral runs referral reward settlement as a non-fatal
// post-commit hook so primary task billing is never rolled back.
func TrySettlePendingAppReferral(ctx context.Context, inviteeUserID int, triggerKind, triggerRef string) {
	if _, err := SettlePendingAppReferralForInvitee(ctx, inviteeUserID, triggerKind, triggerRef); err != nil {
		common.SysError("app referral post-settle hook failed: " + err.Error())
	}
}

// ReconcilePendingAppReferralForUser opportunistically settles a pending
// referral if the invitee already completed an onboarding portrait or paid task.
func ReconcilePendingAppReferralForUser(ctx context.Context, userID int) {
	if !setting.IsAppReferralEnabled() || setting.AppReferralIdentityHashSalt() == "" || userID <= 0 {
		return
	}
	var count int64
	if err := DB.WithContext(ctx).Model(&AppReferralBinding{}).
		Where("invitee_user_id = ? AND status = ?", userID, AppReferralBindingStatusPending).
		Count(&count).Error; err != nil || count == 0 {
		return
	}
	triggerKind, triggerRef, activated, err := findExistingActivationForInvitee(ctx, userID)
	if err != nil || !activated {
		return
	}
	TrySettlePendingAppReferral(ctx, userID, triggerKind, triggerRef)
}
