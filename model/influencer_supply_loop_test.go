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
			}
			// Run AutoMigrate + backfill + second AutoMigrate across all 11 rec + supply models (plus Option).
			require.NoError(t, db.AutoMigrate(models...))
			require.NoError(t, BackfillInfluencerTemplateEmbeddings(db))
			require.NoError(t, db.AutoMigrate(models...))
			var upgraded InfluencerTemplateFeature
			require.NoError(t, db.Model(&InfluencerTemplateFeature{}).Select("embedding_json").Where("surface = ? AND template_id = ?", "app", "tpl_legacy_m4").First(&upgraded).Error)
			assert.Equal(t, "[]", upgraded.EmbeddingJSON, "legacy M4 row must upgrade cleanly and backfill embedding_json")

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
			require.Len(t, activeGaps, 1)
			assert.Equal(t, influencer.GapPriorityP0ZeroSupply, activeGaps[0].Priority)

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
		})
	}
	require.True(t, matched, "unsupported __TEST_REC_DB_DIALECT=%q", selected)
}
