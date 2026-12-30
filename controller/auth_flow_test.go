package controller

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/pkg/analytics"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/fxamacker/cbor/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newSecurityLoginPasskey(t *testing.T, userID int) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	credentialID := sha256.Sum256(elliptic.Marshal(key.Curve, key.X, key.Y))
	publicKey, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1, -2: key.X.FillBytes(make([]byte, 32)), -3: key.Y.FillBytes(make([]byte, 32))})
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.PasskeyCredential{
		UserID: userID, CredentialID: base64.StdEncoding.EncodeToString(credentialID[:]), PublicKey: base64.StdEncoding.EncodeToString(publicKey),
		UserPresent: true, UserVerified: true,
	}).Error)
	return key
}

func beginSecurityLoginPasskey(t *testing.T, parentToken string) (string, string) {
	t.Helper()
	body, err := common.Marshal(map[string]string{"flow_token": parentToken})
	require.NoError(t, err)
	response := securityEnrollmentRequest("POST", "/api/user/login/passkey/begin", string(body), "", service.AuthIdentity{}, LoginPasskeyBegin)
	var result struct {
		Success bool `json:"success"`
		Data    struct {
			FlowToken string `json:"flow_token"`
			Options   struct {
				PublicKey struct {
					Challenge        string `json:"challenge"`
					UserVerification string `json:"userVerification"`
				} `json:"publicKey"`
			} `json:"options"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	require.Equal(t, "required", result.Data.Options.PublicKey.UserVerification)
	return result.Data.FlowToken, result.Data.Options.PublicKey.Challenge
}

func TestSecurityLoginCodeCompletesOnce(t *testing.T) {
	for _, test := range []struct {
		path   string
		backup bool
	}{{"/api/user/login/verify", false}, {"/api/user/login/2fa", false}, {"/api/user/login/verify", true}} {
		t.Run(fmt.Sprintf("%s/backup=%t", test.path, test.backup), func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			factor := &model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
			require.NoError(t, model.DB.Create(factor).Error)
			challenge, err := service.StartLoginVerification(user, "password")
			require.NoError(t, err)
			require.NotNil(t, challenge)
			code, err := totp.GenerateCode(factor.Secret, time.Now())
			require.NoError(t, err)
			if test.backup {
				code = "ABCD-1234"
				hash, err := common.HashBackupCode(code)
				require.NoError(t, err)
				require.NoError(t, model.DB.Create(&model.TwoFABackupCode{UserId: user.Id, CodeHash: hash}).Error)
			}
			body, err := common.Marshal(map[string]string{"flow_token": challenge.FlowToken, "code": code})
			require.NoError(t, err)
			router := gin.New()
			router.POST("/api/user/login/verify", VerifyLogin)
			router.POST("/api/user/login/2fa", Verify2FALogin)
			for attempt := range 2 {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest("POST", test.path, strings.NewReader(string(body))))
				var result securityEnrollmentResponse
				require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
				assert.Equal(t, attempt == 0, result.Success, response.Body.String())
				if attempt == 0 {
					var bundle service.AuthBundle
					require.NoError(t, common.Unmarshal(result.Data, &bundle))
					assert.NotEmpty(t, bundle.AccessToken)
					assert.Equal(t, "password", bundle.Session.LoginMethod)
					assert.NotEmpty(t, response.Header().Values("Set-Cookie"))
				} else {
					assert.Empty(t, response.Header().Values("Set-Cookie"))
				}
			}
			count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
			require.NoError(t, err)
			assert.EqualValues(t, 2, count)
		})
	}
}

func TestSecurityLoginRejectsChangedOrExpiredAuthorization(t *testing.T) {
	for _, change := range []string{"expired", "disabled user", "auth version", "factor removed", "factor locked", "legacy flow", "wrong method", "other purpose"} {
		t.Run(change, func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			factor := &model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
			require.NoError(t, model.DB.Create(factor).Error)
			challenge, err := service.StartLoginVerification(user, "password")
			require.NoError(t, err)
			method := "2fa"
			switch change {
			case "expired":
				require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ?", model.AuthFlowPurposeLoginVerification).Update("expires_at", time.Now().Add(-time.Minute)).Error)
			case "disabled user":
				require.NoError(t, model.DB.Model(user).Update("status", common.UserStatusDisabled).Error)
			case "auth version":
				require.NoError(t, model.DB.Model(user).Update("auth_version", user.AuthVersion+1).Error)
			case "factor removed":
				require.NoError(t, model.DB.Delete(factor).Error)
			case "factor locked":
				require.NoError(t, model.DB.Model(factor).Update("locked_until", time.Now().Add(time.Minute)).Error)
			case "legacy flow":
				require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ?", model.AuthFlowPurposeLoginVerification).Update("purpose", model.AuthFlowPurposeTwoFALogin).Error)
			case "wrong method":
				method = "password"
			case "other purpose":
				require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ?", model.AuthFlowPurposeLoginVerification).Update("purpose", model.AuthFlowPurposeSecurityProof).Error)
			}
			code, err := totp.GenerateCode(factor.Secret, time.Now())
			require.NoError(t, err)
			body, err := common.Marshal(map[string]string{"flow_token": challenge.FlowToken, "code": code, "method": method})
			require.NoError(t, err)
			response := securityEnrollmentRequest("POST", "/api/user/login/verify", string(body), "", service.AuthIdentity{}, VerifyLogin)
			var result securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.False(t, result.Success, change)
			assert.Empty(t, response.Header().Values("Set-Cookie"))
			count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
			require.NoError(t, err)
			assert.EqualValues(t, 1, count)
		})
	}
}

func TestSecurityLoginPasskeyDoesNotRequireAdditionalTwoFA(t *testing.T) {
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprintf("direct=%t", direct), func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			events := captureSignupAnalytics(t)
			key := newSecurityLoginPasskey(t, user.Id)
			require.NoError(t, model.DB.Create(&model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
			for _, verified := range []bool{false, true} {
				var flowToken, challenge, parentToken string
				if direct {
					response := securityEnrollmentRequest("POST", "/api/user/passkey/login/begin", "", "", service.AuthIdentity{}, PasskeyLoginBegin)
					var result struct {
						Data struct {
							FlowToken string `json:"flow_token"`
							Options   struct {
								PublicKey struct {
									Challenge        string `json:"challenge"`
									UserVerification string `json:"userVerification"`
								} `json:"publicKey"`
							} `json:"options"`
						} `json:"data"`
					}
					require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
					require.Equal(t, "required", result.Data.Options.PublicKey.UserVerification)
					flowToken, challenge = result.Data.FlowToken, result.Data.Options.PublicKey.Challenge
				} else {
					pending, err := service.StartLoginVerification(user, "oauth:github")
					require.NoError(t, err)
					parentToken = pending.FlowToken
					flowToken, challenge = beginSecurityLoginPasskey(t, parentToken)
				}
				var assertion map[string]any
				require.NoError(t, common.Unmarshal(securityPasskeyResponse(t, key, challenge, false, 0, verified), &assertion))
				if direct {
					response, ok := assertion["response"].(map[string]any)
					require.True(t, ok)
					response["userHandle"] = base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprint(user.Id)))
				}
				payload := map[string]any{"flow_token": flowToken, "credential": assertion}
				handler, path := PasskeyLoginFinish, "/api/user/passkey/login/finish"
				if !direct {
					payload["flow_token"], payload["passkey_flow_token"] = parentToken, flowToken
					handler, path = LoginPasskeyFinish, "/api/user/login/passkey/finish"
				}
				body, err := common.Marshal(payload)
				require.NoError(t, err)
				router := gin.New()
				router.POST(path, handler)
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest("POST", path, strings.NewReader(string(body))))
				var result securityEnrollmentResponse
				require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
				require.Equal(t, verified, result.Success, response.Body.String())
				if verified {
					var bundle service.AuthBundle
					require.NoError(t, common.Unmarshal(result.Data, &bundle))
					assert.NotEmpty(t, bundle.AccessToken)
				} else {
					assert.Empty(t, response.Header().Values("Set-Cookie"))
				}
			}
			assert.Empty(t, *events)
		})
	}
}

func TestSecurityLoginPasskeyConcurrentCompletionCreatesOneSession(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	key := newSecurityLoginPasskey(t, user.Id)
	pending, err := service.StartLoginVerification(user, "password")
	require.NoError(t, err)
	requests := make([]string, 2)
	for index := range requests {
		token, challenge := beginSecurityLoginPasskey(t, pending.FlowToken)
		body, err := common.Marshal(map[string]any{
			"flow_token": pending.FlowToken, "passkey_flow_token": token,
			"credential": securityPasskeyResponse(t, key, challenge, false, 0),
		})
		require.NoError(t, err)
		requests[index] = string(body)
	}
	start := make(chan struct{})
	responses := make(chan *httptest.ResponseRecorder, 2)
	var workers sync.WaitGroup
	for _, body := range requests {
		workers.Go(func() {
			<-start
			responses <- securityEnrollmentRequest("POST", "/api/user/login/passkey/finish", body, "", service.AuthIdentity{}, LoginPasskeyFinish)
		})
	}
	close(start)
	workers.Wait()
	close(responses)
	successes := 0
	for response := range responses {
		var result securityEnrollmentResponse
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		if result.Success {
			successes++
		}
	}
	assert.Equal(t, 1, successes)
	count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
	require.NoError(t, err)
	assert.EqualValues(t, 2, count)
}

func TestSecurityLoginSessionFailureRollsBackChallengeConsumption(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	key := newSecurityLoginPasskey(t, user.Id)
	pending, err := service.StartLoginVerification(user, "password")
	require.NoError(t, err)
	require.NoError(t, model.DB.Callback().Create().Before("gorm:create").Register("login_session_failure", func(tx *gorm.DB) {
		if tx.Statement.Table == "user_sessions" {
			tx.AddError(errors.New("private session creation failure"))
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Create().Remove("login_session_failure") })
	for _, fail := range []bool{true, false} {
		token, challenge := beginSecurityLoginPasskey(t, pending.FlowToken)
		body, err := common.Marshal(map[string]any{"flow_token": pending.FlowToken, "passkey_flow_token": token, "credential": securityPasskeyResponse(t, key, challenge, false, 0)})
		require.NoError(t, err)
		response := securityEnrollmentRequest("POST", "/api/user/login/passkey/finish", string(body), "", service.AuthIdentity{}, LoginPasskeyFinish)
		var result securityEnrollmentResponse
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		assert.Equal(t, !fail, result.Success, response.Body.String())
		if fail {
			assert.Empty(t, response.Header().Values("Set-Cookie"))
			assert.NotContains(t, response.Body.String(), "private")
			_, err = model.GetAuthFlow(pending.FlowToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeLoginVerification})
			require.NoError(t, err, "a failed session transaction must leave the parent challenge usable")
			require.NoError(t, model.DB.Callback().Create().Remove("login_session_failure"))
		}
	}
	count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
	require.NoError(t, err)
	assert.EqualValues(t, 2, count)
}

func TestSecurityLoginFactorStateDoesNotAddPasswordLoginQueries(t *testing.T) {
	user, _ := setupSecurityEnrollmentTest(t)
	newSecurityLoginPasskey(t, user.Id)
	previousPasswordLogin := common.PasswordLoginEnabled
	common.PasswordLoginEnabled = true
	t.Cleanup(func() { common.PasswordLoginEnabled = previousPasswordLogin })
	queries := 0
	require.NoError(t, model.DB.Callback().Query().After("gorm:query").Register("login_query_count", func(tx *gorm.DB) {
		if !tx.DryRun {
			queries++
		}
	}))
	t.Cleanup(func() { _ = model.DB.Callback().Query().Remove("login_query_count") })
	state, err := model.GetUserVerificationState(user.Id)
	require.NoError(t, err)
	assert.True(t, state.HasPassword)
	assert.True(t, state.HasPasskey)
	assert.False(t, state.HasTwoFA)
	assert.Equal(t, 1, queries, "factor availability must be one database round trip")
	queries = 0
	response := securityEnrollmentRequest("POST", "/api/user/login", `{"username":"enrollment-user","password":"enrollment-password"}`, "", service.AuthIdentity{}, Login)
	assert.Contains(t, response.Body.String(), `"require_verification":true`)
	assert.Equal(t, 2, queries, "only the existing credential lookup and the replacement factor-state lookup run before the challenge")
}

type boundLoginOAuthProvider struct {
	authFlowTestOAuthProvider
	userID int
}

func (*boundLoginOAuthProvider) IsUserIDTaken(string) bool    { return true }
func (*boundLoginOAuthProvider) ProviderUserIDColumn() string { return "github_id" }
func (provider *boundLoginOAuthProvider) FillUserByProviderID(user *model.User, _ string) error {
	return model.DB.First(user, provider.userID).Error
}

func captureSignupAnalytics(t *testing.T) *[]analytics.Event {
	t.Helper()
	previous := trackSignupEvent
	events := []analytics.Event{}
	trackSignupEvent = func(event analytics.Event) {
		require.NoError(t, model.DB.First(&model.User{}, event.UserID).Error, "signup must see a committed user")
		events = append(events, event)
	}
	t.Cleanup(func() { trackSignupEvent = previous })
	return &events
}

func TestSelfServiceSignupAnalytics(t *testing.T) {
	tests := []struct {
		method  string
		verb    string
		path    string
		body    string
		handler gin.HandlerFunc
	}{
		{method: "password", verb: http.MethodPost, path: "/api/user/register", body: `{"username":"new-signup","password":"test-signup-password"}`, handler: Register},
		{method: "wechat", verb: http.MethodGet, path: "/api/oauth/wechat?code=wechat-code", handler: WeChatAuth},
	}

	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			_, _ = setupSecurityEnrollmentTest(t)
			events := captureSignupAnalytics(t)
			register, password, verify, generate := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, constant.GenerateDefaultToken
			common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, constant.GenerateDefaultToken = true, true, false, false
			t.Cleanup(func() {
				common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, constant.GenerateDefaultToken = register, password, verify, generate
			})
			if tt.method == "wechat" {
				upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
					_, _ = writer.Write([]byte(`{"success":true,"data":"new-wechat-subject"}`))
				}))
				t.Cleanup(upstream.Close)
				enabled, address := common.WeChatAuthEnabled, common.WeChatServerAddress
				common.WeChatAuthEnabled, common.WeChatServerAddress = true, upstream.URL
				t.Cleanup(func() { common.WeChatAuthEnabled, common.WeChatServerAddress = enabled, address })
			}
			request := func() *httptest.ResponseRecorder {
				return securityEnrollmentRequest(tt.verb, tt.path, tt.body, "", service.AuthIdentity{}, func(c *gin.Context) {
					c.Request.Header.Set("User-Agent", "ignored-browser")
					c.Request.Header.Set("Referer", "https://source.example.net/register?code=private#private")
					if tt.method != "wechat" {
						c.Request.Header.Set("X-OmniMux-Device-Id", "A0000000-0000-4000-8000-000000000001")
						c.Request.Header.Set("X-OmniMux-App-Version", "v1.2.3-beta.1+build.7")
					}
					tt.handler(c)
				})
			}

			require.NoError(t, model.DB.Callback().Create().After("gorm:create").Register("analytics_signup_rollback", func(tx *gorm.DB) {
				if tx.Statement.Table == "users" {
					tx.AddError(errors.New("test rollback"))
				}
			}))
			t.Cleanup(func() { _ = model.DB.Callback().Create().Remove("analytics_signup_rollback") })
			request()
			assert.Empty(t, *events)
			require.NoError(t, model.DB.Callback().Create().Remove("analytics_signup_rollback"))

			response := request()
			var result securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success, response.Body.String())
			require.Len(t, *events, 1)
			event := (*events)[0]
			require.NoError(t, model.DB.First(&model.User{}, event.UserID).Error)
			assert.Equal(t, analytics.EventSignUpSuccess, event.Name)
			assert.Equal(t, tt.method, event.Data["method"])
			assert.Equal(t, "source.example.net/register", event.Data["referrer"])
			if tt.method == "wechat" {
				assert.Equal(t, "", event.Data["device_id"])
				assert.Equal(t, "", event.Data["app_version"])
			} else {
				assert.Equal(t, "A0000000-0000-4000-8000-000000000001", event.Data["device_id"])
				assert.Equal(t, "v1.2.3-beta.1+build.7", event.Data["app_version"])
			}
			request()
			assert.Len(t, *events, 1)
		})
	}
}

func TestSignupAnalyticsIgnoresPrivilegedCreation(t *testing.T) {
	t.Run("admin-created account", func(t *testing.T) {
		_, identity, _ := setupAdminUserTest(t)
		events := captureSignupAnalytics(t)
		body, err := common.Marshal(model.User{Username: "managed-creation", Password: "Synthetic-auth-fixture-2026", Role: common.RoleCommonUser})
		require.NoError(t, err)
		response := adminUserRequest(http.MethodPost, "/api/user/", string(body), "", identity, common.RoleAdminUser, nil, CreateUser)
		var result securityEnrollmentResponse
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
		require.True(t, result.Success, response.Body.String())
		require.NoError(t, model.DB.Where("username = ?", "managed-creation").First(&model.User{}).Error)
		assert.Empty(t, *events)
	})
	t.Run("instance root", func(t *testing.T) {
		user, _ := setupSecurityEnrollmentTest(t)
		require.NoError(t, model.DB.Model(user).Update("aff_code", "fixture-existing-code").Error)
		require.NoError(t, model.DB.AutoMigrate(&model.Setup{}))
		previousSetup := constant.Setup
		previousSelfUse, previousDemo := operation_setting.SelfUseModeEnabled, operation_setting.DemoSiteEnabled
		common.OptionMapRWMutex.Lock()
		previousOptions := common.OptionMap
		common.OptionMap = make(map[string]string)
		common.OptionMapRWMutex.Unlock()
		constant.Setup = false
		t.Cleanup(func() {
			constant.Setup = previousSetup
			operation_setting.SelfUseModeEnabled, operation_setting.DemoSiteEnabled = previousSelfUse, previousDemo
			common.OptionMapRWMutex.Lock()
			common.OptionMap = previousOptions
			common.OptionMapRWMutex.Unlock()
		})
		events := captureSignupAnalytics(t)
		body, err := common.Marshal(SetupRequest{Username: "fixture-root", Password: "Synthetic-auth-fixture-2026", ConfirmPassword: "Synthetic-auth-fixture-2026"})
		require.NoError(t, err)
		response := securityEnrollmentRequest(http.MethodPost, "/api/setup", string(body), "", service.AuthIdentity{}, PostSetup)
		// Setup updates other options after creating the root account. Check the
		// committed account at the signup boundary in every database fixture.
		err = model.DB.Where("username = ? AND role = ?", "fixture-root", common.RoleRootUser).First(&model.User{}).Error
		require.NoError(t, err, response.Body.String())
		assert.Empty(t, *events)
	})
}

func TestSecurityLoginAllPrimaryTransportsRequireAdditionalVerification(t *testing.T) {
	for _, transport := range []string{"oauth", "custom oauth", "wechat", "telegram"} {
		t.Run(transport, func(t *testing.T) {
			var user *model.User
			var telegram *telegramOAuthFixture
			if transport == "telegram" {
				telegram = setupTelegramOAuthTest(t)
				user = telegram.user
			} else {
				user, _ = setupSecurityEnrollmentTest(t)
			}
			events := captureSignupAnalytics(t)
			newSecurityLoginPasskey(t, user.Id)
			var response *httptest.ResponseRecorder
			switch transport {
			case "telegram":
				require.NoError(t, model.DB.Model(user).Update("telegram_id", "42").Error)
				state, code := telegram.authorization(t, "login", service.AuthIdentity{}, "", telegramIdentityClaims(42))
				response = telegram.callback(state, code, service.AuthIdentity{})
			case "wechat":
				require.NoError(t, model.DB.Model(user).Update("wechat_id", "bound-wechat").Error)
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					assert.Equal(t, "wechat-code", r.URL.Query().Get("code"))
					_, _ = w.Write([]byte(`{"success":true,"data":"bound-wechat"}`))
				}))
				t.Cleanup(upstream.Close)
				previousEnabled, previousAddress := common.WeChatAuthEnabled, common.WeChatServerAddress
				common.WeChatAuthEnabled, common.WeChatServerAddress = true, upstream.URL
				t.Cleanup(func() { common.WeChatAuthEnabled, common.WeChatServerAddress = previousEnabled, previousAddress })
				response = securityEnrollmentRequest("GET", "/api/oauth/wechat?code=wechat-code", "", "", service.AuthIdentity{}, WeChatAuth)
			default:
				const slug = "unified-login-test"
				if transport == "custom oauth" {
					upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						w.Header().Set("Content-Type", "application/json")
						if r.URL.Path == "/token" {
							_, _ = w.Write([]byte(`{"access_token":"provider-token","token_type":"Bearer"}`))
							return
						}
						_, _ = w.Write([]byte(`{"sub":"bound-custom","name":"User"}`))
					}))
					t.Cleanup(upstream.Close)
					oauth.RegisterCustom(slug, oauth.NewGenericOAuthProvider(&model.CustomOAuthProvider{
						Id: 42, Slug: slug, Name: "Custom login", Enabled: true, ClientId: "client", ClientSecret: "secret", UserIdField: "sub",
						TokenEndpoint: upstream.URL + "/token", UserInfoEndpoint: upstream.URL + "/userinfo",
					}))
					require.NoError(t, model.DB.Create(&model.UserOAuthBinding{UserId: user.Id, ProviderId: 42, ProviderUserId: "bound-custom"}).Error)
				} else {
					// A GitHub-column binding authenticates only through its proven
					// subject claim, so the fixture carries the binding and the claim.
					oauth.Register(slug, &boundLoginOAuthProvider{userID: user.Id})
					linkProvenGitHubBinding(t, user, slug, "external-user")
				}
				t.Cleanup(func() { oauth.Unregister(slug) })
				token, cookie := startOAuthLoginTestFlow(t, slug)
				router := gin.New()
				router.GET("/api/oauth/:provider", HandleOAuth)
				response = httptest.NewRecorder()
				request := httptest.NewRequest("GET", "/api/oauth/"+slug+"?state="+token+"&code=provider-code", nil)
				request.AddCookie(cookie)
				router.ServeHTTP(response, request)
			}
			var result struct {
				Success bool                   `json:"success"`
				Data    service.LoginChallenge `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success, response.Body.String())
			assert.True(t, result.Data.RequireVerification)
			assert.Equal(t, []service.VerificationMethodOption{{Method: "passkey", Available: true}}, result.Data.Methods)
			assert.NotEmpty(t, result.Data.FlowToken)
			for _, cookie := range response.Result().Cookies() {
				assert.NotEqual(t, service.RefreshCookieName, cookie.Name)
				assert.Empty(t, cookie.Value)
				assert.Negative(t, cookie.MaxAge)
			}
			count, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
			require.NoError(t, err)
			assert.EqualValues(t, 1, count)
			assert.Empty(t, *events)
		})
	}
}

