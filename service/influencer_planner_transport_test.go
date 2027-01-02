package service

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	appdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func selectTestPlannerChannel(lines []*model.Channel, retry int, filters []appdto.ChannelFilter) *model.Channel {
	var excluded []int
	for _, filter := range filters {
		if filter.Kind == appdto.FilterExcludeChannels {
			excluded = append(excluded, filter.ExcludeChannelIDs...)
		}
	}
	candidates := make([]*model.Channel, 0, len(lines))
	for _, line := range lines {
		if line == nil || slices.Contains(excluded, line.Id) {
			continue
		}
		candidates = append(candidates, line)
	}
	if retry < 0 || retry >= len(candidates) {
		return nil
	}
	return candidates[retry]
}

func stubPlannerSyncHealthHooks(t *testing.T, autoDisable bool) *[]struct {
	channelID int
	reason    string
} {
	t.Helper()
	resetInfluencerPlannerFailureStreaks()
	prevAutoDisable := common.AutomaticDisableChannelEnabled
	prevDisableFn := influencerPlannerDisableChannel
	prevRunAsync := influencerPlannerRunAsync
	common.AutomaticDisableChannelEnabled = autoDisable
	disabled := make([]struct {
		channelID int
		reason    string
	}, 0)
	influencerPlannerRunAsync = func(fn func()) { fn() }
	influencerPlannerDisableChannel = func(channelError types.ChannelError, reason string) {
		disabled = append(disabled, struct {
			channelID int
			reason    string
		}{channelID: channelError.ChannelId, reason: reason})
	}
	t.Cleanup(func() {
		common.AutomaticDisableChannelEnabled = prevAutoDisable
		influencerPlannerDisableChannel = prevDisableFn
		influencerPlannerRunAsync = prevRunAsync
		resetInfluencerPlannerFailureStreaks()
	})
	return &disabled
}

func TestInfluencerPlannerTransportGeminiNativeConfigAndTruncation(t *testing.T) {
	nativeDispatch := func(lines []*model.Channel) (influencerPlannerExchange, error) {
		return influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:           "gemini-4-argon",
			Group:           "gemini-4-argon-multimodal",
			MaxRoutes:       influencerMotionPlannerMaxRoutes,
			Protocol:        influencerPlannerProtocolGeminiNative,
			System:          "system",
			Content:         plannerContent(),
			MaxOutputTokens: influencerMotionPlannerMaxOutputTokens,
			SelectChannel: func(_, _ string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel(lines, retry, filters), nil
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
			assert.Equal(t, "/v1beta/models/gemini-4-hydrogen:generateContent", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Request-Id", "req-depth-1")
			rawPrompt, _ := common.Marshal(plannedDepthPrompt)
			raw, err := common.Marshal(map[string]any{
				"candidates": []map[string]any{{
					"content":      map[string]any{"role": "model", "parts": []map[string]any{{"text": `{"final_prompt":` + string(rawPrompt) + `}`}}},
					"finishReason": "STOP",
				}},
				"usageMetadata": map[string]any{
					"promptTokenCount":     1200,
					"candidatesTokenCount": 50,
					"totalTokenCount":      1250,
					"promptTokensDetails": []map[string]any{
						{"modality": "TEXT", "tokenCount": 200},
						{"modality": "VIDEO", "tokenCount": 900},
						{"modality": "IMAGE", "tokenCount": 100},
					},
				},
			})
			require.NoError(t, err)
			_, _ = w.Write(raw)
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
		assert.Equal(t, string(influencerPlannerProtocolGeminiNative), plan.Traces[0].Transport)
		assert.Equal(t, 100, plan.Traces[0].ChannelID)
		assert.Equal(t, "received", plan.Traces[0].Outcome)
		assert.Equal(t, []string{"TEXT", "VIDEO", "IMAGE"}, plan.Traces[0].Media)
		assert.NotEmpty(t, plan.Traces[0].Usage)
	})

	t.Run("two-turn motion plan retains openai traces on model override even when shape check fails", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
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
		assert.Equal(t, "gpt-6.3-astra", plan.Traces[0].Model)
		assert.Equal(t, string(influencerPlannerProtocolOpenAIChat), plan.Traces[0].Transport)
		assert.Equal(t, "received", plan.Traces[0].Outcome)
		assert.Equal(t, 100, plan.Traces[0].ChannelID)
	})
}

func TestInfluencerPlannerTransportOpenAISSETracesAndFailover(t *testing.T) {
	t.Run("fails over within single low-cost group across priority tiers", func(t *testing.T) {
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
		var queriedGroups []string
		exchange, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:     InfluencerRecreatePlannerModel,
			Group:     "g1",
			MaxRoutes: 2,
			Protocol:  influencerPlannerProtocolOpenAIChat,
			System:    "sys",
			Content:   []map[string]any{{"type": "text", "text": "hello"}},
			Session:   session,
			SelectChannel: func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				queriedGroups = append(queriedGroups, group)
				backupCh := recreateLine(90, backup.URL, "k2")
				backupCh.Type = constant.ChannelTypeOpenAI
				return selectTestPlannerChannel([]*model.Channel{recreateLine(100, primary.URL, "k1"), backupCh}, retry, filters), nil
			},
			LogPrefix:      "test sse planner",
			UserSafeErrors: true,
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"g1", "g1"}, queriedGroups)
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
		assert.Equal(t, "g1", traces[1].Group)
	})

	t.Run("fails closed when single group is exhausted without falling back to default", func(t *testing.T) {
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer primary.Close()

		var queriedGroups []string
		exchange, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:     InfluencerRecreatePlannerModel,
			Group:     "low-cost-only",
			MaxRoutes: 2,
			Protocol:  influencerPlannerProtocolOpenAIChat,
			System:    "sys",
			Content:   []map[string]any{{"type": "text", "text": "hello"}},
			SelectChannel: func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				queriedGroups = append(queriedGroups, group)
				return selectTestPlannerChannel([]*model.Channel{recreateLine(100, primary.URL, "k1")}, retry, filters), nil
			},
			LogPrefix:      "test sse planner",
			UserSafeErrors: true,
		})
		require.Error(t, err)
		assert.Equal(t, []string{"low-cost-only", "low-cost-only"}, queriedGroups)
		assert.NotContains(t, queriedGroups, "default")
		assert.Equal(t, "rejected", exchange.Outcome)
	})

	t.Run("rejects invalid multi-group, empty, and auto configs before selecting channel", func(t *testing.T) {
		for _, invalidGroup := range []string{"g1,g2", "g1,default", "", "   ", "auto", " AUTO "} {
			var selectorCalls int
			ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
				Model:     InfluencerRecreatePlannerModel,
				Group:     invalidGroup,
				MaxRoutes: 2,
				Protocol:  influencerPlannerProtocolOpenAIChat,
				System:    "sys",
				Content:   []map[string]any{{"type": "text", "text": "hello"}},
				SelectChannel: func(string, string, int, []appdto.ChannelFilter) (*model.Channel, error) {
					selectorCalls++
					return nil, nil
				},
				LogPrefix:      "test sse planner",
				UserSafeErrors: true,
			})
			require.Error(t, err, invalidGroup)
			assert.Contains(t, err.Error(), "暂未配置可用线路")
			assert.Equal(t, "not_sent", ex.Outcome)
			assert.Zero(t, selectorCalls)
		}
	})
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

