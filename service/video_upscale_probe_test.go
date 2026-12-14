package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVideoUpscaleProbeValidateInputMatrix(t *testing.T) {
	tests := []struct {
		name      string
		model     string
		rawJSON   string
		sizeBytes int64
		wantErr   string
		wantW     int
		wantH     int
		wantSDR   bool
	}{
		{
			name:      "gen accepts valid SDR 720p mp4",
			model:     ModelVolcVideoUpscaleGen,
			rawJSON:   `{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":1280,"height":720,"avg_frame_rate":"30/1","color_transfer":"bt709","color_primaries":"bt709","color_space":"bt709"}],"format":{"format_name":"mov,mp4","duration":"10.5"}}`,
			sizeBytes: 1024,
			wantW:     1280,
			wantH:     720,
			wantSDR:   true,
		},
		{
			name:      "gen accepts rotated portrait 1080x1920",
			model:     ModelVolcVideoUpscaleGen,
			rawJSON:   `{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"avg_frame_rate":"24000/1001","side_data_list":[{"side_data_type":"Display Matrix","rotation":90}]}],"format":{"format_name":"mov,mp4","duration":"5.0"}}`,
			sizeBytes: 1024,
			wantW:     1080,
			wantH:     1920,
			wantSDR:   true,
		},
		{
			name:      "gen rejects 2K input exceeding 1080x1920",
			model:     ModelVolcVideoUpscaleGen,
			rawJSON:   `{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":2560,"height":1440,"avg_frame_rate":"30/1"}],"format":{"format_name":"mov,mp4","duration":"5.0"}}`,
			sizeBytes: 1024,
			wantErr:   "outside [360, 1080]",
		},
		{
			name:      "fast accepts 2K input up to 2560x1440",
			model:     ModelVolcVideoUpscaleFast,
			rawJSON:   `{"streams":[{"index":0,"codec_type":"video","codec_name":"hevc","width":2560,"height":1440,"avg_frame_rate":"60/1"}],"format":{"format_name":"matroska,webm","duration":"12.0"}}`,
			sizeBytes: 1024,
			wantW:     2560,
			wantH:     1440,
			wantSDR:   true,
		},
		{
			name:      "standard rejects 359px short edge",
			model:     ModelVolcVideoUpscaleStandard,
			rawJSON:   `{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":640,"height":359,"avg_frame_rate":"30/1"}],"format":{"format_name":"flv","duration":"5.0"}}`,
			sizeBytes: 1024,
			wantErr:   "short edge 359px is outside [360, 1440]",
		},
		{
			name:      "gen rejects PQ HDR10 smpte2084",
			model:     ModelVolcVideoUpscaleGen,
			rawJSON:   `{"streams":[{"index":0,"codec_type":"video","codec_name":"hevc","width":1280,"height":720,"avg_frame_rate":"30/1","color_transfer":"smpte2084","color_primaries":"bt2020"}],"format":{"format_name":"mov,mp4","duration":"5.0"}}`,
			sizeBytes: 1024,
			wantErr:   "must be SDR",
		},
		{
			name:      "gen rejects HLG arib-std-b67",
			model:     ModelVolcVideoUpscaleGen,
			rawJSON:   `{"streams":[{"index":0,"codec_type":"video","codec_name":"hevc","width":1280,"height":720,"avg_frame_rate":"30/1","color_transfer":"arib-std-b67","color_primaries":"bt2020"}],"format":{"format_name":"mov,mp4","duration":"5.0"}}`,
			sizeBytes: 1024,
			wantErr:   "must be SDR",
		},
		{
			name:      "gen rejects Dolby Vision side data",
			model:     ModelVolcVideoUpscaleGen,
			rawJSON:   `{"streams":[{"index":0,"codec_type":"video","codec_name":"hevc","width":1280,"height":720,"avg_frame_rate":"30/1","side_data_list":[{"side_data_type":"DOVI configuration record"}]}],"format":{"format_name":"mov,mp4","duration":"5.0"}}`,
			sizeBytes: 1024,
			wantErr:   "must be SDR",
		},
		{
			name:      "fast allows HDR input because RequireSDR is false",
			model:     ModelVolcVideoUpscaleFast,
			rawJSON:   `{"streams":[{"index":0,"codec_type":"video","codec_name":"hevc","width":1280,"height":720,"avg_frame_rate":"30/1","color_transfer":"smpte2084","color_primaries":"bt2020"}],"format":{"format_name":"mov,mp4","duration":"5.0"}}`,
			sizeBytes: 1024,
			wantW:     1280,
			wantH:     720,
			wantSDR:   false,
		},
		{
			name:      "duration above 600s rejected",
			model:     ModelVolcVideoUpscaleGen,
			rawJSON:   `{"streams":[{"index":0,"codec_type":"video","codec_name":"h264","width":1280,"height":720,"avg_frame_rate":"30/1"}],"format":{"format_name":"mov,mp4","duration":"600.1"}}`,
			sizeBytes: 1024,
			wantErr:   "exceeds 600s limit",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var parsed videoUpscaleFFProbeOutput
			require.NoError(t, common.Unmarshal([]byte(tc.rawJSON), &parsed))
			probe, err := videoUpscaleResultFromFFProbe(parsed)
			require.NoError(t, err)
			probe.SizeBytes = tc.sizeBytes

			spec, ok := VideoUpscaleInputSpecForModel(tc.model)
			require.True(t, ok)
			err = ValidateVideoUpscaleInput(spec, probe)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantW, probe.Width)
			assert.Equal(t, tc.wantH, probe.Height)
			assert.Equal(t, tc.wantSDR, probe.IsSDR)
		})
	}
}

