package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	appdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const plannerAuthRejection = `{"error":{"code":401,"message":"Invalid API key","status":"UNAUTHENTICATED"}}`

const plannerNativeSuccess = `{"candidates":[{"content":{"role":"model","parts":[{"text":"thinking words","thought":true},{"text":"planned answer"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":3,"totalTokenCount":123,"promptTokensDetails":[{"modality":"TEXT","tokenCount":20},{"modality":"VIDEO","tokenCount":80},{"modality":"IMAGE","tokenCount":20}]}}`

const plannerOpenAISuccessSSE = "data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"delta\":{\"reasoning_content\":\"thinking words\",\"content\":\"planned \"}}]}\n\n" +
	"data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\n" +
	"data: {\"id\":\"chatcmpl-1\",\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3,\"total_tokens\":15}}\n\n" +
	"data: [DONE]\n\n"

// plannerLine builds one channel fixture: an OpenAI-compatible line with the
// given priority (higher is served first) and key.
func plannerLine(priority int64, baseURL, key string) *model.Channel {
	weight := uint(0)
	return &model.Channel{
		Id:       int(priority),
		Type:     constant.ChannelTypeSub2API,
		Name:     "planner fixture",
		Key:      key,
		BaseURL:  &baseURL,
		Priority: &priority,
		Weight:   &weight,
		Status:   common.ChannelStatusEnabled,
	}
}

// stubPlannerLines replaces the channel selector and records the retry indexes
// the planner asked for, so line order is observable without a database.
func stubPlannerLines(t *testing.T, lines []*model.Channel) *[]int {
	t.Helper()
	previous := influencerMotionSelectChannel
	t.Cleanup(func() { influencerMotionSelectChannel = previous })
	attempts := make([]int, 0)
	influencerMotionSelectChannel = func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
		assert.Equal(t, InfluencerMotionPlannerGroup, group)
		assert.Equal(t, ResolveInfluencerMotionPlannerModel(), modelName)
		attempts = append(attempts, retry)
		return selectTestPlannerChannel(lines, retry, filters), nil
	}
	return &attempts
}

