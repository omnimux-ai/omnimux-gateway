package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	appdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInfluencerPlannerTransportGeminiNativeConfigAndTruncation(t *testing.T) {
	nativeDispatch := func(lines []*model.Channel) (influencerPlannerExchange, error) {
		return influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:           "gemini-4-argon",
			Groups:          []string{"gemini-4-argon-multimodal"},
			MaxRoutes:       influencerMotionPlannerMaxRoutes,
			Protocol:        influencerPlannerProtocolGeminiNative,
			System:          "system",
			Content:         plannerContent(),
			MaxOutputTokens: influencerMotionPlannerMaxOutputTokens,
			SelectChannel: func(_, _ string, retry int, _ []appdto.ChannelFilter) (*model.Channel, error) {
				if retry >= len(lines) {
					return nil, nil
				}
				return lines[retry], nil
			},
			LogPrefix: "influencer planner",
		})
	}

	t.Run("applies ModelMapping and HeaderOverride", func(t *testing.T) {
		var gotPath, gotHeader, gotHost, gotAuth, gotIgnored string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotHeader = r.Header.Get("X-Upstream-Token")
			gotHost = r.Host
			gotAuth = r.Header.Get("Authorization")
			gotIgnored = r.Header.Get("X-Client-Only")
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer server.Close()

		line := plannerLine(100, server.URL, "secret-key")
		mapping := `{"gemini-4-argon":"gemini-4-argon-mapped"}`
		overrides := `{"X-Upstream-Token":"tok-{api_key}","X-Client-Only":"{client_header:Authorization}","Host":"custom.planner.local","regex:.*":"ignored"}`
		line.ModelMapping = &mapping
		line.HeaderOverride = &overrides

		ex, err := nativeDispatch([]*model.Channel{line})
		require.NoError(t, err)
		assert.Equal(t, "planned answer", ex.Text)
		assert.Equal(t, "/v1beta/models/gemini-4-argon-mapped:generateContent", gotPath)
		assert.Equal(t, "tok-secret-key", gotHeader)
		assert.Equal(t, "custom.planner.local", gotHost)
		assert.Equal(t, "Bearer secret-key", gotAuth)
		assert.Empty(t, gotIgnored)
	})

	t.Run("sanitizes query secrets from Gemini Native error strings", func(t *testing.T) {
		closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		closedURL := closed.URL
		closed.Close()

		_, err := nativeDispatch([]*model.Channel{plannerLine(100, closedURL+"?token=topsecret&key=privatekey", "k1")})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "topsecret")
		assert.NotContains(t, err.Error(), "privatekey")
		assert.NotContains(t, err.Error(), "http://")
		assert.NotContains(t, err.Error(), "generateContent")
	})

	t.Run("rejects oversized native reply instead of silently truncating", func(t *testing.T) {
		var headerCalled bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			headerCalled = true
			w.Header().Set("Content-Type", "application/json")
			// Exceed influencerMotionMaxReplyBytes (2 MiB).
			oversized := make([]byte, influencerMotionMaxReplyBytes+128)
			for i := range oversized {
				oversized[i] = 'a'
			}
			_, _ = w.Write(oversized)
		}))
		defer server.Close()

		_, err := nativeDispatch([]*model.Channel{plannerLine(100, server.URL, "secret-key")})
		require.Error(t, err)
		assert.True(t, headerCalled)
		assert.Contains(t, err.Error(), "exceeded size limit")
	})
}

