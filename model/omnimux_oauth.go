package model

import (
	"errors"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	AuthFlowPurposeOAuthRequest = "omnimux_oauth_req"
	AuthFlowPurposeOAuthCode    = "omnimux_oauth_code"
	AuthFlowPurposeMCPEstimate  = "omnimux_mcp_est"
	AuthFlowPurposeMCPDraft     = "omnimux_mcp_draft"

	OAuthSigningKeySlotActive = "active"
	OAuthSigningKeyStatusLive = "active"
)

var (
	ErrOAuthClientNotFound           = errors.New("oauth client not found")
	ErrOAuthGrantNotFound            = errors.New("oauth grant not found")
	ErrOAuthGrantRevoked             = errors.New("oauth grant has been revoked")
	ErrOAuthGrantInvalidQuota        = errors.New("oauth grant quota is invalid")
	ErrOAuthGrantSingleQuotaExceeded = errors.New("oauth grant single-request quota limit exceeded")
	ErrOAuthGrantDailyQuotaExceeded  = errors.New("oauth grant daily quota limit exceeded")
	ErrOAuthRefreshInvalid           = errors.New("oauth refresh token is invalid")
	ErrOAuthRefreshExpired           = errors.New("oauth refresh token has expired")
	ErrOAuthRefreshReplay            = errors.New("oauth refresh token replay detected")
)

// OmnimuxOAuthSigningKey stores cluster-shared Ed25519 JWKS key material.
// Private key seeds are encrypted at rest with a secret derived from CryptoSecret.
type OmnimuxOAuthSigningKey struct {
	Id                  int64      `gorm:"primaryKey"`
	Slot                string     `gorm:"type:varchar(32);not null;uniqueIndex"`
	Kid                 string     `gorm:"type:varchar(64);not null;uniqueIndex"`
	Algorithm           string     `gorm:"type:varchar(16);not null"`
	PublicJWK           string     `gorm:"type:text;not null"`
	EncryptedPrivateKey string     `gorm:"type:text;not null"`
	Status              string     `gorm:"type:varchar(16);not null;index"`
	CreatedAt           time.Time  `gorm:"not null"`
	ExpiresAt           *time.Time `gorm:"index"`
}

func (OmnimuxOAuthSigningKey) TableName() string {
	return "omnimux_oauth_signing_keys"
}

// OmnimuxOAuthClient stores registered OAuth 2.1 clients (static or RFC 7591 DCR).
type OmnimuxOAuthClient struct {
	Id                      int64      `gorm:"primaryKey"`
	ClientID                string     `gorm:"type:varchar(64);not null;uniqueIndex"`
	ClientSecretHash        string     `gorm:"type:varchar(64)"`
	ClientName              string     `gorm:"type:varchar(128);not null"`
	RedirectURIs            string     `gorm:"type:text;not null"`
	GrantTypes              string     `gorm:"type:varchar(255);not null"`
	TokenEndpointAuthMethod string     `gorm:"type:varchar(32);not null"`
	IsDynamic               bool       `gorm:"not null"`
	CreatedByIPHash         string     `gorm:"type:varchar(64);index"`
	LastAuthorizedAt        *time.Time `gorm:"index"`
	CreatedAt               time.Time  `gorm:"not null;index"`
}

func (OmnimuxOAuthClient) TableName() string {
	return "omnimux_oauth_clients"
}

func (c *OmnimuxOAuthClient) GetRedirectURIs() ([]string, error) {
	if c == nil || c.RedirectURIs == "" {
		return nil, nil
	}
	var uris []string
	if err := common.UnmarshalJsonStr(c.RedirectURIs, &uris); err != nil {
		return nil, err
	}
	return uris, nil
}

func (c *OmnimuxOAuthClient) SetRedirectURIs(uris []string) error {
	raw, err := common.Marshal(uris)
	if err != nil {
		return err
	}
	c.RedirectURIs = string(raw)
	return nil
}

func (c *OmnimuxOAuthClient) GetGrantTypes() ([]string, error) {
	if c == nil || c.GrantTypes == "" {
		return nil, nil
	}
	var grants []string
	if err := common.UnmarshalJsonStr(c.GrantTypes, &grants); err != nil {
		return nil, err
	}
	return grants, nil
}

func (c *OmnimuxOAuthClient) SetGrantTypes(grants []string) error {
	raw, err := common.Marshal(grants)
	if err != nil {
		return err
	}
	c.GrantTypes = string(raw)
	return nil
}

