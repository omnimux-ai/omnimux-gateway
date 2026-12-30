package apimart

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSubmitTaskID_Array(t *testing.T) {
	body := []byte(`{"code":200,"data":[{"status":"submitted","task_id":"task_abc"}]}`)
	id, err := parseSubmitTaskID(body)
	require.NoError(t, err)
	assert.Equal(t, "task_abc", id)
}

func TestParseTaskResult_CompletedVideo(t *testing.T) {
	body := []byte(`{
	  "code":200,
	  "data":{
	    "id":"task_1",
	    "status":"completed",
	    "progress":100,
	    "result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}
	  }
	}`)
	info, err := (&TaskAdaptor{}).ParseTaskResult(nil, nil, body)
	require.NoError(t, err)
	assert.Equal(t, string(model.TaskStatusSuccess), info.Status)
	assert.Equal(t, "https://cdn.example/v.mp4", info.Url)
}

func TestParseTaskResult_CompletedImageURLArray(t *testing.T) {
	body := []byte(`{
	  "code":200,
	  "data":{
	    "id":"task_2",
	    "status":"completed",
	    "progress":100,
	    "result":{"images":[{"url":["https://cdn.example/i.png"]}]}
	  }
	}`)
	info, err := (&TaskAdaptor{}).ParseTaskResult(nil, nil, body)
	require.NoError(t, err)
	assert.Equal(t, string(model.TaskStatusSuccess), info.Status)
	assert.Equal(t, "https://cdn.example/i.png", info.Url)
}

func TestParseTaskResult_CompletedMusic(t *testing.T) {
	body := []byte(`{
	  "code":200,
	  "data":{
	    "id":"task_music",
	    "status":"completed",
	    "progress":100,
	    "result":{"music":[{"audio_url":"https://cdn.example/song.mp3"}]}
	  }
	}`)
	info, err := (&TaskAdaptor{}).ParseTaskResult(nil, nil, body)
	require.NoError(t, err)
	assert.Equal(t, string(model.TaskStatusSuccess), info.Status)
	assert.Equal(t, "https://cdn.example/song.mp3", info.Url)
}

func TestParseTaskResult_FailedFixture(t *testing.T) {
	body := []byte(`{"code":200,"data":{"id":"task_failed","status":"failed","error":{"message":"InvalidParameter.TaskTypeMismatch"}}}`)
	info, err := (&TaskAdaptor{}).ParseTaskResult(nil, nil, body)
	require.NoError(t, err)
	assert.Equal(t, string(model.TaskStatusFailure), info.Status)
	assert.Equal(t, "InvalidParameter.TaskTypeMismatch", info.Reason)
}

func TestParseTaskResult_QueuedFixture(t *testing.T) {
	body := []byte(`{"code":200,"data":{"id":"task_queued","status":"queued","progress":0}}`)
	info, err := (&TaskAdaptor{}).ParseTaskResult(nil, nil, body)
	require.NoError(t, err)
	assert.Equal(t, string(model.TaskStatusQueued), info.Status)
}

func TestMapUpstreamModel(t *testing.T) {
	assert.Equal(t, "seedance-2.0", mapUpstreamModel("seedance-2-0"))
	assert.Equal(t, "seedance-2.0-fast", mapUpstreamModel("seedance-2-0-fast"))
	assert.Equal(t, "seedance-2.0-mini", mapUpstreamModel("seedance-2-0-mini"))
	assert.Equal(t, "seedance-2.5", mapUpstreamModel("seedance-2-5"))
	assert.Equal(t, "seedance-2-5-flash", mapUpstreamModel("seedance-2-5-flash"))
	assert.Equal(t, "seedance-2.5-flash-text-to-video", mapUpstreamModel("seedance-2.5-flash-text-to-video"))
	assert.Equal(t, "magi-2", mapUpstreamModel("magi-2"))
	assert.Equal(t, "magi-2-text-to-video", mapUpstreamModel("magi-2-text-to-video"))
	assert.Equal(t, "wan3.0-video", mapUpstreamModel("wan-3.0"))
	assert.Equal(t, "MiniMax-H3", mapUpstreamModel("minimax-h3"))
	assert.Equal(t, "grok-imagine-video-1.5", mapUpstreamModel("grok-imagine-video-1-5"))
	assert.Equal(t, "kling-v3", mapUpstreamModel("kling-v3"))
	assert.Equal(t, "midjourney", mapUpstreamModel("mj_imagine"))
	assert.Equal(t, "suno", mapUpstreamModel("suno-sounds"))
}

func TestDetectKind(t *testing.T) {
	assert.Equal(t, kindMusic, detectKind("suno", ""))
	assert.Equal(t, kindSoundEffect, detectKind("suno-sounds", ""))
	assert.Equal(t, kindSoundEffect, detectKind("suno", "/v1/music/generations/sounds"))
	assert.Equal(t, kindMidjourney, detectKind("midjourney", "/v1/images/generations"))
	assert.Equal(t, kindVideo, detectKind("kling-v3", "/v1/video/generations"))
}

func TestBuildRequestURL_SoundEffectSubPath(t *testing.T) {
	a := &TaskAdaptor{baseURL: "https://api.apimart.ai"}

	url, err := a.BuildRequestURL(&relaycommon.RelayInfo{OriginModelName: "suno-sounds"})
	require.NoError(t, err)
	assert.Equal(t, "https://api.apimart.ai/v1/music/generations/sounds", url)

	url, err = a.BuildRequestURL(&relaycommon.RelayInfo{OriginModelName: "suno"})
	require.NoError(t, err)
	assert.Equal(t, "https://api.apimart.ai/v1/music/generations", url)
}

func TestEstimateBilling_SoundEffectIsPerCall(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)

	info := &relaycommon.RelayInfo{OriginModelName: "suno-sounds"}
	assert.Equal(t, map[string]float64{"units": 1}, (&TaskAdaptor{}).EstimateBilling(c, info))
}

func TestNormalizeEvoLinkWanRequestBody(t *testing.T) {
	body := map[string]any{
		"model":      "wan3.0-text-to-video",
		"prompt":     "a cat",
		"resolution": "480P",
		"seconds":    "4",
		"size":       "16:9",
	}
	normalizeEvoLinkWanRequestBody(body)
	assert.Equal(t, "480p", body["quality"])
	assert.NotContains(t, body, "resolution")
	assert.Equal(t, "4", body["duration"])
	assert.NotContains(t, body, "seconds")
	assert.Equal(t, "16:9", body["aspect_ratio"])
	assert.NotContains(t, body, "size")
}

func TestNormalizeEvoLinkWanRequestBodyKeepsExplicitUpstreamFields(t *testing.T) {
	body := map[string]any{
		"quality":      "1080P",
		"duration":     4,
		"seconds":      8,
		"aspect_ratio": "9:16",
		"size":         "16:9",
	}
	normalizeEvoLinkWanRequestBody(body)
	assert.Equal(t, "1080p", body["quality"])
	assert.Equal(t, 4, body["duration"])
	assert.NotContains(t, body, "seconds")
	assert.Equal(t, "9:16", body["aspect_ratio"])
	assert.NotContains(t, body, "size")
}

func TestIsEvoLinkWanUpstream(t *testing.T) {
	assert.True(t, isEvoLinkWanUpstream("wan3.0-text-to-video"))
	assert.True(t, isEvoLinkWanUpstream("wan3.0-image-to-video"))
	assert.True(t, isEvoLinkWanUpstream("wan3.0-reference-video"))
	assert.True(t, isEvoLinkWanUpstream("wan3.0-reference-to-video"))
	assert.True(t, isEvoLinkWanUpstream("wan3.0-prime-text-to-video"))
	assert.True(t, isEvoLinkWanUpstream("wan3.0-prime-reference-video"))
	assert.False(t, isEvoLinkWanUpstream("wan3.0-video"))
	assert.False(t, isEvoLinkWanUpstream("wan3.0-video-prime"))
	assert.False(t, isEvoLinkWanUpstream("wan3.0-video-720p"))
	assert.False(t, isEvoLinkWanUpstream("wan3.0-video-1080p"))
	assert.False(t, isEvoLinkWanUpstream("wan30-720p"))
	assert.False(t, isEvoLinkWanUpstream("wan-3.0"))
}

func TestBuildRequestBody_Wan30WireNormalization(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name           string
		upstream       string
		payload        string
		wantModel      string
		wantResolution string
		wantQuality    string
		wantDuration   float64
		wantAspect     string
		forbidKeys     []string
	}{
		{
			name:           "wan3.0-video preserves uppercase resolution and maps size to aspect_ratio",
			upstream:       "wan3.0-video",
			payload:        `{"model":"wan-3.0","prompt":"ocean wave","duration":4,"resolution":"480p","aspect_ratio":"16:9"}`,
			wantModel:      "wan3.0-video",
			wantResolution: "480P",
			wantDuration:   4,
			wantAspect:     "16:9",
			forbidKeys:     []string{"quality", "seconds", "size"},
		},
		{
			name:           "wan3.0-video-prime preserves 480P and adaptive aspect_ratio",
			upstream:       "wan3.0-video-prime",
			payload:        `{"model":"wan-3.0","prompt":"mountain lake","duration":4,"resolution":"480P","aspect_ratio":"adaptive"}`,
			wantModel:      "wan3.0-video-prime",
			wantResolution: "480P",
			wantDuration:   4,
			wantAspect:     "adaptive",
			forbidKeys:     []string{"quality", "seconds", "size"},
		},
		{
			name:           "wan3.0-video defaults omitted resolution to 720P and duration to 5",
			upstream:       "wan3.0-video",
			payload:        `{"model":"wan-3.0","prompt":"sunset"}`,
			wantModel:      "wan3.0-video",
			wantResolution: "720P",
			wantDuration:   5,
			forbidKeys:     []string{"quality", "seconds", "size"},
		},
		{
			name:           "wan3.0-video-prime preserves auto duration -1 and explicit 720P",
			upstream:       "wan3.0-video-prime",
			payload:        `{"model":"wan-3.0","prompt":"forest","duration":-1,"resolution":"720P"}`,
			wantModel:      "wan3.0-video-prime",
			wantResolution: "720P",
			wantDuration:   -1,
			forbidKeys:     []string{"quality", "seconds", "size"},
		},
		{
			name:         "wan3.0-text-to-video keeps quality lowercase and drops resolution",
			upstream:     "wan3.0-text-to-video",
			payload:      `{"model":"wan-3.0","prompt":"city","duration":4,"resolution":"480P","aspect_ratio":"16:9"}`,
			wantModel:    "wan3.0-text-to-video",
			wantQuality:  "480p",
			wantDuration: 4,
			wantAspect:   "16:9",
			forbidKeys:   []string{"resolution", "seconds", "size"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(tc.payload))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{
				OriginModelName: "wan-3.0",
				ChannelMeta: &relaycommon.ChannelMeta{
					IsModelMapped:     true,
					UpstreamModelName: tc.upstream,
				},
				TaskRelayInfo: &relaycommon.TaskRelayInfo{},
			}
			a := &TaskAdaptor{}
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			reader, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			var sent map[string]any
			require.NoError(t, common.DecodeJson(reader, &sent))
			assert.Equal(t, tc.wantModel, sent["model"])
			if tc.wantResolution != "" {
				assert.Equal(t, tc.wantResolution, sent["resolution"])
			}
			if tc.wantQuality != "" {
				assert.Equal(t, tc.wantQuality, sent["quality"])
			}
			assert.Equal(t, tc.wantDuration, sent["duration"])
			if tc.wantAspect != "" {
				assert.Equal(t, tc.wantAspect, sent["aspect_ratio"])
			}
			for _, key := range tc.forbidKeys {
				assert.NotContains(t, sent, key)
			}
		})
	}
}

