package model

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setupResearchVideoLinkTestDB(t *testing.T, kind common.DatabaseType, driver gorm.Dialector) {
	t.Helper()
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	if kind == common.DatabaseTypeSQLite {
		sqlDB.SetMaxOpenConns(1)
	} else {
		sqlDB.SetMaxOpenConns(10)
		sqlDB.SetMaxIdleConns(5)
	}

	prevDB, prevLogDB := DB, LOG_DB
	prevMain, prevLog := common.MainDatabaseType(), common.LogDatabaseType()
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(kind, kind)
	initCol()

	t.Cleanup(func() {
		DB, LOG_DB = prevDB, prevLogDB
		common.SetDatabaseTypes(prevMain, prevLog)
		initCol()
		_ = sqlDB.Close()
	})

	// Double AutoMigrate must succeed idempotently on every supported backend.
	require.NoError(t, db.AutoMigrate(&Option{}, &ResearchVideoImportEvent{}, &ResearchVideoLink{}))
	require.NoError(t, db.AutoMigrate(&Option{}, &ResearchVideoImportEvent{}, &ResearchVideoLink{}))
}

func assertResearchVideoLinkContractOnDB(t *testing.T, prefix string, concurrentUsers int) {
	t.Helper()
	ctx := context.Background()
	now := time.Now().Unix()

	// Zero-row baseline must return non-nil slices and zeroed KPIs without SQL NULL scan failures.
	overview0, err := GetResearchVideoOverview(ctx, now-3600, time.Now())
	require.NoError(t, err)
	assert.NotNil(t, overview0.ErrorStats)
	assert.Equal(t, int64(0), overview0.TotalImports)

	links0, total0, err := ListResearchVideoLinks(ctx, ResearchVideoLinksFilter{Page: 1, PageSize: 20})
	require.NoError(t, err)
	assert.NotNil(t, links0)
	assert.Equal(t, int64(0), total0)

	canonicalKey := fmt.Sprintf("douyin:%s_video_01", prefix)
	var wg sync.WaitGroup
	errs := make(chan error, concurrentUsers)
	firstImportID := fmt.Sprintf("rvi_%s_01", prefix)

	for i := 1; i <= concurrentUsers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			impID := fmt.Sprintf("rvi_%s_%02d", prefix, idx)
			evt := &ResearchVideoImportEvent{
				ImportID:        impID,
				UserID:          idx,
				EntryPoint:      ResearchEntryGateway,
				Platform:        "douyin",
				CanonicalKey:    canonicalKey,
				VideoID:         prefix + "_video_01",
				CanonicalURL:    "https://www.douyin.com/video/" + prefix + "_video_01",
				RawHost:         "www.douyin.com",
				Status:          ResearchEventStatusSucceeded,
				HTTPStatus:      200,
				Title:           "Studio Dance " + prefix,
				AuthorHandle:    "@creator",
				DurationSec:     15,
				SelectedQuality: "hd",
				CreatedAt:       now,
			}
			errs <- RecordResearchVideoImport(ctx, evt, true, "Studio Creator")
		}(i)
	}
	wg.Wait()
	close(errs)
	for recErr := range errs {
		require.NoError(t, recErr)
	}

	var link ResearchVideoLink
	require.NoError(t, DB.Where("canonical_key = ?", canonicalKey).First(&link).Error)
	assert.Equal(t, int64(concurrentUsers), link.TotalImports)
	assert.Equal(t, int64(concurrentUsers), link.SuccessCount)
	assert.Equal(t, int64(concurrentUsers), link.UniqueUserCount)

	// Missing import returns (false, nil).
	linkedMissing, err := LinkResearchVideoImportTask(ctx, 1, "rvi_missing_0001", "task_x")
	require.NoError(t, err)
	assert.False(t, linkedMissing)

	// First attribution links once and idempotent replay keeps remake_convert_count == 1.
	linked1, err := LinkResearchVideoImportTask(ctx, 1, firstImportID, "task_"+prefix)
	require.NoError(t, err)
	assert.True(t, linked1)
	linked2, err := LinkResearchVideoImportTask(ctx, 1, firstImportID, "task_"+prefix+"_dup")
	require.NoError(t, err)
	assert.True(t, linked2)

	require.NoError(t, DB.First(&link, link.Id).Error)
	assert.Equal(t, int64(1), link.RemakeConvertCount)

	// Search query uses LOWER(...) LIKE across all 3 dialects.
	foundLinks, foundTotal, err := ListResearchVideoLinks(ctx, ResearchVideoLinksFilter{
		Platform: "douyin",
		Query:    "studio dance " + prefix,
		Sort:     "remake_count",
		Page:     1,
		PageSize: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), foundTotal)
	require.Len(t, foundLinks, 1)

	evts, evTotal, err := ListResearchVideoImportEvents(ctx, ResearchVideoImportEventsFilter{
		LinkID:   link.Id,
		Page:     1,
		PageSize: 20,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(concurrentUsers), evTotal)
	assert.Len(t, evts, concurrentUsers)

	// Client 4xx errors do not fire anomaly alerts; 5xx errors do.
	for i := 0; i < 3; i++ {
		require.NoError(t, RecordResearchVideoImport(ctx, &ResearchVideoImportEvent{
			ImportID:   fmt.Sprintf("rvi_%s_4xx_%d", prefix, i),
			UserID:     100 + i,
			EntryPoint: ResearchEntryGateway,
			Platform:   "x",
			Status:     ResearchEventStatusFailed,
			ErrorCode:  "invalid_request",
			HTTPStatus: 400,
			CreatedAt:  now,
		}, false, ""))
		require.NoError(t, RecordResearchVideoImport(ctx, &ResearchVideoImportEvent{
			ImportID:   fmt.Sprintf("rvi_%s_5xx_%d", prefix, i),
			UserID:     200 + i,
			EntryPoint: ResearchEntryGateway,
			Platform:   "instagram",
			Status:     ResearchEventStatusFailed,
			ErrorCode:  "upstream_blocked",
			HTTPStatus: 503,
			CreatedAt:  now,
		}, false, ""))
	}

	alerts, err := EvaluateActiveResearchAlerts(ctx, ResearchLinkAlertConfig{
		Enabled:      true,
		ThresholdPct: 80,
		MinSamples:   2,
		CooldownMin:  30,
		WindowMin:    30,
	}, time.Unix(now+10, 0))
	require.NoError(t, err)
	var alertedPlatforms []string
	for _, a := range alerts {
		alertedPlatforms = append(alertedPlatforms, a.Platform)
	}
	assert.Contains(t, alertedPlatforms, "instagram")
	assert.NotContains(t, alertedPlatforms, "x")
}

