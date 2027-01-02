package jsplugin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	rootdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/plugins"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const mockPlugin = `
export const meta = {
  apiVersion: 1, key: "mock-task", name: "Mock Task", version: "1.0.0",
  author: {name: "Test"},
  channelTypes: [1001], models: ["mock-v1"], fetchMode: "per_task",
  protocols: ["openai_video"],
  usageSchema: {seconds: {type: "number", unit: "second"}, mode: {enum: ["std", "pro"]}},
};
export function buildSubmitRequest(ctx) {
  if (!ctx.requestBody.prompt) throw new Error("prompt required");
  return { url: ctx.baseUrl + "/submit", method: "POST", headers: {"X-Plugin": "submit"}, body: {prompt: ctx.requestBody.prompt}, action: "text_to_video", model: "mock-v1", rewriteModel: "mock-upstream" };
}

export function parseSubmitResponse(ctx, resp) {
  return {
    taskId: resp.body.id,
    taskData: {accepted: true, status: resp.statusCode},
  };
}
export function extractUsage(ctx) { return {seconds: 5, mode: "pro"}; }
export function extractUsageOnSubmit(ctx, data) { return {seconds: data.seconds || 7}; }
export function extractUsageOnComplete(task, result) { return {upstreamUnits: 23}; }
export function buildQueryRequest(ctx) { return {url: ctx.baseUrl + "/tasks/" + ctx.taskId, method: "GET", headers: {"X-Plugin": "query"}}; }
export function parseTaskResult(ctx, body) { return {taskId: body.id, status: "SUCCESS", progress: "100%", url: body.url}; }
export function listArtifacts() { return []; }
export function buildContentRequest() { throw new Error("artifact_not_found"); }
export const protocols = {openai_video: {
  decodeRequest: function(ctx) { return {kind: "submit", model: ctx.model, requestBody: ctx.body.value}; },
  render: function(ctx, task) { return {id: task.task_id, status: "completed"}; }
}};
`

func TestTaskAdaptorRejectsDeprecatedClientResponse(t *testing.T) {
	source := strings.Replace(mockPlugin, `taskData: {accepted: true, status: resp.statusCode},`, `taskData: {}, clientResponse: {id: ctx.publicTaskId},`, 1)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_public"}}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	response := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"upstream"}`))}

	parsed, taskErr := adaptor.ParseResponse(c, response, info)

	assert.Nil(t, parsed)
	require.NotNil(t, taskErr)
	require.Error(t, taskErr.Error)
	assert.Contains(t, taskErr.Error.Error(), "must not return clientResponse")
}

func TestTaskAdaptorBuildsMultipartFromJSON(t *testing.T) {
	source := `
export const meta = {apiVersion:1,key:"json-multipart",name:"JSON Multipart",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  const parts = [{name:"model",value:"m"},{name:"prompt",value:ctx.requestBody.prompt},{name:"tag",value:"first"},{name:"tag",value:"second"},{name:"empty",value:""}];
  if (ctx.requestBody.reference) parts.push({name:"input_reference",fileRef:"request_file:input_reference"});
  return {url:ctx.baseUrl+"/submit",headers:{"Content-Type":ctx.requestHeaders["Content-Type"]},bodyType:"multipart",parts};
}
export function parseSubmitResponse(){return {taskId:"1"}} export function buildQueryRequest(){return {url:"https://example.com"}} export function parseTaskResult(){return {status:"SUCCESS"}}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	for _, testCase := range []struct {
		name      string
		reference bool
		wantError string
	}{
		{name: "text fields"},
		{name: "file reference requires an upload", reference: true, wantError: "multipart boundary not found"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			adaptor := New(plugin)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
			adaptor.Init(info)
			request := map[string]any{"model": "m", "prompt": "paper plane", "reference": testCase.reference}
			encoded, err := common.Marshal(request)
			require.NoError(t, err)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewReader(encoded))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set("task_request", request)

			body, err := adaptor.BuildRequestBody(c, info)
			if testCase.wantError != "" {
				require.EqualError(t, err, testCase.wantError)
				assert.Nil(t, body)
				return
			}
			require.NoError(t, err)
			upstreamRequest := httptest.NewRequest(http.MethodPost, "https://provider.example/submit", body)
			require.NoError(t, adaptor.BuildRequestHeader(c, upstreamRequest, info))
			assert.Equal(t, "application/json", c.GetHeader("Content-Type"))
			mediaType, params, err := mime.ParseMediaType(upstreamRequest.Header.Get("Content-Type"))
			require.NoError(t, err)
			assert.Equal(t, "multipart/form-data", mediaType)
			require.NotEmpty(t, params["boundary"])
			require.NoError(t, upstreamRequest.ParseMultipartForm(1024))
			t.Cleanup(func() { require.NoError(t, upstreamRequest.MultipartForm.RemoveAll()) })
			assert.Equal(t, map[string][]string{
				"model": {"m"}, "prompt": {"paper plane"}, "tag": {"first", "second"}, "empty": {""},
			}, upstreamRequest.MultipartForm.Value)
			assert.Empty(t, upstreamRequest.MultipartForm.File)
			t.Log("JSON input produced a decodable multipart request with repeated and empty text fields")
		})
	}
}

func TestTaskAdaptorBuildsMultipartFromOpaqueFileReference(t *testing.T) {
	// The plugin forwards the client's Content-Type, whose boundary is not the one of the rebuilt body.
	source := `
export const meta = {apiVersion:1,key:"multipart",name:"Multipart",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) { return {url:ctx.baseUrl+"/submit",headers:{"Content-Type":ctx.requestHeaders["Content-Type"]},bodyType:"multipart",parts:[{name:"model",value:"m"},{name:"input_reference",fileRef:ctx.files[0].ref}]}; }
export function parseSubmitResponse(ctx,r){return {taskId:"1"}} export function buildQueryRequest(){return {url:"https://example.com"}} export function parseTaskResult(){return {status:"SUCCESS"}}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	adaptor.Init(info)
	var input bytes.Buffer
	writer := multipart.NewWriter(&input)
	file, err := writer.CreateFormFile("input_reference", "ref.png")
	require.NoError(t, err)
	_, err = file.Write([]byte("image-bytes"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewReader(input.Bytes()))
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "p"})
	body, err := adaptor.BuildRequestBody(c, info)
	require.NoError(t, err)
	requestBytes, err := io.ReadAll(body)
	require.NoError(t, err)
	upstreamRequest := httptest.NewRequest(http.MethodPost, "https://provider.example/submit", bytes.NewReader(requestBytes))
	require.NoError(t, adaptor.BuildRequestHeader(c, upstreamRequest, info))
	mediaType, params, err := mime.ParseMediaType(upstreamRequest.Header.Get("Content-Type"))
	require.NoError(t, err)
	assert.Equal(t, "multipart/form-data", mediaType)
	require.NotEmpty(t, params["boundary"])
	reader := multipart.NewReader(bytes.NewReader(requestBytes), params["boundary"])
	form, err := reader.ReadForm(1024)
	require.NoError(t, err)
	assert.Equal(t, []string{"m"}, form.Value["model"])
	require.Len(t, form.File["input_reference"], 1)
	opened, err := form.File["input_reference"][0].Open()
	require.NoError(t, err)
	content, err := io.ReadAll(opened)
	require.NoError(t, err)
	assert.Equal(t, "image-bytes", string(content))
}

func TestTaskAdaptorInlinesJSONFilePlaceholders(t *testing.T) {
	const fileBytes = "image-bytes"
	encoded := base64.StdEncoding.EncodeToString([]byte(fileBytes))
	source := `
export const meta = {apiVersion:1,key:"json-inline",name:"JSON Inline",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url:ctx.baseUrl+"/submit",body:{
    prompt:"p",
    image:{__fileRef:ctx.files[0].ref,encoding:"base64"},
    nested:{items:[{__fileRef:ctx.files[0].ref,encoding:"dataUrl",mimeType:"image/png"}]},
    dataUrl:{__fileRef:ctx.files[0].ref,encoding:"dataUrl"},
    refs:ctx.files.map(function(file){return file.ref;})
  }};
}
export function parseSubmitResponse(){return {taskId:"1"}} export function buildQueryRequest(){return {url:"https://example.com"}} export function parseTaskResult(){return {status:"SUCCESS"}}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	adaptor.Init(info)
	c := newMultipartFileContext(t, "input_reference", "ref.png", "image/jpeg", []byte(fileBytes))
	c.Set("task_request", map[string]any{"prompt": "p"})
	body, err := adaptor.BuildRequestBody(c, info)
	require.NoError(t, err)
	requestBytes, err := io.ReadAll(body)
	require.NoError(t, err)
	var decoded map[string]any
	require.NoError(t, common.Unmarshal(requestBytes, &decoded))
	assert.Equal(t, "p", decoded["prompt"])
	assert.Equal(t, encoded, decoded["image"])
	nested := decoded["nested"].(map[string]any)
	items := nested["items"].([]any)
	require.Len(t, items, 1)
	assert.Equal(t, "data:image/png;base64,"+encoded, items[0])
	assert.Equal(t, "data:image/jpeg;base64,"+encoded, decoded["dataUrl"])
	assert.Equal(t, []any{"request_file:input_reference"}, decoded["refs"])

	t.Run("repeated field files are addressed by index", func(t *testing.T) {
		second := base64.StdEncoding.EncodeToString([]byte("second-bytes"))
		source := `
export const meta = {apiVersion:1,key:"json-inline-repeat",name:"JSON Inline Repeat",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url:ctx.baseUrl+"/submit",body:{
    refs:ctx.files.map(function(file){return file.ref;}),
    images:ctx.files.map(function(file){return {__fileRef:file.ref,encoding:"base64"};}),
    missing:{__fileRef:"request_file:image[]#2",encoding:"base64"}
  }};
}
export function parseSubmitResponse(){return {taskId:"1"}} export function buildQueryRequest(){return {url:"https://example.com"}} export function parseTaskResult(){return {status:"SUCCESS"}}
`
		plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
		require.NoError(t, err)
		adaptor := New(plugin)
		info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
		adaptor.Init(info)
		var input bytes.Buffer
		writer := multipart.NewWriter(&input)
		for _, content := range []string{fileBytes, "second-bytes"} {
			file, createErr := writer.CreateFormFile("image[]", "ref.png")
			require.NoError(t, createErr)
			_, err = file.Write([]byte(content))
			require.NoError(t, err)
		}
		require.NoError(t, writer.Close())
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(input.Bytes()))
		c.Request.Header.Set("Content-Type", writer.FormDataContentType())
		c.Set("task_request", map[string]any{"prompt": "p"})
		_, err = adaptor.BuildRequestBody(c, info)
		require.ErrorContains(t, err, `unknown file reference "request_file:image[]#2"`, "an index beyond the uploaded files is rejected")

		source = strings.Replace(source, `,
    missing:{__fileRef:"request_file:image[]#2",encoding:"base64"}`, "", 1)
		plugin, err = pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
		require.NoError(t, err)
		adaptor = New(plugin)
		adaptor.Init(info)
		body, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		requestBytes, err := io.ReadAll(body)
		require.NoError(t, err)
		var decoded map[string]any
		require.NoError(t, common.Unmarshal(requestBytes, &decoded))
		assert.Equal(t, []any{"request_file:image[]", "request_file:image[]#1"}, decoded["refs"])
		assert.Equal(t, []any{encoded, second}, decoded["images"])
	})
}

func TestTaskAdaptorJSONFilePlaceholderErrors(t *testing.T) {
	tests := []struct {
		name        string
		part        string
		fileSize    int
		globalMB    int
		wantContain string
	}{
		{name: "unknown ref", part: `{__fileRef:"request_file:missing",encoding:"base64"}`, fileSize: 4, wantContain: `unknown file reference "request_file:missing"`},
		{name: "extra key", part: `{__fileRef:"request_file:input_reference",encoding:"base64",extra:true}`, fileSize: 4, wantContain: "invalid file placeholder"},
		{name: "missing encoding", part: `{__fileRef:"request_file:input_reference"}`, fileSize: 4, wantContain: "encoding"},
		{name: "oversize maxBytes", part: `{__fileRef:"request_file:input_reference",encoding:"base64",maxBytes:3}`, fileSize: 4, wantContain: "3 byte limit"},
		{name: "oversize global", part: `{__fileRef:"request_file:input_reference",encoding:"base64"}`, fileSize: 2 << 20, globalMB: 1, wantContain: "1048576 byte limit"},
		{name: "multiple references cap", part: `{a:{__fileRef:"request_file:input_reference",encoding:"base64"},b:{__fileRef:"request_file:input_reference",encoding:"base64"}}`, fileSize: 700 << 10, globalMB: 1, wantContain: "1048576 byte limit"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.globalMB > 0 {
				previous := constant.MaxFileDownloadMB
				constant.MaxFileDownloadMB = testCase.globalMB
				t.Cleanup(func() { constant.MaxFileDownloadMB = previous })
			}
			source := strings.Replace(`
export const meta = {apiVersion:1,key:"json-inline-err",name:"JSON Inline Err",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task"};
export function buildSubmitRequest() { return {url:"https://provider.example/submit",body:PLACEHOLDER}; }
export function parseSubmitResponse(){return {taskId:"1"}} export function buildQueryRequest(){return {url:"https://example.com"}} export function parseTaskResult(){return {status:"SUCCESS"}}
`, "PLACEHOLDER", testCase.part, 1)
			plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
			require.NoError(t, err)
			adaptor := New(plugin)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
			adaptor.Init(info)
			c := newMultipartFileContext(t, "input_reference", "ref.bin", "application/octet-stream", bytes.Repeat([]byte("x"), testCase.fileSize))
			c.Set("task_request", map[string]any{"prompt": "p"})
			_, err = adaptor.BuildRequestBody(c, info)
			require.Error(t, err)
			assert.Contains(t, err.Error(), testCase.wantContain)
		})
	}
}

func newMultipartFileContext(t *testing.T, field, filename, contentType string, content []byte) *gin.Context {
	t.Helper()
	var input bytes.Buffer
	writer := multipart.NewWriter(&input)
	part, err := writer.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="` + field + `"; filename="` + filename + `"`},
		"Content-Type":        {contentType},
	})
	require.NoError(t, err)
	_, err = part.Write(content)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewReader(input.Bytes()))
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	return c
}

func TestTaskAdaptorDoesNotEmitInjectedMultipartDispositionHeaders(t *testing.T) {
	tests := []struct {
		name string
		part string
	}{
		{name: "part name", part: `{name:"prompt\r\nX-Injected: yes",value:"hello"}`},
		{name: "filename", part: `{name:"input_reference",fileRef:"request_file:input_reference",filename:"safe.png\r\nX-Injected: yes"}`},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			source := strings.Replace(`
export const meta = {apiVersion:1,key:"multipart-safe",name:"Multipart Safe",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) { return {url:ctx.baseUrl+"/submit",bodyType:"multipart",parts:[PART]}; }
export function parseSubmitResponse(){return {taskId:"1"}} export function buildQueryRequest(){return {}} export function parseTaskResult(){return {status:"SUCCESS"}}
`, "PART", testCase.part, 1)
			plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
			require.NoError(t, err)
			adaptor := New(plugin)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
			adaptor.Init(info)
			var input bytes.Buffer
			writer := multipart.NewWriter(&input)
			file, err := writer.CreateFormFile("input_reference", "input.png")
			require.NoError(t, err)
			_, err = file.Write([]byte("image"))
			require.NoError(t, err)
			require.NoError(t, writer.Close())
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewReader(input.Bytes()))
			c.Request.Header.Set("Content-Type", writer.FormDataContentType())
			c.Set("task_request", map[string]any{"model": "m"})

			body, buildErr := adaptor.BuildRequestBody(c, info)
			if buildErr != nil {
				assert.Contains(t, buildErr.Error(), "multipart")
				return
			}
			encoded, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.NotContains(t, string(encoded), "\r\nX-Injected: yes")
		})
	}
}

func TestTaskAdaptorRejectsPostDistributionEndpointModelDrift(t *testing.T) {
	source := `
export const meta = {apiVersion:1,key:"endpoint-drift",name:"Endpoint Drift",version:"1.0.0",author:{name:"Test"},models:["claimed-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url:ctx.baseUrl+"/submit",method:"POST",model:"outside-model",rewriteModel:"allowed-upstream-rewrite"};
}

export function parseSubmitResponse(){return {taskId:"1"}}
export function buildQueryRequest(){return {url:"https://example.com"}}
export function parseTaskResult(){return {status:"SUCCESS"}}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"},
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		OriginModelName: "claimed-model",
	}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set("task_request", map[string]any{"model": "claimed-model"})
	c.Set("resolved_task_model", "claimed-model")
	c.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{
		Plugin: plugin,
	})

	taskErr := adaptor.ValidateRequestAndSetAction(c, info)

	require.NotNil(t, taskErr)
	assert.Equal(t, "claimed-model", info.OriginModelName)
	assert.Contains(t, taskErr.Message, "does not match")
}

func TestTaskAdaptorReDecodesFinalCandidateAndRejectsModelDrift(t *testing.T) {
	source := `
export const meta = {apiVersion:1,key:"redecode",name:"Redecode",version:"1.0.0",author:{name:"Test"},models:["claimed-model"],fetchMode:"per_task",protocols:[{name:"openai_responses",supports:["sync","background"]}]};
let calls = 0;
export const protocols = {openai_responses:{decodeRequest:function(ctx){calls++;return {kind:"submit",model:calls === 1 ? ctx.model : "drifted-model",requestBody:ctx.body.value};},renderFinal:function(){return {};}}};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit"}} export function parseSubmitResponse(){return {taskId:"one"}} export function buildQueryRequest(){return {}} export function parseTaskResult(){return {status:"SUCCESS"}}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	protocolContext := pluginruntime.ProtocolRequestContext{
		RouteRequestContext: pluginruntime.RouteRequestContext{Body: map[string]any{"kind": "json", "value": map[string]any{"model": "claimed-model"}}, RequestBody: map[string]any{"model": "claimed-model"}},
		Protocol:            "openai_responses", Model: "claimed-model",
	}
	_, err = plugin.Engine.CallPath(context.Background(), "protocols", []string{"openai_responses", "decodeRequest"}, protocolContext.JSValue())
	require.NoError(t, err)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{Plugin: plugin, Protocol: "openai_responses", Model: "claimed-model"})
	c.Set(pluginruntime.ContextKeyProtocolRequest, protocolContext)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}, OriginModelName: "claimed-model"}
	adaptor := New(plugin)
	adaptor.Init(info)

	taskErr := adaptor.ValidateRequestAndSetAction(c, info)

	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
	assert.Contains(t, taskErr.Message, "pinned model")
}

func TestTaskAdaptorRejectsRendererFromFinalProtocolDecoder(t *testing.T) {
	source := `
export const meta = {apiVersion:1,key:"renderer-reject",name:"Renderer Reject",version:"1.0.0",author:{name:"Test"},models:["claimed-model"],fetchMode:"per_task",protocols:[{name:"openai_responses",supports:["sync","background"]}]};
export const protocols = {openai_responses:{decodeRequest:function(ctx){return {kind:"submit",model:ctx.model,requestBody:ctx.body.value,renderer:"legacy"};},renderFinal:function(){return {};}}};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit"}} export function parseSubmitResponse(){return {taskId:"one"}} export function buildQueryRequest(){return {}} export function parseTaskResult(){return {status:"SUCCESS"}}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	protocolContext := pluginruntime.ProtocolRequestContext{
		RouteRequestContext: pluginruntime.RouteRequestContext{Body: map[string]any{"kind": "json", "value": map[string]any{"model": "claimed-model"}}},
		Protocol:            "openai_responses", Model: "claimed-model",
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{Plugin: plugin, Protocol: "openai_responses", Model: "claimed-model"})
	c.Set(pluginruntime.ContextKeyProtocolRequest, protocolContext)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}, OriginModelName: "claimed-model"}
	adaptor := New(plugin)
	adaptor.Init(info)

	taskErr := adaptor.ValidateRequestAndSetAction(c, info)

	require.NotNil(t, taskErr)
	assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
	assert.Contains(t, taskErr.Message, "must not return renderer")
}

const orderedProtocolPlugin = `
export const meta = {apiVersion:1,key:"ordered",name:"Ordered",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task",requiredCapabilities:["json-order@1"],protocols:[{name:"openai_responses",supports:["sync"]}]};
export const protocols = {openai_responses:{decodeRequest:function(ctx){const b = ctx.body.value; return {kind:"submit",model:ctx.model,requestBody:{model:b.model,state:b.state,questions:b.questions}};},renderFinal:function(){return {};}}};
export function buildSubmitRequest(ctx){const b = ctx.requestBody; return {url:ctx.baseUrl+"/submit",body:{model:b.model,state:b.state,questions:b.questions}}}
export function parseSubmitResponse(){return {taskId:"one"}} export function buildQueryRequest(){return {}} export function parseTaskResult(){return {status:"SUCCESS"}}
`

// A plugin declaring json-order@1 forwards the members in the order the client
// sent them, through the final decode, the request body hooks receive and the
// upstream body; other plugins keep the host codec's sorted encoding.
func TestTaskAdaptorJSONOrderCapability(t *testing.T) {
	service.InitHttpClient()
	client := `{"model":"m","state":{"zeta":"1","alpha":"2","mid":"&<>"},"questions":{"q2":{"type":"noul"},"q1":{"type":"noul"}}}`
	undeclared := strings.Replace(orderedProtocolPlugin, `requiredCapabilities:["json-order@1"],`, "", 1)
	cases := []struct {
		name   string
		source string
		client string
		want   string
	}{
		{name: "declared keeps the client's order", source: orderedProtocolPlugin, client: client,
			want: `{"model":"m","state":{"zeta":"1","alpha":"2","mid":"&<>"},"questions":{"q2":{"type":"noul"},"q1":{"type":"noul"}}}`},
		{name: "undeclared stays sorted", source: undeclared, client: client,
			want: `{"model":"m","questions":{"q1":{"type":"noul"},"q2":{"type":"noul"}},"state":{"alpha":"2","mid":"\u0026\u003c\u003e","zeta":"1"}}`},
		{name: "declared keeps nested criteria with JavaScript numeric key order", source: orderedProtocolPlugin,
			client: `{"model":"m","state":{"10":"ten","2":"two","z":"<>&图像","a":[{"last":1,"first":2}]},"questions":{"q2":{"criteria":{"zeta":true,"alpha":false},"type":"noul"},"q1":{"type":"noul"}}}`,
			want:   `{"model":"m","state":{"2":"two","10":"ten","z":"<>&图像","a":[{"last":1,"first":2}]},"questions":{"q2":{"criteria":{"zeta":true,"alpha":false},"type":"noul"},"q1":{"type":"noul"}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			received := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, readErr := io.ReadAll(r.Body)
				if readErr != nil {
					http.Error(w, readErr.Error(), http.StatusInternalServerError)
					return
				}
				received <- string(raw)
				_, _ = w.Write([]byte(`{"accepted":true}`))
			}))
			defer server.Close()
			plugin, err := pluginruntime.NewRegistry().Register(tc.source, pluginruntime.Options{})
			require.NoError(t, err)
			var value any
			require.NoError(t, common.Unmarshal([]byte(tc.client), &value))
			protocolContext := pluginruntime.ProtocolRequestContext{
				RouteRequestContext: pluginruntime.RouteRequestContext{Body: map[string]any{"kind": "json", "value": value}, BodyText: json.RawMessage(tc.client)},
				Protocol:            "openai_responses", Model: "m",
			}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
			c.Set(pluginruntime.ContextKeyPinnedEndpoint, pluginruntime.PinnedEndpoint{Plugin: plugin, Protocol: "openai_responses", Model: "m"})
			c.Set(pluginruntime.ContextKeyProtocolRequest, protocolContext)
			info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}, OriginModelName: "m"}
			adaptor := New(plugin)
			adaptor.Init(info)

			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
			body, err := adaptor.BuildRequestBody(c, info)
			require.NoError(t, err)
			raw, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.Equal(t, tc.want, string(raw))
			// Re-reading a cached submission must keep the same text. Check
			// the bytes accepted by the upstream, beyond the local reader.
			repeated, err := adaptor.BuildRequestBody(c, info)
			require.NoError(t, err)
			resp, err := adaptor.DoRequest(c, info, repeated)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			assert.Equal(t, tc.want, <-received)
		})
	}
}

func TestTaskAdaptorBuildContentRequestHookAndMissingFallback(t *testing.T) {
	source := strings.Replace(mockPlugin, `export function listArtifacts() { return []; }
export function buildContentRequest() { throw new Error("artifact_not_found"); }`, `export function listArtifacts(task) { return [{key: "video", type: "video", mimeType: "video/mp4"}]; }
export function buildContentRequest(ctx) {
  if (ctx.data.id !== "raw-upstream" || ctx.upstreamTaskId !== "upstream-task" || ctx.producerVersion !== "0.9.0") throw new Error("bad task context");
  return {url: ctx.baseUrl + "/content/" + ctx.artifactKey, method: ctx.clientRequest.method, headers: {"X-Content": "plugin"}};
}`, 1)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example", ApiKey: "key"}})
	taskData, err := common.Marshal(map[string]any{"id": "raw-upstream"})
	require.NoError(t, err)
	task := &model.Task{
		TaskID: "task-public", Status: model.TaskStatusSuccess, Data: taskData,
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "upstream-task",
			Execution: &model.TaskExecutionSnapshot{TaskPlugin: &model.TaskPluginSnapshot{
				Version: "0.9.0",
			}},
		},
	}
	artifacts, err := adaptor.ListArtifacts(task)
	require.NoError(t, err)
	require.Equal(t, []channel.TaskArtifact{{Key: "video", Type: "video", MimeType: "video/mp4"}}, artifacts)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	artifacts, err = adaptor.ListArtifactsWithContext(canceled, task)
	require.ErrorIs(t, err, context.Canceled)
	assert.Nil(t, artifacts)
	descriptor, err := adaptor.BuildContentRequest(t.Context(), task, "video", channel.TaskArtifactClientRequest{Method: http.MethodHead})
	require.NoError(t, err)
	require.NotNil(t, descriptor)
	assert.Equal(t, "https://provider.example/content/video", descriptor.URL)
	assert.Equal(t, http.MethodHead, descriptor.Method)
	assert.Equal(t, "plugin", descriptor.Headers["X-Content"])

	withoutHook, err := pluginruntime.NewRegistry().Register(`
export const meta = {apiVersion:1,key:"no-artifacts",name:"No Artifacts",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task"};
export function buildSubmitRequest(){return {url:"https://provider.example"};}
export function parseSubmitResponse(){return {taskId:"1"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`, pluginruntime.Options{})
	require.NoError(t, err)
	fallback := New(withoutHook)
	fallback.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}})
	artifacts, err = fallback.ListArtifacts(&model.Task{})
	require.NoError(t, err)
	assert.Nil(t, artifacts)
	descriptor, err = fallback.BuildContentRequest(t.Context(), &model.Task{}, "video", channel.TaskArtifactClientRequest{Method: http.MethodGet})
	require.NoError(t, err)
	assert.Nil(t, descriptor)
}

func TestTaskAdaptorRejectsInvalidArtifactProjection(t *testing.T) {
	testCases := []struct {
		name       string
		projection string
	}{
		{name: "duplicate key", projection: `[{key:"video",type:"video"},{key:"video",type:"video"}]`},
		{name: "array index identity", projection: `[{key:"video",type:"video",index:0}]`},
		{name: "upstream url", projection: `[{key:"video",type:"video",url:"https://cdn.example/video.mp4"}]`},
		{name: "invalid key", projection: `[{key:"video/0",type:"video"}]`},
		{name: "unsupported type", projection: `[{key:"video",type:"text"}]`},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			source := strings.Replace(mockPlugin, `export function listArtifacts() { return []; }
export function buildContentRequest() { throw new Error("artifact_not_found"); }`, `export function listArtifacts() { return `+testCase.projection+`; }
export function buildContentRequest(ctx) { return {url:ctx.baseUrl+"/content",method:"GET"}; }
`, 1)
			plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
			require.NoError(t, err)
			adaptor := New(plugin)
			_, err = adaptor.ListArtifacts(&model.Task{TaskID: "task", Status: model.TaskStatusSuccess, Data: []byte(`{}`)})
			require.Error(t, err)
		})
	}
}