func TestBuildRequestBody_SunoDurationByMode(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			name: "prompt only",
			body: `{"model":"suno","prompt":"a cheerful summer pop song"}`,
			want: `{"model":"suno","prompt":"a cheerful summer pop song","version":"v6","custom":false}`,
		},
		{
			name: "implicit inspiration",
			body: `{"model":"suno","prompt":"instrumental workout music","duration":22}`,
			want: `{"model":"suno","prompt":"instrumental workout music","version":"v6","custom":false}`,
		},
		{
			name: "explicit inspiration",
			body: `{"model":"suno","prompt":"instrumental workout music","custom":false,"duration":22}`,
			want: `{"model":"suno","prompt":"instrumental workout music","version":"v6","custom":false}`,
		},
		{
			name: "custom lyrics",
			body: `{"model":"suno","prompt":"[Verse]\nA steady beat","custom":true,"duration":22,"version":"v6-mini"}`,
			want: `{"model":"suno","prompt":"[Verse]\nA steady beat","custom":true,"duration":22,"version":"v6-mini"}`,
		},
		{
			name: "sound effect",
			body: `{"model":"suno-sounds","prompt":"a distant bell","duration":12}`,
			want: `{"model":"suno","prompt":"a distant bell","duration":12}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{
				ChannelMeta:   &relaycommon.ChannelMeta{},
				TaskRelayInfo: &relaycommon.TaskRelayInfo{},
			}
			adaptor := &TaskAdaptor{}
			require.Nil(t, adaptor.ValidateRequestAndSetAction(c, info))

			body, err := adaptor.BuildRequestBody(c, info)
			require.NoError(t, err)
			sent, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(sent))
		})
	}
}

func TestBuildRequestBody_SoundEffectKeepsPromptOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
	c.Set("task_request_raw", map[string]any{"prompt": "A thunderstorm with distant bells"})

	info := &relaycommon.RelayInfo{
		OriginModelName: "suno-sounds",
		ChannelMeta:     &relaycommon.ChannelMeta{},
	}
	body, err := (&TaskAdaptor{}).BuildRequestBody(c, info)
	require.NoError(t, err)

	var sent map[string]any
	require.NoError(t, json.NewDecoder(body).Decode(&sent))
	assert.Equal(t, "suno", sent["model"])
	assert.Equal(t, "A thunderstorm with distant bells", sent["prompt"])
	assert.NotContains(t, sent, "version")
	assert.NotContains(t, sent, "custom")
}

// A channel that sets an explicit model_mapping must see that SKU on the wire,
// not the generic phase-one alias. EvoLink's real SKU for the public
// seedance-2-5 id is seedance-2.5-text-to-video; before this fix the phase-one
// table stamped the bare seedance-2.5 alias and upstream returned 404.
func TestBuildRequestBody_ChannelMappingOverridesPhaseOneWire(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", nil)
	c.Set("task_request_raw", map[string]any{
		"operation": "first_frame",
		"prompt":    "cat walks",
		"image_urls": []string{
			"https://cdn.example.com/a.png",
		},
	})
	info := &relaycommon.RelayInfo{
		OriginModelName: "seedance-2-5",
		ChannelMeta: &relaycommon.ChannelMeta{
			IsModelMapped:     true,
			UpstreamModelName: "seedance-2.5-text-to-video",
		},
	}
	body, err := (&TaskAdaptor{}).BuildRequestBody(c, info)
	require.NoError(t, err)
	var sent map[string]any
	require.NoError(t, json.NewDecoder(body).Decode(&sent))
	assert.Equal(t, "seedance-2.5-text-to-video", sent["model"])
}

// When the channel did not map the model, the phase-one wire table still
// supplies the upstream SKU.
func TestBuildRequestBody_PhaseOneWireFallbackWhenUnmapped(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", nil)
	c.Set("task_request_raw", map[string]any{
		"operation": "first_frame",
		"prompt":    "cat walks",
		"image_urls": []string{
			"https://cdn.example.com/a.png",
		},
	})
	info := &relaycommon.RelayInfo{
		OriginModelName: "seedance-2-5",
		ChannelMeta: &relaycommon.ChannelMeta{
			IsModelMapped: false,
		},
	}
	body, err := (&TaskAdaptor{}).BuildRequestBody(c, info)
	require.NoError(t, err)
	var sent map[string]any
	require.NoError(t, json.NewDecoder(body).Decode(&sent))
	assert.Equal(t, "seedance-2.5", sent["model"])
}

func TestBuildRequestBody_StripsLocalOperationAndUsesOfficialModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", nil)
	c.Set("task_request_raw", map[string]any{
		"operation": "video_multi_ref",
		"prompt":    "reference",
		"image_urls": []string{
			"https://cdn.example.com/a.png",
		},
	})
	info := &relaycommon.RelayInfo{
		OriginModelName: "grok-imagine-video-1-5",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "grok-imagine-video",
		},
	}
	body, err := (&TaskAdaptor{}).BuildRequestBody(c, info)
	require.NoError(t, err)
	var sent map[string]any
	require.NoError(t, json.NewDecoder(body).Decode(&sent))
	assert.Equal(t, "grok-imagine-video-1.5", sent["model"])
	assert.NotContains(t, sent, "operation")
}

func TestBuildRequestBody_EvoLinkMagi2Routes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name      string
		payload   string
		wantModel string
		check     func(t *testing.T, sent map[string]any)
	}{
		{
			name:      "text_to_video maps quality and audio",
			payload:   `{"model":"magi-2","operation":"text_to_video","prompt":"wind over sea","duration":8,"resolution":"1080P","aspect_ratio":"16:9","audio":false}`,
			wantModel: "magi-2-text-to-video",
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "1080p", sent["quality"])
				assert.Equal(t, false, sent["generate_audio"])
				assert.Equal(t, "16:9", sent["aspect_ratio"])
				assert.Equal(t, float64(8), sent["duration"])
				assert.NotContains(t, sent, "resolution")
				assert.NotContains(t, sent, "audio")
				assert.NotContains(t, sent, "operation")
			},
		},
		{
			name:      "first_last_frame flattens ordered image_urls",
			payload:   `{"model":"magi-2","operation":"first_last_frame","aspect_ratio":"9:16","image_with_roles":[{"url":"https://cdn.example.com/last.png","role":"last_frame"},{"url":"https://cdn.example.com/first.png","role":"first_frame"}]}`,
			wantModel: "magi-2-image-to-video",
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, []any{"https://cdn.example.com/first.png", "https://cdn.example.com/last.png"}, sent["image_urls"])
				assert.NotContains(t, sent, "image_with_roles")
			},
		},
		{
			name:      "video_multi_ref routes to reference-to-video and preserves multimodal urls",
			payload:   `{"model":"magi-2","operation":"video_multi_ref","image_with_roles":[{"url":"https://cdn.example.com/ref.png","role":"reference_image"}],"audio_urls":["https://cdn.example.com/voice.mp3"],"video_urls":["https://cdn.example.com/clip.mp4"]}`,
			wantModel: "magi-2-reference-to-video",
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, []any{"https://cdn.example.com/ref.png"}, sent["image_urls"])
				assert.Equal(t, []any{"https://cdn.example.com/clip.mp4"}, sent["video_urls"])
				assert.Equal(t, []any{"https://cdn.example.com/voice.mp3"}, sent["audio_urls"])
				assert.NotContains(t, sent, "image_with_roles")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(tc.payload))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{
				OriginModelName: "magi-2",
				ChannelMeta: &relaycommon.ChannelMeta{
					IsModelMapped:     true,
					UpstreamModelName: "magi-2-text-to-video",
				},
				TaskRelayInfo: &relaycommon.TaskRelayInfo{},
			}
			a := &TaskAdaptor{}
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			reader, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			var sent map[string]any
			require.NoError(t, common.DecodeJson(reader, &sent))
			assert.Equal(t, tc.wantModel, sent["model"])
			tc.check(t, sent)
		})
	}
}

func TestBuildRequestBody_EvoLinkMagi25Routes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name      string
		payload   string
		wantModel string
		check     func(t *testing.T, sent map[string]any)
	}{
		{
			name:      "text_to_video maps quality, auto ratio, and audio",
			payload:   `{"model":"magi-2-5","operation":"text_to_video","prompt":"wind over sea","duration":8,"resolution":"1080P","aspect_ratio":"auto","audio":false}`,
			wantModel: "magi-2.5-text-to-video",
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "1080p", sent["quality"])
				assert.Equal(t, false, sent["generate_audio"])
				assert.Equal(t, "auto", sent["aspect_ratio"])
				assert.Equal(t, float64(8), sent["duration"])
				assert.NotContains(t, sent, "resolution")
				assert.NotContains(t, sent, "audio")
				assert.NotContains(t, sent, "operation")
			},
		},
		{
			name:      "first_last_frame flattens ordered image_urls",
			payload:   `{"model":"magi-2-5","operation":"first_last_frame","prompt":"morph","aspect_ratio":"9:16","image_with_roles":[{"url":"https://cdn.example.com/last.png","role":"last_frame"},{"url":"https://cdn.example.com/first.png","role":"first_frame"}]}`,
			wantModel: "magi-2.5-image-to-video",
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, []any{"https://cdn.example.com/first.png", "https://cdn.example.com/last.png"}, sent["image_urls"])
				assert.NotContains(t, sent, "image_with_roles")
			},
		},
		{
			name:      "video_multi_ref routes to reference-to-video and preserves multimodal urls",
			payload:   `{"model":"magi-2-5","operation":"video_multi_ref","prompt":"dance","image_with_roles":[{"url":"https://cdn.example.com/ref.png","role":"reference_image"}],"audio_urls":["https://cdn.example.com/voice.mp3"],"video_urls":["https://cdn.example.com/clip.mp4"]}`,
			wantModel: "magi-2.5-reference-to-video",
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, []any{"https://cdn.example.com/ref.png"}, sent["image_urls"])
				assert.Equal(t, []any{"https://cdn.example.com/clip.mp4"}, sent["video_urls"])
				assert.Equal(t, []any{"https://cdn.example.com/voice.mp3"}, sent["audio_urls"])
				assert.NotContains(t, sent, "image_with_roles")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(tc.payload))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{
				OriginModelName: "magi-2-5",
				ChannelMeta: &relaycommon.ChannelMeta{
					IsModelMapped:     true,
					UpstreamModelName: "magi-2.5-text-to-video",
				},
				TaskRelayInfo: &relaycommon.TaskRelayInfo{},
			}
			a := &TaskAdaptor{}
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			reader, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			var sent map[string]any
			require.NoError(t, common.DecodeJson(reader, &sent))
			assert.Equal(t, tc.wantModel, sent["model"])
			tc.check(t, sent)
		})
	}
}

func TestParseTaskResultAndSettle_Magi25VideoRef(t *testing.T) {
	const expr = `u("input_media") == "with_input" ? (u("stage") == "settled" ? tier("video_ref_settled", u("credits") * 1.5) : tier("video_ref_hold", 2.25 + u("seconds") * 0.12)) : tier("base", u("seconds") * 0.12)`
	a := &TaskAdaptor{}

	newVideoRefTask := func() *model.Task {
		return &model.Task{
			TaskID: "m25_ref_1",
			Status: model.TaskStatusSuccess,
			Quota:  1365000,
			Properties: model.Properties{
				OriginModelName:   "magi-2-5",
				UpstreamModelName: "magi-2.5-reference-to-video",
			},
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{
					OriginModelName: "magi-2-5",
					GroupRatio:      1,
					TieredSnapshot: &billingexpr.BillingSnapshot{
						BillingMode:      "tiered_expr",
						ModelName:        "magi-2-5",
						ExprString:       expr,
						ExprHash:         billingexpr.ExprHashString(expr),
						GroupRatio:       1,
						QuotaPerUnit:     500000,
						TaskUsageBilling: true,
						UsageFacts: map[string]any{
							"seconds":     float64(4),
							"input_media": "with_input",
							"stage":       "estimate",
							"credits":     float64(0),
						},
					},
				},
			},
		}
	}

	t.Run("video-ref settles actual upstream usage.cost.usd", func(t *testing.T) {
		task := newVideoRefTask()
		for _, body := range []string{
			`{"id":"m25_ref_1","status":"completed","results":["https://cdn.example/out.mp4"],"usage":{"cost":{"credits":54.7706,"usd":0.806,"cny":5.478},"credits_used":54.7706}}`,
			`{"code":200,"data":{"id":"m25_ref_1","status":"completed","result":{"videos":[{"url":"https://cdn.example/out.mp4"}]},"usage":{"cost":{"usd":0.806}}}}`,
		} {
			info, err := a.ParseTaskResult(task, nil, []byte(body))
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"stage": "settled", "credits": 0.806}, info.UsageFacts)

			res, merged, err := service.EvaluateTaskCompletionUsage(task.PrivateData.BillingContext.TieredSnapshot, info.UsageFacts)
			require.NoError(t, err)
			assert.Equal(t, 604500, res.ActualQuotaAfterGroup)
			assert.Equal(t, "video_ref_settled", res.MatchedTier)
			assert.Equal(t, "settled", merged["stage"])
		}
	})

	t.Run("video-ref without valid cost.usd fails closed to pre-charge", func(t *testing.T) {
		task := newVideoRefTask()
		for _, body := range []string{
			`{"id":"m25_ref_1","status":"completed","results":["https://cdn.example/out.mp4"]}`,
			`{"id":"m25_ref_1","status":"completed","results":["https://cdn.example/out.mp4"],"usage":{"cost":{"usd":0}}}`,
			`{"id":"m25_ref_1","status":"completed","results":["https://cdn.example/out.mp4"],"usage":{"cost":{"usd":-1.2}}}`,
			`{"id":"m25_ref_1","status":"completed","results":["https://cdn.example/out.mp4"],"usage":{"cost":{"usd":"NaN"}}}`,
			`{"id":"m25_ref_1","status":"completed","results":["https://cdn.example/out.mp4"],"usage":{"cost":{"usd":"Inf"}}}`,
			`{"id":"m25_ref_1","status":"completed","results":["https://cdn.example/out.mp4"],"usage":{"cost":{"usd":"-Inf"}}}`,
			`{"id":"m25_ref_1","status":"completed","results":["https://cdn.example/out.mp4"],"usage":{"cost":{"usd":"abc"}}}`,
			fmt.Sprintf(`{"id":"m25_ref_1","status":"completed","results":["https://cdn.example/out.mp4"],"usage":{"cost":{"usd":%.0f}}}`, float64(common.MaxQuota)+10),
		} {
			info, err := a.ParseTaskResult(task, nil, []byte(body))
			require.NoError(t, err)
			assert.Nil(t, info.UsageFacts)
		}
	})

	t.Run("hyphenated magi-2-5-* routes to magi-2.5-* instead of magi-2-*", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(`{"model":"magi-2-5","operation":"text_to_video","prompt":"wind","duration":5,"resolution":"1080p","aspect_ratio":"auto"}`))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			OriginModelName: "magi-2-5",
			ChannelMeta: &relaycommon.ChannelMeta{
				IsModelMapped:     true,
				UpstreamModelName: "magi-2-5-text-to-video",
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		a := &TaskAdaptor{}
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		reader, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.DecodeJson(reader, &sent))
		assert.Equal(t, "magi-2.5-text-to-video", sent["model"])
	})

	t.Run("non-video-ref ignores upstream cost.usd and keeps flat rate", func(t *testing.T) {
		task := &model.Task{
			TaskID: "m25_t2v_1",
			Status: model.TaskStatusSuccess,
			Quota:  240000,
			Properties: model.Properties{
				OriginModelName:   "magi-2-5",
				UpstreamModelName: "magi-2.5-text-to-video",
			},
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{
					OriginModelName: "magi-2-5",
					GroupRatio:      1,
					TieredSnapshot: &billingexpr.BillingSnapshot{
						BillingMode:      "tiered_expr",
						ModelName:        "magi-2-5",
						ExprString:       expr,
						ExprHash:         billingexpr.ExprHashString(expr),
						GroupRatio:       1,
						QuotaPerUnit:     500000,
						TaskUsageBilling: true,
						UsageFacts: map[string]any{
							"seconds":     float64(4),
							"input_media": "none",
							"stage":       "estimate",
							"credits":     float64(0),
						},
					},
				},
			},
		}
		info, err := a.ParseTaskResult(task, nil, []byte(`{
			"id":"m25_t2v_1","status":"completed",
			"results":["https://cdn.example/out.mp4"],
			"usage":{"cost":{"credits":21.76,"usd":0.32,"cny":2.176},"credits_used":21.76}
		}`))
		require.NoError(t, err)
		assert.Nil(t, info.UsageFacts)
	})
}

func TestBuildRequestBody_Magi2NativeWireModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name  string
		body  string
		check func(t *testing.T, sent map[string]any)
	}{
		{
			name: "text_to_video keeps native magi-2 wire model and fields",
			body: `{"model":"magi-2","operation":"text_to_video","prompt":"warm coffee cup","duration":4,"resolution":"1080P","aspect_ratio":"16:9","generate_audio":true}`,
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "magi-2", sent["model"])
				assert.Equal(t, "1080p", sent["resolution"])
				assert.Equal(t, "16:9", sent["aspect_ratio"])
				assert.Equal(t, float64(4), sent["duration"])
				assert.Equal(t, true, sent["generate_audio"])
				assert.NotContains(t, sent, "operation")
				assert.NotContains(t, sent, "quality")
				assert.NotContains(t, sent, "omni_reference_task_type")
			},
		},
		{
			name: "first_last_frame preserves image_with_roles without reference override",
			body: `{"model":"magi-2","operation":"first_last_frame","prompt":"smooth morph","image_with_roles":[{"url":"https://cdn.example.com/first.png","role":"first_frame"},{"url":"https://cdn.example.com/last.png","role":"last_frame"}]}`,
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "magi-2", sent["model"])
				roles, ok := sent["image_with_roles"].([]any)
				require.True(t, ok)
				assert.Len(t, roles, 2)
				assert.NotContains(t, sent, "operation")
				assert.NotContains(t, sent, "image_urls")
				assert.NotContains(t, sent, "omni_reference_task_type")
			},
		},
		{
			name: "video_multi_ref with image_urls sets omni_reference_task_type",
			body: `{"model":"magi-2","operation":"video_multi_ref","prompt":"combine refs","image_urls":["https://cdn.example.com/a.png","https://cdn.example.com/b.png","https://cdn.example.com/c.png"]}`,
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "magi-2", sent["model"])
				assert.Equal(t, "reference", sent["omni_reference_task_type"])
				urls, ok := sent["image_urls"].([]any)
				require.True(t, ok)
				assert.Len(t, urls, 3)
				assert.NotContains(t, sent, "operation")
			},
		},
		{
			name: "inferred video_multi_ref without explicit operation sets omni_reference_task_type",
			body: `{"model":"magi-2","prompt":"combine refs","image_urls":["https://cdn.example.com/a.png","https://cdn.example.com/b.png","https://cdn.example.com/c.png"]}`,
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "magi-2", sent["model"])
				assert.Equal(t, "reference", sent["omni_reference_task_type"])
				urls, ok := sent["image_urls"].([]any)
				require.True(t, ok)
				assert.Len(t, urls, 3)
				assert.NotContains(t, sent, "operation")
			},
		},
		{
			name: "video_multi_ref with multimodal roles video_urls audio_urls sets omni_reference_task_type",
			body: `{"model":"magi-2","prompt":"multimodal ref","image_with_roles":[{"url":"https://cdn.example.com/ref.png","role":"reference_image"}],"video_urls":["https://cdn.example.com/clip.mp4"],"audio_urls":["https://cdn.example.com/voice.mp3"]}`,
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "magi-2", sent["model"])
				assert.Equal(t, "reference", sent["omni_reference_task_type"])
				roles, ok := sent["image_with_roles"].([]any)
				require.True(t, ok)
				assert.Len(t, roles, 1)
				assert.Equal(t, []any{"https://cdn.example.com/clip.mp4"}, sent["video_urls"])
				assert.Equal(t, []any{"https://cdn.example.com/voice.mp3"}, sent["audio_urls"])
				assert.NotContains(t, sent, "operation")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{
				OriginModelName: "magi-2",
				ChannelMeta:     &relaycommon.ChannelMeta{IsModelMapped: false},
				TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			}
			a := &TaskAdaptor{}
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			reader, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			var sent map[string]any
			require.NoError(t, common.DecodeJson(reader, &sent))
			tc.check(t, sent)
		})
	}

	t.Run("identity model_mapping via ModelMappedHelper keeps native magi-2", func(t *testing.T) {
		payload := `{"model":"magi-2","operation":"text_to_video","prompt":"warm coffee cup","duration":4,"resolution":"1080p","aspect_ratio":"16:9"}`
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("model_mapping", `{"magi-2":"magi-2"}`)
		info := &relaycommon.RelayInfo{
			OriginModelName: "magi-2",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		require.NoError(t, helper.ModelMappedHelper(c, info, nil))
		assert.False(t, info.IsModelMapped)
		a := &TaskAdaptor{}
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		reader, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.DecodeJson(reader, &sent))
		assert.Equal(t, "magi-2", sent["model"])
		assert.NotContains(t, sent, "operation")
	})
}

func TestBuildRequestBody_Seedance25FlashAPIMartVsEvoLink(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("APIMart keeps native model id and fields", func(t *testing.T) {
		payload := `{"model":"seedance-2-5-flash","operation":"video_multi_ref","prompt":"ocean","duration":6,"resolution":"480p","aspect_ratio":"16:9","output_format":"mov","omni_reference_task_type":"reference","image_urls":["https://cdn.example.com/a.png"]}`
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-5-flash",
			ChannelMeta:     &relaycommon.ChannelMeta{IsModelMapped: false},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		a := &TaskAdaptor{}
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		reader, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.DecodeJson(reader, &sent))
		assert.Equal(t, "seedance-2-5-flash", sent["model"])
		assert.Equal(t, "480p", sent["resolution"])
		assert.Equal(t, "16:9", sent["size"])
		assert.Equal(t, "reference", sent["omni_reference_task_type"])
		assert.Equal(t, "mov", sent["output_format"])
		assert.NotContains(t, sent, "operation")
	})

	t.Run("EvoLink switches across all 5 routes and translates fields", func(t *testing.T) {
		routes := []struct {
			payload   string
			wantModel string
			check     func(t *testing.T, sent map[string]any)
		}{
			{
				payload:   `{"model":"seedance-2-5-flash","operation":"text_to_video","prompt":"ocean","duration":5,"resolution":"720p","aspect_ratio":"16:9","watermark":false}`,
				wantModel: "seedance-2.5-flash-text-to-video",
				check: func(t *testing.T, sent map[string]any) {
					assert.Equal(t, "720p", sent["quality"])
					assert.Equal(t, "16:9", sent["aspect_ratio"])
					assert.NotContains(t, sent, "resolution")
					assert.NotContains(t, sent, "size")
					assert.NotContains(t, sent, "watermark")
				},
			},
			{
				payload:   `{"model":"seedance-2-5-flash","operation":"first_last_frame","prompt":"morph","resolution":"480p","aspect_ratio":"adaptive","image_with_roles":[{"url":"https://cdn.example.com/f.png","role":"first_frame"},{"url":"https://cdn.example.com/l.png","role":"last_frame"}]}`,
				wantModel: "seedance-2.5-flash-image-to-video",
				check: func(t *testing.T, sent map[string]any) {
					assert.Equal(t, []any{"https://cdn.example.com/f.png", "https://cdn.example.com/l.png"}, sent["image_urls"])
					assert.NotContains(t, sent, "image_with_roles")
				},
			},
			{
				payload:   `{"model":"seedance-2-5-flash","operation":"video_multi_ref","prompt":"ref","omni_reference_task_type":"reference","image_urls":["https://cdn.example.com/r.png"]}`,
				wantModel: "seedance-2.5-flash-reference-to-video",
				check: func(t *testing.T, sent map[string]any) {
					assert.NotContains(t, sent, "omni_reference_task_type")
				},
			},
			{
				payload:   `{"model":"seedance-2-5-flash","operation":"video_edit","prompt":"replace sky","duration":-1,"size":"adaptive","output_format":"mp4","omni_reference_task_type":"edit","video_urls":["https://cdn.example.com/src.mp4"],"image_with_roles":[{"url":"https://cdn.example.com/style.png","role":"reference_image"}]}`,
				wantModel: "seedance-2.5-flash-video-edit",
				check: func(t *testing.T, sent map[string]any) {
					assert.Equal(t, float64(-1), sent["duration"])
					assert.Equal(t, "mp4", sent["output_format"])
					assert.Equal(t, []any{"https://cdn.example.com/src.mp4"}, sent["video_urls"])
					assert.Equal(t, []any{"https://cdn.example.com/style.png"}, sent["image_urls"])
					assert.NotContains(t, sent, "image_with_roles")
					assert.NotContains(t, sent, "omni_reference_task_type")
				},
			},
			{
				payload:   `{"model":"seedance-2-5-flash","operation":"video_extend","prompt":"continue","duration":8,"size":"adaptive","omni_reference_task_type":"extend","video_urls":["https://cdn.example.com/src.mp4"]}`,
				wantModel: "seedance-2.5-flash-video-extend",
				check: func(t *testing.T, sent map[string]any) {
					assert.Equal(t, float64(8), sent["duration"])
					assert.Equal(t, "adaptive", sent["aspect_ratio"])
					assert.NotContains(t, sent, "omni_reference_task_type")
				},
			},
		}
		for _, tc := range routes {
			t.Run(tc.wantModel, func(t *testing.T) {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(tc.payload))
				c.Request.Header.Set("Content-Type", "application/json")
				info := &relaycommon.RelayInfo{
					OriginModelName: "seedance-2-5-flash",
					ChannelMeta: &relaycommon.ChannelMeta{
						IsModelMapped:     true,
						UpstreamModelName: "seedance-2.5-flash-text-to-video",
					},
					TaskRelayInfo: &relaycommon.TaskRelayInfo{},
				}
				a := &TaskAdaptor{}
				require.Nil(t, a.ValidateRequestAndSetAction(c, info))
				reader, err := a.BuildRequestBody(c, info)
				require.NoError(t, err)
				var sent map[string]any
				require.NoError(t, common.DecodeJson(reader, &sent))
				assert.Equal(t, tc.wantModel, sent["model"])
				tc.check(t, sent)
			})
		}
	})

	t.Run("explicit dotted channel mapping and omitted operation infer reference_image role", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", nil)
		c.Set("task_request_raw", map[string]any{
			"prompt":           "ref",
			"resolution":       "480p",
			"quality":          "720p",
			"image_with_roles": []any{map[string]any{"url": "https://cdn.example.com/ref.png", "role": "reference_image"}},
		})
		info := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-5-flash",
			ChannelMeta: &relaycommon.ChannelMeta{
				IsModelMapped:     true,
				UpstreamModelName: "seedance-2.5-flash",
			},
		}
		reader, err := (&TaskAdaptor{}).BuildRequestBody(c, info)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.DecodeJson(reader, &sent))
		assert.Equal(t, "seedance-2.5-flash-reference-to-video", sent["model"])
		assert.Equal(t, "480p", sent["quality"], "validated resolution must overwrite stale quality")
		assert.Equal(t, []any{"https://cdn.example.com/ref.png"}, sent["image_urls"])
	})
}

func TestParseTaskResult_EvoLinkFlatShape(t *testing.T) {
	a := &TaskAdaptor{}

	// Completed with flat results[] and wall-clock elapsed duration (must NOT become UsageFacts.seconds).
	completed := []byte(`{"id":"task_ev_1","status":"completed","progress":100,"duration":42,"results":["https://cdn.evolink.ai/video.mp4"]}`)
	info, err := a.ParseTaskResult(nil, nil, completed)
	require.NoError(t, err)
	assert.Equal(t, "task_ev_1", info.TaskID)
	assert.Equal(t, string(model.TaskStatusSuccess), info.Status)
	assert.Equal(t, "https://cdn.evolink.ai/video.mp4", info.Url)
	assert.Nil(t, info.UsageFacts, "flat elapsed duration must not be misread as video duration")

	// Completed with flat result_data[] object fallback.
	resultData := []byte(`{"id":"task_ev_2","status":"completed","result_data":[{"url":"https://cdn.evolink.ai/video2.mp4"}]}`)
	info, err = a.ParseTaskResult(nil, nil, resultData)
	require.NoError(t, err)
	assert.Equal(t, "https://cdn.evolink.ai/video2.mp4", info.Url)

	// Completed with flat object result_data (output + usage) and top-level wall-clock duration.
	objectCases := []struct {
		name      string
		task      *model.Task
		body      string
		wantURL   string
		wantFacts map[string]any
	}{
		{
			name: "wan30 object result_data with top-level results and elapsed duration",
			body: `{
				"id":"task_ev_wan_1","status":"completed","progress":100,"duration":53,
				"results":["https://cdn.example.com/wan.mp4"],
				"result_data":{
					"model":"wan3.0-video",
					"output":{"task_status":"SUCCEEDED","video_url":"https://cdn.example.com/wan.mp4"},
					"usage":{"SR":480,"duration":4,"input_video_duration":0,"output_video_duration":4}
				},
				"usage":{"cost":{"credits":1,"usd":0.01}}
			}`,
			wantURL:   "https://cdn.example.com/wan.mp4",
			wantFacts: map[string]any{"seconds": float64(4)},
		},
		{
			name: "object result_data bare duration ignored in favor of result_data.usage.duration",
			body: `{
				"id":"task_ev_wan_rd_dur_1","status":"completed",
				"result_data":{
					"duration":53,
					"seconds":53,
					"output":{"video_url":"https://cdn.example.com/wan-rd1.mp4"},
					"usage":{"duration":4}
				}
			}`,
			wantURL:   "https://cdn.example.com/wan-rd1.mp4",
			wantFacts: map[string]any{"seconds": float64(4)},
		},
		{
			name: "object result_data bare duration ignored when usage absent",
			body: `{
				"id":"task_ev_wan_rd_dur_2","status":"completed",
				"result_data":{
					"duration":53,
					"output":{"video_url":"https://cdn.example.com/wan-rd2.mp4"}
				}
			}`,
			wantURL: "https://cdn.example.com/wan-rd2.mp4",
		},
		{
			name: "non-empty result without media checks result_data.output.images",
			body: `{
				"id":"task_ev_coexist_img","status":"completed",
				"result":{"task_status":"SUCCEEDED"},
				"result_data":{
					"output":{"images":[{"url":"https://cdn.example.com/coexist.png"}]}
				},
				"usage":{"duration":4}
			}`,
			wantURL: "https://cdn.example.com/coexist.png",
		},
		{
			name: "non-empty result without media or duration reads result_data.usage.duration",
			body: `{
				"id":"task_ev_coexist_vid","status":"completed",
				"result":{"task_status":"SUCCEEDED"},
				"results":["https://cdn.example.com/coexist.mp4"],
				"result_data":{
					"output":{"video_url":"https://cdn.example.com/coexist.mp4"},
					"usage":{"duration":4}
				}
			}`,
			wantURL:   "https://cdn.example.com/coexist.mp4",
			wantFacts: map[string]any{"seconds": float64(4)},
		},
		{
			name: "null outer video_url does not mask result_data.output.images",
			body: `{
				"id":"task_ev_null_vid","status":"completed",
				"result_data":{
					"video_url":null,
					"output":{"images":[{"url":"https://cdn.example.com/null-vid.png"}]},
					"usage":{"duration":4}
				}
			}`,
			wantURL: "https://cdn.example.com/null-vid.png",
		},
		{
			name: "empty outer images array does not mask result_data.output.video_url",
			body: `{
				"id":"task_ev_empty_img","status":"completed",
				"result_data":{
					"images":[],
					"output":{"video_url":"https://cdn.example.com/empty-img.mp4"},
					"usage":{"duration":4}
				}
			}`,
			wantURL:   "https://cdn.example.com/empty-img.mp4",
			wantFacts: map[string]any{"seconds": float64(4)},
		},
		{
			name: "outer generic url does not preempt output.video_url",
			body: `{
				"id":"task_ev_generic_url","status":"completed",
				"result_data":{
					"url":"https://status.example.com/task/1",
					"output":{"video_url":"https://cdn.example.com/preferred.mp4"},
					"usage":{"duration":4}
				}
			}`,
			wantURL:   "https://cdn.example.com/preferred.mp4",
			wantFacts: map[string]any{"seconds": float64(4)},
		},
		{
			name: "object result_data output.music omits video seconds",
			body: `{
				"id":"task_ev_music","status":"completed",
				"result_data":{
					"output":{"music":[{"audio_url":"https://cdn.example.com/track.mp3"}]},
					"usage":{"duration":12}
				}
			}`,
			wantURL: "https://cdn.example.com/track.mp3",
		},
		{
			name: "object result_data output.image_urls omits video seconds",
			body: `{
				"id":"task_ev_img_urls","status":"completed",
				"result_data":{
					"output":{"image_urls":["https://cdn.example.com/urls.png"]},
					"usage":{"duration":4}
				}
			}`,
			wantURL: "https://cdn.example.com/urls.png",
		},
		{
			name: "non-nil wan-3.0 task with object result_data extracts usage.duration",
			task: &model.Task{Properties: model.Properties{OriginModelName: "wan-3.0"}},
			body: `{
				"id":"task_ev_wan_nonnil","status":"completed","duration":53,
				"result_data":{
					"output":{"video_url":"https://cdn.example.com/wan-nonnil.mp4"},
					"usage":{"duration":4}
				}
			}`,
			wantURL:   "https://cdn.example.com/wan-nonnil.mp4",
			wantFacts: map[string]any{"seconds": float64(4)},
		},
		{
			name: "non-nil happywan task with object result_data extracts usage.duration",
			task: &model.Task{Properties: model.Properties{OriginModelName: "happywan"}},
			body: `{
				"id":"task_ev_hw_nonnil","status":"completed","duration":53,
				"result_data":{
					"output":{"video_url":"https://cdn.example.com/hw-nonnil.mp4"},
					"usage":{"duration":6}
				}
			}`,
			wantURL:   "https://cdn.example.com/hw-nonnil.mp4",
			wantFacts: map[string]any{"seconds": float64(6)},
		},
		{
			name: "object result_data output.video_url without top-level results",
			body: `{
				"id":"task_ev_wan_2","status":"completed","duration":43,
				"result_data":{
					"output":{"video_url":"https://cdn.example.com/wan2.mp4"},
					"usage":{"duration":4}
				}
			}`,
			wantURL:   "https://cdn.example.com/wan2.mp4",
			wantFacts: map[string]any{"seconds": float64(4)},
		},
		{
			name: "object result_data without usage still ignores top-level elapsed duration",
			body: `{
				"id":"task_ev_wan_3","status":"completed","duration":53,
				"result_data":{
					"output":{"video_url":"https://cdn.example.com/wan3.mp4"}
				}
			}`,
			wantURL: "https://cdn.example.com/wan3.mp4",
		},
		{
			name: "object result_data output.images omits video seconds",
			body: `{
				"id":"task_ev_img_1","status":"completed","duration":12,
				"result_data":{
					"output":{"images":[{"url":"https://cdn.example.com/img.png"}]},
					"usage":{"duration":4}
				}
			}`,
			wantURL: "https://cdn.example.com/img.png",
		},
		{
			name: "object result_data on image task omits video seconds",
			task: &model.Task{Action: "image_gen"},
			body: `{
				"id":"task_ev_img_2","status":"completed",
				"result_data":{
					"output":{"url":"https://cdn.example.com/img2.png"},
					"usage":{"duration":4}
				}
			}`,
			wantURL: "https://cdn.example.com/img2.png",
		},
		{
			name:    "null result_data leaves top-level results usable",
			body:    `{"id":"task_ev_null","status":"completed","results":["https://cdn.example.com/null.mp4"],"result_data":null}`,
			wantURL: "https://cdn.example.com/null.mp4",
		},
		{
			name:    "scalar result_data does not fail unmarshal",
			body:    `{"id":"task_ev_scalar","status":"completed","results":["https://cdn.example.com/scalar.mp4"],"result_data":"pending"}`,
			wantURL: "https://cdn.example.com/scalar.mp4",
		},
		{
			name: "result generic url with result_data.output.images omits video seconds",
			body: `{
				"id":"task_ev_coexist_url_img","status":"completed",
				"result":{"url":"https://status.example.com/task/1"},
				"result_data":{
					"output":{"images":[{"url":"https://cdn.example.com/a.png"}]},
					"usage":{"duration":4}
				}
			}`,
			wantURL: "https://status.example.com/task/1",
		},
		{
			name: "result generic url with result_data.output.music omits video seconds",
			body: `{
				"id":"task_ev_coexist_url_music","status":"completed",
				"result":{"url":"https://status.example.com/task/2"},
				"result_data":{
					"output":{"music":[{"audio_url":"https://cdn.example.com/a.mp3"}]},
					"usage":{"duration":4}
				}
			}`,
			wantURL: "https://status.example.com/task/2",
		},
		{
			name: "result video_url does not pull result_data.usage when result_data holds images",
			body: `{
				"id":"task_ev_coexist_vid_img","status":"completed",
				"result":{"video_url":"https://cdn.example.com/v.mp4"},
				"result_data":{
					"output":{"images":[{"url":"https://cdn.example.com/a.png"}]},
					"usage":{"duration":4}
				}
			}`,
			wantURL: "https://cdn.example.com/v.mp4",
		},
		{
			name: "empty videos[0].url placeholder does not mask result_data.output.images",
			body: `{
				"id":"task_ev_empty_vid_url","status":"completed",
				"result_data":{
					"videos":[{"url":""}],
					"output":{"images":[{"url":"https://cdn.example.com/a.png"}]},
					"usage":{"duration":4}
				}
			}`,
			wantURL: "https://cdn.example.com/a.png",
		},
		{
			name: "null video.url placeholder does not mask result_data.output.images",
			body: `{
				"id":"task_ev_null_vid_obj","status":"completed",
				"result_data":{
					"video":{"url":null},
					"output":{"images":[{"url":"https://cdn.example.com/b.png"}]},
					"usage":{"duration":4}
				}
			}`,
			wantURL: "https://cdn.example.com/b.png",
		},
		{
			name: "empty images[0].url placeholder does not mask result_data.output.video_url",
			body: `{
				"id":"task_ev_empty_img_url","status":"completed",
				"result_data":{
					"images":[{"url":""}],
					"output":{"video_url":"https://cdn.example.com/v.mp4"},
					"usage":{"duration":4}
				}
			}`,
			wantURL:   "https://cdn.example.com/v.mp4",
			wantFacts: map[string]any{"seconds": float64(4)},
		},
		{
			name: "magi-2-5 video-input reads object result_data.usage.cost.usd",
			task: &model.Task{
				Properties: model.Properties{OriginModelName: "magi-2-5"},
				PrivateData: model.TaskPrivateData{
					BillingContext: &model.TaskBillingContext{
						OriginModelName: "magi-2-5",
						TieredSnapshot: &billingexpr.BillingSnapshot{
							UsageFacts: map[string]any{"input_media": "with_input"},
						},
					},
				},
			},
			body: `{
				"id":"task_ev_magi_rd","status":"completed",
				"result_data":{
					"output":{"video_url":"https://cdn.example.com/magi.mp4"},
					"usage":{"cost":{"usd":0.25}}
				}
			}`,
			wantURL:   "https://cdn.example.com/magi.mp4",
			wantFacts: map[string]any{"stage": "settled", "credits": float64(0.25)},
		},
		{
			name: "magi-2-5 video-input ignores result_data.usage when result.video_url coexists",
			task: &model.Task{
				Properties: model.Properties{OriginModelName: "magi-2-5"},
				PrivateData: model.TaskPrivateData{
					BillingContext: &model.TaskBillingContext{
						OriginModelName: "magi-2-5",
						TieredSnapshot: &billingexpr.BillingSnapshot{
							UsageFacts: map[string]any{"input_media": "with_input"},
						},
					},
				},
			},
			body: `{
				"id":"task_ev_magi_coexist","status":"completed",
				"result":{"video_url":"https://cdn.example.com/magi-main.mp4"},
				"result_data":{
					"output":{"images":[{"url":"https://cdn.example.com/a.png"}]},
					"usage":{"cost":{"usd":0.25}}
				}
			}`,
			wantURL: "https://cdn.example.com/magi-main.mp4",
		},
		{
			name: "happywan video-input output-only object result_data fails closed",
			task: &model.Task{
				Properties: model.Properties{OriginModelName: "happywan"},
				PrivateData: model.TaskPrivateData{
					BillingContext: &model.TaskBillingContext{
						OriginModelName: "happywan",
						OtherRatios:     map[string]float64{"seconds": 50},
					},
				},
			},
			body: `{
				"id":"task_ev_hw_out_only","status":"completed",
				"result_data":{
					"output":{"video_url":"https://cdn.example.com/hw-out.mp4"},
					"usage":{"duration":5}
				}
			}`,
			wantURL: "https://cdn.example.com/hw-out.mp4",
		},
		{
			name: "happywan video-input sums input and output durations from object result_data.usage",
			task: &model.Task{
				Properties: model.Properties{OriginModelName: "happywan"},
				PrivateData: model.TaskPrivateData{
					BillingContext: &model.TaskBillingContext{
						OriginModelName: "happywan",
						OtherRatios:     map[string]float64{"seconds": 50},
					},
				},
			},
			body: `{
				"id":"task_ev_hw_sum","status":"completed",
				"result_data":{
					"output":{"video_url":"https://cdn.example.com/hw-sum.mp4"},
					"usage":{"input_video_duration":8,"output_video_duration":5}
				}
			}`,
			wantURL:   "https://cdn.example.com/hw-sum.mp4",
			wantFacts: map[string]any{"seconds": float64(13)},
		},
		{
			name: "result empty placeholders with generic url still detect result_data.output.images",
			body: `{
				"id":"task_ev_empty_meta_img","status":"completed",
				"result":{"url":"https://status.example.com/1","videos":[],"video_url":"","video":{},"usage":{},"duration":""},
				"result_data":{
					"output":{"images":[{"url":"https://cdn.example.com/a.png"}]},
					"usage":{"duration":4}
				},
				"usage":{"duration":4}
			}`,
			wantURL: "https://status.example.com/1",
		},
		{
			name: "result empty placeholders fall back to result_data video_url and usage.duration",
			body: `{
				"id":"task_ev_empty_meta_vid","status":"completed",
				"result":{"video_url":"","videos":[],"usage":{}},
				"result_data":{
					"output":{"video_url":"https://cdn.example.com/fallback.mp4"},
					"usage":{"duration":4}
				}
			}`,
			wantURL:   "https://cdn.example.com/fallback.mp4",
			wantFacts: map[string]any{"seconds": float64(4)},
		},
		{
			name: "magi-2-5 video-input empty placeholders in result fall back to result_data.usage.cost.usd",
			task: &model.Task{
				Properties: model.Properties{OriginModelName: "magi-2-5"},
				PrivateData: model.TaskPrivateData{
					BillingContext: &model.TaskBillingContext{
						OriginModelName: "magi-2-5",
						TieredSnapshot: &billingexpr.BillingSnapshot{
							UsageFacts: map[string]any{"input_media": "with_input"},
						},
					},
				},
			},
			body: `{
				"id":"task_ev_magi_empty_meta","status":"completed",
				"result":{"video_url":"","usage":{}},
				"result_data":{
					"output":{"video_url":"https://cdn.example.com/magi-fallback.mp4"},
					"usage":{"cost":{"usd":0.25}}
				}
			}`,
			wantURL:   "https://cdn.example.com/magi-fallback.mp4",
			wantFacts: map[string]any{"stage": "settled", "credits": float64(0.25)},
		},
		{
			name: "happywan non-video-input strips bare outer result_data.duration",
			task: &model.Task{Properties: model.Properties{OriginModelName: "happywan"}},
			body: `{
				"id":"task_ev_hw_strip_dur","status":"completed",
				"result_data":{
					"duration":53,
					"output":{"video_url":"https://cdn.example.com/hw-strip.mp4"},
					"usage":{"duration":6}
				}
			}`,
			wantURL:   "https://cdn.example.com/hw-strip.mp4",
			wantFacts: map[string]any{"seconds": float64(6)},
		},
	}
	for _, tc := range objectCases {
		t.Run(tc.name, func(t *testing.T) {
			got, parseErr := a.ParseTaskResult(tc.task, nil, []byte(tc.body))
			require.NoError(t, parseErr)
			assert.Equal(t, string(model.TaskStatusSuccess), got.Status)
			assert.Equal(t, tc.wantURL, got.Url)
			assert.Equal(t, tc.wantURL, got.RemoteUrl)
			if tc.wantFacts == nil {
				assert.Nil(t, got.UsageFacts)
			} else {
				assert.Equal(t, tc.wantFacts, got.UsageFacts)
			}
		})
	}

	// Completion settlement check on wan-3.0 tiered snapshot with object result_data facts.
	wanBody := []byte(`{
		"id":"task_ev_wan_settle","status":"completed","duration":53,
		"results":["https://cdn.example.com/wan-settle.mp4"],
		"result_data":{
			"model":"wan3.0-video",
			"output":{"task_status":"SUCCEEDED","video_url":"https://cdn.example.com/wan-settle.mp4"},
			"usage":{"SR":480,"duration":4,"input_video_duration":0,"output_video_duration":4}
		}
	}`)
	wanTask := &model.Task{Properties: model.Properties{OriginModelName: "wan-3.0"}}
	wanInfo, err := a.ParseTaskResult(wanTask, nil, wanBody)
	require.NoError(t, err)
	wanExpr := `u("resolution") == "480P" ? u("seconds") * 0.044118 : u("seconds") * 0.088235`
	wanSnap := &billingexpr.BillingSnapshot{
		BillingMode:      "tiered_expr",
		ModelName:        "wan-3.0",
		ExprString:       wanExpr,
		ExprHash:         billingexpr.ExprHashString(wanExpr),
		GroupRatio:       1,
		QuotaPerUnit:     500000,
		TaskUsageBilling: true,
		UsageFacts:       map[string]any{"resolution": "480P", "seconds": float64(15)},
	}
	wanRes, wanMerged, err := service.EvaluateTaskCompletionUsage(wanSnap, wanInfo.UsageFacts)
	require.NoError(t, err)
	assert.Equal(t, common.QuotaRound(4*0.044118*500000), wanRes.ActualQuotaAfterGroup)
	assert.Equal(t, map[string]any{"resolution": "480P", "seconds": float64(4)}, wanMerged)

	// Processing with flat numeric and string numeric progress.
	for _, body := range []string{
		`{"id":"task_ev_3","status":"processing","progress":65}`,
		`{"id":"task_ev_3s","status":"processing","progress":"65"}`,
	} {
		info, err = a.ParseTaskResult(nil, nil, []byte(body))
		require.NoError(t, err)
		assert.Equal(t, string(model.TaskStatusInProgress), info.Status)
		assert.Equal(t, "65%", info.Progress)
	}

	// Failed with flat object error.message and bare string error.
	failed := []byte(`{"id":"task_ev_4","status":"failed","error":{"code":"content_policy","message":"safety filter triggered"}}`)
	info, err = a.ParseTaskResult(nil, nil, failed)
	require.NoError(t, err)
	assert.Equal(t, string(model.TaskStatusFailure), info.Status)
	assert.Equal(t, "safety filter triggered", info.Reason)

	failedStr := []byte(`{"id":"task_ev_5","status":"failed","error":"upstream timeout"}`)
	info, err = a.ParseTaskResult(nil, nil, failedStr)
	require.NoError(t, err)
	assert.Equal(t, string(model.TaskStatusFailure), info.Status)
	assert.Equal(t, "upstream timeout", info.Reason)
}

func TestTaskAdaptor_PolicyIsolationAndValidatedBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var adaptor channel.TaskAdaptor = &TaskAdaptor{}
	_, isValidatedBilling := adaptor.(channel.TaskValidatedBillingProvider)
	assert.True(t, isValidatedBilling)
	_, isValidatedFacts := adaptor.(channel.TaskValidatedUsageFactsProvider)
	assert.True(t, isValidatedFacts)

	newContext := func(payload string) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		return c
	}

	t.Run("preset vs none isolates tier multiplier on identical seedance-2-5 480p media request", func(t *testing.T) {
		payload := `{"model":"seedance-2-5","operation":"first_frame","prompt":"animate","duration":5,"resolution":"480p","image_with_roles":[{"url":"https://cdn.example/a.png","role":"first_frame"}]}`

		presetCtx := newContext(payload)
		presetInfo := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-5",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName:    "seedance-2.5",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{VideoTierBillingPolicy: kitdto.VideoTierBillingPolicyPreset},
			},
		}
		presetAdaptor := &TaskAdaptor{}
		require.Nil(t, presetAdaptor.ValidateRequestAndSetAction(presetCtx, presetInfo))
		presetRatios, err := presetAdaptor.EstimateBillingValidated(presetCtx, presetInfo)
		require.NoError(t, err)
		assert.Equal(t, 5.0, presetRatios["seconds"])
		assert.InDelta(t, 0.0576/0.216, presetRatios["tier"], 1e-9)
		assert.False(t, presetInfo.AutoDurationBilling)

		noneCtx := newContext(payload)
		noneInfo := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-5",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName:    "seedance-2.5",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{VideoTierBillingPolicy: kitdto.VideoTierBillingPolicyNone},
			},
		}
		noneAdaptor := &TaskAdaptor{}
		require.Nil(t, noneAdaptor.ValidateRequestAndSetAction(noneCtx, noneInfo))
		noneRatios, err := noneAdaptor.EstimateBillingValidated(noneCtx, noneInfo)
		require.NoError(t, err)
		assert.Equal(t, map[string]float64{"seconds": 5}, noneRatios)
		assert.False(t, noneInfo.AutoDurationBilling)
	})

	t.Run("seedance-2-5 1080p passes under none and fails closed under preset", func(t *testing.T) {
		payload := `{"model":"seedance-2-5","operation":"text_to_video","prompt":"city","duration":5,"resolution":"1080p"}`

		noneCtx := newContext(payload)
		noneInfo := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-5",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName:    "seedance-2.5",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{VideoTierBillingPolicy: kitdto.VideoTierBillingPolicyNone},
			},
		}
		noneAdaptor := &TaskAdaptor{}
		require.Nil(t, noneAdaptor.ValidateRequestAndSetAction(noneCtx, noneInfo))
		ratios, err := noneAdaptor.EstimateBillingValidated(noneCtx, noneInfo)
		require.NoError(t, err)
		assert.Equal(t, map[string]float64{"seconds": 5}, ratios)

		for _, policy := range []string{"", kitdto.VideoTierBillingPolicyPreset} {
			presetCtx := newContext(payload)
			presetInfo := &relaycommon.RelayInfo{
				OriginModelName: "seedance-2-5",
				TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
				ChannelMeta: &relaycommon.ChannelMeta{
					UpstreamModelName:    "seedance-2.5",
					ChannelOtherSettings: kitdto.ChannelOtherSettings{VideoTierBillingPolicy: policy},
				},
			}
			presetAdaptor := &TaskAdaptor{}
			taskErr := presetAdaptor.ValidateRequestAndSetAction(presetCtx, presetInfo)
			require.NotNil(t, taskErr)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
			assert.Contains(t, taskErr.Message, `video_tier_billing_policy="none"`)

			_, err := presetAdaptor.EstimateBillingValidated(presetCtx, presetInfo)
			require.Error(t, err)
			assert.Nil(t, presetAdaptor.EstimateBilling(presetCtx, presetInfo), "invalid input must never fall back to default 5s")
		}
	})

	t.Run("none policy still enforces video contract and duration upper bound", func(t *testing.T) {
		for _, payload := range []string{
			`{"model":"seedance-2-5","operation":"text_to_video","prompt":"city","duration":5,"resolution":"999p"}`,
			`{"model":"seedance-2-5","operation":"text_to_video","prompt":"city","duration":31,"resolution":"1080p"}`,
			`{"model":"kling-v3","prompt":"city","duration":3601}`,
		} {
			c := newContext(payload)
			info := &relaycommon.RelayInfo{
				TaskRelayInfo: &relaycommon.TaskRelayInfo{},
				ChannelMeta: &relaycommon.ChannelMeta{
					ChannelOtherSettings: kitdto.ChannelOtherSettings{VideoTierBillingPolicy: kitdto.VideoTierBillingPolicyNone},
				},
			}
			a := &TaskAdaptor{}
			taskErr := a.ValidateRequestAndSetAction(c, info)
			require.NotNil(t, taskErr, payload)
			assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
		}
	})

	t.Run("invalid runtime policy fails closed in both validation and estimate", func(t *testing.T) {
		payload := `{"model":"seedance-2-5","operation":"text_to_video","prompt":"city","duration":5,"resolution":"720p"}`
		c := newContext(payload)
		info := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-5",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName:    "seedance-2.5",
				ChannelOtherSettings: kitdto.ChannelOtherSettings{VideoTierBillingPolicy: "invalid_policy"},
			},
		}
		a := &TaskAdaptor{}
		taskErr := a.ValidateRequestAndSetAction(c, info)
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)

		_, err := a.EstimateBillingValidated(c, info)
		require.Error(t, err)
		assert.Nil(t, a.EstimateBilling(c, info))
	})

	t.Run("validation and estimation share rateModel for wan-3.0 and fixed SKU", func(t *testing.T) {
		fixedCtx := newContext(`{"model":"wan-3.0","operation":"text_to_video","prompt":"city","duration":5,"resolution":"720P"}`)
		fixedInfo := &relaycommon.RelayInfo{
			OriginModelName: "wan-3.0",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "wan30-720p"},
		}
		fixedAdaptor := &TaskAdaptor{}
		require.Nil(t, fixedAdaptor.ValidateRequestAndSetAction(fixedCtx, fixedInfo))
		ratios, err := fixedAdaptor.EstimateBillingValidated(fixedCtx, fixedInfo)
		require.NoError(t, err)
		assert.Equal(t, map[string]float64{"seconds": 5}, ratios)

		unmappedCtx := newContext(`{"model":"wan-3.0","operation":"text_to_video","prompt":"city","duration":5,"resolution":"480P"}`)
		unmappedInfo := &relaycommon.RelayInfo{
			OriginModelName: "wan-3.0",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			ChannelMeta:     &relaycommon.ChannelMeta{},
		}
		unmappedAdaptor := &TaskAdaptor{}
		require.Nil(t, unmappedAdaptor.ValidateRequestAndSetAction(unmappedCtx, unmappedInfo))
		ratios, err = unmappedAdaptor.EstimateBillingValidated(unmappedCtx, unmappedInfo)
		require.NoError(t, err)
		assert.Equal(t, 5.0, ratios["seconds"])
		assert.InDelta(t, 0.25, ratios["tier"], 1e-9)
	})

	t.Run("auto duration flag sets true only for duration -1 and resets on explicit duration", func(t *testing.T) {
		autoCtx := newContext(`{"model":"seedance-2-5","operation":"text_to_video","prompt":"city","duration":-1,"resolution":"720p"}`)
		info := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-5",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "seedance-2.5"},
		}
		a := &TaskAdaptor{}
		require.Nil(t, a.ValidateRequestAndSetAction(autoCtx, info))
		assert.True(t, info.AutoDurationBilling)

		ratios, err := a.EstimateBillingValidated(autoCtx, info)
		require.NoError(t, err)
		assert.Equal(t, 30.0, ratios["seconds"])
		assert.True(t, info.AutoDurationBilling)

		facts, err := a.ExtractUsageFactsValidated(autoCtx, info)
		require.NoError(t, err)
		assert.Equal(t, float64(30), facts["seconds"])
		assert.True(t, info.AutoDurationBilling)

		explicitCtx := newContext(`{"model":"seedance-2-5","operation":"text_to_video","prompt":"city","duration":6,"resolution":"720p"}`)
		require.Nil(t, a.ValidateRequestAndSetAction(explicitCtx, info))
		assert.False(t, info.AutoDurationBilling)
		ratios, err = a.EstimateBillingValidated(explicitCtx, info)
		require.NoError(t, err)
		assert.Equal(t, 6.0, ratios["seconds"])
		assert.False(t, info.AutoDurationBilling)
	})
}

func TestParseTaskResult_ActualVideoDuration(t *testing.T) {
	a := &TaskAdaptor{}

	validCases := []struct {
		name string
		body string
		want float64
	}{
		{
			name: "videos[0].duration number",
			body: `{"code":200,"data":{"id":"t1","status":"completed","result":{"videos":[{"url":"https://cdn.example/v.mp4","duration":8}]}}}`,
			want: 8,
		},
		{
			name: "videos[0].seconds string",
			body: `{"code":200,"data":{"id":"t2","status":"completed","result":{"videos":[{"url":"https://cdn.example/v.mp4","seconds":"8.5"}]}}}`,
			want: 8.5,
		},
		{
			name: "result.video.duration",
			body: `{"code":200,"data":{"id":"t3","status":"completed","result":{"video":{"url":"https://cdn.example/v.mp4","duration":12}}}}`,
			want: 12,
		},
		{
			name: "result.actual_duration",
			body: `{"code":200,"data":{"id":"t4","status":"completed","result":{"video_url":"https://cdn.example/v.mp4","actual_duration":10}}}`,
			want: 10,
		},
		{
			name: "result.usage.duration",
			body: `{"code":200,"data":{"id":"t4u","status":"completed","result":{"videos":[{"url":"https://cdn.example/v.mp4"}],"usage":{"duration":11}}}}`,
			want: 11,
		},
		{
			name: "data.usage.seconds",
			body: `{"code":200,"data":{"id":"t5","status":"completed","usage":{"seconds":9},"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}}`,
			want: 9,
		},
		{
			name: "data.video_duration",
			body: `{"code":200,"data":{"id":"t6a","status":"completed","video_duration":7,"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}}`,
			want: 7,
		},
		{
			name: "data.actual_duration",
			body: `{"code":200,"data":{"id":"t6b","status":"completed","actual_duration":13,"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}}`,
			want: 13,
		},
		{
			name: "flat top-level usage.seconds",
			body: `{"id":"t7u","status":"completed","usage":{"seconds":14},"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}`,
			want: 14,
		},
		{
			name: "flat top-level video_duration",
			body: `{"id":"t7a","status":"completed","video_duration":6,"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}`,
			want: 6,
		},
		{
			name: "flat top-level actual_duration",
			body: `{"id":"t7b","status":"completed","actual_duration":15,"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}`,
			want: 15,
		},
		{
			name: "flat top-level elapsed duration ignored in favor of result.videos[0].duration",
			body: `{"id":"t8","status":"completed","duration":166,"result":{"videos":[{"url":"https://cdn.example/v.mp4","duration":8}]}}`,
			want: 8,
		},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			info, err := a.ParseTaskResult(nil, nil, []byte(tc.body))
			require.NoError(t, err)
			assert.Equal(t, string(model.TaskStatusSuccess), info.Status)
			require.NotNil(t, info.UsageFacts)
			assert.Equal(t, tc.want, info.UsageFacts["seconds"])
		})
	}

	omittedOrInvalidCases := []struct {
		name string
		body string
	}{
		{
			name: "missing duration",
			body: `{"code":200,"data":{"id":"t1","status":"completed","result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}}`,
		},
		{
			name: "flat top-level elapsed duration 166 ignored without media duration",
			body: `{"id":"t_flat_166","status":"completed","duration":166,"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}`,
		},
		{
			name: "flat top-level elapsed duration 12 ignored without media duration",
			body: `{"id":"t_flat_12","status":"completed","duration":12,"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}`,
		},
		{
			name: "flat top-level bare seconds ignored without media duration",
			body: `{"id":"t_flat_sec","status":"completed","seconds":12,"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}`,
		},
		{
			name: "nested data.duration ignored without media duration",
			body: `{"code":200,"data":{"id":"t_data_dur","status":"completed","duration":12,"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}}`,
		},
		{
			name: "nested data.seconds ignored without media duration",
			body: `{"code":200,"data":{"id":"t_data_sec","status":"completed","seconds":12,"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}}`,
		},
		{
			name: "nested data.actual_time ignored without media duration",
			body: `{"code":200,"data":{"id":"t_data_time","status":"completed","actual_time":12,"result":{"videos":[{"url":"https://cdn.example/v.mp4"}]}}}`,
		},
		{
			name: "zero duration",
			body: `{"code":200,"data":{"id":"t2","status":"completed","result":{"videos":[{"url":"https://cdn.example/v.mp4","duration":0}]}}}`,
		},
		{
			name: "negative duration",
			body: `{"code":200,"data":{"id":"t3","status":"completed","result":{"videos":[{"url":"https://cdn.example/v.mp4","duration":-5}]}}}`,
		},
		{
			name: "corrupt video duration does not fall through to data.video_duration",
			body: `{"code":200,"data":{"id":"t4","status":"completed","video_duration":10,"result":{"videos":[{"url":"https://cdn.example/v.mp4","duration":-1}]}}}`,
		},
		{
			name: "NaN string duration",
			body: `{"code":200,"data":{"id":"t5","status":"completed","result":{"videos":[{"url":"https://cdn.example/v.mp4","duration":"NaN"}]}}}`,
		},
		{
			name: "oversized duration above MaxTaskDurationSeconds",
			body: `{"code":200,"data":{"id":"t6","status":"completed","result":{"videos":[{"url":"https://cdn.example/v.mp4","duration":3601}]}}}`,
		},
		{
			name: "failed status ignores duration",
			body: `{"code":200,"data":{"id":"t7","status":"failed","video_duration":8,"error":{"message":"boom"}}}`,
		},
		{
			name: "in-progress status ignores duration",
			body: `{"code":200,"data":{"id":"t8","status":"processing","video_duration":30}}`,
		},
		{
			name: "music task does not populate video seconds",
			body: `{"code":200,"data":{"id":"t9","status":"completed","video_duration":120,"result":{"music":[{"audio_url":"https://cdn.example/a.mp3","duration":120}]}}}`,
		},
		{
			name: "image task does not populate video seconds",
			body: `{"code":200,"data":{"id":"t10","status":"completed","video_duration":5,"result":{"images":[{"url":"https://cdn.example/i.png"}]}}}`,
		},
	}

	for _, tc := range omittedOrInvalidCases {
		t.Run(tc.name, func(t *testing.T) {
			info, err := a.ParseTaskResult(nil, nil, []byte(tc.body))
			require.NoError(t, err)
			assert.Nil(t, info.UsageFacts)
		})
	}
}