func TestResearchVideoLinkLifecycleAndAlerts(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "research_video_links.db")
	setupResearchVideoLinkTestDB(t, common.DatabaseTypeSQLite, sqlite.Open(dbPath+"?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)"))
	// SQLite serializes transactions under MaxOpenConns(1).
	assertResearchVideoLinkContractOnDB(t, "sqlite", 2)
}

func TestResearchVideoLinkExternalDB(t *testing.T) {
	if pgDSN := os.Getenv("TEST_PG_DSN"); pgDSN != "" {
		t.Run("postgres", func(t *testing.T) {
			setupResearchVideoLinkTestDB(t, common.DatabaseTypePostgreSQL, postgresMigrationDialector{postgres.Dialector{Config: &postgres.Config{DSN: pgDSN, PreferSimpleProtocol: true}}})
			assertResearchVideoLinkContractOnDB(t, "pg", 5)
		})
	}
	if mysqlDSN := os.Getenv("TEST_MYSQL_DSN"); mysqlDSN != "" {
		t.Run("mysql", func(t *testing.T) {
			setupResearchVideoLinkTestDB(t, common.DatabaseTypeMySQL, mysqlMigrationDialector{mysql.Dialector{Config: &mysql.Config{DSN: mysqlDSN}}})
			assertResearchVideoLinkContractOnDB(t, "mysql", 5)
		})
	}
	if os.Getenv("TEST_PG_DSN") == "" && os.Getenv("TEST_MYSQL_DSN") == "" {
		t.Skip("set TEST_PG_DSN and/or TEST_MYSQL_DSN to exercise PostgreSQL and MySQL research link queries")
	}
}
