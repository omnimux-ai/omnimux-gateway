package model

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"time"

	"gorm.io/gorm"
)

// fork: app-referral isolated tables. Starmiro mobile referral campaigns,
// 8-character invite codes, binding state machines, and HMAC identity claims
// never share rows with legacy Gateway users.aff_* columns or balances.

const (
	AppReferralCampaignStatusDraft  = "draft"
	AppReferralCampaignStatusActive = "active"
	AppReferralCampaignStatusPaused = "paused"
	AppReferralCampaignStatusEnded  = "ended"

	AppReferralBindingStatusPending  = "pending_activation"
	AppReferralBindingStatusRewarded = "rewarded"
	AppReferralBindingStatusRejected = "rejected"

	AppReferralRejectDeviceAbuse       = "device_abuse"
	AppReferralRejectIdentityReused    = "identity_reused"
	AppReferralRejectInviterCapReached = "inviter_cap_reached"
	AppReferralRejectBudgetExhausted   = "budget_exhausted"
	AppReferralRejectCampaignInactive  = "campaign_inactive"
	AppReferralRejectSelfOrMutual      = "self_or_mutual"

	AppReferralTriggerOnboardingPortrait = "onboarding_portrait"
	AppReferralTriggerFirstPaidTask      = "first_paid_task"

	// 1 credit = 50,000 raw quota units (matches app_billing).
	AppReferralRawQuotaPerCredit       = int64(50_000)
	AppReferralDefaultRewardQuota      = int64(20) * AppReferralRawQuotaPerCredit
	AppReferralDefaultMaxPerInviter    = 20
	AppReferralDefaultTotalBudgetQuota = int64(10_000) * AppReferralRawQuotaPerCredit
	AppReferralDefaultBindWindowSecs   = int64(24 * 3600)

	AppReferralCodeLength   = 8
	AppReferralCodeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
)

var ErrAppReferralSaltMissing = errors.New("app referral identity hash salt is not configured")

type AppReferralCampaign struct {
	ID                   int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	Code                 string `json:"code" gorm:"type:varchar(64);uniqueIndex;not null"`
	Title                string `json:"title" gorm:"type:varchar(128);not null"`
	Status               string `json:"status" gorm:"type:varchar(32);index;not null"`
	InviterRewardQuota   int64  `json:"inviter_reward_quota" gorm:"not null"`
	InviteeRewardQuota   int64  `json:"invitee_reward_quota" gorm:"not null"`
	MaxRewardsPerInviter int    `json:"max_rewards_per_inviter" gorm:"not null"`
	TotalBudgetQuota     int64  `json:"total_budget_quota" gorm:"not null"`
	SpentBudgetQuota     int64  `json:"spent_budget_quota" gorm:"not null"`
	BindWindowSeconds    int64  `json:"bind_window_seconds" gorm:"not null"`
	StartsAt             int64  `json:"starts_at" gorm:"not null"`
	EndsAt               int64  `json:"ends_at" gorm:"not null"`
	CreatedAt            int64  `json:"created_at" gorm:"not null"`
	UpdatedAt            int64  `json:"updated_at" gorm:"not null"`
}

func (AppReferralCampaign) TableName() string { return "app_referral_campaigns" }

func (c *AppReferralCampaign) IsWithinSchedule(nowUnix int64) bool {
	if c == nil || c.Status != AppReferralCampaignStatusActive {
		return false
	}
	if c.StartsAt > 0 && nowUnix < c.StartsAt {
		return false
	}
	if c.EndsAt > 0 && nowUnix > c.EndsAt {
		return false
	}
	return true
}

func (c *AppReferralCampaign) PairRewardQuota() int64 {
	if c == nil {
		return 0
	}
	return max(c.InviterRewardQuota, 0) + max(c.InviteeRewardQuota, 0)
}

