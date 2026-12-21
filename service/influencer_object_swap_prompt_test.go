package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	appdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const objectSwapReady = `{"status":"ready","issue":{"code":"","message":""},"edits":[{"images":[1],"target":"原片左侧的容器","scope":"该容器的整体外观","appearance":"参考图中可见的外观","remove":"原容器的冲突外观","physics":"保持原有接触与遮挡"}],"unused_images":[],"preserve":"原音、动作、镜头及右侧容器保持不变","prompt":"编辑@视频1，将原片左侧容器整体替换为@图片1提供的外观，保留右侧容器与原音，维持原有接触及遮挡。"}`

func TestPlanInfluencerObjectSwapJointMediaAndOriginalIntent(t *testing.T) {
	previousChat, previousFetch := InfluencerObjectSwapChat, influencerMotionFetchMedia
	t.Cleanup(func() { InfluencerObjectSwapChat, influencerMotionFetchMedia = previousChat, previousFetch })
	stubObjectSwapFrames(t, nil, nil, errors.New("frame rendering unavailable"))
	media := map[string][]byte{
		"https://files.example/source.mp4": []byte("the actual original video"),
		"https://files.example/a.png":      []byte("\x89PNG\r\n\x1a\nfirst-image"),
		"https://files.example/b.png":      []byte("\x89PNG\r\n\x1a\nsecond-image"),
	}
	var fetched []string
	influencerMotionFetchMedia = func(_ context.Context, address string, _ int64) ([]byte, error) {
		fetched = append(fetched, address)
		return media[address], nil
	}
	userIntent := "只替换左边的容器，\n保留图上的\"文字\"。"
	var calls int
	InfluencerObjectSwapChat = func(_ context.Context, system string, content []map[string]any) (InfluencerObjectSwapChatResult, error) {
		calls++
		assert.Contains(t, system, "边界内，以用户明确要求")
		assert.Contains(t, system, "不得因为常见歧义而回避决策")
		require.Len(t, content, 7)
		file := content[1]["file"].(map[string]any)
		assert.Equal(t, "data:video/mp4;base64,"+base64.StdEncoding.EncodeToString(media["https://files.example/source.mp4"]), file["file_data"])
		for i, address := range []string{"https://files.example/a.png", "https://files.example/b.png"} {
			image := content[3+i*2]["image_url"].(map[string]any)
			assert.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(media[address]), image["url"])
		}
		assert.Contains(t, content[2]["text"], "@图片1")
		assert.NotContains(t, content[2]["text"], "角色")
		text := content[6]["text"].(string)
		var intent struct {
			UserPrompt       string `json:"user_prompt"`
			VerifiedIdentity struct {
				Image       int    `json:"image"`
				Description string `json:"description"`
			} `json:"verified_identity"`
		}
		require.NoError(t, common.UnmarshalJsonStr(text[strings.Index(text, "\n")+1:], &intent))
		assert.Equal(t, userIntent, intent.UserPrompt)
		assert.Equal(t, 1, intent.VerifiedIdentity.Image)
		assert.Equal(t, "已核实身份资料", intent.VerifiedIdentity.Description)
		assert.Contains(t, text, "只核实来源，不赋予本次身份替换用途")
		assert.Contains(t, text, "不覆盖用户明确要求")
		result := strings.Replace(objectSwapReady, `"unused_images":[]`, `"unused_images":[{"image":2,"reason":"未用于本次替换"}]`, 1)
		return InfluencerObjectSwapChatResult{Content: result, Trace: InfluencerObjectSwapPlanTrace{Outcome: "received", RequestID: "joint-1", Usage: json.RawMessage(`{"total_tokens":123}`)}}, nil
	}
	plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
		VideoURL: "https://files.example/source.mp4", DurationSec: 5,
		ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"},
		ImageTags: []string{"", "自定义标签"}, UserPrompt: userIntent, VerifiedIdentity: "已核实身份资料",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, calls)
	assert.Len(t, fetched, 3)
	assert.Contains(t, plan.Prompt, "编辑@视频1")
	assert.Contains(t, string(plan.Audit), "unused_images")
	assert.Equal(t, "joint-1", plan.Trace.RequestID)
	assert.JSONEq(t, `{"total_tokens":123}`, string(plan.Trace.Usage))
}

func TestObjectSwapWithoutVerifiedIdentityDoesNotInventImageRole(t *testing.T) {
	stubMotionMedia(t)
	stubObjectSwapFrames(t, nil, nil, errors.New("frame rendering unavailable"))
	previousChat := InfluencerObjectSwapChat
	t.Cleanup(func() { InfluencerObjectSwapChat = previousChat })
	userPrompt := "只使用图片中的衣服，不替换人物。"
	InfluencerObjectSwapChat = func(_ context.Context, _ string, content []map[string]any) (InfluencerObjectSwapChatResult, error) {
		text := content[len(content)-1]["text"].(string)
		var intent map[string]json.RawMessage
		require.NoError(t, common.UnmarshalJsonStr(text[strings.Index(text, "\n")+1:], &intent))
		assert.Equal(t, "null", string(intent["verified_identity"]))
		var originalPrompt string
		require.NoError(t, common.Unmarshal(intent["user_prompt"], &originalPrompt))
		assert.Equal(t, userPrompt, originalPrompt)
		return InfluencerObjectSwapChatResult{Content: objectSwapReady, Trace: InfluencerObjectSwapPlanTrace{Outcome: "received"}}, nil
	}
	_, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
		VideoURL: "https://files.example/a.mp4", ImageURLs: []string{"https://files.example/a.png"}, UserPrompt: userPrompt,
	})
	require.NoError(t, err)
}

