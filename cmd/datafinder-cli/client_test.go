package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testAK          = "test-ak-placeholder"
	testSK          = "test-sk-placeholder"
	testProjectID   = "900001"
	testAppID       = "910002"
	testReportID    = "8234567890123456789"
	testDashboardID = "9123456789012345678"
)

func TestSignDataFinderRequestDeterministic(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		method string
		uri    string
		query  string
		body   string
		want   string
	}{
		{
			name:   "POST analysis without query",
			method: http.MethodPost,
			uri:    "/datafinder/openapi/v1/analysis",
			query:  "",
			body:   `{"version":3}`,
			want:   "ak-v1/test-ak-placeholder/1700000000/300/66cfcd28d5ca7dbd3975c2155f2ae014a033a4e8d8d14cfca22bfdfac8a18150",
		},
		{
			name:   "GET report with query",
			method: http.MethodGet,
			uri:    "/datafinder/openapi/v1/910002/reports/8234567890123456789",
			query:  "count=30",
			body:   "",
			want:   "ak-v1/test-ak-placeholder/1700000000/300/3a97e459b38f164453aa0c9ec49ea810cafe72d02aefabbd19800cf93fc12fba",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := signDataFinderRequest(testAK, testSK, 1700000000, tc.method, tc.uri, tc.query, tc.body)
			require.Equal(t, tc.want, got)
		})
	}
}

type recordedRequest struct {
	method string
	path   string
	query  string
	auth   string
	body   string
}

type testAPIServer struct {
	server   *httptest.Server
	mu       sync.Mutex
	requests []recordedRequest
	hits     atomic.Int64
	respond  func(req recordedRequest) (int, string)
}

func newTestAPIServer(t *testing.T, respond func(req recordedRequest) (int, string)) *testAPIServer {
	t.Helper()
	ts := &testAPIServer{respond: respond}
	ts.server = httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			http.Error(writer, err.Error(), http.StatusInternalServerError)
			return
		}
		recorded := recordedRequest{
			method: req.Method,
			path:   req.URL.Path,
			query:  req.URL.RawQuery,
			auth:   req.Header.Get("Authorization"),
			body:   string(body),
		}
		ts.mu.Lock()
		ts.requests = append(ts.requests, recorded)
		ts.mu.Unlock()
		ts.hits.Add(1)

		status, responseBody := ts.respond(recorded)
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		_, _ = io.WriteString(writer, responseBody)
	}))
	t.Cleanup(ts.server.Close)
	return ts
}

func (ts *testAPIServer) recorded() []recordedRequest {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return append([]recordedRequest(nil), ts.requests...)
}

func testEnv(serverURL string) map[string]string {
	env := map[string]string{
		envAPIKey:    testAK,
		envSecretKey: testSK,
		envProjectID: testProjectID,
		envAppID:     testAppID,
	}
	if serverURL != "" {
		env[envAPIHost] = serverURL
	}
	return env
}

