package minimaxspeech

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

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

var validVoiceCloneAudioExts = map[string]bool{
	".mp3": true,
	".m4a": true,
	".wav": true,
}

type voiceCloneJSONRequest struct {
	Model             string `json:"model,omitempty"`
	FileID            *int64 `json:"file_id,omitempty"`
	VoiceID           string `json:"voice_id,omitempty"`
	AudioData         string `json:"audio_data,omitempty"`
	Audio             string `json:"audio,omitempty"`
	Format            string `json:"format,omitempty"`
	PromptAudioData   string `json:"prompt_audio_data,omitempty"`
	PromptAudioFormat string `json:"prompt_audio_format,omitempty"`
	PromptText        string `json:"prompt_text,omitempty"`
	ClonePrompt       *struct {
		PromptAudio *int64 `json:"prompt_audio,omitempty"`
		PromptText  string `json:"prompt_text,omitempty"`
	} `json:"clone_prompt,omitempty"`
	Text                    string   `json:"text,omitempty"`
	PreviewModel            string   `json:"preview_model,omitempty"`
	TTSModel                string   `json:"tts_model,omitempty"`
	LanguageBoost           string   `json:"language_boost,omitempty"`
	TextValidation          string   `json:"text_validation,omitempty"`
	Accuracy                *float64 `json:"accuracy,omitempty"`
	NeedNoiseReduction      *bool    `json:"need_noise_reduction,omitempty"`
	NeedVolumeNormalization *bool    `json:"need_volume_normalization,omitempty"`
	AigcWatermark           *bool    `json:"aigc_watermark,omitempty"`
}

type parsedVoiceClone struct {
	voiceID                 string
	audioFilename           string
	audioBytes              []byte
	promptFilename          string
	promptBytes             []byte
	promptText              string
	text                    string
	previewModel            string
	previewChars            int
	languageBoost           string
	textValidation          string
	accuracy                *float64
	needNoiseReduction      *bool
	needVolumeNormalization *bool
	aigcWatermark           *bool
}

type voiceRecordTaskData struct {
	VoiceID   string          `json:"voice_id"`
	VoiceType string          `json:"voice_type"`
	Provider  string          `json:"provider"`
	Prompt    string          `json:"prompt,omitempty"`
	DemoAudio string          `json:"demo_audio,omitempty"`
	ExtraInfo json.RawMessage `json:"extra_info,omitempty"`
}

func normalizeAudioExt(rawFormat, fallback string) string {
	f := strings.ToLower(strings.TrimSpace(rawFormat))
	if f == "" {
		return fallback
	}
	if !strings.HasPrefix(f, ".") {
		f = "." + f
	}
	return f
}

func decodeBase64Bytes(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if idx := strings.Index(trimmed, ","); idx != -1 && strings.HasPrefix(strings.ToLower(trimmed[:idx]), "data:") {
		trimmed = trimmed[idx+1:]
	}
	return base64.StdEncoding.DecodeString(trimmed)
}

