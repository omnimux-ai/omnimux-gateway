package model

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestCatalogHealthAndVisibilityDatabaseMatrix(t *testing.T) {
	t.Setenv("OMNIMUX_MODEL_CATALOG_ALLOW_UNCONTRACTED", "")

	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(filepath.Join(t.TempDir(), "catalog_health.db"))
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}

			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			sqlDB.SetMaxOpenConns(1)

			previousDB, previousLOGDB := DB, LOG_DB
			previousMainType, previousLogType := common.MainDatabaseType(), common.LogDatabaseType()
			previousMemoryCache, previousRedis := common.MemoryCacheEnabled, common.RedisEnabled
			previousSelfUse := operation_setting.SelfUseModeEnabled
			originalAutoGroups := setting.AutoGroups2JsonString()
			originalUsableGroups := setting.UserUsableGroups2JSONString()
			originalRatios := ratio_setting.GroupRatio2JSONString()

			common.OptionMapRWMutex.Lock()
			originalOptionMap := common.OptionMap
			common.OptionMap = make(map[string]string)
			common.OptionMapRWMutex.Unlock()

			DB = db
			LOG_DB = db
			common.SetDatabaseTypes(common.DatabaseType(dialect), common.DatabaseType(dialect))
			common.MemoryCacheEnabled = false
			common.RedisEnabled = false
			operation_setting.SelfUseModeEnabled = false
			initCol()
			InvalidatePricingCache()

			cleanupTables := func() {
				for _, table := range []string{"abilities", "channels", "models", "vendors", "options"} {
					if db.Migrator().HasTable(table) {
						_ = db.Exec("DELETE FROM " + table).Error
					}
				}
			}

			t.Cleanup(func() {
				cleanupTables()
				common.OptionMapRWMutex.Lock()
				common.OptionMap = originalOptionMap
				common.OptionMapRWMutex.Unlock()
				require.NoError(t, setting.UpdateAutoGroupsByJsonString(originalAutoGroups))
				require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(originalUsableGroups))
				require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(originalRatios))
				operation_setting.SelfUseModeEnabled = previousSelfUse
				common.MemoryCacheEnabled = previousMemoryCache
				common.RedisEnabled = previousRedis
				DB, LOG_DB = previousDB, previousLOGDB
				common.SetDatabaseTypes(previousMainType, previousLogType)
				initCol()
				InvalidatePricingCache()
				assert.NoError(t, sqlDB.Close())
			})

			// Migrate twice to verify idempotency across all dialects.
			require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}, &Model{}, &Vendor{}, &Option{}))
			require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}, &Model{}, &Vendor{}, &Option{}))
			cleanupTables()

			var version string
			versionQuery := "SELECT version()"
			if dialect == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("%s version: %s", dialect, version)

			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"Auto","default":"Default","data-reader":"Data Reader"}`))
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"data-reader":1,"vip":1}`))
			require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default","data-reader"]`))

			tagPrimary := "matrix-primary"
			tagPrivate := "data-api"
			tagInternal := "internal"
			ch1 := Channel{Name: "matrix-primary-llm", Tag: &tagPrimary, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k1", Group: "default", Models: "gemini-3.8-flash"}
			ch2 := Channel{Name: "matrix-reader-line", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k2", Group: "data-reader", Models: "jina-reader-v1"}
			chPrivate := Channel{Name: "matrix-private-research", Tag: &tagPrivate, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k3", Group: "private-research", Models: "zz-internal-research"}
			chInternal := Channel{Name: "matrix-internal-sidecar", Tag: &tagInternal, Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k4", Group: "default,internal-sidecar", Models: "zz-internal-sidecar"}
			chDisabled := Channel{Name: "matrix-dormant", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusManuallyDisabled, Key: "k5", Group: "dormant-group", Models: "gpt-5.4"}
			require.NoError(t, db.Create(&ch1).Error)
			require.NoError(t, db.Create(&ch2).Error)
			require.NoError(t, db.Create(&chPrivate).Error)
			require.NoError(t, db.Create(&chInternal).Error)
			require.NoError(t, db.Create(&chDisabled).Error)

			require.NoError(t, db.Create([]*Model{
				{ModelName: "gemini-3.8-flash", Status: 1},
				{ModelName: "jina-reader-v1", Status: 1},
				{ModelName: "zz-internal-research", Status: 1},
				{ModelName: "zz-internal-sidecar", Status: 1},
			}).Error)
			require.NoError(t, db.Create([]*Ability{
				{Group: "default", Model: "gemini-3.8-flash", ChannelId: ch1.Id, Enabled: true},
				{Group: "data-reader", Model: "jina-reader-v1", ChannelId: ch2.Id, Enabled: true},
				{Group: "private-research", Model: "zz-internal-research", ChannelId: chPrivate.Id, Enabled: true},
				{Group: "default", Model: "zz-internal-sidecar", ChannelId: chInternal.Id, Enabled: true},
				{Group: "internal-sidecar", Model: "zz-internal-sidecar", ChannelId: chInternal.Id, Enabled: true},
				{Group: "dormant-group", Model: "gpt-5.4", ChannelId: chDisabled.Id, Enabled: false},
			}).Error)

			mpgValue, err := common.Marshal(PricingGroupConfig{
				Version: 1,
				Models: map[string]PricingGroupEntry{
					"gemini-3.8-flash": {DefaultGroup: "default", GroupOrder: []string{"default"}},
					"jina-reader-v1":   {DefaultGroup: "data-reader", GroupOrder: []string{"data-reader"}},
				},
			})
			require.NoError(t, err)
			require.NoError(t, db.Save(&Option{Key: PricingGroupConfigKey, Value: string(mpgValue)}).Error)

			activeGroups, ok := GetActiveAbilityGroups()
			require.True(t, ok)
			assert.Contains(t, activeGroups, "default")
			assert.Contains(t, activeGroups, "data-reader")
			assert.NotContains(t, activeGroups, "dormant-group")

			ctx := context.Background()
			cleanReport, err := CheckCatalogHealth(ctx)
			require.NoError(t, err)
			assert.True(t, cleanReport.Healthy)
			assert.True(t, cleanReport.CatalogContractGate)
			assert.Empty(t, cleanReport.AutoGroupCoverageGaps)
			assert.Empty(t, cleanReport.EmptyUsableGroups)
			assert.Empty(t, cleanReport.LiteralAutoChannels)
			assert.Empty(t, cleanReport.DisabledModelAbilities)
			assert.Empty(t, cleanReport.UncontractedServed)
			assert.Equal(t, []string{"zz-internal-research", "zz-internal-sidecar"}, cleanReport.InternalUnlistedServed)
			assert.Empty(t, cleanReport.PricingGroupConfigIssues)

			// Inject drift across options, channels, abilities, exact/prefix disabled metadata, and pricing group config.
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"auto":"Auto","default":"Default","data-reader":"Data Reader","ghost-empty":"Ghost"}`))
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"data-reader":1,"ghost-empty":1,"vip":1}`))
			require.NoError(t, setting.UpdateAutoGroupsByJsonString(`["default"]`))

			chAuto := Channel{Name: "matrix-legacy-auto", Type: constant.ChannelTypeOpenAI, Status: common.ChannelStatusEnabled, Key: "k4", Group: "default,auto", Models: "whisper-1"}
			require.NoError(t, db.Create(&chAuto).Error)
			require.NoError(t, db.Create([]*Model{
				{ModelName: "whisper-1", Status: 1},
				{ModelName: "gemini-", NameRule: NameRulePrefix, Status: 1},
				{ModelName: "zz-uncontracted-served", Status: 1},
			}).Error)
			require.NoError(t, db.Model(&Model{}).Where("model_name IN ?", []string{"whisper-1", "gemini-"}).Update("status", 0).Error)
			require.NoError(t, db.Create([]*Ability{
				{Group: "default", Model: "whisper-1", ChannelId: chAuto.Id, Enabled: true},
				{Group: "auto", Model: "whisper-1", ChannelId: chAuto.Id, Enabled: true},
				{Group: "default", Model: "gemini-99-disabled", ChannelId: ch1.Id, Enabled: true},
				{Group: "default", Model: "zz-uncontracted-served", ChannelId: ch1.Id, Enabled: true},
				{Group: "default", Model: "zz-internal-sidecar", ChannelId: ch1.Id, Enabled: true},
			}).Error)

			driftedMPG, err := common.Marshal(PricingGroupConfig{
				Version: 2,
				Models: map[string]PricingGroupEntry{
					"gemini-3.8-flash": {DefaultGroup: "missing-group", GroupOrder: []string{"default"}},
					"jina-reader-v1":   {DefaultGroup: "data-reader", GroupOrder: []string{"data-reader"}},
				},
			})
			require.NoError(t, err)
			require.NoError(t, db.Save(&Option{Key: PricingGroupConfigKey, Value: string(driftedMPG)}).Error)

			disabled := GetDisabledModelsFor([]string{"gemini-3.8-flash", "gemini-99-disabled", "whisper-1", "jina-reader-v1"})
			assert.Contains(t, disabled, "whisper-1")
			assert.Contains(t, disabled, "gemini-99-disabled")
			assert.NotContains(t, disabled, "gemini-3.8-flash")
			assert.NotContains(t, disabled, "jina-reader-v1")

			driftedReport, err := CheckCatalogHealth(ctx)
			require.NoError(t, err)
			assert.False(t, driftedReport.Healthy)
			assert.Equal(t, []CatalogModelGroupsIssue{{ModelName: "jina-reader-v1", EnableGroups: []string{"data-reader"}}}, driftedReport.AutoGroupCoverageGaps)
			assert.Equal(t, []string{"ghost-empty"}, driftedReport.EmptyUsableGroups)
			assert.Equal(t, []CatalogChannelGroupIssue{{ChannelID: chAuto.Id, ChannelName: "matrix-legacy-auto", Groups: []string{"default", "auto"}}}, driftedReport.LiteralAutoChannels)
			assert.Equal(t, []string{"gemini-99-disabled", "whisper-1"}, driftedReport.DisabledModelAbilities)
			assert.Equal(t, []string{"zz-internal-sidecar", "zz-uncontracted-served"}, driftedReport.UncontractedServed)
			assert.Equal(t, []string{"zz-internal-research"}, driftedReport.InternalUnlistedServed)
			require.Len(t, driftedReport.PricingGroupConfigIssues, 1)
			assert.Equal(t, "gemini-3.8-flash", driftedReport.PricingGroupConfigIssues[0].ModelName)

			// Verify EditChannelByTag rejects literal "auto" and cleanly updates valid groups across all dialects.
			require.Error(t, EditChannelByTag(tagPrimary, nil, nil, nil, common.GetPointer("default,auto"), nil, nil, nil, nil))
			var unchanged Channel
			require.NoError(t, db.First(&unchanged, ch1.Id).Error)
			assert.Equal(t, "default", unchanged.Group)

			require.NoError(t, EditChannelByTag(tagPrimary, nil, nil, nil, common.GetPointer("default,vip"), nil, nil, nil, nil))
			var updated Channel
			require.NoError(t, db.First(&updated, ch1.Id).Error)
			assert.Equal(t, "default,vip", updated.Group)
			updatedGroups, ok := GetActiveAbilityGroups()
			require.True(t, ok)
			assert.Contains(t, updatedGroups, "vip")
		})
	}
}
