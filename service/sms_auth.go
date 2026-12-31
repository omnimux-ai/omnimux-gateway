package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const (
	smsOTPMaxAttempts     = 5
	smsCooldownSeconds    = 60
	smsPhoneHourlyLimit   = 5
	smsPhoneDailyLimit    = 10
	smsIPHourlyLimit      = 20
	smsVolcService        = "volcSMS"
	smsVolcAPIVersion     = "2020-01-01"
	smsVolcSendAction     = "SendSms"
	smsHTTPRequestTimeout = 10 * time.Second
)

var (
	ErrSMSAuthDisabled   = errors.New("sms auth is disabled")
	ErrSMSProviderFailed = errors.New("sms delivery failed")
	ErrSMSRateLimited    = errors.New("too many sms requests, please try again later")
	ErrSMSOTPInvalid     = errors.New("verification code is incorrect or has expired")
	ErrSMSOTPFormat      = errors.New("verification code must be 6 digits")
)

type SMSProvider interface {
	SendOTP(ctx context.Context, phoneE164, code string, ttlMinutes int) error
}

type smsChallengePayload struct {
	Phone       string `json:"phone"`
	CodeHash    string `json:"code_hash"`
	Attempts    int    `json:"attempts"`
	MaxAttempts int    `json:"max_attempts"`
}

var (
	smsProviderOverrideMu sync.RWMutex
	smsProviderOverride   SMSProvider

	smsMemLimitMu sync.Mutex
	smsMemBuckets = make(map[string]smsMemBucket)
)

type smsMemBucket struct {
	count   int
	resetAt time.Time
}

// SetSMSProviderOverride installs a test SMS provider and returns a cleanup function.
func SetSMSProviderOverride(p SMSProvider) func() {
	smsProviderOverrideMu.Lock()
	prev := smsProviderOverride
	smsProviderOverride = p
	smsProviderOverrideMu.Unlock()
	return func() {
		smsProviderOverrideMu.Lock()
		smsProviderOverride = prev
		smsProviderOverrideMu.Unlock()
	}
}

// ResetSMSRateLimitState clears the in-memory SMS rate limiter (used in tests).
func ResetSMSRateLimitState() {
	smsMemLimitMu.Lock()
	clear(smsMemBuckets)
	smsMemLimitMu.Unlock()
}

func activeSMSProvider(cfg system_setting.MobileAuthConfig) (SMSProvider, error) {
	smsProviderOverrideMu.RLock()
	override := smsProviderOverride
	smsProviderOverrideMu.RUnlock()
	if override != nil {
		return override, nil
	}
	switch cfg.SMSProvider {
	case "volcengine":
		if cfg.SMSVolcAccessKey == "" || cfg.SMSVolcSecretKey == "" || cfg.SMSVolcAccount == "" || cfg.SMSVolcSign == "" || cfg.SMSVolcTemplateID == "" {
			return nil, ErrSMSAuthDisabled
		}
		return &VolcengineSMSProvider{
			AccessKey:  cfg.SMSVolcAccessKey,
			SecretKey:  cfg.SMSVolcSecretKey,
			Region:     cfg.SMSVolcRegion,
			Endpoint:   cfg.SMSVolcEndpoint,
			Account:    cfg.SMSVolcAccount,
			Sign:       cfg.SMSVolcSign,
			TemplateID: cfg.SMSVolcTemplateID,
		}, nil
	default:
		return nil, ErrSMSAuthDisabled
	}
}

// IsSMSAuthReady reports whether SMS OTP authentication is enabled and backed by a configured provider.
func IsSMSAuthReady(cfg system_setting.MobileAuthConfig) bool {
	if !cfg.SMSAuthEnabled {
		return false
	}
	_, err := activeSMSProvider(cfg)
	return err == nil
}

// VolcengineSMSProvider sends OTP codes via Volcengine SMS OpenAPI (HMAC-SHA256 V4 signature).
type VolcengineSMSProvider struct {
	AccessKey  string
	SecretKey  string
	Region     string
	Endpoint   string
	Account    string
	Sign       string
	TemplateID string
	HTTPClient *http.Client
}