func TestResolveInfluencerPlannerGroupAndProtocol(t *testing.T) {
	assert.Equal(t, "gemini-4-hydrogen", InfluencerPlannerDefaultModel)
	assert.Equal(t, "inf-planner-multimodal", InfluencerPlannerDefaultGroup)

	t.Run("env precedence, single-group validation, and fail-closed on multi-group or auto", func(t *testing.T) {
		const modeEnv = "TEST_PLANNER_MODE_GROUP"
		const sharedEnv = "TEST_PLANNER_SHARED_GROUP"

		cases := []struct {
			name      string
			defaultG  string
			modeVal   string
			sharedVal string
			want      string
			wantErr   bool
		}{
			{
				name:      "whitespace mode env falls through to shared env",
				defaultG:  InfluencerPlannerDefaultGroup,
				modeVal:   "   ",
				sharedVal: " shared-low ",
				want:      "shared-low",
			},
			{
				name:      "mode env overrides shared env even when shared env has commas",
				defaultG:  InfluencerPlannerDefaultGroup,
				modeVal:   " mode-low ",
				sharedVal: "bad-a, bad-b",
				want:      "mode-low",
			},
			{
				name:     "unset envs resolve to dedicated default low-cost group",
				defaultG: InfluencerPlannerDefaultGroup,
				want:     "inf-planner-multimodal",
			},
			{
				name:      "comma multi-group in mode env fails closed without falling back",
				defaultG:  InfluencerPlannerDefaultGroup,
				modeVal:   "low, default",
				sharedVal: "shared-low",
				wantErr:   true,
			},
			{
				name:     "duplicate group with comma fails closed",
				defaultG: InfluencerPlannerDefaultGroup,
				modeVal:  "low, low",
				wantErr:  true,
			},
			{
				name:     "trailing comma fails closed",
				defaultG: InfluencerPlannerDefaultGroup,
				modeVal:  "low,",
				wantErr:  true,
			},
			{
				name:      "comma whitespace only fails closed without falling back",
				defaultG:  InfluencerPlannerDefaultGroup,
				modeVal:   " , ",
				sharedVal: "shared-low",
				wantErr:   true,
			},
			{
				name:      "comma multi-group in shared env fails closed",
				defaultG:  InfluencerPlannerDefaultGroup,
				sharedVal: "low,default",
				wantErr:   true,
			},
			{
				name:      "auto group in mode env fails closed",
				defaultG:  InfluencerPlannerDefaultGroup,
				modeVal:   " auto ",
				sharedVal: "shared-low",
				wantErr:   true,
			},
			{
				name:      "auto group in shared env fails closed",
				defaultG:  InfluencerPlannerDefaultGroup,
				sharedVal: "AUTO",
				wantErr:   true,
			},
			{
				name:     "empty default fails closed",
				defaultG: "   ",
				wantErr:  true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Setenv(modeEnv, tc.modeVal)
				t.Setenv(sharedEnv, tc.sharedVal)
				got, err := resolveInfluencerPlannerGroup(tc.defaultG, modeEnv, sharedEnv)
				if tc.wantErr {
					require.Error(t, err)
					assert.Empty(t, got)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			})
		}
	})

	t.Run("protocol selection follows model family", func(t *testing.T) {
		assert.Equal(t, influencerPlannerProtocolOpenAIChat, influencerPlannerProtocolForModel("gpt-6.3-astra"))
		assert.Equal(t, influencerPlannerProtocolOpenAIChat, influencerPlannerProtocolForModel(""))
		assert.Equal(t, influencerPlannerProtocolGeminiNative, influencerPlannerProtocolForModel("gemini-4-hydrogen"))
		assert.Equal(t, influencerPlannerProtocolGeminiNative, influencerPlannerProtocolForModel("gemini-4-argon"))
		assert.Equal(t, influencerPlannerProtocolGeminiNative, influencerPlannerProtocolForModel(" GEMINI-3.6-FLASH "))
	})

	t.Run("model env precedence overrides default across workflows", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "")
		t.Setenv(influencerMotionPlannerModelEnv, "")
		t.Setenv(influencerRecreatePlannerModelEnv, "")
		t.Setenv(influencerObjectSwapPlannerModelEnv, "")
		t.Setenv(tiktokToolAIModelEnv, "")

		assert.Equal(t, "gemini-4-hydrogen", ResolveInfluencerMotionPlannerModel())
		assert.Equal(t, "gemini-4-hydrogen", ResolveInfluencerRecreatePlannerModel())
		assert.Equal(t, "gemini-4-hydrogen", ResolveInfluencerObjectSwapPlannerModel())
		assert.Equal(t, "gemini-4-hydrogen", ResolveTikTokToolAIModel())

		t.Setenv(influencerPlannerModelEnv, " gemini-4-argon ")
		assert.Equal(t, "gemini-4-argon", ResolveInfluencerMotionPlannerModel())
		assert.Equal(t, "gemini-4-argon", ResolveInfluencerRecreatePlannerModel())
		assert.Equal(t, "gemini-4-argon", ResolveInfluencerObjectSwapPlannerModel())
		assert.Equal(t, "gemini-4-argon", ResolveTikTokToolAIModel())

		t.Setenv(influencerMotionPlannerModelEnv, "motion-custom")
		t.Setenv(influencerRecreatePlannerModelEnv, "recreate-custom")
		t.Setenv(influencerObjectSwapPlannerModelEnv, "swap-custom")
		t.Setenv(tiktokToolAIModelEnv, "tiktok-custom")
		assert.Equal(t, "motion-custom", ResolveInfluencerMotionPlannerModel())
		assert.Equal(t, "recreate-custom", ResolveInfluencerRecreatePlannerModel())
		assert.Equal(t, "swap-custom", ResolveInfluencerObjectSwapPlannerModel())
		assert.Equal(t, "tiktok-custom", ResolveTikTokToolAIModel())
	})
}

func TestTikTokToolAIChatRoutesByModel(t *testing.T) {
	t.Run("defaults to gemini-4-hydrogen over gemini_native in dedicated planner group", func(t *testing.T) {
		var gotPath string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer server.Close()

		previous := influencerMotionSelectChannel
		t.Cleanup(func() { influencerMotionSelectChannel = previous })
		influencerMotionSelectChannel = func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
			assert.Equal(t, "inf-planner-multimodal", group)
			assert.Equal(t, "gemini-4-hydrogen", modelName)
			return selectTestPlannerChannel([]*model.Channel{plannerLine(100, server.URL, "k1")}, retry, filters), nil
		}

		reply, err := tiktokToolAIChatViaChannel(context.Background(), ResolveTikTokToolAIModel(), InfluencerMotionPlannerGroup, "sys", "hello", nil)
		require.NoError(t, err)
		assert.Equal(t, "planned answer", reply)
		assert.Equal(t, "/v1beta/models/gemini-4-hydrogen:generateContent", gotPath)
	})

	t.Run("ResolveTikTokToolAIGroup precedence and fail-closed validation", func(t *testing.T) {
		t.Setenv(influencerPlannerGroupEnv, "")
		t.Setenv(tiktokToolAIGroupEnv, "")
		group, err := ResolveTikTokToolAIGroup()
		require.NoError(t, err)
		assert.Equal(t, "gemini-4-multimodal", group)

		t.Setenv(influencerPlannerGroupEnv, "shared-low")
		group, err = ResolveTikTokToolAIGroup()
		require.NoError(t, err)
		assert.Equal(t, "gemini-4-multimodal", group)

		t.Setenv(tiktokToolAIGroupEnv, "tool-low")
		group, err = ResolveTikTokToolAIGroup()
		require.NoError(t, err)
		assert.Equal(t, "tool-low", group)

		for _, bad := range []string{"low,default", "auto"} {
			t.Setenv(tiktokToolAIGroupEnv, bad)
			_, err = ResolveTikTokToolAIGroup()
			require.Error(t, err, bad)
		}

		previous := influencerMotionSelectChannel
		t.Cleanup(func() { influencerMotionSelectChannel = previous })
		var selectorCalls int
		influencerMotionSelectChannel = func(string, string, int, []appdto.ChannelFilter) (*model.Channel, error) {
			selectorCalls++
			return nil, nil
		}
		_, err = tiktokToolAIChatViaChannel(context.Background(), ResolveTikTokToolAIModel(), "low,default", "sys", "hello", nil)
		require.Error(t, err)
		assert.Zero(t, selectorCalls)
	})

	t.Run("preserves openai_chat routing when configured for gpt-6.3-astra", func(t *testing.T) {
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
		influencerMotionSelectChannel = func(group, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
			assert.Equal(t, "astra-group", group)
			assert.Equal(t, "gpt-6.3-astra", modelName)
			return selectTestPlannerChannel([]*model.Channel{plannerLine(100, server.URL, "k1")}, retry, filters), nil
		}

		reply, err := tiktokToolAIChatViaChannel(context.Background(), "gpt-6.3-astra", "astra-group", "sys", "hello", nil)
		require.NoError(t, err)
		assert.Equal(t, "planned answer", reply)
		assert.Equal(t, "/v1/chat/completions", gotPath)
		assert.Equal(t, "gpt-6.3-astra", gotBody["model"])
	})
}