func TestAdjustBillingOnComplete_AutoDuration(t *testing.T) {
	a := &TaskAdaptor{}

	t.Run("recomputes quota for actual seconds under ModelPrice without tier", func(t *testing.T) {
		// ModelPrice=0.01 ($0.01/s = 5000 quota/s), GroupRatio=0.75 => 3750 quota/s.
		// Pre-consumed 30s = 112500; actual 8s = 30000.
		task := &model.Task{
			TaskID: "task_auto_none",
			Status: model.TaskStatusSuccess,
			Quota:  112500,
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{
					ModelPrice:          0.01,
					GroupRatio:          0.75,
					OtherRatios:         map[string]float64{"seconds": 30},
					PerCallBilling:      true,
					AutoDurationBilling: true,
				},
			},
		}
		got := a.AdjustBillingOnComplete(task, &relaycommon.TaskInfo{
			Status:     string(model.TaskStatusSuccess),
			UsageFacts: map[string]any{"seconds": float64(8)},
		})
		assert.Equal(t, 30000, got)
	})

	t.Run("preserves tier multiplier during auto-duration reconciliation", func(t *testing.T) {
		// ModelPrice=0.216, GroupRatio=0.5 => base=54000; tier=0.09608/0.216.
		// Pre-consumed 30s = 720600; actual 8s = 192160.
		tier := 0.09608 / 0.216
		task := &model.Task{
			TaskID: "task_auto_tier",
			Status: model.TaskStatusSuccess,
			Quota:  720600,
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{
					ModelPrice:          0.216,
					GroupRatio:          0.5,
					OtherRatios:         map[string]float64{"seconds": 30, "tier": tier},
					PerCallBilling:      true,
					AutoDurationBilling: true,
				},
			},
		}
		got := a.AdjustBillingOnComplete(task, &relaycommon.TaskInfo{
			Status:     string(model.TaskStatusSuccess),
			UsageFacts: map[string]any{"seconds": float64(8)},
		})
		assert.Equal(t, 192160, got)
	})

	t.Run("recomputes quota under ModelRatio mode", func(t *testing.T) {
		// ModelRatio=0.02 => base = 0.02/2 * 500000 * 1 = 5000 quota/s.
		// Pre-consumed 30s = 150000; actual 10s = 50000.
		task := &model.Task{
			TaskID: "task_auto_ratio",
			Status: model.TaskStatusSuccess,
			Quota:  150000,
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{
					ModelPrice:          -1,
					ModelRatio:          0.02,
					GroupRatio:          1.0,
					OtherRatios:         map[string]float64{"seconds": 30},
					AutoDurationBilling: true,
				},
			},
		}
		got := a.AdjustBillingOnComplete(task, &relaycommon.TaskInfo{
			Status:     string(model.TaskStatusSuccess),
			UsageFacts: map[string]any{"seconds": float64(10)},
		})
		assert.Equal(t, 50000, got)
	})

	t.Run("returns 0 for explicit-duration tasks, failures, free group, invalid/missing/exceeding duration, and overflow", func(t *testing.T) {
		baseTask := func() *model.Task {
			return &model.Task{
				TaskID: "task_guard",
				Status: model.TaskStatusSuccess,
				Quota:  150000,
				PrivateData: model.TaskPrivateData{
					BillingContext: &model.TaskBillingContext{
						ModelPrice:          0.01,
						GroupRatio:          1.0,
						OtherRatios:         map[string]float64{"seconds": 30},
						PerCallBilling:      true,
						AutoDurationBilling: true,
					},
				},
			}
		}

		// AutoDurationBilling == false
		explicit := baseTask()
		explicit.PrivateData.BillingContext.AutoDurationBilling = false
		assert.Equal(t, 0, a.AdjustBillingOnComplete(explicit, &relaycommon.TaskInfo{
			Status:     string(model.TaskStatusSuccess),
			UsageFacts: map[string]any{"seconds": float64(8)},
		}))

		// Failure status
		failed := baseTask()
		failed.Status = model.TaskStatusFailure
		assert.Equal(t, 0, a.AdjustBillingOnComplete(failed, &relaycommon.TaskInfo{
			Status:     string(model.TaskStatusFailure),
			UsageFacts: map[string]any{"seconds": float64(8)},
		}))

		// Free group (GroupRatio <= 0)
		freeGroup := baseTask()
		freeGroup.Quota = 0
		freeGroup.PrivateData.BillingContext.GroupRatio = 0
		assert.Equal(t, 0, a.AdjustBillingOnComplete(freeGroup, &relaycommon.TaskInfo{
			Status:     string(model.TaskStatusSuccess),
			UsageFacts: map[string]any{"seconds": float64(8)},
		}))

		// Missing, zero, negative, NaN, Inf, equal to 30, exceeding 30, exceeding MaxTaskDurationSeconds
		for _, facts := range []map[string]any{
			nil,
			{},
			{"seconds": float64(0)},
			{"seconds": float64(-5)},
			{"seconds": math.NaN()},
			{"seconds": math.Inf(1)},
			{"seconds": float64(30)},
			{"seconds": float64(45)},
			{"seconds": float64(relaycommon.MaxTaskDurationSeconds + 1)},
		} {
			assert.Equal(t, 0, a.AdjustBillingOnComplete(baseTask(), &relaycommon.TaskInfo{
				Status:     string(model.TaskStatusSuccess),
				UsageFacts: facts,
			}), "facts=%v", facts)
		}

		// Overflow protection (QuotaFromFloatChecked clamp returns 0, never negative)
		overflow := baseTask()
		overflow.PrivateData.BillingContext.ModelPrice = float64(common.MaxQuota)
		assert.Equal(t, 0, a.AdjustBillingOnComplete(overflow, &relaycommon.TaskInfo{
			Status:     string(model.TaskStatusSuccess),
			UsageFacts: map[string]any{"seconds": float64(8)},
		}))
	})
}

