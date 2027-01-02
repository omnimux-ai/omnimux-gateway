package minimaxspeech

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/minimax"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// TaskAdaptor handles MiniMax async long-text TTS, voice cloning, and voice design.
type TaskAdaptor struct {
	taskcommon.BaseBilling

	mode           taskMode
	baseURL        string
	apiKey         string
	asyncParsed    *parsedAsyncTTS
	cloneParsed    *parsedVoiceClone
	designParsed   *parsedVoiceDesign
	claimedNew     bool
	claimedUserID  int
	claimedVoiceID string
}

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	if info == nil || info.ChannelMeta == nil {
		return
	}
	a.baseURL = resolveBaseURL(info.ChannelBaseUrl)
	a.apiKey = strings.TrimSpace(info.ApiKey)
}

func (a *TaskAdaptor) detectMode(c *gin.Context, info *relaycommon.RelayInfo) taskMode {
	if c != nil && c.Request != nil && c.Request.URL != nil {
		switch {
		case strings.HasPrefix(c.Request.URL.Path, "/v1/audio/voices/clone"):
			return modeVoiceClone
		case strings.HasPrefix(c.Request.URL.Path, "/v1/audio/voices/design"):
			return modeVoiceDesign
		case strings.HasPrefix(c.Request.URL.Path, "/v1/audio/speech/async"):
			return modeAsyncTTS
		}
	}
	if info != nil {
		switch strings.ToLower(strings.TrimSpace(info.OriginModelName)) {
		case PublicModelVoiceClone:
			return modeVoiceClone
		case PublicModelVoiceDesign:
			return modeVoiceDesign
		}
	}
	return modeAsyncTTS
}

func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	a.mode = a.detectMode(c, info)
	switch a.mode {
	case modeVoiceClone:
		return a.validateVoiceClone(c, info)
	case modeVoiceDesign:
		return a.validateVoiceDesign(c, info)
	default:
		return a.validateAsyncTTS(c, info)
	}
}

func (a *TaskAdaptor) ExtractUsageFacts(c *gin.Context, info *relaycommon.RelayInfo) map[string]any {
	facts, err := a.ExtractUsageFactsValidated(c, info)
	if err != nil {
		return nil
	}
	return facts
}

func (a *TaskAdaptor) ExtractUsageFactsValidated(_ *gin.Context, info *relaycommon.RelayInfo) (map[string]any, error) {
	if info == nil {
		return nil, errors.New("relay info is required")
	}
	switch a.mode {
	case modeVoiceClone:
		chars := 0
		if a.cloneParsed != nil {
			chars = a.cloneParsed.previewChars
		}
		return map[string]any{"units": float64(1), "characters": float64(chars)}, nil
	case modeVoiceDesign:
		chars := 0
		if a.designParsed != nil {
			chars = a.designParsed.previewChars
		}
		return map[string]any{"units": float64(1), "characters": float64(chars)}, nil
	default:
		return nil, errors.New("async TTS uses token-based character billing")
	}
}

// ExtractTokenUsage returns billable character count for async TTS pre-consume.
func (a *TaskAdaptor) ExtractTokenUsage(_ *gin.Context, _ *relaycommon.RelayInfo) (int, error) {
	if a.mode != modeAsyncTTS || a.asyncParsed == nil {
		return 0, errors.New("token usage is only supported for async TTS")
	}
	return a.asyncParsed.billableChars, nil
}

// ExtractSubmittedTokenUsage extracts MiniMax's authoritative usage_characters
// from the persisted async TTS submit snapshot so pre-consume reconciles at submit.
func (a *TaskAdaptor) ExtractSubmittedTokenUsage(taskData []byte) (int, bool) {
	if a.mode != modeAsyncTTS || len(taskData) == 0 {
		return 0, false
	}
	var data asyncTTSTaskData
	if err := common.Unmarshal(taskData, &data); err != nil || data.UsageCharacters <= 0 {
		return 0, false
	}
	rounded, _ := common.QuotaRoundChecked(float64(data.UsageCharacters))
	return rounded, true
}

func (a *TaskAdaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	base := a.baseURL
	if base == "" && info != nil && info.ChannelMeta != nil {
		base = resolveBaseURL(info.ChannelBaseUrl)
	}
	switch a.mode {
	case modeVoiceClone:
		return base + voiceClonePath, nil
	case modeVoiceDesign:
		return base + voiceDesignPath, nil
	default:
		return base + asyncTTSSubmitPath, nil
	}
}

func (a *TaskAdaptor) BuildRequestHeader(_ *gin.Context, req *http.Request, _ *relaycommon.RelayInfo) error {
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	return nil
}

