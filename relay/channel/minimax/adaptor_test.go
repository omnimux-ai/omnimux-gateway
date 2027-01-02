package minimax

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetRequestURLForImageGeneration(t *testing.T) {
	t.Parallel()

	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeImagesGenerations,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl: "https://api.minimax.chat",
		},
	}

	got, err := GetRequestURL(info)
	if err != nil {
		t.Fatalf("GetRequestURL returned error: %v", err)
	}

	want := "https://api.minimax.chat/v1/image_generation"
	if got != want {
		t.Fatalf("GetRequestURL() = %q, want %q", got, want)
	}
}

func TestConvertImageRequest(t *testing.T) {
	t.Parallel()

	adaptor := &Adaptor{}
	info := &relaycommon.RelayInfo{
		RelayMode:       relayconstant.RelayModeImagesGenerations,
		OriginModelName: "image-01",
	}
	request := dto.ImageRequest{
		Model:          "image-01",
		Prompt:         "a red fox in snowfall",
		Size:           "1536x1024",
		ResponseFormat: "url",
		N:              uintPtr(2),
	}

	got, err := adaptor.ConvertImageRequest(gin.CreateTestContextOnly(httptest.NewRecorder(), gin.New()), info, request)
	if err != nil {
		t.Fatalf("ConvertImageRequest returned error: %v", err)
	}

	body, err := common.Marshal(got)
	if err != nil {
		t.Fatalf("common.Marshal returned error: %v", err)
	}

	var payload map[string]any
	if err := common.Unmarshal(body, &payload); err != nil {
		t.Fatalf("common.Unmarshal returned error: %v", err)
	}

	if payload["model"] != "image-01" {
		t.Fatalf("model = %#v, want %q", payload["model"], "image-01")
	}
	if payload["prompt"] != request.Prompt {
		t.Fatalf("prompt = %#v, want %q", payload["prompt"], request.Prompt)
	}
	if payload["n"] != float64(2) {
		t.Fatalf("n = %#v, want 2", payload["n"])
	}
	if payload["aspect_ratio"] != "3:2" {
		t.Fatalf("aspect_ratio = %#v, want %q", payload["aspect_ratio"], "3:2")
	}
	if payload["response_format"] != "url" {
		t.Fatalf("response_format = %#v, want %q", payload["response_format"], "url")
	}
}

func TestDoResponseForImageGeneration(t *testing.T) {
	t.Parallel()

	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeImagesGenerations,
		StartTime: time.Unix(1700000000, 0),
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       httptest.NewRecorder().Result().Body,
	}
	resp.Body = ioNopCloser(`{"data":{"image_urls":["https://example.com/minimax.png"]}}`)

	adaptor := &Adaptor{}
	usage, err := adaptor.DoResponse(c, resp, info)
	if err != nil {
		t.Fatalf("DoResponse returned error: %v", err)
	}
	if usage == nil {
		t.Fatalf("DoResponse returned nil usage")
	}

	body := recorder.Body.String()
	if !strings.Contains(body, `"url":"https://example.com/minimax.png"`) {
		t.Fatalf("response body = %s, want OpenAI image response with image URL", body)
	}
	if strings.Contains(body, `"image_urls"`) {
		t.Fatalf("response body = %s, should not expose raw MiniMax image_urls payload", body)
	}
}

type nopReadCloser struct {
	*strings.Reader
}

func (n nopReadCloser) Close() error {
	return nil
}

func ioNopCloser(body string) nopReadCloser {
	return nopReadCloser{Reader: strings.NewReader(body)}
}

func uintPtr(v uint) *uint {
	return &v
}

func TestGetRequestURLForSpeechAndASR(t *testing.T) {
	t.Parallel()
	ttsURL, err := GetRequestURL(&relaycommon.RelayInfo{
		RelayMode:   relayconstant.RelayModeAudioSpeech,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://api.minimax.cn/"},
	})
	require.NoError(t, err)
	assert.Equal(t, "https://api.minimax.cn/v1/t2a_v2", ttsURL)

	asrURL, err := GetRequestURL(&relaycommon.RelayInfo{
		RelayMode:   relayconstant.RelayModeAudioTranscription,
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://api.minimax.cn/"},
	})
	require.NoError(t, err)
	assert.Equal(t, "https://api.minimax.cn/v1/speech_to_text", asrURL)
}