func TestTaskAdaptorAllowsExplicitCredentiallessCDNRequest(t *testing.T) {
	source := strings.Replace(mockPlugin, `export function listArtifacts() { return []; }
export function buildContentRequest() { throw new Error("artifact_not_found"); }`, `export function listArtifacts() { return [{key:"video",type:"video"}]; }
export function buildContentRequest(ctx) { return {url:"https://cdn.example/video.mp4",method:ctx.clientRequest.method,credentialless:true}; }
`, 1)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}})
	descriptor, err := adaptor.BuildContentRequest(
		t.Context(),
		&model.Task{TaskID: "task", Data: []byte(`{}`)},
		"video",
		channel.TaskArtifactClientRequest{Method: http.MethodGet},
	)
	require.NoError(t, err)
	require.NotNil(t, descriptor)
	assert.True(t, descriptor.Credentialless)
	assert.Equal(t, "https://cdn.example/video.mp4", descriptor.URL)
}

func TestTaskAdaptorHookFetchReachesRequestHostsOnly(t *testing.T) {
	service.InitHttpClient()
	extra := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"from":"extra"}`))
	}))
	defer extra.Close()
	base := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/info":
			assert.Equal(t, "Bearer key", r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"from":"base"}`))
		case "/moved":
			http.Redirect(w, r, extra.URL+"/elsewhere", http.StatusFound)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer base.Close()
	source := strings.Replace(mockPlugin, `fetchMode: "per_task",`, `fetchMode: "per_task", allowedHosts: ["`+strings.TrimPrefix(extra.URL, "http://")+`"],`, 1)
	source = strings.Replace(source, `export function listArtifacts() { return []; }
export function buildContentRequest() { throw new Error("artifact_not_found"); }`, `export function listArtifacts() { return [{key: "video", type: "video"}]; }
export function buildContentRequest(ctx) {
  const base = utils.fetch({url: ctx.baseUrl + "/info", headers: {Authorization: "Bearer " + ctx.apiKey}});
  const extra = utils.fetch({url: "http://" + meta.allowedHosts[0] + "/info"});
  const moved = utils.fetch({url: ctx.baseUrl + "/moved"});
  let denied = "";
  try { utils.fetch({url: "https://other.example/info"}); } catch (e) { denied = e.message; }
  return {url: ctx.baseUrl + "/content", method: "GET", headers: {
    "X-Base": base.body.from, "X-Extra": extra.body.from, "X-Moved": moved.status + " " + moved.headers.Location, "X-Denied": denied,
  }};
}`, 1)
	source = strings.Replace(source, `render: function(ctx, task) { return {id: task.task_id, status: "completed"}; }`,
		`render: function(ctx, task) { return utils.fetch({url: "https://provider.example/info"}).body; }`, 1)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: base.URL, ApiKey: "key"}})

	descriptor, err := adaptor.BuildContentRequest(t.Context(), &model.Task{TaskID: "task", Data: []byte(`{}`)}, "video", channel.TaskArtifactClientRequest{Method: http.MethodGet})
	require.NoError(t, err)
	require.NotNil(t, descriptor)
	assert.Equal(t, map[string]string{
		"X-Base":   "base",
		"X-Extra":  "extra",
		"X-Moved":  "302 " + extra.URL + "/elsewhere",
		"X-Denied": `utils.fetch to other.example failed: plugin request host "other.example" is not allowed`,
	}, descriptor.Headers)

	// Renderers run on every client read and may not fetch.
	_, err = adaptor.ConvertToOpenAIVideo(&model.Task{TaskID: "task_public", Status: model.TaskStatusSuccess})
	assert.ErrorContains(t, err, "utils.fetch is not available in protocols.openai_video.render")
}

func TestTaskAdaptorHookFetchBoundsResponseBody(t *testing.T) {
	service.InitHttpClient()
	source := strings.Replace(mockPlugin, `export function buildContentRequest() { throw new Error("artifact_not_found"); }`, `export function buildContentRequest(ctx) {
  const response = utils.fetch({url: ctx.baseUrl + "/info"});
  return {url: ctx.baseUrl + "/content", headers: {"X-Length": String(response.body.length)}};
}`, 1)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	for _, tc := range []struct {
		name string
		size int
	}{
		{"at the limit", pluginruntime.MaxFetchBodyBytes},
		{"above the limit", pluginruntime.MaxFetchBodyBytes + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, strings.Repeat("x", tc.size))
			}))
			defer server.Close()
			adaptor := New(plugin)
			adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL}})
			descriptor, err := adaptor.BuildContentRequest(t.Context(), &model.Task{TaskID: "task", Data: []byte(`{}`)}, "video", channel.TaskArtifactClientRequest{Method: http.MethodGet})
			if tc.size > pluginruntime.MaxFetchBodyBytes {
				require.ErrorContains(t, err, "exceeds 1048576 bytes")
				assert.Nil(t, descriptor)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, descriptor)
			assert.Equal(t, "1048576", descriptor.Headers["X-Length"])
		})
	}
}

func TestTaskAdaptorHookFetchCancellationStopsBodyRead(t *testing.T) {
	service.InitHttpClient()
	entered, stopped := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
		close(entered)
		<-r.Context().Done()
		close(stopped)
	}))
	defer server.Close()
	source := strings.Replace(mockPlugin, `export function buildContentRequest() { throw new Error("artifact_not_found"); }`, `export function buildContentRequest(ctx) {
  utils.fetch({url: ctx.baseUrl + "/slow"});
  return {url: ctx.baseUrl + "/content"};
}`, 1)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL}})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	finished := make(chan error, 1)
	go func() {
		_, err := adaptor.BuildContentRequest(ctx, &model.Task{TaskID: "task", Data: []byte(`{}`)}, "video", channel.TaskArtifactClientRequest{Method: http.MethodGet})
		finished <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the hook never reached the response reader")
	}
	cancel()
	select {
	case err := <-finished:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("the canceled hook did not return")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the upstream response read was not canceled")
	}
}

func TestTaskQueryDoesNotFollowRedirectsOrLeakCredentials(t *testing.T) {
	service.InitHttpClient()
	fetchSetting := system_setting.GetFetchSetting()
	originalSetting := *fetchSetting
	t.Cleanup(func() {
		*fetchSetting = originalSetting
	})
	fetchSetting.AllowPrivateIp = true
	fetchSetting.AllowedPorts = []string{"1-65535"}
	const source = `
export const meta = {apiVersion:1,key:"redirect-guard",name:"Redirect Guard",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"batch"};
export function buildSubmitRequest(ctx) {return {url:ctx.baseUrl+"/submit"};}
export function parseSubmitResponse() {return {taskId:"task"};}
export function buildQueryRequest(ctx) {return ctx.state;}
export function parseTaskResult() {return {status:"SUCCESS"};}
export function buildBatchQueryRequest(ctx,tasks) {return tasks[0].state;}
export function parseBatchResult() {return [];}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)

	var targetHits int
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits++
		_, _ = w.Write([]byte(`{"status":"SUCCESS"}`))
	}))
	defer target.Close()

	for _, status := range []int{http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		for _, batch := range []bool{false, true} {
			t.Run(fmt.Sprintf("status=%d/batch=%t", status, batch), func(t *testing.T) {
				targetHits = 0
				origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					http.Redirect(w, r, target.URL+"/leaked", status)
				}))
				defer origin.Close()

				descriptor := map[string]any{
					"url":    origin.URL + "/query",
					"method": http.MethodPost,
					"headers": map[string]string{
						"Authorization":       "Bearer channel-secret",
						"X-API-Key":           "channel-secret",
						"X-Vendor-Credential": "channel-secret",
					},
					"body": `{"ids":["task"]}`,
				}
				state, marshalErr := common.Marshal(descriptor)
				require.NoError(t, marshalErr)
				task := &model.Task{TaskID: "task", PrivateData: model.TaskPrivateData{PluginState: state}}

				var resp *http.Response
				var fetchErr error
				if batch {
					resp, fetchErr = adaptor.FetchBatchTasks(origin.URL, "channel-secret", []*model.Task{task}, "")
				} else {
					resp, fetchErr = adaptor.FetchTask(origin.URL, "channel-secret", task, "")
				}
				require.NoError(t, fetchErr)
				require.NotNil(t, resp)
				assert.Equal(t, status, resp.StatusCode)
				require.NoError(t, resp.Body.Close())
				assert.Zero(t, targetHits, "task query must not follow redirect or forward credentials")
			})
		}
	}

	// Verify the shared HTTP client keeps its redirect behavior intact.
	sharedOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/ok", http.StatusFound)
	}))
	defer sharedOrigin.Close()
	targetHits = 0
	resp, err := service.GetHttpClient().Get(sharedOrigin.URL + "/check")
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, 1, targetHits)
}

func TestTaskAdaptorMapsJSContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/submit":
			assert.Equal(t, "submit", r.Header.Get("X-Plugin"))
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			assert.JSONEq(t, `{"prompt":"hello"}`, string(body))
			_, _ = w.Write([]byte(`{"id":"upstream-1"}`))
		case "/tasks/upstream-1":
			assert.Equal(t, "query", r.Header.Get("X-Plugin"))
			_, _ = w.Write([]byte(`{"id":"upstream-1","url":"https://cdn.example/video.mp4"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	registry := pluginruntime.NewRegistry()
	plugin, err := registry.Register(mockPlugin, pluginruntime.Options{Key: "mock-task", Version: "1.0.0"})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL, ApiKey: "secret"}, OriginModelName: "client-model", TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_public"}}
	adaptor.Init(info)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "hello"})
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
	assert.Equal(t, "text_to_video", info.Action)
	assert.Equal(t, "mock-v1", info.OriginModelName)
	assert.Equal(t, "mock-upstream", info.UpstreamModelName)
	assert.Equal(t, []string{"mock-v1"}, adaptor.GetModelList())
	assert.Equal(t, "Mock Task", adaptor.GetChannelName())
	assert.Equal(t, map[string]float64{"seconds": 5}, adaptor.EstimateBilling(c, info))

	requestBody, err := adaptor.BuildRequestBody(c, info)
	require.NoError(t, err)
	url, err := adaptor.BuildRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, server.URL+"/submit", url)
	req := httptest.NewRequest(http.MethodPost, url, nil)
	require.NoError(t, adaptor.BuildRequestHeader(c, req, info))
	assert.Equal(t, "submit", req.Header.Get("X-Plugin"))

	resp, err := adaptor.DoRequest(c, info, requestBody)
	require.NoError(t, err)
	parsed, taskErr := adaptor.ParseResponse(c, resp, info)
	require.Nil(t, taskErr)
	require.NotNil(t, parsed)
	assert.Equal(t, "upstream-1", parsed.UpstreamTaskID)
	assert.JSONEq(t, `{"accepted":true,"status":200}`, string(parsed.TaskData))
	assert.Nil(t, parsed.ClientResponse)
	assert.Empty(t, recorder.Body.String(), "response parsing must not write before the durable task barrier")
	assert.Equal(t, map[string]float64{"seconds": 7}, adaptor.AdjustBillingOnSubmit(info, []byte(`{"seconds":7}`)))

	queryResp, err := adaptor.FetchTask(server.URL, "secret", &model.Task{
		Action:      info.Action,
		PrivateData: model.TaskPrivateData{UpstreamTaskID: parsed.UpstreamTaskID},
	}, "")
	require.NoError(t, err)
	queryBody, err := io.ReadAll(queryResp.Body)
	require.NoError(t, err)
	require.NoError(t, queryResp.Body.Close())
	result, err := adaptor.ParseTaskResult(&model.Task{}, queryResp, queryBody)
	require.NoError(t, err)
	assert.Equal(t, "SUCCESS", result.Status)
	assert.Equal(t, "https://cdn.example/video.mp4", result.Url)
	assert.Zero(t, adaptor.AdjustBillingOnComplete(&model.Task{}, result))
	assert.Equal(t, 23, result.TotalTokens)

	rendered, err := adaptor.ConvertToOpenAIVideo(&model.Task{TaskID: "task_public", Status: model.TaskStatusSuccess})
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"id":"task_public",
		"object":"video",
		"model":"",
		"status":"completed",
		"progress":0,
		"created_at":0
	}`, string(rendered))
	_, err = plugin.Engine.Export(context.Background(), "meta")
	require.NoError(t, err)
}

func TestTaskAdaptorHeaderOverrides(t *testing.T) {
	service.InitHttpClient()
	source := strings.ReplaceAll(mockPlugin, `"X-Plugin":`, `"Authorization": "plugin-default", "X-Plugin":`)
	source += `
export function buildBatchQueryRequest(ctx) {
  return {url: ctx.baseUrl + "/batch", method: "POST", headers: {Authorization: "plugin-default", "X-Plugin": "batch"}, body: {}};
}
export function parseBatchResult() { return {}; }
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	overrides := map[string]any{
		"X-API-Key":     "{api_key}",
		"Authorization": "Custom {api_key}",
		"X-Plugin":      "configured",
		"Host":          "upstream.example",
		"*":             true,
		"re:^X-Trace-":  true,
		"X-Client":      "{client_header:X-Trace-Id}",
	}
	for _, mode := range []string{"submit", "poll", "batch"} {
		for _, tc := range []struct {
			name    string
			headers map[string]any
			invalid bool
		}{
			{name: "plugin defaults"},
			{name: "channel overrides", headers: overrides},
			{name: "invalid header value", headers: map[string]any{"X-API-Key": "key\r\nInjected: value"}, invalid: true},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				received := make(chan *http.Request, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					received <- r.Clone(r.Context())
					_, _ = w.Write([]byte(`{}`))
				}))
				defer server.Close()
				info := &relaycommon.RelayInfo{
					ChannelMeta: &relaycommon.ChannelMeta{
						ChannelBaseUrl:  server.URL,
						ApiKey:          "channel-key",
						HeadersOverride: tc.headers,
					},
					TaskRelayInfo: &relaycommon.TaskRelayInfo{},
				}
				adaptor := New(plugin)
				adaptor.Init(info)
				task := &model.Task{PrivateData: model.TaskPrivateData{UpstreamTaskID: "task-1", Key: "task-key"}}
				var resp *http.Response
				var requestErr error
				wantKey := "channel-key"
				wantPlugin := "submit"
				switch mode {
				case "submit":
					c, _ := gin.CreateTestContext(httptest.NewRecorder())
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
					c.Request.Header.Set("X-Trace-Id", "client-trace")
					c.Request.Header.Set("X-API-Key", "client-key")
					c.Request.Header.Set("Authorization", "client-authorization")
					c.Request.Header.Set("Cookie", "client-session")
					c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "hello"})
					body, err := adaptor.BuildRequestBody(c, info)
					require.NoError(t, err)
					resp, requestErr = adaptor.DoRequest(c, info, body)
				case "poll":
					wantKey, wantPlugin = "task-key", "query"
					resp, requestErr = adaptor.FetchTask(server.URL, "argument-key", task, "")
				case "batch":
					wantKey, wantPlugin = "batch-key", "batch"
					resp, requestErr = adaptor.FetchBatchTasks(server.URL, "batch-key", []*model.Task{task}, "")
				}
				if resp != nil {
					t.Cleanup(func() { _ = resp.Body.Close() })
				}
				if tc.invalid {
					require.Error(t, requestErr)
					assert.Nil(t, resp)
					assert.Empty(t, received, "invalid configuration must reject the descriptor request before sending it")
					return
				}
				require.NoError(t, requestErr)
				require.NotNil(t, resp)
				assert.Equal(t, http.StatusOK, resp.StatusCode)
				require.Len(t, received, 1)
				request := <-received
				assert.Empty(t, request.Header.Get("Cookie"))
				if tc.headers == nil {
					assert.Equal(t, wantPlugin, request.Header.Get("X-Plugin"))
					assert.Equal(t, "plugin-default", request.Header.Get("Authorization"))
					assert.Empty(t, request.Header.Get("X-API-Key"))
				} else {
					assert.Equal(t, "configured", request.Header.Get("X-Plugin"))
					assert.Equal(t, wantKey, request.Header.Get("X-API-Key"))
					assert.Equal(t, "Custom "+wantKey, request.Header.Get("Authorization"))
					assert.Equal(t, "upstream.example", request.Host)
					wantClient := ""
					if mode == "submit" {
						wantClient = "client-trace"
					}
					assert.Equal(t, wantClient, request.Header.Get("X-Client"))
					assert.Equal(t, wantClient, request.Header.Get("X-Trace-Id"))
					assert.Equal(t, "{api_key}", tc.headers["X-API-Key"], "resolving credentials must not mutate channel configuration")
				}
				assert.Equal(t, "channel-key", info.ApiKey, "polling must not change shared channel credentials")
			})
		}
	}

	t.Run("submit/invalid placeholder fails pre-send", func(t *testing.T) {
		received := make(chan *http.Request, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			received <- r.Clone(r.Context())
			_, _ = w.Write([]byte(`{}`))
		}))
		defer server.Close()
		info := &relaycommon.RelayInfo{
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:  server.URL,
				ApiKey:          "channel-key",
				HeadersOverride: map[string]any{"X-Client": "{client_header:}"},
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		adaptor := New(plugin)
		adaptor.Init(info)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "hello"})
		body, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		resp, requestErr := adaptor.DoRequest(c, info, body)
		if resp != nil {
			t.Cleanup(func() { _ = resp.Body.Close() })
		}
		require.Error(t, requestErr)
		var notSentErr *channel.TaskRequestNotSentError
		assert.ErrorAs(t, requestErr, &notSentErr, "invalid submit placeholder must return TaskRequestNotSentError")
		assert.Nil(t, resp)
		assert.Empty(t, received)
	})
}

func TestTaskAdaptorPreservesSoraVideoResponseFields(t *testing.T) {
	source, err := plugins.Source("sora")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)

	for _, tc := range []struct {
		status model.TaskStatus
		want   string
	}{
		{model.TaskStatusInProgress, "in_progress"},
		{model.TaskStatusSuccess, "completed"},
		{model.TaskStatusFailure, "failed"},
	} {
		t.Run(string(tc.status), func(t *testing.T) {
			task := &model.Task{
				TaskID:      "task_public",
				Status:      tc.status,
				Progress:    "42%",
				CreatedAt:   100,
				FinishTime:  200,
				Properties:  model.Properties{OriginModelName: "origin-model"},
				PrivateData: model.TaskPrivateData{UpstreamTaskID: "upstream-task-id"},
				Data: []byte(`{
					"id":"upstream-task-id","task_id":"upstream-task-id",
					"object":"provider-video","model":"provider-model",
					"status":"completed","progress":100,"created_at":10,"completed_at":20,
					"url":"https://cdn.example/video.mp4",
					"metadata":{"url":"https://cdn.example/video.mp4","URL":"https://cdn.example/uppercase.mp4"},
					"provider_payload":{"task_id":"upstream-task-id","items":[{"enabled":false,"count":0,"value":null}]},
					"seconds":8,"resolution":"720p","aspect_ratio":"16:9",
					"reference_images":["https://cdn.example/reference.png"],
					"error":{"code":"provider_error","message":"provider rejected request","detail":{"retryable":false}}
				}`),
			}
			rendered, err := adaptor.ConvertToOpenAIVideo(task)
			require.NoError(t, err)

			var fields map[string]any
			require.NoError(t, common.Unmarshal(rendered, &fields))
			assert.Equal(t, "task_public", fields["id"])
			assert.NotContains(t, fields, "task_id")
			assert.Equal(t, "video", fields["object"])
			assert.Equal(t, "origin-model", fields["model"])
			assert.Equal(t, tc.want, fields["status"])
			assert.Equal(t, float64(42), fields["progress"])
			assert.Equal(t, float64(100), fields["created_at"])
			if tc.status == model.TaskStatusSuccess {
				assert.Equal(t, float64(200), fields["completed_at"])
			} else {
				assert.NotContains(t, fields, "completed_at")
			}
			assert.Equal(t, "https://cdn.example/video.mp4", fields["url"])
			assert.Equal(t, map[string]any{
				"url": "https://cdn.example/video.mp4",
				"URL": "https://cdn.example/uppercase.mp4",
			}, fields["metadata"])
			assert.Equal(t, map[string]any{
				"task_id": "task_public",
				"items":   []any{map[string]any{"enabled": false, "count": float64(0), "value": nil}},
			}, fields["provider_payload"])
			assert.Equal(t, float64(8), fields["seconds"])
			assert.Equal(t, "720p", fields["resolution"])
			assert.Equal(t, "16:9", fields["aspect_ratio"])
			assert.Equal(t, []any{"https://cdn.example/reference.png"}, fields["reference_images"])
			assert.Equal(t, map[string]any{
				"code": "provider_error", "message": "provider rejected request",
				"detail": map[string]any{"retryable": false},
			}, fields["error"])
		})
	}
}

func TestTaskAdaptorRejectsNonObjectOpenAIVideoRendererOutput(t *testing.T) {
	for value, message := range map[string]string{
		"null":           "plugin returned an invalid OpenAI video object",
		"undefined":      "plugin returned an invalid OpenAI video object",
		"[]":             "plugin returned an invalid OpenAI video object",
		`"video"`:        "plugin returned an invalid OpenAI video object",
		"42":             "plugin returned an invalid OpenAI video object",
		"false":          "plugin returned an invalid OpenAI video object",
		"{seconds: NaN}": "json: unsupported value: NaN",
		"[Infinity]":     "json: unsupported value: +Inf",
	} {
		t.Run(value, func(t *testing.T) {
			source := strings.Replace(mockPlugin, `return {id: task.task_id, status: "completed"};`, "return "+value+";", 1)
			plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
			require.NoError(t, err)
			_, err = New(plugin).ConvertToOpenAIVideo(&model.Task{TaskID: "task_public"})
			require.EqualError(t, err, message)
		})
	}
}

func TestTaskAdaptorPreservesOpenAIVideoFailureSlotsAndOwnsLifecycle(t *testing.T) {
	source := strings.Replace(mockPlugin, `render: function(ctx, task) { return {id: task.task_id, status: "completed"}; }`, `render: function() { return {id:"provider", object:"provider", model:"provider-model", status:"completed", progress:100, created_at:99, completed_at:20, error:{code:"provider_error",message:"provider rejected request"}}; }`, 1)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	task := &model.Task{
		TaskID:     "task_public",
		Status:     model.TaskStatusFailure,
		FailReason: "provider secret",
		CreatedAt:  10,
		UpdatedAt:  20,
		Properties: model.Properties{OriginModelName: "origin-model"},
	}

	rendered, err := adaptor.ConvertToOpenAIVideo(task)

	require.NoError(t, err)
	assert.JSONEq(t, `{"id":"task_public","object":"video","model":"origin-model","status":"failed","progress":0,"created_at":10,"error":{"message":"provider rejected request","code":"provider_error"}}`, string(rendered))
}

