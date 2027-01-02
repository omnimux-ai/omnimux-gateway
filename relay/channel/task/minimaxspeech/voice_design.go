package minimaxspeech

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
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

type voiceDesignRequest struct {
	Model         string `json:"model,omitempty"`
	Prompt        string `json:"prompt"`
	PreviewText   string `json:"preview_text"`
	VoiceID       string `json:"voice_id,omitempty"`
	AigcWatermark *bool  `json:"aigc_watermark,omitempty"`
}

type parsedVoiceDesign struct {
	req          voiceDesignRequest
	previewChars int
}

func (a *TaskAdaptor) validateVoiceDesign(c *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	var req voiceDesignRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	if strings.TrimSpace(info.OriginModelName) == "" {
		info.OriginModelName = PublicModelVoiceDesign
	}
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.PreviewText = strings.TrimSpace(req.PreviewText)
	if req.Prompt == "" {
		return service.TaskErrorWrapperLocal(errors.New("prompt is required"), "invalid_request", http.StatusBadRequest)
	}
	if req.PreviewText == "" {
		return service.TaskErrorWrapperLocal(errors.New("preview_text is required"), "invalid_request", http.StatusBadRequest)
	}
	if utf8.RuneCountInString(req.PreviewText) > maxVoiceDesignTextRunes {
		return service.TaskErrorWrapperLocal(fmt.Errorf("preview_text exceeds maximum %d characters", maxVoiceDesignTextRunes), "invalid_request", http.StatusBadRequest)
	}
	req.VoiceID = strings.TrimSpace(req.VoiceID)
	if req.VoiceID == "" {
		req.VoiceID = generateVoiceID(VoiceDesignPrefix)
	}
	if err := validateMiniMaxVoiceID(req.VoiceID); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_voice_id", http.StatusBadRequest)
	}
	if model.DB != nil && info.UserId > 0 {
		if err := model.VerifyVoiceCloneOwnershipAvailable(info.UserId, req.VoiceID); err != nil {
			if errors.Is(err, model.ErrVoiceCloneOwnedByOther) {
				return service.TaskErrorWrapperLocal(err, "voice_speaker_forbidden", http.StatusForbidden)
			}
			return service.TaskErrorWrapper(err, "voice_owner_check_failed", http.StatusInternalServerError)
		}
	}
	a.designParsed = &parsedVoiceDesign{
		req:          req,
		previewChars: dto.CountMiniMaxTTSBillableChars(req.PreviewText),
	}
	info.Action = constant.TaskActionVoiceDesign
	return nil
}

func (a *TaskAdaptor) doVoiceDesignRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	if a.designParsed == nil {
		return nil, &channel.TaskRequestNotSentError{Err: errors.New("voice design request not parsed")}
	}
	if model.DB != nil && info != nil && info.UserId > 0 {
		claimedNew, claimErr := model.ClaimOrVerifyVoiceCloneOwner(info.UserId, a.designParsed.req.VoiceID, info.PublicTaskID)
		if claimErr != nil {
			return nil, &channel.TaskRequestNotSentError{Err: claimErr}
		}
		a.claimedNew = claimedNew
		a.claimedUserID = info.UserId
		a.claimedVoiceID = a.designParsed.req.VoiceID
	}
	release := func() {
		if a.claimedNew && a.claimedVoiceID != "" {
			model.ReleaseVoiceCloneClaim(a.claimedUserID, a.claimedVoiceID)
			a.claimedNew = false
		}
	}
	resp, err := channel.DoTaskApiRequest(a, c, info, requestBody)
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

func (a *TaskAdaptor) parseVoiceDesignSubmit(resp *http.Response, info *relaycommon.RelayInfo) (*channel.TaskSubmitResponse, *taskdto.TaskError) {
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
		VoiceID    string          `json:"voice_id"`
		TrialAudio string          `json:"trial_audio"`
		BaseResp   miniMaxBaseResp `json:"base_resp"`
	}
	if err := common.Unmarshal(body, &upstream); err != nil {
		// Retain pending ownership claim on ambiguous post-2xx decode failures so another tenant cannot hijack the voice.
		return nil, service.TaskErrorWrapper(err, "unmarshal_response_failed", http.StatusBadGateway)
	}
	if upstream.BaseResp.StatusCode != 0 {
		release()
		return nil, service.TaskErrorWrapperLocal(
			fmt.Errorf("minimax voice design error %d: %s", upstream.BaseResp.StatusCode, upstream.BaseResp.StatusMsg),
			"upstream_voice_design_failed",
			minimax.MapMiniMaxStatusCode(upstream.BaseResp.StatusCode),
		)
	}
	voiceID := strings.TrimSpace(upstream.VoiceID)
	if voiceID == "" && a.designParsed != nil {
		voiceID = a.designParsed.req.VoiceID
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
		if a.designParsed != nil && a.designParsed.req.VoiceID != "" && a.designParsed.req.VoiceID != voiceID {
			_ = model.ConfirmVoiceCloneOwner(ownerID, a.designParsed.req.VoiceID, publicTaskID)
		}
		a.claimedNew = false
	}
	prompt := ""
	previewChars := 0
	if a.designParsed != nil {
		prompt = a.designParsed.req.Prompt
		previewChars = a.designParsed.previewChars
	}
	data := voiceRecordTaskData{
		VoiceID:   voiceID,
		VoiceType: "voice_generation",
		Provider:  "minimax",
		Prompt:    prompt,
	}
	taskData, err := common.Marshal(data)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "marshal_task_data_failed", http.StatusInternalServerError)
	}
	return &channel.TaskSubmitResponse{
		UpstreamTaskID: voiceID,
		TaskData:       taskData,
		ClientResponse: map[string]any{
			"voice_id":    voiceID,
			"voice_type":  "voice_generation",
			"trial_audio": upstream.TrialAudio,
		},
		Immediate: &relaycommon.TaskInfo{
			Status:     string(model.TaskStatusSuccess),
			Progress:   taskcommon.ProgressComplete,
			UsageFacts: map[string]any{"units": float64(1), "characters": float64(previewChars)},
		},
	}, nil
}

func (a *TaskAdaptor) buildVoiceDesignBody() (io.Reader, error) {
	if a.designParsed == nil {
		return nil, errors.New("voice design request not parsed")
	}
	payload := map[string]any{
		"prompt":       a.designParsed.req.Prompt,
		"preview_text": a.designParsed.req.PreviewText,
		"voice_id":     a.designParsed.req.VoiceID,
	}
	if a.designParsed.req.AigcWatermark != nil {
		payload["aigc_watermark"] = *a.designParsed.req.AigcWatermark
	}
	encoded, err := common.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(encoded), nil
}
