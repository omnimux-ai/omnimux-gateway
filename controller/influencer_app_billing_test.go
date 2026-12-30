package controller

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAppBillingControllerTest(t *testing.T) (*gin.Engine, *model.User, *model.User) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	t.Setenv("LOG_SQL_DSN", "")
	prevIsMaster := common.IsMasterNode
	prevRedis := common.RedisEnabled
	common.IsMasterNode = false
	common.RedisEnabled = false
	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevMain, prevLog := common.MainDatabaseType(), common.LogDatabaseType()

	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "ctrl-app-billing.db")), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	require.NoError(t, model.InitLogDB())
	require.NoError(t, i18n.Init())
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Token{},
		&model.Log{},
		&model.Task{},
		&model.SubscriptionPlan{},
		&model.UserSubscription{},
		&model.SubscriptionOrder{},
		&model.TopUp{},
		&model.AppBillingProduct{},
		&model.AppBillingOrder{},
		&model.AppSubscription{},
		&model.AppCreditWallet{},
		&model.AppQuotaReservation{},
		&model.AppOnboardingGrant{},
		&model.AppBenefitCounter{},
		&model.AppWebhookEvent{},
	))

	restoreCfg := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
		Enabled:                    true,
		AllowGatewayWalletFallback: true,
		AppleBundleID:              "app.xingjingpai",
		AppleAllowSandbox:          false,
		AccountTokenSalt:           "ctrl-test-salt-only",
		OnboardingDeviceMaxGrants:  2,
	})
	t.Cleanup(func() {
		restoreCfg()
		model.DB = prevDB
		model.LOG_DB = prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
		common.IsMasterNode = prevIsMaster
		common.RedisEnabled = prevRedis
	})

	normalUser := &model.User{Id: 501, Username: "creator-501", AffCode: "c501", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 0}
	adminUser := &model.User{Id: 502, Username: "admin-502", AffCode: "a502", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, Quota: 0}
	require.NoError(t, db.Create(normalUser).Error)
	require.NoError(t, db.Create(adminUser).Error)

	r := gin.New()
	withUser := func(u *model.User) gin.HandlerFunc {
		return func(c *gin.Context) {
			c.Set("id", u.Id)
			c.Set("username", u.Username)
			c.Set("role", u.Role)
			c.Set("group", "default")
			c.Next()
		}
	}
	userGroup := r.Group("/api/influencer/v1", withUser(normalUser))
	userGroup.GET("/billing/catalog", GetInfluencerBillingCatalog)
	userGroup.GET("/billing/me", GetInfluencerBillingMe)
	userGroup.GET("/billing/orders", GetInfluencerBillingOrders)
	userGroup.POST("/billing/apple/restore", PostInfluencerBillingAppleRestore)

	adminGroup := r.Group("/api/influencer/admin/v1/billing", func(c *gin.Context) {
		role := common.RoleCommonUser
		if c.GetHeader("X-Test-Admin") == "1" {
			role = common.RoleAdminUser
		}
		c.Set("id", adminUser.Id)
		c.Set("role", role)
		if role < common.RoleAdminUser {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": "forbidden"})
			return
		}
		c.Next()
	})
	adminGroup.GET("/products", AdminListAppBillingProducts)
	adminGroup.POST("/products", AdminUpsertAppBillingProduct)
	adminGroup.PUT("/products/:id", AdminUpdateAppBillingProduct)
	adminGroup.POST("/users/:id/grant", AdminGrantAppBillingEntitlement)
	adminGroup.GET("/users/:id/entitlements", AdminGetAppBillingUserEntitlements)

	r.POST("/api/influencer/v1/billing/webhooks/wechat", PostInfluencerBillingWebhookWeChat)
	return r, normalUser, adminUser
}