func TestExtractUsageFactsValidated_NativeModels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	a := &TaskAdaptor{}

	cases := []struct {
		name      string
		modelName string
		rawBody   map[string]any
		wantFacts map[string]any
	}{
		{
			name:      "magi-2 video",
			modelName: "magi-2",
			rawBody:   map[string]any{"duration": 6, "resolution": "1080p"},
			wantFacts: map[string]any{"seconds": float64(6)},
		},
		{
			name:      "seedance-2-5 with image input",
			modelName: "seedance-2-5",
			rawBody:   map[string]any{"duration": 5, "resolution": "480p", "image_urls": []string{"https://example.com/ref.png"}},
			wantFacts: map[string]any{"seconds": float64(5), "resolution": "480p", "input_media": "with_input"},
		},
		{
			name:      "seedance-2-5-flash ignores image input for video-only tier",
			modelName: "seedance-2-5-flash",
			rawBody:   map[string]any{"duration": 5, "image_urls": []string{"https://example.com/ref.png"}},
			wantFacts: map[string]any{"seconds": float64(5), "resolution": "720p", "input_media": "none"},
		},
		{
			name:      "seedance-2-0 defaults 480p",
			modelName: "seedance-2-0",
			rawBody:   map[string]any{"duration": 10},
			wantFacts: map[string]any{"seconds": float64(10), "resolution": "480p", "input_media": "none"},
		},
		{
			name:      "wan-3.0 defaults 720P",
			modelName: "wan-3.0",
			rawBody:   map[string]any{"duration": 5},
			wantFacts: map[string]any{"seconds": float64(5), "resolution": "720P"},
		},
		{
			name:      "happywan defaults 1080P",
			modelName: "happywan",
			rawBody:   map[string]any{"duration": 5},
			wantFacts: map[string]any{"seconds": float64(5), "resolution": "1080P"},
		},
		{
			name:      "happywan normalizes lowercase resolution and reserves 50s for video input",
			modelName: "happywan",
			rawBody:   map[string]any{"duration": 5, "resolution": "480p", "video_urls": []string{"https://example.com/in.mp4"}},
			wantFacts: map[string]any{"seconds": float64(50), "resolution": "480P"},
		},
		{
			name:      "kling-v2-6 sound normalizes to pro-sound",
			modelName: "kling-v2-6",
			rawBody:   map[string]any{"duration": 5, "mode": "sound"},
			wantFacts: map[string]any{"seconds": float64(5), "mode": "pro-sound"},
		},
		{
			name:      "kling-v3 pro with sound",
			modelName: "kling-v3",
			rawBody:   map[string]any{"duration": 5, "mode": "pro", "sound": true},
			wantFacts: map[string]any{"seconds": float64(5), "mode": "pro-sound"},
		},
		{
			name:      "suno-sounds unit call",
			modelName: "suno-sounds",
			rawBody:   map[string]any{"prompt": "rain"},
			wantFacts: map[string]any{"units": float64(1)},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Set("task_request_raw", tc.rawBody)
			info := &relaycommon.RelayInfo{
				OriginModelName: tc.modelName,
				TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			}
			facts, err := a.ExtractUsageFactsValidated(c, info)
			require.NoError(t, err)
			assert.Equal(t, tc.wantFacts, facts)
			assert.NotContains(t, facts, "tier")
		})
	}

	invalidCases := []struct {
		name      string
		modelName string
		payload   string
		wantSub   string
	}{
		{
			name:      "kling-v3 pro sound voice flags rejected",
			modelName: "kling-v3",
			payload:   `{"model":"kling-v3","prompt":"city","duration":5,"mode":"pro","sound":true,"voice":true}`,
			wantSub:   "pro-sound-voice",
		},
		{
			name:      "kling-v3 explicit pro-sound-voice rejected",
			modelName: "kling-v3",
			payload:   `{"model":"kling-v3","prompt":"city","duration":5,"mode":"pro-sound-voice"}`,
			wantSub:   "pro-sound-voice",
		},
		{
			name:      "kling-v2-6 4k rejected",
			modelName: "kling-v2-6",
			payload:   `{"model":"kling-v2-6","prompt":"city","duration":5,"4k":true}`,
			wantSub:   "4k",
		},
	}

	for _, tc := range invalidCases {
		for _, policy := range []string{kitdto.VideoTierBillingPolicyPreset, kitdto.VideoTierBillingPolicyNone} {
			t.Run(tc.name+"_"+policy, func(t *testing.T) {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(tc.payload))
				c.Request.Header.Set("Content-Type", "application/json")

				info := &relaycommon.RelayInfo{
					OriginModelName: tc.modelName,
					TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
					ChannelMeta: &relaycommon.ChannelMeta{
						ChannelOtherSettings: kitdto.ChannelOtherSettings{VideoTierBillingPolicy: policy},
					},
				}

				taskErr := a.ValidateRequestAndSetAction(c, info)
				require.NotNil(t, taskErr)
				assert.Equal(t, http.StatusBadRequest, taskErr.StatusCode)
				assert.Contains(t, taskErr.Message, tc.wantSub)

				var rawBody map[string]any
				require.NoError(t, common.Unmarshal([]byte(tc.payload), &rawBody))
				c.Set("task_request_raw", rawBody)
				_, err := a.ExtractUsageFactsValidated(c, info)
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantSub)
			})
		}
	}
}

