package service

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/golang-jwt/jwt/v5"
)

var (
	ErrGoogleAuthDisabled = errors.New("google sign-in is disabled")
	ErrGoogleTokenInvalid = errors.New("invalid google id token")
)

type GoogleIdentity struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	ExpiresAt     time.Time
}

type googleClaims struct {
	Email           string `json:"email"`
	EmailVerified   any    `json:"email_verified"`
	Name            string `json:"name"`
	Nonce           string `json:"nonce"`
	AuthorizedParty string `json:"azp"`
	jwt.RegisteredClaims
}

var defaultGoogleJWKSCache appleJWKSCache

// ResetGoogleJWKSCache clears cached Google public keys (used in tests).
func ResetGoogleJWKSCache() {
	defaultGoogleJWKSCache.mu.Lock()
	defaultGoogleJWKSCache.jwksURL = ""
	defaultGoogleJWKSCache.keys = nil
	defaultGoogleJWKSCache.fetchedAt = time.Time{}
	defaultGoogleJWKSCache.lastAttempt = time.Time{}
	defaultGoogleJWKSCache.mu.Unlock()
}

func isValidGoogleIssuer(iss string) bool {
	return iss == "https://accounts.google.com" || iss == "accounts.google.com"
}

// VerifyGoogleIDToken verifies a Google Sign-In ID JWT against Google's JWKS.
// It enforces RS256, Google issuer, allowed audiences, expiry/iat leeway,
// non-empty sub, and optional SHA-256 nonce matching.
func VerifyGoogleIDToken(ctx context.Context, idToken, rawNonce string) (*GoogleIdentity, error) {
	cfg := system_setting.MobileAuthConfigSnapshot()
	if !cfg.GoogleAuthEnabled || len(cfg.GoogleAllowedAudiences) == 0 {
		return nil, ErrGoogleAuthDisabled
	}
	idToken = strings.TrimSpace(idToken)
	if idToken == "" {
		return nil, ErrGoogleTokenInvalid
	}

	claims := &googleClaims{}
	parsed, err := jwt.ParseWithClaims(
		idToken,
		claims,
		func(token *jwt.Token) (any, error) {
			kid, _ := token.Header["kid"].(string)
			if strings.TrimSpace(kid) == "" {
				return nil, ErrGoogleTokenInvalid
			}
			key, keyErr := defaultGoogleJWKSCache.getKey(ctx, cfg.GoogleJWKSURL, kid)
			if keyErr != nil {
				return nil, ErrGoogleTokenInvalid
			}
			return key, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}),
		jwt.WithLeeway(60*time.Second),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
	)
	if err != nil || !parsed.Valid {
		return nil, ErrGoogleTokenInvalid
	}
	if !isValidGoogleIssuer(strings.TrimSpace(claims.Issuer)) {
		return nil, ErrGoogleTokenInvalid
	}
	if strings.TrimSpace(claims.Subject) == "" {
		return nil, ErrGoogleTokenInvalid
	}
	audienceMatched := false
	for _, aud := range claims.Audience {
		if slices.Contains(cfg.GoogleAllowedAudiences, aud) {
			audienceMatched = true
			break
		}
	}
	if !audienceMatched {
		return nil, ErrGoogleTokenInvalid
	}
	if len(claims.Audience) > 1 {
		azp := strings.TrimSpace(claims.AuthorizedParty)
		if azp == "" || !slices.Contains(cfg.GoogleAllowedAudiences, azp) {
			return nil, ErrGoogleTokenInvalid
		}
	}
	// Match Apple Sign-In behavior: verify nonce when supplied by either side.
	tokenNonce := strings.TrimSpace(claims.Nonce)
	if tokenNonce != "" || rawNonce != "" {
		if tokenNonce == "" || rawNonce == "" {
			return nil, ErrGoogleTokenInvalid
		}
		sum := sha256.Sum256([]byte(rawNonce))
		expectedNonce := hex.EncodeToString(sum[:])
		if subtle.ConstantTimeCompare([]byte(strings.ToLower(tokenNonce)), []byte(expectedNonce)) != 1 {
			return nil, ErrGoogleTokenInvalid
		}
	}
	verified := false
	switch v := claims.EmailVerified.(type) {
	case bool:
		verified = v
	case string:
		verified = strings.EqualFold(v, "true")
	}
	email := ""
	if verified {
		email = strings.TrimSpace(claims.Email)
	}
	var expiresAt time.Time
	if claims.ExpiresAt != nil {
		expiresAt = claims.ExpiresAt.Time
	}
	return &GoogleIdentity{
		Subject:       strings.TrimSpace(claims.Subject),
		Email:         email,
		EmailVerified: verified,
		Name:          strings.TrimSpace(claims.Name),
		ExpiresAt:     expiresAt,
	}, nil
}
