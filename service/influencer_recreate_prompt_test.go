package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	appdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func influencerRecreateTestClip(t *testing.T, seconds int) []byte {
	t.Helper()
	return influencerRecreateTestMedia(t, seconds, "mp4", false, "28", "480x854")
}

func influencerRecreateTestMedia(t *testing.T, seconds int, container string, withAudio bool, crf, size string) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not available")
	}
	ext := ".mp4"
	if container == "mov" {
		ext = ".mov"
	}
	path := filepath.Join(t.TempDir(), "clip"+ext)
	args := []string{
		"-nostdin", "-v", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=s=" + size + ":r=24",
	}
	if withAudio {
		args = append(args, "-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100")
	}
	args = append(args, "-t", itoa(seconds), "-c:v", "libx264", "-crf", crf, "-pix_fmt", "yuv420p", "-threads", "1")
	if withAudio {
		args = append(args, "-c:a", "aac", "-b:a", "64k")
	} else {
		args = append(args, "-an")
	}
	args = append(args, path)
	output, err := exec.Command("ffmpeg", args...).CombinedOutput()
	require.NoError(t, err, string(output))
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := make([]byte, 0, 4)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}

type proxyProbeSummary struct {
	Container   string
	VideoCodec  string
	AudioCodec  string
	SampleRatio string
	DurationSec float64
}

func probeClipBytes(t *testing.T, video []byte) proxyProbeSummary {
	t.Helper()
	path := filepath.Join(t.TempDir(), "probed.mp4")
	require.NoError(t, os.WriteFile(path, video, 0o600))
	raw, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=format_name,duration:stream=codec_type,codec_name,sample_aspect_ratio", "-of", "json", path).CombinedOutput()
	require.NoError(t, err, string(raw))
	var parsed struct {
		Format struct {
			Name     string `json:"format_name"`
			Duration string `json:"duration"`
		} `json:"format"`
		Streams []struct {
			Kind        string `json:"codec_type"`
			Codec       string `json:"codec_name"`
			SampleRatio string `json:"sample_aspect_ratio"`
		} `json:"streams"`
	}
	require.NoError(t, common.Unmarshal(raw, &parsed))
	dur, err := strconv.ParseFloat(strings.TrimSpace(parsed.Format.Duration), 64)
	require.NoError(t, err)
	summary := proxyProbeSummary{Container: parsed.Format.Name, DurationSec: dur}
	for _, s := range parsed.Streams {
		switch s.Kind {
		case "video":
			summary.VideoCodec = s.Codec
			summary.SampleRatio = s.SampleRatio
		case "audio":
			summary.AudioCodec = s.Codec
		}
	}
	return summary
}

func recreateLine(priority int64, baseURL, key string) *model.Channel {
	weight := uint(0)
	return &model.Channel{
		Id:       int(priority),
		Type:     constant.ChannelTypeOpenAI,
		Name:     "recreate planner fixture",
		Key:      key,
		BaseURL:  &baseURL,
		Priority: &priority,
		Weight:   &weight,
		Status:   common.ChannelStatusEnabled,
	}
}

func stubRecreateLines(t *testing.T, expectedGroup string, lines []*model.Channel) *[]int {
	t.Helper()
	previous := influencerRecreateSelectChannel
	t.Cleanup(func() { influencerRecreateSelectChannel = previous })
	var mu sync.Mutex
	attempts := make([]int, 0)
	influencerRecreateSelectChannel = func(group, modelName string, retry int, _ []appdto.ChannelFilter) (*model.Channel, error) {
		assert.Equal(t, expectedGroup, group)
		assert.Equal(t, ResolveInfluencerRecreatePlannerModel(), modelName)
		mu.Lock()
		attempts = append(attempts, retry)
		mu.Unlock()
		if retry >= len(lines) {
			return nil, nil
		}
		return lines[retry], nil
	}
	return &attempts
}

func recreateTestPromptContent() []map[string]any {
	return []map[string]any{
		{"type": "text", "text": "analyze clip"},
		{"type": "file", "file": map[string]any{
			"filename":  "reference.mp4",
			"file_data": "data:video/mp4;base64," + base64.StdEncoding.EncodeToString([]byte("mp4-bytes")),
		}},
	}
}

// Small H.264 MP4 clips stay un-transcoded with duration and audio state intact.
func TestInfluencerRecreatePrepareClipFollowsClip(t *testing.T) {
	for _, seconds := range []int{5, 6, 15, 30} {
		t.Run(itoa(seconds)+"s", func(t *testing.T) {
			raw := influencerRecreateTestClip(t, seconds)
			clip, err := influencerRecreatePrepareClip(context.Background(), raw)
			require.NoError(t, err)
			assert.Equal(t, seconds, clip.DurationSec)
			assert.InDelta(t, float64(seconds), clip.ReferenceSeconds, 0.2)
			assert.False(t, clip.ProxyTranscoded)
			assert.False(t, clip.HasAudio)
			assert.Equal(t, raw, clip.Video)
		})
	}

	withAudio := influencerRecreateTestMedia(t, 5, "mp4", true, "28", "480x854")
	clip, err := influencerRecreatePrepareClip(context.Background(), withAudio)
	require.NoError(t, err)
	assert.True(t, clip.HasAudio)
	assert.False(t, clip.ProxyTranscoded)
	assert.Equal(t, withAudio, clip.Video)
}

