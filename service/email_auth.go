package service

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

const (
	emailOTPMaxAttempts   = 5
	emailCooldownSeconds  = 60
	emailHourlyLimit      = 5
	emailDailyLimit       = 10
	emailIPHourlyLimit    = 20
)

var (
	ErrEmailAuthDisabled   = errors.New("email auth is disabled")
	ErrEmailDeliveryFailed = errors.New("email delivery failed")
	ErrEmailRateLimited    = errors.New("too many email requests, please try again later")
	ErrEmailOTPInvalid     = errors.New("verification code is incorrect or has expired")
	ErrEmailOTPFormat      = errors.New("verification code must be 6 digits")
)

type emailChallengePayload struct {
	Email       string `json:"email"`
	Salt        string `json:"salt"`
	CodeHash    string `json:"code_hash"`
	Attempts    int    `json:"attempts"`
	MaxAttempts int    `json:"max_attempts"`
}

type emailSenderFunc func(ctx context.Context, subject, receiver, content string) error

var (
	emailSenderOverrideMu sync.RWMutex
	emailSenderOverride   emailSenderFunc

	emailMemLimitMu sync.Mutex
	emailMemBuckets = make(map[string]smsMemBucket)
)

// SetEmailAuthSenderOverride replaces email OTP delivery for tests.
func SetEmailAuthSenderOverride(fn func(ctx context.Context, subject, receiver, content string) error) func() {
	emailSenderOverrideMu.Lock()
	prev := emailSenderOverride
	emailSenderOverride = fn
	emailSenderOverrideMu.Unlock()
	return func() {
		emailSenderOverrideMu.Lock()
		emailSenderOverride = prev
		emailSenderOverrideMu.Unlock()
	}
}

// ResetEmailRateLimitState clears the in-memory email OTP rate limiter (used in tests).
func ResetEmailRateLimitState() {
	emailMemLimitMu.Lock()
	clear(emailMemBuckets)
	emailMemLimitMu.Unlock()
}

func emailOTPHash(email, salt, code string) string {
	return common.GenerateHMACWithKey(
		[]byte("email-otp-v1:"+common.SessionSecret),
		email+":"+salt+":"+strings.TrimSpace(code),
	)
}

func generateEmailChallengeSalt() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

func allowEmailWindow(ctx context.Context, key string, limit int, window time.Duration) (bool, error) {
	if common.RDB != nil {
		ttlSecs := max(int(window/time.Second), 1)
		res, err := common.RDB.Eval(ctx, smsRateLimitLua, []string{key}, ttlSecs).Int64()
		if err != nil {
			return false, err
		}
		return res <= int64(limit), nil
	}
	now := time.Now()
	emailMemLimitMu.Lock()
	defer emailMemLimitMu.Unlock()
	if len(emailMemBuckets) > 1024 {
		for k, b := range emailMemBuckets {
			if !b.resetAt.After(now) {
				delete(emailMemBuckets, k)
			}
		}
	}
	bucket, ok := emailMemBuckets[key]
	if !ok || !bucket.resetAt.After(now) {
		emailMemBuckets[key] = smsMemBucket{count: 1, resetAt: now.Add(window)}
		return true, nil
	}
	if bucket.count >= limit {
		return false, nil
	}
	bucket.count++
	emailMemBuckets[key] = bucket
	return true, nil
}

func checkEmailRateLimits(ctx context.Context, email, clientIP string) error {
	var checks []struct {
		key    string
		limit  int
		window time.Duration
	}
	// Check per-IP limit before per-email buckets so a throttled IP cannot
	// exhaust a target mailbox's cooldown, hourly, or daily allowance.
	if strings.TrimSpace(clientIP) != "" {
		ipKey := common.GenerateHMACWithKey([]byte("email-ip-v1:"+common.SessionSecret), clientIP)
		checks = append(checks, struct {
			key    string
			limit  int
			window time.Duration
		}{key: "eml:ip:" + ipKey, limit: emailIPHourlyLimit, window: time.Hour})
	}
	emailKey := common.GenerateHMACWithKey([]byte("email-rl-v1:"+common.SessionSecret), email)
	checks = append(checks,
		struct {
			key    string
			limit  int
			window time.Duration
		}{key: "eml:cd:" + emailKey, limit: 1, window: emailCooldownSeconds * time.Second},
		struct {
			key    string
			limit  int
			window time.Duration
		}{key: "eml:eh:" + emailKey, limit: emailHourlyLimit, window: time.Hour},
		struct {
			key    string
			limit  int
			window time.Duration
		}{key: "eml:ed:" + emailKey, limit: emailDailyLimit, window: 24 * time.Hour},
	)
	for _, item := range checks {
		allowed, err := allowEmailWindow(ctx, item.key, item.limit, item.window)
		if err != nil || !allowed {
			return ErrEmailRateLimited
		}
	}
	return nil
}

func dispatchEmailAuthOTP(ctx context.Context, subject, receiver, content string) error {
	emailSenderOverrideMu.RLock()
	override := emailSenderOverride
	emailSenderOverrideMu.RUnlock()
	if override != nil {
		return override(ctx, subject, receiver, content)
	}
	return common.SendEmail(subject, receiver, content)
}

