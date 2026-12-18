package volcvoice

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	taskcommon "github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// ---------------------------------------------------------------------------
// 官方命名规范
// ---------------------------------------------------------------------------

func TestValidateCustomSpeakerID(t *testing.T) {
	cases := []struct {
		name    string
		id      string
		wantErr bool
	}{
		{"合法代号（平台命名空间内）", "omnimux_anchorzhfemale01", false},
		{"命名空间外被拒", "anchor_zh_female01", true},
		{"以中划线开头被拒", "-omnimux_anchorvoice", true},
		{"以数字开头被拒", "1omnimux_anchorvoice", true},
		{"以官方保留前缀开头被拒", "S_12345678", true},
		{"以 ICL 前缀开头被拒", "ICL_custom01", true},
		{"过短被拒", "abc", true},
		{"以中划线结尾被拒", "omnimux_anchorvoice-", true},
		{"含非法字符被拒", "omnimux_anchor voice", true},
		{"超长被拒", "omnimux_" + strings.Repeat("a", 257), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateCustomSpeakerID(tc.id)
			if tc.wantErr {
				assert.Error(t, err, "期望被拒绝: %s", tc.id)
			} else {
				assert.NoError(t, err, "期望通过: %s", tc.id)
			}
		})
	}
}

func TestResolveSpeakerIDGeneratesConformingID(t *testing.T) {
	generated := resolveSpeakerID("")
	require.NotEmpty(t, generated)
	// 生成值必须自洽地通过官方命名校验，否则平台自动命名的音色会被上游拒绝。
	assert.NoError(t, validateCustomSpeakerID(generated))

	other := resolveSpeakerID("")
	assert.NotEqual(t, generated, other, "两次生成不应相同")

	assert.Equal(t, "omnimux_keepme", resolveSpeakerID("omnimux_keepme"), "显式代号应原样保留")
}

// ---------------------------------------------------------------------------
// 输入约束
// ---------------------------------------------------------------------------

func TestValidateDemoTextBounds(t *testing.T) {
	assert.NoError(t, validateDemoText(""), "未提供试听文本时不做校验")
	assert.NoError(t, validateDemoText("夜色渐浓，城市的灯火次第亮起。"))
	assert.Error(t, validateDemoText("好"), "低于 4 字应被拒")
	assert.Error(t, validateDemoText(strings.Repeat("测", 301)), "超过 300 字应被拒")
	assert.NoError(t, validateDemoText(strings.Repeat("测", 300)), "边界 300 字应通过")
}

func TestValidateAudioPayload(t *testing.T) {
	t.Run("缺少音频来源被拒", func(t *testing.T) {
		err := validateAudioPayload(&voiceCloneRequest{})
		require.NotNil(t, err)
		assert.Equal(t, "audio_required", err.Code)
	})

	t.Run("不支持格式被拒", func(t *testing.T) {
		err := validateAudioPayload(&voiceCloneRequest{AudioData: "AAAA", Format: "flac"})
		require.NotNil(t, err)
		assert.Equal(t, "unsupported_audio_format", err.Code)
	})

	t.Run("超过官方 10MB 上限被拒", func(t *testing.T) {
		// base64 每 4 字符代表 3 字节，构造刚好超过 10MB 的编码长度。
		oversized := strings.Repeat("A", (maxAudioBytes/3+2)*4)
		err := validateAudioPayload(&voiceCloneRequest{AudioData: oversized})
		require.NotNil(t, err)
		assert.Equal(t, "audio_too_large", err.Code)
	})

	t.Run("合法载荷通过", func(t *testing.T) {
		assert.Nil(t, validateAudioPayload(&voiceCloneRequest{AudioData: "QUJD", Format: "wav"}))
	})
}

// ---------------------------------------------------------------------------
// 请求构造
// ---------------------------------------------------------------------------