func (a *TaskAdaptor) validateVoiceClone(c *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if c == nil || c.Request == nil {
		return service.TaskErrorWrapperLocal(errors.New("request context is required"), "invalid_request", http.StatusBadRequest)
	}
	var parsed parsedVoiceClone
	contentType := strings.ToLower(c.Request.Header.Get("Content-Type"))
	if strings.HasPrefix(contentType, "multipart/") {
		form, err := common.ParseMultipartFormReusable(c)
		if err != nil {
			return service.TaskErrorWrapperLocal(fmt.Errorf("invalid multipart form: %w", err), "invalid_request", http.StatusBadRequest)
		}
		if strings.TrimSpace(firstForm(form.Value, "file_id")) != "" {
			return service.TaskErrorWrapperLocal(errors.New("client-supplied file_id is not allowed; upload the audio file directly"), "invalid_request", http.StatusBadRequest)
		}
		files := form.File["file"]
		if len(files) == 0 {
			files = form.File["audio"]
		}
		if len(files) == 0 {
			return service.TaskErrorWrapperLocal(errors.New("audio file is required"), "audio_required", http.StatusBadRequest)
		}
		fh := files[0]
		if fh.Size > maxVoiceCloneAudioBytes {
			return service.TaskErrorWrapperLocal(fmt.Errorf("audio file exceeds the 20MB limit"), "audio_too_large", http.StatusBadRequest)
		}
		ext := strings.ToLower(filepath.Ext(fh.Filename))
		if !validVoiceCloneAudioExts[ext] {
			return service.TaskErrorWrapperLocal(fmt.Errorf("unsupported audio format %q (mp3, m4a, wav)", ext), "unsupported_audio_format", http.StatusBadRequest)
		}
		f, err := fh.Open()
		if err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxVoiceCloneAudioBytes+1))
		if err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if len(data) > maxVoiceCloneAudioBytes {
			return service.TaskErrorWrapperLocal(errors.New("audio file exceeds the 20MB limit"), "audio_too_large", http.StatusBadRequest)
		}
		parsed.audioFilename = fh.Filename
		parsed.audioBytes = data

		if promptFiles := form.File["prompt_audio"]; len(promptFiles) > 0 {
			pfh := promptFiles[0]
			if pfh.Size > maxVoiceCloneAudioBytes {
				return service.TaskErrorWrapperLocal(errors.New("prompt_audio exceeds the 20MB limit"), "audio_too_large", http.StatusBadRequest)
			}
			pext := strings.ToLower(filepath.Ext(pfh.Filename))
			if !validVoiceCloneAudioExts[pext] {
				return service.TaskErrorWrapperLocal(fmt.Errorf("unsupported prompt_audio format %q (mp3, m4a, wav)", pext), "unsupported_audio_format", http.StatusBadRequest)
			}
			pf, err := pfh.Open()
			if err != nil {
				return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
			}
			defer pf.Close()
			pdata, err := io.ReadAll(io.LimitReader(pf, maxVoiceCloneAudioBytes+1))
			if err != nil {
				return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
			}
			if len(pdata) > maxVoiceCloneAudioBytes {
				return service.TaskErrorWrapperLocal(errors.New("prompt_audio exceeds the 20MB limit"), "audio_too_large", http.StatusBadRequest)
			}
			parsed.promptFilename = pfh.Filename
			parsed.promptBytes = pdata
		}

		parsed.voiceID = strings.TrimSpace(firstForm(form.Value, "voice_id"))
		parsed.promptText = strings.TrimSpace(firstForm(form.Value, "prompt_text"))
		parsed.text = strings.TrimSpace(firstForm(form.Value, "text"))
		parsed.previewModel = strings.TrimSpace(firstForm(form.Value, "preview_model"))
		if parsed.previewModel == "" {
			parsed.previewModel = strings.TrimSpace(firstForm(form.Value, "tts_model"))
		}
		parsed.languageBoost = strings.TrimSpace(firstForm(form.Value, "language_boost"))
		parsed.textValidation = strings.TrimSpace(firstForm(form.Value, "text_validation"))
		if raw := strings.TrimSpace(firstForm(form.Value, "accuracy")); raw != "" {
			v, parseErr := strconv.ParseFloat(raw, 64)
			if parseErr != nil {
				return service.TaskErrorWrapperLocal(fmt.Errorf("invalid accuracy: %w", parseErr), "invalid_request", http.StatusBadRequest)
			}
			parsed.accuracy = &v
		}
		for _, pair := range []struct {
			key  string
			dest **bool
		}{
			{"need_noise_reduction", &parsed.needNoiseReduction},
			{"need_volume_normalization", &parsed.needVolumeNormalization},
			{"aigc_watermark", &parsed.aigcWatermark},
		} {
			if raw := strings.TrimSpace(firstForm(form.Value, pair.key)); raw != "" {
				v, parseErr := strconv.ParseBool(raw)
				if parseErr != nil {
					return service.TaskErrorWrapperLocal(fmt.Errorf("invalid %s: %w", pair.key, parseErr), "invalid_request", http.StatusBadRequest)
				}
				*pair.dest = &v
			}
		}
	} else {
		var req voiceCloneJSONRequest
		if err := common.UnmarshalBodyReusable(c, &req); err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if req.FileID != nil || (req.ClonePrompt != nil && req.ClonePrompt.PromptAudio != nil) {
			return service.TaskErrorWrapperLocal(errors.New("client-supplied file_id or clone_prompt.prompt_audio is not allowed"), "invalid_request", http.StatusBadRequest)
		}
		rawAudio := strings.TrimSpace(req.AudioData)
		if rawAudio == "" {
			rawAudio = strings.TrimSpace(req.Audio)
		}
		if rawAudio == "" {
			return service.TaskErrorWrapperLocal(errors.New("audio_data (base64) or multipart file is required"), "audio_required", http.StatusBadRequest)
		}
		decoded, err := decodeBase64Bytes(rawAudio)
		if err != nil {
			return service.TaskErrorWrapperLocal(fmt.Errorf("invalid base64 audio_data: %w", err), "invalid_request", http.StatusBadRequest)
		}
		if len(decoded) > maxVoiceCloneAudioBytes {
			return service.TaskErrorWrapperLocal(errors.New("audio file exceeds the 20MB limit"), "audio_too_large", http.StatusBadRequest)
		}
		ext := normalizeAudioExt(req.Format, ".mp3")
		if !validVoiceCloneAudioExts[ext] {
			return service.TaskErrorWrapperLocal(fmt.Errorf("unsupported audio format %q (mp3, m4a, wav)", ext), "unsupported_audio_format", http.StatusBadRequest)
		}
		parsed.audioFilename = "clone" + ext
		parsed.audioBytes = decoded

		if strings.TrimSpace(req.PromptAudioData) != "" {
			pdecoded, err := decodeBase64Bytes(req.PromptAudioData)
			if err != nil {
				return service.TaskErrorWrapperLocal(fmt.Errorf("invalid base64 prompt_audio_data: %w", err), "invalid_request", http.StatusBadRequest)
			}
			if len(pdecoded) > maxVoiceCloneAudioBytes {
				return service.TaskErrorWrapperLocal(errors.New("prompt_audio exceeds the 20MB limit"), "audio_too_large", http.StatusBadRequest)
			}
			pext := normalizeAudioExt(req.PromptAudioFormat, ".mp3")
			if !validVoiceCloneAudioExts[pext] {
				return service.TaskErrorWrapperLocal(fmt.Errorf("unsupported prompt_audio format %q (mp3, m4a, wav)", pext), "unsupported_audio_format", http.StatusBadRequest)
			}
			parsed.promptFilename = "prompt" + pext
			parsed.promptBytes = pdecoded
		}
		parsed.voiceID = strings.TrimSpace(req.VoiceID)
		parsed.promptText = strings.TrimSpace(req.PromptText)
		if parsed.promptText == "" && req.ClonePrompt != nil {
			parsed.promptText = strings.TrimSpace(req.ClonePrompt.PromptText)
		}
		parsed.text = strings.TrimSpace(req.Text)
		parsed.previewModel = strings.TrimSpace(req.PreviewModel)
		if parsed.previewModel == "" {
			parsed.previewModel = strings.TrimSpace(req.TTSModel)
		}
		parsed.languageBoost = strings.TrimSpace(req.LanguageBoost)
		parsed.textValidation = strings.TrimSpace(req.TextValidation)
		parsed.accuracy = req.Accuracy
		parsed.needNoiseReduction = req.NeedNoiseReduction
		parsed.needVolumeNormalization = req.NeedVolumeNormalization
		parsed.aigcWatermark = req.AigcWatermark
	}

	if strings.TrimSpace(info.OriginModelName) == "" {
		info.OriginModelName = PublicModelVoiceClone
	}

	if len(parsed.promptBytes) > 0 && parsed.promptText == "" {
		return service.TaskErrorWrapperLocal(errors.New("prompt_text is required when prompt_audio is provided"), "invalid_request", http.StatusBadRequest)
	}
	if utf8.RuneCountInString(parsed.text) > maxVoiceCloneTextRunes {
		return service.TaskErrorWrapperLocal(fmt.Errorf("preview text exceeds maximum %d characters", maxVoiceCloneTextRunes), "invalid_request", http.StatusBadRequest)
	}
	if utf8.RuneCountInString(parsed.textValidation) > maxTextValidationRunes {
		return service.TaskErrorWrapperLocal(fmt.Errorf("text_validation exceeds maximum %d characters", maxTextValidationRunes), "invalid_request", http.StatusBadRequest)
	}
	if parsed.accuracy != nil && (math.IsNaN(*parsed.accuracy) || math.IsInf(*parsed.accuracy, 0) || *parsed.accuracy < 0 || *parsed.accuracy > 1) {
		return service.TaskErrorWrapperLocal(errors.New("accuracy must be between 0 and 1"), "invalid_request", http.StatusBadRequest)
	}

	if dur, durErr := common.GetAudioDuration(c.Request.Context(), bytes.NewReader(parsed.audioBytes), filepath.Ext(parsed.audioFilename)); durErr == nil && dur > 0 {
		if dur < 10 || dur > 300 {
			return service.TaskErrorWrapperLocal(fmt.Errorf("clone audio duration %.2fs must be between 10s and 300s", dur), "invalid_audio_duration", http.StatusBadRequest)
		}
	}
	if len(parsed.promptBytes) > 0 {
		if dur, durErr := common.GetAudioDuration(c.Request.Context(), bytes.NewReader(parsed.promptBytes), filepath.Ext(parsed.promptFilename)); durErr == nil && dur >= 8 {
			return service.TaskErrorWrapperLocal(fmt.Errorf("prompt_audio duration %.2fs must be less than 8s", dur), "invalid_audio_duration", http.StatusBadRequest)
		}
	}

	if parsed.text != "" {
		parsed.previewChars = dto.CountMiniMaxTTSBillableChars(parsed.text)
		if parsed.previewModel == "" {
			parsed.previewModel = "speech-2.8-hd"
		} else {
			parsed.previewModel = minimax.ResolveUpstreamSpeechModel(nil, parsed.previewModel)
		}
	}

	if parsed.voiceID == "" {
		parsed.voiceID = generateVoiceID(VoiceClonePrefix)
	}
	if err := validateMiniMaxVoiceID(parsed.voiceID); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_voice_id", http.StatusBadRequest)
	}
	if model.DB != nil && info.UserId > 0 {
		if err := model.VerifyVoiceCloneOwnershipAvailable(info.UserId, parsed.voiceID); err != nil {
			if errors.Is(err, model.ErrVoiceCloneOwnedByOther) {
				return service.TaskErrorWrapperLocal(err, "voice_speaker_forbidden", http.StatusForbidden)
			}
			return service.TaskErrorWrapper(err, "voice_owner_check_failed", http.StatusInternalServerError)
		}
	}

	a.cloneParsed = &parsed
	info.Action = constant.TaskActionVoiceClone
	return nil
}