// Non-MP4 inputs and MP4 inputs above the inline ceiling transcode into a
// bounded MP4 proxy that preserves duration and audio.
func TestInfluencerRecreatePrepareClipTranscodesNonMP4OrLargeVideo(t *testing.T) {
	t.Run("mov container forces audio-preserving mp4 proxy", func(t *testing.T) {
		movBytes := influencerRecreateTestMedia(t, 5, "mov", true, "28", "480x854")
		clip, err := influencerRecreatePrepareClip(context.Background(), movBytes)
		require.NoError(t, err)
		assert.Equal(t, 5, clip.DurationSec)
		assert.True(t, clip.HasAudio)
		assert.True(t, clip.ProxyTranscoded)
		assert.True(t, bytes.Contains(clip.Video, []byte("ftyp")), "proxy should be an ISO BMFF mp4")

		meta := probeClipBytes(t, clip.Video)
		assert.Contains(t, meta.Container, "mp4")
		assert.Equal(t, "h264", meta.VideoCodec)
		assert.Equal(t, "aac", meta.AudioCodec)
		assert.Equal(t, "1:1", meta.SampleRatio)
		assert.InDelta(t, 5.0, meta.DurationSec, 0.25)
	})

	t.Run("mp4 exceeding inline threshold triggers proxy transcode", func(t *testing.T) {
		largeMP4 := influencerRecreateTestMedia(t, 5, "mp4", true, "10", "720x1280")
		previous := influencerRecreateInlineVideoMaxBytes
		influencerRecreateInlineVideoMaxBytes = int64(len(largeMP4) - 1)
		t.Cleanup(func() { influencerRecreateInlineVideoMaxBytes = previous })

		clip, err := influencerRecreatePrepareClip(context.Background(), largeMP4)
		require.NoError(t, err)
		assert.Equal(t, 5, clip.DurationSec)
		assert.True(t, clip.HasAudio)
		assert.True(t, clip.ProxyTranscoded)
		assert.Less(t, len(clip.Video), len(largeMP4))

		meta := probeClipBytes(t, clip.Video)
		assert.Contains(t, meta.Container, "mp4")
		assert.Equal(t, "h264", meta.VideoCodec)
		assert.Equal(t, "aac", meta.AudioCodec)
		assert.Equal(t, "1:1", meta.SampleRatio)
		assert.InDelta(t, 5.0, meta.DurationSec, 0.25)
	})

	t.Run("no-audio mov transcodes cleanly without fabricating audio", func(t *testing.T) {
		movSilent := influencerRecreateTestMedia(t, 5, "mov", false, "28", "480x854")
		clip, err := influencerRecreatePrepareClip(context.Background(), movSilent)
		require.NoError(t, err)
		assert.Equal(t, 5, clip.DurationSec)
		assert.False(t, clip.HasAudio)
		assert.True(t, clip.ProxyTranscoded)

		meta := probeClipBytes(t, clip.Video)
		assert.Contains(t, meta.Container, "mp4")
		assert.Equal(t, "h264", meta.VideoCodec)
		assert.Empty(t, meta.AudioCodec)
		assert.Equal(t, "1:1", meta.SampleRatio)
	})

	t.Run("pass-2 compression and oversized proxy rejection", func(t *testing.T) {
		largeMP4 := influencerRecreateTestMedia(t, 5, "mp4", true, "10", "720x1280")
		prevInline := influencerRecreateInlineVideoMaxBytes
		prevProxy := influencerRecreateProxyMaxBytes
		// Force pass 1 output above inline threshold to exercise pass 2 compression.
		influencerRecreateInlineVideoMaxBytes = 1024
		t.Cleanup(func() {
			influencerRecreateInlineVideoMaxBytes = prevInline
			influencerRecreateProxyMaxBytes = prevProxy
		})

		clip, err := influencerRecreatePrepareClip(context.Background(), largeMP4)
		require.NoError(t, err)
		assert.True(t, clip.ProxyTranscoded)
		assert.True(t, clip.HasAudio)
		assert.Less(t, len(clip.Video), len(largeMP4))

		// Tightening proxy ceiling below pass-2 output must fail clearly.
		influencerRecreateProxyMaxBytes = int64(len(clip.Video) - 1)
		_, err = influencerRecreatePrepareClip(context.Background(), largeMP4)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "体积过大")
	})
}

func TestInfluencerRecreatePrepareClipBounds(t *testing.T) {
	_, err := influencerRecreatePrepareClip(context.Background(), influencerRecreateTestClip(t, 4))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "至少")

	_, err = influencerRecreatePrepareClip(context.Background(), influencerRecreateTestClip(t, 31))
	require.Error(t, err)
}