func (c *AppReferralCampaign) HasBudgetForPair() bool {
	if c == nil {
		return false
	}
	if c.TotalBudgetQuota <= 0 {
		return true
	}
	return c.SpentBudgetQuota+c.PairRewardQuota() <= c.TotalBudgetQuota
}

type AppReferralCode struct {
	ID             int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID         int    `json:"user_id" gorm:"uniqueIndex;not null"`
	Code           string `json:"code" gorm:"type:varchar(16);uniqueIndex;not null"`
	LastDeviceHash string `json:"-" gorm:"type:varchar(64);index;not null"`
	CreatedAt      int64  `json:"created_at" gorm:"not null"`
}

func (AppReferralCode) TableName() string { return "app_referral_codes" }

type AppReferralBinding struct {
	ID                       int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	CampaignCode             string `json:"campaign_code" gorm:"type:varchar(64);uniqueIndex:ux_app_ref_campaign_invitee,priority:1;index;not null"`
	InviterUserID            int    `json:"inviter_user_id" gorm:"index;not null"`
	InviteeUserID            int    `json:"invitee_user_id" gorm:"uniqueIndex:ux_app_ref_campaign_invitee,priority:2;index;not null"`
	ReferralCode             string `json:"referral_code" gorm:"type:varchar(16);not null"`
	Status                   string `json:"status" gorm:"type:varchar(32);index;not null"`
	RejectReason             string `json:"reject_reason,omitempty" gorm:"type:varchar(64);not null"`
	InviterDeviceHash        string `json:"-" gorm:"type:varchar(64);index;not null"`
	InviteeDeviceHash        string `json:"-" gorm:"type:varchar(64);index;not null"`
	TriggerKind              string `json:"trigger_kind,omitempty" gorm:"type:varchar(64);not null"`
	TriggerRef               string `json:"trigger_ref,omitempty" gorm:"type:varchar(128);not null"`
	InviterRewardQuota       int64  `json:"inviter_reward_quota" gorm:"not null"`
	InviteeRewardQuota       int64  `json:"invitee_reward_quota" gorm:"not null"`
	BoundAt                  int64  `json:"bound_at" gorm:"not null"`
	RewardedAt               int64  `json:"rewarded_at" gorm:"not null"`
	FirstPaidOrderRewardedAt int64  `json:"first_paid_order_rewarded_at" gorm:"not null"`
	CreatedAt                int64  `json:"created_at" gorm:"not null"`
	UpdatedAt                int64  `json:"updated_at" gorm:"not null"`
}

func (AppReferralBinding) TableName() string { return "app_referral_bindings" }

// AppReferralIdentityClaim survives HardDeleteUserById intentionally so a
// deleted-and-recreated account using the same phone/WeChat/Apple subject
// cannot trigger duplicate referral credits within the same campaign.
type AppReferralIdentityClaim struct {
	ID           int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	CampaignCode string `json:"campaign_code" gorm:"type:varchar(64);uniqueIndex:ux_app_ref_claim,priority:1;not null"`
	IdentityHash string `json:"identity_hash" gorm:"type:varchar(64);uniqueIndex:ux_app_ref_claim,priority:2;not null"`
	Provider     string `json:"provider" gorm:"type:varchar(32);not null"`
	FirstUserID  int    `json:"first_user_id" gorm:"index;not null"`
	BindingID    int64  `json:"binding_id" gorm:"index;not null"`
	CreatedAt    int64  `json:"created_at" gorm:"not null"`
}

func (AppReferralIdentityClaim) TableName() string { return "app_referral_identity_claims" }

func NormalizeAppReferralCode(raw string) (string, bool) {
	trimmed := strings.ToUpper(strings.TrimSpace(raw))
	if trimmed == "" {
		return "", false
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if ch == ' ' || ch == '-' || ch == '_' || ch == '\t' || ch == '\n' || ch == '\r' {
			continue
		}
		if !strings.ContainsRune(AppReferralCodeAlphabet, rune(ch)) {
			return "", false
		}
		b.WriteByte(ch)
	}
	normalized := b.String()
	if len(normalized) != AppReferralCodeLength {
		return "", false
	}
	return normalized, true
}

