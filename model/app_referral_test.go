package model

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func openAppReferralTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "app-referral.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	prevDB, prevMain, prevLog := DB, common.MainDatabaseType(), common.LogDatabaseType()
	DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	restoreCfg := setting.SetAppReferralConfigOverride(&setting.AppReferralConfig{
		Enabled:                true,
		IdentityHashSalt:       "unit-test-referral-salt-only",
		DefaultBindWindowHours: 24,
		DeviceWindowDays:       30,
		LandingBaseURL:         "https://xingjingpai.pages.dev",
	})
	t.Cleanup(func() {
		restoreCfg()
		DB = prevDB
		common.SetDatabaseTypes(prevMain, prevLog)
	})
	models := []any{
		&User{},
		&UserAuthIdentity{},
		&AppCreditWallet{},
		&AppSubscription{},
		&AppQuotaReservation{},
		&AppOnboardingGrant{},
		&AppBenefitCounter{},
		&AppReferralCampaign{},
		&AppReferralCode{},
		&AppReferralBinding{},
		&AppReferralIdentityClaim{},
	}
	require.NoError(t, db.AutoMigrate(models...))
	require.NoError(t, db.AutoMigrate(models...))
	return db
}

func seedActiveReferralCampaign(t *testing.T, code string, rewardQuota int64, maxPerInviter int, totalBudgetQuota int64) *AppReferralCampaign {
	t.Helper()
	now := time.Now().Unix()
	camp, err := UpsertAppReferralCampaign(context.Background(), UpsertAppReferralCampaignInput{
		Code:                 code,
		Title:                "星镜拍邀请好友得星钻",
		Status:               AppReferralCampaignStatusActive,
		InviterRewardQuota:   rewardQuota,
		InviteeRewardQuota:   rewardQuota,
		MaxRewardsPerInviter: maxPerInviter,
		TotalBudgetQuota:     totalBudgetQuota,
		BindWindowSeconds:    24 * 3600,
		StartsAt:             now - 3600,
		EndsAt:               now + 7*24*3600,
	})
	require.NoError(t, err)
	return camp
}

func TestAppReferralCodeNormalizationAndUniqueness(t *testing.T) {
	openAppReferralTestDB(t)
	ctx := context.Background()

	code, ok := NormalizeAppReferralCode(" abcd-2345 ")
	assert.True(t, ok)
	assert.Equal(t, "ABCD2345", code)

	for _, bad := range []string{"", "ABC", "ABCD0123", "ABCDIO23", "ABCDL234", "ABCD23456"} {
		_, valid := NormalizeAppReferralCode(bad)
		assert.False(t, valid, "expected %q to be rejected", bad)
	}

	c1, err := EnsureAppReferralCode(ctx, 1)
	require.NoError(t, err)
	assert.Len(t, c1.Code, AppReferralCodeLength)
	c1Again, err := EnsureAppReferralCode(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, c1.Code, c1Again.Code)
}

