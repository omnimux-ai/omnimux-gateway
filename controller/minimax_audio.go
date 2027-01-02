package controller

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/minimax"
	taskminimaxspeech "github.com/QuantumNous/new-api/relay/channel/task/minimaxspeech"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// GetAsyncSpeechTask returns the status and artifact URL of a caller-owned
// MiniMax async long-text TTS job.
func GetAsyncSpeechTask(c *gin.Context) {
	taskID := strings.TrimSpace(c.Param("task_id"))
	if taskID == "" {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "task_id is required")
		return
	}
	task, exists, err := model.GetByTaskId(c.GetInt("id"), taskID)
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to query async speech task")
		return
	}
	if !exists || task == nil || task.Platform != constant.TaskPlatformMiniMaxSpeech || task.Action != constant.TaskActionAsyncTTS {
		videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Task not found")
		return
	}
	var data struct {
		FileID          json.Number `json:"file_id"`
		UsageCharacters int64       `json:"usage_characters"`
		Model           string      `json:"model"`
		AudioFormat     string      `json:"audio_format"`
	}
	_ = common.Unmarshal(task.Data, &data)
	var fileID int64
	if rawID := strings.TrimSpace(data.FileID.String()); rawID != "" {
		if parsed, parseErr := strconv.ParseInt(rawID, 10, 64); parseErr == nil {
			fileID = parsed
		}
	}
	createdAt := task.CreatedAt
	if createdAt == 0 {
		createdAt = task.SubmitTime
	}
	resp := gin.H{
		"task_id":          task.TaskID,
		"model":            data.Model,
		"status":           task.Status,
		"progress":         task.Progress,
		"file_id":          fileID,
		"usage_characters": data.UsageCharacters,
		"audio_format":     data.AudioFormat,
		"fail_reason":      task.FailReason,
		"created_at":       createdAt,
		"finished_at":      task.FinishTime,
	}
	if task.Status == model.TaskStatusSuccess && fileID > 0 {
		resp["content_url"] = fmt.Sprintf("/v1/audio/speech/async/%s/content", task.TaskID)
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, resp)
}

// GetAsyncSpeechContent streams the completed async TTS archive/audio from
// MiniMax without exposing upstream credentials to the caller.
func GetAsyncSpeechContent(c *gin.Context) {
	taskID := strings.TrimSpace(c.Param("task_id"))
	if taskID == "" {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "task_id is required")
		return
	}
	task, exists, err := model.GetByTaskId(c.GetInt("id"), taskID)
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to query async speech task")
		return
	}
	if !exists || task == nil || task.Platform != constant.TaskPlatformMiniMaxSpeech || task.Action != constant.TaskActionAsyncTTS {
		videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Task not found")
		return
	}
	if task.Status != model.TaskStatusSuccess {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", fmt.Sprintf("Task is not completed yet, current status: %s", task.Status))
		return
	}
	ch, err := model.CacheGetChannel(task.ChannelId)
	if err != nil || ch == nil {
		videoProxyError(c, http.StatusBadGateway, "upstream_error", "Channel unavailable for async speech download")
		return
	}
	apiKey, _, apiErr := ch.GetNextEnabledKey()
	if apiErr != nil {
		videoProxyError(c, http.StatusBadGateway, "upstream_error", "Channel credentials unavailable")
		return
	}
	adaptor := &taskminimaxspeech.TaskAdaptor{}
	adaptor.Init(nil)
	desc, err := adaptor.BuildContentRequest(c.Request.Context(), task, "audio", relaychannel.TaskArtifactClientRequest{Method: http.MethodGet})
	if err != nil || desc == nil {
		videoProxyError(c, http.StatusNotFound, "invalid_request_error", "Audio content not found")
		return
	}
	targetURL := desc.URL
	if base := minimax.ResolveBaseURL(ch.GetBaseURL()); base != "" && strings.HasPrefix(targetURL, minimax.ResolveBaseURL("")) {
		targetURL = base + strings.TrimPrefix(targetURL, minimax.ResolveBaseURL(""))
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodGet, targetURL, nil)
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to build content request")
		return
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	setting := ch.GetSetting()
	client, err := service.GetHttpClientWithProxySettings(setting.Proxy, setting)
	if err != nil {
		videoProxyError(c, http.StatusBadGateway, "upstream_error", "Failed to initialize HTTP client")
		return
	}
	streamClient := *client
	streamClient.Timeout = 0
	resp, err := doTaskMediaRequest(&streamClient, req, taskMediaResponseHeaderTimeout)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			videoProxyError(c, http.StatusGatewayTimeout, "upstream_error", "Timed out fetching async speech content")
			return
		}
		videoProxyError(c, http.StatusBadGateway, "upstream_error", "Failed to fetch async speech content")
		return
	}
	defer service.CloseResponseBodyGracefully(resp)
	if resp.StatusCode != http.StatusOK {
		videoProxyError(c, resp.StatusCode, "upstream_error", fmt.Sprintf("Upstream returned HTTP %d", resp.StatusCode))
		return
	}
	ct := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if ct == "" {
		ct = "application/octet-stream"
	}
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Type", ct)
	if resp.ContentLength >= 0 {
		c.Header("Content-Length", strconv.FormatInt(resp.ContentLength, 10))
	}
	if cd := strings.TrimSpace(resp.Header.Get("Content-Disposition")); cd != "" {
		c.Header("Content-Disposition", cd)
	}
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
	if _, copyErr := io.Copy(c.Writer, resp.Body); copyErr != nil {
		logger.LogError(c.Request.Context(), common.LogText("failed to stream async speech content: %v", copyErr))
	}
}

