package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

type taskSubmissionTestBilling struct {
	events     *[]string
	settleErr  error
	reserveErr error
	onSettle   func()
	refunds    int
}

func (b *taskSubmissionTestBilling) Settle(int) error {
	*b.events = append(*b.events, "settle")
	if b.onSettle != nil {
		b.onSettle()
	}
	return b.settleErr
}

func (b *taskSubmissionTestBilling) Refund(*gin.Context) {
	*b.events = append(*b.events, "refund")
	b.refunds++
}

func (b *taskSubmissionTestBilling) NeedsRefund() bool        { return b.refunds == 0 }
func (b *taskSubmissionTestBilling) GetPreConsumedQuota() int { return 0 }
func (b *taskSubmissionTestBilling) Reserve(int) error {
	*b.events = append(*b.events, "reserve")
	return b.reserveErr
}

func TestPresentTaskSubmissionUsesNativePresenterAfterPersistence(t *testing.T) {
	plugin, err := pluginruntime.CompilePlugin(`
export const meta = {apiVersion:1,key:"presenter-test",name:"Presenter",version:"1.0.0",author:{name:"Test"},models:["model"],fetchMode:"per_task",routes:[{method:"POST",path:"/vendor/jobs",type:"submit",decode:"decode",render:"created"}]};
export const native = {decode:function(ctx){return {kind:"submit",model:"model",requestBody:ctx.body.value};},created:function(ctx,task){return {data:{task_id:task.task_id},upstream:task.data};}};
export function buildSubmitRequest(){return {}} export function parseSubmitResponse(){return {taskId:"upstream"}} export function buildQueryRequest(){return {}} export function parseTaskResult(){return {status:"SUCCESS"}}
`, pluginruntime.Options{})
	require.NoError(t, err)
	priceData := types.PriceData{}
	priceData.AddOtherRatio("seconds", 5)
	task := &model.Task{TaskID: "task_public", SubmitTime: 123}
	task.SetData(map[string]any{"task_id": "upstream_private"})
	outcome := &taskSubmissionOutcome{
		Result:    &relay.TaskSubmitResult{},
		Task:      task,
		RelayInfo: &relaycommon.RelayInfo{PriceData: priceData},
	}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/vendor/jobs", strings.NewReader(`{"model":"model"}`))
	c.Set(pluginruntime.ContextKeyPinnedRoute, pluginruntime.PinnedRoute{Plugin: plugin, Route: plugin.Meta.Routes[0]})
	c.Set(pluginruntime.ContextKeyRouteRequest, pluginruntime.RouteRequestContext{Path: "/vendor/jobs", Method: http.MethodPost, Body: map[string]any{"kind": "json", "value": map[string]any{"model": "model"}}})

	presentTaskSubmission(c, outcome)

	assert.JSONEq(t, `{
		"data":{"task_id":"task_public"},
		"upstream":{"task_id":"upstream_private"}
	}`, recorder.Body.String())
	assert.JSONEq(t, `{"seconds":5}`, recorder.Header().Get("X-New-Api-Other-Ratios"))
}

func TestPresentTaskSubmissionFallbackUsesPersistedPublicID(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	outcome := &taskSubmissionOutcome{
		Result:    &relay.TaskSubmitResult{},
		Task:      &model.Task{TaskID: "task_persisted", SubmitTime: 456},
		RelayInfo: &relaycommon.RelayInfo{OriginModelName: "video-model"},
	}

	presentTaskSubmission(c, outcome)

	assert.JSONEq(t, `{
		"id":"task_persisted",
		"task_id":"task_persisted",
		"status":"queued",
		"model":"video-model",
		"created_at":456
	}`, recorder.Body.String())
}

func TestPresentTaskSubmissionUsesHostOpenAIVideoCreateReceipt(t *testing.T) {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{
		Protocol:  "openai_video",
		Operation: pluginruntime.HostProtocolOperation{Name: "create", Path: "/v1/videos"},
	})
	task := &model.Task{
		TaskID:     "task_public",
		Status:     model.TaskStatusSubmitted,
		Progress:   "0%",
		CreatedAt:  456,
		Properties: model.Properties{OriginModelName: "video-model"},
	}
	outcome := &taskSubmissionOutcome{Result: &relay.TaskSubmitResult{}, Task: task, RelayInfo: &relaycommon.RelayInfo{}}

	presentTaskSubmission(c, outcome)

	assert.JSONEq(t, `{"id":"task_public","object":"video","model":"video-model","status":"queued","progress":0,"created_at":456}`, recorder.Body.String())
	assert.NotContains(t, recorder.Body.String(), "task_id")
}

func TestExecuteTaskSubmissionRefundsWhenInsertFails(t *testing.T) {
	events := make([]string, 0, 3)
	database := setupTaskSubmissionDatabase(t, false, &events)
	_ = database
	billing := &taskSubmissionTestBilling{events: &events}
	c := taskSubmissionTestContext()
	info := taskSubmissionRelayInfo(billing)

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_private",
			Platform:       constant.TaskPlatform("plugin"),
		}, nil
	})

	assert.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "task_insert_failed", taskErr.Code)
	assert.Equal(t, []string{"reserve", "insert", "refund"}, events)
	assert.Equal(t, 1, billing.refunds)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionSettlementFailureStaysDurableAndWritesNothing(t *testing.T) {
	events := make([]string, 0, 3)
	database := setupTaskSubmissionDatabase(t, true, &events)
	billing := &taskSubmissionTestBilling{events: &events, settleErr: errors.New("settlement failed")}
	c := taskSubmissionTestContext()
	info := taskSubmissionRelayInfo(billing)

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_private",
			Platform:       constant.TaskPlatform("plugin"),
		}, nil
	})

	assert.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "task_billing_settlement_failed", taskErr.Code)
	assert.Equal(t, []string{"reserve", "insert", "settle"}, events)
	assert.Zero(t, billing.refunds)
	var count int64
	require.NoError(t, database.Model(&model.Task{}).Where("task_id = ?", "task_public").Count(&count).Error)
	assert.Equal(t, int64(1), count)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionPersistsPinnedPluginProvenance(t *testing.T) {
	events := make([]string, 0, 3)
	database := setupTaskSubmissionDatabase(t, true, &events)
	previousLogConsumeEnabled := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsumeEnabled })

	c := taskSubmissionTestContext()
	c.Set(common.RequestIdKey, "request-public")
	c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{
		Generation: &pluginruntime.RoutingGeneration{Number: 42},
		Plugin: &pluginruntime.LoadedPlugin{Meta: pluginruntime.Meta{
			Key:        "document-parser",
			Name:       "Document Parser",
			Version:    "1.2.3",
			APIVersion: 1,
			Author: pluginruntime.AuthorMeta{
				Name: "Community Author",
				URL:  "https://plugins.example/author",
			},
		}},
	})
	billing := &taskSubmissionTestBilling{events: &events}
	info := taskSubmissionRelayInfo(billing)

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream-private",
			Platform:       constant.TaskPlatform("document-parser"),
		}, nil
	})

	require.Nil(t, taskErr)
	require.NotNil(t, outcome)
	require.NotNil(t, outcome.Task.PrivateData.Execution)
	require.NotNil(t, outcome.Task.PrivateData.Execution.TaskPlugin)
	assert.Equal(t, "request-public", outcome.Task.PrivateData.Execution.RequestID)
	assert.Equal(t, "/plugin/submit", outcome.Task.PrivateData.Execution.RequestPath)
	assert.Equal(t, "1.2.3", outcome.Task.PrivateData.Execution.TaskPlugin.Version)
	assert.Equal(t, uint64(42), outcome.Task.PrivateData.Execution.TaskPlugin.Generation)
	require.NotNil(t, outcome.Task.PrivateData.Execution.TaskPlugin.Author)
	assert.Equal(t, "Community Author", outcome.Task.PrivateData.Execution.TaskPlugin.Author.Name)
	assert.Equal(t, "https://plugins.example/author", outcome.Task.PrivateData.Execution.TaskPlugin.Author.URL)

	var stored model.Task
	require.NoError(t, database.Where("task_id = ?", "task_public").First(&stored).Error)
	require.NotNil(t, stored.PrivateData.Execution)
	require.NotNil(t, stored.PrivateData.Execution.TaskPlugin)
	assert.Equal(t, "document-parser", stored.PrivateData.Execution.TaskPlugin.Key)
	require.NotNil(t, stored.PrivateData.Execution.TaskPlugin.Author)
	assert.Equal(t, "Community Author", stored.PrivateData.Execution.TaskPlugin.Author.Name)
	assert.Equal(t, "upstream-private", stored.PrivateData.UpstreamTaskID)
}

