package oauth2as

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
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
	QuotaPerCredit          int64 = 50_000
	DefaultMaxSingleCredits int64 = 50
	DefaultMaxDailyCredits  int64 = 200
	DefaultMaxSingleQuota   int64 = DefaultMaxSingleCredits * QuotaPerCredit
	DefaultMaxDailyQuota    int64 = DefaultMaxDailyCredits * QuotaPerCredit

	oauthRequestTTL = 10 * time.Minute
	oauthCodeTTL    = 60 * time.Second
)

type oauthAuthRequestPayload struct {
	ClientID            string   `json:"client_id"`
	ClientName          string   `json:"client_name"`
	RedirectURI         string   `json:"redirect_uri"`
	State               string   `json:"state,omitempty"`
	CodeChallenge       string   `json:"code_challenge"`
	CodeChallengeMethod string   `json:"code_challenge_method"`
	Resource            string   `json:"resource"`
	RequestedScopes     []string `json:"requested_scopes"`
	Issuer              string   `json:"issuer"`
}

type oauthAuthCodePayload struct {
	ClientID            string `json:"client_id"`
	RedirectURI         string `json:"redirect_uri"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	Resource            string `json:"resource"`
	GrantID             string `json:"grant_id"`
	UserId              int    `json:"user_id"`
	Issuer              string `json:"issuer"`
}

type consentSubmitRequest struct {
	Decision        string   `json:"decision"`
	Scopes          []string `json:"scopes"`
	MaxSingleQuota  *int64   `json:"max_single_quota"`
	MaxDailyQuota   *int64   `json:"max_daily_quota"`
	BoundAPITokenID *int     `json:"bound_api_token_id"`
}

type eligibleAPITokenView struct {
	ID             int    `json:"id"`
	Name           string `json:"name"`
	Group          string `json:"group"`
	RemainQuota    int    `json:"remain_quota"`
	UnlimitedQuota bool   `json:"unlimited_quota"`
}

// CanonicalIssuer returns the configured public base URL, falling back to request headers.
func CanonicalIssuer(c *gin.Context) string {
	base := strings.TrimRight(strings.TrimSpace(system_setting.ServerAddress), "/")
	if base != "" {
		return base
	}
	if c == nil || c.Request == nil {
		return "https://localhost"
	}
	scheme := "https"
	if c.Request.TLS == nil {
		if proto := c.GetHeader("X-Forwarded-Proto"); proto != "" {
			first, _, _ := strings.Cut(proto, ",")
			first = strings.ToLower(strings.TrimSpace(first))
			if first == "http" || first == "https" {
				scheme = first
			}
		} else {
			scheme = "http"
		}
	}
	host := strings.TrimSpace(c.Request.Host)
	if host == "" {
		host = "localhost"
	}
	return scheme + "://" + host
}

func CanonicalMCPResource(c *gin.Context) string {
	return CanonicalIssuer(c) + "/api/mcp"
}

func HandleProtectedResourceMetadata(c *gin.Context) {
	issuer := CanonicalIssuer(c)
	c.Header("Cache-Control", "public, max-age=60")
	c.JSON(http.StatusOK, gin.H{
		"resource":                 issuer + "/api/mcp",
		"authorization_servers":    []string{issuer},
		"bearer_methods_supported": []string{"header"},
		"scopes_supported":         []string{"mcp"},
	})
}

func HandleAuthServerMetadata(c *gin.Context) {
	issuer := CanonicalIssuer(c)
	scopes := append([]string{"mcp", "offline_access"}, service.OmnimuxOAuthAllowedScopes()...)
	c.Header("Cache-Control", "public, max-age=60")
	c.JSON(http.StatusOK, gin.H{
		"issuer":                                         issuer,
		"authorization_endpoint":                         issuer + "/api/oauth2/authorize",
		"token_endpoint":                                 issuer + "/api/oauth2/token",
		"registration_endpoint":                          issuer + "/api/oauth2/register",
		"revocation_endpoint":                            issuer + "/api/oauth2/revoke",
		"jwks_uri":                                       issuer + "/api/oauth2/jwks",
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"token_endpoint_auth_methods_supported":          []string{"none", "client_secret_basic", "client_secret_post"},
		"code_challenge_methods_supported":               []string{"S256"},
		"authorization_response_iss_parameter_supported": true,
		"scopes_supported":                               scopes,
	})
}

func isValidPKCECodeChallenge(s string) bool {
	if len(s) < 43 || len(s) > 128 {
		return false
	}
	for i := range len(s) {
		ch := s[i]
		isValid := (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_'
		if !isValid {
			return false
		}
	}
	return true
}

// defaultMCPGrantScopes returns the safe personal scopes expanded from generic "mcp".
// Note: social:write is excluded by default and must be explicitly checked on consent.
func defaultMCPGrantScopes() []string {
	all := service.OmnimuxOAuthAllowedScopes()
	out := make([]string, 0, len(all))
	for _, s := range all {
		if s == "social:write" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func normalizeRequestedOAuthScopes(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultMCPGrantScopes(), nil
	}
	seen := make(map[string]bool)
	var out []string
	for part := range strings.FieldsSeq(raw) {
		switch part {
		case "offline_access":
			continue
		case "mcp":
			for _, def := range defaultMCPGrantScopes() {
				if !seen[def] {
					seen[def] = true
					out = append(out, def)
				}
			}
		default:
			if !service.IsOmnimuxOAuthScopeAllowed(part) {
				return nil, errors.New("unsupported or disallowed scope: " + part)
			}
			if !seen[part] {
				seen[part] = true
				out = append(out, part)
			}
		}
	}
	if len(out) == 0 {
		out = defaultMCPGrantScopes()
	}
	slices.Sort(out)
	return out, nil
}

func appendQueryParams(baseURI string, params map[string]string) (string, error) {
	parsed, err := url.Parse(baseURI)
	if err != nil {
		return "", err
	}
	q := parsed.Query()
	for k, v := range params {
		if v != "" {
			q.Set(k, v)
		}
	}
	parsed.RawQuery = q.Encode()
	return parsed.String(), nil
}

func redirectAuthError(c *gin.Context, redirectURI, state, issuer, errCode, desc string) {
	target, err := appendQueryParams(redirectURI, map[string]string{
		"error":             errCode,
		"error_description": desc,
		"state":             state,
		"iss":               issuer,
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": errCode, "error_description": desc})
		return
	}
	c.Redirect(http.StatusFound, target)
}

func HandleAuthorize(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	clientID := strings.TrimSpace(c.Query("client_id"))
	redirectURI := c.Query("redirect_uri")
	client, err := model.GetOmnimuxOAuthClientByID(clientID)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_client", "error_description": "client_id is required and must be registered"})
		return
	}
	registeredURIs, err := client.GetRedirectURIs()
	if err != nil || redirectURI == "" || !slices.Contains(registeredURIs, redirectURI) || ValidateRedirectURI(redirectURI) != nil {
		// Never redirect to an unverified or unregistered redirect_uri.
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_request", "error_description": "redirect_uri does not match registered client"})
		return
	}

	issuer := CanonicalIssuer(c)
	state := c.Query("state")
	responseType := strings.TrimSpace(c.Query("response_type"))
	if responseType != "code" {
		redirectAuthError(c, redirectURI, state, issuer, "unsupported_response_type", "only response_type=code is supported")
		return
	}
	method := strings.TrimSpace(c.Query("code_challenge_method"))
	challenge := strings.TrimSpace(c.Query("code_challenge"))
	if method != "S256" || !isValidPKCECodeChallenge(challenge) {
		redirectAuthError(c, redirectURI, state, issuer, "invalid_request", "PKCE code_challenge with code_challenge_method=S256 is required")
		return
	}

	expectedResource := CanonicalMCPResource(c)
	resource := strings.TrimSpace(c.Query("resource"))
	if resource == "" {
		resource = expectedResource
	} else if resource != expectedResource {
		redirectAuthError(c, redirectURI, state, issuer, "invalid_target", "resource indicator does not match this MCP server")
		return
	}

	scopes, scopeErr := normalizeRequestedOAuthScopes(c.Query("scope"))
	if scopeErr != nil {
		redirectAuthError(c, redirectURI, state, issuer, "invalid_scope", scopeErr.Error())
		return
	}

	payloadRaw, err := common.Marshal(oauthAuthRequestPayload{
		ClientID:            client.ClientID,
		ClientName:          client.ClientName,
		RedirectURI:         redirectURI,
		State:               state,
		CodeChallenge:       challenge,
		CodeChallengeMethod: method,
		Resource:            resource,
		RequestedScopes:     scopes,
		Issuer:              issuer,
	})
	if err != nil {
		redirectAuthError(c, redirectURI, state, issuer, "server_error", "failed to prepare authorization flow")
		return
	}

	flowToken, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   model.AuthFlowPurposeOAuthRequest,
		Intent:    model.AuthFlowIntentPending,
		Payload:   string(payloadRaw),
		ExpiresAt: time.Now().Add(oauthRequestTTL),
	})
	if err != nil {
		redirectAuthError(c, redirectURI, state, issuer, "server_error", "failed to initialize authorization flow")
		return
	}

	consentURL := issuer + "/oauth/consent?flow=" + url.QueryEscape(flowToken)
	c.Redirect(http.StatusFound, consentURL)
}

func requireBrowserSessionIdentity(c *gin.Context) (service.AuthIdentity, bool) {
	identity, ok := middleware.GetSessionAuthIdentity(c)
	if !ok {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"code":    "AUTH_SESSION_REQUIRED",
			"message": "a dashboard login session is required",
		})
		return service.AuthIdentity{}, false
	}
	return identity, true
}

func isTokenAllowIPsEmpty(token *model.Token) bool {
	return token != nil && (token.AllowIps == nil || strings.TrimSpace(*token.AllowIps) == "")
}

func listEligibleAPITokensForUser(userID int) ([]eligibleAPITokenView, error) {
	tokens, err := model.GetAllUserTokens(userID, 0, 100)
	if err != nil {
		return nil, err
	}
	now := common.GetTimestamp()
	eligible := make([]eligibleAPITokenView, 0, len(tokens))
	for _, tok := range tokens {
		if tok == nil || tok.Status != common.TokenStatusEnabled {
			continue
		}
		if tok.ExpiredTime != -1 && tok.ExpiredTime <= now {
			continue
		}
		if !isTokenAllowIPsEmpty(tok) {
			continue
		}
		eligible = append(eligible, eligibleAPITokenView{
			ID:             tok.Id,
			Name:           tok.Name,
			Group:          tok.Group,
			RemainQuota:    tok.RemainQuota,
			UnlimitedQuota: tok.UnlimitedQuota,
		})
	}
	return eligible, nil
}

func validateBoundAPITokenForUser(userID, tokenID int) error {
	if tokenID == 0 {
		return nil
	}
	if tokenID < 0 {
		return errors.New("INVALID_API_TOKEN")
	}
	tok, err := model.GetTokenByIds(tokenID, userID)
	if err != nil || tok == nil {
		return errors.New("API_TOKEN_NOT_FOUND")
	}
	if tok.Status != common.TokenStatusEnabled {
		return errors.New("API_TOKEN_DISABLED")
	}
	if tok.ExpiredTime != -1 && tok.ExpiredTime <= common.GetTimestamp() {
		return errors.New("API_TOKEN_EXPIRED")
	}
	if !isTokenAllowIPsEmpty(tok) {
		return errors.New("TOKEN_ALLOW_IPS_INCOMPATIBLE")
	}
	return nil
}

func HandleGetConsent(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	identity, ok := requireBrowserSessionIdentity(c)
	if !ok {
		return
	}
	flowToken := strings.TrimSpace(c.Param("flow"))
	flow, err := model.GetAuthFlow(flowToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuthRequest})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_FLOW_INVALID", "message": "authorization request is invalid or expired"})
		return
	}
	var reqPayload oauthAuthRequestPayload
	if err := common.UnmarshalJsonStr(flow.Payload, &reqPayload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_FLOW_INVALID", "message": "authorization request payload is invalid"})
		return
	}
	eligibleTokens, err := listEligibleAPITokensForUser(identity.UserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "OAUTH_CONSENT_ERROR", "message": "failed to load API tokens"})
		return
	}
	redirectHost := ""
	if parsed, parseErr := url.Parse(reqPayload.RedirectURI); parseErr == nil {
		redirectHost = parsed.Host
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"client_id":            reqPayload.ClientID,
			"client_name":          reqPayload.ClientName,
			"redirect_host":        redirectHost,
			"resource":             reqPayload.Resource,
			"requested_scopes":     reqPayload.RequestedScopes,
			"allowed_scopes":       service.OmnimuxOAuthAllowedScopes(),
			"default_single_quota": DefaultMaxSingleQuota,
			"default_daily_quota":  DefaultMaxDailyQuota,
			"quota_per_credit":     QuotaPerCredit,
			"eligible_api_tokens":  eligibleTokens,
			"expires_at":           flow.ExpiresAt.Unix(),
		},
	})
}

func HandleSubmitConsent(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	identity, ok := requireBrowserSessionIdentity(c)
	if !ok {
		return
	}
	flowToken := strings.TrimSpace(c.Param("flow"))
	if c.Request == nil || c.Request.Body == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_REQUEST", "message": "invalid request body"})
		return
	}
	var req consentSubmitRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_REQUEST", "message": "invalid request body"})
		return
	}

	decision := strings.ToLower(strings.TrimSpace(req.Decision))
	if decision != "approve" && decision != "deny" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_DECISION", "message": "decision must be approve or deny"})
		return
	}

	if decision == "deny" {
		var reqPayload oauthAuthRequestPayload
		_, err := model.ConsumeAuthFlowWithAction(flowToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuthRequest}, func(_ *gorm.DB, flow *model.AuthFlow) error {
			return common.UnmarshalJsonStr(flow.Payload, &reqPayload)
		})
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_FLOW_INVALID", "message": "authorization request is invalid or expired"})
			return
		}
		redirectURL, err := appendQueryParams(reqPayload.RedirectURI, map[string]string{
			"error": "access_denied",
			"state": reqPayload.State,
			"iss":   reqPayload.Issuer,
		})
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_FLOW_INVALID", "message": "invalid redirect URI"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"redirect_url": redirectURL}})
		return
	}

	// Validate consent selections before consuming the one-time flow.
	if len(req.Scopes) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_SCOPE_EMPTY", "message": "select at least one permission"})
		return
	}
	seen := make(map[string]bool, len(req.Scopes))
	scopes := make([]string, 0, len(req.Scopes))
	for _, s := range req.Scopes {
		s = strings.TrimSpace(s)
		if !service.IsOmnimuxOAuthScopeAllowed(s) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_SCOPE_FORBIDDEN", "message": "requested scope is not permitted for OAuth MCP grants"})
			return
		}
		if !seen[s] {
			seen[s] = true
			scopes = append(scopes, s)
		}
	}
	slices.Sort(scopes)

	maxSingle := DefaultMaxSingleQuota
	if req.MaxSingleQuota != nil {
		maxSingle = *req.MaxSingleQuota
	}
	maxDaily := DefaultMaxDailyQuota
	if req.MaxDailyQuota != nil {
		maxDaily = *req.MaxDailyQuota
	}
	if maxSingle < 0 || maxDaily < 0 || maxSingle > int64(common.MaxWalletQuota) || maxDaily > int64(common.MaxWalletQuota) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_QUOTA_INVALID", "message": "spend cap quota is out of bounds"})
		return
	}
	if maxDaily == 0 && maxSingle > 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_QUOTA_INVALID", "message": "single-request limit cannot exceed zero daily limit"})
		return
	}
	if maxDaily > 0 && maxSingle > maxDaily {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_QUOTA_INVALID", "message": "single-request limit cannot exceed daily limit"})
		return
	}

	boundTokenID := 0
	if req.BoundAPITokenID != nil {
		boundTokenID = *req.BoundAPITokenID
	}
	if errCode := validateBoundAPITokenForUser(identity.UserID, boundTokenID); errCode != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": errCode.Error(), "message": "selected API token cannot be bound to this OAuth grant"})
		return
	}

	var reqPayload oauthAuthRequestPayload
	var authCode string
	now := time.Now().UTC()
	grantID, err := randomOAuthIdentifier("omg_", 24)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "SERVER_ERROR", "message": "failed to generate grant id"})
		return
	}

	_, err = model.ConsumeAuthFlowWithAction(flowToken, model.AuthFlowMatch{Purpose: model.AuthFlowPurposeOAuthRequest}, func(tx *gorm.DB, flow *model.AuthFlow) error {
		if err := common.UnmarshalJsonStr(flow.Payload, &reqPayload); err != nil {
			return err
		}
		user, err := model.ValidateAuthSessionUserWithTx(tx, model.AuthSessionIdentity{
			UserID:          identity.UserID,
			SessionID:       identity.SessionID,
			UserAuthVersion: identity.UserAuthVersion,
			SessionVersion:  identity.SessionVersion,
		})
		if err != nil {
			return err
		}
		grant := &model.OmnimuxOAuthGrant{
			GrantID:          grantID,
			UserId:           user.Id,
			ClientID:         reqPayload.ClientID,
			UserAuthVersion:  user.AuthVersion,
			Resource:         reqPayload.Resource,
			BoundAPITokenID:  boundTokenID,
			MaxSingleQuota:   maxSingle,
			MaxDailyQuota:    maxDaily,
			DailySpentQuota:  0,
			DailySpentDayUTC: now.Format("2006-01-02"),
			CreatedAt:        now,
		}
		if err := grant.SetScopes(scopes); err != nil {
			return err
		}
		if err := model.CreateOmnimuxOAuthGrantWithTx(tx, grant); err != nil {
			return err
		}
		if err := model.TouchOmnimuxOAuthClientAuthorizedWithTx(tx, reqPayload.ClientID, now); err != nil {
			return err
		}
		codePayloadRaw, err := common.Marshal(oauthAuthCodePayload{
			ClientID:            reqPayload.ClientID,
			RedirectURI:         reqPayload.RedirectURI,
			CodeChallenge:       reqPayload.CodeChallenge,
			CodeChallengeMethod: reqPayload.CodeChallengeMethod,
			Resource:            reqPayload.Resource,
			GrantID:             grantID,
			UserId:              user.Id,
			Issuer:              reqPayload.Issuer,
		})
		if err != nil {
			return err
		}
		rawCode, err := randomOAuthIdentifier("omc_code_", 32)
		if err != nil {
			return err
		}
		if _, _, err := model.CreateAuthFlowWithTx(tx, model.AuthFlowCreate{
			Purpose:   model.AuthFlowPurposeOAuthCode,
			Intent:    model.AuthFlowIntentLogin,
			UserId:    user.Id,
			Payload:   string(codePayloadRaw),
			ExpiresAt: time.Now().Add(oauthCodeTTL),
			Token:     rawCode,
		}); err != nil {
			return err
		}
		authCode = rawCode
		return nil
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_FLOW_INVALID", "message": "authorization request could not be approved"})
		return
	}

	redirectURL, err := appendQueryParams(reqPayload.RedirectURI, map[string]string{
		"code":  authCode,
		"state": reqPayload.State,
		"iss":   reqPayload.Issuer,
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "SERVER_ERROR", "message": "failed to build redirect URI"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"redirect_url": redirectURL}})
}