// SendEmailOTP generates a 6-digit OTP, stores only its HMAC in auth_flows,
// enforces cooldown/hourly/daily/IP limits, and dispatches via configured mail delivery.
func SendEmailOTP(ctx context.Context, rawEmail, intent, clientIP string) (challengeToken string, expiresIn int, err error) {
	cfg := system_setting.MobileAuthConfigSnapshot()
	if !cfg.EmailAuthEnabled {
		return "", 0, ErrEmailAuthDisabled
	}
	email, err := ValidateAccountEmail(rawEmail)
	if err != nil {
		return "", 0, err
	}
	if err := checkEmailRateLimits(ctx, email, clientIP); err != nil {
		return "", 0, err
	}
	code, err := generateSixDigitOTP()
	if err != nil {
		return "", 0, err
	}
	salt, err := generateEmailChallengeSalt()
	if err != nil {
		return "", 0, err
	}
	ttlSeconds := cfg.EmailOTPTTLSeconds
	if ttlSeconds < 60 || ttlSeconds > 900 {
		ttlSeconds = 300
	}
	payloadBytes, err := common.Marshal(emailChallengePayload{
		Email:       email,
		Salt:        salt,
		CodeHash:    emailOTPHash(email, salt, code),
		Attempts:    0,
		MaxAttempts: emailOTPMaxAttempts,
	})
	if err != nil {
		return "", 0, err
	}
	token, flow, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   model.AuthFlowPurposeEmailOTP,
		Provider:  model.AuthIdentityProviderEmail,
		Intent:    intent,
		Payload:   string(payloadBytes),
		ExpiresAt: time.Now().Add(time.Duration(ttlSeconds) * time.Second),
	})
	if err != nil {
		return "", 0, err
	}
	ttlMinutes := max((ttlSeconds+59)/60, 1)
	subject := fmt.Sprintf("%s Sign-In Code", common.SystemName)
	content := fmt.Sprintf(
		"<p>Hello,</p><p>Use the verification code below to sign in to %s:</p><p style=\"font-size:24px;font-weight:700;letter-spacing:4px\">%s</p><p>This code expires in %d minutes. If you did not request it, you can ignore this email.</p>",
		html.EscapeString(common.SystemName),
		html.EscapeString(code),
		ttlMinutes,
	)
	if sendErr := dispatchEmailAuthOTP(ctx, subject, email, content); sendErr != nil {
		now := time.Now()
		_ = model.DB.Model(&model.AuthFlow{}).Where("id = ?", flow.Id).Update("consumed_at", now).Error
		return "", 0, fmt.Errorf("%w: %v", ErrEmailDeliveryFailed, sendErr)
	}
	return token, ttlSeconds, nil
}

// VerifyEmailOTP atomically verifies and consumes an email OTP challenge.
// Failed attempts are committed up to MaxAttempts before locking out the challenge.
func VerifyEmailOTP(rawEmail, challengeToken, code, intent string) (string, error) {
	if !system_setting.MobileAuthConfigSnapshot().EmailAuthEnabled {
		return "", ErrEmailAuthDisabled
	}
	email, err := ValidateAccountEmail(rawEmail)
	if err != nil {
		return "", err
	}
	trimmedCode := strings.TrimSpace(code)
	if len(trimmedCode) != 6 {
		return "", ErrEmailOTPFormat
	}
	for _, r := range trimmedCode {
		if r < '0' || r > '9' {
			return "", ErrEmailOTPFormat
		}
	}
	if strings.TrimSpace(challengeToken) == "" {
		return "", ErrEmailOTPInvalid
	}

	err = model.UpdateAuthFlowLocked(
		challengeToken,
		model.AuthFlowMatch{Purpose: model.AuthFlowPurposeEmailOTP},
		func(flow *model.AuthFlow) (map[string]any, error) {
			now := time.Now()
			if flow.ConsumedAt != nil || !flow.ExpiresAt.After(now) || flow.Intent != intent {
				return nil, ErrEmailOTPInvalid
			}
			var payload emailChallengePayload
			if err := common.UnmarshalJsonStr(flow.Payload, &payload); err != nil {
				return nil, ErrEmailOTPInvalid
			}
			maxAttempts := payload.MaxAttempts
			if maxAttempts <= 0 {
				maxAttempts = emailOTPMaxAttempts
			}
			if payload.Attempts >= maxAttempts || subtle.ConstantTimeCompare([]byte(payload.Email), []byte(email)) != 1 {
				return nil, ErrEmailOTPInvalid
			}
			candidateHash := emailOTPHash(email, payload.Salt, trimmedCode)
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
				return updates, ErrEmailOTPInvalid
			}
			return map[string]any{"consumed_at": now}, nil
		},
	)
	if errors.Is(err, model.ErrAuthFlowInvalid) || errors.Is(err, model.ErrAuthFlowExpired) || errors.Is(err, model.ErrAuthFlowConsumed) {
		return "", ErrEmailOTPInvalid
	}
	if err != nil {
		return "", err
	}
	return email, nil
}
