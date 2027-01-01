package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting"
)

const (
	influencerWorkCaptionModel     = "deepseek-v4-pro"
	influencerWorkCaptionGroupEnv  = "INFLUENCER_WORK_CAPTION_GROUP"
	influencerWorkCaptionPromptEnv = "INFLUENCER_WORK_CAPTION_PROMPT_FILE"
	// The approved original prompt is deployed privately. Pin its bytes so a
	// configuration change cannot silently replace the prompt used by the app.
	influencerWorkCaptionPromptSHA256 = "f2451b45d154cb41f3ac167542cf0256fe07535a275f428a192b5f9edf24ed7b"
	influencerWorkCaptionMaxSource    = 16 << 10
	influencerWorkCaptionMaxResponse  = 64 << 10
	influencerWorkCaptionTimeout      = 12 * time.Second
)

var (
	ErrInfluencerWorkCaptionUnavailable   = errors.New("work caption service unavailable")
	ErrInfluencerWorkCaptionInvalidSource = errors.New("invalid work caption source")
	ErrInfluencerWorkCaptionInvalidResult = errors.New("invalid work caption result")
)

func loadInfluencerWorkCaptionConfig() (group string, prompt string, err error) {
	group, _, groupErr := validateInfluencerPlannerGroupEnv(influencerWorkCaptionGroupEnv)
	if groupErr != nil || !strings.HasPrefix(group, "inf-") {
		return "", "", fmt.Errorf("%w: private route group is not configured", ErrInfluencerWorkCaptionUnavailable)
	}
	if _, public := setting.GetUserUsableGroupsCopy()[group]; public {
		return "", "", fmt.Errorf("%w: route group is public", ErrInfluencerWorkCaptionUnavailable)
	}

	path := strings.TrimSpace(os.Getenv(influencerWorkCaptionPromptEnv))
	if path == "" {
		return "", "", fmt.Errorf("%w: prompt file is not configured", ErrInfluencerWorkCaptionUnavailable)
	}
	raw, err := os.ReadFile(path)
	if err != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != influencerWorkCaptionPromptSHA256 {
		return "", "", fmt.Errorf("%w: approved prompt file is missing or differs", ErrInfluencerWorkCaptionUnavailable)
	}
	return group, string(raw), nil
}

// InfluencerWorkCaptionConfigured reports whether the private configuration is
// present. Actual channel availability is checked when a user requests a rewrite.
func InfluencerWorkCaptionConfigured() bool {
	_, _, err := loadInfluencerWorkCaptionConfig()
	return err == nil
}

