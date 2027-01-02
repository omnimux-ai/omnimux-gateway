package minimax

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const defaultMiniMaxVoiceID = "male-qn-qingse"

var openAIToMiniMaxVoiceMap = map[string]string{
	"alloy":   "male-qn-qingse",
	"echo":    "male-qn-jingying",
	"fable":   "female-shaonv",
	"onyx":    "male-qn-badao",
	"nova":    "female-tianmei",
	"shimmer": "female-yujie",
}

var validMiniMaxTTSFormats = map[string]bool{
	"mp3":      true,
	"pcm":      true,
	"flac":     true,
	"wav":      true,
	"pcmu_raw": true,
	"pcmu_wav": true,
	"opus":     true,
}

type MiniMaxTTSRequest struct {
	Model                 string             `json:"model"`
	Text                  string             `json:"text"`
	Stream                *bool              `json:"stream,omitempty"`
	StreamOptions         *StreamOptions     `json:"stream_options,omitempty"`
	VoiceSetting          *VoiceSetting      `json:"voice_setting,omitempty"`
	PronunciationDict     *PronunciationDict `json:"pronunciation_dict,omitempty"`
	AudioSetting          *AudioSetting      `json:"audio_setting,omitempty"`
	TimbreWeights         []TimbreWeight     `json:"timbre_weights,omitempty"`
	LanguageBoost         string             `json:"language_boost,omitempty"`
	TextNormalizationMode string             `json:"text_normalization_mode,omitempty"`
	VoiceModify           *VoiceModify       `json:"voice_modify,omitempty"`
	SubtitleEnable        *bool              `json:"subtitle_enable,omitempty"`
	SubtitleType          string             `json:"subtitle_type,omitempty"`
	OutputFormat          string             `json:"output_format,omitempty"`
	AigcWatermark         *bool              `json:"aigc_watermark,omitempty"`
}

type StreamOptions struct {
	ExcludeAggregatedAudio *bool `json:"exclude_aggregated_audio,omitempty"`
}

type VoiceSetting struct {
	VoiceID           string   `json:"voice_id,omitempty"`
	Speed             *float64 `json:"speed,omitempty"`
	Vol               *float64 `json:"vol,omitempty"`
	Pitch             *int     `json:"pitch,omitempty"`
	Emotion           string   `json:"emotion,omitempty"`
	TextNormalization *bool    `json:"text_normalization,omitempty"`
	LatexRead         *bool    `json:"latex_read,omitempty"`
}

type PronunciationDict struct {
	Tone []string `json:"tone,omitempty"`
}

type AudioSetting struct {
	SampleRate *int   `json:"sample_rate,omitempty"`
	Bitrate    *int   `json:"bitrate,omitempty"`
	Format     string `json:"format,omitempty"`
	Channel    *int   `json:"channel,omitempty"`
	ForceCbr   *bool  `json:"force_cbr,omitempty"`
}

type TimbreWeight struct {
	VoiceID string `json:"voice_id"`
	Weight  int    `json:"weight"`
}

type VoiceModify struct {
	Pitch        *int   `json:"pitch,omitempty"`
	Intensity    *int   `json:"intensity,omitempty"`
	Timbre       *int   `json:"timbre,omitempty"`
	SoundEffects string `json:"sound_effects,omitempty"`
}

type MiniMaxTTSResponse struct {
	Data      *MiniMaxTTSData  `json:"data,omitempty"`
	ExtraInfo MiniMaxExtraInfo `json:"extra_info"`
	TraceID   string           `json:"trace_id"`
	BaseResp  MiniMaxBaseResp  `json:"base_resp"`
}

type MiniMaxTTSData struct {
	Audio        string          `json:"audio,omitempty"`
	SubtitleFile string          `json:"subtitle_file,omitempty"`
	Subtitle     json.RawMessage `json:"subtitle,omitempty"`
	Subtitles    json.RawMessage `json:"subtitles,omitempty"`
	Status       int             `json:"status,omitempty"`
}

