package controller

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	mobileAppTokenName      = "Mobile App"
	mobileAppTokenTTLSecs   = 30 * 24 * 60 * 60
	clientTypeMobileApp     = "mobile_app"
	clientTypeWeb           = "web"
	wechatOpenOAuthFlowTTL  = 10 * time.Minute
	wechatOpenStateProvider = "wechat_open"
)

func mobileAppTokenScopes() []string {
	return []string{
		"profile:read",
		"influencer_creation:read",
		"influencer_creation:write",
		"files:read",
		"files:write",
		"research:read",
	}
}

func normalizeAuthClientType(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), clientTypeMobileApp) {
		return clientTypeMobileApp
	}
	return clientTypeWeb
}

func verifyTurnstileTokenForWebSMS(c *gin.Context, bodyToken string) bool {
	cfg := system_setting.MobileAuthConfigSnapshot()
	if !cfg.SMSTurnstileRequired || !common.TurnstileCheckEnabled {
		return true
	}
	token := strings.TrimSpace(bodyToken)
	if token == "" {
		token = strings.TrimSpace(c.Query("turnstile"))
	}
	if token == "" {
		common.ApiErrorT(c, "Turnstile token is empty")
		return false
	}
	client := &http.Client{Timeout: 8 * time.Second}
	rawRes, err := client.PostForm("https://challenges.cloudflare.com/turnstile/v0/siteverify", url.Values{
		"secret":   {common.TurnstileSecretKey},
		"response": {token},
		"remoteip": {c.ClientIP()},
	})
	if err != nil {
		common.ApiErrorT(c, "Turnstile verification failed, please refresh and try again!")
		return false
	}
	defer rawRes.Body.Close()
	var res struct {
		Success bool `json:"success"`
	}
	if err := common.DecodeJson(rawRes.Body, &res); err != nil || !res.Success {
		common.ApiErrorT(c, "Turnstile verification failed, please refresh and try again!")
		return false
	}
	return true
}

func issueMobileAppLogin(c *gin.Context, user *model.User, method string) {
	if user == nil || user.Id <= 0 || user.Status != common.UserStatusEnabled {
		common.ApiErrorT(c, "User has been banned")
		return
	}
	currentUser, err := model.GetSelfUserById(user.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	now := common.GetTimestamp()
	expiresAt := now + mobileAppTokenTTLSecs
	suffix, err := common.GenerateRandomCharsKey(43)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	rawToken := model.AccessTokenPrefix + suffix
	token := &model.UserAccessToken{
		Name:       mobileAppTokenName,
		DeviceSlot: false,
		TokenHash:  model.AccessTokenFingerprint(rawToken),
		TokenHint:  model.AccessTokenHint(rawToken),
		ExpiresAt:  expiresAt,
	}
	if err := token.SetScopes(mobileAppTokenScopes()); err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		// Reclaim expired mobile tokens without touching CLI DeviceSlot or user PATs.
		if err := tx.Where("user_id = ? AND device_slot = ? AND name = ? AND expires_at > 0 AND expires_at <= ?",
			currentUser.Id, false, mobileAppTokenName, now).Delete(&model.UserAccessToken{}).Error; err != nil {
			return err
		}
		var total int64
		if err := tx.Model(&model.UserAccessToken{}).Where("user_id = ?", currentUser.Id).Count(&total).Error; err != nil {
			return err
		}
		if total >= service.AccessTokenMaxPerUser {
			var oldest model.UserAccessToken
			if err := tx.Where("user_id = ? AND device_slot = ? AND name = ?",
				currentUser.Id, false, mobileAppTokenName).Order("created_at ASC, id ASC").First(&oldest).Error; err == nil {
				if err := tx.Delete(&oldest).Error; err != nil {
					return err
				}
			}
		}
		return model.CreateUserAccessTokenWithTx(tx, currentUser.Id, token, service.AccessTokenMaxPerUser)
	}); err != nil {
		writeSecurityOperationError(c, err)
		return
	}

	c.Set("login_method", method)
	model.UpdateUserLastLoginAt(currentUser.Id)
	setAuthNoStore(c)
	recordLoginAudit(currentUser, c)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"access_token": rawToken,
			"token_type":   "Bearer",
			"expires_at":   expiresAt,
			"scopes":       mobileAppTokenScopes(),
			"user":         buildSelfUserData(currentUser),
		},
	})
}