func TestSecurityLoginPasskeyCannotCompleteAnotherChallenge(t *testing.T) {
	for _, otherUser := range []bool{false, true} {
		t.Run(fmt.Sprintf("other-user=%t", otherUser), func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			key := newSecurityLoginPasskey(t, user.Id)
			first, err := service.StartLoginVerification(user, "password")
			require.NoError(t, err)
			passkeyToken, challenge := beginSecurityLoginPasskey(t, first.FlowToken)
			if otherUser {
				user = &model.User{Username: "other-login", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "other-login", AuthVersion: 1}
				require.NoError(t, model.DB.Create(user).Error)
				newSecurityLoginPasskey(t, user.Id)
			}
			second, err := service.StartLoginVerification(user, "password")
			require.NoError(t, err)
			body, err := common.Marshal(map[string]any{"flow_token": second.FlowToken, "passkey_flow_token": passkeyToken, "credential": securityPasskeyResponse(t, key, challenge, false, 0)})
			require.NoError(t, err)
			response := securityEnrollmentRequest("POST", "/api/user/login/passkey/finish", string(body), "", service.AuthIdentity{}, LoginPasskeyFinish)
			var result securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.False(t, result.Success)
			assert.Empty(t, response.Header().Values("Set-Cookie"))
			var count int64
			require.NoError(t, model.DB.Model(&model.UserSession{}).Count(&count).Error)
			assert.EqualValues(t, 1, count)
		})
	}
}