func (a *TaskAdaptor) doVoiceCloneRequest(c *gin.Context, info *relaycommon.RelayInfo) (*http.Response, error) {
	p := a.cloneParsed
	if p == nil {
		return nil, &channel.TaskRequestNotSentError{Err: errors.New("voice clone request not parsed")}
	}
	if model.DB != nil && info != nil && info.UserId > 0 {
		claimedNew, claimErr := model.ClaimOrVerifyVoiceCloneOwner(info.UserId, p.voiceID, info.PublicTaskID)
		if claimErr != nil {
			return nil, &channel.TaskRequestNotSentError{Err: claimErr}
		}
		a.claimedNew = claimedNew
		a.claimedUserID = info.UserId
		a.claimedVoiceID = p.voiceID
	}

	release := func() {
		if a.claimedNew && a.claimedVoiceID != "" {
			model.ReleaseVoiceCloneClaim(a.claimedUserID, a.claimedVoiceID)
			a.claimedNew = false
		}
	}

	client, err := service.GetHttpClientWithProxySettings(info.ChannelSetting.Proxy, info.ChannelSetting)
	if err != nil {
		release()
		return nil, &channel.TaskRequestNotSentError{Err: err}
	}
	fileID, err := uploadMiniMaxFile(c.Request.Context(), client, a.baseURL, a.apiKey, "voice_clone", p.audioFilename, p.audioBytes)
	if err != nil {
		release()
		return nil, &channel.TaskRequestNotSentError{Err: err}
	}

	payload := map[string]any{
		"file_id":  fileID,
		"voice_id": p.voiceID,
	}
	if len(p.promptBytes) > 0 {
		promptFileID, pErr := uploadMiniMaxFile(c.Request.Context(), client, a.baseURL, a.apiKey, "prompt_audio", p.promptFilename, p.promptBytes)
		if pErr != nil {
			release()
			return nil, &channel.TaskRequestNotSentError{Err: pErr}
		}
		payload["clone_prompt"] = map[string]any{
			"prompt_audio": promptFileID,
			"prompt_text":  p.promptText,
		}
	}
	if p.text != "" {
		payload["text"] = p.text
		payload["model"] = p.previewModel
	}
	if p.languageBoost != "" {
		payload["language_boost"] = p.languageBoost
	}
	if p.textValidation != "" {
		payload["text_validation"] = p.textValidation
	}
	if p.accuracy != nil {
		payload["accuracy"] = *p.accuracy
	}
	if p.needNoiseReduction != nil {
		payload["need_noise_reduction"] = *p.needNoiseReduction
	}
	if p.needVolumeNormalization != nil {
		payload["need_volume_normalization"] = *p.needVolumeNormalization
	}
	if p.aigcWatermark != nil {
		payload["aigc_watermark"] = *p.aigcWatermark
	}

	encoded, err := common.Marshal(payload)
	if err != nil {
		release()
		return nil, &channel.TaskRequestNotSentError{Err: err}
	}
	resp, err := channel.DoTaskApiRequest(a, c, info, bytes.NewReader(encoded))
	if err != nil {
		var notSent *channel.TaskRequestNotSentError
		if errors.As(err, &notSent) {
			release()
		}
	} else if resp != nil && resp.StatusCode >= 400 && resp.StatusCode < 500 {
		release()
	}
	return resp, err
}