func TestLogInvalidInfluencerPlannerGroupEnvs(t *testing.T) {
	captureSysErrors := func(t *testing.T, fn func()) string {
		t.Helper()
		var buf bytes.Buffer
		common.LogWriterMu.Lock()
		prevWriter := gin.DefaultErrorWriter
		gin.DefaultErrorWriter = &buf
		common.LogWriterMu.Unlock()
		defer func() {
			common.LogWriterMu.Lock()
			gin.DefaultErrorWriter = prevWriter
			common.LogWriterMu.Unlock()
		}()
		common.SetLogLanguage("")
		t.Cleanup(func() { common.SetLogLanguage("") })
		fn()
		return buf.String()
	}

	clearAll := func(t *testing.T) {
		t.Helper()
		for _, envKey := range influencerPlannerGroupEnvKeys {
			t.Setenv(envKey, "")
		}
	}

	t.Run("unset or valid single groups emit no startup error", func(t *testing.T) {
		clearAll(t)
		t.Setenv(influencerPlannerGroupEnv, "shared-low")
		t.Setenv(influencerMotionPlannerGroupEnv, "motion-low")

		var errs []error
		logged := captureSysErrors(t, func() {
			errs = LogInvalidInfluencerPlannerGroupEnvs()
		})
		assert.Empty(t, errs)
		assert.Empty(t, logged)
	})

	t.Run("reports comma-separated and auto values across all planner envs", func(t *testing.T) {
		clearAll(t)
		t.Setenv(influencerPlannerGroupEnv, "group-a,group-b")
		t.Setenv(influencerMotionPlannerGroupEnv, "motion-a, motion-b")
		t.Setenv(influencerRecreatePlannerGroupEnv, "auto")
		t.Setenv(influencerObjectSwapPlannerGroupEnv, " AUTO ")
		t.Setenv(tiktokToolAIGroupEnv, "tool-a,default")
		t.Setenv(influencerScreenshotAnalyzerGroupEnv, "shot-a, shot-b")

		var errs []error
		logged := captureSysErrors(t, func() {
			errs = LogInvalidInfluencerPlannerGroupEnvs()
		})
		require.Len(t, errs, len(influencerPlannerGroupEnvKeys))
		for _, envKey := range influencerPlannerGroupEnvKeys {
			assert.Contains(t, logged, envKey)
		}
		assert.Contains(t, logged, InfluencerPlannerDefaultGroup)
	})

	t.Run("flags invalid shared env even when mode env overrides with valid single group", func(t *testing.T) {
		clearAll(t)
		t.Setenv(influencerPlannerGroupEnv, "legacy-a,legacy-b")
		t.Setenv(influencerMotionPlannerGroupEnv, "motion-low")

		var errs []error
		logged := captureSysErrors(t, func() {
			errs = LogInvalidInfluencerPlannerGroupEnvs()
		})
		require.Len(t, errs, 1)
		assert.Contains(t, errs[0].Error(), influencerPlannerGroupEnv)
		assert.Contains(t, logged, influencerPlannerGroupEnv)
		assert.Contains(t, logged, InfluencerPlannerDefaultGroup)
	})
}

func TestInfluencerPlannerFailoverOn402AndImmediateAutoDisable(t *testing.T) {
	autoBanChannel := func(id int, priority int64, baseURL, key string) *model.Channel {
		ch := plannerLine(priority, baseURL, key)
		ch.Id = id
		autoBan := 1
		ch.AutoBan = &autoBan
		return ch
	}

	for _, proto := range []influencerPlannerProtocol{
		influencerPlannerProtocolGeminiNative,
		influencerPlannerProtocolOpenAIChat,
	} {
		t.Run(string(proto), func(t *testing.T) {
			disabled := stubPlannerSyncHealthHooks(t, true)
			var primaryHits, backupHits int
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				primaryHits++
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusPaymentRequired)
				_, _ = io.WriteString(w, `{"error":{"message":"insufficient balance"}}`)
			}))
			defer primary.Close()

			backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				backupHits++
				if proto == influencerPlannerProtocolGeminiNative {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, plannerNativeSuccess)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, plannerOpenAISuccessSSE)
			}))
			defer backup.Close()

			lines := []*model.Channel{
				autoBanChannel(115, 100, primary.URL, "k1"),
				autoBanChannel(116, 90, backup.URL, "k2"),
			}
			active := map[int]bool{115: true, 116: true}
			influencerPlannerDisableChannel = func(channelError types.ChannelError, reason string) {
				*disabled = append(*disabled, struct {
					channelID int
					reason    string
				}{channelID: channelError.ChannelId, reason: reason})
				active[channelError.ChannelId] = false
			}

			dispatchOnce := func() (influencerPlannerExchange, error) {
				return influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
					Model:     "gemini-4-hydrogen",
					Group:     "gemini-4-multimodal",
					MaxRoutes: 4,
					Protocol:  proto,
					System:    "sys",
					Content:   []map[string]any{{"type": "text", "text": "hello"}},
					SelectChannel: func(_, _ string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
						var eligible []*model.Channel
						for _, line := range lines {
							if active[line.Id] {
								eligible = append(eligible, line)
							}
						}
						return selectTestPlannerChannel(eligible, retry, filters), nil
					},
					LogPrefix: "test 402 failover",
				})
			}

			ex1, err := dispatchOnce()
			require.NoError(t, err)
			assert.Equal(t, 116, ex1.ChannelID)
			assert.Equal(t, "planned answer", ex1.Text)
			require.Len(t, *disabled, 1)
			assert.Equal(t, 115, (*disabled)[0].channelID)
			assert.Contains(t, (*disabled)[0].reason, "status_code=402")

			// Next request skips already auto-disabled channel 115 entirely.
			ex2, err := dispatchOnce()
			require.NoError(t, err)
			assert.Equal(t, 116, ex2.ChannelID)
			assert.Equal(t, 1, primaryHits)
			assert.Equal(t, 2, backupHits)
		})
	}
}