type MiniMaxExtraInfo struct {
	AudioLength             int64   `json:"audio_length,omitempty"`
	AudioSampleRate         int64   `json:"audio_sample_rate,omitempty"`
	AudioSize               int64   `json:"audio_size,omitempty"`
	Bitrate                 int64   `json:"bitrate,omitempty"`
	AudioFormat             string  `json:"audio_format,omitempty"`
	AudioChannel            int64   `json:"audio_channel,omitempty"`
	InvisibleCharacterRatio float64 `json:"invisible_character_ratio,omitempty"`
	UsageCharacters         int64   `json:"usage_characters,omitempty"`
	UsageVoiceCount         int64   `json:"usage_voice_count,omitempty"`
	WordCount               int64   `json:"word_count,omitempty"`
	NormTextCharCount       int64   `json:"norm_text_char_count,omitempty"`
}

type MiniMaxBaseResp struct {
	StatusCode int64  `json:"status_code"`
	StatusMsg  string `json:"status_msg"`
}

func getContentTypeByFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "mp3":
		return "audio/mpeg"
	case "wav", "pcmu_wav":
		return "audio/wav"
	case "flac":
		return "audio/flac"
	case "aac":
		return "audio/aac"
	case "pcm":
		return "audio/pcm"
	case "opus":
		return "audio/ogg"
	case "pcmu_raw":
		return "audio/basic"
	default:
		return "audio/mpeg"
	}
}

func resolveMiniMaxVoiceID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if mapped, ok := openAIToMiniMaxVoiceMap[strings.ToLower(trimmed)]; ok {
		return mapped
	}
	return trimmed
}

func buildMiniMaxTTSRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (*MiniMaxTTSRequest, string, int, bool, bool, error) {
	req := &MiniMaxTTSRequest{
		Model: ResolveUpstreamSpeechModel(info, request.Model),
	}

	if trimmedMeta := bytes.TrimSpace(request.Metadata); len(trimmedMeta) > 0 && !bytes.Equal(trimmedMeta, []byte("null")) {
		if err := common.Unmarshal(trimmedMeta, req); err != nil {
			return nil, "", 0, false, false, fmt.Errorf("error unmarshalling metadata to minimax request: %w", err)
		}
	}
	// Routing always owns the upstream model name.
	req.Model = ResolveUpstreamSpeechModel(info, request.Model)

	if strings.TrimSpace(request.Input) != "" {
		req.Text = request.Input
	}
	billableChars := dto.CountMiniMaxTTSBillableChars(req.Text)
	if billableChars <= 0 {
		return nil, "", 0, false, false, errors.New("input text is required")
	}
	if billableChars > dto.MiniMaxTTSSyncMaxBillableChars {
		return nil, "", 0, false, false, fmt.Errorf("billable character count %d exceeds maximum %d", billableChars, dto.MiniMaxTTSSyncMaxBillableChars)
	}

	if req.VoiceSetting == nil {
		req.VoiceSetting = &VoiceSetting{}
	}
	if voiceID := resolveMiniMaxVoiceID(request.Voice); voiceID != "" {
		req.VoiceSetting.VoiceID = voiceID
	} else if req.VoiceSetting.VoiceID != "" {
		req.VoiceSetting.VoiceID = resolveMiniMaxVoiceID(req.VoiceSetting.VoiceID)
	}
	if len(req.TimbreWeights) == 0 && strings.TrimSpace(req.VoiceSetting.VoiceID) == "" {
		req.VoiceSetting.VoiceID = defaultMiniMaxVoiceID
	}

	if request.Speed != nil && req.VoiceSetting.Speed == nil {
		speed := *request.Speed
		req.VoiceSetting.Speed = &speed
	}
	if request.Volume != nil && req.VoiceSetting.Vol == nil {
		vol := *request.Volume
		req.VoiceSetting.Vol = &vol
	}
	if request.Pitch != nil && req.VoiceSetting.Pitch == nil {
		pitch := *request.Pitch
		req.VoiceSetting.Pitch = &pitch
	}
	if request.EnableSubtitle != nil && req.SubtitleEnable == nil {
		enabled := *request.EnableSubtitle
		req.SubtitleEnable = &enabled
	}

	// Determine streaming mode from request fields or Accept header.
	accept := ""
	if c != nil && c.Request != nil {
		accept = strings.ToLower(c.GetHeader("Accept"))
	}
	isStream := request.StreamFormat == "sse" ||
		(request.Stream != nil && *request.Stream) ||
		(req.Stream != nil && *req.Stream) ||
		strings.Contains(accept, "text/event-stream")
	if request.Stream != nil && !*request.Stream && request.StreamFormat != "sse" && !strings.Contains(accept, "text/event-stream") {
		isStream = false
	}
	if isStream {
		streamTrue := true
		req.Stream = &streamTrue
	} else if req.Stream != nil || request.Stream != nil {
		streamFalse := false
		req.Stream = &streamFalse
	}

	// Separate audio codec (audio_setting.format) from response carrier (output_format: hex|url).
	if req.AudioSetting == nil {
		req.AudioSetting = &AudioSetting{}
	}
	respFormat := strings.ToLower(strings.TrimSpace(request.ResponseFormat))
	jsonMode := strings.Contains(accept, "application/json") || respFormat == "json"
	if validMiniMaxTTSFormats[respFormat] {
		req.AudioSetting.Format = respFormat
	}
	if req.AudioSetting.Format == "" {
		req.AudioSetting.Format = "mp3"
	} else {
		req.AudioSetting.Format = strings.ToLower(strings.TrimSpace(req.AudioSetting.Format))
		if !validMiniMaxTTSFormats[req.AudioSetting.Format] {
			return nil, "", 0, false, false, fmt.Errorf("unsupported minimax audio format %q", req.AudioSetting.Format)
		}
	}

	outFormat := strings.ToLower(strings.TrimSpace(req.OutputFormat))
	if outFormat == "" {
		outFormat = "hex"
	}
	if respFormat == "url" {
		outFormat = "url"
	}
	if outFormat != "hex" && outFormat != "url" {
		return nil, "", 0, false, false, fmt.Errorf("unsupported output_format %q (must be hex or url)", req.OutputFormat)
	}
	if isStream {
		outFormat = "hex"
	}
	req.OutputFormat = outFormat

	if info != nil {
		info.IsStream = isStream
	}
	return req, req.AudioSetting.Format, billableChars, isStream, jsonMode, nil
}

