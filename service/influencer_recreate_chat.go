package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

const (
	// InfluencerRecreatePlannerModel and InfluencerRecreatePlannerDefaultGroup
	// identify the internal OpenAI-compatible multimodal model used for viral
	// video recreation decomposition, image reading, and prompt composition.
	InfluencerRecreatePlannerModel        = "gpt-6.3-astra"
	InfluencerRecreatePlannerDefaultGroup = "default"
	influencerRecreatePlannerGroupEnv     = "INFLUENCER_RECREATE_PLANNER_GROUP"

	influencerRecreateAnalysisMaxTokens = 16384
	influencerRecreateImageMaxTokens    = 4096
	influencerRecreateComposeMaxTokens  = 8192

	influencerRecreateMaxJSONBytes = influencerMotionMaxReplyBytes
)

// influencerRecreateMaxStreamBytes caps raw SSE wire bytes; 16 MiB accommodates
// 16384 streamed completion tokens without silent mid-JSON truncation.
var influencerRecreateMaxStreamBytes int64 = 16 * 1024 * 1024

type influencerRecreateRouteKey struct {
	group    string
	priority int64
}

// influencerRecreatePlanSession remembers group+priority routes rejected in an
// earlier turn so concurrent or later turns skip them without masking identical
// numeric priorities across distinct groups.
type influencerRecreatePlanSession struct {
	mu     sync.RWMutex
	failed map[influencerRecreateRouteKey]bool
}

func newInfluencerRecreatePlanSession() *influencerRecreatePlanSession {
	return &influencerRecreatePlanSession{failed: make(map[influencerRecreateRouteKey]bool)}
}

func (s *influencerRecreatePlanSession) isFailed(key influencerRecreateRouteKey) bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.failed[key]
}

func (s *influencerRecreatePlanSession) markFailed(key influencerRecreateRouteKey) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.failed[key] = true
	s.mu.Unlock()
}

// InfluencerRecreateChat sends one recreation planner turn via the configured
// OpenAI-compatible multimodal group. Tests replace this hook to stay offline.
var InfluencerRecreateChat = influencerRecreateChatViaChannel

// influencerRecreateSelectChannel picks a candidate channel for the recreate
// planner; tests replace it to verify fail-closed routing without a database.
var influencerRecreateSelectChannel = model.GetRandomSatisfiedChannel

func influencerRecreatePlannerGroups() []string {
	raw := os.Getenv(influencerRecreatePlannerGroupEnv)
	var groups []string
	seen := make(map[string]bool)
	for part := range strings.SplitSeq(raw, ",") {
		group := strings.TrimSpace(part)
		if group == "" || seen[group] {
			continue
		}
		seen[group] = true
		groups = append(groups, group)
	}
	if len(groups) == 0 {
		return []string{InfluencerRecreatePlannerDefaultGroup}
	}
	return groups
}

// influencerRecreateChatViaChannel routes one recreation planner turn strictly
// to gpt-6.3-astra across the configured ordered groups, handing off only on
// unsent or rejective gateway failures (401/403/429/5xx, unusable keys,
// unsupported channel config, missing group channels, or complete answers that
// fail check). Transport aborts, timeouts, and truncated streams stop without
// replaying across backup lines. Returned errors are user-safe and redact internal
// channel IDs, endpoints, and upstream details, which are logged internally.
func influencerRecreateChatViaChannel(
	ctx context.Context,
	system string,
	content []map[string]any,
	maxOutputTokens int,
	check func(string) error,
	session *influencerRecreatePlanSession,
) (string, error) {
	groups := influencerRecreatePlannerGroups()
	var lastErr error
	for _, group := range groups {
		seenPriority := make(map[int64]bool, influencerMotionPlannerMaxRoutes)
		for attempt := range influencerMotionPlannerMaxRoutes {
			channel, selectErr := influencerRecreateSelectChannel(group, InfluencerRecreatePlannerModel, attempt, nil)
			if selectErr != nil {
				common.SysError(common.LogText("influencer recreate planner selection failed for group %s: %v", group, selectErr))
				lastErr = errors.New("视频分析服务暂未配置可用线路，请稍后重试")
				break
			}
			if channel == nil {
				break
			}
			priority := channel.GetPriority()
			if seenPriority[priority] {
				break
			}
			seenPriority[priority] = true
			routeKey := influencerRecreateRouteKey{group: group, priority: priority}
			if session.isFailed(routeKey) {
				continue
			}
			key, _, keyErr := channel.GetNextEnabledKey()
			if keyErr != nil || key == "" {
				common.SysError(common.LogText("influencer recreate planner channel %d has no usable key", channel.Id))
				lastErr = errors.New("视频分析服务暂未配置可用线路，请稍后重试")
				session.markFailed(routeKey)
				continue
			}
			started := time.Now()
			text, handOff, callErr := influencerRecreateOpenAIGenerate(ctx, InfluencerRecreatePlannerModel, channel, key, system, content, maxOutputTokens)
			if callErr == nil {
				if check != nil {
					if checkErr := check(text); checkErr != nil {
						common.SysError(common.LogText("influencer recreate planner reply on channel %d rejected by validator: %v", channel.Id, checkErr))
						lastErr = errors.New("视频分析结果不可用，请稍后重试")
						session.markFailed(routeKey)
						continue
					}
				}
				common.SysLog(common.LogText("influencer recreate planner used channel %d in %s", channel.Id, time.Since(started).Round(time.Millisecond)))
				return text, nil
			}
			lastErr = callErr
			if !handOff {
				return "", callErr
			}
			session.markFailed(routeKey)
		}
	}
	if lastErr == nil {
		lastErr = errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}
	return "", lastErr
}