func TestExtractUsageFactsValidated_AutoDurationAndCompletionSettlement(t *testing.T) {
	gin.SetMode(gin.TestMode)
	a := &TaskAdaptor{}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("task_request_raw", map[string]any{"duration": -1, "resolution": "720p"})
	info := &relaycommon.RelayInfo{
		OriginModelName: "seedance-2-5",
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
	}

	facts, err := a.ExtractUsageFactsValidated(c, info)
	require.NoError(t, err)
	assert.True(t, info.AutoDurationBilling)
	assert.Equal(t, map[string]any{
		"seconds":     float64(30),
		"resolution":  "720p",
		"input_media": "none",
	}, facts)

	snap := &billingexpr.BillingSnapshot{
		BillingMode:      "tiered_expr",
		ModelName:        "seedance-2-5",
		ExprString:       `u("resolution") == "720p" ? u("seconds") * 0.216 : u("seconds") * 0.096`,
		GroupRatio:       1,
		QuotaPerUnit:     500000,
		TaskUsageBilling: true,
		UsageFacts:       facts,
	}
	res, merged, err := service.EvaluateTaskCompletionUsage(snap, map[string]any{"seconds": float64(8)})
	require.NoError(t, err)
	assert.Equal(t, common.QuotaRound(8*0.216*500000), res.ActualQuotaAfterGroup)
	assert.Equal(t, map[string]any{
		"seconds":     float64(8),
		"resolution":  "720p",
		"input_media": "none",
	}, merged)
}

