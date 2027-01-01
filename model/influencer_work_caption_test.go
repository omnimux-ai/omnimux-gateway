package model

import (
	"bytes"
	"errors"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/glebarez/sqlite"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Server DSNs are restricted to a task-owned local database. SQLite uses a
// regular file so the same persisted state is visible on separate connections.
func TestInfluencerWorkCaptionDatabaseMatrix(t *testing.T) {
	const testDB = "caption_endpoint_test"
	dsn := os.Getenv("__TEST_INFLUENCER_CAPTION_DSN")
	var db *gorm.DB
	var err error
	kind := common.DatabaseTypeSQLite
	switch {
	case dsn == "":
		db, err = gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), testDB+".db") + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)"))
	case strings.HasPrefix(dsn, "postgres://"), strings.HasPrefix(dsn, "postgresql://"):
		parsed, parseErr := url.Parse(dsn)
		require.NoError(t, parseErr)
		require.Empty(t, parsed.Host)
		require.Equal(t, "/"+testDB, parsed.Path)
		require.True(t, filepath.IsAbs(parsed.Query().Get("host")))
		db, kind, err = OpenDatabaseDSN(dsn, false)
	default:
		parsed, parseErr := mysqldriver.ParseDSN(dsn)
		require.NoError(t, parseErr)
		require.Equal(t, "unix", parsed.Net)
		require.Equal(t, testDB, parsed.DBName)
		require.True(t, filepath.IsAbs(parsed.Addr))
		db, kind, err = OpenDatabaseDSN(dsn, false)
	}
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	previousDB := DB
	previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
	DB = db
	common.SetDatabaseTypes(kind, previousLog)
	t.Cleanup(func() {
		DB = previousDB
		common.SetDatabaseTypes(previousMain, previousLog)
		require.NoError(t, pool.Close())
	})
	require.NoError(t, db.AutoMigrate(&Task{}))
	var version string
	versionQuery := "SELECT version()"
	if kind == common.DatabaseTypeSQLite {
		versionQuery = "SELECT sqlite_version()"
	}
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("DATABASE_PROOF dialect=%s version=%s", kind, version)

	task := Task{
		UserId:    190001,
		TaskID:    "task_caption_matrix_" + common.GetUUID(),
		Action:    constant.TaskActionInfluencerMotion,
		Status:    TaskStatusSuccess,
		UpdatedAt: 80,
		PrivateData: TaskPrivateData{
			ResultURL: "https://media.example/video.mp4",
		},
	}
	require.NoError(t, db.Create(&task).Error)
	t.Cleanup(func() { require.NoError(t, db.Delete(&task).Error) })
	ctx := t.Context()
	_, _, err = ClaimInfluencerWorkCaption(ctx, task.UserId+1, task.ID, "request-other", 0, "unrelated")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)

	first, claimed, err := ClaimInfluencerWorkCaption(ctx, task.UserId, task.ID, "request-first", 0, "the original")
	require.NoError(t, err)
	require.True(t, claimed)
	_, claimed, err = ClaimInfluencerWorkCaption(ctx, task.UserId, task.ID, "request-first", 0, "the original")
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionInProgress)
	require.False(t, claimed)
	_, claimed, err = ClaimInfluencerWorkCaption(ctx, task.UserId, task.ID, "request-parallel", 0, "the original")
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionInProgress)
	require.False(t, claimed)

	_, err = FinishInfluencerWorkCaption(ctx, task.UserId+1, task.ID, first.LeaseID, "unrelated")
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	saved, err := FinishInfluencerWorkCaption(ctx, task.UserId, task.ID, first.LeaseID, "first draft")
	require.NoError(t, err)
	require.EqualValues(t, 1, saved.Revision)
	reopened, claimed, err := ClaimInfluencerWorkCaption(ctx, task.UserId, task.ID, "request-reopen", 0, "the original")
	require.NoError(t, err)
	require.False(t, claimed)
	assert.Equal(t, "first draft", reopened.Caption)

	second, claimed, err := ClaimInfluencerWorkCaption(ctx, task.UserId, task.ID, "request-second", saved.Revision, saved.Source)
	require.NoError(t, err)
	require.True(t, claimed)
	_, err = FinishInfluencerWorkCaption(ctx, task.UserId, task.ID, first.LeaseID, "late reply")
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionExpired)
	saved, err = FinishInfluencerWorkCaption(ctx, task.UserId, task.ID, second.LeaseID, "")
	require.NoError(t, err)
	assert.Equal(t, "first draft", saved.Caption)
	assert.EqualValues(t, 1, saved.Revision)
	_, claimed, err = ClaimInfluencerWorkCaption(ctx, task.UserId, task.ID, "request-second", saved.Revision, saved.Source)
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionFailed)
	require.False(t, claimed)

	third, claimed, err := ClaimInfluencerWorkCaption(ctx, task.UserId, task.ID, "request-third", saved.Revision, saved.Source)
	require.NoError(t, err)
	require.True(t, claimed)
	saved, err = FinishInfluencerWorkCaption(ctx, task.UserId, task.ID, third.LeaseID, "second draft")
	require.NoError(t, err)
	require.EqualValues(t, 2, saved.Revision)
	_, claimed, err = ClaimInfluencerWorkCaption(ctx, task.UserId, task.ID, "request-second", 1, saved.Source)
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionConflict)
	require.False(t, claimed)

	var stored Task
	require.NoError(t, db.Take(&stored, task.ID).Error)
	require.NotNil(t, stored.PrivateData.WorkCaption)
	assert.Equal(t, saved, *stored.PrivateData.WorkCaption)
	assert.Equal(t, task.PrivateData.ResultURL, stored.PrivateData.ResultURL)
	assert.Equal(t, task.UpdatedAt, stored.UpdatedAt)
	assert.Equal(t, task.Status, stored.Status)

	expired := Task{
		UserId: task.UserId, TaskID: "task_caption_expired_" + common.GetUUID(),
		Action: constant.TaskActionInfluencerMotion, Status: TaskStatusSuccess,
		PrivateData: TaskPrivateData{WorkCaption: &InfluencerWorkCaption{
			RequestID: "request-expired", LeaseID: "expired-lease", ExpiresAt: time.Now().Add(-time.Minute).UnixMilli(),
		}},
	}
	require.NoError(t, db.Create(&expired).Error)
	t.Cleanup(func() { require.NoError(t, db.Delete(&expired).Error) })
	next, claimed, err := ClaimInfluencerWorkCaption(ctx, task.UserId, expired.ID, "request-after-expiry", 0, "the original")
	require.NoError(t, err)
	require.True(t, claimed)
	_, err = FinishInfluencerWorkCaption(ctx, task.UserId, expired.ID, next.LeaseID, "")
	require.NoError(t, err)
	_, claimed, err = ClaimInfluencerWorkCaption(ctx, task.UserId, expired.ID, "request-expired", 0, "the original")
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionExpired)
	require.False(t, claimed)
	_, err = FinishInfluencerWorkCaption(ctx, task.UserId, expired.ID, "expired-lease", "late provider reply")
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionExpired)
}