func TestAppReferralForwardOnboardingPortraitFlowAndIdempotency(t *testing.T) {
	db := openAppReferralTestDB(t)
	ctx := context.Background()
	now := time.Now().Unix()
	seedActiveReferralCampaign(t, "starmiro_launch_2026", AppReferralDefaultRewardQuota, AppReferralDefaultMaxPerInviter, AppReferralDefaultTotalBudgetQuota)

	inviter := &User{Id: 10, Username: "inviter10", AffCode: "i10", Status: common.UserStatusEnabled, CreatedAt: now - 7200}
	invitee := &User{Id: 20, Username: "invitee20", AffCode: "i20", Status: common.UserStatusEnabled, CreatedAt: now - 1800}
	require.NoError(t, db.Create(inviter).Error)
	require.NoError(t, db.Create(invitee).Error)
	require.NoError(t, db.Create(&UserAuthIdentity{UserId: invitee.Id, Provider: AuthIdentityProviderPhone, Subject: "+8613800000020", VerifiedAt: now}).Error)

	refCode, err := EnsureAppReferralCode(ctx, inviter.Id)
	require.NoError(t, err)

	binding, settleRes, err := BindAppReferralCode(ctx, BindAppReferralRequest{
		InviteeUserID:     invitee.Id,
		Code:              refCode.Code,
		InviteeDeviceHash: "dev-invitee-20",
		NowUnix:           now,
	})
	require.NoError(t, err)
	assert.Nil(t, settleRes)
	assert.Equal(t, AppReferralBindingStatusPending, binding.Status)

	// Free onboarding portrait reserves then settles -> auto-rewards both permanent wallets!
	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "resv-onb-20",
		UserID:         invitee.Id,
		TaskID:         "task-onb-20",
		ModelName:      "gpt-image-2.6",
		Amount:         100000,
		BenefitCandidate: &dto.AppBenefitCandidate{
			Kind:       dto.AppBenefitFreeSingleView1K,
			Strict:     true,
			DeviceHash: "dev-invitee-20",
		},
		NowUnix: now,
	})
	require.NoError(t, err)

	// Before settlement completes, wallets are still 0.
	var inviterW, inviteeW AppCreditWallet
	assert.ErrorIs(t, db.Where("user_id = ?", inviter.Id).First(&inviterW).Error, gorm.ErrRecordNotFound)

	// Simulate concurrent settlement calls -> must credit exactly once!
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = SettleAppBillingReservation(ctx, "resv-onb-20", 0, false)
		}()
	}
	wg.Wait()

	require.NoError(t, db.Where("user_id = ?", inviter.Id).First(&inviterW).Error)
	require.NoError(t, db.Where("user_id = ?", invitee.Id).First(&inviteeW).Error)
	assert.Equal(t, AppReferralDefaultRewardQuota, inviterW.PermanentQuota)
	assert.Equal(t, AppReferralDefaultRewardQuota, inviteeW.PermanentQuota)

	var updatedBinding AppReferralBinding
	require.NoError(t, db.First(&updatedBinding, binding.ID).Error)
	assert.Equal(t, AppReferralBindingStatusRewarded, updatedBinding.Status)
	assert.Equal(t, AppReferralTriggerOnboardingPortrait, updatedBinding.TriggerKind)

	var camp AppReferralCampaign
	require.NoError(t, db.Where("code = ?", "starmiro_launch_2026").First(&camp).Error)
	assert.Equal(t, 2*AppReferralDefaultRewardQuota, camp.SpentBudgetQuota)
}

func TestAppReferralRefundDoesNotReward(t *testing.T) {
	db := openAppReferralTestDB(t)
	ctx := context.Background()
	now := time.Now().Unix()
	seedActiveReferralCampaign(t, "starmiro_refund_test", AppReferralDefaultRewardQuota, AppReferralDefaultMaxPerInviter, AppReferralDefaultTotalBudgetQuota)

	inviter := &User{Id: 11, Username: "inviter11", AffCode: "i11", Status: common.UserStatusEnabled, CreatedAt: now - 7200}
	invitee := &User{Id: 21, Username: "invitee21", AffCode: "i21", Status: common.UserStatusEnabled, CreatedAt: now - 1200}
	require.NoError(t, db.Create(inviter).Error)
	require.NoError(t, db.Create(invitee).Error)
	refCode, err := EnsureAppReferralCode(ctx, inviter.Id)
	require.NoError(t, err)

	binding, _, err := BindAppReferralCode(ctx, BindAppReferralRequest{
		InviteeUserID:     invitee.Id,
		Code:              refCode.Code,
		InviteeDeviceHash: "dev-invitee-21",
		NowUnix:           now,
	})
	require.NoError(t, err)

	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "resv-refund-21",
		UserID:         invitee.Id,
		TaskID:         "task-refund-21",
		ModelName:      "gpt-image-2.6",
		Amount:         100000,
		BenefitCandidate: &dto.AppBenefitCandidate{
			Kind:       dto.AppBenefitFreeSingleView1K,
			Strict:     true,
			DeviceHash: "dev-invitee-21",
		},
		NowUnix: now,
	})
	require.NoError(t, err)

	_, err = RefundAppBillingReservation(ctx, "resv-refund-21")
	require.NoError(t, err)

	var got AppReferralBinding
	require.NoError(t, db.First(&got, binding.ID).Error)
	assert.Equal(t, AppReferralBindingStatusPending, got.Status)
}