func TestObjectSwapPlanValidationProtectsMediaAccountingAndScope(t *testing.T) {
	tests := map[string]func(map[string]any){
		"unknown top field":              func(v map[string]any) { v["confidence"] = 0.5 },
		"missing field":                  func(v map[string]any) { delete(v, "preserve") },
		"null field":                     func(v map[string]any) { v["preserve"] = nil },
		"missing edit appearance":        func(v map[string]any) { delete(v["edits"].([]any)[0].(map[string]any), "appearance") },
		"unreadable null edit field":     func(v map[string]any) { v["edits"].([]any)[0].(map[string]any)["remove"] = nil },
		"out of range image":             func(v map[string]any) { v["edits"].([]any)[0].(map[string]any)["images"] = []int{2} },
		"image zero":                     func(v map[string]any) { v["edits"].([]any)[0].(map[string]any)["images"] = []int{0} },
		"fractional image":               func(v map[string]any) { v["edits"].([]any)[0].(map[string]any)["images"] = []float64{1.5} },
		"duplicate within edit":          func(v map[string]any) { v["edits"].([]any)[0].(map[string]any)["images"] = []int{1, 1} },
		"used and unused":                func(v map[string]any) { v["unused_images"] = []any{map[string]any{"image": 1, "reason": "冲突"}} },
		"unmentioned used image":         func(v map[string]any) { v["prompt"] = "编辑@视频1，将原片左侧容器替换。" },
		"wrong image mention":            func(v map[string]any) { v["prompt"] = "编辑@视频1，采用@图片2替换。" },
		"invented video":                 func(v map[string]any) { v["prompt"] = "编辑@视频1，采用@图片1和@视频2。" },
		"unresolved generic instruction": func(v map[string]any) { v["prompt"] = "自行决定替换目标" },
		"too long":                       func(v map[string]any) { v["prompt"] = "编辑@视频1 @图片1" + strings.Repeat("字", 6000) },
		"ready with issue":               func(v map[string]any) { v["issue"] = map[string]any{"code": "no_match", "message": "没有对应"} },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			var value map[string]any
			require.NoError(t, common.UnmarshalJsonStr(objectSwapReady, &value))
			mutate(value)
			raw, err := common.Marshal(value)
			require.NoError(t, err)
			_, err = validateInfluencerObjectSwapPlan(string(raw), 1)
			assert.Error(t, err)
		})
	}
	_, err := validateInfluencerObjectSwapPlan(objectSwapReady, 2)
	assert.Error(t, err, "all actually supplied images must be accounted for")
	_, err = validateInfluencerObjectSwapPlan("Here is the plan: "+objectSwapReady, 1)
	assert.Error(t, err, "arbitrary prose around JSON must not become the submitted video prompt")
	_, err = validateInfluencerObjectSwapPlan(objectSwapReady, 1)
	assert.NoError(t, err)
	var repeated map[string]any
	require.NoError(t, common.UnmarshalJsonStr(objectSwapReady, &repeated))
	repeated["edits"] = append(repeated["edits"].([]any), repeated["edits"].([]any)[0])
	raw, err := common.Marshal(repeated)
	require.NoError(t, err)
	_, err = validateInfluencerObjectSwapPlan(string(raw), 1)
	assert.NoError(t, err, "one reference may legitimately support multiple targets")
}

func TestPlanInfluencerObjectSwapNeverFallsBackOrRepairsAfterError(t *testing.T) {
	previousChat, previousFetch := InfluencerObjectSwapChat, influencerMotionFetchMedia
	t.Cleanup(func() { InfluencerObjectSwapChat, influencerMotionFetchMedia = previousChat, previousFetch })
	stubObjectSwapFrames(t, nil, nil, errors.New("frame rendering unavailable"))
	influencerMotionFetchMedia = func(_ context.Context, address string, _ int64) ([]byte, error) {
		if strings.HasSuffix(address, ".mp4") {
			return []byte("video"), nil
		}
		return []byte("\x89PNG\r\n\x1a\nimage"), nil
	}
	for name, response := range map[string]struct {
		content string
		err     error
		outcome string
	}{
		"provider result unknown":         {err: errors.New("unknown"), outcome: "unknown"},
		"bad model shape":                 {content: `{"prompt":"fallback"}`, outcome: "received"},
		"blocked":                         {content: `{"status":"blocked","issue":{"code":"no_match","message":"无法按用户明确要求形成替换"},"edits":[],"unused_images":[],"preserve":"","prompt":""}`, outcome: "received"},
		"ordinary ambiguity cannot block": {content: `{"status":"blocked","issue":{"code":"low_confidence","message":"请用户点选"},"edits":[],"unused_images":[],"preserve":"","prompt":""}`, outcome: "received"},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			InfluencerObjectSwapChat = func(context.Context, string, []map[string]any) (InfluencerObjectSwapChatResult, error) {
				calls++
				return InfluencerObjectSwapChatResult{Content: response.content, Trace: InfluencerObjectSwapPlanTrace{Outcome: response.outcome, RequestID: "trace-stays", Usage: json.RawMessage(`{"total_tokens":40}`)}}, response.err
			}
			plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{VideoURL: "https://files.example/a.mp4", ImageURLs: []string{"https://files.example/a.png"}})
			require.Error(t, err)
			assert.Empty(t, plan.Prompt)
			assert.Equal(t, 1, calls)
			assert.Equal(t, "trace-stays", plan.Trace.RequestID)
			assert.Equal(t, response.outcome, plan.Trace.Outcome)
			assert.JSONEq(t, `{"total_tokens":40}`, string(plan.Trace.Usage))
			if name == "blocked" {
				assert.Contains(t, string(plan.Audit), "no_match")
			}
		})
	}
}

func stubObjectSwapLines(t *testing.T, lines []*model.Channel) *[]int {
	t.Helper()
	previous := influencerMotionSelectChannel
	t.Cleanup(func() { influencerMotionSelectChannel = previous })
	attempts := make([]int, 0)
	influencerMotionSelectChannel = func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
		assert.Equal(t, InfluencerObjectSwapPlannerGroup, group)
		assert.Equal(t, ResolveInfluencerObjectSwapPlannerModel(), modelName)
		attempts = append(attempts, retry)
		return selectTestPlannerChannel(lines, retry, filters), nil
	}
	return &attempts
}