func TestPlanInfluencerMotionRecordsTransportTraces(t *testing.T) {
	setupMotionTestStubs := func(t *testing.T) {
		t.Helper()
		prevFetch := influencerMotionFetchMedia
		prevPrepare := influencerMotionPrepareVideo
		prevSelect := influencerMotionSelectChannel
		t.Cleanup(func() {
			influencerMotionFetchMedia = prevFetch
			influencerMotionPrepareVideo = prevPrepare
			influencerMotionSelectChannel = prevSelect
		})
		influencerMotionFetchMedia = func(_ context.Context, url string, _ int64) ([]byte, error) {
			if url == "https://files.example/v.mp4" {
				return []byte("compact-video"), nil
			}
			return []byte("\x89PNG\r\n\x1a\nimg"), nil
		}
		influencerMotionPrepareVideo = func(_ context.Context, video []byte) ([]byte, error) {
			return video, nil
		}
	}

	t.Run("depth plan captures received trace and observed modalities", func(t *testing.T) {
		setupMotionTestStubs(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("X-Request-Id", "req-depth-1")
			rawPrompt, _ := common.Marshal(plannedDepthPrompt)
			_, _ = io.WriteString(w, plannerOpenAIWithUsage(
				t,
				`{"final_prompt":`+string(rawPrompt)+`}`,
				`{"prompt_tokens":1200,"completion_tokens":50,"total_tokens":1250,"promptTokensDetails":[{"modality":"TEXT","tokenCount":200},{"modality":"VIDEO","tokenCount":900},{"modality":"IMAGE","tokenCount":100}]}`,
			))
		}))
		defer server.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, server.URL, "k1")})

		plan, err := PlanInfluencerMotionDepthPrompt(context.Background(), InfluencerMotionPlanInput{
			VideoURL:    "https://files.example/v.mp4",
			DurationSec: 5,
			ImageURLs:   []string{"https://files.example/char.png"},
		})
		require.NoError(t, err)
		require.Len(t, plan.Traces, 1)
		assert.Equal(t, InfluencerMotionPlannerModel, plan.Traces[0].Model)
		assert.Equal(t, InfluencerMotionPlannerGroup, plan.Traces[0].Group)
		assert.Equal(t, string(influencerPlannerProtocolOpenAIChat), plan.Traces[0].Transport)
		assert.Equal(t, 100, plan.Traces[0].ChannelID)
		assert.Equal(t, "received", plan.Traces[0].Outcome)
		assert.Equal(t, []string{"TEXT", "VIDEO", "IMAGE"}, plan.Traces[0].Media)
		assert.NotEmpty(t, plan.Traces[0].Usage)
	})

	t.Run("two-turn motion plan retains traces even when shape check fails", func(t *testing.T) {
		setupMotionTestStubs(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, plannerOpenAIWithUsage(
				t,
				`{"bad":true}`,
				`{"prompt_tokens":50,"promptTokensDetails":[{"modality":"VIDEO","tokenCount":50}]}`,
			))
		}))
		defer server.Close()
		stubPlannerLines(t, []*model.Channel{plannerLine(100, server.URL, "k1")})

		plan, err := PlanInfluencerMotionPrompt(context.Background(), InfluencerMotionPlanInput{
			VideoURL:    "https://files.example/v.mp4",
			DurationSec: 5,
			ImageURLs:   []string{"https://files.example/char.png"},
		})
		require.Error(t, err)
		require.Len(t, plan.Traces, 1)
		assert.Equal(t, string(influencerPlannerProtocolOpenAIChat), plan.Traces[0].Transport)
		assert.Equal(t, "received", plan.Traces[0].Outcome)
		assert.Equal(t, 100, plan.Traces[0].ChannelID)
	})
}

func TestInfluencerPlannerTransportOpenAISSETracesAndFailover(t *testing.T) {
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Request-Id", "req-sse-2")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"{\\\"ok\\\":true}\"},\"finish_reason\":\"stop\"}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":12,\"total_tokens\":112}}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer backup.Close()

	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer primary.Close()

	session := newInfluencerPlannerSession()
	exchange, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
		Model:     InfluencerRecreatePlannerModel,
		Groups:    []string{"g1", "g2"},
		MaxRoutes: 2,
		Protocol:  influencerPlannerProtocolOpenAIChat,
		System:    "sys",
		Content:   []map[string]any{{"type": "text", "text": "hello"}},
		Session:   session,
		SelectChannel: func(group, modelName string, retry int, _ []appdto.ChannelFilter) (*model.Channel, error) {
			if retry > 0 {
				return nil, nil
			}
			if group == "g1" {
				return recreateLine(10, primary.URL, "k1"), nil
			}
			ch := recreateLine(10, backup.URL, "k2")
			ch.Type = constant.ChannelTypeOpenAI
			return ch, nil
		},
		LogPrefix:      "test sse planner",
		UserSafeErrors: true,
	})
	require.NoError(t, err)
	assert.Equal(t, `{"ok":true}`, exchange.Text)
	assert.Equal(t, "received", exchange.Outcome)
	assert.Equal(t, "req-sse-2", exchange.RequestID)
	assert.Equal(t, "stop", exchange.FinishReason)
	assert.JSONEq(t, `{"prompt_tokens":100,"completion_tokens":12,"total_tokens":112}`, string(exchange.Usage))

	traces := session.snapshotTraces()
	require.Len(t, traces, 2)
	assert.Equal(t, string(influencerPlannerProtocolOpenAIChat), traces[0].Transport)
	assert.Equal(t, "rejected", traces[0].Outcome)
	assert.Equal(t, "g1", traces[0].Group)
	assert.Equal(t, "received", traces[1].Outcome)
	assert.Equal(t, "g2", traces[1].Group)
}