func TestInfluencerRecreatePrepareClipRejectsBrokenBytes(t *testing.T) {
	_, err := influencerRecreatePrepareClip(context.Background(), []byte("not a video"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "无法解析")
}

// The analysis turn must send the inline reference MP4 directly (with no keyframe
// extraction) and pass the configured OpenAI completion token ceiling.
func TestInfluencerRecreateAnalyseVideoSendsInlineVideo(t *testing.T) {
	original := InfluencerRecreateChat
	t.Cleanup(func() { InfluencerRecreateChat = original })

	var captured []map[string]any
	var capturedMaxTokens int
	InfluencerRecreateChat = func(_ context.Context, _ string, content []map[string]any, maxTokens int, check func(string) error, _ *influencerRecreatePlanSession) (string, error) {
		captured = content
		capturedMaxTokens = maxTokens
		reply := `{"shots":[{"shot_id":"S01","start_s":0,"end_s":4.0,"narrative_job":"hook"}]}`
		if check != nil {
			require.NoError(t, check(reply))
		}
		return reply, nil
	}

	raw := []byte("synthetic-mp4-payload")
	clip := influencerRecreateClip{
		DurationSec:      8,
		ReferenceSeconds: 7.6,
		Video:            raw,
		HasAudio:         true,
	}
	_, err := influencerRecreateAnalyseVideo(context.Background(), clip, InfluencerRecreatePlanInput{UserPrompt: "换我的产品"}, newInfluencerRecreatePlanSession())
	require.NoError(t, err)
	assert.Equal(t, influencerRecreateAnalysisMaxTokens, capturedMaxTokens)

	var fileBlock map[string]any
	var textJoined strings.Builder
	for _, block := range captured {
		assert.NotEqual(t, "image_url", block["type"], "video analysis must send native video instead of keyframes")
		if block["type"] == "file" {
			fileBlock, _ = block["file"].(map[string]any)
		}
		if text, ok := block["text"].(string); ok {
			textJoined.WriteString(text)
		}
	}
	require.NotNil(t, fileBlock, "expected an inline MP4 file block")
	assert.Equal(t, "reference.mp4", fileBlock["filename"])
	assert.Equal(t, "data:video/mp4;base64,"+base64.StdEncoding.EncodeToString(raw), fileBlock["file_data"])
	assert.Contains(t, textJoined.String(), "含音轨")
	assert.Contains(t, textJoined.String(), "7.6 秒")
	assert.Contains(t, textJoined.String(), "目标时长：8 秒")
}

func TestInfluencerRecreateChatViaChannelGeminiNativeDefault(t *testing.T) {
	assert.Equal(t, "gemini-4-hydrogen", InfluencerRecreatePlannerModel)
	assert.Equal(t, "gemini-4-multimodal", InfluencerRecreatePlannerDefaultGroup)

	var path, auth, apiKeyHeader string
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		auth = r.Header.Get("Authorization")
		apiKeyHeader = r.Header.Get("x-goog-api-key")
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, common.Unmarshal(raw, &body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"{\"shots\":[{\"shot_id\":\"S01\"}]}"}]},"finishReason":"STOP"}]}`)
	}))
	defer server.Close()

	line := recreateLine(100, server.URL, "secret-gemini-key")
	mapping := `{"gemini-4-hydrogen":"gemini-4-hydrogen-mapped"}`
	line.ModelMapping = &mapping
	stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{line})

	reply, err := influencerRecreateChatViaChannel(context.Background(), "system rules", recreateTestPromptContent(), 1234, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, `{"shots":[{"shot_id":"S01"}]}`, reply)
	assert.Equal(t, "/v1beta/models/gemini-4-hydrogen-mapped:generateContent", path)
	assert.Equal(t, "Bearer secret-gemini-key", auth)
	assert.Equal(t, "secret-gemini-key", apiKeyHeader)
	contents, _ := body["contents"].([]any)
	require.Len(t, contents, 1)
	parts, _ := contents[0].(map[string]any)["parts"].([]any)
	require.Len(t, parts, 2)
	assert.Equal(t, "video/mp4", parts[1].(map[string]any)["inlineData"].(map[string]any)["mimeType"])

	t.Run("sanitizes transport and HTTP errors on gemini_native default", func(t *testing.T) {
		closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		closedURL := closed.URL
		closed.Close()
		stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{recreateLine(100, closedURL+"?token=secret", "k1")})

		_, err := influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, nil)
		require.Error(t, err)
		assert.NotContains(t, strings.ToLower(err.Error()), "channel")
		assert.NotContains(t, err.Error(), "127.0.0.1")
		assert.NotContains(t, err.Error(), "http://")
		assert.NotContains(t, err.Error(), "secret")

		badServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer badServer.Close()
		stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{recreateLine(100, badServer.URL, "k1")})
		_, err = influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, nil)
		require.Error(t, err)
		assert.NotContains(t, strings.ToLower(err.Error()), "channel")
		assert.NotContains(t, err.Error(), "400")
	})

	t.Run("hands off on 401/403 and stops without replay on MAX_TOKENS on gemini_native", func(t *testing.T) {
		for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
			var hits []string
			primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits = append(hits, "primary")
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"error":{"message":"denied"}}`)
			}))
			defer primary.Close()
			backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits = append(hits, "backup")
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"{\"shots\":[{\"shot_id\":\"S01\"}]}"}]},"finishReason":"STOP"}]}`)
			}))
			defer backup.Close()
			stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{recreateLine(100, primary.URL, "k1"), recreateLine(90, backup.URL, "k2")})

			reply, err := influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, nil)
			require.NoError(t, err)
			assert.Equal(t, `{"shots":[{"shot_id":"S01"}]}`, reply)
			assert.Equal(t, []string{"primary", "backup"}, hits)
		}

		var backupReached bool
		truncated := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"text":"{\"shots\":["}]},"finishReason":"MAX_TOKENS"}]}`)
		}))
		defer truncated.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupReached = true
		}))
		defer backup.Close()
		stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{recreateLine(100, truncated.URL, "k1"), recreateLine(90, backup.URL, "k2")})

		_, err := influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, nil)
		require.Error(t, err)
		assert.False(t, backupReached)
	})
}

