package controller

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	desktopEmbedTicketTTL      = 30 * time.Second
	maxDesktopEmbedRequestSize = 8192
)

var allowedDesktopEmbedSurfaces = []string{"influencer"}

// desktopEmbedRequiredScopes keeps PAT issuance symmetric with the capabilities
// exposed to desktop_embed sessions (character/video billing, task history,
// file uploads, and read-only profile/wallet status).
var desktopEmbedRequiredScopes = []string{
	"influencer_creation:read",
	"influencer_creation:write",
	"files:write",
	"profile:read",
	"usage:read",
	"wallet:read",
}

func hasAllDesktopEmbedScopes(scopes []string) bool {
	for _, required := range desktopEmbedRequiredScopes {
		if !service.AccessTokenScopeGranted(scopes, required) {
			return false
		}
	}
	return true
}

func contextAccessTokenScopes(c *gin.Context) []string {
	raw, exists := c.Get("access_token_scopes")
	if !exists || raw == nil {
		return nil
	}
	scopes, ok := raw.([]string)
	if !ok {
		return nil
	}
	return scopes
}

type desktopEmbedTicketPayload struct {
	UserID        int    `json:"user_id"`
	AuthVersion   int64  `json:"auth_version"`
	AccessTokenID int    `json:"access_token_id"`
	Surface       string `json:"surface"`
}

func readDesktopEmbedJSON(c *gin.Context, dst any, allowEmpty bool) bool {
	if c.Request == nil || c.Request.Body == nil {
		return allowEmpty
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxDesktopEmbedRequestSize+1))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_REQUEST", "message": "failed to read request body"})
		return false
	}
	if len(raw) > maxDesktopEmbedRequestSize {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"success": false, "code": "PAYLOAD_TOO_LARGE", "message": "request body too large"})
		return false
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return allowEmpty
	}
	if err := common.Unmarshal([]byte(trimmed), dst); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_REQUEST", "message": "invalid JSON request body"})
		return false
	}
	return true
}

// CreateDesktopEmbedTicket mints a 30-second, single-use opaque ticket from a
// scoped personal access token so the desktop shell can sign in its embedded
// workbench WebContentsView without exposing long-lived credentials.
func CreateDesktopEmbedTicket(c *gin.Context) {
	setAuthNoStore(c)
	accessTokenID := c.GetInt("access_token_id")
	if !c.GetBool("use_access_token") || c.GetBool("access_token_legacy") || accessTokenID <= 0 {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"code":    "DESKTOP_EMBED_PAT_REQUIRED",
			"message": "a scoped access token is required",
		})
		return
	}
	if !hasAllDesktopEmbedScopes(contextAccessTokenScopes(c)) {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"code":    "DESKTOP_EMBED_SCOPE_INSUFFICIENT",
			"message": "access token lacks required permissions for desktop embed",
		})
		return
	}

	var req struct {
		Surface string `json:"surface"`
	}
	if !readDesktopEmbedJSON(c, &req, true) {
		return
	}
	surface := strings.TrimSpace(req.Surface)
	if surface == "" {
		surface = "influencer"
	}
	if !slices.Contains(allowedDesktopEmbedSurfaces, surface) {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"code":    "INVALID_SURFACE",
			"message": "unsupported desktop embed surface",
		})
		return
	}

	userID := c.GetInt("id")
	user, err := model.GetUserCache(userID)
	if err != nil || user == nil || user.Id <= 0 || user.Status != common.UserStatusEnabled || user.AuthVersion <= 0 {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"code":    "AUTH_UNAUTHORIZED",
			"message": "user account is not active",
		})
		return
	}

	payloadBytes, err := common.Marshal(desktopEmbedTicketPayload{
		UserID:        user.Id,
		AuthVersion:   user.AuthVersion,
		AccessTokenID: accessTokenID,
		Surface:       surface,
	})
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}

	ticket, _, err := model.CreateAuthFlow(model.AuthFlowCreate{
		Purpose:   model.AuthFlowPurposeDesktopEmbed,
		Intent:    surface,
		UserId:    user.Id,
		SessionId: model.AccessTokenSessionID(accessTokenID),
		Payload:   string(payloadBytes),
		ExpiresAt: time.Now().Add(desktopEmbedTicketTTL),
	})
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"ticket":     ticket,
			"expires_in": int(desktopEmbedTicketTTL.Seconds()),
			"surface":    surface,
		},
	})
}