func TestInfluencerPlannerFailoverAcrossSamePriorityAndPreSendDialError(t *testing.T) {
	t.Run("fails over between channels with identical priority using FilterExcludeChannels", func(t *testing.T) {
		var hits []int
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits = append(hits, 10)
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hits = append(hits, 11)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer backup.Close()

		ch1 := plannerLine(90, primary.URL, "k1")
		ch1.Id = 10
		ch2 := plannerLine(90, backup.URL, "k2")
		ch2.Id = 11
		lines := []*model.Channel{ch1, ch2}

		ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:     "gemini-4-hydrogen",
			Group:     "gemini-4-multimodal",
			MaxRoutes: 4,
			Protocol:  influencerPlannerProtocolGeminiNative,
			System:    "sys",
			Content:   []map[string]any{{"type": "text", "text": "hello"}},
			Session:   newInfluencerPlannerSession(),
			SelectChannel: func(_, _ string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel(lines, retry, filters), nil
			},
			LogPrefix: "same priority failover",
		})
		require.NoError(t, err)
		assert.Equal(t, 11, ex.ChannelID)
		assert.Equal(t, []int{10, 11}, hits)
	})

	t.Run("hands off pre-send dial error and preserves deadline failure semantics", func(t *testing.T) {
		closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		closedURL := closed.URL
		closed.Close()

		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer backup.Close()

		ch1 := plannerLine(100, closedURL, "k1")
		ch1.Id = 101
		ch2 := plannerLine(90, backup.URL, "k2")
		ch2.Id = 102
		lines := []*model.Channel{ch1, ch2}
		session := newInfluencerPlannerSession()

		ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:     "gemini-4-hydrogen",
			Group:     "gemini-4-multimodal",
			MaxRoutes: 4,
			Protocol:  influencerPlannerProtocolGeminiNative,
			System:    "sys",
			Content:   []map[string]any{{"type": "text", "text": "hello"}},
			Session:   session,
			SelectChannel: func(_, _ string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel(lines, retry, filters), nil
			},
			LogPrefix: "dial failover",
		})
		require.NoError(t, err)
		assert.Equal(t, 102, ex.ChannelID)
		traces := session.snapshotTraces()
		require.Len(t, traces, 2)
		assert.Equal(t, "not_sent", traces[0].Outcome)
		assert.Equal(t, "received", traces[1].Outcome)

		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			time.Sleep(150 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer slow.Close()
		var reachedBackup bool
		healthy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reachedBackup = true
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer healthy.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel()
		chSlow := plannerLine(100, slow.URL, "k1")
		chSlow.Id = 201
		chHealthy := plannerLine(90, healthy.URL, "k2")
		chHealthy.Id = 202
		_, err = influencerPlannerDispatch(ctx, influencerPlannerDispatchConfig{
			Model:     "gemini-4-hydrogen",
			Group:     "gemini-4-multimodal",
			MaxRoutes: 4,
			Protocol:  influencerPlannerProtocolGeminiNative,
			System:    "sys",
			Content:   []map[string]any{{"type": "text", "text": "hello"}},
			SelectChannel: func(_, _ string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel([]*model.Channel{chSlow, chHealthy}, retry, filters), nil
			},
			LogPrefix: "deadline stop",
		})
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.False(t, reachedBackup)
	})
}

func TestInfluencerPlannerConsecutiveFailuresAutoDisableAndAutoBanGuard(t *testing.T) {
	t.Run("resets consecutive failure streak on success and disables on third consecutive 503", func(t *testing.T) {
		disabled := stubPlannerSyncHealthHooks(t, true)
		failPrimary := true
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if failPrimary {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, "upstream overloaded")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer backup.Close()

		chPrimary := plannerLine(100, primary.URL, "k1")
		chPrimary.Id = 301
		autoBan := 1
		chPrimary.AutoBan = &autoBan
		chBackup := plannerLine(90, backup.URL, "k2")
		chBackup.Id = 302
		chBackup.AutoBan = &autoBan

		runOnce := func() (influencerPlannerExchange, error) {
			return influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
				Model:     "gemini-4-hydrogen",
				Group:     "gemini-4-multimodal",
				MaxRoutes: 4,
				Protocol:  influencerPlannerProtocolGeminiNative,
				System:    "sys",
				Content:   []map[string]any{{"type": "text", "text": "hello"}},
				SelectChannel: func(_, _ string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
					return selectTestPlannerChannel([]*model.Channel{chPrimary, chBackup}, retry, filters), nil
				},
				LogPrefix: "consecutive 503",
			})
		}

		// Two 503s followed by one success must reset the streak cleanly.
		for range 2 {
			ex, err := runOnce()
			require.NoError(t, err)
			assert.Equal(t, 302, ex.ChannelID)
			assert.Empty(t, *disabled)
		}
		failPrimary = false
		ex, err := runOnce()
		require.NoError(t, err)
		assert.Equal(t, 301, ex.ChannelID)
		assert.Empty(t, *disabled)

		// Three consecutive 503s after the reset trigger auto-disable.
		failPrimary = true
		for i := range 3 {
			ex, err := runOnce()
			require.NoError(t, err)
			assert.Equal(t, 302, ex.ChannelID)
			if i < 2 {
				assert.Empty(t, *disabled)
			}
		}
		require.Len(t, *disabled, 1)
		assert.Equal(t, 301, (*disabled)[0].channelID)
		assert.Contains(t, (*disabled)[0].reason, "consecutive planner failures (3)")
	})

	t.Run("respects auto_ban=false on 402", func(t *testing.T) {
		disabled := stubPlannerSyncHealthHooks(t, true)
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = io.WriteString(w, "insufficient balance")
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer backup.Close()

		chPrimary := plannerLine(100, primary.URL, "k1")
		chPrimary.Id = 401
		autoBanOff := 0
		chPrimary.AutoBan = &autoBanOff
		chBackup := plannerLine(90, backup.URL, "k2")
		chBackup.Id = 402

		ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:     "gemini-4-hydrogen",
			Group:     "gemini-4-multimodal",
			MaxRoutes: 4,
			Protocol:  influencerPlannerProtocolGeminiNative,
			System:    "sys",
			Content:   []map[string]any{{"type": "text", "text": "hello"}},
			SelectChannel: func(_, _ string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel([]*model.Channel{chPrimary, chBackup}, retry, filters), nil
			},
			LogPrefix: "autoban off",
		})
		require.NoError(t, err)
		assert.Equal(t, 402, ex.ChannelID)
		assert.Empty(t, *disabled)
	})

	t.Run("isolates file_uri probes from channel auto-disable on 402 and consecutive 503s while inline keeps auto-disable", func(t *testing.T) {
		disabled := stubPlannerSyncHealthHooks(t, true)
		statusCode := http.StatusPaymentRequired
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(statusCode)
			_, _ = io.WriteString(w, "upstream failure")
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer backup.Close()

		autoBanOn := 1
		chPrimary := plannerLine(100, primary.URL, "k1")
		chPrimary.Id = 501
		chPrimary.AutoBan = &autoBanOn
		chBackup := plannerLine(90, backup.URL, "k2")
		chBackup.Id = 502
		chBackup.AutoBan = &autoBanOn
		stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{chPrimary, chBackup})

		fileURIContent := []map[string]any{
			{"type": "text", "text": "analyze"},
			{"type": "file_uri", "file_uri": "https://files.omnimux.ai/influencer/motion/8332b58e800c52a1.mp4", "mime_type": "video/mp4"},
		}
		assert.True(t, influencerContentHasFileURI(fileURIContent))

		// 1) file_uri 402 hands off to backup WITHOUT calling DisableChannel.
		reply, err := influencerRecreateChatViaChannel(context.Background(), "sys", fileURIContent, 1000, nil, nil)
		require.NoError(t, err)
		assert.NotEmpty(t, reply)
		assert.Empty(t, *disabled)

		// 2) 4 consecutive file_uri 503s NEVER trigger consecutive auto-disable.
		statusCode = http.StatusServiceUnavailable
		for range 4 {
			reply, err = influencerRecreateChatViaChannel(context.Background(), "sys", fileURIContent, 1000, nil, nil)
			require.NoError(t, err)
			assert.NotEmpty(t, reply)
		}
		assert.Empty(t, *disabled)

		// 3) Regular inline request still triggers auto-disable on 402 (sanity control).
		statusCode = http.StatusPaymentRequired
		_, err = influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, nil)
		require.NoError(t, err)
		require.Len(t, *disabled, 1)
		assert.Equal(t, 501, (*disabled)[0].channelID)
	})
}