// OmnimuxOAuthGrant represents a user's authorization grant to an OAuth 2.1 client.
// Bound to users.auth_version so password changes or session invalidations revoke
// previously issued OAuth tokens immediately.
type OmnimuxOAuthGrant struct {
	Id               int64      `gorm:"primaryKey"`
	GrantID          string     `gorm:"type:varchar(64);not null;uniqueIndex"`
	UserId           int        `gorm:"not null;index"`
	ClientID         string     `gorm:"type:varchar(64);not null;index"`
	UserAuthVersion  int64      `gorm:"not null"`
	Resource         string     `gorm:"type:varchar(255);not null"`
	Scopes           string     `gorm:"type:varchar(2048);not null"`
	BoundAPITokenID  int        `gorm:"not null"`
	MaxSingleQuota   int64      `gorm:"not null"`
	MaxDailyQuota    int64      `gorm:"not null"`
	DailySpentQuota  int64      `gorm:"not null"`
	DailySpentDayUTC string     `gorm:"type:varchar(10);not null"`
	RevokedAt        *time.Time `gorm:"index"`
	LastUsedAt       *time.Time
	CreatedAt        time.Time `gorm:"not null"`
}

func (OmnimuxOAuthGrant) TableName() string {
	return "omnimux_oauth_grants"
}

func (g *OmnimuxOAuthGrant) GetScopes() ([]string, error) {
	if g == nil || g.Scopes == "" {
		return nil, nil
	}
	var scopes []string
	if err := common.UnmarshalJsonStr(g.Scopes, &scopes); err != nil {
		return nil, err
	}
	return scopes, nil
}

func (g *OmnimuxOAuthGrant) SetScopes(scopes []string) error {
	raw, err := common.Marshal(scopes)
	if err != nil {
		return err
	}
	g.Scopes = string(raw)
	return nil
}

// OmnimuxOAuthRefreshToken stores hashed rotating refresh tokens bound to a Grant.
type OmnimuxOAuthRefreshToken struct {
	Id        int64  `gorm:"primaryKey"`
	TokenHash string `gorm:"type:varchar(64);not null;uniqueIndex"`
	GrantID   string `gorm:"type:varchar(64);not null;index"`
	FamilyID  string `gorm:"type:varchar(64);not null;index"`
	RotatedAt *time.Time
	RevokedAt *time.Time `gorm:"index"`
	ExpiresAt time.Time  `gorm:"not null;index"`
	CreatedAt time.Time  `gorm:"not null"`
}

func (OmnimuxOAuthRefreshToken) TableName() string {
	return "omnimux_oauth_refresh_tokens"
}

func EnsureOmnimuxOAuthSigningKey(candidate *OmnimuxOAuthSigningKey) (*OmnimuxOAuthSigningKey, error) {
	var existing OmnimuxOAuthSigningKey
	err := DB.Where("slot = ?", OAuthSigningKeySlotActive).First(&existing).Error
	if err == nil {
		return &existing, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	if candidate == nil {
		return nil, gorm.ErrRecordNotFound
	}
	if err := DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "slot"}},
		DoNothing: true,
	}).Create(candidate).Error; err != nil {
		return nil, err
	}
	if err := DB.Where("slot = ?", OAuthSigningKeySlotActive).First(&existing).Error; err != nil {
		return nil, err
	}
	return &existing, nil
}

func ListActiveOmnimuxOAuthSigningKeys(now time.Time) ([]OmnimuxOAuthSigningKey, error) {
	now = now.UTC()
	var keys []OmnimuxOAuthSigningKey
	err := DB.Where("status IN ? AND (expires_at IS NULL OR expires_at > ?)", []string{OAuthSigningKeyStatusLive, "retiring"}, now).
		Order("id DESC").
		Find(&keys).Error
	return keys, err
}

func CreateOmnimuxOAuthClient(client *OmnimuxOAuthClient) error {
	if client == nil {
		return ErrOAuthClientNotFound
	}
	if client.CreatedAt.IsZero() {
		client.CreatedAt = time.Now().UTC()
	} else {
		client.CreatedAt = client.CreatedAt.UTC()
	}
	return DB.Create(client).Error
}

func GetOmnimuxOAuthClientByID(clientID string) (*OmnimuxOAuthClient, error) {
	return GetOmnimuxOAuthClientByIDWithTx(DB, clientID)
}

