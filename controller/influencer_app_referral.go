package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func buildAppReferralShareURL(baseURL, code string) string {
	cleanBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if cleanBase == "" {
		cleanBase = "https://xingjingpai.pages.dev"
	}
	return fmt.Sprintf("%s/?ref=%s", cleanBase, url.QueryEscape(code))
}

func buildAppReferralShareTokenText(code string, rewardCredits float64) string {
	return fmt.Sprintf("一张照片，就能复刻爆款视频，填码领 %.0f 星钻免费体验。星镜拍邀请码：%s", rewardCredits, code)
}

func maskReferralDisplayName(user *model.User) string {
	if user == nil {
		return "星镜拍好友"
	}
	raw := strings.TrimSpace(user.DisplayName)
	if raw == "" {
		raw = strings.TrimSpace(user.Username)
	}
	if raw == "" {
		return "星镜拍好友"
	}
	// Never leak phone-prefixed, masked phone, or email-like usernames.
	if strings.Contains(raw, "@") || strings.Contains(raw, "****") || strings.Contains(raw, "***") || strings.HasPrefix(raw, "sms_") || strings.HasPrefix(raw, "wxo_") || strings.HasPrefix(raw, "apl_") || strings.HasPrefix(raw, "eml_") {
		return fmt.Sprintf("好友%04d", user.Id%10000)
	}
	runeCount := utf8.RuneCountInString(raw)
	runes := []rune(raw)
	if runeCount <= 1 {
		return raw + "*"
	}
	if runeCount == 2 {
		return string(runes[0]) + "*"
	}
	return string(runes[0]) + "**" + string(runes[len(runes)-1])
}

func buildAppReferralOptionsCapability(ctx context.Context) gin.H {
	if !setting.IsAppReferralEnabled() || setting.AppReferralIdentityHashSalt() == "" {
		return gin.H{"enabled": false}
	}
	nowUnix := time.Now().Unix()
	campaign, err := model.GetActiveAppReferralCampaign(ctx, nowUnix)
	if err != nil || campaign == nil || !campaign.HasBudgetForPair() {
		return gin.H{"enabled": false}
	}
	bindHours := int(campaign.BindWindowSeconds / 3600)
	if bindHours <= 0 {
		bindHours = setting.AppReferralDefaultBindWindowHours()
	}
	return gin.H{
		"enabled":                 true,
		"inviter_reward_credits":  rawQuotaToCreditsRounded(campaign.InviterRewardQuota),
		"invitee_reward_credits":  rawQuotaToCreditsRounded(campaign.InviteeRewardQuota),
		"max_rewards_per_inviter": campaign.MaxRewardsPerInviter,
		"bind_window_hours":       bindHours,
	}
}

func writeAppReferralError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrAppReferralDisabled):
		influencerError(c, http.StatusServiceUnavailable, "referral_disabled", "邀请活动暂未开启")
	case errors.Is(err, model.ErrAppReferralNoActiveCampaign):
		influencerError(c, http.StatusServiceUnavailable, "referral_campaign_inactive", "当前暂无进行中的邀请活动")
	case errors.Is(err, model.ErrAppReferralCodeInvalid):
		influencerError(c, http.StatusBadRequest, "referral_code_invalid", "请输入正确的 8 位邀请码")
	case errors.Is(err, model.ErrAppReferralCodeNotFound):
		influencerError(c, http.StatusNotFound, "referral_code_not_found", "未找到该邀请码，请核对后重试")
	case errors.Is(err, model.ErrAppReferralSelfInvite):
		influencerError(c, http.StatusBadRequest, "referral_self_invite", "不能绑定自己的邀请码")
	case errors.Is(err, model.ErrAppReferralMutualInvite):
		influencerError(c, http.StatusConflict, "referral_mutual_invite", "不支持好友之间互相绑定邀请码")
	case errors.Is(err, model.ErrAppReferralAlreadyBound):
		influencerError(c, http.StatusConflict, "referral_already_bound", "当前账号已绑定过邀请码")
	case errors.Is(err, model.ErrAppReferralBindWindowExpired):
		influencerError(c, http.StatusForbidden, "referral_bind_window_expired", "已超过新用户补绑时间，无法再绑定邀请码")
	case errors.Is(err, model.ErrAppReferralIdentityReused):
		influencerError(c, http.StatusConflict, "referral_identity_reused", "该身份已参与过本期邀请活动")
	case errors.Is(err, model.ErrAppReferralDeviceAbuse):
		influencerError(c, http.StatusForbidden, "referral_device_abuse", "当前设备暂不符合邀请奖励条件")
	case errors.Is(err, model.ErrAppReferralSaltMissing):
		influencerError(c, http.StatusServiceUnavailable, "referral_not_configured", "邀请活动配置未就绪")
	default:
		influencerError(c, http.StatusInternalServerError, "referral_error", "邀请服务暂不可用，请稍后重试")
	}
}