func TestInfluencerRecreateChatViaChannelOpenAISSE(t *testing.T) {
	t.Run("SSE stream, headers, /v1 base normalization, mapping, and env group", func(t *testing.T) {
		t.Setenv(influencerRecreatePlannerGroupEnv, "astra-recreate-group")
		t.Setenv(influencerRecreatePlannerModelEnv, "gpt-6.3-astra")
		var path, auth, accept, customHeader, hostHeader, passthroughHeader string
		var body map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path = r.URL.Path
			auth = r.Header.Get("Authorization")
			accept = r.Header.Get("Accept")
			customHeader = r.Header.Get("X-Custom-Auth")
			hostHeader = r.Host
			passthroughHeader = r.Header.Get("X-Forward")
			raw, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.NoError(t, common.Unmarshal(raw, &body))
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, ": keepalive\n\n")
			_, _ = io.WriteString(w, `data: {"id":"chatcmpl-1","choices":[{"delta":{"reasoning_content":"ignored","content":"{\"shots\":"}}]}`+"\n\n")
			_, _ = io.WriteString(w, `data: {"id":"chatcmpl-1","choices":[{"delta":{"content":"[{\"shot_id\":\"S01\"}]}"}}]}`+"\n\n")
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		}))
		defer server.Close()

		line := recreateLine(100, server.URL+"/v1", "secret-astra-key")
		mapping := `{"gpt-6.3-astra":"gpt-6.3-astra-upstream"}`
		headers := `{"X-Custom-Auth":"tok-{api_key}","X-Forward":"{client_header:Authorization}","Host":"override.internal"}`
		line.ModelMapping = &mapping
		line.HeaderOverride = &headers
		stubRecreateLines(t, "astra-recreate-group", []*model.Channel{line})

		reply, err := influencerRecreateChatViaChannel(context.Background(), "system rules", recreateTestPromptContent(), 1234, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, `{"shots":[{"shot_id":"S01"}]}`, reply)
		assert.Equal(t, "/v1/chat/completions", path)
		assert.Equal(t, "Bearer secret-astra-key", auth)
		assert.Equal(t, "text/event-stream, application/json", accept)
		assert.Equal(t, "tok-secret-astra-key", customHeader)
		assert.Equal(t, "override.internal", hostHeader)
		assert.Empty(t, passthroughHeader)

		assert.Equal(t, "gpt-6.3-astra-upstream", body["model"])
		assert.Equal(t, true, body["stream"])
		assert.Equal(t, map[string]any{"include_usage": true}, body["stream_options"])
		assert.EqualValues(t, 1234, body["max_completion_tokens"])
		assert.Equal(t, "low", body["reasoning_effort"])
		assert.NotContains(t, body, "temperature")
		assert.NotContains(t, body, "top_p")
		msgs, _ := body["messages"].([]any)
		require.Len(t, msgs, 2)
		assert.Equal(t, "developer", msgs[0].(map[string]any)["role"])
		assert.Equal(t, "system rules", msgs[0].(map[string]any)["content"])
	})

	t.Run("non-SSE JSON fallback extracts array content blocks", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		var path string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path = r.URL.Path
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":[{"type":"text","text":"{\"shots\":"},{"type":"output_text","text":"[]}"}]}}]}`)
		}))
		defer server.Close()
		stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{recreateLine(100, server.URL, "k1")})

		reply, err := influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 2048, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, "/v1/chat/completions", path)
		assert.Equal(t, `{"shots":[]}`, reply)
	})

	t.Run("hands off on 429 and unusable 200 JSON, and session skips failed tier", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		firstHits, secondHits := 0, 0
		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			firstHits++
			if firstHits == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"not json"}}]}`+"\n\n")
		}))
		defer first.Close()
		second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			secondHits++
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"{\"ok\":true}"}}]}`+"\n\ndata: [DONE]\n\n")
		}))
		defer second.Close()
		stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{recreateLine(100, first.URL, "k1"), recreateLine(90, second.URL, "k2")})

		session := newInfluencerRecreatePlanSession()
		check := func(s string) error {
			var m map[string]any
			return common.UnmarshalJsonStr(s, &m)
		}
		reply, err := influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, check, session)
		require.NoError(t, err)
		assert.Equal(t, `{"ok":true}`, reply)
		_, err = influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, check, session)
		require.NoError(t, err)
		assert.Equal(t, 1, firstHits)
		assert.Equal(t, 2, secondHits)
	})

	t.Run("stops without handoff on 400, SSE error object, truncation, missing done, and timeout", func(t *testing.T) {
		for _, mode := range []string{"400", "sse_error", "sse_eof_no_done", "sse_length", "sse_oversize", "timeout"} {
			t.Run(mode, func(t *testing.T) {
				t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
				if mode == "sse_oversize" {
					prev := influencerRecreateMaxStreamBytes
					influencerRecreateMaxStreamBytes = 128
					t.Cleanup(func() { influencerRecreateMaxStreamBytes = prev })
				}
				var secondReached bool
				first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					switch mode {
					case "400":
						w.WriteHeader(http.StatusBadRequest)
					case "sse_error":
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, `data: {"error":{"message":"upstream stream broken"}}`+"\n\n")
					case "sse_eof_no_done":
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"{\"partial\":true"}}]}`+"\n\n")
					case "sse_length":
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"{\"partial\":true"},"finish_reason":"length"}]}`+"\n\ndata: [DONE]\n\n")
					case "sse_oversize":
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"`+strings.Repeat("x", 256)+`"}}]}`+"\n\ndata: [DONE]\n\n")
					case "timeout":
						time.Sleep(250 * time.Millisecond)
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"late"}}]}`+"\n\n")
					}
				}))
				defer first.Close()
				second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					secondReached = true
					w.Header().Set("Content-Type", "text/event-stream")
					_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"{\"ok\":true}"}}]} `+"\n\ndata: [DONE]\n\n")
				}))
				defer second.Close()
				stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{recreateLine(100, first.URL, "k1"), recreateLine(90, second.URL, "k2")})

				ctx := context.Background()
				if mode == "timeout" {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, 60*time.Millisecond)
					defer cancel()
				}
				_, err := influencerRecreateChatViaChannel(ctx, "sys", recreateTestPromptContent(), 1000, nil, nil)
				require.Error(t, err)
				assert.False(t, secondReached, "aborted/truncated/client failures must never replay on backup lines")
			})
		}
	})

	t.Run("hands off on Azure or empty base URL and sanitizes user-facing errors", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		azure := recreateLine(100, "https://azure.invalid", "k1")
		azure.Type = constant.ChannelTypeAzure
		emptyBase := recreateLine(95, "", "k2")
		emptyBase.Type = constant.ChannelTypeCustom
		emptyBase.BaseURL = nil
		good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"{\"ok\":true}"},"finish_reason":"stop"}]}`+"\n\n")
		}))
		defer good.Close()
		stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{azure, emptyBase, recreateLine(90, good.URL, "k3")})

		reply, err := influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, `{"ok":true}`, reply)

		// Transport failure on an internal URL must never expose channel ID or URL to callers.
		closed := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		closedURL := closed.URL
		closed.Close()
		stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{recreateLine(100, closedURL+"?token=secret", "k1")})
		_, err = influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, nil)
		require.Error(t, err)
		assert.NotContains(t, strings.ToLower(err.Error()), "channel")
		assert.NotContains(t, err.Error(), "127.0.0.1")
		assert.NotContains(t, err.Error(), "http://")
		assert.NotContains(t, err.Error(), "secret")
	})

	t.Run("routes within single configured group and persists session skip", func(t *testing.T) {
		assert.Equal(t, "gemini-4-multimodal", InfluencerRecreatePlannerDefaultGroup)
		t.Setenv(influencerRecreatePlannerGroupEnv, "group-low-only")
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		group, err := influencerRecreatePlannerGroup()
		require.NoError(t, err)
		assert.Equal(t, "group-low-only", group)

		primaryHits, backupHits := 0, 0
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			primaryHits++
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			backupHits++
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"{\"ok\":true}"}}]}`+"\n\ndata: [DONE]\n\n")
		}))
		defer backup.Close()

		previous := influencerRecreateSelectChannel
		t.Cleanup(func() { influencerRecreateSelectChannel = previous })
		var groupsQueried []string
		influencerRecreateSelectChannel = func(group, modelName string, retry int, _ []appdto.ChannelFilter) (*model.Channel, error) {
			assert.Equal(t, ResolveInfluencerRecreatePlannerModel(), modelName)
			groupsQueried = append(groupsQueried, group)
			switch retry {
			case 0:
				return recreateLine(100, primary.URL, "k1"), nil
			case 1:
				return recreateLine(90, backup.URL, "k2"), nil
			default:
				return nil, nil
			}
		}

		session := newInfluencerRecreatePlanSession()
		reply, err := influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, session)
		require.NoError(t, err)
		assert.Equal(t, `{"ok":true}`, reply)
		assert.Equal(t, 1, primaryHits)
		assert.Equal(t, 1, backupHits)

		// Second turn with identical session skips failed (group-low-only, 100) directly.
		_, err = influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, session)
		require.NoError(t, err)
		assert.Equal(t, 1, primaryHits)
		assert.Equal(t, 2, backupHits)
		assert.Equal(t, []string{"group-low-only", "group-low-only", "group-low-only", "group-low-only"}, groupsQueried)
		assert.NotContains(t, groupsQueried, "default")
	})

	t.Run("fails closed when low-cost group channels fail or selector errors without falling back to default", func(t *testing.T) {
		t.Setenv(influencerRecreatePlannerGroupEnv, "")
		t.Setenv(influencerPlannerGroupEnv, "cheap-planner")

		previous := influencerRecreateSelectChannel
		t.Cleanup(func() { influencerRecreateSelectChannel = previous })
		var groupsQueried []string
		influencerRecreateSelectChannel = func(group, modelName string, retry int, _ []appdto.ChannelFilter) (*model.Channel, error) {
			groupsQueried = append(groupsQueried, group)
			return nil, assert.AnError
		}
		_, err := influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "暂未配置可用线路")
		assert.Equal(t, []string{"cheap-planner"}, groupsQueried)
	})

	t.Run("fails closed on comma multi-group or auto env without querying channels or leaking group names", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			modeVal   string
			sharedVal string
		}{
			{name: "mode comma list", modeVal: "group-primary, group-backup", sharedVal: "cheap-shared"},
			{name: "mode comma with default", modeVal: "cheap-low,default"},
			{name: "shared comma list", sharedVal: "cheap-low,default"},
			{name: "mode auto", modeVal: "auto", sharedVal: "cheap-shared"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Setenv(influencerRecreatePlannerGroupEnv, tc.modeVal)
				t.Setenv(influencerPlannerGroupEnv, tc.sharedVal)

				previous := influencerRecreateSelectChannel
				t.Cleanup(func() { influencerRecreateSelectChannel = previous })
				var selectorCalls int
				influencerRecreateSelectChannel = func(string, string, int, []appdto.ChannelFilter) (*model.Channel, error) {
					selectorCalls++
					return nil, nil
				}

				_, err := influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, nil)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "暂未配置可用线路")
				assert.NotContains(t, err.Error(), "group-primary")
				assert.NotContains(t, err.Error(), "default")
				assert.NotContains(t, err.Error(), "INFLUENCER_")
				assert.Zero(t, selectorCalls)
			})
		}
	})

	t.Run("fails closed when no 6.3 channel exists", func(t *testing.T) {
		stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, nil)
		_, err := influencerRecreateChatViaChannel(context.Background(), "sys", recreateTestPromptContent(), 1000, nil, nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "暂未配置可用线路")
	})
}