func GetOmnimuxOAuthClientByIDWithTx(tx *gorm.DB, clientID string) (*OmnimuxOAuthClient, error) {
	clientID = strings.TrimSpace(clientID)
	if tx == nil || clientID == "" {
		return nil, ErrOAuthClientNotFound
	}
	var client OmnimuxOAuthClient
	err := tx.Where("client_id = ?", clientID).First(&client).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrOAuthClientNotFound
	}
	if err != nil {
		return nil, err
	}
	return &client, nil
}

func TouchOmnimuxOAuthClientAuthorizedWithTx(tx *gorm.DB, clientID string, now time.Time) error {
	now = now.UTC()
	return tx.Model(&OmnimuxOAuthClient{}).
		Where("client_id = ?", clientID).
		Update("last_authorized_at", now).Error
}

func DeleteOrphanDynamicOAuthClients(before time.Time) error {
	before = before.UTC()
	return DB.Where("is_dynamic = ? AND last_authorized_at IS NULL AND created_at < ?", true, before).
		Delete(&OmnimuxOAuthClient{}).Error
}

func CreateOmnimuxOAuthGrantWithTx(tx *gorm.DB, grant *OmnimuxOAuthGrant) error {
	if tx == nil || grant == nil || grant.GrantID == "" || grant.UserId <= 0 {
		return ErrOAuthGrantNotFound
	}
	if grant.MaxSingleQuota < 0 || grant.MaxDailyQuota < 0 || grant.MaxSingleQuota > common.MaxWalletQuota || grant.MaxDailyQuota > common.MaxWalletQuota {
		return ErrOAuthGrantInvalidQuota
	}
	if grant.MaxSingleQuota > grant.MaxDailyQuota {
		return ErrOAuthGrantInvalidQuota
	}
	if grant.CreatedAt.IsZero() {
		grant.CreatedAt = time.Now().UTC()
	} else {
		grant.CreatedAt = grant.CreatedAt.UTC()
	}
	if grant.DailySpentDayUTC == "" {
		grant.DailySpentDayUTC = grant.CreatedAt.UTC().Format("2006-01-02")
	}
	return tx.Create(grant).Error
}

func GetOmnimuxOAuthGrantByID(grantID string) (*OmnimuxOAuthGrant, error) {
	grantID = strings.TrimSpace(grantID)
	if grantID == "" {
		return nil, ErrOAuthGrantNotFound
	}
	var grant OmnimuxOAuthGrant
	err := DB.Where("grant_id = ?", grantID).First(&grant).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrOAuthGrantNotFound
	}
	if err != nil {
		return nil, err
	}
	return &grant, nil
}

func ListOmnimuxOAuthGrantsByUser(userID int) ([]OmnimuxOAuthGrant, error) {
	grants := make([]OmnimuxOAuthGrant, 0)
	err := DB.Where("user_id = ? AND revoked_at IS NULL", userID).
		Order("id DESC").
		Find(&grants).Error
	return grants, err
}

func UpdateOmnimuxOAuthGrant(userID int, grantID string, maxSingleQuota, maxDailyQuota int64, boundAPITokenID int) (*OmnimuxOAuthGrant, error) {
	if maxSingleQuota < 0 || maxDailyQuota < 0 || maxSingleQuota > common.MaxWalletQuota || maxDailyQuota > common.MaxWalletQuota {
		return nil, ErrOAuthGrantInvalidQuota
	}
	if maxSingleQuota > maxDailyQuota {
		return nil, ErrOAuthGrantInvalidQuota
	}
	var updated OmnimuxOAuthGrant
	err := DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&OmnimuxOAuthGrant{}).Where("grant_id = ? AND user_id = ?", grantID, userID).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
				return err
			}
		}
		if err := lockForUpdate(tx).Where("grant_id = ? AND user_id = ?", grantID, userID).First(&updated).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOAuthGrantNotFound
			}
			return err
		}
		if updated.RevokedAt != nil {
			return ErrOAuthGrantRevoked
		}
		if err := tx.Model(&OmnimuxOAuthGrant{}).
			Where("id = ?", updated.Id).
			Updates(map[string]any{
				"max_single_quota":   maxSingleQuota,
				"max_daily_quota":    maxDailyQuota,
				"bound_api_token_id": boundAPITokenID,
			}).Error; err != nil {
			return err
		}
		updated.MaxSingleQuota = maxSingleQuota
		updated.MaxDailyQuota = maxDailyQuota
		updated.BoundAPITokenID = boundAPITokenID
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func RevokeOmnimuxOAuthGrant(userID int, grantID string, now time.Time) error {
	now = now.UTC()
	return DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&OmnimuxOAuthGrant{}).Where("grant_id = ? AND user_id = ?", grantID, userID).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
				return err
			}
		}
		var grant OmnimuxOAuthGrant
		if err := lockForUpdate(tx).Where("grant_id = ? AND user_id = ?", grantID, userID).First(&grant).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOAuthGrantNotFound
			}
			return err
		}
		return revokeOmnimuxOAuthGrantWithTx(tx, grant.GrantID, now)
	})
}