// A submit route declaring retainResult: false persists the task row for
// billing but never writes the upstream snapshot for an immediate terminal
// result, while the in-memory task still carries it for the presenter. An
// asynchronous result on the same route is retained because polling and
// retrieval depend on it.
func TestExecuteTaskSubmissionHonorsRouteRetainResult(t *testing.T) {
	retainFalse := false
	for _, tc := range []struct {
		name          string
		immediate     *relaycommon.TaskInfo
		wantDiscarded bool
	}{
		{"immediate success is discarded", &relaycommon.TaskInfo{Status: model.TaskStatusSuccess, Progress: "100%"}, true},
		{"immediate failure is discarded", &relaycommon.TaskInfo{Status: model.TaskStatusFailure, Reason: "rejected"}, true},
		{"asynchronous result is retained", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := make([]string, 0, 3)
			database, _ := openTaskDialectDatabase(t, &model.Task{}, &model.User{}, &model.Channel{})
			previousDB := model.DB
			model.DB = database
			t.Cleanup(func() { model.DB = previousDB })
			previousLogConsumeEnabled := common.LogConsumeEnabled
			common.LogConsumeEnabled = false
			t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsumeEnabled })

			c := taskSubmissionTestContext()
			c.Set(pluginruntime.ContextKeyPinnedRoute, pluginruntime.PinnedRoute{
				Plugin: &pluginruntime.LoadedPlugin{Meta: pluginruntime.Meta{Key: "sync-images"}},
				Route:  pluginruntime.Route{Method: http.MethodPost, Path: "/sync/images", Type: pluginruntime.RouteTypeSubmit, RetainResult: &retainFalse},
			})
			info := taskSubmissionRelayInfo(&taskSubmissionTestBilling{events: &events})
			upstream := []byte(`{"data":[{"url":"https://cdn.example/a.png"}]}`)

			outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
				return &relay.TaskSubmitResult{
					UpstreamTaskID: "task_public",
					Platform:       constant.TaskPlatform("sync-images"),
					TaskData:       upstream,
					Immediate:      tc.immediate,
				}, nil
			})
			require.Nil(t, taskErr)
			require.NotNil(t, outcome)
			assert.JSONEq(t, string(upstream), string(outcome.Task.Data), "presenter keeps the in-memory snapshot")
			assert.Equal(t, tc.wantDiscarded, outcome.Task.PrivateData.ResultDiscarded)
			assert.Equal(t, !tc.wantDiscarded, outcome.Task.ResultRetrievable())

			var stored model.Task
			require.NoError(t, database.Where("task_id = ?", "task_public").First(&stored).Error)
			assert.Equal(t, tc.wantDiscarded, stored.PrivateData.ResultDiscarded)
			var nullCount int64
			require.NoError(t, database.Model(&model.Task{}).Where("task_id = ? AND data IS NULL", "task_public").Count(&nullCount).Error)
			if tc.wantDiscarded {
				assert.Equal(t, int64(1), nullCount, "snapshot column must stay NULL")
				artifacts, err := projectTaskArtifacts(&stored)
				require.NoError(t, err)
				assert.Empty(t, artifacts)
			} else {
				assert.Equal(t, int64(0), nullCount)
				assert.JSONEq(t, string(upstream), string(stored.Data))
			}
			listed := model.TaskGetAllUserTask(1, 0, 10, model.SyncTaskQueryParams{})
			require.Len(t, listed, 1)
			assert.Empty(t, listed[0].Data, "task lists never select the snapshot column")
		})
	}
}

func TestExecuteTaskSubmissionRefundsCancellationBeforeDurableBarrier(t *testing.T) {
	events := make([]string, 0, 2)
	setupTaskSubmissionDatabase(t, true, &events)
	billing := &taskSubmissionTestBilling{events: &events}
	c := taskSubmissionTestContext()
	requestContext, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(requestContext)
	info := taskSubmissionRelayInfo(billing)

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		cancel()
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_private",
			Platform:       constant.TaskPlatform("plugin"),
		}, nil
	})

	assert.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "request_cancelled", taskErr.Code)
	assert.Equal(t, []string{"refund"}, events)
	assert.Equal(t, 1, billing.refunds)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionDisconnectBeforeUpstreamAcceptanceSkipsSubmitAndRefunds(t *testing.T) {
	events := make([]string, 0, 1)
	setupTaskSubmissionDatabase(t, true, &events)
	billing := &taskSubmissionTestBilling{events: &events}
	c := taskSubmissionTestContext()
	requestContext, cancel := context.WithCancel(c.Request.Context())
	cancel()
	c.Request = c.Request.WithContext(requestContext)
	info := taskSubmissionRelayInfo(billing)
	submitted := false

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		submitted = true
		return nil, nil
	})

	assert.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "request_cancelled", taskErr.Code)
	assert.False(t, submitted)
	assert.Equal(t, []string{"refund"}, events)
	assert.Equal(t, 1, billing.refunds)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionCallerCancellationDuringSubmitRefundsBeforeDurableBarrier(t *testing.T) {
	events := make([]string, 0, 1)
	setupTaskSubmissionDatabase(t, true, &events)
	billing := &taskSubmissionTestBilling{events: &events}
	c := taskSubmissionTestContext()
	requestContext, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(requestContext)
	info := taskSubmissionRelayInfo(billing)
	submitStarted := make(chan struct{})
	done := make(chan struct{})
	var outcome *taskSubmissionOutcome
	var taskErr *dto.TaskError

	go func() {
		defer close(done)
		outcome, taskErr = executeTaskSubmissionWith(c, info, func(c *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
			close(submitStarted)
			<-c.Request.Context().Done()
			return nil, service.TaskErrorWrapperLocal(c.Request.Context().Err(), "do_request_failed", http.StatusInternalServerError)
		})
	}()
	select {
	case <-submitStarted:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "submission did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "submission did not stop after disconnect")
	}

	assert.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, "request_cancelled", taskErr.Code)
	assert.Equal(t, []string{"refund"}, events)
	assert.Equal(t, 1, billing.refunds)
	assert.False(t, c.Writer.Written())
}

