package minimaxspeech

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/minimax"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

var (
	validAsyncAudioFormats = map[string]bool{
		"mp3": true, "pcm": true, "flac": true, "wav": true,
		"pcmu_raw": true, "pcmu_wav": true, "opus": true,
	}
	validOpusSampleRates = map[int]bool{
		8000: true, 12000: true, 16000: true, 24000: true, 48000: true,
	}
	validVoiceModifyFormats = map[string]bool{
		"mp3": true, "wav": true, "flac": true,
	}
)

type asyncTTSVoiceSetting struct {
	VoiceID              string   `json:"voice_id"`
	Speed                *float64 `json:"speed,omitempty"`
	Vol                  *float64 `json:"vol,omitempty"`
	Pitch                *int     `json:"pitch,omitempty"`
	Emotion              string   `json:"emotion,omitempty"`
	EnglishNormalization *bool    `json:"english_normalization,omitempty"`
}

type asyncTTSAudioSetting struct {
	AudioSampleRate *int   `json:"audio_sample_rate,omitempty"`
	Bitrate         *int   `json:"bitrate,omitempty"`
	Format          string `json:"format,omitempty"`
	Channel         *int   `json:"channel,omitempty"`
}

type asyncTTSVoiceModify struct {
	Pitch        *int   `json:"pitch,omitempty"`
	Intensity    *int   `json:"intensity,omitempty"`
	Timbre       *int   `json:"timbre,omitempty"`
	SoundEffects string `json:"sound_effects,omitempty"`
}

type asyncTTSPronunciationDict struct {
	Tone []string `json:"tone,omitempty"`
}

type asyncTTSRequest struct {
	Model             string                     `json:"model"`
	Text              string                     `json:"text,omitempty"`
	TextFileID        *int64                     `json:"text_file_id,omitempty"`
	VoiceSetting      *asyncTTSVoiceSetting      `json:"voice_setting,omitempty"`
	AudioSetting      *asyncTTSAudioSetting      `json:"audio_setting,omitempty"`
	PronunciationDict *asyncTTSPronunciationDict `json:"pronunciation_dict,omitempty"`
	LanguageBoost     string                     `json:"language_boost,omitempty"`
	VoiceModify       *asyncTTSVoiceModify       `json:"voice_modify,omitempty"`
	AigcWatermark     *bool                      `json:"aigc_watermark,omitempty"`
}

type parsedAsyncTTS struct {
	req           asyncTTSRequest
	uploadName    string
	uploadBytes   []byte
	billableChars int
	audioFormat   string
}

type asyncTTSTaskData struct {
	TaskID          string `json:"task_id"`
	FileID          int64  `json:"file_id,omitempty"`
	UsageCharacters int64  `json:"usage_characters,omitempty"`
	Model           string `json:"model,omitempty"`
	AudioFormat     string `json:"audio_format,omitempty"`
	Status          string `json:"status,omitempty"`
}

func unmarshalAsyncTTSTaskData(raw []byte) (asyncTTSTaskData, error) {
	var wire struct {
		TaskID          string      `json:"task_id"`
		FileID          json.Number `json:"file_id"`
		UsageCharacters int64       `json:"usage_characters"`
		Model           string      `json:"model"`
		AudioFormat     string      `json:"audio_format"`
		Status          string      `json:"status"`
	}
	if err := common.Unmarshal(raw, &wire); err != nil {
		return asyncTTSTaskData{}, err
	}
	var fileID int64
	if rawID := strings.TrimSpace(wire.FileID.String()); rawID != "" {
		if parsed, err := strconv.ParseInt(rawID, 10, 64); err == nil {
			fileID = parsed
		}
	}
	return asyncTTSTaskData{
		TaskID:          wire.TaskID,
		FileID:          fileID,
		UsageCharacters: wire.UsageCharacters,
		Model:           wire.Model,
		AudioFormat:     wire.AudioFormat,
		Status:          wire.Status,
	}, nil
}

