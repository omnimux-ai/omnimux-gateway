package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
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
)

type influencerRecreateRouteKey struct {
	group    string
	priority int64
}

// influencerRecreatePlanSession remembers group+priority routes rejected in an
// earlier turn so later turns skip them without masking identical numeric
// priorities across distinct groups.
type influencerRecreatePlanSession struct {
	failed map[influencerRecreateRouteKey]bool
}

func newInfluencerRecreatePlanSession() *influencerRecreatePlanSession {
	return &influencerRecreatePlanSession{failed: make(map[influencerRecreateRouteKey]bool)}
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
// missing group channels, or answers that fail check). It never falls back
// silently to keyframe-only lines.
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
				lastErr = selectErr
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
			if session != nil && session.failed[routeKey] {
				continue
			}
			key, _, keyErr := channel.GetNextEnabledKey()
			if keyErr != nil || key == "" {
				lastErr = errors.New("recreate planner channel has no usable key")
				if session != nil {
					session.failed[routeKey] = true
				}
				continue
			}
			started := time.Now()
			text, handOff, callErr := influencerRecreateOpenAIGenerate(ctx, InfluencerRecreatePlannerModel, channel, key, system, content, maxOutputTokens)
			if callErr == nil {
				if check != nil {
					if checkErr := check(text); checkErr != nil {
						lastErr = fmt.Errorf("recreate planner reply on channel %d was unusable: %w", channel.Id, checkErr)
						if session != nil {
							session.failed[routeKey] = true
						}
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
			if session != nil {
				session.failed[routeKey] = true
			}
		}
	}
	if lastErr == nil {
		lastErr = errors.New("no recreate planner channel is available")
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
		return "", false, errors.New("recreate planner content is empty")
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
		return "", false, err
	}

	baseURL := strings.TrimSpace(channel.GetBaseURL())
	if baseURL == "" {
		baseURL = strings.TrimSpace(constant.GetChannelBaseURL(channel.Type))
	}
	baseURL = strings.TrimRight(baseURL, "/")
	var endpoint string
	if strings.HasSuffix(baseURL, "/v1") {
		endpoint = baseURL + "/chat/completions"
	} else {
		endpoint = relaycommon.GetFullRequestURL(baseURL, "/v1/chat/completions", channel.Type)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", false, err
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
		return "", false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("recreate planner request failed on channel %d: %w", channel.Id, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8192))
		handOff := resp.StatusCode == http.StatusUnauthorized ||
			resp.StatusCode == http.StatusForbidden ||
			resp.StatusCode == http.StatusTooManyRequests ||
			resp.StatusCode >= http.StatusInternalServerError
		return "", handOff, fmt.Errorf("recreate planner answered status %d on channel %d", resp.StatusCode, channel.Id)
	}

	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(contentType, "text/event-stream") {
		return readInfluencerRecreateSSE(resp.Body, channel.Id)
	}
	return readInfluencerRecreateJSON(resp.Body, channel.Id)
}

func readInfluencerRecreateSSE(body io.Reader, channelID int) (string, bool, error) {
	scanner := bufio.NewScanner(io.LimitReader(body, influencerMotionMaxReplyBytes))
	scanner.Buffer(make([]byte, 64*1024), influencerMotionMaxReplyBytes)
	var text strings.Builder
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
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var chunk struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				Delta struct {
					Content any `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if common.UnmarshalJsonStr(payload, &chunk) != nil {
			continue
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			return "", false, fmt.Errorf("recreate planner stream returned error on channel %d", channelID)
		}
		if len(chunk.Choices) > 0 {
			text.WriteString(extractOpenAIMessageText(chunk.Choices[0].Delta.Content))
		}
	}
	if err := scanner.Err(); err != nil {
		return "", false, fmt.Errorf("recreate planner stream read failed on channel %d: %w", channelID, err)
	}
	out := strings.TrimSpace(text.String())
	if out == "" {
		return "", false, errors.New("recreate planner returned empty stream content")
	}
	return out, false, nil
}

func readInfluencerRecreateJSON(body io.Reader, channelID int) (string, bool, error) {
	raw, err := io.ReadAll(io.LimitReader(body, influencerMotionMaxReplyBytes))
	if err != nil {
		return "", false, fmt.Errorf("recreate planner reply is unreadable on channel %d: %w", channelID, err)
	}
	var reply struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Message struct {
				Content any `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := common.Unmarshal(raw, &reply); err != nil {
		return "", false, fmt.Errorf("recreate planner reply is invalid JSON on channel %d: %w", channelID, err)
	}
	if len(reply.Error) > 0 && string(reply.Error) != "null" {
		return "", false, fmt.Errorf("recreate planner returned error on channel %d", channelID)
	}
	if len(reply.Choices) == 0 {
		return "", false, errors.New("recreate planner returned no choices")
	}
	out := strings.TrimSpace(extractOpenAIMessageText(reply.Choices[0].Message.Content))
	if out == "" {
		return "", false, errors.New("recreate planner returned no content")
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
