package service

import (
	"context"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func buildTestWAV(sampleRate, numSamples int) []byte {
	const (
		numChannels   = 1
		bitsPerSample = 16
	)
	dataSize := numSamples * numChannels * (bitsPerSample / 8)
	buf := make([]byte, 44+dataSize)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], numChannels)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*numChannels*(bitsPerSample/8)))
	binary.LittleEndian.PutUint16(buf[32:34], numChannels*(bitsPerSample/8))
	binary.LittleEndian.PutUint16(buf[34:36], bitsPerSample)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataSize))
	return buf
}

func TestAudioInputProbeFileAndURL(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}

	wav45 := buildTestWAV(8000, 8000*9/2) // 4.5s
	wav20 := buildTestWAV(8000, 8000*2)   // 2.0s

	t.Run("local wav file measures exact duration", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "sample.wav")
		require.NoError(t, os.WriteFile(path, wav45, 0o600))
		dur, err := ProbeAudioInputFile(context.Background(), path, OmniHumanMaxAudioBytes)
		require.NoError(t, err)
		assert.InDelta(t, 4.5, dur, 0.05)
	})

	t.Run("local mp3 file measures duration via seekable file protocol", func(t *testing.T) {
		// 175 MPEG-1 Layer III 128kbps 44.1kHz frames (417 bytes each) ~= 4.57s.
		frame := make([]byte, 417)
		frame[0], frame[1], frame[2], frame[3] = 0xFF, 0xFB, 0x90, 0x00
		mp3Data := make([]byte, 0, len(frame)*175)
		for range 175 {
			mp3Data = append(mp3Data, frame...)
		}
		path := filepath.Join(t.TempDir(), "sample.mp3")
		require.NoError(t, os.WriteFile(path, mp3Data, 0o600))
		dur, err := ProbeAudioInputFile(context.Background(), path, OmniHumanMaxAudioBytes)
		require.NoError(t, err)
		assert.InDelta(t, 4.57, dur, 0.15)
	})

	t.Run("mixed-bitrate mp3 uses conservative packet-summed duration", func(t *testing.T) {
		// First frame 320kbps (1044 bytes) makes naive header estimation underestimate
		// duration vs 200 following 32kbps frames (104 bytes each); total 201 frames ~= 5.25s.
		hi := make([]byte, 1044)
		hi[0], hi[1], hi[2], hi[3] = 0xFF, 0xFB, 0xE0, 0x00
		lo := make([]byte, 104)
		lo[0], lo[1], lo[2], lo[3] = 0xFF, 0xFB, 0x10, 0x00
		mp3Data := make([]byte, 0, len(hi)+len(lo)*200)
		mp3Data = append(mp3Data, hi...)
		for range 200 {
			mp3Data = append(mp3Data, lo...)
		}
		path := filepath.Join(t.TempDir(), "mixed.mp3")
		require.NoError(t, os.WriteFile(path, mp3Data, 0o600))
		dur, err := ProbeAudioInputFile(context.Background(), path, OmniHumanMaxAudioBytes)
		require.NoError(t, err)
		assert.GreaterOrEqual(t, dur, 5.1)
	})

	t.Run("non-audio bytes rejected", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "bad.wav")
		require.NoError(t, os.WriteFile(path, []byte("not an audio file"), 0o600))
		_, err := ProbeAudioInputFile(context.Background(), path, OmniHumanMaxAudioBytes)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MP3 or WAV")
	})

	t.Run("duration parsing enforces format and bounds", func(t *testing.T) {
		var bad audioInputFFProbeOutput
		bad.Format.Name = "mov,mp4"
		bad.Format.Duration = "5.0"
		_, err := audioDurationFromFFProbe(bad)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "MP3 or WAV")

		require.NoError(t, validateProbedAudioDuration(4.0, 4, 300))
		require.NoError(t, validateProbedAudioDuration(300.0, 4, 300))
		require.ErrorContains(t, validateProbedAudioDuration(3.99, 4, 300), "out of range [4, 300]")
		require.ErrorContains(t, validateProbedAudioDuration(300.01, 4, 300), "out of range [4, 300]")
	})

	t.Run("url fetch validates valid audio and rejects out of range or oversize", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/ok.wav":
				w.Header().Set("Content-Type", "audio/wav")
				_, _ = w.Write(wav45)
			case "/short.wav":
				w.Header().Set("Content-Type", "audio/wav")
				_, _ = w.Write(wav20)
			case "/redirect-http":
				http.Redirect(w, r, "http://127.0.0.1/ok.wav", http.StatusFound)
			}
		}))
		defer srv.Close()

		ctx := WithBypassSSRFForTest(context.Background())
		dur, err := ProbeAudioInputURL(ctx, "https://example.test/ok.wav", OmniHumanMaxAudioBytes, 4, 300, &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				clone := req.Clone(req.Context())
				clone.URL.Scheme = "http"
				clone.URL.Host = srv.Listener.Addr().String()
				return http.DefaultTransport.RoundTrip(clone)
			}),
		})
		require.NoError(t, err)
		assert.InDelta(t, 4.5, dur, 0.05)

		_, err = ProbeAudioInputURL(ctx, "https://example.test/short.wav", OmniHumanMaxAudioBytes, 4, 300, &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				clone := req.Clone(req.Context())
				clone.URL.Scheme = "http"
				clone.URL.Host = srv.Listener.Addr().String()
				return http.DefaultTransport.RoundTrip(clone)
			}),
		})
		require.ErrorContains(t, err, "out of range [4, 300]")

		_, err = ProbeAudioInputURL(ctx, "https://example.test/ok.wav", 1024, 4, 300, &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				clone := req.Clone(req.Context())
				clone.URL.Scheme = "http"
				clone.URL.Host = srv.Listener.Addr().String()
				return http.DefaultTransport.RoundTrip(clone)
			}),
		})
		require.ErrorContains(t, err, "exceeds 1024 bytes limit")

		_, err = ProbeAudioInputURL(ctx, "https://example.test/redirect-http", OmniHumanMaxAudioBytes, 4, 300, &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				clone := req.Clone(req.Context())
				clone.URL.Scheme = "http"
				clone.URL.Host = srv.Listener.Addr().String()
				return http.DefaultTransport.RoundTrip(clone)
			}),
		})
		require.ErrorContains(t, err, "non-https")

		redirectPriv := buildVideoUpscaleHTTPClient(context.Background(), &http.Client{})
		privReq, reqErr := http.NewRequest(http.MethodGet, "https://127.0.0.1/private.mp3", nil)
		require.NoError(t, reqErr)
		require.ErrorContains(t, redirectPriv.CheckRedirect(privReq, []*http.Request{privReq}), "private IP address not allowed")
	})

	t.Run("ssrf blocks non-https, localhost, and private ip without bypassing", func(t *testing.T) {
		for _, target := range []string{
			"http://example.com/speech.mp3",
			"https://localhost/speech.mp3",
			"https://127.0.0.1/speech.mp3",
			"https://10.0.0.5/speech.mp3",
			"https://192.168.1.10/speech.mp3",
			"https://user:pass@example.com/speech.mp3",
		} {
			_, err := ProbeAudioInputURL(context.Background(), target, OmniHumanMaxAudioBytes, 4, 300, nil)
			require.Error(t, err, "expected SSRF rejection for %s", target)
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
