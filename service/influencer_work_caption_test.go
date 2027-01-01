package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type workCaptionRoundTripper func(*http.Request) (*http.Response, error)

func (f workCaptionRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestRewriteInfluencerWorkCaptionUsesFixedTextRequest(t *testing.T) {
	baseURL := "https://caption.example/v1"
	channel := &model.Channel{Type: constant.ChannelTypeOpenAI, BaseURL: &baseURL}
	calls := 0
	client := &http.Client{Transport: workCaptionRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		assert.Equal(t, http.MethodPost, req.Method)
		assert.Equal(t, baseURL+"/chat/completions", req.URL.String())
		assert.Equal(t, "Bearer fixture", req.Header.Get("Authorization"))
		defer req.Body.Close()
		var body map[string]any
		require.NoError(t, common.DecodeJson(req.Body, &body))
		assert.Equal(t, map[string]any{
			"model":           "deepseek-v4-pro",
			"temperature":     0.8,
			"max_tokens":      float64(2048),
			"response_format": map[string]any{"type": "json_object"},
			"thinking":        map[string]any{"type": "disabled"},
			"messages":        []any{map[string]any{"role": "user", "content": "原句：一位舞者 {{variantIndex}}\n款式 1/1"}},
		}, body)
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"model":"deepseek-v4-pro","choices":[{"finish_reason":"stop","message":{"content":"{\"caption\":\"和她一起跳起来。\"}"}}],"usage":{"completion_tokens_details":{"reasoning_tokens":0}}}`)),
		}, nil
	})}

	caption, err := rewriteInfluencerWorkCaption(t.Context(), client, channel, "fixture",
		"原句：{{sourceCaption}}\n款式 {{variantIndex}}/{{variantCount}}", "一位舞者 {{variantIndex}}")
	require.NoError(t, err)
	assert.Equal(t, "和她一起跳起来。", caption)
	assert.Equal(t, 1, calls)
}

func TestRewriteInfluencerWorkCaptionDoesNotFollowRedirectOrRetry(t *testing.T) {
	baseURL := "https://caption.example"
	channel := &model.Channel{Type: constant.ChannelTypeDeepSeek, BaseURL: &baseURL}
	calls := 0
	client := &http.Client{Transport: workCaptionRoundTripper(func(req *http.Request) (*http.Response, error) {
		calls++
		assert.Equal(t, baseURL+"/v1/chat/completions", req.URL.String())
		return &http.Response{
			StatusCode: http.StatusTemporaryRedirect,
			Header:     http.Header{"Location": []string{"https://different.example/v1/chat/completions"}},
			Body:       http.NoBody,
		}, nil
	})}

	caption, err := rewriteInfluencerWorkCaption(t.Context(), client, channel, "fixture", "{{sourceCaption}}", "一位舞者")
	require.EqualError(t, err, "work caption request returned HTTP 307")
	assert.Empty(t, caption)
	assert.Equal(t, 1, calls)
}

func TestRewriteInfluencerWorkCaptionRejectsIncompatibleResults(t *testing.T) {
	const good = `{"model":"deepseek-v4-pro","choices":[{"finish_reason":"stop","message":{"content":"{\"caption\":\"和她一起跳起来。\"}"}}],"usage":{"completion_tokens_details":{"reasoning_tokens":0}}}`
	for _, tc := range []struct {
		name string
		old  string
		new  string
	}{
		{name: "model substitution", old: "deepseek-v4-pro", new: "deepseek-flash"},
		{name: "truncation", old: `"stop"`, new: `"length"`},
		{name: "reasoning tokens", old: `"reasoning_tokens":0`, new: `"reasoning_tokens":1`},
		{name: "reasoning content", old: `"message":{`, new: `"message":{"reasoning_content":"unexpected",`},
		{name: "echo", old: "和她一起跳起来。", new: "一 位舞者！"},
		{name: "symbol only", old: "和她一起跳起来。", new: "！"},
		{name: "empty", old: "和她一起跳起来。", new: ""},
		{name: "invalid content", old: `{\"caption\":\"和她一起跳起来。\"}`, new: "只有文字"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := strings.Replace(good, tc.old, tc.new, 1)
			require.NotEqual(t, good, raw)
			caption, err := parseInfluencerWorkCaption([]byte(raw), "一位舞者")
			require.ErrorIs(t, err, ErrInfluencerWorkCaptionInvalidResult)
			assert.Empty(t, caption)
		})
	}
}

func TestRewriteInfluencerWorkCaptionRequiresApprovedPrivateConfig(t *testing.T) {
	t.Setenv(influencerWorkCaptionGroupEnv, "auto")
	t.Setenv(influencerWorkCaptionPromptEnv, "")
	assert.False(t, InfluencerWorkCaptionConfigured())
	_, err := RewriteInfluencerWorkCaption(t.Context(), "一位舞者")
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionUnavailable)

	t.Setenv(influencerWorkCaptionGroupEnv, "inf-test-captions")
	t.Setenv(influencerWorkCaptionPromptEnv, t.TempDir())
	_, err = RewriteInfluencerWorkCaption(t.Context(), "一位舞者")
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionUnavailable)

	_, err = RewriteInfluencerWorkCaption(t.Context(), strings.Repeat("a", influencerWorkCaptionMaxSource+1))
	require.ErrorIs(t, err, ErrInfluencerWorkCaptionInvalidSource)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = RewriteInfluencerWorkCaption(ctx, "一位舞者")
	require.True(t, errors.Is(err, context.Canceled))
}
