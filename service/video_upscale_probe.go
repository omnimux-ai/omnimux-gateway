package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
)

const (
	ModelVolcVideoUpscaleGen      = "volc-video-upscale-gen"
	ModelVolcVideoUpscaleStandard = "volc-video-upscale-standard"
	ModelVolcVideoUpscaleFast     = "volc-video-upscale-fast"

	// VideoUpscaleMaxInputBytes bounds server-side preflight downloads so
	// unverified public URLs cannot exhaust disk or worker memory.
	VideoUpscaleMaxInputBytes int64 = 200 * 1024 * 1024
	// VideoUpscaleMaxInputSeconds bounds the pre-enhanced input duration.
	VideoUpscaleMaxInputSeconds float64 = 600

	videoUpscaleProbeFormatWhitelist = "mov,matroska,flv,avi,mpegts,asf"
)

// VideoUpscaleInputSpec declares the verified input bounds for one public video
// enhancement model.
type VideoUpscaleInputSpec struct {
	RequireSDR   bool
	MinShortEdge int
	MaxShortEdge int
	MinLongEdge  int
	MaxLongEdge  int
	MaxBytes     int64
	MaxDuration  float64
}

var videoUpscaleInputSpecs = map[string]VideoUpscaleInputSpec{
	ModelVolcVideoUpscaleGen: {
		RequireSDR:   true,
		MinShortEdge: 360,
		MaxShortEdge: 1080,
		MinLongEdge:  360,
		MaxLongEdge:  1920,
		MaxBytes:     VideoUpscaleMaxInputBytes,
		MaxDuration:  VideoUpscaleMaxInputSeconds,
	},
	ModelVolcVideoUpscaleStandard: {
		RequireSDR:   false,
		MinShortEdge: 360,
		MaxShortEdge: 1440,
		MinLongEdge:  360,
		MaxLongEdge:  2560,
		MaxBytes:     VideoUpscaleMaxInputBytes,
		MaxDuration:  VideoUpscaleMaxInputSeconds,
	},
	ModelVolcVideoUpscaleFast: {
		RequireSDR:   false,
		MinShortEdge: 360,
		MaxShortEdge: 1440,
		MinLongEdge:  360,
		MaxLongEdge:  2560,
		MaxBytes:     VideoUpscaleMaxInputBytes,
		MaxDuration:  VideoUpscaleMaxInputSeconds,
	},
}

// VideoUpscaleInputSpecForModel returns the input validation envelope for the
// specified public video enhancement model ID.
func VideoUpscaleInputSpecForModel(modelID string) (VideoUpscaleInputSpec, bool) {
	spec, ok := videoUpscaleInputSpecs[strings.ToLower(strings.TrimSpace(modelID))]
	return spec, ok
}