func objectSwapOpenAISSE(t *testing.T, text, responseID, usageJSON string) string {
	t.Helper()
	chunk1, err := common.Marshal(map[string]any{
		"id": responseID,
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
			"id":      responseID,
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

func TestObjectSwapPlannerUsesGeminiHydrogenDefaultGroup(t *testing.T) {
	assert.Equal(t, "gemini-4-hydrogen", InfluencerObjectSwapPlannerModel)
	assert.Equal(t, "inf-planner-multimodal", InfluencerObjectSwapPlannerGroup)
}

func TestPlanInfluencerObjectSwapUsesGeminiHydrogenDefaultLine(t *testing.T) {
	stubMotionMedia(t)
	stubObjectSwapFrames(t, nil, nil, errors.New("frame rendering unavailable"))
	var path string
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(raw, &body))
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-Id", "header-native-id")
		respRaw, err := common.Marshal(map[string]any{
			"candidates": []map[string]any{{
				"content":      map[string]any{"role": "model", "parts": []map[string]any{{"text": "```json\n" + objectSwapReady + "\n```"}}},
				"finishReason": "STOP",
			}},
			"usageMetadata": map[string]any{
				"promptTokenCount":     50,
				"candidatesTokenCount": 20,
				"totalTokenCount":      70,
				"promptTokensDetails": []map[string]any{
					{"modality": "TEXT", "tokenCount": 10},
					{"modality": "VIDEO", "tokenCount": 30},
					{"modality": "IMAGE", "tokenCount": 10},
				},
			},
		})
		require.NoError(t, err)
		_, _ = w.Write(respRaw)
	}))
	defer server.Close()
	stubObjectSwapLines(t, []*model.Channel{plannerLine(100, server.URL, "cheap-key")})

	plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
		VideoURL: "https://files.example/source.mp4", DurationSec: 6,
		ImageURLs: []string{"https://files.example/a.png"}, UserPrompt: "只替换左边的容器",
	})
	require.NoError(t, err)
	assert.Contains(t, plan.Prompt, "编辑@视频1")
	assert.Equal(t, "gemini-4-hydrogen", plan.Trace.Model)
	assert.Equal(t, "inf-planner-multimodal", plan.Trace.Group)
	assert.Equal(t, "/v1beta/models/gemini-4-hydrogen:generateContent", path)
	contents, _ := body["contents"].([]any)
	require.Len(t, contents, 1)
	parts, _ := contents[0].(map[string]any)["parts"].([]any)
	var hasVideoPart, hasPNGPart bool
	for _, p := range parts {
		part, _ := p.(map[string]any)
		inline, _ := part["inlineData"].(map[string]any)
		switch inline["mimeType"] {
		case "video/mp4":
			hasVideoPart = true
		case "image/png":
			hasPNGPart = true
		}
	}
	assert.True(t, hasVideoPart)
	assert.True(t, hasPNGPart)
}

func TestPlanInfluencerObjectSwapUsesAstraOpenAILine(t *testing.T) {
	t.Setenv(influencerObjectSwapPlannerModelEnv, "gpt-6.3-astra")
	stubMotionMedia(t)
	stubObjectSwapFrames(t, nil, nil, errors.New("frame rendering unavailable"))
	var path, authorization, accept string
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, authorization, accept = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Accept")
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(raw, &body))
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		w.Header().Set("X-Request-Id", "header-id")
		_, _ = io.WriteString(w, objectSwapOpenAISSE(
			t,
			"```json\n"+objectSwapReady+"\n```",
			"chatcmpl-swap-id",
			`{"prompt_tokens":50,"completion_tokens":20,"total_tokens":70}`,
		))
	}))
	defer server.Close()
	stubObjectSwapLines(t, []*model.Channel{plannerLine(100, server.URL, "cheap-key")})

	plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
		VideoURL: "https://files.example/source.mp4", DurationSec: 6,
		ImageURLs: []string{"https://files.example/a.png"}, UserPrompt: "只替换左边的容器",
	})
	require.NoError(t, err)
	assert.Contains(t, plan.Prompt, "编辑@视频1")
	assert.JSONEq(t, objectSwapReady, string(plan.Audit), "the stored audit is the stripped JSON")
	assert.Equal(t, "gpt-6.3-astra", plan.Trace.Model)
	assert.Equal(t, InfluencerObjectSwapPlannerGroup, plan.Trace.Group)
	assert.Equal(t, 100, plan.Trace.ChannelID)
	assert.Equal(t, "header-id", plan.Trace.RequestID)
	assert.Equal(t, "stop", plan.Trace.FinishReason)
	assert.Equal(t, "received", plan.Trace.Outcome)
	assert.Equal(t, influencerObjectSwapTransportVideo, plan.Trace.Transport)
	assert.JSONEq(t, `{"prompt_tokens":50,"completion_tokens":20,"total_tokens":70}`, string(plan.Trace.Usage))

	assert.Equal(t, "/v1/chat/completions", path)
	assert.Equal(t, "Bearer cheap-key", authorization)
	assert.Equal(t, "text/event-stream, application/json", accept)
	assert.Equal(t, "gpt-6.3-astra", body["model"])
	assert.Equal(t, true, body["stream"])
	assert.Equal(t, "low", body["reasoning_effort"])
	assert.EqualValues(t, influencerMotionPlannerMaxOutputTokens, body["max_completion_tokens"])

	messages, _ := body["messages"].([]any)
	require.Len(t, messages, 2)
	devMsg, _ := messages[0].(map[string]any)
	assert.Equal(t, "developer", devMsg["role"])
	assert.Equal(t, influencerObjectSwapSystem, devMsg["content"])

	userMsg, _ := messages[1].(map[string]any)
	userContent, _ := userMsg["content"].([]any)
	var hasVideoFile, hasPNGImage bool
	for _, block := range userContent {
		part, _ := block.(map[string]any)
		switch part["type"] {
		case "file":
			fileObj, _ := part["file"].(map[string]any)
			if fileObj["filename"] == "reference.mp4" && strings.HasPrefix(fileObj["file_data"].(string), "data:video/mp4;base64,") {
				hasVideoFile = true
			}
		case "image_url":
			imgObj, _ := part["image_url"].(map[string]any)
			if strings.HasPrefix(imgObj["url"].(string), "data:image/png;base64,") {
				hasPNGImage = true
			}
		}
	}
	assert.True(t, hasVideoFile)
	assert.True(t, hasPNGImage)
}