func TestInfluencerPlannerEndToEndCacheSelectorOrderAndAutoDisable(t *testing.T) {
	previousDB, previousType := model.DB, common.MainDatabaseType()
	previousCache, previousRedis := common.MemoryCacheEnabled, common.RedisEnabled
	previousAutoDisable := common.AutomaticDisableChannelEnabled
	previousRunAsync := influencerPlannerRunAsync
	resetInfluencerPlannerFailureStreaks()
	t.Cleanup(func() {
		model.DB = previousDB
		common.SetMainDatabaseType(previousType)
		common.MemoryCacheEnabled, common.RedisEnabled = previousCache, previousRedis
		common.AutomaticDisableChannelEnabled = previousAutoDisable
		influencerPlannerRunAsync = previousRunAsync
		resetInfluencerPlannerFailureStreaks()
		model.InitChannelCache()
	})

	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := database.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })
	require.NoError(t, database.AutoMigrate(&model.Channel{}, &model.Ability{}, &model.User{}))
	model.DB = database
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.MemoryCacheEnabled, common.RedisEnabled = true, false
	common.AutomaticDisableChannelEnabled = true
	influencerPlannerRunAsync = func(fn func()) { fn() }

	var hits []string
	lowCost402 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits = append(hits, "p100")
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = io.WriteString(w, `{"error":{"message":"Insufficient balance"}}`)
	}))
	defer lowCost402.Close()
	midBackup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits = append(hits, "p90")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, plannerNativeSuccess)
	}))
	defer midBackup.Close()
	highBackup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits = append(hits, "p70")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, plannerNativeSuccess)
	}))
	defer highBackup.Close()

	insertCh := func(name string, priority int64, baseURL, key string) *model.Channel {
		autoBan := 1
		ch := &model.Channel{
			Name:     name,
			Type:     constant.ChannelTypeSub2API,
			Status:   common.ChannelStatusEnabled,
			Group:    "gemini-4-multimodal",
			Models:   "gemini-4-hydrogen",
			Priority: &priority,
			Key:      key,
			BaseURL:  &baseURL,
			AutoBan:  &autoBan,
		}
		require.NoError(t, ch.Insert())
		return ch
	}
	ch100 := insertCh("low-cost-line", 100, lowCost402.URL, "k100")
	ch90 := insertCh("backup-mid-line", 90, midBackup.URL, "k90")
	_ = insertCh("backup-low-line", 70, highBackup.URL, "k70")
	model.InitChannelCache()

	call := func() (influencerPlannerExchange, error) {
		return influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:         "gemini-4-hydrogen",
			Group:         "gemini-4-multimodal",
			MaxRoutes:     4,
			Protocol:      influencerPlannerProtocolGeminiNative,
			System:        "sys",
			Content:       []map[string]any{{"type": "text", "text": "hello"}},
			SelectChannel: model.GetRandomSatisfiedChannel,
			LogPrefix:     "e2e failover",
		})
	}

	// First request tries p100 (402), auto-disables it, and must fail over to p90 (not skip to p70).
	ex1, err := call()
	require.NoError(t, err)
	assert.Equal(t, ch90.Id, ex1.ChannelID)
	assert.Equal(t, []string{"p100", "p90"}, hits)

	stored100, err := model.GetChannelById(ch100.Id, true)
	require.NoError(t, err)
	assert.Equal(t, common.ChannelStatusAutoDisabled, stored100.Status)
	assert.Contains(t, stored100.GetOtherInfo()["status_reason"], "status_code=402")

	// Second request goes straight to p90 without touching p100 again.
	ex2, err := call()
	require.NoError(t, err)
	assert.Equal(t, ch90.Id, ex2.ChannelID)
	assert.Equal(t, []string{"p100", "p90", "p90"}, hits)
}

func TestInfluencerPlannerGeminiNativeResponseMIMEAndFileURIParts(t *testing.T) {
	t.Run("emits generationConfig.responseMimeType only when non-empty", func(t *testing.T) {
		var payloads []map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			var body map[string]any
			require.NoError(t, common.Unmarshal(raw, &body))
			payloads = append(payloads, body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer server.Close()

		line := plannerLine(100, server.URL, "k1")
		dispatchWithMIME := func(mimeType string) {
			_, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
				Model:            "gemini-4-hydrogen",
				Group:            "gemini-4-multimodal",
				MaxRoutes:        1,
				Protocol:         influencerPlannerProtocolGeminiNative,
				System:           "sys",
				Content:          []map[string]any{{"type": "text", "text": "hello"}},
				ResponseMIMEType: mimeType,
				SelectChannel: func(_, _ string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
					return selectTestPlannerChannel([]*model.Channel{line}, retry, filters), nil
				},
				LogPrefix: "mime test",
			})
			require.NoError(t, err)
		}

		dispatchWithMIME("application/json")
		dispatchWithMIME("")
		require.Len(t, payloads, 2)

		genWithMIME, ok := payloads[0]["generationConfig"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "application/json", genWithMIME["responseMimeType"])

		genWithoutMIME, ok := payloads[1]["generationConfig"].(map[string]any)
		require.True(t, ok)
		assert.NotContains(t, genWithoutMIME, "responseMimeType")
	})

	t.Run("maps valid file_uri blocks to fileData and detects video blocks", func(t *testing.T) {
		validParts, err := influencerMotionNativeParts([]map[string]any{
			{"type": "text", "text": "inspect"},
			{"type": "file_uri", "file_uri": "https://files.example.test/clip.mp4", "mime_type": "video/mp4; codecs=avc1"},
			{"type": "file_uri", "file_uri": "https://files.example.test/hero.jpg", "mime_type": "image/jpeg"},
		})
		require.NoError(t, err)
		require.Len(t, validParts, 3)
		assert.Equal(t, map[string]any{
			"fileData": map[string]any{
				"mimeType": "video/mp4",
				"fileUri":  "https://files.example.test/clip.mp4",
			},
		}, validParts[1])
		assert.Equal(t, map[string]any{
			"fileData": map[string]any{
				"mimeType": "image/jpeg",
				"fileUri":  "https://files.example.test/hero.jpg",
			},
		}, validParts[2])

		assert.True(t, influencerContentHasVideo([]map[string]any{
			{"type": "file_uri", "file_uri": "https://files.example.test/clip.mp4", "mime_type": "video/mp4"},
		}))
		assert.False(t, influencerContentHasVideo([]map[string]any{
			{"type": "file_uri", "file_uri": "https://files.example.test/hero.jpg", "mime_type": "image/jpeg"},
		}))

		for _, badBlock := range []map[string]any{
			{"type": "file_uri", "file_uri": "http://files.example.test/clip.mp4", "mime_type": "video/mp4"},
			{"type": "file_uri", "file_uri": "https://user:pass@files.example.test/clip.mp4", "mime_type": "video/mp4"},
			{"type": "file_uri", "file_uri": "https://:443/clip.mp4", "mime_type": "video/mp4"},
			{"type": "file_uri", "file_uri": "https://files.example.test/doc.pdf", "mime_type": "application/pdf"},
		} {
			_, err := influencerMotionNativeParts([]map[string]any{badBlock})
			assert.Error(t, err)
		}
	})
}