func influencerRecreateOpenAIGenerate(
	ctx context.Context,
	modelName string,
	channel *model.Channel,
	key string,
	system string,
	content []map[string]any,
	maxOutputTokens int,
) (string, bool, error) {
	if len(content) == 0 {
		return "", false, errors.New("视频分析请求内容为空，请重试")
	}
	if channel.Type == constant.ChannelTypeAzure {
		common.SysError(common.LogText("influencer recreate planner skipping unsupported azure channel %d", channel.Id))
		return "", true, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}
	baseURL := strings.TrimSpace(channel.GetBaseURL())
	if baseURL == "" {
		baseURL = strings.TrimSpace(constant.GetChannelBaseURL(channel.Type))
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" || (!strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://")) {
		common.SysError(common.LogText("influencer recreate planner skipping invalid base url on channel %d", channel.Id))
		return "", true, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}

	upstreamModel := modelName
	if mappingRaw := strings.TrimSpace(channel.GetModelMapping()); mappingRaw != "" {
		var mapping map[string]string
		if common.UnmarshalJsonStr(mappingRaw, &mapping) == nil {
			if mapped := strings.TrimSpace(mapping[modelName]); mapped != "" {
				upstreamModel = mapped
			}
		}
	}
	body, err := common.Marshal(map[string]any{
		"model":                 upstreamModel,
		"stream":                true,
		"stream_options":        map[string]any{"include_usage": true},
		"max_completion_tokens": maxOutputTokens,
		"reasoning_effort":      "low",
		"messages": []map[string]any{
			{"role": "developer", "content": system},
			{"role": "user", "content": content},
		},
	})
	if err != nil {
		return "", false, errors.New("视频分析请求构造失败，请稍后重试")
	}

	var endpoint string
	if strings.HasSuffix(baseURL, "/v1") {
		endpoint = baseURL + "/chat/completions"
	} else {
		endpoint = relaycommon.GetFullRequestURL(baseURL, "/v1/chat/completions", channel.Type)
	}
	sanitizedEndpoint := relaycommon.SanitizeURLForLog(endpoint)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		common.SysError(common.LogText("influencer recreate planner failed to build request for channel %d (%s)", channel.Id, sanitizedEndpoint))
		return "", true, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream, application/json")
	for rawKey, rawVal := range channel.GetHeaderOverride() {
		headerKey := strings.TrimSpace(rawKey)
		if headerKey == "" || headerKey == "*" {
			continue
		}
		lowerKey := strings.ToLower(headerKey)
		if strings.HasPrefix(lowerKey, "re:") || strings.HasPrefix(lowerKey, "regex:") {
			continue
		}
		valStr, ok := rawVal.(string)
		if !ok {
			continue
		}
		trimmedVal := strings.TrimSpace(valStr)
		// Background workers have no inbound client request; ignore client-header passthrough templates.
		if strings.HasPrefix(trimmedVal, "{client_header:") {
			continue
		}
		resolved := strings.ReplaceAll(trimmedVal, "{api_key}", key)
		if resolved == "" {
			continue
		}
		req.Header.Set(headerKey, resolved)
		if strings.EqualFold(headerKey, "Host") {
			req.Host = resolved
		}
	}

	client, err := GetHttpClientWithProxySettings(channel.GetSetting().Proxy, channel.GetSetting())
	if err != nil {
		common.SysError(common.LogText("influencer recreate planner proxy setup failed on channel %d: %v", channel.Id, err))
		return "", true, errors.New("视频分析服务暂未配置可用线路，请稍后重试")
	}
	resp, err := client.Do(req)
	if err != nil {
		cause := err
		var uerr *url.Error
		if errors.As(err, &uerr) && uerr.Err != nil {
			cause = uerr.Err
		}
		common.SysError(common.LogText("influencer recreate planner request failed on channel %d (%s): %v", channel.Id, sanitizedEndpoint, cause))
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", false, errors.New("视频分析服务连接异常，请稍后重试")
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
		common.SysError(common.LogText("influencer recreate planner answered status %d on channel %d", resp.StatusCode, channel.Id))
		handOff := resp.StatusCode == http.StatusUnauthorized ||
			resp.StatusCode == http.StatusForbidden ||
			resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode >= http.StatusInternalServerError
		return "", handOff, errors.New("视频分析服务暂不可用，请稍后重试")
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(contentType, "text/event-stream") {
		return readInfluencerRecreateSSE(ctx, resp.Body, channel.Id)
	}
	return readInfluencerRecreateJSON(ctx, resp.Body, channel.Id)
}

