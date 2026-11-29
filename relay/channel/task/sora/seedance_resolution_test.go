package sora

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIs720pResolution(t *testing.T) {
	tests := []struct {
		name     string
		req      relaycommon.TaskSubmitReq
		expected bool
	}{
		{
			name:     "Explicit 720p in Resolution",
			req:      relaycommon.TaskSubmitReq{Resolution: "720p"},
			expected: true,
		},
		{
			name:     "Explicit 720P uppercase",
			req:      relaycommon.TaskSubmitReq{Resolution: "720P"},
			expected: true,
		},
		{
			name:     "Explicit 480p in Resolution",
			req:      relaycommon.TaskSubmitReq{Resolution: "480p"},
			expected: false,
		},
		{
			name:     "Empty resolution",
			req:      relaycommon.TaskSubmitReq{},
			expected: false,
		},
		{
			name:     "720 in size (1280x720)",
			req:      relaycommon.TaskSubmitReq{Size: "1280x720"},
			expected: true,
		},
		{
			name:     "480 in size (640x480)",
			req:      relaycommon.TaskSubmitReq{Size: "640x480"},
			expected: false,
		},
		{
			name:     "Resolution in metadata",
			req:      relaycommon.TaskSubmitReq{Metadata: map[string]any{"resolution": "720p"}},
			expected: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, is720pResolution(tc.req))
		})
	}
}

func TestResolveSeedanceUpstreamModel(t *testing.T) {
	tests := []struct {
		name          string
		upstreamModel string
		originModel   string
		is720p        bool
		want          string
	}{
		// Explicit SKU whose resolution matches the billed resolution passes through.
		{name: "480p request keeps 480p-plus", upstreamModel: "sd-2.5-480p-plus", originModel: "seedance-2-5", is720p: false, want: "sd-2.5-480p-plus"},
		{name: "720p request keeps 720p-plus", upstreamModel: "sd-2.5-720p-plus", originModel: "seedance-2-5", is720p: true, want: "sd-2.5-720p-plus"},
		{name: "720p request keeps 720p-pro", upstreamModel: "sd-2.5-720p-pro", originModel: "seedance-2-5", is720p: true, want: "sd-2.5-720p-pro"},
		{name: "720p request keeps 720p-pro-wen", upstreamModel: "sd-2.5-720p-pro-wen", originModel: "seedance-2-5", is720p: true, want: "sd-2.5-720p-pro-wen"},
		{name: "720p request keeps 720p-pro-ZHB", upstreamModel: "sd-2.5-720p-pro-ZHB", originModel: "seedance-2-5", is720p: true, want: "sd-2.5-720p-pro-ZHB"},
		{name: "720p request keeps 1080p-plus", upstreamModel: "sd-2.5-1080p-plus", originModel: "seedance-2-5", is720p: true, want: "sd-2.5-1080p-plus"},

		// Mismatched resolution is rewritten so upstream renders the billed resolution.
		{name: "720p request rewrites 480p-plus", upstreamModel: "sd-2.5-480p-plus", originModel: "seedance-2-5", is720p: true, want: "sd-2.5-720p-pro"},
		{name: "720p request rewrites 480p-pro", upstreamModel: "sd-2.5-480p-pro", originModel: "seedance-2-5", is720p: true, want: "sd-2.5-720p-pro"},
		{name: "480p request rewrites 720p-pro", upstreamModel: "sd-2.5-720p-pro", originModel: "seedance-2-5", is720p: false, want: "sd-2.5-480p-pro"},
		{name: "480p request rewrites 720p-plus", upstreamModel: "sd-2.5-720p-plus", originModel: "seedance-2-5", is720p: false, want: "sd-2.5-480p-pro"},

		// Bare sd-2.5 (no resolution token) falls back to the pro default.
		{name: "bare sd-2.5 + 480p → 480p-pro", upstreamModel: "sd-2.5", originModel: "seedance-2-5", is720p: false, want: "sd-2.5-480p-pro"},
		{name: "bare sd-2.5 + 720p → 720p-pro", upstreamModel: "sd-2.5", originModel: "seedance-2-5", is720p: true, want: "sd-2.5-720p-pro"},

		// WeiJin-style SKUs lack the `sd-2.5` substring and never enter this branch.
		{name: "WeiJin sd2.5-ca480p untouched on 480p", upstreamModel: "sd2.5-ca480p", originModel: "seedance-2-5", is720p: false, want: "sd2.5-ca480p"},
		{name: "WeiJin sd2.5-ca720p untouched on 720p", upstreamModel: "sd2.5-ca720p", originModel: "seedance-2-5", is720p: true, want: "sd2.5-ca720p"},
		{name: "WeiJin sd2.5-720p-x2 untouched on 720p", upstreamModel: "sd2.5-720p-x2", originModel: "seedance-2-5", is720p: true, want: "sd2.5-720p-x2"},
		{name: "CA Flash 480p SKU untouched on 480p", upstreamModel: "sd2.5-ca-flash-480p", originModel: "seedance-2-5-flash", is720p: false, want: "sd2.5-ca-flash-480p"},
		{name: "CA Flash 720p SKU untouched on 720p", upstreamModel: "sd2.5-ca-flash-720p", originModel: "seedance-2-5-flash", is720p: true, want: "sd2.5-ca-flash-720p"},
		{name: "Fixed 720p Flash SKU untouched on 720p", upstreamModel: "jiuyue-sd25-flash-720p", originModel: "seedance-2-5-flash", is720p: true, want: "jiuyue-sd25-flash-720p"},

		// Seedance 2.0 keeps its historical resolution rewrite.
		{name: "seedace-2.0 480p + 480p req", upstreamModel: "seedace-2.0-480p", originModel: "seedance-2-0", is720p: false, want: "seedace-2.0-480p"},
		{name: "seedace-2.0 480p + 720p req → 720p", upstreamModel: "seedace-2.0-480p", originModel: "seedance-2-0", is720p: true, want: "seedace-2.0-720p"},

		// Unrelated model stays unchanged.
		{name: "sora-2 unchanged", upstreamModel: "sora-2", originModel: "sora-2", is720p: true, want: "sora-2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, resolveSeedanceUpstreamModel(tc.upstreamModel, tc.originModel, tc.is720p))
		})
	}
}

