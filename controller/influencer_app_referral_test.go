package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAppReferralControllerTest(t *testing.T) (*gin.Engine, *model.User, *model.User, *model.User) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("LOG_SQL_DSN", "")
	prevIsMaster := common.IsMasterNode
	prevRedis := common.RedisEnabled
	common.IsMasterNode = false
	common.RedisEnabled = false
	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMain, prevLog := common.MainDatabaseType(), common.LogDatabaseType()

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ctrl-app-referral.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)

	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, model.InitLogDB())
	require.NoError(t, i18n.Init())
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserAuthIdentity{},
		&model.AppCreditWallet{},
		&model.AppSubscription{},
		&model.AppQuotaReservation{},
		&model.AppOnboardingGrant{},
		&model.AppBenefitCounter{},
		&model.AppReferralCampaign{},
		&model.AppReferralCode{},
		&model.AppReferralBinding{},
		&model.AppReferralIdentityClaim{},
	))

	restoreCfg := setting.SetAppReferralConfigOverride(&setting.AppReferralConfig{
		Enabled:                true,
		IdentityHashSalt:       "ctrl-referral-salt-only",
		DefaultBindWindowHours: 24,
		DeviceWindowDays:       30,
		LandingBaseURL:         "https://xingjingpai.pages.dev",
	})
	t.Cleanup(func() {
		restoreCfg()
		model.DB = prevDB
		model.LOG_DB = prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
		common.IsMasterNode = prevIsMaster
		common.RedisEnabled = prevRedis
	})

	now := time.Now().Unix()
	inviter := &model.User{Id: 601, Username: "creator601", DisplayName: "林小雅", AffCode: "a601", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, CreatedAt: now - 7200}
	invitee := &model.User{Id: 602, Username: "sms_13800000602", DisplayName: "张小美", AffCode: "a602", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, CreatedAt: now - 600}
	admin := &model.User{Id: 603, Username: "admin603", DisplayName: "Admin", AffCode: "a603", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, CreatedAt: now - 86400}
	require.NoError(t, db.Create(inviter).Error)
	require.NoError(t, db.Create(invitee).Error)
	require.NoError(t, db.Create(admin).Error)

	r := gin.New()
	withUser := func(u *model.User) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("id", u.Id)
			c.Set("role", u.Role)
			c.Next()
		}
	}
	r.GET("/api/influencer/v1/referral/me", withUser(inviter), GetInfluencerReferralMe)
	r.GET("/api/influencer/v1/referral/me-invitee", withUser(invitee), GetInfluencerReferralMe)
	r.POST("/api/influencer/v1/referral/bind", withUser(invitee), PostInfluencerReferralBind)
	r.GET("/api/influencer/admin/v1/referral/campaigns", withUser(admin), AdminListAppReferralCampaigns)
	r.PUT("/api/influencer/admin/v1/referral/campaigns/:code", withUser(admin), AdminUpsertAppReferralCampaign)
	r.GET("/api/influencer/admin/v1/referral/bindings", withUser(admin), AdminListAppReferralBindings)
	return r, inviter, invitee, admin
}