func revokeOmnimuxOAuthGrantWithTx(tx *gorm.DB, grantID string, now time.Time) error {
	now = now.UTC()
	if err := tx.Model(&OmnimuxOAuthGrant{}).
		Where("grant_id = ? AND revoked_at IS NULL", grantID).
		Update("revoked_at", now).Error; err != nil {
		return err
	}
	return tx.Model(&OmnimuxOAuthRefreshToken{}).
		Where("grant_id = ? AND revoked_at IS NULL", grantID).
		Update("revoked_at", now).Error
}

func TouchOmnimuxOAuthGrantUsed(grantID string, now time.Time) error {
	now = now.UTC()
	cutoff := now.Add(-60 * time.Second)
	return DB.Model(&OmnimuxOAuthGrant{}).
		Where("grant_id = ? AND revoked_at IS NULL AND (last_used_at IS NULL OR last_used_at < ?)", grantID, cutoff).
		Update("last_used_at", now).Error
}

// ReserveOmnimuxOAuthGrantSpend atomically enforces single-request and daily spend caps.
// Callers must pass quota > 0. Daily counters reset at 00:00 UTC.
func ReserveOmnimuxOAuthGrantSpend(grantID string, quota int64, now time.Time) (string, error) {
	if quota <= 0 {
		return "", ErrOAuthGrantInvalidQuota
	}
	now = now.UTC()
	today := now.Format("2006-01-02")
	err := DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&OmnimuxOAuthGrant{}).Where("grant_id = ?", grantID).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
				return err
			}
		}
		var grant OmnimuxOAuthGrant
		if err := lockForUpdate(tx).Where("grant_id = ?", grantID).First(&grant).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOAuthGrantNotFound
			}
			return err
		}
		if grant.RevokedAt != nil {
			return ErrOAuthGrantRevoked
		}
		if grant.MaxSingleQuota == 0 || grant.MaxDailyQuota == 0 || quota > grant.MaxSingleQuota {
			return ErrOAuthGrantSingleQuotaExceeded
		}
		spent := grant.DailySpentQuota
		if grant.DailySpentDayUTC != today {
			spent = 0
		}
		if quota > grant.MaxDailyQuota-spent {
			return ErrOAuthGrantDailyQuotaExceeded
		}
		return tx.Model(&OmnimuxOAuthGrant{}).
			Where("id = ?", grant.Id).
			Updates(map[string]any{
				"daily_spent_quota":   spent + quota,
				"daily_spent_day_utc": today,
				"last_used_at":        now,
			}).Error
	})
	if err != nil {
		return "", err
	}
	return today, nil
}

// RefundOmnimuxOAuthGrantSpend releases previously reserved quota if the UTC day still matches.
func RefundOmnimuxOAuthGrantSpend(grantID string, quota int64, spentDayUTC string, now time.Time) error {
	if quota <= 0 {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&OmnimuxOAuthGrant{}).Where("grant_id = ?", grantID).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
				return err
			}
		}
		var grant OmnimuxOAuthGrant
		if err := lockForUpdate(tx).Where("grant_id = ?", grantID).First(&grant).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOAuthGrantNotFound
			}
			return err
		}
		if grant.DailySpentDayUTC != spentDayUTC {
			return nil
		}
		newSpent := max(int64(0), grant.DailySpentQuota-quota)
		return tx.Model(&OmnimuxOAuthGrant{}).
			Where("id = ?", grant.Id).
			Update("daily_spent_quota", newSpent).Error
	})
}