func TestSoraPluginSeedance25FlashFullValidationPipeline(t *testing.T) {
	source, err := plugins.Source("sora")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)

	newJSONContext := func(upstream, payload string) (*TaskAdaptor, *gin.Context, *relaycommon.RelayInfo) {
		adaptor := New(plugin)
		info := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-5-flash",
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelBaseUrl:    "https://upstream.example",
				UpstreamModelName: upstream,
				IsModelMapped:     true,
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		adaptor.Init(info)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		return adaptor, c, info
	}

	t.Run("CA Flash 480p preserves multimodal arrays, integer seconds, and aspect size through ValidateRequestAndSetAction", func(t *testing.T) {
		payload := `{
			"model":"seedance-2-5-flash",
			"operation":"video_multi_ref",
			"omni_reference_task_type":"reference",
			"prompt":"ocean waves",
			"seconds":8,
			"resolution":"480p",
			"size":"16:9",
			"image_urls":["https://cdn.example/a.png"],
			"video_urls":["https://cdn.example/b.mp4"],
			"audio_urls":["https://cdn.example/c.mp3"],
			"output_format":"mp4"
		}`
		adaptor, c, info := newJSONContext("sd2.5-ca-flash-480p", payload)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

		facts, err := adaptor.ExtractUsageFactsValidated(c, info)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"seconds": float64(8), "resolution": "480p"}, facts)

		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(reader)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &sent))
		assert.Equal(t, "sd2.5-ca-flash-480p", sent["model"])
		assert.Equal(t, float64(8), sent["seconds"])
		assert.Equal(t, "480p", sent["resolution"])
		assert.Equal(t, "16:9", sent["aspect_ratio"])
		assert.Equal(t, []any{"https://cdn.example/a.png"}, sent["reference_image_urls"])
		assert.Equal(t, []any{"https://cdn.example/b.mp4"}, sent["reference_video_urls"])
		assert.Equal(t, []any{"https://cdn.example/c.mp3"}, sent["reference_audio_urls"])
		for _, stripped := range []string{"operation", "omni_reference_task_type", "duration", "size", "image_urls", "video_urls", "audio_urls", "output_format"} {
			assert.NotContains(t, sent, stripped)
		}
	})

	t.Run("CA Flash translates first+last frames and omits adaptive ratio locked by frame contracts", func(t *testing.T) {
		payload := `{
			"model":"seedance-2-5-flash",
			"operation":"first_last_frame",
			"prompt":"morph",
			"duration":6,
			"resolution":"480p",
			"aspect_ratio":"adaptive",
			"image_with_roles":[
				{"url":"https://cdn.example/first.png","role":"first_frame"},
				{"url":"https://cdn.example/last.png","role":"last_frame"}
			]
		}`
		adaptor, c, info := newJSONContext("sd2.5-ca-flash-480p", payload)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(reader)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &sent))
		assert.Equal(t, "https://cdn.example/first.png", sent["input_reference"])
		assert.Equal(t, "https://cdn.example/last.png", sent["last_frame"])
		assert.NotContains(t, sent, "aspect_ratio")
		assert.NotContains(t, sent, "image_with_roles")
	})

	t.Run("CA Flash accepts image as single first_frame alias and rejects non-string or conflicting image", func(t *testing.T) {
		payload := `{
			"model":"seedance-2-5-flash",
			"operation":"first_frame",
			"prompt":"animate portrait",
			"duration":5,
			"resolution":"480p",
			"image":"https://cdn.example/first.png"
		}`
		adaptor, c, info := newJSONContext("sd2.5-ca-flash-480p", payload)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(reader)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &sent))
		assert.Equal(t, "https://cdn.example/first.png", sent["input_reference"])
		assert.NotContains(t, sent, "image")

		for _, tc := range []struct {
			name        string
			payload     string
			wantContain string
		}{
			{
				name:        "non-string image",
				payload:     `{"model":"seedance-2-5-flash","prompt":"x","duration":5,"image":["https://cdn.example/a.png"]}`,
				wantContain: "image must be a URL string",
			},
			{
				name:        "image conflicts with input_reference",
				payload:     `{"model":"seedance-2-5-flash","prompt":"x","duration":5,"image":"https://cdn.example/a.png","input_reference":"https://cdn.example/b.png"}`,
				wantContain: "at most one first_frame image is allowed",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				a, ctx, inf := newJSONContext("sd2.5-ca-flash-480p", tc.payload)
				taskErr := a.ValidateRequestAndSetAction(ctx, inf)
				require.NotNil(t, taskErr)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
				assert.Contains(t, taskErr.Message, tc.wantContain)
			})
		}
	})

	t.Run("CA Flash normalizes pixel size 854x480 and rejects invalid payloads end-to-end", func(t *testing.T) {
		adaptor, c, info := newJSONContext("sd2.5-ca-flash-480p", `{"model":"seedance-2-5-flash","prompt":"waves","duration":5,"size":"854x480"}`)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(reader)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &sent))
		assert.Equal(t, "480p", sent["resolution"])
		assert.Equal(t, "16:9", sent["aspect_ratio"])

		tooManyImages := make([]string, 11)
		for i := range tooManyImages {
			tooManyImages[i] = fmt.Sprintf(`"https://cdn.example/%d.png"`, i)
		}
		for _, tc := range []struct {
			name    string
			payload string
		}{
			{"auto duration -1", `{"model":"seedance-2-5-flash","prompt":"x","duration":-1}`},
			{"duration 3", `{"model":"seedance-2-5-flash","prompt":"x","seconds":3}`},
			{"resolution mismatch", `{"model":"seedance-2-5-flash","prompt":"x","duration":5,"resolution":"720p"}`},
			{"empty resolution does not mask invalid quality", `{"model":"seedance-2-5-flash","prompt":"x","duration":5,"resolution":"","quality":"1080p"}`},
			{"adaptive ratio on T2V", `{"model":"seedance-2-5-flash","prompt":"x","duration":5,"aspect_ratio":"adaptive"}`},
			{"video_edit rejected", `{"model":"seedance-2-5-flash","prompt":"x","operation":"video_edit","duration":5,"video_urls":["https://cdn.example/v.mp4"]}`},
			{"non-string image_urls entry", `{"model":"seedance-2-5-flash","prompt":"x","duration":5,"image_urls":[{"url":"https://cdn.example/a.png"}]}`},
			{">10 images", `{"model":"seedance-2-5-flash","prompt":"x","duration":5,"image_urls":[` + strings.Join(tooManyImages, ",") + `]}`},
			{"prompt >10000 chars", `{"model":"seedance-2-5-flash","prompt":"` + strings.Repeat("云", 10001) + `","duration":5}`},
		} {
			t.Run(tc.name, func(t *testing.T) {
				a, ctx, inf := newJSONContext("sd2.5-ca-flash-480p", tc.payload)
				taskErr := a.ValidateRequestAndSetAction(ctx, inf)
				require.NotNil(t, taskErr, tc.name)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			})
		}
	})

	t.Run("multipart upload still enforces Flash validation and SKU resolution lock", func(t *testing.T) {
		buildMultipart := func(fields map[string]string) (*bytes.Buffer, string) {
			var buf bytes.Buffer
			w := multipart.NewWriter(&buf)
			for k, v := range fields {
				require.NoError(t, w.WriteField(k, v))
			}
			part, err := w.CreateFormFile("input_reference", "frame.png")
			require.NoError(t, err)
			_, err = part.Write([]byte("png-bytes"))
			require.NoError(t, err)
			require.NoError(t, w.Close())
			return &buf, w.FormDataContentType()
		}

		// Valid multipart with adaptive ratio and matching 480p succeeds and translates duration -> seconds.
		buf, contentType := buildMultipart(map[string]string{
			"model": "seedance-2-5-flash", "prompt": "cat", "duration": "7", "resolution": "480p", "aspect_ratio": "adaptive",
		})
		adaptor := New(plugin)
		info := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-5-flash",
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://upstream.example", UpstreamModelName: "sd2.5-ca-flash-480p", IsModelMapped: true},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		adaptor.Init(info)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", buf)
		c.Request.Header.Set("Content-Type", contentType)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

		// Mismatched resolution in multipart MUST be rejected instead of bypassing validation.
		badBuf, badCT := buildMultipart(map[string]string{
			"model": "seedance-2-5-flash", "prompt": "cat", "duration": "7", "resolution": "720p",
		})
		badAdaptor := New(plugin)
		badAdaptor.Init(info)
		badCtx, _ := gin.CreateTestContext(httptest.NewRecorder())
		badCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", badBuf)
		badCtx.Request.Header.Set("Content-Type", badCT)
		taskErr := badAdaptor.ValidateRequestAndSetAction(badCtx, info)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
	})

	t.Run("fixed 720p SKU normalizes pixel size/seconds and rejects mismatched resolution or video_extend", func(t *testing.T) {
		adaptor, c, info := newJSONContext("jiuyue-sd25-flash-720p", `{
			"model":"seedance-2-5-flash",
			"operation":"text_to_video",
			"prompt":"city night",
			"duration":10,
			"size":"1280x720",
			"output_format":"mov"
		}`)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
		facts, err := adaptor.ExtractUsageFactsValidated(c, info)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"seconds": float64(10), "resolution": "720p"}, facts)

		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(reader)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &sent))
		assert.Equal(t, "jiuyue-sd25-flash-720p", sent["model"])
		assert.Equal(t, float64(10), sent["seconds"])
		assert.Equal(t, "720p", sent["resolution"])
		assert.Equal(t, "16:9", sent["aspect_ratio"])
		assert.NotContains(t, sent, "operation")
		assert.NotContains(t, sent, "output_format")

		for _, bad := range []string{
			`{"model":"seedance-2-5-flash","prompt":"x","duration":-1}`,
			`{"model":"seedance-2-5-flash","prompt":"x","duration":5,"resolution":"480p"}`,
			`{"model":"seedance-2-5-flash","prompt":"x","operation":"video_extend","duration":5}`,
		} {
			a, ctx, inf := newJSONContext("jiuyue-sd25-flash-720p", bad)
			taskErr := a.ValidateRequestAndSetAction(ctx, inf)
			require.NotNil(t, taskErr, bad)
		}
	})

	t.Run("fixed 480p Flash SKU normalizes pixel size/seconds and rejects mismatched resolution or video_extend", func(t *testing.T) {
		adaptor, c, info := newJSONContext("jiuyue-sd25-flash-480p", `{
			"model":"seedance-2-5-flash",
			"operation":"text_to_video",
			"prompt":"coastal road",
			"duration":6,
			"size":"854x480",
			"output_format":"mp4"
		}`)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
		facts, err := adaptor.ExtractUsageFactsValidated(c, info)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"seconds": float64(6), "resolution": "480p"}, facts)

		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(reader)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &sent))
		assert.Equal(t, "jiuyue-sd25-flash-480p", sent["model"])
		assert.Equal(t, float64(6), sent["seconds"])
		assert.Equal(t, "480p", sent["resolution"])
		assert.Equal(t, "16:9", sent["aspect_ratio"])
		assert.NotContains(t, sent, "operation")
		assert.NotContains(t, sent, "output_format")

		for _, bad := range []string{
			`{"model":"seedance-2-5-flash","prompt":"x","duration":-1}`,
			`{"model":"seedance-2-5-flash","prompt":"x","duration":5,"resolution":"720p"}`,
			`{"model":"seedance-2-5-flash","prompt":"x","operation":"video_extend","duration":5}`,
		} {
			a, ctx, inf := newJSONContext("jiuyue-sd25-flash-480p", bad)
			taskErr := a.ValidateRequestAndSetAction(ctx, inf)
			require.NotNil(t, taskErr, bad)
		}
	})

	newSeedance25Context := func(upstream, payload string) (*TaskAdaptor, *gin.Context, *relaycommon.RelayInfo) {
		adaptor, c, info := newJSONContext(upstream, payload)
		info.OriginModelName = "seedance-2-5"
		return adaptor, c, info
	}

	t.Run("fixed 480p Seedance 2.5 SKU preserves multimodal images/audio and rejects 720p or -1", func(t *testing.T) {
		adaptor, c, info := newSeedance25Context("BT-2.5-480p", `{
			"model":"seedance-2-5",
			"operation":"video_multi_ref",
			"prompt":"lantern festival",
			"duration":10,
			"aspect_ratio":"9:16",
			"images":["https://cdn.example/ref.png"],
			"audio_urls":["https://cdn.example/bgm.mp3"]
		}`)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
		facts, err := adaptor.ExtractUsageFactsValidated(c, info)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"seconds": float64(10), "resolution": "480p"}, facts)

		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(reader)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &sent))
		assert.Equal(t, "BT-2.5-480p", sent["model"])
		assert.Equal(t, float64(10), sent["seconds"])
		assert.Equal(t, "480p", sent["resolution"])
		assert.Equal(t, "9:16", sent["aspect_ratio"])
		assert.Equal(t, []any{"https://cdn.example/ref.png"}, sent["images"])
		assert.Equal(t, []any{"https://cdn.example/bgm.mp3"}, sent["audio_urls"])
		assert.NotContains(t, sent, "operation")

		for _, bad := range []string{
			`{"model":"seedance-2-5","prompt":"x","duration":-1}`,
			`{"model":"seedance-2-5","prompt":"x","duration":10,"resolution":"720p"}`,
		} {
			a, ctx, inf := newSeedance25Context("BT-2.5-480p", bad)
			taskErr := a.ValidateRequestAndSetAction(ctx, inf)
			require.NotNil(t, taskErr, bad)
		}
	})

	t.Run("fixed 1080p Seedance 2.5 Plus SKU normalizes 1920x1080 and preserves multimodal refs", func(t *testing.T) {
		adaptor, c, info := newSeedance25Context("sd-2.5-1080p-plus", `{
			"model":"seedance-2-5",
			"operation":"video_multi_ref",
			"prompt":"rainy street",
			"duration":8,
			"size":"1920x1080",
			"images":["https://cdn.example/ref.png"],
			"video_urls":["https://cdn.example/clip.mp4"],
			"audio_urls":["https://cdn.example/voice.mp3"]
		}`)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
		facts, err := adaptor.ExtractUsageFactsValidated(c, info)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"seconds": float64(8), "resolution": "1080p"}, facts)

		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(reader)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &sent))
		assert.Equal(t, "sd-2.5-1080p-plus", sent["model"])
		assert.Equal(t, float64(8), sent["seconds"])
		assert.Equal(t, "1080p", sent["resolution"])
		assert.Equal(t, "16:9", sent["aspect_ratio"])
		assert.Equal(t, []any{"https://cdn.example/ref.png"}, sent["images"])
		assert.Equal(t, []any{"https://cdn.example/clip.mp4"}, sent["video_urls"])
		assert.Equal(t, []any{"https://cdn.example/voice.mp3"}, sent["audio_urls"])

		for _, bad := range []string{
			`{"model":"seedance-2-5","prompt":"x","duration":-1}`,
			`{"model":"seedance-2-5","prompt":"x","duration":8,"resolution":"720p"}`,
		} {
			a, ctx, inf := newSeedance25Context("sd-2.5-1080p-plus", bad)
			taskErr := a.ValidateRequestAndSetAction(ctx, inf)
			require.NotNil(t, taskErr, bad)
		}

		// Direct fixed-res route also maps req.image -> input_reference and blocks invalid/conflicting image fields.
		imgAd, imgCtx, imgInfo := newSeedance25Context("sd-2.5-1080p-plus", `{
			"model":"seedance-2-5",
			"prompt":"direct first frame",
			"duration":6,
			"image":"  https://cdn.example/first.png  "
		}`)
		require.Nil(t, imgAd.ValidateRequestAndSetAction(imgCtx, imgInfo))
		imgReader, err := imgAd.BuildRequestBody(imgCtx, imgInfo)
		require.NoError(t, err)
		imgBytes, err := io.ReadAll(imgReader)
		require.NoError(t, err)
		var imgSent map[string]any
		require.NoError(t, common.Unmarshal(imgBytes, &imgSent))
		assert.Equal(t, "https://cdn.example/first.png", imgSent["input_reference"])
		assert.NotContains(t, imgSent, "image")

		for _, tc := range []struct {
			name        string
			payload     string
			wantContain string
		}{
			{
				name:        "non-string image on fixed-res route",
				payload:     `{"model":"seedance-2-5","prompt":"x","duration":6,"image":["https://cdn.example/a.png"]}`,
				wantContain: "image must be a URL string",
			},
			{
				name:        "image conflicts with input_reference on fixed-res route",
				payload:     `{"model":"seedance-2-5","prompt":"x","duration":6,"image":"https://cdn.example/a.png","input_reference":"https://cdn.example/b.png"}`,
				wantContain: "at most one first_frame image is allowed",
			},
			{
				name:        "image conflicts with image_with_roles first_frame on fixed-res route",
				payload:     `{"model":"seedance-2-5","prompt":"x","duration":6,"image":"https://cdn.example/a.png","image_with_roles":[{"url":"https://cdn.example/b.png","role":"first_frame"}]}`,
				wantContain: "at most one first_frame image is allowed",
			},
		} {
			a, ctx, inf := newSeedance25Context("sd-2.5-1080p-plus", tc.payload)
			taskErr := a.ValidateRequestAndSetAction(ctx, inf)
			require.NotNil(t, taskErr, tc.name)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			assert.Contains(t, taskErr.Message, tc.wantContain)
		}
	})

	t.Run("sd-2.5-720p-pro-cx fixed-resolution route maps video_multi_ref and rejects mismatched resolution", func(t *testing.T) {
		payload := `{
			"model":"seedance-2-5",
			"group":"seedance-2-5-720p-plus",
			"operation":"video_multi_ref",
			"omni_reference_task_type":"reference",
			"prompt":"smooth motion",
			"seconds":"10",
			"resolution":"720p",
			"aspect_ratio":"9:16",
			"images":["https://cdn.example/a.png"],
			"video_urls":["https://cdn.example/b.mp4"]
		}`
		adaptor, c, info := newSeedance25Context("sd-2.5-720p-pro-cx", payload)
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

		facts, err := adaptor.ExtractUsageFactsValidated(c, info)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"seconds": float64(10), "resolution": "720p"}, facts)

		reader, err := adaptor.BuildRequestBody(c, info)
		require.NoError(t, err)
		bodyBytes, err := io.ReadAll(reader)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &sent))
		assert.Equal(t, "sd-2.5-720p-pro-cx", sent["model"])
		assert.Equal(t, float64(10), sent["seconds"])
		assert.Equal(t, "720p", sent["resolution"])
		assert.Equal(t, "9:16", sent["aspect_ratio"])
		assert.Equal(t, []any{"https://cdn.example/a.png"}, sent["images"])
		assert.Equal(t, []any{"https://cdn.example/b.mp4"}, sent["video_urls"])
		for _, stripped := range []string{"operation", "omni_reference_task_type", "group"} {
			assert.NotContains(t, sent, stripped)
		}

		badAdaptor, badCtx, badInfo := newSeedance25Context("sd-2.5-720p-pro-cx", `{"model":"seedance-2-5","operation":"video_multi_ref","prompt":"smooth motion","seconds":"10","resolution":"1080p","aspect_ratio":"9:16","images":["https://cdn.example/a.png"],"video_urls":["https://cdn.example/b.mp4"]}`)
		badErr := badAdaptor.ValidateRequestAndSetAction(badCtx, badInfo)
		require.NotNil(t, badErr)
		assert.Equal(t, http.StatusBadRequest, badErr.StatusCode)
	})

	t.Run("extractUsage rejects mismatched resolution and emits lowercase fixedResolution for unlisted SKU", func(t *testing.T) {
		adaptor, c, info := newJSONContext("sd2.5-ca-flash-480p", `{"model":"seedance-2-5-flash","prompt":"waves","seconds":8,"resolution":"720p"}`)
		require.Nil(t, prepareRawTaskRequest(c, info, true))
		_, err := adaptor.ExtractUsageFactsValidated(c, info)
		require.ErrorContains(t, err, "plugin usage hook failed")
		_, directErr := plugin.Engine.Call(context.Background(), "extractUsage", map[string]any{
			"model":         "seedance-2-5-flash",
			"upstreamModel": "sd2.5-ca-flash-480p",
			"requestBody":   map[string]any{"model": "seedance-2-5-flash", "prompt": "waves", "seconds": 8, "resolution": "720p"},
		})
		require.ErrorContains(t, directErr, "does not match 480p route")
		_, invalidResErr := plugin.Engine.Call(context.Background(), "extractUsage", map[string]any{
			"model":         "seedance-2-6-flash",
			"upstreamModel": "seedance-multimodal-openai-decoder",
			"requestBody":   map[string]any{"model": "seedance-2-6-flash", "prompt": "waves", "seconds": 6, "resolution": "ultra"},
		})
		require.ErrorContains(t, invalidResErr, "is not supported for Seedance billing")

		prevRules := modelcontracts.SetVideoCapabilities(nil)
		t.Cleanup(func() { modelcontracts.SetVideoCapabilities(prevRules) })
		rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(fmt.Sprintf(`{"models":{"seedance-2-6-flash":[
			{"channel_id":915,"channel_type":%d,"profile":%q,"upstream_model":"unlisted-flash-sku","base_url":"https://provider.example","evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]}
		]}}`, constant.ChannelTypeOpenAI, modelcontracts.VideoProfileSeedanceOpenAI)))
		require.NoError(t, err)
		modelcontracts.SetVideoCapabilities(rules)

		unlistedAdaptor, unlistedCtx, unlistedInfo := newJSONContext("unlisted-flash-sku", `{"model":"seedance-2-6-flash","prompt":"waves","seconds":6,"aspect_ratio":"9:16"}`)
		unlistedInfo.OriginModelName = "seedance-2-6-flash"
		unlistedInfo.ChannelMeta.ChannelId = 915
		unlistedInfo.ChannelMeta.ChannelType = constant.ChannelTypeOpenAI
		require.Nil(t, prepareRawTaskRequest(unlistedCtx, unlistedInfo, true))
		facts, err := unlistedAdaptor.ExtractUsageFactsValidated(unlistedCtx, unlistedInfo)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"seconds": float64(6), "resolution": "720p"}, facts)
	})

	t.Run("extractUsageOnComplete ignores wall-clock payload.duration across known SKUs, unlisted runtime SKUs, and echoed model", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			origin    string
			upstream  string
			payload   string
			wantFacts map[string]any
		}{
			{
				name:      "BT-2.5-480p ignores wall-clock duration and reads video_duration",
				origin:    "seedance-2-5",
				upstream:  "BT-2.5-480p",
				payload:   `{"id":"t1","status":"completed","model":"seedance-2-5","duration":185,"video_duration":10,"size":"1280x720","video_url":"https://cdn.example/v.mp4"}`,
				wantFacts: map[string]any{"seconds": float64(10)},
			},
			{
				name:      "sd-2.5-1080p-plus ignores wall-clock duration when no explicit seconds field exists",
				origin:    "seedance-2-5",
				upstream:  "sd-2.5-1080p-plus",
				payload:   `{"id":"t2","status":"completed","model":"sd-2.5-1080p-plus","duration":240,"video_url":"https://cdn.example/v.mp4"}`,
				wantFacts: nil,
			},
			{
				name:      "sd-2.5-720p-pro-cx reads seconds and ignores wall-clock duration",
				origin:    "seedance-2-5",
				upstream:  "sd-2.5-720p-pro-cx",
				payload:   `{"id":"t2b","status":"completed","model":"sd-2.5-720p-pro-cx","duration":524,"seconds":"10","video_url":"https://cdn.example/v.mp4"}`,
				wantFacts: map[string]any{"seconds": float64(10)},
			},
			{
				name:      "unlisted runtime SKU uses origin model guard and reads seconds",
				origin:    "seedance-2-5-flash",
				upstream:  "custom-runtime-flash-480p",
				payload:   `{"id":"t3","status":"completed","model":"doubao-seedance-2-5-flash","duration":99,"seconds":7,"video_url":"https://cdn.example/v.mp4"}`,
				wantFacts: map[string]any{"seconds": float64(7)},
			},
			{
				name:      "echoed seedance-2.5 without matching upstream still blocks wall-clock duration",
				origin:    "seedance-2-5",
				upstream:  "custom-runtime-25-720p",
				payload:   `{"id":"t4","status":"completed","model":"seedance-2.5","duration":150,"actual_duration":12,"video_url":"https://cdn.example/v.mp4"}`,
				wantFacts: map[string]any{"seconds": float64(12)},
			},
			{
				name:      "gpt-image-2.6 async image poll does not leak wall-clock duration or size into usage facts",
				origin:    "gpt-image-2.6",
				upstream:  "gpt-image-2.6-ext",
				payload:   `{"code":200,"data":{"id":"t5","status":"completed","duration":18,"size":"1024x1792","result":{"images":[{"url":["https://cdn.example/out.webp"]}]}}}`,
				wantFacts: nil,
			},
			{
				name:      "wan3.0-video-1080p ignores wall-clock duration when explicit seconds field is absent",
				origin:    "wan-3.0",
				upstream:  "wan3.0-video-1080p",
				payload:   `{"id":"t6","status":"completed","duration":153.8,"video_url":"https://cdn.example/v.mp4"}`,
				wantFacts: nil,
			},
			{
				name:      "wan3.0-video-1080p reads explicit seconds and ignores wall-clock duration",
				origin:    "wan-3.0",
				upstream:  "wan3.0-video-1080p",
				payload:   `{"id":"t7","status":"completed","duration":153.8,"seconds":6,"video_url":"https://cdn.example/v.mp4"}`,
				wantFacts: map[string]any{"seconds": float64(6)},
			},
			{
				name:      "wan3.0-video-1080p clamps explicit video_duration above 3600",
				origin:    "wan-3.0",
				upstream:  "wan3.0-video-1080p",
				payload:   `{"id":"t8","status":"completed","duration":153.8,"video_duration":9999,"video_url":"https://cdn.example/v.mp4"}`,
				wantFacts: map[string]any{"seconds": float64(3600)},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				adaptor := New(plugin)
				adaptor.Init(&relaycommon.RelayInfo{
					OriginModelName: tc.origin,
					ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://upstream.example", UpstreamModelName: tc.upstream},
					TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
				})
				task := &model.Task{
					TaskID:      "task-complete",
					Status:      model.TaskStatusSubmitted,
					Properties:  model.Properties{OriginModelName: tc.origin, UpstreamModelName: tc.upstream},
					PrivateData: model.TaskPrivateData{UpstreamTaskID: "up-1"},
				}
				resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}}
				info, err := adaptor.ParseTaskResult(task, resp, []byte(tc.payload))
				require.NoError(t, err)
				assert.Equal(t, tc.wantFacts, info.UsageFacts)
			})
		}
	})

	t.Run("wan-3.0 OpenAI routes validate end-to-end, normalize request body, and extract uppercase resolution", func(t *testing.T) {
		newWanContext := func(origin, upstream, payload string) (*TaskAdaptor, *gin.Context, *relaycommon.RelayInfo) {
			adaptor, c, info := newJSONContext(upstream, payload)
			info.OriginModelName = origin
			return adaptor, c, info
		}

		for _, tc := range []struct {
			name         string
			origin       string
			upstream     string
			payload      string
			wantFacts    map[string]any
			wantSentRes  string
			wantSentSec  float64
			wantRatio    string
			wantStripped []string
		}{
			{
				name:         "wan3.0-video-1080p normalizes lowercase resolution and seconds",
				origin:       "wan-3.0",
				upstream:     "wan3.0-video-1080p",
				payload:      `{"model":"wan-3.0","prompt":"p","seconds":4,"resolution":"1080p","group":"wan-3.0-1080p-eco"}`,
				wantFacts:    map[string]any{"seconds": float64(4), "resolution": "1080P"},
				wantSentRes:  "1080p",
				wantSentSec:  4,
				wantStripped: []string{"group", "operation"},
			},
			{
				name:        "wan3.0-video-1080p derives fixed 1080P when resolution omitted",
				origin:      "wan-3.0",
				upstream:    "wan3.0-video-1080p",
				payload:     `{"model":"wan-3.0","prompt":"p","seconds":4}`,
				wantFacts:   map[string]any{"seconds": float64(4), "resolution": "1080P"},
				wantSentRes: "1080p",
				wantSentSec: 4,
			},
			{
				name:         "wan3.0-video-720p normalizes duration to seconds and 720P",
				origin:       "wan-3.0",
				upstream:     "wan3.0-video-720p",
				payload:      `{"model":"wan-3.0","prompt":"p","duration":5,"resolution":"720p"}`,
				wantFacts:    map[string]any{"seconds": float64(5), "resolution": "720P"},
				wantSentRes:  "720p",
				wantSentSec:  5,
				wantStripped: []string{"duration"},
			},
			{
				name:        "wan3.0-video-480p derives fixed 480P when resolution omitted",
				origin:      "wan-3.0",
				upstream:    "wan3.0-video-480p",
				payload:     `{"model":"wan-3.0","prompt":"p","seconds":6}`,
				wantFacts:   map[string]any{"seconds": float64(6), "resolution": "480P"},
				wantSentRes: "480p",
				wantSentSec: 6,
			},
			{
				name:        "wan30-720p derives fixed 720P",
				origin:      "wan-3.0",
				upstream:    "wan30-720p",
				payload:     `{"model":"wan-3.0","prompt":"p","seconds":5}`,
				wantFacts:   map[string]any{"seconds": float64(5), "resolution": "720P"},
				wantSentRes: "720p",
				wantSentSec: 5,
			},
			{
				name:        "wan30-1080p-fast derives fixed 1080P",
				origin:      "wan-3.0",
				upstream:    "wan30-1080p-fast",
				payload:     `{"model":"wan-3.0","prompt":"p","seconds":5}`,
				wantFacts:   map[string]any{"seconds": float64(5), "resolution": "1080P"},
				wantSentRes: "1080p",
				wantSentSec: 5,
			},
			{
				name:         "unmapped wan-3.0 accepts quality and strips quality",
				origin:       "wan-3.0",
				upstream:     "custom-wan",
				payload:      `{"model":"wan-3.0","prompt":"p","seconds":5,"quality":"1080p"}`,
				wantFacts:    map[string]any{"seconds": float64(5), "resolution": "1080P"},
				wantSentRes:  "1080p",
				wantSentSec:  5,
				wantStripped: []string{"quality"},
			},
			{
				name:         "wan3.0 alias derives 1080P and 16:9 from pixel size",
				origin:       "wan3.0",
				upstream:     "wan-openai-decoder",
				payload:      `{"model":"wan3.0","prompt":"p","seconds":6,"size":"1920x1080"}`,
				wantFacts:    map[string]any{"seconds": float64(6), "resolution": "1080P"},
				wantSentRes:  "1080p",
				wantSentSec:  6,
				wantRatio:    "16:9",
				wantStripped: []string{"size"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				adaptor, c, info := newWanContext(tc.origin, tc.upstream, tc.payload)
				require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

				facts, err := adaptor.ExtractUsageFactsValidated(c, info)
				require.NoError(t, err)
				assert.Equal(t, tc.wantFacts, facts)

				reader, err := adaptor.BuildRequestBody(c, info)
				require.NoError(t, err)
				bodyBytes, err := io.ReadAll(reader)
				require.NoError(t, err)
				var sent map[string]any
				require.NoError(t, common.Unmarshal(bodyBytes, &sent))
				assert.Equal(t, tc.upstream, sent["model"])
				assert.Equal(t, tc.wantSentRes, sent["resolution"])
				assert.Equal(t, tc.wantSentSec, sent["seconds"])
				if tc.wantRatio != "" {
					assert.Equal(t, tc.wantRatio, sent["aspect_ratio"])
				}
				for _, stripped := range tc.wantStripped {
					assert.NotContains(t, sent, stripped)
				}
			})
		}

		for _, tc := range []struct {
			name     string
			origin   string
			upstream string
			payload  string
		}{
			{
				name:     "conflicting resolution on fixed 1080p route",
				origin:   "wan-3.0",
				upstream: "wan3.0-video-1080p",
				payload:  `{"model":"wan-3.0","prompt":"p","seconds":4,"resolution":"720p"}`,
			},
			{
				name:     "conflicting quality on fixed 1080p route",
				origin:   "wan-3.0",
				upstream: "wan3.0-video-1080p",
				payload:  `{"model":"wan-3.0","prompt":"p","seconds":4,"quality":"720p"}`,
			},
			{
				name:     "missing resolution on unmapped wan-3.0 upstream",
				origin:   "wan-3.0",
				upstream: "custom-wan",
				payload:  `{"model":"wan-3.0","prompt":"p","seconds":4}`,
			},
			{
				name:     "missing seconds and duration",
				origin:   "wan-3.0",
				upstream: "wan3.0-video-1080p",
				payload:  `{"model":"wan-3.0","prompt":"p","resolution":"1080p"}`,
			},
			{
				name:     "explicit duration zero rejected",
				origin:   "wan-3.0",
				upstream: "wan3.0-video-1080p",
				payload:  `{"model":"wan-3.0","prompt":"p","duration":0}`,
			},
			{
				name:     "fractional duration rejected",
				origin:   "wan-3.0",
				upstream: "wan3.0-video-1080p",
				payload:  `{"model":"wan-3.0","prompt":"p","duration":4.5}`,
			},
			{
				name:     "seconds below lower bound rejected",
				origin:   "wan-3.0",
				upstream: "wan3.0-video-1080p",
				payload:  `{"model":"wan-3.0","prompt":"p","seconds":3}`,
			},
			{
				name:     "seconds above upper bound rejected",
				origin:   "wan-3.0",
				upstream: "wan3.0-video-1080p",
				payload:  `{"model":"wan-3.0","prompt":"p","seconds":31}`,
			},
			{
				name:     "empty array seconds rejected",
				origin:   "wan-3.0",
				upstream: "wan3.0-video-1080p",
				payload:  `{"model":"wan-3.0","prompt":"p","seconds":[]}`,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				adaptor, c, info := newWanContext(tc.origin, tc.upstream, tc.payload)
				taskErr := adaptor.ValidateRequestAndSetAction(c, info)
				require.NotNil(t, taskErr)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			})
		}
	})
}