type ownedVoiceEntry struct {
	VoiceID     string   `json:"voice_id"`
	Description []string `json:"description"`
	CreatedTime string   `json:"created_time"`
}

func loadUserOwnedMiniMaxVoices(userID int, voiceType string) ([]ownedVoiceEntry, []ownedVoiceEntry, error) {
	clones, err := model.ListActiveVoiceClonesByUser(userID)
	if err != nil {
		return nil, nil, err
	}
	if len(clones) == 0 {
		return []ownedVoiceEntry{}, []ownedVoiceEntry{}, nil
	}
	taskMeta := make(map[string]struct {
		voiceType string
		prompt    string
	})
	var tasks []model.Task
	if err := model.DB.Where("user_id = ? AND platform = ? AND action IN ?", userID, constant.TaskPlatformMiniMaxSpeech, []string{constant.TaskActionVoiceClone, constant.TaskActionVoiceDesign}).
		Order("id DESC").Find(&tasks).Error; err == nil {
		for i := range tasks {
			var td struct {
				VoiceID   string `json:"voice_id"`
				VoiceType string `json:"voice_type"`
				Prompt    string `json:"prompt"`
			}
			if common.Unmarshal(tasks[i].Data, &td) == nil && td.VoiceID != "" {
				vt := td.VoiceType
				if vt == "" {
					if tasks[i].Action == constant.TaskActionVoiceDesign {
						vt = "voice_generation"
					} else {
						vt = "voice_cloning"
					}
				}
				taskMeta[td.VoiceID] = struct {
					voiceType string
					prompt    string
				}{voiceType: vt, prompt: td.Prompt}
			}
		}
	}

	clonedList := make([]ownedVoiceEntry, 0)
	generatedList := make([]ownedVoiceEntry, 0)
	for _, row := range clones {
		meta, hasMeta := taskMeta[row.SpeakerID]
		vt := ""
		desc := []string{}
		switch {
		case hasMeta:
			vt = meta.voiceType
			if meta.prompt != "" {
				desc = []string{meta.prompt}
			}
		case strings.HasPrefix(row.SpeakerID, taskminimaxspeech.VoiceDesignPrefix):
			vt = "voice_generation"
		case strings.HasPrefix(row.SpeakerID, taskminimaxspeech.VoiceClonePrefix):
			vt = "voice_cloning"
		default:
			continue
		}
		ts := row.CreatedAt
		if ts <= 0 {
			ts = time.Now().Unix()
		}
		entry := ownedVoiceEntry{
			VoiceID:     row.SpeakerID,
			Description: desc,
			CreatedTime: time.Unix(ts, 0).UTC().Format("2006-01-02"),
		}
		if vt == "voice_generation" && (voiceType == "all" || voiceType == "voice_generation") {
			generatedList = append(generatedList, entry)
		} else if vt == "voice_cloning" && (voiceType == "all" || voiceType == "voice_cloning") {
			clonedList = append(clonedList, entry)
		}
	}
	return clonedList, generatedList, nil
}