func TestInfluencerRecreateAnalysisReplyUsableRejectsNonVisualGrades(t *testing.T) {
	require.NoError(t, influencerRecreateAnalysisReplyUsable(`{"evidence":{"grade":"raw-video","media":{"analysis_status":"COMPLETE"}},"shots":[{"shot_id":"S01","start_s":0,"end_s":4.0,"narrative_job":"hook"}]}`))
	for _, bad := range []string{
		`not json`,
		`{"evidence":{"grade":"raw-video","media":{"analysis_status":"COMPLETE"}},"shots":[]}`,
		`{"evidence":{"grade":"raw-video","media":{"analysis_status":"BLOCKED"}},"shots":[{"shot_id":"S01"}]}`,
		`{"evidence":{"grade":"url-only","media":{"analysis_status":"PARTIAL"}},"shots":[{"shot_id":"S01"}]}`,
		`{"evidence":{"grade":"summary-only","media":{"analysis_status":"PARTIAL"}},"shots":[{"shot_id":"S01"}]}`,
		`{"evidence":{"grade":"transcript-only","media":{"analysis_status":"PARTIAL"}},"shots":[{"shot_id":"S01"}]}`,
	} {
		assert.Error(t, influencerRecreateAnalysisReplyUsable(bad), bad)
	}
}