func TestInfluencerObjectSwapChatHandsOffUnusableReply(t *testing.T) {
	t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
	var hits []string
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, "cheapest")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, objectSwapOpenAISSE(t, "您的额度已用完", "first-line", ""))
	}))
	defer first.Close()
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, "next")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, objectSwapOpenAISSE(t, objectSwapReady, "chatcmpl-swap-2", ""))
	}))
	defer second.Close()
	stubObjectSwapLines(t, []*model.Channel{plannerLine(100, first.URL, "k1"), plannerLine(90, second.URL, "k2")})

	result, err := influencerObjectSwapChatViaChannel(context.Background(), "object swap rules", []map[string]any{{"type": "text", "text": "joint media"}})
	require.NoError(t, err)
	assert.Equal(t, objectSwapReady, result.Content)
	assert.Equal(t, []string{"cheapest", "next"}, hits, "a 200 reply without a JSON object never becomes the plan")
	assert.Equal(t, 90, result.Trace.ChannelID)
	assert.Equal(t, "chatcmpl-swap-2", result.Trace.RequestID)
	assert.Equal(t, "received", result.Trace.Outcome)
}

func TestInfluencerObjectSwapChatHandsOffGatewayRejection(t *testing.T) {
	for name, status := range map[string]int{"rate limited": http.StatusTooManyRequests, "unavailable": http.StatusServiceUnavailable} {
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
				_, _ = io.WriteString(w, objectSwapOpenAISSE(t, objectSwapReady, "chatcmpl-swap-2", ""))
			}))
			defer second.Close()
			stubObjectSwapLines(t, []*model.Channel{plannerLine(100, first.URL, "k1"), plannerLine(90, second.URL, "k2")})

			result, err := influencerObjectSwapChatViaChannel(context.Background(), "object swap rules", []map[string]any{{"type": "text", "text": "joint media"}})
			require.NoError(t, err)
			assert.Equal(t, objectSwapReady, result.Content)
			assert.Equal(t, []string{"first", "second"}, hits, "a gateway rejection reaches the next candidate line")
		})
	}
}

func TestInfluencerObjectSwapChatTransportErrorStops(t *testing.T) {
	var hits atomic.Int32
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = conn.Close()
		}
	}))
	defer first.Close()
	var reached atomic.Bool
	second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached.Store(true)
	}))
	defer second.Close()
	stubObjectSwapLines(t, []*model.Channel{plannerLine(100, first.URL, "k1"), plannerLine(90, second.URL, "k2")})

	result, err := influencerObjectSwapChatViaChannel(context.Background(), "object swap rules", []map[string]any{{"type": "text", "text": "joint media"}})
	require.Error(t, err)
	assert.Equal(t, int32(1), hits.Load())
	assert.False(t, reached.Load(), "a transport failure is an unknown outcome, not an unsent rejection")
	assert.Equal(t, "unknown", result.Trace.Outcome)
	assert.Empty(t, result.Content)
}

func TestInfluencerObjectSwapChatTraceFallsBackToHeaderOrBodyID(t *testing.T) {
	t.Run("header X-Request-Id when body id is empty", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("X-Request-Id", "header-fallback-id")
			_, _ = io.WriteString(w, objectSwapOpenAISSE(t, objectSwapReady, "", ""))
		}))
		defer server.Close()
		stubObjectSwapLines(t, []*model.Channel{plannerLine(100, server.URL, "k1")})

		result, err := influencerObjectSwapChatViaChannel(context.Background(), "object swap rules", []map[string]any{{"type": "text", "text": "joint media"}})
		require.NoError(t, err)
		assert.Equal(t, "header-fallback-id", result.Trace.RequestID)
	})

	t.Run("body id when header is absent", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			raw, err := common.Marshal(map[string]any{
				"id": "body-fallback-id",
				"choices": []any{map[string]any{
					"finish_reason": "stop",
					"message":       map[string]any{"content": objectSwapReady},
				}},
			})
			require.NoError(t, err)
			_, _ = w.Write(raw)
		}))
		defer server.Close()
		stubObjectSwapLines(t, []*model.Channel{plannerLine(100, server.URL, "k1")})

		result, err := influencerObjectSwapChatViaChannel(context.Background(), "object swap rules", []map[string]any{{"type": "text", "text": "joint media"}})
		require.NoError(t, err)
		assert.Equal(t, "body-fallback-id", result.Trace.RequestID)
	})
}

func TestPlanInfluencerObjectSwapRejectsProseReply(t *testing.T) {
	t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
	stubMotionMedia(t)
	stubObjectSwapFrames(t, nil, nil, errors.New("frame rendering unavailable"))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, objectSwapOpenAISSE(t, "Here is the plan: "+objectSwapReady, "prose-id", ""))
	}))
	defer server.Close()
	stubObjectSwapLines(t, []*model.Channel{plannerLine(100, server.URL, "k1")})

	plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
		VideoURL: "https://files.example/source.mp4", DurationSec: 6,
		ImageURLs: []string{"https://files.example/a.png"}, UserPrompt: "只替换左边的容器",
	})
	require.Error(t, err)
	assert.Empty(t, plan.Prompt)
	assert.Empty(t, plan.Audit)
	assert.Equal(t, "received", plan.Trace.Outcome)
}