func (a *TaskAdaptor) parseVoiceCloneSubmit(resp *http.Response, info *relaycommon.RelayInfo) (*channel.TaskSubmitResponse, *taskdto.TaskError) {
	defer service.CloseResponseBodyGracefully(resp)
	release := func() {
		if a.claimedNew && a.claimedVoiceID != "" {
			model.ReleaseVoiceCloneClaim(a.claimedUserID, a.claimedVoiceID)
			a.claimedNew = false
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		// Retain pending ownership claim on ambiguous post-2xx read failures so another tenant cannot hijack the voice.
		return nil, service.TaskErrorWrapper(err, "read_response_failed", http.StatusInternalServerError)
	}
	var upstream struct {
		DemoAudio string          `json:"demo_audio"`
		ExtraInfo json.RawMessage `json:"extra_info"`
		BaseResp  miniMaxBaseResp `json:"base_resp"`
	}
	if err := common.Unmarshal(body, &upstream); err != nil {
		// Retain pending ownership claim on ambiguous post-2xx decode failures so another tenant cannot hijack the voice.
		return nil, service.TaskErrorWrapper(err, "unmarshal_response_failed", http.StatusBadGateway)
	}
	if upstream.BaseResp.StatusCode != 0 {
		release()
		return nil, service.TaskErrorWrapperLocal(
			fmt.Errorf("minimax voice clone error %d: %s", upstream.BaseResp.StatusCode, upstream.BaseResp.StatusMsg),
			"upstream_voice_clone_failed",
			minimax.MapMiniMaxStatusCode(upstream.BaseResp.StatusCode),
		)
	}
	voiceID := ""
	previewChars := 0
	if a.cloneParsed != nil {
		voiceID = a.cloneParsed.voiceID
		previewChars = a.cloneParsed.previewChars
	}
	if len(upstream.ExtraInfo) > 0 {
		var extra struct {
			UsageCharacters int64 `json:"usage_characters"`
		}
		if common.Unmarshal(upstream.ExtraInfo, &extra) == nil && extra.UsageCharacters > 0 {
			rounded, clamp := common.QuotaRoundChecked(float64(extra.UsageCharacters))
			if clamp != nil && info != nil && info.QuotaClamp == nil {
				info.QuotaClamp = clamp
			}
			previewChars = rounded
		}
	}

	ownerID := a.claimedUserID
	if ownerID <= 0 && info != nil {
		ownerID = info.UserId
	}
	if model.DB != nil && ownerID > 0 && voiceID != "" {
		publicTaskID := ""
		if info != nil {
			publicTaskID = info.PublicTaskID
		}
		if err := model.ConfirmVoiceCloneOwner(ownerID, voiceID, publicTaskID); err != nil {
			return nil, service.TaskErrorWrapper(err, "voice_owner_confirm_failed", http.StatusInternalServerError)
		}
		a.claimedNew = false
	}

	data := voiceRecordTaskData{
		VoiceID:   voiceID,
		VoiceType: "voice_cloning",
		Provider:  "minimax",
		DemoAudio: strings.TrimSpace(upstream.DemoAudio),
		ExtraInfo: upstream.ExtraInfo,
	}
	taskData, err := common.Marshal(data)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "marshal_task_data_failed", http.StatusInternalServerError)
	}
	clientResp := map[string]any{
		"voice_id":   voiceID,
		"voice_type": "voice_cloning",
		"demo_audio": data.DemoAudio,
	}
	if len(upstream.ExtraInfo) > 0 {
		clientResp["extra_info"] = upstream.ExtraInfo
	}
	return &channel.TaskSubmitResponse{
		UpstreamTaskID: voiceID,
		TaskData:       taskData,
		ClientResponse: clientResp,
		Immediate: &relaycommon.TaskInfo{
			Status:     string(model.TaskStatusSuccess),
			Progress:   taskcommon.ProgressComplete,
			Url:        data.DemoAudio,
			RemoteUrl:  data.DemoAudio,
			UsageFacts: map[string]any{"units": float64(1), "characters": float64(previewChars)},
		},
	}, nil
}