func TestInfluencerPlannerMultiModelAndThinkingLevelResolution(t *testing.T) {
	t.Run("parses ordered deduplicated model lists with env precedence", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, " gemini-helium , gemini-4-neon, , gemini-helium, gemini-4-hydrogen ")
		t.Setenv(influencerMotionPlannerModelEnv, "")
		t.Setenv(influencerRecreatePlannerModelEnv, "gemini-4-neon, gemini-4-carbon")
		t.Setenv(influencerObjectSwapPlannerModelEnv, "")
		t.Setenv(tiktokToolAIModelEnv, "")

		expected := []string{"gemini-helium", "gemini-4-neon", "gemini-4-hydrogen"}
		assert.Equal(t, expected, ResolveInfluencerMotionPlannerModels())
		assert.Equal(t, "gemini-helium", ResolveInfluencerMotionPlannerModel())
		assert.Equal(t, []string{"gemini-4-neon", "gemini-4-carbon"}, ResolveInfluencerRecreatePlannerModels())
		assert.Equal(t, "gemini-4-neon", ResolveInfluencerRecreatePlannerModel())
		assert.Equal(t, expected, ResolveInfluencerObjectSwapPlannerModels())
		assert.Equal(t, "gemini-helium", ResolveInfluencerObjectSwapPlannerModel())
		assert.Equal(t, expected, ResolveTikTokToolAIModels())
		assert.Equal(t, "gemini-helium", ResolveTikTokToolAIModel())

		t.Setenv(influencerMotionPlannerModelEnv, " , , ")
		assert.Equal(t, expected, ResolveInfluencerMotionPlannerModels())
	})

	t.Run("resolves per-model thinking level overrides safely", func(t *testing.T) {
		cases := []struct {
			name     string
			env      string
			upstream string
			logical  string
			want     string
		}{
			{name: "unset defaults to low", env: "", upstream: "gemini-helium", logical: "gemini-helium", want: "low"},
			{name: "bare valid default", env: "medium", upstream: "gemini-4-neon", logical: "gemini-4-neon", want: "medium"},
			{name: "per-model override keeps others low", env: "gemini-helium=high", upstream: "gemini-helium", logical: "gemini-helium", want: "high"},
			{name: "non-matching model falls back to low", env: "gemini-helium=high", upstream: "gemini-4-neon", logical: "gemini-4-neon", want: "low"},
			{name: "upstream mapped id beats logical alias", env: "gemini-helium=high,gemini-4-helium=medium", upstream: "gemini-4-helium", logical: "gemini-helium", want: "medium"},
			{name: "bare default plus override", env: "high,gemini-4-neon=low", upstream: "gemini-4-neon", logical: "gemini-4-neon", want: "low"},
			{name: "minimal and xhigh supported", env: "gemini-helium=xhigh,gemini-4-neon=minimal", upstream: "gemini-helium", logical: "gemini-helium", want: "xhigh"},
			{name: "valid entry followed by invalid entry keeps valid", env: "gemini-helium=high,gemini-helium=ultra", upstream: "gemini-helium", logical: "gemini-helium", want: "high"},
			{name: "invalid entries ignored", env: "bogus,gemini-helium=ultra,=high", upstream: "gemini-helium", logical: "gemini-helium", want: "low"},
			{name: "case insensitive matching", env: "Gemini-Helium=HIGH", upstream: "gemini-helium", logical: "gemini-helium", want: "high"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Setenv(influencerPlannerThinkingLevelEnv, tc.env)
				assert.Equal(t, tc.want, resolveInfluencerPlannerThinkingLevel(tc.upstream, tc.logical))
			})
		}
	})
}