func TestPlanInfluencerObjectSwapSingleGroupFailClosedAndEnvPrecedence(t *testing.T) {
	t.Run("mode env overrides shared planner env", func(t *testing.T) {
		t.Setenv(influencerPlannerGroupEnv, "shared-g1")
		t.Setenv(influencerObjectSwapPlannerGroupEnv, "swap-g1")
		group, err := influencerObjectSwapPlannerGroup()
		require.NoError(t, err)
		assert.Equal(t, "swap-g1", group)
	})

	t.Run("fails over inside single configured group and records actual group", func(t *testing.T) {
		stubMotionMedia(t)
		stubObjectSwapFrames(t, [][]byte{[]byte("frame-1")}, []float64{1.0}, nil)
		t.Setenv(influencerPlannerGroupEnv, "swap-low-only")
		t.Setenv(influencerObjectSwapPlannerGroupEnv, "")
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")

		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, objectSwapOpenAISSE(t, objectSwapReady, "swap-backup-id", ""))
		}))
		defer backup.Close()

		var queriedGroups []string
		previous := influencerMotionSelectChannel
		t.Cleanup(func() { influencerMotionSelectChannel = previous })
		lines := []*model.Channel{plannerLine(100, primary.URL, "k1"), plannerLine(90, backup.URL, "k2")}
		influencerMotionSelectChannel = func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
			assert.Equal(t, ResolveInfluencerObjectSwapPlannerModel(), modelName)
			queriedGroups = append(queriedGroups, group)
			return selectTestPlannerChannel(lines, retry, filters), nil
		}

		plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
			VideoURL: "https://files.example/source.mp4", DurationSec: 6,
			ImageURLs: []string{"https://files.example/a.png"}, UserPrompt: "只替换左边的容器",
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"swap-low-only", "swap-low-only"}, queriedGroups)
		assert.Equal(t, "swap-low-only", plan.Trace.Group)
		assert.Equal(t, 90, plan.Trace.ChannelID)
		assert.Equal(t, "swap-backup-id", plan.Trace.RequestID)
		assert.Equal(t, influencerObjectSwapTransportFrames, plan.Trace.Transport)
	})

	t.Run("fails closed with Outcome not_sent when multi-group env is configured", func(t *testing.T) {
		stubMotionMedia(t)
		stubObjectSwapFrames(t, [][]byte{[]byte("frame-1")}, []float64{1.0}, nil)
		t.Setenv(influencerObjectSwapPlannerGroupEnv, "swap-primary, default")
		t.Setenv(influencerPlannerGroupEnv, "swap-shared")

		var fetchCalls, frameCalls, selectorCalls int
		prevFetch := influencerMotionFetchMedia
		prevFrames := influencerObjectSwapFrameExtractor
		prevSelect := influencerMotionSelectChannel
		t.Cleanup(func() {
			influencerMotionFetchMedia = prevFetch
			influencerObjectSwapFrameExtractor = prevFrames
			influencerMotionSelectChannel = prevSelect
		})
		influencerMotionFetchMedia = func(context.Context, string, int64) ([]byte, error) {
			fetchCalls++
			return nil, nil
		}
		influencerObjectSwapFrameExtractor = func(context.Context, []byte, int) ([][]byte, []float64, error) {
			frameCalls++
			return nil, nil, nil
		}
		influencerMotionSelectChannel = func(string, string, int, []appdto.ChannelFilter) (*model.Channel, error) {
			selectorCalls++
			return nil, nil
		}

		plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
			VideoURL: "https://files.example/source.mp4", DurationSec: 6,
			ImageURLs: []string{"https://files.example/a.png"}, UserPrompt: "只替换左边的容器",
		})
		require.Error(t, err)
		assert.Empty(t, plan.Prompt)
		assert.Equal(t, "not_sent", plan.Trace.Outcome)
		assert.Zero(t, fetchCalls)
		assert.Zero(t, frameCalls)
		assert.Zero(t, selectorCalls)
	})

	t.Run("fails closed when single low-cost group is exhausted without falling back to default", func(t *testing.T) {
		stubMotionMedia(t)
		stubObjectSwapFrames(t, [][]byte{[]byte("frame-1")}, []float64{1.0}, nil)
		t.Setenv(influencerObjectSwapPlannerGroupEnv, "swap-low-only")

		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer primary.Close()

		var queriedGroups []string
		previous := influencerMotionSelectChannel
		t.Cleanup(func() { influencerMotionSelectChannel = previous })
		lines := []*model.Channel{plannerLine(100, primary.URL, "k1")}
		influencerMotionSelectChannel = func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
			queriedGroups = append(queriedGroups, group)
			return selectTestPlannerChannel(lines, retry, filters), nil
		}

		plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
			VideoURL: "https://files.example/source.mp4", DurationSec: 6,
			ImageURLs: []string{"https://files.example/a.png"}, UserPrompt: "只替换左边的容器",
		})
		require.Error(t, err)
		assert.Empty(t, plan.Prompt)
		assert.Equal(t, []string{"swap-low-only", "swap-low-only"}, queriedGroups)
		assert.NotContains(t, queriedGroups, "default")
		assert.Equal(t, "rejected", plan.Trace.Outcome)
	})
}