func (a *TaskAdaptor) BuildRequestBody(_ *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	switch a.mode {
	case modeVoiceClone:
		// Actual multipart uploads and JSON assembly happen in doVoiceCloneRequest.
		return bytes.NewReader(nil), nil
	case modeVoiceDesign:
		return a.buildVoiceDesignBody()
	default:
		if a.asyncParsed == nil {
			return nil, errors.New("async TTS request not parsed")
		}
		if len(a.asyncParsed.uploadBytes) > 0 {
			// File upload happens in doAsyncTTSRequest to obtain text_file_id.
			return bytes.NewReader(nil), nil
		}
		payload := a.asyncParsed.req
		payload.Model = minimax.ResolveUpstreamSpeechModel(info, payload.Model)
		encoded, err := common.Marshal(payload)
		if err != nil {
			return nil, err
		}
		return bytes.NewReader(encoded), nil
	}
}

func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	switch a.mode {
	case modeVoiceClone:
		return a.doVoiceCloneRequest(c, info)
	case modeVoiceDesign:
		return a.doVoiceDesignRequest(c, info, requestBody)
	default:
		return a.doAsyncTTSRequest(c, info, requestBody)
	}
}

func (a *TaskAdaptor) ParseResponse(_ *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*channel.TaskSubmitResponse, *taskdto.TaskError) {
	switch a.mode {
	case modeVoiceClone:
		return a.parseVoiceCloneSubmit(resp, info)
	case modeVoiceDesign:
		return a.parseVoiceDesignSubmit(resp, info)
	default:
		return a.parseAsyncTTSSubmit(resp, info)
	}
}

func (a *TaskAdaptor) GetModelList() []string {
	return []string{
		PublicModelVoiceClone,
		PublicModelVoiceDesign,
		"minimax-speech-2.8-hd",
		"minimax-speech-2.8-turbo",
		"speech-2.8-hd",
		"speech-2.8-turbo",
		"speech-2.6-hd",
		"speech-2.6-turbo",
		"speech-02-hd",
		"speech-02-turbo",
		"speech-01-hd",
		"speech-01-turbo",
	}
}

func (a *TaskAdaptor) GetChannelName() string {
	return "minimax-speech"
}

func (a *TaskAdaptor) FetchTask(baseURL, key string, task *model.Task, proxy string) (*http.Response, error) {
	if task == nil || task.Action != constant.TaskActionAsyncTTS {
		return nil, errors.New("task is not an async TTS job")
	}
	taskID := strings.TrimSpace(task.GetUpstreamTaskID())
	if taskID == "" {
		return nil, errors.New("missing upstream async TTS task_id")
	}
	endpoint := resolveBaseURL(baseURL) + asyncTTSQueryPath + "?task_id=" + url.QueryEscape(taskID)
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(key))
	req.Header.Set("Accept", "application/json")
	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, err
	}
	return client.Do(req)
}

func (a *TaskAdaptor) ParseTaskResult(task *model.Task, _ *http.Response, respBody []byte) (*relaycommon.TaskInfo, error) {
	if task == nil || task.Action != constant.TaskActionAsyncTTS {
		return relaycommon.FailTaskInfo("unexpected non-async-TTS poll"), nil
	}
	return a.parseAsyncTTSResult(task, respBody)
}

func (a *TaskAdaptor) ListArtifacts(task *model.Task) ([]channel.TaskArtifact, error) {
	if task == nil || task.Action != constant.TaskActionAsyncTTS || task.Status != model.TaskStatusSuccess {
		return nil, nil
	}
	var data asyncTTSTaskData
	if err := common.Unmarshal(task.Data, &data); err != nil || data.FileID <= 0 {
		return nil, nil
	}
	return []channel.TaskArtifact{{
		Key:      "audio",
		Type:     "audio",
		MimeType: "application/octet-stream",
	}}, nil
}

func (a *TaskAdaptor) BuildContentRequest(_ context.Context, task *model.Task, artifactKey string, _ channel.TaskArtifactClientRequest) (*channel.TaskContentRequest, error) {
	if artifactKey != "audio" {
		return nil, errors.New("artifact_not_found")
	}
	var data asyncTTSTaskData
	if err := common.Unmarshal(task.Data, &data); err != nil || data.FileID <= 0 {
		return nil, errors.New("artifact_not_found")
	}
	base := a.baseURL
	if base == "" {
		base = resolveBaseURL("")
	}
	endpoint := fmt.Sprintf("%s%s?file_id=%d", base, fileContentPath, data.FileID)
	headers := map[string]string{}
	if a.apiKey != "" {
		headers["Authorization"] = "Bearer " + a.apiKey
	}
	return &channel.TaskContentRequest{
		URL:     endpoint,
		Method:  http.MethodGet,
		Headers: headers,
	}, nil
}

var (
	_ channel.TaskAdaptor                     = (*TaskAdaptor)(nil)
	_ channel.TaskUsageFactsProvider          = (*TaskAdaptor)(nil)
	_ channel.TaskValidatedUsageFactsProvider = (*TaskAdaptor)(nil)
	_ channel.TaskTokenUsageProvider          = (*TaskAdaptor)(nil)
	_ channel.TaskArtifactProvider            = (*TaskAdaptor)(nil)
	_ channel.TaskContentRequestProvider      = (*TaskAdaptor)(nil)
)