func paginateVoices(items []ownedVoiceEntry, pageSize int, rawCursor string) ([]ownedVoiceEntry, string, bool, error) {
	offset := 0
	if rawCursor != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(rawCursor)
		if err != nil {
			return nil, "", false, errors.New("invalid cursor")
		}
		n, err := strconv.Atoi(string(decoded))
		if err != nil || n < 0 {
			return nil, "", false, errors.New("invalid cursor")
		}
		offset = n
	}
	if offset >= len(items) {
		return []ownedVoiceEntry{}, "", false, nil
	}
	end := min(offset+pageSize, len(items))
	page := items[offset:end]
	if end < len(items) {
		next := base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(end)))
		return page, next, true, nil
	}
	return page, "", false, nil
}

var miniMaxVoiceRouteModels = []string{
	"minimax-speech-2.8-hd",
	"minimax-speech-2.8-turbo",
	"minimax-voice-clone",
	"minimax-voice-design",
	"speech-2.8-hd",
	"speech-2.8-turbo",
	"speech-2.6-hd",
	"speech-2.6-turbo",
}

func isMiniMaxVoiceRouteModel(modelName string) bool {
	m := strings.ToLower(strings.TrimSpace(modelName))
	return strings.HasPrefix(m, "minimax-speech-") ||
		strings.HasPrefix(m, "speech-") ||
		m == taskminimaxspeech.PublicModelVoiceClone ||
		m == taskminimaxspeech.PublicModelVoiceDesign ||
		strings.HasPrefix(m, "minimax-asr-") ||
		m == "asr-1.0"
}

func tokenAllowsModel(c *gin.Context, modelName string) bool {
	if !common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled) {
		return true
	}
	s, ok := common.GetContextKey(c, constant.ContextKeyTokenModelLimit)
	if !ok {
		return false
	}
	tokenModelLimit, ok := s.(map[string]bool)
	if !ok {
		return false
	}
	return middleware.TokenModelLimitAllows(tokenModelLimit, modelName)
}