func TestObjectSwapInvalidMediaNeverStartsUnderstanding(t *testing.T) {
	previousChat, previousFetch := InfluencerObjectSwapChat, influencerMotionFetchMedia
	t.Cleanup(func() { InfluencerObjectSwapChat, influencerMotionFetchMedia = previousChat, previousFetch })
	var modelCalls int
	InfluencerObjectSwapChat = func(context.Context, string, []map[string]any) (InfluencerObjectSwapChatResult, error) {
		modelCalls++
		return InfluencerObjectSwapChatResult{}, nil
	}
	influencerMotionFetchMedia = func(context.Context, string, int64) ([]byte, error) { return nil, errors.New("media unavailable") }
	for _, input := range []InfluencerObjectSwapPlanInput{
		{VideoURL: "http://files.example/a.mp4", ImageURLs: []string{"https://files.example/a.png"}},
		{VideoURL: "https://files.example/a.mp4", ImageURLs: []string{"http://files.example/a.png"}},
		{VideoURL: "https://files.example/a.mp4"},
		{VideoURL: "https://files.example/a.mp4", ImageURLs: []string{"https://files.example/a.png"}},
	} {
		plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), input)
		require.Error(t, err)
		assert.Empty(t, plan.Prompt)
		assert.Equal(t, "not_sent", plan.Trace.Outcome)
	}
	assert.Zero(t, modelCalls)
}

// stubObjectSwapFrames keeps the understanding call tool-free and lets a test
// choose the media transport it wants to exercise.
func stubObjectSwapFrames(t *testing.T, frames [][]byte, times []float64, err error) {
	t.Helper()
	previous := influencerObjectSwapFrameExtractor
	t.Cleanup(func() { influencerObjectSwapFrameExtractor = previous })
	influencerObjectSwapFrameExtractor = func(context.Context, []byte, int) ([][]byte, []float64, error) {
		return frames, times, err
	}
}

func objectSwapUsage(modalities ...string) json.RawMessage {
	details := make([]map[string]any, 0, len(modalities))
	for _, modality := range modalities {
		details = append(details, map[string]any{"modality": modality, "tokenCount": 258})
	}
	raw, err := common.Marshal(map[string]any{"promptTokensDetails": details})
	if err != nil {
		panic(err)
	}
	return raw
}

// TestObjectSwapUnderstandingRequiresTheMediaItSent locks the guard that task
// 907 needed: an 11-second 8.5 MiB clip reached the planner as a request with no
// VIDEO tokens, the reply still passed as "ready", and its invented "dark stage
// with purple lighting" was submitted as the edit instruction.
func TestObjectSwapUnderstandingRequiresTheMediaItSent(t *testing.T) {
	tests := map[string]struct {
		frames    [][]byte
		times     []float64
		frameErr  error
		usage     json.RawMessage
		wantErr   bool
		wantMedia bool
		transport string
	}{
		"frames need image tokens": {
			frames: [][]byte{[]byte("frame")}, times: []float64{1.5},
			usage: objectSwapUsage("TEXT", "IMAGE"), wantMedia: true, transport: influencerObjectSwapTransportFrames,
		},
		"frames without image tokens fail": {
			frames: [][]byte{[]byte("frame")}, times: []float64{1.5},
			usage: objectSwapUsage("TEXT"), wantErr: true, wantMedia: true, transport: influencerObjectSwapTransportFrames,
		},
		"video transport needs video tokens": {
			frameErr: errors.New("frame rendering unavailable"),
			usage:    objectSwapUsage("TEXT", "VIDEO", "IMAGE"), wantMedia: true, transport: influencerObjectSwapTransportVideo,
		},
		"video transport without video tokens fails": {
			frameErr: errors.New("frame rendering unavailable"),
			usage:    objectSwapUsage("TEXT", "IMAGE"), wantErr: true, wantMedia: true, transport: influencerObjectSwapTransportVideo,
		},
		"unreported modalities stay unknown": {
			frameErr: errors.New("frame rendering unavailable"),
			usage:    json.RawMessage(`{"total_tokens":40}`), transport: influencerObjectSwapTransportVideo,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			stubMotionMedia(t)
			stubObjectSwapFrames(t, test.frames, test.times, test.frameErr)
			previousChat := InfluencerObjectSwapChat
			t.Cleanup(func() { InfluencerObjectSwapChat = previousChat })
			InfluencerObjectSwapChat = func(context.Context, string, []map[string]any) (InfluencerObjectSwapChatResult, error) {
				return InfluencerObjectSwapChatResult{
					Content: objectSwapReady,
					Trace:   InfluencerObjectSwapPlanTrace{Outcome: "received", RequestID: "guarded", Usage: test.usage},
				}, nil
			}
			plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
				VideoURL: "https://files.example/source.mp4", DurationSec: 11,
				ImageURLs: []string{"https://files.example/a.png"},
			})
			assert.Equal(t, test.transport, plan.Trace.Transport)
			if test.wantMedia {
				assert.NotEmpty(t, plan.Trace.Media)
			} else {
				assert.Empty(t, plan.Trace.Media, "an unreported breakdown stays unknown")
			}
			if test.wantErr {
				require.ErrorIs(t, err, ErrInfluencerObjectSwapUnobserved)
				assert.Empty(t, plan.Prompt)
				assert.Empty(t, plan.Audit)
				return
			}
			require.NoError(t, err)
			assert.NotEmpty(t, plan.Prompt)
		})
	}
}