func plannerContent() []map[string]any {
	return []map[string]any{
		{"type": "text", "text": "reverse this clip"},
		{"type": "file", "file": map[string]any{"filename": "reference.mp4", "file_data": "data:video/mp4;base64,VklERU8="}},
		{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,SU1BR0U="}},
	}
}

func TestInfluencerMotionNativePartsTranslateInlineMedia(t *testing.T) {
	parts, err := influencerMotionNativeParts(plannerContent())
	require.NoError(t, err)
	require.Len(t, parts, 3)
	assert.Equal(t, "reverse this clip", parts[0]["text"])
	assert.Equal(t, map[string]any{"inlineData": map[string]any{"mimeType": "video/mp4", "data": "VklERU8="}}, parts[1])
	assert.Equal(t, map[string]any{"inlineData": map[string]any{"mimeType": "image/png", "data": "SU1BR0U="}}, parts[2])

	for name, content := range map[string][]map[string]any{
		"remote url":  {{"type": "image_url", "image_url": map[string]any{"url": "https://files.example/a.png"}}},
		"pdf inline":  {{"type": "file", "file": map[string]any{"file_data": "data:application/pdf;base64,QQ=="}}},
		"empty":       {},
		"unknown op":  {{"type": "audio"}},
		"plain bytes": {{"type": "file", "file": map[string]any{"file_data": "VklERU8="}}},
	} {
		_, err := influencerMotionNativeParts(content)
		assert.Error(t, err, name)
	}
}

func TestInfluencerMotionChatUsesGeminiHydrogenNativeDefault(t *testing.T) {
	assert.Equal(t, "gemini-4-hydrogen", InfluencerMotionPlannerModel)
	assert.Equal(t, "inf-planner-multimodal", InfluencerMotionPlannerGroup)

	var path, authorization, apiKeyHeader string
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		authorization = r.Header.Get("Authorization")
		apiKeyHeader = r.Header.Get("x-goog-api-key")
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(raw, &body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, plannerNativeSuccess)
	}))
	defer server.Close()
	stubPlannerLines(t, []*model.Channel{plannerLine(100, server.URL, "cheap-key")})

	text, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "planned answer", text, "thought parts never leak into the planner result")
	assert.Equal(t, "/v1beta/models/gemini-4-hydrogen:generateContent", path)
	assert.Equal(t, "Bearer cheap-key", authorization)
	assert.Equal(t, "cheap-key", apiKeyHeader)

	sysInst, _ := body["systemInstruction"].(map[string]any)
	sysParts, _ := sysInst["parts"].([]any)
	require.Len(t, sysParts, 1)
	assert.Equal(t, "system rules", sysParts[0].(map[string]any)["text"])

	contents, _ := body["contents"].([]any)
	require.Len(t, contents, 1)
	parts, _ := contents[0].(map[string]any)["parts"].([]any)
	require.Len(t, parts, 3)
	assert.Equal(t, map[string]any{"mimeType": "video/mp4", "data": "VklERU8="}, parts[1].(map[string]any)["inlineData"])
	assert.Equal(t, map[string]any{"mimeType": "image/png", "data": "SU1BR0U="}, parts[2].(map[string]any)["inlineData"])

	t.Run("hands off 401/403 and rejects unobserved VIDEO or MAX_TOKENS on gemini_native", func(t *testing.T) {
		var authHits []string
		unauth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			authHits = append(authHits, "first")
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"message":"forbidden"}}`)
		}))
		defer unauth.Close()
		unobserved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			authHits = append(authHits, "second")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hallucinated"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":120,"promptTokensDetails":[{"modality":"TEXT","tokenCount":100},{"modality":"IMAGE","tokenCount":20}]}}`)
		}))
		defer unobserved.Close()
		good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			authHits = append(authHits, "third")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"grounded"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1020,"promptTokensDetails":[{"modality":"TEXT","tokenCount":100},{"modality":"VIDEO","tokenCount":900},{"modality":"IMAGE","tokenCount":20}]}}`)
		}))
		defer good.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, unauth.URL, "k1"), plannerLine(90, unobserved.URL, "k2"), plannerLine(80, good.URL, "k3")})

		reply, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.NoError(t, err)
		assert.Equal(t, "grounded", reply)
		assert.Equal(t, []string{"first", "second", "third"}, authHits)

		zeroVideo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hallucinated"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":100,"promptTokensDetails":[{"modality":"TEXT","tokenCount":100},{"modality":"VIDEO","tokenCount":0}]}}`)
		}))
		defer zeroVideo.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, zeroVideo.URL, "k1")})
		_, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.ErrorIs(t, err, ErrInfluencerMotionVideoUnobserved)

		var missingHits []string
		missingDetails := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			missingHits = append(missingHits, "missing")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hallucinated"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":47,"candidatesTokenCount":20,"totalTokenCount":67}}`)
		}))
		defer missingDetails.Close()
		goodAfterMissing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			missingHits = append(missingHits, "good")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"grounded"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1020,"promptTokensDetails":[{"modality":"TEXT","tokenCount":100},{"modality":"VIDEO","tokenCount":900},{"modality":"IMAGE","tokenCount":20}]}}`)
		}))
		defer goodAfterMissing.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, missingDetails.URL, "k1"), plannerLine(90, goodAfterMissing.URL, "k2")})
		reply, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.NoError(t, err)
		assert.Equal(t, "grounded", reply)
		assert.Equal(t, []string{"missing", "good"}, missingHits)

		stubPlannerLines(t, []*model.Channel{plannerLine(100, missingDetails.URL, "k1")})
		_, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.ErrorIs(t, err, ErrInfluencerMotionVideoUnobserved)

		// Relay omits promptTokensDetails even with high promptTokenCount -> fail closed.
		omittedHighTokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hallucinated"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5849,"candidatesTokenCount":1556,"totalTokenCount":7405}}`)
		}))
		defer omittedHighTokens.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, omittedHighTokens.URL, "k1")})
		_, err = influencerMotionChatViaChannel(context.Background(), strings.Repeat("规", 4000), plannerContent(), nil, nil)
		require.ErrorIs(t, err, ErrInfluencerMotionVideoUnobserved)

		// Relay collapses all prompt tokens into a single TEXT entry even with high count -> fail closed.
		collapsedHighTokens := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hallucinated"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":7191,"promptTokensDetails":[{"modality":"TEXT","tokenCount":7191}],"candidatesTokenCount":100}}`)
		}))
		defer collapsedHighTokens.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, collapsedHighTokens.URL, "k1")})
		_, err = influencerMotionChatViaChannel(context.Background(), strings.Repeat("规", 4000), plannerContent(), nil, nil)
		require.ErrorIs(t, err, ErrInfluencerMotionVideoUnobserved)

		// OpenAI-bridged relay returning billing_usage.source=oai_chat with zero image/audio
		// tokens fails closed even when promptTokenCount is high, handing off to the healthy line.
		var bridgeHits []string
		bridgedTextOnly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			bridgeHits = append(bridgeHits, "bridged_text")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hallucinated"}]},"finishReason":"STOP"}],"usageMetadata":{"billing_usage":{"source":"oai_chat","semantic":"openai","openai_usage":{"prompt_tokens":5849,"completion_tokens":2950,"prompt_tokens_details":{"text_tokens":5849,"audio_tokens":0,"image_tokens":0}}},"promptTokenCount":5849,"promptTokensDetails":null,"candidatesTokenCount":2950,"totalTokenCount":8799}}`)
		}))
		defer bridgedTextOnly.Close()
		bridgedZeroCounts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			bridgeHits = append(bridgeHits, "bridged_zero")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hallucinated"}]},"finishReason":"STOP"}],"usageMetadata":{"billing_usage":{"source":"oai_chat","semantic":"openai","openai_usage":{"prompt_tokens":3379,"completion_tokens":2648,"prompt_tokens_details":{"text_tokens":0,"audio_tokens":0,"image_tokens":0}}},"promptTokenCount":3379,"candidatesTokenCount":2648,"totalTokenCount":6027}}`)
		}))
		defer bridgedZeroCounts.Close()
		healthyNative := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			bridgeHits = append(bridgeHits, "healthy")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"grounded"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":6000,"promptTokensDetails":[{"modality":"TEXT","tokenCount":2500},{"modality":"IMAGE","tokenCount":1000},{"modality":"VIDEO","tokenCount":2500}]}}`)
		}))
		defer healthyNative.Close()
		stubPlannerLines(t, []*model.Channel{
			plannerLine(100, bridgedZeroCounts.URL, "k1"),
			plannerLine(90, bridgedTextOnly.URL, "k2"),
			plannerLine(80, healthyNative.URL, "k3"),
		})
		reply, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.NoError(t, err)
		assert.Equal(t, "grounded", reply)
		assert.Equal(t, []string{"bridged_zero", "bridged_text", "healthy"}, bridgeHits)

		// Joint video+image turn with VIDEO > 0 but missing IMAGE fails closed.
		missingImageModality := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"missing-image"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3000,"promptTokensDetails":[{"modality":"TEXT","tokenCount":500},{"modality":"VIDEO","tokenCount":2500}]}}`)
		}))
		defer missingImageModality.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, missingImageModality.URL, "k1")})
		_, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.ErrorIs(t, err, ErrInfluencerMotionVideoUnobserved)

		// Image-only turn missing IMAGE fails closed.
		imageOnlyContent := []map[string]any{
			{"type": "text", "text": "describe image"},
			{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,SU1BR0U="}},
		}
		textOnlyForImage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"no-image"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3000,"promptTokensDetails":[{"modality":"TEXT","tokenCount":3000}]}}`)
		}))
		defer textOnlyForImage.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, textOnlyForImage.URL, "k1")})
		_, err = influencerMotionChatViaChannel(context.Background(), "system rules", imageOnlyContent, nil, nil)
		require.ErrorIs(t, err, ErrInfluencerMotionVideoUnobserved)

		// Text-only turn succeeds even with TEXT-only usage.
		textOnlyContent := []map[string]any{{"type": "text", "text": "plain text"}}
		stubPlannerLines(t, []*model.Channel{plannerLine(100, textOnlyForImage.URL, "k1")})
		reply, err = influencerMotionChatViaChannel(context.Background(), "system rules", textOnlyContent, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, "no-image", reply)

		// Standard openai_chat omitted details remain allowed, while explicit text-only
		// prompt_tokens_details fails closed.
		obsOmittedOpenAI := influencerPlannerObservedRequiredModality(json.RawMessage(`{"prompt_tokens":40}`), string(influencerPlannerProtocolOpenAIChat), "VIDEO")
		assert.True(t, obsOmittedOpenAI.Observed)
		obsOpenAICachedZero := influencerPlannerObservedRequiredModality(json.RawMessage(`{"prompt_tokens":40,"prompt_tokens_details":{"cached_tokens":0,"audio_tokens":0}}`), string(influencerPlannerProtocolOpenAIChat), "VIDEO")
		assert.True(t, obsOpenAICachedZero.Observed)
		obsOpenAITextOnly := influencerPlannerObservedRequiredModality(json.RawMessage(`{"prompt_tokens":5849,"prompt_tokens_details":{"text_tokens":5849,"audio_tokens":0,"image_tokens":0}}`), string(influencerPlannerProtocolOpenAIChat), "VIDEO")
		assert.False(t, obsOpenAITextOnly.Observed)
		assert.True(t, obsOpenAITextOnly.OpenAITextOnly)
		obsOpenAITextWithCached := influencerPlannerObservedRequiredModality(json.RawMessage(`{"prompt_tokens":5849,"prompt_tokens_details":{"text_tokens":5800,"cached_tokens":49,"audio_tokens":0,"image_tokens":0}}`), string(influencerPlannerProtocolOpenAIChat), "VIDEO")
		assert.False(t, obsOpenAITextWithCached.Observed)
		assert.True(t, obsOpenAITextWithCached.OpenAITextOnly)
		obsBridged := influencerPlannerObservedRequiredModality(json.RawMessage(`{"billing_usage":{"source":"oai_chat","semantic":"openai","openai_usage":{"prompt_tokens":5849,"prompt_tokens_details":{"text_tokens":5849,"audio_tokens":0,"image_tokens":0}}}}`), string(influencerPlannerProtocolGeminiNative), "VIDEO")
		assert.False(t, obsBridged.Observed)
		assert.True(t, obsBridged.OpenAIBridged)
		obsOpenAIBridgedWithMedia := influencerPlannerObservedRequiredModality(json.RawMessage(`{"billing_usage":{"source":"oai_chat","semantic":"openai","openai_usage":{"prompt_tokens":5849,"prompt_tokens_details":{"text_tokens":3000,"audio_tokens":0,"image_tokens":2849}}}}`), string(influencerPlannerProtocolOpenAIChat), "IMAGE")
		assert.True(t, obsOpenAIBridgedWithMedia.Observed)
		obsCollapsedOpenAI := influencerPlannerObservedRequiredModality(json.RawMessage(`{"promptTokenCount":47,"promptTokensDetails":[{"modality":"TEXT","tokenCount":47}]}`), string(influencerPlannerProtocolOpenAIChat), "VIDEO")
		assert.False(t, obsCollapsedOpenAI.Observed)
		// Uppercase inline video URI is still detected as VIDEO.
		assert.True(t, influencerContentHasInlineVideo([]map[string]any{{"type": "image_url", "image_url": map[string]any{"url": "DATA:VIDEO/MP4;base64,VklERU8="}}}))
		snakePromptSummary := parseInfluencerPromptUsage(json.RawMessage(`{"prompt_tokens":5000,"promptTokensDetails":[{"modality":"TEXT","tokenCount":5000}]}`))
		assert.False(t, snakePromptSummary.CollapsedText)
		zeroPromptSummary := parseInfluencerPromptUsage(json.RawMessage(`{"promptTokensDetails":[{"modality":"TEXT","tokenCount":500}]}`))
		assert.False(t, zeroPromptSummary.CollapsedText)
		// Required modality list checks deduplication and preserves missing list.
		assert.Equal(t, []string{"VIDEO", "IMAGE"}, influencerContentRequiredModalities(plannerContent()))
		assert.Empty(t, influencerContentRequiredModalities(textOnlyContent))

		// Multi-modality breakdown missing VIDEO fails closed even when promptTokenCount is high.
		multiMissingVideo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hallucinated"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":9000,"promptTokensDetails":[{"modality":"TEXT","tokenCount":7920},{"modality":"IMAGE","tokenCount":1080}]}}`)
		}))
		defer multiMissingVideo.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, multiMissingVideo.URL, "k1")})
		_, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.ErrorIs(t, err, ErrInfluencerMotionVideoUnobserved)

		// Explicitly zeroed VIDEO fails closed even when total promptTokenCount is high.
		explicitZeroVideo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hallucinated"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5000,"promptTokensDetails":[{"modality":"TEXT","tokenCount":5000},{"modality":"VIDEO","tokenCount":0}]}}`)
		}))
		defer explicitZeroVideo.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, explicitZeroVideo.URL, "k1")})
		_, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.ErrorIs(t, err, ErrInfluencerMotionVideoUnobserved)

		// Mismatched single TEXT entry (tokenCount != promptTokenCount) fails closed.
		mismatchedSingleText := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"hallucinated"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5000,"promptTokensDetails":[{"modality":"TEXT","tokenCount":1000}]}}`)
		}))
		defer mismatchedSingleText.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, mismatchedSingleText.URL, "k1")})
		_, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.ErrorIs(t, err, ErrInfluencerMotionVideoUnobserved)

		truncated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"partial"}]},"finishReason":"MAX_TOKENS"}]}`)
		}))
		defer truncated.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, truncated.URL, "k1")})
		_, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.ErrorContains(t, err, "token limit")
	})
}