func TestInfluencerPlannerSessionConcurrentSafety(t *testing.T) {
	session := newInfluencerPlannerSession()
	motionSession := &influencerMotionPlanSession{}
	recreateSession := &influencerRecreatePlanSession{}
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			key := influencerPlannerRouteKey{group: fmt.Sprintf("g-%d", worker%2), priority: int64(worker)}
			_ = session.isFailed(key)
			session.markFailed(key)
			session.recordExchange(influencerPlannerExchange{
				Model:     InfluencerRecreatePlannerModel,
				Group:     key.group,
				ChannelID: worker + 1,
				Outcome:   "received",
			})
			_ = session.isFailed(key)
			_ = session.snapshotTraces()

			ts := motionSession.ensureTransport()
			ts.markFailed(key)
			motionSession.syncFromTransport(key.group, ts)
			motionSession.syncToTransport(key.group, ts)
			_ = motionSession.traces()

			_ = recreateSession.isFailed(key)
			recreateSession.markFailed(key)
		})
	}
	wg.Wait()
	assert.Len(t, session.snapshotTraces(), 8)
}

func TestResolveInfluencerPlannerGroupsAndProtocol(t *testing.T) {
	t.Run("env precedence, deduplication, and empty fallback", func(t *testing.T) {
		const modeEnv = "TEST_PLANNER_MODE_GROUP"
		const sharedEnv = "TEST_PLANNER_SHARED_GROUP"

		t.Setenv(modeEnv, " , ")
		t.Setenv(sharedEnv, "shared-a, shared-b, shared-a")
		assert.Equal(t, []string{"shared-a", "shared-b"}, resolveInfluencerPlannerGroups("default", modeEnv, sharedEnv))

		t.Setenv(modeEnv, "mode-a, mode-b, mode-a")
		assert.Equal(t, []string{"mode-a", "mode-b"}, resolveInfluencerPlannerGroups("default", modeEnv, sharedEnv))

		t.Setenv(modeEnv, "")
		t.Setenv(sharedEnv, "")
		assert.Equal(t, []string{"default"}, resolveInfluencerPlannerGroups("default", modeEnv, sharedEnv))
		assert.Nil(t, resolveInfluencerPlannerGroups("   ", modeEnv, sharedEnv))
	})

	t.Run("protocol selection follows model family", func(t *testing.T) {
		assert.Equal(t, influencerPlannerProtocolOpenAIChat, influencerPlannerProtocolForModel("gpt-6.3-astra"))
		assert.Equal(t, influencerPlannerProtocolOpenAIChat, influencerPlannerProtocolForModel(""))
		assert.Equal(t, influencerPlannerProtocolGeminiNative, influencerPlannerProtocolForModel("gemini-4-argon"))
		assert.Equal(t, influencerPlannerProtocolGeminiNative, influencerPlannerProtocolForModel(" GEMINI-3.6-FLASH "))
	})
}

func TestTikTokToolAIChatRoutesByModel(t *testing.T) {
	t.Run("defaults to gpt-6.3-astra over openai_chat", func(t *testing.T) {
		var gotPath string
		var gotBody map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.NoError(t, common.Unmarshal(raw, &gotBody))
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
		}))
		defer server.Close()

		previous := influencerMotionSelectChannel
		t.Cleanup(func() { influencerMotionSelectChannel = previous })
		influencerMotionSelectChannel = func(group, modelName string, retry int, _ []appdto.ChannelFilter) (*model.Channel, error) {
			assert.Equal(t, "default", group)
			assert.Equal(t, "gpt-6.3-astra", modelName)
			if retry > 0 {
				return nil, nil
			}
			return plannerLine(100, server.URL, "k1"), nil
		}

		reply, err := tiktokToolAIChatViaChannel(context.Background(), InfluencerMotionPlannerModel, InfluencerMotionPlannerGroup, "sys", "hello", nil)
		require.NoError(t, err)
		assert.Equal(t, "planned answer", reply)
		assert.Equal(t, "/v1/chat/completions", gotPath)
		assert.Equal(t, "gpt-6.3-astra", gotBody["model"])
	})

	t.Run("preserves gemini_native routing for gemini model overrides", func(t *testing.T) {
		var gotPath string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer server.Close()

		previous := influencerMotionSelectChannel
		t.Cleanup(func() { influencerMotionSelectChannel = previous })
		influencerMotionSelectChannel = func(group, modelName string, retry int, _ []appdto.ChannelFilter) (*model.Channel, error) {
			assert.Equal(t, "legacy-group", group)
			assert.Equal(t, "gemini-4-argon", modelName)
			if retry > 0 {
				return nil, nil
			}
			return plannerLine(100, server.URL, "k1"), nil
		}

		reply, err := tiktokToolAIChatViaChannel(context.Background(), "gemini-4-argon", "legacy-group", "sys", "hello", nil)
		require.NoError(t, err)
		assert.Equal(t, "planned answer", reply)
		assert.Equal(t, "/v1beta/models/gemini-4-argon:generateContent", gotPath)
	})
}