func TestInfluencerAppReferralEndpointsAndAdminLifecycle(t *testing.T) {
	r, _, _, _ := setupAppReferralControllerTest(t)

	// Before any campaign is created, /referral/me returns enabled=false.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/influencer/v1/referral/me", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var disabledResp struct {
		Success bool `json:"success"`
		Data    struct {
			Enabled bool `json:"enabled"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &disabledResp))
	assert.True(t, disabledResp.Success)
	assert.False(t, disabledResp.Data.Enabled)

	// Admin creates an active campaign.
	now := time.Now().Unix()
	campBody, _ := json.Marshal(map[string]any{
		"title":                   "星镜拍邀请好友得星钻",
		"status":                  "active",
		"inviter_reward_quota":    2500000,
		"invitee_reward_quota":    2500000,
		"max_rewards_per_inviter": 3,
		"total_budget_quota":      500000000,
		"bind_window_seconds":     86400,
		"starts_at":               now - 60,
		"ends_at":                 now + 86400,
	})
	req := httptest.NewRequest(http.MethodPut, "/api/influencer/admin/v1/referral/campaigns/starmiro_launch_2026", bytes.NewReader(campBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	// Inviter fetches /referral/me -> generates 8-char code & share URL.
	req = httptest.NewRequest(http.MethodGet, "/api/influencer/v1/referral/me", nil)
	req.Header.Set("X-Starmiro-Device-Id", "device-inviter-601")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	var meResp struct {
		Success bool `json:"success"`
		Data    struct {
			Enabled        bool   `json:"enabled"`
			MyCode         string `json:"my_code"`
			ShareURL       string `json:"share_url"`
			ShareTokenText string `json:"share_token_text"`
			Campaign       struct {
				InviterRewardCredits float64 `json:"inviter_reward_credits"`
				InviteeRewardCredits float64 `json:"invitee_reward_credits"`
				MaxRewardsPerInviter int     `json:"max_rewards_per_inviter"`
			} `json:"campaign"`
			Stats struct {
				RemainingQuotaCount int `json:"remaining_quota_count"`
			} `json:"stats"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &meResp))
	assert.True(t, meResp.Success)
	assert.True(t, meResp.Data.Enabled)
	assert.Len(t, meResp.Data.MyCode, 8)
	assert.Equal(t, "https://xingjingpai.pages.dev/?ref="+meResp.Data.MyCode, meResp.Data.ShareURL)
	assert.Equal(t, float64(50), meResp.Data.Campaign.InviterRewardCredits)
	assert.Equal(t, float64(50), meResp.Data.Campaign.InviteeRewardCredits)
	assert.Equal(t, 3, meResp.Data.Campaign.MaxRewardsPerInviter)
	assert.Equal(t, 3, meResp.Data.Stats.RemainingQuotaCount)
	assert.Equal(t, "一张照片，就能复刻爆款视频，填码领 50 星钻免费体验。星镜拍邀请码："+meResp.Data.MyCode, meResp.Data.ShareTokenText)

	// Invitee binds code.
	bindBody, _ := json.Marshal(map[string]any{
		"code":      meResp.Data.MyCode,
		"device_id": "device-invitee-602",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/influencer/v1/referral/bind", bytes.NewReader(bindBody))
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	var bindResp struct {
		Success bool `json:"success"`
		Data    struct {
			Bound  bool   `json:"bound"`
			Status string `json:"status"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &bindResp))
	assert.True(t, bindResp.Success)
	assert.True(t, bindResp.Data.Bound)
	assert.Equal(t, model.AppReferralBindingStatusPending, bindResp.Data.Status)

	// Inviter sees masked record in /referral/me.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/influencer/v1/referral/me", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var listResp struct {
		Data struct {
			Stats struct {
				PendingCount int64 `json:"pending_count"`
			} `json:"stats"`
			Records []struct {
				InviteeLabel string `json:"invitee_label"`
				Status       string `json:"status"`
			} `json:"records"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listResp))
	assert.Equal(t, int64(1), listResp.Data.Stats.PendingCount)
	require.Len(t, listResp.Data.Records, 1)
	assert.Equal(t, "张**美", listResp.Data.Records[0].InviteeLabel)
	assert.Equal(t, model.AppReferralBindingStatusPending, listResp.Data.Records[0].Status)

	// Admin lists campaigns & bindings.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/influencer/admin/v1/referral/campaigns", nil))
	require.Equal(t, http.StatusOK, w.Code)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/influencer/admin/v1/referral/bindings", nil))
	require.Equal(t, http.StatusOK, w.Code)
}

func TestMaskReferralDisplayNameProtectsPII(t *testing.T) {
	assert.Equal(t, "好友0123", maskReferralDisplayName(&model.User{Id: 123, Username: "sms_13800138000", DisplayName: "sms_13800138000"}))
	assert.Equal(t, "好友0045", maskReferralDisplayName(&model.User{Id: 45, Username: "a@b.com", DisplayName: "a@b.com"}))
	assert.Equal(t, "林*", maskReferralDisplayName(&model.User{Id: 1, DisplayName: "林夕"}))
	assert.Equal(t, "林**雅", maskReferralDisplayName(&model.User{Id: 2, DisplayName: "林小雅"}))
}