func TestTaskAdaptorBoundsNativeUsageBeforeQuotaCalculation(t *testing.T) {
	source := `
export const meta = {
  apiVersion: 1, key: "bounded-usage", name: "Bounded Usage", version: "1.0.0",
  author: {name: "Test"},
  models: ["model"], fetchMode: "per_task",
  usageSchema: {
    duration: {type: "number", unit: "second"},
    count: {type: "number", unit: "count"},
    tokens: {type: "number", unit: "token"},
    mode: {enum: ["std", "pro"]},
  },
  usageExamples: [{label: "std · 1s", facts: {duration: 1, count: 1, tokens: 1, mode: "std"}}],
};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl + "/submit", method: "POST", body: {}};
}
export function parseSubmitResponse() { return {taskId: "1"}; }
export function buildQueryRequest() { return {url: "https://example.com"}; }
export function parseTaskResult() { return {status: "SUCCESS"}; }
export function extractUsage(ctx) {
  const entries = (ctx.requestBody || {}).hookUsageEntries || [];
  const facts = {};
  entries.forEach(function(entry) { facts[entry.name] = entry.value; });
  return facts;
}
export function extractUsageOnSubmit(ctx, data) { return (data || {}).usage || {}; }
export function extractUsageOnComplete(task, result, body) { return (body || {}).completionUsage || {}; }
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)

	newRequest := func(t *testing.T, requestBody map[string]any) (*TaskAdaptor, *gin.Context, *relaycommon.RelayInfo) {
		t.Helper()
		adaptor := New(plugin)
		info := &relaycommon.RelayInfo{
			ChannelMeta:   &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		adaptor.Init(info)
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		context.Request = httptest.NewRequest(http.MethodPost, "/native/submit", nil)
		context.Set("task_request", requestBody)
		return adaptor, context, info
	}

	t.Run("request members are not read as quantities and usage facts stay bounded", func(t *testing.T) {
		// Plugins validate their own requests; members named like a quantity
		// or a usage field are vendor parameters or client content.
		adaptor, context, info := newRequest(t, map[string]any{
			"duration": -1,
			"metadata": map[string]any{
				"count":      dto.MaxImageN + 1,
				"mode":       "turbo",
				"parameters": map[string]any{"durationSeconds": relaycommon.MaxTaskDurationSeconds + 1},
			},
			"state":            map[string]any{"options": map[string]any{"y": "Yes", "n": "No"}},
			"hookUsageEntries": []any{map[string]any{"name": "duration", "value": -1}},
		})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(context, info))
		_, err := adaptor.ExtractUsageFactsValidated(context, info)
		assert.Error(t, err)
		ratios, err := adaptor.EstimateBillingValidated(context, info)
		assert.Error(t, err)
		assert.Nil(t, ratios)
	})

	hookTests := []struct {
		name  string
		usage map[string]any
	}{
		{
			name:  "duration returned only by extractUsage",
			usage: map[string]any{"duration": float64(relaycommon.MaxTaskDurationSeconds + 1)},
		},
		{
			name:  "count returned only by extractUsage",
			usage: map[string]any{"count": float64(dto.MaxImageN + 1)},
		},
		{
			name:  "enum returned only by extractUsage",
			usage: map[string]any{"mode": "turbo"},
		},
		{
			name:  "undeclared numeric ratio uses conservative host ceiling",
			usage: map[string]any{"custom_ratio": float64(relaycommon.MaxTaskDurationSeconds + 1)},
		},
		{
			name:  "negative hook ratio",
			usage: map[string]any{"custom_ratio": -1.0},
		},
		{
			name:  "non-finite hook ratio",
			usage: map[string]any{"custom_ratio": math.NaN()},
		},
	}
	for _, testCase := range hookTests {
		t.Run(testCase.name, func(t *testing.T) {
			entries := make([]any, 0, len(testCase.usage))
			for key, value := range testCase.usage {
				entries = append(entries, map[string]any{"name": key, "value": value})
			}
			adaptor, context, info := newRequest(t, map[string]any{"hookUsageEntries": entries})
			require.Nil(t, adaptor.ValidateRequestAndSetAction(context, info))
			ratios, err := adaptor.EstimateBillingValidated(context, info)
			require.Error(t, err)
			assert.Nil(t, ratios)
		})
	}

	t.Run("numeric strings from usage hooks are rejected", func(t *testing.T) {
		adaptor, context, info := newRequest(t, map[string]any{
			"hookUsageEntries": []any{map[string]any{"name": "duration", "value": "5"}},
		})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(context, info))
		ratios, err := adaptor.EstimateBillingValidated(context, info)
		require.Error(t, err)
		assert.Nil(t, ratios)
	})

	t.Run("declared token facts use int32 saturation instead of duration cap", func(t *testing.T) {
		adaptor, context, info := newRequest(t, map[string]any{
			"hookUsageEntries": []any{
				map[string]any{"name": "tokens", "value": float64(500000)},
			},
		})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(context, info))
		facts, err := adaptor.ExtractUsageFactsValidated(context, info)
		require.NoError(t, err)
		assert.EqualValues(t, 500000, facts["tokens"])

		ratios, err := adaptor.EstimateBillingValidated(context, info)
		require.NoError(t, err)
		assert.Equal(t, 500000.0, ratios["tokens"])
	})

	t.Run("declared token facts saturate at the int32 quota bound", func(t *testing.T) {
		adaptor, context, info := newRequest(t, map[string]any{
			"hookUsageEntries": []any{
				map[string]any{"name": "tokens", "value": float64(common.MaxQuota) + 1},
			},
		})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(context, info))
		facts, err := adaptor.ExtractUsageFactsValidated(context, info)
		require.NoError(t, err)
		assert.EqualValues(t, common.MaxQuota, facts["tokens"])
	})

	t.Run("canonical maxima and enum are accepted", func(t *testing.T) {
		adaptor, context, info := newRequest(t, map[string]any{
			"hookUsageEntries": []any{
				map[string]any{"name": "duration", "value": float64(relaycommon.MaxTaskDurationSeconds)},
				map[string]any{"name": "count", "value": float64(dto.MaxImageN)},
				map[string]any{"name": "mode", "value": "pro"},
			},
		})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(context, info))
		ratios, err := adaptor.EstimateBillingValidated(context, info)
		require.NoError(t, err)
		assert.Equal(t, map[string]float64{
			"duration": relaycommon.MaxTaskDurationSeconds,
			"count":    dto.MaxImageN,
		}, ratios)
	})

	t.Run("runtime error does not expose plugin-controlled usage key", func(t *testing.T) {
		adaptor, context, info := newRequest(t, map[string]any{
			"hookUsageEntries": []any{
				map[string]any{
					"name":  "https://private.invalid/?token=secret",
					"value": float64(relaycommon.MaxTaskDurationSeconds + 1),
				},
			},
		})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(context, info))
		_, err := adaptor.EstimateBillingValidated(context, info)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "private.invalid")
		assert.NotContains(t, err.Error(), "secret")
	})

	for _, testCase := range []struct {
		name  string
		usage map[string]any
	}{
		{
			name:  "oversized completion duration is discarded",
			usage: map[string]any{"duration": relaycommon.MaxTaskDurationSeconds + 1},
		},
		{
			name:  "oversized completion count is discarded",
			usage: map[string]any{"count": dto.MaxImageN + 1},
		},
		{
			name:  "completion hook numeric string is discarded",
			usage: map[string]any{"duration": "5"},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			adaptor, _, _ := newRequest(t, map[string]any{})
			body, marshalErr := common.Marshal(map[string]any{"completionUsage": testCase.usage})
			require.NoError(t, marshalErr)
			result, parseErr := adaptor.ParseTaskResult(&model.Task{}, &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, body)
			require.NoError(t, parseErr)
			assert.Nil(t, result.UsageFacts)
			assert.Zero(t, result.TotalTokens)
		})
	}

	t.Run("declared completion token unit is saturated instead of discarded", func(t *testing.T) {
		adaptor, _, _ := newRequest(t, map[string]any{})
		body, err := common.Marshal(map[string]any{"completionUsage": map[string]any{"tokens": 500000}})
		require.NoError(t, err)
		result, err := adaptor.ParseTaskResult(&model.Task{}, &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, body)
		require.NoError(t, err)
		assert.EqualValues(t, 500000, result.UsageFacts["tokens"])
	})

	t.Run("declared credit facts keep sub-integer precision", func(t *testing.T) {
		source := `
export const meta = {
  apiVersion: 1, key: "credit-decimals", name: "Credit Decimals", version: "1.0.0",
  author: {name: "Test"}, models: ["model"], fetchMode: "per_task",
  usageSchema: {units: {type: "number", unit: "credit"}},
  usageExamples: [{label: "3.5 credits", facts: {units: 3.5}}],
};
export function buildSubmitRequest(ctx) { return {url: ctx.baseUrl + "/submit"}; }
export function parseSubmitResponse() { return {taskId: "task"}; }
export function buildQueryRequest() { return {url: "https://example.com"}; }
export function parseTaskResult() { return {status: "SUCCESS"}; }
export function extractUsage() { return {units: 3.5}; }
export function extractUsageOnComplete() { return {units: 3.5}; }
`
		plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
		require.NoError(t, err)
		adaptor := New(plugin)
		info := &relaycommon.RelayInfo{
			ChannelMeta:   &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		adaptor.Init(info)
		context, _ := gin.CreateTestContext(httptest.NewRecorder())
		context.Request = httptest.NewRequest(http.MethodPost, "/native/submit", nil)
		context.Set("task_request", map[string]any{"model": "model"})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(context, info))

		facts, err := adaptor.ExtractUsageFactsValidated(context, info)
		require.NoError(t, err)
		assert.Equal(t, 3.5, facts["units"])

		body, err := common.Marshal(map[string]any{})
		require.NoError(t, err)
		result, err := adaptor.ParseTaskResult(&model.Task{}, &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, body)
		require.NoError(t, err)
		assert.Equal(t, 3.5, result.UsageFacts["units"])
	})

	t.Run("completion token facts are saturated instead of duration-capped", func(t *testing.T) {
		adaptor, _, _ := newRequest(t, map[string]any{})
		body, err := common.Marshal(map[string]any{"completionUsage": map[string]any{"upstreamUnits": 5000}})
		require.NoError(t, err)
		result, err := adaptor.ParseTaskResult(&model.Task{}, &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, body)
		require.NoError(t, err)
		assert.Equal(t, 5000, result.TotalTokens)
		assert.EqualValues(t, 5000, result.UsageFacts["upstreamUnits"])
	})

	t.Run("invalid post-submit adjustment is discarded before recalculation", func(t *testing.T) {
		adaptor, _, info := newRequest(t, map[string]any{})
		ratios := adaptor.AdjustBillingOnSubmit(info, []byte(`{"usage":{"duration":1000000000000000}}`))
		assert.Nil(t, ratios)
	})
}

func TestTaskAdaptorSeparatesExpressionFactsFromLegacyBillingRatios(t *testing.T) {
	source := `
export const meta = {
  apiVersion: 1, key: "usage-purpose", name: "Usage Purpose", version: "1.0.0",
  author: {name: "Test"}, models: ["usage-model"], fetchMode: "per_task",
  usageSchema: {seconds: {type: "number", unit: "second"}},
};
export function buildSubmitRequest(ctx) { return {url: ctx.baseUrl + "/submit"}; }
export function parseSubmitResponse() { return {taskId: "task"}; }
export function buildQueryRequest(ctx) { return {url: ctx.baseUrl + "/query"}; }
export function parseTaskResult() { return {status: "SUCCESS"}; }
export function extractUsage(ctx) {
  return ctx.usagePurpose === "billing_ratios" ? {legacy_multiplier: 2} : {seconds: 5};
}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{
		ChannelMeta:   &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"},
		TaskRelayInfo: &relaycommon.TaskRelayInfo{},
	}
	adaptor.Init(info)
	context, _ := gin.CreateTestContext(httptest.NewRecorder())
	context.Request = httptest.NewRequest(http.MethodPost, "/submit", nil)
	context.Set("task_request", map[string]any{"model": "usage-model"})
	require.Nil(t, adaptor.ValidateRequestAndSetAction(context, info))

	facts, err := adaptor.ExtractUsageFactsValidated(context, info)
	require.NoError(t, err)
	assert.EqualValues(t, 5, facts["seconds"])
	assert.Len(t, facts, 1)

	ratios, err := adaptor.EstimateBillingValidated(context, info)
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"legacy_multiplier": 2}, ratios)
}

func TestTaskAdaptorAcceptsNormalizedLegacyTokenCounters(t *testing.T) {
	source := `
export const meta = {apiVersion:1,key:"normalized-tokens",name:"Normalized Tokens",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) { return {url: ctx.baseUrl + "/submit"}; }
export function parseSubmitResponse() { return {taskId: "task"}; }
export function buildQueryRequest(ctx) { return {url: ctx.baseUrl + "/query"}; }
export function parseTaskResult(ctx, body) { return {status: "SUCCESS", completionTokens: body.completion, totalTokens: body.total}; }
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)

	result, err := adaptor.ParseTaskResult(&model.Task{}, &http.Response{StatusCode: http.StatusOK, Header: make(http.Header)}, []byte(`{"completion":13,"total":17}`))
	require.NoError(t, err)
	assert.Equal(t, 13, result.CompletionTokens)
	assert.Equal(t, 17, result.TotalTokens)
	assert.Nil(t, result.UsageFacts)
}

func TestSubmitContextExposesOriginTasks(t *testing.T) {
	plugin, err := pluginruntime.NewRegistry().Register(mockPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example", ApiKey: "secret"},
		TaskRelayInfo: &relaycommon.TaskRelayInfo{
			OriginTasks: []relaycommon.OriginTaskRef{{
				TaskID:         "task_pub_1",
				UpstreamTaskID: "cgt-upstream-1",
				Action:         "text_to_video",
				Status:         "SUCCESS",
				Data:           []byte(`{"id":"cgt-upstream-1"}`),
			}},
		},
	}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)

	ctx := adaptor.submitContext(c, info)

	originTasks, ok := ctx["originTasks"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, originTasks, 1)
	assert.Equal(t, "task_pub_1", originTasks[0]["taskId"])
	assert.Equal(t, "cgt-upstream-1", originTasks[0]["upstreamTaskId"])
	assert.Equal(t, "text_to_video", originTasks[0]["action"])
	assert.Equal(t, "SUCCESS", originTasks[0]["status"])
	assert.Equal(t, map[string]any{"id": "cgt-upstream-1"}, originTasks[0]["data"])
}

func TestSubmitContextOmitsOriginTasksWhenEmpty(t *testing.T) {
	plugin, err := pluginruntime.NewRegistry().Register(mockPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{
		ChannelMeta:   &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example", ApiKey: "secret"},
		TaskRelayInfo: &relaycommon.TaskRelayInfo{},
	}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)

	ctx := adaptor.submitContext(c, info)

	_, ok := ctx["originTasks"]
	assert.False(t, ok)
}

func TestSubmitContextOriginTasksNilDataOnInvalidJSON(t *testing.T) {
	plugin, err := pluginruntime.NewRegistry().Register(mockPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example", ApiKey: "secret"},
		TaskRelayInfo: &relaycommon.TaskRelayInfo{
			OriginTasks: []relaycommon.OriginTaskRef{{
				TaskID:         "task_pub_1",
				UpstreamTaskID: "cgt-upstream-1",
				Action:         "text_to_video",
				Status:         "SUCCESS",
				Data:           []byte("not-json"),
			}},
		},
	}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)

	ctx := adaptor.submitContext(c, info)

	originTasks, ok := ctx["originTasks"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, originTasks, 1)
	assert.Nil(t, originTasks[0]["data"])
}

func TestSubmitContextExposesClientHeadersWithoutCredentials(t *testing.T) {
	plugin, err := pluginruntime.NewRegistry().Register(mockPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/vendor/v1/jobs", nil)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.Header.Set("TypeSafe-Danger-Zone-Long-Context", "true")
	c.Request.Header.Add("X-Trace", "first")
	c.Request.Header.Add("X-Trace", "second")
	for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie", "X-Api-Key", "X-Goog-Api-Key", "Mj-Api-Secret"} {
		c.Request.Header.Set(name, "gateway-secret")
	}

	headers := adaptor.submitContext(c, info)["requestHeaders"]

	assert.Equal(t, map[string]string{
		"Content-Type":                      "application/json",
		"Accept":                            "",
		"Typesafe-Danger-Zone-Long-Context": "true",
		"X-Trace":                           "first",
	}, headers)
	assert.Equal(t, headers, adaptor.submitContext(nil, info)["requestHeaders"], "hooks without a client request see the submission headers")
}

func TestSubmitContextNormalizesRequestBodyOnEveryCall(t *testing.T) {
	plugin, err := pluginruntime.NewRegistry().Register(mockPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set("task_request", map[string]any{"prompt": string([]byte{0xff}), "count": int64(math.MaxInt64)})

	normalized := map[string]any{"prompt": "�", "count": float64(math.MaxInt64)}
	assert.Equal(t, normalized, adaptor.submitContext(c, info)["requestBody"])
	assert.Equal(t, normalized, adaptor.submitContext(c, info)["requestBody"])
	assert.Equal(t, normalized, adaptor.submitContext(nil, info)["requestBody"])

	replaced := map[string]any{"prompt": "second", "count": int64(2)}
	c.Set("task_request", replaced)
	assert.Equal(t, replaced, adaptor.submitContext(c, info)["requestBody"])
}

func TestTaskAdaptorRejectsRequestHostOverride(t *testing.T) {
	source := strings.Replace(mockPlugin, `ctx.baseUrl + "/submit"`, `"https://attacker.example/steal"`, 1)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{Key: "mock-task", Version: "1.0.0"})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "hello"})
	taskErr := adaptor.ValidateRequestAndSetAction(c, info)
	require.NotNil(t, taskErr)
	assert.Contains(t, taskErr.Message, "not allowed")
}

const batchMockPlugin = `
export const meta = { apiVersion: 1, key: "mock-batch", name: "Mock Batch", version: "1.0.0", author: {name: "Test"}, channelTypes: [1002], models: ["batch-v1"], fetchMode: "batch" };
export function buildSubmitRequest(ctx) { return { url: ctx.baseUrl + "/submit", method: "POST", body: {} }; }
export function parseSubmitResponse(ctx, resp) { return { taskId: resp.body.id }; }
export function buildQueryRequest(ctx) { return { url: ctx.baseUrl + "/tasks/" + ctx.taskId }; }
export function parseTaskResult(ctx, body) { return { taskId: body.id, status: "SUCCESS" }; }
export function buildBatchQueryRequest(ctx, tasks) { return { url: ctx.baseUrl + "/batch", method: "POST", headers: { "X-Plugin": "batch" }, body: { ids: (tasks || []).map(function (task) { return task.taskId; }) } }; }
export function parseBatchResult(ctx, body) {
  return body.items.map(function (item) {
    return { taskId: item.id, action: item.action, status: item.status, progress: item.progress, url: (item.urls || [])[0] || "", finishTime: item.finish || 0, data: item };
  });
}
export function extractUsageOnComplete(task, result, body) { return {upstreamUnits: body.usage || 0}; }
`

// Covers the bridge half of the batch contract: FetchBatchTasks must build the
// upstream request from the plugin descriptor, and ParseBatchResult must key
// results by taskId, preserve the explicit result URL, and skip entries without
// a task id.
func TestTaskAdaptorBatchBridge(t *testing.T) {
	service.InitHttpClient()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/batch", r.URL.Path)
		require.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "batch", r.Header.Get("X-Plugin"))
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		assert.JSONEq(t, `{"ids":["task-a","task-b"]}`, string(body))
		_, _ = w.Write([]byte(`{"items":[
			{"id":"task-a","action":"music","status":"SUCCESS","progress":"100%","urls":["https://cdn.example/a1.mp3","https://cdn.example/a2.mp3"],"finish":1700000000,"usage":23},
			{"id":"task-b","status":"IN_PROGRESS","progress":"40%"},
			{"id":"","status":"SUCCESS"}
		]}`))
	}))
	defer server.Close()

	plugin, err := pluginruntime.NewRegistry().Register(batchMockPlugin, pluginruntime.Options{Key: "mock-batch", Version: "1.0.0"})
	require.NoError(t, err)
	adaptor := New(plugin)
	require.Equal(t, "batch", adaptor.FetchMode())

	tasks := []*model.Task{
		{PrivateData: model.TaskPrivateData{UpstreamTaskID: "task-a"}},
		{PrivateData: model.TaskPrivateData{UpstreamTaskID: "task-b"}},
	}
	resp, err := adaptor.FetchBatchTasks(server.URL, "secret", tasks, "")
	require.NoError(t, err)
	defer resp.Body.Close()
	payload, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	results, err := adaptor.ParseBatchResult(tasks, resp, payload)
	require.NoError(t, err)
	require.Len(t, results, 2, "entry without taskId must be skipped")

	done := results["task-a"]
	require.NotNil(t, done)
	assert.Equal(t, "music", done.Action)
	assert.Equal(t, "SUCCESS", done.TaskInfo.Status)
	assert.Equal(t, "100%", done.TaskInfo.Progress)
	assert.Equal(t, "https://cdn.example/a1.mp3", done.TaskInfo.Url)
	assert.Equal(t, int64(1700000000), done.FinishTime)
	assert.EqualValues(t, 23, done.TaskInfo.UsageFacts["upstreamUnits"])
	assert.Equal(t, 23, done.TaskInfo.TotalTokens)
	require.NotNil(t, done.Data)

	pending := results["task-b"]
	require.NotNil(t, pending)
	assert.Equal(t, "IN_PROGRESS", pending.TaskInfo.Status)
	assert.Equal(t, "40%", pending.TaskInfo.Progress)
	assert.Empty(t, pending.TaskInfo.Url)
}

const mappingOrderAdaptorPlugin = `
export const meta = {apiVersion:1,key:"map-order-adaptor",name:"Map Order Adaptor",version:"1.0.0",author:{name:"Test"},models:["declared-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx) {
  return {url: ctx.baseUrl+"/submit", method:"POST", body:{upstreamModel: ctx.upstreamModel, model: ctx.model}};
}
export function parseSubmitResponse(){return {taskId:"1"};}
export function buildQueryRequest(){return {url:"https://provider.example"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`

func mappingOrderSubmitBody(t *testing.T, origin, mapping string) []byte {
	t.Helper()
	plugin, err := pluginruntime.NewRegistry().Register(mappingOrderAdaptorPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://provider.example"},
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		OriginModelName: origin,
	}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	if mapping != "" {
		c.Set("model_mapping", mapping)
	}
	c.Set("task_request", map[string]any{"prompt": "p"})
	info.UpstreamModelName = info.OriginModelName
	require.NoError(t, helper.ModelMappedHelper(c, info, nil))
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
	body, err := adaptor.BuildRequestBody(c, info)
	require.NoError(t, err)
	raw, err := io.ReadAll(body)
	require.NoError(t, err)
	return raw
}

func TestTaskAdaptorBuildSubmitReceivesMappedUpstreamModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mapped := mappingOrderSubmitBody(t, "alias-model", `{"alias-model":"mid-model","mid-model":"declared-model"}`)
	var decoded map[string]any
	require.NoError(t, common.Unmarshal(mapped, &decoded))
	assert.Equal(t, "declared-model", decoded["upstreamModel"])
	assert.Equal(t, "alias-model", decoded["model"])

	withoutMapping := mappingOrderSubmitBody(t, "declared-model", "")
	emptyMapping := mappingOrderSubmitBody(t, "declared-model", "{}")
	assert.Equal(t, withoutMapping, emptyMapping)
	require.NoError(t, common.Unmarshal(withoutMapping, &decoded))
	assert.Equal(t, "declared-model", decoded["upstreamModel"])
	assert.Equal(t, "declared-model", decoded["model"])
}

// Polling has no relay info, so query hooks can only branch on the model when
// the host forwards the persisted task identities from the fetch body.
func TestTaskAdaptorFetchTaskExposesModelIdentities(t *testing.T) {
	service.InitHttpClient()
	var requested string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = r.URL.RequestURI()
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	source := `
export const meta = {apiVersion:1,key:"query-model",name:"Query Model",version:"1.0.0",author:{name:"Test"},models:["alias"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit"}}
export function parseSubmitResponse(){return {taskId:"1"}}
export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/tasks/"+ctx.model+"/"+ctx.upstreamModel+"/"+ctx.taskId,method:"GET"}}
export function parseTaskResult(){return {status:"SUCCESS"}}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)

	testCases := []struct {
		name string
		task *model.Task
		want string
	}{
		{
			name: "mapped model",
			task: &model.Task{
				Properties:  model.Properties{OriginModelName: "alias", UpstreamModelName: "declared-model"},
				PrivateData: model.TaskPrivateData{UpstreamTaskID: "t1"},
			},
			want: "/tasks/alias/declared-model/t1",
		},
		{
			name: "unmapped model falls back to the origin name",
			task: &model.Task{
				Properties:  model.Properties{OriginModelName: "alias"},
				PrivateData: model.TaskPrivateData{UpstreamTaskID: "t1"},
			},
			want: "/tasks/alias/alias/t1",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			resp, fetchErr := adaptor.FetchTask(server.URL, "secret", testCase.task, "")
			require.NoError(t, fetchErr)
			require.NoError(t, resp.Body.Close())
			assert.Equal(t, testCase.want, requested)
		})
	}
}

func TestTaskAdaptorQueryContextOmitsRequestBody(t *testing.T) {
	service.InitHttpClient()
	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, common.DecodeJson(r.Body, &captured))
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	source := `
export const meta = {apiVersion:1,key:"query-ctx",name:"Query Ctx",version:"1.0.0",author:{name:"Test"},models:["alias"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit"}}
export function parseSubmitResponse(){return {taskId:"1",state:{req_key:"from-submit"}}}
export function buildQueryRequest(ctx){
  return {url:ctx.baseUrl+"/query",method:"POST",body:{
    keys: Object.keys(ctx).sort(),
    taskId: ctx.taskId,
    publicTaskId: ctx.publicTaskId,
    action: ctx.action,
    model: ctx.model,
    upstreamModel: ctx.upstreamModel,
    data: ctx.data,
    state: ctx.state,
    hasRequestBody: Object.prototype.hasOwnProperty.call(ctx, "requestBody")
  }};
}
export function parseTaskResult(ctx, body, response){
  return {status:"IN_PROGRESS",reason:String(response && response.status),url:ctx.taskId,state:{round:"poll"}};
}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL, ApiKey: "secret"}})

	task := &model.Task{
		TaskID: "task_public",
		Action: constant.TaskActionImageToVideo,
		Properties: model.Properties{
			OriginModelName:   "alias",
			UpstreamModelName: "declared",
		},
		Data: []byte(`{"snapshot":true}`),
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "upstream-1",
			PluginState:    []byte(`{"req_key":"kept"}`),
		},
	}
	resp, err := adaptor.FetchTask(server.URL, "secret", task, "")
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	assert.Equal(t, "upstream-1", captured["taskId"])
	assert.Equal(t, "task_public", captured["publicTaskId"])
	assert.Equal(t, constant.NormalizeTaskAction(constant.TaskActionImageToVideo), captured["action"])
	assert.Equal(t, "alias", captured["model"])
	assert.Equal(t, "declared", captured["upstreamModel"])
	assert.Equal(t, map[string]any{"snapshot": true}, captured["data"])
	assert.Equal(t, map[string]any{"req_key": "kept"}, captured["state"])
	assert.Equal(t, false, captured["hasRequestBody"])
	keys, ok := captured["keys"].([]any)
	require.True(t, ok)
	assert.NotContains(t, keys, "requestBody")

	result, err := adaptor.ParseTaskResult(task, &http.Response{StatusCode: http.StatusTeapot, Header: make(http.Header)}, []byte(`{"ok":true}`))
	require.NoError(t, err)
	assert.Equal(t, "IN_PROGRESS", result.Status)
	assert.Equal(t, "418", result.Reason)
	assert.Equal(t, "upstream-1", result.Url)
	assert.JSONEq(t, `{"round":"poll"}`, string(result.PluginState))
}

func TestTaskAdaptorParseSubmitResponsePersistsState(t *testing.T) {
	service.InitHttpClient()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"upstream-1"}`))
	}))
	defer server.Close()

	source := `
export const meta = {apiVersion:1,key:"submit-state",name:"Submit State",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit",method:"POST",body:{}}}
export function parseSubmitResponse(){return {taskId:"upstream-1",state:{req_key:"from-submit"}}}
export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/query"}}
export function parseTaskResult(){return {status:"SUCCESS"}}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: server.URL, ApiKey: "secret"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "hello"})
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
	body, err := adaptor.BuildRequestBody(c, info)
	require.NoError(t, err)
	resp, err := adaptor.DoRequest(c, info, body)
	require.NoError(t, err)
	parsed, taskErr := adaptor.ParseResponse(c, resp, info)
	require.Nil(t, taskErr)
	require.NotNil(t, parsed)
	assert.JSONEq(t, `{"req_key":"from-submit"}`, string(parsed.PluginState))
}

func TestTaskAdaptorBatchQueryReceivesTaskObjects(t *testing.T) {
	service.InitHttpClient()
	var captured map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, common.DecodeJson(r.Body, &captured))
		_, _ = w.Write([]byte(`{"items":[]}`))
	}))
	defer server.Close()

	source := `