func runCLI(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	getenv := func(key string) string { return env[key] }
	code := run(args, getenv, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func parseErrorCode(t *testing.T, stderr string) cliError {
	t.Helper()
	var payload struct {
		Error cliError `json:"error"`
	}
	require.NoError(t, common.Unmarshal([]byte(stderr), &payload), "stderr=%s", stderr)
	require.NotEmpty(t, payload.Error.Code, "stderr=%s", stderr)
	return payload.Error
}

func TestBigIntegerIDsArePreserved(t *testing.T) {
	t.Parallel()

	t.Run("dashboards keep 19 digit numeric and string ids", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusOK, `{"code":200,"message":"success","data":[` +
				`{"name":"核心数据总览","dashboard_id":` + testDashboardID + `,"status":1},` +
				`{"name":"字符串 ID","dashboard_id":"9123456789012345679"}]}`
		})
		code, stdout, stderr := runCLI(t, testEnv(server.server.URL), "dashboards")
		require.Equal(t, 0, code, "stderr=%s", stderr)

		var output dashboardsOutput
		require.NoError(t, common.Unmarshal([]byte(stdout), &output))
		require.Len(t, output.Dashboards, 2)
		assert.Equal(t, "9123456789012345678", output.Dashboards[0].ID)
		assert.Equal(t, "核心数据总览", output.Dashboards[0].Name)
		assert.Equal(t, "9123456789012345679", output.Dashboards[1].ID)
		assert.Contains(t, stdout, `"id":"9123456789012345678"`)
		// float64 would round 9123456789012345678 to 9123456789012345856.
		assert.NotContains(t, stdout, "9123456789012345856")
	})

	t.Run("report data keeps 19 digit ids without float rounding", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusOK, `{"code":200,"message":"success","data":{"dsls":[` +
				`{"data":[{"report_id":8234567890123456789,"metric":7123456789012345678}]}]}}`
		})
		code, stdout, stderr := runCLI(t, testEnv(server.server.URL), "report", "--id", testReportID)
		require.Equal(t, 0, code, "stderr=%s", stderr)

		var output reportOutput
		require.NoError(t, common.Unmarshal([]byte(stdout), &output))
		assert.Equal(t, testReportID, output.ReportID)
		assert.Contains(t, string(output.Data), `"report_id":8234567890123456789`)
		assert.Contains(t, string(output.Data), `"metric":7123456789012345678`)
		assert.NotContains(t, stdout, "8234567890123456512")
		assert.NotContains(t, stdout, "7123456789012345856")
	})
}