func TestSecurityLoginPasskeyCanManageTwoFAWithScopedProofs(t *testing.T) {
	for _, scope := range []string{service.VerificationScopeTwoFADisable, service.VerificationScopeTwoFABackupCodes} {
		t.Run(scope, func(t *testing.T) {
			user, identity := setupSecurityEnrollmentTest(t)
			key := newSecurityLoginPasskey(t, user.Id)
			require.NoError(t, model.DB.Create(&model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
			hash, err := common.HashBackupCode("ABCD-1234")
			require.NoError(t, err)
			require.NoError(t, model.DB.Create(&model.TwoFABackupCode{UserId: user.Id, CodeHash: hash}).Error)
			if scope == service.VerificationScopeTwoFABackupCodes {
				_, err := service.VerifySecurityInput(identity, service.VerificationInput{Scope: scope, Method: "2fa", Code: "ABCD-1234"})
				assert.ErrorIs(t, err, service.ErrVerificationFailed)
				remaining, err := model.GetUnusedBackupCodeCount(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 1, remaining, "backup codes cannot authorize generating replacement backup codes")
			}
			beginBody, err := common.Marshal(map[string]string{"scope": scope})
			require.NoError(t, err)
			response := securityEnrollmentRequest("POST", "/api/user/passkey/verify/begin", string(beginBody), "", identity, PasskeyVerifyBegin)
			var started struct {
				Success bool `json:"success"`
				Data    struct {
					FlowToken string `json:"flow_token"`
					Options   struct {
						PublicKey struct {
							Challenge        string `json:"challenge"`
							UserVerification string `json:"userVerification"`
						} `json:"publicKey"`
					} `json:"options"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &started))
			require.True(t, started.Success, response.Body.String())
			assert.Equal(t, "required", started.Data.Options.PublicKey.UserVerification)
			finish, err := common.Marshal(passkeyFinishRequest{FlowToken: started.Data.FlowToken, Credential: securityPasskeyResponse(t, key, started.Data.Options.PublicKey.Challenge, false, 0)})
			require.NoError(t, err)
			response = securityEnrollmentRequest("POST", "/api/user/passkey/verify/finish", string(finish), "", identity, PasskeyVerifyFinish)
			var result securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success, response.Body.String())
			var proof service.SecurityProof
			require.NoError(t, common.Unmarshal(result.Data, &proof))
			handler, path := Disable2FA, "/api/user/2fa/disable"
			if scope == service.VerificationScopeTwoFABackupCodes {
				handler, path = RegenerateBackupCodes, "/api/user/2fa/backup_codes"
				response = securityEnrollmentRequest("POST", "/api/user/2fa/disable", `{}`, proof.ProofToken, identity, Disable2FA)
				assert.Contains(t, response.Body.String(), "SECURITY_PROOF_SCOPE_MISMATCH")
			}
			response = securityEnrollmentRequest("POST", path, `{}`, proof.ProofToken, identity, handler)
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success, response.Body.String())
			stored, err := model.GetUserById(user.Id, false)
			require.NoError(t, err)
			assert.Equal(t, identity.UserAuthVersion+1, stored.AuthVersion)
			_, err = model.GetPasskeyByUserID(user.Id)
			require.NoError(t, err, "managing 2FA must retain the alternative Passkey factor")
			factor, err := model.GetTwoFAByUserId(user.Id)
			require.NoError(t, err)
			if scope == service.VerificationScopeTwoFADisable {
				assert.Nil(t, factor)
			} else {
				require.NotNil(t, factor)
				assert.True(t, factor.IsEnabled)
				assert.Contains(t, string(result.Data), "backup_codes")
			}
			response = securityEnrollmentRequest("POST", path, `{}`, proof.ProofToken, identity, handler)
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.False(t, result.Success, "the proof cannot authorize a second mutation")
		})
	}
}

func TestSecurityLoginRegisteredPasskeyRequiresUserVerification(t *testing.T) {
	for _, verified := range []bool{false, true} {
		t.Run(fmt.Sprintf("verified=%t", verified), func(t *testing.T) {
			user, identity := setupSecurityEnrollmentTest(t)
			key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			require.NoError(t, err)
			proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopePasskeyRegister}, service.VerificationMethodPassword)
			response := securityEnrollmentRequest("POST", "/api/user/passkey/register/begin", "", proof, identity, PasskeyRegisterBegin)
			var result struct {
				Success bool `json:"success"`
				Data    struct {
					FlowToken string `json:"flow_token"`
					Options   struct {
						PublicKey struct {
							Challenge              string `json:"challenge"`
							AuthenticatorSelection struct {
								UserVerification string `json:"userVerification"`
							} `json:"authenticatorSelection"`
						} `json:"publicKey"`
					} `json:"options"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			require.True(t, result.Success, response.Body.String())
			assert.Equal(t, "required", result.Data.Options.PublicKey.AuthenticatorSelection.UserVerification)
			body, err := common.Marshal(passkeyFinishRequest{FlowToken: result.Data.FlowToken, Credential: securityPasskeyResponse(t, key, result.Data.Options.PublicKey.Challenge, true, 0, verified)})
			require.NoError(t, err)
			response = securityEnrollmentRequest("POST", "/api/user/passkey/register/finish", string(body), "", identity, PasskeyRegisterFinish)
			var finished securityEnrollmentResponse
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &finished))
			assert.Equal(t, verified, finished.Success, response.Body.String())
			_, err = model.GetPasskeyByUserID(user.Id)
			if verified {
				require.NoError(t, err)
			} else {
				assert.ErrorIs(t, err, model.ErrPasskeyNotFound)
			}
		})
	}
}

func TestSecurityLoginRequiresConfiguredFactors(t *testing.T) {
	for _, test := range []struct {
		name             string
		twoFA, passkey   bool
		locked, disabled bool
		methods          []service.VerificationMethodOption
		unavailable      bool
	}{
		{name: "password without additional factors"},
		{name: "passkey requires verification", passkey: true, methods: []service.VerificationMethodOption{{Method: "passkey", Available: true}}},
		{name: "twofa requires verification", twoFA: true, methods: []service.VerificationMethodOption{{Method: "2fa", Available: true}}},
		{name: "both factors are alternatives", twoFA: true, passkey: true, methods: []service.VerificationMethodOption{{Method: "2fa", Available: true}, {Method: "passkey", Available: true}}},
		{name: "locked twofa permits passkey", twoFA: true, passkey: true, locked: true, methods: []service.VerificationMethodOption{{Method: "2fa", Available: false, Reason: service.ErrVerificationLocked.Error()}, {Method: "passkey", Available: true}}},
		{name: "disabled passkey permits twofa", twoFA: true, passkey: true, disabled: true, methods: []service.VerificationMethodOption{{Method: "2fa", Available: true}, {Method: "passkey", Available: false, Reason: "Passkey authentication is disabled."}}},
		{name: "only passkey disabled blocks password", passkey: true, disabled: true, unavailable: true},
		{name: "both factors unavailable block password", passkey: true, twoFA: true, disabled: true, locked: true, unavailable: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			user, _ := setupSecurityEnrollmentTest(t)
			previousPasswordLogin := common.PasswordLoginEnabled
			common.PasswordLoginEnabled = true
			t.Cleanup(func() { common.PasswordLoginEnabled = previousPasswordLogin })
			if test.passkey {
				require.NoError(t, model.DB.Create(&model.PasskeyCredential{UserID: user.Id, CredentialID: "login-key", PublicKey: "public-key"}).Error)
			}
			if test.twoFA {
				factor := &model.TwoFA{UserId: user.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
				if test.locked {
					until := time.Now().Add(time.Minute)
					factor.LockedUntil = &until
				}
				require.NoError(t, model.DB.Create(factor).Error)
			}
			system_setting.GetPasskeySettings().Enabled = !test.disabled
			before, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
			require.NoError(t, err)
			response := securityEnrollmentRequest(http.MethodPost, "/api/user/login", `{"username":"enrollment-user","password":"enrollment-password"}`, "", service.AuthIdentity{}, Login)
			var result struct {
				Success bool `json:"success"`
				Data    struct {
					RequireVerification bool                               `json:"require_verification"`
					FlowToken           string                             `json:"flow_token"`
					ExpiresAt           int64                              `json:"expires_at"`
					AccessToken         string                             `json:"access_token"`
					Methods             []service.VerificationMethodOption `json:"methods"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			after, err := model.CountActiveUserSessions(user.Id, time.Now().Unix())
			require.NoError(t, err)
			if test.unavailable {
				assert.False(t, result.Success)
				assert.Equal(t, before, after)
				assert.Empty(t, response.Header().Values("Set-Cookie"))
				return
			}
			require.True(t, result.Success, response.Body.String())
			if len(test.methods) == 0 {
				assert.False(t, result.Data.RequireVerification)
				assert.NotEmpty(t, result.Data.AccessToken)
				assert.Equal(t, before+1, after)
				return
			}
			assert.True(t, result.Data.RequireVerification)
			assert.NotEmpty(t, result.Data.FlowToken)
			assert.Greater(t, result.Data.ExpiresAt, time.Now().Unix())
			assert.LessOrEqual(t, result.Data.ExpiresAt, time.Now().Add(5*time.Minute).Unix())
			assert.Equal(t, test.methods, result.Data.Methods)
			assert.Empty(t, result.Data.AccessToken)
			assert.Empty(t, response.Header().Values("Set-Cookie"))
			assert.Equal(t, before, after, "a pending challenge must not create a session")
		})
	}
}

type authFlowTestOAuthProvider struct {
	exchangeErr   error
	userInfoErr   error
	exchangeCalls int
	userInfoCalls int
}

func (*authFlowTestOAuthProvider) GetName() string { return "Auth Flow Test" }
func (*authFlowTestOAuthProvider) IsEnabled() bool { return true }
func (provider *authFlowTestOAuthProvider) ExchangeToken(context.Context, string, *gin.Context) (*oauth.OAuthToken, error) {
	provider.exchangeCalls++
	if provider.exchangeErr != nil {
		return nil, provider.exchangeErr
	}
	return &oauth.OAuthToken{}, nil
}
func (provider *authFlowTestOAuthProvider) GetUserInfo(context.Context, *oauth.OAuthToken) (*oauth.OAuthUser, error) {
	provider.userInfoCalls++
	if provider.userInfoErr != nil {
		return nil, provider.userInfoErr
	}
	return &oauth.OAuthUser{ProviderUserID: "external-user"}, nil
}
func (*authFlowTestOAuthProvider) IsUserIDTaken(string) bool                      { return false }
func (*authFlowTestOAuthProvider) FillUserByProviderID(*model.User, string) error { return nil }
func (*authFlowTestOAuthProvider) SetProviderUserID(*model.User, string)          {}
func (*authFlowTestOAuthProvider) GetProviderPrefix() string                      { return "flow_" }
func (*authFlowTestOAuthProvider) ProviderUserIDColumn() string                   { return "" }

func setupAuthFlowControllerTest(t *testing.T) *authFlowTestOAuthProvider {
	t.Helper()
	require.NoError(t, i18n.Init())
	previousDB, previousLogDB := model.DB, model.LOG_DB
	previousRedis := common.RedisEnabled
	common.RedisEnabled = false
	previousType := common.MainDatabaseType()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.AuthFlow{}, &model.User{}, &model.UserSession{}, &model.AuditLog{}))
	model.DB, model.LOG_DB = db, db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	provider := &authFlowTestOAuthProvider{}
	oauth.Register("auth-flow-test", provider)
	t.Cleanup(func() {
		oauth.Unregister("auth-flow-test")
		model.DB, model.LOG_DB = previousDB, previousLogDB
		common.RedisEnabled = previousRedis
		common.SetMainDatabaseType(previousType)
	})
	return provider
}

func TestGenerateOAuthCodeCarriesAffiliateInLoginFlow(t *testing.T) {
	setupAuthFlowControllerTest(t)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/oauth/state", strings.NewReader(`{"provider":"auth-flow-test","intent":"login","aff":"invite-code"}`))
	c.Request.Header.Set("Content-Type", "application/json")

	GenerateOAuthCode(c)

	require.Equal(t, http.StatusOK, recorder.Code)
	var response struct {
		Success bool `json:"success"`
		Data    struct {
			FlowToken string `json:"flow_token"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &response))
	require.True(t, response.Success)
	flow, err := model.GetAuthFlow(response.Data.FlowToken, model.AuthFlowMatch{
		Purpose: model.AuthFlowPurposeOAuth, Provider: "auth-flow-test", Intent: model.AuthFlowIntentLogin,
	})
	require.NoError(t, err)
	var payload oauthFlowPayload
	require.NoError(t, common.UnmarshalJsonStr(flow.Payload, &payload))
	assert.Equal(t, "invite-code", payload.AffiliateCode)
	assert.Zero(t, flow.UserId)
	assert.NotEmpty(t, flow.SessionId)
}

func TestGenerateOAuthCodeBindsFlowToAuthenticatedSession(t *testing.T) {
	_, identity := setupSecurityEnrollmentTest(t)
	oauth.Register("auth-flow-test", &authFlowTestOAuthProvider{})
	t.Cleanup(func() { oauth.Unregister("auth-flow-test") })
	proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeAccountBind, Context: []byte(`{"provider":"auth-flow-test"}`)}, service.VerificationMethodPassword)
	response := securityEnrollmentRequest(http.MethodPost, "/api/oauth/state", `{"provider":"auth-flow-test","intent":"bind"}`, proof, identity, GenerateOAuthCode)
	var result struct {
		Success bool `json:"success"`
		Data    struct {
			FlowToken string `json:"flow_token"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	require.True(t, result.Success, response.Body.String())
	flow, err := model.GetAuthFlow(result.Data.FlowToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth, Provider: "auth-flow-test", Intent: model.AuthFlowIntentBind, UserId: identity.UserID, SessionId: identity.SessionID})
	require.NoError(t, err)
	assert.Equal(t, identity.UserID, flow.UserId)
	assert.Equal(t, identity.SessionID, flow.SessionId)
}

func TestOAuthLoginConsumesFlowOnlyAfterProviderIdentity(t *testing.T) {
	provider := setupAuthFlowControllerTest(t)

	tests := []struct {
		name        string
		exchangeErr error
		userInfoErr error
	}{
		{name: "exchange failure", exchangeErr: errors.New("exchange failed")},
		{name: "user info failure", userInfoErr: errors.New("user info failed")},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			provider.exchangeErr = test.exchangeErr
			provider.userInfoErr = test.userInfoErr
			token, cookie := startOAuthLoginTestFlow(t, "auth-flow-test")

			router := gin.New()
			router.GET("/api/oauth/:provider", HandleOAuth)
			request := httptest.NewRequest(http.MethodGet, "/api/oauth/auth-flow-test?state="+token+"&code=test", nil)
			request.AddCookie(cookie)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			flow, err := model.GetAuthFlow(token, model.AuthFlowMatch{
				Purpose: model.AuthFlowPurposeOAuth, Provider: "auth-flow-test", Intent: model.AuthFlowIntentLogin,
			})
			require.NoError(t, err)
			assert.Nil(t, flow.ConsumedAt)
		})
	}
}

func TestOAuthLoginConsumesFlowAfterProviderIdentityAndOnProviderError(t *testing.T) {
	provider := setupAuthFlowControllerTest(t)

	provider.exchangeErr = nil
	provider.userInfoErr = nil
	successToken, successCookie := startOAuthLoginTestFlow(t, "auth-flow-test")
	flow, err := model.GetAuthFlow(successToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth})
	require.NoError(t, err)
	require.NoError(t, model.UpdateAuthFlowFields(flow.Id, map[string]interface{}{"payload": "{invalid"}))
	router := gin.New()
	router.GET("/api/oauth/:provider", HandleOAuth)
	request := httptest.NewRequest(http.MethodGet, "/api/oauth/auth-flow-test?state="+successToken+"&code=test", nil)
	request.AddCookie(successCookie)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	_, err = model.GetAuthFlow(successToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth})
	assert.ErrorIs(t, err, model.ErrAuthFlowConsumed)
	assert.Equal(t, 1, provider.exchangeCalls)
	assert.Equal(t, 1, provider.userInfoCalls)

	providerErrorToken, errorCookie := startOAuthLoginTestFlow(t, "auth-flow-test")
	request = httptest.NewRequest(http.MethodGet, "/api/oauth/auth-flow-test?state="+providerErrorToken+"&error=access_denied", nil)
	request.AddCookie(errorCookie)
	response = httptest.NewRecorder()
	router.ServeHTTP(response, request)
	_, err = model.GetAuthFlow(providerErrorToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth})
	assert.ErrorIs(t, err, model.ErrAuthFlowConsumed)
	assert.Equal(t, 1, provider.exchangeCalls)
	assert.Equal(t, 1, provider.userInfoCalls)
}

func TestOAuthBindProviderErrorConsumesSessionBoundFlow(t *testing.T) {
	_, identity := setupSecurityEnrollmentTest(t)
	provider := &authFlowTestOAuthProvider{}
	oauth.Register("auth-flow-test", provider)
	t.Cleanup(func() { oauth.Unregister("auth-flow-test") })
	proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeAccountBind, Context: []byte(`{"provider":"auth-flow-test"}`)}, service.VerificationMethodPassword)
	started := securityEnrollmentRequest(http.MethodPost, "/api/oauth/state", `{"provider":"auth-flow-test","intent":"bind"}`, proof, identity, GenerateOAuthCode)
	var result struct {
		Data struct {
			FlowToken string `json:"flow_token"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(started.Body.Bytes(), &result))
	require.NotEmpty(t, result.Data.FlowToken)
	response := securityEnrollmentRequest(http.MethodGet, "/api/oauth/auth-flow-test?state="+result.Data.FlowToken+"&error=access_denied&error_description=cancelled", "", "", identity, func(c *gin.Context) {
		c.Params = gin.Params{{Key: "provider", Value: "auth-flow-test"}}
		HandleOAuth(c)
	})
	assert.Equal(t, http.StatusOK, response.Code)
	_, err := model.GetAuthFlow(result.Data.FlowToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth})
	assert.ErrorIs(t, err, model.ErrAuthFlowConsumed)
	assert.Zero(t, provider.exchangeCalls)
	assert.Zero(t, provider.userInfoCalls)
}

// legacyGitHubOAuthProvider follows the GitHub provider contract: the numeric
// account ID identifies the user, Extra["legacy_id"] carries the username and
// the verified email list is served on demand. Lookups go through the real
// github_id model queries.
type legacyGitHubOAuthProvider struct {
	authFlowTestOAuthProvider
	providerUserID     string
	legacyID           string
	verifiedEmails     []string
	verifiedEmailsErr  error
	verifiedEmailCalls int
}

func (*legacyGitHubOAuthProvider) GetName() string { return "GitHub" }
func (provider *legacyGitHubOAuthProvider) GetUserInfo(context.Context, *oauth.OAuthToken) (*oauth.OAuthUser, error) {
	provider.userInfoCalls++
	return &oauth.OAuthUser{ProviderUserID: provider.providerUserID, Username: provider.legacyID, Extra: map[string]any{"legacy_id": provider.legacyID}}, nil
}
func (provider *legacyGitHubOAuthProvider) GetVerifiedEmails(context.Context, *oauth.OAuthToken) ([]string, error) {
	provider.verifiedEmailCalls++
	return provider.verifiedEmails, provider.verifiedEmailsErr
}
func (*legacyGitHubOAuthProvider) IsUserIDTaken(providerUserID string) bool {
	return model.IsGitHubIdAlreadyTaken(providerUserID)
}
func (*legacyGitHubOAuthProvider) FillUserByProviderID(user *model.User, providerUserID string) error {
	user.GitHubId = providerUserID
	return user.FillUserByGitHubId()
}
func (*legacyGitHubOAuthProvider) SetProviderUserID(user *model.User, providerUserID string) {
	user.GitHubId = providerUserID
}
func (*legacyGitHubOAuthProvider) GetProviderPrefix() string    { return "github_" }
func (*legacyGitHubOAuthProvider) ProviderUserIDColumn() string { return "github_id" }

// legacyGitHubOAuthLogin registers provider for one test and completes an OAuth
// login callback with it.
func legacyGitHubOAuthLogin(t *testing.T, provider *legacyGitHubOAuthProvider) *httptest.ResponseRecorder {
	t.Helper()
	const slug = "github-legacy-login-test"
	oauth.Register(slug, provider)
	t.Cleanup(func() { oauth.Unregister(slug) })
	token, cookie := startOAuthLoginTestFlow(t, slug)
	router := gin.New()
	router.GET("/api/oauth/:provider", HandleOAuth)
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/oauth/"+slug+"?state="+token+"&code=provider-code", nil)
	request.AddCookie(cookie)
	router.ServeHTTP(response, request)
	_, err := model.GetAuthFlow(token, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuth})
	assert.ErrorIs(t, err, model.ErrAuthFlowConsumed)
	assert.Equal(t, 1, provider.exchangeCalls)
	assert.Equal(t, 1, provider.userInfoCalls)
	return response
}

// legacyGitHubBindingAudits returns the account binding audit rows in creation
// order together with their encoded parameters.
func legacyGitHubBindingAudits(t *testing.T) ([]model.AuditLog, []string) {
	t.Helper()
	var audits []model.AuditLog
	require.NoError(t, model.LOG_DB.Where("action = ?", "user.binding_bind").Order("id").Find(&audits).Error)
	params := make([]string, 0, len(audits))
	for _, audit := range audits {
		require.NotNil(t, audit.Other.Op)
		encoded, err := common.Marshal(audit.Other.Op.Params)
		require.NoError(t, err)
		params = append(params, string(encoded))
	}
	return audits, params
}

// assertLegacyGitHubLoginIsolation checks the ownership boundary after a real
// browser-bound callback: only registration may mint a new user's claim/session.
func assertLegacyGitHubLoginIsolation(t *testing.T, response *httptest.ResponseRecorder, provider *legacyGitHubOAuthProvider, existing *model.User, registerEnabled bool, usersBefore int64) {
	t.Helper()
	const slug = "github-legacy-login-test"
	var result struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    struct {
			service.AuthBundle
			service.LoginChallenge
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
	assert.Zero(t, provider.verifiedEmailCalls, "email evidence cannot authorize anonymous legacy migration")
	assert.False(t, result.Data.RequireVerification)
	assert.Empty(t, result.Data.FlowToken, "an unproven old row must not receive a login challenge")
	var reloaded model.User
	require.NoError(t, model.DB.Unscoped().First(&reloaded, existing.Id).Error)
	assert.Equal(t, existing.GitHubId, reloaded.GitHubId, "the old binding stays byte-identical")
	var count int64
	require.NoError(t, model.DB.Model(&model.UserSession{}).Where("user_id = ?", existing.Id).Count(&count).Error)
	assert.Zero(t, count, "the old user must receive no session")
	require.NoError(t, model.DB.Model(&model.AuthFlow{}).Where("purpose = ?", model.AuthFlowPurposeLoginVerification).Count(&count).Error)
	assert.Zero(t, count, "no old-account challenge may be created, even when 2FA is configured")
	require.NoError(t, model.DB.Model(&model.ExternalIdentityClaim{}).Where("user_id = ?", existing.Id).Count(&count).Error)
	assert.Zero(t, count, "anonymous callbacks cannot prove the old account's binding")
	audits, _ := legacyGitHubBindingAudits(t)
	assert.Empty(t, audits, "anonymous login must not audit a binding migration")
	require.NoError(t, model.DB.Unscoped().Model(&model.User{}).Count(&count).Error)
	claim, err := model.GetExternalIdentityClaim(slug, provider.providerUserID)
	if registerEnabled {
		require.True(t, result.Success, response.Body.String())
		require.NoError(t, err)
		assert.Equal(t, usersBefore+1, count)
		require.NotEqual(t, existing.Id, claim.UserId)
		created, err := model.GetUserById(claim.UserId, false)
		require.NoError(t, err)
		assert.Equal(t, provider.providerUserID, created.GitHubId)
		require.NotEmpty(t, result.Data.AccessToken)
		identity, err := service.ParseAccessToken(result.Data.AccessToken)
		require.NoError(t, err)
		assert.Equal(t, created.Id, identity.UserID)
		sessions, err := model.CountActiveUserSessions(created.Id, time.Now().Unix())
		require.NoError(t, err)
		assert.EqualValues(t, 1, sessions)
		refreshCookie := false
		for _, cookie := range response.Result().Cookies() {
			if cookie.Name == service.RefreshCookieName && cookie.Value != "" {
				refreshCookie = true
			}
		}
		assert.True(t, refreshCookie)
		return
	}
	assert.False(t, result.Success, response.Body.String())
	assert.Equal(t, "New user registration has been disabled by administrator", result.Message)
	assert.Equal(t, usersBefore, count)
	assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
	assert.Empty(t, result.Data.AccessToken)
	for _, cookie := range response.Result().Cookies() {
		assert.NotEqual(t, service.RefreshCookieName, cookie.Name)
		assert.Empty(t, cookie.Value, "only browser-proof cookie cleanup is allowed on refusal")
		assert.Negative(t, cookie.MaxAge)
	}
}

func TestOAuthLoginLegacyGitHubBindingRequiresAccountEvidence(t *testing.T) {
	tests := []struct {
		name              string
		existingGitHubID  string
		existingDeleted   bool
		withoutEmail      bool
		legacyID          string
		providerUserID    string
		verifiedEmails    []string
		verifiedEmailsErr error
	}{
		{name: "numeric legacy username", existingGitHubID: "424242", legacyID: "424242", providerUserID: "900001", verifiedEmails: []string{"legacy-github@example.com"}},
		{name: "subject directly matches numeric legacy row", existingGitHubID: "900001", legacyID: "octocat-legacy", providerUserID: "900001", verifiedEmails: []string{"legacy-github@example.com"}},
		{name: "soft-deleted legacy row", existingGitHubID: "octocat-legacy", existingDeleted: true, legacyID: "octocat-legacy", providerUserID: "900001", verifiedEmails: []string{"legacy-github@example.com"}},
		{name: "matching verified email cannot migrate", existingGitHubID: "octocat-legacy", legacyID: "octocat-legacy", providerUserID: "900001", verifiedEmails: []string{"other@example.com", " Legacy-GitHub@Example.com "}},
		{name: "unmatched verified email cannot link", existingGitHubID: "octocat-legacy", legacyID: "octocat-legacy", providerUserID: "900001", verifiedEmails: []string{"other@example.com"}},
		{name: "verified email failure cannot link", existingGitHubID: "octocat-legacy", legacyID: "octocat-legacy", providerUserID: "900001", verifiedEmailsErr: errors.New("emails unavailable")},
		{name: "account without email cannot link", existingGitHubID: "octocat-legacy", withoutEmail: true, legacyID: "octocat-legacy", providerUserID: "900001", verifiedEmails: []string{"legacy-github@example.com"}},
	}
	for _, test := range tests {
		for _, registerEnabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/register=%t", test.name, registerEnabled), func(t *testing.T) {
				setupSecurityEnrollmentTest(t)
				previousRegister := common.RegisterEnabled
				common.RegisterEnabled = registerEnabled
				t.Cleanup(func() { common.RegisterEnabled = previousRegister })
				existing := &model.User{Username: "legacy-github", Email: "legacy-github@example.com", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "legacy-github", AuthVersion: 1, GitHubId: test.existingGitHubID}
				if test.withoutEmail {
					existing.Email = ""
				}
				require.NoError(t, model.DB.Create(existing).Error)
				if test.existingDeleted {
					require.NoError(t, model.DB.Delete(existing).Error)
				}
				var usersBefore int64
				require.NoError(t, model.DB.Unscoped().Model(&model.User{}).Count(&usersBefore).Error)
				provider := &legacyGitHubOAuthProvider{providerUserID: test.providerUserID, legacyID: test.legacyID, verifiedEmails: test.verifiedEmails, verifiedEmailsErr: test.verifiedEmailsErr}
				response := legacyGitHubOAuthLogin(t, provider)
				assertLegacyGitHubLoginIsolation(t, response, provider, existing, registerEnabled, usersBefore)
			})
		}
	}
}

