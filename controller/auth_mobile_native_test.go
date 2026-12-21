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