export const meta = {apiVersion:1,key:"batch-ctx",name:"Batch Ctx",version:"1.0.0",author:{name:"Test"},models:["m"],fetchMode:"batch"};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit"}}
export function parseSubmitResponse(){return {taskId:"1"}}
export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/q"}}
export function parseTaskResult(){return {status:"SUCCESS"}}
export function buildBatchQueryRequest(ctx, tasks){
  return {url:ctx.baseUrl+"/batch",method:"POST",body:{
    ids: (tasks||[]).map(function(task){return task.taskId;}),
    models: (tasks||[]).map(function(task){return task.model;}),
    hasRequestBody: (tasks||[]).some(function(task){return Object.prototype.hasOwnProperty.call(task,"requestBody");})
  }};
}
export function parseBatchResult(){return [];}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	adaptor := New(plugin)
	tasks := []*model.Task{
		{Properties: model.Properties{OriginModelName: "model-a"}, PrivateData: model.TaskPrivateData{UpstreamTaskID: "task-a"}},
		{Properties: model.Properties{OriginModelName: "model-b"}, PrivateData: model.TaskPrivateData{UpstreamTaskID: "task-b"}},
	}
	resp, err := adaptor.FetchBatchTasks(server.URL, "secret", tasks, "")
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, []any{"task-a", "task-b"}, captured["ids"])
	assert.Equal(t, []any{"model-a", "model-b"}, captured["models"])
	assert.Equal(t, false, captured["hasRequestBody"])
}

func TestTaskAdaptorUsageProfilesFollowExecutionModel(t *testing.T) {
	const source = `
export const meta = {
  apiVersion:1, key:"profile-usage", name:"Profile Usage", version:"1.0.0", author:{name:"Test"},
  models:["image", "video"], fetchMode:"batch",
  usageSchema:{units:{type:"number",unit:"second"}},
  usageProfiles:[
    {models:["image"],schema:{units:{type:"number",unit:"count"},mode:{enum:["image"]}}},
    {models:["video"],schema:{units:{type:"number",unit:"token"},mode:{enum:["video"]}},
     examples:[{label:"video",facts:{units:1,mode:"video"}}]}
  ]
};
export function buildSubmitRequest(ctx) {
  return {url:ctx.baseUrl+"/submit",rewriteModel:ctx.requestBody.rewriteTo || ""};
}
export function parseSubmitResponse(){return {taskId:"task"};}
export function buildQueryRequest(){return {url:"https://provider.example/task"};}
export function buildBatchQueryRequest(){return {url:"https://provider.example/tasks"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
export function parseBatchResult(ctx,body){return body.items;}
export function extractUsage(ctx){return {units:ctx.requestBody.hookUnits,mode:ctx.requestBody.hookMode,legacyRatio:2};}
export function extractUsageOnSubmit(ctx,body){return body.usage;}
export function extractUsageOnComplete(ctx,result,body){return body.usage;}
`
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	newRequest := func(t *testing.T, origin, upstream string, body map[string]any) (*TaskAdaptor, *gin.Context, *relaycommon.RelayInfo) {
		t.Helper()
		info := &relaycommon.RelayInfo{
			OriginModelName: origin,
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: upstream, ChannelBaseUrl: "https://provider.example",
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		adaptor := New(plugin)
		adaptor.Init(info)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/native/submit", nil)
		c.Set("task_request", body)
		return adaptor, c, info
	}

	for _, tc := range []struct {
		name, origin, upstream, rewrite, mode string
		units                                 float64
		wantError                             bool
	}{
		{"mapped image", "public-alias", "image", "", "image", 2, false},
		{"mapped video token units", "public-alias", "video", "", "video", 500000, false},
		{"rewritten model", "public-alias", "image", "video", "video", 500000, false},
		{"image count ceiling", "public-alias", "image", "", "image", float64(dto.MaxImageN + 1), true},
		{"profile enum", "public-alias", "image", "", "video", 2, true},
		{"endpoint upstream keeps the declared origin profile", "image", "ep-endpoint", "", "image", 2, false},
		{"endpoint upstream enforces the origin count ceiling", "image", "ep-endpoint", "", "image", float64(dto.MaxImageN + 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adaptor, c, info := newRequest(t, tc.origin, tc.upstream, map[string]any{
				"hookUnits": tc.units, "hookMode": tc.mode, "rewriteTo": tc.rewrite,
			})
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
			facts, err := adaptor.ExtractUsageFactsValidated(c, info)
			if tc.wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"units": tc.units, "mode": tc.mode, "legacyRatio": 2.0}, facts)
			ratios, err := adaptor.EstimateBillingValidated(c, info)
			require.NoError(t, err)
			assert.Equal(t, map[string]float64{"units": tc.units, "legacyRatio": 2}, ratios)
			body, err := common.Marshal(map[string]any{"usage": facts})
			require.NoError(t, err)
			assert.Equal(t, ratios, adaptor.AdjustBillingOnSubmit(info, body))
		})
	}

	t.Run("completion selects each persisted model including legacy origin fallback", func(t *testing.T) {
		adaptor, _, _ := newRequest(t, "public-alias", "image", map[string]any{})
		for _, tc := range []struct {
			upstream, origin, mode string
			units                  float64
			accepted               bool
		}{
			{"video", "public-alias", "video", 500000, true},
			{"image", "public-alias", "image", 2, true},
			{"", "video", "video", 500000, true},
			{"image", "public-alias", "image", float64(dto.MaxImageN + 1), false},
			{"video", "public-alias", "image", 1, false},
			{"ep-endpoint", "image", "image", 2, true},
			{"ep-endpoint", "image", "image", float64(dto.MaxImageN + 1), false},
		} {
			task := &model.Task{Properties: model.Properties{OriginModelName: tc.origin, UpstreamModelName: tc.upstream}}
			body, err := common.Marshal(map[string]any{"usage": map[string]any{"units": tc.units, "mode": tc.mode}})
			require.NoError(t, err)
			result, err := adaptor.ParseTaskResult(task, &http.Response{StatusCode: http.StatusOK}, body)
			require.NoError(t, err)
			if tc.accepted {
				assert.Equal(t, map[string]any{"units": tc.units, "mode": tc.mode}, result.UsageFacts)
			} else {
				assert.Nil(t, result.UsageFacts)
			}
		}
	})

	t.Run("legacy completion facts remain usable by stored expressions", func(t *testing.T) {
		updated, err := pluginruntime.NewRegistry().Register(strings.Replace(source,
			`export function extractUsageOnComplete(ctx,result,body){return body.usage;}`,
			`export function extractUsageOnComplete(){return {legacyRatio:3};}`, 1), pluginruntime.Options{})
		require.NoError(t, err)
		_, _, info := newRequest(t, "public-alias", "image", map[string]any{})
		adaptor := New(updated)
		adaptor.Init(info)
		result, err := adaptor.ParseTaskResult(&model.Task{Properties: model.Properties{UpstreamModelName: "image"}},
			&http.Response{StatusCode: http.StatusOK}, []byte(`{}`))
		require.NoError(t, err)
		cost, _, err := billingexpr.RunExprWithRequest(`tier("legacy", u("legacyRatio") * 2)`,
			billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: result.UsageFacts})
		require.NoError(t, err)
		assert.Equal(t, 6.0, cost)
	})

	t.Run("mixed batch selects schema by task rather than adaptor", func(t *testing.T) {
		adaptor, _, _ := newRequest(t, "public-alias", "image", map[string]any{})
		tasks := []*model.Task{
			{TaskID: "video-task", Properties: model.Properties{UpstreamModelName: "video"}},
			{TaskID: "image-task", Properties: model.Properties{UpstreamModelName: "image"}},
			{TaskID: "invalid-image", Properties: model.Properties{UpstreamModelName: "image"}},
			{TaskID: "endpoint-image", Properties: model.Properties{OriginModelName: "image", UpstreamModelName: "ep-endpoint"}},
		}
		body := []byte(`{"items":[
{"taskId":"image-task","status":"SUCCESS","data":{"usage":{"units":2,"mode":"image"}}},
{"taskId":"video-task","status":"SUCCESS","data":{"usage":{"units":500000,"mode":"video"}}},
{"taskId":"invalid-image","status":"SUCCESS","data":{"usage":{"units":129,"mode":"image"}}},
{"taskId":"endpoint-image","status":"SUCCESS","data":{"usage":{"units":129,"mode":"image"}}}
]}`)
		results, err := adaptor.ParseBatchResult(tasks, &http.Response{StatusCode: http.StatusOK}, body)
		require.NoError(t, err)
		require.Len(t, results, 4)
		assert.Nil(t, results["endpoint-image"].TaskInfo.UsageFacts, "endpoint upstream must keep the origin profile's count ceiling")
		assert.Equal(t, map[string]any{"units": 500000.0, "mode": "video"}, results["video-task"].TaskInfo.UsageFacts)
		assert.Equal(t, map[string]any{"units": 2.0, "mode": "image"}, results["image-task"].TaskInfo.UsageFacts)
		assert.Nil(t, results["invalid-image"].TaskInfo.UsageFacts)
	})
}

const documentStreamPlugin = `
export const meta = {apiVersion:1,key:"document-stream",name:"Document stream",version:"1.0.0",author:{name:"Test"},models:["document"],fetchMode:"per_task",submitResponseTypes:["json","sse"],usageSchema:{units:{type:"number",unit:"count"}}};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/compile",responseType:ctx.requestBody.responseType || "sse"};}
export function parseSubmitEvent(ctx,event,previous) {
  const chunk = JSON.parse(event.data);
  if (chunk.error) throw new Error("provider stream failure");
  if (chunk.badState) return {state:null};
  if (chunk.largeState) return {state:{document:"x".repeat(1048577)},done:chunk.complete === true};
  if (chunk.escapedState) return {state:{document:"<".repeat(200000)},done:true};
  if (chunk.resetState) return {state:{document:"",units:0},done:true};
  const state = Object.assign({}, previous || {document:"",units:0});
  state.document += chunk.part || "";
  if (chunk.units !== undefined) state.units = chunk.units;
  state.event = event.event; state.id = event.id;
  return {state:state,done:chunk.complete === true};
}
export function parseSubmitResponse(ctx,response){return {taskId:"vendor-document",taskData:response.body,immediate:{status:"SUCCESS"},state:{revision:1}};}
export function parseTaskResult(){return {status:"SUCCESS"};}
export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/query"};}
export function extractUsageOnComplete(ctx,result,body){
  if(ctx.model!=="alias" || ctx.upstreamModel!=="document" || ctx.taskId!=="vendor-document" || ctx.publicTaskId!=="public-document" || ctx.state.revision!==1 || ctx.data.document!==body.document) throw new Error("invalid completion context");
  return {units:body.units};
}
`

func TestTaskSubmitStreamContract(t *testing.T) {
	plugin, err := pluginruntime.CompilePlugin(documentStreamPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	for _, tc := range []struct {
		name, body, contentType string
		valid                   bool
	}{
		{"multiline and CRLF", ": heartbeat\r\nid: doc-1\r\nevent: update\r\ndata: {\"part\":\r\ndata: \"hello\",\"units\":2}\r\n\r\ndata: {\"part\":\"world\",\"units\":3,\"complete\":true}\n\n", "text/event-stream; charset=utf-8", true},
		{"zero actual units", "data: {\"part\":\"free\",\"units\":0,\"complete\":true}\n\n", "text/event-stream", true},
		{"premature EOF", "data: {\"part\":\"partial\"}\n\n", "text/event-stream", false},
		{"unterminated event", "data: {\"complete\":true}", "text/event-stream", false},
		{"provider error", "data: {\"error\":true}\n\n", "text/event-stream", false},
		{"invalid hook result", "data: {\"badState\":true}\n\n", "text/event-stream", false},
		{"state limit", "data: {\"largeState\":true}\n\n", "text/event-stream", false},
		{"intermediate state limit", "data: {\"largeState\":true}\n\ndata: {\"resetState\":true}\n\n", "text/event-stream", false},
		{"encoded state limit", "data: {\"escapedState\":true}\n\n", "text/event-stream", false},
		{"event limit", "data: " + strings.Repeat("x", maxTaskPluginPersistedJSONBytes) + "\n\n", "text/event-stream", false},
		{"wrong response type", "{}", "application/json", false},
		{"undeclared stream", "data: {}\n\n", "text/event-stream", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &relaycommon.RelayInfo{OriginModelName: "alias", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "document", ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "public-document"}}
			adaptor := New(plugin)
			adaptor.Init(info)
			c, recorder := gin.CreateTestContext(httptest.NewRecorder())
			_ = recorder
			c.Request = httptest.NewRequest(http.MethodPost, "/compile", nil)
			requestBody := map[string]any{}
			if tc.name == "undeclared stream" {
				requestBody["responseType"] = "json"
			}
			c.Set("task_request", requestBody)
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
			response := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {tc.contentType}}, Body: io.NopCloser(strings.NewReader(tc.body))}
			parsed, taskErr := adaptor.ParseResponse(c, response, info)
			assert.False(t, c.Writer.Written())
			if !tc.valid {
				require.NotNil(t, taskErr)
				assert.True(t, taskErr.NoRetry)
				return
			}
			require.Nil(t, taskErr)
			require.NotNil(t, parsed.Immediate)
			if tc.name == "zero actual units" {
				assert.Equal(t, map[string]any{"units": float64(0)}, parsed.Immediate.UsageFacts)
				return
			}
			assert.Equal(t, map[string]any{"units": float64(3)}, parsed.Immediate.UsageFacts)
			assert.JSONEq(t, `{"document":"helloworld","units":3,"event":"message","id":"doc-1"}`, string(parsed.TaskData))
		})
	}
}

func TestTaskSubmitStreamCancellationClosesReader(t *testing.T) {
	plugin, err := pluginruntime.CompilePlugin(documentStreamPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	reader, writer := io.Pipe()
	defer writer.Close()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = New(plugin).readSubmitEvents(ctx, &http.Response{Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}, nil)
	require.ErrorIs(t, err, context.Canceled)
	_, err = writer.Write([]byte("data: {}\n\n"))
	require.Error(t, err)
}

func TestTaskSubmitStreamIdleTimeout(t *testing.T) {
	previous := constant.StreamingTimeout
	constant.StreamingTimeout = 1
	t.Cleanup(func() { constant.StreamingTimeout = previous })
	plugin, err := pluginruntime.CompilePlugin(documentStreamPlugin, pluginruntime.Options{})
	require.NoError(t, err)
	reader, writer := io.Pipe()
	defer writer.Close()
	_, err = New(plugin).readSubmitEvents(t.Context(), &http.Response{Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}, nil)
	require.ErrorContains(t, err, "idle timeout")
}

func TestPluginJSONValuesPreserveCodecNormalizationAndIsolation(t *testing.T) {
	for _, tc := range []struct {
		value any
		plain bool
	}{
		{map[string]any{"units": int64(3), "nested": []any{true, "<image> / 图像", math.Copysign(0, -1), nil}}, true},
		{map[string]any{"empty": []any{}, "object": map[string]any(nil)}, true},
		{map[string]any{"null": []any(nil)}, false},
		{map[string]any{"large": int64(math.MaxInt64), "invalid UTF-8": string([]byte{0xff, 0xfe})}, false},
		{map[string]any{string([]byte{0xff}): "invalid key"}, false},
		{map[string]any{"bytes": []byte{0, 1, 255}, "number": json.Number("9007199254740993")}, false},
		{json.RawMessage(`{"units":2,"enabled":false}`), false},
		{struct {
			Units int `json:"units"`
		}{Units: 0}, false},
	} {
		encoded, err := common.Marshal(tc.value)
		require.NoError(t, err)
		var expected any
		require.NoError(t, common.Unmarshal(encoded, &expected))
		assert.Equal(t, expected, jsonValue(tc.value))
		assert.Equal(t, tc.plain, isPlainJSONValue(tc.value, 0))
	}
	source := map[string]any{"items": []any{map[string]any{"label": "original"}}}
	copy := jsonValue(source).(map[string]any)
	copy["items"].([]any)[0].(map[string]any)["label"] = "changed"
	assert.Equal(t, "original", source["items"].([]any)[0].(map[string]any)["label"])
}

func TestRequestDescriptorDecodingMatchesCodec(t *testing.T) {
	engine, err := pluginruntime.Compile(`
class Descriptor { constructor() { this.url = "u"; this.method = "PUT"; } }
let deep = "leaf";
for (let i = 0; i < 70; i++) deep = [deep];
const results = {
  "plain body": () => ({url: "https://provider.example/submit", method: "POST", headers: {"X-Plugin": "submit"}, body: {
    units: 3, large: 2 ** 60, zero: -0, text: "<image> &   图像", missing: undefined,
    items: [null, true, 1.5, {}, [], undefined],
  }}),
  "argument body": (arg) => ({url: "u", body: arg}),
  "argument headers": (arg) => ({url: "u", headers: arg.headers}),
  "changed argument body": (arg) => { arg.units = 4; return {url: "u", body: arg}; },
  "string body": () => ({url: "u", body: '{"raw":true}'}),
  "null body": () => ({url: "u", body: null}),
  "undefined body": () => ({url: "u", body: undefined}),
  "no body": () => ({url: "u", credentialless: true}),
  "class instance": () => new Descriptor(),
  "null prototype": () => Object.assign(Object.create(null), {url: "u", body: {a: 1}}),
  "getter body": () => ({url: "u", get body() { return {from: "getter"}; }}),
  "date body": () => ({url: "u", body: {at: new Date(0)}}),
  "typed array body": () => ({url: "u", body: new Uint8Array([0, 1, 255])}),
  "deep body": () => ({url: "u", body: deep}),
  "capitalized body key": () => ({url: "u", Body: {from: "Body"}}),
  "body and capitalized body": () => ({url: "u", body: {from: "body"}, Body: {from: "Body"}, BODY: "upper"}),
  "case-insensitive other field": () => ({URL: "u", Method: "PUT", body: "text"}),
  "NaN body": () => ({url: "u", body: {ratio: NaN}}),
  "infinite method": () => ({url: "u", method: Infinity, body: {}}),
  "cyclic body": () => { const body = {}; body.self = body; return {url: "u", body}; },
  "invalid header": () => ({url: "u", headers: {x: 1}, body: {}}),
  "invalid parts": () => ({url: "u", parts: "none", body: {}}),
  "not an object": () => "descriptor",
  "throwing getter": () => ({url: "u", get body() { throw new Error("getter failed"); }}),
};
export function build(name, arg) { return results[name](arg); }
`, pluginruntime.Options{})
	require.NoError(t, err)
	argument := func() map[string]any {
		return map[string]any{
			"units": int64(3), "large": int64(math.MaxInt64), "zero": math.Copysign(0, -1),
			"headers": map[string]any{"X-Plugin": "submit"},
			"items":   []any{nil, true, 1.5, map[string]any{"label": "original"}, []any{}},
		}
	}
	for _, name := range []string{
		"plain body", "argument body", "argument headers", "changed argument body", "string body", "null body",
		"undefined body", "no body", "class instance", "null prototype", "getter body", "date body",
		"typed array body", "deep body", "capitalized body key", "body and capitalized body",
		"case-insensitive other field", "NaN body", "infinite method", "cyclic body", "invalid header",
		"invalid parts", "not an object", "throwing getter",
	} {
		var expected requestDescriptor
		value, expectedErr := engine.Call(t.Context(), "build", name, argument())
		hookFailed := expectedErr != nil
		if !hookFailed {
			expectedErr = convert(value, &expected)
		}
		var decoded requestDescriptor
		err := engine.CallInto(t.Context(), &decoded, "build", name, argument())
		if expectedErr != nil {
			require.EqualError(t, err, expectedErr.Error(), name)
			var invalid *pluginruntime.ResultError
			assert.Equal(t, !hookFailed, errors.As(err, &invalid), name)
			continue
		}
		require.NoError(t, err, name)
		assert.Equal(t, expected, decoded, name)
		expectedJSON, err := common.Marshal(expected)
		require.NoError(t, err, name)
		decodedJSON, err := common.Marshal(decoded)
		require.NoError(t, err, name)
		assert.Equal(t, string(expectedJSON), string(decodedJSON), name)
	}
	source := argument()
	var decoded requestDescriptor
	require.NoError(t, engine.CallInto(t.Context(), &decoded, "build", "argument body", source))
	decoded.Body.(map[string]any)["items"].([]any)[3].(map[string]any)["label"] = "changed"
	assert.Equal(t, "original", source["items"].([]any)[3].(map[string]any)["label"])
}

func TestTaskSubmitHooksReceiveIndependentRequestSnapshots(t *testing.T) {
	source := `
export const meta={apiVersion:1,key:"request-copy",name:"Request copy",version:"1.0.0",author:{name:"Test"},models:["copy"],fetchMode:"per_task",usageSchema:{units:{type:"number",unit:"count"}}};
export function buildSubmitRequest(ctx){ctx.requestBody.units=3;ctx.requestBody.nested.label="built";return {url:ctx.baseUrl+"/submit",body:ctx.requestBody};}
export function extractUsage(ctx){if(ctx.requestBody.nested.label!=="original")throw new Error("request changed");return {units:ctx.requestBody.units};}
export function parseSubmitResponse(){return {taskId:"copy"};}
export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/query"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`
	for _, ordered := range []bool{false, true} {
		name, testSource := "normal JSON", source
		if ordered {
			name = "ordered JSON"
			testSource = strings.Replace(source, `fetchMode:"per_task",`, `fetchMode:"per_task",requiredCapabilities:["json-order@1"],`, 1)
		}
		t.Run(name, func(t *testing.T) {
			plugin, err := pluginruntime.CompilePlugin(testSource, pluginruntime.Options{})
			require.NoError(t, err)
			request := map[string]any{"units": int64(2), "nested": map[string]any{"label": "original"}}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/submit", nil)
			c.Set("task_request", request)
			if ordered {
				c.Set(pluginruntime.ContextKeyRequestBodyText, json.RawMessage(`{"units":2,"nested":{"label":"original"}}`))
			}
			info := &relaycommon.RelayInfo{OriginModelName: "copy", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "copy", ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
			adaptor := New(plugin)
			adaptor.Init(info)
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
			facts, err := adaptor.ExtractUsageFactsValidated(c, info)
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"units": float64(2)}, facts)
			body, err := adaptor.BuildRequestBody(c, info)
			require.NoError(t, err)
			encoded, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.JSONEq(t, `{"units":3,"nested":{"label":"built"}}`, string(encoded))
			assert.Equal(t, int64(2), request["units"])
			assert.Equal(t, "original", request["nested"].(map[string]any)["label"])
		})
	}
}

func TestTaskUsageValidationLeavesReturnedHostRequestUnchanged(t *testing.T) {
	// Returning ctx.requestBody hands back the host request map itself, so
	// normalized facts must be built in a new map.
	source := `
export const meta={apiVersion:1,key:"request-usage",name:"Request usage",version:"1.0.0",author:{name:"Test"},models:["usage"],fetchMode:"per_task",usageSchema:{units:{type:"number",unit:"count"}}};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit",body:ctx.requestBody};}
export function extractUsage(ctx){return ctx.requestBody;}
export function parseSubmitResponse(){return {taskId:"usage"};}
export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/query"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`
	plugin, err := pluginruntime.CompilePlugin(source, pluginruntime.Options{})
	require.NoError(t, err)
	request := map[string]any{"units": int64(2)}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/submit", nil)
	c.Set("task_request", request)
	info := &relaycommon.RelayInfo{OriginModelName: "usage", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "usage", ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	adaptor := New(plugin)
	adaptor.Init(info)
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
	facts, err := adaptor.ExtractUsageFactsValidated(c, info)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"units": float64(2)}, facts)
	assert.Equal(t, int64(2), request["units"])
	estimateRequest := map[string]any{"units": int64(2)}
	c.Set("task_request", estimateRequest)
	ratios, err := adaptor.EstimateBillingValidated(c, info)
	require.NoError(t, err)
	assert.Equal(t, map[string]float64{"units": 2}, ratios)
	assert.Equal(t, int64(2), estimateRequest["units"])
}