func TestOAuthLoginLegacyGitHubBindingCannotMigrateAfterLoginVerification(t *testing.T) {
	for _, interference := range []string{"none", "unproven subject held by another account", "binding relinked meanwhile"} {
		for _, registerEnabled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/register=%t", interference, registerEnabled), func(t *testing.T) {
				setupSecurityEnrollmentTest(t)
				previousRegister := common.RegisterEnabled
				common.RegisterEnabled = registerEnabled
				t.Cleanup(func() { common.RegisterEnabled = previousRegister })
				existing := &model.User{Username: "legacy-github", Email: "legacy-github@example.com", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "legacy-github", AuthVersion: 1, GitHubId: "octocat-legacy"}
				require.NoError(t, model.DB.Create(existing).Error)
				factor := &model.TwoFA{UserId: existing.Id, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}
				require.NoError(t, model.DB.Create(factor).Error)
				var other *model.User
				if interference == "unproven subject held by another account" {
					other = &model.User{Username: "other-github", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "other-github", AuthVersion: 1, GitHubId: "900001"}
					require.NoError(t, model.DB.Create(other).Error)
				}
				var usersBefore int64
				require.NoError(t, model.DB.Model(&model.User{}).Count(&usersBefore).Error)
				provider := &legacyGitHubOAuthProvider{providerUserID: "900001", legacyID: "octocat-legacy", verifiedEmails: []string{"legacy-github@example.com"}}
				response := legacyGitHubOAuthLogin(t, provider)
				assertLegacyGitHubLoginIsolation(t, response, provider, existing, registerEnabled, usersBefore)
				var challenge struct {
					Data service.LoginChallenge `json:"data"`
				}
				require.NoError(t, common.Unmarshal(response.Body.Bytes(), &challenge))
				assert.Empty(t, challenge.Data.FlowToken)
				if interference == "binding relinked meanwhile" {
					require.NoError(t, model.DB.Model(existing).Update("github_id", "relinked-legacy").Error)
					existing.GitHubId = "relinked-legacy"
				}
				code, err := totp.GenerateCode(factor.Secret, time.Now())
				require.NoError(t, err)
				body, err := common.Marshal(map[string]string{"flow_token": challenge.Data.FlowToken, "code": code})
				require.NoError(t, err)
				for range 2 {
					response = securityEnrollmentRequest(http.MethodPost, "/api/user/login/verify", string(body), "", service.AuthIdentity{}, VerifyLogin)
					var result securityEnrollmentResponse
					require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
					assert.False(t, result.Success, "a valid old-account 2FA code cannot promote an anonymous unproven identity")
					assert.Empty(t, response.Header().Values("Set-Cookie"))
				}
				var reloaded model.User
				require.NoError(t, model.DB.First(&reloaded, existing.Id).Error)
				assert.Equal(t, existing.GitHubId, reloaded.GitHubId)
				sessions, err := model.CountActiveUserSessions(existing.Id, time.Now().Unix())
				require.NoError(t, err)
				assert.Zero(t, sessions)
				var claims int64
				require.NoError(t, model.DB.Model(&model.ExternalIdentityClaim{}).Where("user_id = ?", existing.Id).Count(&claims).Error)
				assert.Zero(t, claims)
				if other != nil {
					var untouched model.User
					require.NoError(t, model.DB.First(&untouched, other.Id).Error)
					assert.Equal(t, "900001", untouched.GitHubId)
					require.NoError(t, model.DB.Model(&model.ExternalIdentityClaim{}).Where("user_id = ?", other.Id).Count(&claims).Error)
					assert.Zero(t, claims)
				}
				assert.Zero(t, provider.verifiedEmailCalls)
				audits, _ := legacyGitHubBindingAudits(t)
				assert.Empty(t, audits)
			})
		}
	}
}

