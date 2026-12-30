package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

const (
	// OmniHumanMaxAudioBytes caps remote audio downloads at 15 MiB.
	OmniHumanMaxAudioBytes int64 = 15 * 1024 * 1024
	// OmniHumanMinAudioSeconds is the minimum accepted driving audio length.
	OmniHumanMinAudioSeconds float64 = 4
	// OmniHumanMaxAudioSeconds is the maximum accepted driving audio length.
	OmniHumanMaxAudioSeconds float64 = 300

	audioInputProbeFormatWhitelist = "mp3,wav"
)

type audioInputFFProbeOutput struct {
	Streams []struct {
		Kind     string `json:"codec_type"`
		Codec    string `json:"codec_name"`
		Duration string `json:"duration"`
	} `json:"streams"`
	Format struct {
		Name     string `json:"format_name"`
		Duration string `json:"duration"`
	} `json:"format"`
}

// ProbeAudioInputURL securely downloads a public HTTPS MP3/WAV audio file
// within maxBytes, measures its duration with a hardened ffprobe invocation,
// and validates that the duration lies within [minSec, maxSec].
func ProbeAudioInputURL(ctx context.Context, rawURL string, maxBytes int64, minSec, maxSec float64, client *http.Client) (float64, error) {
	if maxBytes <= 0 {
		maxBytes = OmniHumanMaxAudioBytes
	}
	if err := validateVideoUpscaleURL(ctx, rawURL, client); err != nil {
		return 0, fmt.Errorf("audio_url is invalid: %w", err)
	}
	httpClient := buildVideoUpscaleHTTPClient(ctx, client)
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to create audio fetch request: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("failed to fetch audio_url: %w", err)
	}
	defer CloseResponseBodyGracefully(resp)

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("audio_url returned status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return 0, fmt.Errorf("input audio exceeds %s limit", formatAudioByteLimit(maxBytes))
	}

	tempFile, err := os.CreateTemp("", "audio-input-probe-*")
	if err != nil {
		return 0, ErrInfluencerVideoUnavailable
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)

	written, copyErr := io.Copy(tempFile, io.LimitReader(resp.Body, maxBytes+1))
	closeErr := tempFile.Close()
	if copyErr != nil {
		return 0, fmt.Errorf("failed to read audio_url body: %w", copyErr)
	}
	if closeErr != nil {
		return 0, ErrInfluencerVideoUnavailable
	}
	if written <= 0 {
		return 0, errors.New("input audio is empty")
	}
	if written > maxBytes {
		return 0, fmt.Errorf("input audio exceeds %s limit", formatAudioByteLimit(maxBytes))
	}

	duration, err := ProbeAudioInputFile(ctx, tempPath, maxBytes)
	if err != nil {
		return 0, err
	}
	if err := validateProbedAudioDuration(duration, minSec, maxSec); err != nil {
		return 0, err
	}
	return duration, nil
}

// ProbeAudioInputFile runs a bounded header-only ffprobe inspection on a local
// MP3 or WAV file and returns its duration in seconds.
func ProbeAudioInputFile(parent context.Context, path string, maxBytes int64) (float64, error) {
	if maxBytes <= 0 {
		maxBytes = OmniHumanMaxAudioBytes
	}
	if err := parent.Err(); err != nil {
		return 0, err
	}
	select {
	case influencerVideoProbeSlots <- struct{}{}:
		defer func() { <-influencerVideoProbeSlots }()
	default:
		return 0, ErrInfluencerVideoBusy
	}

	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()

	file, err := os.Open(path)
	if err != nil {
		return 0, ErrInfluencerVideoUnavailable
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return 0, ErrInfluencerVideoUnavailable
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxBytes {
		return 0, fmt.Errorf("input audio file is invalid or exceeds %s limit", formatAudioByteLimit(maxBytes))
	}

	raw, err := runAudioInputFFProbe(ctx, path)
	if err != nil {
		return 0, err
	}
	headerDuration, err := audioDurationFromFFProbe(raw)
	if err != nil {
		return 0, err
	}
	packetDuration, err := runAudioInputPacketDurationSum(ctx, path)
	if err != nil {
		return 0, err
	}
	// Guard against spoofed Xing/VBRI headers or mixed-bitrate MP3 files by taking
	// the conservative maximum of container, stream, and packet-summed duration.
	return max(headerDuration, packetDuration), nil
}

func formatAudioByteLimit(maxBytes int64) string {
	if maxBytes >= 1<<20 && maxBytes%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", maxBytes>>20)
	}
	return fmt.Sprintf("%d bytes", maxBytes)
}

