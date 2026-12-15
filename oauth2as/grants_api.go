package oauth2as

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

type oauthGrantView struct {
	GrantID          string   `json:"grant_id"`
	ClientID         string   `json:"client_id"`
	ClientName       string   `json:"client_name"`
	Resource         string   `json:"resource"`
	Scopes           []string `json:"scopes"`
	BoundAPITokenID  int      `json:"bound_api_token_id"`
	BoundAPIToken    string   `json:"bound_api_token_name,omitempty"`
	BoundTokenGroup  string   `json:"bound_api_token_group,omitempty"`
	MaxSingleQuota   int64    `json:"max_single_quota"`
	MaxDailyQuota    int64    `json:"max_daily_quota"`
	DailySpentQuota  int64    `json:"daily_spent_quota"`
	DailySpentDayUTC string   `json:"daily_spent_day_utc"`
	LastUsedAt       *int64   `json:"last_used_at,omitempty"`
	CreatedAt        int64    `json:"created_at"`
}

type updateGrantRequest struct {
	MaxSingleQuota  *int64 `json:"max_single_quota"`
	MaxDailyQuota   *int64 `json:"max_daily_quota"`
	BoundAPITokenID *int   `json:"bound_api_token_id"`
}

func buildGrantView(grant *model.OmnimuxOAuthGrant, todayUTC string) oauthGrantView {
	scopes, _ := grant.GetScopes()
	if scopes == nil {
		scopes = []string{}
	}
	clientName := grant.ClientID
	if client, err := model.GetOmnimuxOAuthClientByID(grant.ClientID); err == nil && client.ClientName != "" {
		clientName = client.ClientName
	}
	spent := grant.DailySpentQuota
	if grant.DailySpentDayUTC != todayUTC {
		spent = 0
	}
	view := oauthGrantView{
		GrantID:          grant.GrantID,
		ClientID:         grant.ClientID,
		ClientName:       clientName,
		Resource:         grant.Resource,
		Scopes:           scopes,
		BoundAPITokenID:  grant.BoundAPITokenID,
		MaxSingleQuota:   grant.MaxSingleQuota,
		MaxDailyQuota:    grant.MaxDailyQuota,
		DailySpentQuota:  spent,
		DailySpentDayUTC: todayUTC,
		CreatedAt:        grant.CreatedAt.Unix(),
	}
	if grant.LastUsedAt != nil {
		ts := grant.LastUsedAt.Unix()
		view.LastUsedAt = &ts
	}
	if grant.BoundAPITokenID > 0 {
		if tok, err := model.GetTokenByIds(grant.BoundAPITokenID, grant.UserId); err == nil && tok != nil {
			view.BoundAPIToken = tok.Name
			view.BoundTokenGroup = tok.Group
		}
	}
	return view
}

func HandleListUserGrants(c *gin.Context) {
	identity, ok := requireBrowserSessionIdentity(c)
	if !ok {
		return
	}
	grants, err := model.ListOmnimuxOAuthGrantsByUser(identity.UserID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "OAUTH_GRANTS_LIST_ERROR", "message": "failed to list connected OAuth grants"})
		return
	}
	todayUTC := time.Now().UTC().Format("2006-01-02")
	items := make([]oauthGrantView, 0, len(grants))
	for i := range grants {
		items = append(items, buildGrantView(&grants[i], todayUTC))
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"items":            items,
			"quota_per_credit": QuotaPerCredit,
		},
	})
}

func HandleUpdateUserGrant(c *gin.Context) {
	identity, ok := requireBrowserSessionIdentity(c)
	if !ok {
		return
	}
	grantID := strings.TrimSpace(c.Param("grant_id"))
	existing, err := model.GetOmnimuxOAuthGrantByID(grantID)
	if err != nil || existing.UserId != identity.UserID || existing.RevokedAt != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "code": "OAUTH_GRANT_NOT_FOUND", "message": "connected OAuth grant not found"})
		return
	}
	if c.Request == nil || c.Request.Body == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_REQUEST", "message": "invalid request body"})
		return
	}
	var req updateGrantRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "INVALID_REQUEST", "message": "invalid request body"})
		return
	}
	maxSingle := existing.MaxSingleQuota
	if req.MaxSingleQuota != nil {
		maxSingle = *req.MaxSingleQuota
	}
	maxDaily := existing.MaxDailyQuota
	if req.MaxDailyQuota != nil {
		maxDaily = *req.MaxDailyQuota
	}
	if maxSingle < 0 || maxDaily < 0 || maxSingle > int64(common.MaxWalletQuota) || maxDaily > int64(common.MaxWalletQuota) ||
		(maxDaily == 0 && maxSingle > 0) || (maxDaily > 0 && maxSingle > maxDaily) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_QUOTA_INVALID", "message": "spend cap quota is out of bounds"})
		return
	}
	boundTokenID := existing.BoundAPITokenID
	if req.BoundAPITokenID != nil {
		boundTokenID = *req.BoundAPITokenID
		if errCode := validateBoundAPITokenForUser(identity.UserID, boundTokenID); errCode != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": errCode.Error(), "message": "selected API token cannot be bound to this OAuth grant"})
			return
		}
	}
	updated, err := model.UpdateOmnimuxOAuthGrant(identity.UserID, grantID, maxSingle, maxDaily, boundTokenID)
	if err != nil {
		if errors.Is(err, model.ErrOAuthGrantNotFound) || errors.Is(err, model.ErrOAuthGrantRevoked) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "code": "OAUTH_GRANT_NOT_FOUND", "message": "connected OAuth grant not found"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "code": "OAUTH_GRANT_UPDATE_ERROR", "message": "failed to update OAuth grant"})
		return
	}
	todayUTC := time.Now().UTC().Format("2006-01-02")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": buildGrantView(updated, todayUTC)})
}

func HandleRevokeUserGrant(c *gin.Context) {
	identity, ok := requireBrowserSessionIdentity(c)
	if !ok {
		return
	}
	grantID := strings.TrimSpace(c.Param("grant_id"))
	if err := model.RevokeOmnimuxOAuthGrant(identity.UserID, grantID, time.Now().UTC()); err != nil {
		if errors.Is(err, model.ErrOAuthGrantNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "code": "OAUTH_GRANT_NOT_FOUND", "message": "connected OAuth grant not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "code": "OAUTH_GRANT_REVOKE_ERROR", "message": "failed to revoke OAuth grant"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"revoked": true}})
}