func (a *TaskAdaptor) validateAsyncTTS(c *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if c == nil || c.Request == nil {
		return service.TaskErrorWrapperLocal(errors.New("request context is required"), "invalid_request", http.StatusBadRequest)
	}
	var parsed parsedAsyncTTS
	contentType := strings.ToLower(c.Request.Header.Get("Content-Type"))
	if strings.HasPrefix(contentType, "multipart/") {
		form, err := common.ParseMultipartFormReusable(c)
		if err != nil {
			return service.TaskErrorWrapperLocal(fmt.Errorf("invalid multipart form: %w", err), "invalid_request", http.StatusBadRequest)
		}
		if rawID := strings.TrimSpace(firstForm(form.Value, "text_file_id")); rawID != "" {
			return service.TaskErrorWrapperLocal(errors.New("client-supplied text_file_id is not allowed; upload the file directly"), "invalid_request", http.StatusBadRequest)
		}
		parsed.req.Model = strings.TrimSpace(firstForm(form.Value, "model"))
		parsed.req.Text = firstForm(form.Value, "text")
		parsed.req.LanguageBoost = strings.TrimSpace(firstForm(form.Value, "language_boost"))
		if rawWM := strings.TrimSpace(firstForm(form.Value, "aigc_watermark")); rawWM != "" {
			v, parseErr := strconv.ParseBool(rawWM)
			if parseErr != nil {
				return service.TaskErrorWrapperLocal(fmt.Errorf("invalid aigc_watermark: %w", parseErr), "invalid_request", http.StatusBadRequest)
			}
			parsed.req.AigcWatermark = &v
		}
		if err := unmarshalOptionalJSONField(firstForm(form.Value, "voice_setting"), &parsed.req.VoiceSetting, "voice_setting"); err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if err := unmarshalOptionalJSONField(firstForm(form.Value, "audio_setting"), &parsed.req.AudioSetting, "audio_setting"); err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if err := unmarshalOptionalJSONField(firstForm(form.Value, "pronunciation_dict"), &parsed.req.PronunciationDict, "pronunciation_dict"); err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if err := unmarshalOptionalJSONField(firstForm(form.Value, "voice_modify"), &parsed.req.VoiceModify, "voice_modify"); err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if files := form.File["file"]; len(files) > 0 {
			fh := files[0]
			if fh.Size > maxAsyncTTSUploadBytes {
				return service.TaskErrorWrapperLocal(fmt.Errorf("file size %d exceeds maximum %d bytes", fh.Size, maxAsyncTTSUploadBytes), "file_too_large", http.StatusBadRequest)
			}
			ext := strings.ToLower(filepath.Ext(fh.Filename))
			if ext != ".txt" && ext != ".zip" {
				return service.TaskErrorWrapperLocal(fmt.Errorf("unsupported async TTS file extension %q (only .txt and .zip)", ext), "unsupported_file_format", http.StatusBadRequest)
			}
			f, err := fh.Open()
			if err != nil {
				return service.TaskErrorWrapperLocal(fmt.Errorf("open file failed: %w", err), "invalid_request", http.StatusBadRequest)
			}
			defer f.Close()
			data, err := io.ReadAll(io.LimitReader(f, maxAsyncTTSUploadBytes+1))
			if err != nil {
				return service.TaskErrorWrapperLocal(fmt.Errorf("read file failed: %w", err), "invalid_request", http.StatusBadRequest)
			}
			if len(data) > maxAsyncTTSUploadBytes {
				return service.TaskErrorWrapperLocal(fmt.Errorf("file size exceeds maximum %d bytes", maxAsyncTTSUploadBytes), "file_too_large", http.StatusBadRequest)
			}
			parsed.uploadName = fh.Filename
			parsed.uploadBytes = data
		}
	} else {
		if err := common.UnmarshalBodyReusable(c, &parsed.req); err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if parsed.req.TextFileID != nil {
			return service.TaskErrorWrapperLocal(errors.New("client-supplied text_file_id is not allowed; upload the file directly"), "invalid_request", http.StatusBadRequest)
		}
	}

	if strings.TrimSpace(info.OriginModelName) == "" && parsed.req.Model != "" {
		info.OriginModelName = parsed.req.Model
	}
	if strings.TrimSpace(info.OriginModelName) == "" {
		return service.TaskErrorWrapperLocal(errors.New("model is required"), "invalid_request", http.StatusBadRequest)
	}

	hasText := strings.TrimSpace(parsed.req.Text) != ""
	hasFile := len(parsed.uploadBytes) > 0
	if hasText == hasFile {
		return service.TaskErrorWrapperLocal(errors.New("provide exactly one of text or file"), "invalid_request", http.StatusBadRequest)
	}

	if hasText {
		chars := dto.CountMiniMaxTTSBillableChars(parsed.req.Text)
		if chars <= 0 || chars > dto.MiniMaxTTSAsyncMaxBillableChars {
			return service.TaskErrorWrapperLocal(fmt.Errorf("text billable characters %d must be between 1 and %d", chars, dto.MiniMaxTTSAsyncMaxBillableChars), "invalid_text_length", http.StatusBadRequest)
		}
		parsed.billableChars = chars
	} else {
		chars, err := countAsyncUploadBillableChars(parsed.uploadName, parsed.uploadBytes)
		if err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_file", http.StatusBadRequest)
		}
		parsed.billableChars = chars
	}

	if parsed.req.VoiceSetting == nil || strings.TrimSpace(parsed.req.VoiceSetting.VoiceID) == "" {
		return service.TaskErrorWrapperLocal(errors.New("voice_setting.voice_id is required"), "invalid_request", http.StatusBadRequest)
	}
	voiceID := strings.TrimSpace(parsed.req.VoiceSetting.VoiceID)
	parsed.req.VoiceSetting.VoiceID = voiceID
	if err := validateAsyncTTSParams(&parsed.req); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}

	if strings.HasPrefix(strings.ToLower(voiceID), model.VoiceCloneNamespacePrefix) {
		allowed, err := model.CheckVoiceCloneAccess(info.UserId, voiceID)
		if err != nil {
			return service.TaskErrorWrapper(err, "voice_owner_check_failed", http.StatusInternalServerError)
		}
		if !allowed {
			return service.TaskErrorWrapperLocal(fmt.Errorf("voice %q belongs to another user", voiceID), "voice_speaker_forbidden", http.StatusForbidden)
		}
	}

	format := "mp3"
	if parsed.req.AudioSetting != nil && strings.TrimSpace(parsed.req.AudioSetting.Format) != "" {
		format = strings.ToLower(strings.TrimSpace(parsed.req.AudioSetting.Format))
	}
	parsed.audioFormat = format
	a.asyncParsed = &parsed
	info.Action = constant.TaskActionAsyncTTS
	return nil
}