func resolveMiniMaxVoiceChannel(c *gin.Context) (string, string, *http.Client, int, string) {
	if chType := common.GetContextKeyInt(c, constant.ContextKeyChannelType); chType != 0 && chType != constant.ChannelTypeMiniMax {
		return "", "", nil, http.StatusBadRequest, "Selected channel is not a MiniMax channel"
	}
	if apiKey := common.GetContextKeyString(c, constant.ContextKeyChannelKey); apiKey != "" {
		baseURL := minimax.ResolveBaseURL(common.GetContextKeyString(c, constant.ContextKeyChannelBaseUrl))
		client, err := service.GetHttpClientWithProxy("")
		if chID := common.GetContextKeyInt(c, constant.ContextKeyChannelId); chID > 0 {
			if ch, chErr := model.CacheGetChannel(chID); chErr == nil && ch != nil {
				st := ch.GetSetting()
				client, err = service.GetHttpClientWithProxySettings(st.Proxy, st)
			}
		}
		if err != nil {
			return "", "", nil, http.StatusBadGateway, "Failed to create HTTP client"
		}
		return baseURL, apiKey, client, 0, ""
	}

	var candidates []string
	if rawModel := strings.TrimSpace(c.Query("model")); rawModel != "" {
		m := common.ResolveModelWireAlias(rawModel)
		if !isMiniMaxVoiceRouteModel(m) {
			return "", "", nil, http.StatusBadRequest, "model must be a MiniMax speech or voice model"
		}
		if !tokenAllowsModel(c, m) {
			return "", "", nil, http.StatusForbidden, fmt.Sprintf("Token does not have access to model %s", m)
		}
		candidates = []string{m}
	} else {
		for _, m := range miniMaxVoiceRouteModels {
			if tokenAllowsModel(c, m) {
				candidates = append(candidates, m)
			}
		}
		if len(candidates) == 0 {
			return "", "", nil, http.StatusForbidden, "Token does not have access to any MiniMax speech or voice model"
		}
	}

	service.GetChannelConstraints(c).AddFilter(taskdto.ChannelFilter{
		Kind:                taskdto.FilterChannelTypes,
		AllowedChannelTypes: []int{constant.ChannelTypeMiniMax},
	})
	usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	var lastMsg string
	lastStatus := http.StatusServiceUnavailable
	for _, candidate := range candidates {
		ch, _, selectErr := service.SelectChannelForRequest(c, candidate, &service.RetryParam{
			Ctx:         c,
			TokenGroup:  usingGroup,
			ModelName:   candidate,
			RequestPath: c.Request.URL.Path,
			Retry:       common.GetPointer(0),
		})
		if selectErr != nil || ch == nil {
			if selectErr != nil && selectErr.Message != "" {
				lastMsg = selectErr.Message
			}
			if selectErr != nil && selectErr.StatusCode >= 400 {
				lastStatus = selectErr.StatusCode
			}
			continue
		}
		if ch.Type != constant.ChannelTypeMiniMax {
			lastStatus = http.StatusBadGateway
			lastMsg = "Selected channel is not a MiniMax channel"
			continue
		}
		apiKey, _, keyErr := ch.GetNextEnabledKey()
		if keyErr != nil || apiKey == "" {
			lastStatus = http.StatusBadGateway
			lastMsg = "No available MiniMax channel key"
			continue
		}
		st := ch.GetSetting()
		client, err := service.GetHttpClientWithProxySettings(st.Proxy, st)
		if err != nil {
			return "", "", nil, http.StatusBadGateway, "Failed to create HTTP client"
		}
		return minimax.ResolveBaseURL(ch.GetBaseURL()), apiKey, client, 0, ""
	}
	if lastMsg == "" {
		lastMsg = "No available MiniMax channel for voice operation"
	}
	return "", "", nil, lastStatus, lastMsg
}

// resolveOwnedMiniMaxVoiceType confirms a voice belongs to MiniMax (by prefix
// or matching caller-owned minimax_speech task matched in Go, avoiding SQL LIKE
// on JSON columns) and returns its voice_type when known.
func resolveOwnedMiniMaxVoiceType(userID int, voiceID string) (isMiniMax bool, voiceType string) {
	if strings.HasPrefix(voiceID, taskminimaxspeech.VoiceDesignPrefix) {
		return true, "voice_generation"
	}
	if strings.HasPrefix(voiceID, taskminimaxspeech.VoiceClonePrefix) {
		return true, "voice_cloning"
	}
	var tasks []model.Task
	if err := model.DB.Where("user_id = ? AND platform = ? AND action IN ?", userID, constant.TaskPlatformMiniMaxSpeech, []string{constant.TaskActionVoiceClone, constant.TaskActionVoiceDesign}).
		Order("id DESC").Find(&tasks).Error; err != nil {
		return false, ""
	}
	for i := range tasks {
		var td struct {
			VoiceID   string `json:"voice_id"`
			VoiceType string `json:"voice_type"`
		}
		if common.Unmarshal(tasks[i].Data, &td) == nil && td.VoiceID == voiceID {
			vt := strings.ToLower(strings.TrimSpace(td.VoiceType))
			if vt == "" {
				if tasks[i].Action == constant.TaskActionVoiceDesign {
					vt = "voice_generation"
				} else {
					vt = "voice_cloning"
				}
			}
			return true, vt
		}
	}
	return false, ""
}

