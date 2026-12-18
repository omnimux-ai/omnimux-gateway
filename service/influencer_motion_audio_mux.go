package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
)

const (
	// MotionAudioMuxStatusMuxed marks a depth-motion result muxed with the original reference audio track.
	MotionAudioMuxStatusMuxed = "muxed"
	// MotionAudioMuxStatusStrippedNoRefAudio marks a depth-motion result whose residual upstream audio was stripped because the reference had no audio track.
	MotionAudioMuxStatusStrippedNoRefAudio = "stripped_no_ref_audio"
	// MotionAudioMuxStatusSkippedNoAudio marks a depth-motion result where neither the reference nor upstream video carried an audio track.
	MotionAudioMuxStatusSkippedNoAudio = "skipped_no_audio"
	// MotionAudioMuxStatusDegradedSilent marks a depth-motion result persisted without muxing after reference fetch or ffmpeg retry failed.
	MotionAudioMuxStatusDegradedSilent = "degraded_silent"
)

const motionAudioReferenceFetchTimeout = 60 * time.Second

// InfluencerMotionAudioMuxer replaces or strips audio on a generated depth-motion video
// using the original reference video. Exported as a package variable for deterministic unit tests.
var InfluencerMotionAudioMuxer = muxInfluencerVideoWithReferenceAudio

func muxInfluencerVideoWithReferenceAudio(ctx context.Context, generatedVideo, referenceVideo []byte) ([]byte, string, error) {
	if len(generatedVideo) == 0 || len(referenceVideo) == 0 {
		return nil, "", errors.New("generated video and reference video must not be empty")
	}
	genKind := detectSafeVideoContainer(generatedVideo)
	if genKind == safeVideoContainerUnknown {
		return nil, "", fmt.Errorf("generated video: %w", errUnsupportedVideoContainer)
	}
	refKind := detectSafeVideoContainer(referenceVideo)
	if refKind == safeVideoContainerUnknown {
		return nil, "", fmt.Errorf("reference video: %w", errUnsupportedVideoContainer)
	}
	tmpDir, err := os.MkdirTemp("", "influencer-audio-mux-*")
	if err != nil {
		return nil, "", fmt.Errorf("create temp dir for audio mux: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	genPath := filepath.Join(tmpDir, "generated.mp4")
	refPath := filepath.Join(tmpDir, "reference.mp4")
	outPath := filepath.Join(tmpDir, "output.mp4")
	if err := os.WriteFile(genPath, generatedVideo, 0o600); err != nil {
		return nil, "", fmt.Errorf("write generated video: %w", err)
	}
	if err := os.WriteFile(refPath, referenceVideo, 0o600); err != nil {
		return nil, "", fmt.Errorf("write reference video: %w", err)
	}

	refHasAudio, err := mediaFileHasAudioStream(ctx, refKind, refPath)
	if err != nil {
		return nil, "", fmt.Errorf("probe reference video audio: %w", err)
	}

	if refHasAudio {
		args := []string{"-nostdin", "-hide_banner", "-v", "error", "-y", "-threads", "1", "-max_alloc", "67108864"}
		args = append(args, safeVideoFFmpegPerInputArgs(genKind, genPath)...)
		args = append(args, safeVideoFFmpegPerInputArgs(refKind, refPath)...)
		args = append(args,
			"-map", "0:v:0",
			"-map", "1:a:0",
			"-c:v", "copy",
			"-c:a", "aac", "-b:a", "192k",
			"-af", "apad",
			"-shortest",
			"-movflags", "+faststart",
			outPath,
		)
		if err := runFFmpegMuxCommand(ctx, args...); err != nil {
			return nil, "", err
		}
		outBytes, err := readValidatedMP4File(outPath, MaxTaskArtifactPersistBytes)
		if err != nil {
			return nil, "", err
		}
		return outBytes, MotionAudioMuxStatusMuxed, nil
	}

	genHasAudio, err := mediaFileHasAudioStream(ctx, genKind, genPath)
	if err != nil {
		return nil, "", fmt.Errorf("probe generated video audio: %w", err)
	}
	if !genHasAudio {
		return generatedVideo, MotionAudioMuxStatusSkippedNoAudio, nil
	}

	args := []string{"-nostdin", "-hide_banner", "-v", "error", "-y", "-threads", "1", "-max_alloc", "67108864"}
	args = append(args, safeVideoFFmpegPerInputArgs(genKind, genPath)...)
	args = append(args,
		"-c:v", "copy",
		"-an",
		"-movflags", "+faststart",
		outPath,
	)
	if err := runFFmpegMuxCommand(ctx, args...); err != nil {
		return nil, "", err
	}
	outBytes, err := readValidatedMP4File(outPath, MaxTaskArtifactPersistBytes)
	if err != nil {
		return nil, "", err
	}
	return outBytes, MotionAudioMuxStatusStrippedNoRefAudio, nil
}

func mediaFileHasAudioStream(ctx context.Context, kind safeVideoContainerKind, mediaPath string) (bool, error) {
	args := safeVideoFFprobeArgs(kind, mediaPath, "-select_streams", "a:0", "-show_entries", "stream=codec_type", "-of", "csv=p=0")
	stdout, stderr, err := runBoundedFFmpegOutput(ctx, "ffprobe", args, nil, 4096, 16*1024)
	if err != nil {
		return false, fmt.Errorf("ffprobe failed: %w: %s", err, trimFFmpegStderr(stderr))
	}
	return strings.TrimSpace(string(stdout)) != "", nil
}

func runFFmpegMuxCommand(ctx context.Context, args ...string) error {
	_, stderr, err := runBoundedFFmpegOutput(ctx, "ffmpeg", args, nil, 4096, 16*1024)
	if err != nil {
		return fmt.Errorf("ffmpeg failed: %w: %s", err, trimFFmpegStderr(stderr))
	}
	return nil
}

func readValidatedMP4File(filePath string, maxBytes int64) ([]byte, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open muxed MP4: %w", err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read muxed MP4: %w", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, ErrTaskArtifactTooLarge
	}
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return nil, errors.New("muxed output is not a valid MP4")
	}
	return data, nil
}