func unmarshalOptionalJSONField[T any](raw string, dest *T, name string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if err := common.UnmarshalJsonStr(trimmed, dest); err != nil {
		return fmt.Errorf("invalid %s JSON: %w", name, err)
	}
	return nil
}

func countAsyncUploadBillableChars(filename string, data []byte) (int, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".txt":
		chars := dto.CountMiniMaxTTSBillableChars(string(data))
		if chars <= 0 || chars > dto.MiniMaxTTSAsyncMaxBillableChars {
			return 0, fmt.Errorf("txt file billable characters %d must be between 1 and %d", chars, dto.MiniMaxTTSAsyncMaxBillableChars)
		}
		return chars, nil
	case ".zip":
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return 0, fmt.Errorf("invalid zip archive: %w", err)
		}
		if len(zr.File) == 0 || len(zr.File) > maxAsyncZipEntries {
			return 0, fmt.Errorf("zip entry count %d must be between 1 and %d", len(zr.File), maxAsyncZipEntries)
		}
		var (
			totalUncompressed int64
			totalChars        int
			contentKind       string
		)
		for _, entry := range zr.File {
			if entry.FileInfo().IsDir() || strings.HasPrefix(filepath.Base(entry.Name), "._") || strings.HasPrefix(entry.Name, "__MACOSX/") {
				continue
			}
			entryExt := strings.ToLower(filepath.Ext(entry.Name))
			if entryExt != ".txt" && entryExt != ".json" {
				return 0, fmt.Errorf("zip entry %q must be .txt or .json", entry.Name)
			}
			if contentKind == "" {
				contentKind = entryExt
			} else if contentKind != entryExt {
				return 0, errors.New("zip entries must share the same format (.txt or .json)")
			}
			rc, err := entry.Open()
			if err != nil {
				return 0, fmt.Errorf("open zip entry %q failed: %w", entry.Name, err)
			}
			remaining := int64(maxAsyncZipUncompressed) - totalUncompressed + 1
			buf, err := io.ReadAll(io.LimitReader(rc, remaining))
			_ = rc.Close()
			if err != nil {
				return 0, fmt.Errorf("read zip entry %q failed: %w", entry.Name, err)
			}
			totalUncompressed += int64(len(buf))
			if totalUncompressed > maxAsyncZipUncompressed {
				return 0, fmt.Errorf("zip uncompressed content exceeds maximum %d bytes", maxAsyncZipUncompressed)
			}
			var entryChars int
			if entryExt == ".txt" {
				entryChars = dto.CountMiniMaxTTSBillableChars(string(buf))
			} else {
				var doc struct {
					Title   string `json:"title"`
					Content string `json:"content"`
					Extra   string `json:"extra"`
				}
				if err := common.Unmarshal(buf, &doc); err != nil {
					return 0, fmt.Errorf("invalid json in zip entry %q: %w", entry.Name, err)
				}
				entryChars = dto.CountMiniMaxTTSBillableChars(doc.Title) +
					dto.CountMiniMaxTTSBillableChars(doc.Content) +
					dto.CountMiniMaxTTSBillableChars(doc.Extra)
			}
			if entryChars > dto.MiniMaxTTSAsyncMaxBillableChars {
				return 0, fmt.Errorf("zip entry %q exceeds per-file limit of %d billable characters", entry.Name, dto.MiniMaxTTSAsyncMaxBillableChars)
			}
			totalChars += entryChars
			if totalChars > dto.MiniMaxTTSAsyncZipMaxBillableChars {
				return 0, fmt.Errorf("zip total billable characters exceed maximum %d", dto.MiniMaxTTSAsyncZipMaxBillableChars)
			}
		}
		if totalChars <= 0 {
			return 0, errors.New("zip archive contains no synthesizable text")
		}
		return totalChars, nil
	default:
		return 0, fmt.Errorf("unsupported file format %q", ext)
	}
}

