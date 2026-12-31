package controller

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubSMSProvider struct {
	lastPhone string
	lastCode  string
	lastTTL   int
	sendErr   error
	sendCount int
}

func (s *stubSMSProvider) SendOTP(_ context.Context, phoneE164, code string, ttlMinutes int) error {
	s.sendCount++
	s.lastPhone = phoneE164
	s.lastCode = code
	s.lastTTL = ttlMinutes
	return s.sendErr
}

func newMobileNativeAuthRouter() *gin.Engine {
	r := gin.New()
	r.Use(middleware.RequestId(), middleware.AccessTokenAudit())
	r.GET("/api/oauth/wechat-open", WeChatOpenWebCallback)
	user := r.Group("/api/user")
	{
		user.POST("/auth/sms/send", SendSMSAuthCode)
		user.POST("/auth/sms/verify", VerifySMSAuthLogin)
		user.POST("/auth/sms/bind", middleware.UserAuth(), BindSMSPhone)
		user.POST("/auth/email/send", SendEmailAuthCode)
		user.POST("/auth/email/verify", VerifyEmailAuthLogin)
		user.POST("/auth/google", GoogleAuthLogin)
		user.POST("/auth/wechat-open/web/start", StartWeChatOpenWebAuth)
		user.POST("/auth/wechat-open/app", WeChatOpenAppLogin)
		user.POST("/auth/wechat-open/bind", middleware.UserAuth(), BindWeChatOpen)
		user.POST("/auth/apple", AppleAuthLogin)
		user.POST("/auth/apple/bind", middleware.UserAuth(), BindAppleAuth)
		user.POST("/auth/mobile/logout", middleware.UserAuth(), MobileAuthLogout)
		user.GET("/self", middleware.UserAuth(), GetSelf)
	}
	return r
}