func TestBuildRequestBody_HappyWan(t *testing.T) {
	gin.SetMode(gin.TestMode)
	a := &TaskAdaptor{}
	assert.Contains(t, a.GetModelList(), "happywan")

	cases := []struct {
		name    string
		payload string
		check   func(t *testing.T, sent map[string]any)
	}{
		{
			name:    "pure-image video_multi_ref auto-injects generation_type and omni_reference_task_type",
			payload: `{"model":"happywan","operation":"video_multi_ref","prompt":"use 图1","image_urls":["https://cdn.example.com/a.png"],"size":"9:16","generate_audio":false,"output_format":"mp4"}`,
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "happywan", sent["model"])
				assert.Equal(t, "reference", sent["generation_type"])
				assert.Equal(t, "reference", sent["omni_reference_task_type"])
				assert.Equal(t, "9:16", sent["aspect_ratio"])
				assert.Equal(t, false, sent["audio"])
				assert.NotContains(t, sent, "operation")
				assert.NotContains(t, sent, "size")
				assert.NotContains(t, sent, "generate_audio")
				assert.NotContains(t, sent, "output_format")
			},
		},
		{
			name:    "pure-image image_with_roles video_multi_ref also injects generation_type",
			payload: `{"model":"happywan","operation":"video_multi_ref","prompt":"use role ref","image_with_roles":[{"url":"https://cdn.example.com/a.png","role":"reference"}]}`,
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "reference", sent["generation_type"])
				assert.Equal(t, "reference", sent["omni_reference_task_type"])
			},
		},
		{
			name:    "video_edit injects edit task type and defaults duration -1",
			payload: `{"model":"happywan","operation":"video_edit","prompt":"clay","video_urls":["https://cdn.example.com/in.mp4"]}`,
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "edit", sent["omni_reference_task_type"])
				assert.Equal(t, float64(-1), sent["duration"])
				assert.NotContains(t, sent, "operation")
			},
		},
		{
			name:    "video_extend injects extend task type",
			payload: `{"model":"happywan","operation":"video_extend","prompt":"continue","duration":6,"video_urls":["https://cdn.example.com/in.mp4"]}`,
			check: func(t *testing.T, sent map[string]any) {
				assert.Equal(t, "extend", sent["omni_reference_task_type"])
				assert.Equal(t, float64(6), sent["duration"])
				assert.NotContains(t, sent, "operation")
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(tc.payload))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{
				OriginModelName: "happywan",
				ChannelMeta:     &relaycommon.ChannelMeta{IsModelMapped: false},
				TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			}
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			reader, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			var sent map[string]any
			require.NoError(t, common.DecodeJson(reader, &sent))
			tc.check(t, sent)
		})
	}
}