func CreateOmnimuxOAuthRefreshTokenWithTx(tx *gorm.DB, token *OmnimuxOAuthRefreshToken) error {
	if tx == nil || token == nil || token.TokenHash == "" || token.GrantID == "" {
		return ErrOAuthRefreshInvalid
	}
	if token.CreatedAt.IsZero() {
		token.CreatedAt = time.Now().UTC()
	} else {
		token.CreatedAt = token.CreatedAt.UTC()
	}
	token.ExpiresAt = token.ExpiresAt.UTC()
	return tx.Create(token).Error
}

// RotateOmnimuxOAuthRefreshToken atomically rotates a single-use refresh token.
// On replay of an already rotated or revoked token, it commits revocation of the
// entire parent grant and token family before returning ErrOAuthRefreshReplay.
// When non-nil, validate runs inside the locked transaction before rotation commits.
func RotateOmnimuxOAuthRefreshToken(oldHash, newHash string, newExpiresAt, now time.Time, validate func(tx *gorm.DB, grant *OmnimuxOAuthGrant) error) (*OmnimuxOAuthGrant, error) {
	if oldHash == "" || newHash == "" {
		return nil, ErrOAuthRefreshInvalid
	}
	now = now.UTC()
	newExpiresAt = newExpiresAt.UTC()
	var grant OmnimuxOAuthGrant
	replayDetected := false
	err := DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&OmnimuxOAuthRefreshToken{}).Where("token_hash = ?", oldHash).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
				return err
			}
		}
		var token OmnimuxOAuthRefreshToken
		if err := lockForUpdate(tx).Where("token_hash = ?", oldHash).First(&token).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOAuthRefreshInvalid
			}
			return err
		}
		if err := lockForUpdate(tx).Where("grant_id = ?", token.GrantID).First(&grant).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrOAuthGrantNotFound
			}
			return err
		}
		if token.RotatedAt != nil || token.RevokedAt != nil {
			replayDetected = true
			return revokeOmnimuxOAuthGrantWithTx(tx, token.GrantID, now)
		}
		if !token.ExpiresAt.After(now) {
			return ErrOAuthRefreshExpired
		}
		if grant.RevokedAt != nil {
			return ErrOAuthGrantRevoked
		}
		if validate != nil {
			if err := validate(tx, &grant); err != nil {
				return err
			}
		}
		res := tx.Model(&OmnimuxOAuthRefreshToken{}).
			Where("id = ? AND rotated_at IS NULL AND revoked_at IS NULL", token.Id).
			Update("rotated_at", now)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			replayDetected = true
			return revokeOmnimuxOAuthGrantWithTx(tx, token.GrantID, now)
		}
		next := &OmnimuxOAuthRefreshToken{
			TokenHash: newHash,
			GrantID:   token.GrantID,
			FamilyID:  token.FamilyID,
			ExpiresAt: newExpiresAt,
			CreatedAt: now,
		}
		if err := tx.Create(next).Error; err != nil {
			return err
		}
		return tx.Model(&OmnimuxOAuthGrant{}).
			Where("id = ?", grant.Id).
			Update("last_used_at", now).Error
	})
	if err != nil {
		return nil, err
	}
	if replayDetected {
		return &grant, ErrOAuthRefreshReplay
	}
	return &grant, nil
}

func RevokeOmnimuxOAuthByRefreshHash(tokenHash, expectedClientID string, now time.Time) error {
	if tokenHash == "" {
		return nil
	}
	now = now.UTC()
	return DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&OmnimuxOAuthRefreshToken{}).Where("token_hash = ?", tokenHash).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
				return err
			}
		}
		var token OmnimuxOAuthRefreshToken
		if err := lockForUpdate(tx).Where("token_hash = ?", tokenHash).First(&token).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		var grant OmnimuxOAuthGrant
		if err := lockForUpdate(tx).Where("grant_id = ?", token.GrantID).First(&grant).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if expectedClientID != "" {
			if grant.ClientID != expectedClientID {
				return nil
			}
		} else {
			client, err := GetOmnimuxOAuthClientByIDWithTx(tx, grant.ClientID)
			if err != nil || client.TokenEndpointAuthMethod != "none" {
				return nil
			}
		}
		return revokeOmnimuxOAuthGrantWithTx(tx, token.GrantID, now)
	})
}

func DeleteExpiredOmnimuxOAuthRefreshTokens(before time.Time) error {
	before = before.UTC()
	return DB.Where("expires_at < ? OR (revoked_at IS NOT NULL AND revoked_at < ?)", before, before).
		Delete(&OmnimuxOAuthRefreshToken{}).Error
}