func TestEstimateBillingResolutionMultiplier(t *testing.T) {
	gin.SetMode(gin.TestMode)
	adaptor := &TaskAdaptor{}

	// 1. Seedance 2.5 480p
	w480 := httptest.NewRecorder()
	c480, _ := gin.CreateTestContext(w480)
	c480.Set("task_request", relaycommon.TaskSubmitReq{
		Model:      "seedance-2-5",
		Resolution: "480p",
		Seconds:    "5",
	})
	info480 := &relaycommon.RelayInfo{OriginModelName: "seedance-2-5"}
	ratios480 := adaptor.EstimateBilling(c480, info480)
	assert.Equal(t, float64(5), ratios480["seconds"])
	_, hasRes480 := ratios480["resolution"]
	assert.False(t, hasRes480, "480p should not have extra resolution multiplier")

	// 2. Seedance 2.5 720p
	w720 := httptest.NewRecorder()
	c720, _ := gin.CreateTestContext(w720)
	c720.Set("task_request", relaycommon.TaskSubmitReq{
		Model:      "seedance-2-5",
		Resolution: "720p",
		Seconds:    "5",
	})
	info720 := &relaycommon.RelayInfo{OriginModelName: "seedance-2-5"}
	ratios720 := adaptor.EstimateBilling(c720, info720)
	assert.Equal(t, float64(5), ratios720["seconds"])
	assert.InDelta(t, 1.285714, ratios720["resolution"], 0.0001, "720p should apply 1.285714x resolution multiplier")

	// 3. Seedance 2.0 720p
	w20 := httptest.NewRecorder()
	c20, _ := gin.CreateTestContext(w20)
	c20.Set("task_request", relaycommon.TaskSubmitReq{
		Model:      "seedance-2-0",
		Resolution: "720p",
		Seconds:    "10",
	})
	info20 := &relaycommon.RelayInfo{OriginModelName: "seedance-2-0"}
	ratios20 := adaptor.EstimateBilling(c20, info20)
	assert.Equal(t, float64(10), ratios20["seconds"])
	assert.InDelta(t, 1.555556, ratios20["resolution"], 0.0001, "2.0 720p should apply 1.555556x resolution multiplier")

	// 4. Seedance 2.5 Flash 720p must NOT inherit legacy Seedance 2.5 resolution multiplier
	for _, flashModel := range []string{"seedance-2-5-flash", "seedance-2.5-flash"} {
		wf := httptest.NewRecorder()
		cf, _ := gin.CreateTestContext(wf)
		cf.Set("task_request", relaycommon.TaskSubmitReq{
			Model:      flashModel,
			Resolution: "720p",
			Seconds:    "8",
		})
		ratiosFlash := adaptor.EstimateBilling(cf, &relaycommon.RelayInfo{OriginModelName: flashModel})
		assert.Equal(t, float64(8), ratiosFlash["seconds"], flashModel)
		_, hasResFlash := ratiosFlash["resolution"]
		assert.False(t, hasResFlash, "%s must not inherit legacy 1.285714x multiplier", flashModel)
	}
}

