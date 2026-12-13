package service

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRealtimeGenerationQuotaRequiresOriginalFiniteAllowance(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
	}{
		{name: "missing"},
		{name: "invalid type", value: "1000"},
		{name: "zero", value: 0},
		{name: "negative", value: -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, info := setupSubscriptionDebtBilling(t, 0, 10000)
			if tc.value != nil {
				ctx.Set("token_quota", tc.value)
			}
			apiErr := CheckRealtimeGenerationQuota(ctx, info)
			require.NotNil(t, apiErr)
			assert.Equal(t, types.ErrorCodePreConsumeTokenQuotaFailed, apiErr.GetErrorCode())
			assert.True(t, types.IsSkipRetryError(apiErr))
		})
	}
}

func TestRealtimeGenerationQuotaPreservesNativeExemptions(t *testing.T) {
	setupSubscriptionDebtBilling(t, 0, 10000)
	for _, info := range []*relaycommon.RelayInfo{
		{IsChannelTest: true},
		{UserId: 1, IsPlayground: true},
		{UserId: 1, TokenUnlimited: true},
	} {
		assert.Nil(t, CheckRealtimeGenerationQuota(nil, info), "native exempt path must not need a token identity or original allowance")
	}
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = 1").Update("quota", -1).Error)
	apiErr := CheckRealtimeGenerationQuota(nil, &relaycommon.RelayInfo{UserId: 1, TokenUnlimited: true})
	require.NotNil(t, apiErr)
	assert.Equal(t, types.ErrorCodeInsufficientUserQuota, apiErr.GetErrorCode())
}

func TestRealtimeGenerationQuotaUsesBothNativeTokenSnapshots(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		durable, cached, used int
	}{
		{name: "stale positive cache", durable: 0, cached: 1000},
		{name: "pending cache reservation", durable: 1000, cached: 0},
		{name: "both snapshots await own debit", durable: 1000, cached: 1000, used: 1000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, info := setupSubscriptionDebtBilling(t, 0, 10000)
			previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
			common.SetMainDatabaseType(common.DatabaseTypeSQLite)
			t.Setenv("LOG_SQL_DSN", "")
			require.NoError(t, model.InitLogDB())
			t.Cleanup(func() {
				common.SetMainDatabaseType(previousMainType)
				common.SetLogDatabaseType(previousLogType)
			})
			ctx.Set("token_quota", 1000)
			info.RealtimeConsumedQuota = tc.used
			server := miniredis.RunT(t)
			previousRDB, previousRedis := common.RDB, common.RedisEnabled
			client := redis.NewClient(&redis.Options{Addr: server.Addr()})
			common.RDB, common.RedisEnabled = client, true
			t.Cleanup(func() {
				require.NoError(t, client.Close())
				common.RDB, common.RedisEnabled = previousRDB, previousRedis
			})
			// Seed a signed Redis token cache holding tc.cached, then set SQL to tc.durable
			// so CheckRealtimeGenerationQuota observes both snapshots through CacheMAC.
			require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", info.TokenId).Update("remain_quota", tc.cached).Error)
			cachedToken, err := model.GetTokenByKey(info.TokenKey, true)
			require.NoError(t, err)
			require.Equal(t, tc.cached, cachedToken.RemainQuota)
			require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", info.TokenId).Update("remain_quota", tc.durable).Error)
			apiErr := CheckRealtimeGenerationQuota(ctx, info)
			require.NotNil(t, apiErr)
			assert.Equal(t, types.ErrorCodePreConsumeTokenQuotaFailed, apiErr.GetErrorCode())
		})
	}
}

func TestRealtimeGenerationQuotaLimitIncreaseNeedsNewConnection(t *testing.T) {
	ctx, info := setupSubscriptionDebtBilling(t, 0, 10000)
	ctx.Set("token_quota", 1000)
	info.RealtimeConsumedQuota = 1000
	require.NoError(t, model.DB.Model(&model.Token{}).Where("id = ?", info.TokenId).Update("remain_quota", 2000).Error)
	apiErr := CheckRealtimeGenerationQuota(ctx, info)
	require.NotNil(t, apiErr)
	assert.Equal(t, types.ErrorCodePreConsumeTokenQuotaFailed, apiErr.GetErrorCode())
	// A newly authenticated connection receives the new allowance snapshot.
	ctx.Set("token_quota", 2000)
	info.RealtimeConsumedQuota = 0
	assert.Nil(t, CheckRealtimeGenerationQuota(ctx, info))
}

func TestPreWssConsumeQuota_RejectsMaxQuotaOverflow(t *testing.T) {
	oldModels, oldGroups := ratio_setting.ModelRatio2JSONString(), ratio_setting.GroupRatio2JSONString()
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"maxquota-realtime":1}`))
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"maxquota-test":1}`))
	t.Cleanup(func() {
		require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(oldModels))
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroups))
	})

	usage := &dto.RealtimeUsage{InputTokens: 80, TotalTokens: 80}
	usage.InputTokenDetails.TextTokens = 80
	const expr = `tier("base", p * 2 + c * 2)`

	for _, tc := range []struct {
		name       string
		wallet     int
		total      int64
		preference string
	}{
		{name: "wallet billing", wallet: 100000, total: 0, preference: "wallet_only"},
		{name: "subscription billing", wallet: 0, total: 1000, preference: "subscription_only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, info := setupSubscriptionDebtBilling(t, tc.wallet, tc.total)
			info.UserSetting.BillingPreference = tc.preference
			info.ChannelMeta = &relaycommon.ChannelMeta{ChannelId: 1, UpstreamModelName: "maxquota-realtime"}
			info.OriginModelName = "maxquota-realtime"
			info.UserGroup, info.UsingGroup = "maxquota-test", "maxquota-test"
			info.StartTime = time.Now()
			info.PriceData.GroupRatioInfo.GroupRatio = 1
			info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
				BillingMode:  "tiered_expr",
				ExprString:   expr,
				ExprHash:     billingexpr.ExprHashString(expr),
				GroupRatio:   1,
				QuotaPerUnit: common.QuotaPerUnit,
			}
			require.Nil(t, PreConsumeBilling(ctx, 100, info))
			info.RealtimeConsumedQuota = common.MaxQuota - 10

			err := PreWssConsumeQuota(ctx, info, usage)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "exceeds request limit")
			assert.Equal(t, common.MaxQuota-10, info.RealtimeConsumedQuota)
		})
	}
}