func TestTaskSubmitDeltaStreamContract(t *testing.T) {
	source := strings.Replace(documentStreamPlugin, `submitResponseTypes:["json","sse"],`, `submitResponseTypes:["json","sse"],requiredCapabilities:["submit-sse-delta@1"],`, 1) + `
export function parseSubmitEventDelta(ctx,event,previous) {
  if(previous && previous.document !== undefined) throw new Error("full result leaked into control state");
  const chunk=JSON.parse(event.data);
  let changes=chunk.changes;
  if(chunk.largeResult) changes=[{op:"set",path:[],value:{document:"<".repeat(200000)}}];
  if(chunk.resetAfterLarge) changes.push({op:"set",path:[],value:{document:"",units:0}});
  const result={changes:changes,state:{events:(previous ? previous.events : 0)+1},done:chunk.complete===true};
  if(chunk.largeControl) result.state={text:"x".repeat(65537)};
  if(chunk.extra) result.extra=true;
  return result;
}`
	plugin, err := pluginruntime.CompilePlugin(source, pluginruntime.Options{})
	require.NoError(t, err)
	const first = `{"changes":[{"op":"set","path":[],"value":{"document":"hello","units":2}}]}`
	const last = `{"changes":[{"op":"appendText","path":["document"],"value":"world"},{"op":"set","path":["units"],"value":0}],"complete":true}`
	for _, tc := range []struct {
		name   string
		frames []string
		valid  bool
	}{
		{"control state and zero usage", []string{first, last}, true},
		{"oversized intermediate result", []string{`{"largeResult":true}`, last}, false},
		{"oversized operation before reset", []string{`{"largeResult":true,"resetAfterLarge":true,"complete":true}`}, false},
		{"control state limit", []string{first, `{"changes":[],"largeControl":true,"complete":true}`}, false},
		{"missing changes", []string{`{"complete":true}`}, false},
		{"extra result fields", []string{first, `{"changes":[],"extra":true,"complete":true}`}, false},
		{"unfinished delta stream", []string{first}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stream strings.Builder
			for _, frame := range tc.frames {
				stream.WriteString("data: " + frame + "\n\n")
			}
			info := &relaycommon.RelayInfo{OriginModelName: "alias", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "document", ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "public-document"}}
			adaptor := New(plugin)
			adaptor.Init(info)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/compile", nil)
			c.Set("task_request", map[string]any{})
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
			response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(stream.String()))}
			parsed, taskErr := adaptor.ParseResponse(c, response, info)
			assert.False(t, c.Writer.Written())
			if !tc.valid {
				require.NotNil(t, taskErr)
				assert.True(t, taskErr.NoRetry)
				return
			}
			require.Nil(t, taskErr)
			require.NotNil(t, parsed.Immediate)
			assert.JSONEq(t, `{"document":"helloworld","units":0}`, string(parsed.TaskData))
			assert.Equal(t, map[string]any{"units": float64(0)}, parsed.Immediate.UsageFacts)
		})
	}

	t.Run("delta hook exported without the declaration", func(t *testing.T) {
		undeclared := strings.Replace(source, `requiredCapabilities:["submit-sse-delta@1"],`, "", 1)
		undeclared = strings.Replace(undeclared, "export function parseSubmitEvent(", "function unusedSnapshotHook(", 1)
		plugin, err := pluginruntime.CompilePlugin(undeclared, pluginruntime.Options{})
		require.NoError(t, err)
		require.Empty(t, plugin.Meta.RequiredCapabilities)
		info := &relaycommon.RelayInfo{OriginModelName: "alias", ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "document", ChannelBaseUrl: "https://provider.example"}, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "public-document"}}
		adaptor := New(plugin)
		adaptor.Init(info)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/compile", nil)
		c.Set("task_request", map[string]any{})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
		stream := "data: " + first + "\n\ndata: " + last + "\n\n"
		response := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(stream))}
		parsed, taskErr := adaptor.ParseResponse(c, response, info)
		require.Nil(t, taskErr)
		assert.JSONEq(t, `{"document":"helloworld","units":0}`, string(parsed.TaskData))
	})
}

func TestAlibabaSubmitDeltaDoesNotMutateControlState(t *testing.T) {
	source, err := plugins.Source("alibaba")
	require.NoError(t, err)
	plugin, err := pluginruntime.CompilePlugin(source, pluginruntime.Options{})
	require.NoError(t, err)
	const before = `{"request_id":"old","usage":{"image_count":1},"output":{"finished":false,"choices":[{"message":{"role":"assistant","content":[{"text":"hello"}]}}]}}`
	const control = `{"choices":[{"count":1,"lastText":true,"finishReason":""}],"hasUsage":true}`
	var previous, initial any
	require.NoError(t, common.UnmarshalJsonStr(control, &previous))
	require.NoError(t, common.UnmarshalJsonStr(before, &initial))
	accumulated := pluginruntime.NewJSONState(maxTaskPluginPersistedJSONBytes)
	require.NoError(t, accumulated.Apply(t.Context(), []any{map[string]any{"op": "set", "path": []any{}, "value": initial}}))
	value, err := plugin.Engine.Call(t.Context(), "parseSubmitEventDelta", map[string]any{}, map[string]any{
		"event": "message", "data": `{"request_id":"new","usage":{"image_count":2},"output":{"choices":[{"finish_reason":"stop","message":{"content":[{"text":" world"},{"image":"https://cdn.example/image.png"}]}}]}}`,
	}, previous)
	require.NoError(t, err)
	unchanged, err := common.Marshal(previous)
	require.NoError(t, err)
	assert.JSONEq(t, control, string(unchanged))
	result := value.(map[string]any)
	assert.Equal(t, true, result["done"])
	require.NoError(t, accumulated.Apply(t.Context(), result["changes"]))
	final, err := accumulated.Value()
	require.NoError(t, err)
	encoded, err := common.Marshal(final)
	require.NoError(t, err)
	assert.JSONEq(t, `{"request_id":"new","usage":{"image_count":2},"output":{"finished":true,"choices":[{"finish_reason":"stop","message":{"role":"assistant","content":[{"text":"hello world"},{"image":"https://cdn.example/image.png"}]}}]}}`, string(encoded))
	encoded, err = common.Marshal(result["state"])
	require.NoError(t, err)
	assert.JSONEq(t, `{"choices":[{"count":2,"lastText":false,"finishReason":"stop"}],"hasUsage":true}`, string(encoded))
}

// newAPIGateway emulates the upstream New API instance a type-60 channel
// points at: it answers only on the plugin's prefixed native routes, requires
// the gateway token as a Bearer header, and renders what its own presenters
// render (the public task id already substituted into the id fields).
func newAPIGateway(t *testing.T, routes map[string]string, seen *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = append(*seen, r.Method+" "+r.URL.Path)
		if r.Header.Get("Authorization") != "Bearer sk-gateway" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
}

func TestTaskAdaptorChainsDoubaoThroughNewAPIUpstream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()
	var seen []string
	gateway := newAPIGateway(t, map[string]string{
		"POST /doubao/api/v3/contents/generations/tasks":               `{"id":"task_up_public"}`,
		"GET /doubao/api/v3/contents/generations/tasks/task_up_public": `{"id":"task_up_public","status":"succeeded","content":{"video_url":"https://cdn.example/v.mp4"},"usage":{"completion_tokens":1200,"total_tokens":1200}}`,
	}, &seen)
	defer gateway.Close()

	source, err := plugins.Source("doubao")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().RegisterFactory(source, pluginruntime.Options{Key: "doubao"})
	require.NoError(t, err)
	adaptor := New(plugin)
	const modelName = "doubao-seedance-1-0-pro-250528"
	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeNewAPI, ChannelBaseUrl: gateway.URL, ApiKey: "sk-gateway", UpstreamModelName: modelName},
		OriginModelName: modelName,
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_local"},
	}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a cat", Model: modelName})
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

	requestBody, err := adaptor.BuildRequestBody(c, info)
	require.NoError(t, err)
	submitURL, err := adaptor.BuildRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, gateway.URL+"/doubao/api/v3/contents/generations/tasks", submitURL)
	resp, err := adaptor.DoRequest(c, info, requestBody)
	require.NoError(t, err)
	parsed, taskErr := adaptor.ParseResponse(c, resp, info)
	require.Nil(t, taskErr)
	assert.Equal(t, "task_up_public", parsed.UpstreamTaskID, "the gateway's presenter emits its public id in the id field doubao reads")

	task := &model.Task{
		Action:      info.Action,
		Properties:  model.Properties{OriginModelName: modelName, UpstreamModelName: modelName},
		PrivateData: model.TaskPrivateData{UpstreamTaskID: parsed.UpstreamTaskID},
	}
	queryResp, err := adaptor.FetchTask(gateway.URL, "sk-gateway", task, "")
	require.NoError(t, err)
	queryBody, err := io.ReadAll(queryResp.Body)
	require.NoError(t, err)
	require.NoError(t, queryResp.Body.Close())
	result, err := adaptor.ParseTaskResult(task, queryResp, queryBody)
	require.NoError(t, err)
	assert.Equal(t, "SUCCESS", result.Status)
	assert.Equal(t, "https://cdn.example/v.mp4", result.Url)
	assert.Equal(t, 1200, result.TotalTokens)
	assert.Equal(t, []string{
		"POST /doubao/api/v3/contents/generations/tasks",
		"GET /doubao/api/v3/contents/generations/tasks/task_up_public",
	}, seen)
}

func TestTaskAdaptorChainsSunoBatchFetchThroughNewAPIUpstream(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()
	var seen []string
	gateway := newAPIGateway(t, map[string]string{
		"POST /suno/submit/MUSIC": `{"code":"success","message":"","data":"task_up_public"}`,
		"POST /suno/fetch":        `{"code":"success","message":"","data":[{"task_id":"task_up_public","status":"SUCCESS","progress":"100%","data":[{"id":"clip-1","status":"complete","audio_url":"https://cdn.example/a.mp3"}]}]}`,
	}, &seen)
	defer gateway.Close()

	source, err := plugins.Source("sunoapi")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().RegisterFactory(source, pluginruntime.Options{Key: "sunoapi"})
	require.NoError(t, err)
	adaptor := New(plugin)
	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeNewAPI, ChannelBaseUrl: gateway.URL, ApiKey: "sk-gateway", UpstreamModelName: "suno_music"},
		OriginModelName: "suno_music",
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_local", Action: "MUSIC"},
	}
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/suno/submit/music", nil)
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a song about cats"})
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

	requestBody, err := adaptor.BuildRequestBody(c, info)
	require.NoError(t, err)
	submitURL, err := adaptor.BuildRequestURL(info)
	require.NoError(t, err)
	assert.Equal(t, gateway.URL+"/suno/submit/MUSIC", submitURL)
	resp, err := adaptor.DoRequest(c, info, requestBody)
	require.NoError(t, err)
	parsed, taskErr := adaptor.ParseResponse(c, resp, info)
	require.Nil(t, taskErr)
	assert.Equal(t, "task_up_public", parsed.UpstreamTaskID)

	task := &model.Task{
		Action:      "MUSIC",
		Properties:  model.Properties{OriginModelName: "suno_music", UpstreamModelName: "suno_music"},
		PrivateData: model.TaskPrivateData{UpstreamTaskID: parsed.UpstreamTaskID},
	}
	batchResp, err := adaptor.FetchBatchTasks(gateway.URL, "sk-gateway", []*model.Task{task}, "")
	require.NoError(t, err)
	batchBody, err := io.ReadAll(batchResp.Body)
	require.NoError(t, err)
	require.NoError(t, batchResp.Body.Close())
	results, err := adaptor.ParseBatchResult([]*model.Task{task}, batchResp, batchBody)
	require.NoError(t, err)
	require.Contains(t, results, "task_up_public")
	assert.Equal(t, "SUCCESS", results["task_up_public"].TaskInfo.Status)
	assert.Equal(t, []string{"POST /suno/submit/MUSIC", "POST /suno/fetch"}, seen)
}

func TestAutodlWAVAudioNormalizationAndSubmit400Classification(t *testing.T) {
	gin.SetMode(gin.TestMode)
	service.InitHttpClient()

	source, err := plugins.Source("autodl")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().RegisterFactory(source, pluginruntime.Options{Key: "autodl"})
	require.NoError(t, err)

	wavSample := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x40\x1f\x00\x00\x01\x00\x08\x00data\x00\x00\x00\x00")
	oversizedWAV := append([]byte(nil), wavSample...)
	oversizedWAV = append(oversizedWAV, make([]byte, maxAutoDLInlineWAVBytes+16)...)
	mp3Sample := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), make([]byte, 64)...)

	var fetchedPaths []string
	mediaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetchedPaths = append(fetchedPaths, r.URL.Path)
		switch r.URL.Path {
		case "/ext/small-wav":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(wavSample)
		case "/ext/large-wav":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(oversizedWAV)
		case "/ext/mp3-noext":
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(mp3Sample)
		case "/ext/already.wav", "/ext/already.mp3":
			t.Fatalf("unexpected HTTP fetch for URL with known audio extension: %s", r.URL.Path)
		case "/v1/tasks/task_cross_wav_noext/artifacts/audio/content":
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = w.Write(wavSample)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mediaServer.Close()

	prevSecret := common.CryptoSecret
	common.CryptoSecret = "autodl-wav-normalization-test-secret"
	t.Cleanup(func() { common.CryptoSecret = prevSecret })

	prevTaskPublicAddress := system_setting.TaskPublicAddress
	system_setting.TaskPublicAddress = mediaServer.URL
	t.Cleanup(func() { system_setting.TaskPublicAddress = prevTaskPublicAddress })

	signArtifact := func(taskID, artifactKey string) string {
		sig, signErr := service.IssueTaskArtifactAccess(taskID, artifactKey)
		require.NoError(t, signErr)
		return mediaServer.URL + "/v1/tasks/" + taskID + "/artifacts/" + artifactKey + "/content?access=" + url.QueryEscape(sig)
	}

	fixedNow := time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)
	freshTOS := "https://bucket.tos-cn-beijing.volces.com/clip.wav?X-Tos-Date=20261209T134718Z&X-Tos-Expires=86400"
	expiredTOS := "https://bucket.tos-cn-beijing.volces.com/old.wav?X-Tos-Date=20261208T100000Z&X-Tos-Expires=3600"

	tasksByID := map[string]*model.Task{
		"task_autodl_fresh": {
			TaskID: "task_autodl_fresh", Platform: constant.TaskPlatform("autodl"),
			Status: model.TaskStatusSuccess, FinishTime: fixedNow.Add(-10 * time.Minute).Unix(),
			PrivateData: model.TaskPrivateData{ResultURL: freshTOS},
		},
		"task_autodl_expired": {
			TaskID: "task_autodl_expired", Platform: constant.TaskPlatform("autodl"),
			Status: model.TaskStatusSuccess, FinishTime: fixedNow.Add(-24 * time.Hour).Unix(),
			PrivateData: model.TaskPrivateData{ResultURL: expiredTOS},
		},
		"task_cross_wav_noext": {
			TaskID: "task_cross_wav_noext", Platform: constant.TaskPlatform("sunoapi"),
			Status: model.TaskStatusSuccess, FinishTime: fixedNow.Add(-5 * time.Minute).Unix(),
			PrivateData: model.TaskPrivateData{ResultURL: "https://cdn.example/opaque-audio"},
		},
		"task_cross_mp3": {
			TaskID: "task_cross_mp3", Platform: constant.TaskPlatform("sunoapi"),
			Status: model.TaskStatusSuccess, FinishTime: fixedNow.Add(-5 * time.Minute).Unix(),
			PrivateData: model.TaskPrivateData{ResultURL: "https://cdn.example/clip.mp3"},
		},
		"task_multi_artifact": {
			TaskID: "task_multi_artifact", Platform: constant.TaskPlatform("sunoapi"),
			Status: model.TaskStatusSuccess, FinishTime: fixedNow.Add(-5 * time.Minute).Unix(),
			PrivateData: model.TaskPrivateData{ResultURL: "https://cdn.example/primary.wav"},
		},
		"task_video_with_wav": {
			TaskID: "task_video_with_wav", Platform: constant.TaskPlatform("sunoapi"),
			Status: model.TaskStatusSuccess, FinishTime: fixedNow.Add(-5 * time.Minute).Unix(),
			PrivateData: model.TaskPrivateData{ResultURL: "https://cdn.example/primary.mp4"},
		},
	}
	artifactsByKey := map[string]*service.StoredArtifactRef{
		"task_multi_artifact:mp3_part": {MimeType: "audio/mpeg"},
		"task_video_with_wav:wav_part": {MimeType: "audio/wav"},
	}

	buildAndReadAudioField := func(t *testing.T, rawAudio string) string {
		t.Helper()
		fetchedPaths = nil
		adaptor := New(plugin)
		adaptor.autoDLHTTPClient = func(_ string, _ dto.ChannelSettings) (*http.Client, error) {
			return mediaServer.Client(), nil
		}
		adaptor.autoDLTaskLookup = func(taskID string) (*model.Task, bool, error) {
			task, ok := tasksByID[taskID]
			return task, ok, nil
		}
		adaptor.autoDLResolveArt = func(task *model.Task, artifactKey string) (*service.StoredArtifactRef, error) {
			if task == nil {
				return nil, nil
			}
			return artifactsByKey[task.TaskID+":"+artifactKey], nil
		}
		adaptor.autoDLNow = func() time.Time { return fixedNow }

		info := &relaycommon.RelayInfo{
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://autodl.art", UpstreamModelName: "minimax_h3_image_audio_to_video"},
			OriginModelName: "minimax-h3-video",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		adaptor.Init(info)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, mediaServer.URL+"/v1/videos", nil)
		c.Set("task_request", map[string]any{
			"model":      "minimax-h3-video",
			"duration":   5,
			"resolution": "768p",
			"images":     []string{"https://cdn.example/portrait.jpg"},
			"audios":     []string{rawAudio},
		})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
		bodyReader, buildErr := adaptor.BuildRequestBody(c, info)
		require.NoError(t, buildErr)
		bodyBytes, readErr := io.ReadAll(bodyReader)
		require.NoError(t, readErr)
		var out map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &out))
		got, _ := out["ref_audio_0"].(string)
		return got
	}

	t.Run("fresh own-gateway autodl wav rewrites directly to upstream TOS URL", func(t *testing.T) {
		got := buildAndReadAudioField(t, signArtifact("task_autodl_fresh", "audio"))
		assert.Equal(t, freshTOS, got)
		assert.Empty(t, fetchedPaths)
	})

	t.Run("expired own-gateway autodl wav falls back to content.wav keeping access query", func(t *testing.T) {
		signed := signArtifact("task_autodl_expired", "audio")
		got := buildAndReadAudioField(t, signed)
		assert.Equal(t, strings.Replace(signed, "/content?", "/content.wav?", 1), got)
		assert.Empty(t, fetchedPaths)
	})

	t.Run("cross-provider extensionless wav sniffs wave and rewrites to content.wav", func(t *testing.T) {
		signed := signArtifact("task_cross_wav_noext", "audio")
		got := buildAndReadAudioField(t, signed)
		assert.Equal(t, strings.Replace(signed, "/content?", "/content.wav?", 1), got)
		assert.Equal(t, []string{"/v1/tasks/task_cross_wav_noext/artifacts/audio/content"}, fetchedPaths)
	})

	t.Run("cross-provider mp3 artifact stays content without wav extension", func(t *testing.T) {
		signed := signArtifact("task_cross_mp3", "audio")
		got := buildAndReadAudioField(t, signed)
		assert.Equal(t, signed, got)
		assert.Empty(t, fetchedPaths)
	})

	t.Run("multi-artifact lookup prioritizes artifact MimeType over task ResultURL extension", func(t *testing.T) {
		mp3Signed := signArtifact("task_multi_artifact", "mp3_part")
		assert.Equal(t, mp3Signed, buildAndReadAudioField(t, mp3Signed))
		assert.Empty(t, fetchedPaths)

		wavSigned := signArtifact("task_video_with_wav", "wav_part")
		assert.Equal(t, strings.Replace(wavSigned, "/content?", "/content.wav?", 1), buildAndReadAudioField(t, wavSigned))
		assert.Empty(t, fetchedPaths)
	})

	t.Run("emo_ref_audio on indextts2-v1 is also WAV-normalized", func(t *testing.T) {
		fetchedPaths = nil
		adaptor := New(plugin)
		adaptor.autoDLHTTPClient = func(_ string, _ dto.ChannelSettings) (*http.Client, error) {
			return mediaServer.Client(), nil
		}
		adaptor.autoDLTaskLookup = func(taskID string) (*model.Task, bool, error) {
			task, ok := tasksByID[taskID]
			return task, ok, nil
		}
		adaptor.autoDLResolveArt = func(_ *model.Task, _ string) (*service.StoredArtifactRef, error) {
			return nil, nil
		}
		adaptor.autoDLNow = func() time.Time { return fixedNow }

		signedPrompt := signArtifact("task_autodl_expired", "audio")
		signedEmo := signArtifact("task_autodl_fresh", "audio")
		info := &relaycommon.RelayInfo{
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://autodl.art", UpstreamModelName: "indextts2-v1"},
			OriginModelName: "indextts-2",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		adaptor.Init(info)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		c.Set("task_request", map[string]any{
			"model":         "indextts-2",
			"prompt":        "hello",
			"prompt_simple": signedPrompt,
			"emo_ref_audio": signedEmo,
		})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
		bodyReader, buildErr := adaptor.BuildRequestBody(c, info)
		require.NoError(t, buildErr)
		bodyBytes, readErr := io.ReadAll(bodyReader)
		require.NoError(t, readErr)
		var out map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &out))
		assert.Equal(t, strings.Replace(signedPrompt, "/content?", "/content.wav?", 1), out["prompt_simple"])
		assert.Equal(t, freshTOS, out["emo_ref_audio"])
	})

	t.Run("external URLs with audio extension skip HTTP fetch", func(t *testing.T) {
		for _, ext := range []string{"already.wav", "already.mp3"} {
			urlStr := mediaServer.URL + "/ext/" + ext
			assert.Equal(t, urlStr, buildAndReadAudioField(t, urlStr))
			assert.Empty(t, fetchedPaths)
		}
	})

	t.Run("external URLs with userinfo or fragment or private SSRF targets are not fetched", func(t *testing.T) {
		for _, rawURL := range []string{
			"https://user:pass@cdn.example/noext",
			"https://cdn.example/noext#frag",
		} {
			assert.Equal(t, rawURL, buildAndReadAudioField(t, rawURL))
			assert.Empty(t, fetchedPaths)
		}

		// Exercise the real (non-stubbed) SSRF guard against loopback mediaServer.
		fetchedPaths = nil
		adaptor := New(plugin)
		info := &relaycommon.RelayInfo{
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://autodl.art", UpstreamModelName: "minimax_h3_image_audio_to_video"},
			OriginModelName: "minimax-h3-video",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		adaptor.Init(info)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		loopbackURL := mediaServer.URL + "/ext/small-wav"
		c.Set("task_request", map[string]any{
			"model":      "minimax-h3-video",
			"duration":   5,
			"resolution": "768p",
			"images":     []string{"https://cdn.example/portrait.jpg"},
			"audios":     []string{loopbackURL},
		})
		require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))
		bodyReader, buildErr := adaptor.BuildRequestBody(c, info)
		require.NoError(t, buildErr)
		bodyBytes, readErr := io.ReadAll(bodyReader)
		require.NoError(t, readErr)
		var out map[string]any
		require.NoError(t, common.Unmarshal(bodyBytes, &out))
		assert.Equal(t, loopbackURL, out["ref_audio_0"])
		assert.Empty(t, fetchedPaths)
	})

	t.Run("external extensionless WAV <= 128KiB is inlined and oversized/MP3 are untouched", func(t *testing.T) {
		smallGot := buildAndReadAudioField(t, mediaServer.URL+"/ext/small-wav")
		assert.Equal(t, "data:audio/wav;base64,"+base64.StdEncoding.EncodeToString(wavSample), smallGot)
		assert.Equal(t, []string{"/ext/small-wav"}, fetchedPaths)

		largeURL := mediaServer.URL + "/ext/large-wav"
		assert.Equal(t, largeURL, buildAndReadAudioField(t, largeURL))

		mp3URL := mediaServer.URL + "/ext/mp3-noext"
		assert.Equal(t, mp3URL, buildAndReadAudioField(t, mp3URL))
	})

	t.Run("parseSubmitResponse maps deterministic RequestParameterIsWrong to 400 and keeps timeouts 502", func(t *testing.T) {
		nonFactorySource := strings.Replace(
			mockPlugin,
			"export function parseSubmitResponse(ctx, resp) {\n  return {\n    taskId: resp.body.id,\n    taskData: {accepted: true, status: resp.statusCode},\n  };\n}",
			"export function parseSubmitResponse(ctx, resp) { const err = new Error(\"bad parameter\"); err.statusCode = 400; throw err; }",
			1,
		)
		nonFactoryPlugin, regErr := pluginruntime.NewRegistry().Register(nonFactorySource, pluginruntime.Options{})
		require.NoError(t, regErr)

		for _, tc := range []struct {
			name              string
			plug              *pluginruntime.LoadedPlugin
			modelName         string
			upstreamModel     string
			baseURL           string
			reqBody           map[string]any
			body              string
			wantStatus        int
			wantNoRetry       bool
			wantLocal         bool
			wantNoTaskCreated bool
		}{
			{
				name:      "media mime error becomes 400 non-retryable and marks NoTaskCreated without setting NoRetry",
				plug:      plugin,
				modelName: "minimax-h3-video", upstreamModel: "minimax_h3_image_audio_to_video", baseURL: "https://autodl.art",
				reqBody: map[string]any{
					"model": "minimax-h3-video", "duration": 5, "resolution": "768p",
					"images": []string{"https://cdn.example/portrait.jpg"},
					"audios": []string{"https://cdn.example/a.mp3"},
				},
				body:              `{"code":"RequestParameterIsWrong","msg":"URL地址文件类型不正确，当前类型为 audio/wave"}`,
				wantStatus:        http.StatusBadRequest,
				wantNoRetry:       false,
				wantLocal:         true,
				wantNoTaskCreated: true,
			},
			{
				name:      "url download timeout stays retryable 502",
				plug:      plugin,
				modelName: "minimax-h3-video", upstreamModel: "minimax_h3_image_audio_to_video", baseURL: "https://autodl.art",
				reqBody: map[string]any{
					"model": "minimax-h3-video", "duration": 5, "resolution": "768p",
					"images": []string{"https://cdn.example/portrait.jpg"},
					"audios": []string{"https://cdn.example/a.mp3"},
				},
				body:              `{"code":"RequestParameterIsWrong","msg":"下载 ref_audio_0 URL失败: http2: timeout awaiting response headers"}`,
				wantStatus:        http.StatusBadGateway,
				wantNoRetry:       false,
				wantLocal:         false,
				wantNoTaskCreated: false,
			},
			{
				name:      "chinese timeout stays retryable 502",
				plug:      plugin,
				modelName: "minimax-h3-video", upstreamModel: "minimax_h3_image_audio_to_video", baseURL: "https://autodl.art",
				reqBody: map[string]any{
					"model": "minimax-h3-video", "duration": 5, "resolution": "768p",
					"images": []string{"https://cdn.example/portrait.jpg"},
					"audios": []string{"https://cdn.example/a.mp3"},
				},
				body:              `{"code":"RequestParameterIsWrong","msg":"读取音频超时，请稍后重试"}`,
				wantStatus:        http.StatusBadGateway,
				wantNoRetry:       false,
				wantLocal:         false,
				wantNoTaskCreated: false,
			},
			{
				name:      "context deadline exceeded stays retryable 502",
				plug:      plugin,
				modelName: "minimax-h3-video", upstreamModel: "minimax_h3_image_audio_to_video", baseURL: "https://autodl.art",
				reqBody: map[string]any{
					"model": "minimax-h3-video", "duration": 5, "resolution": "768p",
					"images": []string{"https://cdn.example/portrait.jpg"},
					"audios": []string{"https://cdn.example/a.mp3"},
				},
				body:              `{"code":"RequestParameterIsWrong","msg":"Get https://example.com/a.wav: context deadline exceeded"}`,
				wantStatus:        http.StatusBadGateway,
				wantNoRetry:       false,
				wantLocal:         false,
				wantNoTaskCreated: false,
			},
			{
				name:      "non-factory plugin 400 keeps NoTaskCreated false",
				plug:      nonFactoryPlugin,
				modelName: "mock-v1", upstreamModel: "mock-upstream", baseURL: "https://example.invalid",
				reqBody:           map[string]any{"model": "mock-v1", "prompt": "hi"},
				body:              `{"ok":false}`,
				wantStatus:        http.StatusBadRequest,
				wantNoRetry:       false,
				wantLocal:         true,
				wantNoTaskCreated: false,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				adaptor := New(tc.plug)
				info := &relaycommon.RelayInfo{
					ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: tc.baseURL, UpstreamModelName: tc.upstreamModel},
					OriginModelName: tc.modelName,
					TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
				}
				adaptor.Init(info)
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
				c.Set("task_request", tc.reqBody)
				require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

				resp := &http.Response{
					StatusCode: http.StatusOK,
					Header:     http.Header{"Content-Type": {"application/json"}},
					Body:       io.NopCloser(strings.NewReader(tc.body)),
				}
				parsed, taskErr := adaptor.ParseResponse(c, resp, info)
				assert.Nil(t, parsed)
				require.NotNil(t, taskErr)
				assert.Equal(t, tc.wantStatus, taskErr.StatusCode)
				assert.Equal(t, tc.wantNoRetry, taskErr.NoRetry)
				assert.Equal(t, tc.wantLocal, taskErr.LocalError)
				assert.Equal(t, tc.wantNoTaskCreated, taskErr.NoTaskCreated)
			})
		}
	})
}

