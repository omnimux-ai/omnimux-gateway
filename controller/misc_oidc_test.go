package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetStatusReturnsEffectiveOIDCDisplayName(t *testing.T) {
	settings := system_setting.GetOIDCSettings()
	originalDisplayName := settings.DisplayName
	originalOptionMap := common.OptionMap
	t.Cleanup(func() {
		settings.DisplayName = originalDisplayName
		common.OptionMap = originalOptionMap
	})
	common.OptionMap = map[string]string{}

	tests := []struct {
		name        string
		displayName string
		want        string
	}{
		{
			name:        "custom name is trimmed",
			displayName: "  Acme SSO  ",
			want:        "Acme SSO",
		},
		{
			name:        "whitespace-only name falls back",
			displayName: "   ",
			want:        "OIDC",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			settings.DisplayName = tt.displayName
			response := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(response)
			context.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)

			GetStatus(context)

			var payload struct {
				Success bool           `json:"success"`
				Data    map[string]any `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
			require.True(t, payload.Success)
			assert.Equal(t, tt.want, payload.Data["oidc_display_name"])
		})
	}
}

func TestGetStatusExposesMobileWebAuthFlags(t *testing.T) {
	originalOptionMap := common.OptionMap
	t.Cleanup(func() {
		common.OptionMap = originalOptionMap
	})
	common.OptionMap = map[string]string{}

	tests := []struct {
		name             string
		cfg              system_setting.MobileAuthConfig
		wantSMS          bool
		wantSMSTurnstile bool
		wantWeChatWeb    bool
		forbidden        []string
	}{
		{
			name:             "defaults fail closed",
			cfg:              system_setting.MobileAuthConfig{},
			wantSMS:          false,
			wantSMSTurnstile: false,
			wantWeChatWeb:    false,
		},
		{
			name: "sms enabled without provider credentials fails closed",
			cfg: system_setting.MobileAuthConfig{
				SMSAuthEnabled:       true,
				SMSProvider:          "volcengine",
				SMSTurnstileRequired: true,
			},
			wantSMS:          false,
			wantSMSTurnstile: false,
			wantWeChatWeb:    false,
		},
		{
			name: "sms ready with turnstile required",
			cfg: system_setting.MobileAuthConfig{
				SMSAuthEnabled:       true,
				SMSProvider:          "volcengine",
				SMSVolcAccessKey:     "secret-ak-test",
				SMSVolcSecretKey:     "secret-sk-test",
				SMSVolcAccount:       "acc-test",
				SMSVolcSign:          "sign-test",
				SMSVolcTemplateID:    "tpl-test",
				SMSTurnstileRequired: true,
			},
			wantSMS:          true,
			wantSMSTurnstile: true,
			wantWeChatWeb:    false,
			forbidden:        []string{"secret-ak-test", "secret-sk-test"},
		},
		{
			name: "sms ready with turnstile disabled",
			cfg: system_setting.MobileAuthConfig{
				SMSAuthEnabled:       true,
				SMSProvider:          "volcengine",
				SMSVolcAccessKey:     "secret-ak-test",
				SMSVolcSecretKey:     "secret-sk-test",
				SMSVolcAccount:       "acc-test",
				SMSVolcSign:          "sign-test",
				SMSVolcTemplateID:    "tpl-test",
				SMSTurnstileRequired: false,
			},
			wantSMS:          true,
			wantSMSTurnstile: false,
			wantWeChatWeb:    false,
			forbidden:        []string{"secret-ak-test", "secret-sk-test"},
		},
		{
			name: "wechat open with only mobile app credentials fails closed for web",
			cfg: system_setting.MobileAuthConfig{
				WeChatOpenEnabled:   true,
				WeChatOpenAppID:     "wx-app-id",
				WeChatOpenAppSecret: "wx-app-secret-value",
			},
			wantSMS:          false,
			wantSMSTurnstile: false,
			wantWeChatWeb:    false,
			forbidden:        []string{"wx-app-secret-value"},
		},
		{
			name: "wechat open web ready",
			cfg: system_setting.MobileAuthConfig{
				WeChatOpenEnabled:      true,
				WeChatOpenWebAppID:     "wx-web-id",
				WeChatOpenWebAppSecret: "wx-web-secret-value",
				WeChatOpenWebRedirect:  "https://example.com/oauth/wechat-open",
			},
			wantSMS:          false,
			wantSMSTurnstile: false,
			wantWeChatWeb:    true,
			forbidden:        []string{"wx-web-secret-value"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restore := system_setting.SetMobileAuthConfigOverride(&tt.cfg)
			t.Cleanup(restore)

			response := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(response)
			context.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)

			GetStatus(context)

			rawBody := response.Body.String()
			for _, secret := range tt.forbidden {
				assert.NotContains(t, rawBody, secret)
			}

			var payload struct {
				Success bool           `json:"success"`
				Data    map[string]any `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
			require.True(t, payload.Success)
			assert.Equal(t, tt.wantSMS, payload.Data["sms_auth_enabled"])
			assert.Equal(t, tt.wantSMSTurnstile, payload.Data["sms_turnstile_required"])
			assert.Equal(t, tt.wantWeChatWeb, payload.Data["wechat_open_web_enabled"])
		})
	}
}