func TestInfluencerMotionChatUsesAstraOpenAILine(t *testing.T) {
	t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")

	var path, authorization, accept string
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, authorization, accept = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Accept")
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(raw, &body))
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
	}))
	defer server.Close()
	stubPlannerLines(t, []*model.Channel{plannerLine(100, server.URL, "cheap-key")})

	text, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "planned answer", text, "reasoning_content never leaks into the planner result")
	assert.Equal(t, "/v1/chat/completions", path)
	assert.Equal(t, "Bearer cheap-key", authorization)
	assert.Equal(t, "text/event-stream, application/json", accept)
	assert.Equal(t, "gpt-6.3-astra", body["model"])
	assert.Equal(t, true, body["stream"])
	assert.Equal(t, map[string]any{"include_usage": true}, body["stream_options"])
	assert.EqualValues(t, influencerMotionPlannerMaxOutputTokens, body["max_completion_tokens"])
	assert.Equal(t, "low", body["reasoning_effort"])

	messages, _ := body["messages"].([]any)
	require.Len(t, messages, 2)
	devMsg, _ := messages[0].(map[string]any)
	assert.Equal(t, "developer", devMsg["role"])
	assert.Equal(t, "system rules", devMsg["content"])

	userMsg, _ := messages[1].(map[string]any)
	assert.Equal(t, "user", userMsg["role"])
	userParts, _ := userMsg["content"].([]any)
	require.Len(t, userParts, 3)
	filePart, _ := userParts[1].(map[string]any)["file"].(map[string]any)
	assert.Equal(t, "reference.mp4", filePart["filename"])
	assert.Equal(t, "data:video/mp4;base64,VklERU8=", filePart["file_data"])
	imgPart, _ := userParts[2].(map[string]any)["image_url"].(map[string]any)
	assert.Equal(t, "data:image/png;base64,SU1BR0U=", imgPart["url"])
}