func TestInfluencerAppBillingAdminIsolationAndArbitrageGuards(t *testing.T) {
	r, normalUser, _ := setupAppBillingControllerTest(t)

	// Non-admin rejected on hidden admin API.
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/influencer/admin/v1/billing/products", nil))
	assert.Equal(t, http.StatusForbidden, w.Code)

	// Admin creates weekly sub & add-on pack SKUs.
	weeklyAppleID := "app.xingjingpai.sub.weekly.pro"
	packBody, err := common.Marshal(map[string]any{
		"sku_code":                 "starmiro_weekly_pro",
		"product_type":             "subscription",
		"billing_period":           "weekly",
		"title":                    "连续包周",
		"subtitle":                 "首周 ¥28 次周起 ¥48",
		"currency":                 "CNY",
		"price_cents":              4800,
		"intro_price_cents":        2800,
		"intro_period":             "P1W",
		"grant_quota":              4500000,
		"allowance_reset_interval": "none",
		"apple_product_id":         weeklyAppleID,
		"status":                   "active",
		"sort_order":               10,
		"benefits": map[string]any{
			"daily_free_styling_1k":        5,
			"unlimited_image_upscale":      true,
			"image_upscale_daily_soft_cap": 50,
		},
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/influencer/admin/v1/billing/products", bytes.NewReader(packBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Admin", "1")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	// Admin grants 100 permanent App credits to user 501 (Gateway users.quota stays 0).
	grantBody, _ := common.Marshal(map[string]any{"kind": "permanent_credits", "credits": 100, "reason": "qa"})
	req = httptest.NewRequest(http.MethodPost, "/api/influencer/admin/v1/billing/users/501/grant", bytes.NewReader(grantBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-Admin", "1")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	// STRICT ISOLATION: Gateway web billing tables have ZERO App records.
	var gwPlans, gwSubs, gwOrders, gwTopUps int64
	require.NoError(t, model.DB.Model(&model.SubscriptionPlan{}).Count(&gwPlans).Error)
	require.NoError(t, model.DB.Model(&model.UserSubscription{}).Count(&gwSubs).Error)
	require.NoError(t, model.DB.Model(&model.SubscriptionOrder{}).Count(&gwOrders).Error)
	require.NoError(t, model.DB.Model(&model.TopUp{}).Count(&gwTopUps).Error)
	assert.Equal(t, int64(0), gwPlans)
	assert.Equal(t, int64(0), gwSubs)
	assert.Equal(t, int64(0), gwOrders)
	assert.Equal(t, int64(0), gwTopUps)

	// User /billing/me returns merged balance = 100 credits (permanent) + 0 gateway wallet.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/influencer/v1/billing/me", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var meResp struct {
		Success bool `json:"success"`
		Data    struct {
			Balances struct {
				PermanentCredits      float64 `json:"permanent_credits"`
				GatewayWalletCredits  float64 `json:"gateway_wallet_credits"`
				TotalAvailableCredits float64 `json:"total_available_credits"`
			} `json:"balances"`
			Onboarding struct {
				FreeMultiview2KAvailable bool `json:"free_multiview_2k_available"`
			} `json:"onboarding"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &meResp))
	assert.True(t, meResp.Success)
	assert.Equal(t, float64(100), meResp.Data.Balances.PermanentCredits)
	assert.Equal(t, float64(0), meResp.Data.Balances.GatewayWalletCredits)
	assert.Equal(t, float64(100), meResp.Data.Balances.TotalAvailableCredits)
	assert.True(t, meResp.Data.Onboarding.FreeMultiview2KAvailable)

	// ANTI-ARBITRAGE: User 501 has 100 App credits & 0 Gateway quota.
	// - surface="app" CAN cover 200,000 raw_quota (4 credits).
	// - non-app surface (/v1/* or web/cli) CANNOT spend App credits.
	cApp, _ := gin.CreateTestContext(httptest.NewRecorder())
	cApp.Request = httptest.NewRequest(http.MethodPost, "/api/influencer/v1/videos", nil)
	appInfo := &relaycommon.RelayInfo{
		UserId:            normalUser.Id,
		AppBillingSurface: "app",
		PriceData:         hosttypes.PriceData{Quota: 200000},
	}
	assert.Nil(t, service.CheckTaskFundingAvailability(cApp, appInfo))

	webInfo := &relaycommon.RelayInfo{
		UserId:    normalUser.Id,
		PriceData: hosttypes.PriceData{Quota: 200000},
	}
	assert.NotNil(t, service.CheckTaskFundingAvailability(cApp, webInfo))

	// ONE-WAY FALLBACK: User 503 with 40 Gateway credits and 0 App credits.
	user503 := &model.User{Id: 503, Username: "gw-503", AffCode: "g503", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 2000000}
	require.NoError(t, model.DB.Create(user503).Error)
	fallbackInfo := &relaycommon.RelayInfo{
		UserId:            user503.Id,
		AppBillingSurface: "app",
		PriceData:         hosttypes.PriceData{Quota: 200000},
	}
	assert.Nil(t, service.CheckTaskFundingAvailability(cApp, fallbackInfo))

	restoreNoFallback := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
		Enabled:                    true,
		AllowGatewayWalletFallback: false,
		AppleBundleID:              "app.xingjingpai",
		AccountTokenSalt:           "ctrl-test-salt-only",
	})
	defer restoreNoFallback()
	assert.NotNil(t, service.CheckTaskFundingAvailability(cApp, fallbackInfo))

	// Free onboarding multiview works at 0 balance via CheckTaskFundingAvailability + RefundTaskQuota.
	user504 := &model.User{Id: 504, Username: "new-504", AffCode: "n504", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 0}
	require.NoError(t, model.DB.Create(user504).Error)
	cFree, _ := gin.CreateTestContext(httptest.NewRecorder())
	cFree.Request = httptest.NewRequest(http.MethodPost, "/api/influencer/v1/characters", nil)
	freeInfo := &relaycommon.RelayInfo{
		UserId:              user504.Id,
		RequestId:           "req-free-504",
		TaskRelayInfo:       &relaycommon.TaskRelayInfo{PublicTaskID: "task-free-504"},
		IsPlayground:        true,
		AppBillingSurface:   "app",
		AppBenefitCandidate: &dto.AppBenefitCandidate{Kind: dto.AppBenefitFreeMultiview, Strict: true, DeviceHash: "dev-504"},
		PriceData:           hosttypes.PriceData{Quota: 10200},
	}
	session, apiErr := service.NewBillingSession(cFree, freeInfo, 10200)
	require.Nil(t, apiErr)
	require.NotNil(t, session)
	assert.Equal(t, dto.AppBenefitFreeMultiview, freeInfo.AppBenefitApplied)
	assert.Equal(t, 0, session.GetPreConsumedQuota())

	freeInfo.Billing = session
	common.SetContextKey(cFree, constant.ContextKeyCaptureSyncSettlement, true)
	require.NoError(t, service.SettleBilling(cFree, freeInfo, 10200))
	assert.Equal(t, 0, common.GetContextKeyInt(cFree, constant.ContextKeySyncSettledQuota))

	var consumedGrant model.AppOnboardingGrant
	require.NoError(t, model.DB.Where("user_id = ?", user504.Id).First(&consumedGrant).Error)
	assert.Equal(t, model.AppOnboardingStatusConsumed, consumedGrant.Status)

	// RefundTaskQuota restores onboarding eligibility even after settle if downstream fails.
	task := &model.Task{
		TaskID: "task-free-504",
		UserId: user504.Id,
		Quota:  0,
		PrivateData: model.TaskPrivateData{
			BillingSource:            service.BillingSourceApp,
			AppBillingReservationKey: freeInfo.AppBillingReservationKey,
			AppBenefitApplied:        freeInfo.AppBenefitApplied,
		},
	}
	assert.True(t, service.RefundTaskQuota(context.Background(), task, "upstream failed"))

	var grant model.AppOnboardingGrant
	require.NoError(t, model.DB.Where("user_id = ?", user504.Id).First(&grant).Error)
	assert.Equal(t, model.AppOnboardingStatusEligible, grant.Status)

	// WeChat webhook stub cleanly returns 501.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/influencer/v1/billing/webhooks/wechat", bytes.NewReader([]byte(`{}`))))
	assert.Equal(t, http.StatusNotImplemented, w.Code)

	// When APP_BILLING_ENABLED=false, Apple webhook and free onboarding character route return 503.
	r.POST("/api/influencer/v1/billing/webhooks/apple", PostInfluencerBillingWebhookApple)
	r.POST("/api/influencer/v1/characters", PostInfluencerCLICharacter)
	restoreDisabled := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
		Enabled:       false,
		AppleBundleID: "app.xingjingpai",
	})
	defer restoreDisabled()

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/influencer/v1/billing/webhooks/apple", bytes.NewReader([]byte(`{"signedPayload":"x"}`))))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)

	charBody, _ := common.Marshal(map[string]any{
		"request_id":                    "req-disabled-free-01",
		"surface":                       "app",
		"model":                         "gpt-image-2.6",
		"model_version":                 "flare",
		"view_mode":                     "turnaround_3",
		"resolution":                    "2K",
		"use_free_onboarding_multiview": true,
	})
	charReq := httptest.NewRequest(http.MethodPost, "/api/influencer/v1/characters", bytes.NewReader(charBody))
	charReq.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	r.ServeHTTP(w, charReq)
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)

	_ = time.Now()
}

func TestPostInfluencerBillingAppleRestoreVerifiedTransactionIDs(t *testing.T) {
	r, _, _ := setupAppBillingControllerTest(t)

	t.Run("invalid JWS returns non-nil empty verified_transaction_ids array and zero orders", func(t *testing.T) {
		body, err := common.Marshal(map[string]any{
			"signed_transactions": []string{"not-a-valid-jws"},
		})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/influencer/v1/billing/apple/restore", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), `"verified_transaction_ids":[]`)
		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				RestoredCount          int      `json:"restored_count"`
				ReplayedCount          int      `json:"replayed_count"`
				FailedCount            int      `json:"failed_count"`
				VerifiedTransactionIDs []string `json:"verified_transaction_ids"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.Equal(t, 0, resp.Data.RestoredCount)
		assert.Equal(t, 0, resp.Data.ReplayedCount)
		assert.Equal(t, 1, resp.Data.FailedCount)
		assert.NotNil(t, resp.Data.VerifiedTransactionIDs)
		assert.Empty(t, resp.Data.VerifiedTransactionIDs)

		var orderCount int64
		require.NoError(t, model.DB.Model(&model.AppBillingOrder{}).Count(&orderCount).Error)
		assert.Equal(t, int64(0), orderCount)
	})

	t.Run("mixed batch returns deduplicated verified transaction IDs excluding failed and blank entries", func(t *testing.T) {
		prev := verifyAndFulfillAppleTransaction
		t.Cleanup(func() { verifyAndFulfillAppleTransaction = prev })
		verifyAndFulfillAppleTransaction = func(_ context.Context, _ int, signedTx string) (*service.AppBillingFulfillmentResult, error) {
			tx1 := "tx-1"
			tx2 := " tx-2 "
			switch signedTx {
			case "okTx1", "duplicateOkTx1":
				return &service.AppBillingFulfillmentResult{
					Order:    &model.AppBillingOrder{ProviderTxID: &tx1},
					Replayed: false,
				}, nil
			case "replayTx2":
				return &service.AppBillingFulfillmentResult{
					Order:    &model.AppBillingOrder{ProviderTxID: &tx2},
					Replayed: true,
				}, nil
			default:
				return nil, service.ErrAppleJWSInvalid
			}
		}

		body, err := common.Marshal(map[string]any{
			"signed_transactions": []string{"okTx1", "replayTx2", "duplicateOkTx1", "badTx3", ""},
		})
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/influencer/v1/billing/apple/restore", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)

		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var resp struct {
			Success bool `json:"success"`
			Data    struct {
				RestoredCount          int      `json:"restored_count"`
				ReplayedCount          int      `json:"replayed_count"`
				FailedCount            int      `json:"failed_count"`
				VerifiedTransactionIDs []string `json:"verified_transaction_ids"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
		assert.True(t, resp.Success)
		assert.Equal(t, 2, resp.Data.RestoredCount)
		assert.Equal(t, 1, resp.Data.ReplayedCount)
		assert.Equal(t, 1, resp.Data.FailedCount)
		assert.Equal(t, []string{"tx-1", "tx-2"}, resp.Data.VerifiedTransactionIDs)
	})
}

func TestInfluencerAppBillingV3CatalogEligibilityAndAggregation(t *testing.T) {
	r, normalUser, _ := setupAppBillingControllerTest(t)
	nowUnix := time.Now().Unix()

	postProduct := func(payload map[string]any) *httptest.ResponseRecorder {
		body, err := common.Marshal(payload)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/influencer/admin/v1/billing/products", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Admin", "1")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// Reject invalid tier_code and non_renewing with non-once period.
	badTier := postProduct(map[string]any{
		"sku_code":                 "bad_tier",
		"product_type":             "subscription",
		"billing_period":           "monthly",
		"title":                    "非法档位",
		"currency":                 "CNY",
		"price_cents":              13800,
		"grant_quota":              15_000_000,
		"allowance_reset_interval": "none",
		"status":                   "active",
		"benefits":                 map[string]any{"tier_code": "invalid_tier"},
	})
	assert.Equal(t, http.StatusBadRequest, badTier.Code)

	badNonRenew := postProduct(map[string]any{
		"sku_code":                 "bad_nonrenew",
		"product_type":             "subscription",
		"billing_period":           "monthly",
		"title":                    "非法非续期",
		"currency":                 "CNY",
		"price_cents":              3800,
		"grant_quota":              5_000_000,
		"allowance_reset_interval": "none",
		"status":                   "active",
		"benefits":                 map[string]any{"non_renewing": true, "duration_days": 7},
	})
	assert.Equal(t, http.StatusBadRequest, badNonRenew.Code)

	// Create valid v3 starter pass and daily monthly SKU.
	starterAppleID := "app.xingjingpai.pass.weekly.newuser"
	w := postProduct(map[string]any{
		"sku_code":                 "starmiro_new_user_weekly",
		"product_type":             "subscription",
		"billing_period":           "once",
		"title":                    "新人专享周卡",
		"currency":                 "CNY",
		"price_cents":              3800,
		"grant_quota":              5_000_000,
		"allowance_reset_interval": "none",
		"apple_product_id":         starterAppleID,
		"status":                   "active",
		"sort_order":               10,
		"benefits": map[string]any{
			"daily_free_styling_1k":        5,
			"unlimited_image_upscale":      true,
			"image_upscale_daily_soft_cap": 50,
			"max_identities":               3,
			"tier_code":                    "starter",
			"new_user_only":                true,
			"non_renewing":                 true,
			"duration_days":                7,
		},
	})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	dailyAppleID := "app.xingjingpai.sub.daily_cadence.monthly"
	w = postProduct(map[string]any{
		"sku_code":                 "starmiro_daily_cadence_monthly",
		"product_type":             "subscription",
		"billing_period":           "monthly",
		"title":                    "日更版 包月",
		"currency":                 "CNY",
		"price_cents":              24800,
		"grant_quota":              30_000_000,
		"allowance_reset_interval": "none",
		"apple_product_id":         dailyAppleID,
		"status":                   "active",
		"sort_order":               40,
		"benefits": map[string]any{
			"daily_free_styling_1k":        10,
			"unlimited_image_upscale":      true,
			"image_upscale_daily_soft_cap": 50,
			"max_identities":               30,
			"priority_queue":               true,
			"tier_code":                    "daily",
		},
	})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	// Fresh user sees eligible=true on starter pass and new_user_weekly_available=true.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/influencer/v1/billing/catalog", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var catResp struct {
		Data struct {
			Subscriptions []struct {
				SKUCode  string `json:"sku_code"`
				Eligible bool   `json:"eligible"`
			} `json:"subscriptions"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &catResp))
	require.Len(t, catResp.Data.Subscriptions, 2)
	assert.Equal(t, "starmiro_new_user_weekly", catResp.Data.Subscriptions[0].SKUCode)
	assert.True(t, catResp.Data.Subscriptions[0].Eligible)

	// Overlapping starter pass (20 credits left) + upgraded daily sub (600 credits).
	require.NoError(t, model.DB.Create(&model.AppSubscription{
		UserID:             normalUser.Id,
		SKUCode:            "starmiro_new_user_weekly",
		Provider:           model.AppBillingProviderAppleIAP,
		OriginalTxID:       "orig-501-starter",
		LatestTxID:         "tx-501-starter",
		Environment:        "Production",
		Status:             model.AppSubscriptionStatusActive,
		AutoRenew:          false,
		CurrentPeriodStart: nowUnix - 86400,
		CurrentPeriodEnd:   nowUnix + 6*86400,
		AllowanceTotal:     5_000_000,
		AllowanceUsed:      4_000_000,
		AllowanceEpoch:     1,
		BenefitsJSON:       `{"daily_free_styling_1k":5,"unlimited_image_upscale":true,"max_identities":3,"tier_code":"starter","new_user_only":true,"non_renewing":true,"duration_days":7}`,
		CreatedAt:          nowUnix,
		UpdatedAt:          nowUnix,
	}).Error)
	require.NoError(t, model.DB.Create(&model.AppSubscription{
		UserID:             normalUser.Id,
		SKUCode:            "starmiro_daily_cadence_monthly",
		Provider:           model.AppBillingProviderAppleIAP,
		OriginalTxID:       "orig-501-daily",
		LatestTxID:         "tx-501-daily",
		Environment:        "Production",
		Status:             model.AppSubscriptionStatusActive,
		AutoRenew:          true,
		CurrentPeriodStart: nowUnix - 60,
		CurrentPeriodEnd:   nowUnix + 30*86400,
		AllowanceTotal:     30_000_000,
		AllowanceUsed:      0,
		AllowanceEpoch:     1,
		BenefitsJSON:       `{"daily_free_styling_1k":10,"unlimited_image_upscale":true,"max_identities":30,"priority_queue":true,"tier_code":"daily"}`,
		CreatedAt:          nowUnix,
		UpdatedAt:          nowUnix,
	}).Error)

	// Catalog flips eligible=false for starter pass, stays true for daily plan.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/influencer/v1/billing/catalog", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &catResp))
	assert.False(t, catResp.Data.Subscriptions[0].Eligible)
	assert.True(t, catResp.Data.Subscriptions[1].Eligible)

	// /billing/me aggregates 20 + 600 = 620 credits and max daily styling (10), returning daily sub as primary.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/influencer/v1/billing/me", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var meResp struct {
		Data struct {
			Balances struct {
				SubscriptionCredits   float64 `json:"subscription_credits"`
				TotalAvailableCredits float64 `json:"total_available_credits"`
			} `json:"balances"`
			Subscription struct {
				SKUCode   string `json:"sku_code"`
				AutoRenew bool   `json:"auto_renew"`
			} `json:"subscription"`
			Eligibility struct {
				NewUserWeeklyAvailable bool `json:"new_user_weekly_available"`
			} `json:"eligibility"`
			Benefits struct {
				DailyStyling1KLimit int `json:"daily_styling_1k_limit"`
			} `json:"benefits"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &meResp))
	assert.Equal(t, 620.0, meResp.Data.Balances.SubscriptionCredits)
	assert.Equal(t, 620.0, meResp.Data.Balances.TotalAvailableCredits)
	assert.Equal(t, "starmiro_daily_cadence_monthly", meResp.Data.Subscription.SKUCode)
	assert.True(t, meResp.Data.Subscription.AutoRenew)
	assert.False(t, meResp.Data.Eligibility.NewUserWeeklyAvailable)
	assert.Equal(t, 10, meResp.Data.Benefits.DailyStyling1KLimit)

	// Error mapping returns HTTP 409 new_user_offer_ineligible.
	errRouter := gin.New()
	errRouter.GET("/err", func(c *gin.Context) {
		writeAppBillingServiceError(c, service.ErrAppleNewUserOfferIneligible)
	})
	ew := httptest.NewRecorder()
	errRouter.ServeHTTP(ew, httptest.NewRequest(http.MethodGet, "/err", nil))
	assert.Equal(t, http.StatusConflict, ew.Code)
	assert.Contains(t, ew.Body.String(), "new_user_offer_ineligible")
}

func TestInfluencerAppBillingAdminUpdateAndUpsertProduct(t *testing.T) {
	r, _, _ := setupAppBillingControllerTest(t)

	send := func(method, path string, payload map[string]any) *httptest.ResponseRecorder {
		body, err := common.Marshal(payload)
		require.NoError(t, err)
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Test-Admin", "1")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// 1. Create product with wechat_product_code = null.
	createResp := send(http.MethodPost, "/api/influencer/admin/v1/billing/products", map[string]any{
		"sku_code":                 "starmiro_weekly_pro",
		"product_type":             "subscription",
		"billing_period":           "weekly",
		"title":                    "连续包周",
		"subtitle":                 "旧版",
		"currency":                 "CNY",
		"price_cents":              4800,
		"intro_price_cents":        2800,
		"intro_period":             "P1W",
		"grant_quota":              4_500_000,
		"allowance_reset_interval": "none",
		"apple_product_id":         "app.xingjingpai.sub.weekly.pro",
		"wechat_product_code":      nil,
		"status":                   "active",
		"sort_order":               10,
		"benefits":                 map[string]any{"daily_free_styling_1k": 5, "max_identities": 3},
	})
	require.Equal(t, http.StatusCreated, createResp.Code, createResp.Body.String())

	var created struct {
		Data struct {
			ID      int64 `json:"id"`
			Version int   `json:"version"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(createResp.Body.Bytes(), &created))
	require.Greater(t, created.Data.ID, int64(0))
	assert.Equal(t, 1, created.Data.Version)

	// 2. PUT update to inactive (setting wechat_product_code non-null and zeroing intro fields).
	updateResp := send(http.MethodPut, fmt.Sprintf("/api/influencer/admin/v1/billing/products/%d", created.Data.ID), map[string]any{
		"sku_code":                 "starmiro_weekly_pro",
		"product_type":             "subscription",
		"billing_period":           "weekly",
		"title":                    "连续包周（v2 已停用）",
		"subtitle":                 "已被 v3 新人一次性周卡替代",
		"currency":                 "CNY",
		"price_cents":              4800,
		"intro_price_cents":        0,
		"intro_period":             "",
		"grant_quota":              4_500_000,
		"allowance_reset_interval": "none",
		"apple_product_id":         "app.xingjingpai.sub.weekly.pro",
		"wechat_product_code":      "wx_weekly_legacy",
		"status":                   "inactive",
		"sort_order":               201,
		"benefits":                 map[string]any{"daily_free_styling_1k": 5, "max_identities": 3},
	})
	require.Equal(t, http.StatusOK, updateResp.Code, updateResp.Body.String())

	var updated struct {
		Data struct {
			Title             string `json:"title"`
			Status            string `json:"status"`
			IntroPriceCents   int64  `json:"intro_price_cents"`
			IntroPeriod       string `json:"intro_period"`
			WeChatProductCode string `json:"wechat_product_code"`
			SortOrder         int    `json:"sort_order"`
			Version           int    `json:"version"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(updateResp.Body.Bytes(), &updated))
	assert.Equal(t, "inactive", updated.Data.Status)
	assert.Equal(t, "连续包周（v2 已停用）", updated.Data.Title)
	assert.Equal(t, int64(0), updated.Data.IntroPriceCents)
	assert.Equal(t, "", updated.Data.IntroPeriod)
	assert.Equal(t, "wx_weekly_legacy", updated.Data.WeChatProductCode)
	assert.Equal(t, 201, updated.Data.SortOrder)
	assert.Equal(t, 2, updated.Data.Version)

	// Public catalog excludes the deactivated product.
	catW := httptest.NewRecorder()
	r.ServeHTTP(catW, httptest.NewRequest(http.MethodGet, "/api/influencer/v1/billing/catalog", nil))
	require.Equal(t, http.StatusOK, catW.Code)
	assert.NotContains(t, catW.Body.String(), "starmiro_weekly_pro")

	// 3. POST upsert update branch clears wechat_product_code back to null.
	upsertResp := send(http.MethodPost, "/api/influencer/admin/v1/billing/products", map[string]any{
		"sku_code":                 "starmiro_weekly_pro",
		"product_type":             "subscription",
		"billing_period":           "weekly",
		"title":                    "连续包周（已归档）",
		"subtitle":                 "仅保留历史订单查询",
		"currency":                 "CNY",
		"price_cents":              4800,
		"intro_price_cents":        0,
		"intro_period":             "",
		"grant_quota":              4_500_000,
		"allowance_reset_interval": "none",
		"apple_product_id":         "app.xingjingpai.sub.weekly.pro",
		"wechat_product_code":      nil,
		"status":                   "inactive",
		"sort_order":               202,
		"benefits":                 map[string]any{"daily_free_styling_1k": 5, "max_identities": 3},
	})
	require.Equal(t, http.StatusOK, upsertResp.Code, upsertResp.Body.String())

	var reloaded model.AppBillingProduct
	require.NoError(t, model.DB.First(&reloaded, created.Data.ID).Error)
	assert.Nil(t, reloaded.WeChatProductCode)
	assert.Equal(t, "连续包周（已归档）", reloaded.Title)
	assert.Equal(t, 202, reloaded.SortOrder)
	assert.Equal(t, 3, reloaded.Version)
}

func TestInfluencerAppBillingSingleViewOnboardingGating(t *testing.T) {
	r, normalUser, _ := setupAppBillingControllerTest(t)
	r.POST("/api/influencer/v1/styling", func(c *gin.Context) {
		c.Set("id", normalUser.Id)
		c.Set("username", normalUser.Username)
		c.Set("role", normalUser.Role)
		c.Set("group", "default")
		PostInfluencerCLIStyling(c)
	})

	// /billing/me advertises both onboarding flags as true initially.
	checkMe := func(want bool) {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/influencer/v1/billing/me", nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var meResp struct {
			Data struct {
				Onboarding struct {
					FreeMultiview2KAvailable  bool `json:"free_multiview_2k_available"`
					FreeSingleView1KAvailable bool `json:"free_single_view_1k_available"`
				} `json:"onboarding"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w.Body.Bytes(), &meResp))
		assert.Equal(t, want, meResp.Data.Onboarding.FreeMultiview2KAvailable)
		assert.Equal(t, want, meResp.Data.Onboarding.FreeSingleView1KAvailable)
	}
	checkMe(true)

	postStyling := func(payload map[string]any) *httptest.ResponseRecorder {
		body, err := common.Marshal(payload)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/api/influencer/v1/styling", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	baseSubject := []string{"https://example.com/creator-portrait.jpg"}
	cases := []struct {
		name     string
		body     map[string]any
		wantCode int
	}{
		{
			name: "rejects non-app cli surface",
			body: map[string]any{
				"request_id":                      "req-sv-nonapp-01",
				"surface":                         "cli",
				"model":                           "gpt-image-2.6",
				"model_version":                   "flare",
				"view_mode":                       "portrait",
				"resolution":                      "1K",
				"subject_images":                  baseSubject,
				"prompt":                          "white gray studio background",
				"use_free_onboarding_single_view": true,
			},
			wantCode: http.StatusBadRequest,
		},
		{
			name: "rejects web surface for mobile onboarding grant",
			body: map[string]any{
				"request_id":                      "req-sv-web-01",
				"surface":                         "web",
				"model":                           "gpt-image-2.6",
				"model_version":                   "flare",
				"view_mode":                       "portrait",
				"resolution":                      "1K",
				"subject_images":                  baseSubject,
				"prompt":                          "white gray studio background",
				"use_free_onboarding_single_view": true,
			},
			wantCode: http.StatusBadRequest,
		},
		{
			name: "rejects retouch mode",
			body: map[string]any{
				"request_id":                      "req-sv-retouch-01",
				"surface":                         "app",
				"mode":                            "retouch",
				"model":                           "gpt-image-2.6",
				"model_version":                   "flare",
				"view_mode":                       "portrait",
				"resolution":                      "1K",
				"subject_images":                  baseSubject,
				"prompt":                          "brighten lighting",
				"use_free_onboarding_single_view": true,
			},
			wantCode: http.StatusBadRequest,
		},
		{
			name: "rejects turnaround_3 view mode",
			body: map[string]any{
				"request_id":                      "req-sv-turnaround-01",
				"surface":                         "app",
				"model":                           "gpt-image-2.6",
				"model_version":                   "flare",
				"view_mode":                       "turnaround_3",
				"resolution":                      "1K",
				"subject_images":                  baseSubject,
				"prompt":                          "clean turnaround",
				"use_free_onboarding_single_view": true,
			},
			wantCode: http.StatusBadRequest,
		},
		{
			name: "rejects 2K resolution",
			body: map[string]any{
				"request_id":                      "req-sv-2k-01",
				"surface":                         "app",
				"model":                           "gpt-image-2.6",
				"model_version":                   "flare",
				"view_mode":                       "portrait",
				"resolution":                      "2K",
				"subject_images":                  baseSubject,
				"prompt":                          "white gray studio background",
				"use_free_onboarding_single_view": true,
			},
			wantCode: http.StatusBadRequest,
		},
		{
			name: "rejects non gpt-image-2.6 model",
			body: map[string]any{
				"request_id":                      "req-sv-model-01",
				"surface":                         "app",
				"model":                           "nano-banana-2",
				"view_mode":                       "portrait",
				"resolution":                      "1K",
				"subject_images":                  baseSubject,
				"prompt":                          "white gray studio background",
				"use_free_onboarding_single_view": true,
			},
			wantCode: http.StatusBadRequest,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := postStyling(tc.body)
			assert.Equal(t, tc.wantCode, w.Code, w.Body.String())
		})
	}

	// Consuming free_single_view_1k flips both flags to false in /billing/me.
	nowUnix := time.Now().Unix()
	require.NoError(t, model.DB.Create(&model.AppOnboardingGrant{
		UserID:     normalUser.Id,
		GrantKind:  model.AppOnboardingGrantKindSingleView1K,
		Status:     model.AppOnboardingStatusConsumed,
		ConsumedAt: nowUnix,
		CreatedAt:  nowUnix,
		UpdatedAt:  nowUnix,
	}).Error)
	checkMe(false)

	// When APP_BILLING_ENABLED=false, free single-view styling returns 503.
	restoreDisabled := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
		Enabled:       false,
		AppleBundleID: "app.xingjingpai",
	})
	defer restoreDisabled()
	w := postStyling(map[string]any{
		"request_id":                      "req-sv-disabled-01",
		"surface":                         "app",
		"model":                           "gpt-image-2.6",
		"model_version":                   "flare",
		"view_mode":                       "portrait",
		"resolution":                      "1K",
		"subject_images":                  baseSubject,
		"prompt":                          "white gray studio background",
		"use_free_onboarding_single_view": true,
	})
	assert.Equal(t, http.StatusServiceUnavailable, w.Code, w.Body.String())
}

func TestUnifiedAppBillingContractInfluencerRoutes(t *testing.T) {
	fundingModes := []struct {
		name              string
		allowFallback     bool
		walletQuota       int
		appPermanentQuota int64
		wantStatus        int
	}{
		{
			name:              "app_wallet_only_fallback_disabled",
			allowFallback:     false,
			walletQuota:       0,
			appPermanentQuota: 500_000,
			wantStatus:        http.StatusOK,
		},
		{
			name:              "gateway_wallet_fallback_enabled",
			allowFallback:     true,
			walletQuota:       500_000,
			appPermanentQuota: 0,
			wantStatus:        http.StatusOK,
		},
		{
			name:              "fallback_disabled_rejects_gateway_only_wallet",
			allowFallback:     false,
			walletQuota:       500_000,
			appPermanentQuota: 0,
			wantStatus:        http.StatusForbidden,
		},
	}

	routes := []struct {
		name string
		path string
		body func(parentTaskID, imageURL, videoURL string, reqID string) gin.H
	}{
		{
			name: "characters",
			path: "/characters",
			body: func(_, _, _ string, reqID string) gin.H {
				return gin.H{
					"request_id": reqID,
					"surface":    "app",
					"model":      "gpt-image-2.6",
					"view_mode":  "portrait",
					"resolution": "1K",
					"prompt":     "studio portrait",
				}
			},
		},
		{
			name: "multiview",
			path: "/characters/app-billing-parent/multiview",
			body: func(_, _, _ string, reqID string) gin.H {
				return gin.H{
					"request_id": reqID,
					"surface":    "app",
				}
			},
		},
		{
			name: "styling",
			path: "/styling",
			body: func(_, imageURL, _ string, reqID string) gin.H {
				return gin.H{
					"request_id":     reqID,
					"surface":        "app",
					"model":          "gpt-image-2.6",
					"subject_images": []string{imageURL},
					"prompt":         "editorial portrait",
				}
			},
		},
		{
			name: "style_extracts",
			path: "/style-extracts",
			body: func(_, imageURL, _ string, reqID string) gin.H {
				return gin.H{
					"request_id":  reqID,
					"surface":     "app",
					"dimension":   "outfit",
					"image_url":   imageURL,
					"source_kind": "album",
				}
			},
		},
		{
			name: "videos",
			path: "/videos",
			body: func(_, imageURL, videoURL string, reqID string) gin.H {
				return gin.H{
					"request_id": reqID,
					"surface":    "app",
					"video_url":  videoURL,
					"image_urls": []string{imageURL},
				}
			},
		},
		{
			name: "upscales",
			path: "/upscales",
			body: func(_, imageURL, _ string, reqID string) gin.H {
				return gin.H{
					"request_id": reqID,
					"surface":    "app",
					"media_type": "image",
					"model":      service.ModelVolcImageUpscale,
					"image_url":  imageURL,
				}
			},
		},
	}

	for _, route := range routes {
		for _, mode := range fundingModes {
			t.Run(route.name+"/"+mode.name, func(t *testing.T) {
				engine, user, _ := seedPrivateInfControlPlaneFixture(t)
				require.NoError(t, model.DB.AutoMigrate(
					&model.AppCreditWallet{},
					&model.AppSubscription{},
					&model.AppQuotaReservation{},
					&model.AppOnboardingGrant{},
					&model.AppBenefitCounter{},
					&model.AppBillingOrder{},
					&model.SubscriptionPreConsumeRecord{},
				))

				// Seed legacy sunburst route for multiview and seedance-2-6 route for videos.
				sunburstCh := model.Channel{
					Id: 26, Name: "multiview-fixture", Type: constant.ChannelTypeOpenAI,
					Status: common.ChannelStatusEnabled, Models: influencerImageModel,
					Group: influencerImageGroup, Key: "k-mv",
					OtherSettings: `{"image_task_contract":{"protocol":"openai_multipart","modes":["text","reference"],"sizes":["1024x576"]}}`,
				}
				require.NoError(t, model.DB.Create(&sunburstCh).Error)
				require.NoError(t, model.DB.Create(&model.Ability{
					Group: influencerImageGroup, Model: influencerImageModel, ChannelId: sunburstCh.Id, Enabled: true,
				}).Error)
				require.NoError(t, model.DB.Model(&model.Channel{}).Where("id = ?", 25).Update("type", constant.ChannelTypeApiMart).Error)
				video26Ch := model.Channel{
					Id: 27, Name: "video-26-720p-fixture", Type: constant.ChannelTypeApiMart,
					Status: common.ChannelStatusEnabled, Models: service.InfluencerVideoModelSeedance26,
					Group: "seedance-2-6-720p-plus", Key: "k-vid26",
				}
				require.NoError(t, model.DB.Create(&video26Ch).Error)
				require.NoError(t, model.DB.Create(&model.Ability{
					Group: "seedance-2-6-720p-plus", Model: service.InfluencerVideoModelSeedance26, ChannelId: video26Ch.Id, Enabled: true,
				}).Error)
				require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","gpt-image-2.6-eco":"Standard Eco","gpt-image-2.5-sunburst-image":"Image","seedance-2-5-720p-plus":"Video 720p","seedance-2-6-720p-plus":"Video 26 720p"}`))
				require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"gpt-image-2.6-eco":0.5,"gpt-image-2.5-sunburst-image":1,"seedance-2-5-720p-plus":1,"seedance-2-6-720p-plus":1,"inf-gpt-image-2.6":0.8,"inf-volc-image-upscale":2,"inf-planner-multimodal":1}`))
				require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["gpt-image-2.5-sunburst-image"]`))
				modeBytes, err := common.Marshal(map[string]string{
					"gpt-image-2.6":                        billing_setting.BillingModeTieredExpr,
					influencerImageModel:                   billing_setting.BillingModeTieredExpr,
					service.ModelVolcImageUpscale:          billing_setting.BillingModeTieredExpr,
					influencerMotionModel:                  billing_setting.BillingModeTieredExpr,
					service.InfluencerVideoModelSeedance26: billing_setting.BillingModeTieredExpr,
				})
				require.NoError(t, err)
				exprBytes, err := common.Marshal(map[string]string{
					"gpt-image-2.6":                        `u("resolution") == "4K" ? tier("4k", u("image_count") * 0.052) : u("resolution") == "2K" ? tier("2k", u("image_count") * 0.039) : tier("1k", u("image_count") * 0.011)`,
					influencerImageModel:                   `tier("fixture", fixed(0.01)) * image_count`,
					service.ModelVolcImageUpscale:          `tier("image", fixed(0.001)) * image_count`,
					influencerMotionModel:                  `tier("base", u("seconds") * 0.01)`,
					service.InfluencerVideoModelSeedance26: `tier("base", u("seconds") * 0.01)`,
				})
				require.NoError(t, err)
				require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
					"billing_setting.billing_mode": string(modeBytes),
					"billing_setting.billing_expr": string(exprBytes),
				}))
				model.InvalidatePricingCache()

				restoreBilling := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
					Enabled:                    true,
					AllowGatewayWalletFallback: mode.allowFallback,
					AppleBundleID:              "app.xingjingpai",
					AccountTokenSalt:           "ctrl-contract-salt-only",
					OnboardingDeviceMaxGrants:  2,
				})
				t.Cleanup(restoreBilling)

				const clip = "synthetic reference bytes"
				metadata := service.InfluencerVideoMetadata{Duration: 5, VideoDuration: 5, Width: 720, Height: 1280, FrameRate: 24, VideoCodec: "h264", Container: "mp4", SizeBytes: int64(len(clip))}
				local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = io.WriteString(w, clip)
				}))
				t.Cleanup(local.Close)

				fetch := system_setting.GetFetchSetting()
				oldFetch := *fetch
				fetch.EnableSSRFProtection = false
				if service.GetHttpClient() == nil {
					service.InitHttpClient()
				}
				oldClient, oldBrowser, oldInspector := influencerReferenceHTTPClient, service.InfluencerBrowserVideoPreparer, service.InfluencerVideoInspector
				oldResolver := net.DefaultResolver
				net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
					return nil, fmt.Errorf("unexpected DNS in app billing contract test")
				}}
				t.Cleanup(func() {
					requireBackgroundJobsDrained(t)
					*fetch = oldFetch
					net.DefaultResolver = oldResolver
					influencerReferenceHTTPClient, service.InfluencerBrowserVideoPreparer, service.InfluencerVideoInspector = oldClient, oldBrowser, oldInspector
				})
				service.InfluencerBrowserVideoPreparer = func(ctx context.Context, _ string, userID int, declaration service.InfluencerVideoMetadata, valid func(string) bool) (service.PreparedInfluencerVideo, error) {
					return oldBrowser(ctx, local.URL+"/reference", userID, declaration, valid)
				}
				service.InfluencerVideoInspector = func(ctx context.Context, _ string, userID int, valid func(string) bool) (service.PreparedInfluencerVideo, error) {
					return oldBrowser(ctx, local.URL+"/reference", userID, metadata, valid)
				}
				pngBytes := influencerPresetTestPNG(t, 128, 128)
				influencerReferenceHTTPClient = &http.Client{Transport: influencerImageTransport{pngBytes}}

				parent := model.Task{
					TaskID:      "app-billing-parent",
					UserId:      user.Id,
					Action:      ActionInfluencerSheet,
					Status:      model.TaskStatusSuccess,
					Properties:  model.Properties{OriginModelName: influencerImageModel, Input: `{"tier":"normal","selection":{},"brief":"a portrait"}`},
					PrivateData: model.TaskPrivateData{ResultURL: "https://example.test/parent.png"},
				}
				require.NoError(t, model.DB.Create(&parent).Error)

				imageURL := createInfluencerCLIImageUpload(t, user.Id, "uploads/app-billing-in.png", pngBytes)
				driver, ok := storage.GetStorageDriver().(*influencerCLIImageTestDriver)
				require.True(t, ok)
				videoURL := driver.GetPublicURL("uploads/app-billing-ref.mp4")
				require.NoError(t, model.CreateFile(&model.File{
					FileId: "app-billing-ref-video", UserId: user.Id, FileName: "app-billing-ref.mp4",
					StorageKey: "uploads/app-billing-ref.mp4", UploadPath: "uploads", FileUrl: videoURL,
					MimeType: "video/mp4", FileSize: metadata.SizeBytes, Status: model.FileStatusActive,
					ExpiresAt: time.Now().Add(time.Hour),
				}))

				require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", mode.walletQuota).Error)
				require.NoError(t, model.DB.Create(&model.AppCreditWallet{
					UserID: user.Id, PermanentQuota: mode.appPermanentQuota, UpdatedAt: time.Now().Unix(),
				}).Error)

				reqID := fmt.Sprintf("abg-%s-%s", route.name, mode.name)
				rec, resp := influencerCLIAPIRequest(t, engine, http.MethodPost, route.path, route.body(parent.TaskID, imageURL, videoURL, reqID))
				require.Equal(t, mode.wantStatus, rec.Code, rec.Body.String())

				if mode.wantStatus == http.StatusOK {
					data, ok := resp["data"].(map[string]any)
					require.True(t, ok, rec.Body.String())
					taskID, _ := data["task_id"].(string)
					require.NotEmpty(t, taskID)
					var task model.Task
					require.NoError(t, model.DB.Where("task_id = ?", taskID).First(&task).Error)
					assert.Equal(t, "app", task.PrivateData.GenerationQueue.BillingSurface)
					return
				}
				assert.Equal(t, "insufficient_user_quota", resp["code"], rec.Body.String())
			})
		}
	}
}