func TestMiniMaxSyncTTSUpgrade(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("maps minimax-speech-2.8-hd and separates output_format from audio_setting.format", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
		info := &relaycommon.RelayInfo{
			RelayMode:       relayconstant.RelayModeAudioSpeech,
			OriginModelName: "minimax-speech-2.8-hd",
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://api.minimax.cn"},
		}
		speed := 1.2
		req := dto.AudioRequest{
			Model:          "minimax-speech-2.8-hd",
			Input:          "你好AB",
			Voice:          "alloy",
			ResponseFormat: "opus",
			Speed:          &speed,
			Metadata:       json.RawMessage(`{"text_normalization_mode":"quality","subtitle_type":"word","timbre_weights":[{"voice_id":"male-qn-qingse","weight":100}]}`),
		}
		adaptor := &Adaptor{}
		reader, err := adaptor.ConvertAudioRequest(c, info, req)
		require.NoError(t, err)
		body, err := io.ReadAll(reader)
		require.NoError(t, err)

		var payload map[string]any
		require.NoError(t, common.Unmarshal(body, &payload))
		assert.Equal(t, "speech-2.8-hd", payload["model"])
		assert.Equal(t, "hex", payload["output_format"])
		assert.Equal(t, "quality", payload["text_normalization_mode"])
		assert.Equal(t, "word", payload["subtitle_type"])
		audioSetting := payload["audio_setting"].(map[string]any)
		assert.Equal(t, "opus", audioSetting["format"])
		voiceSetting := payload["voice_setting"].(map[string]any)
		assert.Equal(t, "male-qn-qingse", voiceSetting["voice_id"])
		assert.Equal(t, 1.2, voiceSetting["speed"])
	})

	t.Run("decodes hex audio with matching content type and settles usage_characters", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		info := &relaycommon.RelayInfo{
			RelayMode: relayconstant.RelayModeAudioSpeech,
			StartTime: time.Now(),
		}
		rawAudio := []byte("OGG_TEST_BYTES")
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body: ioNopCloser(`{
				"data": {"audio": "` + hex.EncodeToString(rawAudio) + `", "status": 2},
				"extra_info": {"usage_characters": 42, "audio_format": "opus"},
				"base_resp": {"status_code": 0, "status_msg": "success"}
			}`),
		}
		adaptor := &Adaptor{ttsFormat: "opus", ttsBillableChars: 6}
		usageAny, apiErr := adaptor.DoResponse(c, resp, info)
		require.Nil(t, apiErr)
		usage := usageAny.(*dto.Usage)
		assert.Equal(t, 42, usage.PromptTokens)
		assert.Equal(t, 42, usage.TotalTokens)
		assert.Equal(t, "audio/ogg", rec.Header().Get("Content-Type"))
		assert.Equal(t, rawAudio, rec.Body.Bytes())
	})

	t.Run("streams SSE chunks and settles final usage_characters", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
		info := &relaycommon.RelayInfo{
			RelayMode: relayconstant.RelayModeAudioSpeech,
			IsStream:  true,
		}
		streamPayload := "data: {\"data\":{\"audio\":\"aa\",\"status\":1},\"base_resp\":{\"status_code\":0}}\n\n" +
			"data: {\"data\":{\"audio\":\"bb\",\"status\":2},\"extra_info\":{\"usage_characters\":88},\"base_resp\":{\"status_code\":0}}\n\n"
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       ioNopCloser(streamPayload),
		}
		adaptor := &Adaptor{ttsFormat: "mp3", ttsBillableChars: 10}
		usageAny, apiErr := adaptor.DoResponse(c, resp, info)
		require.Nil(t, apiErr)
		usage := usageAny.(*dto.Usage)
		assert.Equal(t, 88, usage.PromptTokens)
		assert.Equal(t, 88, usage.TotalTokens)
		assert.Contains(t, rec.Body.String(), `"usage_characters":88`)
	})

	t.Run("explicit stream=false overrides metadata.stream=true", func(t *testing.T) {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/speech", nil)
		info := &relaycommon.RelayInfo{
			RelayMode:       relayconstant.RelayModeAudioSpeech,
			OriginModelName: "minimax-speech-2.8-hd",
			ChannelMeta:     &relaycommon.ChannelMeta{ChannelBaseUrl: "https://api.minimax.cn"},
		}
		streamFalse := false
		req := dto.AudioRequest{
			Model:    "minimax-speech-2.8-hd",
			Input:    "hello",
			Stream:   &streamFalse,
			Metadata: json.RawMessage(`{"stream":true}`),
		}
		adaptor := &Adaptor{}
		reader, err := adaptor.ConvertAudioRequest(c, info, req)
		require.NoError(t, err)
		body, err := io.ReadAll(reader)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, common.Unmarshal(body, &payload))
		assert.Equal(t, false, payload["stream"])
		assert.False(t, info.IsStream)
	})

	t.Run("maps MiniMax base_resp status codes cleanly", func(t *testing.T) {
		assert.Equal(t, http.StatusTooManyRequests, MapMiniMaxStatusCode(1002))
		assert.Equal(t, http.StatusUnauthorized, MapMiniMaxStatusCode(1004))
		assert.Equal(t, http.StatusPaymentRequired, MapMiniMaxStatusCode(1008))
		assert.Equal(t, http.StatusUnprocessableEntity, MapMiniMaxStatusCode(1026))
		assert.Equal(t, http.StatusBadRequest, MapMiniMaxStatusCode(2013))
	})
}