func TestScopeAndDateGuardsRejectBeforeRequest(t *testing.T) {
	t.Parallel()

	server := newTestAPIServer(t, func(req recordedRequest) (int, string) {
		if strings.HasSuffix(req.path, "/analysis") {
			return http.StatusOK, `{"code":200,"message":"success","data":{"result_id":1}}`
		}
		return http.StatusOK, `{"code":200,"message":"success","data":[]}`
	})

	cases := []struct {
		name     string
		env      map[string]string
		args     []string
		wantCode string
		wantHits int64
	}{
		{
			name:     "missing AK",
			env:      withEnv(testEnv(server.server.URL), envAPIKey, ""),
			args:     []string{"meta", "--kind", "events"},
			wantCode: errCodeMissingCreds,
		},
		{
			name:     "missing SK",
			env:      withEnv(testEnv(server.server.URL), envSecretKey, "   "),
			args:     []string{"meta", "--kind", "events"},
			wantCode: errCodeMissingCreds,
		},
		{
			name:     "missing configured app id",
			env:      withEnv(testEnv(server.server.URL), envAppID, ""),
			args:     []string{"dashboards"},
			wantCode: errCodeOutOfScope,
		},
		{
			name:     "missing configured project id",
			env:      withEnv(testEnv(server.server.URL), envProjectID, ""),
			args:     []string{"dashboards"},
			wantCode: errCodeOutOfScope,
		},
		{
			name:     "non numeric configured app id",
			env:      withEnv(testEnv(server.server.URL), envAppID, "910002x"),
			args:     []string{"dashboards"},
			wantCode: errCodeOutOfScope,
		},
		{
			name:     "cross app id flag",
			env:      testEnv(server.server.URL),
			args:     []string{"dashboards", "--app-id", "999999"},
			wantCode: errCodeOutOfScope,
		},
		{
			name:     "empty app id flag",
			env:      testEnv(server.server.URL),
			args:     []string{"dashboards", "--app-id", ""},
			wantCode: errCodeOutOfScope,
		},
		{
			name:     "cross project id flag",
			env:      testEnv(server.server.URL),
			args:     []string{"dashboards", "--project-id", "900002"},
			wantCode: errCodeOutOfScope,
		},
		{
			name:     "slash date format",
			env:      testEnv(server.server.URL),
			args:     []string{"event", "--name", "app_launch", "--start", "2026/01/01", "--end", "2026-01-07"},
			wantCode: errCodeInvalidDate,
		},
		{
			name:     "impossible month",
			env:      testEnv(server.server.URL),
			args:     []string{"event", "--name", "app_launch", "--start", "2026-13-01", "--end", "2026-12-31"},
			wantCode: errCodeInvalidDate,
		},
		{
			name:     "impossible day",
			env:      testEnv(server.server.URL),
			args:     []string{"event", "--name", "app_launch", "--start", "2026-02-30", "--end", "2026-03-01"},
			wantCode: errCodeInvalidDate,
		},
		{
			name:     "missing start date",
			env:      testEnv(server.server.URL),
			args:     []string{"event", "--name", "app_launch", "--end", "2026-01-07"},
			wantCode: errCodeInvalidDate,
		},
		{
			name:     "window longer than 31 days",
			env:      testEnv(server.server.URL),
			args:     []string{"event", "--name", "app_launch", "--start", "2026-01-01", "--end", "2026-02-01"},
			wantCode: errCodeInvalidDate,
		},
		{
			name:     "end before start",
			env:      testEnv(server.server.URL),
			args:     []string{"event", "--name", "app_launch", "--start", "2026-01-07", "--end", "2026-01-01"},
			wantCode: errCodeInvalidDate,
		},
		{
			name:     "invalid report id",
			env:      testEnv(server.server.URL),
			args:     []string{"report", "--id", "67616765847567078x"},
			wantCode: errCodeInvalidArgument,
		},
		{
			name:     "float report id",
			env:      testEnv(server.server.URL),
			args:     []string{"report", "--id", "67616765847567078.0"},
			wantCode: errCodeInvalidArgument,
		},
		{
			name:     "too long report id",
			env:      testEnv(server.server.URL),
			args:     []string{"report", "--id", "123456789012345678901"},
			wantCode: errCodeInvalidArgument,
		},
		{
			name:     "plain http remote host",
			env:      withEnv(testEnv(server.server.URL), envAPIHost, "http://example.com"),
			args:     []string{"dashboards"},
			wantCode: errCodeInvalidConfig,
		},
		{
			name:     "api host with path",
			env:      withEnv(testEnv(server.server.URL), envAPIHost, "https://example.com/datafinder"),
			args:     []string{"dashboards"},
			wantCode: errCodeInvalidConfig,
		},
		{
			name:     "31 day window is accepted",
			env:      testEnv(server.server.URL),
			args:     []string{"event", "--name", "app_launch", "--start", "2026-01-01", "--end", "2026-01-31"},
			wantHits: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server.hits.Store(0)
			code, stdout, stderr := runCLI(t, tc.env, tc.args...)
			if tc.wantCode == "" {
				require.Equal(t, 0, code, "stderr=%s", stderr)
				assert.NotEmpty(t, stdout)
			} else {
				require.NotEqual(t, 0, code)
				assert.Empty(t, stdout)
				cliErr := parseErrorCode(t, stderr)
				assert.Equal(t, tc.wantCode, cliErr.Code, "message=%s", cliErr.Message)
				assert.NotContains(t, cliErr.Message, testAK)
				assert.NotContains(t, cliErr.Message, testSK)
			}
			assert.Equal(t, tc.wantHits, server.hits.Load(), "request must be blocked locally")
		})
	}
}

func withEnv(env map[string]string, key, value string) map[string]string {
	cloned := make(map[string]string, len(env))
	for k, v := range env {
		cloned[k] = v
	}
	cloned[key] = value
	return cloned
}

// requireValidAuthorization recomputes the signature from the bytes the server
// actually received, proving the signed plan and the sent request match.
func requireValidAuthorization(t *testing.T, req recordedRequest) {
	t.Helper()
	parts := strings.Split(req.auth, "/")
	require.Len(t, parts, 5, "auth=%s", req.auth)
	assert.Equal(t, "ak-v1", parts[0])
	assert.Equal(t, testAK, parts[1])
	assert.Equal(t, "300", parts[3])
	assert.Len(t, parts[4], 64)
	timestamp, err := strconv.ParseInt(parts[2], 10, 64)
	require.NoError(t, err)
	assert.Equal(t, req.auth, signDataFinderRequest(testAK, testSK, timestamp, req.method, req.path, req.query, req.body))
	assert.NotContains(t, req.auth, testSK)
}