func TestAppReferralReverseBindAfterActivationAndAbuseGuards(t *testing.T) {
	db := openAppReferralTestDB(t)
	ctx := context.Background()
	now := time.Now().Unix()
	seedActiveReferralCampaign(t, "starmiro_guards", AppReferralDefaultRewardQuota, 1, 2*AppReferralDefaultRewardQuota)

	inviter := &User{Id: 100, Username: "inviter100", AffCode: "i100", Status: common.UserStatusEnabled, CreatedAt: now - 48*3600}
	invitee := &User{Id: 101, Username: "invitee101", AffCode: "i101", Status: common.UserStatusEnabled, CreatedAt: now - 3600}
	oldUser := &User{Id: 102, Username: "old102", AffCode: "i102", Status: common.UserStatusEnabled, CreatedAt: now - 25*3600}
	secondInvitee := &User{Id: 103, Username: "invitee103", AffCode: "i103", Status: common.UserStatusEnabled, CreatedAt: now - 600}
	require.NoError(t, db.Create(inviter).Error)
	require.NoError(t, db.Create(invitee).Error)
	require.NoError(t, db.Create(oldUser).Error)
	require.NoError(t, db.Create(secondInvitee).Error)
	require.NoError(t, db.Create(&UserAuthIdentity{UserId: invitee.Id, Provider: AuthIdentityProviderPhone, Subject: "+8613900000101", VerifiedAt: now}).Error)

	// Record inviter device hash to verify same-device rejection.
	invCode, err := EnsureAppReferralCode(ctx, inviter.Id)
	require.NoError(t, err)
	RecordAppReferralCodeDeviceHash(ctx, inviter.Id, "dev-inviter-same")

	// Self-invite rejected.
	_, _, err = BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: inviter.Id, Code: invCode.Code, NowUnix: now})
	assert.ErrorIs(t, err, ErrAppReferralSelfInvite)

	// Expired 24h window rejected.
	_, _, err = BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: oldUser.Id, Code: invCode.Code, NowUnix: now})
	assert.ErrorIs(t, err, ErrAppReferralBindWindowExpired)

	// Same device as inviter rejected.
	_, _, err = BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: invitee.Id, Code: invCode.Code, InviteeDeviceHash: "dev-inviter-same", NowUnix: now})
	assert.ErrorIs(t, err, ErrAppReferralDeviceAbuse)

	// Invitee already finished onboarding portrait BEFORE binding within 24h -> immediate reward!
	require.NoError(t, db.Create(&AppOnboardingGrant{
		UserID:     invitee.Id,
		GrantKind:  AppOnboardingGrantKindSingleView1K,
		Status:     AppOnboardingStatusConsumed,
		DeviceHash: "dev-invitee-101",
		ConsumedAt: now - 300,
		CreatedAt:  now - 300,
		UpdatedAt:  now - 300,
	}).Error)

	binding, settleRes, err := BindAppReferralCode(ctx, BindAppReferralRequest{
		InviteeUserID:     invitee.Id,
		Code:              invCode.Code,
		InviteeDeviceHash: "dev-invitee-101",
		NowUnix:           now,
	})
	require.NoError(t, err)
	require.NotNil(t, settleRes)
	assert.True(t, settleRes.Rewarded)
	assert.Equal(t, AppReferralBindingStatusRewarded, binding.Status)

	// Mutual invite rejected.
	inviteeCode, err := EnsureAppReferralCode(ctx, invitee.Id)
	require.NoError(t, err)
	freshInviter := &User{Id: 104, Username: "fresh104", AffCode: "i104", Status: common.UserStatusEnabled, CreatedAt: now - 600}
	require.NoError(t, db.Create(freshInviter).Error)
	// Backdating inviter within window specifically to verify mutual guard.
	require.NoError(t, db.Model(&User{}).Where("id = ?", inviter.Id).Update("created_at", now-600).Error)
	_, _, err = BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: inviter.Id, Code: inviteeCode.Code, NowUnix: now})
	assert.ErrorIs(t, err, ErrAppReferralMutualInvite)

	// Reused device within 30 days rejected.
	_, _, err = BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: secondInvitee.Id, Code: invCode.Code, InviteeDeviceHash: "dev-invitee-101", NowUnix: now})
	assert.ErrorIs(t, err, ErrAppReferralDeviceAbuse)

	// Deleted & recreated account with same phone identity rejected by surviving claim hash.
	require.NoError(t, db.Where("user_id = ?", invitee.Id).Delete(&UserAuthIdentity{}).Error)
	recreated := &User{Id: 105, Username: "recreated105", AffCode: "i105", Status: common.UserStatusEnabled, CreatedAt: now - 100}
	require.NoError(t, db.Create(recreated).Error)
	require.NoError(t, db.Create(&UserAuthIdentity{UserId: recreated.Id, Provider: AuthIdentityProviderPhone, Subject: "+8613900000101", VerifiedAt: now}).Error)
	_, _, err = BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: recreated.Id, Code: invCode.Code, InviteeDeviceHash: "dev-recreated-105", NowUnix: now})
	assert.ErrorIs(t, err, ErrAppReferralIdentityReused)

	// Inviter cap (1) and total budget (2*reward) enforced on settlement of another pending binding.
	third := &User{Id: 106, Username: "third106", AffCode: "i106", Status: common.UserStatusEnabled, CreatedAt: now - 100}
	require.NoError(t, db.Create(third).Error)
	b3, _, err := BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: third.Id, Code: invCode.Code, InviteeDeviceHash: "dev-third-106", NowUnix: now})
	require.NoError(t, err)
	res3, err := SettlePendingAppReferralForInvitee(ctx, third.Id, AppReferralTriggerFirstPaidTask, fmt.Sprintf("resv-%d", third.Id))
	require.NoError(t, err)
	require.NotNil(t, res3)
	assert.True(t, res3.Rejected)
	assert.Equal(t, AppReferralRejectBudgetExhausted, res3.RejectReason)
	var got3 AppReferralBinding
	require.NoError(t, db.First(&got3, b3.ID).Error)
	assert.Equal(t, AppReferralBindingStatusRejected, got3.Status)
}