func TestPlanInfluencerRecreatePromptEndToEndAndTurn3Timeout(t *testing.T) {
	t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
	mp4Bytes := influencerRecreateTestClip(t, 5)
	pngHeader := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x0D}

	prevFetch := influencerMotionFetchMedia
	t.Cleanup(func() { influencerMotionFetchMedia = prevFetch })
	influencerMotionFetchMedia = func(_ context.Context, rawURL string, _ int64) ([]byte, error) {
		if strings.HasSuffix(rawURL, ".mp4") {
			return mp4Bytes, nil
		}
		return pngHeader, nil
	}

	var (
		primaryHits    atomic.Int32
		backupHits     atomic.Int32
		turnCount      atomic.Int32
		timeoutOnTurn3 atomic.Bool
	)
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		primaryHits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer primary.Close()
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		require.NoError(t, common.Unmarshal(raw, &req))
		require.NotEmpty(t, req.Messages)
		system, _ := req.Messages[0].Content.(string)

		backupHits.Add(1)
		turnCount.Add(1)
		var payload string
		switch system {
		case influencerRecreateAnalysisSystem:
			payload = `{"evidence":{"grade":"raw-video","media":{"analysis_status":"COMPLETE","duration_s":5.0}},"hook":{"mechanism":["contrast"]},"shots":[{"shot_id":"S01","start_s":0,"end_s":5.0,"narrative_job":"hook"}]}`
		case influencerRecreateImageSystem:
			payload = `[{"image_index":1,"kind":"product","summary":"测试商品主图"}]`
		default:
			if timeoutOnTurn3.Load() {
				time.Sleep(150 * time.Millisecond)
			}
			payload = `{"prompt":"Reference image 1 is the hero bottle lifted softly. The frame stays free of captions, lettering, logos and watermarks.","risk_flags":[{"code":"identity_drift"}]}`
		}
		w.Header().Set("Content-Type", "text/event-stream")
		b, err := common.Marshal(map[string]any{
			"choices": []map[string]any{{
				"delta":         map[string]any{"content": payload},
				"finish_reason": "stop",
			}},
		})
		require.NoError(t, err)
		_, _ = io.WriteString(w, "data: "+string(b)+"\n\ndata: [DONE]\n\n")
	}))
	defer backup.Close()
	stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{recreateLine(100, primary.URL, "k1"), recreateLine(90, backup.URL, "k2")})

	plan, err := PlanInfluencerRecreatePrompt(context.Background(), InfluencerRecreatePlanInput{
		VideoURL:   "https://files.example.test/ref.mp4",
		Resolution: "720p",
		ImageURLs:  []string{"https://files.example.test/hero.png"},
		ImageTags:  []string{"hero"},
		UserPrompt: "复刻节奏",
	})
	require.NoError(t, err)
	assert.Equal(t, 5, plan.DurationSec)
	assert.Equal(t, 1, plan.ShotCount)
	assert.Equal(t, "contrast", plan.Hook)
	assert.Contains(t, plan.Prompt, "Reference image 1")
	assert.Equal(t, []string{"identity_drift"}, plan.RiskFlags)
	assert.GreaterOrEqual(t, int(primaryHits.Load()), 1)
	assert.LessOrEqual(t, int(primaryHits.Load()), 2, "concurrent turn 1 and 2 may race on primary at most once each; turn 3 skips it")
	assert.Equal(t, int32(3), backupHits.Load())

	// Turn 3 deadline exceeded must map cleanly to ErrInfluencerRecreateTimeout.
	prevProbe := influencerVideoPreparationProbe
	t.Cleanup(func() { influencerVideoPreparationProbe = prevProbe })
	influencerVideoPreparationProbe = func(context.Context, string) (InfluencerVideoMetadata, error) {
		return InfluencerVideoMetadata{Container: "mp4", Duration: 5.0, VideoDuration: 5.0}, nil
	}
	turnCount.Store(0)
	timeoutOnTurn3.Store(true)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	_, err = PlanInfluencerRecreatePrompt(ctx, InfluencerRecreatePlanInput{
		VideoURL:  "https://files.example.test/ref.mp4",
		ImageURLs: []string{"https://files.example.test/hero.png"},
	})
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrInfluencerRecreateTimeout)
	assert.Equal(t, int32(3), turnCount.Load(), "timeout subtest should reach turn 3 before deadline")
}