// ListAudioVoices lists system voices from MiniMax and strictly tenant-isolated
// cloned/designed voices owned by the calling user.
func ListAudioVoices(c *gin.Context) {
	voiceType := strings.ToLower(strings.TrimSpace(c.DefaultQuery("voice_type", "all")))
	switch voiceType {
	case "system", "voice_cloning", "voice_generation", "all":
	default:
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "voice_type must be system, voice_cloning, voice_generation, or all")
		return
	}
	rawPageSize := strings.TrimSpace(c.Query("page_size"))
	rawCursor, hasCursor := c.GetQuery("cursor")
	paginated := rawPageSize != "" || hasCursor
	pageSize := 100
	if paginated {
		if voiceType == "all" {
			videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "pagination requires a single voice_type (system, voice_cloning, or voice_generation)")
			return
		}
		if rawPageSize != "" {
			parsed, err := strconv.Atoi(rawPageSize)
			if err != nil || parsed < 1 || parsed > 500 {
				videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "page_size must be between 1 and 500")
				return
			}
			pageSize = parsed
		}
	}

	result := gin.H{
		"base_resp": gin.H{"status_code": 0, "status_msg": "success"},
	}

	if voiceType == "system" || voiceType == "all" {
		baseURL, apiKey, client, errStatus, errMsg := resolveMiniMaxVoiceChannel(c)
		if errStatus != 0 {
			videoProxyError(c, errStatus, "upstream_error", errMsg)
			return
		}
		reqBody := map[string]any{"voice_type": "system"}
		if paginated {
			reqBody["page_size"] = pageSize
			if hasCursor {
				reqBody["cursor"] = rawCursor
			}
		}
		encoded, _ := common.Marshal(reqBody)
		req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, baseURL+"/v1/get_voice", bytes.NewReader(encoded))
		if err != nil {
			videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to build voice list request")
			return
		}
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			videoProxyError(c, http.StatusBadGateway, "upstream_error", "Failed to fetch system voices")
			return
		}
		defer service.CloseResponseBodyGracefully(resp)
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			videoProxyError(c, http.StatusBadGateway, "upstream_error", "Failed to read system voice response")
			return
		}
		if resp.StatusCode/100 != 2 {
			msg := fmt.Sprintf("Upstream returned HTTP %d", resp.StatusCode)
			var errResp struct {
				BaseResp struct {
					StatusMsg string `json:"status_msg"`
				} `json:"base_resp"`
			}
			if common.Unmarshal(body, &errResp) == nil && strings.TrimSpace(errResp.BaseResp.StatusMsg) != "" {
				msg = errResp.BaseResp.StatusMsg
			}
			videoProxyError(c, resp.StatusCode, "upstream_error", msg)
			return
		}
		var upstream map[string]any
		if err := common.Unmarshal(body, &upstream); err != nil {
			videoProxyError(c, http.StatusBadGateway, "upstream_error", "Invalid system voice response")
			return
		}
		if base, ok := upstream["base_resp"].(map[string]any); ok {
			if code, ok := base["status_code"].(float64); ok && int64(code) != 0 {
				msg, _ := base["status_msg"].(string)
				videoProxyError(c, minimax.MapMiniMaxStatusCode(int64(code)), "upstream_error", msg)
				return
			}
		}
		result["system_voice"] = upstream["system_voice"]
		if voiceType == "system" && paginated {
			if hasMore, ok := upstream["has_more"]; ok {
				result["has_more"] = hasMore
			}
			if nextCursor, ok := upstream["next_cursor"]; ok {
				result["next_cursor"] = nextCursor
			}
		}
	}

	if voiceType != "system" {
		cloned, generated, err := loadUserOwnedMiniMaxVoices(c.GetInt("id"), voiceType)
		if err != nil {
			videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to query owned voices")
			return
		}
		switch voiceType {
		case "voice_cloning":
			if paginated {
				page, next, hasMore, pErr := paginateVoices(cloned, pageSize, rawCursor)
				if pErr != nil {
					videoProxyError(c, http.StatusBadRequest, "invalid_request_error", pErr.Error())
					return
				}
				result["voice_cloning"] = page
				result["has_more"] = hasMore
				if next != "" {
					result["next_cursor"] = next
				}
			} else {
				result["voice_cloning"] = cloned
			}
		case "voice_generation":
			if paginated {
				page, next, hasMore, pErr := paginateVoices(generated, pageSize, rawCursor)
				if pErr != nil {
					videoProxyError(c, http.StatusBadRequest, "invalid_request_error", pErr.Error())
					return
				}
				result["voice_generation"] = page
				result["has_more"] = hasMore
				if next != "" {
					result["next_cursor"] = next
				}
			} else {
				result["voice_generation"] = generated
			}
		case "all":
			result["voice_cloning"] = cloned
			result["voice_generation"] = generated
		}
	}

	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, result)
}