func TestInfluencerMotionChatHandsOffOnAuthRejection(t *testing.T) {
	for name, status := range map[string]int{"unauthorized": http.StatusUnauthorized, "forbidden": http.StatusForbidden} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
			var hits []string
			cheap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits = append(hits, "cheapest")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, plannerAuthRejection)
			}))
			defer cheap.Close()
			next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits = append(hits, "next")
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
			}))
			defer next.Close()
			stubPlannerLines(t, []*model.Channel{plannerLine(100, cheap.URL, "k1"), plannerLine(90, next.URL, "k2")})

			text, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
			require.NoError(t, err)
			assert.Equal(t, "planned answer", text)
			assert.Equal(t, []string{"cheapest", "next"}, hits)
		})
	}
}

func TestInfluencerMotionChatHandsOffOnGatewayRejection(t *testing.T) {
	for name, status := range map[string]int{"rate limited": http.StatusTooManyRequests, "bad gateway": http.StatusBadGateway, "unavailable": http.StatusServiceUnavailable} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
			var hits []string
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits = append(hits, "first")
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"error":{"message":"upstream failed"}}`)
			}))
			defer first.Close()
			second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits = append(hits, "second")
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
			}))
			defer second.Close()
			stubPlannerLines(t, []*model.Channel{plannerLine(100, first.URL, "k1"), plannerLine(90, second.URL, "k2")})

			text, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
			require.NoError(t, err)
			assert.Equal(t, "planned answer", text)
			assert.Equal(t, []string{"first", "second"}, hits, "a gateway rejection reaches the next candidate line")
		})
	}
}

func TestInfluencerMotionChatStopsOnNonHandoffFailures(t *testing.T) {
	for _, mode := range []string{"bad_request", "sse_error", "sse_eof_no_done", "sse_length"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
			var hits []string
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits = append(hits, "first")
				switch mode {
				case "bad_request":
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusBadRequest)
					_, _ = io.WriteString(w, `{"error":{"message":"bad field"}}`)
				case "sse_error":
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, `data: {"error":{"message":"upstream stream broken"}}`+"\n\n")
				case "sse_eof_no_done":
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"partial"}}]}`+"\n\n")
				case "sse_length":
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"partial"},"finish_reason":"length"}]}`+"\n\ndata: [DONE]\n\n")
				}
			}))
			defer first.Close()
			var reached bool
			second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached = true
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
			}))
			defer second.Close()
			stubPlannerLines(t, []*model.Channel{plannerLine(100, first.URL, "k1"), plannerLine(90, second.URL, "k2")})

			_, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
			require.Error(t, err)
			assert.False(t, reached, "client, truncated, or broken stream failures must not hand off")
			assert.Equal(t, []string{"first"}, hits)
		})
	}
}

func TestInfluencerMotionChatSkipsLineWithoutUsableKey(t *testing.T) {
	t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
	var cheapHits int
	cheap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cheapHits++
	}))
	defer cheap.Close()
	next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
	}))
	defer next.Close()

	emptyLine := plannerLine(100, cheap.URL, "")
	emptyLine.ChannelInfo.IsMultiKey = true
	stubPlannerLines(t, []*model.Channel{emptyLine, plannerLine(90, next.URL, "k2")})

	text, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
	require.NoError(t, err)
	assert.Equal(t, "planned answer", text)
	assert.Zero(t, cheapHits, "a locally unusable key never sends a request")
}

func TestInfluencerMotionChatStopsAtLastDistinctLine(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, plannerAuthRejection)
	}))
	defer server.Close()

	attempts := stubPlannerLines(t, []*model.Channel{plannerLine(100, server.URL, "k1")})
	influencerMotionSelectChannel = func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
		*attempts = append(*attempts, retry)
		// A real selector clamps past the last tier; the planner must not replay it.
		return plannerLine(100, server.URL, "k1"), nil
	}

	_, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
	assert.Error(t, err)
	assert.Equal(t, []int{0, 0}, *attempts, "the clamped tier is never replayed")
}

func TestInfluencerMotionChatKeepsTimeoutUnsafeToHandOff(t *testing.T) {
	t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
	}))
	defer slow.Close()
	var reached bool
	next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
	}))
	defer next.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	stubPlannerLines(t, []*model.Channel{plannerLine(100, slow.URL, "k1"), plannerLine(90, next.URL, "k2")})

	_, err := influencerMotionChatViaChannel(ctx, "system rules", plannerContent(), nil, nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.False(t, reached, "a timed-out line is an unknown outcome, not an unsent rejection")
}

func TestInfluencerMotionChatRetriesLineWhoseAnswerFailsTheCheck(t *testing.T) {
	t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
	var hits []string
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, "cheapest")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, plannerOpenAIWithUsage(t, "\u60a8\u7684\u989d\u5ea6\u5df2\u7528\u5b8c", ""))
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, "next")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
	}))
	defer second.Close()
	stubPlannerLines(t, []*model.Channel{plannerLine(100, first.URL, "k1"), plannerLine(90, second.URL, "k2")})

	check := func(reply string) error {
		if reply != "planned answer" {
			return assert.AnError
		}
		return nil
	}
	text, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), check, nil)
	require.NoError(t, err)
	assert.Equal(t, "planned answer", text)
	assert.Equal(t, []string{"cheapest", "next"}, hits, "a 200 reply with the wrong shape does not become the plan")
}

func TestInfluencerMotionPlanSessionSkipsLineRejectedByEarlierTurn(t *testing.T) {
	t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
	badHits, goodHits := 0, 0
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		badHits++
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, plannerAuthRejection)
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		goodHits++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
	}))
	defer good.Close()
	stubPlannerLines(t, []*model.Channel{plannerLine(100, bad.URL, "k1"), plannerLine(90, good.URL, "k2")})
	session := newInfluencerMotionPlanSession()

	_, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, session)
	require.NoError(t, err)
	_, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, session)
	require.NoError(t, err)
	assert.Equal(t, 1, badHits, "a tier rejected earlier in the plan is not paid for again")
	assert.Equal(t, 2, goodHits)
}

func TestInfluencerMotionChatPropagatesSelectorFailure(t *testing.T) {
	previous := influencerMotionSelectChannel
	t.Cleanup(func() { influencerMotionSelectChannel = previous })
	influencerMotionSelectChannel = func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
		return nil, assert.AnError
	}
	_, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
	assert.ErrorIs(t, err, assert.AnError)
}

func TestInfluencerMotionChatSingleGroupFailClosedAndEnvPrecedence(t *testing.T) {
	t.Run("mode env overrides shared planner env", func(t *testing.T) {
		t.Setenv(influencerPlannerGroupEnv, "shared-g1")
		t.Setenv(influencerMotionPlannerGroupEnv, "motion-g1")
		group, err := ResolveInfluencerMotionPlannerGroup()
		require.NoError(t, err)
		assert.Equal(t, "motion-g1", group)
	})

	t.Run("falls back to shared planner env when mode env is unset", func(t *testing.T) {
		t.Setenv(influencerPlannerGroupEnv, "shared-g1")
		t.Setenv(influencerMotionPlannerGroupEnv, "")
		group, err := ResolveInfluencerMotionPlannerGroup()
		require.NoError(t, err)
		assert.Equal(t, "shared-g1", group)
	})

	t.Run("fails over across priority tiers inside single configured group and persists session skip", func(t *testing.T) {
		t.Setenv(influencerMotionPlannerGroupEnv, "motion-low")
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")

		var primaryHits, backupHits int
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			primaryHits++
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			backupHits++
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
		}))
		defer backup.Close()

		previous := influencerMotionSelectChannel
		t.Cleanup(func() { influencerMotionSelectChannel = previous })
		var queried []string
		lines := []*model.Channel{plannerLine(100, primary.URL, "k1"), plannerLine(90, backup.URL, "k2")}
		influencerMotionSelectChannel = func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
			assert.Equal(t, ResolveInfluencerMotionPlannerModel(), modelName)
			queried = append(queried, group)
			return selectTestPlannerChannel(lines, retry, filters), nil
		}

		session := newInfluencerMotionPlanSession()
		reply, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, session)
		require.NoError(t, err)
		assert.Equal(t, "planned answer", reply)
		assert.Equal(t, 1, primaryHits)
		assert.Equal(t, 1, backupHits)

		reply, err = influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, session)
		require.NoError(t, err)
		assert.Equal(t, "planned answer", reply)
		assert.Equal(t, 1, primaryHits)
		assert.Equal(t, 2, backupHits)
		assert.Equal(t, []string{"motion-low", "motion-low", "motion-low"}, queried)
		assert.NotContains(t, queried, "default")
	})

	t.Run("fails closed without crossing groups when single group errors or is rejected", func(t *testing.T) {
		t.Setenv(influencerMotionPlannerGroupEnv, "missing-group")
		previous := influencerMotionSelectChannel
		t.Cleanup(func() { influencerMotionSelectChannel = previous })
		var queried []string
		influencerMotionSelectChannel = func(group, modelName string, retry int, _ []appdto.ChannelFilter) (*model.Channel, error) {
			queried = append(queried, group)
			return nil, assert.AnError
		}

		_, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.Error(t, err)
		assert.Equal(t, []string{"missing-group"}, queried)
	})

	t.Run("fails closed on comma multi-group or auto env with zero selector calls", func(t *testing.T) {
		for _, bad := range []string{"motion-g1, default", "motion-g1, motion-g2", "auto"} {
			t.Setenv(influencerMotionPlannerGroupEnv, bad)
			t.Setenv(influencerPlannerGroupEnv, "shared-low")

			previous := influencerMotionSelectChannel
			t.Cleanup(func() { influencerMotionSelectChannel = previous })
			var selectorCalls int
			influencerMotionSelectChannel = func(string, string, int, []appdto.ChannelFilter) (*model.Channel, error) {
				selectorCalls++
				return nil, nil
			}

			_, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
			require.Error(t, err, bad)
			assert.Zero(t, selectorCalls)
		}
	})

	t.Run("entry planners fail closed before media fetch on invalid group env", func(t *testing.T) {
		for _, bad := range []string{"group-a,group-b", "auto"} {
			t.Setenv(influencerMotionPlannerGroupEnv, "")
			t.Setenv(influencerPlannerGroupEnv, bad)

			prevFetch := influencerMotionFetchMedia
			prevChat := InfluencerMotionChat
			t.Cleanup(func() {
				influencerMotionFetchMedia = prevFetch
				InfluencerMotionChat = prevChat
			})
			var fetchCalls, chatCalls int
			influencerMotionFetchMedia = func(context.Context, string, int64) ([]byte, error) {
				fetchCalls++
				return nil, nil
			}
			InfluencerMotionChat = func(context.Context, string, []map[string]any, func(string) error, *influencerMotionPlanSession) (string, error) {
				chatCalls++
				return "", nil
			}

			in := InfluencerMotionPlanInput{
				VideoURL:    "https://files.example/v.mp4",
				DurationSec: 5,
				ImageURLs:   []string{"https://files.example/char.png"},
			}
			_, depthErr := PlanInfluencerMotionDepthPrompt(context.Background(), in)
			require.Error(t, depthErr, bad)
			_, legacyErr := PlanInfluencerMotionPrompt(context.Background(), in)
			require.Error(t, legacyErr, bad)
			assert.Zero(t, fetchCalls)
			assert.Zero(t, chatCalls)
		}
	})
}

func plannerOpenAIWithUsage(t *testing.T, text, usageJSON string) string {
	t.Helper()
	chunk1, err := common.Marshal(map[string]any{
		"id": "chatcmpl-usage-1",
		"choices": []any{map[string]any{
			"delta":         map[string]any{"content": text},
			"finish_reason": "stop",
		}},
	})
	require.NoError(t, err)
	var out strings.Builder
	out.WriteString("data: ")
	out.Write(chunk1)
	out.WriteString("\n\n")
	if usageJSON != "" {
		chunk2, err := common.Marshal(map[string]any{
			"id":      "chatcmpl-usage-1",
			"choices": []any{},
			"usage":   json.RawMessage(usageJSON),
		})
		require.NoError(t, err)
		out.WriteString("data: ")
		out.Write(chunk2)
		out.WriteString("\n\n")
	}
	out.WriteString("data: [DONE]\n\n")
	return out.String()
}

func TestInfluencerMotionChatVideoModalityGate(t *testing.T) {
	t.Run("hands off when line reports promptTokensDetails without VIDEO", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		var hits []string
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits = append(hits, "cheapest")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, plannerOpenAIWithUsage(
				t,
				`{"final_prompt":"hallucinated"}`,
				`{"prompt_tokens":120,"completion_tokens":10,"total_tokens":130,"promptTokensDetails":[{"modality":"TEXT","tokenCount":100},{"modality":"IMAGE","tokenCount":20}]}`,
			))
		}))
		defer first.Close()
		second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits = append(hits, "next")
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, plannerOpenAIWithUsage(
				t,
				`{"final_prompt":"grounded"}`,
				`{"prompt_tokens":1920,"completion_tokens":10,"total_tokens":1930,"promptTokensDetails":[{"modality":"TEXT","tokenCount":100},{"modality":"VIDEO","tokenCount":1800},{"modality":"IMAGE","tokenCount":20}]}`,
			))
		}))
		defer second.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, first.URL, "k1"), plannerLine(90, second.URL, "k2")})

		session := newInfluencerMotionPlanSession()
		var checkedReplies []string
		check := func(reply string) error {
			checkedReplies = append(checkedReplies, reply)
			return nil
		}

		reply, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), check, session)
		require.NoError(t, err)
		assert.Equal(t, `{"final_prompt":"grounded"}`, reply)
		assert.Equal(t, []string{"cheapest", "next"}, hits)
		assert.Equal(t, []string{`{"final_prompt":"grounded"}`}, checkedReplies, "shape check must not run when VIDEO modality is absent")
		assert.True(t, session.failed[100])
	})

	t.Run("fails with ErrInfluencerMotionVideoUnobserved when VIDEO tokenCount is zero", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, plannerOpenAIWithUsage(
				t,
				`{"final_prompt":"hallucinated"}`,
				`{"prompt_tokens":120,"completion_tokens":10,"total_tokens":130,"promptTokensDetails":[{"modality":"TEXT","tokenCount":120},{"modality":"VIDEO","tokenCount":0}]}`,
			))
		}))
		defer server.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, server.URL, "k1")})

		_, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.ErrorIs(t, err, ErrInfluencerMotionVideoUnobserved)
	})

	t.Run("allows reply when promptTokensDetails is absent", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
		}))
		defer server.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, server.URL, "k1")})

		reply, err := influencerMotionChatViaChannel(context.Background(), "system rules", plannerContent(), nil, nil)
		require.NoError(t, err)
		assert.Equal(t, "planned answer", reply)
	})

	t.Run("does not require VIDEO for text and image only turns", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, plannerOpenAIWithUsage(
				t,
				"planned answer",
				`{"prompt_tokens":358,"completion_tokens":10,"total_tokens":368,"promptTokensDetails":[{"modality":"TEXT","tokenCount":100},{"modality":"IMAGE","tokenCount":258}]}`,
			))
		}))
		defer server.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, server.URL, "k1")})

		rewriteContent := []map[string]any{
			{"type": "text", "text": "rewrite with images"},
			{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,SU1BR0U="}},
		}
		reply, err := influencerMotionChatViaChannel(context.Background(), "system rules", rewriteContent, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, "planned answer", reply)
	})
}
