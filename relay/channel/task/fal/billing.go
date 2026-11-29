package fal

import (
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

func readFalRequestBody(c *gin.Context) map[string]any {
	var body map[string]any
	if c != nil {
		if raw, ok := c.Get("task_request_raw"); ok {
			body, _ = raw.(map[string]any)
		}
		if body == nil && c.Request != nil && c.Request.Body != nil && c.Request.Body != http.NoBody {
			body = map[string]any{}
			_ = common.UnmarshalBodyReusable(c, &body)
		}
	}
	return body
}

// EstimateBilling computes duration-based billing multiplier:
// - 5s duration: 1.0x multiplier
// - 10s duration: 2.0x multiplier
func (a *TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	body := readFalRequestBody(c)
	duration := parseDurationInt(body["duration"])
	if duration >= 10 {
		return map[string]float64{"duration": 2.0}
	}
	return map[string]float64{"duration": 1.0}
}

func (a *TaskAdaptor) ExtractUsageFacts(c *gin.Context, info *relaycommon.RelayInfo) map[string]any {
	facts, err := a.ExtractUsageFactsValidated(c, info)
	if err != nil {
		return nil
	}
	return facts
}

func parseValidatedFalDuration(raw any) (int, error) {
	invalidErr := fmt.Errorf("duration must be between 1 and %d", relaycommon.MaxTaskDurationSeconds)
	switch v := raw.(type) {
	case int:
		if v < 0 || v > relaycommon.MaxTaskDurationSeconds {
			return 0, invalidErr
		}
		return v, nil
	case int64:
		if v < 0 || v > int64(relaycommon.MaxTaskDurationSeconds) {
			return 0, invalidErr
		}
		return int(v), nil
	case uint:
		if v > uint(relaycommon.MaxTaskDurationSeconds) {
			return 0, invalidErr
		}
		return int(v), nil
	case uint64:
		if v > uint64(relaycommon.MaxTaskDurationSeconds) {
			return 0, invalidErr
		}
		return int(v), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v != math.Trunc(v) || v < 0 || v > float64(relaycommon.MaxTaskDurationSeconds) {
			return 0, invalidErr
		}
		return int(v), nil
	case float32:
		fv := float64(v)
		if math.IsNaN(fv) || math.IsInf(fv, 0) || fv != math.Trunc(fv) || fv < 0 || fv > float64(relaycommon.MaxTaskDurationSeconds) {
			return 0, invalidErr
		}
		return int(v), nil
	case string:
		s := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(v)), "s")
		if s == "" {
			return 0, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 || n > relaycommon.MaxTaskDurationSeconds {
			return 0, invalidErr
		}
		return n, nil
	default:
		return 0, invalidErr
	}
}

func (a *TaskAdaptor) ExtractUsageFactsValidated(c *gin.Context, info *relaycommon.RelayInfo) (map[string]any, error) {
	if info == nil {
		return nil, fmt.Errorf("relay info is required")
	}
	body := readFalRequestBody(c)
	duration := 5
	if rawDuration, exists := body["duration"]; exists && rawDuration != nil {
		parsed, err := parseValidatedFalDuration(rawDuration)
		if err != nil {
			return nil, err
		}
		if parsed > 0 {
			duration = parsed
		}
	}
	seconds := 5
	if duration >= 10 {
		seconds = 10
	}
	return map[string]any{"seconds": float64(seconds)}, nil
}

var (
	_ channel.TaskUsageFactsProvider          = (*TaskAdaptor)(nil)
	_ channel.TaskValidatedUsageFactsProvider = (*TaskAdaptor)(nil)
)