func TestUnifiedAppBillingContractResearchRoutes(t *testing.T) {
	publicRT := controllerRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "www.tiktok.com" {
			return &http.Response{StatusCode: http.StatusForbidden, Header: http.Header{"Content-Type": []string{"text/html"}}, Body: io.NopCloser(strings.NewReader("captcha"))}, nil
		}
		return &http.Response{StatusCode: http.StatusNotFound, Header: http.Header{"Content-Type": []string{"text/plain"}}, Body: io.NopCloser(strings.NewReader("unused"))}, nil
	})
	upstreamRT := controllerRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(r.URL.Path, "fetch_one_video"):
			body := `{"code":200,"data":{"aweme_detail":{"aweme_id":"7717150431624957210","desc":"Douyin test","author":{"unique_id":"dyuser","nickname":"DY"},"video":{"duration":5000,"play_addr":{"url_list":["https://v26-web.douyinvod.com/clip.mp4"]}}}}}`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		case strings.Contains(r.URL.Path, "/v1/audio/transcriptions"):
			body := `{"language":"en","duration":10,"segments":[{"start":0,"end":2,"text":"ASR hook"}]}`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		case strings.Contains(r.URL.Path, "comments"):
			body := `{"code":200,"data":{"comments":[{"comment_id":"c1","author":{"name":"Alice"},"content":"First comment","like_count":25}]}}`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		case strings.Contains(r.URL.Path, "get_channel_id"):
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"code":200,"data":{"channel_id":"UCtest1234567890123456"}}`))}, nil
		case strings.Contains(r.URL.Path, "get_channel_videos"):
			body := `{"code":200,"data":{"videos":[{"video_id":"v1","title":"Clip","author_handle":"@demo","length_seconds":120,"view_count":500}]}}`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		default:
			body := `{"code":200,"data":{"videos":[{"video_id":"abc12345678","title":"Viral clip","author_handle":"@creator","length_seconds":60,"view_count":12000}]}}`
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
	})

	routes := []struct {
		name string
		path string
		body string
	}{
		{"video", "/api/research/v1/video", `{"url":"https://www.douyin.com/video/7717150431624957210"}`},
		{"transcript", "/api/research/v1/transcript", `{"url":"https://www.tiktok.com/@mason.automate/video/7717060767236902159","head_sec":15,"asr_fallback":true}`},
		{"search", "/api/research/v1/search", `{"platform":"yt","query":"ai"}`},
		{"channel", "/api/research/v1/channel", `{"platform":"yt","handle":"@demo","limit":10}`},
		{"comments", "/api/research/v1/comments", `{"url":"https://www.youtube.com/watch?v=dQw4w9WgXcQ","top":1}`},
	}

	modes := []struct {
		name              string
		headers           map[string]string
		allowFallback     bool
		walletQuota       int
		appPermanentQuota int64
		wantStatus        int
		wantPackCharged   bool
		wantWalletCharged bool
	}{
		{
			name:              "app_wallet_only_fallback_disabled",
			headers:           map[string]string{"X-Client-Surface": "ios"},
			allowFallback:     false,
			walletQuota:       0,
			appPermanentQuota: 500_000,
			wantStatus:        http.StatusOK,
			wantPackCharged:   true,
		},
		{
			name:              "gateway_wallet_fallback_enabled",
			headers:           map[string]string{"X-Client-Surface": "ios"},
			allowFallback:     true,
			walletQuota:       500_000,
			appPermanentQuota: 0,
			wantStatus:        http.StatusOK,
			wantWalletCharged: true,
		},
		{
			name:              "fallback_disabled_rejects_gateway_only_wallet",
			headers:           map[string]string{"X-Client-Surface": "ios"},
			allowFallback:     false,
			walletQuota:       500_000,
			appPermanentQuota: 0,
			wantStatus:        http.StatusPaymentRequired,
		},
	}

	for _, route := range routes {
		for _, mode := range modes {
			t.Run(route.name+"/"+mode.name, func(t *testing.T) {
				restoreBilling := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
					Enabled:                    true,
					AllowGatewayWalletFallback: mode.allowFallback,
				})
				t.Cleanup(restoreBilling)

				engine, user, grantedPAT, _ := setupResearchControllerFixture(t, publicRT, upstreamRT)
				require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", mode.walletQuota).Error)
				require.NoError(t, model.DB.Create(&model.AppCreditWallet{
					UserID: user.Id, PermanentQuota: mode.appPermanentQuota, UpdatedAt: time.Now().Unix(),
				}).Error)

				req := httptest.NewRequest(http.MethodPost, route.path, strings.NewReader(route.body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+grantedPAT)
				for k, v := range mode.headers {
					req.Header.Set(k, v)
				}
				rec := httptest.NewRecorder()
				engine.ServeHTTP(rec, req)

				require.Equal(t, mode.wantStatus, rec.Code, rec.Body.String())

				var reloadedUser model.User
				require.NoError(t, model.DB.First(&reloadedUser, user.Id).Error)
				var reloadedWallet model.AppCreditWallet
				require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&reloadedWallet).Error)

				if mode.wantStatus == http.StatusPaymentRequired {
					assert.Contains(t, rec.Body.String(), "insufficient_balance")
					assert.Equal(t, mode.walletQuota, reloadedUser.Quota)
					assert.Equal(t, mode.appPermanentQuota, reloadedWallet.PermanentQuota)
					return
				}

				var resvs []model.AppQuotaReservation
				require.NoError(t, model.DB.Where("user_id = ?", user.Id).Order("id ASC").Find(&resvs).Error)
				require.NotEmpty(t, resvs)
				var totalPack, totalWallet int64
				for _, resv := range resvs {
					assert.Equal(t, model.AppReservationStatusSettled, resv.Status)
					assert.True(t, strings.HasSuffix(resv.ReservationKey, ":research"))
					totalPack += resv.PackConsumed
					totalWallet += resv.WalletConsumed
				}
				if mode.wantPackCharged {
					assert.Greater(t, totalPack, int64(0))
					assert.Equal(t, int64(0), totalWallet)
					assert.Less(t, reloadedWallet.PermanentQuota, mode.appPermanentQuota)
					assert.Equal(t, 0, reloadedUser.Quota)
				}
				if mode.wantWalletCharged {
					assert.Greater(t, totalWallet, int64(0))
					assert.Equal(t, int64(0), totalPack)
					assert.Less(t, reloadedUser.Quota, mode.walletQuota)
					assert.Equal(t, int64(0), reloadedWallet.PermanentQuota)
				}
			})
		}
	}

	for _, edition := range []string{"cn", "global"} {
		t.Run("video/edition_header_"+edition, func(t *testing.T) {
			restoreBilling := setting.SetAppBillingConfigOverride(&setting.AppBillingConfig{
				Enabled:                    true,
				AllowGatewayWalletFallback: false,
			})
			t.Cleanup(restoreBilling)

			engine, user, grantedPAT, _ := setupResearchControllerFixture(t, publicRT, upstreamRT)
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", 0).Error)
			require.NoError(t, model.DB.Create(&model.AppCreditWallet{
				UserID: user.Id, PermanentQuota: 500_000, UpdatedAt: time.Now().Unix(),
			}).Error)

			req := httptest.NewRequest(http.MethodPost, "/api/research/v1/video", strings.NewReader(`{"url":"https://www.douyin.com/video/7717150431624957210"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+grantedPAT)
			req.Header.Set("X-Client-Surface", "web")
			req.Header.Set("X-Starmiro-Edition", edition)
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			var w model.AppCreditWallet
			require.NoError(t, model.DB.Where("user_id = ?", user.Id).First(&w).Error)
			assert.Less(t, w.PermanentQuota, int64(500_000))
		})
	}
}
