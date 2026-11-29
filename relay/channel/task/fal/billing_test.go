package fal

import (
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseDurationInt(t *testing.T) {
	tests := []struct {
		name     string
		input    any
		expected int
	}{
		{"nil input", nil, 5},
		{"int 5", 5, 5},
		{"int 10", 10, 10},
		{"int64 10", int64(10), 10},
		{"float64 10.0", float64(10.0), 10},
		{"string 5", "5", 5},
		{"string 10", "10", 10},
		{"string 5s", "5s", 5},
		{"string 10s", "10s", 10},
		{"string 10S uppercase", "10S", 10},
		{"invalid string", "invalid", 0}, // strconv.Atoi fails -> returns 0, < 10 -> 5s fallback
		{"boolean", true, 5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseDurationInt(tt.input)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestEstimateBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	adaptor := &TaskAdaptor{}

	t.Run("default duration (5s) gives 1.0x", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
		c.Set("task_request_raw", map[string]any{
			"prompt": "a cinematic video",
		})

		ratios := adaptor.EstimateBilling(c, &relaycommon.RelayInfo{})
		assert.NotNil(t, ratios)
		assert.Equal(t, 1.0, ratios["duration"])
	})

	t.Run("explicit 5s duration gives 1.0x", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
		c.Set("task_request_raw", map[string]any{
			"prompt":   "a cinematic video",
			"duration": 5,
		})

		ratios := adaptor.EstimateBilling(c, &relaycommon.RelayInfo{})
		assert.NotNil(t, ratios)
		assert.Equal(t, 1.0, ratios["duration"])
	})

	t.Run("explicit 10s duration gives 2.0x", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
		c.Set("task_request_raw", map[string]any{
			"prompt":   "a cinematic video",
			"duration": 10,
		})

		ratios := adaptor.EstimateBilling(c, &relaycommon.RelayInfo{})
		assert.NotNil(t, ratios)
		assert.Equal(t, 2.0, ratios["duration"])
	})

	t.Run("string 10s duration gives 2.0x", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
		c.Set("task_request_raw", map[string]any{
			"prompt":   "a cinematic video",
			"duration": "10s",
		})

		ratios := adaptor.EstimateBilling(c, &relaycommon.RelayInfo{})
		assert.NotNil(t, ratios)
		assert.Equal(t, 2.0, ratios["duration"])
	})
}

func TestExtractUsageFactsValidated(t *testing.T) {
	gin.SetMode(gin.TestMode)
	adaptor := &TaskAdaptor{}
	info := &relaycommon.RelayInfo{OriginModelName: "minimax/h3-max"}

	_, err := adaptor.ExtractUsageFactsValidated(nil, nil)
	require.Error(t, err)

	for _, tc := range []struct {
		name        string
		rawBody     map[string]any
		wantSeconds float64
	}{
		{"omitted defaults to 5s", nil, 5},
		{"explicit 5s", map[string]any{"duration": 5}, 5},
		{"explicit 10s", map[string]any{"duration": 10}, 10},
		{"string 10s", map[string]any{"duration": "10s"}, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
			if tc.rawBody != nil {
				c.Set("task_request_raw", tc.rawBody)
			}
			facts, err := adaptor.ExtractUsageFactsValidated(c, info)
			require.NoError(t, err)
			assert.Equal(t, map[string]any{"seconds": tc.wantSeconds}, facts)
		})
	}

	for _, tc := range []struct {
		name     string
		duration any
	}{
		{"negative int", -5},
		{"negative string", "-5s"},
		{"exceeds max duration", relaycommon.MaxTaskDurationSeconds + 1},
		{"wrapped uint64", uint64(18446744073686646784)},
		{"NaN", math.NaN()},
		{"positive Inf", math.Inf(1)},
		{"non-integer float", 5.5},
		{"non-numeric string", "abc"},
		{"boolean", true},
	} {
		t.Run("rejects/"+tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
			c.Set("task_request_raw", map[string]any{"duration": tc.duration})
			_, err := adaptor.ExtractUsageFactsValidated(c, info)
			require.Error(t, err)
		})
	}
}