func HashAppReferralIdentity(salt, provider, subject string) (string, error) {
	cleanSalt := strings.TrimSpace(salt)
	if cleanSalt == "" {
		return "", ErrAppReferralSaltMissing
	}
	cleanProvider := strings.ToLower(strings.TrimSpace(provider))
	cleanSubject := strings.TrimSpace(subject)
	if cleanProvider == "" || cleanSubject == "" {
		return "", errors.New("identity provider and subject are required")
	}
	mac := hmac.New(sha256.New, []byte(cleanSalt))
	mac.Write([]byte("starmiro_ref_id:"))
	mac.Write([]byte(cleanProvider))
	mac.Write([]byte(":"))
	mac.Write([]byte(cleanSubject))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func generateRandomAppReferralCode() (string, error) {
	maxIdx := big.NewInt(int64(len(AppReferralCodeAlphabet)))
	out := make([]byte, AppReferralCodeLength)
	for i := range out {
		n, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", err
		}
		out[i] = AppReferralCodeAlphabet[n.Int64()]
	}
	return string(out), nil
}

func EnsureAppReferralCode(ctx context.Context, userID int) (*AppReferralCode, error) {
	if userID <= 0 {
		return nil, errors.New("invalid user id")
	}
	var existing AppReferralCode
	if err := DB.WithContext(ctx).Where("user_id = ?", userID).First(&existing).Error; err == nil {
		return &existing, nil
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	now := time.Now().Unix()
	var lastErr error
	for range 5 {
		code, err := generateRandomAppReferralCode()
		if err != nil {
			return nil, err
		}
		row := AppReferralCode{
			UserID:    userID,
			Code:      code,
			CreatedAt: now,
		}
		if err := DB.WithContext(ctx).Create(&row).Error; err == nil {
			return &row, nil
		} else {
			lastErr = err
			var refetch AppReferralCode
			if findErr := DB.WithContext(ctx).Where("user_id = ?", userID).First(&refetch).Error; findErr == nil {
				return &refetch, nil
			}
		}
	}
	return nil, lastErr
}

func RecordAppReferralCodeDeviceHash(ctx context.Context, userID int, deviceHash string) {
	clean := strings.TrimSpace(deviceHash)
	if userID <= 0 || clean == "" {
		return
	}
	_ = DB.WithContext(ctx).Model(&AppReferralCode{}).
		Where("user_id = ? AND last_device_hash = ''", userID).
		Update("last_device_hash", clean).Error
}

func GetActiveAppReferralCampaign(ctx context.Context, nowUnix int64) (*AppReferralCampaign, error) {
	if nowUnix <= 0 {
		nowUnix = time.Now().Unix()
	}
	var campaigns []AppReferralCampaign
	if err := DB.WithContext(ctx).
		Where("status = ?", AppReferralCampaignStatusActive).
		Order("id DESC").
		Find(&campaigns).Error; err != nil {
		return nil, err
	}
	for i := range campaigns {
		if campaigns[i].IsWithinSchedule(nowUnix) {
			return &campaigns[i], nil
		}
	}
	return nil, nil
}

func ListAppReferralCampaigns(ctx context.Context) ([]AppReferralCampaign, error) {
	var campaigns []AppReferralCampaign
	if err := DB.WithContext(ctx).Order("id DESC").Find(&campaigns).Error; err != nil {
		return nil, err
	}
	return campaigns, nil
}

type UpsertAppReferralCampaignInput struct {
	Code                 string
	Title                string
	Status               string
	InviterRewardQuota   int64
	InviteeRewardQuota   int64
	MaxRewardsPerInviter int
	TotalBudgetQuota     int64
	BindWindowSeconds    int64
	StartsAt             int64
	EndsAt               int64
}

func UpsertAppReferralCampaign(ctx context.Context, in UpsertAppReferralCampaignInput) (*AppReferralCampaign, error) {
	code := strings.TrimSpace(in.Code)
	if code == "" {
		return nil, errors.New("campaign code is required")
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = "星镜拍邀请好友得星钻"
	}
	status := strings.TrimSpace(in.Status)
	switch status {
	case AppReferralCampaignStatusDraft, AppReferralCampaignStatusActive, AppReferralCampaignStatusPaused, AppReferralCampaignStatusEnded:
	default:
		return nil, errors.New("invalid campaign status")
	}
	if in.InviterRewardQuota < 0 || in.InviteeRewardQuota < 0 {
		return nil, errors.New("reward quota cannot be negative")
	}
	if in.MaxRewardsPerInviter < 0 || in.TotalBudgetQuota < 0 || in.BindWindowSeconds < 0 {
		return nil, errors.New("campaign limits cannot be negative")
	}
	if in.EndsAt > 0 && in.StartsAt > 0 && in.EndsAt < in.StartsAt {
		return nil, errors.New("ends_at must be greater than or equal to starts_at")
	}

	now := time.Now().Unix()
	var result AppReferralCampaign
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing AppReferralCampaign
		err := lockForUpdate(tx).Where("code = ?", code).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			bindSecs := in.BindWindowSeconds
			if bindSecs == 0 {
				bindSecs = AppReferralDefaultBindWindowSecs
			}
			result = AppReferralCampaign{
				Code:                 code,
				Title:                title,
				Status:               status,
				InviterRewardQuota:   in.InviterRewardQuota,
				InviteeRewardQuota:   in.InviteeRewardQuota,
				MaxRewardsPerInviter: in.MaxRewardsPerInviter,
				TotalBudgetQuota:     in.TotalBudgetQuota,
				SpentBudgetQuota:     0,
				BindWindowSeconds:    bindSecs,
				StartsAt:             in.StartsAt,
				EndsAt:               in.EndsAt,
				CreatedAt:            now,
				UpdatedAt:            now,
			}
			return tx.Create(&result).Error
		}
		if err != nil {
			return err
		}
		bindSecs := in.BindWindowSeconds
		if bindSecs == 0 {
			bindSecs = existing.BindWindowSeconds
		}
		updates := map[string]any{
			"title":                   title,
			"status":                  status,
			"inviter_reward_quota":    in.InviterRewardQuota,
			"invitee_reward_quota":    in.InviteeRewardQuota,
			"max_rewards_per_inviter": in.MaxRewardsPerInviter,
			"total_budget_quota":      in.TotalBudgetQuota,
			"bind_window_seconds":     bindSecs,
			"starts_at":               in.StartsAt,
			"ends_at":                 in.EndsAt,
			"updated_at":              now,
		}
		if err := tx.Model(&AppReferralCampaign{}).Where("id = ?", existing.ID).Updates(updates).Error; err != nil {
			return err
		}
		return tx.First(&result, existing.ID).Error
	})
	if err != nil {
		return nil, err
	}
	return &result, nil
}

type AppReferralBindingFilter struct {
	CampaignCode  string
	Status        string
	InviterUserID int
	Page          int
	PageSize      int
}

func ListAppReferralBindingsAdmin(ctx context.Context, filter AppReferralBindingFilter) ([]AppReferralBinding, int64, error) {
	q := DB.WithContext(ctx).Model(&AppReferralBinding{})
	if code := strings.TrimSpace(filter.CampaignCode); code != "" {
		q = q.Where("campaign_code = ?", code)
	}
	if status := strings.TrimSpace(filter.Status); status != "" {
		q = q.Where("status = ?", status)
	}
	if filter.InviterUserID > 0 {
		q = q.Where("inviter_user_id = ?", filter.InviterUserID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	page := max(filter.Page, 1)
	pageSize := filter.PageSize
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}
	var rows []AppReferralBinding
	if err := q.Order("id DESC").Offset((page - 1) * pageSize).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}