func TestParseTaskResultAndSettle_HappyWan(t *testing.T) {
	a := &TaskAdaptor{}

	// 1. Non-video-input auto duration (reserved 45s) refunds to actual output duration (12s).
	nonVideoTask := &model.Task{
		TaskID: "hw_auto_45",
		Status: model.TaskStatusSuccess,
		Quota:  45 * 5000,
		Properties: model.Properties{
			OriginModelName: "happywan",
		},
		PrivateData: model.TaskPrivateData{
			BillingContext: &model.TaskBillingContext{
				OriginModelName:     "happywan",
				ModelPrice:          0.01,
				GroupRatio:          1,
				OtherRatios:         map[string]float64{"seconds": 45},
				PerCallBilling:      true,
				AutoDurationBilling: true,
			},
		},
	}
	info, err := a.ParseTaskResult(nonVideoTask, nil, []byte(`{
		"code":200,
		"data":{"id":"hw_1","status":"completed","result":{"videos":[{"url":"https://cdn.example/out.mp4","duration":12}]}}
	}`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": float64(12)}, info.UsageFacts)
	assert.Equal(t, 12*5000, a.AdjustBillingOnComplete(nonVideoTask, info))

	// 2. Video-input task (reserved 50s > 45s) settles on input+output duration or billed_duration,
	//    and refuses to refund when poll response only returns output-only videos[0].duration.
	videoInputTask := &model.Task{
		TaskID: "hw_video_50",
		Status: model.TaskStatusSuccess,
		Quota:  50 * 5000,
		Properties: model.Properties{
			OriginModelName: "happywan",
		},
		PrivateData: model.TaskPrivateData{
			BillingContext: &model.TaskBillingContext{
				OriginModelName:     "happywan",
				ModelPrice:          0.01,
				GroupRatio:          1,
				OtherRatios:         map[string]float64{"seconds": 50},
				PerCallBilling:      true,
				AutoDurationBilling: true,
			},
		},
	}

	outputOnly, err := a.ParseTaskResult(videoInputTask, nil, []byte(`{
		"code":200,
		"data":{"id":"hw_2","status":"completed","result":{"videos":[{"url":"https://cdn.example/out.mp4","duration":5}]}}
	}`))
	require.NoError(t, err)
	assert.Nil(t, outputOnly.UsageFacts, "output-only duration must not trigger refund on video-input happywan tasks")
	assert.Equal(t, 0, a.AdjustBillingOnComplete(videoInputTask, outputOnly))

	zeroInputPayload, err := a.ParseTaskResult(videoInputTask, nil, []byte(`{
		"code":200,
		"data":{
			"id":"hw_zero_in","status":"completed",
			"usage":{"input_video_duration":0,"output_video_duration":5},
			"result":{"videos":[{"url":"https://cdn.example/out.mp4","duration":5}]}
		}
	}`))
	require.NoError(t, err)
	assert.Nil(t, zeroInputPayload.UsageFacts, "zero input_video_duration on video-input happywan task must fail closed")
	assert.Equal(t, 0, a.AdjustBillingOnComplete(videoInputTask, zeroInputPayload))

	sumPayload, err := a.ParseTaskResult(videoInputTask, nil, []byte(`{
		"code":200,
		"data":{
			"id":"hw_3","status":"completed",
			"usage":{"input_video_duration":8,"output_video_duration":5},
			"result":{"videos":[{"url":"https://cdn.example/out.mp4","duration":5}]}
		}
	}`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": float64(13)}, sumPayload.UsageFacts)
	assert.Equal(t, 13*5000, a.AdjustBillingOnComplete(videoInputTask, sumPayload))

	billedPayload, err := a.ParseTaskResult(videoInputTask, nil, []byte(`{
		"code":200,
		"data":{
			"id":"hw_4","status":"completed",
			"usage":{"billed_duration":18},
			"result":{"videos":[{"url":"https://cdn.example/out.mp4","duration":5}]}
		}
	}`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": float64(18)}, billedPayload.UsageFacts)
	assert.Equal(t, 18*5000, a.AdjustBillingOnComplete(videoInputTask, billedPayload))
}

func TestSeedance26AndFlashEvoLinkAndWireModelRewrite(t *testing.T) {
	t.Run("APIMart unmapped uses hyphenated wire model", func(t *testing.T) {
		for _, modelID := range []string{"seedance-2-6", "seedance-2-6-flash"} {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			payload := fmt.Sprintf(`{"model":"%s","operation":"text_to_video","prompt":"fox","duration":5,"resolution":"720p","size":"16:9"}`, modelID)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(payload))
			c.Request.Header.Set("Content-Type", "application/json")
			info := &relaycommon.RelayInfo{
				OriginModelName: modelID,
				ChannelMeta:     &relaycommon.ChannelMeta{IsModelMapped: false},
				TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
			}
			a := &TaskAdaptor{}
			require.Nil(t, a.ValidateRequestAndSetAction(c, info))
			reader, err := a.BuildRequestBody(c, info)
			require.NoError(t, err)
			var sent map[string]any
			require.NoError(t, common.DecodeJson(reader, &sent))
			assert.Equal(t, modelID, sent["model"])
		}
	})

	for _, fam := range []struct {
		originModel string
		upstream    string
		prefix      string
	}{
		{"seedance-2-6", "seedance-2.6-text-to-video", "seedance-2.6"},
		{"seedance-2-6-flash", "seedance-2.6-flash-text-to-video", "seedance-2.6-flash"},
	} {
		t.Run("EvoLink 5 modes for "+fam.prefix, func(t *testing.T) {
			cases := []struct {
				payload   string
				wantModel string
			}{
				{fmt.Sprintf(`{"model":"%s","operation":"text_to_video","prompt":"ocean","duration":5,"resolution":"720p","aspect_ratio":"16:9","watermark":false}`, fam.originModel), fam.prefix + "-text-to-video"},
				{fmt.Sprintf(`{"model":"%s","operation":"first_last_frame","prompt":"morph","resolution":"1080p","aspect_ratio":"adaptive","image_with_roles":[{"url":"https://cdn.example.com/f.png","role":"first_frame"},{"url":"https://cdn.example.com/l.png","role":"last_frame"}]}`, fam.originModel), fam.prefix + "-image-to-video"},
				{fmt.Sprintf(`{"model":"%s","operation":"video_multi_ref","prompt":"ref","resolution":"720p","omni_reference_task_type":"reference","image_urls":["https://cdn.example.com/r.png"]}`, fam.originModel), fam.prefix + "-reference-to-video"},
				{fmt.Sprintf(`{"model":"%s","operation":"video_edit","prompt":"replace","duration":-1,"resolution":"720p","size":"adaptive","omni_reference_task_type":"edit","video_urls":["https://cdn.example.com/src.mp4"]}`, fam.originModel), fam.prefix + "-video-edit"},
				{fmt.Sprintf(`{"model":"%s","operation":"video_extend","prompt":"continue","duration":6,"resolution":"720p","size":"adaptive","omni_reference_task_type":"extend","video_urls":["https://cdn.example.com/src.mp4"]}`, fam.originModel), fam.prefix + "-video-extend"},
			}
			for _, tc := range cases {
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(tc.payload))
				c.Request.Header.Set("Content-Type", "application/json")
				info := &relaycommon.RelayInfo{
					OriginModelName: fam.originModel,
					ChannelMeta:     &relaycommon.ChannelMeta{IsModelMapped: true, UpstreamModelName: fam.upstream},
					TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
				}
				a := &TaskAdaptor{}
				require.Nil(t, a.ValidateRequestAndSetAction(c, info))
				reader, err := a.BuildRequestBody(c, info)
				require.NoError(t, err)
				var sent map[string]any
				require.NoError(t, common.DecodeJson(reader, &sent))
				assert.Equal(t, tc.wantModel, sent["model"])
				assert.NotContains(t, sent, "omni_reference_task_type")
				assert.NotContains(t, sent, "watermark")
			}
		})
	}
}

func TestKling45APIMartAndEvoLinkRequestNormalization(t *testing.T) {
	t.Run("APIMart unmapped uses kling-v4.5-preview and strips adaptive/audio", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		payload := `{"model":"kling-4-5","operation":"text_to_video","prompt":"lake","duration":3,"resolution":"480p","aspect_ratio":"adaptive","generate_audio":true}`
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			OriginModelName: "kling-4-5",
			ChannelMeta:     &relaycommon.ChannelMeta{IsModelMapped: false},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		a := &TaskAdaptor{}
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		reader, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.DecodeJson(reader, &sent))
		assert.Equal(t, "kling-v4.5-preview", sent["model"])
		assert.NotContains(t, sent, "aspect_ratio")
		assert.NotContains(t, sent, "generate_audio")
		assert.NotContains(t, sent, "audio")
	})

	t.Run("APIMart frame mode strips aspect_ratio", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		payload := `{"model":"kling-4-5","prompt":"morph","duration":3,"resolution":"1080p","aspect_ratio":"adaptive","image_with_roles":[{"url":"https://cdn.example.com/f.png","role":"first_frame"},{"url":"https://cdn.example.com/l.png","role":"last_frame"}]}`
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			OriginModelName: "kling-4-5",
			ChannelMeta:     &relaycommon.ChannelMeta{IsModelMapped: true, UpstreamModelName: "kling-v4.5-preview"},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		a := &TaskAdaptor{}
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		reader, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.DecodeJson(reader, &sent))
		assert.Equal(t, "kling-v4.5-preview", sent["model"])
		assert.NotContains(t, sent, "aspect_ratio")
	})

	t.Run("EvoLink rewrites FLF to image-to-video with image_start/image_end/quality", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		payload := `{"model":"kling-4-5","prompt":"morph","duration":5,"resolution":"480p","aspect_ratio":"adaptive","nsfw_check":false,"image_with_roles":[{"url":"https://cdn.example.com/f.png","role":"first_frame"},{"url":"https://cdn.example.com/l.png","role":"last_frame"}]}`
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			OriginModelName: "kling-4-5",
			ChannelMeta:     &relaycommon.ChannelMeta{IsModelMapped: true, UpstreamModelName: "kling-v4.5-preview-text-to-video"},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		a := &TaskAdaptor{}
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		reader, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.DecodeJson(reader, &sent))
		assert.Equal(t, "kling-v4.5-preview-image-to-video", sent["model"])
		assert.Equal(t, "https://cdn.example.com/f.png", sent["image_start"])
		assert.Equal(t, "https://cdn.example.com/l.png", sent["image_end"])
		assert.Equal(t, "480p", sent["quality"])
		assert.NotContains(t, sent, "resolution")
		assert.NotContains(t, sent, "image_with_roles")
		assert.NotContains(t, sent, "nsfw_check")
		assert.NotContains(t, sent, "aspect_ratio")
	})
}

func TestMuse20APIMartRequestNormalization(t *testing.T) {
	t.Run("t2v maps adaptive to auto and preserves generate_audio false", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		payload := `{"model":"muse-video-2-0","prompt":"lake","duration":4,"resolution":"720p","aspect_ratio":"adaptive","audio":false}`
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			OriginModelName: "muse-video-2-0",
			ChannelMeta:     &relaycommon.ChannelMeta{IsModelMapped: false},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		a := &TaskAdaptor{}
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		reader, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.DecodeJson(reader, &sent))
		assert.Equal(t, "muse-video-2-ext", sent["model"])
		assert.Equal(t, "auto", sent["aspect_ratio"])
		assert.Equal(t, false, sent["generate_audio"])
		assert.NotContains(t, sent, "audio")
	})

	t.Run("first_last_frame strips aspect_ratio", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		payload := `{"model":"muse-video-2-0","prompt":"morph","duration":4,"resolution":"720p","aspect_ratio":"adaptive","generate_audio":false,"image_with_roles":[{"url":"https://cdn.example.com/f.png","role":"first_frame"},{"url":"https://cdn.example.com/l.png","role":"last_frame"}]}`
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(payload))
		c.Request.Header.Set("Content-Type", "application/json")
		info := &relaycommon.RelayInfo{
			OriginModelName: "muse-video-2-0",
			ChannelMeta:     &relaycommon.ChannelMeta{IsModelMapped: true, UpstreamModelName: "muse-video-2-ext"},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		}
		a := &TaskAdaptor{}
		require.Nil(t, a.ValidateRequestAndSetAction(c, info))
		reader, err := a.BuildRequestBody(c, info)
		require.NoError(t, err)
		var sent map[string]any
		require.NoError(t, common.DecodeJson(reader, &sent))
		assert.Equal(t, "muse-video-2-ext", sent["model"])
		assert.Equal(t, false, sent["generate_audio"])
		assert.NotContains(t, sent, "aspect_ratio")
	})
}