func TestInfluencerWorkCaptionExpiredRequestCanBeReplacedButNotReplayed(t *testing.T) {
	now := time.Unix(100, 0)
	state := &InfluencerWorkCaption{RequestID: "expired-id", LeaseID: "old-lease", ExpiresAt: now.Add(-time.Second).UnixMilli()}
	_, err := state.CheckRequest("expired-id", 0, now)
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionExpired)
	replay, err := state.CheckRequest("new-request", 0, now)
	require.NoError(t, err)
	assert.False(t, replay)
}

func TestInfluencerWorkCaptionDebugSQLKeepsTextPrivateAndReturnsErrors(t *testing.T) {
	var sqlLog bytes.Buffer
	debugLogger := logger.New(log.New(&sqlLog, "", 0), logger.Config{LogLevel: logger.Info})
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "caption-logs.db")), &gorm.Config{Logger: debugLogger})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	previousDB, previousMain, previousLog := DB, common.MainDatabaseType(), common.LogDatabaseType()
	DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, previousLog)
	t.Cleanup(func() {
		DB = previousDB
		common.SetDatabaseTypes(previousMain, previousLog)
	})
	require.NoError(t, db.AutoMigrate(&Task{}))
	task := Task{UserId: 101, TaskID: "task_caption_log_fixture", Action: constant.TaskActionInfluencerMotion, Status: TaskStatusSuccess}
	require.NoError(t, db.Create(&task).Error)
	require.Contains(t, sqlLog.String(), task.TaskID, "the debug fixture must print SQL argument values")
	sqlLog.Reset()

	const source = "fixture_template_original_must_stay_private"
	const caption = "fixture_generated_text_must_stay_private"
	attempt, claimed, err := ClaimInfluencerWorkCaption(t.Context(), task.UserId, task.ID, "request-original", 0, source)
	require.NoError(t, err)
	require.True(t, claimed)
	result, err := FinishInfluencerWorkCaption(t.Context(), task.UserId, task.ID, attempt.LeaseID, caption)
	require.NoError(t, err)
	require.Equal(t, caption, result.Caption)

	writeErr := errors.New("fixture write failure")
	require.NoError(t, db.Callback().Update().After("gorm:update").Register("caption_test:reject_private_write", func(tx *gorm.DB) {
		if updates, ok := tx.Statement.Dest.(map[string]any); ok {
			if _, private := updates["private_data"]; private {
				tx.AddError(writeErr)
			}
		}
	}))
	_, claimed, err = ClaimInfluencerWorkCaption(t.Context(), task.UserId, task.ID, "request-replace", 1, source)
	require.ErrorIs(t, err, writeErr)
	require.False(t, claimed)
	assert.NotContains(t, sqlLog.String(), source)
	assert.NotContains(t, sqlLog.String(), caption)

	var persisted Task
	require.NoError(t, db.Take(&persisted, task.ID).Error)
	require.NotNil(t, persisted.PrivateData.WorkCaption)
	assert.Equal(t, result, *persisted.PrivateData.WorkCaption)
}
