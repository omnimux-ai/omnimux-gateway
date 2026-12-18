package service

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func requireFFmpegTools(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
}

func generateTestMP4Bytes(t *testing.T, durationSec float64, freqHz int, withAudio bool) []byte {
	t.Helper()
	tmpDir := t.TempDir()
	outPath := filepath.Join(tmpDir, "sample.mp4")
	args := []string{
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", fmt.Sprintf("color=c=black:s=64x64:r=24:d=%.2f", durationSec),
	}
	if withAudio {
		args = append(args,
			"-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=%d:sample_rate=44100:duration=%.2f", freqHz, durationSec),
			"-c:v", "libx264", "-pix_fmt", "yuv420p",
			"-c:a", "aac", "-b:a", "128k", "-shortest",
		)
	} else {
		args = append(args, "-c:v", "libx264", "-pix_fmt", "yuv420p", "-an")
	}
	args = append(args, outPath)
	cmd := exec.CommandContext(context.Background(), "ffmpeg", args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Run(), "ffmpeg generate sample failed: %s", stderr.String())
	data, err := os.ReadFile(outPath)
	require.NoError(t, err)
	return data
}

func probeMP4StreamCodecs(t *testing.T, mp4Bytes []byte) []string {
	t.Helper()
	tmpPath := filepath.Join(t.TempDir(), "probe.mp4")
	require.NoError(t, os.WriteFile(tmpPath, mp4Bytes, 0o600))
	cmd := exec.CommandContext(
		context.Background(),
		"ffprobe",
		"-v", "error",
		"-show_entries", "stream=codec_name,codec_type",
		"-of", "csv=p=0",
		tmpPath,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	require.NoError(t, cmd.Run(), "ffprobe failed: %s", stderr.String())
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

func TestMuxInfluencerVideoWithReferenceAudio(t *testing.T) {
	requireFFmpegTools(t)

	silentGen := generateTestMP4Bytes(t, 1.0, 0, false)
	noisyGen := generateTestMP4Bytes(t, 1.0, 220, true)
	refLongAudio := generateTestMP4Bytes(t, 1.4, 880, true)
	refShortAudio := generateTestMP4Bytes(t, 0.5, 880, true)
	refNoAudio := generateTestMP4Bytes(t, 1.0, 0, false)

	t.Run("muxes reference audio onto silent and noisy generated outputs", func(t *testing.T) {
		for _, gen := range [][]byte{silentGen, noisyGen} {
			out, status, err := muxInfluencerVideoWithReferenceAudio(context.Background(), gen, refLongAudio)
			require.NoError(t, err)
			assert.Equal(t, MotionAudioMuxStatusMuxed, status)
			codecs := probeMP4StreamCodecs(t, out)
			assert.Equal(t, []string{"h264,video", "aac,audio"}, codecs)
		}
	})

	t.Run("pads shorter reference audio safely with apad", func(t *testing.T) {
		out, status, err := muxInfluencerVideoWithReferenceAudio(context.Background(), noisyGen, refShortAudio)
		require.NoError(t, err)
		assert.Equal(t, MotionAudioMuxStatusMuxed, status)
		codecs := probeMP4StreamCodecs(t, out)
		assert.Equal(t, []string{"h264,video", "aac,audio"}, codecs)
	})

	t.Run("strips residual upstream audio when reference video has no audio track", func(t *testing.T) {
		out, status, err := muxInfluencerVideoWithReferenceAudio(context.Background(), noisyGen, refNoAudio)
		require.NoError(t, err)
		assert.Equal(t, MotionAudioMuxStatusStrippedNoRefAudio, status)
		codecs := probeMP4StreamCodecs(t, out)
		assert.Equal(t, []string{"h264,video"}, codecs)
	})

	t.Run("skips mux when neither reference nor generated video has audio", func(t *testing.T) {
		out, status, err := muxInfluencerVideoWithReferenceAudio(context.Background(), silentGen, refNoAudio)
		require.NoError(t, err)
		assert.Equal(t, MotionAudioMuxStatusSkippedNoAudio, status)
		assert.Equal(t, silentGen, out)
	})

	t.Run("rejects empty inputs", func(t *testing.T) {
		_, _, err := muxInfluencerVideoWithReferenceAudio(context.Background(), nil, refLongAudio)
		require.Error(t, err)
		_, _, err = muxInfluencerVideoWithReferenceAudio(context.Background(), silentGen, nil)
		require.Error(t, err)
	})

	t.Run("rejects HLS playlist and ffconcat payloads", func(t *testing.T) {
		for _, payload := range [][]byte{
			[]byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXTINF:5.0,\nhttp://127.0.0.1/secret\n"),
			[]byte("ffconcat version 1.0\nfile '/etc/passwd'\n"),
		} {
			_, _, err := muxInfluencerVideoWithReferenceAudio(context.Background(), payload, refLongAudio)
			require.ErrorIs(t, err, errUnsupportedVideoContainer)
			_, _, err = muxInfluencerVideoWithReferenceAudio(context.Background(), silentGen, payload)
			require.ErrorIs(t, err, errUnsupportedVideoContainer)
		}
	})
}

func TestReadFrozenInfluencerReferenceVideoStorageAndOwnership(t *testing.T) {
	setupAuthSessionTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.File{}))

	storage.ResetGlobalDriver()
	t.Cleanup(storage.ResetGlobalDriver)
	t.Setenv("FILE_PUBLIC_BASE_URL", "https://files.example")
	local := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(local)

	key := model.InternalUploadPathInfluencerReferenceFrozen + "/ref-owned.mp4"
	wantBytes := []byte("owned-frozen-mp4-bytes")
	publicURL, err := local.Upload(context.Background(), key, wantBytes, "video/mp4")
	require.NoError(t, err)
	require.NoError(t, model.CreateFile(&model.File{
		FileId:     "file_ref_owned",
		UserId:     101,
		FileName:   "ref-owned.mp4",
		StorageKey: key,
		UploadPath: model.InternalUploadPathInfluencerReferenceFrozen,
		FileUrl:    publicURL,
		FileSize:   int64(len(wantBytes)),
		MimeType:   "video/mp4",
		Status:     model.FileStatusActive,
		ExpiresAt:  time.Now().Add(time.Hour),
	}))

	got, err := ReadFrozenInfluencerReferenceVideo(context.Background(), 101, publicURL)
	require.NoError(t, err)
	assert.Equal(t, wantBytes, got)

	_, err = ReadFrozenInfluencerReferenceVideo(context.Background(), 202, publicURL)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ownership")

	inactiveKey := model.InternalUploadPathInfluencerReferenceFrozen + "/ref-inactive.mp4"
	inactiveURL, err := local.Upload(context.Background(), inactiveKey, wantBytes, "video/mp4")
	require.NoError(t, err)
	require.NoError(t, model.CreateFile(&model.File{
		FileId:     "file_ref_inactive",
		UserId:     101,
		FileName:   "ref-inactive.mp4",
		StorageKey: inactiveKey,
		UploadPath: model.InternalUploadPathInfluencerReferenceFrozen,
		FileUrl:    inactiveURL,
		FileSize:   int64(len(wantBytes)),
		MimeType:   "video/mp4",
		Status:     model.FileStatusDeleted,
		ExpiresAt:  time.Now().Add(time.Hour),
	}))
	_, err = ReadFrozenInfluencerReferenceVideo(context.Background(), 101, inactiveURL)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no longer active")
}