func TestReadOnlySubcommandContracts(t *testing.T) {
	t.Parallel()

	t.Run("meta lists each metadata kind and truncates locally", func(t *testing.T) {
		for _, kind := range []string{"events", "user_profiles", "params"} {
			t.Run(kind, func(t *testing.T) {
				t.Parallel()
				server := newTestAPIServer(t, func(recordedRequest) (int, string) {
					return http.StatusOK, `{"code":200,"message":"success","data":[` +
						`{"name":"app_launch","id":11},{"name":"page_view","id":12},{"name":"pay","id":13}]}`
				})
				code, stdout, stderr := runCLI(t, testEnv(server.server.URL), "meta", "--kind", kind, "--limit", "2")
				require.Equal(t, 0, code, "stderr=%s", stderr)

				requests := server.recorded()
				require.Len(t, requests, 1)
				req := requests[0]
				assert.Equal(t, http.MethodPost, req.method)
				assert.Equal(t, "/datafinder/openapi/v1/metadata/"+testAppID+"/list/"+kind, req.path)
				assert.Empty(t, req.query)
				assert.Equal(t, "{}", req.body)
				requireValidAuthorization(t, req)

				var output metaOutput
				require.NoError(t, common.Unmarshal([]byte(stdout), &output))
				assert.Equal(t, kind, output.Kind)
				assert.Equal(t, 3, output.Total)
				assert.Equal(t, 2, output.Returned)
				require.Len(t, output.Items, 2)
				assert.Contains(t, string(output.Items[0]), `"name":"app_launch"`)
				assert.NotContains(t, stdout, "pay")
			})
		}
	})

	t.Run("dashboards", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusOK, `{"code":200,"message":"success","data":[{"name":"总览","dashboard_id":` + testDashboardID + `}]}`
		})
		code, stdout, stderr := runCLI(t, testEnv(server.server.URL), "dashboards")
		require.Equal(t, 0, code, "stderr=%s", stderr)

		requests := server.recorded()
		require.Len(t, requests, 1)
		req := requests[0]
		assert.Equal(t, http.MethodGet, req.method)
		assert.Equal(t, "/datafinder/openapi/v1/"+testAppID+"/dashboards/all", req.path)
		assert.Empty(t, req.query)
		assert.Empty(t, req.body)
		requireValidAuthorization(t, req)

		var output dashboardsOutput
		require.NoError(t, common.Unmarshal([]byte(stdout), &output))
		require.Len(t, output.Dashboards, 1)
		assert.Equal(t, testDashboardID, output.Dashboards[0].ID)
	})

	t.Run("report", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusOK, `{"code":200,"message":"success","data":{"dsls":[]}}`
		})
		code, stdout, stderr := runCLI(t, testEnv(server.server.URL), "report", "--id", testReportID, "--count", "5")
		require.Equal(t, 0, code, "stderr=%s", stderr)

		requests := server.recorded()
		require.Len(t, requests, 1)
		req := requests[0]
		assert.Equal(t, http.MethodGet, req.method)
		assert.Equal(t, "/datafinder/openapi/v1/"+testAppID+"/reports/"+testReportID, req.path)
		assert.Equal(t, "count=5", req.query)
		assert.Empty(t, req.body)
		requireValidAuthorization(t, req)

		var output reportOutput
		require.NoError(t, common.Unmarshal([]byte(stdout), &output))
		assert.Equal(t, testReportID, output.ReportID)
		assert.JSONEq(t, `{"dsls":[]}`, string(output.Data))
	})

	t.Run("report default count", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusOK, `{"code":200,"message":"success","data":{}}`
		})
		code, _, stderr := runCLI(t, testEnv(server.server.URL), "report", "--id", testReportID)
		require.Equal(t, 0, code, "stderr=%s", stderr)
		requests := server.recorded()
		require.Len(t, requests, 1)
		assert.Equal(t, "count=30", requests[0].query)
	})

	t.Run("event analysis DSL", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusOK, `{"code":200,"message":"success","data":{"result_id":123,"result_status":"SUCCESS"}}`
		})
		code, stdout, stderr := runCLI(t, testEnv(server.server.URL),
			"event", "--name", "app_launch", "--indicator", "uv",
			"--start", "2026-01-01", "--end", "2026-01-07",
			"--granularity", "hour", "--group", "os_name", "--group-type", "common_param",
		)
		require.Equal(t, 0, code, "stderr=%s", stderr)

		requests := server.recorded()
		require.Len(t, requests, 1)
		req := requests[0]
		assert.Equal(t, http.MethodPost, req.method)
		assert.Equal(t, "/datafinder/openapi/v1/analysis", req.path)
		assert.Empty(t, req.query)
		requireValidAuthorization(t, req)

		var dsl analysisDSL
		require.NoError(t, common.Unmarshal([]byte(req.body), &dsl))
		assert.Equal(t, 3, dsl.Version)
		assert.True(t, dsl.UseAppCloudID)
		require.Len(t, dsl.Resources, 1)
		assert.Equal(t, []json.Number{testProjectID}, dsl.Resources[0].ProjectIDs)
		assert.Equal(t, []json.Number{testAppID}, dsl.Resources[0].AppIDs)
		assert.Equal(t, []int{1}, dsl.Resources[0].SubjectIDs)
		require.Len(t, dsl.Periods, 1)
		assert.Equal(t, "range", dsl.Periods[0].Type)
		assert.Equal(t, [2]int64{1767196800, 1767801599}, dsl.Periods[0].Range)
		assert.Equal(t, "hour", dsl.Periods[0].Granularity)
		assert.Equal(t, "Asia/Shanghai", dsl.Periods[0].Timezone)

		assert.Equal(t, "event", dsl.Content.QueryType)
		assert.Empty(t, dsl.Content.ProfileGroupsV2)
		assert.Empty(t, dsl.Content.ProfileFilters)
		require.Len(t, dsl.Content.Queries, 1)
		require.Len(t, dsl.Content.Queries[0], 1)
		query := dsl.Content.Queries[0][0]
		assert.Equal(t, "origin", query.EventType)
		assert.Equal(t, "app_launch", query.EventName)
		assert.Equal(t, "event_users", query.EventIndicator)
		assert.Equal(t, "A", query.ShowLabel)
		assert.Equal(t, []dslGroupV2{{PropertyType: "common_param", PropertyName: "os_name"}}, query.GroupsV2)
		assert.Empty(t, query.Filters)
		assert.Equal(t, false, dsl.Content.Option["skip_cache"])
		assert.Equal(t, false, dsl.Content.Option["refresh_cache"])
		assert.Equal(t, false, dsl.Content.Option["fusion"])

		var output analysisOutput
		require.NoError(t, common.Unmarshal([]byte(stdout), &output))
		assert.Equal(t, "event", output.QueryType)
		assert.JSONEq(t, `{"result_id":123,"result_status":"SUCCESS"}`, string(output.Data))
	})

	t.Run("funnel analysis DSL", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusOK, `{"code":200,"message":"success","data":{"result_id":456}}`
		})
		code, stdout, stderr := runCLI(t, testEnv(server.server.URL),
			"funnel", "--steps", "app_launch,page_view,pay",
			"--start", "2026-01-01", "--end", "2026-01-07",
			"--window-days", "3", "--group", "app_channel",
		)
		require.Equal(t, 0, code, "stderr=%s", stderr)

		requests := server.recorded()
		require.Len(t, requests, 1)
		req := requests[0]
		assert.Equal(t, http.MethodPost, req.method)
		assert.Equal(t, "/datafinder/openapi/v1/analysis", req.path)
		requireValidAuthorization(t, req)

		var dsl analysisDSL
		require.NoError(t, common.Unmarshal([]byte(req.body), &dsl))
		assert.Equal(t, "funnel", dsl.Content.QueryType)
		assert.Equal(t, []dslGroupV2{{PropertyType: "profile", PropertyName: "app_channel"}}, dsl.Content.ProfileGroupsV2)
		require.Len(t, dsl.Periods, 1)
		assert.Equal(t, "day", dsl.Periods[0].Granularity)
		assert.Equal(t, [2]int64{1767196800, 1767801599}, dsl.Periods[0].Range)

		require.Len(t, dsl.Content.Queries, 1)
		require.Len(t, dsl.Content.Queries[0], 3)
		for i, step := range []string{"app_launch", "page_view", "pay"} {
			assert.Equal(t, step, dsl.Content.Queries[0][i].EventName)
			assert.Equal(t, "origin", dsl.Content.Queries[0][i].EventType)
			assert.Equal(t, string(rune('1'+i)), dsl.Content.Queries[0][i].ShowLabel)
		}
		assert.Equal(t, float64(3), dsl.Content.Option["window_period"])
		assert.Equal(t, "day", dsl.Content.Option["window_period_type"])
		assert.Equal(t, false, dsl.Content.Option["fusion"])
		assert.Equal(t, false, dsl.Content.Option["refresh_cache"])

		var output analysisOutput
		require.NoError(t, common.Unmarshal([]byte(stdout), &output))
		assert.Equal(t, "funnel", output.QueryType)
	})

	t.Run("retention analysis DSL", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusOK, `{"code":200,"message":"success","data":{"result_id":789}}`
		})
		code, stdout, stderr := runCLI(t, testEnv(server.server.URL),
			"retention", "--first", "app_launch", "--return", "pay",
			"--start", "2026-01-01", "--end", "2026-01-07", "--days", "7",
		)
		require.Equal(t, 0, code, "stderr=%s", stderr)

		requests := server.recorded()
		require.Len(t, requests, 1)
		req := requests[0]
		assert.Equal(t, http.MethodPost, req.method)
		assert.Equal(t, "/datafinder/openapi/v1/analysis", req.path)
		requireValidAuthorization(t, req)

		var dsl analysisDSL
		require.NoError(t, common.Unmarshal([]byte(req.body), &dsl))
		assert.Equal(t, "retention", dsl.Content.QueryType)
		require.Len(t, dsl.Content.Queries, 1)
		require.Len(t, dsl.Content.Queries[0], 2)
		assert.Equal(t, "app_launch", dsl.Content.Queries[0][0].EventName)
		assert.Equal(t, "pay", dsl.Content.Queries[0][1].EventName)
		assert.Equal(t, "A", dsl.Content.Queries[0][0].ShowLabel)
		assert.Empty(t, dsl.Content.Queries[0][1].ShowLabel)
		assert.Equal(t, "day", dsl.Content.Option["retention_type"])
		assert.Equal(t, float64(7), dsl.Content.Option["retention_n_days"])

		var output analysisOutput
		require.NoError(t, common.Unmarshal([]byte(stdout), &output))
		assert.Equal(t, "retention", output.QueryType)
	})
}

