package plugins_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	taskplugin "github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSoraImagePollRespondsToUpstreamEnvelopes replays the recorded upstream poll
// shapes for async image models through the embedded sora plugin.
//
// Regression: APIMart nests status/progress/result one level down
// ({"code":200,"data":{…}}), while the parser used to read body.status only. Every
// APIMart image task therefore failed the poll with "unrecognized status: " — and
// because the same parser is reached for nano-banana-pro / gpt-image-2.5 on
// OpenAI-type channels, the whole APIMart image line silently delivered nothing.
func TestSoraImagePollRespondsToUpstreamEnvelopes(t *testing.T) {
	source, err := builtinplugins.Source("sora")
	require.NoError(t, err)

	fixturePath := filepath.Join("tasks", "sora", "fixtures", "poll.json")
	fixture, err := os.ReadFile(fixturePath)
	require.NoErrorf(t, err, "read fixture %s", fixturePath)

	report, err := jsplugin.ReplayFixture(context.Background(), source, fixture)
	require.NoError(t, err)
	require.Equal(t, report.Total, report.Passed, "all sora poll fixture cases must pass")
	require.NotZero(t, report.Total)
}

func TestSoraMJV82QueryURLAndArtifacts(t *testing.T) {
	plugin := loadSoraPlugin(t)
	adaptor := taskplugin.New(plugin)

	var seenPath string
	var seenAuth string
	const resultURLPayload = `{"code":"success","data":{"task_id":"task_mj_1","model":"midjourney-mj-v8.2","status":"SUCCESS","progress":"100%","result_url":"https://img.example/out.png"},"message":""}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(resultURLPayload))
	}))
	defer server.Close()
	adaptor.Init(&relaycommon.RelayInfo{
		OriginModelName: "mj-v8-2",
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelType: 1, ChannelBaseUrl: server.URL, ApiKey: "k", UpstreamModelName: "midjourney-mj-v8.2"},
	})

	task := &model.Task{
		TaskID: "pub_mj_1",
		Action: "generate",
		Status: model.TaskStatusSuccess,
		Properties: model.Properties{
			OriginModelName:   "mj-v8-2",
			UpstreamModelName: "midjourney-mj-v8.2",
		},
		PrivateData: model.TaskPrivateData{UpstreamTaskID: "task_mj_1"},
	}

	resp, err := adaptor.FetchTask(server.URL, "k", task, "")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, "/v1/image/generations/task_mj_1", seenPath)
	assert.Equal(t, "Bearer k", seenAuth)

	taskInfo, err := adaptor.ParseTaskResult(task, resp, []byte(resultURLPayload))
	require.NoError(t, err)
	assert.Equal(t, string(model.TaskStatusSuccess), taskInfo.Status)
	assert.Equal(t, "https://img.example/out.png", taskInfo.Url)

	// Exercise the real host taskArtifactContext boundary without fabricated properties.
	task.Data = []byte(resultURLPayload)
	artifacts, err := adaptor.ListArtifacts(task)
	require.NoError(t, err)
	require.Len(t, artifacts, 1)
	assert.Equal(t, "image", artifacts[0].Key)
	assert.Equal(t, "image", artifacts[0].Type)
	assert.Equal(t, "image/png", artifacts[0].MimeType)

	reqDesc, err := adaptor.BuildContentRequest(t.Context(), task, "image", relaychannel.TaskArtifactClientRequest{Method: http.MethodGet})
	require.NoError(t, err)
	assert.Equal(t, "https://img.example/out.png", reqDesc.URL)
	assert.True(t, reqDesc.Credentialless)
}