type volcSendSMSRequest struct {
	SmsAccount    string `json:"SmsAccount"`
	Sign          string `json:"Sign"`
	TemplateID    string `json:"TemplateID"`
	TemplateParam string `json:"TemplateParam"`
	PhoneNumbers  string `json:"PhoneNumbers"`
}

type volcSendSMSResponse struct {
	ResponseMetadata struct {
		Error *struct {
			Code    string `json:"Code"`
			Message string `json:"Message"`
		} `json:"Error"`
	} `json:"ResponseMetadata"`
}

func (p *VolcengineSMSProvider) SendOTP(ctx context.Context, phoneE164, code string, ttlMinutes int) error {
	paramBytes, err := common.Marshal(map[string]any{
		"code":    code,
		"minutes": ttlMinutes,
	})
	if err != nil {
		return err
	}
	phone := strings.TrimPrefix(phoneE164, "+86")
	if phone == phoneE164 {
		phone = strings.TrimPrefix(phoneE164, "+")
	}
	bodyBytes, err := common.Marshal(volcSendSMSRequest{
		SmsAccount:    p.Account,
		Sign:          p.Sign,
		TemplateID:    p.TemplateID,
		TemplateParam: string(paramBytes),
		PhoneNumbers:  phone,
	})
	if err != nil {
		return err
	}

	baseURL, err := url.Parse(strings.TrimRight(p.Endpoint, "/"))
	if err != nil || baseURL.Host == "" || (baseURL.Scheme != "https" && baseURL.Scheme != "http") {
		return fmt.Errorf("%w: invalid sms endpoint", ErrSMSProviderFailed)
	}
	query := url.Values{}
	query.Set("Action", smsVolcSendAction)
	query.Set("Version", smsVolcAPIVersion)
	baseURL.Path = "/"
	baseURL.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL.String(), bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	region := p.Region
	if region == "" {
		region = "cn-beijing"
	}
	SignVolcengineRequest(req, bodyBytes, p.AccessKey, p.SecretKey, region, smsVolcService, time.Now().UTC())

	client := p.HTTPClient
	if client == nil {
		client = &http.Client{
			Timeout: smsHTTPRequestTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: transport error", ErrSMSProviderFailed)
	}
	defer resp.Body.Close()

	var parsed volcSendSMSResponse
	if err := common.DecodeJson(io.LimitReader(resp.Body, 1<<20), &parsed); err != nil {
		return fmt.Errorf("%w: malformed response", ErrSMSProviderFailed)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || parsed.ResponseMetadata.Error != nil {
		codeStr := ""
		if parsed.ResponseMetadata.Error != nil {
			codeStr = parsed.ResponseMetadata.Error.Code
		}
		return fmt.Errorf("%w: status=%d code=%s", ErrSMSProviderFailed, resp.StatusCode, codeStr)
	}
	return nil
}

// SignVolcengineRequest attaches Volcengine OpenAPI HMAC-SHA256 V4 signature headers.
func SignVolcengineRequest(req *http.Request, body []byte, accessKey, secretKey, region, service string, now time.Time) {
	now = now.UTC()
	xDate := now.Format("20060102T150405Z")
	shortDate := now.Format("20060102")
	sum := sha256.Sum256(body)
	payloadHash := hex.EncodeToString(sum[:])

	host := req.URL.Host
	req.Host = host
	req.Header.Set("X-Date", xDate)
	req.Header.Set("X-Content-Sha256", payloadHash)

	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalQuery := canonicalQueryString(req.URL.Query())
	canonicalHeaders := fmt.Sprintf("content-type:%s\nhost:%s\nx-content-sha256:%s\nx-date:%s\n",
		strings.TrimSpace(req.Header.Get("Content-Type")),
		strings.TrimSpace(host),
		payloadHash,
		xDate,
	)
	signedHeaders := "content-type;host;x-content-sha256;x-date"
	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")
	crHash := sha256.Sum256([]byte(canonicalRequest))
	credentialScope := fmt.Sprintf("%s/%s/%s/request", shortDate, region, service)
	stringToSign := strings.Join([]string{
		"HMAC-SHA256",
		xDate,
		credentialScope,
		hex.EncodeToString(crHash[:]),
	}, "\n")

	kDate := hmacSHA256([]byte(secretKey), shortDate)
	kRegion := hmacSHA256(kDate, region)
	kService := hmacSHA256(kRegion, service)
	kSigning := hmacSHA256(kService, "request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	authHeader := fmt.Sprintf("HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, credentialScope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

func canonicalQueryString(values url.Values) string {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vals := append([]string(nil), values[k]...)
		sort.Strings(vals)
		ek := url.QueryEscape(k)
		for _, v := range vals {
			parts = append(parts, ek+"="+url.QueryEscape(v))
		}
	}
	return strings.Join(parts, "&")
}

func smsOTPHash(code string) string {
	return common.GenerateHMACWithKey([]byte("sms-otp-v1:"+common.SessionSecret), strings.TrimSpace(code))
}

func generateSixDigitOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

const smsRateLimitLua = `
local c = redis.call('INCR', KEYS[1])
if c == 1 or redis.call('TTL', KEYS[1]) < 0 then
  redis.call('EXPIRE', KEYS[1], ARGV[1])
end
return c
`

func allowSMSWindow(ctx context.Context, key string, limit int, window time.Duration) (bool, error) {
	if common.RDB != nil {
		ttlSecs := max(int(window/time.Second), 1)
		res, err := common.RDB.Eval(ctx, smsRateLimitLua, []string{key}, ttlSecs).Int64()
		if err != nil {
			return false, err
		}
		return res <= int64(limit), nil
	}
	now := time.Now()
	smsMemLimitMu.Lock()
	defer smsMemLimitMu.Unlock()
	if len(smsMemBuckets) > 1024 {
		for k, b := range smsMemBuckets {
			if !b.resetAt.After(now) {
				delete(smsMemBuckets, k)
			}
		}
	}
	bucket, ok := smsMemBuckets[key]
	if !ok || !bucket.resetAt.After(now) {
		smsMemBuckets[key] = smsMemBucket{count: 1, resetAt: now.Add(window)}
		return true, nil
	}
	if bucket.count >= limit {
		return false, nil
	}
	bucket.count++
	smsMemBuckets[key] = bucket
	return true, nil
}

func checkSMSRateLimits(ctx context.Context, phoneE164, clientIP string) error {
	phoneKey := common.GenerateHMACWithKey([]byte("sms-rl-v1:"+common.SessionSecret), phoneE164)
	checks := []struct {
		key    string
		limit  int
		window time.Duration
	}{
		{key: "sms:cd:" + phoneKey, limit: 1, window: smsCooldownSeconds * time.Second},
		{key: "sms:ph:" + phoneKey, limit: smsPhoneHourlyLimit, window: time.Hour},
		{key: "sms:pd:" + phoneKey, limit: smsPhoneDailyLimit, window: 24 * time.Hour},
	}
	if strings.TrimSpace(clientIP) != "" {
		ipKey := common.GenerateHMACWithKey([]byte("sms-ip-v1:"+common.SessionSecret), clientIP)
		checks = append(checks, struct {
			key    string
			limit  int
			window time.Duration
		}{key: "sms:ip:" + ipKey, limit: smsIPHourlyLimit, window: time.Hour})
	}
	for _, item := range checks {
		allowed, err := allowSMSWindow(ctx, item.key, item.limit, item.window)
		if err != nil {
			return ErrSMSRateLimited
		}
		if !allowed {
			return ErrSMSRateLimited
		}
	}
	return nil
}

// SendSMSOTP generates a 6-digit OTP, persists only its HMAC in auth_flows,
// enforces cooldown/hourly/daily/IP limits, and dispatches via the active provider.
func SendSMSOTP(ctx context.Context, phoneE164, intent, clientIP string) (challengeToken string, expiresIn int, err error) {
	cfg := system_setting.MobileAuthConfigSnapshot()
	if !cfg.SMSAuthEnabled {
		return "", 0, ErrSMSAuthDisabled
	}
	provider, err := activeSMSProvider(cfg)
	if err != nil {
		return "", 0, err
	}
	if err := checkSMSRateLimits(ctx, phoneE164, clientIP); err != nil {
		return "", 0, err
	}
	code, err := generateSixDigitOTP()
	if err != nil {
		return "", 0, err
	}
	ttlSeconds := cfg.SMSOTPTTLSeconds
	if ttlSeconds < 60 || ttlSeconds > 900 {
		ttlSeconds = 300
	}
	payloadBytes, err := common.Marshal(smsChallengePayload{
		Phone:       phoneE164,
		CodeHash:    smsOTPHash(code),
		Attempts:    0,
		MaxAttempts: smsOTPMaxAttempts,
	})
	if err != nil {
		return "", 0, err
	}
	token, flow, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   model.AuthFlowPurposeSMSOTP,
		Provider:  model.AuthIdentityProviderPhone,
		Intent:    intent,
		Payload:   string(payloadBytes),
		ExpiresAt: time.Now().Add(time.Duration(ttlSeconds) * time.Second),
	})
	if err != nil {
		return "", 0, err
	}
	ttlMinutes := max((ttlSeconds+59)/60, 1)
	if sendErr := provider.SendOTP(ctx, phoneE164, code, ttlMinutes); sendErr != nil {
		now := time.Now()
		_ = model.DB.Model(&model.AuthFlow{}).Where("id = ?", flow.Id).Update("consumed_at", now).Error
		return "", 0, sendErr
	}
	return token, ttlSeconds, nil
}

// VerifySMSOTP atomically verifies and consumes an OTP challenge.
// Failed attempts are committed up to MaxAttempts before locking out the challenge.
func VerifySMSOTP(phoneE164, challengeToken, code, intent string) error {
	if !system_setting.MobileAuthConfigSnapshot().SMSAuthEnabled {
		return ErrSMSAuthDisabled
	}
	trimmedCode := strings.TrimSpace(code)
	if len(trimmedCode) != 6 {
		return ErrSMSOTPFormat
	}
	for _, r := range trimmedCode {
		if r < '0' || r > '9' {
			return ErrSMSOTPFormat
		}
	}
	if strings.TrimSpace(challengeToken) == "" {
		return ErrSMSOTPInvalid
	}

	candidateHash := smsOTPHash(trimmedCode)
	err := model.UpdateAuthFlowLocked(
		challengeToken,
		model.AuthFlowMatch{Purpose: model.AuthFlowPurposeSMSOTP},
		func(flow *model.AuthFlow) (map[string]any, error) {
			now := time.Now()
			if flow.ConsumedAt != nil || !flow.ExpiresAt.After(now) || flow.Intent != intent {
				return nil, ErrSMSOTPInvalid
			}
			var payload smsChallengePayload
			if err := common.UnmarshalJsonStr(flow.Payload, &payload); err != nil {
				return nil, ErrSMSOTPInvalid
			}
			maxAttempts := payload.MaxAttempts
			if maxAttempts <= 0 {
				maxAttempts = smsOTPMaxAttempts
			}
			if payload.Attempts >= maxAttempts || subtle.ConstantTimeCompare([]byte(payload.Phone), []byte(phoneE164)) != 1 {
				return nil, ErrSMSOTPInvalid
			}
			if subtle.ConstantTimeCompare([]byte(payload.CodeHash), []byte(candidateHash)) != 1 {
				payload.Attempts++
				updatedBytes, err := common.Marshal(payload)
				if err != nil {
					return nil, err
				}
				updates := map[string]any{"payload": string(updatedBytes)}
				if payload.Attempts >= maxAttempts {
					updates["consumed_at"] = now
				}
				return updates, ErrSMSOTPInvalid
			}
			return map[string]any{"consumed_at": now}, nil
		},
	)
	if errors.Is(err, model.ErrAuthFlowInvalid) || errors.Is(err, model.ErrAuthFlowExpired) || errors.Is(err, model.ErrAuthFlowConsumed) {
		return ErrSMSOTPInvalid
	}
	return err
}