func TestInfluencerPlannerMultiModelFailover(t *testing.T) {
	readThinkingLevel := func(r *http.Request) (string, error) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return "", err
		}
		var body map[string]any
		if err := common.Unmarshal(raw, &body); err != nil {
			return "", err
		}
		genCfg, ok := body["generationConfig"].(map[string]any)
		if !ok {
			return "", fmt.Errorf("missing generationConfig")
		}
		thinkCfg, ok := genCfg["thinkingConfig"].(map[string]any)
		if !ok {
			return "", fmt.Errorf("missing thinkingConfig")
		}
		level, _ := thinkCfg["thinkingLevel"].(string)
		return level, nil
	}

	t.Run("fails over across ordered models and equal-priority channels with per-model thinking level", func(t *testing.T) {
		stubPlannerSyncHealthHooks(t, false)
		t.Setenv(influencerPlannerThinkingLevelEnv, "gemini-helium=high")

		var calls []string
		ch1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			level, err := readThinkingLevel(r)
			assert.NoError(t, err)
			calls = append(calls, r.URL.Path+"|"+level)
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"rate limited"}}`)
		}))
		defer ch1.Close()
		ch2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			level, err := readThinkingLevel(r)
			assert.NoError(t, err)
			calls = append(calls, r.URL.Path+"|"+level)
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"message":"temporarily unavailable"}}`)
		}))
		defer ch2.Close()
		ch3 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			level, err := readThinkingLevel(r)
			assert.NoError(t, err)
			calls = append(calls, r.URL.Path+"|"+level)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer ch3.Close()

		p120 := int64(120)
		p90 := int64(90)
		line1 := plannerLine(1, ch1.URL, "k1")
		line1.Priority = &p120
		line2 := plannerLine(2, ch2.URL, "k2")
		line2.Priority = &p120
		line3 := plannerLine(3, ch3.URL, "k3")
		line3.Priority = &p90

		byModel := map[string][]*model.Channel{
			"gemini-helium": {line1},
			"gemini-4-neon": {line2, line3},
		}
		session := newInfluencerPlannerSession()
		ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:          "gemini-helium",
			FallbackModels: []string{"gemini-4-neon"},
			Group:          "inf-planner-multimodal",
			MaxRoutes:      influencerMotionPlannerMaxRoutes,
			Protocol:       influencerPlannerProtocolGeminiNative,
			System:         "sys",
			Content:        []map[string]any{{"type": "text", "text": "hello"}},
			Session:        session,
			SelectChannel: func(_, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel(byModel[modelName], retry, filters), nil
			},
			LogPrefix: "multi-model failover",
		})
		require.NoError(t, err)
		assert.Equal(t, "gemini-4-neon", ex.Model)
		assert.Equal(t, 3, ex.ChannelID)
		assert.Equal(t, "planned answer", ex.Text)
		assert.Equal(t, []string{
			"/v1beta/models/gemini-helium:generateContent|high",
			"/v1beta/models/gemini-4-neon:generateContent|low",
			"/v1beta/models/gemini-4-neon:generateContent|low",
		}, calls)

		traces := session.snapshotTraces()
		require.Len(t, traces, 3)
		assert.Equal(t, "gemini-helium", traces[0].Model)
		assert.Equal(t, 1, traces[0].ChannelID)
		assert.Equal(t, "gemini-4-neon", traces[1].Model)
		assert.Equal(t, 2, traces[1].ChannelID)
		assert.Equal(t, "gemini-4-neon", traces[2].Model)
		assert.Equal(t, 3, traces[2].ChannelID)
	})

	t.Run("preserves primary sentinel error when fallback selection fails", func(t *testing.T) {
		stubPlannerSyncHealthHooks(t, false)
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer badSrv.Close()

		line1 := plannerLine(1, badSrv.URL, "k1")
		_, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:          "gemini-helium",
			FallbackModels: []string{"gemini-4-neon"},
			Group:          "inf-planner-multimodal",
			MaxRoutes:      2,
			Protocol:       influencerPlannerProtocolGeminiNative,
			System:         "sys",
			Content:        []map[string]any{{"type": "text", "text": "hello"}},
			UserSafeErrors: true,
			SelectChannel: func(_, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				if modelName == "gemini-helium" {
					return selectTestPlannerChannel([]*model.Channel{line1}, retry, filters), nil
				}
				return nil, fmt.Errorf("no channel for %s", modelName)
			},
			Check: func(influencerPlannerExchange) error {
				return ErrInfluencerRecreateVideoUnobserved
			},
			LogPrefix: "preserve sentinel err",
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInfluencerRecreateVideoUnobserved)

		_, err = influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:          "gemini-helium",
			FallbackModels: []string{"gemini-4-neon"},
			Group:          "inf-planner-multimodal",
			MaxRoutes:      4,
			Protocol:       influencerPlannerProtocolGeminiNative,
			System:         "sys",
			Content:        []map[string]any{{"type": "text", "text": "hello"}},
			UserSafeErrors: true,
			SelectChannel: func(_, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				if modelName == "gemini-helium" {
					return selectTestPlannerChannel([]*model.Channel{line1}, retry, filters), nil
				}
				return nil, fmt.Errorf("no channel for %s", modelName)
			},
			Check: func(influencerPlannerExchange) error {
				return ErrInfluencerRecreateImageUnobserved
			},
			LogPrefix: "preserve image sentinel err",
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrInfluencerRecreateImageUnobserved)
	})

	t.Run("zero-id equal-priority channels isolate routeKey by model in shared session", func(t *testing.T) {
		stubPlannerSyncHealthHooks(t, false)
		failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"rate limited"}}`)
		}))
		defer failSrv.Close()
		okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer okSrv.Close()

		p120 := int64(120)
		line1 := plannerLine(0, failSrv.URL, "k1")
		line1.Priority = &p120
		line2 := plannerLine(0, okSrv.URL, "k2")
		line2.Priority = &p120
		byModel := map[string][]*model.Channel{
			"gemini-helium": {line1},
			"gemini-4-neon": {line2},
		}
		session := newInfluencerPlannerSession()
		ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:          "gemini-helium",
			FallbackModels: []string{"gemini-4-neon"},
			Group:          "inf-planner-multimodal",
			MaxRoutes:      2,
			Protocol:       influencerPlannerProtocolGeminiNative,
			System:         "sys",
			Content:        []map[string]any{{"type": "text", "text": "hello"}},
			Session:        session,
			SelectChannel: func(_, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel(byModel[modelName], retry, filters), nil
			},
			LogPrefix: "zero-id model routeKey",
		})
		require.NoError(t, err)
		assert.Equal(t, "gemini-4-neon", ex.Model)
		assert.True(t, session.isFailed(influencerPlannerRouteKey{group: "inf-planner-multimodal", model: "gemini-helium", priority: 120}))
		assert.True(t, session.isFailed(influencerPlannerRouteKey{group: "inf-planner-multimodal", priority: 120}))
		assert.False(t, session.isFailed(influencerPlannerRouteKey{group: "inf-planner-multimodal", model: "gemini-4-neon", priority: 120}))
	})

	t.Run("skips unavailable primary model without consuming attempt budget", func(t *testing.T) {
		stubPlannerSyncHealthHooks(t, false)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer srv.Close()

		line2 := plannerLine(2, srv.URL, "k2")
		ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:          "gemini-helium",
			FallbackModels: []string{"gemini-4-neon"},
			Group:          "inf-planner-multimodal",
			MaxRoutes:      1,
			Protocol:       influencerPlannerProtocolGeminiNative,
			System:         "sys",
			Content:        []map[string]any{{"type": "text", "text": "hello"}},
			SelectChannel: func(_, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				if modelName == "gemini-helium" {
					return nil, fmt.Errorf("no channel for %s", modelName)
				}
				return selectTestPlannerChannel([]*model.Channel{line2}, retry, filters), nil
			},
			LogPrefix: "skip unavailable primary",
		})
		require.NoError(t, err)
		assert.Equal(t, "gemini-4-neon", ex.Model)
		assert.Equal(t, 2, ex.ChannelID)
	})

	t.Run("falls back when primary reply fails validator check", func(t *testing.T) {
		stubPlannerSyncHealthHooks(t, false)
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"bad"}]},"finishReason":"STOP"}]}`)
		}))
		defer badSrv.Close()
		goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer goodSrv.Close()

		byModel := map[string][]*model.Channel{
			"gemini-helium": {plannerLine(1, badSrv.URL, "k1")},
			"gemini-4-neon": {plannerLine(2, goodSrv.URL, "k2")},
		}
		ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:          "gemini-helium",
			FallbackModels: []string{"gemini-4-neon"},
			Group:          "inf-planner-multimodal",
			MaxRoutes:      2,
			Protocol:       influencerPlannerProtocolGeminiNative,
			System:         "sys",
			Content:        []map[string]any{{"type": "text", "text": "hello"}},
			SelectChannel: func(_, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel(byModel[modelName], retry, filters), nil
			},
			Check: func(ex influencerPlannerExchange) error {
				if ex.Text != "planned answer" {
					return fmt.Errorf("unexpected reply")
				}
				return nil
			},
			LogPrefix: "validator fallback",
		})
		require.NoError(t, err)
		assert.Equal(t, "gemini-4-neon", ex.Model)
		assert.Equal(t, 2, ex.ChannelID)
	})

	t.Run("fails closed on non-handoff HTTP 400 without calling fallback model", func(t *testing.T) {
		stubPlannerSyncHealthHooks(t, false)
		var fallbackCalled bool
		primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"invalid request"}}`)
		}))
		defer primarySrv.Close()
		fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			fallbackCalled = true
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer fallbackSrv.Close()

		byModel := map[string][]*model.Channel{
			"gemini-helium": {plannerLine(1, primarySrv.URL, "k1")},
			"gemini-4-neon": {plannerLine(2, fallbackSrv.URL, "k2")},
		}
		_, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:          "gemini-helium",
			FallbackModels: []string{"gemini-4-neon"},
			Group:          "inf-planner-multimodal",
			MaxRoutes:      2,
			Protocol:       influencerPlannerProtocolGeminiNative,
			System:         "sys",
			Content:        []map[string]any{{"type": "text", "text": "hello"}},
			SelectChannel: func(_, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel(byModel[modelName], retry, filters), nil
			},
			LogPrefix: "fail closed 400",
		})
		require.Error(t, err)
		assert.False(t, fallbackCalled)
	})

	t.Run("caller wrappers forward configured fallback models", func(t *testing.T) {
		stubPlannerSyncHealthHooks(t, false)
		t.Setenv(influencerPlannerModelEnv, "gemini-helium,gemini-4-neon")
		t.Setenv(influencerPlannerGroupEnv, "inf-planner-multimodal")
		t.Setenv(tiktokToolAIModelEnv, "")
		t.Setenv(tiktokToolAIGroupEnv, "inf-planner-multimodal")
		t.Setenv(influencerPlannerThinkingLevelEnv, "gemini-helium=high")

		var gotModels []string
		primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			level, err := readThinkingLevel(r)
			assert.NoError(t, err)
			gotModels = append(gotModels, r.URL.Path+"|"+level)
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"rate limited"}}`)
		}))
		defer primarySrv.Close()
		fallbackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			level, err := readThinkingLevel(r)
			assert.NoError(t, err)
			gotModels = append(gotModels, r.URL.Path+"|"+level)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"parts":[{"text":"{\"ok\":true}"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":500,"promptTokensDetails":[{"modality":"IMAGE","tokenCount":500}]}}`)
		}))
		defer fallbackSrv.Close()

		byModel := map[string][]*model.Channel{
			"gemini-helium": {plannerLine(1, primarySrv.URL, "k1")},
			"gemini-4-neon": {plannerLine(2, fallbackSrv.URL, "k2")},
		}
		selector := func(_, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
			return selectTestPlannerChannel(byModel[modelName], retry, filters), nil
		}
		prevMotionSel := influencerMotionSelectChannel
		prevRecreateSel := influencerRecreateSelectChannel
		t.Cleanup(func() {
			influencerMotionSelectChannel = prevMotionSel
			influencerRecreateSelectChannel = prevRecreateSel
		})
		influencerMotionSelectChannel = selector
		influencerRecreateSelectChannel = selector

		textContent := []map[string]any{{"type": "text", "text": "hello"}}

		gotModels = nil
		out, err := influencerMotionChatViaChannel(context.Background(), "sys", textContent, nil, newInfluencerMotionPlanSession())
		require.NoError(t, err)
		assert.Equal(t, `{"ok":true}`, out)
		assert.Equal(t, []string{
			"/v1beta/models/gemini-helium:generateContent|high",
			"/v1beta/models/gemini-4-neon:generateContent|low",
		}, gotModels)

		gotModels = nil
		out, err = influencerRecreateChatViaChannel(context.Background(), "sys", textContent, 256, nil, newInfluencerRecreatePlanSession())
		require.NoError(t, err)
		assert.Equal(t, `{"ok":true}`, out)
		assert.Equal(t, []string{
			"/v1beta/models/gemini-helium:generateContent|high",
			"/v1beta/models/gemini-4-neon:generateContent|low",
		}, gotModels)

		gotModels = nil
		swapRes, err := influencerObjectSwapChatViaChannel(context.Background(), "sys", textContent)
		require.NoError(t, err)
		assert.Equal(t, "gemini-4-neon", swapRes.Trace.Model)
		assert.Equal(t, []string{
			"/v1beta/models/gemini-helium:generateContent|high",
			"/v1beta/models/gemini-4-neon:generateContent|low",
		}, gotModels)

		gotModels = nil
		out, err = tiktokToolAIChatViaChannel(context.Background(), ResolveTikTokToolAIModel(), "inf-planner-multimodal", "sys", "hello", nil)
		require.NoError(t, err)
		assert.Equal(t, `{"ok":true}`, out)
		assert.Equal(t, []string{
			"/v1beta/models/gemini-helium:generateContent|high",
			"/v1beta/models/gemini-4-neon:generateContent|low",
		}, gotModels)

		gotModels = nil
		_, err = tiktokToolAIChatViaChannel(context.Background(), "gemini-helium-explicit", "inf-planner-multimodal", "sys", "hello", nil)
		require.Error(t, err)
		assert.Empty(t, gotModels)
	})
}