func completeNativeAuthLogin(c *gin.Context, user *model.User, clientType, method string) {
	if user == nil || user.Id <= 0 || user.Status != common.UserStatusEnabled {
		common.ApiErrorT(c, "User has been banned")
		return
	}
	c.Set("login_method", method)
	if clientType == clientTypeMobileApp {
		challenge, err := service.StartLoginVerification(user, method)
		if err != nil {
			if errors.Is(err, service.ErrVerificationUnavailable) {
				common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Two-factor authentication is required"))
				return
			}
			writeSecurityOperationError(c, err)
			return
		}
		if challenge != nil {
			setAuthNoStore(c)
			common.ApiSuccess(c, challenge)
			return
		}
		issueMobileAppLogin(c, user, method)
		return
	}
	setupLogin(user, c)
}

func handleAuthIdentityResolveError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrAuthIdentityDeleted):
		common.ApiErrorT(c, "User has been deleted")
	case errors.Is(err, model.ErrAuthIdentityRegDisabled):
		common.ApiErrorT(c, "New user registration has been disabled by administrator")
	default:
		writeSecurityOperationError(c, err)
	}
}

func handleSMSError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrPhoneInvalid):
		common.ApiErrorT(c, "Invalid parameters")
	case errors.Is(err, service.ErrSMSAuthDisabled):
		common.ApiErrorStatus(c, http.StatusServiceUnavailable, common.NewMessage("SMS authentication is not enabled"))
	case errors.Is(err, service.ErrSMSRateLimited):
		common.ApiErrorStatus(c, http.StatusTooManyRequests, common.NewMessage("Too many requests, please try again later"))
	case errors.Is(err, service.ErrSMSOTPFormat):
		common.ApiErrorT(c, "Verification code must be 6 digits")
	case errors.Is(err, service.ErrSMSOTPInvalid):
		common.ApiErrorT(c, "Verification code is incorrect or has expired")
	default:
		common.ApiErrorStatus(c, http.StatusBadGateway, common.NewMessage("Failed to send verification code"))
	}
}

type smsSendRequest struct {
	Phone          string `json:"phone"`
	Intent         string `json:"intent"`
	ClientType     string `json:"client_type"`
	TurnstileToken string `json:"turnstile_token"`
}

func SendSMSAuthCode(c *gin.Context) {
	setAuthNoStore(c)
	var req smsSendRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	if !verifyTurnstileTokenForWebSMS(c, req.TurnstileToken) {
		return
	}
	phoneE164, err := model.NormalizePhoneE164(req.Phone)
	if err != nil {
		handleSMSError(c, err)
		return
	}
	intent := strings.TrimSpace(req.Intent)
	if intent != model.AuthFlowIntentBind {
		intent = model.AuthFlowIntentLogin
	}
	challengeToken, expiresIn, err := service.SendSMSOTP(c.Request.Context(), phoneE164, intent, c.ClientIP())
	if err != nil {
		handleSMSError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"challenge_token": challengeToken,
		"expires_in":      expiresIn,
		"cooldown":        60,
	})
}

type smsVerifyRequest struct {
	Phone          string `json:"phone"`
	ChallengeToken string `json:"challenge_token"`
	Code           string `json:"code"`
	ClientType     string `json:"client_type"`
}

func VerifySMSAuthLogin(c *gin.Context) {
	setAuthNoStore(c)
	var req smsVerifyRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	phoneE164, err := model.NormalizePhoneE164(req.Phone)
	if err != nil {
		handleSMSError(c, err)
		return
	}
	if err := service.VerifySMSOTP(phoneE164, req.ChallengeToken, req.Code, model.AuthFlowIntentLogin); err != nil {
		handleSMSError(c, err)
		return
	}
	masked := model.MaskPhoneE164(phoneE164)
	user, _, err := model.FindOrCreateUserByAuthIdentity(
		model.AuthIdentityProviderPhone,
		phoneE164,
		"sms_",
		"User "+masked[max(len(masked)-4, 0):],
		"sms",
		signupAnalytics(c, "sms"),
	)
	if err != nil {
		handleAuthIdentityResolveError(c, err)
		return
	}
	completeNativeAuthLogin(c, user, normalizeAuthClientType(req.ClientType), "sms")
}