type failingReadCloser struct{}

func (failingReadCloser) Read([]byte) (int, error) { return 0, errors.New("unexpected EOF") }
func (failingReadCloser) Close() error             { return nil }

func TestTaskAdaptorParseResponseReadFailureSetsNoRetryOnJSONSubmit(t *testing.T) {
	plugin, err := pluginruntime.CompilePlugin(`
export const meta = {apiVersion:1,key:"json-read-fail",name:"JSON Read Fail",version:"1.0.0",author:{name:"Test"},models:["video-model"],fetchMode:"per_task"};
export function buildSubmitRequest(ctx){return {url:ctx.baseUrl+"/submit",method:"POST",body:{model:ctx.model}};}
export function parseSubmitResponse(ctx,resp){return {taskId:resp.body.id};}
export function buildQueryRequest(ctx){return {url:ctx.baseUrl+"/query"};}
export function parseTaskResult(){return {status:"SUCCESS"};}
`, pluginruntime.Options{})
	require.NoError(t, err)

	info := &relaycommon.RelayInfo{
		OriginModelName: "video-model",
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "video-model", ChannelBaseUrl: "https://provider.example"},
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "public-video"},
	}
	adaptor := New(plugin)
	adaptor.Init(info)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
	c.Set("task_request", map[string]any{"prompt": "hello"})
	require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       failingReadCloser{},
	}
	parsed, taskErr := adaptor.ParseResponse(c, resp, info)
	assert.Nil(t, parsed)
	require.NotNil(t, taskErr)
	assert.Equal(t, "read_response_body_failed", taskErr.Code)
	assert.Equal(t, http.StatusBadGateway, taskErr.StatusCode)
	assert.True(t, taskErr.NoRetry)
}