func GetInfluencerReferralMe(c *gin.Context) {
	userID := c.GetInt("id")
	if userID <= 0 {
		influencerError(c, http.StatusUnauthorized, "unauthorized", "unauthorized")
		return
	}
	ctx := c.Request.Context()
	if !setting.IsAppReferralEnabled() || setting.AppReferralIdentityHashSalt() == "" {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"enabled": false}})
		return
	}

	nowUnix := time.Now().Unix()
	campaign, err := model.GetActiveAppReferralCampaign(ctx, nowUnix)
	if err != nil {
		writeAppReferralError(c, err)
		return
	}
	if campaign == nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"enabled": false}})
		return
	}

	// Opportunistically reconcile if the user completed an activation before opening this screen.
	model.ReconcilePendingAppReferralForUser(ctx, userID)

	myCode, err := model.EnsureAppReferralCode(ctx, userID)
	if err != nil {
		writeAppReferralError(c, err)
		return
	}
	if rawDev := strings.TrimSpace(c.GetHeader("X-Starmiro-Device-Id")); rawDev != "" {
		model.RecordAppReferralCodeDeviceHash(ctx, userID, service.HashAppDeviceID(rawDev))
	}

	var user model.User
	if err := model.DB.WithContext(ctx).Select("id", "created_at").First(&user, userID).Error; err != nil {
		writeAppReferralError(c, err)
		return
	}

	var myBinding model.AppReferralBinding
	hasMyBinding := false
	if err := model.DB.WithContext(ctx).
		Where("campaign_code = ? AND invitee_user_id = ?", campaign.Code, userID).
		First(&myBinding).Error; err == nil {
		hasMyBinding = true
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		writeAppReferralError(c, err)
		return
	}

	bindWindow := campaign.BindWindowSeconds
	if bindWindow <= 0 {
		bindWindow = int64(setting.AppReferralDefaultBindWindowHours()) * 3600
	}
	bindDeadlineAt := int64(0)
	if user.CreatedAt > 0 {
		bindDeadlineAt = user.CreatedAt + bindWindow
	}
	canBind := !hasMyBinding && campaign.HasBudgetForPair() && bindDeadlineAt > nowUnix

	myBindingPayload := gin.H{
		"bound":            hasMyBinding,
		"can_bind":         canBind,
		"bind_deadline_at": bindDeadlineAt,
	}
	if hasMyBinding {
		myBindingPayload["referral_code"] = myBinding.ReferralCode
		myBindingPayload["status"] = myBinding.Status
		myBindingPayload["reject_reason"] = myBinding.RejectReason
		myBindingPayload["reward_credits"] = rawQuotaToCreditsRounded(myBinding.InviteeRewardQuota)
		myBindingPayload["bound_at"] = myBinding.BoundAt
		myBindingPayload["rewarded_at"] = myBinding.RewardedAt
	}

	var rewardedCount, pendingCount int64
	if err := model.DB.WithContext(ctx).Model(&model.AppReferralBinding{}).
		Where("campaign_code = ? AND inviter_user_id = ? AND status = ?", campaign.Code, userID, model.AppReferralBindingStatusRewarded).
		Count(&rewardedCount).Error; err != nil {
		writeAppReferralError(c, err)
		return
	}
	if err := model.DB.WithContext(ctx).Model(&model.AppReferralBinding{}).
		Where("campaign_code = ? AND inviter_user_id = ? AND status = ?", campaign.Code, userID, model.AppReferralBindingStatusPending).
		Count(&pendingCount).Error; err != nil {
		writeAppReferralError(c, err)
		return
	}
	var earnedQuota int64
	if err := model.DB.WithContext(ctx).Model(&model.AppReferralBinding{}).
		Where("campaign_code = ? AND inviter_user_id = ? AND status = ?", campaign.Code, userID, model.AppReferralBindingStatusRewarded).
		Select("COALESCE(SUM(inviter_reward_quota), 0)").
		Scan(&earnedQuota).Error; err != nil {
		writeAppReferralError(c, err)
		return
	}

	var recentBindings []model.AppReferralBinding
	if err := model.DB.WithContext(ctx).
		Where("campaign_code = ? AND inviter_user_id = ?", campaign.Code, userID).
		Order("id DESC").
		Limit(50).
		Find(&recentBindings).Error; err != nil {
		writeAppReferralError(c, err)
		return
	}
	inviteeIDs := make([]int, 0, len(recentBindings))
	for _, b := range recentBindings {
		inviteeIDs = append(inviteeIDs, b.InviteeUserID)
	}
	usersByID := make(map[int]model.User, len(inviteeIDs))
	if len(inviteeIDs) > 0 {
		var invitees []model.User
		if err := model.DB.WithContext(ctx).Select("id", "username", "display_name").Where("id IN ?", inviteeIDs).Find(&invitees).Error; err == nil {
			for _, u := range invitees {
				usersByID[u.Id] = u
			}
		}
	}
	records := make([]gin.H, 0, len(recentBindings))
	for _, b := range recentBindings {
		u, exists := usersByID[b.InviteeUserID]
		var userPtr *model.User
		if exists {
			userPtr = &u
		}
		records = append(records, gin.H{
			"id":             b.ID,
			"invitee_label":  maskReferralDisplayName(userPtr),
			"status":         b.Status,
			"reject_reason":  b.RejectReason,
			"reward_credits": rawQuotaToCreditsRounded(b.InviterRewardQuota),
			"bound_at":       b.BoundAt,
			"rewarded_at":    b.RewardedAt,
		})
	}

	remainingQuotaCount := max(int64(campaign.MaxRewardsPerInviter)-rewardedCount, 0)
	if campaign.MaxRewardsPerInviter <= 0 {
		remainingQuotaCount = 0
	}
	inviterCredits := rawQuotaToCreditsRounded(campaign.InviterRewardQuota)
	inviteeCredits := rawQuotaToCreditsRounded(campaign.InviteeRewardQuota)
	bindHours := int(bindWindow / 3600)
	if bindHours <= 0 {
		bindHours = setting.AppReferralDefaultBindWindowHours()
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"enabled": true,
			"campaign": gin.H{
				"code":                    campaign.Code,
				"title":                   campaign.Title,
				"inviter_reward_credits":  inviterCredits,
				"invitee_reward_credits":  inviteeCredits,
				"max_rewards_per_inviter": campaign.MaxRewardsPerInviter,
				"bind_window_hours":       bindHours,
				"budget_exhausted":        !campaign.HasBudgetForPair(),
				"ends_at":                 campaign.EndsAt,
			},
			"my_code":          myCode.Code,
			"share_url":        buildAppReferralShareURL(setting.AppReferralLandingBaseURL(), myCode.Code),
			"share_token_text": buildAppReferralShareTokenText(myCode.Code, inviteeCredits),
			"stats": gin.H{
				"rewarded_count":        rewardedCount,
				"pending_count":         pendingCount,
				"remaining_quota_count": remainingQuotaCount,
				"total_earned_credits":  rawQuotaToCreditsRounded(earnedQuota),
			},
			"my_binding": myBindingPayload,
			"records":    records,
		},
	})
}