func TestDryRunContract(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		args       []string
		wantMethod string
		wantPath   string
		wantQuery  string
		wantBody   bool
		checkBody  func(t *testing.T, body json.RawMessage)
	}{
		{
			name:       "meta",
			args:       []string{"meta", "--kind", "params", "--dry-run"},
			wantMethod: http.MethodPost,
			wantPath:   "/datafinder/openapi/v1/metadata/" + testAppID + "/list/params",
			wantBody:   true,
			checkBody: func(t *testing.T, body json.RawMessage) {
				assert.JSONEq(t, `{}`, string(body))
			},
		},
		{
			name:       "dashboards",
			args:       []string{"dashboards", "--dry-run"},
			wantMethod: http.MethodGet,
			wantPath:   "/datafinder/openapi/v1/" + testAppID + "/dashboards/all",
			wantBody:   false,
		},
		{
			name:       "report",
			args:       []string{"report", "--id", testReportID, "--count", "5", "--dry-run"},
			wantMethod: http.MethodGet,
			wantPath:   "/datafinder/openapi/v1/" + testAppID + "/reports/" + testReportID,
			wantQuery:  "count=5",
			wantBody:   false,
		},
		{
			name:       "event",
			args:       []string{"event", "--name", "app_launch", "--start", "2026-01-01", "--end", "2026-01-07", "--dry-run"},
			wantMethod: http.MethodPost,
			wantPath:   "/datafinder/openapi/v1/analysis",
			wantBody:   true,
			checkBody: func(t *testing.T, body json.RawMessage) {
				var dsl analysisDSL
				require.NoError(t, common.Unmarshal(body, &dsl))
				assert.Equal(t, "event", dsl.Content.QueryType)
				assert.Equal(t, "app_launch", dsl.Content.Queries[0][0].EventName)
			},
		},
		{
			name:       "funnel",
			args:       []string{"funnel", "--steps", "app_launch,pay", "--start", "2026-01-01", "--end", "2026-01-07", "--dry-run"},
			wantMethod: http.MethodPost,
			wantPath:   "/datafinder/openapi/v1/analysis",
			wantBody:   true,
			checkBody: func(t *testing.T, body json.RawMessage) {
				var dsl analysisDSL
				require.NoError(t, common.Unmarshal(body, &dsl))
				assert.Equal(t, "funnel", dsl.Content.QueryType)
				require.Len(t, dsl.Content.Queries[0], 2)
			},
		},
		{
			name:       "retention",
			args:       []string{"retention", "--first", "app_launch", "--return", "pay", "--start", "2026-01-01", "--end", "2026-01-07", "--dry-run"},
			wantMethod: http.MethodPost,
			wantPath:   "/datafinder/openapi/v1/analysis",
			wantBody:   true,
			checkBody: func(t *testing.T, body json.RawMessage) {
				var dsl analysisDSL
				require.NoError(t, common.Unmarshal(body, &dsl))
				assert.Equal(t, "retention", dsl.Content.QueryType)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := newTestAPIServer(t, func(recordedRequest) (int, string) {
				return http.StatusOK, `{"code":200,"message":"success","data":{}}`
			})
			code, stdout, stderr := runCLI(t, testEnv(server.server.URL), tc.args...)
			require.Equal(t, 0, code, "stderr=%s", stderr)
			assert.Zero(t, server.hits.Load(), "dry-run must not send a request")

			var output dryRunOutput
			require.NoError(t, common.Unmarshal([]byte(stdout), &output))
			assert.True(t, output.DryRun)
			assert.Equal(t, tc.wantMethod, output.Method)
			assert.Equal(t, tc.wantPath, output.Path)
			assert.Equal(t, tc.wantQuery, output.Query)
			if tc.wantBody {
				require.NotEmpty(t, output.Body)
				if tc.checkBody != nil {
					tc.checkBody(t, output.Body)
				}
			} else {
				assert.Empty(t, output.Body)
			}
			for _, forbidden := range []string{testAK, testSK, "Authorization", "authorization"} {
				assert.NotContains(t, stdout, forbidden)
				assert.NotContains(t, stderr, forbidden)
			}
		})
	}

	t.Run("dry-run works without credentials", func(t *testing.T) {
		t.Parallel()
		env := withEnv(withEnv(testEnv(""), envAPIKey, ""), envSecretKey, "")
		code, stdout, stderr := runCLI(t, env, "dashboards", "--dry-run")
		require.Equal(t, 0, code, "stderr=%s", stderr)
		assert.Contains(t, stdout, `"dry_run":true`)
	})

	t.Run("dry-run still enforces scope", func(t *testing.T) {
		t.Parallel()
		code, stdout, stderr := runCLI(t, testEnv(""), "dashboards", "--dry-run", "--app-id", "999999")
		require.NotEqual(t, 0, code)
		assert.Empty(t, stdout)
		assert.Equal(t, errCodeOutOfScope, parseErrorCode(t, stderr).Code)
	})
}