func TestAppReferralInviterCapReached(t *testing.T) {
	db := openAppReferralTestDB(t)
	ctx := context.Background()
	now := time.Now().Unix()
	seedActiveReferralCampaign(t, "starmiro_cap", AppReferralDefaultRewardQuota, 1, 100*AppReferralDefaultRewardQuota)

	inviter := &User{Id: 200, Username: "inviter200", AffCode: "i200", Status: common.UserStatusEnabled, CreatedAt: now - 7200}
	first := &User{Id: 201, Username: "first201", AffCode: "i201", Status: common.UserStatusEnabled, CreatedAt: now - 1000}
	second := &User{Id: 202, Username: "second202", AffCode: "i202", Status: common.UserStatusEnabled, CreatedAt: now - 1000}
	require.NoError(t, db.Create(inviter).Error)
	require.NoError(t, db.Create(first).Error)
	require.NoError(t, db.Create(second).Error)

	code, err := EnsureAppReferralCode(ctx, inviter.Id)
	require.NoError(t, err)

	_, _, err = BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: first.Id, Code: code.Code, InviteeDeviceHash: "d-201", NowUnix: now})
	require.NoError(t, err)
	r1, err := SettlePendingAppReferralForInvitee(ctx, first.Id, AppReferralTriggerFirstPaidTask, "r-201")
	require.NoError(t, err)
	assert.True(t, r1.Rewarded)

	_, _, err = BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: second.Id, Code: code.Code, InviteeDeviceHash: "d-202", NowUnix: now})
	require.NoError(t, err)
	r2, err := SettlePendingAppReferralForInvitee(ctx, second.Id, AppReferralTriggerFirstPaidTask, "r-202")
	require.NoError(t, err)
	assert.True(t, r2.Rejected)
	assert.Equal(t, AppReferralRejectInviterCapReached, r2.RejectReason)
}