func TestExecuteTaskSubmissionDisconnectAfterDurableInsertDoesNotRefund(t *testing.T) {
	events := make([]string, 0, 3)
	database := setupTaskSubmissionDatabase(t, true, &events)
	previousLogConsumeEnabled := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	t.Cleanup(func() { common.LogConsumeEnabled = previousLogConsumeEnabled })
	c := taskSubmissionTestContext()
	requestContext, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(requestContext)
	billing := &taskSubmissionTestBilling{
		events:   &events,
		onSettle: cancel,
	}
	info := taskSubmissionRelayInfo(billing)

	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		return &relay.TaskSubmitResult{
			UpstreamTaskID: "upstream_private",
			Platform:       constant.TaskPlatform("plugin"),
		}, nil
	})

	require.Nil(t, taskErr)
	require.NotNil(t, outcome)
	assert.Equal(t, "task_public", outcome.Task.TaskID)
	assert.Equal(t, []string{"reserve", "insert", "settle"}, events)
	assert.Zero(t, billing.refunds)
	var count int64
	require.NoError(t, database.Model(&model.Task{}).Where("task_id = ?", "task_public").Count(&count).Error)
	assert.Equal(t, int64(1), count)
	assert.False(t, c.Writer.Written())
}

// setupTaskSubmissionDatabase opens the dialect selected by
// TEST_TASK_DB_DIALECT (SQLite in memory by default) and records every task
// INSERT in events so tests can assert the reserve → insert → settle order.
// Without migrate the task table does not exist and inserts fail.
func setupTaskSubmissionDatabase(t *testing.T, migrate bool, events *[]string) *gorm.DB {
	t.Helper()
	previousDB := model.DB
	var models []any
	if migrate {
		models = append(models, &model.Task{})
	}
	database, _ := openTaskDialectDatabase(t, models...)
	require.NoError(t, database.Callback().Create().Before("gorm:create").Register("test:task-submit-order", func(*gorm.DB) {
		*events = append(*events, "insert")
	}))
	model.DB = database
	t.Cleanup(func() { model.DB = previousDB })
	return database
}

func taskSubmissionTestContext() *gin.Context {
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/plugin/submit", strings.NewReader(`{}`))
	return c
}

func taskSubmissionRelayInfo(billing relaycommon.BillingSettler) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		UserId:          1,
		UsingGroup:      "default",
		OriginModelName: "plugin-model",
		Billing:         billing,
		TaskRelayInfo: &relaycommon.TaskRelayInfo{
			PublicTaskID:  "task_public",
			LockedChannel: &model.Channel{Id: 1, Type: constant.ChannelTypeTaskPlugin, Name: "plugin"},
		},
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1, ChannelType: constant.ChannelTypeTaskPlugin},
	}
}

// Uses the real submit adaptor, expression evaluator, BillingSession, task row
// and consume log. Set TEST_TASK_DB_DIALECT plus TEST_MYSQL_DSN or
// TEST_POSTGRES_DSN to exercise the same contract on an external test database.
// Unique table prefixes keep the fixture isolated from all existing tables.
// openTaskDialectDatabase opens the engine selected by TEST_TASK_DB_DIALECT
// (default SQLite in memory; MySQL and PostgreSQL through TEST_MYSQL_DSN and
// TEST_POSTGRES_DSN) with a unique table prefix, migrates the given models and
// drops them on cleanup. It logs the engine version so database verification
// runs leave a record.
func openTaskDialectDatabase(t *testing.T, models ...any) (*gorm.DB, common.DatabaseType) {
	t.Helper()
	dialect := common.DatabaseType(os.Getenv("TEST_TASK_DB_DIALECT"))
	var driver gorm.Dialector
	switch dialect {
	case "", common.DatabaseTypeSQLite:
		dialect = common.DatabaseTypeSQLite
		driver = sqlite.Open(":memory:")
	case common.DatabaseTypeMySQL:
		require.NotEmpty(t, os.Getenv("TEST_MYSQL_DSN"))
		driver = mysql.Open(os.Getenv("TEST_MYSQL_DSN"))
	case common.DatabaseTypePostgreSQL:
		require.NotEmpty(t, os.Getenv("TEST_POSTGRES_DSN"))
		driver = postgres.New(postgres.Config{DSN: os.Getenv("TEST_POSTGRES_DSN"), PreferSimpleProtocol: true})
	default:
		t.Fatalf("unsupported test dialect %q", dialect)
	}
	db, err := gorm.Open(driver, &gorm.Config{NamingStrategy: schema.NamingStrategy{TablePrefix: fmt.Sprintf("tsubmit_%d_", time.Now().UnixNano())}})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(models...))
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(models...)) })
	var version string
	if dialect == common.DatabaseTypeSQLite {
		require.NoError(t, db.Raw("SELECT sqlite_version()").Scan(&version).Error)
	} else {
		require.NoError(t, db.Raw("SELECT version()").Scan(&version).Error)
	}
	t.Logf("database: %s %s", dialect, version)
	return db, dialect
}