func BindSMSPhone(c *gin.Context) {
	setAuthNoStore(c)
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	succeeded := false
	defer func() {
		recordUserSecurityAudit(c, identity.UserID, "user.binding_bind", map[string]any{"provider": "phone", "success": succeeded})
	}()
	var req smsVerifyRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid request")
		return
	}
	phoneE164, err := model.NormalizePhoneE164(req.Phone)
	if err != nil {
		handleSMSError(c, err)
		return
	}
	ctxBytes, err := common.Marshal(service.AccountBindingContext{Provider: "phone"})
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeAccountBind, Context: ctxBytes}) == nil {
		return
	}
	if err := service.VerifySMSOTP(phoneE164, req.ChallengeToken, req.Code, model.AuthFlowIntentBind); err != nil {
		handleSMSError(c, err)
		return
	}
	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		return model.BindUserAuthIdentityWithTx(tx, identity.UserID, model.AuthIdentityProviderPhone, phoneE164, "sms")
	}); err != nil {
		if errors.Is(err, model.ErrAuthIdentityAlreadyBound) {
			common.ApiErrorT(c, "This {{provider}} account has already been bound", providerParams("Phone"))
			return
		}
		writeSecurityOperationError(c, err)
		return
	}
	succeeded = true
	common.ApiSuccess(c, gin.H{"phone_masked": model.MaskPhoneE164(phoneE164)})
}

func StartWeChatOpenWebAuth(c *gin.Context) {
	setAuthNoStore(c)
	cfg := system_setting.MobileAuthConfigSnapshot()
	if !cfg.WeChatOpenEnabled || cfg.WeChatOpenWebAppID == "" || cfg.WeChatOpenWebAppSecret == "" || cfg.WeChatOpenWebRedirect == "" {
		common.ApiErrorT(c, "{{provider}} login and registration has not been enabled by administrator", providerParams("WeChat"))
		return
	}
	browserSecret, err := common.GenerateRandomCharsKey(43)
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	expiresAt := time.Now().Add(wechatOpenOAuthFlowTTL)
	state, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   model.AuthFlowPurposeWeChatOpen,
		Provider:  wechatOpenStateProvider,
		Intent:    model.AuthFlowIntentLogin,
		SessionId: oauthLoginBrowserBinding(browserSecret),
		Payload:   "{}",
		ExpiresAt: expiresAt,
	})
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	http.SetCookie(c.Writer, oauthLoginCookie(state, browserSecret, expiresAt))
	common.ApiSuccess(c, gin.H{
		"state":             state,
		"authorization_url": service.BuildWeChatOpenQRAuthURL(cfg.WeChatOpenWebAppID, cfg.WeChatOpenWebRedirect, state),
		"expires_at":        expiresAt.Unix(),
	})
}

func WeChatOpenWebCallback(c *gin.Context) {
	setAuthNoStore(c)
	cfg := system_setting.MobileAuthConfigSnapshot()
	if !cfg.WeChatOpenEnabled || cfg.WeChatOpenWebAppID == "" || cfg.WeChatOpenWebAppSecret == "" {
		common.ApiErrorT(c, "{{provider}} login and registration has not been enabled by administrator", providerParams("WeChat"))
		return
	}
	state := strings.TrimSpace(c.Query("state"))
	code := strings.TrimSpace(c.Query("code"))
	pendingFlow, err := model.GetAuthFlow(state, model.AuthFlowMatch{
		Purpose:  model.AuthFlowPurposeWeChatOpen,
		Provider: wechatOpenStateProvider,
		Intent:   model.AuthFlowIntentLogin,
	})
	if err != nil {
		writeAccountStatusError(c, http.StatusForbidden, "State parameter is empty or mismatched")
		return
	}
	cookieName := oauthLoginCookie(state, "", time.Time{}).Name
	browserSecret := ""
	cookieCount := 0
	for _, cookie := range c.Request.Cookies() {
		if cookie.Name == cookieName {
			cookieCount++
			browserSecret = cookie.Value
		}
	}
	if cookieCount != 1 || browserSecret == "" || pendingFlow.SessionId == "" ||
		subtle.ConstantTimeCompare([]byte(pendingFlow.SessionId), []byte(oauthLoginBrowserBinding(browserSecret))) != 1 {
		writeAccountStatusError(c, http.StatusForbidden, "State parameter is empty or mismatched")
		return
	}
	if _, err := model.ConsumeAuthFlow(state, model.AuthFlowMatch{
		Purpose:   model.AuthFlowPurposeWeChatOpen,
		Provider:  wechatOpenStateProvider,
		Intent:    model.AuthFlowIntentLogin,
		SessionId: pendingFlow.SessionId,
	}); err != nil {
		writeAccountStatusError(c, http.StatusForbidden, "State parameter is empty or mismatched")
		return
	}
	http.SetCookie(c.Writer, oauthLoginCookie(state, "", time.Time{}))

	wxID, err := service.ExchangeWeChatOpenCode(c.Request.Context(), cfg.WeChatOpenWebAppID, cfg.WeChatOpenWebAppSecret, code)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Verification code is incorrect or has expired"))
		return
	}
	user, _, err := model.FindOrCreateUserByAuthIdentity(
		model.AuthIdentityProviderWeChatUnionID,
		wxID.UnionID,
		"wxo_",
		"WeChat User",
		"web",
		signupAnalytics(c, "wechat_open"),
	)
	if err != nil {
		handleAuthIdentityResolveError(c, err)
		return
	}
	completeNativeAuthLogin(c, user, clientTypeWeb, "wechat_open")
}