func TestOmniHuman20AdaptorFlowAndSettlement(t *testing.T) {
	gin.SetMode(gin.TestMode)
	origProbe := probeOmniHumanAudioDuration
	t.Cleanup(func() { probeOmniHumanAudioDuration = origProbe })

	probeCalls := 0
	probeOmniHumanAudioDuration = func(_ context.Context, rawURL string) (float64, error) {
		probeCalls++
		assert.Equal(t, "https://cdn.example.com/speech.mp3", rawURL)
		return 4.656, nil
	}

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	payload := `{"model":"omnihuman-2-0","operation":"digital_human","images":["https://cdn.example.com/portrait.webp"],"audios":["https://cdn.example.com/speech.mp3"],"prompt":"  natural gestures  ","callback_url":"https://example.com/cb"}`
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	info := &relaycommon.RelayInfo{
		OriginModelName: "omnihuman-2-0",
		ChannelMeta: &relaycommon.ChannelMeta{
			IsModelMapped:     true,
			UpstreamModelName: "omnihuman-2.0",
		},
		TaskRelayInfo: &relaycommon.TaskRelayInfo{},
	}

	a := &TaskAdaptor{}
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	assert.True(t, info.AutoDurationBilling)
	assert.Equal(t, 1, probeCalls)

	facts, err := a.ExtractUsageFactsValidated(c, info)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": float64(6)}, facts)
	assert.Equal(t, 1, probeCalls, "audio must only be probed once per request")
	assert.True(t, info.AutoDurationBilling)

	reader, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	var sent map[string]any
	require.NoError(t, common.DecodeJson(reader, &sent))
	assert.Equal(t, map[string]any{
		"model":        "omnihuman-2.0",
		"image_urls":   []any{"https://cdn.example.com/portrait.webp"},
		"audio_url":    "https://cdn.example.com/speech.mp3",
		"prompt":       "natural gestures",
		"callback_url": "https://example.com/cb",
	}, sent)

	expr := `tier("base", u("seconds") * 0.11)`
	snap := &billingexpr.BillingSnapshot{
		BillingMode:      "tiered_expr",
		ModelName:        "omnihuman-2-0",
		ExprString:       expr,
		ExprHash:         billingexpr.ExprHashString(expr),
		GroupRatio:       1,
		QuotaPerUnit:     500000,
		TaskUsageBilling: true,
		UsageFacts:       facts,
	}
	pre, err := billingexpr.ComputeTieredQuotaWithRequest(snap, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
	require.NoError(t, err)
	assert.Equal(t, 330000, pre.ActualQuotaAfterGroup)

	task := &model.Task{
		TaskID: "oh20_1",
		Status: model.TaskStatusSuccess,
		Quota:  pre.ActualQuotaAfterGroup,
		Properties: model.Properties{
			OriginModelName:   "omnihuman-2-0",
			UpstreamModelName: "omnihuman-2.0",
		},
		PrivateData: model.TaskPrivateData{
			BillingContext: &model.TaskBillingContext{
				OriginModelName:     "omnihuman-2-0",
				GroupRatio:          1,
				AutoDurationBilling: true,
				TieredSnapshot:      snap,
			},
		},
	}
	parsed, err := a.ParseTaskResult(task, nil, []byte(`{
		"id":"oh20_1","status":"completed","duration":143,
		"results":["https://cdn.example.com/out.mp4"],
		"usage":{"credits_used":25.5}
	}`))
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"seconds": 5.1}, parsed.UsageFacts)

	settled, _, err := service.EvaluateTaskCompletionUsage(snap, parsed.UsageFacts)
	require.NoError(t, err)
	assert.Equal(t, 280500, settled.ActualQuotaAfterGroup)

	t.Run("explicit video_duration takes precedence and rounds up to 0.1s", func(t *testing.T) {
		sec, ok := extractOmniHumanActualSeconds(map[string]any{"video_duration": 5.024}, nil, nil, map[string]any{"credits_used": 99}, nil)
		assert.True(t, ok)
		assert.Equal(t, 5.1, sec)
	})

	t.Run("envelope video_duration supported while bare duration ignored", func(t *testing.T) {
		sec, ok := extractOmniHumanActualSeconds(nil, nil, map[string]any{"video_duration": 4.82}, nil, nil)
		assert.True(t, ok)
		assert.Equal(t, 4.9, sec)
	})

	t.Run("oversized or missing credits returns false", func(t *testing.T) {
		_, ok := extractOmniHumanActualSeconds(nil, nil, nil, map[string]any{"credits_used": 1600}, nil)
		assert.False(t, ok)
		_, ok = extractOmniHumanActualSeconds(nil, nil, nil, nil, nil)
		assert.False(t, ok)
	})

	t.Run("aliased origin mapped to omnihuman-2.0 still probes and reserves", func(t *testing.T) {
		aliasCalls := 0
		probeOmniHumanAudioDuration = func(_ context.Context, rawURL string) (float64, error) {
			aliasCalls++
			return 4.656, nil
		}
		cAlias, _ := gin.CreateTestContext(httptest.NewRecorder())
		cAlias.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(`{"model":"custom-avatar-alias","image_urls":["https://cdn.example.com/portrait.webp"],"audio_url":"https://cdn.example.com/speech.mp3"}`))
		cAlias.Request.Header.Set("Content-Type", "application/json")
		aliasInfo := &relaycommon.RelayInfo{
			OriginModelName: "custom-avatar-alias",
			ChannelMeta: &relaycommon.ChannelMeta{
				IsModelMapped:     true,
				UpstreamModelName: "omnihuman-2.0",
			},
			TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		}
		require.Nil(t, a.ValidateRequestAndSetAction(cAlias, aliasInfo))
		assert.Equal(t, 1, aliasCalls)
		assert.True(t, aliasInfo.AutoDurationBilling)
		aliasRatios, err := a.EstimateBillingValidated(cAlias, aliasInfo)
		require.NoError(t, err)
		assert.Equal(t, map[string]float64{"seconds": float64(6)}, aliasRatios)
		aliasFacts, err := a.ExtractUsageFactsValidated(cAlias, aliasInfo)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"seconds": float64(6)}, aliasFacts)
		assert.Equal(t, 1, aliasCalls)
		aliasReader, err := a.BuildRequestBody(cAlias, aliasInfo)
		require.NoError(t, err)
		var aliasSent map[string]any
		require.NoError(t, common.DecodeJson(aliasReader, &aliasSent))
		assert.Equal(t, map[string]any{
			"model":      "omnihuman-2.0",
			"image_urls": []any{"https://cdn.example.com/portrait.webp"},
			"audio_url":  "https://cdn.example.com/speech.mp3",
		}, aliasSent)
	})

	t.Run("transient probe busy maps to HTTP 503 with NoRetry", func(t *testing.T) {
		probeOmniHumanAudioDuration = func(_ context.Context, _ string) (float64, error) {
			return 0, service.ErrInfluencerVideoBusy
		}
		cBusy, _ := gin.CreateTestContext(httptest.NewRecorder())
		cBusy.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(`{"model":"omnihuman-2-0","image_urls":["https://cdn.example.com/portrait.webp"],"audio_url":"https://cdn.example.com/speech.mp3"}`))
		cBusy.Request.Header.Set("Content-Type", "application/json")
		taskErr := a.ValidateRequestAndSetAction(cBusy, &relaycommon.RelayInfo{
			OriginModelName: "omnihuman-2-0",
			ChannelMeta:     &relaycommon.ChannelMeta{},
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
		})
		require.NotNil(t, taskErr)
		assert.Equal(t, http.StatusServiceUnavailable, taskErr.StatusCode)
		assert.Equal(t, "service_unavailable", taskErr.Code)
		assert.True(t, taskErr.NoRetry)
	})
}

func TestSeedance26FlashCompletionSettlementAndExpr(t *testing.T) {
	const prodExpr = `u("input_media") == "with_input" ? (u("stage") == "settled" ? tier("video_ref_settled", u("credits") * 1.5) : (u("resolution") == "1080p" ? tier("1080p_ref_hold", 7.5 + u("seconds") * 0.4) : u("resolution") == "720p" ? tier("720p_ref_hold", 3.75 + u("seconds") * 0.2) : tier("480p_ref_hold", 2.0 + u("seconds") * 0.1))) : (u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.4) : u("resolution") == "720p" ? tier("720p", u("seconds") * 0.2) : tier("480p", u("seconds") * 0.1))`
	makeSnap := func(groupRatio float64, facts map[string]any) *billingexpr.BillingSnapshot {
		return &billingexpr.BillingSnapshot{
			BillingMode:      "tiered_expr",
			ModelName:        "seedance-2-6-flash",
			ExprString:       prodExpr,
			ExprHash:         billingexpr.ExprHashString(prodExpr),
			GroupRatio:       groupRatio,
			QuotaPerUnit:     500000,
			TaskUsageBilling: true,
			UsageFacts:       facts,
		}
	}
	a := &TaskAdaptor{}

	t.Run("sora facts with absent input_media/stage/credits evaluate flat economy tier", func(t *testing.T) {
		snap := makeSnap(0.36, map[string]any{"seconds": float64(4), "resolution": "480p"})
		pre, err := billingexpr.ComputeTieredQuotaWithRequest(snap, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: snap.UsageFacts})
		require.NoError(t, err)
		assert.Equal(t, "480p", pre.MatchedTier)
		assert.Equal(t, 72000, pre.ActualQuotaAfterGroup)
	})

	t.Run("EvoLink video_extend settles from usage.cost.usd", func(t *testing.T) {
		facts := map[string]any{"seconds": float64(4), "resolution": "480p", "input_media": "with_input", "stage": "estimate", "credits": float64(0)}
		snap := makeSnap(1, facts)
		pre, err := billingexpr.ComputeTieredQuotaWithRequest(snap, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: facts})
		require.NoError(t, err)
		assert.Equal(t, "480p_ref_hold", pre.MatchedTier)
		assert.Equal(t, 1200000, pre.ActualQuotaAfterGroup)

		task := &model.Task{
			TaskID:     "evo_ext_1",
			Status:     model.TaskStatusSuccess,
			Quota:      pre.ActualQuotaAfterGroup,
			Properties: model.Properties{OriginModelName: "seedance-2-6-flash", UpstreamModelName: "seedance-2.6-flash-video-extend"},
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{OriginModelName: "seedance-2-6-flash", GroupRatio: 1, AutoDurationBilling: true, TieredSnapshot: snap},
			},
		}
		parsed, err := a.ParseTaskResult(task, nil, []byte(`{"id":"evo_ext_1","status":"completed","duration":112,"results":["https://cdn.example.com/out.mp4"],"usage":{"cost":{"credits":20.6019,"usd":0.303}}}`))
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"stage": "settled", "credits": 0.303}, parsed.UsageFacts)

		settled, _, err := service.EvaluateTaskCompletionUsage(snap, parsed.UsageFacts)
		require.NoError(t, err)
		assert.Equal(t, "video_ref_settled", settled.MatchedTier)
		assert.Equal(t, 227250, settled.ActualQuotaAfterGroup)
	})

	t.Run("EvoLink auto duration settles from video_duration", func(t *testing.T) {
		facts := map[string]any{"seconds": float64(30), "resolution": "480p", "input_media": "none", "stage": "estimate", "credits": float64(0)}
		snap := makeSnap(1, facts)
		task := &model.Task{
			TaskID:     "evo_auto_1",
			Status:     model.TaskStatusSuccess,
			Properties: model.Properties{OriginModelName: "seedance-2-6-flash", UpstreamModelName: "seedance-2.6-flash-text-to-video"},
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{OriginModelName: "seedance-2-6-flash", GroupRatio: 1, AutoDurationBilling: true, TieredSnapshot: snap},
			},
		}
		parsed, err := a.ParseTaskResult(task, nil, []byte(`{"id":"evo_auto_1","status":"completed","duration":87,"video_duration":10.041666666666666,"results":["https://cdn.example.com/out.mp4"],"usage":{"cost":{"usd":0.553}}}`))
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"seconds": 10.041666666666666}, parsed.UsageFacts)
	})

	t.Run("APIMart video_extend settles from data.cost", func(t *testing.T) {
		facts := map[string]any{"seconds": float64(4), "resolution": "480p", "input_media": "with_input", "stage": "estimate", "credits": float64(0)}
		snap := makeSnap(1, facts)
		task := &model.Task{
			TaskID:     "api_ext_1",
			Status:     model.TaskStatusSuccess,
			Properties: model.Properties{OriginModelName: "seedance-2-6-flash", UpstreamModelName: "seedance-2-6-flash"},
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{OriginModelName: "seedance-2-6-flash", GroupRatio: 1, AutoDurationBilling: true, TieredSnapshot: snap},
			},
		}
		parsed, err := a.ParseTaskResult(task, nil, []byte(`{"code":200,"data":{"id":"api_ext_1","status":"completed","cost":0.196762,"credits_cost":1.96762,"result":{"videos":[{"url":["https://cdn.example.com/out.mp4"]}]},"usage":{"completion_tokens":76860}}}`))
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"stage": "settled", "credits": 0.196762}, parsed.UsageFacts)

		settled, _, err := service.EvaluateTaskCompletionUsage(snap, parsed.UsageFacts)
		require.NoError(t, err)
		assert.Equal(t, 147572, settled.ActualQuotaAfterGroup)
	})

	t.Run("APIMart auto duration derives seconds from data.cost while explicit duration keeps reserved", func(t *testing.T) {
		facts := map[string]any{"seconds": float64(30), "resolution": "480p", "input_media": "none", "stage": "estimate", "credits": float64(0)}
		snap := makeSnap(1, facts)
		autoTask := &model.Task{
			TaskID:     "api_auto_1",
			Status:     model.TaskStatusSuccess,
			Properties: model.Properties{OriginModelName: "seedance-2-6-flash", UpstreamModelName: "seedance-2-6-flash"},
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{OriginModelName: "seedance-2-6-flash", GroupRatio: 1, AutoDurationBilling: true, TieredSnapshot: snap},
			},
		}
		parsed, err := a.ParseTaskResult(autoTask, nil, []byte(`{"code":200,"data":{"id":"api_auto_1","status":"completed","cost":0.401336,"result":{"videos":[{"url":["https://cdn.example.com/out.mp4"]}]},"usage":{"completion_tokens":96475}}}`))
		require.NoError(t, err)
		assert.Equal(t, map[string]any{"seconds": 10.0}, parsed.UsageFacts)

		explicitTask := &model.Task{
			TaskID:     "api_exp_1",
			Status:     model.TaskStatusSuccess,
			Properties: model.Properties{OriginModelName: "seedance-2-6-flash", UpstreamModelName: "seedance-2-6-flash"},
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{OriginModelName: "seedance-2-6-flash", GroupRatio: 1, AutoDurationBilling: false, TieredSnapshot: snap},
			},
		}
		parsedExp, err := a.ParseTaskResult(explicitTask, nil, []byte(`{"code":200,"data":{"id":"api_exp_1","status":"completed","cost":0.161532,"result":{"videos":[{"url":["https://cdn.example.com/out.mp4"]}]}}}`))
		require.NoError(t, err)
		assert.Nil(t, parsedExp.UsageFacts)
	})

	t.Run("missing or invalid cost fails closed to pre-charge hold", func(t *testing.T) {
		facts := map[string]any{"seconds": float64(4), "resolution": "480p", "input_media": "with_input", "stage": "estimate", "credits": float64(0)}
		snap := makeSnap(1, facts)
		task := &model.Task{
			TaskID:     "api_bad_1",
			Status:     model.TaskStatusSuccess,
			Properties: model.Properties{OriginModelName: "seedance-2-6-flash", UpstreamModelName: "seedance-2-6-flash"},
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{OriginModelName: "seedance-2-6-flash", GroupRatio: 1, AutoDurationBilling: true, TieredSnapshot: snap},
			},
		}
		for _, body := range []string{
			`{"code":200,"data":{"id":"api_bad_1","status":"completed","result":{"videos":[{"url":["https://cdn.example.com/out.mp4"]}]}}}`,
			`{"code":200,"data":{"id":"api_bad_1","status":"completed","cost":-1,"result":{"videos":[{"url":["https://cdn.example.com/out.mp4"]}]}}}`,
			`{"code":200,"data":{"id":"api_bad_1","status":"completed","cost":"bad","result":{"videos":[{"url":["https://cdn.example.com/out.mp4"]}]}}}`,
		} {
			parsed, err := a.ParseTaskResult(task, nil, []byte(body))
			require.NoError(t, err)
			assert.Nil(t, parsed.UsageFacts)
		}

		noInAuto := &model.Task{
			TaskID:     "api_bad_2",
			Status:     model.TaskStatusSuccess,
			Properties: model.Properties{OriginModelName: "seedance-2-6-flash", UpstreamModelName: "seedance-2-6-flash"},
			PrivateData: model.TaskPrivateData{
				BillingContext: &model.TaskBillingContext{
					OriginModelName:     "seedance-2-6-flash",
					GroupRatio:          1,
					AutoDurationBilling: true,
					TieredSnapshot:      makeSnap(1, map[string]any{"seconds": float64(30), "resolution": "480p", "input_media": "none"}),
				},
			},
		}
		parsedTooBig, err := a.ParseTaskResult(noInAuto, nil, []byte(`{"code":200,"data":{"id":"api_bad_2","status":"completed","cost":99,"result":{"videos":[{"url":["https://cdn.example.com/out.mp4"]}]}}}`))
		require.NoError(t, err)
		assert.Nil(t, parsedTooBig.UsageFacts)
	})
}