// ExchangeDesktopEmbedTicket atomically consumes a single-use ticket and
// issues a least-privilege desktop_embed browser session + Refresh Cookie.
func ExchangeDesktopEmbedTicket(c *gin.Context) {
	setAuthNoStore(c)
	if _, hasTicketQuery := c.GetQuery("ticket"); hasTicketQuery {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"code":    "INVALID_REQUEST",
			"message": "ticket must be sent in the JSON request body",
		})
		return
	}

	var req struct {
		Ticket string `json:"ticket"`
	}
	if !readDesktopEmbedJSON(c, &req, false) {
		return
	}
	if strings.TrimSpace(req.Ticket) == "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"code":    "INVALID_REQUEST",
			"message": "ticket is required",
		})
		return
	}

	var payload desktopEmbedTicketPayload
	var flowUserID int
	_, err := model.ConsumeAuthFlowWithAction(
		req.Ticket,
		model.AuthFlowMatch{Purpose: model.AuthFlowPurposeDesktopEmbed},
		func(tx *gorm.DB, flow *model.AuthFlow) error {
			flowUserID = flow.UserId
			if err := common.UnmarshalJsonStr(flow.Payload, &payload); err != nil {
				return model.ErrAuthFlowInvalid
			}
			if payload.UserID <= 0 || payload.UserID != flow.UserId || payload.AccessTokenID <= 0 || payload.AuthVersion <= 0 || !slices.Contains(allowedDesktopEmbedSurfaces, payload.Surface) {
				return model.ErrAuthFlowInvalid
			}
			err := model.ValidateAuthSessionWithTx(tx, model.AuthSessionIdentity{
				UserID:          payload.UserID,
				SessionID:       model.AccessTokenSessionID(payload.AccessTokenID),
				UserAuthVersion: payload.AuthVersion,
				SessionVersion:  model.AccessTokenSessionVersion,
			})
			if err != nil {
				if errors.Is(err, model.ErrUserSessionInactive) || errors.Is(err, gorm.ErrRecordNotFound) {
					return service.ErrLoginSessionRevoked
				}
				return err
			}
			var pat model.UserAccessToken
			if patErr := tx.Where("id = ? AND user_id = ?", payload.AccessTokenID, payload.UserID).First(&pat).Error; patErr != nil {
				if errors.Is(patErr, gorm.ErrRecordNotFound) {
					return service.ErrLoginSessionRevoked
				}
				return patErr
			}
			if pat.Expired(time.Now().Unix()) || !hasAllDesktopEmbedScopes(pat.GetScopes()) {
				return service.ErrLoginSessionRevoked
			}
			return nil
		},
	)
	if err != nil {
		auditFailureReason := "invalid_ticket"
		auditStatus := http.StatusUnauthorized
		switch {
		case errors.Is(err, service.ErrLoginSessionRevoked):
			auditFailureReason = "source_pat_revoked"
		case errors.Is(err, model.ErrAuthFlowExpired):
			auditFailureReason = "expired_ticket"
		case errors.Is(err, model.ErrAuthFlowConsumed):
			auditFailureReason = "replayed_ticket"
		case !errors.Is(err, model.ErrAuthFlowInvalid):
			auditStatus = http.StatusInternalServerError
			auditFailureReason = "internal_error"
		}
		auditUserID := payload.UserID
		if auditUserID <= 0 {
			auditUserID = flowUserID
		}
		auditUsername := ""
		if auditUserID <= 0 {
			auditUsername = "anonymous"
		}
		model.RecordAuditLog(c, model.AuditLog{
			UserId:     auditUserID,
			Username:   auditUsername,
			ActorRole:  common.RoleCommonUser,
			Category:   model.AuditCategoryLogin,
			Action:     "desktop_embed.exchange",
			AuthMethod: service.LoginMethodDesktopEmbed,
			Status:     auditStatus,
			Success:    false,
			Other: model.AuditOther{
				LoginMethod: service.LoginMethodDesktopEmbed,
				Op: &model.AuditOperation{
					Action: "desktop_embed.exchange",
					Params: model.AuditFields{"failure_reason": auditFailureReason},
				},
			},
		})
		if errors.Is(err, service.ErrLoginSessionRevoked) {
			writeAuthSessionError(c, service.ErrLoginSessionRevoked)
			return
		}
		if errors.Is(err, model.ErrAuthFlowInvalid) || errors.Is(err, model.ErrAuthFlowExpired) || errors.Is(err, model.ErrAuthFlowConsumed) {
			writeAuthSessionError(c, service.ErrAuthTokenInvalid)
			return
		}
		writeAuthSessionError(c, err)
		return
	}

	if existingRefresh, cookieErr := service.ReadRefreshCookie(c); cookieErr == nil {
		if existingSID, ok := service.RefreshTokenSID(existingRefresh); ok {
			if existingSession, lookupErr := model.GetUserSessionBySID(existingSID); lookupErr == nil &&
				existingSession.UserID == payload.UserID &&
				existingSession.LoginMethod == service.LoginMethodDesktopEmbed &&
				existingSession.Status == model.UserSessionStatusActive {
				_, _ = model.RevokeUserSession(payload.UserID, existingSID, "desktop_embed_replaced")
			}
		}
	}

	bundle, err := service.CreateLoginSessionAtAuthVersion(
		payload.UserID,
		payload.AuthVersion,
		service.LoginMethodDesktopEmbed,
		c.ClientIP(),
		c.Request.UserAgent(),
	)
	if err != nil {
		writeAuthSessionError(c, err)
		return
	}

	user, err := model.GetSelfUserById(payload.UserID)
	if err != nil {
		_, _ = model.RevokeUserSession(payload.UserID, bundle.Session.SID, "user_lookup_failed")
		writeAuthSessionError(c, err)
		return
	}

	service.WriteRefreshCookie(c, bundle.RefreshToken)
	model.RecordAuditLog(c, model.AuditLog{
		UserId:     user.Id,
		Username:   user.Username,
		ActorRole:  user.Role,
		Category:   model.AuditCategoryLogin,
		Action:     "desktop_embed.exchange",
		AuthMethod: service.LoginMethodDesktopEmbed,
		Status:     http.StatusOK,
		Success:    true,
		Other: model.AuditOther{
			LoginMethod: service.LoginMethodDesktopEmbed,
			Op: &model.AuditOperation{
				Action: "desktop_embed.exchange",
				Params: model.AuditFields{"surface": payload.Surface},
			},
		},
	})
	userData := buildSelfUserData(user)
	attachBrowserChatwootIdentity(userData, user.Id)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data": gin.H{
			"access_token":      bundle.AccessToken,
			"token_type":        bundle.TokenType,
			"access_expires_at": bundle.AccessExpiresAt,
			"user":              userData,
			"session":           bundle.Session,
		},
	})
}