func validateAsyncTTSParams(req *asyncTTSRequest) error {
	vs := req.VoiceSetting
	if vs.Speed != nil && (math.IsNaN(*vs.Speed) || math.IsInf(*vs.Speed, 0) || *vs.Speed < 0.5 || *vs.Speed > 2.0) {
		return errors.New("voice_setting.speed must be between 0.5 and 2.0")
	}
	if vs.Vol != nil && (math.IsNaN(*vs.Vol) || math.IsInf(*vs.Vol, 0) || *vs.Vol <= 0 || *vs.Vol > 10.0) {
		return errors.New("voice_setting.vol must be in (0, 10]")
	}
	if vs.Pitch != nil && (*vs.Pitch < -12 || *vs.Pitch > 12) {
		return errors.New("voice_setting.pitch must be between -12 and 12")
	}
	format := "mp3"
	if req.AudioSetting != nil && strings.TrimSpace(req.AudioSetting.Format) != "" {
		format = strings.ToLower(strings.TrimSpace(req.AudioSetting.Format))
		if !validAsyncAudioFormats[format] {
			return fmt.Errorf("unsupported audio_setting.format %q", req.AudioSetting.Format)
		}
		if format == "opus" && req.AudioSetting.AudioSampleRate != nil && !validOpusSampleRates[*req.AudioSetting.AudioSampleRate] {
			return fmt.Errorf("unsupported opus sample rate %d", *req.AudioSetting.AudioSampleRate)
		}
	}
	if req.VoiceModify != nil {
		if !validVoiceModifyFormats[format] {
			return fmt.Errorf("voice_modify is only supported for mp3, wav, flac (got %q)", format)
		}
		for name, val := range map[string]*int{
			"voice_modify.pitch":     req.VoiceModify.Pitch,
			"voice_modify.intensity": req.VoiceModify.Intensity,
			"voice_modify.timbre":    req.VoiceModify.Timbre,
		} {
			if val != nil && (*val < -100 || *val > 100) {
				return fmt.Errorf("%s must be between -100 and 100", name)
			}
		}
	}
	return nil
}

func (a *TaskAdaptor) doAsyncTTSRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	if a.asyncParsed != nil && len(a.asyncParsed.uploadBytes) > 0 {
		client, err := service.GetHttpClientWithProxySettings(info.ChannelSetting.Proxy, info.ChannelSetting)
		if err != nil {
			return nil, &channel.TaskRequestNotSentError{Err: err}
		}
		fileID, err := uploadMiniMaxFile(
			c.Request.Context(),
			client,
			a.baseURL,
			a.apiKey,
			"t2a_async_input",
			a.asyncParsed.uploadName,
			a.asyncParsed.uploadBytes,
		)
		if err != nil {
			return nil, &channel.TaskRequestNotSentError{Err: err}
		}
		payload := a.asyncParsed.req
		payload.Model = minimax.ResolveUpstreamSpeechModel(info, payload.Model)
		payload.Text = ""
		payload.TextFileID = &fileID
		encoded, err := common.Marshal(payload)
		if err != nil {
			return nil, &channel.TaskRequestNotSentError{Err: err}
		}
		requestBody = bytes.NewReader(encoded)
	}
	return channel.DoTaskApiRequest(a, c, info, requestBody)
}

