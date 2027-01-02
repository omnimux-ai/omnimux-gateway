package relay

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	taskvolcvoice "github.com/QuantumNous/new-api/relay/channel/task/volcvoice"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
)

func AudioHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)

	audioReq, ok := info.Request.(*dto.AudioRequest)
	if !ok {
		return types.NewError(errors.New("invalid request type"), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	request, err := common.DeepCopy(audioReq)
	if err != nil {
		return types.NewError(fmt.Errorf("failed to copy request to AudioRequest: %w", err), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}

	// fork: 平台训练/复刻/设计的音色只允许其所有者使用（见 model.CheckVoiceCloneAccess）。
	// 授权判定属于处理器职责，放在这里而不是渠道适配器内，避免纯请求转换函数依赖数据库。
	// 同时覆盖顶层 voice 以及 MiniMax 扩展 metadata.voice_setting.voice_id 与
	// metadata.timbre_weights[].voice_id，防止经由扩展字段或混音列表越权使用他人音色。
	for _, voiceID := range collectAudioVoiceIDs(request) {
		if !strings.HasPrefix(strings.ToLower(voiceID), taskvolcvoice.VoiceNamespacePrefix) {
			continue
		}
		allowed, ownErr := model.CheckVoiceCloneAccess(info.UserId, voiceID)
		if ownErr != nil {
			return types.NewError(fmt.Errorf("voice ownership check failed: %w", ownErr), types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
		}
		if !allowed {
			return types.NewError(fmt.Errorf("voice %q belongs to another user", voiceID), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
		}
	}

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)

	ioReader, err := adaptor.ConvertAudioRequest(c, info, *request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}

	resp, err := adaptor.DoRequest(c, info, ioReader)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}
	statusCodeMappingStr := c.GetString("status_code_mapping")

	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.(*http.Response)
		if httpResp.StatusCode != http.StatusOK {
			newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
			// reset status code 重置状态码
			service.ResetStatusCode(newAPIError, statusCodeMappingStr)
			return newAPIError
		}
	}

	usage, newAPIError := adaptor.DoResponse(c, httpResp, info)
	if newAPIError != nil {
		// reset status code 重置状态码
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		return newAPIError
	}
	if usage != nil {
		if u, ok := usage.(*dto.Usage); ok && u != nil {
			if u.CompletionTokenDetails.AudioTokens > 0 || u.PromptTokensDetails.AudioTokens > 0 {
				service.PostAudioConsumeQuota(c, info, u, nil)
			} else {
				service.PostTextConsumeQuota(c, info, u, nil)
			}
		}
	}

	return nil
}

func collectAudioVoiceIDs(req *dto.AudioRequest) []string {
	if req == nil {
		return nil
	}
	var ids []string
	add := func(raw string) {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			ids = append(ids, trimmed)
		}
	}
	add(req.Voice)
	if len(req.Metadata) > 0 {
		var meta struct {
			VoiceSetting *struct {
				VoiceID string `json:"voice_id"`
			} `json:"voice_setting"`
			TimbreWeights []struct {
				VoiceID string `json:"voice_id"`
			} `json:"timbre_weights"`
		}
		if common.Unmarshal(req.Metadata, &meta) == nil {
			if meta.VoiceSetting != nil {
				add(meta.VoiceSetting.VoiceID)
			}
			for _, w := range meta.TimbreWeights {
				add(w.VoiceID)
			}
		}
	}
	return ids
}