type videoUpscaleFFProbeStream struct {
	Index         int    `json:"index"`
	Kind          string `json:"codec_type"`
	Codec         string `json:"codec_name"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	AvgFrameRate  string `json:"avg_frame_rate"`
	RFrameRate    string `json:"r_frame_rate"`
	Duration      string `json:"duration"`
	ColorTransfer string `json:"color_transfer"`
	ColorPrimary  string `json:"color_primaries"`
	ColorSpace    string `json:"color_space"`
	PixFmt        string `json:"pix_fmt"`
	Disposition   struct {
		AttachedPicture int `json:"attached_pic"`
	} `json:"disposition"`
	SideData []struct {
		Type     string `json:"side_data_type"`
		Rotation int    `json:"rotation"`
	} `json:"side_data_list"`
}

type videoUpscaleFFProbeOutput struct {
	Streams []videoUpscaleFFProbeStream `json:"streams"`
	Format  struct {
		Name     string `json:"format_name"`
		Duration string `json:"duration"`
	} `json:"format"`
}

// FetchVideoUpscaleBytes securely downloads a public HTTPS video URL bounded by maxBytes.
func FetchVideoUpscaleBytes(ctx context.Context, rawURL string, maxBytes int64, client *http.Client) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = VideoUpscaleMaxInputBytes
	}
	if err := validateVideoUpscaleURL(ctx, rawURL, client); err != nil {
		return nil, err
	}
	httpClient := buildVideoUpscaleHTTPClient(ctx, client)
	reqCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create video fetch request: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch video_url: %w", err)
	}
	defer CloseResponseBodyGracefully(resp)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("video_url returned status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, fmt.Errorf("input video exceeds %d MiB limit", maxBytes>>20)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read video_url body: %w", err)
	}
	if len(data) == 0 {
		return nil, errors.New("input video is empty")
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("input video exceeds %d MiB limit", maxBytes>>20)
	}
	return data, nil
}

// ProbeAndValidateVideoUpscaleURL securely downloads a public HTTPS video URL,
// inspects its stream headers with ffprobe, and enforces the model's input constraints.
func ProbeAndValidateVideoUpscaleURL(ctx context.Context, modelID, rawURL string, client *http.Client) (dto.VideoUpscaleProbeResult, error) {
	var empty dto.VideoUpscaleProbeResult
	spec, ok := VideoUpscaleInputSpecForModel(modelID)
	if !ok {
		return empty, fmt.Errorf("unsupported video upscale model %q", modelID)
	}
	if err := validateVideoUpscaleURL(ctx, rawURL, client); err != nil {
		return empty, err
	}

	httpClient := buildVideoUpscaleHTTPClient(ctx, client)
	reqCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return empty, fmt.Errorf("failed to create video fetch request: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return empty, fmt.Errorf("failed to fetch video_url: %w", err)
	}
	defer CloseResponseBodyGracefully(resp)

	if resp.StatusCode != http.StatusOK {
		return empty, fmt.Errorf("video_url returned status %d", resp.StatusCode)
	}
	if resp.ContentLength > spec.MaxBytes {
		return empty, fmt.Errorf("input video exceeds %d MiB limit", spec.MaxBytes>>20)
	}

	tempFile, err := os.CreateTemp("", "video-upscale-probe-*")
	if err != nil {
		return empty, ErrInfluencerVideoUnavailable
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)

	written, copyErr := io.Copy(tempFile, io.LimitReader(resp.Body, spec.MaxBytes+1))
	closeErr := tempFile.Close()
	if copyErr != nil {
		return empty, fmt.Errorf("failed to read video_url body: %w", copyErr)
	}
	if closeErr != nil {
		return empty, ErrInfluencerVideoUnavailable
	}
	if written <= 0 {
		return empty, errors.New("input video is empty")
	}
	if written > spec.MaxBytes {
		return empty, fmt.Errorf("input video exceeds %d MiB limit", spec.MaxBytes>>20)
	}

	probe, err := ProbeVideoUpscaleFile(ctx, tempPath)
	if err != nil {
		return empty, err
	}
	probe.SourceURL = rawURL
	if err := ValidateVideoUpscaleInput(spec, probe); err != nil {
		return empty, err
	}
	return probe, nil
}

// ProbeVideoUpscaleFile runs a bounded header-only ffprobe inspection on a local
// video file and derives normalized dimensions, duration, fps, and SDR status.
func ProbeVideoUpscaleFile(parent context.Context, path string) (dto.VideoUpscaleProbeResult, error) {
	var empty dto.VideoUpscaleProbeResult
	if err := parent.Err(); err != nil {
		return empty, err
	}
	select {
	case influencerVideoProbeSlots <- struct{}{}:
		defer func() { <-influencerVideoProbeSlots }()
	default:
		return empty, ErrInfluencerVideoBusy
	}

	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()

	file, err := os.Open(path)
	if err != nil {
		return empty, ErrInfluencerVideoUnavailable
	}
	defer file.Close()

	info, err := file.Stat()
	if err != nil {
		return empty, ErrInfluencerVideoUnavailable
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > VideoUpscaleMaxInputBytes {
		return empty, fmt.Errorf("input video file is invalid or exceeds %d MiB limit", VideoUpscaleMaxInputBytes>>20)
	}

	rawProbe, err := runVideoUpscaleFFProbe(ctx, file)
	if err != nil {
		return empty, err
	}
	probe, err := videoUpscaleResultFromFFProbe(rawProbe)
	if err != nil {
		return empty, err
	}
	probe.SizeBytes = info.Size()
	return probe, nil
}

// ValidateVideoUpscaleInput checks a probed video against a model's published
// input constraints without altering or downgrading parameters.
func ValidateVideoUpscaleInput(spec VideoUpscaleInputSpec, probe dto.VideoUpscaleProbeResult) error {
	if probe.SizeBytes < 0 || (spec.MaxBytes > 0 && probe.SizeBytes > spec.MaxBytes) {
		return fmt.Errorf("input video exceeds %d MiB limit", spec.MaxBytes>>20)
	}
	if math.IsNaN(probe.Duration) || math.IsInf(probe.Duration, 0) || probe.Duration <= 0 {
		return errors.New("input video duration is missing or invalid")
	}
	if spec.MaxDuration > 0 && probe.Duration > spec.MaxDuration {
		return fmt.Errorf("input video duration %.2fs exceeds %.0fs limit", probe.Duration, spec.MaxDuration)
	}
	if probe.Width <= 0 || probe.Height <= 0 {
		return errors.New("input video dimensions are missing or invalid")
	}
	if math.IsNaN(probe.FrameRate) || math.IsInf(probe.FrameRate, 0) || probe.FrameRate <= 0 {
		return errors.New("input video frame rate is missing or invalid")
	}
	shortEdge := min(probe.Width, probe.Height)
	longEdge := max(probe.Width, probe.Height)
	if shortEdge < spec.MinShortEdge || shortEdge > spec.MaxShortEdge {
		return fmt.Errorf("input video short edge %dpx is outside [%d, %d]", shortEdge, spec.MinShortEdge, spec.MaxShortEdge)
	}
	if longEdge < spec.MinLongEdge || longEdge > spec.MaxLongEdge {
		return fmt.Errorf("input video long edge %dpx is outside [%d, %d]", longEdge, spec.MinLongEdge, spec.MaxLongEdge)
	}
	if spec.RequireSDR && !probe.IsSDR {
		return errors.New("input video must be SDR; HDR / Dolby Vision / HLG inputs are not supported by this model")
	}
	return nil
}

func validateVideoUpscaleURL(ctx context.Context, rawURL string, client *http.Client) error {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return errors.New("video_url is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Opaque != "" {
		return errors.New("video_url is invalid")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return errors.New("video_url must use https")
	}
	if u.User != nil {
		return errors.New("userinfo is not allowed in video_url")
	}
	hostname := strings.TrimSpace(u.Hostname())
	if hostname == "" {
		return errors.New("video_url must include a host")
	}

	bypassSSRF, _ := ctx.Value(bypassSSRFForTestKey).(bool)
	if bypassSSRF {
		return nil
	}
	if err := ValidateSSRFProtectedFetchURL(trimmed); err != nil {
		return fmt.Errorf("video_url blocked by security policy: %w", err)
	}
	if ip := net.ParseIP(hostname); ip != nil {
		if isPrivateOrReservedIP(ip) {
			return fmt.Errorf("private or reserved IP is not allowed in video_url: %s", ip.String())
		}
		return nil
	}
	lowerHost := strings.ToLower(hostname)
	if lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") || strings.HasSuffix(lowerHost, ".local") {
		return fmt.Errorf("private host is not allowed in video_url: %s", hostname)
	}
	if client == nil {
		resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		ips, err := net.DefaultResolver.LookupIP(resolveCtx, "ip", hostname)
		if err != nil {
			return fmt.Errorf("failed to resolve video_url host %s: %w", hostname, err)
		}
		if len(ips) == 0 {
			return fmt.Errorf("video_url host %s resolved to no IP addresses", hostname)
		}
		for _, resolvedIP := range ips {
			if isPrivateOrReservedIP(resolvedIP) {
				return fmt.Errorf("private or reserved IP is not allowed in video_url: %s", hostname)
			}
		}
	}
	return nil
}

func buildVideoUpscaleHTTPClient(ctx context.Context, client *http.Client) *http.Client {
	base := client
	if base == nil {
		base = GetSSRFProtectedHTTPClient()
	}
	bypassSSRF, _ := ctx.Value(bypassSSRFForTestKey).(bool)
	clone := *base
	origCheckRedirect := base.CheckRedirect
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !strings.EqualFold(req.URL.Scheme, "https") {
			return errors.New("redirect to non-https scheme is not allowed")
		}
		if req.URL.User != nil {
			return errors.New("redirect with userinfo is not allowed")
		}
		if !bypassSSRF {
			if err := validateVideoUpscaleURL(ctx, req.URL.String(), base); err != nil {
				return err
			}
		}
		if origCheckRedirect != nil {
			return origCheckRedirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &clone
}

func runVideoUpscaleFFProbe(ctx context.Context, file *os.File) (videoUpscaleFFProbeOutput, error) {
	var result videoUpscaleFFProbeOutput
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return result, ErrInfluencerVideoUnavailable
	}
	tool, err := exec.LookPath("ffprobe")
	if err != nil {
		return result, ErrInfluencerVideoUnavailable
	}
	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	args := []string{
		"-v", "warning",
		"-threads", "1",
		"-max_alloc", "16777216",
		"-protocol_whitelist", "cache,pipe",
		"-format_whitelist", videoUpscaleProbeFormatWhitelist,
		"-read_ahead_limit", strconv.FormatInt(VideoUpscaleMaxInputBytes, 10),
		"-enable_drefs", "0",
		"-use_absolute_path", "0",
		"-show_entries", "stream=index,codec_type,codec_name,width,height,avg_frame_rate,r_frame_rate,duration,color_transfer,color_primaries,color_space,pix_fmt:stream_disposition=attached_pic:stream_side_data=side_data_type,rotation:format=duration,format_name",
		"-of", "json",
		"cache:pipe:0",
	}
	command := exec.CommandContext(probeCtx, tool, args...)
	command.Stdin = io.LimitReader(file, VideoUpscaleMaxInputBytes+1)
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
		return result, errors.New("failed to probe input video format or headers")
	}
	if err := common.Unmarshal(stdout.Bytes(), &result); err != nil {
		return result, errors.New("invalid video probe output")
	}
	return result, nil
}

func videoUpscaleResultFromFFProbe(raw videoUpscaleFFProbeOutput) (dto.VideoUpscaleProbeResult, error) {
	var out dto.VideoUpscaleProbeResult
	out.Container = strings.TrimSpace(raw.Format.Name)

	var videoStream *videoUpscaleFFProbeStream
	for i := range raw.Streams {
		stream := &raw.Streams[i]
		if stream.Kind == "video" && stream.Disposition.AttachedPicture == 0 {
			videoStream = stream
			break
		}
	}
	if videoStream == nil {
		return out, errors.New("input media contains no active video stream")
	}

	out.Width = videoStream.Width
	out.Height = videoStream.Height
	for _, side := range videoStream.SideData {
		if side.Rotation%180 != 0 {
			out.Width, out.Height = out.Height, out.Width
		}
	}
	if out.Width <= 0 || out.Height <= 0 {
		return out, errors.New("input video dimensions are missing")
	}

	duration := 0.0
	if raw.Format.Duration != "" {
		if parsed, err := influencerVideoFiniteNumber(raw.Format.Duration); err == nil && parsed > 0 {
			duration = parsed
		}
	}
	if duration <= 0 && videoStream.Duration != "" {
		if parsed, err := influencerVideoFiniteNumber(videoStream.Duration); err == nil && parsed > 0 {
			duration = parsed
		}
	}
	if duration <= 0 {
		return out, errors.New("input video duration could not be determined")
	}
	out.Duration = duration

	fps := parseFFProbeFrameRate(videoStream.AvgFrameRate)
	if fps <= 0 {
		fps = parseFFProbeFrameRate(videoStream.RFrameRate)
	}
	if fps <= 0 {
		return out, errors.New("input video frame rate could not be determined")
	}
	out.FrameRate = fps

	out.ColorTransfer = strings.TrimSpace(videoStream.ColorTransfer)
	out.ColorPrimaries = strings.TrimSpace(videoStream.ColorPrimary)
	out.ColorSpace = strings.TrimSpace(videoStream.ColorSpace)
	out.IsSDR = isVideoStreamSDR(*videoStream)
	return out, nil
}

func parseFFProbeFrameRate(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	numStr, denStr, ok := strings.Cut(raw, "/")
	if !ok {
		v, err := influencerVideoFiniteNumber(raw)
		if err != nil || v <= 0 {
			return 0
		}
		return v
	}
	num, err1 := influencerVideoFiniteNumber(numStr)
	den, err2 := influencerVideoFiniteNumber(denStr)
	if err1 != nil || err2 != nil || den <= 0 || num <= 0 {
		return 0
	}
	fps := num / den
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps <= 0 {
		return 0
	}
	return fps
}

func isVideoStreamSDR(stream videoUpscaleFFProbeStream) bool {
	transfer := strings.ToLower(strings.TrimSpace(stream.ColorTransfer))
	switch transfer {
	case "smpte2084", "arib-std-b67", "smpte428", "smpte428_1", "iec61966-2-4":
		return false
	}
	for _, side := range stream.SideData {
		sideType := strings.ToLower(strings.TrimSpace(side.Type))
		if strings.Contains(sideType, "dovi") ||
			strings.Contains(sideType, "dolby vision") ||
			strings.Contains(sideType, "mastering display") ||
			strings.Contains(sideType, "content light level") {
			return false
		}
	}
	primaries := strings.ToLower(strings.TrimSpace(stream.ColorPrimary))
	if primaries == "bt2020" && transfer != "" &&
		transfer != "bt709" && transfer != "smpte170m" &&
		transfer != "bt470bg" && transfer != "bt470m" &&
		transfer != "bt2020-10" && transfer != "bt2020-12" {
		return false
	}
	return true
}