func readInfluencerRecreateSSE(ctx context.Context, body io.Reader, channelID int) (string, bool, error) {
	limitReader := &io.LimitedReader{R: body, N: influencerRecreateMaxStreamBytes + 1}
	scanner := bufio.NewScanner(limitReader)
	scanner.Buffer(make([]byte, 64*1024), influencerMotionMaxReplyBytes)

	var text strings.Builder
	sawDone := false
	finishReason := ""
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r")
		if line == "" || strings.HasPrefix(line, ":") {
			continue
		}
		payload, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		payload = strings.TrimSpace(payload)
		if payload == "" {
			continue
		}
		if payload == "[DONE]" {
			sawDone = true
			break
		}
		var chunk struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				FinishReason string `json:"finish_reason"`
				Delta        struct {
					Content any `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if common.UnmarshalJsonStr(payload, &chunk) != nil {
			continue
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			common.SysError(common.LogText("influencer recreate planner stream error on channel %d", channelID))
			return "", false, errors.New("视频分析结果不可用，请稍后重试")
		}
		if len(chunk.Choices) > 0 {
			text.WriteString(extractOpenAIMessageText(chunk.Choices[0].Delta.Content))
			if reason := strings.TrimSpace(chunk.Choices[0].FinishReason); reason != "" {
				finishReason = reason
			}
		}
	}
	if limitReader.N <= 0 {
		common.SysError(common.LogText("influencer recreate planner SSE exceeded size limit on channel %d", channelID))
		return "", false, errors.New("视频分析结果过长被截断，请稍后重试")
	}
	if err := scanner.Err(); err != nil {
		common.SysError(common.LogText("influencer recreate planner SSE read failed on channel %d: %v", channelID, err))
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", false, errors.New("视频分析服务连接中断，请稍后重试")
	}
	if finishReason == "length" {
		common.SysError(common.LogText("influencer recreate planner truncated at length limit on channel %d", channelID))
		return "", false, errors.New("视频分析结果超出长度上限，请稍后重试")
	}
	if !sawDone && finishReason == "" {
		common.SysError(common.LogText("influencer recreate planner SSE closed without completion marker on channel %d", channelID))
		return "", false, errors.New("视频分析服务连接中断，请稍后重试")
	}
	out := strings.TrimSpace(text.String())
	if out == "" {
		common.SysError(common.LogText("influencer recreate planner returned empty SSE content on channel %d", channelID))
		return "", false, errors.New("视频分析结果不可用，请稍后重试")
	}
	return out, false, nil
}

func readInfluencerRecreateJSON(ctx context.Context, body io.Reader, channelID int) (string, bool, error) {
	limitReader := &io.LimitedReader{R: body, N: influencerRecreateMaxJSONBytes + 1}
	raw, err := io.ReadAll(limitReader)
	if err != nil {
		common.SysError(common.LogText("influencer recreate planner reply read failed on channel %d: %v", channelID, err))
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		return "", false, errors.New("视频分析结果不可用，请稍后重试")
	}
	if limitReader.N <= 0 {
		common.SysError(common.LogText("influencer recreate planner JSON reply exceeded size limit on channel %d", channelID))
		return "", false, errors.New("视频分析结果过长被截断，请稍后重试")
	}
	var reply struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := common.Unmarshal(raw, &reply); err != nil {
		common.SysError(common.LogText("influencer recreate planner JSON decode failed on channel %d: %v", channelID, err))
		return "", false, errors.New("视频分析结果不可用，请稍后重试")
	}
	if len(reply.Error) > 0 && string(reply.Error) != "null" {
		common.SysError(common.LogText("influencer recreate planner JSON returned error on channel %d", channelID))
		return "", false, errors.New("视频分析结果不可用，请稍后重试")
	}
	if len(reply.Choices) == 0 {
		common.SysError(common.LogText("influencer recreate planner returned zero choices on channel %d", channelID))
		return "", false, errors.New("视频分析结果不可用，请稍后重试")
	}
	if strings.TrimSpace(reply.Choices[0].FinishReason) == "length" {
		common.SysError(common.LogText("influencer recreate planner JSON truncated at length limit on channel %d", channelID))
		return "", false, errors.New("视频分析结果超出长度上限，请稍后重试")
	}
	out := strings.TrimSpace(extractOpenAIMessageText(reply.Choices[0].Message.Content))
	if out == "" {
		common.SysError(common.LogText("influencer recreate planner returned empty JSON content on channel %d", channelID))
		return "", false, errors.New("视频分析结果不可用，请稍后重试")
	}
	return out, false, nil
}

func extractOpenAIMessageText(content any) string {
	switch v := content.(type) {
	case string:
		return v
	case []any:
		var out strings.Builder
		for _, item := range v {
			part, ok := item.(map[string]any)
			if !ok {
				continue
			}
			partType, _ := part["type"].(string)
			if partType != "" && partType != "text" && partType != "output_text" {
				continue
			}
			if text, ok := part["text"].(string); ok {
				out.WriteString(text)
			}
		}
		return out.String()
	default:
		return ""
	}
}