type weChatOpenCodeRequest struct {
	Code string `json:"code"`
}

func WeChatOpenAppLogin(c *gin.Context) {
	setAuthNoStore(c)
	cfg := system_setting.MobileAuthConfigSnapshot()
	if !cfg.WeChatOpenEnabled || cfg.WeChatOpenAppID == "" || cfg.WeChatOpenAppSecret == "" {
		common.ApiErrorT(c, "{{provider}} login and registration has not been enabled by administrator", providerParams("WeChat"))
		return
	}
	var req weChatOpenCodeRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	wxID, err := service.ExchangeWeChatOpenCode(c.Request.Context(), cfg.WeChatOpenAppID, cfg.WeChatOpenAppSecret, req.Code)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Verification code is incorrect or has expired"))
		return
	}
	user, _, err := model.FindOrCreateUserByAuthIdentity(
		model.AuthIdentityProviderWeChatUnionID,
		wxID.UnionID,
		"wxo_",
		"WeChat User",
		"app",
		signupAnalytics(c, "wechat_open"),
	)
	if err != nil {
		handleAuthIdentityResolveError(c, err)
		return
	}
	completeNativeAuthLogin(c, user, clientTypeMobileApp, "wechat_open")
}

func BindWeChatOpen(c *gin.Context) {
	setAuthNoStore(c)
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	succeeded := false
	defer func() {
		recordUserSecurityAudit(c, identity.UserID, "user.binding_bind", map[string]any{"provider": "wechat_open", "success": succeeded})
	}()
	cfg := system_setting.MobileAuthConfigSnapshot()
	if !cfg.WeChatOpenEnabled {
		common.ApiErrorT(c, "{{provider}} login and registration has not been enabled by administrator", providerParams("WeChat"))
		return
	}
	var req struct {
		Code       string `json:"code"`
		ClientType string `json:"client_type"`
	}
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid request")
		return
	}
	appID, appSecret := cfg.WeChatOpenWebAppID, cfg.WeChatOpenWebAppSecret
	meta := "web"
	if normalizeAuthClientType(req.ClientType) == clientTypeMobileApp {
		appID, appSecret = cfg.WeChatOpenAppID, cfg.WeChatOpenAppSecret
		meta = "app"
	}
	if appID == "" || appSecret == "" {
		common.ApiErrorT(c, "{{provider}} login and registration has not been enabled by administrator", providerParams("WeChat"))
		return
	}
	ctxBytes, err := common.Marshal(service.AccountBindingContext{Provider: "wechat_open"})
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeAccountBind, Context: ctxBytes}) == nil {
		return
	}
	wxID, err := service.ExchangeWeChatOpenCode(c.Request.Context(), appID, appSecret, req.Code)
	if err != nil {
		common.ApiErrorStatus(c, http.StatusBadRequest, common.NewMessage("Verification code is incorrect or has expired"))
		return
	}
	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		return model.BindUserAuthIdentityWithTx(tx, identity.UserID, model.AuthIdentityProviderWeChatUnionID, wxID.UnionID, meta)
	}); err != nil {
		if errors.Is(err, model.ErrAuthIdentityAlreadyBound) {
			common.ApiErrorT(c, "This {{provider}} account has already been bound", providerParams("WeChat"))
			return
		}
		writeSecurityOperationError(c, err)
		return
	}
	succeeded = true
	common.ApiSuccess(c, gin.H{"wechat_open_bound": true})
}

