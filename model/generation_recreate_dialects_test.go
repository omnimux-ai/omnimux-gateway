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

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/glebarez/sqlite"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestGenerationRecreateDatabaseMatrix(t *testing.T) {
	selected := os.Getenv("__TEST_RECREATE_DB_DIALECT")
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
	found := false
	for _, dialect := range dialects {
		if dialect.name != selected {
			continue
		}
		found = true
		t.Run(dialect.name, func(t *testing.T) {
			dsn := os.Getenv("__TEST_RECREATE_DB_DSN")
			var driver gorm.Dialector
			switch dialect.kind {
			case common.DatabaseTypeSQLite:
				if dsn == "" {
					dsn = filepath.Join(t.TempDir(), "__test_recreate_phase2a.db")
				}
				require.NotContains(t, dsn, ":memory:")
				driver = sqlite.Open(dsn + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)")
			case common.DatabaseTypeMySQL:
				require.NotEmpty(t, dsn, "explicit task-owned test DSN is required")
				cfg, err := mysqldriver.ParseDSN(dsn)
				require.NoError(t, err)
				require.Equal(t, "tcp", cfg.Net)
				require.True(t, strings.HasPrefix(cfg.DBName, "__test_"))
				host, port, err := net.SplitHostPort(cfg.Addr)
				require.NoError(t, err)
				require.Equal(t, "127.0.0.1", host)
				number, err := strconv.Atoi(port)
				require.NoError(t, err)
				require.GreaterOrEqual(t, number, 49152)
				driver = mysqlMigrationDialector{mysql.Dialector{Config: &mysql.Config{DSN: dsn}}}
			case common.DatabaseTypePostgreSQL:
				require.NotEmpty(t, dsn, "explicit task-owned test DSN is required")
				cfg, err := url.Parse(dsn)
				require.NoError(t, err)
				require.Equal(t, "postgres", cfg.Scheme)
				require.Equal(t, "127.0.0.1", cfg.Hostname())
				require.True(t, strings.HasPrefix(cfg.Path, "/__test_"))
				number, err := strconv.Atoi(cfg.Port())
				require.NoError(t, err)
				require.GreaterOrEqual(t, number, 49152)
				driver = postgresMigrationDialector{postgres.Dialector{Config: &postgres.Config{DSN: dsn, PreferSimpleProtocol: true}}}
			}

			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			pool.SetMaxOpenConns(8)
			pool.SetMaxIdleConns(8)

			oldDB, oldLog := DB, LOG_DB
			oldMain, oldLogKind := common.MainDatabaseType(), common.LogDatabaseType()
			DB, LOG_DB = db, db
			common.SetDatabaseTypes(dialect.kind, dialect.kind)
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = oldDB, oldLog
				common.SetDatabaseTypes(oldMain, oldLogKind)
				initCol()
				require.NoError(t, pool.Close())
			})

			var version string
			versionQuery := "SELECT version()"
			if dialect.kind == common.DatabaseTypeSQLite {
				versionQuery = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("DATABASE_PROOF dialect=%s version=%s", dialect.name, version)

			// Clean target tables on shared server DBs before simulating fresh + pre-upgrade migrations.
			for _, tbl := range []any{&InfluencerVideoReference{}, &Task{}, &SystemTask{}, &SystemTaskLock{}, &Option{}, &User{}} {
				if db.Migrator().HasTable(tbl) {
					require.NoError(t, db.Migrator().DropTable(tbl))
				}
			}

			// 0. Fresh database startup & idempotent double migration + backfill.
			for range 2 {
				require.NoError(t, db.AutoMigrate(&User{}, &Task{}, &SystemTask{}, &SystemTaskLock{}, &Option{}, &InfluencerVideoReference{}))
				require.NoError(t, BackfillInfluencerVideoReferences())
			}
			assert.True(t, db.Migrator().HasIndex(&InfluencerVideoReference{}, "idx_inf_video_ref_user_hash"))
			for _, tbl := range []any{&InfluencerVideoReference{}, &Task{}, &SystemTask{}, &SystemTaskLock{}, &Option{}, &User{}} {
				require.NoError(t, db.Migrator().DropTable(tbl))
			}

			// 1. Pre-upgrade legacy DB: User + Task + Option exist before InfluencerVideoReference table.
			require.NoError(t, db.AutoMigrate(&User{}, &Task{}, &SystemTask{}, &SystemTaskLock{}, &Option{}))
			user1 := &User{Username: "recreate_matrix_1", AffCode: "recreate_matrix_1", Status: common.UserStatusEnabled, Group: "default"}
			user2 := &User{Username: "recreate_matrix_2", AffCode: "recreate_matrix_2", Status: common.UserStatusEnabled, Group: "default"}
			require.NoError(t, db.Create(user1).Error)
			require.NoError(t, db.Create(user2).Error)

			legacyInput, err := common.Marshal(map[string]any{
				"mode":                "recreate",
				"video_url":           "https://8.8.8.8/legacy-orig.mp4",
				"prepared_video_url":  "https://8.8.8.8/legacy-frozen.mp4",
				"video_reference_url": "https://8.8.8.8/legacy-stable.mp4",
			})
			require.NoError(t, err)
			legacyTask := &Task{
				TaskID:     GenerateTaskID(),
				UserId:     user1.Id,
				Action:     constant.TaskActionInfluencerMotion,
				Status:     TaskStatusSuccess,
				Properties: Properties{Input: string(legacyInput)},
			}
			require.NoError(t, db.Create(legacyTask).Error)

			// Upgrade twice to prove AutoMigrate + BackfillInfluencerVideoReferences idempotency.
			for range 2 {
				require.NoError(t, db.AutoMigrate(&User{}, &Task{}, &SystemTask{}, &SystemTaskLock{}, &Option{}, &InfluencerVideoReference{}))
				require.NoError(t, BackfillInfluencerVideoReferences())
			}

			var marker Option
			require.NoError(t, db.Where(&Option{Key: influencerVideoRefBackfilledOptionKey}).First(&marker).Error)
			assert.Equal(t, "1", marker.Value)

			ctx := context.Background()
			for _, refURL := range []string{
				"https://8.8.8.8/legacy-orig.mp4",
				"https://8.8.8.8/legacy-frozen.mp4",
				"https://8.8.8.8/legacy-stable.mp4",
			} {
				ok, hasErr := HasInfluencerVideoReference(ctx, user1.Id, refURL)
				require.NoError(t, hasErr)
				assert.True(t, ok, refURL)

				otherOK, otherErr := HasInfluencerVideoReference(ctx, user2.Id, refURL)
				require.NoError(t, otherErr)
				assert.False(t, otherOK, refURL)
			}

			// Duplicate RecordInfluencerVideoReferences inserts must stay idempotent via unique index,
			// while direct duplicate inserts without OnConflict are rejected by unique constraint.
			require.NoError(t, RecordInfluencerVideoReferences(ctx, user1.Id, "https://8.8.8.8/legacy-orig.mp4", "https://8.8.8.8/new-clip.mp4", "https://8.8.8.8/new-clip.mp4"))
			assert.True(t, db.Migrator().HasIndex(&InfluencerVideoReference{}, "idx_inf_video_ref_user_hash"))
			dupErr := db.Create(&InfluencerVideoReference{
				UserID:  user1.Id,
				URLHash: InfluencerVideoReferenceURLHash("https://8.8.8.8/new-clip.mp4"),
				URL:     "https://8.8.8.8/new-clip.mp4",
			}).Error
			require.Error(t, dupErr, "unique index idx_inf_video_ref_user_hash must reject duplicate (user_id, url_hash)")
			okNew, err := HasInfluencerVideoReference(ctx, user1.Id, "https://8.8.8.8/new-clip.mp4")
			require.NoError(t, err)
			assert.True(t, okNew)

			// 2. TaskPrivateData.Value() zero vs non-zero serialization check.
			emptyVal, err := (TaskPrivateData{}).Value()
			require.NoError(t, err)
			assert.Nil(t, emptyVal)

			nonEmptyVal, err := (TaskPrivateData{
				RecreatePreparation: &GenerationRecreatePreparation{State: GenerationRecreatePlanRunning, StartedAt: 100},
			}).Value()
			require.NoError(t, err)
			valStr, isString := nonEmptyVal.(string)
			require.True(t, isString, "TaskPrivateData.Value must return string across dialects")
			assert.Contains(t, valStr, "recreate_preparation")

			// 3. Durable RecreatePreparation lifecycle across locking and crash recovery.
			scanner := &SystemTask{TaskID: "sys_gen_matrix", Type: SystemTaskTypeGenerationQueue}
			require.NoError(t, db.Create(scanner).Error)
			require.NoError(t, db.Create(&SystemTaskLock{
				Type:        SystemTaskTypeGenerationQueue,
				TaskID:      scanner.TaskID,
				LockedBy:    "runner-matrix-1",
				LockedUntil: common.GetTimestamp() + 300,
			}).Error)

			// 3a. Normal Begin -> Finish Ready -> Reuse.
			taskA := &Task{
				TaskID: GenerateTaskID(),
				UserId: user1.Id,
				Action: constant.TaskActionInfluencerMotion,
				Status: TaskStatusClaimed,
				PrivateData: TaskPrivateData{GenerationQueue: &GenerationQueueRequest{
					Path:       "/pg/video/generations",
					Body:       []byte(`{"model":"seedance-2-5","prompt":""}`),
					ClaimOwner: scanner.TaskID,
				}},
			}
			require.NoError(t, taskA.Insert())

			prep, begun, err := BeginGenerationRecreatePreparation(ctx, taskA, scanner, "runner-matrix-1")
			require.NoError(t, err)
			assert.True(t, begun)
			require.NotNil(t, prep)
			assert.Equal(t, GenerationRecreatePlanRunning, prep.State)

			tracesA := []byte(`[{"model":"gemini-4-hydrogen","outcome":"received"}]`)
			require.NoError(t, FinishGenerationRecreatePreparation(ctx, taskA, scanner, "runner-matrix-1", GenerationRecreatePreparation{
				State:       GenerationRecreatePlanReady,
				Path:        GenerationRecreatePathDirect,
				Prompt:      "Reference image 1 stands cleanly. Free of captions.",
				DurationSec: 9,
				Details:     []byte(`{"path":"direct","outcome":"ready","shot_count":2}`),
			}, tracesA))

			var storedA Task
			require.NoError(t, db.First(&storedA, taskA.ID).Error)
			assert.JSONEq(t, string(tracesA), string(storedA.PrivateData.PlannerTraces))

			reused, begunAgain, err := BeginGenerationRecreatePreparation(ctx, taskA, scanner, "runner-matrix-1")
			require.NoError(t, err)
			assert.False(t, begunAgain)
			require.NotNil(t, reused)
			assert.Equal(t, GenerationRecreatePlanReady, reused.State)
			assert.Equal(t, 9, reused.DurationSec)
			assert.Equal(t, "Reference image 1 stands cleanly. Free of captions.", reused.Prompt)

			dispatched, err := BeginGenerationDispatch(ctx, taskA, scanner, "runner-matrix-1")
			require.NoError(t, err)
			require.True(t, dispatched)
			nativeSubmission := &Task{
				TaskID:      taskA.TaskID,
				UserId:      taskA.UserId,
				Status:      TaskStatusSubmitted,
				PrivateData: TaskPrivateData{UpstreamTaskID: "accepted-recreate-video"},
			}
			require.NoError(t, PersistGenerationSubmission(ctx, nativeSubmission, taskA))
			var submittedA Task
			require.NoError(t, db.First(&submittedA, taskA.ID).Error)
			require.NotNil(t, submittedA.PrivateData.RecreatePreparation, "PersistGenerationSubmission must preserve RecreatePreparation across handoff")
			assert.Equal(t, GenerationRecreatePlanReady, submittedA.PrivateData.RecreatePreparation.State)
			assert.Equal(t, 9, submittedA.PrivateData.RecreatePreparation.DurationSec)
			assert.Equal(t, "Reference image 1 stands cleanly. Free of captions.", submittedA.PrivateData.RecreatePreparation.Prompt)
			assert.JSONEq(t, string(tracesA), string(submittedA.PrivateData.PlannerTraces))

			// 3b. Crash recovery: interrupted running transitions to unknown and blocks Finish.
			taskB := &Task{
				TaskID: GenerateTaskID(),
				UserId: user1.Id,
				Action: constant.TaskActionInfluencerMotion,
				Status: TaskStatusClaimed,
				PrivateData: TaskPrivateData{GenerationQueue: &GenerationQueueRequest{
					Path:       "/pg/video/generations",
					Body:       []byte(`{"model":"seedance-2-5","prompt":""}`),
					ClaimOwner: scanner.TaskID,
				}},
			}
			require.NoError(t, taskB.Insert())

			_, begunB, err := BeginGenerationRecreatePreparation(ctx, taskB, scanner, "runner-matrix-1")
			require.NoError(t, err)
			require.True(t, begunB)

			recoveredB, begunB2, err := BeginGenerationRecreatePreparation(ctx, taskB, scanner, "runner-matrix-1")
			require.NoError(t, err)
			assert.False(t, begunB2)
			require.NotNil(t, recoveredB)
			assert.Equal(t, GenerationRecreatePlanUnknown, recoveredB.State)

			finishAfterUnknown := FinishGenerationRecreatePreparation(ctx, taskB, scanner, "runner-matrix-1", GenerationRecreatePreparation{
				State:       GenerationRecreatePlanReady,
				Path:        GenerationRecreatePathDirect,
				Prompt:      "late prompt",
				DurationSec: 9,
				Details:     []byte(`{"outcome":"ready"}`),
			}, nil)
			require.Error(t, finishAfterUnknown)

			// 3c. Stale runner rejected while task stays running and existing PlannerTraces remain untouched.
			keptTraces := []byte(`[{"outcome":"kept"}]`)
			taskC := &Task{
				TaskID: GenerateTaskID(),
				UserId: user1.Id,
				Action: constant.TaskActionInfluencerMotion,
				Status: TaskStatusClaimed,
				PrivateData: TaskPrivateData{
					PlannerTraces: keptTraces,
					GenerationQueue: &GenerationQueueRequest{
						Path:       "/pg/video/generations",
						Body:       []byte(`{"model":"seedance-2-5","prompt":""}`),
						ClaimOwner: scanner.TaskID,
					},
				},
			}
			require.NoError(t, taskC.Insert())
			_, begunC, err := BeginGenerationRecreatePreparation(ctx, taskC, scanner, "runner-matrix-1")
			require.NoError(t, err)
			require.True(t, begunC)
			staleErr := FinishGenerationRecreatePreparation(ctx, taskC, scanner, "stale-runner", GenerationRecreatePreparation{
				State:   GenerationRecreatePlanFailed,
				Details: []byte(`{"outcome":"failed"}`),
			}, []byte(`[{"outcome":"stale"}]`))
			require.Error(t, staleErr)

			var storedC Task
			require.NoError(t, db.First(&storedC, taskC.ID).Error)
			require.NotNil(t, storedC.PrivateData.RecreatePreparation)
			assert.Equal(t, GenerationRecreatePlanRunning, storedC.PrivateData.RecreatePreparation.State)
			assert.JSONEq(t, string(keptTraces), string(storedC.PrivateData.PlannerTraces))

			// 3d. RejectGenerationDispatch atomically preserves failure PlannerTraces across SQLite/MySQL/Postgres.
			rejectedTraces := []byte(`[{"outcome":"rejected","channel_id":1}]`)
			taskD := &Task{
				TaskID: GenerateTaskID(),
				UserId: user1.Id,
				Action: constant.TaskActionInfluencerMotion,
				Status: TaskStatusClaimed,
				PrivateData: TaskPrivateData{GenerationQueue: &GenerationQueueRequest{
					Path:       "/pg/video/generations",
					Body:       []byte(`{"model":"seedance-2-5","prompt":""}`),
					ClaimOwner: scanner.TaskID,
				}},
			}
			require.NoError(t, taskD.Insert())
			taskD.PrivateData.PlannerTraces = rejectedTraces
			refunded := &Task{PrivateData: TaskPrivateData{BillingSource: "wallet"}}
			require.NoError(t, RejectGenerationDispatch(ctx, taskD, "recreate plan failed", refunded))
			var storedD Task
			require.NoError(t, db.First(&storedD, taskD.ID).Error)
			assert.EqualValues(t, TaskStatusFailure, storedD.Status)
			assert.Equal(t, "recreate plan failed", storedD.FailReason)
			assert.Equal(t, "wallet", storedD.PrivateData.BillingSource)
			assert.JSONEq(t, string(rejectedTraces), string(storedD.PrivateData.PlannerTraces))
		})
	}
	require.True(t, found, "unsupported test database selection %q", selected)
}