func TestBuildRequestBodyMatchesOfficialContract(t *testing.T) {
	language := 0
	denoise := true
	prosody := true
	adaptor := &TaskAdaptor{parsed: &voiceCloneRequest{
		AudioData:    "QUJDRA==",
		Format:       "WAV",
		PromptText:   "欢迎收看今天的节目",
		ProsodyBoost: &prosody,
		Language:     &language,
		SpeakerID:    "omnimux_anchor_zh_female01",
		DemoText:     "这是一段试听文本。",
		Denoise:      &denoise,
	}}

	reader, err := adaptor.BuildRequestBody(nil, &relaycommon.RelayInfo{})
	require.NoError(t, err)

	raw, err := io.ReadAll(reader)
	require.NoError(t, err)

	var body upstreamVoiceCloneBody
	require.NoError(t, common.Unmarshal(raw, &body))

	// 官方规定：使用自定义音色时 speaker_id 必须传固定值。
	assert.Equal(t, "custom_speaker_id", body.SpeakerID)
	assert.Equal(t, "omnimux_anchor_zh_female01", body.CustomSpeakerID)
	assert.Equal(t, "QUJDRA==", body.Audio.Data)
	assert.Equal(t, "wav", body.Audio.Format, "格式应归一化为小写")
	require.NotNil(t, body.Language)
	assert.Equal(t, 0, *body.Language)
	require.NotNil(t, body.ExtraParams)
	assert.Equal(t, "欢迎收看今天的节目", body.ExtraParams.PromptText)
	require.NotNil(t, body.ExtraParams.ProsodyBoost)
	assert.True(t, *body.ExtraParams.ProsodyBoost)
	assert.Equal(t, "这是一段试听文本。", body.ExtraParams.DemoText)
	require.NotNil(t, body.ExtraParams.EnableAudioDenoise)
	assert.True(t, *body.ExtraParams.EnableAudioDenoise)
}

func TestBuildRequestBodyMapsLegacyTextAliasToPromptText(t *testing.T) {
	adaptor := &TaskAdaptor{parsed: &voiceCloneRequest{
		AudioData: "QUJDRA==",
		Text:      "兼容旧字段转写文本",
		SpeakerID: "omnimux_legacy01",
	}}
	reader, err := adaptor.BuildRequestBody(nil, &relaycommon.RelayInfo{})
	require.NoError(t, err)
	raw, err := io.ReadAll(reader)
	require.NoError(t, err)

	var body upstreamVoiceCloneBody
	require.NoError(t, common.Unmarshal(raw, &body))
	require.NotNil(t, body.ExtraParams)
	assert.Equal(t, "兼容旧字段转写文本", body.ExtraParams.PromptText)
}

func TestBuildRequestURLCarriesOfficialPath(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
		want    string
	}{
		{"empty defaults to voice.cn-beijing.volces.com", "", "https://voice.cn-beijing.volces.com/api/v3/tts/voice_clone"},
		{"legacy openspeech remaps to voice.cn-beijing.volces.com", "https://openspeech.bytedance.com", "https://voice.cn-beijing.volces.com/api/v3/tts/voice_clone"},
		{"custom proxy preserved", "https://proxy.example.com", "https://proxy.example.com/api/v3/tts/voice_clone"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			adaptor := &TaskAdaptor{baseURL: tc.baseURL}
			url, err := adaptor.BuildRequestURL(&relaycommon.RelayInfo{})
			require.NoError(t, err)
			assert.Equal(t, tc.want, url)
		})
	}
}