type appleAuthRequest struct {
	IdentityToken string `json:"identity_token"`
	RawNonce      string `json:"raw_nonce"`
	ClientType    string `json:"client_type"`
}

func AppleAuthLogin(c *gin.Context) {
	setAuthNoStore(c)
	var req appleAuthRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	appleID, err := service.VerifyAppleIdentityToken(c.Request.Context(), req.IdentityToken, req.RawNonce)
	if err != nil {
		if errors.Is(err, service.ErrAppleAuthDisabled) {
			common.ApiErrorT(c, "{{provider}} login and registration has not been enabled by administrator", providerParams("Apple"))
			return
		}
		common.ApiErrorStatus(c, http.StatusUnauthorized, common.NewMessage("Invalid credentials"))
		return
	}
	if err := model.ClaimExternalAuthAssertion("apple_id_token", req.IdentityToken, appleID.ExpiresAt); err != nil {
		common.ApiErrorStatus(c, http.StatusUnauthorized, common.NewMessage("Invalid credentials"))
		return
	}
	user, _, err := model.FindOrCreateUserByAuthIdentity(
		model.AuthIdentityProviderApple,
		appleID.Subject,
		"apl_",
		"Apple User",
		"apple",
		signupAnalytics(c, "apple"),
	)
	if err != nil {
		handleAuthIdentityResolveError(c, err)
		return
	}
	completeNativeAuthLogin(c, user, normalizeAuthClientType(req.ClientType), "apple")
}

func BindAppleAuth(c *gin.Context) {
	setAuthNoStore(c)
	identity, ok := middleware.GetStepUpIdentity(c)
	if !ok {
		writeSecurityOperationError(c, service.ErrAuthTokenInvalid)
		return
	}
	succeeded := false
	defer func() {
		recordUserSecurityAudit(c, identity.UserID, "user.binding_bind", map[string]any{"provider": "apple", "success": succeeded})
	}()
	var req appleAuthRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorT(c, "Invalid request")
		return
	}
	ctxBytes, err := common.Marshal(service.AccountBindingContext{Provider: "apple"})
	if err != nil {
		writeSecurityOperationError(c, err)
		return
	}
	if middleware.RequireSecurityProof(c, service.VerificationOperation{Scope: service.VerificationScopeAccountBind, Context: ctxBytes}) == nil {
		return
	}
	appleID, err := service.VerifyAppleIdentityToken(c.Request.Context(), req.IdentityToken, req.RawNonce)
	if err != nil {
		if errors.Is(err, service.ErrAppleAuthDisabled) {
			common.ApiErrorT(c, "{{provider}} login and registration has not been enabled by administrator", providerParams("Apple"))
			return
		}
		common.ApiErrorStatus(c, http.StatusUnauthorized, common.NewMessage("Invalid credentials"))
		return
	}
	if err := model.DB.Transaction(func(tx *gorm.DB) error {
		if err := model.ClaimExternalAuthAssertionWithTx(tx, "apple_id_token", req.IdentityToken, appleID.ExpiresAt); err != nil {
			return err
		}
		return model.BindUserAuthIdentityWithTx(tx, identity.UserID, model.AuthIdentityProviderApple, appleID.Subject, "apple")
	}); err != nil {
		if errors.Is(err, model.ErrAuthFlowConsumed) || errors.Is(err, model.ErrAuthFlowInvalid) {
			common.ApiErrorStatus(c, http.StatusUnauthorized, common.NewMessage("Invalid credentials"))
			return
		}
		if errors.Is(err, model.ErrAuthIdentityAlreadyBound) {
			common.ApiErrorT(c, "This {{provider}} account has already been bound", providerParams("Apple"))
			return
		}
		writeSecurityOperationError(c, err)
		return
	}
	succeeded = true
	common.ApiSuccess(c, gin.H{"apple_bound": true})
}

func MobileAuthLogout(c *gin.Context) {
	setAuthNoStore(c)
	userID := c.GetInt("id")
	tokenID := c.GetInt("access_token_id")
	if tokenID > 0 && userID > 0 {
		if _, err := model.DeleteUserAccessToken(userID, tokenID); err != nil && !errors.Is(err, model.ErrAccessTokenNotFound) {
			writeSecurityOperationError(c, err)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": ""})
}
