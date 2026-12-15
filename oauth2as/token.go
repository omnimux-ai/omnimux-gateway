package oauth2as

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const maxTokenBodyBytes = 32 * 1024

var (
	errRefreshClientUnauthorized = errors.New("confidential client authentication required")
	errRefreshClientMismatch     = errors.New("refresh token client mismatch")
	errRefreshResourceMismatch   = errors.New("refresh token resource indicator mismatch")
	errRefreshUserInvalidated    = errors.New("user account state invalidated grant")
)

type tokenRequestParams struct {
	GrantType    string `json:"grant_type"`
	Code         string `json:"code"`
	RedirectURI  string `json:"redirect_uri"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	CodeVerifier string `json:"code_verifier"`
	RefreshToken string `json:"refresh_token"`
	Resource     string `json:"resource"`
	Token        string `json:"token"`
}

func writeTokenError(c *gin.Context, status int, errCode, desc string) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
	if status == http.StatusUnauthorized {
		c.Header("WWW-Authenticate", `Basic realm="omnimux-oauth2"`)
	}
	c.JSON(status, gin.H{
		"error":             errCode,
		"error_description": desc,
	})
}

func parseTokenRequestParams(c *gin.Context) (tokenRequestParams, error) {
	var params tokenRequestParams
	if c.Request == nil || c.Request.Body == nil {
		return params, errors.New("request body is required")
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxTokenBodyBytes+1))
	if err != nil || len(body) > maxTokenBodyBytes {
		return params, errors.New("request body is too large")
	}
	contentType := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type")))
	if strings.HasPrefix(contentType, "application/json") {
		if len(bytesTrimSpace(body)) > 0 {
			if err := common.Unmarshal(body, &params); err != nil {
				return params, err
			}
		}
		return params, nil
	}
	values, err := url.ParseQuery(string(body))
	if err != nil {
		return params, err
	}
	params.GrantType = values.Get("grant_type")
	params.Code = values.Get("code")
	params.RedirectURI = values.Get("redirect_uri")
	params.ClientID = values.Get("client_id")
	params.ClientSecret = values.Get("client_secret")
	params.CodeVerifier = values.Get("code_verifier")
	params.RefreshToken = values.Get("refresh_token")
	params.Resource = values.Get("resource")
	params.Token = values.Get("token")
	return params, nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

func parseBasicAuthClient(header string) (clientID, clientSecret string, hasBasic bool, err error) {
	if strings.TrimSpace(header) == "" {
		return "", "", false, nil
	}
	scheme, encoded, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Basic") {
		return "", "", false, errors.New("unsupported Authorization scheme")
	}
	decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if decErr != nil {
		return "", "", true, errors.New("malformed Basic credentials")
	}
	rawID, rawSecret, found := strings.Cut(string(decoded), ":")
	if !found {
		return "", "", true, errors.New("malformed Basic credential pair")
	}
	if unesc, uErr := url.QueryUnescape(rawID); uErr == nil {
		rawID = unesc
	}
	if unesc, uErr := url.QueryUnescape(rawSecret); uErr == nil {
		rawSecret = unesc
	}
	return rawID, rawSecret, true, nil
}

func authenticateTokenClient(c *gin.Context, params tokenRequestParams, requireClientID bool) (*model.OmnimuxOAuthClient, error) {
	basicID, basicSecret, hasBasic, err := parseBasicAuthClient(c.GetHeader("Authorization"))
	if err != nil {
		return nil, err
	}
	if hasBasic && params.ClientSecret != "" {
		return nil, errors.New("multiple client authentication methods provided")
	}
	clientID := strings.TrimSpace(params.ClientID)
	if hasBasic {
		if clientID != "" && clientID != basicID {
			return nil, errors.New("conflicting client_id between Basic auth and body")
		}
		clientID = basicID
	}
	if clientID == "" {
		if !requireClientID {
			return nil, nil
		}
		return nil, errors.New("client_id is required")
	}
	client, err := model.GetOmnimuxOAuthClientByID(clientID)
	if err != nil {
		return nil, err
	}
	switch client.TokenEndpointAuthMethod {
	case "none":
		if hasBasic || params.ClientSecret != "" {
			return nil, errors.New("public client must not provide client_secret")
		}
		return client, nil
	case "client_secret_basic":
		if !hasBasic || basicSecret == "" {
			return nil, errors.New("client_secret_basic credentials required")
		}
		gotHash := hashTokenSHA256(basicSecret)
		if subtle.ConstantTimeCompare([]byte(gotHash), []byte(client.ClientSecretHash)) != 1 {
			return nil, errors.New("invalid client_secret")
		}
		return client, nil
	case "client_secret_post":
		if hasBasic || params.ClientSecret == "" {
			return nil, errors.New("client_secret_post credentials required")
		}
		gotHash := hashTokenSHA256(params.ClientSecret)
		if subtle.ConstantTimeCompare([]byte(gotHash), []byte(client.ClientSecretHash)) != 1 {
			return nil, errors.New("invalid client_secret")
		}
		return client, nil
	default:
		return nil, errors.New("unsupported client authentication method")
	}
}

func isValidPKCECodeVerifier(v string) bool {
	if len(v) < 43 || len(v) > 128 {
		return false
	}
	for i := range len(v) {
		ch := v[i]
		isValid := (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '.' || ch == '_' || ch == '~'
		if !isValid {
			return false
		}
	}
	return true
}

func verifyPKCES256(verifier, expectedChallenge string) bool {
	if !isValidPKCECodeVerifier(verifier) || expectedChallenge == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(expectedChallenge)) == 1
}

func HandleToken(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")

	params, err := parseTokenRequestParams(c)
	if err != nil {
		writeTokenError(c, http.StatusBadRequest, "invalid_request", "malformed token request")
		return
	}

	grantType := strings.TrimSpace(params.GrantType)
	switch grantType {
	case "authorization_code":
		handleAuthorizationCodeGrant(c, params)
	case "refresh_token":
		handleRefreshTokenGrant(c, params)
	default:
		writeTokenError(c, http.StatusBadRequest, "unsupported_grant_type", "supported grant types are authorization_code and refresh_token")
	}
}

func handleAuthorizationCodeGrant(c *gin.Context, params tokenRequestParams) {
	client, err := authenticateTokenClient(c, params, true)
	if err != nil || client == nil {
		writeTokenError(c, http.StatusUnauthorized, "invalid_client", "client authentication failed")
		return
	}
	code := strings.TrimSpace(params.Code)
	redirectURI := params.RedirectURI
	if code == "" || redirectURI == "" {
		writeTokenError(c, http.StatusBadRequest, "invalid_request", "code and redirect_uri are required")
		return
	}

	flow, err := model.ConsumeAuthFlow(code, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuthCode})
	if err != nil {
		writeTokenError(c, http.StatusBadRequest, "invalid_grant", "authorization code is invalid or expired")
		return
	}
	var codePayload oauthAuthCodePayload
	if err := common.UnmarshalJsonStr(flow.Payload, &codePayload); err != nil {
		writeTokenError(c, http.StatusBadRequest, "invalid_grant", "authorization code payload is invalid")
		return
	}
	if subtle.ConstantTimeCompare([]byte(codePayload.ClientID), []byte(client.ClientID)) != 1 ||
		subtle.ConstantTimeCompare([]byte(codePayload.RedirectURI), []byte(redirectURI)) != 1 ||
		codePayload.CodeChallengeMethod != "S256" ||
		!verifyPKCES256(params.CodeVerifier, codePayload.CodeChallenge) {
		writeTokenError(c, http.StatusBadRequest, "invalid_grant", "authorization code does not match client, redirect_uri, or PKCE verifier")
		return
	}

	if res := strings.TrimSpace(params.Resource); res != "" && res != codePayload.Resource {
		writeTokenError(c, http.StatusBadRequest, "invalid_target", "resource indicator mismatch")
		return
	}

	grant, err := model.GetOmnimuxOAuthGrantByID(codePayload.GrantID)
	if err != nil || grant.RevokedAt != nil {
		writeTokenError(c, http.StatusBadRequest, "invalid_grant", "grant is no longer active")
		return
	}
	user, err := model.GetUserCache(grant.UserId)
	if err != nil || user == nil || user.Status != common.UserStatusEnabled || user.AuthVersion <= 0 || user.AuthVersion != grant.UserAuthVersion {
		writeTokenError(c, http.StatusBadRequest, "invalid_grant", "user account state invalidated grant")
		return
	}

	now := time.Now().UTC()
	grantTypes, _ := client.GetGrantTypes()
	plainRefresh := ""
	if slices.Contains(grantTypes, "refresh_token") {
		var rtErr error
		plainRefresh, rtErr = randomOAuthIdentifier("omr_", 43)
		if rtErr != nil {
			writeTokenError(c, http.StatusInternalServerError, "server_error", "failed to issue refresh token")
			return
		}
		familyID, famErr := randomBytesHex(16)
		if famErr != nil {
			writeTokenError(c, http.StatusInternalServerError, "server_error", "failed to issue refresh family")
			return
		}
		refreshRow := &model.OmnimuxOAuthRefreshToken{
			TokenHash: hashTokenSHA256(plainRefresh),
			GrantID:   grant.GrantID,
			FamilyID:  familyID,
			ExpiresAt: now.Add(time.Duration(RefreshTokenTTLSeconds) * time.Second),
			CreatedAt: now,
		}
		if err := model.CreateOmnimuxOAuthRefreshTokenWithTx(model.DB, refreshRow); err != nil {
			writeTokenError(c, http.StatusInternalServerError, "server_error", "failed to store refresh token")
			return
		}
	}

	accessJWT, expiresIn, err := IssueAccessToken(grant, codePayload.Issuer, now)
	if err != nil {
		writeTokenError(c, http.StatusInternalServerError, "server_error", "failed to sign access token")
		return
	}
	scopes, _ := grant.GetScopes()
	resp := gin.H{
		"access_token": accessJWT,
		"token_type":   "Bearer",
		"expires_in":   expiresIn,
		"scope":        strings.Join(scopes, " "),
	}
	if plainRefresh != "" {
		resp["refresh_token"] = plainRefresh
	}
	c.JSON(http.StatusOK, resp)
}

func handleRefreshTokenGrant(c *gin.Context, params tokenRequestParams) {
	client, err := authenticateTokenClient(c, params, false)
	if err != nil {
		writeTokenError(c, http.StatusUnauthorized, "invalid_client", "client authentication failed")
		return
	}
	plainIn := strings.TrimSpace(params.RefreshToken)
	if plainIn == "" {
		writeTokenError(c, http.StatusBadRequest, "invalid_request", "refresh_token is required")
		return
	}

	nextPlain, err := randomOAuthIdentifier("omr_", 43)
	if err != nil {
		writeTokenError(c, http.StatusInternalServerError, "server_error", "failed to rotate refresh token")
		return
	}
	now := time.Now().UTC()
	nextExpiry := now.Add(time.Duration(RefreshTokenTTLSeconds) * time.Second)

	grant, rotErr := model.RotateOmnimuxOAuthRefreshToken(hashTokenSHA256(plainIn), hashTokenSHA256(nextPlain), nextExpiry, now, func(tx *gorm.DB, g *model.OmnimuxOAuthGrant) error {
		owningClient := client
		if owningClient == nil {
			loadedClient, cErr := model.GetOmnimuxOAuthClientByIDWithTx(tx, g.ClientID)
			if cErr != nil || loadedClient.TokenEndpointAuthMethod != "none" {
				return errRefreshClientUnauthorized
			}
			owningClient = loadedClient
		} else if owningClient.ClientID != g.ClientID {
			return errRefreshClientMismatch
		}
		grantTypes, _ := owningClient.GetGrantTypes()
		if !slices.Contains(grantTypes, "refresh_token") {
			return errRefreshClientMismatch
		}
		if res := strings.TrimSpace(params.Resource); res != "" && res != g.Resource {
			return errRefreshResourceMismatch
		}
		var user model.User
		if err := tx.Select("id, status, auth_version").First(&user, g.UserId).Error; err != nil {
			return errRefreshUserInvalidated
		}
		if user.Status != common.UserStatusEnabled || user.AuthVersion <= 0 || user.AuthVersion != g.UserAuthVersion {
			return errRefreshUserInvalidated
		}
		return nil
	})
	if errors.Is(rotErr, model.ErrOAuthRefreshReplay) {
		if grant != nil {
			logger.LogWarn(c.Request.Context(), common.LogText("oauth refresh token replay detected: revoked grant_id=%s client_id=%s user_id=%d", grant.GrantID, grant.ClientID, grant.UserId))
		}
		writeTokenError(c, http.StatusBadRequest, "invalid_grant", "refresh token is invalid or revoked")
		return
	}
	if errors.Is(rotErr, errRefreshClientUnauthorized) {
		writeTokenError(c, http.StatusUnauthorized, "invalid_client", "confidential client authentication required")
		return
	}
	if errors.Is(rotErr, errRefreshResourceMismatch) {
		writeTokenError(c, http.StatusBadRequest, "invalid_target", "resource indicator mismatch")
		return
	}
	if rotErr != nil || grant == nil {
		writeTokenError(c, http.StatusBadRequest, "invalid_grant", "refresh token is invalid, expired, or no longer permitted")
		return
	}

	issuer := CanonicalIssuer(c)
	accessJWT, expiresIn, err := IssueAccessToken(grant, issuer, now)
	if err != nil {
		writeTokenError(c, http.StatusInternalServerError, "server_error", "failed to sign access token")
		return
	}
	scopes, _ := grant.GetScopes()
	c.JSON(http.StatusOK, gin.H{
		"access_token":  accessJWT,
		"token_type":    "Bearer",
		"expires_in":    expiresIn,
		"refresh_token": nextPlain,
		"scope":         strings.Join(scopes, " "),
	})
}

func HandleRevoke(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	params, err := parseTokenRequestParams(c)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request"})
		return
	}
	client, authErr := authenticateTokenClient(c, params, false)
	if authErr != nil {
		c.Header("WWW-Authenticate", `Basic realm="omnimux-oauth2"`)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid_client"})
		return
	}
	clientID := ""
	if client != nil {
		clientID = client.ClientID
	}
	tok := strings.TrimSpace(params.Token)
	if tok != "" {
		if err := model.RevokeOmnimuxOAuthByRefreshHash(hashTokenSHA256(tok), clientID, time.Now().UTC()); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{})
}
