package research

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

const (
	maxASRMediaDownloadBytes = 25 << 20
	maxASRReplyBytes         = 4 << 20
	maxASRClipSeconds        = 125
)

func (s *Service) defaultClipAudioHead(ctx context.Context, mediaURL string, clipSec int) ([]byte, error) {
	if clipSec < 1 {
		clipSec = DefaultHeadSec + 5
	}
	if clipSec > maxASRClipSeconds {
		clipSec = maxASRClipSeconds
	}
	parsed, err := url.Parse(strings.TrimSpace(mediaURL))
	if err != nil || parsed.Scheme != "https" || (!IsTikTokMediaHostAllowed(parsed.Hostname()) && !IsYouTubeCaptionHostAllowed(parsed.Hostname())) {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "playable media host not allowed for head clip", false)
	}
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "ffmpeg is required for asr_fallback head audio clipping", false)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "invalid media URL for head clip", false)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if IsTikTokMediaHostAllowed(parsed.Hostname()) {
		req.Header.Set("Referer", "https://www.tiktok.com/")
	}

	baseClient := s.publicHTTPClient()
	client := *baseClient
	baseRedirect := client.CheckRedirect
	client.CheckRedirect = func(nextReq *http.Request, via []*http.Request) error {
		if nextReq.URL.Scheme != "https" || (!IsTikTokMediaHostAllowed(nextReq.URL.Hostname()) && !IsYouTubeCaptionHostAllowed(nextReq.URL.Hostname())) {
			return fmt.Errorf("media redirect host blocked")
		}
		if len(via) >= 5 {
			return fmt.Errorf("too many media redirects")
		}
		if baseRedirect != nil {
			return baseRedirect(nextReq, via)
		}
		return nil
	}

	resp, err := client.Do(req)
	if err != nil {
		if isTransientNetErr(err) {
			return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "media download timed out", true)
		}
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "failed to download media prefix", false)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, fmt.Sprintf("media download status %d", resp.StatusCode), false)
	}

	tmpDir, err := os.MkdirTemp("", "omnimux-research-asr-*")
	if err != nil {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to create temp directory for audio clip", false)
	}
	defer os.RemoveAll(tmpDir)

	inPath := filepath.Join(tmpDir, "source.bin")
	outPath := filepath.Join(tmpDir, "head.mp3")
	inFile, err := os.OpenFile(inPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to stage source media", false)
	}
	written, copyErr := io.Copy(inFile, io.LimitReader(resp.Body, maxASRMediaDownloadBytes))
	closeErr := inFile.Close()
	if copyErr != nil || closeErr != nil || written == 0 {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "source media stream was empty or truncated", false)
	}

	return clipAudioFileHead(ctx, ffmpegPath, inPath, outPath, clipSec)
}

type boundedASRLogWriter struct {
	limit    int
	written  int
	exceeded bool
	cancel   context.CancelFunc
}

func (w *boundedASRLogWriter) Write(p []byte) (int, error) {
	if w.limit > 0 && w.written+len(p) > w.limit {
		w.exceeded = true
		if w.cancel != nil {
			w.cancel()
		}
		return len(p), nil
	}
	w.written += len(p)
	return len(p), nil
}

func detectSafeASRMediaFormat(path string) (formatWhitelist string, isISOBMFF bool, ok bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, false, err
	}
	defer f.Close()
	var hdr [16]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", false, false, err
	}
	if n >= 12 && bytes.Equal(hdr[4:8], []byte("ftyp")) {
		return "mov,mp4,m4a,3gp,3g2,mj2", true, true, nil
	}
	if n >= 4 && hdr[0] == 0x1a && hdr[1] == 0x45 && hdr[2] == 0xdf && hdr[3] == 0xa3 {
		return "matroska,webm", false, true, nil
	}
	if n >= 4 && bytes.Equal(hdr[:4], []byte("OggS")) {
		return "ogg", false, true, nil
	}
	if (n >= 3 && bytes.Equal(hdr[:3], []byte("ID3"))) || (n >= 2 && hdr[0] == 0xff && (hdr[1]&0xe0) == 0xe0) {
		return "mp3,aac", false, true, nil
	}
	if n >= 12 && bytes.Equal(hdr[:4], []byte("RIFF")) && bytes.Equal(hdr[8:12], []byte("WAVE")) {
		return "wav", false, true, nil
	}
	if n >= 4 && bytes.Equal(hdr[:4], []byte("fLaC")) {
		return "flac", false, true, nil
	}
	return "", false, false, nil
}

func clipAudioFileHead(ctx context.Context, ffmpegPath, inPath, outPath string, clipSec int) ([]byte, error) {
	formatWhitelist, isISOBMFF, ok, err := detectSafeASRMediaFormat(inPath)
	if err != nil || !ok {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "unsupported source media container", false)
	}

	args := []string{
		"-nostdin",
		"-hide_banner",
		"-loglevel", "error",
		"-threads", "1",
		"-max_alloc", "67108864",
		"-probesize", "10M",
		"-analyzeduration", "5M",
		"-protocol_whitelist", "file,pipe",
		"-format_whitelist", formatWhitelist,
	}
	if isISOBMFF {
		args = append(args, "-enable_drefs", "0", "-use_absolute_path", "0")
	}
	args = append(args,
		"-t", strconv.Itoa(clipSec),
		"-i", inPath,
		"-vn",
		"-ac", "1",
		"-ar", "16000",
		"-c:a", "libmp3lame",
		"-b:a", "48k",
		"-f", "mp3",
		outPath,
	)

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(runCtx, ffmpegPath, args...)
	stdout := &boundedASRLogWriter{limit: 16 * 1024, cancel: cancel}
	stderr := &boundedASRLogWriter{limit: 16 * 1024, cancel: cancel}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 2 * time.Second
	if runErr := cmd.Run(); runErr != nil || stdout.exceeded || stderr.exceeded {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "failed to extract head audio segment", false)
	}

	outFile, err := os.Open(outPath)
	if err != nil {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "clipped audio segment is empty", false)
	}
	defer outFile.Close()
	audioBytes, err := io.ReadAll(io.LimitReader(outFile, maxASRMediaDownloadBytes+1))
	if err != nil || len(audioBytes) == 0 || int64(len(audioBytes)) > maxASRMediaDownloadBytes {
		return nil, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "clipped audio segment is empty", false)
	}
	return audioBytes, nil
}