func trimFFmpegStderr(value string) string {
	const limit = 240
	trimmed := strings.TrimSpace(value)
	if len(trimmed) > limit {
		return trimmed[:limit]
	}
	return trimmed
}

// ReadFrozenInfluencerReferenceVideo reads a frozen reference video for a task owner.
// Owned frozen records are read directly from storage after path verification; external
// public HTTPS URLs fall back to SSRF-protected fetch bounded by InfluencerVideoMaxBytes.
func ReadFrozenInfluencerReferenceVideo(ctx context.Context, userID int, preparedVideoURL string) ([]byte, error) {
	trimmedURL := strings.TrimSpace(preparedVideoURL)
	if trimmedURL == "" {
		return nil, errors.New("prepared reference video URL is empty")
	}
	driver := storage.GetStorageDriver()
	if model.DB != nil && userID > 0 && driver != nil {
		file, err := model.GetUniqueFileByURL(ctx, trimmedURL)
		if err == nil && file != nil {
			if file.UserId != userID {
				return nil, errors.New("reference video ownership mismatch")
			}
			if file.Status != model.FileStatusActive && file.Status != model.FileStatusUploadPending {
				return nil, errors.New("frozen reference video is no longer active")
			}
			cleanKey := path.Clean(strings.TrimSpace(file.StorageKey))
			if strings.HasPrefix(cleanKey, model.InternalUploadPathInfluencerReferenceFrozen+"/") &&
				path.Dir(cleanKey) == model.InternalUploadPathInfluencerReferenceFrozen {
				reader, _, _, getErr := driver.Get(ctx, cleanKey)
				if getErr != nil {
					return nil, fmt.Errorf("read frozen reference video from storage: %w", getErr)
				}
				defer reader.Close()
				data, readErr := io.ReadAll(io.LimitReader(reader, InfluencerVideoMaxBytes+1))
				if readErr != nil {
					return nil, fmt.Errorf("read frozen reference bytes: %w", readErr)
				}
				if len(data) == 0 || int64(len(data)) > InfluencerVideoMaxBytes {
					return nil, errors.New("frozen reference video is empty or exceeds size limit")
				}
				return data, nil
			}
		}
	}

	if err := influencerReferenceURL(trimmedURL); err != nil {
		return nil, err
	}
	client := NewInfluencerReferenceHTTPClient()
	defer client.CloseIdleConnections()

	fetchCtx, cancel := context.WithTimeout(ctx, motionAudioReferenceFetchTimeout)
	defer cancel()

	fetchClient := *client
	fetchClient.Timeout = motionAudioReferenceFetchTimeout
	fetchClient.Jar = nil
	fetchClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many reference video redirects")
		}
		return influencerReferenceURL(req.URL.String())
	}

	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, trimmedURL, nil)
	if err != nil {
		return nil, fmt.Errorf("reference video request is invalid: %w", err)
	}
	resp, err := fetchClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reference video fetch failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("reference video fetch returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > InfluencerVideoMaxBytes {
		return nil, errors.New("reference video exceeds 200MiB limit")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, InfluencerVideoMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read reference video body: %w", err)
	}
	if len(data) == 0 || int64(len(data)) > InfluencerVideoMaxBytes {
		return nil, errors.New("reference video body is empty or exceeds 200MiB limit")
	}
	return data, nil
}