func TestPlanInfluencerRecreatePromptParallelTurnsAndCancelPropagation(t *testing.T) {
	stubParallelClip := func(t *testing.T) {
		t.Helper()
		prevFetch := influencerMotionFetchMedia
		prevProbe := influencerVideoPreparationProbe
		t.Cleanup(func() {
			influencerMotionFetchMedia = prevFetch
			influencerVideoPreparationProbe = prevProbe
		})
		influencerMotionFetchMedia = func(_ context.Context, rawURL string, _ int64) ([]byte, error) {
			if strings.HasSuffix(rawURL, ".mp4") {
				return []byte("compact-mp4"), nil
			}
			return []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}, nil
		}
		influencerVideoPreparationProbe = func(context.Context, string) (InfluencerVideoMetadata, error) {
			return InfluencerVideoMetadata{Container: "mp4", Duration: 5.0, VideoDuration: 5.0}, nil
		}
	}

	t.Run("turn 1 and turn 2 execute concurrently before turn 3", func(t *testing.T) {
		stubParallelClip(t)
		prevChat := InfluencerRecreateChat
		t.Cleanup(func() { InfluencerRecreateChat = prevChat })

		entered := make(chan string, 2)
		bothEntered := make(chan struct{})
		go func() {
			<-entered
			<-entered
			close(bothEntered)
		}()

		var composeSaw string
		InfluencerRecreateChat = func(ctx context.Context, system string, content []map[string]any, _ int, _ func(string) error, _ *influencerRecreatePlanSession) (string, error) {
			switch system {
			case influencerRecreateAnalysisSystem:
				entered <- "analysis"
				select {
				case <-bothEntered:
				case <-time.After(2 * time.Second):
					return "", errors.New("turn 1 and turn 2 did not run concurrently")
				}
				return `{"evidence":{"grade":"raw-video","media":{"analysis_status":"COMPLETE","duration_s":5.0}},"hook":{"mechanism":["contrast"]},"shots":[{"shot_id":"S01","start_s":0,"end_s":5.0,"narrative_job":"hook"}]}`, nil
			case influencerRecreateImageSystem:
				entered <- "images"
				select {
				case <-bothEntered:
				case <-time.After(2 * time.Second):
					return "", errors.New("turn 2 and turn 1 did not run concurrently")
				}
				return `[{"image_index":1,"kind":"product","summary":"bottle"}]`, nil
			case influencerRecreateComposeSystem:
				<-bothEntered
				var buf strings.Builder
				for _, part := range content {
					if s, ok := part["text"].(string); ok {
						buf.WriteString(s)
					}
				}
				composeSaw = buf.String()
				return `{"prompt":"Reference image 1 bottle held steady. The frame stays free of captions, lettering, logos and watermarks.","risk_flags":[]}`, nil
			default:
				return "", errors.New("unexpected turn")
			}
		}

		plan, err := PlanInfluencerRecreatePrompt(context.Background(), InfluencerRecreatePlanInput{
			VideoURL:  "https://files.example.test/ref.mp4",
			ImageURLs: []string{"https://files.example.test/hero.png"},
		})
		require.NoError(t, err)
		assert.Equal(t, "Reference image 1 bottle held steady. The frame stays free of captions, lettering, logos and watermarks.", plan.Prompt)
		assert.Contains(t, composeSaw, `"shot_id":"S01"`)
		assert.Contains(t, composeSaw, `"summary":"bottle"`)
	})

	t.Run("turn 1 gate failure cancels turn 2 and returns turn 1 error", func(t *testing.T) {
		stubParallelClip(t)
		prevChat := InfluencerRecreateChat
		t.Cleanup(func() { InfluencerRecreateChat = prevChat })

		turn2Canceled := make(chan struct{})
		InfluencerRecreateChat = func(ctx context.Context, system string, _ []map[string]any, _ int, _ func(string) error, _ *influencerRecreatePlanSession) (string, error) {
			if system == influencerRecreateAnalysisSystem {
				return `{"evidence":{"grade":"raw-video","media":{"analysis_status":"BLOCKED","duration_s":5.0}}}`, nil
			}
			<-ctx.Done()
			close(turn2Canceled)
			return "", ctx.Err()
		}

		_, err := PlanInfluencerRecreatePrompt(context.Background(), InfluencerRecreatePlanInput{
			VideoURL:  "https://files.example.test/ref.mp4",
			ImageURLs: []string{"https://files.example.test/hero.png"},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "这段参考视频无法拆解")
		assert.NotErrorIs(t, err, context.Canceled)
		select {
		case <-turn2Canceled:
		case <-time.After(2 * time.Second):
			t.Fatal("expected turn 2 context to be canceled")
		}
	})

	t.Run("turn 2 failure cancels turn 1 and preserves turn 2 root error", func(t *testing.T) {
		stubParallelClip(t)
		prevChat := InfluencerRecreateChat
		t.Cleanup(func() { InfluencerRecreateChat = prevChat })

		turn1Canceled := make(chan struct{})
		InfluencerRecreateChat = func(ctx context.Context, system string, _ []map[string]any, _ int, _ func(string) error, _ *influencerRecreatePlanSession) (string, error) {
			if system == influencerRecreateImageSystem {
				return "", errors.New("image read broken")
			}
			<-ctx.Done()
			close(turn1Canceled)
			return "", ctx.Err()
		}

		_, err := PlanInfluencerRecreatePrompt(context.Background(), InfluencerRecreatePlanInput{
			VideoURL:  "https://files.example.test/ref.mp4",
			ImageURLs: []string{"https://files.example.test/hero.png"},
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "image read broken")
		assert.NotErrorIs(t, err, context.Canceled)
		select {
		case <-turn1Canceled:
		case <-time.After(2 * time.Second):
			t.Fatal("expected turn 1 context to be canceled")
		}
	})

	t.Run("concurrent session failover is race-free", func(t *testing.T) {
		t.Setenv(influencerPlannerModelEnv, "gpt-6.3-astra")
		primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer primary.Close()
		backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
		}))
		defer backup.Close()
		stubRecreateLines(t, InfluencerRecreatePlannerDefaultGroup, []*model.Channel{recreateLine(100, primary.URL, "k1"), recreateLine(90, backup.URL, "k2")})

		session := newInfluencerRecreatePlanSession()
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				text, err := influencerRecreateChatViaChannel(context.Background(), "system", recreateTestPromptContent(), 128, nil, session)
				assert.NoError(t, err)
				assert.Equal(t, "ok", text)
			})
		}
		wg.Wait()
		assert.True(t, session.isFailed(influencerRecreateRouteKey{group: InfluencerRecreatePlannerDefaultGroup, priority: 100}))
	})
}