func PostInfluencerReferralBind(c *gin.Context) {
	userID := c.GetInt("id")
	if userID <= 0 {
		influencerError(c, http.StatusUnauthorized, "unauthorized", "unauthorized")
		return
	}
	var req struct {
		Code     string `json:"code"`
		DeviceID string `json:"device_id"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if !decodeInfluencerCLIRequest(c, &req, "code", "device_id") {
		return
	}
	rawDeviceID := strings.TrimSpace(req.DeviceID)
	if rawDeviceID == "" {
		rawDeviceID = strings.TrimSpace(c.GetHeader("X-Starmiro-Device-Id"))
	}
	binding, settleRes, err := model.BindAppReferralCode(c.Request.Context(), model.BindAppReferralRequest{
		InviteeUserID:     userID,
		Code:              req.Code,
		InviteeDeviceHash: service.HashAppDeviceID(rawDeviceID),
	})
	if err != nil {
		writeAppReferralError(c, err)
		return
	}
	rewarded := settleRes != nil && settleRes.Rewarded
	rewardCredits := float64(0)
	if rewarded {
		rewardCredits = rawQuotaToCreditsRounded(settleRes.InviteeRewardQuota)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"bound":          true,
			"referral_code":  binding.ReferralCode,
			"status":         binding.Status,
			"reject_reason":  binding.RejectReason,
			"rewarded":       rewarded,
			"reward_credits": rewardCredits,
			"bound_at":       binding.BoundAt,
			"rewarded_at":    binding.RewardedAt,
		},
	})
}

// ---------------------------------------------------------------------------
// Hidden Admin API (/api/influencer/admin/v1/referral/*) — zero Gateway Web UI
// ---------------------------------------------------------------------------

func RegisterInfluencerReferralAdminRoutes(group *gin.RouterGroup) {
	group.Use(middleware.AdminAuth(), middleware.DisableCache())
	group.GET("/campaigns", AdminListAppReferralCampaigns)
	group.PUT("/campaigns/:code", middleware.CriticalRateLimit(), AdminUpsertAppReferralCampaign)
	group.GET("/bindings", AdminListAppReferralBindings)
}

func AdminListAppReferralCampaigns(c *gin.Context) {
	campaigns, err := model.ListAppReferralCampaigns(c.Request.Context())
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "referral_admin_error", "failed to list referral campaigns")
		return
	}
	items := make([]gin.H, 0, len(campaigns))
	for _, camp := range campaigns {
		items = append(items, gin.H{
			"id":                      camp.ID,
			"code":                    camp.Code,
			"title":                   camp.Title,
			"status":                  camp.Status,
			"inviter_reward_quota":    camp.InviterRewardQuota,
			"invitee_reward_quota":    camp.InviteeRewardQuota,
			"inviter_reward_credits":  rawQuotaToCreditsRounded(camp.InviterRewardQuota),
			"invitee_reward_credits":  rawQuotaToCreditsRounded(camp.InviteeRewardQuota),
			"max_rewards_per_inviter": camp.MaxRewardsPerInviter,
			"total_budget_quota":      camp.TotalBudgetQuota,
			"spent_budget_quota":      camp.SpentBudgetQuota,
			"total_budget_credits":    rawQuotaToCreditsRounded(camp.TotalBudgetQuota),
			"spent_budget_credits":    rawQuotaToCreditsRounded(camp.SpentBudgetQuota),
			"bind_window_seconds":     camp.BindWindowSeconds,
			"starts_at":               camp.StartsAt,
			"ends_at":                 camp.EndsAt,
			"created_at":              camp.CreatedAt,
			"updated_at":              camp.UpdatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": items}})
}

func AdminUpsertAppReferralCampaign(c *gin.Context) {
	code := strings.TrimSpace(c.Param("code"))
	if code == "" || len(code) > 64 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "campaign code must be 1 to 64 characters")
		return
	}
	var req struct {
		Title                string `json:"title"`
		Status               string `json:"status"`
		InviterRewardQuota   *int64 `json:"inviter_reward_quota"`
		InviteeRewardQuota   *int64 `json:"invitee_reward_quota"`
		MaxRewardsPerInviter *int   `json:"max_rewards_per_inviter"`
		TotalBudgetQuota     *int64 `json:"total_budget_quota"`
		BindWindowSeconds    *int64 `json:"bind_window_seconds"`
		StartsAt             int64  `json:"starts_at"`
		EndsAt               int64  `json:"ends_at"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if err := c.ShouldBindJSON(&req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid campaign payload")
		return
	}
	if len([]rune(strings.TrimSpace(req.Title))) > 128 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "campaign title is too long")
		return
	}
	inviterReward := model.AppReferralDefaultRewardQuota
	if req.InviterRewardQuota != nil {
		inviterReward = *req.InviterRewardQuota
	}
	inviteeReward := model.AppReferralDefaultRewardQuota
	if req.InviteeRewardQuota != nil {
		inviteeReward = *req.InviteeRewardQuota
	}
	maxPerInviter := model.AppReferralDefaultMaxPerInviter
	if req.MaxRewardsPerInviter != nil {
		maxPerInviter = *req.MaxRewardsPerInviter
	}
	totalBudget := model.AppReferralDefaultTotalBudgetQuota
	if req.TotalBudgetQuota != nil {
		totalBudget = *req.TotalBudgetQuota
	}
	bindSecs := model.AppReferralDefaultBindWindowSecs
	if req.BindWindowSeconds != nil {
		bindSecs = *req.BindWindowSeconds
	}
	camp, err := model.UpsertAppReferralCampaign(c.Request.Context(), model.UpsertAppReferralCampaignInput{
		Code:                 code,
		Title:                req.Title,
		Status:               req.Status,
		InviterRewardQuota:   inviterReward,
		InviteeRewardQuota:   inviteeReward,
		MaxRewardsPerInviter: maxPerInviter,
		TotalBudgetQuota:     totalBudget,
		BindWindowSeconds:    bindSecs,
		StartsAt:             req.StartsAt,
		EndsAt:               req.EndsAt,
	})
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": camp})
}

func AdminListAppReferralBindings(c *gin.Context) {
	page, _ := strconv.Atoi(c.Query("page"))
	pageSize, _ := strconv.Atoi(c.Query("page_size"))
	inviterID, _ := strconv.Atoi(c.Query("inviter_user_id"))
	items, total, err := model.ListAppReferralBindingsAdmin(c.Request.Context(), model.AppReferralBindingFilter{
		CampaignCode:  c.Query("campaign_code"),
		Status:        c.Query("status"),
		InviterUserID: inviterID,
		Page:          page,
		PageSize:      pageSize,
	})
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "referral_admin_error", "failed to list referral bindings")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": items, "total": total}})
}