func TestImmediateTaskSettlementDatabase(t *testing.T) {
	db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.Channel{}, &model.Task{}, &model.Log{})
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldMemory, oldBatch, oldConsume, oldExport := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.DataExportEnabled
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(dialect, dialect)
	common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.DataExportEnabled = false, false, false, true, false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.DataExportEnabled = oldRedis, oldMemory, oldBatch, oldConsume, oldExport
	})

	const expression = `u("units") == 7 ? tier("missing", u("missing") * 1.0) : u("units") == 8 ? tier("invalid", -1.0) : u("units") > 3 ? tier("bulk", u("units") * 0.01) : tier("small", u("units") * 0.01)`
	withTieredBillingConfig(t, map[string]string{"document-model": "tiered_expr"}, map[string]string{"document-model": expression})
	const source = `
export const meta={apiVersion:1,key:"generic-settlement",name:"Generic settlement",version:"1.0.0",author:{name:"Test"},models:["document-model"],fetchMode:"per_task",usageSchema:{units:{type:"number",unit:"count"}}};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/compile",body:ctx.requestBody};}
export function parseSubmitResponse(ctx,resp){return {taskId:"vendor-job",taskData:resp.body,immediate:{status:resp.body.status,reason:"provider rejected job"}};}
export function extractUsage(){return {units:4};}
export function extractUsageOnComplete(ctx,result,body){return body.usage;}
export function parseTaskResult(){throw new Error("completed submissions must not poll");}
export function buildQueryRequest(){throw new Error("completed submissions must not poll");}
`
	plugin, err := pluginruntime.CompilePlugin(source, pluginruntime.Options{})
	require.NoError(t, err)
	for index, tc := range []struct {
		name, status string
		actual       any
		count        float64
	}{
		{"partial", "SUCCESS", 2, 2}, {"zero", "SUCCESS", 0, 0}, {"larger", "SUCCESS", 6, 6},
		{"invalid usage", "SUCCESS", -1, 4}, {"expression failure", "SUCCESS", 7, 4}, {"negative result", "SUCCESS", 8, 4}, {"missing usage", "SUCCESS", nil, 4}, {"failed", "FAILURE", 9, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				body := map[string]any{"status": tc.status}
				if tc.actual != nil {
					body["usage"] = map[string]any{"units": tc.actual}
				}
				encoded, err := common.Marshal(body)
				if err != nil {
					panic(err)
				}
				_, _ = w.Write(encoded)
			}))
			defer server.Close()
			initial := int(20 * common.QuotaPerUnit)
			user := model.User{Username: fmt.Sprintf("task_user_%d", index), AffCode: fmt.Sprintf("task_aff_%d", index), Quota: initial}
			require.NoError(t, db.Create(&user).Error)
			ch := model.Channel{Name: "test provider", Type: constant.ChannelTypeTaskPlugin}
			require.NoError(t, db.Create(&ch).Error)
			c := taskSubmissionTestContext()
			c.Set("group", "default")
			c.Set("username", user.Username)
			c.Set("task_request", map[string]any{"model": "document-model"})
			c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Plugin: plugin})
			common.SetContextKey(c, constant.ContextKeyOriginalModel, "document-model")
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
			common.SetContextKey(c, constant.ContextKeyChannelId, ch.Id)
			common.SetContextKey(c, constant.ContextKeyChannelType, ch.Type)
			info := taskSubmissionRelayInfo(nil)
			info.UserId = user.Id
			info.OriginModelName = "document-model"
			info.UserGroup = "default"
			info.UsingGroup = "default"
			info.IsPlayground = true
			info.UserSetting.BillingPreference = "wallet_only"
			info.PublicTaskID = model.GenerateTaskID()
			info.LockedChannel = &ch
			outcome, taskErr := executeTaskSubmission(c, info)
			require.Nil(t, taskErr)
			require.NotNil(t, outcome)
			want := common.QuotaRound(tc.count * 0.01 * common.QuotaPerUnit)
			assert.Equal(t, want, outcome.Result.Quota)
			assert.Equal(t, want, info.PriceData.Quota)
			var stored model.Task
			require.NoError(t, db.Where("task_id = ?", info.PublicTaskID).First(&stored).Error)
			assert.Equal(t, want, stored.Quota)
			assert.Equal(t, model.TaskStatus(tc.status), stored.Status)
			assert.Positive(t, stored.FinishTime)
			assert.Equal(t, float64(4), info.TieredBillingSnapshot.EstimatedQuotaBeforeGroup/(0.01*common.QuotaPerUnit))
			if tc.status == "SUCCESS" {
				assert.Equal(t, tc.count, stored.PrivateData.BillingContext.TieredSnapshot.UsageFacts["units"])
			}
			var updated model.User
			require.NoError(t, db.First(&updated, user.Id).Error)
			assert.Equal(t, initial-want, updated.Quota)
			assert.Equal(t, want, updated.UsedQuota)
			var logs []model.Log
			require.NoError(t, db.Where("user_id = ?", user.Id).Find(&logs).Error)
			require.Len(t, logs, 1)
			assert.Equal(t, want, logs[0].Quota)
			var other map[string]any
			require.NoError(t, common.UnmarshalJsonStr(logs[0].Other, &other))
			if tc.status == "SUCCESS" {
				assert.Equal(t, tc.count, other["usage_facts"].(map[string]any)["units"])
			}
			assert.False(t, c.Writer.Written(), "presentation must follow persistence and settlement")
			require.NoError(t, info.Billing.Settle(want))
			info.Billing.Refund(c)
			require.NoError(t, db.First(&updated, user.Id).Error)
			assert.Equal(t, initial-want, updated.Quota, "terminal settlement is idempotent")
		})
	}
}

func TestAcceptedSubmitStreamNeverRetries(t *testing.T) {
	c := taskSubmissionTestContext()
	assert.Equal(t, service.PolicyDecision{Action: "stop", Reason: "task_accepted", Source: "system"}, decideTaskRetry(c, &dto.TaskError{StatusCode: 502, LocalError: true, NoRetry: true}, 3))
}

