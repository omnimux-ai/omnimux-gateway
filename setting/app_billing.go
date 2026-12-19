package setting

import (
	"os"
	"strconv"
	"strings"
	"sync"
)

// fork: app-billing configuration. All defaults are fail-closed so deployments
// without explicit opt-in keep existing Gateway billing behavior unchanged.
type AppBillingConfig struct {
	Enabled                    bool
	AllowGatewayWalletFallback bool
	AppleBundleID              string
	AppleAllowSandbox          bool
	AccountTokenSalt           string
	OnboardingDeviceMaxGrants  int
	AppleIssuerID              string
	AppleKeyID                 string
	ApplePrivateKeyB64         string
}

var (
	appBillingOverrideMu sync.RWMutex
	appBillingOverride   *AppBillingConfig
)

// SetAppBillingConfigOverride overrides env-backed settings for deterministic
// unit tests and returns a cleanup function that restores the previous state.
func SetAppBillingConfigOverride(cfg *AppBillingConfig) func() {
	appBillingOverrideMu.Lock()
	prev := appBillingOverride
	if cfg != nil {
		cp := *cfg
		appBillingOverride = &cp
	} else {
		appBillingOverride = nil
	}
	appBillingOverrideMu.Unlock()
	return func() {
		appBillingOverrideMu.Lock()
		appBillingOverride = prev
		appBillingOverrideMu.Unlock()
	}
}

func currentAppBillingConfig() AppBillingConfig {
	appBillingOverrideMu.RLock()
	override := appBillingOverride
	appBillingOverrideMu.RUnlock()
	if override != nil {
		return *override
	}
	maxGrants := 2
	if raw := strings.TrimSpace(os.Getenv("APP_BILLING_ONBOARDING_DEVICE_MAX_GRANTS")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			maxGrants = parsed
		}
	}
	return AppBillingConfig{
		Enabled:                    parseAppBillingBoolEnv("APP_BILLING_ENABLED", false),
		AllowGatewayWalletFallback: parseAppBillingBoolEnv("APP_BILLING_ALLOW_GATEWAY_WALLET_FALLBACK", true),
		AppleBundleID:              strings.TrimSpace(os.Getenv("APP_BILLING_APPLE_BUNDLE_ID")),
		AppleAllowSandbox:          parseAppBillingBoolEnv("APP_BILLING_APPLE_ALLOW_SANDBOX", false),
		AccountTokenSalt:           strings.TrimSpace(os.Getenv("APP_BILLING_ACCOUNT_TOKEN_SALT")),
		OnboardingDeviceMaxGrants:  maxGrants,
		AppleIssuerID:              strings.TrimSpace(os.Getenv("APP_BILLING_APPLE_ISSUER_ID")),
		AppleKeyID:                 strings.TrimSpace(os.Getenv("APP_BILLING_APPLE_KEY_ID")),
		ApplePrivateKeyB64:         strings.TrimSpace(os.Getenv("APP_BILLING_APPLE_PRIVATE_KEY_B64")),
	}
}

func parseAppBillingBoolEnv(key string, fallback bool) bool {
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

func IsAppBillingEnabled() bool {
	return currentAppBillingConfig().Enabled
}

func AppBillingAllowGatewayWalletFallback() bool {
	return currentAppBillingConfig().AllowGatewayWalletFallback
}

func AppBillingAppleBundleID() string {
	return currentAppBillingConfig().AppleBundleID
}

func AppBillingAppleAllowSandbox() bool {
	return currentAppBillingConfig().AppleAllowSandbox
}

func AppBillingAccountTokenSalt() string {
	return currentAppBillingConfig().AccountTokenSalt
}

func AppBillingOnboardingDeviceMaxGrants() int {
	n := currentAppBillingConfig().OnboardingDeviceMaxGrants
	if n <= 0 {
		return 2
	}
	return n
}