func TestOAuthBindIgnoresLegacyGitHubUsernames(t *testing.T) {
	tests := []struct {
		name          string
		ownGitHubID   string
		otherGitHubID string
		legacyID      string
		otherClaim    bool
		expectBound   bool
	}{
		{name: "another account's legacy username does not block binding", otherGitHubID: "octocat-legacy", legacyID: "octocat-legacy", expectBound: true},
		{name: "own legacy username is replaced", ownGitHubID: "octocat-legacy", otherGitHubID: "unrelated-legacy", legacyID: "octocat-legacy", expectBound: true},
		{name: "numeric legacy value does not collide", otherGitHubID: "424242", legacyID: "424242", expectBound: true},
		{name: "numeric subject held by unproven row does not block owner", otherGitHubID: "900001", legacyID: "octocat-legacy", expectBound: true},
		{name: "numeric subject claimed by another owner is rejected", otherGitHubID: "900001", legacyID: "octocat-legacy", otherClaim: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			user, identity := setupSecurityEnrollmentTest(t)
			if test.ownGitHubID != "" {
				require.NoError(t, model.DB.Model(user).Update("github_id", test.ownGitHubID).Error)
			}
			other := &model.User{Username: "other-github", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AffCode: "other-github", AuthVersion: 1, GitHubId: test.otherGitHubID}
			require.NoError(t, model.DB.Create(other).Error)
			const slug = "github-legacy-bind-test"
			if test.otherClaim {
				require.NoError(t, model.ClaimExternalIdentityWithTx(model.DB, slug, "900001", other.Id))
			}
			claim, err := model.GetExternalIdentityClaim(slug, "900001")
			if test.otherClaim {
				require.NoError(t, err)
				assert.Equal(t, other.Id, claim.UserId)
			} else {
				assert.ErrorIs(t, err, gorm.ErrRecordNotFound)
			}
			provider := &legacyGitHubOAuthProvider{providerUserID: "900001", legacyID: test.legacyID}
			oauth.Register(slug, provider)
			t.Cleanup(func() { oauth.Unregister(slug) })
			proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeAccountBind, Context: []byte(`{"provider":"` + slug + `"}`)}, service.VerificationMethodPassword)
			started := securityEnrollmentRequest(http.MethodPost, "/api/oauth/state", `{"provider":"`+slug+`","intent":"bind"}`, proof, identity, GenerateOAuthCode)
			var flow struct {
				Data struct {
					FlowToken string `json:"flow_token"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(started.Body.Bytes(), &flow))
			require.NotEmpty(t, flow.Data.FlowToken, started.Body.String())
			response := securityEnrollmentRequest(http.MethodGet, "/api/oauth/"+slug+"?state="+flow.Data.FlowToken+"&code=provider-code", "", "", identity, func(c *gin.Context) {
				c.Params = gin.Params{{Key: "provider", Value: slug}}
				HandleOAuth(c)
			})
			var result struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, common.Unmarshal(response.Body.Bytes(), &result))
			assert.Equal(t, test.expectBound, result.Success, response.Body.String())

			var bound, untouched model.User
			require.NoError(t, model.DB.First(&bound, user.Id).Error)
			require.NoError(t, model.DB.First(&untouched, other.Id).Error)
			assert.Equal(t, test.otherGitHubID, untouched.GitHubId)
			assert.Zero(t, provider.verifiedEmailCalls)
			claim, err = model.GetExternalIdentityClaim(slug, "900001")
			require.NoError(t, err)
			if test.expectBound {
				assert.Equal(t, user.Id, claim.UserId)
				var otherClaims int64
				require.NoError(t, model.DB.Model(&model.ExternalIdentityClaim{}).Where("user_id = ?", other.Id).Count(&otherClaims).Error)
				assert.Zero(t, otherClaims)
				assert.Equal(t, "900001", bound.GitHubId)
				return
			}
			assert.Equal(t, test.ownGitHubID, bound.GitHubId)
			assert.Equal(t, other.Id, claim.UserId)
			var ownClaims int64
			require.NoError(t, model.DB.Model(&model.ExternalIdentityClaim{}).Where("user_id = ?", user.Id).Count(&ownClaims).Error)
			assert.Zero(t, ownClaims)
			assert.Equal(t, "This GitHub account has already been bound", result.Message)
		})
	}
}

func TestWeChatAuth_RejectsCrossSiteRequests(t *testing.T) {
	origEnabled := common.WeChatAuthEnabled
	common.WeChatAuthEnabled = true
	t.Cleanup(func() {
		common.WeChatAuthEnabled = origEnabled
	})

	cases := []struct {
		name    string
		headers map[string]string
	}{
		{
			name:    "sec-fetch-site cross-site",
			headers: map[string]string{"Sec-Fetch-Site": "cross-site"},
		},
		{
			name:    "sec-fetch-dest image",
			headers: map[string]string{"Sec-Fetch-Dest": "image"},
		},
		{
			name:    "mismatched origin header",
			headers: map[string]string{"Origin": "https://attacker.example"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			req := httptest.NewRequest(http.MethodGet, "/api/oauth/wechat?code=test-code", nil)
			req.Host = "app.example"
			req.Header.Set("Accept-Language", "en")
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			c.Request = req

			WeChatAuth(c)

			assert.Equal(t, http.StatusForbidden, rec.Code)
			var body struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &body))
			assert.False(t, body.Success)
			assert.Contains(t, body.Message, "Cross-site login request rejected")
		})
	}
}

func TestFetchCustomOAuthDiscovery_RejectsSSRF(t *testing.T) {
	cases := []struct {
		name     string
		payload  string
		wantText string
	}{
		{
			name:     "loopback well-known blocked",
			payload:  `{"well_known_url":"http://127.0.0.1/.well-known/openid-configuration"}`,
			wantText: "Invalid Discovery URL:",
		},
		{
			name:     "link-local metadata issuer blocked",
			payload:  `{"issuer_url":"http://169.254.169.254"}`,
			wantText: "Invalid Discovery URL:",
		},
		{
			name:     "non-http scheme blocked",
			payload:  `{"well_known_url":"file:///etc/passwd"}`,
			wantText: "Invalid Discovery URL. Only http and https are supported",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			req := httptest.NewRequest(http.MethodPost, "/api/custom-oauth-provider/discovery", strings.NewReader(tc.payload))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept-Language", "en")
			c.Request = req

			FetchCustomOAuthDiscovery(c)

			var body struct {
				Success bool   `json:"success"`
				Message string `json:"message"`
			}
			require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &body))
			assert.False(t, body.Success)
			assert.Contains(t, body.Message, tc.wantText)
		})
	}
}

func TestPasswordResetUsesStoredEmailAndSingleUseToken(t *testing.T) {
	require.NoError(t, i18n.Init())
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.UserSession{}))
	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousType := common.MainDatabaseType()
	previousMaster := common.IsMasterNode
	previousRedis := common.RedisEnabled
	previousServerAddress := system_setting.ServerAddress
	previousValidMinutes := common.VerificationValidMinutes
	previousSMTPServer := common.SMTPServer
	previousSMTPAccount := common.SMTPAccount
	previousSMTPFrom := common.SMTPFrom

	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.IsMasterNode = false
	t.Setenv("LOG_SQL_DSN", "")
	model.DB = db
	require.NoError(t, model.InitLogDB())
	common.RedisEnabled = false
	system_setting.ServerAddress = "https://gateway.example"

	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.SetMainDatabaseType(previousType)
		common.IsMasterNode = previousMaster
		common.RedisEnabled = previousRedis
		system_setting.ServerAddress = previousServerAddress
		common.VerificationValidMinutes = previousValidMinutes
		common.SMTPServer = previousSMTPServer
		common.SMTPAccount = previousSMTPAccount
		common.SMTPFrom = previousSMTPFrom
		common.DeleteKey("victim+tag@example.com", common.PasswordResetPurpose)
		common.DeleteKey("victim+tag@exámple.com", common.PasswordResetPurpose)
	})

	originalHash, err := common.HashAccountPassword("OriginalPass123!")
	require.NoError(t, err)
	victim := model.User{
		Username:    "victim",
		Password:    originalHash,
		Email:       "Victim+Tag@Example.com",
		AffCode:     "vic1",
		Status:      common.UserStatusEnabled,
		AuthVersion: 1,
	}
	require.NoError(t, db.Create(&victim).Error)
	// Also ensure a look-alike email stored alongside does not confuse lookup.
	require.NoError(t, db.Create(&model.User{
		Username: "other",
		Password: originalHash,
		Email:    "victim+tag@exàmple.com",
		AffCode:  "oth1",
		Status:   common.UserStatusEnabled,
	}).Error)

	type deliveredEmail struct {
		To   string `json:"to"`
		HTML string `json:"html"`
	}
	var delivered []deliveredEmail
	failDelivery := false
	var replacementCode string
	emailServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body deliveredEmail
		require.NoError(t, common.DecodeJson(r.Body, &body))
		delivered = append(delivered, body)
		if failDelivery {
			if replacementCode != "" {
				common.RegisterVerificationCodeWithKey(model.NormalizeEmail(victim.Email), replacementCode, common.PasswordResetPurpose)
			}
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"success":false,"message":"smtp down"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer emailServer.Close()

	common.SMTPServer = "smtp.mx.cloudflare.net"
	common.SMTPAccount = "api_token"
	common.SMTPFrom = "sender@example.com"
	t.Setenv("CLOUDFLARE_EMAIL_WORKER_URL", emailServer.URL)
	t.Setenv("CLOUDFLARE_EMAIL_RELAY_SECRET", "test-relay-secret")

	tokenRe := regexp.MustCompile(`https://gateway\.example/user/reset\?email=([^&'"<\s]+)&token=([0-9a-f]+)`)

	// 1. Accent look-alike address does not match victim and sends no mail.
	resp := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(resp)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/reset_password?email="+url.QueryEscape("victim+tag@exámple.com"), nil)
	SendPasswordResetEmail(ctx)
	require.Equal(t, http.StatusOK, resp.Code)
	assert.Contains(t, resp.Body.String(), `"success":true`)
	assert.Empty(t, delivered)

	// 2. Preserve the mailbox on file for delivery, but use the normalized key in the URL.
	resp = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(resp)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/reset_password?email="+url.QueryEscape("VICTIM+TAG@EXAMPLE.COM"), nil)
	SendPasswordResetEmail(ctx)
	require.Equal(t, http.StatusOK, resp.Code)
	require.Len(t, delivered, 1)
	assert.Equal(t, victim.Email, delivered[0].To)
	matches := tokenRe.FindStringSubmatch(delivered[0].HTML)
	require.Len(t, matches, 3)
	assert.Equal(t, url.QueryEscape("victim+tag@example.com"), matches[1])
	token := matches[2]

	// 3. Redeeming with look-alike email fails even with the real token.
	resp = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(resp)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/reset", strings.NewReader(`{"email":"victim+tag@exámple.com","token":"`+token+`"}`))
	ResetPassword(ctx)
	assert.Contains(t, resp.Body.String(), `"success":false`)

	// 4. Redeeming once with the real email resets the password and rotates auth version.
	resp = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(resp)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/reset", strings.NewReader(`{"email":"Victim+Tag@Example.com","token":"`+token+`"}`))
	ResetPassword(ctx)
	require.Equal(t, http.StatusOK, resp.Code)
	var resetResp struct {
		Success bool   `json:"success"`
		Data    string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(resp.Body.Bytes(), &resetResp))
	require.True(t, resetResp.Success)
	require.NotEmpty(t, resetResp.Data)

	var updated model.User
	require.NoError(t, db.First(&updated, victim.Id).Error)
	assert.True(t, common.ValidatePasswordAndHash(resetResp.Data, updated.Password))
	assert.False(t, common.ValidatePasswordAndHash("OriginalPass123!", updated.Password))
	assert.Equal(t, int64(2), updated.AuthVersion)

	// 5. Replaying the same token is rejected.
	resp = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(resp)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/reset", strings.NewReader(`{"email":"victim+tag@example.com","token":"`+token+`"}`))
	ResetPassword(ctx)
	assert.Contains(t, resp.Body.String(), `"success":false`)

	// 6. Failed delivery revokes the generated token so no undelivered code remains active.
	failDelivery = true
	resp = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(resp)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/reset_password?email="+url.QueryEscape("victim+tag@example.com"), nil)
	SendPasswordResetEmail(ctx)
	require.Len(t, delivered, 2)
	failedMatches := tokenRe.FindStringSubmatch(delivered[1].HTML)
	require.Len(t, failedMatches, 3)
	assert.False(t, common.VerifyCodeWithKey("victim+tag@example.com", failedMatches[2], common.PasswordResetPurpose))

	// A late delivery failure must not revoke the code issued by a newer request.
	replacementCode = common.GenerateVerificationCode(0)
	ctx, _ = gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/reset_password?email="+url.QueryEscape(victim.Email), nil)
	SendPasswordResetEmail(ctx)
	require.Len(t, delivered, 3)
	assert.True(t, common.ConsumeCodeWithKey(model.NormalizeEmail(victim.Email), replacementCode, common.PasswordResetPurpose))

	// 7. Expired token is rejected and cleared.
	failDelivery = false
	common.VerificationValidMinutes = 0
	common.RegisterVerificationCodeWithKey("victim+tag@example.com", "expired-token-value", common.PasswordResetPurpose)
	resp = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(resp)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/api/user/reset", strings.NewReader(`{"email":"victim+tag@example.com","token":"expired-token-value"}`))
	ResetPassword(ctx)
	assert.Contains(t, resp.Body.String(), `"success":false`)
}

func TestSendEmailVerificationNumericCodeAndFailedDeliveryCleanup(t *testing.T) {
	require.NoError(t, i18n.Init())
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))

	previousDB := model.DB
	previousLogDB := model.LOG_DB
	previousType := common.MainDatabaseType()
	previousMaster := common.IsMasterNode
	previousRedis := common.RedisEnabled
	previousSMTPServer := common.SMTPServer
	previousSMTPAccount := common.SMTPAccount
	previousSMTPFrom := common.SMTPFrom

	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.IsMasterNode = false
	t.Setenv("LOG_SQL_DSN", "")
	model.DB = db
	require.NoError(t, model.InitLogDB())
	common.RedisEnabled = false

	const targetEmail = "signup-otp@example.com"
	t.Cleanup(func() {
		model.DB = previousDB
		model.LOG_DB = previousLogDB
		common.SetMainDatabaseType(previousType)
		common.IsMasterNode = previousMaster
		common.RedisEnabled = previousRedis
		common.SMTPServer = previousSMTPServer
		common.SMTPAccount = previousSMTPAccount
		common.SMTPFrom = previousSMTPFrom
		common.DeleteKey(targetEmail, common.EmailVerificationPurpose)
	})

	type deliveredEmail struct {
		To   string `json:"to"`
		HTML string `json:"html"`
	}
	var (
		mu              sync.Mutex
		delivered       []deliveredEmail
		failDelivery    bool
		holdDelivery    bool
		enteredDelivery chan struct{}
		releaseDelivery chan struct{}
	)
	emailServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body deliveredEmail
		require.NoError(t, common.DecodeJson(r.Body, &body))
		mu.Lock()
		delivered = append(delivered, body)
		shouldFail := failDelivery
		shouldHold := holdDelivery
		entered := enteredDelivery
		release := releaseDelivery
		mu.Unlock()
		if shouldHold {
			entered <- struct{}{}
			<-release
		}
		if shouldFail {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"success":false,"message":"smtp down"}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"success":true}`))
	}))
	defer emailServer.Close()

	common.SMTPServer = "smtp.mx.cloudflare.net"
	common.SMTPAccount = "api_token"
	common.SMTPFrom = "sender@example.com"
	t.Setenv("CLOUDFLARE_EMAIL_WORKER_URL", emailServer.URL)
	t.Setenv("CLOUDFLARE_EMAIL_RELAY_SECRET", "test-relay-secret")

	codeRe := regexp.MustCompile(`<strong>(\d{6})</strong>`)

	// 1. Successful delivery sends a 6-digit numeric code and stores it for single-use consume.
	resp := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(resp)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/verification?email="+url.QueryEscape(targetEmail), nil)
	SendEmailVerification(ctx)
	require.Equal(t, http.StatusOK, resp.Code)
	assert.Contains(t, resp.Body.String(), `"success":true`)
	require.Len(t, delivered, 1)
	assert.Equal(t, targetEmail, delivered[0].To)
	matches := codeRe.FindStringSubmatch(delivered[0].HTML)
	require.Len(t, matches, 2)
	assert.True(t, common.ConsumeCodeWithKey(targetEmail, matches[1], common.EmailVerificationPurpose))
	assert.False(t, common.ConsumeCodeWithKey(targetEmail, matches[1], common.EmailVerificationPurpose))

	// 2. Failed delivery revokes the undelivered verification code.
	failDelivery = true
	resp = httptest.NewRecorder()
	ctx, _ = gin.CreateTestContext(resp)
	ctx.Request = httptest.NewRequest(http.MethodGet, "/api/verification?email="+url.QueryEscape(targetEmail), nil)
	SendEmailVerification(ctx)
	require.Equal(t, http.StatusOK, resp.Code)
	assert.Contains(t, resp.Body.String(), `"success":false`)
	require.Len(t, delivered, 2)
	failedMatches := codeRe.FindStringSubmatch(delivered[1].HTML)
	require.Len(t, failedMatches, 2)
	assert.False(t, common.VerifyCodeWithKey(targetEmail, failedMatches[1], common.EmailVerificationPurpose))

	// 3. Six concurrent late delivery failures must not increment attempts on or revoke a single newer code.
	const lateFailures = 6
	const replacementCode = "replacement-otp"
	enteredDelivery = make(chan struct{}, lateFailures)
	releaseDelivery = make(chan struct{})
	mu.Lock()
	holdDelivery = true
	mu.Unlock()

	var wg sync.WaitGroup
	for range lateFailures {
		wg.Go(func() {
			r := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(r)
			c.Request = httptest.NewRequest(http.MethodGet, "/api/verification?email="+url.QueryEscape(targetEmail), nil)
			SendEmailVerification(c)
		})
	}
	for range lateFailures {
		<-enteredDelivery
	}
	common.RegisterVerificationCodeWithKey(targetEmail, replacementCode, common.EmailVerificationPurpose)
	close(releaseDelivery)
	wg.Wait()

	mu.Lock()
	totalDelivered := len(delivered)
	mu.Unlock()
	require.Equal(t, 2+lateFailures, totalDelivered)
	assert.True(t, common.ConsumeCodeWithKey(targetEmail, replacementCode, common.EmailVerificationPurpose))
}

func TestOAuthRegistrationPersistsInviter(t *testing.T) {
	require.NoError(t, i18n.Init())
	db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.Log{}, &model.ExternalIdentityClaim{})
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis, oldRegister := common.RedisEnabled, common.RegisterEnabled
	oldNew, oldInvitee, oldInviter := common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter
	model.DB, model.LOG_DB = db, db
	common.SetDatabaseTypes(dialect, dialect)
	common.RedisEnabled, common.RegisterEnabled = false, true
	common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter = 0, 0, 0
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled, common.RegisterEnabled = oldRedis, oldRegister
		common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter = oldNew, oldInvitee, oldInviter
	})
	inviter := model.User{Username: "inviter", AffCode: "valid-aff", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(&inviter).Error)
	for _, tc := range []struct {
		name, code string
		want       int
	}{
		{"valid", "valid-aff", inviter.Id}, {"missing", "", 0}, {"invalid", "unknown-aff", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, "/api/oauth/github", nil)
			provider := &oauth.GitHubProvider{}
			identity := &oauth.OAuthUser{ProviderUserID: "inviter-test-" + tc.name, Username: "oauth-" + tc.name}
			created, err := findOrCreateOAuthUser(ctx, "github", provider, identity, tc.code)
			require.NoError(t, err)
			var stored model.User
			require.NoError(t, db.First(&stored, created.Id).Error)
			assert.Equal(t, tc.want, stored.InviterId)
			assert.Equal(t, identity.ProviderUserID, stored.GitHubId)
			existing, err := findOrCreateOAuthUser(ctx, "github", provider, identity, "valid-aff")
			require.NoError(t, err)
			assert.Equal(t, created.Id, existing.Id)
			require.NoError(t, db.First(&stored, created.Id).Error)
			assert.Equal(t, tc.want, stored.InviterId, "login must not reassign the inviter")
		})
	}
}

func TestAntiAbuseEmailBlocklistLoginThrottleAndTwoStepRegister(t *testing.T) {
	require.NoError(t, i18n.Init())
	db, dialect := openTaskDialectDatabase(t, &model.User{}, &model.UserAuthIdentity{}, &model.Log{}, &model.AuditLog{}, &model.Token{}, &model.UserSession{}, &model.UserAccessToken{}, &model.TwoFA{}, &model.PasskeyCredential{}, &model.AuthFlow{}, &model.ExternalIdentityClaim{}, &model.Option{})
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldMain, oldLog := common.MainDatabaseType(), common.LogDatabaseType()
	oldRedis := common.RedisEnabled
	oldReg, oldPwdReg, oldPwdLogin := common.RegisterEnabled, common.PasswordRegisterEnabled, common.PasswordLoginEnabled
	oldEmailVerify, oldTurnstile := common.EmailVerificationEnabled, common.TurnstileCheckEnabled
	oldDomainRestrict, oldDomainWhitelist := common.EmailDomainRestrictionEnabled, common.EmailDomainWhitelist
	oldDisposableBlock, oldDomainBlacklist := common.DisposableEmailBlockEnabled, common.EmailDomainBlacklist
	oldGenTok := constant.GenerateDefaultToken
	oldOptionMap := common.OptionMap
	model.DB, model.LOG_DB = db, db
	common.OptionMap = make(map[string]string)
	common.SetDatabaseTypes(dialect, dialect)
	common.RedisEnabled = false
	common.RegisterEnabled, common.PasswordRegisterEnabled, common.PasswordLoginEnabled = true, true, true
	common.EmailDomainRestrictionEnabled = false
	common.DisposableEmailBlockEnabled = true
	common.EmailDomainBlacklist = nil
	constant.GenerateDefaultToken = false
	middleware.ResetLoginFailureState()
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.OptionMap = oldOptionMap
		common.SetDatabaseTypes(oldMain, oldLog)
		common.RedisEnabled = oldRedis
		common.RegisterEnabled, common.PasswordRegisterEnabled, common.PasswordLoginEnabled = oldReg, oldPwdReg, oldPwdLogin
		common.EmailVerificationEnabled, common.TurnstileCheckEnabled = oldEmailVerify, oldTurnstile
		common.EmailDomainRestrictionEnabled, common.EmailDomainWhitelist = oldDomainRestrict, oldDomainWhitelist
		common.DisposableEmailBlockEnabled, common.EmailDomainBlacklist = oldDisposableBlock, oldDomainBlacklist
		constant.GenerateDefaultToken = oldGenTok
		middleware.ResetLoginFailureState()
	})

	t.Run("disposable and blacklisted email domains are rejected on verification and register", func(t *testing.T) {
		common.EmailVerificationEnabled = false
		common.TurnstileCheckEnabled = false
		for i, tc := range []struct {
			name      string
			email     string
			blacklist []string
			blockOn   bool
			wantOK    bool
		}{
			{"builtin exact", "bot@guerrillamailblock.com", nil, true, false},
			{"builtin subdomain", "bot@sub.mailto.plus", nil, true, false},
			{"custom blacklist exact", "bot@temp-custom.test", []string{"temp-custom.test"}, true, false},
			{"custom blacklist subdomain", "bot@a.b.temp-custom.test", []string{"TEMP-CUSTOM.TEST"}, false, false},
			{"corporate allowed", "alice@company.example", nil, true, true},
			{"builtin toggle off allows builtin", "dev@mailinator.com", nil, false, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				common.DisposableEmailBlockEnabled = tc.blockOn
				common.EmailDomainBlacklist = tc.blacklist

				wVerify := httptest.NewRecorder()
				cVerify, _ := gin.CreateTestContext(wVerify)
				cVerify.Request = httptest.NewRequest(http.MethodGet, "/api/verification?email="+url.QueryEscape(tc.email), nil)
				SendEmailVerification(cVerify)
				if tc.wantOK {
					assert.NotContains(t, wVerify.Body.String(), "not allowed by the administrator")
				} else {
					assert.Contains(t, wVerify.Body.String(), "not allowed by the administrator")
				}

				body, err := common.Marshal(map[string]string{
					"username": fmt.Sprintf("u%d", i+1),
					"password": "StrongPassword123!",
					"email":    tc.email,
				})
				require.NoError(t, err)
				wReg := httptest.NewRecorder()
				cReg, _ := gin.CreateTestContext(wReg)
				cReg.Request = httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(string(body)))
				cReg.Request.Header.Set("Content-Type", "application/json")
				Register(cReg)
				if tc.wantOK {
					assert.Contains(t, wReg.Body.String(), `"success":true`)
				} else {
					assert.Contains(t, wReg.Body.String(), "not allowed by the administrator")
				}
			})
		}
		common.DisposableEmailBlockEnabled = true
		common.EmailDomainBlacklist = nil
	})

	t.Run("two-step email register works with turnstile enabled and rejects invalid otp", func(t *testing.T) {
		common.EmailVerificationEnabled = true
		common.TurnstileCheckEnabled = true
		r := gin.New()
		r.POST("/api/user/register", middleware.TurnstileCheckForRegister(), Register)

		postReg := func(code string) *httptest.ResponseRecorder {
			body, err := common.Marshal(map[string]string{
				"username":          "twostepuser",
				"password":          "StrongPassword123!",
				"email":             "realuser@company.example",
				"verification_code": code,
			})
			require.NoError(t, err)
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/user/register", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)
			return w
		}

		common.RegisterVerificationCodeWithKey("realuser@company.example", "654321", common.EmailVerificationPurpose)
		assert.Contains(t, postReg("000000").Body.String(), "Verification code is incorrect")
		assert.Contains(t, postReg("654321").Body.String(), `"success":true`)
		// Replaying the consumed OTP fails.
		assert.Contains(t, postReg("654321").Body.String(), "Verification code is incorrect")
	})

	t.Run("login throttles repeated failures per account including unknown users and resets on success", func(t *testing.T) {
		common.TurnstileCheckEnabled = false
		middleware.ResetLoginFailureState()
		hash, err := common.Password2Hash("CorrectPass123!")
		require.NoError(t, err)
		require.NoError(t, db.Create(&model.User{
			Username: "victim_user",
			Email:    "victim@company.example",
			Password: hash,
			Role:     common.RoleCommonUser,
			Status:   common.UserStatusEnabled,
		}).Error)

		postLogin := func(username, password string) *httptest.ResponseRecorder {
			body, err := common.Marshal(map[string]string{"username": username, "password": password})
			require.NoError(t, err)
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/api/user/login", strings.NewReader(string(body)))
			c.Request.Header.Set("Content-Type", "application/json")
			Login(c)
			return w
		}

		// Non-existent account is throttled identically to prevent enumeration.
		for range middleware.LoginFailureMaxAttempts {
			w := postLogin("nobody@company.example", "WrongPass!")
			assert.Equal(t, http.StatusOK, w.Code)
			assert.Contains(t, w.Body.String(), "Username or password is incorrect")
		}
		wUnknownBlocked := postLogin("nobody@company.example", "WrongPass!")
		assert.Equal(t, http.StatusTooManyRequests, wUnknownBlocked.Code)
		assert.NotEmpty(t, wUnknownBlocked.Header().Get("Retry-After"))
		assert.Contains(t, wUnknownBlocked.Body.String(), "Too many failed login attempts")

		// Existing account resets failures after valid login.
		for range middleware.LoginFailureMaxAttempts - 1 {
			assert.Equal(t, http.StatusOK, postLogin("victim_user", "WrongPass!").Code)
		}
		wOK := postLogin("victim_user", "CorrectPass123!")
		assert.Equal(t, http.StatusOK, wOK.Code)
		assert.Contains(t, wOK.Body.String(), `"success":true`)
		// Counter was cleared, so another wrong password returns generic error instead of 429.
		wAfterReset := postLogin("victim_user", "WrongPass!")
		assert.Equal(t, http.StatusOK, wAfterReset.Code)
		assert.Contains(t, wAfterReset.Body.String(), "Username or password is incorrect")
	})

	t.Run("EmailDomainBlacklist option trims and lowercases entries", func(t *testing.T) {
		require.NoError(t, model.UpdateOption("EmailDomainBlacklist", " Foo.Test , , BAR.test "))
		assert.Equal(t, []string{"foo.test", "bar.test"}, common.EmailDomainBlacklist)
		_, err := service.ValidateAccountEmail("x@sub.foo.test")
		assert.ErrorIs(t, err, service.ErrAccountEmailRestricted)
		// Suffix lookalike must not false-positive.
		_, err = service.ValidateAccountEmail("x@evilmailto.plus")
		assert.NoError(t, err)
		// Whitelist exempts built-in disposable list, but explicit blacklist still overrides whitelist.
		common.EmailDomainRestrictionEnabled = true
		common.EmailDomainWhitelist = []string{"mailinator.com", "foo.test"}
		_, err = service.ValidateAccountEmail("x@mailinator.com")
		assert.NoError(t, err)
		_, err = service.ValidateAccountEmail("x@foo.test")
		assert.ErrorIs(t, err, service.ErrAccountEmailRestricted)
		common.EmailDomainRestrictionEnabled = false
		require.NoError(t, model.UpdateOption("DisposableEmailBlockEnabled", "false"))
		assert.False(t, common.DisposableEmailBlockEnabled)
	})
}