func TestAPIErrorsRedactCredentials(t *testing.T) {
	t.Parallel()

	t.Run("http status error", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusUnauthorized, `{"code":401,"message":"rejected for ` + testAK + ` / ` + testSK + `"}`
		})
		code, stdout, stderr := runCLI(t, testEnv(server.server.URL), "dashboards")
		require.NotEqual(t, 0, code)
		assert.Empty(t, stdout)
		cliErr := parseErrorCode(t, stderr)
		assert.Equal(t, errCodeAPIError, cliErr.Code)
		assert.Contains(t, cliErr.Message, "HTTP 401")
		assert.NotContains(t, stderr, testAK)
		assert.NotContains(t, stderr, testSK)
	})

	t.Run("envelope error code", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusOK, `{"code":400,"message":"invalid dsl for ` + testAK + `"}`
		})
		code, stdout, stderr := runCLI(t, testEnv(server.server.URL), "event", "--name", "app_launch", "--start", "2026-01-01", "--end", "2026-01-07")
		require.NotEqual(t, 0, code)
		assert.Empty(t, stdout)
		cliErr := parseErrorCode(t, stderr)
		assert.Equal(t, errCodeAPIError, cliErr.Code)
		assert.Contains(t, cliErr.Message, "code 400")
		assert.NotContains(t, stderr, testAK)
	})

	t.Run("redirects are not followed", func(t *testing.T) {
		t.Parallel()
		var hits atomic.Int64
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, req *http.Request) {
			hits.Add(1)
			writer.Header().Set("Location", "/datafinder/openapi/v1/910002/reports/8234567890123456789")
			writer.WriteHeader(http.StatusFound)
			_, _ = io.WriteString(writer, `{"code":302,"message":"redirect refused"}`)
		}))
		t.Cleanup(server.Close)
		code, _, stderr := runCLI(t, testEnv(server.URL), "dashboards")
		require.NotEqual(t, 0, code)
		assert.Equal(t, errCodeAPIError, parseErrorCode(t, stderr).Code)
		assert.Equal(t, int64(1), hits.Load(), "redirect must not be followed")
	})

	t.Run("invalid json response", func(t *testing.T) {
		t.Parallel()
		server := newTestAPIServer(t, func(recordedRequest) (int, string) {
			return http.StatusOK, `<html>bad gateway</html>`
		})
		code, _, stderr := runCLI(t, testEnv(server.server.URL), "dashboards")
		require.NotEqual(t, 0, code)
		assert.Equal(t, errCodeInvalidResponse, parseErrorCode(t, stderr).Code)
	})
}

