package minimax

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

var allowedMiniMaxASRExts = map[string]bool{
	".wav":  true,
	".aiff": true,
	".aif":  true,
	".aifc": true,
	".flac": true,
	".m4a":  true,
	".mp3":  true,
	".aac":  true,
	".opus": true,
	".ogg":  true,
}

func convertMiniMaxASRRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, string, string, bool, string, error) {
	if c == nil || c.Request == nil {
		return nil, "", "", false, "", errors.New("request context is required")
	}
	formData, err := common.ParseMultipartFormReusable(c)
	if err != nil {
		return nil, "", "", false, "", fmt.Errorf("error parsing multipart form: %w", err)
	}
	fileHeaders := formData.File["file"]
	if len(fileHeaders) == 0 {
		return nil, "", "", false, "", errors.New("file is required")
	}
	fileHeader := fileHeaders[0]
	if fileHeader.Size > dto.MiniMaxASRMaxFileBytes {
		return nil, "", "", false, "", fmt.Errorf("audio file size %d exceeds maximum %d bytes", fileHeader.Size, dto.MiniMaxASRMaxFileBytes)
	}
	ext := strings.ToLower(filepath.Ext(fileHeader.Filename))
	if !allowedMiniMaxASRExts[ext] {
		return nil, "", "", false, "", fmt.Errorf("unsupported audio format %q for MiniMax ASR", ext)
	}

	responseFormat := strings.ToLower(strings.TrimSpace(firstFormValue(formData.Value, "response_format")))
	if responseFormat == "" {
		responseFormat = strings.ToLower(strings.TrimSpace(request.ResponseFormat))
	}
	if responseFormat == "" {
		responseFormat = "json"
	}
	switch responseFormat {
	case "json", "verbose_json", "srt", "vtt":
	default:
		return nil, "", "", false, "", fmt.Errorf("unsupported response_format %q for MiniMax ASR (json, verbose_json, srt, vtt)", responseFormat)
	}

	timestampLevel := strings.ToLower(strings.TrimSpace(firstFormValue(formData.Value, "timestamp_level")))
	if timestampLevel == "" {
		timestampLevel = strings.ToLower(strings.TrimSpace(request.TimestampLevel))
	}
	if timestampLevel == "" {
		granularities := formData.Value["timestamp_granularities[]"]
		if len(granularities) == 0 {
			granularities = formData.Value["timestamp_granularities"]
		}
		for _, g := range granularities {
			switch strings.ToLower(strings.TrimSpace(g)) {
			case "word":
				timestampLevel = "word"
			case "segment":
				if timestampLevel == "" {
					timestampLevel = "sentence"
				}
			}
		}
	}
	if timestampLevel != "" && timestampLevel != "sentence" && timestampLevel != "word" {
		return nil, "", "", false, "", fmt.Errorf("unsupported timestamp_level %q (sentence, word)", timestampLevel)
	}

	isStream := false
	if rawStream := strings.TrimSpace(firstFormValue(formData.Value, "stream")); rawStream != "" {
		parsed, parseErr := strconv.ParseBool(rawStream)
		if parseErr != nil {
			return nil, "", "", false, "", fmt.Errorf("invalid stream parameter: %w", parseErr)
		}
		isStream = parsed
	} else if request.Stream != nil {
		isStream = *request.Stream
	} else if request.StreamFormat == "sse" {
		isStream = true
	}
	if isStream && responseFormat != "json" {
		return nil, "", "", false, "", fmt.Errorf("stream=true is only supported with response_format=json, got %q", responseFormat)
	}

	language := strings.TrimSpace(firstFormValue(formData.Value, "language"))
	if language == "" {
		language = strings.TrimSpace(c.GetHeader("language"))
	}
	if strings.ContainsAny(language, "\r\n\x00") {
		return nil, "", "", false, "", errors.New("invalid language header value")
	}

	upstreamModel := ResolveUpstreamSpeechModel(info, "asr-1.0")

	var requestBody bytes.Buffer
	writer := multipart.NewWriter(&requestBody)
	if err := writer.WriteField("model", upstreamModel); err != nil {
		return nil, "", "", false, "", err
	}
	if err := writer.WriteField("response_format", responseFormat); err != nil {
		return nil, "", "", false, "", err
	}
	if timestampLevel != "" {
		if err := writer.WriteField("timestamp_level", timestampLevel); err != nil {
			return nil, "", "", false, "", err
		}
	}
	if isStream {
		if err := writer.WriteField("stream", "true"); err != nil {
			return nil, "", "", false, "", err
		}
	}

	file, err := fileHeader.Open()
	if err != nil {
		return nil, "", "", false, "", fmt.Errorf("error opening audio file: %w", err)
	}
	defer file.Close()

	part, err := writer.CreateFormFile("file", fileHeader.Filename)
	if err != nil {
		return nil, "", "", false, "", errors.New("create form file failed")
	}
	written, err := io.Copy(part, io.LimitReader(file, dto.MiniMaxASRMaxFileBytes+1))
	if err != nil {
		return nil, "", "", false, "", fmt.Errorf("copy audio file failed: %w", err)
	}
	if written > dto.MiniMaxASRMaxFileBytes {
		return nil, "", "", false, "", fmt.Errorf("audio file size exceeds maximum %d bytes", dto.MiniMaxASRMaxFileBytes)
	}
	if err := writer.Close(); err != nil {
		return nil, "", "", false, "", err
	}

	if info != nil {
		info.IsStream = isStream
	}
	return bytes.NewReader(requestBody.Bytes()), writer.FormDataContentType(), language, isStream, responseFormat, nil
}

func firstFormValue(values map[string][]string, key string) string {
	list := values[key]
	if len(list) == 0 {
		return ""
	}
	return list[0]
}

