package minimaxspeech

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupVoiceCloneDB(t *testing.T) *gorm.DB {
	t.Helper()
	oldDB := model.DB
	oldLogDB := model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.VoiceClone{}, &model.Task{}))
	model.DB = db
	model.LOG_DB = db
	common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
	t.Cleanup(func() {
		model.DB = oldDB
		model.LOG_DB = oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
	})
	return db
}

func makeZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func makeMultipartCtx(t *testing.T, path string, fields map[string]string, fileField, filename string, content []byte) *gin.Context {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		require.NoError(t, w.WriteField(k, v))
	}
	if fileField != "" {
		part, err := w.CreateFormFile(fileField, filename)
		require.NoError(t, err)
		_, err = part.Write(content)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, path, &buf)
	c.Request.Header.Set("Content-Type", w.FormDataContentType())
	return c
}

func TestAsyncTTSLifecycleAndValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupVoiceCloneDB(t)

	var uploadPurposes []string
	var submitBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/files/upload":
			require.NoError(t, r.ParseMultipartForm(10<<20))
			uploadPurposes = append(uploadPurposes, r.FormValue("purpose"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"file":{"file_id":777888},"base_resp":{"status_code":0,"status_msg":"success"}}`)
		case "/v1/t2a_async_v2":
			raw, _ := io.ReadAll(r.Body)
			_ = common.Unmarshal(raw, &submitBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"task_id":123456,"file_id":999000,"usage_characters":12,"base_resp":{"status_code":0,"status_msg":"success"}}`)
		case "/v1/query/t2a_async_query_v2":
			assert.Equal(t, "123456", r.URL.Query().Get("task_id"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"task_id":123456,"status":"Success","file_id":999001,"base_resp":{"status_code":0,"status_msg":"success"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Run("rejects client-supplied text_file_id and oversized text", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech/async", strings.NewReader(`{"model":"minimax-speech-2.8-hd","text_file_id":123,"voice_setting":{"voice_id":"male-qn-qingse"}}`))
		c.Request.Header.Set("Content-Type", "application/json")
		a := &TaskAdaptor{}
		err := a.ValidateRequestAndSetAction(c, &relaycommon.RelayInfo{OriginModelName: "minimax-speech-2.8-hd"})
		require.NotNil(t, err)
		assert.Contains(t, err.Message, "text_file_id")

		c2, _ := gin.CreateTestContext(httptest.NewRecorder())
		c2.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech/async", strings.NewReader(`{"model":"minimax-speech-2.8-hd","text":"`+strings.Repeat("汉", 50001)+`","voice_setting":{"voice_id":"male-qn-qingse"}}`))
		c2.Request.Header.Set("Content-Type", "application/json")
		err = a.ValidateRequestAndSetAction(c2, &relaycommon.RelayInfo{OriginModelName: "minimax-speech-2.8-hd"})
		require.NotNil(t, err)
	})

	t.Run("uploads zip archive, submits async job, reconciles usage, polls, and builds content URL", func(t *testing.T) {
		zipData := makeZipBytes(t, map[string]string{
			"chapter1.txt": "你好AB",
		})
		c := makeMultipartCtx(t, "/v1/audio/speech/async", map[string]string{
			"model":         "minimax-speech-2.8-hd",
			"voice_setting": `{"voice_id":"male-qn-qingse","speed":1.0}`,
			"audio_setting": `{"format":"mp3"}`,
		}, "file", "book.zip", zipData)
		info := &relaycommon.RelayInfo{
			UserId:          1,
			OriginModelName: "minimax-speech-2.8-hd",
			ChannelMeta:     &relaycommon.ChannelMeta{ApiKey: "k", ChannelBaseUrl: srv.URL},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_async_1"},
		}
		a := &TaskAdaptor{}
		a.Init(info)
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		assert.Equal(t, constant.TaskActionAsyncTTS, info.Action)

		tokens, err := a.ExtractTokenUsage(c, info)
		require.NoError(t, err)
		assert.Equal(t, 6, tokens)

		bodyReader, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		resp, err := a.DoRequest(c, info, bodyReader)
		require.NoError(t, err)
		assert.Equal(t, []string{"t2a_async_input"}, uploadPurposes)
		assert.Equal(t, "speech-2.8-hd", submitBody["model"])
		assert.Equal(t, float64(777888), submitBody["text_file_id"])

		parsed, taskErr := a.ParseResponse(c, resp, info)
		require.Nil(t, taskErr)
		assert.Equal(t, "123456", parsed.UpstreamTaskID)
		actualChars, hasActual := a.ExtractSubmittedTokenUsage(parsed.TaskData)
		require.True(t, hasActual)
		assert.Equal(t, 12, actualChars)

		task := &model.Task{
			TaskID:      "task_async_1",
			Action:      constant.TaskActionAsyncTTS,
			Status:      model.TaskStatusInProgress,
			Data:        parsed.TaskData,
			PrivateData: model.TaskPrivateData{UpstreamTaskID: "123456"},
		}
		pollResp, err := a.FetchTask(srv.URL, "k", task, "")
		require.NoError(t, err)
		defer pollResp.Body.Close()
		pollBody, _ := io.ReadAll(pollResp.Body)
		taskInfo, err := a.ParseTaskResult(task, pollResp, pollBody)
		require.NoError(t, err)
		assert.Equal(t, string(model.TaskStatusSuccess), taskInfo.Status)

		task.Status = model.TaskStatusSuccess
		artifacts, err := a.ListArtifacts(task)
		require.NoError(t, err)
		require.Len(t, artifacts, 1)
		contentReq, err := a.BuildContentRequest(c.Request.Context(), task, "audio", nilJSONClientReq())
		require.NoError(t, err)
		assert.Contains(t, contentReq.URL, "file_id=999001")

		// Verify string file_id merges cleanly without dropping submit-time metadata.
		taskStr := &model.Task{
			TaskID: "task_async_str",
			Action: constant.TaskActionAsyncTTS,
			Status: model.TaskStatusInProgress,
			Data:   []byte(`{"task_id":"123456","model":"minimax-speech-2.8-hd","audio_format":"wav","usage_characters":77}`),
		}
		ti, err := a.ParseTaskResult(taskStr, nil, []byte(`{"task_id":"123456","status":"Success","file_id":"999002","base_resp":{"status_code":0,"status_msg":"success"}}`))
		require.NoError(t, err)
		assert.Equal(t, string(model.TaskStatusSuccess), ti.Status)
		merged, err := unmarshalAsyncTTSTaskData(taskStr.Data)
		require.NoError(t, err)
		assert.Equal(t, int64(999002), merged.FileID)
		assert.Equal(t, int64(77), merged.UsageCharacters)
		assert.Equal(t, "minimax-speech-2.8-hd", merged.Model)
		assert.Equal(t, "wav", merged.AudioFormat)
	})

	t.Run("rejects foreign omnimux_ voice in async TTS", func(t *testing.T) {
		require.NoError(t, model.ConfirmVoiceCloneOwner(99, "omnimux_mm_vc_foreign01", "t99"))
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech/async", strings.NewReader(`{"model":"minimax-speech-2.8-hd","text":"hello","voice_setting":{"voice_id":"omnimux_mm_vc_foreign01"}}`))
		c.Request.Header.Set("Content-Type", "application/json")
		err := (&TaskAdaptor{}).ValidateRequestAndSetAction(c, &relaycommon.RelayInfo{UserId: 1, OriginModelName: "minimax-speech-2.8-hd"})
		require.NotNil(t, err)
		assert.Equal(t, http.StatusForbidden, err.StatusCode)
	})
}

func TestVoiceCloneAndDesignOwnershipLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupVoiceCloneDB(t)

	var lastClonePayload map[string]any
	var lastDesignPayload map[string]any
	shouldFailDesign := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/files/upload":
			_, _ = io.WriteString(w, `{"file":{"file_id":445566},"base_resp":{"status_code":0,"status_msg":"success"}}`)
		case "/v1/voice_clone":
			raw, _ := io.ReadAll(r.Body)
			_ = common.Unmarshal(raw, &lastClonePayload)
			_, _ = io.WriteString(w, `{"demo_audio":"https://cdn.example/demo.mp3","extra_info":{"usage_characters":20},"base_resp":{"status_code":0,"status_msg":"success"}}`)
		case "/v1/voice_design":
			raw, _ := io.ReadAll(r.Body)
			_ = common.Unmarshal(raw, &lastDesignPayload)
			if shouldFailDesign {
				_, _ = io.WriteString(w, `{"base_resp":{"status_code":2013,"status_msg":"bad prompt"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"voice_id":"`+lastDesignPayload["voice_id"].(string)+`","trial_audio":"aabb","base_resp":{"status_code":0,"status_msg":"success"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Run("voice clone via JSON base64 uploads, claims/confirms ownership, and reports upfront usage facts", func(t *testing.T) {
		payload := `{"model":"minimax-voice-clone","audio_data":"` + base64.StdEncoding.EncodeToString([]byte("FAKEAUDIO")) + `","format":"mp3","voice_id":"omnimux_mm_vc_user1abc","text":"你好世界","preview_model":"minimax-speech-2.8-hd"}`
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/voices/clone", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			UserId:          10,
			OriginModelName: PublicModelVoiceClone,
			ChannelMeta:     &relaycommon.ChannelMeta{ApiKey: "k", ChannelBaseUrl: srv.URL},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_vc_10"},
		}
		a := &TaskAdaptor{}
		a.Init(info)
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		facts, err := a.ExtractUsageFactsValidated(c, info)
		require.NoError(t, err)
		assert.Equal(t, float64(1), facts["units"])
		assert.Equal(t, float64(8), facts["characters"])

		resp, err := a.DoRequest(c, info, nil)
		require.NoError(t, err)
		assert.Equal(t, "speech-2.8-hd", lastClonePayload["model"])
		parsed, taskErr := a.ParseResponse(c, resp, info)
		require.Nil(t, taskErr)
		require.NotNil(t, parsed.Immediate)
		assert.Equal(t, float64(20), parsed.Immediate.UsageFacts["characters"])

		owner, found, err := model.GetVoiceCloneOwner("omnimux_mm_vc_user1abc")
		require.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, 10, owner)
	})

	t.Run("voice design releases pending claim on upstream base_resp error and confirms on success", func(t *testing.T) {
		shouldFailDesign = true
		body := `{"model":"minimax-voice-design","prompt":"deep voice","preview_text":"你好","voice_id":"omnimux_mm_vd_retry01"}`
		c1, _ := gin.CreateTestContext(httptest.NewRecorder())
		c1.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/voices/design", strings.NewReader(body))
		c1.Request.Header.Set("Content-Type", "application/json")
		info1 := &relaycommon.RelayInfo{
			UserId:          11,
			OriginModelName: PublicModelVoiceDesign,
			ChannelMeta:     &relaycommon.ChannelMeta{ApiKey: "k", ChannelBaseUrl: srv.URL},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_vd_fail"},
		}
		a1 := &TaskAdaptor{}
		a1.Init(info1)
		require.Nil(t, a1.ValidateRequestAndSetAction(c1, info1))
		br1, err := a1.BuildRequestBody(c1, info1)
		require.NoError(t, err)
		resp1, err := a1.DoRequest(c1, info1, br1)
		require.NoError(t, err)
		_, taskErr := a1.ParseResponse(c1, resp1, info1)
		require.NotNil(t, taskErr)

		var count int64
		require.NoError(t, db.Model(&model.VoiceClone{}).Where("speaker_id = ?", "omnimux_mm_vd_retry01").Count(&count).Error)
		assert.Zero(t, count, "failed voice design must release pending claim")

		shouldFailDesign = false
		c2, _ := gin.CreateTestContext(httptest.NewRecorder())
		c2.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/voices/design", strings.NewReader(body))
		c2.Request.Header.Set("Content-Type", "application/json")
		info2 := &relaycommon.RelayInfo{
			UserId:          11,
			OriginModelName: PublicModelVoiceDesign,
			ChannelMeta:     &relaycommon.ChannelMeta{ApiKey: "k", ChannelBaseUrl: srv.URL},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_vd_ok"},
		}
		a2 := &TaskAdaptor{}
		a2.Init(info2)
		require.Nil(t, a2.ValidateRequestAndSetAction(c2, info2))
		br2, err := a2.BuildRequestBody(c2, info2)
		require.NoError(t, err)
		resp2, err := a2.DoRequest(c2, info2, br2)
		require.NoError(t, err)
		parsed2, taskErr := a2.ParseResponse(c2, resp2, info2)
		require.Nil(t, taskErr)
		require.NotNil(t, parsed2.Immediate)
		assert.Equal(t, float64(4), parsed2.Immediate.UsageFacts["characters"])
		owned, err := model.UserOwnsVoiceClone(11, "omnimux_mm_vd_retry01")
		require.NoError(t, err)
		assert.True(t, owned)
	})

	t.Run("voice design retains pending claim on ambiguous post-2xx decode failure", func(t *testing.T) {
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"voice_id":"omnimux_mm_vd_ambig01",`)
		}))
		defer badSrv.Close()

		body := `{"model":"minimax-voice-design","prompt":"warm voice","preview_text":"你好","voice_id":"omnimux_mm_vd_ambig01"}`
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/voices/design", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			UserId:          12,
			OriginModelName: PublicModelVoiceDesign,
			ChannelMeta:     &relaycommon.ChannelMeta{ApiKey: "k", ChannelBaseUrl: badSrv.URL},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{PublicTaskID: "task_vd_ambig"},
		}
		a := &TaskAdaptor{}
		a.Init(info)
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		br, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		resp, err := a.DoRequest(c, info, br)
		require.NoError(t, err)
		_, taskErr := a.ParseResponse(c, resp, info)
		require.NotNil(t, taskErr)
		assert.Equal(t, "unmarshal_response_failed", taskErr.Code)

		var rec model.VoiceClone
		require.NoError(t, db.Where("speaker_id = ?", "omnimux_mm_vd_ambig01").First(&rec).Error)
		assert.Equal(t, "pending", rec.Status)
		assert.Equal(t, 12, rec.UserId)
	})
}

func nilJSONClientReq() channelClientReqAlias {
	return channelClientReqAlias{Method: http.MethodGet}
}

type channelClientReqAlias = struct {
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers,omitempty"`
}