func TestInfluencerPlannerMixedProtocolFailoverAndMaxRoutes(t *testing.T) {
	assert.Equal(t, 8, influencerMotionPlannerMaxRoutes)

	t.Run("gemini native channel fails over to openai-compatible channel with json response_format", func(t *testing.T) {
		var nativeCalls int
		var oaiPath string
		var oaiBody map[string]any
		nativeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nativeCalls++
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"message":"upstream down"}}`)
		}))
		defer nativeSrv.Close()
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			oaiPath = r.URL.Path
			raw, _ := io.ReadAll(r.Body)
			_ = common.Unmarshal(raw, &oaiBody)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":"chatcmpl-1","choices":[{"finish_reason":"stop","message":{"content":"{\"ok\":true}"}}],"usage":{"prompt_tokens":440,"completion_tokens":12,"total_tokens":452}}`)
		}))
		defer oaiSrv.Close()

		p120 := int64(120)
		p60 := int64(60)
		chNative := plannerLine(p120, nativeSrv.URL, "k1")
		chNative.Id = 1
		chNative.Type = constant.ChannelTypeSub2API
		chOpenAI := plannerLine(p60, oaiSrv.URL, "k2")
		chOpenAI.Id = 2
		chOpenAI.Type = constant.ChannelTypeOpenAI

		assert.Equal(t, influencerPlannerProtocolOpenAIChat, influencerPlannerProtocolForChannel("gemini-4-neon", chOpenAI))
		assert.Equal(t, influencerPlannerProtocolGeminiNative, influencerPlannerProtocolForChannel("gemini-4-neon", chNative))

		lines := []*model.Channel{chNative, chOpenAI}
		ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:            "gemini-4-neon",
			Group:            "inf-planner-multimodal",
			MaxRoutes:        influencerMotionPlannerMaxRoutes,
			Protocol:         influencerPlannerProtocolGeminiNative,
			ResponseMIMEType: "application/json",
			System:           "sys",
			Content: []map[string]any{
				{"type": "text", "text": "inspect"},
				{"type": "file", "file": map[string]any{"filename": "ref.mp4", "file_data": "data:video/mp4;base64,VklERU8="}},
			},
			Session: newInfluencerPlannerSession(),
			SelectChannel: func(_, _ string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel(lines, retry, filters), nil
			},
			LogPrefix: "mixed protocol failover",
		})
		require.NoError(t, err)
		assert.Equal(t, 1, nativeCalls)
		assert.Equal(t, "/v1/chat/completions", oaiPath)
		assert.Equal(t, string(influencerPlannerProtocolOpenAIChat), ex.Transport)
		assert.Equal(t, 2, ex.ChannelID)
		assert.Equal(t, `{"ok":true}`, ex.Text)
		rf, ok := oaiBody["response_format"].(map[string]any)
		require.True(t, ok)
		assert.Equal(t, "json_object", rf["type"])
	})

	t.Run("max routes traverses more than four channels across three models", func(t *testing.T) {
		var calls int
		failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":{"message":"down"}}`)
		}))
		defer failSrv.Close()
		okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer okSrv.Close()

		p := int64(100)
		makeLine := func(id int, url string) *model.Channel {
			ch := plannerLine(p, url, "k")
			ch.Id = id
			ch.Type = constant.ChannelTypeSub2API
			return ch
		}
		byModel := map[string][]*model.Channel{
			"gemini-helium":     {makeLine(1, failSrv.URL), makeLine(2, failSrv.URL)},
			"gemini-4-hydrogen": {makeLine(3, failSrv.URL), makeLine(4, failSrv.URL)},
			"gemini-4-neon":     {makeLine(5, failSrv.URL), makeLine(6, okSrv.URL)},
		}
		ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:          "gemini-helium",
			FallbackModels: []string{"gemini-4-hydrogen", "gemini-4-neon"},
			Group:          "inf-planner-multimodal",
			MaxRoutes:      influencerMotionPlannerMaxRoutes,
			Protocol:       influencerPlannerProtocolGeminiNative,
			System:         "sys",
			Content:        []map[string]any{{"type": "text", "text": "hello"}},
			Session:        newInfluencerPlannerSession(),
			SelectChannel: func(_, modelName string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel(byModel[modelName], retry, filters), nil
			},
			LogPrefix: "three model six line failover",
		})
		require.NoError(t, err)
		assert.Equal(t, 6, calls)
		assert.Equal(t, 6, ex.ChannelID)
		assert.Equal(t, "gemini-4-neon", ex.Model)
	})

	t.Run("skips openai_chat channel without dialing for file_uri media input", func(t *testing.T) {
		disabled := stubPlannerSyncHealthHooks(t, true)
		var oaiCalls, nativeCalls int
		oaiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			oaiCalls++
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer oaiSrv.Close()
		nativeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nativeCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, plannerNativeSuccess)
		}))
		defer nativeSrv.Close()

		p90, p60 := int64(90), int64(60)
		chOpenAI := plannerLine(p90, oaiSrv.URL, "k1")
		chOpenAI.Id = 1
		chOpenAI.Type = constant.ChannelTypeOpenAI
		chNative := plannerLine(p60, nativeSrv.URL, "k2")
		chNative.Id = 2
		chNative.Type = constant.ChannelTypeSub2API

		lines := []*model.Channel{chOpenAI, chNative}
		ex, err := influencerPlannerDispatch(context.Background(), influencerPlannerDispatchConfig{
			Model:     "gemini-4-neon",
			Group:     "inf-planner-multimodal",
			MaxRoutes: influencerMotionPlannerMaxRoutes,
			Protocol:  influencerPlannerProtocolGeminiNative,
			System:    "sys",
			Content: []map[string]any{
				{"type": "text", "text": "inspect"},
				{"type": "file_uri", "file_uri": "https://generativelanguage.googleapis.com/v1beta/files/abc", "mime_type": "video/mp4"},
			},
			Session: newInfluencerPlannerSession(),
			SelectChannel: func(_, _ string, retry int, filters []appdto.ChannelFilter) (*model.Channel, error) {
				return selectTestPlannerChannel(lines, retry, filters), nil
			},
			LogPrefix: "file_uri skip openai_chat",
		})
		require.NoError(t, err)
		assert.Equal(t, 0, oaiCalls)
		assert.Equal(t, 1, nativeCalls)
		assert.Empty(t, *disabled)
		assert.Equal(t, string(influencerPlannerProtocolGeminiNative), ex.Transport)
		assert.Equal(t, 2, ex.ChannelID)
		assert.Equal(t, "planned answer", ex.Text)
	})
}
