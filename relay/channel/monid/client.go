package monid

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

const (
	DefaultBaseURL     = "https://api.monid.ai"
	maxReaderBodyBytes = 4 << 20
	maxSocialBodyBytes = 8 << 20
	maxRetryAfterWait  = 3 * time.Second
)

var validRunIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// RunInput mirrors Monid POST /v1/run input partitions.
type RunInput struct {
	Body        map[string]any    `json:"body,omitempty"`
	QueryParams map[string]any    `json:"queryParams,omitempty"`
	PathParams  map[string]string `json:"pathParams,omitempty"`
}

// RunRequest mirrors the subset of Monid POST /v1/run fields used by this adaptor.
type RunRequest struct {
	Provider string   `json:"provider"`
	Endpoint string   `json:"endpoint"`
	MaxCost  float64  `json:"maxCost,omitempty"`
	Input    RunInput `json:"input"`
}

// RunOptions bounds synchronous wait, follow-up polls, and response size.
type RunOptions struct {
	WaitSec         int
	FollowUpWaitSec int
	MaxFollowUps    int
	MaxBodyBytes    int64
}

// RunResult holds a verified terminal Monid response.
type RunResult struct {
	RunID              string
	Status             string
	ProviderHTTPStatus int
	OutputRaw          []byte
	CostUSD            float64
}

// CallError carries a safe HTTP status code and user-facing message without leaking upstream credentials or wallet internals.
type CallError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *CallError) Error() string {
	return e.Message
}

func newCallError(status int, code, message string) *CallError {
	return &CallError{
		StatusCode: status,
		Code:       code,
		Message:    message,
	}
}

func resolveBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return DefaultBaseURL
	}
	return trimmed
}

func newIdempotencyKey() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("monid-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// ExecuteRun invokes Monid POST /v1/run?output=inline with RFC 7240 Prefer wait,
// performs bounded follow-up polls on 202/in-progress runs, and enforces strict
// terminal + provider HTTP + semantic-envelope + non-empty validation.
func ExecuteRun(ctx context.Context, httpClient *http.Client, baseURL, apiKey string, req RunRequest, opts RunOptions) (*RunResult, *CallError) {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	base := resolveBaseURL(baseURL)
	key := strings.TrimSpace(apiKey)
	if key == "" {
		return nil, newCallError(http.StatusServiceUnavailable, "upstream_unconfigured", "upstream data channel is not configured")
	}
	if opts.WaitSec <= 0 {
		opts.WaitSec = 15
	}
	if opts.FollowUpWaitSec <= 0 {
		opts.FollowUpWaitSec = 8
	}
	if opts.MaxBodyBytes <= 0 {
		opts.MaxBodyBytes = maxSocialBodyBytes
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return nil, newCallError(http.StatusBadRequest, "invalid_request", "failed to encode upstream request")
	}

	runURL := base + "/v1/run?output=inline"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, runURL, bytes.NewReader(payload))
	if err != nil {
		return nil, newCallError(http.StatusBadRequest, "invalid_request", "failed to build upstream request")
	}
	httpReq.Header.Set("Authorization", "Bearer "+key)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Prefer", fmt.Sprintf("wait=%d", opts.WaitSec))
	httpReq.Header.Set("Idempotency-Key", newIdempotencyKey())

	statusCode, respBody, retryAfter, callErr := doMonidHTTP(httpClient, httpReq, opts.MaxBodyBytes)
	if callErr != nil {
		return nil, callErr
	}
	if statusCode != http.StatusOK && statusCode != http.StatusAccepted {
		return nil, mapMonidHTTPError(statusCode, respBody)
	}

	runID := gjson.GetBytes(respBody, "runId").String()
	status := gjson.GetBytes(respBody, "status").String()
	keepPolling := statusCode == http.StatusAccepted || isInProgressStatus(status)

	for polls := 0; keepPolling && polls < opts.MaxFollowUps; polls++ {
		if !validRunIDRe.MatchString(runID) {
			return nil, newCallError(http.StatusBadGateway, "upstream_error", "upstream data service returned invalid run identifier")
		}
		if ctx.Err() != nil {
			return nil, newCallError(http.StatusGatewayTimeout, "upstream_timeout", "upstream data request timed out")
		}
		if statusCode == http.StatusTooManyRequests {
			wait := retryAfter
			if wait <= 0 {
				wait = time.Second
			}
			if err := sleepWithContext(ctx, min(wait, maxRetryAfterWait)); err != nil {
				return nil, newCallError(http.StatusGatewayTimeout, "upstream_timeout", "upstream data request timed out")
			}
		}
		pollURL := fmt.Sprintf("%s/v1/runs/%s?output=inline", base, url.PathEscape(runID))
		pollReq, err := http.NewRequestWithContext(ctx, http.MethodGet, pollURL, nil)
		if err != nil {
			return nil, newCallError(http.StatusBadGateway, "upstream_error", "failed to build upstream poll request")
		}
		pollReq.Header.Set("Authorization", "Bearer "+key)
		pollReq.Header.Set("Accept", "application/json")
		pollReq.Header.Set("Prefer", fmt.Sprintf("wait=%d", opts.FollowUpWaitSec))

		statusCode, respBody, retryAfter, callErr = doMonidHTTP(httpClient, pollReq, opts.MaxBodyBytes)
		if callErr != nil {
			return nil, callErr
		}
		if statusCode == http.StatusTooManyRequests {
			if polls+1 >= opts.MaxFollowUps {
				return nil, mapMonidHTTPError(statusCode, respBody)
			}
			keepPolling = true
			continue
		}
		if statusCode != http.StatusOK && statusCode != http.StatusAccepted {
			return nil, mapMonidHTTPError(statusCode, respBody)
		}
		status = gjson.GetBytes(respBody, "status").String()
		keepPolling = statusCode == http.StatusAccepted || isInProgressStatus(status)
	}

	return validateTerminalRun(runID, status, respBody)
}