func TestInfluencerObjectSwapChatFailsClosedWithoutNativeDetails(t *testing.T) {
	stubMotionMedia(t)
	stubObjectSwapFrames(t, nil, nil, errors.New("frame rendering unavailable"))
	var hits []string
	missingDetails := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits = append(hits, "missing")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":`+jsonStringLiteral(t, objectSwapReady)+`}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":47,"candidatesTokenCount":20,"totalTokenCount":67}}`)
	}))
	defer missingDetails.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits = append(hits, "good")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":`+jsonStringLiteral(t, objectSwapReady)+`}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":20,"totalTokenCount":140,"promptTokensDetails":[{"modality":"TEXT","tokenCount":20},{"modality":"VIDEO","tokenCount":100}]}}`)
	}))
	defer good.Close()
	stubObjectSwapLines(t, []*model.Channel{plannerLine(100, missingDetails.URL, "k1"), plannerLine(90, good.URL, "k2")})

	plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
		VideoURL: "https://files.example/source.mp4", DurationSec: 6,
		ImageURLs: []string{"https://files.example/a.png"}, UserPrompt: "只替换左边的容器",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"missing", "good"}, hits)
	assert.Contains(t, plan.Prompt, "编辑@视频1")

	stubObjectSwapLines(t, []*model.Channel{plannerLine(100, missingDetails.URL, "k1")})
	_, err = PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
		VideoURL: "https://files.example/source.mp4", DurationSec: 6,
		ImageURLs: []string{"https://files.example/a.png"}, UserPrompt: "只替换左边的容器",
	})
	require.ErrorIs(t, err, ErrInfluencerObjectSwapUnobserved)

	// Compute exact floor using the actual request content produced by PlanInfluencerObjectSwapPrompt.
	measureObjectSwapFloor := func(in InfluencerObjectSwapPlanInput, frames [][]byte, times []float64, frameErr error, modality string) int {
		stubObjectSwapFrames(t, frames, times, frameErr)
		mediaBlocks, _ := influencerObjectSwapMediaBlocks(context.Background(), []byte("video"), in.DurationSec)
		content := append([]map[string]any{}, mediaBlocks...)
		for i := range in.ImageURLs {
			label, err := common.Marshal(map[string]any{"image": i + 1, "label": ""})
			require.NoError(t, err)
			content = append(content,
				map[string]any{"type": "text", "text": fmt.Sprintf("@图片%d；附加标签仅供参考、不预设用途：%s", i+1, label)},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:image/png;base64,AAAA"}},
			)
		}
		intent, err := common.Marshal(map[string]any{"user_prompt": in.UserPrompt, "verified_identity": nil})
		require.NoError(t, err)
		content = append(content, map[string]any{"type": "text", "text": "用户原始要求与可选已核实身份如下。user_prompt 在对象替换范围内优先；verified_identity 的 image 明确标识身份资料所属图片，只核实来源，不赋予本次身份替换用途，也不覆盖用户明确要求。仅在该图片实际用于身份替换时补充，局部引用不扩大到身份替换：\n" + string(intent)})
		return influencerPlannerMinimumPromptTokensForModality(influencerObjectSwapSystem, content, modality)
	}

	// Multi-frame mode with 1 reference image (4 sampled frames + 1 ref = 1*1120 + 4*220):
	// exact floor passes (collapsed & omitted); floor-1 and ref-only fail closed.
	frames := [][]byte{[]byte("f1"), []byte("f2"), []byte("f3"), []byte("f4")}
	times := []float64{0.5, 2.0, 3.5, 5.0}
	oneRefIn := InfluencerObjectSwapPlanInput{
		VideoURL: "https://files.example/source.mp4", DurationSec: 6,
		ImageURLs: []string{"https://files.example/a.png"}, UserPrompt: "只替换左边的容器",
	}
	oneRefFloor := measureObjectSwapFloor(oneRefIn, frames, times, nil, "IMAGE")

	for _, okUsage := range []string{
		fmt.Sprintf(`{"promptTokenCount":%d,"candidatesTokenCount":20,"promptTokensDetails":[{"modality":"TEXT","tokenCount":%d}]}`, oneRefFloor, oneRefFloor),
		fmt.Sprintf(`{"promptTokenCount":%d,"candidatesTokenCount":20}`, oneRefFloor),
	} {
		usagePayload := okUsage
		okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":`+jsonStringLiteral(t, objectSwapReady)+`}]},"finishReason":"STOP"}],"usageMetadata":`+usagePayload+`}`)
		}))
		stubObjectSwapLines(t, []*model.Channel{plannerLine(100, okSrv.URL, "k1")})
		plan, err = PlanInfluencerObjectSwapPrompt(context.Background(), oneRefIn)
		okSrv.Close()
		require.NoError(t, err, "usage=%s", usagePayload)
		assert.Contains(t, plan.Prompt, "编辑@视频1")
	}

	for _, badUsage := range []string{
		fmt.Sprintf(`{"promptTokenCount":%d,"candidatesTokenCount":20,"promptTokensDetails":[{"modality":"TEXT","tokenCount":%d}]}`, oneRefFloor-1, oneRefFloor-1),
		fmt.Sprintf(`{"promptTokenCount":%d,"candidatesTokenCount":20}`, oneRefFloor-1),
		fmt.Sprintf(`{"promptTokenCount":%d,"candidatesTokenCount":20,"promptTokensDetails":[{"modality":"TEXT","tokenCount":%d}]}`, oneRefFloor-4*influencerPlannerMinTokensPerImage, oneRefFloor-4*influencerPlannerMinTokensPerImage),
		`{"promptTokenCount":9000,"candidatesTokenCount":20,"promptTokensDetails":[{"modality":"TEXT","tokenCount":8900},{"modality":"AUDIO","tokenCount":100}]}`,
		`{"promptTokenCount":5000,"candidatesTokenCount":20,"promptTokensDetails":[{"modality":"TEXT","tokenCount":5000},{"modality":"IMAGE","tokenCount":0}]}`,
		`{"promptTokenCount":5000,"candidatesTokenCount":20,"promptTokensDetails":[{"modality":"TEXT","tokenCount":1000}]}`,
	} {
		usagePayload := badUsage
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":`+jsonStringLiteral(t, objectSwapReady)+`}]},"finishReason":"STOP"}],"usageMetadata":`+usagePayload+`}`)
		}))
		stubObjectSwapLines(t, []*model.Channel{plannerLine(100, badSrv.URL, "k1")})
		_, err = PlanInfluencerObjectSwapPrompt(context.Background(), oneRefIn)
		badSrv.Close()
		require.ErrorIs(t, err, ErrInfluencerObjectSwapUnobserved, "usage=%s", usagePayload)
	}

	// Multi-frame mode with 2 full-res reference images: dropping all 4 frames while
	// keeping both reference images still falls 4*220=880 tokens short of the floor.
	twoRefIn := InfluencerObjectSwapPlanInput{
		VideoURL: "https://files.example/source.mp4", DurationSec: 6,
		ImageURLs: []string{"https://files.example/a.png", "https://files.example/b.png"}, UserPrompt: "只替换左边的容器",
	}
	twoRefFloor := measureObjectSwapFloor(twoRefIn, frames, times, nil, "IMAGE")
	assert.GreaterOrEqual(t, twoRefFloor-oneRefFloor, influencerPlannerOtherImageTokens)
	twoRefOnly := twoRefFloor - 4*influencerPlannerMinTokensPerImage
	twoRefDropped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[{"text":`+jsonStringLiteral(t, objectSwapReady)+`}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":%d,"candidatesTokenCount":20,"promptTokensDetails":[{"modality":"TEXT","tokenCount":%d}]}}`, twoRefOnly, twoRefOnly))
	}))
	stubObjectSwapLines(t, []*model.Channel{plannerLine(100, twoRefDropped.URL, "k1")})
	_, err = PlanInfluencerObjectSwapPrompt(context.Background(), twoRefIn)
	twoRefDropped.Close()
	require.ErrorIs(t, err, ErrInfluencerObjectSwapUnobserved)

	// Video transport fallback: exact floor passes (collapsed & omitted); floor-1 fails closed.
	frameErr := errors.New("frame rendering unavailable")
	videoFloor := measureObjectSwapFloor(oneRefIn, nil, nil, frameErr, "VIDEO")
	for _, okUsage := range []string{
		fmt.Sprintf(`{"promptTokenCount":%d,"candidatesTokenCount":20,"promptTokensDetails":[{"modality":"TEXT","tokenCount":%d}]}`, videoFloor, videoFloor),
		fmt.Sprintf(`{"promptTokenCount":%d,"candidatesTokenCount":20}`, videoFloor),
	} {
		usagePayload := okUsage
		okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":`+jsonStringLiteral(t, objectSwapReady)+`}]},"finishReason":"STOP"}],"usageMetadata":`+usagePayload+`}`)
		}))
		stubObjectSwapLines(t, []*model.Channel{plannerLine(100, okSrv.URL, "k1")})
		plan, err = PlanInfluencerObjectSwapPrompt(context.Background(), oneRefIn)
		okSrv.Close()
		require.NoError(t, err, "usage=%s", usagePayload)
		assert.Contains(t, plan.Prompt, "编辑@视频1")
	}

	videoBelowFloor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[{"text":`+jsonStringLiteral(t, objectSwapReady)+`}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":%d,"candidatesTokenCount":20}}`, videoFloor-1))
	}))
	defer videoBelowFloor.Close()
	stubObjectSwapLines(t, []*model.Channel{plannerLine(100, videoBelowFloor.URL, "k1")})
	_, err = PlanInfluencerObjectSwapPrompt(context.Background(), oneRefIn)
	require.ErrorIs(t, err, ErrInfluencerObjectSwapUnobserved)
}

