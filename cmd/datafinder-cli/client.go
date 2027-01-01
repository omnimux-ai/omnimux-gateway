package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	defaultAPIHost = "https://analytics.volcengineapi.com"

	// dataFinderContextPath is the OpenAPI context-path for DataFinder. The
	// official SDKs prepend it to every data_finder request, and the signed
	// canonical URI must include it.
	dataFinderContextPath = "/datafinder"

	signExpirationSeconds = 300
	maxResponseBytes      = 32 << 20
	requestTimeout        = 60 * time.Second

	envAPIKey    = "DATAFINDER_AK"
	envSecretKey = "DATAFINDER_SK"
	envProjectID = "DATAFINDER_PROJECT_ID"
	envAppID     = "DATAFINDER_APP_ID"
	envAPIHost   = "DATAFINDER_API_HOST"
)

const (
	errCodeOutOfScope      = "OUT_OF_SCOPE"
	errCodeInvalidDate     = "INVALID_DATE"
	errCodeInvalidArgument = "INVALID_ARGUMENT"
	errCodeMissingCreds    = "MISSING_CREDENTIALS"
	errCodeAPIError        = "API_ERROR"
	errCodeNetworkError    = "NETWORK_ERROR"
	errCodeInvalidResponse = "INVALID_RESPONSE"
	errCodeInvalidConfig   = "INVALID_CONFIG"
)

// cliError is the JSON error contract written to stderr. Messages never carry
// AK/SK or Authorization values.
type cliError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *cliError) Error() string {
	return e.Code + ": " + e.Message
}

func newCLIError(code, format string, args ...any) *cliError {
	return &cliError{Code: code, Message: fmt.Sprintf(format, args...)}
}

var numericIDPattern = regexp.MustCompile(`^[0-9]{1,20}$`)

// isNumericID accepts a 1-20 digit decimal string. DataFinder dashboard and
// report IDs are 16-20 digit integers, so they are validated and transported
// as strings and never converted through float64.
func isNumericID(value string) bool {
	return numericIDPattern.MatchString(value)
}

type scope struct {
	projectID string
	appID     string
}

// resolveScope locks every request to the project_id/app_id configured in the
// environment. Flags may repeat those values but never override them.
func resolveScope(getenv func(string) string, projectFlag, appFlag string) (scope, error) {
	projectID := strings.TrimSpace(getenv(envProjectID))
	appID := strings.TrimSpace(getenv(envAppID))
	if projectID == "" || appID == "" {
		return scope{}, newCLIError(errCodeOutOfScope, "%s and %s are required", envProjectID, envAppID)
	}
	if !isNumericID(projectID) || !isNumericID(appID) {
		return scope{}, newCLIError(errCodeOutOfScope, "%s and %s must be numeric IDs", envProjectID, envAppID)
	}
	if projectFlag != projectID || appFlag != appID {
		return scope{}, newCLIError(errCodeOutOfScope, "requested project_id/app_id is outside the configured DataFinder scope")
	}
	return scope{projectID: projectID, appID: appID}, nil
}

// requestPlan is the single source of truth for both --dry-run output and the
// live HTTP request, so the printed plan matches what is actually signed.
type requestPlan struct {
	method    string
	path      string
	query     string
	body      []byte
	appID     string
	projectID string
}

func planMeta(sc scope, kind string) requestPlan {
	return requestPlan{
		method:    http.MethodPost,
		path:      dataFinderContextPath + "/openapi/v1/metadata/" + sc.appID + "/list/" + kind,
		body:      []byte("{}"),
		appID:     sc.appID,
		projectID: sc.projectID,
	}
}

func planDashboards(sc scope) requestPlan {
	return requestPlan{
		method:    http.MethodGet,
		path:      dataFinderContextPath + "/openapi/v1/" + sc.appID + "/dashboards/all",
		appID:     sc.appID,
		projectID: sc.projectID,
	}
}

func planReport(sc scope, reportID string, count int) requestPlan {
	return requestPlan{
		method:    http.MethodGet,
		path:      dataFinderContextPath + "/openapi/v1/" + sc.appID + "/reports/" + reportID,
		query:     "count=" + strconv.Itoa(count),
		appID:     sc.appID,
		projectID: sc.projectID,
	}
}

func planAnalysis(sc scope, body []byte) requestPlan {
	return requestPlan{
		method:    http.MethodPost,
		path:      dataFinderContextPath + "/openapi/v1/analysis",
		body:      body,
		appID:     sc.appID,
		projectID: sc.projectID,
	}
}

func hmacSHA256Hex(key, data string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(data))
	return hex.EncodeToString(mac.Sum(nil))
}

// signDataFinderRequest implements the ak-v1 HMAC-SHA256 scheme shared by the
// official SDKs: the signing key is HMAC(sk, prefix), and the signature is
// HMAC(signingKey, canonicalRequest) with the hex signing key as the key.
func signDataFinderRequest(ak, sk string, unixTimestamp int64, method, canonicalURI, canonicalQuery, body string) string {
	prefix := fmt.Sprintf("ak-v1/%s/%d/%d", ak, unixTimestamp, signExpirationSeconds)
	signingKey := hmacSHA256Hex(sk, prefix)
	canonical := fmt.Sprintf(
		"HTTPMethod:%s\nCanonicalURI:%s\nCanonicalQueryString:%s\nCanonicalBody:%s",
		method, canonicalURI, canonicalQuery, body,
	)
	return prefix + "/" + hmacSHA256Hex(signingKey, canonical)
}