func TestAppReferralDefaultConstantsAndInviterCapOfThree(t *testing.T) {
	assert.Equal(t, int64(2_500_000), AppReferralDefaultRewardQuota)
	assert.Equal(t, 3, AppReferralDefaultMaxPerInviter)

	db := openAppReferralTestDB(t)
	ctx := context.Background()
	now := time.Now().Unix()
	seedActiveReferralCampaign(t, "starmiro_default_cap", AppReferralDefaultRewardQuota, AppReferralDefaultMaxPerInviter, AppReferralDefaultTotalBudgetQuota)

	inviter := &User{Id: 210, Username: "inviter210", AffCode: "i210", Status: common.UserStatusEnabled, CreatedAt: now - 7200}
	require.NoError(t, db.Create(inviter).Error)
	code, err := EnsureAppReferralCode(ctx, inviter.Id)
	require.NoError(t, err)

	for i := 1; i <= 3; i++ {
		uid := 210 + i
		u := &User{Id: uid, Username: fmt.Sprintf("invitee%d", uid), AffCode: fmt.Sprintf("i%d", uid), Status: common.UserStatusEnabled, CreatedAt: now - 1000}
		require.NoError(t, db.Create(u).Error)
		_, _, err = BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: uid, Code: code.Code, InviteeDeviceHash: fmt.Sprintf("d-%d", uid), NowUnix: now})
		require.NoError(t, err)
		res, err := SettlePendingAppReferralForInvitee(ctx, uid, AppReferralTriggerFirstPaidTask, fmt.Sprintf("r-%d", uid))
		require.NoError(t, err)
		require.NotNil(t, res)
		assert.True(t, res.Rewarded)
		assert.Equal(t, int64(2_500_000), res.InviterRewardQuota)
		assert.Equal(t, int64(2_500_000), res.InviteeRewardQuota)
	}

	var inviterW AppCreditWallet
	require.NoError(t, db.Where("user_id = ?", inviter.Id).First(&inviterW).Error)
	assert.Equal(t, int64(3)*AppReferralDefaultRewardQuota, inviterW.PermanentQuota)

	fourth := &User{Id: 214, Username: "invitee214", AffCode: "i214", Status: common.UserStatusEnabled, CreatedAt: now - 1000}
	require.NoError(t, db.Create(fourth).Error)
	_, _, err = BindAppReferralCode(ctx, BindAppReferralRequest{InviteeUserID: fourth.Id, Code: code.Code, InviteeDeviceHash: "d-214", NowUnix: now})
	require.NoError(t, err)
	r4, err := SettlePendingAppReferralForInvitee(ctx, fourth.Id, AppReferralTriggerFirstPaidTask, "r-214")
	require.NoError(t, err)
	require.NotNil(t, r4)
	assert.True(t, r4.Rejected)
	assert.Equal(t, AppReferralRejectInviterCapReached, r4.RejectReason)
}

func TestAppReferralClaimConflictRollsBackWithoutCreditingWallets(t *testing.T) {
	db := openAppReferralTestDB(t)
	ctx := context.Background()
	now := time.Now().Unix()
	camp := seedActiveReferralCampaign(t, "starmiro_claim_race", AppReferralDefaultRewardQuota, AppReferralDefaultMaxPerInviter, AppReferralDefaultTotalBudgetQuota)

	inviter := &User{Id: 300, Username: "inviter300", AffCode: "i300", Status: common.UserStatusEnabled, CreatedAt: now - 7200}
	invitee := &User{Id: 301, Username: "invitee301", AffCode: "i301", Status: common.UserStatusEnabled, CreatedAt: now - 600}
	require.NoError(t, db.Create(inviter).Error)
	require.NoError(t, db.Create(invitee).Error)
	require.NoError(t, db.Create(&UserAuthIdentity{UserId: invitee.Id, Provider: AuthIdentityProviderPhone, Subject: "+8613700000301", VerifiedAt: now}).Error)

	code, err := EnsureAppReferralCode(ctx, inviter.Id)
	require.NoError(t, err)
	binding, _, err := BindAppReferralCode(ctx, BindAppReferralRequest{
		InviteeUserID:     invitee.Id,
		Code:              code.Code,
		InviteeDeviceHash: "d-301",
		NowUnix:           now,
	})
	require.NoError(t, err)

	// Simulate a racing identity claim inserted after bind and before settlement.
	digest, err := HashAppReferralIdentity(setting.AppReferralIdentityHashSalt(), AuthIdentityProviderPhone, "+8613700000301")
	require.NoError(t, err)
	require.NoError(t, db.Create(&AppReferralIdentityClaim{
		CampaignCode: camp.Code,
		IdentityHash: digest,
		Provider:     AuthIdentityProviderPhone,
		FirstUserID:  999,
		BindingID:    9999,
		CreatedAt:    now,
	}).Error)

	// Directly invoke the transaction path with claim conflict via SettlePendingAppReferralForInvitee.
	// Note: pre-check catches existing claim and cleanly rejects without crediting.
	res, err := SettlePendingAppReferralForInvitee(ctx, invitee.Id, AppReferralTriggerFirstPaidTask, "race-301")
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.True(t, res.Rejected)
	assert.Equal(t, AppReferralRejectIdentityReused, res.RejectReason)

	var gotBinding AppReferralBinding
	require.NoError(t, db.First(&gotBinding, binding.ID).Error)
	assert.Equal(t, AppReferralBindingStatusRejected, gotBinding.Status)
	assert.Equal(t, AppReferralRejectIdentityReused, gotBinding.RejectReason)

	var inviterW, inviteeW AppCreditWallet
	assert.ErrorIs(t, db.Where("user_id = ?", inviter.Id).First(&inviterW).Error, gorm.ErrRecordNotFound)
	assert.ErrorIs(t, db.Where("user_id = ?", invitee.Id).First(&inviteeW).Error, gorm.ErrRecordNotFound)

	var gotCamp AppReferralCampaign
	require.NoError(t, db.Where("code = ?", camp.Code).First(&gotCamp).Error)
	assert.Equal(t, int64(0), gotCamp.SpentBudgetQuota)
}

