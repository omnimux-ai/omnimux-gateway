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

type legacyM4TemplateFeature struct {
	ID                       int64   `gorm:"primaryKey;autoIncrement"`
	Surface                  string  `gorm:"type:varchar(16);not null;uniqueIndex:idx_itf_surface_tpl,priority:1;index:idx_itf_stage_filter,priority:1"`
	TemplateID               string  `gorm:"type:varchar(128);not null;uniqueIndex:idx_itf_surface_tpl,priority:2"`
	Category                 string  `gorm:"type:varchar(64);not null;index:idx_itf_stage_filter,priority:4"`
	TagsJSON                 string  `gorm:"type:text;not null"`
	ActionTypesJSON          string  `gorm:"type:text;not null"`
	AestheticStylesJSON      string  `gorm:"type:text;not null"`
	OutfitTagsJSON           string  `gorm:"type:text;not null"`
	SceneTagsJSON            string  `gorm:"type:text;not null"`
	UseCasesJSON             string  `gorm:"type:text;not null"`
	Framing                  string  `gorm:"type:varchar(32);not null"`
	MotionIntensity          string  `gorm:"type:varchar(32);not null"`
	DurationBucket           string  `gorm:"type:varchar(32);not null"`
	IsFemaleSolo             bool    `gorm:"not null;index:idx_itf_stage_filter,priority:3"`
	RemakeFeasibility        float64 `gorm:"not null"`
	SourceCreatorKey         string  `gorm:"type:varchar(191);not null;index"`
	PoolStage                string  `gorm:"type:varchar(32);not null;index:idx_itf_stage_filter,priority:2"`
	ColdStartScopeType       string  `gorm:"type:varchar(32);not null"`
	ColdStartTargetUsersJSON string  `gorm:"type:text;not null"`
	ColdStartTargetTagsJSON  string  `gorm:"type:text;not null"`
	ColdStartStartedAt       int64   `gorm:"not null"`
	ColdStartWidenedAt       int64   `gorm:"not null"`
	Impressions7d            int64   `gorm:"column:impressions_7d;not null"`
	RemakeSubmits7d          int64   `gorm:"column:remake_submits_7d;not null"`
	TotalColdStartImps       int64   `gorm:"column:total_cold_start_imps;not null"`
	BayesianCVR              float64 `gorm:"column:bayesian_cvr;not null;index"`
	GapDirectiveID           string  `gorm:"type:varchar(64);not null"`
	SeedCreatorID            string  `gorm:"type:varchar(64);not null"`
	CreatedAt                int64   `gorm:"not null;index"`
	UpdatedAt                int64   `gorm:"not null"`
}

func (legacyM4TemplateFeature) TableName() string { return "influencer_template_features" }

type legacyM5GapDirective struct {
	DirectiveID         string  `gorm:"type:varchar(64);primaryKey"`
	Surface             string  `gorm:"type:varchar(16);not null;index:idx_icgd_surface_status,priority:1"`
	TagBucket           string  `gorm:"type:varchar(96);not null;index"`
	ActionType          string  `gorm:"type:varchar(64);not null"`
	AestheticStyle      string  `gorm:"type:varchar(64);not null"`
	Priority            string  `gorm:"type:varchar(32);not null;index"`
	GapScore            float64 `gorm:"not null;index"`
	UniqueUsers7d       int     `gorm:"column:unique_users_7d;not null"`
	ImportCount7d       int     `gorm:"column:import_count_7d;not null"`
	RemakeCount7d       int     `gorm:"column:remake_count_7d;not null"`
	ActiveSupplyCount   int     `gorm:"not null"`
	TargetPlatformsJSON string  `gorm:"type:text;not null"`
	SeedQueriesJSON     string  `gorm:"type:text;not null"`
	TargetCount         int     `gorm:"not null"`
	CollectedCount      int     `gorm:"not null"`
	Status              string  `gorm:"type:varchar(32);not null;index:idx_icgd_surface_status,priority:2"`
	ExpiresAt           int64   `gorm:"not null;index"`
	CreatedAt           int64   `gorm:"not null"`
	UpdatedAt           int64   `gorm:"not null"`
}

func (legacyM5GapDirective) TableName() string { return "influencer_crawl_gap_directives" }