func TestBuildRequestBodySeedanceResolutionRouting(t *testing.T) {
	gin.SetMode(gin.TestMode)
	adaptor := &TaskAdaptor{}

	// Request for 720p
	payload := []byte(`{"model":"seedance-2-5","prompt":"a running cat","resolution":"720p","seconds":"5"}`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewReader(payload))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("task_request", relaycommon.TaskSubmitReq{
		Model:      "seedance-2-5",
		Resolution: "720p",
		Seconds:    "5",
	})

	info := &relaycommon.RelayInfo{
		OriginModelName: "seedance-2-5",
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "sd-2.5-480p-pro",
		},
	}

	reader, err := adaptor.BuildRequestBody(c, info)
	assert.NoError(t, err)

	bodyBytes, err := io.ReadAll(reader)
	assert.NoError(t, err)

	var reqBody map[string]any
	err = common.Unmarshal(bodyBytes, &reqBody)
	assert.NoError(t, err)
	assert.Equal(t, "sd-2.5-720p-pro", reqBody["model"])
	assert.Equal(t, "720p", reqBody["resolution"])
}

func TestExtractUsageFactsValidated_SeedanceAndRemix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	a := &TaskAdaptor{}

	t.Run("explicit seconds resolution and input media", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", relaycommon.TaskSubmitReq{
			Prompt:     "a cat",
			Seconds:    "8",
			Resolution: "720p",
			Size:       "1280x720",
			Image:      "https://example.com/ref.png",
		})
		facts, err := a.ExtractUsageFactsValidated(c, &relaycommon.RelayInfo{OriginModelName: "seedance-2-0"})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{
			"seconds":     float64(8),
			"size":        "1280x720",
			"resolution":  "720p",
			"input_media": "with_input",
		}, facts)
	})

	t.Run("omitted duration defaults to 4s 480p none", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a cat"})
		facts, err := a.ExtractUsageFactsValidated(c, &relaycommon.RelayInfo{OriginModelName: "seedance-2-0"})
		require.NoError(t, err)
		assert.Equal(t, map[string]any{
			"seconds":     float64(4),
			"size":        "720x1280",
			"resolution":  "480p",
			"input_media": "none",
		}, facts)
	})

	for _, tc := range []struct {
		name string
		req  relaycommon.TaskSubmitReq
	}{
		{"negative duration", relaycommon.TaskSubmitReq{Duration: -1}},
		{"oversized seconds", relaycommon.TaskSubmitReq{Seconds: strconv.Itoa(relaycommon.MaxTaskDurationSeconds + 1)}},
	} {
		t.Run("rejects/"+tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Set("task_request", tc.req)
			_, err := a.ExtractUsageFactsValidated(c, &relaycommon.RelayInfo{OriginModelName: "seedance-2-0"})
			require.Error(t, err)
		})
	}

	t.Run("remix preserves origin_task_usage_facts", func(t *testing.T) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("origin_task_usage_facts", map[string]any{
			"seconds":     float64(8),
			"size":        "1280x720",
			"resolution":  "720p",
			"input_media": "with_input",
		})
		info := &relaycommon.RelayInfo{
			OriginModelName: "seedance-2-0",
			TaskRelayInfo:   &relaycommon.TaskRelayInfo{Action: constant.TaskActionRemix},
		}
		facts, err := a.ExtractUsageFactsValidated(c, info)
		require.NoError(t, err)
		assert.Equal(t, map[string]any{
			"seconds":     float64(8),
			"size":        "1280x720",
			"resolution":  "720p",
			"input_media": "with_input",
		}, facts)
	})
}