// DeleteAudioVoice deletes a caller-owned cloned or designed voice from MiniMax
// and marks the local ownership record deleted so subsequent calls fail closed.
func DeleteAudioVoice(c *gin.Context) {
	voiceID := strings.TrimSpace(c.Param("voice_id"))
	if voiceID == "" {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "voice_id is required")
		return
	}
	userID := c.GetInt("id")
	owned, err := model.UserOwnsVoiceClone(userID, voiceID)
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to verify voice ownership")
		return
	}
	if !owned {
		videoProxyError(c, http.StatusForbidden, "invalid_request_error", "Voice does not belong to the caller")
		return
	}
	isMiniMax, detectedType := resolveOwnedMiniMaxVoiceType(userID, voiceID)
	if !isMiniMax {
		videoProxyError(c, http.StatusForbidden, "invalid_request_error", "Voice is not managed by MiniMax")
		return
	}

	voiceType := strings.ToLower(strings.TrimSpace(c.Query("voice_type")))
	if voiceType == "" && c.Request.Body != nil && c.Request.ContentLength != 0 {
		var body struct {
			VoiceType string `json:"voice_type"`
		}
		if common.UnmarshalBodyReusable(c, &body) == nil {
			voiceType = strings.ToLower(strings.TrimSpace(body.VoiceType))
		}
	}
	if voiceType == "" {
		voiceType = detectedType
	}
	if voiceType != "voice_cloning" && voiceType != "voice_generation" {
		videoProxyError(c, http.StatusBadRequest, "invalid_request_error", "voice_type must be voice_cloning or voice_generation")
		return
	}

	baseURL, apiKey, client, errStatus, errMsg := resolveMiniMaxVoiceChannel(c)
	if errStatus != 0 {
		videoProxyError(c, errStatus, "upstream_error", errMsg)
		return
	}
	payload, _ := common.Marshal(map[string]string{
		"voice_type": voiceType,
		"voice_id":   voiceID,
	})
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, baseURL+"/v1/delete_voice", bytes.NewReader(payload))
	if err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Failed to build delete voice request")
		return
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		videoProxyError(c, http.StatusBadGateway, "upstream_error", "Failed to delete voice upstream")
		return
	}
	defer service.CloseResponseBodyGracefully(resp)
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		videoProxyError(c, http.StatusBadGateway, "upstream_error", "Failed to read delete voice response")
		return
	}
	if resp.StatusCode/100 != 2 {
		msg := fmt.Sprintf("Upstream returned HTTP %d", resp.StatusCode)
		var errResp struct {
			BaseResp struct {
				StatusMsg string `json:"status_msg"`
			} `json:"base_resp"`
		}
		if common.Unmarshal(respBody, &errResp) == nil && strings.TrimSpace(errResp.BaseResp.StatusMsg) != "" {
			msg = errResp.BaseResp.StatusMsg
		}
		videoProxyError(c, resp.StatusCode, "upstream_error", msg)
		return
	}
	var upstream struct {
		VoiceID     string `json:"voice_id"`
		CreatedTime string `json:"created_time"`
		BaseResp    struct {
			StatusCode int64  `json:"status_code"`
			StatusMsg  string `json:"status_msg"`
		} `json:"base_resp"`
	}
	if err := common.Unmarshal(respBody, &upstream); err != nil {
		videoProxyError(c, http.StatusBadGateway, "upstream_error", "Invalid delete voice response")
		return
	}
	if upstream.BaseResp.StatusCode != 0 {
		videoProxyError(c, minimax.MapMiniMaxStatusCode(upstream.BaseResp.StatusCode), "upstream_error", upstream.BaseResp.StatusMsg)
		return
	}
	if err := model.MarkVoiceCloneDeleted(userID, voiceID); err != nil {
		videoProxyError(c, http.StatusInternalServerError, "server_error", "Voice deleted upstream but failed to update local registry")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(http.StatusOK, gin.H{
		"voice_id":     voiceID,
		"voice_type":   voiceType,
		"deleted":      true,
		"created_time": upstream.CreatedTime,
	})
}