func TestExecuteTaskSubmissionSameChannelBackoffAndTimeoutHandling(t *testing.T) {
	setupRetryState := func(t *testing.T, retries int) *[]time.Duration {
		t.Helper()
		oldRetries := common.RetryTimes
		oldErrorLog := constant.ErrorLogEnabled
		oldLogConsume := common.LogConsumeEnabled
		oldWait := taskSameChannelRetryWait
		common.RetryTimes = retries
		constant.ErrorLogEnabled = false
		common.LogConsumeEnabled = false
		var waits []time.Duration
		taskSameChannelRetryWait = func(ctx context.Context, delay time.Duration) error {
			waits = append(waits, delay)
			return ctx.Err()
		}
		t.Cleanup(func() {
			common.RetryTimes = oldRetries
			constant.ErrorLogEnabled = oldErrorLog
			common.LogConsumeEnabled = oldLogConsume
			taskSameChannelRetryWait = oldWait
		})
		return &waits
	}

	t.Run("same-channel 502 backs off and recovers", func(t *testing.T) {
		events := make([]string, 0, 4)
		setupTaskSubmissionDatabase(t, true, &events)
		waits := setupRetryState(t, 3)
		billing := &taskSubmissionTestBilling{events: &events}
		c := taskSubmissionTestContext()
		info := taskSubmissionRelayInfo(billing)
		attempts := 0

		outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
			attempts++
			if attempts <= 2 {
				return nil, service.TaskErrorWrapper(errors.New("upstream gateway error (HTTP 502 Bad Gateway)"), "fail_to_fetch_task", http.StatusBadGateway)
			}
			return &relay.TaskSubmitResult{
				UpstreamTaskID: "upstream_recovered",
				Platform:       constant.TaskPlatform("plugin"),
			}, nil
		})

		require.Nil(t, taskErr)
		require.NotNil(t, outcome)
		assert.Equal(t, 3, attempts)
		assert.Equal(t, []time.Duration{300 * time.Millisecond, 600 * time.Millisecond}, *waits)
		assert.Equal(t, []string{"reserve", "insert", "settle"}, events)
		assert.Zero(t, billing.refunds)
	})

	t.Run("same-channel 502 exhaustion refunds quota and persists zero tasks", func(t *testing.T) {
		events := make([]string, 0, 2)
		db := setupTaskSubmissionDatabase(t, true, &events)
		waits := setupRetryState(t, 2)
		billing := &taskSubmissionTestBilling{events: &events}
		c := taskSubmissionTestContext()
		info := taskSubmissionRelayInfo(billing)
		attempts := 0

		outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
			attempts++
			return nil, service.TaskErrorWrapper(errors.New("upstream gateway error (HTTP 502 Bad Gateway)"), "fail_to_fetch_task", http.StatusBadGateway)
		})

		assert.Nil(t, outcome)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusBadGateway, taskErr.StatusCode)
		assert.Equal(t, 3, attempts)
		assert.Equal(t, []time.Duration{300 * time.Millisecond, 600 * time.Millisecond}, *waits)
		assert.Equal(t, []string{"refund"}, events)
		assert.Equal(t, 1, billing.refunds)
		var count int64
		require.NoError(t, db.Model(&model.Task{}).Count(&count).Error)
		assert.Zero(t, count)
	})

	t.Run("context cancellation during backoff stops immediately and refunds", func(t *testing.T) {
		events := make([]string, 0, 2)
		setupTaskSubmissionDatabase(t, true, &events)
		waits := setupRetryState(t, 3)
		billing := &taskSubmissionTestBilling{events: &events}
		c := taskSubmissionTestContext()
		ctx, cancel := context.WithCancel(c.Request.Context())
		c.Request = c.Request.WithContext(ctx)
		taskSameChannelRetryWait = func(ctx context.Context, delay time.Duration) error {
			*waits = append(*waits, delay)
			cancel()
			return ctx.Err()
		}
		info := taskSubmissionRelayInfo(billing)
		attempts := 0

		outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
			attempts++
			return nil, service.TaskErrorWrapper(errors.New("upstream gateway error (HTTP 502 Bad Gateway)"), "fail_to_fetch_task", http.StatusBadGateway)
		})

		assert.Nil(t, outcome)
		require.NotNil(t, taskErr)
		assert.Equal(t, "request_cancelled", taskErr.Code)
		assert.Equal(t, http.StatusRequestTimeout, taskErr.StatusCode)
		assert.Equal(t, 1, attempts)
		assert.Equal(t, []time.Duration{300 * time.Millisecond}, *waits)
		assert.Equal(t, []string{"refund"}, events)
		assert.Equal(t, 1, billing.refunds)
	})

	t.Run("cross-channel failover skips backoff", func(t *testing.T) {
		require.NoError(t, i18n.Init())
		events := make([]string, 0, 4)
		db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.Channel{}, &model.Ability{}, &model.Task{}, &model.Log{})
		oldDB, oldLogDB := model.DB, model.LOG_DB
		oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
		oldMemory, oldRedis := common.MemoryCacheEnabled, common.RedisEnabled
		model.DB, model.LOG_DB = db, db
		common.SetDatabaseTypes(dialect, dialect)
		t.Setenv("LOG_SQL_DSN", "")
		oldMaster := common.IsMasterNode
		common.IsMasterNode = false
		require.NoError(t, model.InitLogDB())
		common.IsMasterNode = oldMaster
		common.MemoryCacheEnabled, common.RedisEnabled = false, false
		t.Cleanup(func() {
			model.DB, model.LOG_DB = oldDB, oldLogDB
			common.SetDatabaseTypes(oldMain, oldLog)
			common.MemoryCacheEnabled, common.RedisEnabled = oldMemory, oldRedis
		})
		waits := setupRetryState(t, 1)

		primary := model.Channel{Id: 101, Name: "primary", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Key: "key-1", Group: "default", Models: "plugin-model", Priority: common.GetPointer(int64(20)), AutoBan: common.GetPointer(0)}
		backup := model.Channel{Id: 102, Name: "backup", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Key: "key-2", Group: "default", Models: "plugin-model", Priority: common.GetPointer(int64(10)), AutoBan: common.GetPointer(0)}
		require.NoError(t, db.Create(&primary).Error)
		require.NoError(t, db.Create(&backup).Error)
		for _, ch := range []model.Channel{primary, backup} {
			require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "plugin-model", ChannelId: ch.Id, Enabled: true, Priority: ch.Priority}).Error)
		}

		c := taskSubmissionTestContext()
		require.Nil(t, middleware.SetupContextForSelectedChannel(c, &primary, "plugin-model"))
		billing := &taskSubmissionTestBilling{events: &events}
		info := &relaycommon.RelayInfo{
			UserId:          1,
			UserGroup:       "default",
			UsingGroup:      "default",
			TokenGroup:      "default",
			OriginModelName: "plugin-model",
			Billing:         billing,
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_failover"},
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: primary.Id, ChannelType: primary.Type},
		}
		var triedChannels []int
		outcome, taskErr := executeTaskSubmissionWith(c, info, func(ctx *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
			chID := common.GetContextKeyInt(ctx, constant.ContextKeyChannelId)
			triedChannels = append(triedChannels, chID)
			if chID == primary.Id {
				return nil, service.TaskErrorWrapper(errors.New("upstream gateway error (HTTP 502 Bad Gateway)"), "fail_to_fetch_task", http.StatusBadGateway)
			}
			return &relay.TaskSubmitResult{
				UpstreamTaskID: "upstream_backup",
				Platform:       constant.TaskPlatform("plugin"),
			}, nil
		})

		require.Nil(t, taskErr)
		require.NotNil(t, outcome)
		assert.Equal(t, []int{101, 102}, triedChannels)
		assert.Empty(t, *waits)
		assert.Zero(t, billing.refunds)
	})

	t.Run("upstream 504 timeout stops immediately without retry", func(t *testing.T) {
		events := make([]string, 0, 2)
		setupTaskSubmissionDatabase(t, true, &events)
		waits := setupRetryState(t, 3)
		billing := &taskSubmissionTestBilling{events: &events}
		c := taskSubmissionTestContext()
		info := taskSubmissionRelayInfo(billing)
		attempts := 0

		outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
			attempts++
			return nil, service.TaskErrorWrapper(errors.New("upstream error: do request failed"), "do_request_failed", http.StatusGatewayTimeout)
		})

		assert.Nil(t, outcome)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusGatewayTimeout, taskErr.StatusCode)
		assert.Equal(t, 1, attempts)
		assert.Empty(t, *waits)
		assert.Equal(t, []string{"refund"}, events)
		assert.Equal(t, 1, billing.refunds)
		policyEvents := service.RequestPolicy(c).Events()
		require.NotEmpty(t, policyEvents)
		assert.Equal(t, service.PolicyDecision{Action: "stop", Reason: "system_retry_exclusion", Source: "system"}, policyEvents[len(policyEvents)-1].Decision)
	})

	t.Run("auto cross-group retry backs off same channel and resets on group switch", func(t *testing.T) {
		require.NoError(t, i18n.Init())
		events := make([]string, 0, 4)
		db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.Channel{}, &model.Ability{}, &model.Task{}, &model.Log{})
		oldDB, oldLogDB := model.DB, model.LOG_DB
		oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
		oldMemory, oldRedis := common.MemoryCacheEnabled, common.RedisEnabled
		oldGroups, oldUsable := ratio_setting.GroupRatio2JSONString(), setting.UserUsableGroups2JSONString()
		model.DB, model.LOG_DB = db, db
		common.SetDatabaseTypes(dialect, dialect)
		t.Setenv("LOG_SQL_DSN", "")
		oldMaster := common.IsMasterNode
		common.IsMasterNode = false
		require.NoError(t, model.InitLogDB())
		common.IsMasterNode = oldMaster
		common.MemoryCacheEnabled, common.RedisEnabled = false, false
		require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1,"group-a":1,"group-b":1}`))
		require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(`{"default":"Default","group-a":"Group A","group-b":"Group B"}`))
		t.Cleanup(func() {
			model.DB, model.LOG_DB = oldDB, oldLogDB
			common.SetDatabaseTypes(oldMain, oldLog)
			common.MemoryCacheEnabled, common.RedisEnabled = oldMemory, oldRedis
			require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(oldGroups))
			require.NoError(t, setting.UpdateUserUsableGroupsByJSONString(oldUsable))
		})
		waits := setupRetryState(t, 1)

		chA := model.Channel{Id: 201, Name: "group-a-primary", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Key: "key-a", Group: "group-a", Models: "plugin-model", Priority: common.GetPointer(int64(20)), AutoBan: common.GetPointer(0)}
		chB := model.Channel{Id: 202, Name: "group-b-backup", Type: constant.ChannelTypeTaskPlugin, Status: common.ChannelStatusEnabled, Key: "key-b", Group: "group-b", Models: "plugin-model", Priority: common.GetPointer(int64(10)), AutoBan: common.GetPointer(0)}
		require.NoError(t, db.Create(&chA).Error)
		require.NoError(t, db.Create(&chB).Error)
		require.NoError(t, db.Create(&model.Ability{Group: "group-a", Model: "plugin-model", ChannelId: chA.Id, Enabled: true, Priority: chA.Priority}).Error)
		require.NoError(t, db.Create(&model.Ability{Group: "group-b", Model: "plugin-model", ChannelId: chB.Id, Enabled: true, Priority: chB.Priority}).Error)

		c := taskSubmissionTestContext()
		common.SetContextKey(c, constant.ContextKeyTokenAutoGroups, []string{"group-a", "group-b"})
		common.SetContextKey(c, constant.ContextKeyTokenCrossGroupRetry, true)
		common.SetContextKey(c, constant.ContextKeyAutoGroupIndex, 0)
		common.SetContextKey(c, constant.ContextKeyAutoGroup, "group-a")
		require.Nil(t, middleware.SetupContextForSelectedChannel(c, &chA, "plugin-model"))
		billing := &taskSubmissionTestBilling{events: &events}
		info := &relaycommon.RelayInfo{
			UserId:          1,
			UserGroup:       "default",
			UsingGroup:      "group-a",
			TokenGroup:      "auto",
			OriginModelName: "plugin-model",
			Billing:         billing,
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_auto_cross_group"},
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: chA.Id, ChannelType: chA.Type},
		}

		var triedChannels []int
		attempts := 0
		outcome, taskErr := executeTaskSubmissionWith(c, info, func(ctx *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
			attempts++
			chID := common.GetContextKeyInt(ctx, constant.ContextKeyChannelId)
			triedChannels = append(triedChannels, chID)
			if attempts <= 3 {
				return nil, service.TaskErrorWrapper(errors.New("upstream gateway error (HTTP 502 Bad Gateway)"), "fail_to_fetch_task", http.StatusBadGateway)
			}
			return &relay.TaskSubmitResult{
				UpstreamTaskID: "upstream_group_b",
				Platform:       constant.TaskPlatform("plugin"),
			}, nil
		})

		require.Nil(t, taskErr)
		require.NotNil(t, outcome)
		assert.Equal(t, []int{201, 201, 202, 202}, triedChannels)
		assert.Equal(t, []time.Duration{300 * time.Millisecond, 300 * time.Millisecond}, *waits, "same-channel retries back off even when auto-group resets Retry, and group switch resets the backoff counter")
		assert.Zero(t, billing.refunds)
	})

	t.Run("non-5xx key rotation on same channel skips backoff", func(t *testing.T) {
		require.NoError(t, i18n.Init())
		events := make([]string, 0, 4)
		db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.Channel{}, &model.Ability{}, &model.Task{}, &model.Log{})
		oldDB, oldLogDB := model.DB, model.LOG_DB
		oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
		oldMemory, oldRedis := common.MemoryCacheEnabled, common.RedisEnabled
		model.DB, model.LOG_DB = db, db
		common.SetDatabaseTypes(dialect, dialect)
		t.Setenv("LOG_SQL_DSN", "")
		oldMaster := common.IsMasterNode
		common.IsMasterNode = false
		require.NoError(t, model.InitLogDB())
		common.IsMasterNode = oldMaster
		common.MemoryCacheEnabled, common.RedisEnabled = false, false
		t.Cleanup(func() {
			model.DB, model.LOG_DB = oldDB, oldLogDB
			common.SetDatabaseTypes(oldMain, oldLog)
			common.MemoryCacheEnabled, common.RedisEnabled = oldMemory, oldRedis
		})
		waits := setupRetryState(t, 1)

		multiCh := model.Channel{
			Id:      301,
			Name:    "multi-key-polling",
			Type:    constant.ChannelTypeTaskPlugin,
			Status:  common.ChannelStatusEnabled,
			Key:     "key-a\nkey-b",
			Group:   "default",
			Models:  "plugin-model",
			AutoBan: common.GetPointer(0),
			ChannelInfo: model.ChannelInfo{
				IsMultiKey:   true,
				MultiKeyMode: constant.MultiKeyModePolling,
			},
		}
		require.NoError(t, db.Create(&multiCh).Error)
		require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "plugin-model", ChannelId: multiCh.Id, Enabled: true}).Error)

		c := taskSubmissionTestContext()
		require.Nil(t, middleware.SetupContextForSelectedChannel(c, &multiCh, "plugin-model"))
		billing := &taskSubmissionTestBilling{events: &events}
		info := &relaycommon.RelayInfo{
			UserId:          1,
			UserGroup:       "default",
			UsingGroup:      "default",
			TokenGroup:      "default",
			OriginModelName: "plugin-model",
			Billing:         billing,
			TaskRelayInfo: &relaycommon.TaskRelayInfo{
				PublicTaskID:  "task_multikey",
				LockedChannel: &multiCh,
			},
			ChannelMeta: &relaycommon.ChannelMeta{ChannelId: multiCh.Id, ChannelType: multiCh.Type},
		}

		var usedKeys []string
		outcome, taskErr := executeTaskSubmissionWith(c, info, func(ctx *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
			key := common.GetContextKeyString(ctx, constant.ContextKeyChannelKey)
			usedKeys = append(usedKeys, key)
			if len(usedKeys) == 1 {
				return nil, service.TaskErrorWrapper(errors.New("rate limited"), "too_many_requests", http.StatusTooManyRequests)
			}
			return &relay.TaskSubmitResult{
				UpstreamTaskID: "upstream_key_b",
				Platform:       constant.TaskPlatform("plugin"),
			}, nil
		})

		require.Nil(t, taskErr)
		require.NotNil(t, outcome)
		assert.Equal(t, []string{"key-a", "key-b"}, usedKeys)
		assert.Empty(t, *waits)
		assert.Zero(t, billing.refunds)
	})

	t.Run("waitTaskSameChannelRetry exits immediately on canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := waitTaskSameChannelRetry(ctx, time.Second)
		require.ErrorIs(t, err, context.Canceled)
	})
}

// Local task rejections carry a message but no cause; the response and the
// decision record must still be produced.
func TestRespondTaskSubmissionErrorWithoutCause(t *testing.T) {
	previousErrorLog := constant.ErrorLogEnabled
	constant.ErrorLogEnabled = false
	t.Cleanup(func() { constant.ErrorLogEnabled = previousErrorLog })
	c := taskSubmissionTestContext()
	taskErr := &dto.TaskError{Code: "get_channel_failed", Message: "no channel", StatusCode: http.StatusServiceUnavailable, LocalError: true}
	require.NotPanics(t, func() { respondTaskSubmissionError(c, taskErr) })
	assert.Equal(t, http.StatusServiceUnavailable, c.Writer.Status())
	events := service.RequestPolicy(c).Events()
	require.Len(t, events, 1)
	assert.Equal(t, service.PolicyDecision{Action: "stop", Reason: "request_failed", Source: "system"}, events[0].Decision)
	assert.Equal(t, http.StatusServiceUnavailable, events[0].Status)
	assert.Equal(t, service.PolicyDecision{Action: "stop", Reason: "local_rejection", Source: "system"}, decideTaskRetry(c, &dto.TaskError{StatusCode: http.StatusForbidden, LocalError: true, Message: "billing"}, 2), "local errors stop once the status rules do not force a retry")
}

func TestExecuteTaskSubmissionRefundsWhenFinalReserveFails(t *testing.T) {
	events := []string{}
	setupTaskSubmissionDatabase(t, true, &events)
	billing := &taskSubmissionTestBilling{events: &events, reserveErr: errors.New("insufficient funds")}
	c := taskSubmissionTestContext()
	info := taskSubmissionRelayInfo(billing)
	outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
		return &relay.TaskSubmitResult{Platform: "plugin", Quota: 600, Immediate: &relaycommon.TaskInfo{Status: "SUCCESS"}}, nil
	})
	require.Nil(t, outcome)
	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusForbidden, taskErr.StatusCode)
	assert.Equal(t, []string{"reserve", "refund"}, events)
	assert.Equal(t, 1, billing.refunds)
	assert.False(t, c.Writer.Written())
}

func TestPresentTaskSubmissionSkipsWhenAlreadyWritten(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	// 模拟已由前置拦截器写入过响应
	c.Writer.WriteHeader(http.StatusOK)
	_, _ = c.Writer.Write([]byte(`{"already":"written"}`))

	task := &model.Task{TaskID: "task_test_123"}
	outcome := &taskSubmissionOutcome{
		Result:    &relay.TaskSubmitResult{},
		Task:      task,
		RelayInfo: &relaycommon.RelayInfo{},
	}

	presentTaskSubmission(c, outcome)
	// 验证未发生二次写入粘连
	assert.Equal(t, `{"already":"written"}`, w.Body.String())
}

func TestPresentTaskSubmissionWithClientResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	syncImageResp := `{"created":123,"data":[{"url":"https://omnimux.ai/v1/images/task_123/content"}]}`
	task := &model.Task{TaskID: "task_123"}
	outcome := &taskSubmissionOutcome{
		Result: &relay.TaskSubmitResult{
			ClientResponse: []byte(syncImageResp),
		},
		Task:      task,
		RelayInfo: &relaycommon.RelayInfo{},
	}

	presentTaskSubmission(c, outcome)
	assert.Equal(t, http.StatusOK, w.Code)
	// 严格断言：输出且仅输出同步图片 JSON，决不追加任何排队 JSON
	assert.Equal(t, syncImageResp, w.Body.String())
	assert.NotContains(t, w.Body.String(), `"status":"queued"`)
}

func TestPresentTaskSubmissionInjectsTaskIDForPlaygroundPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/pg/images/generations", nil)

	syncImageResp := `{"created":123,"data":[{"url":"https://omnimux.ai/v1/images/task_123/content"}]}`
	task := &model.Task{TaskID: "task_123"}
	outcome := &taskSubmissionOutcome{
		Result: &relay.TaskSubmitResult{
			ClientResponse: []byte(syncImageResp),
		},
		Task:      task,
		RelayInfo: &relaycommon.RelayInfo{},
	}

	presentTaskSubmission(c, outcome)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"task_id":"task_123"`)
	assert.Contains(t, w.Body.String(), `"id":"task_123"`)
	assert.NotContains(t, w.Body.String(), `"status":"queued"`)
}