func TestInvalidArguments(t *testing.T) {
	t.Parallel()
	env := testEnv("")

	cases := []struct {
		name string
		args []string
	}{
		{name: "missing subcommand", args: nil},
		{name: "unknown subcommand", args: []string{"delete"}},
		{name: "unknown metadata kind", args: []string{"meta", "--kind", "virtual_events", "--dry-run"}},
		{name: "zero limit", args: []string{"meta", "--kind", "events", "--limit", "0", "--dry-run"}},
		{name: "large limit", args: []string{"meta", "--kind", "events", "--limit", "1001", "--dry-run"}},
		{name: "invalid indicator", args: []string{"event", "--name", "app_launch", "--indicator", "pcu", "--start", "2026-01-01", "--end", "2026-01-07", "--dry-run"}},
		{name: "invalid granularity", args: []string{"event", "--name", "app_launch", "--granularity", "month", "--start", "2026-01-01", "--end", "2026-01-07", "--dry-run"}},
		{name: "invalid event name", args: []string{"event", "--name", "app launch", "--start", "2026-01-01", "--end", "2026-01-07", "--dry-run"}},
		{name: "funnel with one step", args: []string{"funnel", "--steps", "app_launch", "--start", "2026-01-01", "--end", "2026-01-07", "--dry-run"}},
		{name: "funnel with empty step", args: []string{"funnel", "--steps", "app_launch,,pay", "--start", "2026-01-01", "--end", "2026-01-07", "--dry-run"}},
		{name: "funnel window out of range", args: []string{"funnel", "--steps", "a,b", "--window-days", "0", "--start", "2026-01-01", "--end", "2026-01-07", "--dry-run"}},
		{name: "retention invalid days", args: []string{"retention", "--first", "a", "--return", "b", "--days", "0", "--start", "2026-01-01", "--end", "2026-01-07", "--dry-run"}},
		{name: "unexpected positional argument", args: []string{"dashboards", "extra", "--dry-run"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := runCLI(t, env, tc.args...)
			require.NotEqual(t, 0, code)
			assert.Empty(t, stdout)
			assert.Equal(t, errCodeInvalidArgument, parseErrorCode(t, stderr).Code)
		})
	}
}