func TestAppReferralIgnoresResearchReservations(t *testing.T) {
	db := openAppReferralTestDB(t)
	ctx := context.Background()
	now := time.Now().Unix()
	seedActiveReferralCampaign(t, "starmiro_research_ignore", AppReferralDefaultRewardQuota, AppReferralDefaultMaxPerInviter, AppReferralDefaultTotalBudgetQuota)

	inviter := &User{Id: 400, Username: "inviter400", AffCode: "i400", Status: common.UserStatusEnabled, CreatedAt: now - 7200}
	liveInvitee := &User{Id: 401, Username: "invitee401", AffCode: "i401", Status: common.UserStatusEnabled, CreatedAt: now - 600}
	retroInvitee := &User{Id: 402, Username: "invitee402", AffCode: "i402", Status: common.UserStatusEnabled, CreatedAt: now - 600}
	for _, u := range []*User{inviter, liveInvitee, retroInvitee} {
		require.NoError(t, db.Create(u).Error)
		require.NoError(t, db.Create(&AppCreditWallet{UserID: u.Id, PermanentQuota: 100_000, UpdatedAt: now}).Error)
	}
	code, err := EnsureAppReferralCode(ctx, inviter.Id)
	require.NoError(t, err)

	// 1. Live settlement of a :research reservation (both delta==0 and delta>0) must not reward.
	liveBinding, _, err := BindAppReferralCode(ctx, BindAppReferralRequest{
		InviteeUserID: liveInvitee.Id, Code: code.Code, InviteeDeviceHash: "d-401", NowUnix: now,
	})
	require.NoError(t, err)
	assert.Equal(t, AppReferralBindingStatusPending, liveBinding.Status)

	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "req-401-eq:research", UserID: liveInvitee.Id, ModelName: "douyin-video", Amount: 5000, NowUnix: now,
	})
	require.NoError(t, err)
	_, err = SettleAppBillingReservation(ctx, "req-401-eq:research", 5000, false)
	require.NoError(t, err)

	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "req-401-delta:research", UserID: liveInvitee.Id, ModelName: "douyin-video", Amount: 5000, NowUnix: now,
	})
	require.NoError(t, err)
	_, err = SettleAppBillingReservation(ctx, "req-401-delta:research", 6000, false)
	require.NoError(t, err)

	var reloadedLive AppReferralBinding
	require.NoError(t, db.First(&reloadedLive, liveBinding.ID).Error)
	assert.Equal(t, AppReferralBindingStatusPending, reloadedLive.Status)

	// 2. Retroactive detection on bind must also ignore settled :research reservations.
	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "req-402:research", UserID: retroInvitee.Id, ModelName: "douyin-video", Amount: 5000, NowUnix: now,
	})
	require.NoError(t, err)
	_, err = SettleAppBillingReservation(ctx, "req-402:research", 5000, false)
	require.NoError(t, err)

	retroBinding, retroSettle, err := BindAppReferralCode(ctx, BindAppReferralRequest{
		InviteeUserID: retroInvitee.Id, Code: code.Code, InviteeDeviceHash: "d-402", NowUnix: now,
	})
	require.NoError(t, err)
	assert.Nil(t, retroSettle)
	assert.Equal(t, AppReferralBindingStatusPending, retroBinding.Status)

	// 3. A normal paid creation task still triggers the reward.
	_, err = PreConsumeAppBilling(ctx, AppBillingPreConsumeRequest{
		ReservationKey: "task-401-paid", UserID: liveInvitee.Id, TaskID: "task-401-paid", ModelName: "gpt-image-2.6", Amount: 5000, NowUnix: now,
	})
	require.NoError(t, err)
	_, err = SettleAppBillingReservation(ctx, "task-401-paid", 5000, false)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		var b AppReferralBinding
		if err := db.First(&b, liveBinding.ID).Error; err != nil {
			return false
		}
		return b.Status == AppReferralBindingStatusRewarded && b.TriggerKind == AppReferralTriggerFirstPaidTask
	}, 3*time.Second, 20*time.Millisecond)
}