func (s *Service) transcribeAudioHead(ctx context.Context, audioBytes []byte, reqLang string) ([]TranscriptSegment, string, *ResearchError) {
	if len(audioBytes) == 0 {
		return nil, "", newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "audio clip is empty", false)
	}
	asrModel := s.Config.ASRModel
	if asrModel == "" {
		asrModel = defaultASRModel
	}
	baseURL, apiKey, _, err := s.ResolveASRChannel(asrModel, s.Config.ASRGroup)
	if err != nil {
		if rErr, ok := err.(*ResearchError); ok {
			return nil, "", rErr
		}
		return nil, "", newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, err.Error(), false)
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "head.mp3")
	if err != nil {
		return nil, "", newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to encode audio form", false)
	}
	if _, err := part.Write(audioBytes); err != nil {
		return nil, "", newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to write audio bytes", false)
	}
	_ = writer.WriteField("model", asrModel)
	_ = writer.WriteField("response_format", "verbose_json")
	if lang := normalizeASRLanguageHint(reqLang); lang != "" {
		_ = writer.WriteField("language", lang)
	}
	if err := writer.Close(); err != nil {
		return nil, "", newResearchError(ErrCodeUpstreamUnavailable, http.StatusInternalServerError, "failed to close multipart form", false)
	}

	endpoint := strings.TrimRight(baseURL, "/") + "/v1/audio/transcriptions"
	if strings.HasSuffix(strings.TrimRight(baseURL, "/"), "/v1") {
		endpoint = strings.TrimRight(baseURL, "/") + "/audio/transcriptions"
	}

	var rawReply []byte
	payloadBytes := body.Bytes()
	contentType := writer.FormDataContentType()
	callErr := s.doWithSingleRetry(ctx, func(attemptCtx context.Context) (bool, *ResearchError) {
		httpReq, reqErr := http.NewRequestWithContext(attemptCtx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
		if reqErr != nil {
			return false, newResearchError(ErrCodeInvalidRequest, http.StatusBadRequest, "invalid ASR endpoint URL", false)
		}
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
		httpReq.Header.Set("Content-Type", contentType)
		resp, doErr := s.upstreamHTTPClient().Do(httpReq)
		if doErr != nil {
			if isTransientNetErr(doErr) {
				return true, newResearchError(ErrCodeUpstreamUnavailable, http.StatusServiceUnavailable, "ASR request timed out", true)
			}
			return false, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "ASR request failed", true)
		}
		defer resp.Body.Close()
		raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxASRReplyBytes+1))
		if readErr != nil {
			return isTransientNetErr(readErr), newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "failed to read ASR reply", true)
		}
		if len(raw) > maxASRReplyBytes {
			return false, newResearchError(ErrCodeUpstreamUnavailable, http.StatusBadGateway, "ASR reply exceeded size limit", false)
		}
		if rErr := classifyManagedResponseStatus(resp.StatusCode, resp.Header, raw); rErr != nil {
			return rErr.Code == ErrCodeUpstreamUnavailable && isRetryableHTTPStatus(resp.StatusCode), rErr
		}
		rawReply = raw
		return false, nil
	})
	if callErr != nil {
		return nil, "", callErr
	}

	segments, lang := parseASRVerboseJSON(rawReply, reqLang)
	return segments, lang, nil
}

func normalizeASRLanguageHint(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "auto") {
		return ""
	}
	base, _, _ := strings.Cut(strings.ToLower(trimmed), "-")
	return base
}

func parseASRVerboseJSON(raw []byte, fallbackLang string) ([]TranscriptSegment, string) {
	parsed := gjson.ParseBytes(raw)
	lang := strings.TrimSpace(parsed.Get("language").String())
	if lang == "" {
		lang = fallbackLang
	}
	if lang == "" || strings.EqualFold(lang, "auto") {
		lang = "und"
	}

	segsJSON := parsed.Get("segments")
	if segsJSON.IsArray() && len(segsJSON.Array()) > 0 {
		out := make([]TranscriptSegment, 0, len(segsJSON.Array()))
		for _, item := range segsJSON.Array() {
			text := strings.TrimSpace(whitespacePattern.ReplaceAllString(item.Get("text").String(), " "))
			if text == "" {
				continue
			}
			startMs := max(0, int(item.Get("start").Float()*1000))
			endMs := max(startMs, int(item.Get("end").Float()*1000))
			out = append(out, TranscriptSegment{
				StartMs: startMs,
				EndMs:   endMs,
				Text:    text,
			})
		}
		if len(out) > 0 {
			return out, lang
		}
	}

	fullText := strings.TrimSpace(whitespacePattern.ReplaceAllString(parsed.Get("text").String(), " "))
	if fullText == "" {
		return nil, lang
	}
	durMs := max(1000, int(parsed.Get("duration").Float()*1000))
	return []TranscriptSegment{{
		StartMs: 0,
		EndMs:   durMs,
		Text:    fullText,
	}}, lang
}