func doMonidHTTP(httpClient *http.Client, req *http.Request, maxBodyBytes int64) (int, []byte, time.Duration, *CallError) {
	resp, err := httpClient.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return 0, nil, 0, newCallError(http.StatusGatewayTimeout, "upstream_timeout", "upstream data request timed out")
		}
		return 0, nil, 0, newCallError(http.StatusBadGateway, "upstream_request_failed", "upstream data request failed")
	}
	defer resp.Body.Close()

	limited := io.LimitReader(resp.Body, maxBodyBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		if req.Context().Err() != nil {
			return 0, nil, 0, newCallError(http.StatusGatewayTimeout, "upstream_timeout", "upstream data request timed out")
		}
		return 0, nil, 0, newCallError(http.StatusBadGateway, "upstream_read_failed", "failed to read upstream response")
	}
	if int64(len(body)) > maxBodyBytes {
		return 0, nil, 0, newCallError(http.StatusBadGateway, "upstream_payload_too_large", "upstream response exceeds size limit")
	}

	var retryAfter time.Duration
	if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
		if secs, convErr := strconv.Atoi(ra); convErr == nil && secs > 0 {
			retryAfter = time.Duration(secs) * time.Second
		}
	}
	return resp.StatusCode, body, retryAfter, nil
}

func isInProgressStatus(status string) bool {
	return status == "READY" || status == "RUNNING" || status == "STOPPING"
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func mapMonidHTTPError(statusCode int, body []byte) *CallError {
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusPaymentRequired:
		// Never surface upstream auth, wallet, or billing internals to callers;
		// mark retryable 503 so failover and channel alerts engage cleanly.
		return newCallError(http.StatusServiceUnavailable, "channel_unavailable", "upstream data channel temporarily unavailable")
	case http.StatusTooManyRequests:
		return newCallError(http.StatusTooManyRequests, "rate_limited", "upstream data rate limit exceeded")
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		msg := sanitizeErrorMessage(gjson.GetBytes(body, "message").String(), "invalid request for data endpoint")
		return newCallError(http.StatusBadRequest, "invalid_request", msg)
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return newCallError(http.StatusGatewayTimeout, "upstream_timeout", "upstream data request timed out")
	case http.StatusNotFound:
		return newCallError(http.StatusNotFound, "not_found", "requested resource not found")
	default:
		return newCallError(http.StatusBadGateway, "upstream_error", "upstream data service failed")
	}
}