func TestInfluencerSupplyLoopDatabaseMatrix(t *testing.T) {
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
					dsn = filepath.Join(t.TempDir(), "__test_supply_m5.db")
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

			ctx := context.Background()
			now := time.Now()
			nowSec := now.Unix()

			// Simulate upgrading a non-empty M4 influencer_template_features table (no embedding_json) to M5.
			require.NoError(t, db.AutoMigrate(&legacyM4TemplateFeature{}))
			require.NoError(t, db.Create(&legacyM4TemplateFeature{
				Surface: "app", TemplateID: "tpl_legacy_m4", Category: "guofeng",
				TagsJSON: `["cool_guofeng"]`, ActionTypesJSON: `["slow_lookback"]`, AestheticStylesJSON: `["cool_guofeng"]`,
				OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
				Framing: "half_body", MotionIntensity: "medium", DurationBucket: influencer.DurationBucketStandard,
				IsFemaleSolo: true, RemakeFeasibility: 0.85, PoolStage: influencer.PoolStageActive,
				ColdStartScopeType: influencer.ColdStartScopeGlobal, ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: "[]",
				BayesianCVR: influencer.DefaultBayesianBaseP0, CreatedAt: nowSec - 3600, UpdatedAt: nowSec - 3600,
			}).Error)

			// Simulate upgrading a non-empty M5 influencer_crawl_gap_directives table (no target_user_ids_json).
			require.NoError(t, db.AutoMigrate(&legacyM5GapDirective{}))
			require.NoError(t, db.Create(&legacyM5GapDirective{
				DirectiveID: "gap_app_legacy_row", Surface: "app", TagBucket: "gesture_dance:pure_desire",
				ActionType: "gesture_dance", AestheticStyle: "pure_desire", Priority: influencer.GapPriorityP2Trending,
				GapScore: 1.0, UniqueUsers7d: 3, ImportCount7d: 3, RemakeCount7d: 0, ActiveSupplyCount: 2,
				TargetPlatformsJSON: `["douyin"]`, SeedQueriesJSON: `["legacy"]`, TargetCount: 2, CollectedCount: 0,
				Status: influencer.GapStatusPending, ExpiresAt: nowSec + 3600, CreatedAt: nowSec - 3600, UpdatedAt: nowSec - 3600,
			}).Error)

			models := []any{
				&Option{},
				&InfluencerTemplateFeature{},
				&InfluencerUserProfile{},
				&InfluencerUserFavorite{},
				&InfluencerFeedEvent{},
				&InfluencerRecAttribution{},
				&InfluencerEditorialCampaign{},
				&InfluencerEditorialExposure{},
				&InfluencerImportVideoAnalysis{},
				&InfluencerUserImportLink{},
				&InfluencerCrawlGapDirective{},
				&InfluencerSeedCreator{},
				&InfluencerSearchQueryEvent{},
				&InfluencerSearchCrawlTarget{},
			}
			// Run AutoMigrate + backfill + second AutoMigrate across all rec + supply + search models (plus Option).
			require.NoError(t, db.AutoMigrate(models...))
			require.NoError(t, BackfillInfluencerTemplateEmbeddings(db))
			require.NoError(t, db.AutoMigrate(models...))
			var upgraded InfluencerTemplateFeature
			require.NoError(t, db.Model(&InfluencerTemplateFeature{}).Select("embedding_json").Where("surface = ? AND template_id = ?", "app", "tpl_legacy_m4").First(&upgraded).Error)
			assert.Equal(t, "[]", upgraded.EmbeddingJSON, "legacy M4 row must upgrade cleanly and backfill embedding_json")
			var upgradedGap InfluencerCrawlGapDirective
			require.NoError(t, db.Where("directive_id = ?", "gap_app_legacy_row").First(&upgradedGap).Error)
			assert.Equal(t, "gesture_dance:pure_desire", upgradedGap.TagBucket)
			assert.Empty(t, DecodeIntSliceJSON(upgradedGap.TargetUserIDsJSON))

			// Channel B privacy stripping on both links and analysis rows.
			require.NoError(t, RecordInfluencerUserImportLink(ctx, &InfluencerUserImportLink{
				UserID: 1, ImportID: "prv_1", MediaFingerprint: "priv_fp_1",
				SourceChannel: influencer.ImportChannelPrivateRemake, Platform: "private",
				CanonicalURL: "https://secret.example/video.mp4", SourceCreatorKey: "douyin:secret",
				Title: "Secret Album Title", ConvertedToRemake: true, CreatedAt: nowSec,
			}))
			var privRow InfluencerUserImportLink
			require.NoError(t, db.Where("import_id = ?", "prv_1").First(&privRow).Error)
			assert.Empty(t, privRow.CanonicalURL)
			assert.Empty(t, privRow.SourceCreatorKey)
			assert.Empty(t, privRow.Title)

			require.NoError(t, UpsertInfluencerImportVideoAnalysis(ctx, &InfluencerImportVideoAnalysis{
				MediaFingerprint: "priv_fp_1", SourceChannel: influencer.ImportChannelPrivateRemake,
				CanonicalURL: "https://secret.example/video.mp4", SourceCreatorKey: "douyin:secret", Title: "Secret",
				AnalysisStage: influencer.AnalysisStageL2VLM, IsFemaleSolo: true,
				ActionTypesJSON: `["slow_lookback"]`, AestheticStylesJSON: `["french_chic"]`,
				RemakeFeasibility: 0.9, Confidence: 0.9, AnalyzedAt: nowSec,
			}))
			privAnalysis, err := GetInfluencerImportVideoAnalysis(ctx, "priv_fp_1")
			require.NoError(t, err)
			require.NotNil(t, privAnalysis)
			assert.Empty(t, privAnalysis.CanonicalURL)
			assert.Empty(t, privAnalysis.SourceCreatorKey)
			assert.Empty(t, privAnalysis.Title)

			// Sampling excludes private when allowPrivate=false, includes when true; deduplicates shared fingerprints.
			_, uncachedOff, err := SamplePendingImportLinksForTagging(ctx, now, 5, false)
			require.NoError(t, err)
			assert.Empty(t, uncachedOff)
			cachedOn, _, err := SamplePendingImportLinksForTagging(ctx, now, 5, true)
			require.NoError(t, err)
			assert.Len(t, cachedOn, 1)

			// Public link + opt-out isolation + gap directive + seed creator tiering & weekly reset.
			require.NoError(t, UpsertInfluencerImportVideoAnalysis(ctx, &InfluencerImportVideoAnalysis{
				MediaFingerprint: "fp_pub_1", SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
				AnalysisStage: influencer.AnalysisStageL1Text, IsFemaleSolo: true,
				ActionTypesJSON: `["slow_lookback"]`, AestheticStylesJSON: `["french_chic"]`,
				RemakeFeasibility: 0.88, Confidence: 0.92, AnalyzedAt: nowSec,
			}))
			for _, u := range []int{10, 11, 12} {
				require.NoError(t, RecordInfluencerUserImportLink(ctx, &InfluencerUserImportLink{
					UserID: u, ImportID: "imp_pub_" + strconv.Itoa(u), MediaFingerprint: "fp_pub_1",
					SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
					SourceCreatorKey: "douyin:creator_z", ConvertedToRemake: u != 12, CreatedAt: nowSec,
				}))
			}
			require.NoError(t, RecordInfluencerUserImportLink(ctx, &InfluencerUserImportLink{
				UserID: 13, ImportID: "imp_optout_13", MediaFingerprint: "fp_pub_1",
				SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
				SourceCreatorKey: "douyin:creator_z", TelemetryOptOut: true, CreatedAt: nowSec,
			}))
			claimed, err := ClaimUnanalyzedImportLinksForFingerprint(ctx, "fp_pub_1", nowSec, false, true)
			require.NoError(t, err)
			assert.Len(t, claimed, 3, "opt-out user must never be claimed")
			claimedAgain, err := ClaimUnanalyzedImportLinksForFingerprint(ctx, "fp_pub_1", nowSec, false, true)
			require.NoError(t, err)
			assert.Empty(t, claimedAgain, "second claim must return zero rows")

			// Recompute gaps (P0 zero supply) and seed creators (creator_z -> P0).
			gapSum, err := RecomputeInfluencerSupplyGaps(ctx, nowSec, InfluencerSupplyGapOptions{
				Surface: "app", MinUniqueUsers: 3, MaxDirectives: 10, TTLHours: 72, TargetCount: 2,
			})
			require.NoError(t, err)
			assert.Equal(t, 1, gapSum.ZeroSupplyCount)
			activeGaps, err := ListActiveGapDirectives(ctx, "app", nowSec)
			require.NoError(t, err)
			require.Len(t, activeGaps, 2)
			assert.Equal(t, influencer.GapPriorityP0ZeroSupply, activeGaps[0].Priority)
			assert.Equal(t, "gap_app_legacy_row", activeGaps[1].DirectiveID)

			seedSum, err := RecomputeInfluencerSeedCreators(ctx, nowSec, InfluencerSeedCreatorOptions{
				Surface: "app", P0WeeklyCap: 3, P1WeeklyCap: 2, EvictEmptyRounds: 3, EvictLowCVRRound: 2,
			})
			require.NoError(t, err)
			assert.Equal(t, 1, seedSum.P0Count)
			eligibleSeeds, activePlatforms, err := ListEligibleSeedCreators(ctx, nil)
			require.NoError(t, err)
			require.Len(t, eligibleSeeds, 1)
			assert.Equal(t, []string{"douyin"}, activePlatforms)
			seedID := eligibleSeeds[0].SeedCreatorID

			// Ingest valid template -> cold_start + counter increment + pushback preserving UpdatedAt.
			oldTS := nowSec - 5*86400
			require.NoError(t, SaveInfluencerUserProfile(ctx, &InfluencerUserProfile{UserID: 10}))
			require.NoError(t, db.Model(&InfluencerUserProfile{}).Where("user_id = ?", 10).UpdateColumn("updated_at", oldTS).Error)
			ingestRes, err := IngestQualityGatedTemplate(ctx, "app", InfluencerSupplyIngestRecord{
				TemplateID: "tpl_m5_new_1", Category: "guofeng", Tags: []string{"french_chic", "slow_lookback"},
				ActionTypes: []string{"slow_lookback"}, AestheticStyles: []string{"french_chic"},
				DurationSec: 10, Width: 1080, Height: 1920, IsFemaleSolo: true, RemakeFeasibility: 0.85,
				Embedding: []float64{1, 0, 0}, GapDirectiveID: activeGaps[0].DirectiveID, SeedCreatorID: seedID,
			}, nowSec)
			require.NoError(t, err)
			assert.True(t, ingestRes.GateResult.Passed)
			assert.True(t, ingestRes.Inserted)
			p10, err := GetOrInitInfluencerUserProfile(ctx, 10)
			require.NoError(t, err)
			assert.Equal(t, oldTS, p10.UpdatedAt, "pushback append must not reset UpdatedAt")
			assert.Contains(t, DecodeStringSliceJSON(p10.PendingPushbackJSON), "tpl_m5_new_1")

			// Duplicate embedding > 0.92 fails Gate 3 with zero insert.
			dupRes, err := IngestQualityGatedTemplate(ctx, "app", InfluencerSupplyIngestRecord{
				TemplateID: "tpl_m5_dup", Category: "guofeng", ActionTypes: []string{"slow_lookback"}, AestheticStyles: []string{"french_chic"},
				DurationSec: 10, Width: 1080, Height: 1920, IsFemaleSolo: true, RemakeFeasibility: 0.85,
				Embedding: []float64{0.99, 0.01, 0},
			}, nowSec)
			require.NoError(t, err)
			assert.False(t, dupRes.GateResult.Passed)
			assert.Equal(t, influencer.GateVisualDedupe, dupRes.GateResult.FailedGate)

			// Weekly reset across Monday boundary resets weekly_ingested_count to 0.
			var scBefore InfluencerSeedCreator
			require.NoError(t, db.Where("seed_creator_id = ?", seedID).First(&scBefore).Error)
			assert.Equal(t, 1, scBefore.WeeklyIngestedCount)
			nextWeek := nowSec + 8*24*3600
			resetSum, err := RecomputeInfluencerSeedCreators(ctx, nextWeek, InfluencerSeedCreatorOptions{Surface: "app"})
			require.NoError(t, err)
			assert.GreaterOrEqual(t, resetSum.ResetWeeklyCount, 1)
			var scAfter InfluencerSeedCreator
			require.NoError(t, db.Where("seed_creator_id = ?", seedID).First(&scAfter).Error)
			assert.Equal(t, 0, scAfter.WeeklyIngestedCount)

			// 3 empty rounds auto-evict seed creator.
			for range 3 {
				_, err = RecordSeedCreatorRoundResult(ctx, seedID, 0, true, 3, 2, nextWeek)
				require.NoError(t, err)
			}
			var scEvicted InfluencerSeedCreator
			require.NoError(t, db.Where("seed_creator_id = ?", seedID).First(&scEvicted).Error)
			assert.Equal(t, influencer.SeedStatusEvicted, scEvicted.Status)

			// Circuit breaker persistence + auto half-open transition on expired cooldown.
			require.NoError(t, SetInfluencerPlatformCircuitBreaker(ctx, InfluencerPlatformCircuitState{
				Platform: "douyin", Status: influencer.CircuitOpen, CooldownUntil: nowSec - 10, FailureRatePct: 60, ConsecutiveBlocks: 5,
			}))
			breakers, err := GetInfluencerPlatformCircuitBreakers(ctx, nowSec)
			require.NoError(t, err)
			assert.Equal(t, influencer.CircuitHalfOpen, breakers["douyin"].Status)

			// Assert exact active user count and exclude disliked/non-female/recommended events.
			require.NoError(t, SaveInfluencerUserProfile(ctx, &InfluencerUserProfile{
				UserID: 403, DislikedTagsJSON: `{"makeup_closeup":-4}`,
			}))
			require.NoError(t, db.Create(&InfluencerFeedEvent{
				EventID: "ev_u401_fav", UserID: 401, Surface: "app", SessionID: "s1",
				TemplateID: "tpl_makeup_seed", EventType: "template_favorite",
				Category: influencer.FeedCategoryMakeupStyle, TagsJSON: `["makeup_closeup","old_money_gala"]`, CreatedAt: nowSec - 120,
			}).Error)
			require.NoError(t, db.Create(&InfluencerFeedEvent{
				EventID: "ev_u402_click", UserID: 402, Surface: "app", SessionID: "s2",
				TemplateID: "tpl_makeup_seed", EventType: "remake_click",
				Category: influencer.FeedCategoryMakeupStyle, TagsJSON: `["makeup_closeup","old_money_gala"]`, CreatedAt: nowSec - 60,
			}).Error)
			require.NoError(t, db.Create(&InfluencerFeedEvent{
				EventID: "ev_u403_disliked", UserID: 403, Surface: "app", SessionID: "s3",
				TemplateID: "tpl_makeup_seed", EventType: "template_favorite",
				Category: influencer.FeedCategoryMakeupStyle, TagsJSON: `["makeup_closeup","old_money_gala"]`, CreatedAt: nowSec - 30,
			}).Error)
			require.NoError(t, db.Create(&InfluencerFeedEvent{
				EventID: "ev_u403_weak_daily", UserID: 403, Surface: "app", SessionID: "s3",
				TemplateID: "tpl_daily_seed", EventType: "category_select",
				Category: influencer.FeedCategoryDailyCandid, TagsJSON: `["daily_candid","everyday_natural"]`, CreatedAt: nowSec - 25,
			}).Error)
			require.NoError(t, db.Create(&InfluencerFeedEvent{
				EventID: "ev_u404_imp_only", UserID: 404, Surface: "app", SessionID: "s4",
				TemplateID: "tpl_makeup_seed", EventType: "template_impression",
				Category: influencer.FeedCategoryMakeupStyle, TagsJSON: `["makeup_closeup","old_money_gala"]`, CreatedAt: nowSec - 10,
			}).Error)
			// Medium-intent threshold: 3x category_select = 4.5 >= 4.0 qualifies user 405.
			for i := range 3 {
				require.NoError(t, db.Create(&InfluencerFeedEvent{
					EventID: "ev_u405_cat_" + strconv.Itoa(i), UserID: 405, Surface: "app", SessionID: "s5",
					TemplateID: "tpl_daily_seed", EventType: "category_select",
					Category: influencer.FeedCategoryDailyCandid, TagsJSON: `["daily_candid","everyday_natural"]`, CreatedAt: nowSec - int64(20-i),
				}).Error)
			}

			// Non-female template event and recommended category_select taps must never fabricate directives.
			require.NoError(t, db.Create(&InfluencerTemplateFeature{
				Surface: "app", TemplateID: "tpl_non_female_1", Category: influencer.FeedCategoryDailyCandid,
				TagsJSON: `["male"]`, ActionTypesJSON: `["street_walk"]`, AestheticStylesJSON: `["everyday_natural"]`,
				OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
				Framing: "half_body", MotionIntensity: "medium", DurationBucket: influencer.DurationBucketStandard,
				IsFemaleSolo: false, PoolStage: influencer.PoolStageActive, CreatedAt: nowSec - 600, UpdatedAt: nowSec - 600,
			}).Error)
			require.NoError(t, db.Create(&InfluencerFeedEvent{
				EventID: "ev_u406_non_female", UserID: 406, Surface: "app", SessionID: "s6",
				TemplateID: "tpl_non_female_1", EventType: "template_favorite",
				Category: influencer.FeedCategoryDailyCandid, TagsJSON: `["daily_candid","everyday_natural"]`, CreatedAt: nowSec - 10,
			}).Error)
			for i := range 3 {
				require.NoError(t, db.Create(&InfluencerFeedEvent{
					EventID: "ev_u407_rec_" + strconv.Itoa(i), UserID: 407, Surface: "app", SessionID: "s7",
					TemplateID: "", EventType: "category_select",
					Category: influencer.FeedCategoryRecommended, TagsJSON: "[]", CreatedAt: nowSec - int64(15-i),
				}).Error)
			}

			dynGapSum, err := RecomputeInfluencerSupplyGaps(ctx, nowSec, InfluencerSupplyGapOptions{
				Surface: "app", MinUniqueUsers: 3, MaxDirectives: 25, TTLHours: 72,
			})
			require.NoError(t, err)
			assert.Equal(t, 6, dynGapSum.ActiveUsers, "users 10/11/12 (imports) + 401/402/405 qualify; 403/404/406/407 excluded")

			makeupDirID := influencer.ComputeGapDirectiveID("app", "makeup_closeup", "old_money_gala")
			var makeupDir InfluencerCrawlGapDirective
			require.NoError(t, db.Where("directive_id = ?", makeupDirID).First(&makeupDir).Error)
			assert.Equal(t, []int{401, 402}, DecodeIntSliceJSON(makeupDir.TargetUserIDsJSON), "disliked 403 and impression-only 404 must be excluded")
			assert.Equal(t, 4, makeupDir.TargetCount)

			dailyDirID := influencer.ComputeGapDirectiveID("app", "daily_candid", "everyday_natural")
			var dailyDir InfluencerCrawlGapDirective
			require.NoError(t, db.Where("directive_id = ?", dailyDirID).First(&dailyDir).Error)
			assert.Equal(t, []int{405}, DecodeIntSliceJSON(dailyDir.TargetUserIDsJSON))
			assert.Equal(t, 2, dailyDir.TargetCount)

			var fabricated InfluencerCrawlGapDirective
			assert.ErrorIs(t, db.Where("directive_id = ?", influencer.ComputeGapDirectiveID("app", "gesture_dance", "pure_desire")).First(&fabricated).Error, gorm.ErrRecordNotFound)

			dynBudget, err := ComputeInfluencerActiveSupplyBudget(ctx, "app", nowSec, influencer.DynamicBudgetInput{})
			require.NoError(t, err)
			assert.Equal(t, 6, dynBudget.ActiveUsers)
			assert.Greater(t, dynBudget.EffectiveBudget, influencer.DefaultBudgetMinFloor)

			// Fulfilled directive inside 72h TTL must NOT reset to pending/0 on recompute unless a new user joins.
			require.NoError(t, db.Model(&InfluencerCrawlGapDirective{}).
				Where("directive_id = ? AND surface = ?", dailyDirID, "app").
				Updates(map[string]any{"status": influencer.GapStatusFulfilled, "collected_count": 2}).Error)
			_, err = RecomputeInfluencerSupplyGaps(ctx, nowSec+60, InfluencerSupplyGapOptions{
				Surface: "app", MinUniqueUsers: 3, MaxDirectives: 25, TTLHours: 72,
			})
			require.NoError(t, err)
			var dailyAfterRecompute InfluencerCrawlGapDirective
			require.NoError(t, db.Where("directive_id = ?", dailyDirID).First(&dailyAfterRecompute).Error)
			assert.Equal(t, influencer.GapStatusFulfilled, dailyAfterRecompute.Status)
			assert.Equal(t, 2, dailyAfterRecompute.CollectedCount)

			// Adding a new qualified user 408 to the fulfilled bucket reopens it incrementally without resetting collected_count.
			require.NoError(t, db.Create(&InfluencerFeedEvent{
				EventID: "ev_u408_daily", UserID: 408, Surface: "app", SessionID: "s8",
				TemplateID: "tpl_daily_seed", EventType: "template_favorite",
				Category: influencer.FeedCategoryDailyCandid, TagsJSON: `["daily_candid","everyday_natural"]`, CreatedAt: nowSec + 90,
			}).Error)
			_, err = RecomputeInfluencerSupplyGaps(ctx, nowSec+120, InfluencerSupplyGapOptions{
				Surface: "app", MinUniqueUsers: 3, MaxDirectives: 25, TTLHours: 72,
			})
			require.NoError(t, err)
			require.NoError(t, db.Where("directive_id = ?", dailyDirID).First(&dailyAfterRecompute).Error)
			assert.Equal(t, influencer.GapStatusPending, dailyAfterRecompute.Status)
			assert.Equal(t, 2, dailyAfterRecompute.CollectedCount)
			assert.Equal(t, 4, dailyAfterRecompute.TargetCount)
			assert.Equal(t, []int{405, 408}, DecodeIntSliceJSON(dailyAfterRecompute.TargetUserIDsJSON))

			// Cross-surface GapDirectiveID must not pull target users or mutate counters across surfaces.
			crossRes, err := IngestQualityGatedTemplate(ctx, "web", InfluencerSupplyIngestRecord{
				TemplateID: "tpl_m5_gap_cross_web", Category: influencer.FeedCategoryMakeupStyle,
				Tags:        []string{"makeup_closeup", "old_money_gala"},
				ActionTypes: []string{"makeup_closeup"}, AestheticStyles: []string{"old_money_gala"},
				DurationSec: 12, Width: 540, Height: 960, IsFemaleSolo: true, RemakeFeasibility: 0.88,
				Embedding: []float64{0, 0, 1}, GapDirectiveID: makeupDirID,
			}, nowSec)
			require.NoError(t, err)
			require.True(t, crossRes.GateResult.Passed)
			assert.Equal(t, 0, crossRes.PushbackCnt)

			// Ingest with GapDirectiveID alone must auto-enqueue target_user_ids into PendingPushbackJSON.
			gapIngestRes, err := IngestQualityGatedTemplate(ctx, "app", InfluencerSupplyIngestRecord{
				TemplateID: "tpl_m5_gap_pb_1", Category: influencer.FeedCategoryMakeupStyle,
				Tags:        []string{"makeup_closeup", "old_money_gala"},
				ActionTypes: []string{"makeup_closeup"}, AestheticStyles: []string{"old_money_gala"},
				DurationSec: 12, Width: 540, Height: 960, IsFemaleSolo: true, RemakeFeasibility: 0.88,
				Embedding: []float64{0, 1, 0}, GapDirectiveID: makeupDirID,
			}, nowSec)
			require.NoError(t, err)
			require.True(t, gapIngestRes.GateResult.Passed)
			require.True(t, gapIngestRes.Inserted)
			assert.Equal(t, 2, gapIngestRes.PushbackCnt)
			for _, uid := range []int{401, 402} {
				prof, pErr := GetOrInitInfluencerUserProfile(ctx, uid)
				require.NoError(t, pErr)
				assert.Contains(t, DecodeStringSliceJSON(prof.PendingPushbackJSON), "tpl_m5_gap_pb_1")
			}

			// Adding 1 active user to a pending legacy 7d import bucket must keep default target_count=5 and status=pending.
			require.NoError(t, UpsertInfluencerImportVideoAnalysis(ctx, &InfluencerImportVideoAnalysis{
				MediaFingerprint: "fp_legacy_jazz", SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
				AnalysisStage: influencer.AnalysisStageL1Text, IsFemaleSolo: true,
				ActionTypesJSON: `["jazz_groove"]`, AestheticStylesJSON: `["hk_retro"]`,
				RemakeFeasibility: 0.88, Confidence: 0.92, AnalyzedAt: nowSec - 96*3600,
			}))
			for _, u := range []int{501, 502, 503} {
				require.NoError(t, RecordInfluencerUserImportLink(ctx, &InfluencerUserImportLink{
					UserID: u, ImportID: "imp_jazz_" + strconv.Itoa(u), MediaFingerprint: "fp_legacy_jazz",
					SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
					CreatedAt: nowSec - 96*3600, AnalyzedAt: nowSec - 96*3600,
				}))
			}
			jazzDirID := influencer.ComputeGapDirectiveID("app", "jazz_groove", "hk_retro")
			require.NoError(t, db.Create(&InfluencerCrawlGapDirective{
				DirectiveID: jazzDirID, Surface: "app", TagBucket: "jazz_groove:hk_retro",
				ActionType: "jazz_groove", AestheticStyle: "hk_retro", Priority: influencer.GapPriorityP0ZeroSupply,
				GapScore: 6.0, UniqueUsers7d: 3, ImportCount7d: 3, ActiveSupplyCount: 0,
				TargetPlatformsJSON: `["douyin"]`, SeedQueriesJSON: `["hk_retro jazz_groove"]`,
				TargetUserIDsJSON: "[]", TargetCount: 5, CollectedCount: 3,
				Status: influencer.GapStatusPending, ExpiresAt: nowSec + 3600, CreatedAt: nowSec - 3600, UpdatedAt: nowSec - 3600,
			}).Error)
			require.NoError(t, db.Create(&InfluencerFeedEvent{
				EventID: "ev_u409_jazz", UserID: 409, Surface: "app", SessionID: "s9",
				TemplateID: "tpl_jazz_seed", EventType: "template_favorite",
				Category: influencer.FeedCategoryJazz, TagsJSON: `["jazz_groove","hk_retro"]`, CreatedAt: nowSec + 150,
			}).Error)
			_, err = RecomputeInfluencerSupplyGaps(ctx, nowSec+160, InfluencerSupplyGapOptions{
				Surface: "app", MinUniqueUsers: 3, MaxDirectives: 25, TTLHours: 72,
			})
			require.NoError(t, err)
			var jazzAfter InfluencerCrawlGapDirective
			require.NoError(t, db.Where("directive_id = ?", jazzDirID).First(&jazzAfter).Error)
			assert.Equal(t, 5, jazzAfter.TargetCount, "legacy pending target_count must not shrink to 2 when 1 active user joins")
			assert.Equal(t, 3, jazzAfter.CollectedCount)
			assert.Equal(t, influencer.GapStatusPending, jazzAfter.Status)

			// Douyin sec_user_id mixed case must be preserved and heal pre-existing lowercased seed rows.
			secUID := "MS4wLjABAAAA_MixedCase99"
			lowerSecUID := strings.ToLower(secUID)
			secSeedID := deterministicSeedCreatorID("douyin", secUID)
			require.NoError(t, db.Create(&InfluencerSeedCreator{
				SeedCreatorID: secSeedID, Platform: "douyin", AuthorKey: lowerSecUID,
				Tier: influencer.SeedTierP1, UniqueRemakeUsers14d: 1, TotalRemakes14d: 1,
				PrimaryTagsJSON: "[]", TriggerUserIDs7dJSON: "[]", LastLowCVRTemplateIDsJSON: "[]",
				WeeklyCap: 2, Status: influencer.SeedStatusActive, UpdatedAt: nowSec - 100,
			}).Error)
			for _, fp := range []string{"fp_dy_case_1", "fp_dy_case_2"} {
				require.NoError(t, UpsertInfluencerImportVideoAnalysis(ctx, &InfluencerImportVideoAnalysis{
					MediaFingerprint: fp, SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
					SourceCreatorKey: "douyin:" + secUID,
					AnalysisStage:    influencer.AnalysisStageL1Text, IsFemaleSolo: true,
					ActionTypesJSON: `["gesture_dance"]`, AestheticStylesJSON: `["pure_desire"]`,
					RemakeFeasibility: 0.9, Confidence: 0.9, AnalyzedAt: nowSec,
				}))
			}
			var storedAnalysis InfluencerImportVideoAnalysis
			require.NoError(t, db.Where("media_fingerprint = ?", "fp_dy_case_2").First(&storedAnalysis).Error)
			assert.Equal(t, "douyin:"+secUID, storedAnalysis.SourceCreatorKey)
			ingestCaseRes, err := IngestQualityGatedTemplate(ctx, "app", InfluencerSupplyIngestRecord{
				TemplateID: "tpl_m5_dy_case_1", Category: "gesture", ActionTypes: []string{"gesture_dance"}, AestheticStyles: []string{"pure_desire"},
				DurationSec: 12, Width: 540, Height: 960, IsFemaleSolo: true, RemakeFeasibility: 0.9,
				SourceCreatorKey: "douyin:" + secUID, Embedding: []float64{0, 0, 1},
			}, nowSec)
			require.NoError(t, err)
			require.True(t, ingestCaseRes.GateResult.Passed)
			var storedFeat InfluencerTemplateFeature
			require.NoError(t, db.Where("surface = ? AND template_id = ?", "app", "tpl_m5_dy_case_1").First(&storedFeat).Error)
			assert.Equal(t, "douyin:"+secUID, storedFeat.SourceCreatorKey)

			require.NoError(t, RecordInfluencerUserImportLink(ctx, &InfluencerUserImportLink{
				UserID: 601, ImportID: "imp_dy_case_1", MediaFingerprint: "fp_dy_case_1",
				SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
				SourceCreatorKey: "douyin:" + lowerSecUID, ConvertedToRemake: true,
				CreatedAt: nowSec, AnalyzedAt: nowSec,
			}))
			require.NoError(t, RecordInfluencerUserImportLink(ctx, &InfluencerUserImportLink{
				UserID: 602, ImportID: "imp_dy_case_2", MediaFingerprint: "fp_dy_case_2",
				SourceChannel: influencer.ImportChannelPublicLink, Platform: "douyin",
				SourceCreatorKey: "douyin:" + secUID, ConvertedToRemake: true,
				CreatedAt: nowSec, AnalyzedAt: nowSec,
			}))
			_, err = RecomputeInfluencerSeedCreators(ctx, nowSec+200, InfluencerSeedCreatorOptions{
				P0WeeklyCap: 3, P1WeeklyCap: 2, EvictEmptyRounds: 3, EvictLowCVRRound: 2,
			})
			require.NoError(t, err)
			var healedSeed InfluencerSeedCreator
			require.NoError(t, db.Where("seed_creator_id = ?", secSeedID).First(&healedSeed).Error)
			assert.Equal(t, secUID, healedSeed.AuthorKey)

			// Subsequent recompute seeing only lowercase links must not regress a healed mixed-case AuthorKey.
			require.NoError(t, db.Model(&InfluencerUserImportLink{}).Where("import_id = ?", "imp_dy_case_2").Update("source_creator_key", "douyin:"+lowerSecUID).Error)
			_, err = RecomputeInfluencerSeedCreators(ctx, nowSec+250, InfluencerSeedCreatorOptions{
				P0WeeklyCap: 3, P1WeeklyCap: 2, EvictEmptyRounds: 3, EvictLowCVRRound: 2,
			})
			require.NoError(t, err)
			var afterLowerSeed InfluencerSeedCreator
			require.NoError(t, db.Where("seed_creator_id = ?", secSeedID).First(&afterLowerSeed).Error)
			assert.Equal(t, secUID, afterLowerSeed.AuthorKey)

			// Verify CVR conversion factor lifts gap_score of high-CVR bucket above truly equal-demand zero-CVR bucket.
			require.NoError(t, db.Create(&InfluencerTemplateFeature{
				Surface: "app", TemplateID: "tpl_gap_hi", Category: influencer.FeedCategoryBeatTransform,
				TagsJSON: `["sweet_spicy_y2k"]`, ActionTypesJSON: `["outfit_transition"]`, AestheticStylesJSON: `["sweet_spicy_y2k"]`,
				OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
				Framing: "full_body", MotionIntensity: "medium", DurationBucket: influencer.DurationBucketShort,
				IsFemaleSolo: true, RemakeFeasibility: 0.9, PoolStage: influencer.PoolStageActive,
				ColdStartScopeType: influencer.ColdStartScopeGlobal, ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: "[]",
				Impressions7d: 100, RemakeSubmits7d: 15, BayesianCVR: 0.12, CreatedAt: nowSec - 86400, UpdatedAt: nowSec,
			}).Error)
			require.NoError(t, db.Create(&InfluencerTemplateFeature{
				Surface: "app", TemplateID: "tpl_gap_lo", Category: influencer.FeedCategorySweetInteract,
				TagsJSON: `["island_sunset"]`, ActionTypesJSON: `["seated_tease"]`, AestheticStylesJSON: `["island_sunset"]`,
				OutfitTagsJSON: "[]", SceneTagsJSON: "[]", UseCasesJSON: "[]",
				Framing: "full_body", MotionIntensity: "medium", DurationBucket: influencer.DurationBucketShort,
				IsFemaleSolo: true, RemakeFeasibility: 0.9, PoolStage: influencer.PoolStageActive,
				ColdStartScopeType: influencer.ColdStartScopeGlobal, ColdStartTargetUsersJSON: "[]", ColdStartTargetTagsJSON: "[]",
				Impressions7d: 100, RemakeSubmits7d: 0, BayesianCVR: 0.01, CreatedAt: nowSec - 86400, UpdatedAt: nowSec,
			}).Error)
			require.NoError(t, db.CreateInBatches(&[]InfluencerFeedEvent{
				{EventID: "gap_cvr_hi_u1", UserID: 901, Surface: "app", SessionID: "s", TemplateID: "tpl_gap_hi", EventType: "remake_click", TagsJSON: "[]", CreatedAt: nowSec - 60},
				{EventID: "gap_cvr_hi_u2", UserID: 902, Surface: "app", SessionID: "s", TemplateID: "tpl_gap_hi", EventType: "remake_click", TagsJSON: "[]", CreatedAt: nowSec - 60},
				{EventID: "gap_cvr_lo_u1", UserID: 903, Surface: "app", SessionID: "s", TemplateID: "tpl_gap_lo", EventType: "remake_click", TagsJSON: "[]", CreatedAt: nowSec - 60},
				{EventID: "gap_cvr_lo_u2", UserID: 904, Surface: "app", SessionID: "s", TemplateID: "tpl_gap_lo", EventType: "remake_click", TagsJSON: "[]", CreatedAt: nowSec - 60},
			}, 10).Error)
			_, err = RecomputeInfluencerSupplyGaps(ctx, nowSec+300, InfluencerSupplyGapOptions{
				Surface: "app", MinUniqueUsers: 1, MaxDirectives: 50, TTLHours: 72,
			})
			require.NoError(t, err)
			var gapHi, gapLo InfluencerCrawlGapDirective
			require.NoError(t, db.Where("directive_id = ?", influencer.ComputeGapDirectiveID("app", "outfit_transition", "sweet_spicy_y2k")).First(&gapHi).Error)
			require.NoError(t, db.Where("directive_id = ?", influencer.ComputeGapDirectiveID("app", "seated_tease", "island_sunset")).First(&gapLo).Error)
			assert.Equal(t, gapHi.UniqueUsers7d, gapLo.UniqueUsers7d)
			assert.Equal(t, gapHi.ImportCount7d, gapLo.ImportCount7d)
			assert.Equal(t, gapHi.ActiveSupplyCount, gapLo.ActiveSupplyCount)
			assert.Greater(t, gapHi.GapScore, gapLo.GapScore*1.4)

			// Web-surface positive feed events and search events retain surface="web" while aggregating into the shared "app" pool.
			require.NoError(t, db.Create(&InfluencerFeedEvent{
				EventID: "ev_u701_web_fav", UserID: 701, Surface: influencer.FeedSurfaceWeb, SessionID: "s_web",
				TemplateID: "tpl_daily_seed", EventType: "template_favorite",
				Category: influencer.FeedCategoryDailyCandid, TagsJSON: `["daily_candid","everyday_natural"]`, CreatedAt: nowSec + 350,
			}).Error)
			webGapSum, err := RecomputeInfluencerSupplyGaps(ctx, nowSec+360, InfluencerSupplyGapOptions{
				Surface: "app", MinUniqueUsers: 3, MaxDirectives: 25, TTLHours: 72,
			})
			require.NoError(t, err)
			assert.GreaterOrEqual(t, webGapSum.ActiveUsers, 7)
			webBudget, err := ComputeInfluencerActiveSupplyBudget(ctx, "app", nowSec+360, influencer.DynamicBudgetInput{})
			require.NoError(t, err)
			assert.GreaterOrEqual(t, webBudget.ActiveUsers, 7)

			searchRes, err := RecordInfluencerSearchQuery(ctx, InfluencerSearchRecordInput{
				Surface:         influencer.FeedSurfaceApp,
				EventSurface:    influencer.FeedSurfaceWeb,
				UserID:          701,
				ActorHash:       "actor_web_701",
				DisplayQuery:    "清冷感",
				NormalizedQuery: "清冷感",
				Source:          "manual",
				ResultCount:     0,
				WomenOnlySafe:   true,
				Now:             time.Unix(nowSec+360, 0),
			})
			require.NoError(t, err)
			assert.True(t, searchRes.Recorded)
			searchDupRes, err := RecordInfluencerSearchQuery(ctx, InfluencerSearchRecordInput{
				Surface:         influencer.FeedSurfaceApp,
				EventSurface:    influencer.FeedSurfaceApp,
				UserID:          701,
				ActorHash:       "actor_web_701",
				DisplayQuery:    "清冷感",
				NormalizedQuery: "清冷感",
				Source:          "manual",
				ResultCount:     0,
				WomenOnlySafe:   true,
				Now:             time.Unix(nowSec+365, 0),
			})
			require.NoError(t, err)
			assert.True(t, searchDupRes.DuplicateToday, "same actor searching same term across web and app same day must dedup")
			var webSearchEv InfluencerSearchQueryEvent
			require.NoError(t, db.Where("user_id = ? AND normalized_query = ?", 701, "清冷感").First(&webSearchEv).Error)
			assert.Equal(t, influencer.FeedSurfaceWeb, webSearchEv.Surface)
			var sharedCrawlTarget InfluencerSearchCrawlTarget
			require.NoError(t, db.Where("normalized_query = ?", "清冷感").First(&sharedCrawlTarget).Error)
			assert.Equal(t, influencer.FeedSurfaceApp, sharedCrawlTarget.Surface)
			hotCandidates, err := ListHotInfluencerSearchQueries(ctx, influencer.FeedSurfaceApp, nowSec+370, 20)
			require.NoError(t, err)
			foundHot := false
			for _, c := range hotCandidates {
				if c.NormalizedQuery == "清冷感" {
					foundHot = true
					break
				}
			}
			assert.True(t, foundHot)
			recompSum, err := RecomputeInfluencerSearchCrawlTargets(ctx, influencer.FeedSurfaceApp, nowSec+370, InfluencerSearchCrawlRecomputeOptions{})
			require.NoError(t, err)
			assert.GreaterOrEqual(t, recompSum.ActiveTargets, 1)

			// Unsupported channel-listing platforms (e.g. wechat_channels) must be excluded immediately and auto-evicted on recompute.
			wxSeedID := deterministicSeedCreatorID("wechat_channels", "wx_channel_legacy")
			require.NoError(t, db.Create(&InfluencerSeedCreator{
				SeedCreatorID: wxSeedID, Platform: "wechat_channels", AuthorKey: "wx_channel_legacy",
				Tier: influencer.SeedTierP1, UniqueRemakeUsers14d: 1, TotalRemakes14d: 2,
				PrimaryTagsJSON: "[]", TriggerUserIDs7dJSON: "[10]", WeeklyCap: 2, WeeklyResetAt: nowSec,
				LastLowCVRTemplateIDsJSON: "[]", Status: influencer.SeedStatusActive, UpdatedAt: nowSec,
			}).Error)
			require.NoError(t, UpsertInfluencerImportVideoAnalysis(ctx, &InfluencerImportVideoAnalysis{
				MediaFingerprint: "fp_wx_1", SourceChannel: influencer.ImportChannelPublicLink, Platform: "wechat_channels",
				AnalysisStage: influencer.AnalysisStageL1Text, IsFemaleSolo: true,
				ActionTypesJSON: `["daily_candid"]`, AestheticStylesJSON: `["everyday_natural"]`,
				RemakeFeasibility: 0.9, Confidence: 0.9, AnalyzedAt: nowSec,
			}))
			require.NoError(t, RecordInfluencerUserImportLink(ctx, &InfluencerUserImportLink{
				UserID: 710, ImportID: "imp_wx_1", MediaFingerprint: "fp_wx_1",
				SourceChannel: influencer.ImportChannelPublicLink, Platform: "wechat_channels",
				SourceCreatorKey: "wechat_channels:wx_new_creator", ConvertedToRemake: true, AnalyzedAt: nowSec, CreatedAt: nowSec,
			}))
			eligibleBeforeRecompute, platformsBeforeRecompute, err := ListEligibleSeedCreators(ctx, nil)
			require.NoError(t, err)
			assert.NotContains(t, platformsBeforeRecompute, "wechat_channels")
			for _, sc := range eligibleBeforeRecompute {
				assert.NotEqual(t, "wechat_channels", sc.Platform)
			}
			_, err = RecomputeInfluencerSeedCreators(ctx, nowSec+400, InfluencerSeedCreatorOptions{Surface: "app"})
			require.NoError(t, err)
			var wxEvicted InfluencerSeedCreator
			require.NoError(t, db.Where("seed_creator_id = ?", wxSeedID).First(&wxEvicted).Error)
			assert.Equal(t, influencer.SeedStatusEvicted, wxEvicted.Status)
			assert.Greater(t, wxEvicted.EvictedAt, int64(0))
			var wxNewCount int64
			require.NoError(t, db.Model(&InfluencerSeedCreator{}).Where("seed_creator_id = ?", deterministicSeedCreatorID("wechat_channels", "wx_new_creator")).Count(&wxNewCount).Error)
			assert.Equal(t, int64(0), wxNewCount)
		})
	}
	require.True(t, matched, "unsupported __TEST_REC_DB_DIALECT=%q", selected)
}