func TestPresentTaskSubmissionHostFallback(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)

	task := &model.Task{TaskID: "task_fallback_456", SubmitTime: 1780000000}
	outcome := &taskSubmissionOutcome{
		Result: &relay.TaskSubmitResult{},
		Task:   task,
		RelayInfo: &relaycommon.RelayInfo{
			OriginModelName: "test-model",
		},
	}

	presentTaskSubmission(c, outcome)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"id":"task_fallback_456"`)
	assert.Contains(t, w.Body.String(), `"status":"queued"`)
}

func TestTaskPluginNativeIdempotencyReplayConflictAndRelease(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.Channel{}, &model.Task{}, &model.Log{})
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldConsume := common.RedisEnabled, common.LogConsumeEnabled
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(dialect, dialect)
	common.RedisEnabled = false
	common.LogConsumeEnabled = false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled = oldRedis
		common.LogConsumeEnabled = oldConsume
	})

	source, err := builtinplugins.Source("x-tweet-writer")
	require.NoError(t, err)
	registry := pluginruntime.NewRegistry()
	plugin, err := registry.RegisterFactory(source, pluginruntime.Options{Key: "x-tweet-writer"})
	require.NoError(t, err)
	generation := registry.Generation()
	submitBinding, ok := generation.LookupDeclaredRoute(http.MethodPost, "/x-tweet-writer/v1/jobs")
	require.True(t, ok)

	submitCalls := 0
	failNext := false
	router := gin.New()
	router.POST("/x-tweet-writer/v1/jobs",
		func(c *gin.Context) {
			common.SetContextKey(c, constant.ContextKeyUserId, 101)
			c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Generation: generation, Plugin: plugin})
			c.Set(pluginruntime.ContextKeyPinnedRoute, pluginruntime.PinnedRoute{
				Generation: generation,
				Plugin:     submitBinding.Plugin,
				Route:      submitBinding.Route,
			})
			c.Next()
		},
		middleware.PrepareTaskPluginRoute(),
		func(c *gin.Context) {
			submitCalls++
			if failNext {
				outcome, taskErr := executeTaskSubmissionWith(c, taskSubmissionRelayInfo(nil), func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
					return nil, service.TaskErrorWrapperLocal(errors.New("upstream unavailable"), "upstream_error", http.StatusBadGateway)
				})
				require.Nil(t, outcome)
				respondTaskSubmissionError(c, taskErr)
				return
			}
			info := taskSubmissionRelayInfo(nil)
			info.UserId = 101
			info.OriginModelName = "x-tweet-writer"
			info.PublicTaskID = model.GenerateTaskID()
			outcome, taskErr := executeTaskSubmissionWith(c, info, func(*gin.Context, *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *dto.TaskError) {
				return &relay.TaskSubmitResult{
					UpstreamTaskID: fmt.Sprintf("xtw_up_%d", submitCalls),
					Platform:       constant.TaskPlatform("x-tweet-writer"),
					TaskData:       []byte(fmt.Sprintf(`{"task_id":"xtw_up_%d","status":"queued","usage":{"item_count":0,"failed_count":0,"rank_enabled":true}}`, submitCalls)),
				}, nil
			})
			require.Nil(t, taskErr)
			presentTaskSubmission(c, outcome)
		},
	)

	doPost := func(payload string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/x-tweet-writer/v1/jobs", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		return w
	}

	payloadA := `{"idempotency_key":"idem-ctrl-1","items":[{"item_id":"t1","mode":"remake","lang":"en","source_text":"hello world"}]}`
	w1 := doPost(payloadA)
	require.Equal(t, http.StatusOK, w1.Code, w1.Body.String())
	var body1 map[string]any
	require.NoError(t, common.Unmarshal(w1.Body.Bytes(), &body1))
	firstTaskID, _ := body1["task_id"].(string)
	require.NotEmpty(t, firstTaskID)
	assert.Equal(t, 1, submitCalls)

	// Replay with same idempotency_key and identical payload returns same public task_id without calling downstream submit.
	w2 := doPost(payloadA)
	require.Equal(t, http.StatusOK, w2.Code, w2.Body.String())
	var body2 map[string]any
	require.NoError(t, common.Unmarshal(w2.Body.Bytes(), &body2))
	assert.Equal(t, firstTaskID, body2["task_id"])
	assert.Equal(t, 1, submitCalls)

	// Reusing the same idempotency_key with a different payload returns 409 Conflict.
	payloadConflict := `{"idempotency_key":"idem-ctrl-1","items":[{"item_id":"t1","mode":"reply","lang":"zh","source_text":"different body"}]}`
	w3 := doPost(payloadConflict)
	assert.Equal(t, http.StatusConflict, w3.Code)
	assert.Equal(t, 1, submitCalls)

	// Failed submission releases the pending lock so subsequent retry succeeds.
	failNext = true
	payloadRetry := `{"idempotency_key":"idem-fail-1","items":[{"item_id":"t2","mode":"remake","lang":"en","source_text":"retry me"}]}`
	wFail := doPost(payloadRetry)
	assert.Equal(t, http.StatusBadGateway, wFail.Code)
	assert.Equal(t, 2, submitCalls)

	failNext = false
	wRetry := doPost(payloadRetry)
	require.Equal(t, http.StatusOK, wRetry.Code, wRetry.Body.String())
	assert.Equal(t, 3, submitCalls)
}

func TestXTweetWriterPartialFailedPollingRefund(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.Channel{}, &model.Task{}, &model.Log{})
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldMemory, oldBatch, oldConsume, oldExport := common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.DataExportEnabled
	oldGetAdaptor := service.GetTaskAdaptorFunc
	oldLimit := constant.TaskQueryLimit
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(dialect, dialect)
	common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.DataExportEnabled = false, false, false, true, false
	constant.TaskQueryLimit = 100
	service.GetTaskAdaptorFunc = func(platform constant.TaskPlatform) service.TaskPollingAdaptor {
		a := relay.GetTaskAdaptor(platform)
		if a == nil {
			return nil
		}
		return a
	}
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled, common.MemoryCacheEnabled, common.BatchUpdateEnabled, common.LogConsumeEnabled, common.DataExportEnabled = oldRedis, oldMemory, oldBatch, oldConsume, oldExport
		constant.TaskQueryLimit = oldLimit
		service.GetTaskAdaptorFunc = oldGetAdaptor
	})

	const expr = `u("item_count") * (u("rank_enabled") ? 0.2 : 0.1)`
	withTieredBillingConfig(t, map[string]string{"x-tweet-writer": "tiered_expr"}, map[string]string{"x-tweet-writer": expr})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/v1/jobs" {
			_, _ = w.Write([]byte(`{"task_id":"xtw_upstream_partial","status":"queued","created_at":1,"usage":{"item_count":0,"failed_count":0,"rank_enabled":true}}`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/jobs/xtw_upstream_partial" {
			_, _ = w.Write([]byte(`{"task_id":"xtw_upstream_partial","status":"partial_failed","created_at":1,"updated_at":2,"finished_at":2,"results":[{"item_id":"i1","mode":"remake","lang":"en","status":"succeeded","winner":"original tweet"},{"item_id":"i2","mode":"reply","lang":"zh","status":"failed","error":"upstream timeout"}],"usage":{"item_count":1,"failed_count":1,"rank_enabled":true}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	initial := int(10 * common.QuotaPerUnit)
	user := model.User{Username: "xtw_partial_user", AffCode: "xtw_aff", Quota: initial}
	require.NoError(t, db.Create(&user).Error)
	ch := model.Channel{
		Name:   "xtw-sidecar",
		Type:   constant.ChannelTypeTaskPlugin,
		Status: common.ChannelStatusEnabled,
		Models: "x-tweet-writer",
	}
	baseURL := server.URL
	ch.BaseURL = &baseURL
	ch.Key = "sidecar-secret"
	settingJSON := `{"task_plugin_key":"x-tweet-writer"}`
	ch.Setting = &settingJSON
	require.NoError(t, db.Create(&ch).Error)

	generation := pluginruntime.DefaultRegistry.Generation()
	plugin, found := generation.Get("x-tweet-writer")
	require.True(t, found)

	c := taskSubmissionTestContext()
	c.Set("group", "default")
	c.Set("username", user.Username)
	c.Set("platform", "x-tweet-writer")
	c.Set("task_plugin_key", "x-tweet-writer")
	c.Set("expected_task_plugin_key", "x-tweet-writer")
	c.Set("task_action", "orchestrate")
	c.Set("task_request", map[string]any{
		"defaults": map[string]any{"candidate_count": 3, "enable_rank": true},
		"items": []any{
			map[string]any{"item_id": "i1", "mode": "remake", "lang": "en", "source_text": "hello one"},
			map[string]any{"item_id": "i2", "mode": "reply", "lang": "zh", "source_text": "你好两条"},
		},
	})
	c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Generation: generation, Plugin: plugin})
	common.SetContextKey(c, constant.ContextKeyOriginalModel, "x-tweet-writer")
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
	common.SetContextKey(c, constant.ContextKeyChannelId, ch.Id)
	common.SetContextKey(c, constant.ContextKeyChannelType, ch.Type)
	common.SetContextKey(c, constant.ContextKeyChannelKey, ch.Key)

	info := taskSubmissionRelayInfo(nil)
	info.UserId = user.Id
	info.OriginModelName = "x-tweet-writer"
	info.UserGroup = "default"
	info.UsingGroup = "default"
	info.IsPlayground = true
	info.UserSetting.BillingPreference = "wallet_only"
	info.PublicTaskID = model.GenerateTaskID()
	info.LockedChannel = &ch
	info.ChannelId = ch.Id
	info.ChannelType = ch.Type
	info.ChannelBaseUrl = server.URL
	info.ApiKey = ch.Key

	outcome, taskErr := executeTaskSubmission(c, info)
	require.Nil(t, taskErr)
	require.NotNil(t, outcome)
	reservedQuota := common.QuotaRound(2 * 0.2 * common.QuotaPerUnit)
	assert.Equal(t, reservedQuota, outcome.Task.Quota)

	service.RunTaskPollingOnce(t.Context(), nil)

	var stored model.Task
	require.NoError(t, db.Where("task_id = ?", info.PublicTaskID).First(&stored).Error)
	settledQuota := common.QuotaRound(1 * 0.2 * common.QuotaPerUnit)
	assert.Equal(t, model.TaskStatus(model.TaskStatusSuccess), stored.Status)
	assert.Equal(t, settledQuota, stored.Quota)

	var updated model.User
	require.NoError(t, db.First(&updated, user.Id).Error)
	assert.Equal(t, initial-settledQuota, updated.Quota)

	var refundLogs []model.Log
	require.NoError(t, db.Where("user_id = ? AND type = ?", user.Id, model.LogTypeRefund).Find(&refundLogs).Error)
	require.Len(t, refundLogs, 1)
	assert.Equal(t, reservedQuota-settledQuota, refundLogs[0].Quota)

	queryBinding, ok := generation.LookupDeclaredRoute(http.MethodGet, "/x-tweet-writer/v1/jobs/:task_id")
	require.True(t, ok)
	queryRouter := gin.New()
	queryRouter.GET("/x-tweet-writer/v1/jobs/:task_id",
		func(c *gin.Context) {
			common.SetContextKey(c, constant.ContextKeyUserId, user.Id)
			c.Set(pluginruntime.ContextKeyPinnedPlugin, pluginruntime.PinnedPlugin{Generation: generation, Plugin: plugin})
			c.Set(pluginruntime.ContextKeyPinnedRoute, pluginruntime.PinnedRoute{
				Generation: generation,
				Plugin:     queryBinding.Plugin,
				Route:      queryBinding.Route,
			})
			c.Next()
		},
		middleware.PrepareTaskPluginRoute(),
	)
	qw := httptest.NewRecorder()
	qreq := httptest.NewRequest(http.MethodGet, "/x-tweet-writer/v1/jobs/"+info.PublicTaskID, nil)
	queryRouter.ServeHTTP(qw, qreq)
	require.Equal(t, http.StatusOK, qw.Code, qw.Body.String())
	var qbody map[string]any
	require.NoError(t, common.Unmarshal(qw.Body.Bytes(), &qbody))
	assert.Equal(t, info.PublicTaskID, qbody["task_id"])
	assert.Equal(t, "partial_failed", qbody["status"])
	assert.EqualValues(t, 1, qbody["usage"].(map[string]any)["item_count"])
}