func audioTokensFromDuration(info *relaycommon.RelayInfo, duration float64) int {
	if math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 {
		if info != nil {
			return info.GetEstimatePromptTokens()
		}
		return 0
	}
	tokens, clamp := common.QuotaRoundChecked(math.Ceil(duration) / 60.0 * 1000.0)
	if clamp != nil && info != nil && info.QuotaClamp == nil {
		info.QuotaClamp = clamp
	}
	if tokens == 0 {
		tokens = 1
	}
	return tokens
}

func buildASRUsage(info *relaycommon.RelayInfo, duration float64) *dto.Usage {
	tokens := audioTokensFromDuration(info, duration)
	return &dto.Usage{
		PromptTokens: tokens,
		TotalTokens:  tokens,
		PromptTokensDetails: dto.InputTokenDetails{
			AudioTokens: tokens,
		},
	}
}

func handleASRResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo, isStream bool, responseFormat string) (any, *types.NewAPIError) {
	if resp == nil || resp.Body == nil {
		return nil, types.NewErrorWithStatusCode(
			errors.New("minimax ASR returned an empty response"),
			types.ErrorCodeBadResponse,
			http.StatusBadGateway,
		)
	}
	defer service.CloseResponseBodyGracefully(resp)

	if isStream {
		return handleASRStreamResponse(c, resp, info)
	}

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if readErr != nil {
		return nil, types.NewErrorWithStatusCode(
			fmt.Errorf("failed to read minimax ASR response: %w", readErr),
			types.ErrorCodeReadResponseBodyFailed,
			http.StatusInternalServerError,
		)
	}

	contentType := "application/json; charset=utf-8"
	switch responseFormat {
	case "srt":
		contentType = "text/plain; charset=utf-8"
	case "vtt":
		contentType = "text/vtt; charset=utf-8"
	default:
		if upstreamCT := strings.TrimSpace(resp.Header.Get("Content-Type")); upstreamCT != "" {
			contentType = upstreamCT
		}
	}

	if c != nil {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Data(http.StatusOK, contentType, body)
	}

	var duration float64
	switch responseFormat {
	case "json", "verbose_json":
		var parsed struct {
			Duration float64 `json:"duration"`
		}
		if err := common.Unmarshal(body, &parsed); err == nil && parsed.Duration > 0 {
			duration = parsed.Duration
		}
	case "srt", "vtt":
		duration = parseLastSubtitleEndSeconds(string(body))
	}

	return buildASRUsage(info, duration), nil
}

func handleASRStreamResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (any, *types.NewAPIError) {
	reader := bufio.NewReaderSize(resp.Body, 64*1024)
	headersWritten := false
	var duration float64

	for {
		line, readErr := reader.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			if raw, ok := bytes.CutPrefix(trimmed, []byte("data:")); ok {
				payload := bytes.TrimSpace(raw)
				var ev struct {
					Finish   bool    `json:"finish"`
					Duration float64 `json:"duration"`
				}
				if err := common.Unmarshal(payload, &ev); err == nil && ev.Finish && ev.Duration > 0 {
					duration = ev.Duration
				}
				if c != nil {
					if !headersWritten {
						helper.SetEventStreamHeaders(c)
						c.Status(http.StatusOK)
						headersWritten = true
					}
					if _, writeErr := fmt.Fprintf(c.Writer, "data: %s\n\n", payload); writeErr != nil {
						return buildASRUsage(info, duration), nil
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
				fmt.Errorf("failed to read minimax ASR stream: %w", readErr),
				types.ErrorCodeReadResponseBodyFailed,
				http.StatusBadGateway,
				opts...,
			)
		}
	}

	if !headersWritten {
		return nil, types.NewErrorWithStatusCode(
			errors.New("minimax ASR stream returned no events"),
			types.ErrorCodeBadResponse,
			http.StatusBadGateway,
		)
	}
	return buildASRUsage(info, duration), nil
}

// parseLastSubtitleEndSeconds extracts the end timestamp (in seconds) of the
// final cue in an SRT or WebVTT document for duration-based billing settlement.
func parseLastSubtitleEndSeconds(content string) float64 {
	var maxSec float64
	for line := range strings.SplitSeq(content, "\n") {
		_, after, ok := strings.Cut(line, "-->")
		if !ok {
			continue
		}
		endToken := strings.Fields(strings.TrimSpace(after))
		if len(endToken) == 0 {
			continue
		}
		if sec, ok := parseSubtitleTimestamp(endToken[0]); ok && sec > maxSec {
			maxSec = sec
		}
	}
	return maxSec
}

func parseSubtitleTimestamp(raw string) (float64, bool) {
	normalized := strings.ReplaceAll(strings.TrimSpace(raw), ",", ".")
	parts := strings.Split(normalized, ":")
	if len(parts) != 3 && len(parts) != 2 {
		return 0, false
	}
	var hours, minutes, seconds float64
	var err error
	if len(parts) == 3 {
		hours, err = strconv.ParseFloat(parts[0], 64)
		if err != nil {
			return 0, false
		}
		minutes, err = strconv.ParseFloat(parts[1], 64)
		if err != nil {
			return 0, false
		}
		seconds, err = strconv.ParseFloat(parts[2], 64)
		if err != nil {
			return 0, false
		}
	} else {
		minutes, err = strconv.ParseFloat(parts[0], 64)
		if err != nil {
			return 0, false
		}
		seconds, err = strconv.ParseFloat(parts[1], 64)
		if err != nil {
			return 0, false
		}
	}
	total := hours*3600 + minutes*60 + seconds
	if math.IsNaN(total) || math.IsInf(total, 0) || total < 0 {
		return 0, false
	}
	return total, true
}