func validateTerminalRun(runID, status string, respBody []byte) (*RunResult, *CallError) {
	if isInProgressStatus(status) || status == "" {
		return nil, newCallError(http.StatusGatewayTimeout, "upstream_timeout", "upstream data request did not finish in time")
	}
	switch status {
	case "COMPLETED":
	case "BLOCKED":
		return nil, newCallError(http.StatusServiceUnavailable, "channel_unavailable", "upstream data channel temporarily unavailable")
	case "TIMED_OUT":
		return nil, newCallError(http.StatusGatewayTimeout, "upstream_timeout", "upstream data request timed out")
	case "FAILED", "STOPPED":
		return nil, newCallError(http.StatusBadGateway, "upstream_error", "upstream data request failed")
	default:
		return nil, newCallError(http.StatusBadGateway, "upstream_error", "upstream data request returned unexpected status")
	}

	providerHTTP := int(gjson.GetBytes(respBody, "providerResponse.httpStatus").Int())
	if providerHTTP == 0 {
		return nil, newCallError(http.StatusBadGateway, "upstream_error", "upstream provider returned no HTTP status")
	}
	if providerHTTP == http.StatusNotFound {
		return nil, newCallError(http.StatusNotFound, "not_found", "requested resource not found")
	}
	if providerHTTP == http.StatusTooManyRequests {
		return nil, newCallError(http.StatusTooManyRequests, "rate_limited", "upstream data rate limit exceeded")
	}
	if providerHTTP == http.StatusBadRequest || providerHTTP == http.StatusUnprocessableEntity {
		return nil, newCallError(http.StatusBadRequest, "invalid_request", "upstream provider rejected request parameters")
	}
	if providerHTTP == http.StatusServiceUnavailable {
		return nil, newCallError(http.StatusServiceUnavailable, "upstream_unavailable", "upstream data provider temporarily unavailable")
	}
	if providerHTTP < http.StatusOK || providerHTTP >= http.StatusMultipleChoices {
		return nil, newCallError(http.StatusBadGateway, "upstream_error", "upstream data provider failed")
	}

	outputRes := gjson.GetBytes(respBody, "output")
	if !outputRes.Exists() || outputRes.Type == gjson.Null {
		return nil, newCallError(http.StatusBadGateway, "empty_response", "upstream data provider returned empty output")
	}
	outputRaw := bytes.TrimSpace([]byte(outputRes.Raw))
	if len(outputRaw) == 0 || bytes.Equal(outputRaw, []byte("null")) || bytes.Equal(outputRaw, []byte(`""`)) || bytes.Equal(outputRaw, []byte("{}")) {
		return nil, newCallError(http.StatusBadGateway, "empty_response", "upstream data provider returned empty output")
	}

	// Prevent pseudo-200 failures from providers that encode misses inside HTTP 200 JSON bodies.
	if found := gjson.GetBytes(outputRaw, "found"); found.Exists() && found.Type == gjson.False {
		return nil, newCallError(http.StatusNotFound, "not_found", "requested resource not found")
	}
	if success := gjson.GetBytes(outputRaw, "success"); success.Exists() && success.Type == gjson.False {
		return nil, newCallError(http.StatusBadGateway, "upstream_error", "upstream data provider reported failure")
	}

	costUSD := gjson.GetBytes(respBody, "cost.value").Float()
	if costUSD == 0 {
		costUSD = gjson.GetBytes(respBody, "cost.amount.value").Float()
	}

	return &RunResult{
		RunID:              runID,
		Status:             status,
		ProviderHTTPStatus: providerHTTP,
		OutputRaw:          outputRaw,
		CostUSD:            costUSD,
	}, nil
}

func sanitizeErrorMessage(raw, fallback string) string {
	msg := strings.TrimSpace(raw)
	if msg == "" {
		return fallback
	}
	lower := strings.ToLower(msg)
	for _, marker := range []string{"monid_", "api key", "apikey", "x-api-key", "bearer ", "wallet", "balance", "credit", "quota", "workspace", "organization", "billing", "insufficient"} {
		if strings.Contains(lower, marker) {
			return fallback
		}
	}
	runes := []rune(msg)
	if len(runes) > 200 {
		return string(runes[:200])
	}
	return msg
}
