package model

import (
	"context"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/glebarez/sqlite"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestInfluencerRecommendationDatabaseMatrix(t *testing.T) {
	selected := os.Getenv("__TEST_REC_DB_DIALECT")
	if selected == "" {
		selected = "sqlite"
	}
	dialects := []struct {
		name string
		kind common.DatabaseType
	}{
		{"sqlite", common.DatabaseTypeSQLite},
		{"mysql", common.DatabaseTypeMySQL},
		{"postgres", common.DatabaseTypePostgreSQL},
	}
	matched := false
	for _, dialect := range dialects {
		if dialect.name != selected {
			continue
		}
		matched = true
		t.Run(dialect.name, func(t *testing.T) {
			dsn := os.Getenv("__TEST_REC_DB_DSN")
			var driver gorm.Dialector
			switch dialect.kind {
			case common.DatabaseTypeSQLite:
				if dsn == "" {
					dsn = filepath.Join(t.TempDir(), "__test_rec_m4.db")
				}
				require.NotContains(t, dsn, ":memory:")
				driver = sqlite.Open(dsn + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)")
			case common.DatabaseTypeMySQL:
				require.NotEmpty(t, dsn, "explicit task-owned MySQL test DSN is required")
				cfg, err := mysqldriver.ParseDSN(dsn)
				require.NoError(t, err)
				require.Equal(t, "tcp", cfg.Net)
				require.True(t, strings.HasPrefix(cfg.DBName, "__test_"))
				host, port, err := net.SplitHostPort(cfg.Addr)
				require.NoError(t, err)
				require.True(t, host == "127.0.0.1" || host == "localhost")
				portNum, err := strconv.Atoi(port)
				require.NoError(t, err)
				require.Greater(t, portNum, 0)
				driver = mysqlMigrationDialector{mysql.Dialector{Config: &mysql.Config{DSN: dsn}}}
			case common.DatabaseTypePostgreSQL:
				require.NotEmpty(t, dsn, "explicit task-owned PostgreSQL test DSN is required")
				cfg, err := url.Parse(dsn)
				require.NoError(t, err)
				require.Equal(t, "postgres", cfg.Scheme)
				require.True(t, cfg.Hostname() == "127.0.0.1" || cfg.Hostname() == "localhost")
				require.True(t, strings.HasPrefix(cfg.Path, "/__test_"))
				portNum, err := strconv.Atoi(cfg.Port())
				require.NoError(t, err)
				require.Greater(t, portNum, 0)
				driver = postgresMigrationDialector{postgres.Dialector{Config: &postgres.Config{DSN: dsn, PreferSimpleProtocol: true}}}
			}

			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			pool.SetMaxOpenConns(8)
			pool.SetMaxIdleConns(8)
			t.Cleanup(func() { _ = pool.Close() })

			oldDB, oldLog := DB, LOG_DB
			oldMain, oldLogKind := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(dialect.kind, dialect.kind)
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = oldDB, oldLog
				common.SetDatabaseTypes(oldMain, oldLogKind)
				initCol()
			})

			models := []any{
				&InfluencerTemplateFeature{},
				&InfluencerUserProfile{},
				&InfluencerUserFavorite{},
				&InfluencerFeedEvent{},
				&InfluencerRecAttribution{},
				&InfluencerEditorialCampaign{},
				&InfluencerEditorialExposure{},
			}

			// Upgrade test: seed pre-change influencer_user_profiles schema without the 3 new onboarding columns.
			type legacyInfluencerUserProfile struct {
				UserID                int    `gorm:"primaryKey;autoIncrement:false"`
				CreatorRole           string `gorm:"type:varchar(64);not null"`
				BodyPresetID          string `gorm:"type:varchar(64);not null"`
				OnboardingStatus      string `gorm:"type:varchar(32);not null"`
				OnboardingTagsJSON    string `gorm:"type:text;not null"`
				ShortTagWeightsJSON   string `gorm:"type:text;not null"`
				LongTagWeightsJSON    string `gorm:"type:text;not null"`
				ImportTagBoostJSON    string `gorm:"type:text;not null"`
				StylingPrefTagsJSON   string `gorm:"type:text;not null"`
				DislikedTemplatesJSON string `gorm:"type:text;not null"`
				DislikedTagsJSON      string `gorm:"type:text;not null"`
				PendingPushbackJSON   string `gorm:"type:text;not null"`
				TotalRemakeSubmits    int    `gorm:"column:total_remake_submits;not null"`
				ActiveInteractions30d int    `gorm:"column:active_interactions_30d;not null"`
				OnboardingCompletedAt int64  `gorm:"not null"`
				UpdatedAt             int64  `gorm:"not null"`
			}
			_ = db.Migrator().DropTable("influencer_user_profiles")
			require.NoError(t, db.Table("influencer_user_profiles").AutoMigrate(&legacyInfluencerUserProfile{}))
			require.NoError(t, db.Table("influencer_user_profiles").Create(&legacyInfluencerUserProfile{
				UserID:                77,
				CreatorRole:           "beauty_blogger",
				BodyPresetID:          "female_168_balanced",
				OnboardingStatus:      influencer.OnboardingStatusCompleted,
				OnboardingTagsJSON:    `["hk_retro"]`,
				ShortTagWeightsJSON:   "{}",
				LongTagWeightsJSON:    "{}",
				ImportTagBoostJSON:    "{}",
				StylingPrefTagsJSON:   "[]",
				DislikedTemplatesJSON: "[]",
				DislikedTagsJSON:      "[]",
				PendingPushbackJSON:   "[]",
				UpdatedAt:             time.Now().Unix(),
			}).Error)

			// Run AutoMigrate twice to prove upgrade compatibility & idempotency across dialects.
			require.NoError(t, db.AutoMigrate(models...))
			require.NoError(t, db.AutoMigrate(models...))

			ctx := context.Background()
			now := time.Now().Unix()

			// Pre-existing row survives migration and accepts writes to the 3 new columns.
			upgradedProfile, err := GetOrInitInfluencerUserProfile(ctx, 77)
			require.NoError(t, err)
			assert.Equal(t, "beauty_blogger", upgradedProfile.CreatorRole)
			assert.Equal(t, `["hk_retro"]`, upgradedProfile.OnboardingTagsJSON)
			assert.Equal(t, "", upgradedProfile.CreatorTrack)
			assert.Equal(t, "[]", upgradedProfile.InferredStyleTagsJSON)
			assert.Equal(t, "", upgradedProfile.DetectedFraming)
			require.NoError(t, MutateInfluencerUserProfile(ctx, 77, func(p *InfluencerUserProfile) error {
				p.CreatorTrack = "chat_beauty_streamer"
				p.InferredStyleTagsJSON = EncodeStringSliceJSON([]string{"quiet_luxury", "french_chic"})
				p.DetectedFraming = "half_body"
				return nil
			}))
			reloadedUpgraded, err := GetOrInitInfluencerUserProfile(ctx, 77)
			require.NoError(t, err)
			assert.Equal(t, "chat_beauty_streamer", reloadedUpgraded.CreatorTrack)
			assert.Equal(t, []string{"quiet_luxury", "french_chic"}, DecodeStringSliceJSON(reloadedUpgraded.InferredStyleTagsJSON))
			assert.Equal(t, "half_body", reloadedUpgraded.DetectedFraming)

			// Feature upsert preserves dynamic state on second sync.
			require.NoError(t, UpsertInfluencerTemplateFeatures(ctx, "app", []InfluencerTemplateSeed{
				{TemplateID: "tpl_m4_a", Category: "guofeng", Tags: []string{"cool_guofeng", "slow_lookback"}, Duration: 8, Width: 1080, Height: 1920},
			}))
			require.NoError(t, db.Model(&InfluencerTemplateFeature{}).
				Where("surface = ? AND template_id = ?", "app", "tpl_m4_a").
				Updates(map[string]any{"pool_stage": influencer.PoolStageColdStart, "cold_start_scope_type": influencer.ColdStartScopeNarrowTag, "cold_start_started_at": now - 73*3600, "impressions_7d": 28, "total_cold_start_imps": 28}).Error)
			require.NoError(t, UpsertInfluencerTemplateFeatures(ctx, "app", []InfluencerTemplateSeed{
				{TemplateID: "tpl_m4_a", Category: "guofeng", Tags: []string{"cool_guofeng"}, Duration: 9, Width: 1080, Height: 1920},
			}))
			features, err := ListInfluencerTemplateFeatures(ctx, "app")
			require.NoError(t, err)
			assert.Equal(t, influencer.PoolStageColdStart, features["tpl_m4_a"].PoolStage)
			assert.Equal(t, int64(28), features["tpl_m4_a"].Impressions7d)

			// User profile atomic mutation + pushback single-column update keeps UpdatedAt intact.
			require.NoError(t, MutateInfluencerUserProfile(ctx, 101, func(p *InfluencerUserProfile) error {
				p.CreatorRole = "beauty_blogger"
				p.BodyPresetID = "female_168_balanced"
				p.OnboardingStatus = influencer.OnboardingStatusCompleted
				p.OnboardingTagsJSON = EncodeStringSliceJSON([]string{"cool_guofeng"})
				p.PendingPushbackJSON = `["tpl_pb_1"]`
				return nil
			}))
			oldTS := now - 5*86400
			require.NoError(t, db.Model(&InfluencerUserProfile{}).Where("user_id = ?", 101).UpdateColumn("updated_at", oldTS).Error)
			require.NoError(t, UpdateInfluencerUserPushback(ctx, 101, nil))
			loadedProfile, err := GetOrInitInfluencerUserProfile(ctx, 101)
			require.NoError(t, err)
			assert.Equal(t, "beauty_blogger", loadedProfile.CreatorRole)
			assert.Equal(t, "female_168_balanced", loadedProfile.BodyPresetID)
			assert.Equal(t, oldTS, loadedProfile.UpdatedAt)
			assert.Empty(t, DecodeStringSliceJSON(loadedProfile.PendingPushbackJSON))

			// Favorite idempotency + ordering + snapshot deletion.
			created, err := UpsertInfluencerUserFavorite(ctx, 101, "app", "tpl_m4_a", []string{"cool_guofeng"}, 1000)
			require.NoError(t, err)
			assert.True(t, created)
			createdDup, err := UpsertInfluencerUserFavorite(ctx, 101, "app", "tpl_m4_a", []string{"cool_guofeng"}, 2000)
			require.NoError(t, err)
			assert.False(t, createdDup)
			_, err = UpsertInfluencerUserFavorite(ctx, 101, "app", "tpl_m4_b", []string{"kpop_idol"}, 3000)
			require.NoError(t, err)
			favs, err := ListInfluencerUserFavorites(ctx, 101, "app", 10)
			require.NoError(t, err)
			require.Len(t, favs, 2)
			assert.Equal(t, "tpl_m4_b", favs[0].TemplateID)
			assert.Equal(t, "tpl_m4_a", favs[1].TemplateID)
			deleted, snap, err := DeleteInfluencerUserFavorite(ctx, 101, "app", "tpl_m4_a")
			require.NoError(t, err)
			assert.True(t, deleted)
			assert.Equal(t, []string{"cool_guofeng"}, snap)
			deletedAgain, _, err := DeleteInfluencerUserFavorite(ctx, 101, "app", "tpl_m4_a")
			require.NoError(t, err)
			assert.False(t, deletedAgain)

			// Feed event idempotency scoped strictly by (user_id, event_id).
			evUser1 := InfluencerFeedEvent{
				EventID: "evt_idem_1", UserID: 101, Surface: "app", SessionID: "ses_1",
				TemplateID: "tpl_m4_a", EventType: "template_open", TagsJSON: `["cool_guofeng"]`, CreatedAt: now,
			}
			evUser2 := evUser1
			evUser2.UserID = 102
			first, err := RecordInfluencerFeedEventsBatch(ctx, []InfluencerFeedEvent{evUser1})
			require.NoError(t, err)
			assert.Len(t, first, 1)
			second, err := RecordInfluencerFeedEventsBatch(ctx, []InfluencerFeedEvent{evUser1})
			require.NoError(t, err)
			assert.Empty(t, second)
			otherUser, err := RecordInfluencerFeedEventsBatch(ctx, []InfluencerFeedEvent{evUser2})
			require.NoError(t, err)
			assert.Len(t, otherUser, 1, "same event_id for a different user must not collide")

			// Rec attribution bulk insert + owner-scoped lookup.
			require.NoError(t, RecordInfluencerRecAttributions(ctx, []InfluencerRecAttribution{
				{RecTraceID: "rec_1", TemplateID: "tpl_m4_a", UserID: 101, Surface: "app", SourceChannel: influencer.SourceChannelPersonalized, Position: 0, CreatedAt: now},
				{RecTraceID: "rec_old", TemplateID: "tpl_m4_a", UserID: 101, Surface: "app", SourceChannel: influencer.SourceChannelTrending, Position: 0, CreatedAt: now - 95*24*3600},
			}))
			attr, err := LookupInfluencerRecAttribution(ctx, 101, "rec_1", "tpl_m4_a")
			require.NoError(t, err)
			require.NotNil(t, attr)
			assert.Equal(t, influencer.SourceChannelPersonalized, attr.SourceChannel)
			attrForeign, err := LookupInfluencerRecAttribution(ctx, 999, "rec_1", "tpl_m4_a")
			require.NoError(t, err)
			assert.Nil(t, attrForeign, "cross-user attribution lookup must return nil")

			// Atomic ClaimEditorialImpression succeeds once for owner and rejects repeat/foreign/empty claims.
			claimedEmpty, err := ClaimEditorialImpression(ctx, 101, "", "tpl_m4_a")
			require.NoError(t, err)
			assert.False(t, claimedEmpty)
			claimedForeign, err := ClaimEditorialImpression(ctx, 999, "rec_1", "tpl_m4_a")
			require.NoError(t, err)
			assert.False(t, claimedForeign)
			claimedFirst, err := ClaimEditorialImpression(ctx, 101, "rec_1", "tpl_m4_a")
			require.NoError(t, err)
			assert.True(t, claimedFirst)
			claimedRepeat, err := ClaimEditorialImpression(ctx, 101, "rec_1", "tpl_m4_a")
			require.NoError(t, err)
			assert.False(t, claimedRepeat)

			// Editorial unclicked exposure tracking is surface-isolated and resets on click.
			require.NoError(t, RecordEditorialExposureEvent(ctx, 101, "app", "tpl_ed_1", false))
			require.NoError(t, RecordEditorialExposureEvent(ctx, 101, "app", "tpl_ed_1", false))
			exhaustedApp, err := GetExhaustedEditorialTemplateIDs(ctx, 101, "app", 2)
			require.NoError(t, err)
			assert.True(t, exhaustedApp["tpl_ed_1"])
			exhaustedWeb, err := GetExhaustedEditorialTemplateIDs(ctx, 101, "web", 2)
			require.NoError(t, err)
			assert.False(t, exhaustedWeb["tpl_ed_1"], "web exposures must stay isolated from app")
			require.NoError(t, RecordEditorialExposureEvent(ctx, 101, "app", "tpl_ed_1", true))
			exhaustedAfterClick, err := GetExhaustedEditorialTemplateIDs(ctx, 101, "app", 2)
			require.NoError(t, err)
			assert.False(t, exhaustedAfterClick["tpl_ed_1"])

			// Seed horse-racing templates with REAL 7d event rows so sliding window math is exercised.
			for idx := range 5 {
				id := "tpl_race_" + strconv.Itoa(idx)
				subs := int64(20 - idx*4)
				if idx == 4 {
					subs = 0
				}
				require.NoError(t, db.Create(&InfluencerTemplateFeature{
					Surface: "app", TemplateID: id, Category: "kpop",
					TagsJSON: `["kpop_idol"]`, ActionTypesJSON: `["kpop_beat"]`, AestheticStylesJSON: `["kpop_idol"]`,
					OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
					Framing: "half_body", MotionIntensity: "high", DurationBucket: influencer.DurationBucketShort,
					IsFemaleSolo: true, RemakeFeasibility: 0.85,
					PoolStage: influencer.PoolStageColdStart, ColdStartScopeType: influencer.ColdStartScopeNarrowTag,
					ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: `["kpop_idol"]`,
					ColdStartStartedAt: now - 3600, TotalColdStartImps: 160, Impressions7d: 160, RemakeSubmits7d: subs,
					BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
				}).Error)
				evBatch := make([]InfluencerFeedEvent, 0, int(subs)+2)
				for s := range int(subs) {
					evBatch = append(evBatch, InfluencerFeedEvent{
						EventID: "race_sub_" + id + "_" + strconv.Itoa(s), UserID: 200 + s, Surface: "app",
						SessionID: "s", TemplateID: id, EventType: "remake_submit", TagsJSON: "[]", CreatedAt: now - 100,
					})
				}
				require.NoError(t, db.CreateInBatches(&evBatch, 50).Error)
			}

			// Editorial campaign upsert preserves counters/created_at and blocks cross-surface overwrite.
			initialCamp := &InfluencerEditorialCampaign{
				CampaignID: "camp_low_cvr", Surface: "app", TemplateID: "tpl_ed_1",
				Title: "Low CVR Test", Priority: 10, Status: "active",
				ImpressionsTotal: 240, RemakeSubmitsTotal: 1,
			}
			require.NoError(t, UpsertInfluencerEditorialCampaign(ctx, initialCamp))
			initialCreatedAt := initialCamp.CreatedAt
			errConflict := UpsertInfluencerEditorialCampaign(ctx, &InfluencerEditorialCampaign{
				CampaignID: "camp_low_cvr", Surface: "web", TemplateID: "tpl_ed_1", Title: "Hijack",
			})
			assert.ErrorIs(t, errConflict, ErrInfluencerEditorialSurfaceConflict)
			editCamp := &InfluencerEditorialCampaign{
				CampaignID: "camp_low_cvr", Surface: "app", TemplateID: "tpl_ed_1",
				Title: "Low CVR Renamed", Priority: 20, Status: "active",
			}
			require.NoError(t, UpsertInfluencerEditorialCampaign(ctx, editCamp))
			assert.Equal(t, int64(240), editCamp.ImpressionsTotal, "updating config must preserve live impressions")
			assert.Equal(t, int64(1), editCamp.RemakeSubmitsTotal, "updating config must preserve live submits")
			assert.Equal(t, initialCreatedAt, editCamp.CreatedAt, "updating config must preserve initial created_at")

			// Seed expired event (> 90 days old).
			require.NoError(t, db.Create(&InfluencerFeedEvent{
				EventID: "evt_old_purge", UserID: 101, Surface: "app", SessionID: "ses_old",
				EventType: "template_open", TagsJSON: "[]", CreatedAt: now - 95*24*3600,
			}).Error)

			summary, err := RunInfluencerRecMaintenancePass(ctx, now, InfluencerRecMaintenanceOptions{
				Surface:               "app",
				ColdStartTargetImps:   150,
				ColdStartWidenSeconds: 72 * 3600,
				EditorialMinImps:      200,
				BaselineFallbackCVR:   0.03,
			})
			require.NoError(t, err)
			assert.Equal(t, 1, summary.WidenedColdStart)
			assert.Equal(t, 4, summary.PromotedToActive)
			assert.Equal(t, 1, summary.DemotedFromCold)
			assert.Equal(t, 1, summary.AutoPausedEditorial)
			assert.Equal(t, int64(1), summary.PurgedEvents)

			// Verify aged 7d impressions on tpl_m4_a dropped to 0 (true sliding window).
			after, err := ListInfluencerTemplateFeatures(ctx, "app")
			require.NoError(t, err)
			assert.Equal(t, int64(0), after["tpl_m4_a"].Impressions7d)
			assert.Equal(t, influencer.ColdStartScopeAestheticBucket, after["tpl_m4_a"].ColdStartScopeType)
			assert.Greater(t, after["tpl_m4_a"].ColdStartWidenedAt, int64(0))
			assert.Equal(t, influencer.PoolStageActive, after["tpl_race_0"].PoolStage)
			assert.Equal(t, influencer.PoolStageDemoted, after["tpl_race_4"].PoolStage)

			// Expired attribution row (> 90d) must also be purged.
			var oldAttrCount int64
			require.NoError(t, db.Model(&InfluencerRecAttribution{}).Where("rec_trace_id = ?", "rec_old").Count(&oldAttrCount).Error)
			assert.Equal(t, int64(0), oldAttrCount)

			var campAfter InfluencerEditorialCampaign
			require.NoError(t, db.Where("campaign_id = ?", "camp_low_cvr").First(&campAfter).Error)
			assert.Equal(t, "auto_paused", campAfter.Status)
			assert.Greater(t, campAfter.HealthAlertAt, int64(0))

			// Verify legacy dirty category self-healing, second-stage widening (aesthetic_bucket -> global),
			// and adaptive low-traffic cold-start graduation with shallow-engagement protection.
			require.NoError(t, db.Create(&InfluencerTemplateFeature{
				Surface: "app", TemplateID: "tpl_dirty_ootd", Category: "ootd",
				TagsJSON: `["quiet_luxury"]`, ActionTypesJSON: `["street_walk"]`, AestheticStylesJSON: `["quiet_luxury"]`,
				OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
				Framing: "full_body", MotionIntensity: "low", DurationBucket: influencer.DurationBucketShort,
				IsFemaleSolo: true, RemakeFeasibility: 0.9,
				PoolStage: influencer.PoolStageColdStart, ColdStartScopeType: influencer.ColdStartScopeAestheticBucket,
				ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: `["quiet_luxury"]`,
				ColdStartStartedAt: now - 160*3600, ColdStartWidenedAt: now - 73*3600,
				TotalColdStartImps: 5, Impressions7d: 5, RemakeSubmits7d: 0,
				BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 160*3600, UpdatedAt: now,
			}).Error)
			require.NoError(t, db.Create(&InfluencerTemplateFeature{
				Surface: "app", TemplateID: "tpl_low_traffic_shallow", Category: influencer.FeedCategoryDailyCandid,
				TagsJSON: `["everyday_natural"]`, ActionTypesJSON: `["daily_candid"]`, AestheticStylesJSON: `["everyday_natural"]`,
				OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
				Framing: "half_body", MotionIntensity: "low", DurationBucket: influencer.DurationBucketShort,
				IsFemaleSolo: true, RemakeFeasibility: 0.9,
				PoolStage: influencer.PoolStageColdStart, ColdStartScopeType: influencer.ColdStartScopeNarrowTag,
				ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: `["everyday_natural"]`,
				ColdStartStartedAt: now - 3600, TotalColdStartImps: 0, Impressions7d: 0, RemakeSubmits7d: 0,
				BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
			}).Error)
			// Seed 20 quiet active catalog templates so average 7d impressions stay in the low-traffic regime
			// (145 / 36 * 3 = 12.08 -> clamped to 15).
			for b := range 20 {
				require.NoError(t, db.Create(&InfluencerTemplateFeature{
					Surface: "app", TemplateID: "tpl_lt_bg_" + strconv.Itoa(b), Category: influencer.FeedCategoryJazz,
					TagsJSON: `["hk_retro"]`, ActionTypesJSON: `["jazz_groove"]`, AestheticStylesJSON: `["hk_retro"]`,
					OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
					Framing: "full_body", MotionIntensity: "medium", DurationBucket: influencer.DurationBucketShort,
					IsFemaleSolo: true, RemakeFeasibility: 0.9,
					PoolStage: influencer.PoolStageActive, ColdStartScopeType: influencer.ColdStartScopeGlobal,
					ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: "[]",
					BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
				}).Error)
			}
			lowTrafficEvents := make([]InfluencerFeedEvent, 0, 200)
			// Group 1 (FeedCategoryDailyCandid): EXACTLY 5 cold-start items -> promoteCount = ceil(5*0.8) = 4.
			// tpl_low_traffic_shallow (0 submits, 16 imps, 16 clicks) must sort strictly behind all 4 converting rows
			// (index 4 >= 4) and hit the low-traffic shallow-engagement protection branch.
			for g := range 4 {
				gid := "tpl_lt_conv_" + strconv.Itoa(g)
				require.NoError(t, db.Create(&InfluencerTemplateFeature{
					Surface: "app", TemplateID: gid, Category: influencer.FeedCategoryDailyCandid,
					TagsJSON: `["everyday_natural"]`, ActionTypesJSON: `["daily_candid"]`, AestheticStylesJSON: `["everyday_natural"]`,
					OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
					Framing: "half_body", MotionIntensity: "low", DurationBucket: influencer.DurationBucketShort,
					IsFemaleSolo: true, RemakeFeasibility: 0.9,
					PoolStage: influencer.PoolStageColdStart, ColdStartScopeType: influencer.ColdStartScopeNarrowTag,
					ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: `["everyday_natural"]`,
					ColdStartStartedAt: now - 3600, TotalColdStartImps: 0, Impressions7d: 0, RemakeSubmits7d: 0,
					BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
				}).Error)
				for i := range 16 {
					lowTrafficEvents = append(lowTrafficEvents, InfluencerFeedEvent{
						EventID: "lt_cimp_" + strconv.Itoa(g) + "_" + strconv.Itoa(i), UserID: 800 + g*20 + i, Surface: "app",
						SessionID: "lt", TemplateID: gid, EventType: "template_impression", TagsJSON: "[]", CreatedAt: now - 120,
					})
				}
				lowTrafficEvents = append(lowTrafficEvents, InfluencerFeedEvent{
					EventID: "lt_csub_" + strconv.Itoa(g), UserID: 800 + g*20, Surface: "app",
					SessionID: "lt", TemplateID: gid, EventType: "remake_submit", TagsJSON: "[]", CreatedAt: now - 60,
				})
			}
			for i := range 16 {
				lowTrafficEvents = append(lowTrafficEvents, InfluencerFeedEvent{
					EventID: "lt_imp_" + strconv.Itoa(i), UserID: 700 + i, Surface: "app",
					SessionID: "lt", TemplateID: "tpl_low_traffic_shallow", EventType: "template_impression", TagsJSON: "[]", CreatedAt: now - 120,
				})
				lowTrafficEvents = append(lowTrafficEvents, InfluencerFeedEvent{
					EventID: "lt_clk_" + strconv.Itoa(i), UserID: 700 + i, Surface: "app",
					SessionID: "lt", TemplateID: "tpl_low_traffic_shallow", EventType: "remake_click", TagsJSON: "[]", CreatedAt: now - 60,
				})
			}
			// Group 2 (FeedCategoryVibe): EXACTLY 5 cold-start items -> promoteCount = 4.
			// Aged zero-submit template with historical TotalColdStartImps=20 but 7d fImps=1 (<15)
			// must NOT be protected by shallow engagement and must be demoted.
			for g := range 4 {
				gid := "tpl_vibe_conv_" + strconv.Itoa(g)
				require.NoError(t, db.Create(&InfluencerTemplateFeature{
					Surface: "app", TemplateID: gid, Category: influencer.FeedCategoryVibe,
					TagsJSON: `["island_sunset"]`, ActionTypesJSON: `["slow_lookback"]`, AestheticStylesJSON: `["island_sunset"]`,
					OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
					Framing: "half_body", MotionIntensity: "low", DurationBucket: influencer.DurationBucketShort,
					IsFemaleSolo: true, RemakeFeasibility: 0.9,
					PoolStage: influencer.PoolStageColdStart, ColdStartScopeType: influencer.ColdStartScopeNarrowTag,
					ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: `["island_sunset"]`,
					ColdStartStartedAt: now - 3600, TotalColdStartImps: 0, Impressions7d: 0, RemakeSubmits7d: 0,
					BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
				}).Error)
				for i := range 16 {
					lowTrafficEvents = append(lowTrafficEvents, InfluencerFeedEvent{
						EventID: "vb_cimp_" + strconv.Itoa(g) + "_" + strconv.Itoa(i), UserID: 1000 + g*20 + i, Surface: "app",
						SessionID: "vb", TemplateID: gid, EventType: "template_impression", TagsJSON: "[]", CreatedAt: now - 120,
					})
				}
				lowTrafficEvents = append(lowTrafficEvents, InfluencerFeedEvent{
					EventID: "vb_csub_" + strconv.Itoa(g), UserID: 1000 + g*20, Surface: "app",
					SessionID: "vb", TemplateID: gid, EventType: "remake_submit", TagsJSON: "[]", CreatedAt: now - 60,
				})
			}
			require.NoError(t, db.Create(&InfluencerTemplateFeature{
				Surface: "app", TemplateID: "tpl_aged_low_fimps", Category: influencer.FeedCategoryVibe,
				TagsJSON: `["island_sunset"]`, ActionTypesJSON: `["slow_lookback"]`, AestheticStylesJSON: `["island_sunset"]`,
				OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
				Framing: "half_body", MotionIntensity: "low", DurationBucket: influencer.DurationBucketShort,
				IsFemaleSolo: true, RemakeFeasibility: 0.9,
				PoolStage: influencer.PoolStageColdStart, ColdStartScopeType: influencer.ColdStartScopeNarrowTag,
				ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: `["island_sunset"]`,
				ColdStartStartedAt: now - 3600, TotalColdStartImps: 20, Impressions7d: 1, RemakeSubmits7d: 0,
				BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
			}).Error)
			lowTrafficEvents = append(lowTrafficEvents,
				InfluencerFeedEvent{EventID: "lt_aged_imp", UserID: 950, Surface: "app", SessionID: "vb", TemplateID: "tpl_aged_low_fimps", EventType: "template_impression", TagsJSON: "[]", CreatedAt: now - 120},
				InfluencerFeedEvent{EventID: "lt_aged_clk", UserID: 950, Surface: "app", SessionID: "vb", TemplateID: "tpl_aged_low_fimps", EventType: "remake_click", TagsJSON: "[]", CreatedAt: now - 60},
			)
			require.NoError(t, db.CreateInBatches(&lowTrafficEvents, 50).Error)
			adaptiveSum, err := RunInfluencerRecMaintenancePass(ctx, now, InfluencerRecMaintenanceOptions{
				Surface:               "app",
				ColdStartTargetImps:   150,
				ColdStartWidenSeconds: 72 * 3600,
				EditorialMinImps:      200,
				BaselineFallbackCVR:   0.03,
				AdaptiveColdStart:     true,
			})
			require.NoError(t, err)
			assert.Equal(t, 1, adaptiveSum.WidenedColdStart)
			assert.Equal(t, 1, adaptiveSum.DemotedFromCold)
			assert.Equal(t, 10, adaptiveSum.PromotedToActive)

			afterAdaptive, err := ListInfluencerTemplateFeatures(ctx, "app")
			require.NoError(t, err)
			assert.Equal(t, influencer.FeedCategoryTextureOOTD, afterAdaptive["tpl_dirty_ootd"].Category)
			assert.Equal(t, influencer.ColdStartScopeGlobal, afterAdaptive["tpl_dirty_ootd"].ColdStartScopeType)
			for g := range 4 {
				assert.Equal(t, influencer.PoolStageActive, afterAdaptive["tpl_lt_conv_"+strconv.Itoa(g)].PoolStage)
				assert.Equal(t, influencer.PoolStageActive, afterAdaptive["tpl_vibe_conv_"+strconv.Itoa(g)].PoolStage)
			}
			assert.Equal(t, influencer.PoolStageActive, afterAdaptive["tpl_low_traffic_shallow"].PoolStage)
			assert.Equal(t, influencer.PoolStageDemoted, afterAdaptive["tpl_aged_low_fimps"].PoolStage)

			// Falsifiable denominator exclusion test on clean "web" surface:
			// 2 eligible rows (20 imps each -> 40/2*3 = 60 > 20, keeps tpl_web_cs in cold_start).
			// If 10 demoted or 2 non-female rows entered the denominator, threshold would drop to 15 <= 20 and falsely promote it.
			require.NoError(t, db.Create(&InfluencerTemplateFeature{
				Surface: "web", TemplateID: "tpl_web_cs", Category: influencer.FeedCategoryJazz,
				TagsJSON: `["hk_retro"]`, ActionTypesJSON: `["jazz_groove"]`, AestheticStylesJSON: `["hk_retro"]`,
				OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
				Framing: "full_body", MotionIntensity: "medium", DurationBucket: influencer.DurationBucketShort,
				IsFemaleSolo: true, RemakeFeasibility: 0.9,
				PoolStage: influencer.PoolStageColdStart, ColdStartScopeType: influencer.ColdStartScopeNarrowTag,
				ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: `["hk_retro"]`,
				ColdStartStartedAt: now - 3600, TotalColdStartImps: 20, Impressions7d: 20, RemakeSubmits7d: 0,
				BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
			}).Error)
			require.NoError(t, db.Create(&InfluencerTemplateFeature{
				Surface: "web", TemplateID: "tpl_web_act", Category: influencer.FeedCategoryJazz,
				TagsJSON: `["hk_retro"]`, ActionTypesJSON: `["jazz_groove"]`, AestheticStylesJSON: `["hk_retro"]`,
				OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
				Framing: "full_body", MotionIntensity: "medium", DurationBucket: influencer.DurationBucketShort,
				IsFemaleSolo: true, RemakeFeasibility: 0.9,
				PoolStage: influencer.PoolStageActive, ColdStartScopeType: influencer.ColdStartScopeGlobal,
				ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: "[]",
				Impressions7d: 20, RemakeSubmits7d: 0,
				BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
			}).Error)
			for d := range 10 {
				require.NoError(t, db.Create(&InfluencerTemplateFeature{
					Surface: "web", TemplateID: "tpl_web_dem_" + strconv.Itoa(d), Category: influencer.FeedCategoryJazz,
					TagsJSON: `["hk_retro"]`, ActionTypesJSON: `["jazz_groove"]`, AestheticStylesJSON: `["hk_retro"]`,
					OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
					Framing: "full_body", MotionIntensity: "medium", DurationBucket: influencer.DurationBucketShort,
					IsFemaleSolo: true, RemakeFeasibility: 0.9,
					PoolStage: influencer.PoolStageDemoted, ColdStartScopeType: influencer.ColdStartScopeGlobal,
					ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: "[]",
					BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
				}).Error)
			}
			for nf := range 2 {
				require.NoError(t, db.Create(&InfluencerTemplateFeature{
					Surface: "web", TemplateID: "tpl_web_nf_" + strconv.Itoa(nf), Category: influencer.FeedCategoryJazz,
					TagsJSON: `["hk_retro"]`, ActionTypesJSON: `["jazz_groove"]`, AestheticStylesJSON: `["hk_retro"]`,
					OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
					Framing: "full_body", MotionIntensity: "medium", DurationBucket: influencer.DurationBucketShort,
					IsFemaleSolo: false, RemakeFeasibility: 0.9,
					PoolStage: influencer.PoolStageActive, ColdStartScopeType: influencer.ColdStartScopeGlobal,
					ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: "[]",
					BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
				}).Error)
			}
			webEvents := make([]InfluencerFeedEvent, 0, 40)
			for i := range 20 {
				webEvents = append(webEvents,
					InfluencerFeedEvent{EventID: "web_cs_imp_" + strconv.Itoa(i), UserID: 2000 + i, Surface: "web", SessionID: "w", TemplateID: "tpl_web_cs", EventType: "template_impression", TagsJSON: "[]", CreatedAt: now - 60},
					InfluencerFeedEvent{EventID: "web_act_imp_" + strconv.Itoa(i), UserID: 2100 + i, Surface: "web", SessionID: "w", TemplateID: "tpl_web_act", EventType: "template_impression", TagsJSON: "[]", CreatedAt: now - 60},
				)
			}
			require.NoError(t, db.CreateInBatches(&webEvents, 50).Error)
			webSum, err := RunInfluencerRecMaintenancePass(ctx, now, InfluencerRecMaintenanceOptions{
				Surface:               "web",
				ColdStartTargetImps:   150,
				ColdStartWidenSeconds: 72 * 3600,
				EditorialMinImps:      200,
				BaselineFallbackCVR:   0.03,
				AdaptiveColdStart:     true,
			})
			require.NoError(t, err)
			assert.Equal(t, 0, webSum.PromotedToActive)
			afterWeb, err := ListInfluencerTemplateFeatures(ctx, "web")
			require.NoError(t, err)
			assert.Equal(t, influencer.PoolStageColdStart, afterWeb["tpl_web_cs"].PoolStage)

			// Verify AdaptiveColdStart: false strictly disables shallow-engagement protection.
			nonAdaptEvents := make([]InfluencerFeedEvent, 0, 120)
			for g := range 5 {
				gid := "tpl_na_" + strconv.Itoa(g)
				require.NoError(t, db.Create(&InfluencerTemplateFeature{
					Surface: "app", TemplateID: gid, Category: influencer.FeedCategoryMakeupStyle,
					TagsJSON: `["old_money_gala"]`, ActionTypesJSON: `["makeup_closeup"]`, AestheticStylesJSON: `["old_money_gala"]`,
					OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
					Framing: "closeup", MotionIntensity: "low", DurationBucket: influencer.DurationBucketShort,
					IsFemaleSolo: true, RemakeFeasibility: 0.9,
					PoolStage: influencer.PoolStageColdStart, ColdStartScopeType: influencer.ColdStartScopeNarrowTag,
					ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: `["old_money_gala"]`,
					ColdStartStartedAt: now - 3600, TotalColdStartImps: 20, Impressions7d: 20, RemakeSubmits7d: 0,
					BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
				}).Error)
				for i := range 20 {
					nonAdaptEvents = append(nonAdaptEvents, InfluencerFeedEvent{
						EventID: "na_imp_" + strconv.Itoa(g) + "_" + strconv.Itoa(i), UserID: 1200 + g*30 + i, Surface: "app",
						SessionID: "na", TemplateID: gid, EventType: "template_impression", TagsJSON: "[]", CreatedAt: now - 120,
					})
				}
				if g < 4 {
					nonAdaptEvents = append(nonAdaptEvents, InfluencerFeedEvent{
						EventID: "na_sub_" + strconv.Itoa(g), UserID: 1200 + g*30, Surface: "app",
						SessionID: "na", TemplateID: gid, EventType: "remake_submit", TagsJSON: "[]", CreatedAt: now - 60,
					})
				} else {
					for i := range 6 {
						nonAdaptEvents = append(nonAdaptEvents, InfluencerFeedEvent{
							EventID: "na_clk_" + strconv.Itoa(i), UserID: 1200 + g*30 + i, Surface: "app",
							SessionID: "na", TemplateID: gid, EventType: "remake_click", TagsJSON: "[]", CreatedAt: now - 60,
						})
					}
				}
			}
			require.NoError(t, db.CreateInBatches(&nonAdaptEvents, 50).Error)
			nonAdaptSum, err := RunInfluencerRecMaintenancePass(ctx, now, InfluencerRecMaintenanceOptions{
				Surface:               "app",
				ColdStartTargetImps:   20,
				ColdStartWidenSeconds: 72 * 3600,
				EditorialMinImps:      200,
				BaselineFallbackCVR:   0.03,
				AdaptiveColdStart:     false,
			})
			require.NoError(t, err)
			assert.Equal(t, 1, nonAdaptSum.DemotedFromCold)
			afterNonAdapt, err := ListInfluencerTemplateFeatures(ctx, "app")
			require.NoError(t, err)
			assert.Equal(t, influencer.PoolStageDemoted, afterNonAdapt["tpl_na_4"].PoolStage)

			// Web-surface feed events must feed into the shared canonical "app" pool maintenance metrics.
			require.NoError(t, db.Create(&InfluencerTemplateFeature{
				Surface: "app", TemplateID: "tpl_web_shared_1", Category: "kpop",
				TagsJSON: `["kpop_idol"]`, ActionTypesJSON: `["kpop_beat"]`, AestheticStylesJSON: `["kpop_idol"]`,
				OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
				Framing: "half_body", MotionIntensity: "high", DurationBucket: influencer.DurationBucketShort,
				IsFemaleSolo: true, RemakeFeasibility: 0.85, PoolStage: influencer.PoolStageActive,
				BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: now - 3600, UpdatedAt: now,
			}).Error)
			require.NoError(t, db.Create(&[]InfluencerFeedEvent{
				{
					EventID: "ev_web_shared_imp", UserID: 301, Surface: influencer.FeedSurfaceWeb,
					SessionID: "s_web", TemplateID: "tpl_web_shared_1", EventType: "template_impression", TagsJSON: "[]", CreatedAt: now - 60,
				},
				{
					EventID: "ev_web_shared_sub", UserID: 301, Surface: influencer.FeedSurfaceWeb,
					SessionID: "s_web", TemplateID: "tpl_web_shared_1", EventType: "remake_submit", TagsJSON: "[]", CreatedAt: now - 30,
				},
			}).Error)
			_, err = RunInfluencerRecMaintenancePass(ctx, now, InfluencerRecMaintenanceOptions{
				Surface:               "app",
				ColdStartTargetImps:   150,
				ColdStartWidenSeconds: 72 * 3600,
				EditorialMinImps:      200,
				BaselineFallbackCVR:   0.03,
			})
			require.NoError(t, err)
			afterShared, err := ListInfluencerTemplateFeatures(ctx, "app")
			require.NoError(t, err)
			assert.Equal(t, int64(1), afterShared["tpl_web_shared_1"].Impressions7d)
			assert.Equal(t, int64(1), afterShared["tpl_web_shared_1"].RemakeSubmits7d)
		})
	}
	require.True(t, matched, "unsupported __TEST_REC_DB_DIALECT=%q", selected)
}