func TestObjectSwapSendsSampledFramesWithTimestamps(t *testing.T) {
	stubMotionMedia(t)
	frames := [][]byte{[]byte("first-frame"), []byte("second-frame"), []byte("third-frame")}
	stubObjectSwapFrames(t, frames, []float64{1.25, 3.75, 6.25}, nil)
	var captured []map[string]any
	previousChat := InfluencerObjectSwapChat
	t.Cleanup(func() { InfluencerObjectSwapChat = previousChat })
	InfluencerObjectSwapChat = func(_ context.Context, _ string, content []map[string]any) (InfluencerObjectSwapChatResult, error) {
		captured = content
		return InfluencerObjectSwapChatResult{
			Content: objectSwapReady,
			Trace:   InfluencerObjectSwapPlanTrace{Outcome: "received", Usage: objectSwapUsage("TEXT", "IMAGE")},
		}, nil
	}
	plan, err := PlanInfluencerObjectSwapPrompt(context.Background(), InfluencerObjectSwapPlanInput{
		VideoURL: "https://files.example/source.mp4", DurationSec: 8,
		ImageURLs: []string{"https://files.example/a.png"},
	})
	require.NoError(t, err)
	assert.Equal(t, influencerObjectSwapTransportFrames, plan.Trace.Transport)
	for _, block := range captured {
		assert.NotEqual(t, "file", block["type"], "the sampled-frame transport must not inline the whole clip")
	}
	assert.Contains(t, captured[0]["text"], "抽样的 3 帧")
	for index, frame := range frames {
		label := captured[1+index*2]
		image := captured[2+index*2]
		assert.Equal(t, "text", label["type"])
		assert.Contains(t, label["text"], fmt.Sprintf("第%d帧", index+1))
		assert.Equal(t, "image_url", image["type"])
		assert.Equal(t,
			"data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(frame),
			image["image_url"].(map[string]any)["url"])
	}
}

func TestObjectSwapSampleCountStaysBounded(t *testing.T) {
	assert.Equal(t, InfluencerObjectSwapFrameMinCount, influencerObjectSwapSampleCount(2))
	assert.Equal(t, 5, influencerObjectSwapSampleCount(5))
	assert.Equal(t, InfluencerObjectSwapFrameMaxCount, influencerObjectSwapSampleCount(30))
}

// The system rule keeps the edit instruction from asserting scene attributes it
// never observed, so a bad observation can no longer rewrite the environment.
func TestObjectSwapPromptKeepsPreserveGeneric(t *testing.T) {
	assert.Contains(t, influencerObjectSwapSystem, "抽样")
	assert.Contains(t, influencerObjectSwapSystem, "只能依据实际看到的画面")
	assert.Contains(t, influencerObjectSwapSystem, "场景属性不复述")
	assert.Contains(t, influencerObjectSwapSystem, "替换范围之外的一切保持与原片一致")
	assert.Contains(t, influencerObjectSwapSystem, "不得出现未经观察确认的场景属性词")
	assert.NotContains(t, influencerObjectSwapSystem, "保留@视频1的")
}