// RewriteInfluencerWorkCaption makes one private, text-only request for a
// previously verified work caption. Callers own user and work authorization.
func RewriteInfluencerWorkCaption(ctx context.Context, source string) (string, error) {
	source = strings.TrimSpace(source)
	if len(source) > influencerWorkCaptionMaxSource || captionTextForComparison(source) == "" {
		return "", ErrInfluencerWorkCaptionInvalidSource
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	group, prompt, err := loadInfluencerWorkCaptionConfig()
	if err != nil {
		return "", err
	}
	channel, err := model.GetRandomSatisfiedChannel(group, influencerWorkCaptionModel, 0, nil)
	if err != nil || channel == nil {
		return "", fmt.Errorf("%w: private channel not available", ErrInfluencerWorkCaptionUnavailable)
	}
	if channel.Type != constant.ChannelTypeOpenAI && channel.Type != constant.ChannelTypeDeepSeek {
		return "", fmt.Errorf("%w: channel protocol does not support the approved request", ErrInfluencerWorkCaptionUnavailable)
	}
	if resolveInfluencerPlannerUpstreamModel(channel, influencerWorkCaptionModel) != influencerWorkCaptionModel {
		return "", fmt.Errorf("%w: channel maps to a different model", ErrInfluencerWorkCaptionUnavailable)
	}
	key, _, keyErr := channel.GetNextEnabledKey()
	if keyErr != nil || strings.TrimSpace(key) == "" {
		return "", fmt.Errorf("%w: channel has no enabled credential", ErrInfluencerWorkCaptionUnavailable)
	}
	settings := channel.GetSetting()
	client, err := GetHttpClientWithProxySettings(settings.Proxy, settings)
	if err != nil {
		return "", fmt.Errorf("%w: channel transport not available", ErrInfluencerWorkCaptionUnavailable)
	}

	return rewriteInfluencerWorkCaption(ctx, client, channel, key, prompt, source)
}

func rewriteInfluencerWorkCaption(ctx context.Context, client *http.Client, channel *model.Channel, key, prompt, source string) (string, error) {
	baseURL := resolveInfluencerPlannerBaseURL(channel)
	base, err := url.Parse(baseURL)
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.Fragment != "" {
		return "", fmt.Errorf("%w: invalid HTTPS channel endpoint", ErrInfluencerWorkCaptionUnavailable)
	}
	endpoint := relaycommon.GetFullRequestURL(baseURL, "/v1/chat/completions", channel.Type)
	if strings.HasSuffix(baseURL, "/v1") {
		endpoint = baseURL + "/chat/completions"
	}
	prompt = strings.NewReplacer("{{sourceCaption}}", source, "{{variantIndex}}", "1", "{{variantCount}}", "1").Replace(prompt)
	body, err := common.Marshal(map[string]any{
		"model":           influencerWorkCaptionModel,
		"temperature":     0.8,
		"max_tokens":      2048,
		"response_format": map[string]string{"type": "json_object"},
		"thinking":        map[string]string{"type": "disabled"},
		"messages":        []map[string]string{{"role": "user", "content": prompt}},
	})
	if err != nil {
		return "", errors.New("could not encode work caption request")
	}
	ctx, cancel := context.WithTimeout(ctx, influencerWorkCaptionTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("%w: invalid channel request", ErrInfluencerWorkCaptionUnavailable)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	applyInfluencerPlannerHeaderOverrides(req, channel, key)

	// Preserve the shared connection pool but never send another request after
	// an upstream redirect. A click authorizes one rewrite attempt.
	singleRequestClient := *client
	singleRequestClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := singleRequestClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("work caption request did not complete")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("work caption request returned HTTP %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, influencerWorkCaptionMaxResponse+1))
	if err != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil || len(raw) > influencerWorkCaptionMaxResponse {
		return "", fmt.Errorf("%w: response could not be read", ErrInfluencerWorkCaptionInvalidResult)
	}
	return parseInfluencerWorkCaption(raw, source)
}

func parseInfluencerWorkCaption(raw []byte, source string) (string, error) {
	var result struct {
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			CompletionTokensDetails struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
		} `json:"usage"`
	}
	if err := common.Unmarshal(raw, &result); err != nil {
		return "", fmt.Errorf("%w: response is not a chat completion", ErrInfluencerWorkCaptionInvalidResult)
	}
	if result.Model != influencerWorkCaptionModel || len(result.Choices) != 1 || result.Choices[0].FinishReason != "stop" {
		return "", fmt.Errorf("%w: expected exactly one completed choice from the approved model", ErrInfluencerWorkCaptionInvalidResult)
	}
	message := result.Choices[0].Message
	if message.ReasoningContent != "" || result.Usage.CompletionTokensDetails.ReasoningTokens != 0 {
		return "", fmt.Errorf("%w: the model returned reasoning", ErrInfluencerWorkCaptionInvalidResult)
	}

	var parsed struct {
		Caption string `json:"caption"`
	}
	if err := common.Unmarshal([]byte(StripJSONFence(message.Content)), &parsed); err != nil {
		return "", fmt.Errorf("%w: expected a caption JSON object", ErrInfluencerWorkCaptionInvalidResult)
	}
	caption := strings.TrimSpace(parsed.Caption)
	if text := captionTextForComparison(caption); text == "" || text == captionTextForComparison(source) {
		return "", fmt.Errorf("%w: empty caption or copy of source", ErrInfluencerWorkCaptionInvalidResult)
	}
	return caption, nil
}

func captionTextForComparison(caption string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, caption)
}