func runAudioInputPacketDurationSum(ctx context.Context, path string) (float64, error) {
	tool, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, ErrInfluencerVideoUnavailable
	}
	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	args := []string{
		"-v", "error",
		"-threads", "1",
		"-max_alloc", "16777216",
		"-protocol_whitelist", "file",
		"-format_whitelist", audioInputProbeFormatWhitelist,
		"-select_streams", "a:0",
		"-show_entries", "packet=duration_time",
		"-of", "csv=p=0",
		"file:" + filepath.Clean(path),
	}
	command := exec.CommandContext(probeCtx, tool, args...)
	stdout := &influencerVideoProbeBuffer{limit: influencerVideoProbeOutputBytes, cancel: cancel}
	stderr := &influencerVideoProbeBuffer{limit: 16 * 1024, cancel: cancel}
	command.WaitDelay = 2 * time.Second
	command.Stdout, command.Stderr = stdout, stderr
	runErr := command.Run()
	if stdout.exceeded || stderr.exceeded {
		return 0, ErrInfluencerVideoOutputLimit
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if runErr != nil {
		return 0, errors.New("input audio must be a valid MP3 or WAV file")
	}

	var total float64
	for line := range strings.SplitSeq(string(stdout.Bytes()), "\n") {
		trimmed := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), ","))
		if trimmed == "" || trimmed == "N/A" {
			continue
		}
		dur, parseErr := strconv.ParseFloat(trimmed, 64)
		if parseErr != nil || math.IsNaN(dur) || math.IsInf(dur, 0) || dur < 0 {
			continue
		}
		total += dur
	}
	return total, nil
}

func runAudioInputFFProbe(ctx context.Context, path string) (audioInputFFProbeOutput, error) {
	var result audioInputFFProbeOutput
	tool, err := exec.LookPath("ffprobe")
	if err != nil {
		return result, ErrInfluencerVideoUnavailable
	}
	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Use file: rather than pipe:0 because ffprobe omits MP3 duration when it cannot seekback.
	args := []string{
		"-v", "error",
		"-threads", "1",
		"-max_alloc", "16777216",
		"-protocol_whitelist", "file",
		"-format_whitelist", audioInputProbeFormatWhitelist,
		"-show_entries", "stream=codec_type,codec_name,duration:format=duration,format_name",
		"-of", "json",
		"file:" + filepath.Clean(path),
	}
	command := exec.CommandContext(probeCtx, tool, args...)
	stdout := &influencerVideoProbeBuffer{limit: influencerVideoProbeOutputBytes, cancel: cancel}
	stderr := &influencerVideoProbeBuffer{limit: 16 * 1024, cancel: cancel}
	command.WaitDelay = 2 * time.Second
	command.Stdout, command.Stderr = stdout, stderr
	runErr := command.Run()
	if stdout.exceeded || stderr.exceeded {
		return result, ErrInfluencerVideoOutputLimit
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if runErr != nil {
		return result, errors.New("input audio must be a valid MP3 or WAV file")
	}
	if err := common.Unmarshal(stdout.Bytes(), &result); err != nil {
		return result, errors.New("invalid audio probe output")
	}
	return result, nil
}

func audioDurationFromFFProbe(raw audioInputFFProbeOutput) (float64, error) {
	container := strings.ToLower(strings.TrimSpace(raw.Format.Name))
	supported := false
	for token := range strings.SplitSeq(container, ",") {
		if slices.Contains([]string{"mp3", "wav"}, strings.TrimSpace(token)) {
			supported = true
			break
		}
	}
	if !supported {
		return 0, errors.New("input audio format must be MP3 or WAV")
	}

	audioDuration := 0.0
	hasAudioStream := false
	for _, stream := range raw.Streams {
		if stream.Kind != "audio" {
			continue
		}
		hasAudioStream = true
		if audioDuration <= 0 && stream.Duration != "" {
			if parsed, err := influencerVideoFiniteNumber(stream.Duration); err == nil && parsed > 0 {
				audioDuration = parsed
			}
		}
	}
	if !hasAudioStream {
		return 0, errors.New("input media contains no audio stream")
	}

	duration := max(audioDuration, 0.0)
	if raw.Format.Duration != "" {
		if parsed, err := influencerVideoFiniteNumber(raw.Format.Duration); err == nil && parsed > 0 {
			duration = max(duration, parsed)
		}
	}
	if duration <= 0 || math.IsNaN(duration) || math.IsInf(duration, 0) {
		return 0, errors.New("input audio duration could not be determined")
	}
	return duration, nil
}

func validateProbedAudioDuration(duration, minSec, maxSec float64) error {
	if math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 {
		return errors.New("input audio duration is missing or invalid")
	}
	if duration > float64(relaycommon.MaxTaskDurationSeconds) {
		return fmt.Errorf("audio duration %.2fs exceeds maximum %ds", duration, relaycommon.MaxTaskDurationSeconds)
	}
	if (minSec > 0 && duration < minSec) || (maxSec > 0 && duration > maxSec) {
		return fmt.Errorf("audio duration %.2fs is out of range [%.0f, %.0f]", duration, minSec, maxSec)
	}
	return nil
}