func TestFetchTaskSendsCustomSpeakerQueryBody(t *testing.T) {
	var gotBody map[string]string
	var gotPath string
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotKey = r.Header.Get("X-Api-Key")
		raw, _ := io.ReadAll(r.Body)
		_ = common.Unmarshal(raw, &gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"status":2,"speaker_id":"omnimux_v1"}`))
	}))
	defer srv.Close()

	adaptor := &TaskAdaptor{}
	resp, err := adaptor.FetchTask(srv.URL, "appid|secret_key", &model.Task{TaskID: "omnimux_v1"}, "")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, "/api/v3/tts/get_voice", gotPath)
	assert.Equal(t, "secret_key", gotKey)
	assert.Equal(t, "custom_speaker_id", gotBody["speaker_id"])
	assert.Equal(t, "omnimux_v1", gotBody["custom_speaker_id"])
}

func TestBuildRequestHeaderUsesSingleKeyAuth(t *testing.T) {
	adaptor := &TaskAdaptor{apiKey: "resolved-key"}
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	require.NoError(t, adaptor.BuildRequestHeader(nil, req, &relaycommon.RelayInfo{}))

	assert.Equal(t, "resolved-key", req.Header.Get("X-Api-Key"))
	assert.NotEmpty(t, req.Header.Get("X-Api-Request-Id"), "官方要求必传请求 ID")
	assert.Equal(t, "application/json", req.Header.Get("Content-Type"))
}

func TestExtractVolcengineApiKeyHandlesLegacyPair(t *testing.T) {
	assert.Equal(t, "token-part", extractVolcengineApiKey("appid|token-part"))
	assert.Equal(t, "plain-key", extractVolcengineApiKey("plain-key"))
	assert.Equal(t, "plain-key", extractVolcengineApiKey("  plain-key  "))
}

// ---------------------------------------------------------------------------
// 状态映射（官方状态机 0/1/2/3/4）
// ---------------------------------------------------------------------------

func newVoiceCloneResponse(t *testing.T, payload string) *http.Response {
	t.Helper()
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewBufferString(payload)),
	}
}

func TestParseResponseMapsTerminalStatusImmediately(t *testing.T) {
	adaptor := &TaskAdaptor{parsed: &voiceCloneRequest{SpeakerID: "anchor_zh_female01"}}
	resp := newVoiceCloneResponse(t, `{
		"code": 0,
		"message": "success",
		"speaker_id": "anchor_zh_female01",
		"status": 2,
		"demo_audio": "https://example.com/demo.mp3",
		"available_training_times": 3,
		"create_time": 1700000000000,
		"speaker_status": [{"model_type": 5}]
	}`)

	submit, taskErr := adaptor.ParseResponse(nil, resp, &relaycommon.RelayInfo{})
	require.Nil(t, taskErr)
	require.NotNil(t, submit)
	assert.Equal(t, "anchor_zh_female01", submit.UpstreamTaskID)

	// 上游在提交阶段即返回终态时应直接给出结果，避免无意义轮询。
	require.NotNil(t, submit.Immediate)
	assert.Equal(t, string(model.TaskStatusSuccess), submit.Immediate.Status)
	assert.Equal(t, taskcommon.ProgressComplete, submit.Immediate.Progress)
	assert.Equal(t, "https://example.com/demo.mp3", submit.Immediate.Url)

	var data voiceCloneTaskData
	require.NoError(t, common.Unmarshal(submit.TaskData, &data))
	require.NotNil(t, data.ModelType)
	assert.Equal(t, 5, *data.ModelType, "复刻 2.0 应记录 model_type=5")
	require.NotNil(t, data.AvailableTrainingTimes)
	assert.Equal(t, 3, *data.AvailableTrainingTimes)
	require.NotNil(t, data.CreateTime)
	assert.Equal(t, int64(1700000000000), *data.CreateTime)
}

func TestParseResponseLeavesTrainingInProgressUnpolled(t *testing.T) {
	adaptor := &TaskAdaptor{parsed: &voiceCloneRequest{SpeakerID: "anchor_zh_female01"}}
	resp := newVoiceCloneResponse(t, `{"code":0,"speaker_id":"anchor_zh_female01","status":1}`)

	submit, taskErr := adaptor.ParseResponse(nil, resp, &relaycommon.RelayInfo{})
	require.Nil(t, taskErr)
	require.NotNil(t, submit)
	assert.Nil(t, submit.Immediate, "训练中不应产生终态")
}

func TestParseResponsePreservesCustomSpeakerIDAndHandlesNilParsed(t *testing.T) {
	t.Run("upstream echoing custom_speaker_id sentinel falls back to omnimux_*", func(t *testing.T) {
		adaptor := &TaskAdaptor{parsed: &voiceCloneRequest{SpeakerID: "omnimux_custom01"}}
		resp := newVoiceCloneResponse(t, `{"code":0,"speaker_id":"custom_speaker_id","status":1}`)

		submit, taskErr := adaptor.ParseResponse(nil, resp, &relaycommon.RelayInfo{})
		require.Nil(t, taskErr)
		require.NotNil(t, submit)
		assert.Equal(t, "omnimux_custom01", submit.UpstreamTaskID)

		var data voiceCloneTaskData
		require.NoError(t, common.Unmarshal(submit.TaskData, &data))
		assert.Equal(t, "omnimux_custom01", data.SpeakerID)
		assert.Equal(t, "omnimux_custom01", data.CustomSpeakerID)
	})

	t.Run("nil parsed does not panic", func(t *testing.T) {
		adaptor := &TaskAdaptor{}
		resp := newVoiceCloneResponse(t, `{"code":0,"speaker_id":"omnimux_direct01","status":1}`)

		submit, taskErr := adaptor.ParseResponse(nil, resp, &relaycommon.RelayInfo{})
		require.Nil(t, taskErr)
		require.NotNil(t, submit)
		assert.Equal(t, "omnimux_direct01", submit.UpstreamTaskID)
	})
}

func TestParseResponseSurfacesReadableUpstreamError(t *testing.T) {
	adaptor := &TaskAdaptor{parsed: &voiceCloneRequest{SpeakerID: "anchor_zh_female01"}}
	resp := newVoiceCloneResponse(t, `{"code":45001109,"message":"WERError"}`)

	_, taskErr := adaptor.ParseResponse(nil, resp, &relaycommon.RelayInfo{})
	require.NotNil(t, taskErr)
	assert.Contains(t, taskErr.Message, "45001109")
	assert.Contains(t, taskErr.Message, "差异过大", "错误码应被翻译为可读处置建议")
}

func TestParseTaskResultStatusMapping(t *testing.T) {
	cases := []struct {
		name         string
		payload      string
		wantStatus   string
		wantProgress string
		wantURL      string
	}{
		{"Success 可合成", `{"code":0,"status":2,"demo_audio":"https://example.com/d.mp3"}`, string(model.TaskStatusSuccess), taskcommon.ProgressComplete, "https://example.com/d.mp3"},
		{"Active 可合成", `{"code":0,"status":4,"demo_audio":"https://example.com/d.mp3"}`, string(model.TaskStatusSuccess), taskcommon.ProgressComplete, "https://example.com/d.mp3"},
		{"Training 进行中", `{"code":0,"status":1}`, string(model.TaskStatusInProgress), taskcommon.ProgressInProgress, ""},
		{"NotFound 未开始", `{"code":0,"status":0}`, string(model.TaskStatusNotStart), taskcommon.ProgressSubmitted, ""},
		{"Failed 失败", `{"code":0,"status":3}`, string(model.TaskStatusFailure), "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			adaptor := &TaskAdaptor{}
			task := &model.Task{TaskID: "anchor_zh_female01"}
			info, err := adaptor.ParseTaskResult(task, nil, []byte(tc.payload))
			require.NoError(t, err)
			require.NotNil(t, info)
			assert.Equal(t, tc.wantStatus, info.Status)
			if tc.wantProgress != "" {
				assert.Equal(t, tc.wantProgress, info.Progress)
			}
			assert.Equal(t, tc.wantURL, info.Url)
		})
	}
}

func TestParseTaskResultTreatsUpstreamErrorAsFailure(t *testing.T) {
	adaptor := &TaskAdaptor{}
	info, err := adaptor.ParseTaskResult(&model.Task{TaskID: "x"}, nil, []byte(`{"code":45001112,"message":"SNR error"}`))
	require.NoError(t, err)
	require.NotNil(t, info)
	assert.Equal(t, string(model.TaskStatusFailure), info.Status)
	assert.Contains(t, info.Reason, "信噪比", "失败原因应可读")
}

// ---------------------------------------------------------------------------
// 适配器契约
// ---------------------------------------------------------------------------

func TestAdaptorDeclaresPublicModelAndChannelName(t *testing.T) {
	adaptor := &TaskAdaptor{}
	assert.Equal(t, []string{PublicModelVoiceClone}, adaptor.GetModelList())
	assert.NotEmpty(t, adaptor.GetChannelName())
}

func TestMapUpstreamStatusIgnoresNonTerminal(t *testing.T) {
	training := upstreamStatusTraining
	assert.Nil(t, mapUpstreamStatus(&upstreamVoiceCloneResponse{Status: &training}))
	assert.Nil(t, mapUpstreamStatus(&upstreamVoiceCloneResponse{}))

	active := upstreamStatusActive
	info := mapUpstreamStatus(&upstreamVoiceCloneResponse{Status: &active, DemoAudio: "https://example.com/d.mp3"})
	require.NotNil(t, info)
	assert.Equal(t, string(model.TaskStatusSuccess), info.Status)
}

func TestExtractUsageFactsValidated(t *testing.T) {
	a := &TaskAdaptor{}
	_, err := a.ExtractUsageFactsValidated(nil, nil)
	require.Error(t, err)

	facts, err := a.ExtractUsageFactsValidated(nil, &relaycommon.RelayInfo{OriginModelName: "volc-voice-clone"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"units": float64(1)}, facts)
}

func TestVoiceCloneOwnershipIsolationAndUpstreamPolling(t *testing.T) {
	oldDB := model.DB
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.Task{}, &model.VoiceClone{}))
	model.DB = db
	t.Cleanup(func() {
		model.DB = oldDB
		if sqlDB, dbErr := db.DB(); dbErr == nil {
			_ = sqlDB.Close()
		}
	})

	// H-2: Unknown platform-namespaced voice must fail closed.
	allowed, err := model.CheckVoiceCloneAccess(10, "omnimux_unowned01")
	require.NoError(t, err)
	assert.False(t, allowed, "unknown omnimux_* speaker_id must fail closed")

	// Case-insensitive unknown platform-namespaced voices must also fail closed.
	allowed, err = model.CheckVoiceCloneAccess(10, "OMNIMUX_unowned01")
	require.NoError(t, err)
	assert.False(t, allowed, "mixed-case OMNIMUX_* speaker_id must fail closed")

	// Official preset voices remain usable.
	allowed, err = model.CheckVoiceCloneAccess(10, "zh_female_qingxin")
	require.NoError(t, err)
	assert.True(t, allowed)

	// Non-platform-prefixed pending claims are denied for all callers until active.
	require.NoError(t, db.Create(&model.VoiceClone{
		SpeakerID: "custom_pending_voice",
		UserId:    10,
		TaskID:    "task_pending_custom",
		Status:    "pending",
	}).Error)
	allowed, err = model.CheckVoiceCloneAccess(10, "custom_pending_voice")
	require.NoError(t, err)
	assert.False(t, allowed)
	allowed, err = model.CheckVoiceCloneAccess(20, "custom_pending_voice")
	require.NoError(t, err)
	assert.False(t, allowed)

	// ValidateRequestAndSetAction is read-only: stopping before DoRequest (e.g. billing error)
	// leaves zero rows in voice_clones so another user is not blocked.
	gin.SetMode(gin.TestMode)
	makeCtx := func(body string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/tasks", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		return c
	}
	payload := `{"model":"volc-voice-clone","audio_data":"dGVzdA==","custom_speaker_id":"omnimux_voiceA01"}`
	adaptorValidateOnly := &TaskAdaptor{}
	infoValidateOnly := &relaycommon.RelayInfo{UserId: 10, OriginModelName: PublicModelVoiceClone, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_validate_only"}}
	require.Nil(t, adaptorValidateOnly.ValidateRequestAndSetAction(makeCtx(payload), infoValidateOnly))

	var vcCount int64
	require.NoError(t, db.Model(&model.VoiceClone{}).Where("speaker_id = ?", "omnimux_voiceA01").Count(&vcCount).Error)
	assert.Zero(t, vcCount)
	allowed, err = model.CheckVoiceCloneAccess(10, "omnimux_voiceA01")
	require.NoError(t, err)
	assert.False(t, allowed)

	adaptorPrecheckB := &TaskAdaptor{}
	infoB := &relaycommon.RelayInfo{UserId: 20, OriginModelName: PublicModelVoiceClone, TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_public_b"}}
	require.Nil(t, adaptorPrecheckB.ValidateRequestAndSetAction(makeCtx(payload), infoB))

	// DoRequest releases pending claim on transport error and on HTTP 400 / 500.
	closedSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()

	adaptorTransportErr := &TaskAdaptor{apiKey: "k"}
	infoErr := &relaycommon.RelayInfo{
		UserId:          10,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: closedURL},
		OriginModelName: PublicModelVoiceClone,
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_err_transport"},
	}
	require.Nil(t, adaptorTransportErr.ValidateRequestAndSetAction(makeCtx(payload), infoErr))
	reqBody, err := adaptorTransportErr.BuildRequestBody(makeCtx(payload), infoErr)
	require.NoError(t, err)
	_, doErr := adaptorTransportErr.DoRequest(makeCtx(payload), infoErr, reqBody)
	require.Error(t, doErr)
	require.NoError(t, db.Model(&model.VoiceClone{}).Where("speaker_id = ?", "omnimux_voiceA01").Count(&vcCount).Error)
	assert.Zero(t, vcCount)

	for _, statusCode := range []int{http.StatusBadRequest, http.StatusInternalServerError} {
		errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(statusCode)
			_, _ = w.Write([]byte(`{"message":"upstream failure"}`))
		}))
		adaptorHTTP := &TaskAdaptor{apiKey: "k"}
		infoHTTP := &relaycommon.RelayInfo{
			UserId:          10,
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: errSrv.URL},
			OriginModelName: PublicModelVoiceClone,
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_err_http"},
		}
		require.Nil(t, adaptorHTTP.ValidateRequestAndSetAction(makeCtx(payload), infoHTTP))
		bodyReader, buildErr := adaptorHTTP.BuildRequestBody(makeCtx(payload), infoHTTP)
		require.NoError(t, buildErr)
		httpResp, httpErr := adaptorHTTP.DoRequest(makeCtx(payload), infoHTTP, bodyReader)
		errSrv.Close()
		require.NoError(t, httpErr)
		if httpResp != nil {
			_ = httpResp.Body.Close()
		}
		require.NoError(t, db.Model(&model.VoiceClone{}).Where("speaker_id = ?", "omnimux_voiceA01").Count(&vcCount).Error)
		assert.Zero(t, vcCount, "status %d must release pending voice claim", statusCode)
	}

	// While User 10's DoRequest has an active pending claim in flight, User 20 is blocked
	// (403 on ValidateRequestAndSetAction and TaskRequestNotSentError on DoRequest), and
	// TTS synthesis denies pending claims for all users.
	foreignUpstreamHit := false
	inFlightChecksRan := false
	successSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test-Caller") == "user-20" {
			foreignUpstreamHit = true
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		inFlightChecksRan = true
		var inFlight model.VoiceClone
		require.NoError(t, db.Where("speaker_id = ?", "omnimux_voiceA01").First(&inFlight).Error)
		assert.Equal(t, 10, inFlight.UserId)
		assert.Equal(t, "pending", inFlight.Status)

		allowed10, err10 := model.CheckVoiceCloneAccess(10, "omnimux_voiceA01")
		require.NoError(t, err10)
		assert.False(t, allowed10, "pending claim cannot synthesize before confirmation")
		allowed20, err20 := model.CheckVoiceCloneAccess(20, "omnimux_voiceA01")
		require.NoError(t, err20)
		assert.False(t, allowed20)

		adaptorConflictValidate := &TaskAdaptor{}
		taskErr := adaptorConflictValidate.ValidateRequestAndSetAction(makeCtx(payload), infoB)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusForbidden, taskErr.StatusCode)
		assert.Equal(t, "voice_speaker_forbidden", taskErr.Code)

		// Also simulate TOCTOU race where User 20 validated before User 10 claimed.
		_, raceErr := adaptorPrecheckB.DoRequest(makeCtx(payload), infoB, strings.NewReader("{}"))
		var notSent *channel.TaskRequestNotSentError
		require.ErrorAs(t, raceErr, &notSent)
		assert.True(t, errors.Is(raceErr, model.ErrVoiceCloneOwnedByOther))

		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"speaker_id":"omnimux_voiceA01","status":2}`))
	}))
	defer successSrv.Close()

	infoB.ChannelMeta = &relaycommon.ChannelMeta{ChannelBaseUrl: successSrv.URL}
	adaptorA := &TaskAdaptor{apiKey: "k"}
	infoA := &relaycommon.RelayInfo{
		UserId:          10,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: successSrv.URL},
		OriginModelName: PublicModelVoiceClone,
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_public_a"},
	}
	require.Nil(t, adaptorA.ValidateRequestAndSetAction(makeCtx(payload), infoA))
	bodyA, err := adaptorA.BuildRequestBody(makeCtx(payload), infoA)
	require.NoError(t, err)
	resp, err := adaptorA.DoRequest(makeCtx(payload), infoA, bodyA)
	require.NoError(t, err)
	assert.True(t, inFlightChecksRan)
	assert.False(t, foreignUpstreamHit)

	// Confirm ownership and verify User 10 can synthesize while User 20 cannot.
	_, parseErr := adaptorA.ParseResponse(nil, resp, infoA)
	require.Nil(t, parseErr)

	allowed, err = model.CheckVoiceCloneAccess(10, "omnimux_voiceA01")
	require.NoError(t, err)
	assert.True(t, allowed)
	allowed, err = model.CheckVoiceCloneAccess(20, "omnimux_voiceA01")
	require.NoError(t, err)
	assert.False(t, allowed)

	// Backfill historical task whose public TaskID differs from PrivateData.UpstreamTaskID.
	hist := &model.Task{
		TaskID: "task_public_legacy_99",
		UserId: 33,
		Action: constant.TaskActionVoiceClone,
		Status: model.TaskStatusSuccess,
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "omnimux_legacy99",
		},
	}
	require.NoError(t, db.Create(hist).Error)
	require.NoError(t, model.BackfillVoiceClones())
	require.NoError(t, model.BackfillVoiceClones(), "backfill must be idempotent")

	allowed, err = model.CheckVoiceCloneAccess(33, "omnimux_legacy99")
	require.NoError(t, err)
	assert.True(t, allowed)
	allowed, err = model.CheckVoiceCloneAccess(10, "omnimux_legacy99")
	require.NoError(t, err)
	assert.False(t, allowed)

	// FetchTask must poll using PrivateData.UpstreamTaskID rather than public TaskID.
	var gotBody map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = common.Unmarshal(raw, &gotBody)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"status":2,"speaker_id":"omnimux_legacy99"}`))
	}))
	defer srv.Close()
	pollResp, err := adaptorA.FetchTask(srv.URL, "secret_key", hist, "")
	require.NoError(t, err)
	_ = pollResp.Body.Close()
	assert.Equal(t, "custom_speaker_id", gotBody["speaker_id"])
	assert.Equal(t, "omnimux_legacy99", gotBody["custom_speaker_id"])

	// Polling completion via ParseTaskResult must confirm backfilled pending clones to active.
	inProgressTask := &model.Task{
		TaskID: "task_pending_poll_77",
		UserId: 44,
		Action: constant.TaskActionVoiceClone,
		Status: model.TaskStatusInProgress,
		PrivateData: model.TaskPrivateData{
			UpstreamTaskID: "omnimux_pending_poll77",
		},
	}
	require.NoError(t, db.Create(&model.VoiceClone{
		SpeakerID: "omnimux_pending_poll77",
		UserId:    44,
		TaskID:    inProgressTask.TaskID,
		Status:    "pending",
	}).Error)
	allowedPending, err := model.CheckVoiceCloneAccess(44, "omnimux_pending_poll77")
	require.NoError(t, err)
	assert.False(t, allowedPending)

	taskInfo, pollErr := adaptorA.ParseTaskResult(inProgressTask, nil, []byte(`{"code":0,"status":2,"speaker_id":"omnimux_pending_poll77"}`))
	require.NoError(t, pollErr)
	assert.Equal(t, string(model.TaskStatusSuccess), taskInfo.Status)

	allowedActive, err := model.CheckVoiceCloneAccess(44, "omnimux_pending_poll77")
	require.NoError(t, err)
	assert.True(t, allowedActive)
}