func parseAPIHost(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = defaultAPIHost
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return "", newCLIError(errCodeInvalidConfig, "%s must be an http(s) origin", envAPIHost)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return "", newCLIError(errCodeInvalidConfig, "%s must be an origin without path, query, or credentials", envAPIHost)
	}
	host := parsed.Hostname()
	if parsed.Scheme == "http" && host != "localhost" && !(net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()) {
		return "", newCLIError(errCodeInvalidConfig, "%s must use https except for loopback hosts", envAPIHost)
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}

type dataFinderClient struct {
	ak        string
	sk        string
	projectID string
	appID     string
	baseURL   string
	http      *http.Client
	now       func() time.Time
}

func newDataFinderClient(getenv func(string) string, sc scope) (*dataFinderClient, error) {
	ak := getenv(envAPIKey)
	sk := getenv(envSecretKey)
	if strings.TrimSpace(ak) == "" || strings.TrimSpace(sk) == "" {
		return nil, newCLIError(errCodeMissingCreds, "%s and %s are required for live requests", envAPIKey, envSecretKey)
	}
	baseURL, err := parseAPIHost(getenv(envAPIHost))
	if err != nil {
		return nil, err
	}
	return &dataFinderClient{
		ak:        ak,
		sk:        sk,
		projectID: sc.projectID,
		appID:     sc.appID,
		baseURL:   baseURL,
		http: &http.Client{
			Timeout: requestTimeout,
			// Never replay the signed Authorization header across redirects.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		now: time.Now,
	}, nil
}

type apiEnvelope struct {
	Code    *int            `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

var authorizationPattern = regexp.MustCompile(`ak-v1/[^/\s]+/\d+/\d+/[0-9a-f]+`)

// redact removes credentials from any text that could reach stderr.
func (c *dataFinderClient) redact(text string) string {
	if c.ak != "" {
		text = strings.ReplaceAll(text, c.ak, "***")
	}
	if c.sk != "" {
		text = strings.ReplaceAll(text, c.sk, "***")
	}
	return authorizationPattern.ReplaceAllString(text, "ak-v1/***")
}

func (c *dataFinderClient) send(ctx context.Context, plan requestPlan) (json.RawMessage, error) {
	if plan.appID != c.appID || plan.projectID != c.projectID {
		return nil, newCLIError(errCodeOutOfScope, "request scope does not match configured DataFinder scope")
	}
	target := c.baseURL + plan.path
	if plan.query != "" {
		target += "?" + plan.query
	}

	var bodyReader io.Reader
	if plan.body != nil {
		bodyReader = bytes.NewReader(plan.body)
	}
	req, err := http.NewRequestWithContext(ctx, plan.method, target, bodyReader)
	if err != nil {
		return nil, newCLIError(errCodeNetworkError, "failed to build request: %s", c.redact(err.Error()))
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", signDataFinderRequest(c.ak, c.sk, c.now().Unix(), plan.method, plan.path, plan.query, string(plan.body)))

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, newCLIError(errCodeNetworkError, "request failed: %s", c.redact(err.Error()))
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, newCLIError(errCodeNetworkError, "failed to read response: %s", c.redact(err.Error()))
	}
	if len(raw) > maxResponseBytes {
		return nil, newCLIError(errCodeInvalidResponse, "response exceeds %d bytes", maxResponseBytes)
	}
	return c.parseEnvelope(resp.StatusCode, raw)
}

func (c *dataFinderClient) parseEnvelope(statusCode int, raw []byte) (json.RawMessage, error) {
	envelope := apiEnvelope{}
	decodeErr := common.Unmarshal(raw, &envelope)

	if statusCode < 200 || statusCode >= 300 {
		if decodeErr == nil && envelope.Message != "" {
			codeText := "unknown"
			if envelope.Code != nil {
				codeText = strconv.Itoa(*envelope.Code)
			}
			return nil, newCLIError(errCodeAPIError, "HTTP %d: code %s: %s", statusCode, codeText, c.redact(envelope.Message))
		}
		snippet := strings.TrimSpace(string(raw))
		if len(snippet) > 300 {
			snippet = snippet[:300] + "..."
		}
		return nil, newCLIError(errCodeAPIError, "HTTP %d: %s", statusCode, c.redact(snippet))
	}
	if decodeErr != nil {
		return nil, newCLIError(errCodeInvalidResponse, "response is not valid JSON: %s", c.redact(decodeErr.Error()))
	}
	if envelope.Code == nil {
		return nil, newCLIError(errCodeInvalidResponse, "response is missing the code field")
	}
	if *envelope.Code != 200 {
		return nil, newCLIError(errCodeAPIError, "code %d: %s", *envelope.Code, c.redact(envelope.Message))
	}
	if len(bytes.TrimSpace(envelope.Data)) == 0 {
		return json.RawMessage("null"), nil
	}
	return envelope.Data, nil
}