func newMultipartASRContext(t *testing.T, fields map[string]string, filename string, fileContent []byte, headers map[string]string) *gin.Context {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	for k, v := range fields {
		require.NoError(t, writer.WriteField(k, v))
	}
	if filename != "" {
		part, err := writer.CreateFormFile("file", filename)
		require.NoError(t, err)
		_, err = part.Write(fileContent)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", &buf)
	c.Request.Header.Set("Content-Type", writer.FormDataContentType())
	for k, v := range headers {
		c.Request.Header.Set(k, v)
	}
	return c
}

func TestMiniMaxASR(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("forwards multipart with language header and maps timestamp_granularities", func(t *testing.T) {
		c := newMultipartASRContext(t, map[string]string{
			"model":                     "minimax-asr-1.0",
			"response_format":           "verbose_json",
			"timestamp_granularities[]": "word",
		}, "sample.mp3", []byte("ID3FAKE"), map[string]string{"language": "en"})
		info := &relaycommon.RelayInfo{
			RelayMode:       relayconstant.RelayModeAudioTranscription,
			OriginModelName: "minimax-asr-1.0",
			ChannelMeta:     &relaycommon.ChannelMeta{ApiKey: "test-key", ChannelBaseUrl: "https://api.minimax.cn"},
		}
		adaptor := &Adaptor{}
		reader, err := adaptor.ConvertAudioRequest(c, info, dto.AudioRequest{Model: "minimax-asr-1.0"})
		require.NoError(t, err)
		body, err := io.ReadAll(reader)
		require.NoError(t, err)
		assert.Contains(t, string(body), "asr-1.0")
		assert.Contains(t, string(body), "verbose_json")
		assert.Contains(t, string(body), "word")

		hdr := http.Header{}
		require.NoError(t, adaptor.SetupRequestHeader(c, &hdr, info))
		assert.Equal(t, "en", hdr.Get("language"))
		assert.Equal(t, "Bearer test-key", hdr.Get("Authorization"))
	})

	t.Run("rejects stream=true with verbose_json and CRLF language header", func(t *testing.T) {
		c := newMultipartASRContext(t, map[string]string{
			"model":           "minimax-asr-1.0",
			"response_format": "verbose_json",
			"stream":          "true",
		}, "sample.mp3", []byte("ID3"), nil)
		info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeAudioTranscription, OriginModelName: "minimax-asr-1.0"}
		_, err := (&Adaptor{}).ConvertAudioRequest(c, info, dto.AudioRequest{Model: "minimax-asr-1.0"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "stream=true")

		c2 := newMultipartASRContext(t, map[string]string{
			"model":    "minimax-asr-1.0",
			"language": "en\r\nX-Injected: 1",
		}, "sample.mp3", []byte("ID3"), nil)
		_, err = (&Adaptor{}).ConvertAudioRequest(c2, info, dto.AudioRequest{Model: "minimax-asr-1.0"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "language")
	})

	t.Run("handles json, srt, and SSE stream responses with duration token settlement", func(t *testing.T) {
		// JSON
		recJSON := httptest.NewRecorder()
		cJSON, _ := gin.CreateTestContext(recJSON)
		usageAny, apiErr := (&Adaptor{asrResponseFormat: "json"}).DoResponse(cJSON, &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       ioNopCloser(`{"text":"hello","duration":60.0,"trace_id":"t1"}`),
		}, &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeAudioTranscription})
		require.Nil(t, apiErr)
		usage := usageAny.(*dto.Usage)
		assert.Equal(t, 1000, usage.PromptTokens)
		assert.Equal(t, 1000, usage.PromptTokensDetails.AudioTokens)

		// SRT
		recSRT := httptest.NewRecorder()
		cSRT, _ := gin.CreateTestContext(recSRT)
		srtBody := "1\n00:00:00,000 --> 00:01:30,000\nhello\n"
		usageAny, apiErr = (&Adaptor{asrResponseFormat: "srt"}).DoResponse(cSRT, &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       ioNopCloser(srtBody),
		}, &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeAudioTranscription})
		require.Nil(t, apiErr)
		usage = usageAny.(*dto.Usage)
		assert.Equal(t, 1500, usage.PromptTokens)
		assert.Equal(t, "text/plain; charset=utf-8", recSRT.Header().Get("Content-Type"))

		// Stream SSE
		recSSE := httptest.NewRecorder()
		cSSE, _ := gin.CreateTestContext(recSSE)
		sseBody := "data: {\"index\":0,\"delta\":\"hi\",\"finish\":false}\n\n" +
			"data: {\"index\":1,\"delta\":\"\",\"finish\":true,\"duration\":120.0}\n\n"
		usageAny, apiErr = (&Adaptor{asrResponseFormat: "json", asrStream: true}).DoResponse(cSSE, &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       ioNopCloser(sseBody),
		}, &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeAudioTranscription, IsStream: true})
		require.Nil(t, apiErr)
		usage = usageAny.(*dto.Usage)
		assert.Equal(t, 2000, usage.PromptTokens)
		assert.Contains(t, recSSE.Body.String(), `"delta":"hi"`)
	})
}