func usageFromMiniMaxChars(info *relaycommon.RelayInfo, upstreamChars int64, fallbackChars int) *dto.Usage {
	chars := fallbackChars
	if upstreamChars > 0 {
		rounded, clamp := common.QuotaRoundChecked(float64(upstreamChars))
		if clamp != nil && info != nil && info.QuotaClamp == nil {
			info.QuotaClamp = clamp
		}
		chars = rounded
	}
	if chars < 0 {
		chars = 0
	}
	return &dto.Usage{
		PromptTokens:     chars,
		CompletionTokens: 0,
		TotalTokens:      chars,
	}
}

func handleTTSResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo, audioFormat string, fallbackChars int, jsonMode bool) (any, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewErrorWithStatusCode(
			errors.New("minimax TTS returned an empty response"),
			types.ErrorCodeBadResponse,
			http.StatusBadGateway,
		)
	}
	defer service.CloseResponseBodyGracefully(resp)

	if info != nil && info.IsStream {
		return handleTTSStreamResponse(c, resp, info, fallbackChars)
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if readErr != nil {
		return nil, types.NewErrorWithStatusCode(
			fmt.Errorf("failed to read minimax response: %w", readErr),
			types.ErrorCodeReadResponseBodyFailed,
			http.StatusInternalServerError,
		)
	}

	var minimaxResp MiniMaxTTSResponse
	if unmarshalErr := common.Unmarshal(body, &minimaxResp); unmarshalErr != nil {
		return nil, types.NewErrorWithStatusCode(
			fmt.Errorf("failed to unmarshal minimax TTS response: %w", unmarshalErr),
			types.ErrorCodeBadResponseBody,
			http.StatusBadGateway,
		)
	}

	if minimaxResp.BaseResp.StatusCode != 0 {
		return nil, types.NewErrorWithStatusCode(
			fmt.Errorf("minimax TTS error: %d - %s", minimaxResp.BaseResp.StatusCode, minimaxResp.BaseResp.StatusMsg),
			types.ErrorCodeBadResponse,
			MapMiniMaxStatusCode(minimaxResp.BaseResp.StatusCode),
		)
	}

	if minimaxResp.Data == nil || minimaxResp.Data.Audio == "" {
		return nil, types.NewErrorWithStatusCode(
			errors.New("no audio data in minimax TTS response"),
			types.ErrorCodeBadResponse,
			http.StatusBadGateway,
		)
	}

	if c != nil {
		if jsonMode {
			c.Data(http.StatusOK, "application/json; charset=utf-8", body)
		} else if strings.HasPrefix(minimaxResp.Data.Audio, "http://") || strings.HasPrefix(minimaxResp.Data.Audio, "https://") {
			c.Redirect(http.StatusFound, minimaxResp.Data.Audio)
		} else {
			audioData, decodeErr := hex.DecodeString(minimaxResp.Data.Audio)
			if decodeErr != nil {
				return nil, types.NewErrorWithStatusCode(
					fmt.Errorf("failed to decode hex audio data: %w", decodeErr),
					types.ErrorCodeBadResponse,
					http.StatusBadGateway,
				)
			}
			format := minimaxResp.ExtraInfo.AudioFormat
			if format == "" {
				format = audioFormat
			}
			c.Header("X-Content-Type-Options", "nosniff")
			c.Data(http.StatusOK, getContentTypeByFormat(format), audioData)
		}
	}

	return usageFromMiniMaxChars(info, minimaxResp.ExtraInfo.UsageCharacters, fallbackChars), nil
}

func handleTTSStreamResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo, fallbackChars int) (any, *types.NewAPIError) {
	reader := bufio.NewReaderSize(resp.Body, 64*1024)
	headersWritten := false
	var usageChars int64
	sawFinal := false

	for {
		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var payload []byte
			if raw, ok := bytes.CutPrefix(trimmed, []byte("data:")); ok {
				payload = bytes.TrimSpace(raw)
			} else if bytes.HasPrefix(trimmed, []byte("{")) {
				payload = trimmed
			}
			if len(payload) > 0 && !bytes.Equal(payload, []byte("[DONE]")) {
				var chunk MiniMaxTTSResponse
				if err := common.Unmarshal(payload, &chunk); err == nil {
					if chunk.BaseResp.StatusCode != 0 {
						opts := []types.NewAPIErrorOptions{}
						if headersWritten {
							if c != nil {
								_, _ = fmt.Fprintf(c.Writer, "data: %s\n\n", payload)
								c.Writer.Flush()
							}
							opts = append(opts, types.ErrOptionWithSkipRetry())
						}
						return nil, types.NewErrorWithStatusCode(
							fmt.Errorf("minimax TTS stream error: %d - %s", chunk.BaseResp.StatusCode, chunk.BaseResp.StatusMsg),
							types.ErrorCodeBadResponse,
							MapMiniMaxStatusCode(chunk.BaseResp.StatusCode),
							opts...,
						)
					}
					if chunk.ExtraInfo.UsageCharacters > 0 {
						usageChars = chunk.ExtraInfo.UsageCharacters
					}
					if chunk.Data != nil && chunk.Data.Status == 2 {
						sawFinal = true
					}
				}
				if c != nil {
					if !headersWritten {
						helper.SetEventStreamHeaders(c)
						c.Status(http.StatusOK)
						headersWritten = true
					}
					if _, writeErr := fmt.Fprintf(c.Writer, "data: %s\n\n", payload); writeErr != nil {
						return usageFromMiniMaxChars(info, usageChars, fallbackChars), nil
					}
					c.Writer.Flush()
				}
			}
		}

		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			opts := []types.NewAPIErrorOptions{}
			if headersWritten {
				opts = append(opts, types.ErrOptionWithSkipRetry())
			}
			return nil, types.NewErrorWithStatusCode(
				fmt.Errorf("failed to read minimax TTS stream: %w", readErr),
				types.ErrorCodeReadResponseBodyFailed,
				http.StatusBadGateway,
				opts...,
			)
		}
	}

	if !headersWritten && !sawFinal {
		return nil, types.NewErrorWithStatusCode(
			errors.New("minimax TTS stream returned no events"),
			types.ErrorCodeBadResponse,
			http.StatusBadGateway,
		)
	}
	return usageFromMiniMaxChars(info, usageChars, fallbackChars), nil
}

func handleChatCompletionResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if readErr != nil {
		return nil, types.NewErrorWithStatusCode(
			errors.New("failed to read minimax response"),
			types.ErrorCodeReadResponseBodyFailed,
			http.StatusInternalServerError,
		)
	}
	defer resp.Body.Close()

	for key, values := range resp.Header {
		if !service.ShouldCopyUpstreamHeader(c, key, values) {
			continue
		}
		for _, value := range values {
			c.Header(key, value)
		}
	}

	c.Data(resp.StatusCode, "application/json", body)
	return nil, nil
}
