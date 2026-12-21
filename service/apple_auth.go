package service

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/golang-jwt/jwt/v5"
)

const (
	appleIssuer           = "https://appleid.apple.com"
	appleJWKSCacheTTL     = time.Hour
	appleJWKSRefreshPause = 30 * time.Second
)

var (
	ErrAppleAuthDisabled = errors.New("apple sign-in is disabled")
	ErrAppleTokenInvalid = errors.New("invalid apple identity token")
)

type AppleIdentity struct {
	Subject       string
	Email         string
	EmailVerified bool
	ExpiresAt     time.Time
}

type appleClaims struct {
	Email         string `json:"email"`
	EmailVerified any    `json:"email_verified"`
	Nonce         string `json:"nonce"`
	jwt.RegisteredClaims
}

type appleJWKSDocument struct {
	Keys []struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		Use string `json:"use"`
		Alg string `json:"alg"`
		N   string `json:"n"`
		E   string `json:"e"`
	} `json:"keys"`
}

type appleJWKSCache struct {
	mu          sync.RWMutex
	jwksURL     string
	keys        map[string]*rsa.PublicKey
	fetchedAt   time.Time
	lastAttempt time.Time
}

var defaultAppleJWKSCache appleJWKSCache

// ResetAppleJWKSCache clears cached Apple public keys (used in tests).
func ResetAppleJWKSCache() {
	defaultAppleJWKSCache.mu.Lock()
	defaultAppleJWKSCache.jwksURL = ""
	defaultAppleJWKSCache.keys = nil
	defaultAppleJWKSCache.fetchedAt = time.Time{}
	defaultAppleJWKSCache.lastAttempt = time.Time{}
	defaultAppleJWKSCache.mu.Unlock()
}

func (c *appleJWKSCache) getKey(ctx context.Context, jwksURL, kid string) (*rsa.PublicKey, error) {
	now := time.Now()
	c.mu.RLock()
	sameURL := c.jwksURL == jwksURL
	fresh := sameURL && now.Sub(c.fetchedAt) < appleJWKSCacheTTL && len(c.keys) > 0
	existing := (*rsa.PublicKey)(nil)
	if sameURL && c.keys != nil {
		existing = c.keys[kid]
	}
	c.mu.RUnlock()

	if fresh && existing != nil {
		return existing, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.jwksURL == jwksURL && c.keys != nil {
		if k := c.keys[kid]; k != nil && now.Sub(c.fetchedAt) < appleJWKSCacheTTL {
			return k, nil
		}
		if now.Sub(c.lastAttempt) < appleJWKSRefreshPause {
			if k := c.keys[kid]; k != nil {
				return k, nil
			}
			return nil, ErrAppleTokenInvalid
		}
	}

	c.lastAttempt = now
	keys, err := fetchAppleJWKS(ctx, jwksURL)
	if err != nil {
		// Retain stale keys on transient network errors to tolerate brief cross-region blips.
		if c.jwksURL == jwksURL && c.keys != nil {
			if k := c.keys[kid]; k != nil {
				return k, nil
			}
		}
		return nil, fmt.Errorf("%w: jwks fetch failed", ErrAppleTokenInvalid)
	}
	c.jwksURL = jwksURL
	c.keys = keys
	c.fetchedAt = now
	key := keys[kid]
	if key == nil {
		return nil, ErrAppleTokenInvalid
	}
	return key, nil
}

func fetchAppleJWKS(ctx context.Context, jwksURL string) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected jwks status %d", resp.StatusCode)
	}
	var doc appleJWKSDocument
	if err := common.DecodeJson(io.LimitReader(resp.Body, 1<<20), &doc); err != nil {
		return nil, err
	}
	keys := make(map[string]*rsa.PublicKey, len(doc.Keys))
	for _, jwk := range doc.Keys {
		if jwk.Kty != "RSA" || jwk.Kid == "" || jwk.N == "" || jwk.E == "" {
			continue
		}
		if jwk.Use != "" && jwk.Use != "sig" {
			continue
		}
		if jwk.Alg != "" && jwk.Alg != "RS256" {
			continue
		}
		nBytes, err := base64.RawURLEncoding.DecodeString(jwk.N)
		if err != nil {
			continue
		}
		eBytes, err := base64.RawURLEncoding.DecodeString(jwk.E)
		if err != nil || len(eBytes) == 0 || len(eBytes) > 4 {
			continue
		}
		var eInt int
		for _, b := range eBytes {
			eInt = eInt<<8 + int(b)
		}
		if eInt < 3 {
			continue
		}
		keys[jwk.Kid] = &rsa.PublicKey{
			N: new(big.Int).SetBytes(nBytes),
			E: eInt,
		}
	}
	if len(keys) == 0 {
		return nil, errors.New("empty apple jwks")
	}
	return keys, nil
}

// VerifyAppleIdentityToken verifies an Apple Sign In identity JWT against Apple's JWKS.
// It enforces RS256, issuer, allowed audiences, expiry/iat leeway, non-empty sub, and optional SHA-256 nonce.
func VerifyAppleIdentityToken(ctx context.Context, identityToken, rawNonce string) (*AppleIdentity, error) {
	cfg := system_setting.MobileAuthConfigSnapshot()
	if !cfg.AppleAuthEnabled || len(cfg.AppleAllowedAudiences) == 0 {
		return nil, ErrAppleAuthDisabled
	}
	identityToken = strings.TrimSpace(identityToken)
	if identityToken == "" {
		return nil, ErrAppleTokenInvalid
	}

	claims := &appleClaims{}
	parsed, err := jwt.ParseWithClaims(
		identityToken,
		claims,
		func(token *jwt.Token) (any, error) {
			kid, _ := token.Header["kid"].(string)
			if strings.TrimSpace(kid) == "" {
				return nil, ErrAppleTokenInvalid
			}
			return defaultAppleJWKSCache.getKey(ctx, cfg.AppleJWKSURL, kid)
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}),
		jwt.WithIssuer(appleIssuer),
		jwt.WithLeeway(60*time.Second),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
	)
	if err != nil || !parsed.Valid {
		return nil, ErrAppleTokenInvalid
	}
	if strings.TrimSpace(claims.Subject) == "" {
		return nil, ErrAppleTokenInvalid
	}
	audienceMatched := false
	for _, aud := range claims.Audience {
		if slices.Contains(cfg.AppleAllowedAudiences, aud) {
			audienceMatched = true
			break
		}
	}
	if !audienceMatched {
		return nil, ErrAppleTokenInvalid
	}
	tokenNonce := strings.TrimSpace(claims.Nonce)
	if tokenNonce != "" || rawNonce != "" {
		if tokenNonce == "" || rawNonce == "" {
			return nil, ErrAppleTokenInvalid
		}
		sum := sha256.Sum256([]byte(rawNonce))
		expectedNonce := hex.EncodeToString(sum[:])
		if subtle.ConstantTimeCompare([]byte(strings.ToLower(tokenNonce)), []byte(expectedNonce)) != 1 {
			return nil, ErrAppleTokenInvalid
		}
	}
	verified := false
	switch v := claims.EmailVerified.(type) {
	case bool:
		verified = v
	case string:
		verified = strings.EqualFold(v, "true")
	}
	var expiresAt time.Time
	if claims.ExpiresAt != nil {
		expiresAt = claims.ExpiresAt.Time
	}
	return &AppleIdentity{
		Subject:       strings.TrimSpace(claims.Subject),
		Email:         strings.TrimSpace(claims.Email),
		EmailVerified: verified,
		ExpiresAt:     expiresAt,
	}, nil
}