func postMobileJSON(router *gin.Engine, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	raw, _ := common.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestMobileNativeAuthVolcengineSMSSigningAndSend(t *testing.T) {
	var gotAuth, gotDate, gotSHA, gotAction, gotVersion, gotBody string
	var statusCode int = http.StatusOK
	var respPayload string = `{"ResponseMetadata":{"RequestId":"req-1"}}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotDate = r.Header.Get("X-Date")
		gotSHA = r.Header.Get("X-Content-Sha256")
		gotAction = r.URL.Query().Get("Action")
		gotVersion = r.URL.Query().Get("Version")
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(r.Body)
		gotBody = buf.String()
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(respPayload))
	}))
	defer srv.Close()

	provider := &service.VolcengineSMSProvider{
		AccessKey:  "ak-test",
		SecretKey:  "sk-test-secret",
		Region:     "cn-beijing",
		Endpoint:   srv.URL,
		Account:    "acct-1",
		Sign:       "TestSign",
		TemplateID: "tpl-1",
		HTTPClient: srv.Client(),
	}

	err := provider.SendOTP(context.Background(), "+8613800138000", "123456", 5)
	require.NoError(t, err)
	assert.Equal(t, "SendSms", gotAction)
	assert.Equal(t, "2020-01-01", gotVersion)
	assert.True(t, strings.HasPrefix(gotAuth, "HMAC-SHA256 Credential=ak-test/"))
	assert.Contains(t, gotAuth, "/cn-beijing/volcSMS/request")
	assert.NotEmpty(t, gotDate)
	sum := sha256.Sum256([]byte(gotBody))
	assert.Equal(t, hex.EncodeToString(sum[:]), gotSHA)
	assert.Contains(t, gotBody, `"PhoneNumbers":"13800138000"`)
	assert.NotContains(t, gotBody, "+86")

	statusCode = http.StatusOK
	respPayload = `{"ResponseMetadata":{"Error":{"Code":"InvalidParameter","Message":"bad sign"}}}`
	err = provider.SendOTP(context.Background(), "+8613800138000", "123456", 5)
	require.Error(t, err)
	assert.ErrorIs(t, err, service.ErrSMSProviderFailed)
	assert.NotContains(t, err.Error(), "sk-test-secret")
	assert.NotContains(t, err.Error(), "123456")

	statusCode = http.StatusBadGateway
	respPayload = `{}`
	err = provider.SendOTP(context.Background(), "+8613800138000", "123456", 5)
	require.ErrorIs(t, err, service.ErrSMSProviderFailed)
}

func TestMobileNativeAuthSMSFlowAndProtections(t *testing.T) {
	db := setupDesktopEmbedSSOTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserAuthIdentity{}, &model.UserOAuthBinding{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	prevReg := common.RegisterEnabled
	prevTurnstile := common.TurnstileCheckEnabled
	common.RegisterEnabled = true
	common.TurnstileCheckEnabled = true
	t.Cleanup(func() {
		common.RegisterEnabled = prevReg
		common.TurnstileCheckEnabled = prevTurnstile
		service.ResetSMSRateLimitState()
	})

	stub := &stubSMSProvider{}
	t.Cleanup(service.SetSMSProviderOverride(stub))
	t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
		SMSAuthEnabled:       true,
		SMSProvider:          "volcengine",
		SMSOTPTTLSeconds:     300,
		SMSTurnstileRequired: true,
	}))
	service.ResetSMSRateLimitState()
	router := newMobileNativeAuthRouter()

	// Turnstile cannot be bypassed by self-declared client_type=mobile_app.
	webNoTurnstile := postMobileJSON(router, "/api/user/auth/sms/send", map[string]string{
		"phone":       "13800138001",
		"client_type": "web",
	}, nil)
	assert.Equal(t, http.StatusOK, webNoTurnstile.Code)
	assert.Contains(t, webNoTurnstile.Body.String(), "Turnstile token is empty")
	mobileNoTurnstile := postMobileJSON(router, "/api/user/auth/sms/send", map[string]string{
		"phone":       "13800138001",
		"client_type": "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusOK, mobileNoTurnstile.Code)
	assert.Contains(t, mobileNoTurnstile.Body.String(), "Turnstile token is empty")
	assert.Equal(t, 0, stub.sendCount)

	// Disable Turnstile for unit tests covering OTP lifecycle & protections.
	common.TurnstileCheckEnabled = false

	// Unknown challenge_token returns the same generic error (never HTTP 502).
	unknownVerify := postMobileJSON(router, "/api/user/auth/sms/verify", map[string]string{
		"phone":           "13800138001",
		"challenge_token": "nonexistent-challenge-token",
		"code":            "123456",
		"client_type":     "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusOK, unknownVerify.Code)
	assert.Contains(t, unknownVerify.Body.String(), "Verification code is incorrect or has expired")
	assert.NotContains(t, unknownVerify.Body.String(), "Failed to send")

	// Mobile App SMS succeeds and normalizes +86.
	sendRes := postMobileJSON(router, "/api/user/auth/sms/send", map[string]string{
		"phone":       "138-0013-8001",
		"client_type": "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, sendRes.Code)
	var sendBody struct {
		Success bool `json:"success"`
		Data    struct {
			ChallengeToken string `json:"challenge_token"`
			ExpiresIn      int    `json:"expires_in"`
			Cooldown       int    `json:"cooldown"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(sendRes.Body.Bytes(), &sendBody))
	require.True(t, sendBody.Success, sendRes.Body.String())
	assert.NotEmpty(t, sendBody.Data.ChallengeToken)
	assert.Equal(t, 300, sendBody.Data.ExpiresIn)
	assert.Equal(t, 60, sendBody.Data.Cooldown)
	assert.Equal(t, "+8613800138001", stub.lastPhone)
	assert.Len(t, stub.lastCode, 6)
	assert.NotContains(t, sendRes.Body.String(), stub.lastCode)

	// Cooldown blocks immediate re-send with HTTP 429.
	cdRes := postMobileJSON(router, "/api/user/auth/sms/send", map[string]string{
		"phone":       "+8613800138001",
		"client_type": "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusTooManyRequests, cdRes.Code)

	// 5 wrong attempts lock out the challenge, even if the 6th uses the right code.
	for range 5 {
		bad := postMobileJSON(router, "/api/user/auth/sms/verify", map[string]string{
			"phone":           "13800138001",
			"challenge_token": sendBody.Data.ChallengeToken,
			"code":            "000000",
			"client_type":     "mobile_app",
		}, nil)
		assert.Contains(t, bad.Body.String(), `"success":false`)
	}
	locked := postMobileJSON(router, "/api/user/auth/sms/verify", map[string]string{
		"phone":           "13800138001",
		"challenge_token": sendBody.Data.ChallengeToken,
		"code":            stub.lastCode,
		"client_type":     "mobile_app",
	}, nil)
	assert.Contains(t, locked.Body.String(), `"success":false`)

	// Expired OTP is rejected.
	service.ResetSMSRateLimitState()
	sendExpired := postMobileJSON(router, "/api/user/auth/sms/send", map[string]string{
		"phone":       "13800138002",
		"client_type": "mobile_app",
	}, nil)
	var expBody struct {
		Data struct {
			ChallengeToken string `json:"challenge_token"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(sendExpired.Body.Bytes(), &expBody))
	require.NoError(t, db.Model(&model.AuthFlow{}).Where("purpose = ?", model.AuthFlowPurposeSMSOTP).
		Update("expires_at", time.Now().Add(-time.Minute)).Error)
	expVerify := postMobileJSON(router, "/api/user/auth/sms/verify", map[string]string{
		"phone":           "13800138002",
		"challenge_token": expBody.Data.ChallengeToken,
		"code":            stub.lastCode,
		"client_type":     "mobile_app",
	}, nil)
	assert.Contains(t, expVerify.Body.String(), `"success":false`)

	// Happy path login issues least-privilege mobile Bearer token and prevents replay.
	service.ResetSMSRateLimitState()
	sendOK := postMobileJSON(router, "/api/user/auth/sms/send", map[string]string{
		"phone":       "13800138003",
		"client_type": "mobile_app",
	}, nil)
	var okSend struct {
		Data struct {
			ChallengeToken string `json:"challenge_token"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(sendOK.Body.Bytes(), &okSend))
	loginRes := postMobileJSON(router, "/api/user/auth/sms/verify", map[string]string{
		"phone":           "13800138003",
		"challenge_token": okSend.Data.ChallengeToken,
		"code":            stub.lastCode,
		"client_type":     "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, loginRes.Code)
	var loginBody struct {
		Success bool `json:"success"`
		Data    struct {
			AccessToken string   `json:"access_token"`
			TokenType   string   `json:"token_type"`
			Scopes      []string `json:"scopes"`
			User        struct {
				ID          int    `json:"id"`
				PhoneMasked string `json:"phone_masked"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(loginRes.Body.Bytes(), &loginBody))
	require.True(t, loginBody.Success, loginRes.Body.String())
	assert.Equal(t, "Bearer", loginBody.Data.TokenType)
	assert.Equal(t, "+86138****8003", loginBody.Data.User.PhoneMasked)
	assert.Contains(t, loginBody.Data.Scopes, "influencer_creation:write")
	assert.NotContains(t, loginBody.Data.Scopes, "account_security:write")

	replayRes := postMobileJSON(router, "/api/user/auth/sms/verify", map[string]string{
		"phone":           "13800138003",
		"challenge_token": okSend.Data.ChallengeToken,
		"code":            stub.lastCode,
		"client_type":     "mobile_app",
	}, nil)
	assert.Contains(t, replayRes.Body.String(), `"success":false`)

	// GET /api/user/self works with mobile Bearer token and returns masked phone.
	selfReq := httptest.NewRequest(http.MethodGet, "/api/user/self", nil)
	selfReq.Header.Set("Authorization", "Bearer "+loginBody.Data.AccessToken)
	selfW := httptest.NewRecorder()
	router.ServeHTTP(selfW, selfReq)
	require.Equal(t, http.StatusOK, selfW.Code)
	assert.Contains(t, selfW.Body.String(), "+86138****8003")
	assert.NotContains(t, selfW.Body.String(), "13800138003")

	// Mobile logout revokes the Bearer token.
	logoutRes := postMobileJSON(router, "/api/user/auth/mobile/logout", map[string]string{}, map[string]string{
		"Authorization": "Bearer " + loginBody.Data.AccessToken,
	})
	require.Equal(t, http.StatusOK, logoutRes.Code)
	selfAfterLogout := httptest.NewRecorder()
	selfReq2 := httptest.NewRequest(http.MethodGet, "/api/user/self", nil)
	selfReq2.Header.Set("Authorization", "Bearer "+loginBody.Data.AccessToken)
	router.ServeHTTP(selfAfterLogout, selfReq2)
	assert.Equal(t, http.StatusUnauthorized, selfAfterLogout.Code)

	// Audit logs must not contain raw OTP code or raw Bearer token.
	var audits []model.AuditLog
	require.NoError(t, db.Find(&audits).Error)
	for _, entry := range audits {
		blob, _ := common.Marshal(entry)
		assert.NotContains(t, string(blob), stub.lastCode)
		assert.NotContains(t, string(blob), loginBody.Data.AccessToken)
	}

	// MFA-enabled account cannot bypass 2FA via client_type=mobile_app.
	require.NoError(t, db.Create(&model.TwoFA{UserId: loginBody.Data.User.ID, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
	service.ResetSMSRateLimitState()
	sendMFA := postMobileJSON(router, "/api/user/auth/sms/send", map[string]string{
		"phone":       "13800138003",
		"client_type": "mobile_app",
	}, nil)
	var mfaSend struct {
		Data struct {
			ChallengeToken string `json:"challenge_token"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(sendMFA.Body.Bytes(), &mfaSend))
	mfaRes := postMobileJSON(router, "/api/user/auth/sms/verify", map[string]string{
		"phone":           "13800138003",
		"challenge_token": mfaSend.Data.ChallengeToken,
		"code":            stub.lastCode,
		"client_type":     "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, mfaRes.Code)
	assert.Contains(t, mfaRes.Body.String(), `"require_verification":true`)
	assert.NotContains(t, mfaRes.Body.String(), `"access_token"`)

	// Hard-delete releases user_auth_identities rows.
	require.NoError(t, model.DeleteUserAuthIdentitiesByUserIdWithTx(db, loginBody.Data.User.ID))
	rows, err := model.GetUserAuthIdentitiesByUserId(loginBody.Data.User.ID)
	require.NoError(t, err)
	assert.Empty(t, rows)
}

func TestMobileNativeAuthSMSBindAndConflict(t *testing.T) {
	db := setupDesktopEmbedSSOTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserAuthIdentity{}, &model.UserOAuthBinding{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	stub := &stubSMSProvider{}
	t.Cleanup(service.SetSMSProviderOverride(stub))
	t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
		SMSAuthEnabled:       true,
		SMSProvider:          "volcengine",
		SMSOTPTTLSeconds:     300,
		SMSTurnstileRequired: false,
	}))
	service.ResetSMSRateLimitState()

	user := createDesktopEmbedTestUser(t, db, "binduser", common.RoleCommonUser)
	other := createDesktopEmbedTestUser(t, db, "otheruser", common.RoleCommonUser)
	require.NoError(t, model.BindUserAuthIdentityWithTx(db, other.Id, model.AuthIdentityProviderPhone, "+8613900001111", "sms"))

	rawPAT, patRow := createDesktopEmbedTestPAT(t, user.Id, "account_security:write", "profile:read")
	identity := service.AuthIdentity{UserID: user.Id, SessionID: model.AccessTokenSessionPrefix + strconv.Itoa(patRow.Id), UserAuthVersion: user.AuthVersion, SessionVersion: 1}
	ctxBytes, err := common.Marshal(service.AccountBindingContext{Provider: "phone"})
	require.NoError(t, err)
	router := newMobileNativeAuthRouter()

	// Bind new phone succeeds with step-up proof.
	sendRes := postMobileJSON(router, "/api/user/auth/sms/send", map[string]string{
		"phone": "13900002222", "intent": model.AuthFlowIntentBind, "client_type": "mobile_app",
	}, nil)
	var sendBody struct {
		Data struct {
			ChallengeToken string `json:"challenge_token"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(sendRes.Body.Bytes(), &sendBody))
	proof := issueSecurityEnrollmentProof(t, identity, service.VerificationOperation{Scope: service.VerificationScopeAccountBind, Context: ctxBytes}, service.VerificationMethodPassword)
	bindRes := postMobileJSON(router, "/api/user/auth/sms/bind", map[string]string{
		"phone": "13900002222", "challenge_token": sendBody.Data.ChallengeToken, "code": stub.lastCode,
	}, map[string]string{
		"Authorization":    "Bearer " + rawPAT,
		"X-Security-Proof": proof,
	})
	require.Equal(t, http.StatusOK, bindRes.Code)
	assert.Contains(t, bindRes.Body.String(), "+86139****2222")

	// Conflict when another user already owns the phone.
	service.ResetSMSRateLimitState()
	user2 := createDesktopEmbedTestUser(t, db, "binduser2", common.RoleCommonUser)
	rawPAT2, patRow2 := createDesktopEmbedTestPAT(t, user2.Id, "account_security:write", "profile:read")
	identity2 := service.AuthIdentity{UserID: user2.Id, SessionID: model.AccessTokenSessionPrefix + strconv.Itoa(patRow2.Id), UserAuthVersion: user2.AuthVersion, SessionVersion: 1}
	sendConflict := postMobileJSON(router, "/api/user/auth/sms/send", map[string]string{
		"phone": "13900001111", "intent": model.AuthFlowIntentBind, "client_type": "mobile_app",
	}, nil)
	var sendCBody struct {
		Data struct {
			ChallengeToken string `json:"challenge_token"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(sendConflict.Body.Bytes(), &sendCBody))
	proof2 := issueSecurityEnrollmentProof(t, identity2, service.VerificationOperation{Scope: service.VerificationScopeAccountBind, Context: ctxBytes}, service.VerificationMethodPassword)
	conflictRes := postMobileJSON(router, "/api/user/auth/sms/bind", map[string]string{
		"phone": "13900001111", "challenge_token": sendCBody.Data.ChallengeToken, "code": stub.lastCode,
	}, map[string]string{
		"Authorization":    "Bearer " + rawPAT2,
		"X-Security-Proof": proof2,
	})
	assert.Contains(t, conflictRes.Body.String(), `"success":false`)
	assert.Contains(t, conflictRes.Body.String(), "already been bound")
}

func TestMobileNativeAuthWeChatOpenUnionIDMergeAndFailClosed(t *testing.T) {
	db := setupDesktopEmbedSSOTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserAuthIdentity{}, &model.UserOAuthBinding{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	prevReg := common.RegisterEnabled
	common.RegisterEnabled = true
	t.Cleanup(func() { common.RegisterEnabled = prevReg })

	codeResponses := map[string]string{
		"web-code-1": `{"access_token":"t1","openid":"openid-web-1","unionid":"union-shared-1"}`,
		"app-code-1": `{"access_token":"t2","openid":"openid-app-1","unionid":"union-shared-1"}`,
		"no-union":   `{"access_token":"t3","openid":"openid-only-3"}`,
	}
	wxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := r.URL.Query().Get("code")
		resp, ok := codeResponses[code]
		if !ok {
			_, _ = w.Write([]byte(`{"errcode":40029,"errmsg":"invalid code"}`))
			return
		}
		_, _ = w.Write([]byte(resp))
	}))
	defer wxSrv.Close()

	t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
		WeChatOpenEnabled:      true,
		WeChatOpenWebAppID:     "wx-web-id",
		WeChatOpenWebAppSecret: "wx-web-secret",
		WeChatOpenAppID:        "wx-app-id",
		WeChatOpenAppSecret:    "wx-app-secret",
		WeChatOpenWebRedirect:  "https://example.com/api/oauth/wechat-open",
		WeChatOpenAPIBaseURL:   wxSrv.URL,
	}))
	router := newMobileNativeAuthRouter()

	// Web QR start issues state + browser-binding cookie.
	startRes := postMobileJSON(router, "/api/user/auth/wechat-open/web/start", map[string]string{}, nil)
	require.Equal(t, http.StatusOK, startRes.Code)
	var startBody struct {
		Success bool `json:"success"`
		Data    struct {
			State            string `json:"state"`
			AuthorizationURL string `json:"authorization_url"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(startRes.Body.Bytes(), &startBody))
	require.True(t, startBody.Success)
	parsedURL, err := url.Parse(startBody.Data.AuthorizationURL)
	require.NoError(t, err)
	assert.Equal(t, "wx-web-id", parsedURL.Query().Get("appid"))
	cookies := startRes.Result().Cookies()
	require.NotEmpty(t, cookies)

	// Callback without browser-binding cookie fails closed (403).
	noCookieReq := httptest.NewRequest(http.MethodGet, "/api/oauth/wechat-open?code=web-code-1&state="+url.QueryEscape(startBody.Data.State), nil)
	noCookieW := httptest.NewRecorder()
	router.ServeHTTP(noCookieW, noCookieReq)
	assert.Equal(t, http.StatusForbidden, noCookieW.Code)

	// Valid web callback creates account linked by unionid.
	cbReq := httptest.NewRequest(http.MethodGet, "/api/oauth/wechat-open?code=web-code-1&state="+url.QueryEscape(startBody.Data.State), nil)
	for _, ck := range cookies {
		cbReq.AddCookie(ck)
	}
	cbW := httptest.NewRecorder()
	router.ServeHTTP(cbW, cbReq)
	require.Equal(t, http.StatusOK, cbW.Code)
	var webLogin struct {
		Success bool `json:"success"`
		Data    struct {
			User struct {
				ID int `json:"id"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(cbW.Body.Bytes(), &webLogin))
	require.True(t, webLogin.Success, cbW.Body.String())
	require.Positive(t, webLogin.Data.User.ID)

	// Replayed state is rejected (403).
	replayReq := httptest.NewRequest(http.MethodGet, "/api/oauth/wechat-open?code=web-code-1&state="+url.QueryEscape(startBody.Data.State), nil)
	for _, ck := range cookies {
		replayReq.AddCookie(ck)
	}
	replayW := httptest.NewRecorder()
	router.ServeHTTP(replayW, replayReq)
	assert.Equal(t, http.StatusForbidden, replayW.Code)

	// Mobile app login with a different openid but same unionid resolves to the exact same User.Id.
	appRes := postMobileJSON(router, "/api/user/auth/wechat-open/app", map[string]string{"code": "app-code-1"}, nil)
	require.Equal(t, http.StatusOK, appRes.Code)
	var appLogin struct {
		Success bool `json:"success"`
		Data    struct {
			User struct {
				ID              int  `json:"id"`
				WeChatOpenBound bool `json:"wechat_open_bound"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(appRes.Body.Bytes(), &appLogin))
	require.True(t, appLogin.Success, appRes.Body.String())
	assert.Equal(t, webLogin.Data.User.ID, appLogin.Data.User.ID)
	assert.True(t, appLogin.Data.User.WeChatOpenBound)

	// Missing unionid fails closed (cannot fall back to openid).
	missingRes := postMobileJSON(router, "/api/user/auth/wechat-open/app", map[string]string{"code": "no-union"}, nil)
	assert.Equal(t, http.StatusBadRequest, missingRes.Code)
	_, err = service.ExchangeWeChatOpenCode(context.Background(), "wx-app-id", "wx-app-secret", "no-union")
	assert.True(t, errors.Is(err, service.ErrWeChatOpenMissingUnionID))
}

func TestMobileNativeAuthAppleJWKSAndValidation(t *testing.T) {
	db := setupDesktopEmbedSSOTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserAuthIdentity{}, &model.UserOAuthBinding{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	prevReg := common.RegisterEnabled
	common.RegisterEnabled = true
	t.Cleanup(func() { common.RegisterEnabled = prevReg })

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	const kid = "test-apple-kid-1"
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := base64.RawURLEncoding.EncodeToString(rsaKey.PublicKey.N.Bytes())
		e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaKey.PublicKey.E)).Bytes())
		body, _ := common.Marshal(map[string]any{
			"keys": []map[string]string{
				{"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256", "n": n, "e": e},
			},
		})
		_, _ = w.Write(body)
	}))
	defer jwksSrv.Close()

	service.ResetAppleJWKSCache()
	t.Cleanup(service.ResetAppleJWKSCache)
	t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
		AppleAuthEnabled:      true,
		AppleAllowedAudiences: []string{"app.xingjingpai"},
		AppleJWKSURL:          jwksSrv.URL,
	}))

	signToken := func(tokenKid, aud, sub, nonce string, exp time.Time) string {
		claims := jwt.MapClaims{
			"iss":            "https://appleid.apple.com",
			"aud":            aud,
			"sub":            sub,
			"email":          "creator@privaterelay.appleid.com",
			"email_verified": "true",
			"nonce":          nonce,
			"exp":            exp.Unix(),
			"iat":            time.Now().Unix(),
		}
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		tok.Header["kid"] = tokenKid
		signed, signErr := tok.SignedString(rsaKey)
		require.NoError(t, signErr)
		return signed
	}

	rawNonce := "nonce-abc-123"
	nonceSum := sha256.Sum256([]byte(rawNonce))
	hashedNonce := hex.EncodeToString(nonceSum[:])
	router := newMobileNativeAuthRouter()

	// Valid token + matching nonce logs in and sets apple_bound.
	validAppleToken := signToken(kid, "app.xingjingpai", "apple-sub-001", hashedNonce, time.Now().Add(time.Hour))
	okRes := postMobileJSON(router, "/api/user/auth/apple", map[string]string{
		"identity_token": validAppleToken,
		"raw_nonce":      rawNonce,
		"client_type":    "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, okRes.Code)
	var okBody struct {
		Success bool `json:"success"`
		Data    struct {
			User struct {
				ID         int  `json:"id"`
				AppleBound bool `json:"apple_bound"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(okRes.Body.Bytes(), &okBody))
	require.True(t, okBody.Success, okRes.Body.String())
	assert.True(t, okBody.Data.User.AppleBound)

	// Replaying the same Apple identity_token returns 401.
	replayApple := postMobileJSON(router, "/api/user/auth/apple", map[string]string{
		"identity_token": validAppleToken,
		"raw_nonce":      rawNonce,
		"client_type":    "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusUnauthorized, replayApple.Code)

	// Invalid cases all return 401 (including omitted raw_nonce when token carries nonce).
	badCases := []struct {
		name     string
		tok      string
		rawNonce string
	}{
		{"wrong audience", signToken(kid, "com.other.app", "apple-sub-002", hashedNonce, time.Now().Add(time.Hour)), rawNonce},
		{"expired", signToken(kid, "app.xingjingpai", "apple-sub-003", hashedNonce, time.Now().Add(-5*time.Minute)), rawNonce},
		{"bad nonce", signToken(kid, "app.xingjingpai", "apple-sub-004", hashedNonce, time.Now().Add(time.Hour)), "wrong-nonce"},
		{"omitted raw_nonce", signToken(kid, "app.xingjingpai", "apple-sub-006", hashedNonce, time.Now().Add(time.Hour)), ""},
		{"unknown kid", signToken("unknown-kid", "app.xingjingpai", "apple-sub-005", hashedNonce, time.Now().Add(time.Hour)), rawNonce},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			w := postMobileJSON(router, "/api/user/auth/apple", map[string]string{
				"identity_token": tc.tok,
				"raw_nonce":      tc.rawNonce,
				"client_type":    "mobile_app",
			}, nil)
			assert.Equal(t, http.StatusUnauthorized, w.Code)
		})
	}
}

func extractSixDigitCode(t *testing.T, body string) string {
	t.Helper()
	re := regexp.MustCompile(`>\s*(\d{6})\s*<`)
	m := re.FindStringSubmatch(body)
	require.Len(t, m, 2, "expected 6-digit OTP code in email body")
	return m[1]
}

func TestEmailAuthLifecycleRateLimitsLockoutAndLinking(t *testing.T) {
	db := setupDesktopEmbedSSOTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserAuthIdentity{}, &model.UserOAuthBinding{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	prevReg := common.RegisterEnabled
	prevTurnstile := common.TurnstileCheckEnabled
	prevDomainRestrict := common.EmailDomainRestrictionEnabled
	prevDomainWhitelist := common.EmailDomainWhitelist
	common.RegisterEnabled = true
	common.TurnstileCheckEnabled = true
	common.EmailDomainRestrictionEnabled = false
	t.Cleanup(func() {
		common.RegisterEnabled = prevReg
		common.TurnstileCheckEnabled = prevTurnstile
		common.EmailDomainRestrictionEnabled = prevDomainRestrict
		common.EmailDomainWhitelist = prevDomainWhitelist
	})

	var sentCount int
	var lastCode, lastReceiver string
	var sendErr error
	t.Cleanup(service.SetEmailAuthSenderOverride(func(_ context.Context, _, receiver, content string) error {
		sentCount++
		lastReceiver = receiver
		if sendErr != nil {
			return sendErr
		}
		lastCode = extractSixDigitCode(t, content)
		return nil
	}))
	service.ResetEmailRateLimitState()
	t.Cleanup(service.ResetEmailRateLimitState)

	// Disabled returns 503.
	t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
		EmailAuthEnabled:       false,
		EmailOTPTTLSeconds:     300,
		EmailTurnstileRequired: true,
	}))
	router := newMobileNativeAuthRouter()
	disabledRes := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email":       "alice@example.com",
		"client_type": "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusServiceUnavailable, disabledRes.Code)

	// Enable email auth with Turnstile required; self-declared client_type=mobile_app cannot bypass Turnstile.
	system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
		EmailAuthEnabled:       true,
		EmailOTPTTLSeconds:     300,
		EmailTurnstileRequired: true,
	})
	turnstileRes := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email":       "alice@example.com",
		"client_type": "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusOK, turnstileRes.Code)
	assert.Contains(t, turnstileRes.Body.String(), "Turnstile token is empty")
	assert.Equal(t, 0, sentCount)

	common.TurnstileCheckEnabled = false

	// Invalid email and restricted domain rejected.
	invalidRes := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email": "not-an-email",
	}, nil)
	assert.Equal(t, http.StatusOK, invalidRes.Code)
	assert.Contains(t, invalidRes.Body.String(), "Invalid parameters")

	common.EmailDomainRestrictionEnabled = true
	common.EmailDomainWhitelist = []string{"allowed.example"}
	restrictedRes := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email": "alice@blocked.example",
	}, nil)
	assert.Equal(t, http.StatusOK, restrictedRes.Code)
	assert.Contains(t, restrictedRes.Body.String(), "not allowed by the administrator")
	common.EmailDomainRestrictionEnabled = false

	// Delivery failure consumes auth flow and returns 502.
	sendErr = errors.New("relay down")
	failSend := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email": "failmail@example.com",
	}, nil)
	assert.Equal(t, http.StatusBadGateway, failSend.Code)
	var unconsumedCount int64
	require.NoError(t, db.Model(&model.AuthFlow{}).Where("purpose = ? AND consumed_at IS NULL", model.AuthFlowPurposeEmailOTP).Count(&unconsumedCount).Error)
	assert.Equal(t, int64(0), unconsumedCount)
	sendErr = nil

	// Unknown challenge token returns generic error.
	unknownVerify := postMobileJSON(router, "/api/user/auth/email/verify", map[string]string{
		"email":           "alice@example.com",
		"challenge_token": "unknown-token",
		"code":            "123456",
		"client_type":     "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusOK, unknownVerify.Code)
	assert.Contains(t, unknownVerify.Body.String(), "Verification code is incorrect or has expired")

	// Send succeeds and cooldown triggers 429 on immediate resend.
	sendOK := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email":       "  Alice@Example.COM ",
		"client_type": "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, sendOK.Code)
	var sendBody struct {
		Success bool `json:"success"`
		Data    struct {
			ChallengeToken string `json:"challenge_token"`
			ExpiresIn      int    `json:"expires_in"`
			Cooldown       int    `json:"cooldown"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(sendOK.Body.Bytes(), &sendBody))
	require.True(t, sendBody.Success, sendOK.Body.String())
	assert.Equal(t, "alice@example.com", lastReceiver)
	assert.Equal(t, 300, sendBody.Data.ExpiresIn)
	assert.Equal(t, 60, sendBody.Data.Cooldown)
	assert.NotContains(t, sendOK.Body.String(), lastCode)

	cooldownRes := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email": "alice@example.com",
	}, nil)
	assert.Equal(t, http.StatusTooManyRequests, cooldownRes.Code)

	// Wrong code locks out challenge after 5 failed attempts.
	wrongCode := "000000"
	if lastCode == wrongCode {
		wrongCode = "999999"
	}
	for range 5 {
		w := postMobileJSON(router, "/api/user/auth/email/verify", map[string]string{
			"email":           "alice@example.com",
			"challenge_token": sendBody.Data.ChallengeToken,
			"code":            wrongCode,
			"client_type":     "mobile_app",
		}, nil)
		assert.Contains(t, w.Body.String(), "Verification code is incorrect or has expired")
	}
	lockedEvenWithRightCode := postMobileJSON(router, "/api/user/auth/email/verify", map[string]string{
		"email":           "alice@example.com",
		"challenge_token": sendBody.Data.ChallengeToken,
		"code":            lastCode,
		"client_type":     "mobile_app",
	}, nil)
	assert.Contains(t, lockedEvenWithRightCode.Body.String(), "Verification code is incorrect or has expired")

	// Valid OTP creates user with omx_ token and masked email; replay is rejected.
	service.ResetEmailRateLimitState()
	sendOK2 := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email":       "creator@example.com",
		"client_type": "mobile_app",
	}, nil)
	require.NoError(t, common.Unmarshal(sendOK2.Body.Bytes(), &sendBody))
	verifyOK := postMobileJSON(router, "/api/user/auth/email/verify", map[string]string{
		"email":           "creator@example.com",
		"challenge_token": sendBody.Data.ChallengeToken,
		"code":            lastCode,
		"client_type":     "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, verifyOK.Code)
	var loginBody struct {
		Success bool `json:"success"`
		Data    struct {
			AccessToken string `json:"access_token"`
			User        struct {
				ID          int    `json:"id"`
				Email       string `json:"email"`
				EmailMasked string `json:"email_masked"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(verifyOK.Body.Bytes(), &loginBody))
	require.True(t, loginBody.Success, verifyOK.Body.String())
	assert.True(t, strings.HasPrefix(loginBody.Data.AccessToken, model.AccessTokenPrefix))
	assert.Equal(t, "creator@example.com", loginBody.Data.User.Email)
	assert.Equal(t, "cr***@example.com", loginBody.Data.User.EmailMasked)

	replayRes := postMobileJSON(router, "/api/user/auth/email/verify", map[string]string{
		"email":           "creator@example.com",
		"challenge_token": sendBody.Data.ChallengeToken,
		"code":            lastCode,
		"client_type":     "mobile_app",
	}, nil)
	assert.Contains(t, replayRes.Body.String(), "Verification code is incorrect or has expired")

	// Empty email emits email_masked="" (never "***masked***").
	noEmailUser := createDesktopEmbedTestUser(t, db, "noemailuser", common.RoleCommonUser)
	data := buildSelfUserData(noEmailUser)
	assert.Equal(t, "", data["email_masked"])

	// Existing unique email user links cleanly instead of creating a duplicate.
	existing := createDesktopEmbedTestUser(t, db, "legacyemail", common.RoleCommonUser)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", existing.Id).Update("email", "legacy@example.com").Error)
	service.ResetEmailRateLimitState()
	sendLegacy := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email":       "legacy@example.com",
		"client_type": "mobile_app",
	}, nil)
	require.NoError(t, common.Unmarshal(sendLegacy.Body.Bytes(), &sendBody))
	verifyLegacy := postMobileJSON(router, "/api/user/auth/email/verify", map[string]string{
		"email":           "legacy@example.com",
		"challenge_token": sendBody.Data.ChallengeToken,
		"code":            lastCode,
		"client_type":     "mobile_app",
	}, nil)
	var legacyLogin struct {
		Success bool `json:"success"`
		Data    struct {
			User struct {
				ID int `json:"id"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(verifyLegacy.Body.Bytes(), &legacyLogin))
	require.True(t, legacyLogin.Success)
	assert.Equal(t, existing.Id, legacyLogin.Data.User.ID)

	// Duplicate ambiguous email fails closed with 409.
	dup1 := createDesktopEmbedTestUser(t, db, "dupone", common.RoleCommonUser)
	dup2 := createDesktopEmbedTestUser(t, db, "duptwo", common.RoleCommonUser)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", dup1.Id).Update("email", "dup@example.com").Error)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", dup2.Id).Update("email", "dup@example.com").Error)
	service.ResetEmailRateLimitState()
	sendDup := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email":       "dup@example.com",
		"client_type": "mobile_app",
	}, nil)
	require.NoError(t, common.Unmarshal(sendDup.Body.Bytes(), &sendBody))
	verifyDup := postMobileJSON(router, "/api/user/auth/email/verify", map[string]string{
		"email":           "dup@example.com",
		"challenge_token": sendBody.Data.ChallengeToken,
		"code":            lastCode,
		"client_type":     "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusConflict, verifyDup.Code)

	// Stale email identity left behind after users.email change must not grant access to old owner.
	staleUser := createDesktopEmbedTestUser(t, db, "staleowner", common.RoleCommonUser)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", staleUser.Id).Update("email", "newaddr@example.com").Error)
	require.NoError(t, model.BindUserAuthIdentityWithTx(db, staleUser.Id, model.AuthIdentityProviderEmail, "oldaddr@example.com", "email"))
	service.ResetEmailRateLimitState()
	sendStale := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email":       "oldaddr@example.com",
		"client_type": "mobile_app",
	}, nil)
	require.NoError(t, common.Unmarshal(sendStale.Body.Bytes(), &sendBody))
	verifyStale := postMobileJSON(router, "/api/user/auth/email/verify", map[string]string{
		"email":           "oldaddr@example.com",
		"challenge_token": sendBody.Data.ChallengeToken,
		"code":            lastCode,
		"client_type":     "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, verifyStale.Code)
	var staleLogin struct {
		Data struct {
			User struct {
				ID int `json:"id"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(verifyStale.Body.Bytes(), &staleLogin))
	assert.NotEqual(t, staleUser.Id, staleLogin.Data.User.ID)

	// MaskEmailDisplay masks local parts containing '*' unconditionally (first 2 runes kept).
	assert.Equal(t, "a****@example.com", model.MaskEmailDisplay("a*b@example.com"))

	// MFA-enabled user receives MFA challenge instead of access_token.
	require.NoError(t, db.Create(&model.TwoFA{UserId: loginBody.Data.User.ID, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
	service.ResetEmailRateLimitState()
	sendMFA := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
		"email":       "creator@example.com",
		"client_type": "mobile_app",
	}, nil)
	require.NoError(t, common.Unmarshal(sendMFA.Body.Bytes(), &sendBody))
	verifyMFA := postMobileJSON(router, "/api/user/auth/email/verify", map[string]string{
		"email":           "creator@example.com",
		"challenge_token": sendBody.Data.ChallengeToken,
		"code":            lastCode,
		"client_type":     "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, verifyMFA.Code)
	assert.Contains(t, verifyMFA.Body.String(), `"require_verification":true`)
	assert.NotContains(t, verifyMFA.Body.String(), `"access_token"`)
}

func TestGoogleAuthJWKSValidationLinkingAndMFA(t *testing.T) {
	db := setupDesktopEmbedSSOTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserAuthIdentity{}, &model.UserOAuthBinding{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	prevReg := common.RegisterEnabled
	common.RegisterEnabled = true
	t.Cleanup(func() { common.RegisterEnabled = prevReg })

	// Point OIDC settings at Google so oidc_id linking activates.
	prevOIDC := system_setting.GetOIDCSettings()
	system_setting.GetOIDCSettings().AuthorizationEndpoint = "https://accounts.google.com/o/oauth2/v2/auth"
	t.Cleanup(func() {
		system_setting.GetOIDCSettings().AuthorizationEndpoint = prevOIDC.AuthorizationEndpoint
	})

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	const kid = "test-google-kid-1"
	jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := base64.RawURLEncoding.EncodeToString(rsaKey.PublicKey.N.Bytes())
		e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaKey.PublicKey.E)).Bytes())
		body, _ := common.Marshal(map[string]any{
			"keys": []map[string]string{
				{"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256", "n": n, "e": e},
			},
		})
		_, _ = w.Write(body)
	}))
	defer jwksSrv.Close()

	service.ResetGoogleJWKSCache()
	t.Cleanup(service.ResetGoogleJWKSCache)
	router := newMobileNativeAuthRouter()

	// Disabled returns 503.
	t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
		GoogleAuthEnabled: false,
	}))
	disabledRes := postMobileJSON(router, "/api/user/auth/google", map[string]string{
		"id_token":    "anything",
		"client_type": "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusServiceUnavailable, disabledRes.Code)

	system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
		GoogleAuthEnabled:      true,
		GoogleAllowedAudiences: []string{"ios-client.apps.googleusercontent.com"},
		GoogleJWKSURL:          jwksSrv.URL,
	})

	signGoogle := func(iss, aud, sub, email string, emailVerified bool, nonce string, exp time.Time) string {
		claims := jwt.MapClaims{
			"iss":            iss,
			"aud":            aud,
			"sub":            sub,
			"email":          email,
			"email_verified": emailVerified,
			"name":           "Grace",
			"nonce":          nonce,
			"exp":            exp.Unix(),
			"iat":            time.Now().Unix(),
		}
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		tok.Header["kid"] = kid
		signed, signErr := tok.SignedString(rsaKey)
		require.NoError(t, signErr)
		return signed
	}

	rawNonce := "google-nonce-1"
	nonceSum := sha256.Sum256([]byte(rawNonce))
	hashedNonce := hex.EncodeToString(nonceSum[:])

	// Valid RS256 token creates user, sets google_bound, email_masked, and oidc_id.
	validTok := signGoogle("https://accounts.google.com", "ios-client.apps.googleusercontent.com", "google-sub-001", "grace@example.com", true, hashedNonce, time.Now().Add(time.Hour))
	okRes := postMobileJSON(router, "/api/user/auth/google", map[string]string{
		"id_token":    validTok,
		"raw_nonce":   rawNonce,
		"client_type": "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, okRes.Code)
	var okBody struct {
		Success bool `json:"success"`
		Data    struct {
			User struct {
				ID          int    `json:"id"`
				OidcID      string `json:"oidc_id"`
				EmailMasked string `json:"email_masked"`
				GoogleBound bool   `json:"google_bound"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(okRes.Body.Bytes(), &okBody))
	require.True(t, okBody.Success, okRes.Body.String())
	assert.True(t, okBody.Data.User.GoogleBound)
	assert.Equal(t, "gr***@example.com", okBody.Data.User.EmailMasked)
	assert.Equal(t, "google-sub-001", okBody.Data.User.OidcID)

	// Replaying the same ID token returns 401.
	replayRes := postMobileJSON(router, "/api/user/auth/google", map[string]string{
		"id_token":    validTok,
		"raw_nonce":   rawNonce,
		"client_type": "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusUnauthorized, replayRes.Code)

	// Invalid issuer, audience, nonce, and expiry return 401.
	badCases := []struct {
		name     string
		tok      string
		rawNonce string
	}{
		{"wrong issuer", signGoogle("https://evil.example", "ios-client.apps.googleusercontent.com", "google-sub-bad1", "x@example.com", true, hashedNonce, time.Now().Add(time.Hour)), rawNonce},
		{"wrong audience", signGoogle("https://accounts.google.com", "other-client.apps.googleusercontent.com", "google-sub-bad2", "x@example.com", true, hashedNonce, time.Now().Add(time.Hour)), rawNonce},
		{"wrong nonce", signGoogle("https://accounts.google.com", "ios-client.apps.googleusercontent.com", "google-sub-bad3", "x@example.com", true, hashedNonce, time.Now().Add(time.Hour)), "wrong"},
		{"expired", signGoogle("https://accounts.google.com", "ios-client.apps.googleusercontent.com", "google-sub-bad4", "x@example.com", true, hashedNonce, time.Now().Add(-5*time.Minute)), rawNonce},
	}
	// Multi-audience token without an allowed azp must be rejected per OIDC Core 1.0 §3.1.3.7.
	multiAudClaims := jwt.MapClaims{
		"iss":            "https://accounts.google.com",
		"aud":            []string{"ios-client.apps.googleusercontent.com", "other-client.apps.googleusercontent.com"},
		"azp":            "other-client.apps.googleusercontent.com",
		"sub":            "google-sub-bad-azp",
		"email":          "azp@example.com",
		"email_verified": true,
		"nonce":          hashedNonce,
		"exp":            time.Now().Add(time.Hour).Unix(),
		"iat":            time.Now().Unix(),
	}
	multiAudTok := jwt.NewWithClaims(jwt.SigningMethodRS256, multiAudClaims)
	multiAudTok.Header["kid"] = kid
	multiAudSigned, signErr := multiAudTok.SignedString(rsaKey)
	require.NoError(t, signErr)
	badCases = append(badCases, struct {
		name     string
		tok      string
		rawNonce string
	}{"disallowed multi-aud azp", multiAudSigned, rawNonce})
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			w := postMobileJSON(router, "/api/user/auth/google", map[string]string{
				"id_token":    tc.tok,
				"raw_nonce":   tc.rawNonce,
				"client_type": "mobile_app",
			}, nil)
			assert.Equal(t, http.StatusUnauthorized, w.Code)
		})
	}

	// Unverified email must NOT link to an existing user with that email.
	victim := createDesktopEmbedTestUser(t, db, "victimuser", common.RoleCommonUser)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", victim.Id).Update("email", "victim@example.com").Error)
	unverifiedTok := signGoogle("accounts.google.com", "ios-client.apps.googleusercontent.com", "google-sub-unv", "victim@example.com", false, hashedNonce, time.Now().Add(time.Hour))
	unvRes := postMobileJSON(router, "/api/user/auth/google", map[string]string{
		"id_token":    unverifiedTok,
		"raw_nonce":   rawNonce,
		"client_type": "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, unvRes.Code)
	var unvBody struct {
		Data struct {
			User struct {
				ID int `json:"id"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(unvRes.Body.Bytes(), &unvBody))
	assert.NotEqual(t, victim.Id, unvBody.Data.User.ID)

	// Existing legacy oidc_id user resolves to same account.
	legacyOidc := createDesktopEmbedTestUser(t, db, "legacyoidc", common.RoleCommonUser)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", legacyOidc.Id).Update("oidc_id", "google-sub-legacy").Error)
	legacyTok := signGoogle("https://accounts.google.com", "ios-client.apps.googleusercontent.com", "google-sub-legacy", "other@example.com", true, hashedNonce, time.Now().Add(time.Hour))
	legacyRes := postMobileJSON(router, "/api/user/auth/google", map[string]string{
		"id_token":    legacyTok,
		"raw_nonce":   rawNonce,
		"client_type": "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, legacyRes.Code)
	var legacyBody struct {
		Data struct {
			User struct {
				ID int `json:"id"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(legacyRes.Body.Bytes(), &legacyBody))
	assert.Equal(t, legacyOidc.Id, legacyBody.Data.User.ID)

	// Existing unique verified email user links cleanly.
	emailUser := createDesktopEmbedTestUser(t, db, "linkemail", common.RoleCommonUser)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", emailUser.Id).Update("email", "linkme@example.com").Error)
	linkTok := signGoogle("https://accounts.google.com", "ios-client.apps.googleusercontent.com", "google-sub-link", "linkme@example.com", true, hashedNonce, time.Now().Add(time.Hour))
	linkRes := postMobileJSON(router, "/api/user/auth/google", map[string]string{
		"id_token":    linkTok,
		"raw_nonce":   rawNonce,
		"client_type": "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, linkRes.Code)
	var linkBody struct {
		Data struct {
			User struct {
				ID int `json:"id"`
			} `json:"user"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(linkRes.Body.Bytes(), &linkBody))
	assert.Equal(t, emailUser.Id, linkBody.Data.User.ID)

	// Ambiguous duplicate email fails closed with 409.
	gdup1 := createDesktopEmbedTestUser(t, db, "gdupone", common.RoleCommonUser)
	gdup2 := createDesktopEmbedTestUser(t, db, "gduptwo", common.RoleCommonUser)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", gdup1.Id).Update("email", "gdup@example.com").Error)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", gdup2.Id).Update("email", "gdup@example.com").Error)
	dupTok := signGoogle("https://accounts.google.com", "ios-client.apps.googleusercontent.com", "google-sub-dup", "gdup@example.com", true, hashedNonce, time.Now().Add(time.Hour))
	dupRes := postMobileJSON(router, "/api/user/auth/google", map[string]string{
		"id_token":    dupTok,
		"raw_nonce":   rawNonce,
		"client_type": "mobile_app",
	}, nil)
	assert.Equal(t, http.StatusConflict, dupRes.Code)

	// MFA-enabled Google user gets MFA challenge instead of access_token.
	require.NoError(t, db.Create(&model.TwoFA{UserId: okBody.Data.User.ID, Secret: "JBSWY3DPEHPK3PXP", IsEnabled: true}).Error)
	mfaTok := signGoogle("https://accounts.google.com", "ios-client.apps.googleusercontent.com", "google-sub-001", "grace@example.com", true, hashedNonce, time.Now().Add(2*time.Hour))
	mfaRes := postMobileJSON(router, "/api/user/auth/google", map[string]string{
		"id_token":    mfaTok,
		"raw_nonce":   rawNonce,
		"client_type": "mobile_app",
	}, nil)
	require.Equal(t, http.StatusOK, mfaRes.Code)
	assert.Contains(t, mfaRes.Body.String(), `"require_verification":true`)
	assert.NotContains(t, mfaRes.Body.String(), `"access_token"`)
}

func putMobileJSON(router *gin.Engine, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
	raw, _ := common.Marshal(body)
	req := httptest.NewRequest(http.MethodPut, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestProfileDisplayNameSyncAndUpdate(t *testing.T) {
	db := setupDesktopEmbedSSOTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserAuthIdentity{}, &model.UserOAuthBinding{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	prevReg := common.RegisterEnabled
	common.RegisterEnabled = true
	t.Cleanup(func() { common.RegisterEnabled = prevReg })

	t.Run("sms default masked display name and safe backfill", func(t *testing.T) {
		stub := &stubSMSProvider{}
		t.Cleanup(service.SetSMSProviderOverride(stub))
		service.ResetSMSRateLimitState()
		t.Cleanup(service.ResetSMSRateLimitState)
		t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
			SMSAuthEnabled:   true,
			SMSProvider:      "volcengine",
			SMSOTPTTLSeconds: 300,
		}))

		router := newMobileNativeAuthRouter()
		verifyPhone := func(phone string) (userID int, displayName string) {
			t.Helper()
			service.ResetSMSRateLimitState()
			sendW := postMobileJSON(router, "/api/user/auth/sms/send", map[string]string{
				"phone": phone, "client_type": "mobile_app",
			}, nil)
			require.Equal(t, http.StatusOK, sendW.Code)
			var sendResp struct {
				Data struct {
					ChallengeToken string `json:"challenge_token"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(sendW.Body.Bytes(), &sendResp))
			loginW := postMobileJSON(router, "/api/user/auth/sms/verify", map[string]string{
				"phone": phone, "challenge_token": sendResp.Data.ChallengeToken, "code": stub.lastCode, "client_type": "mobile_app",
			}, nil)
			require.Equal(t, http.StatusOK, loginW.Code)
			var loginResp struct {
				Success bool `json:"success"`
				Data    struct {
					User struct {
						ID          int    `json:"id"`
						DisplayName string `json:"display_name"`
					} `json:"user"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(loginW.Body.Bytes(), &loginResp))
			require.True(t, loginResp.Success)
			return loginResp.Data.User.ID, loginResp.Data.User.DisplayName
		}

		userID, name := verifyPhone("13900001111")
		assert.Equal(t, "139****1111", name)

		// Legacy placeholder "User 1111" is backfilled on next login.
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", userID).Update("display_name", "User 1111").Error)
		_, name = verifyPhone("13900001111")
		assert.Equal(t, "139****1111", name)

		// User-customized name is preserved.
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", userID).Update("display_name", "小美造型").Error)
		_, name = verifyPhone("13900001111")
		assert.Equal(t, "小美造型", name)

		// Referral masking must not leak masked phone digits.
		assert.Equal(t, "好友0042", maskReferralDisplayName(&model.User{Id: 42, DisplayName: "139****1111"}))
	})

	t.Run("wechat nickname and avatar sync with fail-open userinfo", func(t *testing.T) {
		currentAvatar := "http://thirdwx.qlogo.cn/mmopen/avatar-v1/132"
		currentNickname := "林小星\n摄影日记123456789012345678"
		userInfoFail := false

		wxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/sns/oauth2/access_token" {
				code := r.URL.Query().Get("code")
				switch code {
				case "code-user-1":
					_, _ = w.Write([]byte(`{"access_token":"wx-at-1","openid":"oid-1","unionid":"uid-sync-1"}`))
				case "code-user-fail":
					_, _ = w.Write([]byte(`{"access_token":"wx-at-2","openid":"oid-2","unionid":"uid-sync-2"}`))
				case "code-web-1":
					_, _ = w.Write([]byte(`{"access_token":"wx-at-web","openid":"oid-web","unionid":"uid-sync-1"}`))
				default:
					_, _ = w.Write([]byte(`{"errcode":40029,"errmsg":"invalid code"}`))
				}
				return
			}
			if r.URL.Path == "/sns/userinfo" {
				if userInfoFail {
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				body, _ := common.Marshal(map[string]any{
					"openid":     r.URL.Query().Get("openid"),
					"nickname":   currentNickname,
					"headimgurl": currentAvatar,
				})
				_, _ = w.Write(body)
				return
			}
			http.NotFound(w, r)
		}))
		defer wxSrv.Close()

		t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
			WeChatOpenEnabled:      true,
			WeChatOpenWebAppID:     "wx-web-id",
			WeChatOpenWebAppSecret: "wx-web-secret",
			WeChatOpenAppID:        "wx-app-id",
			WeChatOpenAppSecret:    "wx-app-secret",
			WeChatOpenWebRedirect:  "https://example.com/api/oauth/wechat-open",
			WeChatOpenAPIBaseURL:   wxSrv.URL,
		}))

		router := newMobileNativeAuthRouter()
		loginApp := func(code string) (int, string, string) {
			t.Helper()
			w := postMobileJSON(router, "/api/user/auth/wechat-open/app", map[string]string{"code": code}, nil)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var resp struct {
				Success bool `json:"success"`
				Data    struct {
					User struct {
						ID          int    `json:"id"`
						DisplayName string `json:"display_name"`
						AvatarURL   string `json:"avatar_url"`
					} `json:"user"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
			require.True(t, resp.Success)
			return resp.Data.User.ID, resp.Data.User.DisplayName, resp.Data.User.AvatarURL
		}

		// New account receives sanitized truncated nickname and https-upgraded avatar URL.
		id1, name1, avatar1 := loginApp("code-user-1")
		assert.Equal(t, "林小星 摄影日记123456789012", name1)
		assert.Equal(t, "https://thirdwx.qlogo.cn/mmopen/avatar-v1/132", avatar1)

		// Existing placeholder "WeChat User" is backfilled with nickname and refreshed avatar.
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", id1).Update("display_name", "WeChat User").Error)
		currentNickname = "晚风女主"
		currentAvatar = "https://thirdwx.qlogo.cn/mmopen/avatar-v2/132"
		_, name2, avatar2 := loginApp("code-user-1")
		assert.Equal(t, "晚风女主", name2)
		assert.Equal(t, "https://thirdwx.qlogo.cn/mmopen/avatar-v2/132", avatar2)

		// Custom display_name is preserved while avatar_url refreshes.
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", id1).Update("display_name", "自定义昵称").Error)
		currentNickname = "另一个微信名"
		currentAvatar = "https://thirdwx.qlogo.cn/mmopen/avatar-v3/132"
		_, name3, avatar3 := loginApp("code-user-1")
		assert.Equal(t, "自定义昵称", name3)
		assert.Equal(t, "https://thirdwx.qlogo.cn/mmopen/avatar-v3/132", avatar3)

		// Web QR callback shares the same backfill and avatar refresh rules.
		currentAvatar = "https://thirdwx.qlogo.cn/mmopen/avatar-v4/132"
		startW := postMobileJSON(router, "/api/user/auth/wechat-open/web/start", map[string]string{}, nil)
		require.Equal(t, http.StatusOK, startW.Code)
		var startResp struct {
			Data struct {
				State string `json:"state"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(startW.Body.Bytes(), &startResp))
		cbReq := httptest.NewRequest(http.MethodGet, "/api/oauth/wechat-open?code=code-web-1&state="+url.QueryEscape(startResp.Data.State), nil)
		for _, ck := range startW.Result().Cookies() {
			cbReq.AddCookie(ck)
		}
		cbW := httptest.NewRecorder()
		router.ServeHTTP(cbW, cbReq)
		require.Equal(t, http.StatusOK, cbW.Code, cbW.Body.String())
		var cbResp struct {
			Data struct {
				User struct {
					ID          int    `json:"id"`
					DisplayName string `json:"display_name"`
					AvatarURL   string `json:"avatar_url"`
				} `json:"user"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(cbW.Body.Bytes(), &cbResp))
		assert.Equal(t, id1, cbResp.Data.User.ID)
		assert.Equal(t, "自定义昵称", cbResp.Data.User.DisplayName)
		assert.Equal(t, "https://thirdwx.qlogo.cn/mmopen/avatar-v4/132", cbResp.Data.User.AvatarURL)

		// /sns/userinfo failure still allows login with fallback "WeChat User".
		userInfoFail = true
		_, failName, failAvatar := loginApp("code-user-fail")
		assert.Equal(t, "WeChat User", failName)
		assert.Empty(t, failAvatar)
		userInfoFail = false

		// Banned account login is rejected without mutating display_name or avatar_url.
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", id1).Update("status", common.UserStatusDisabled).Error)
		currentAvatar = "https://thirdwx.qlogo.cn/mmopen/avatar-banned/132"
		currentNickname = "封禁尝试"
		bannedW := postMobileJSON(router, "/api/user/auth/wechat-open/app", map[string]string{"code": "code-user-1"}, nil)
		assert.Contains(t, bannedW.Body.String(), `"success":false`)
		var bannedRow model.User
		require.NoError(t, db.First(&bannedRow, id1).Error)
		assert.Equal(t, "自定义昵称", bannedRow.DisplayName)
		assert.Equal(t, "https://thirdwx.qlogo.cn/mmopen/avatar-v4/132", bannedRow.GetSetting().AvatarURL)
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", id1).Update("status", common.UserStatusEnabled).Error)

		// Compare-and-swap backfill never overwrites a concurrently customized name.
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", id1).Update("display_name", "并发新昵称").Error)
		require.NoError(t, model.UpdateUserDisplayNameIfMatches(id1, "WeChat User", "不应覆盖"))
		var casRow model.User
		require.NoError(t, db.First(&casRow, id1).Error)
		assert.Equal(t, "并发新昵称", casRow.DisplayName)

		// Avatar URL sanitization strips :80 on http->https upgrade and drops unsafe URLs.
		currentAvatar = "http://thirdwx.qlogo.cn:80/mmopen/avatar-port/132"
		_, _, portAvatar := loginApp("code-user-1")
		assert.Equal(t, "https://thirdwx.qlogo.cn/mmopen/avatar-port/132", portAvatar)
		for _, badAvatar := range []string{
			"javascript:alert(1)",
			"https://:8080/bad.png",
			"https://user:pass@thirdwx.qlogo.cn/bad.png",
			"https://thirdwx.qlogo.cn/" + strings.Repeat("a", 520),
		} {
			require.NoError(t, model.SyncAuthLoginProfile(id1, "", "", false, "https://thirdwx.qlogo.cn/mmopen/keep/132"))
			currentAvatar = badAvatar
			_, _, gotAvatar := loginApp("code-user-1")
			assert.Equal(t, "https://thirdwx.qlogo.cn/mmopen/keep/132", gotAvatar, badAvatar)
		}
	})

	t.Run("apple login display name and safe backfill", func(t *testing.T) {
		rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)
		const kid = "test-apple-name-kid"
		jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := base64.RawURLEncoding.EncodeToString(rsaKey.PublicKey.N.Bytes())
			e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaKey.PublicKey.E)).Bytes())
			body, _ := common.Marshal(map[string]any{
				"keys": []map[string]string{
					{"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256", "n": n, "e": e},
				},
			})
			_, _ = w.Write(body)
		}))
		defer jwksSrv.Close()

		service.ResetAppleJWKSCache()
		t.Cleanup(service.ResetAppleJWKSCache)
		t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
			AppleAuthEnabled:      true,
			AppleAllowedAudiences: []string{"app.xingjingpai"},
			AppleJWKSURL:          jwksSrv.URL,
		}))

		sign := func(sub, nonceHash string, exp time.Time) string {
			tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
				"iss": "https://appleid.apple.com", "aud": "app.xingjingpai", "sub": sub,
				"nonce": nonceHash, "exp": exp.Unix(), "iat": time.Now().Unix(),
			})
			tok.Header["kid"] = kid
			signed, sErr := tok.SignedString(rsaKey)
			require.NoError(t, sErr)
			return signed
		}

		router := newMobileNativeAuthRouter()
		rawNonce := "apple-name-nonce"
		sum := sha256.Sum256([]byte(rawNonce))
		hash := hex.EncodeToString(sum[:])

		w1 := postMobileJSON(router, "/api/user/auth/apple", map[string]string{
			"identity_token": sign("apple-sub-name-1", hash, time.Now().Add(time.Hour)),
			"raw_nonce":      rawNonce,
			"client_type":    "mobile_app",
			"display_name":   "林音",
		}, nil)
		require.Equal(t, http.StatusOK, w1.Code, w1.Body.String())
		var r1 struct {
			Data struct {
				User struct {
					ID          int    `json:"id"`
					DisplayName string `json:"display_name"`
				} `json:"user"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w1.Body.Bytes(), &r1))
		assert.Equal(t, "林音", r1.Data.User.DisplayName)

		// Backfill legacy "Apple User".
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", r1.Data.User.ID).Update("display_name", "Apple User").Error)
		w2 := postMobileJSON(router, "/api/user/auth/apple", map[string]string{
			"identity_token": sign("apple-sub-name-1", hash, time.Now().Add(2*time.Hour)),
			"raw_nonce":      rawNonce,
			"client_type":    "mobile_app",
			"display_name":   "林音新",
		}, nil)
		require.Equal(t, http.StatusOK, w2.Code)
		var r2 struct {
			Data struct {
				User struct {
					DisplayName string `json:"display_name"`
				} `json:"user"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w2.Body.Bytes(), &r2))
		assert.Equal(t, "林音新", r2.Data.User.DisplayName)

		// Custom name is preserved even when display_name is supplied again.
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", r1.Data.User.ID).Update("display_name", "我的自定义").Error)
		w3 := postMobileJSON(router, "/api/user/auth/apple", map[string]string{
			"identity_token": sign("apple-sub-name-1", hash, time.Now().Add(3*time.Hour)),
			"raw_nonce":      rawNonce,
			"client_type":    "mobile_app",
			"display_name":   "覆盖尝试",
		}, nil)
		require.Equal(t, http.StatusOK, w3.Code)
		var r3 struct {
			Data struct {
				User struct {
					DisplayName string `json:"display_name"`
				} `json:"user"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(w3.Body.Bytes(), &r3))
		assert.Equal(t, "我的自定义", r3.Data.User.DisplayName)
	})

	t.Run("PUT /api/influencer/v1/profile validates scope fields and value", func(t *testing.T) {
		user := createDesktopEmbedTestUser(t, db, "apl_profile1", common.RoleCommonUser)
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", user.Id).Updates(map[string]any{
			"display_name": "Apple User",
			"quota":        500000,
		}).Error)
		writeToken, _ := createDesktopEmbedTestPAT(t, user.Id, "profile:read", "influencer_creation:write")
		readOnlyToken, _ := createDesktopEmbedTestPAT(t, user.Id, "profile:read")

		engine := gin.New()
		engine.Use(middleware.RequestId(), middleware.AccessTokenAudit())
		v1 := engine.Group("/api/influencer/v1", middleware.UserAuth())
		RegisterInfluencerCLIRoutes(v1)

		// Valid update changes display_name only.
		okW := putMobileJSON(engine, "/api/influencer/v1/profile", map[string]any{"display_name": "  星镜女神  "}, map[string]string{
			"Authorization": "Bearer " + writeToken,
		})
		require.Equal(t, http.StatusOK, okW.Code, okW.Body.String())
		var okResp struct {
			Success bool `json:"success"`
			Data    struct {
				ID          int    `json:"id"`
				Username    string `json:"username"`
				DisplayName string `json:"display_name"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(okW.Body.Bytes(), &okResp))
		require.True(t, okResp.Success)
		assert.Equal(t, user.Id, okResp.Data.ID)
		assert.Equal(t, "apl_profile1", okResp.Data.Username)
		assert.Equal(t, "星镜女神", okResp.Data.DisplayName)

		var persisted model.User
		require.NoError(t, db.First(&persisted, user.Id).Error)
		assert.Equal(t, "apl_profile1", persisted.Username)
		assert.Equal(t, "星镜女神", persisted.DisplayName)
		assert.Equal(t, 500000, persisted.Quota)

		// Rejects invalid values and unexpected fields.
		for _, tc := range []struct {
			name string
			body map[string]any
		}{
			{"empty", map[string]any{"display_name": ""}},
			{"whitespace only", map[string]any{"display_name": "   "}},
			{"control char", map[string]any{"display_name": "ab\ncd"}},
			{"bidi override", map[string]any{"display_name": "ab\u202ecd"}},
			{"over 20 runes", map[string]any{"display_name": "一二三四五六七八九十一二三四五六七八九十一"}},
			{"extra username field", map[string]any{"display_name": "合法", "username": "hacked"}},
			{"extra role field", map[string]any{"display_name": "合法", "role": 100}},
			{"oversized body", map[string]any{"display_name": strings.Repeat("a", 5000)}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w := putMobileJSON(engine, "/api/influencer/v1/profile", tc.body, map[string]string{
					"Authorization": "Bearer " + writeToken,
				})
				assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
			})
		}

		// Rejects token without influencer_creation:write.
		denyW := putMobileJSON(engine, "/api/influencer/v1/profile", map[string]any{"display_name": "无权修改"}, map[string]string{
			"Authorization": "Bearer " + readOnlyToken,
		})
		assert.Equal(t, http.StatusForbidden, denyW.Code, denyW.Body.String())
	})
}

func TestMobileNativeAuthAdminPhoneSearchAndEmailAppleMaskedNames(t *testing.T) {
	db := setupDesktopEmbedSSOTestDB(t)
	require.NoError(t, db.AutoMigrate(&model.UserAuthIdentity{}, &model.UserOAuthBinding{}, &model.TwoFA{}, &model.PasskeyCredential{}))
	prevReg := common.RegisterEnabled
	prevTurnstile := common.TurnstileCheckEnabled
	prevDomainRestrict := common.EmailDomainRestrictionEnabled
	common.RegisterEnabled = true
	common.TurnstileCheckEnabled = false
	common.EmailDomainRestrictionEnabled = false
	t.Cleanup(func() {
		common.RegisterEnabled = prevReg
		common.TurnstileCheckEnabled = prevTurnstile
		common.EmailDomainRestrictionEnabled = prevDomainRestrict
	})

	t.Run("admin user endpoints return phone_masked and match exact phone without leaking plaintext", func(t *testing.T) {
		phoneUser := createDesktopEmbedTestUser(t, db, "sms_admin_q1", common.RoleCommonUser)
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", phoneUser.Id).Update("display_name", "小鹿").Error)
		require.NoError(t, db.Create(&model.UserAuthIdentity{
			UserId:   phoneUser.Id,
			Provider: model.AuthIdentityProviderPhone,
			Subject:  "+8613800138001",
		}).Error)

		engine := gin.New()
		admin := engine.Group("/api/user", func(c *gin.Context) {
			c.Set("role", common.RoleRootUser)
			c.Next()
		})
		admin.GET("/", GetAllUsers)
		admin.GET("/search", SearchUsers)
		admin.GET("/:id", GetUser)

		for _, path := range []string{
			"/api/user/?p=1&page_size=20",
			"/api/user/search?keyword=13800138001&p=1&page_size=20",
			"/api/user/search?keyword=%2B86%20138-0013-8001&p=1&page_size=20",
			"/api/user/" + strconv.Itoa(phoneUser.Id),
		} {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code, path)
			body := w.Body.String()
			assert.Contains(t, body, "+86138****8001", path)
			assert.NotContains(t, body, "+8613800138001", path)
			assert.NotContains(t, body, "13800138001", path)
		}

		partialReq := httptest.NewRequest(http.MethodGet, "/api/user/search?keyword=1380013&p=1&page_size=20", nil)
		partialW := httptest.NewRecorder()
		engine.ServeHTTP(partialW, partialReq)
		require.Equal(t, http.StatusOK, partialW.Code)
		var partialResp struct {
			Success bool `json:"success"`
			Data    struct {
				Items []map[string]any `json:"items"`
				Total int64            `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, common.Unmarshal(partialW.Body.Bytes(), &partialResp))
		assert.True(t, partialResp.Success)
		assert.Equal(t, int64(0), partialResp.Data.Total)
		assert.Empty(t, partialResp.Data.Items)
	})

	t.Run("email login defaults display_name to masked email and backfills legacy prefix", func(t *testing.T) {
		var lastCode string
		t.Cleanup(service.SetEmailAuthSenderOverride(func(_ context.Context, _, _, content string) error {
			lastCode = extractSixDigitCode(t, content)
			return nil
		}))
		service.ResetEmailRateLimitState()
		t.Cleanup(service.ResetEmailRateLimitState)
		t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
			EmailAuthEnabled:       true,
			EmailOTPTTLSeconds:     300,
			EmailTurnstileRequired: false,
		}))
		router := newMobileNativeAuthRouter()
		loginEmail := func(addr string) (int, string, string) {
			service.ResetEmailRateLimitState()
			sendW := postMobileJSON(router, "/api/user/auth/email/send", map[string]string{
				"email": addr, "client_type": "mobile_app",
			}, nil)
			require.Equal(t, http.StatusOK, sendW.Code, sendW.Body.String())
			var sendResp struct {
				Data struct {
					ChallengeToken string `json:"challenge_token"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(sendW.Body.Bytes(), &sendResp))
			verifyW := postMobileJSON(router, "/api/user/auth/email/verify", map[string]string{
				"email": addr, "challenge_token": sendResp.Data.ChallengeToken,
				"code": lastCode, "client_type": "mobile_app",
			}, nil)
			require.Equal(t, http.StatusOK, verifyW.Code, verifyW.Body.String())
			var resp struct {
				Data struct {
					User struct {
						ID          int    `json:"id"`
						DisplayName string `json:"display_name"`
						EmailMasked string `json:"email_masked"`
					} `json:"user"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(verifyW.Body.Bytes(), &resp))
			return resp.Data.User.ID, resp.Data.User.DisplayName, resp.Data.User.EmailMasked
		}

		// New user gets masked email.
		id1, name1, masked1 := loginEmail("alice@example.com")
		assert.Equal(t, "al***@example.com", name1)
		assert.Equal(t, "al***@example.com", masked1)

		// Returning legacy local-prefix user backfills to masked email.
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", id1).Update("display_name", "alice").Error)
		_, name2, masked2 := loginEmail("alice@example.com")
		assert.Equal(t, "al***@example.com", name2)
		assert.Equal(t, "al***@example.com", masked2)

		// Custom user-edited display name is preserved.
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", id1).Update("display_name", "自定义邮箱昵称").Error)
		_, name3, _ := loginEmail("alice@example.com")
		assert.Equal(t, "自定义邮箱昵称", name3)

		// Long email caps display_name at 20 runes while keeping full email_masked.
		_, longName, longMasked := loginEmail("someone@privaterelay.appleid.com")
		assert.Equal(t, len([]rune(longName)), model.UserNameMaxLength)
		assert.Equal(t, "so***@privaterelay.appleid.com", longMasked)

		// Non-eml_ password user whose display_name happens to match email local part is preserved.
		pwUser := createDesktopEmbedTestUser(t, db, "pw_account_01", common.RoleCommonUser)
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", pwUser.Id).Updates(map[string]any{
			"email":        "bob@example.com",
			"display_name": "bob",
		}).Error)
		pwID, pwName, pwMasked := loginEmail("bob@example.com")
		assert.Equal(t, pwUser.Id, pwID)
		assert.Equal(t, "bob", pwName)
		assert.Equal(t, "bo***@example.com", pwMasked)

		// Referral masking must not leak eml_ usernames or truncated "***" email names.
		assert.Equal(t, "好友0042", maskReferralDisplayName(&model.User{Id: 42, Username: "eml_1234abcd", DisplayName: ""}))
		assert.Equal(t, "好友0042", maskReferralDisplayName(&model.User{Id: 42, DisplayName: "ab***trunc"}))
	})

	t.Run("apple login prefers verified masked email without writing users.email", func(t *testing.T) {
		rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
		require.NoError(t, err)
		const kid = "test-apple-email-kid"
		jwksSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			n := base64.RawURLEncoding.EncodeToString(rsaKey.PublicKey.N.Bytes())
			e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(rsaKey.PublicKey.E)).Bytes())
			body, _ := common.Marshal(map[string]any{
				"keys": []map[string]string{
					{"kty": "RSA", "kid": kid, "use": "sig", "alg": "RS256", "n": n, "e": e},
				},
			})
			_, _ = w.Write(body)
		}))
		defer jwksSrv.Close()

		service.ResetAppleJWKSCache()
		t.Cleanup(service.ResetAppleJWKSCache)
		t.Cleanup(system_setting.SetMobileAuthConfigOverride(&system_setting.MobileAuthConfig{
			AppleAuthEnabled:      true,
			AppleAllowedAudiences: []string{"app.xingjingpai"},
			AppleJWKSURL:          jwksSrv.URL,
		}))

		router := newMobileNativeAuthRouter()
		rawNonce := "apple-email-nonce"
		sum := sha256.Sum256([]byte(rawNonce))
		hash := hex.EncodeToString(sum[:])

		signWithEmail := func(sub, email string, verified any, exp time.Time) string {
			claims := jwt.MapClaims{
				"iss": "https://appleid.apple.com", "aud": "app.xingjingpai", "sub": sub,
				"nonce": hash, "exp": exp.Unix(), "iat": time.Now().Unix(),
			}
			if email != "" {
				claims["email"] = email
				claims["email_verified"] = verified
			}
			tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			tok.Header["kid"] = kid
			signed, sErr := tok.SignedString(rsaKey)
			require.NoError(t, sErr)
			return signed
		}

		loginApple := func(sub, email string, verified any, fullName string, offset time.Duration) (int, string, string) {
			w := postMobileJSON(router, "/api/user/auth/apple", map[string]string{
				"identity_token": signWithEmail(sub, email, verified, time.Now().Add(offset)),
				"raw_nonce":      rawNonce,
				"client_type":    "mobile_app",
				"display_name":   fullName,
			}, nil)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			var resp struct {
				Data struct {
					User struct {
						ID          int    `json:"id"`
						DisplayName string `json:"display_name"`
						EmailMasked string `json:"email_masked"`
					} `json:"user"`
				} `json:"data"`
			}
			require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp))
			return resp.Data.User.ID, resp.Data.User.DisplayName, resp.Data.User.EmailMasked
		}

		// Verified email wins over fullName, leaves users.email empty, and surfaces email_masked.
		appleID, dName, eMasked := loginApple("apple-email-verified", "zhang@icloud.com", "true", "林音", time.Hour)
		assert.Equal(t, "zh***@icloud.com", dName)
		assert.Equal(t, "zh***@icloud.com", eMasked)
		var stored model.User
		require.NoError(t, db.First(&stored, appleID).Error)
		assert.Equal(t, "", stored.Email)

		// Long private relay email caps display_name and keeps full email_masked.
		_, relayName, relayMasked := loginApple("apple-email-relay", "abcde@privaterelay.appleid.com", true, "", 2*time.Hour)
		assert.Equal(t, model.UserNameMaxLength, len([]rune(relayName)))
		assert.Equal(t, "ab***@privaterelay.appleid.com", relayMasked)

		// Unverified email is ignored and falls back to fullName then "Apple User".
		_, unvName, unvMasked := loginApple("apple-email-unverified", "spoof@example.com", false, "真实姓名", 3*time.Hour)
		assert.Equal(t, "真实姓名", unvName)
		assert.Equal(t, "", unvMasked)
		_, emptyName, emptyMasked := loginApple("apple-email-none", "", false, "", 4*time.Hour)
		assert.Equal(t, "Apple User", emptyName)
		assert.Equal(t, "", emptyMasked)

		// Legacy "Apple User" backfills display_name + meta on repeat login; custom name stays intact.
		legacyID, _, _ := loginApple("apple-email-legacy", "", false, "", 5*time.Hour)
		_, bfName, bfMasked := loginApple("apple-email-legacy", "legacy@icloud.com", true, "", 6*time.Hour)
		assert.Equal(t, "le***@icloud.com", bfName)
		assert.Equal(t, "le***@icloud.com", bfMasked)
		require.NoError(t, db.Model(&model.User{}).Where("id = ?", legacyID).Update("display_name", "我的苹果昵称").Error)
		_, keepName, keepMasked := loginApple("apple-email-legacy", "legacy@icloud.com", true, "", 7*time.Hour)
		assert.Equal(t, "我的苹果昵称", keepName)
		assert.Equal(t, "le***@icloud.com", keepMasked)
	})
}
