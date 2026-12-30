package system_setting

import (
	"os"
	"strconv"
	"strings"
	"sync"
)

// MobileAuthConfig holds environment-backed settings for SMS OTP login,
// WeChat Open Platform (Web + Mobile App via unionid), and Sign in with Apple.
// All features default to disabled (fail-closed) when unconfigured.
type MobileAuthConfig struct {
	SMSAuthEnabled         bool
	SMSProvider            string
	SMSVolcAccessKey       string
	SMSVolcSecretKey       string
	SMSVolcRegion          string
	SMSVolcEndpoint        string
	SMSVolcAccount         string
	SMSVolcSign            string
	SMSVolcTemplateID      string
	SMSOTPTTLSeconds       int
	SMSTurnstileRequired   bool
	EmailAuthEnabled       bool
	EmailOTPTTLSeconds     int
	EmailTurnstileRequired bool
	WeChatOpenEnabled      bool
	WeChatOpenWebAppID     string
	WeChatOpenWebAppSecret string
	WeChatOpenAppID        string
	WeChatOpenAppSecret    string
	WeChatOpenWebRedirect  string
	WeChatOpenAPIBaseURL   string
	AppleAuthEnabled       bool
	AppleAllowedAudiences  []string
	AppleJWKSURL           string
	GoogleAuthEnabled      bool
	GoogleAllowedAudiences []string
	GoogleJWKSURL          string
}

var (
	mobileAuthOverrideMu sync.RWMutex
	mobileAuthOverride   *MobileAuthConfig
)

// SetMobileAuthConfigOverride replaces env-backed mobile auth settings for tests.
func SetMobileAuthConfigOverride(cfg *MobileAuthConfig) func() {
	mobileAuthOverrideMu.Lock()
	prev := mobileAuthOverride
	if cfg != nil {
		cp := *cfg
		if cfg.AppleAllowedAudiences != nil {
			cp.AppleAllowedAudiences = append([]string(nil), cfg.AppleAllowedAudiences...)
		}
		if cfg.GoogleAllowedAudiences != nil {
			cp.GoogleAllowedAudiences = append([]string(nil), cfg.GoogleAllowedAudiences...)
		}
		mobileAuthOverride = &cp
	} else {
		mobileAuthOverride = nil
	}
	mobileAuthOverrideMu.Unlock()
	return func() {
		mobileAuthOverrideMu.Lock()
		mobileAuthOverride = prev
		mobileAuthOverrideMu.Unlock()
	}
}

func parseMobileAuthBoolEnv(key string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return parsed
}

func envOrDefault(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func splitCSVEnv(key string) []string {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return nil
	}
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func MobileAuthConfigSnapshot() MobileAuthConfig {
	mobileAuthOverrideMu.RLock()
	override := mobileAuthOverride
	mobileAuthOverrideMu.RUnlock()
	if override != nil {
		cp := *override
		if override.AppleAllowedAudiences != nil {
			cp.AppleAllowedAudiences = append([]string(nil), override.AppleAllowedAudiences...)
		}
		if override.GoogleAllowedAudiences != nil {
			cp.GoogleAllowedAudiences = append([]string(nil), override.GoogleAllowedAudiences...)
		}
		return cp
	}

	ttl := 300
	if raw := strings.TrimSpace(os.Getenv("SMS_OTP_TTL_SECONDS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 60 && parsed <= 900 {
			ttl = parsed
		}
	}
	emailTTL := 300
	if raw := strings.TrimSpace(os.Getenv("EMAIL_OTP_TTL_SECONDS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed >= 60 && parsed <= 900 {
			emailTTL = parsed
		}
	}

	return MobileAuthConfig{
		SMSAuthEnabled:         parseMobileAuthBoolEnv("SMS_AUTH_ENABLED", false),
		SMSProvider:            strings.ToLower(envOrDefault("SMS_PROVIDER", "disabled")),
		SMSVolcAccessKey:       strings.TrimSpace(os.Getenv("SMS_VOLC_ACCESS_KEY")),
		SMSVolcSecretKey:       strings.TrimSpace(os.Getenv("SMS_VOLC_SECRET_KEY")),
		SMSVolcRegion:          envOrDefault("SMS_VOLC_REGION", "cn-beijing"),
		SMSVolcEndpoint:        strings.TrimRight(envOrDefault("SMS_VOLC_ENDPOINT", "https://sms.volcengineapi.com"), "/"),
		SMSVolcAccount:         strings.TrimSpace(os.Getenv("SMS_VOLC_ACCOUNT")),
		SMSVolcSign:            strings.TrimSpace(os.Getenv("SMS_VOLC_SIGN")),
		SMSVolcTemplateID:      strings.TrimSpace(os.Getenv("SMS_VOLC_TEMPLATE_ID")),
		SMSOTPTTLSeconds:       ttl,
		SMSTurnstileRequired:   parseMobileAuthBoolEnv("SMS_TURNSTILE_REQUIRED_WEB", true),
		EmailAuthEnabled:       parseMobileAuthBoolEnv("EMAIL_AUTH_ENABLED", false),
		EmailOTPTTLSeconds:     emailTTL,
		EmailTurnstileRequired: parseMobileAuthBoolEnv("EMAIL_TURNSTILE_REQUIRED_WEB", true),
		WeChatOpenEnabled:      parseMobileAuthBoolEnv("WECHAT_OPEN_ENABLED", false),
		WeChatOpenWebAppID:     strings.TrimSpace(os.Getenv("WECHAT_OPEN_WEB_APP_ID")),
		WeChatOpenWebAppSecret: strings.TrimSpace(os.Getenv("WECHAT_OPEN_WEB_APP_SECRET")),
		WeChatOpenAppID:        strings.TrimSpace(os.Getenv("WECHAT_OPEN_APP_ID")),
		WeChatOpenAppSecret:    strings.TrimSpace(os.Getenv("WECHAT_OPEN_APP_SECRET")),
		WeChatOpenWebRedirect:  strings.TrimSpace(os.Getenv("WECHAT_OPEN_WEB_REDIRECT_URI")),
		WeChatOpenAPIBaseURL:   strings.TrimRight(envOrDefault("WECHAT_OPEN_API_BASE_URL", "https://api.weixin.qq.com"), "/"),
		AppleAuthEnabled:       parseMobileAuthBoolEnv("APPLE_AUTH_ENABLED", false),
		AppleAllowedAudiences:  splitCSVEnv("APPLE_AUTH_ALLOWED_AUDIENCES"),
		AppleJWKSURL:           envOrDefault("APPLE_AUTH_JWKS_URL", "https://appleid.apple.com/auth/keys"),
		GoogleAuthEnabled:      parseMobileAuthBoolEnv("GOOGLE_AUTH_ENABLED", false),
		GoogleAllowedAudiences: splitCSVEnv("GOOGLE_AUTH_ALLOWED_AUDIENCES"),
		GoogleJWKSURL:          envOrDefault("GOOGLE_AUTH_JWKS_URL", "https://www.googleapis.com/oauth2/v3/certs"),
	}
}