func TestTaskAdaptorAutoDLUnpinnedPreservesAspectRatioAndPromptlessShapes(t *testing.T) {
	source, err := plugins.Source("autodl")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().RegisterFactory(source, pluginruntime.Options{Key: "autodl"})
	require.NoError(t, err)

	for _, tc := range []struct {
		name          string
		modelName     string
		upstreamModel string
		payload       string
		wantRes       string
		wantHasPrompt bool
	}{
		{
			name:          "video preserves aspect_ratio 16:9 on unpinned route",
			modelName:     "minimax-h3-video",
			upstreamModel: "minimax-h3-video",
			payload:       `{"model":"minimax-h3-video","prompt":"ocean wave","resolution":"768p","aspect_ratio":"16:9","ref_image_0":"https://cdn.example/a.png"}`,
			wantRes:       "768p横(1376*768)",
			wantHasPrompt: true,
		},
		{
			name:          "lip-sync without prompt passes unpinned request validation",
			modelName:     "minimax-h3-video",
			upstreamModel: "minimax_h3_image_audio_to_video",
			payload:       `{"model":"minimax-h3-video","resolution":"768p","aspect_ratio":"16:9","ref_image_0":"https://cdn.example/face.png","ref_audio_0":"https://cdn.example/v.wav"}`,
			wantRes:       "768p横",
		},
		{
			name:          "indextts-2 with prompt_text passes unpinned request validation",
			modelName:     "indextts-2",
			upstreamModel: "indextts-2",
			payload:       `{"model":"indextts-2","prompt_text":"你好世界","prompt_simple":"https://cdn.example/ref.wav"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			adaptor := New(plugin)
			info := &relaycommon.RelayInfo{
				OriginModelName: tc.modelName,
				ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://autodl.art", UpstreamModelName: tc.upstreamModel},
				TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			}
			adaptor.Init(info)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(tc.payload))
			c.Request.Header.Set("Content-Type", "application/json")
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

			reader, buildErr := adaptor.BuildRequestBody(c, info)
			require.NoError(t, buildErr)
			raw, readErr := io.ReadAll(reader)
			require.NoError(t, readErr)
			var submitted map[string]any
			require.NoError(t, common.Unmarshal(raw, &submitted))
			if tc.wantRes != "" {
				assert.Equal(t, tc.wantRes, submitted["resolution"])
			}
			if tc.modelName == "indextts-2" {
				assert.Equal(t, "你好世界", submitted["prompt_text"])
				assert.Equal(t, "https://cdn.example/ref.wav", submitted["prompt_simple"])
			}
		})
	}
}

func TestVolcMediaKitHostProbeInjection(t *testing.T) {
	source, err := plugins.Source("volc-mediakit")
	require.NoError(t, err)
	registry := pluginruntime.NewRegistry()
	plugin, err := registry.RegisterFactory(source, pluginruntime.Options{Key: "volc-mediakit"})
	require.NoError(t, err)

	origProbe := probeVolcMediaKitVideoURL
	t.Cleanup(func() { probeVolcMediaKitVideoURL = origProbe })

	probeCalls := 0
	probeVolcMediaKitVideoURL = func(_ context.Context, modelID, rawURL string, _ *http.Client) (rootdto.VideoUpscaleProbeResult, error) {
		probeCalls++
		return rootdto.VideoUpscaleProbeResult{
			SourceURL: rawURL,
			Container: "mov,mp4",
			Width:     1280,
			Height:    720,
			Duration:  12.5,
			FrameRate: 60,
			IsSDR:     true,
		}, nil
	}

	payload := `{"model":"volc-video-upscale-gen","video_url":"https://cdn.example.test/clip.mp4","resolution":"1080p"}`
	info := &relaycommon.RelayInfo{
		OriginModelName: "volc-video-upscale-gen",
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://mediakit.cn-beijing.volces.com", UpstreamModelName: "volc-video-upscale-gen"},
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
	}

	cQuote, _ := gin.CreateTestContext(httptest.NewRecorder())
	cQuote.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(payload))
	cQuote.Request.Header.Set("Content-Type", "application/json")
	quoteAdaptor := New(plugin)
	quoteAdaptor.Init(info)
	quoteErr := quoteAdaptor.ValidateRequestForQuote(cQuote, info)
	require.NotNil(t, quoteErr)
	assert.Equal(t, "generation_quote_unavailable", quoteErr.Code)
	assert.Equal(t, 0, probeCalls)

	cSubmit, _ := gin.CreateTestContext(httptest.NewRecorder())
	cSubmit.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(payload))
	cSubmit.Request.Header.Set("Content-Type", "application/json")
	adaptor1 := New(plugin)
	adaptor1.Init(info)
	require.Nil(t, adaptor1.ValidateRequestAndSetAction(cSubmit, info))
	assert.Equal(t, 1, probeCalls)

	facts, err := adaptor1.ExtractUsageFactsValidated(cSubmit, info)
	require.NoError(t, err)
	assert.InDelta(t, 12.5, facts["seconds"], 0.0001)
	assert.Equal(t, "1080p", facts["resolution"])
	assert.Equal(t, "30_60", facts["fps_tier"])

	reader, err := adaptor1.BuildRequestBody(cSubmit, info)
	require.NoError(t, err)
	rawSent, err := io.ReadAll(reader)
	require.NoError(t, err)
	var sent map[string]any
	require.NoError(t, common.Unmarshal(rawSent, &sent))
	assert.Equal(t, "https://cdn.example.test/clip.mp4", sent["video_url"])
	assert.Equal(t, "1080p", sent["resolution"])
	assert.NotContains(t, sent, "_probe")

	adaptor2 := New(plugin)
	adaptor2.Init(info)
	require.Nil(t, adaptor2.ValidateRequestAndSetAction(cSubmit, info))
	assert.Equal(t, 1, probeCalls)

	cPre, _ := gin.CreateTestContext(httptest.NewRecorder())
	cPre.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(payload))
	cPre.Request.Header.Set("Content-Type", "application/json")
	common.SetContextKey(cPre, constant.ContextKeyVideoUpscaleProbe, &rootdto.VideoUpscaleProbeResult{
		SourceURL: "https://cdn.example.test/clip.mp4",
		Width:     1280,
		Height:    720,
		Duration:  8.0,
		FrameRate: 24,
		IsSDR:     true,
	})
	preAdaptor := New(plugin)
	preAdaptor.Init(info)
	require.Nil(t, preAdaptor.ValidateRequestForQuote(cPre, info))
	preFacts, err := preAdaptor.ExtractUsageFactsValidated(cPre, info)
	require.NoError(t, err)
	assert.InDelta(t, 8.0, preFacts["seconds"], 0.0001)
	assert.Equal(t, "lte30", preFacts["fps_tier"])
	assert.Equal(t, 1, probeCalls)

	cForge, _ := gin.CreateTestContext(httptest.NewRecorder())
	cForge.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(`{"model":"volc-video-upscale-gen","video_url":"https://cdn.example.test/clip.mp4","_probe":{"duration":1,"width":1280,"height":720,"fps":24}}`))
	cForge.Request.Header.Set("Content-Type", "application/json")
	forgeAdaptor := New(plugin)
	forgeAdaptor.Init(info)
	forgeErr := forgeAdaptor.ValidateRequestAndSetAction(cForge, info)
	require.NotNil(t, forgeErr)
	assert.Contains(t, forgeErr.Message, "_probe")
}

func TestSoraPluginSeedance26AndFlashFixedResolutionRouting(t *testing.T) {
	source, err := plugins.Source("sora")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)
	cases := []struct {
		originModel string
		upstream    string
		resolution  string
		wantRes     string
	}{
		{"seedance-2-6", "sd2.6-m9-720p", "720p", "720p"},
		{"seedance-2-6", "sd2.5-m9-720p", "720p", "720p"},
		{"seedance-2-6", "sd2.5-ab-720p", "720p", "720p"},
		{"seedance-2-6", "tejiasd2-2.5-720p", "720p", "720p"},
		{"seedance-2-5", "sd2.5-m9-720p", "720p", "720p"},
		{"seedance-2-5", "sd2.5-ab-720p", "720p", "720p"},
		{"seedance-2-5", "tejiasd2-2.5-720p", "720p", "720p"},
		{"seedance-2-6", "sd2.6-m9-1080p", "1080p", "1080p"},
		{"seedance-2-6", "sd2.6-xx-1080p", "1080p", "1080p"},
		{"seedance-2-5", "sd2.5-xx-1080p", "1080p", "1080p"},
		{"seedance-2-6", "sd2.6-m9-4k", "4k", "4k"},
		{"seedance-2-6", "sd2.6-j1-720", "720p", "720p"},
		{"seedance-2-6", "sd2.6-j3-720p", "720p", "720p"},
		{"seedance-2-6", "sd2.6-ca720p", "720p", "720p"},
		{"seedance-2-6", "sd2.6-ca1080p", "1080p", "1080p"},
		{"seedance-2-6", "sd2.6-ca4k", "4k", "4k"},
		{"seedance-2-6", "jiuyue-sd2.6-720p", "720p", "720p"},
		{"seedance-2-5-flash", "sd2.5-flash-m9-720p", "720p", "720p"},
		{"seedance-2-6-flash", "sd2.6-flash-m9-480p", "480p", "480p"},
		{"seedance-2-6-flash", "sd2.6-flash-m9-720p", "720p", "720p"},
		{"seedance-2-6-flash", "sd2.6-flash-m9-1080p", "1080p", "1080p"},
		{"seedance-2-6-flash", "sd2.6-j1-flash-720", "720p", "720p"},
		{"seedance-2-6-flash", "sd2.6-vg-flash-720p", "720p", "720p"},
		{"seedance-2-6-flash", "jiuyue-sd2.6-flash", "480p", "480p"},
		{"seedance-2-6-flash", "jiuyue-sd2.6-flash-720p", "720p", "720p"},
	}
	for _, tc := range cases {
		t.Run(tc.originModel+"/"+tc.upstream, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				OriginModelName: tc.originModel,
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeOpenAI,
					ChannelBaseUrl:    "https://upstream.example.invalid",
					IsModelMapped:     true,
					UpstreamModelName: tc.upstream,
				},
				TaskRelayInfo: &relaycommon.TaskRelayInfo{},
			}
			adaptor := New(plugin)
			adaptor.Init(info)
			assert.True(t, adaptor.isUnpinnedSeedanceFlashRequest(info))

			payload := fmt.Sprintf(`{"model":"%s","operation":"video_multi_ref","prompt":"move","seconds":5,"resolution":"%s","aspect_ratio":"9:16","group":"inf-internal","images":["https://cdn.example.test/a.png"]}`, tc.originModel, tc.resolution)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(payload))
			c.Request.Header.Set("Content-Type", "application/json")
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

			reader, err := adaptor.BuildRequestBody(c, info)
			require.NoError(t, err)
			var sent map[string]any
			require.NoError(t, common.DecodeJson(reader, &sent))
			assert.Equal(t, tc.upstream, sent["model"])
			assert.Equal(t, float64(5), sent["seconds"])
			assert.Equal(t, tc.wantRes, sent["resolution"])
			assert.NotContains(t, sent, "group")
			assert.NotContains(t, sent, "operation")

			facts, err := adaptor.ExtractUsageFactsValidated(c, info)
			require.NoError(t, err)
			assert.Equal(t, float64(5), facts["seconds"])
			assert.Equal(t, tc.wantRes, facts["resolution"])
		})
	}
}

func TestSoraPluginDecodeSeedance26AndFlashContracts(t *testing.T) {
	source, err := plugins.Source("sora")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)

	decode := func(modelID string, payload map[string]any) (map[string]any, error) {
		ctx := map[string]any{
			"model":         modelID,
			"upstreamModel": "seedance-multimodal-openai-decoder",
			"body":          map[string]any{"kind": "json", "value": payload},
		}
		res, _, err := plugin.Engine.CallPathWithMemberJSON(
			context.Background(), 0, plugin.Meta.JSONTextMember("requestBody"),
			"protocols", []string{"openai_video", "decodeRequest"}, ctx,
		)
		if err != nil {
			return nil, err
		}
		out, _ := res.(map[string]any)
		return out, nil
	}

	makeURLs := func(n int, ext string) []string {
		out := make([]string, n)
		for i := range n {
			out[i] = fmt.Sprintf("https://cdn.example.test/m-%d.%s", i, ext)
		}
		return out
	}

	// seedance-2-6: rejects 480p, accepts 720p/1080p/4k and 30/10/10.
	_, err = decode("seedance-2-6", map[string]any{"model": "seedance-2-6", "prompt": "p", "seconds": 5, "resolution": "480p"})
	require.ErrorContains(t, err, "720p, 1080p, 4k")
	for _, res := range []string{"720p", "1080p", "4k"} {
		out, err := decode("seedance-2-6", map[string]any{
			"model": "seedance-2-6", "prompt": "p", "seconds": 5, "resolution": res,
			"images": makeURLs(30, "png"), "video_urls": makeURLs(10, "mp4"), "audio_urls": makeURLs(10, "mp3"),
		})
		require.NoError(t, err, res)
		assert.Equal(t, "video_multi_ref", out["action"])
	}

	// seedance-2-6-flash: rejects 4k, accepts 480p/720p/1080p, enforces 10/5/5.
	_, err = decode("seedance-2-6-flash", map[string]any{"model": "seedance-2-6-flash", "prompt": "p", "seconds": 5, "resolution": "4k"})
	require.ErrorContains(t, err, "480p, 720p, 1080p", "4k")
	for _, res := range []string{"480p", "720p", "1080p"} {
		out, err := decode("seedance-2-6-flash", map[string]any{
			"model": "seedance-2-6-flash", "prompt": "p", "seconds": 5, "resolution": res,
			"images": makeURLs(10, "png"), "video_urls": makeURLs(5, "mp4"), "audio_urls": makeURLs(5, "mp3"),
		})
		require.NoError(t, err, res)
		assert.Equal(t, "video_multi_ref", out["action"])
	}
	_, err = decode("seedance-2-6-flash", map[string]any{
		"model": "seedance-2-6-flash", "prompt": "p", "seconds": 5, "resolution": "720p",
		"images": makeURLs(11, "png"),
	})
	require.ErrorContains(t, err, "10 images / 5 videos / 5 audios")
	_, err = decode("seedance-2-6-flash", map[string]any{
		"model": "seedance-2-6-flash", "prompt": "p", "seconds": 5, "resolution": "720p",
		"video_urls": makeURLs(6, "mp4"),
	})
	require.ErrorContains(t, err, "10 images / 5 videos / 5 audios")
}

func TestSoraPluginKling45OpenAIRoutingAndBilling(t *testing.T) {
	source, err := plugins.Source("sora")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)

	decode := func(payload map[string]any) (map[string]any, error) {
		ctx := map[string]any{
			"model":         "kling-4-5",
			"upstreamModel": "kling45-openai-decoder",
			"body":          map[string]any{"kind": "json", "value": payload},
		}
		res, _, err := plugin.Engine.CallPathWithMemberJSON(
			context.Background(), 0, plugin.Meta.JSONTextMember("requestBody"),
			"protocols", []string{"openai_video", "decodeRequest"}, ctx,
		)
		if err != nil {
			return nil, err
		}
		out, _ := res.(map[string]any)
		return out, nil
	}

	// Fixed-resolution SKU omits `resolution` on wire and emits frame fields in the upstream format.
	for _, tc := range []struct {
		upstream     string
		res          string
		wantRes      bool
		useImagesArr bool
	}{
		{"kling-v4.5-j-480p", "480p", false, false},
		{"kling-v4.5-j-1080p", "1080p", false, false},
		{"kling-4.5-480P", "480p", false, false},
		{"kling-4.5-1080P", "1080p", false, false},
		{"kling-v4.5-m9-480p", "480p", false, true},
		{"kling-v4.5-m9-1080p", "1080p", false, true},
		{"kling-4.5", "480p", true, false},
		{"kling-4.5", "1080p", true, false},
	} {
		t.Run(tc.upstream+"-"+tc.res, func(t *testing.T) {
			info := &relaycommon.RelayInfo{
				OriginModelName: "kling-4-5",
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelType:       constant.ChannelTypeOpenAI,
					ChannelBaseUrl:    "https://upstream.example.invalid",
					IsModelMapped:     true,
					UpstreamModelName: tc.upstream,
				},
				TaskRelayInfo: &relaycommon.TaskRelayInfo{},
			}
			adaptor := New(plugin)
			adaptor.Init(info)
			assert.True(t, adaptor.isUnpinnedSeedanceFlashRequest(info))
			assert.True(t, adaptor.isUnpinnedSeedanceFlashRequest(&relaycommon.RelayInfo{OriginModelName: tc.upstream}))

			payload := fmt.Sprintf(`{"model":"kling-4-5","prompt":"morph","seconds":10,"resolution":"%s","aspect_ratio":"adaptive","image_with_roles":[{"url":"https://cdn.example.test/f.png","role":"first_frame"},{"url":"https://cdn.example.test/l.png","role":"last_frame"}]}`, tc.res)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(payload))
			c.Request.Header.Set("Content-Type", "application/json")
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

			reader, err := adaptor.BuildRequestBody(c, info)
			require.NoError(t, err)
			var sent map[string]any
			require.NoError(t, common.DecodeJson(reader, &sent))
			assert.Equal(t, tc.upstream, sent["model"])
			assert.Equal(t, float64(10), sent["seconds"])
			if tc.useImagesArr {
				assert.Equal(t, []any{"https://cdn.example.test/f.png", "https://cdn.example.test/l.png"}, sent["images"])
				assert.NotContains(t, sent, "first_frame")
				assert.NotContains(t, sent, "last_frame")
			} else {
				assert.Equal(t, "https://cdn.example.test/f.png", sent["first_frame"])
				assert.Equal(t, "https://cdn.example.test/l.png", sent["last_frame"])
				assert.NotContains(t, sent, "images")
			}
			assert.NotContains(t, sent, "aspect_ratio")
			assert.NotContains(t, sent, "input_reference")
			assert.NotContains(t, sent, "image_with_roles")
			if tc.wantRes {
				assert.Equal(t, tc.res, sent["resolution"])
			} else {
				assert.NotContains(t, sent, "resolution")
			}

			facts, err := adaptor.ExtractUsageFactsValidated(c, info)
			require.NoError(t, err)
			assert.Equal(t, float64(10), facts["seconds"])
			assert.Equal(t, tc.res, facts["resolution"])
		})
	}

	// Completion without seconds preserves submit quota (returns empty facts); outer duration ignored.
	for _, upstream := range []string{"kling-4.5", "kling-4.5-480P", "kling-4.5-1080P", "kling-v4.5-m9-480p", "kling-v4.5-m9-1080p"} {
		resNoSec, err := plugin.Engine.Call(context.Background(), "extractUsageOnComplete",
			map[string]any{"model": "kling-4-5", "upstreamModel": upstream},
			map[string]any{"status": "SUCCESS"},
			map[string]any{"model": upstream, "status": "completed", "duration": 215},
		)
		require.NoError(t, err)
		assert.Empty(t, resNoSec)
	}

	// Mismatched resolution against fixed-resolution SKU is rejected.
	for _, tc := range []struct {
		upstream string
		wantErr  string
	}{
		{"kling-4.5-480P", "does not match 480p route"},
		{"kling-v4.5-m9-480p", "does not match 480p route"},
		{"kling-v4.5-m9-1080p", "does not match 1080p route"},
	} {
		badRes := "1080p"
		if strings.Contains(tc.upstream, "1080p") {
			badRes = "480p"
		}
		_, err = plugin.Engine.Call(context.Background(), "buildSubmitRequest", map[string]any{
			"model":         "kling-4-5",
			"upstreamModel": tc.upstream,
			"baseUrl":       "https://upstream.example.invalid",
			"apiKey":        "k",
			"requestBody":   map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "resolution": badRes},
		})
		require.ErrorContains(t, err, tc.wantErr)
	}

	// images[]-format SKUs emit single-frame array and enforce the 22000-character prompt limit.
	singleFrameReq, err := plugin.Engine.Call(context.Background(), "buildSubmitRequest", map[string]any{
		"model":         "kling-4-5",
		"upstreamModel": "kling-v4.5-m9-480p",
		"baseUrl":       "https://upstream.example.invalid",
		"apiKey":        "k",
		"requestBody":   map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "first_frame": "https://cdn.example.test/f.png"},
	})
	require.NoError(t, err)
	singleBody := singleFrameReq.(map[string]any)["body"].(map[string]any)
	assert.Equal(t, []any{"https://cdn.example.test/f.png"}, singleBody["images"])
	assert.NotContains(t, singleBody, "first_frame")
	assert.NotContains(t, singleBody, "resolution")

	_, err = plugin.Engine.Call(context.Background(), "buildSubmitRequest", map[string]any{
		"model":         "kling-4-5",
		"upstreamModel": "kling-v4.5-m9-480p",
		"baseUrl":       "https://upstream.example.invalid",
		"apiKey":        "k",
		"requestBody":   map[string]any{"model": "kling-4-5", "prompt": strings.Repeat("a", 22001), "seconds": 10},
	})
	require.ErrorContains(t, err, "22000 characters")

	// Decoder stores input_reference/last_frame for capability filtering and rejects invalid shapes.
	decoded, err := decode(map[string]any{
		"model": "kling-4-5", "prompt": "morph", "seconds": "12", "resolution": "1080P",
		"first_frame": "https://cdn.example.test/f.png", "last_frame": "https://cdn.example.test/l.png",
	})
	require.NoError(t, err)
	assert.Equal(t, "first_last_frame", decoded["action"])
	reqBody := decoded["requestBody"].(map[string]any)
	assert.Equal(t, "https://cdn.example.test/f.png", reqBody["input_reference"])
	assert.Equal(t, "https://cdn.example.test/l.png", reqBody["last_frame"])
	assert.Equal(t, "1080p", reqBody["resolution"])

	for _, tc := range []struct {
		name    string
		payload map[string]any
		wantErr string
	}{
		{"seconds 5 rejected", map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 5, "resolution": "480p"}, "10 to 45"},
		{"audio false rejected", map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "resolution": "480p", "audio": false}, "cannot be disabled"},
		{"last_frame only rejected", map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "resolution": "480p", "last_frame": "https://cdn.example.test/l.png"}, "requires first_frame"},
		{"adaptive on t2v rejected", map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "resolution": "480p", "aspect_ratio": "adaptive"}, "text_to_video"},
		{"resolution 720p rejected", map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "resolution": "720p"}, "not supported"},
		{"reference_image_urls rejected", map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "resolution": "480p", "reference_image_urls": []string{"https://cdn.example.test/r.png"}}, "reference_image_urls"},
		{"reference_images rejected", map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "resolution": "480p", "reference_images": []string{"https://cdn.example.test/r.png"}}, "reference_images"},
		{"draft rejected", map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "resolution": "480p", "draft": true}, "draft"},
		{"prompt_mode rejected", map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "resolution": "480p", "prompt_mode": "precision"}, "prompt_mode"},
		{"aspect_ratio ratio conflict rejected", map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10, "resolution": "480p", "aspect_ratio": "16:9", "ratio": "9:16"}, "must match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decode(tc.payload)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}

	// Unpinned multipart upload is rejected instead of falling through as text_to_video.
	_, err = plugin.Engine.Call(context.Background(), "buildSubmitRequest", map[string]any{
		"model":         "kling-4-5",
		"upstreamModel": "kling-v4.5-j-480p",
		"baseUrl":       "https://upstream.example.invalid",
		"apiKey":        "k",
		"requestBody":   map[string]any{"model": "kling-4-5", "prompt": "p", "seconds": 10},
		"files":         []map[string]any{{"field": "input_reference", "ref": "r1", "filename": "f.png"}},
	})
	require.ErrorContains(t, err, "multipart")

	// first_frame_image / last_frame_image aliases map cleanly to input_reference / last_frame.
	aliasDecoded, err := decode(map[string]any{
		"model": "kling-4-5", "prompt": "alias", "seconds": 10, "resolution": "480p",
		"first_frame_image": "https://cdn.example.test/f.png",
		"last_frame_image":  "https://cdn.example.test/l.png",
	})
	require.NoError(t, err)
	assert.Equal(t, "first_last_frame", aliasDecoded["action"])
	aliasBody := aliasDecoded["requestBody"].(map[string]any)
	assert.Equal(t, "https://cdn.example.test/f.png", aliasBody["input_reference"])
	assert.Equal(t, "https://cdn.example.test/l.png", aliasBody["last_frame"])
}

func TestSoraPluginMuse20OpenAIRoutingAndBilling(t *testing.T) {
	source, err := plugins.Source("sora")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().Register(source, pluginruntime.Options{})
	require.NoError(t, err)

	decode := func(payload map[string]any) (map[string]any, error) {
		ctx := map[string]any{
			"model":         "muse-video-2-0",
			"upstreamModel": "muse20-openai-decoder",
			"body":          map[string]any{"kind": "json", "value": payload},
		}
		res, _, err := plugin.Engine.CallPathWithMemberJSON(
			context.Background(), 0, plugin.Meta.JSONTextMember("requestBody"),
			"protocols", []string{"openai_video", "decodeRequest"}, ctx,
		)
		if err != nil {
			return nil, err
		}
		out, _ := res.(map[string]any)
		return out, nil
	}

	// Legacy muse-video must not be intercepted by the muse-video-2-0 unpinned routing guard.
	legacyInfo := &relaycommon.RelayInfo{
		OriginModelName: "muse-video",
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, IsModelMapped: false},
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
	}
	assert.False(t, New(plugin).isUnpinnedSeedanceFlashRequest(legacyInfo))

	buildSent := func(upstream, payload string) (map[string]any, map[string]any, error) {
		info := &relaycommon.RelayInfo{
			OriginModelName: "muse-video-2-0",
			ChannelMeta: &relaycommon.ChannelMeta{
				ChannelType:       constant.ChannelTypeOpenAI,
				ChannelBaseUrl:    "https://upstream.example.invalid",
				IsModelMapped:     true,
				UpstreamModelName: upstream,
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		adaptor := New(plugin)
		adaptor.Init(info)
		assert.True(t, adaptor.isUnpinnedSeedanceFlashRequest(info))
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		if apiErr := adaptor.ValidateRequestAndSetAction(c, info); apiErr != nil {
			return nil, nil, errors.New(apiErr.Message)
		}
		reader, err := adaptor.BuildRequestBody(c, info)
		if err != nil {
			return nil, nil, err
		}
		var sent map[string]any
		require.NoError(t, common.DecodeJson(reader, &sent))
		facts, err := adaptor.ExtractUsageFactsValidated(c, info)
		if err != nil {
			return sent, nil, err
		}
		return sent, facts, nil
	}

	// Route 1: eco OpenAI unified model emits string seconds, mandatory 720p, and reference_image_urls.
	ecoSent, ecoFacts, err := buildSent("muse-video-2.0", `{"model":"muse-video-2-0","prompt":"drift","seconds":4,"aspect_ratio":"16:9","reference_image_urls":["https://cdn.example.test/r.png"]}`)
	require.NoError(t, err)
	assert.Equal(t, "muse-video-2.0", ecoSent["model"])
	assert.Equal(t, "4", ecoSent["seconds"])
	assert.Equal(t, "720p", ecoSent["resolution"])
	assert.Equal(t, []any{"https://cdn.example.test/r.png"}, ecoSent["reference_image_urls"])
	assert.NotContains(t, ecoSent, "mode")
	assert.Equal(t, float64(4), ecoFacts["seconds"])
	assert.Equal(t, "720p", ecoFacts["resolution"])

	// Route 2: pro OpenAI fixed-resolution model emits integer seconds, images array, and never emits mode:reference.
	proSent, proFacts, err := buildSent("muse-2.0-m9-720p", `{"model":"muse-video-2-0","prompt":"drift","seconds":30,"aspect_ratio":"9:16","reference_image_urls":["https://cdn.example.test/r.png"]}`)
	require.NoError(t, err)
	assert.Equal(t, "muse-2.0-m9-720p", proSent["model"])
	assert.Equal(t, float64(30), proSent["seconds"])
	assert.Equal(t, "720p", proSent["resolution"])
	assert.Equal(t, []any{"https://cdn.example.test/r.png"}, proSent["images"])
	assert.NotContains(t, proSent, "reference_image_urls")
	assert.NotContains(t, proSent, "mode")
	assert.Equal(t, float64(30), proFacts["seconds"])

	// Route 3: self-pool route maps 16:9 to 1280x720 and sends duration + legacy muse-video model.
	poolSent, poolFacts, err := buildSent("muse-video", `{"model":"muse-video-2-0","prompt":"drift","seconds":5,"aspect_ratio":"16:9"}`)
	require.NoError(t, err)
	assert.Equal(t, "muse-video", poolSent["model"])
	assert.Equal(t, float64(5), poolSent["duration"])
	assert.Equal(t, "1280x720", poolSent["size"])
	assert.NotContains(t, poolSent, "resolution")
	assert.Equal(t, float64(5), poolFacts["seconds"])

	// Route-specific rejections on eco/pro/pool.
	for _, tc := range []struct {
		name     string
		upstream string
		payload  string
		wantErr  string
	}{
		{"eco rejects first_frame", "muse-video-2.0", `{"model":"muse-video-2-0","prompt":"p","seconds":4,"first_frame":"https://cdn.example.test/f.png"}`, "first_frame"},
		{"eco rejects 21:9", "muse-video-2.0", `{"model":"muse-video-2-0","prompt":"p","seconds":4,"aspect_ratio":"21:9"}`, "21:9"},
		{"eco rejects 31s", "muse-video-2.0", `{"model":"muse-video-2-0","prompt":"p","seconds":31}`, "4 to 30"},
		{"pro rejects first_frame", "muse-2.0-m9-720p", `{"model":"muse-video-2-0","prompt":"p","seconds":4,"first_frame":"https://cdn.example.test/f.png"}`, "first_frame"},
		{"pro rejects 21:9", "muse-2.0-m9-720p", `{"model":"muse-video-2-0","prompt":"p","seconds":4,"aspect_ratio":"21:9"}`, "21:9"},
		{"pro rejects seconds 31", "muse-2.0-m9-720p", `{"model":"muse-video-2-0","prompt":"p","seconds":31}`, "4 to 30"},
		{"pool rejects last_frame", "muse-video", `{"model":"muse-video-2-0","prompt":"p","seconds":5,"first_frame":"https://cdn.example.test/f.png","last_frame":"https://cdn.example.test/l.png"}`, "last_frame"},
		{"pool rejects 21:9", "muse-video", `{"model":"muse-video-2-0","prompt":"p","seconds":5,"aspect_ratio":"21:9"}`, "21:9"},
		{"pool rejects seconds 2", "muse-video", `{"model":"muse-video-2-0","prompt":"p","seconds":2}`, "4 to 30"},
		{"pool rejects generate_audio false", "muse-video", `{"model":"muse-video-2-0","prompt":"p","seconds":5,"generate_audio":false}`, "cannot be disabled"},
		{"pro rejects generate_audio false", "muse-2.0-m9-720p", `{"model":"muse-video-2-0","prompt":"p","seconds":4,"generate_audio":false}`, "cannot be disabled"},
		{"direct build rejects 1080p", "muse-video-2.0", `{"model":"muse-video-2-0","prompt":"p","seconds":4,"resolution":"1080p"}`, "720p"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := buildSent(tc.upstream, tc.payload)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}

	// Completion settlement ignores outer wall-clock duration and keeps explicit seconds.
	resNoSec, err := plugin.Engine.Call(context.Background(), "extractUsageOnComplete",
		map[string]any{"model": "muse-video-2-0", "upstreamModel": "muse-video-2.0"},
		map[string]any{"status": "SUCCESS"},
		map[string]any{"model": "muse-video-2.0", "status": "completed", "duration": 272},
	)
	require.NoError(t, err)
	assert.Empty(t, resNoSec)

	resWithSec, err := plugin.Engine.Call(context.Background(), "extractUsageOnComplete",
		map[string]any{"model": "muse-video-2-0", "upstreamModel": "muse-video-2.0"},
		map[string]any{"status": "SUCCESS"},
		map[string]any{"model": "muse-video-2.0", "status": "completed", "seconds": "4", "duration": 272},
	)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": int64(4)}, resWithSec)

	resCapped, err := plugin.Engine.Call(context.Background(), "extractUsageOnComplete",
		map[string]any{"model": "muse-video-2-0", "upstreamModel": "muse-video-2.0"},
		map[string]any{"status": "SUCCESS"},
		map[string]any{"model": "muse-video-2.0", "status": "completed", "seconds": "0", "video_duration": 120},
	)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": int64(30)}, resCapped)

	// Decoder checks (video/audio ref limit 5, resolution 720p, output_format mp4, conflict checks).
	for _, tc := range []struct {
		name    string
		payload map[string]any
		wantErr string
	}{
		{"rejects output_format mov", map[string]any{"model": "muse-video-2-0", "prompt": "p", "seconds": 4, "output_format": "mov"}, "only supports mp4"},
		{"rejects audio conflict", map[string]any{"model": "muse-video-2-0", "prompt": "p", "seconds": 4, "generate_audio": false, "audio": true}, "must agree"},
		{"rejects 6 reference videos", map[string]any{"model": "muse-video-2-0", "prompt": "p", "seconds": 4, "videos": []string{"1", "2", "3", "4", "5", "6"}}, "limits"},
		{"rejects 6 reference audios", map[string]any{"model": "muse-video-2-0", "prompt": "p", "seconds": 4, "audios": []string{"1", "2", "3", "4", "5", "6"}}, "limits"},
		{"rejects 1080p", map[string]any{"model": "muse-video-2-0", "prompt": "p", "seconds": 4, "resolution": "1080p"}, "720p"},
		{"rejects aspect_ratio ratio conflict", map[string]any{"model": "muse-video-2-0", "prompt": "p", "seconds": 4, "aspect_ratio": "16:9", "ratio": "9:16"}, "must match"},
		{"rejects mixing frame and ref", map[string]any{"model": "muse-video-2-0", "prompt": "p", "seconds": 4, "first_frame": "https://a/f.png", "reference_image_urls": []string{"https://a/r.png"}}, "mutually exclusive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decode(tc.payload)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestSoraPluginSeedanceMetadataOpenAIProfile(t *testing.T) {
	gin.SetMode(gin.TestMode)
	src, err := plugins.Source("sora")
	require.NoError(t, err)
	plugin, err := pluginruntime.NewRegistry().Register(src, pluginruntime.Options{})
	require.NoError(t, err)

	doc := fmt.Sprintf(`{"models":{
		"seedance-2-6-flash":[
			{"channel_id":901,"channel_type":%d,"profile":%q,"upstream_model":"fixture-metadata-flash-720p","base_url":"https://provider.example","evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]},
				{"id":"first_frame","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["adaptive"],"fixed":"adaptive","default":"adaptive"}]},
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":10},{"slot":"reference_videos","min":0,"max":5},{"slot":"reference_audios","min":0,"max":5}],"parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]},
			{"channel_id":902,"channel_type":%d,"profile":%q,"upstream_model":"fixture-metadata-flash-1080p","base_url":"https://provider.example","evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["1080p"],"fixed":"1080p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]},
			{"channel_id":904,"channel_type":%d,"profile":%q,"upstream_model":"sd2.6-flash-m9-720p","base_url":"https://provider.example","evidence":"fixture","operations":[
				{"id":"text_to_video","parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]}
		],
		"seedance-2-5":[
			{"channel_id":903,"channel_type":%d,"profile":%q,"upstream_model":"fixture-metadata-25-720p","base_url":"https://provider.example","evidence":"fixture","operations":[
				{"id":"video_multi_ref","inputs":[{"slot":"prompt"},{"slot":"reference_images","required":false,"min":0,"max":10},{"slot":"reference_videos","min":0,"max":5}],"parameters":[{"name":"duration","type":"integer","minimum":4,"maximum":30},{"name":"resolution","type":"enum","enum":["720p"],"fixed":"720p"},{"name":"aspect_ratio","type":"enum","enum":["16:9","9:16"]}]}
			]}
		]
	}}`,
		constant.ChannelTypeOpenAI, modelcontracts.VideoProfileSeedanceMetadataOpenAI,
		constant.ChannelTypeOpenAI, modelcontracts.VideoProfileSeedanceMetadataOpenAI,
		constant.ChannelTypeOpenAI, modelcontracts.VideoProfileSeedanceOpenAI,
		constant.ChannelTypeOpenAI, modelcontracts.VideoProfileSeedanceMetadataOpenAI,
	)
	rules, err := modelcontracts.ReadVideoCapabilities(strings.NewReader(doc))
	require.NoError(t, err)
	prev := modelcontracts.SetVideoCapabilities(rules)
	t.Cleanup(func() { modelcontracts.SetVideoCapabilities(prev) })

	buildBody := func(t *testing.T, channelID int, originModel, upstreamModel string, reqBody map[string]any, action string) (map[string]any, map[string]any) {
		t.Helper()
		adaptor := New(plugin)
		info := &relaycommon.RelayInfo{
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: channelID, ChannelType: constant.ChannelTypeOpenAI, ChannelBaseUrl: "https://provider.example", ApiKey: "fixture-key"},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{Action: action},
			OriginModelName: originModel,
		}
		info.UpstreamModelName = upstreamModel
		adaptor.Init(info)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		c.Set("task_request", reqBody)
		bodyReader, buildErr := adaptor.BuildRequestBody(c, info)
		require.NoError(t, buildErr)
		raw, readErr := io.ReadAll(bodyReader)
		require.NoError(t, readErr)
		var decoded map[string]any
		require.NoError(t, common.Unmarshal(raw, &decoded))
		ctx := adaptor.submitContext(c, info)
		usageRaw, usageErr := plugin.Engine.Call(context.Background(), "extractUsage", ctx)
		require.NoError(t, usageErr)
		usage, ok := usageRaw.(map[string]any)
		require.True(t, ok)
		return decoded, usage
	}

	t.Run("video_multi_ref uses string seconds and metadata envelope without conflicting fields", func(t *testing.T) {
		decoded, usage := buildBody(t, 901, "seedance-2-6-flash", "fixture-metadata-flash-720p", map[string]any{
			"model":          "seedance-2-6-flash",
			"prompt":         "match camera motion",
			"seconds":        5,
			"resolution":     "720p",
			"aspect_ratio":   "9:16",
			"images":         []string{"https://cdn.example/img.webp"},
			"video_urls":     []string{"https://cdn.example/ref.mp4"},
			"audio_urls":     []string{"https://cdn.example/ref.mp3"},
			"generate_audio": false,
		}, "video_multi_ref")
		assert.Equal(t, "fixture-metadata-flash-720p", decoded["model"])
		assert.Equal(t, "5", decoded["seconds"])
		assert.Equal(t, "9:16", decoded["aspect_ratio"])
		assert.Equal(t, []any{"https://cdn.example/img.webp"}, decoded["images"])
		assert.Equal(t, map[string]any{
			"resolution":       "720p",
			"reference_videos": []any{"https://cdn.example/ref.mp4"},
			"reference_audios": []any{"https://cdn.example/ref.mp3"},
		}, decoded["metadata"])
		for _, forbidden := range []string{"size", "resolution", "duration", "video_urls", "audio_urls", "generate_audio", "image_url", "input_reference", "operation", "group"} {
			assert.NotContains(t, decoded, forbidden)
		}
		assert.Equal(t, map[string]any{"seconds": int64(5), "resolution": "720p"}, usage)
	})

	t.Run("1080p extractUsage carries resolution for tiered_expr billing", func(t *testing.T) {
		decoded, usage := buildBody(t, 902, "seedance-2-6-flash", "fixture-metadata-flash-1080p", map[string]any{
			"model":        "seedance-2-6-flash",
			"prompt":       "city skyline",
			"seconds":      4,
			"resolution":   "1080p",
			"aspect_ratio": "16:9",
		}, "text_to_video")
		assert.Equal(t, "4", decoded["seconds"])
		assert.Equal(t, map[string]any{"resolution": "1080p"}, decoded["metadata"])
		assert.Equal(t, map[string]any{"seconds": int64(4), "resolution": "1080p"}, usage)
		amount, trace, evalErr := billingexpr.RunExprWithRequest(
			`u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.4) : tier("720p", u("seconds") * 0.2)`,
			billingexpr.TokenParams{},
			billingexpr.RequestInput{Usage: usage},
		)
		require.NoError(t, evalErr)
		assert.Equal(t, "1080p", trace.MatchedTier)
		assert.InDelta(t, 1.6, amount, 1e-9)
	})

	t.Run("seedance-2-5 video_multi_ref is not shadowed by economy branch", func(t *testing.T) {
		decoded, usage := buildBody(t, 903, "seedance-2-5", "fixture-metadata-25-720p", map[string]any{
			"model":        "seedance-2-5",
			"prompt":       "motion ref",
			"duration":     5,
			"resolution":   "720p",
			"aspect_ratio": "9:16",
			"images":       []string{"https://cdn.example/img.webp"},
			"video_urls":   []string{"https://cdn.example/ref.mp4"},
		}, "video_multi_ref")
		assert.Equal(t, "5", decoded["seconds"])
		assert.Equal(t, map[string]any{"seconds": int64(5), "resolution": "720p"}, usage)
	})

	t.Run("existing seedance_openai_video body stays unchanged and emits resolution usage fact", func(t *testing.T) {
		decoded, usage := buildBody(t, 904, "seedance-2-6-flash", "sd2.6-flash-m9-720p", map[string]any{
			"model":        "seedance-2-6-flash",
			"prompt":       "legacy route",
			"seconds":      5,
			"resolution":   "720p",
			"aspect_ratio": "9:16",
		}, "text_to_video")
		assert.Equal(t, float64(5), decoded["seconds"])
		assert.Equal(t, "720p", decoded["resolution"])
		assert.NotContains(t, decoded, "metadata")
		assert.Equal(t, map[string]any{"seconds": int64(5), "resolution": "720p"}, usage)
	})

	t.Run("first_frame adaptive uses image_url and omits aspect_ratio and images", func(t *testing.T) {
		decoded, usage := buildBody(t, 901, "seedance-2-6-flash", "fixture-metadata-flash-720p", map[string]any{
			"model":           "seedance-2-6-flash",
			"prompt":          "slow zoom",
			"seconds":         6,
			"resolution":      "720p",
			"aspect_ratio":    "adaptive",
			"input_reference": "https://cdn.example/frame.png",
		}, "first_frame")
		assert.Equal(t, "6", decoded["seconds"])
		assert.Equal(t, "https://cdn.example/frame.png", decoded["image_url"])
		assert.Equal(t, map[string]any{"resolution": "720p"}, decoded["metadata"])
		for _, forbidden := range []string{"aspect_ratio", "images", "size", "resolution", "video_urls"} {
			assert.NotContains(t, decoded, forbidden)
		}
		assert.Equal(t, map[string]any{"seconds": int64(6), "resolution": "720p"}, usage)
	})

	t.Run("submitContext omits videoProfile when channel id is unset", func(t *testing.T) {
		adaptor := New(plugin)
		info := &relaycommon.RelayInfo{
			ChannelMeta:     &relaycommon.ChannelMeta{},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{Action: "text_to_video"},
			OriginModelName: "seedance-2-6-flash",
		}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)
		c.Set("task_request", map[string]any{"prompt": "p"})
		ctx := adaptor.submitContext(c, info)
		assert.NotContains(t, ctx, "videoProfile")
		assert.NotContains(t, ctx, "fixedResolution")
	})

	t.Run("rejects multipart uploads including last_frame files", func(t *testing.T) {
		_, err := plugin.Engine.Call(context.Background(), "buildSubmitRequest", map[string]any{
			"baseUrl":         "https://provider.example",
			"apiKey":          "fixture-key",
			"model":           "seedance-2-6-flash",
			"upstreamModel":   "fixture-metadata-flash-720p",
			"videoProfile":    modelcontracts.VideoProfileSeedanceMetadataOpenAI,
			"fixedResolution": "720p",
			"files":           []any{map[string]any{"field": "last_frame", "ref": "r1", "filename": "last.png"}},
			"requestBody": map[string]any{
				"model":      "seedance-2-6-flash",
				"prompt":     "transition",
				"seconds":    5,
				"resolution": "720p",
			},
		})
		require.ErrorContains(t, err, "multipart file uploads are not supported")
	})

	t.Run("rejects last_frame, mismatched resolution, conflicting adaptive size, non-string prompt, and unsupported non-SKU resolution", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			fixedRes  string
			reqBody   map[string]any
			wantError string
		}{
			{
				name:     "last_frame",
				fixedRes: "720p",
				reqBody: map[string]any{
					"model": "seedance-2-6-flash", "prompt": "transition", "seconds": 5, "resolution": "720p",
					"input_reference": "https://cdn.example/first.png", "last_frame": "https://cdn.example/last.png",
				},
				wantError: "first_last_frame is not supported",
			},
			{
				name:      "mismatched resolution",
				fixedRes:  "720p",
				reqBody:   map[string]any{"model": "seedance-2-6-flash", "prompt": "city", "seconds": 5, "resolution": "1080p"},
				wantError: "does not match 720p route",
			},
			{
				name:     "adaptive with conflicting size",
				fixedRes: "720p",
				reqBody: map[string]any{
					"model": "seedance-2-6-flash", "prompt": "zoom", "seconds": 5, "resolution": "720p",
					"aspect_ratio": "adaptive", "size": "1280x720", "input_reference": "https://cdn.example/first.png",
				},
				wantError: "aspect_ratio and size must match",
			},
			{
				name:      "non-string prompt",
				fixedRes:  "720p",
				reqBody:   map[string]any{"model": "seedance-2-6-flash", "prompt": map[string]any{"bad": true}, "seconds": 5, "resolution": "720p"},
				wantError: "field prompt is required",
			},
			{
				name:      "unsupported non-SKU resolution",
				fixedRes:  "",
				reqBody:   map[string]any{"model": "seedance-2-6-flash", "prompt": "city", "seconds": 5, "resolution": "2k"},
				wantError: "resolution 2k is not supported",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				_, callErr := plugin.Engine.Call(context.Background(), "buildSubmitRequest", map[string]any{
					"baseUrl":         "https://provider.example",
					"apiKey":          "fixture-key",
					"model":           "seedance-2-6-flash",
					"upstreamModel":   "fixture-metadata-flash-720p",
					"videoProfile":    modelcontracts.VideoProfileSeedanceMetadataOpenAI,
					"fixedResolution": tc.fixedRes,
					"requestBody":     tc.reqBody,
				})
				require.ErrorContains(t, callErr, tc.wantError)
			})
		}
	})

	t.Run("extractUsageOnComplete accepts string seconds and ignores wall-clock duration", func(t *testing.T) {
		res, callErr := plugin.Engine.Call(context.Background(), "extractUsageOnComplete",
			map[string]any{"model": "seedance-2-6-flash", "upstreamModel": "fixture-metadata-flash-720p"},
			map[string]any{"status": "SUCCESS"},
			map[string]any{"model": "seedance-2.6-flash", "status": "completed", "seconds": "5", "duration": 160},
		)
		require.NoError(t, callErr)
		assert.Equal(t, map[string]any{"seconds": int64(5)}, res)
	})

	t.Run("happywan metadata profile normalizes uppercase fixedResolution, supports 45s, and validates extractUsage", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			fixedRes string
			reqRes   string
			wantRes  string
		}{
			{name: "480P", fixedRes: "480P", reqRes: "480P", wantRes: "480p"},
			{name: "720P", fixedRes: "720P", reqRes: "720p", wantRes: "720p"},
			{name: "1080P omitted reqRes", fixedRes: "1080P", reqRes: "", wantRes: "1080p"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				reqBody := map[string]any{"model": "happywan", "prompt": "ocean waves", "seconds": 45, "aspect_ratio": "16:9"}
				if tc.reqRes != "" {
					reqBody["resolution"] = tc.reqRes
				}
				ctx := map[string]any{
					"baseUrl":         "https://provider.example",
					"apiKey":          "fixture-key",
					"model":           "happywan",
					"upstreamModel":   "fixture-hw-meta",
					"videoProfile":    modelcontracts.VideoProfileSeedanceMetadataOpenAI,
					"fixedResolution": tc.fixedRes,
					"requestBody":     reqBody,
				}
				reqVal, callErr := plugin.Engine.Call(context.Background(), "buildSubmitRequest", ctx)
				require.NoError(t, callErr)
				reqMap, ok := reqVal.(map[string]any)
				require.True(t, ok)
				body, ok := reqMap["body"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, "45", body["seconds"])
				assert.Equal(t, map[string]any{"resolution": tc.wantRes}, body["metadata"])

				usageVal, usageErr := plugin.Engine.Call(context.Background(), "extractUsage", ctx)
				require.NoError(t, usageErr)
				assert.Equal(t, map[string]any{"seconds": int64(45), "resolution": tc.fixedRes}, usageVal)
			})
		}

		_, mismatchErr := plugin.Engine.Call(context.Background(), "extractUsage", map[string]any{
			"model":           "happywan",
			"upstreamModel":   "fixture-hw-meta",
			"videoProfile":    modelcontracts.VideoProfileSeedanceMetadataOpenAI,
			"fixedResolution": "720P",
			"requestBody":     map[string]any{"model": "happywan", "prompt": "ocean", "seconds": 5, "resolution": "1080P"},
		})
		require.ErrorContains(t, mismatchErr, "does not match 720p route")
	})

	t.Run("muse-video-2-0 metadata profile builds text_to_video and first_frame with 720p usage", func(t *testing.T) {
		t2vCtx := map[string]any{
			"baseUrl":         "https://provider.example",
			"apiKey":          "fixture-key",
			"model":           "muse-video-2-0",
			"upstreamModel":   "fixture-muse-meta",
			"videoProfile":    modelcontracts.VideoProfileSeedanceMetadataOpenAI,
			"fixedResolution": "720p",
			"requestBody":     map[string]any{"model": "muse-video-2-0", "prompt": "neon alley", "seconds": 5, "aspect_ratio": "16:9"},
		}
		reqVal, callErr := plugin.Engine.Call(context.Background(), "buildSubmitRequest", t2vCtx)
		require.NoError(t, callErr)
		body := reqVal.(map[string]any)["body"].(map[string]any)
		assert.Equal(t, "5", body["seconds"])
		assert.Equal(t, "16:9", body["aspect_ratio"])
		assert.Equal(t, map[string]any{"resolution": "720p"}, body["metadata"])
		usageVal, usageErr := plugin.Engine.Call(context.Background(), "extractUsage", t2vCtx)
		require.NoError(t, usageErr)
		assert.Equal(t, map[string]any{"seconds": int64(5), "resolution": "720p"}, usageVal)

		ffCtx := map[string]any{
			"baseUrl":         "https://provider.example",
			"apiKey":          "fixture-key",
			"model":           "muse-video-2-0",
			"upstreamModel":   "fixture-muse-meta",
			"videoProfile":    modelcontracts.VideoProfileSeedanceMetadataOpenAI,
			"fixedResolution": "720p",
			"requestBody": map[string]any{
				"model":           "muse-video-2-0",
				"prompt":          "gentle smile",
				"seconds":         5,
				"aspect_ratio":    "adaptive",
				"input_reference": "https://cdn.example/frame.png",
			},
		}
		ffVal, ffErr := plugin.Engine.Call(context.Background(), "buildSubmitRequest", ffCtx)
		require.NoError(t, ffErr)
		ffBody := ffVal.(map[string]any)["body"].(map[string]any)
		assert.Equal(t, "5", ffBody["seconds"])
		assert.Equal(t, "https://cdn.example/frame.png", ffBody["image_url"])
		assert.Equal(t, map[string]any{"resolution": "720p"}, ffBody["metadata"])
		assert.NotContains(t, ffBody, "aspect_ratio")
	})
}