// A plan that runs past the request budget maps to the retryable timeout error.
func TestInfluencerRecreatePlanFailureMapsDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := influencerRecreatePlanFailure(ctx, context.DeadlineExceeded)
	assert.ErrorIs(t, err, ErrInfluencerRecreateTimeout)
	assert.ErrorIs(t, influencerRecreatePlanFailure(context.Background(), context.DeadlineExceeded), ErrInfluencerRecreateTimeout)
	assert.NotErrorIs(t, influencerRecreatePlanFailure(context.Background(), assert.AnError), ErrInfluencerRecreateTimeout)
}

func TestPlanInfluencerRecreatePromptRejectsInvalidGroupBeforeMediaFetch(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sharedEnv string
		modeEnv   string
	}{
		{name: "shared comma list", sharedEnv: "g1,g2"},
		{name: "mode comma list", sharedEnv: "shared-low", modeEnv: "recreate-a, recreate-b"},
		{name: "mode auto", sharedEnv: "shared-low", modeEnv: "auto"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(influencerPlannerGroupEnv, tc.sharedEnv)
			t.Setenv(influencerRecreatePlannerGroupEnv, tc.modeEnv)

			prevFetch := influencerMotionFetchMedia
			prevChat := InfluencerRecreateChat
			t.Cleanup(func() {
				influencerMotionFetchMedia = prevFetch
				InfluencerRecreateChat = prevChat
			})
			var fetchCalls, chatCalls int
			influencerMotionFetchMedia = func(context.Context, string, int64) ([]byte, error) {
				fetchCalls++
				return nil, nil
			}
			InfluencerRecreateChat = func(context.Context, string, []map[string]any, int, func(string) error, *influencerRecreatePlanSession) (string, error) {
				chatCalls++
				return "", nil
			}

			_, err := PlanInfluencerRecreatePrompt(context.Background(), InfluencerRecreatePlanInput{
				VideoURL:  "https://files.example.test/ref.mp4",
				ImageURLs: []string{"https://files.example.test/hero.png"},
			})
			require.Error(t, err)
			assert.Equal(t, "视频分析服务暂未配置可用线路，请稍后重试", err.Error())
			assert.Zero(t, fetchCalls)
			assert.Zero(t, chatCalls)
		})
	}
}