func (a *TaskAdaptor) parseAsyncTTSSubmit(resp *http.Response, info *relaycommon.RelayInfo) (*channel.TaskSubmitResponse, *taskdto.TaskError) {
	defer service.CloseResponseBodyGracefully(resp)
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "read_response_failed", http.StatusInternalServerError)
	}
	var upstream struct {
		TaskID          json.Number     `json:"task_id"`
		FileID          json.Number     `json:"file_id"`
		UsageCharacters int64           `json:"usage_characters"`
		BaseResp        miniMaxBaseResp `json:"base_resp"`
	}
	if err := common.Unmarshal(body, &upstream); err != nil {
		return nil, service.TaskErrorWrapper(err, "unmarshal_response_failed", http.StatusBadGateway)
	}
	if upstream.BaseResp.StatusCode != 0 {
		return nil, service.TaskErrorWrapperLocal(
			fmt.Errorf("minimax async TTS error %d: %s", upstream.BaseResp.StatusCode, upstream.BaseResp.StatusMsg),
			"upstream_async_tts_failed",
			minimax.MapMiniMaxStatusCode(upstream.BaseResp.StatusCode),
		)
	}
	taskID := strings.TrimSpace(upstream.TaskID.String())
	if taskID == "" || taskID == "0" {
		return nil, service.TaskErrorWrapperLocal(errors.New("missing task_id in minimax async TTS response"), "upstream_async_tts_failed", http.StatusBadGateway)
	}
	fileID, _ := upstream.FileID.Int64()
	audioFormat := "mp3"
	if a.asyncParsed != nil && a.asyncParsed.audioFormat != "" {
		audioFormat = a.asyncParsed.audioFormat
	}
	modelName := ""
	if info != nil {
		modelName = info.OriginModelName
	}
	data := asyncTTSTaskData{
		TaskID:          taskID,
		FileID:          fileID,
		UsageCharacters: upstream.UsageCharacters,
		Model:           modelName,
		AudioFormat:     audioFormat,
		Status:          "Processing",
	}
	taskData, err := common.Marshal(data)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "marshal_task_data_failed", http.StatusInternalServerError)
	}
	return &channel.TaskSubmitResponse{
		UpstreamTaskID: taskID,
		TaskData:       taskData,
		ClientResponse: map[string]any{
			"status":           "submitted",
			"file_id":          fileID,
			"usage_characters": upstream.UsageCharacters,
		},
	}, nil
}

func (a *TaskAdaptor) parseAsyncTTSResult(task *model.Task, respBody []byte) (*relaycommon.TaskInfo, error) {
	var upstream struct {
		TaskID   json.Number     `json:"task_id"`
		Status   string          `json:"status"`
		FileID   json.Number     `json:"file_id"`
		BaseResp miniMaxBaseResp `json:"base_resp"`
	}
	if err := common.Unmarshal(respBody, &upstream); err != nil {
		return nil, err
	}
	if upstream.BaseResp.StatusCode != 0 {
		return relaycommon.FailTaskInfo(fmt.Sprintf("minimax async TTS error %d: %s", upstream.BaseResp.StatusCode, upstream.BaseResp.StatusMsg)), nil
	}
	info := &relaycommon.TaskInfo{
		TaskID: task.TaskID,
	}
	switch strings.TrimSpace(upstream.Status) {
	case "Success":
		info.Status = string(model.TaskStatusSuccess)
		info.Progress = taskcommon.ProgressComplete
		existing, _ := unmarshalAsyncTTSTaskData(task.Data)
		existing.Status = "Success"
		if fileID, err := upstream.FileID.Int64(); err == nil && fileID > 0 {
			existing.FileID = fileID
		}
		if encoded, mErr := common.Marshal(existing); mErr == nil {
			task.Data = encoded
		}
	case "Failed", "Expired":
		return relaycommon.FailTaskInfo("minimax async TTS task " + strings.ToLower(strings.TrimSpace(upstream.Status))), nil
	case "Processing":
		info.Status = string(model.TaskStatusInProgress)
		info.Progress = taskcommon.ProgressInProgress
		existing, _ := unmarshalAsyncTTSTaskData(task.Data)
		existing.Status = "Processing"
		if fileID, err := upstream.FileID.Int64(); err == nil && fileID > 0 {
			existing.FileID = fileID
		}
		if encoded, mErr := common.Marshal(existing); mErr == nil {
			task.Data = encoded
		}
	default:
		info.Status = string(model.TaskStatusNotStart)
		info.Progress = taskcommon.ProgressSubmitted
	}
	return info, nil
}