func TestVideoUpscaleProbeSSRFAndSchemeGuards(t *testing.T) {
	ctx := context.Background()

	_, err := ProbeAndValidateVideoUpscaleURL(ctx, ModelVolcVideoUpscaleGen, "http://example.com/a.mp4", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "https")

	_, err = ProbeAndValidateVideoUpscaleURL(ctx, ModelVolcVideoUpscaleGen, "https://user:pass@example.com/a.mp4", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "userinfo")

	_, err = ProbeAndValidateVideoUpscaleURL(ctx, ModelVolcVideoUpscaleGen, "https://127.0.0.1/a.mp4", nil)
	require.Error(t, err)

	_, err = ProbeAndValidateVideoUpscaleURL(ctx, ModelVolcVideoUpscaleGen, "https://localhost/a.mp4", nil)
	require.Error(t, err)

	// Redirect downgrade from https to http must be blocked even with test SSRF bypass.
	httpTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(httpTarget.Close)

	tlsRedirector := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpTarget.URL+"/video.mp4", http.StatusFound)
	}))
	t.Cleanup(tlsRedirector.Close)

	_, err = ProbeAndValidateVideoUpscaleURL(
		WithBypassSSRFForTest(ctx),
		ModelVolcVideoUpscaleGen,
		tlsRedirector.URL+"/start.mp4",
		tlsRedirector.Client(),
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "redirect to non-https scheme is not allowed")
}

func TestVideoUpscaleProbeRealMediaWithFFProbe(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}

	tmpDir := t.TempDir()
	for _, tc := range []struct {
		ext       string
		formatArg string
		codecArg  string
	}{
		{ext: "mp4", formatArg: "mp4", codecArg: "libx264"},
		{ext: "mkv", formatArg: "matroska", codecArg: "libx264"},
		{ext: "ts", formatArg: "mpegts", codecArg: "libx264"},
		{ext: "flv", formatArg: "flv", codecArg: "flv"},
	} {
		t.Run(tc.ext, func(t *testing.T) {
			mediaPath := filepath.Join(tmpDir, "sample."+tc.ext)
			cmd := exec.Command(
				"ffmpeg", "-nostdin", "-v", "error",
				"-f", "lavfi", "-i", "color=c=black:s=640x360:r=25",
				"-t", "2", "-an", "-c:v", tc.codecArg, "-f", tc.formatArg, mediaPath,
			)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, string(out))

			probe, err := ProbeVideoUpscaleFile(context.Background(), mediaPath)
			require.NoError(t, err)
			assert.Equal(t, 640, probe.Width)
			assert.Equal(t, 360, probe.Height)
			assert.InDelta(t, 2.0, probe.Duration, 0.25)
			assert.InDelta(t, 25.0, probe.FrameRate, 0.5)
			assert.True(t, probe.IsSDR)

			spec, ok := VideoUpscaleInputSpecForModel(ModelVolcVideoUpscaleGen)
			require.True(t, ok)
			require.NoError(t, ValidateVideoUpscaleInput(spec, probe))
		})
	}
	_ = dto.VideoUpscaleProbeResult{}
}
