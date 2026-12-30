package setting

import (
	"os"
	"strconv"
	"strings"
	"sync"
)

// fork: app-referral configuration. Defaults are fail-closed so deployments
// without explicit opt-in keep mobile referral endpoints disabled.
type AppReferralConfig struct {
	Enabled                bool
	IdentityHashSalt       string
	DefaultBindWindowHours int
	DeviceWindowDays       int
	LandingBaseURL         string
}

var (
	appReferralOverrideMu sync.RWMutex
	appReferralOverride   *AppReferralConfig
)

// SetAppReferralConfigOverride overrides env-backed settings for deterministic
// unit tests and returns a cleanup function that restores the previous state.
func SetAppReferralConfigOverride(cfg *AppReferralConfig) func() {
	appReferralOverrideMu.Lock()
	prev := appReferralOverride
	if cfg != nil {
		cp := *cfg
		appReferralOverride = &cp
	} else {
		appReferralOverride = nil
	}
	appReferralOverrideMu.Unlock()
	return func() {
		appReferralOverrideMu.Lock()
		appReferralOverride = prev
		appReferralOverrideMu.Unlock()
	}
}

func currentAppReferralConfig() AppReferralConfig {
	appReferralOverrideMu.RLock()
	override := appReferralOverride
	appReferralOverrideMu.RUnlock()
	if override != nil {
		return *override
	}
	bindWindowHours := 24
	if raw := strings.TrimSpace(os.Getenv("APP_REFERRAL_BIND_WINDOW_HOURS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			bindWindowHours = parsed
		}
	}
	deviceWindowDays := 30
	if raw := strings.TrimSpace(os.Getenv("APP_REFERRAL_DEVICE_WINDOW_DAYS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			deviceWindowDays = parsed
		}
	}
	landingBaseURL := strings.TrimRight(strings.TrimSpace(os.Getenv("APP_REFERRAL_LANDING_BASE_URL")), "/")
	if landingBaseURL == "" {
		landingBaseURL = "https://xingjingpai.pages.dev"
	}
	return AppReferralConfig{
		Enabled:                parseAppBillingBoolEnv("APP_REFERRAL_ENABLED", false),
		IdentityHashSalt:       strings.TrimSpace(os.Getenv("APP_REFERRAL_IDENTITY_HASH_SALT")),
		DefaultBindWindowHours: bindWindowHours,
		DeviceWindowDays:       deviceWindowDays,
		LandingBaseURL:         landingBaseURL,
	}
}

func IsAppReferralEnabled() bool {
	return currentAppReferralConfig().Enabled
}

// AppReferralIdentityHashSalt returns the dedicated salt when configured, or
// falls back to APP_BILLING_ACCOUNT_TOKEN_SALT so deployments sharing one secret
// still remain HMAC-keyed. An empty return value must fail closed.
func AppReferralIdentityHashSalt() string {
	if salt := strings.TrimSpace(currentAppReferralConfig().IdentityHashSalt); salt != "" {
		return salt
	}
	return AppBillingAccountTokenSalt()
}

func AppReferralDefaultBindWindowHours() int {
	n := currentAppReferralConfig().DefaultBindWindowHours
	if n <= 0 {
		return 24
	}
	return n
}

func AppReferralDeviceWindowDays() int {
	n := currentAppReferralConfig().DeviceWindowDays
	if n <= 0 {
		return 30
	}
	return n
}

func AppReferralLandingBaseURL() string {
	base := strings.TrimRight(strings.TrimSpace(currentAppReferralConfig().LandingBaseURL), "/")
	if base == "" {
		return "https://xingjingpai.pages.dev"
	}
	return base
}
