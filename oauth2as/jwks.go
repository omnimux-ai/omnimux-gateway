package oauth2as

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

const (
	AccessTokenTTLSeconds  = 900 // 15 minutes
	RefreshTokenTTLSeconds = 30 * 24 * 60 * 60
)

var (
	ErrAccessTokenInvalid = errors.New("oauth access token is invalid")
	ErrAccessTokenExpired = errors.New("oauth access token has expired")
)

type jwkPublic struct {
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	Kid string `json:"kid"`
	X   string `json:"x"`
}

type AccessTokenClaims struct {
	GrantID     string   `json:"grant_id"`
	AuthVersion int64    `json:"auth_ver"`
	Scopes      []string `json:"scopes"`
	jwt.RegisteredClaims
}

type VerifiedGrant struct {
	Grant  *model.OmnimuxOAuthGrant
	User   *model.UserBase
	Scopes []string
	Claims *AccessTokenClaims
}

type cachedSigningKey struct {
	kid     string
	pub     ed25519.PublicKey
	priv    ed25519.PrivateKey
	jwk     jwkPublic
	isLive  bool
	expires *time.Time
}

var jwksCache struct {
	mu     sync.RWMutex
	active *cachedSigningKey
	byKid  map[string]*cachedSigningKey
}

func resetJWKSCacheForTest() {
	jwksCache.mu.Lock()
	defer jwksCache.mu.Unlock()
	jwksCache.active = nil
	jwksCache.byKid = nil
}

func signingKeyWrapAESKey() []byte {
	digest := sha256.Sum256([]byte("omnimux-oauth-jwks-wrap-v1:" + common.CryptoSecret))
	return digest[:]
}

func encryptEd25519Seed(seed []byte) (string, error) {
	block, err := aes.NewCipher(signingKeyWrapAESKey())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, seed, []byte("omnimux-oauth-ed25519-v1"))
	return "v1." + base64.StdEncoding.EncodeToString(nonce) + "." + base64.StdEncoding.EncodeToString(sealed), nil
}

func decryptEd25519Seed(encoded string) ([]byte, error) {
	rest, ok := strings.CutPrefix(encoded, "v1.")
	if !ok {
		return nil, errors.New("unsupported signing key envelope")
	}
	nonceB64, cipherB64, ok := strings.Cut(rest, ".")
	if !ok {
		return nil, errors.New("malformed signing key envelope")
	}
	nonce, err := base64.StdEncoding.DecodeString(nonceB64)
	if err != nil {
		return nil, err
	}
	sealed, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(signingKeyWrapAESKey())
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, errors.New("invalid signing key nonce size")
	}
	seed, err := gcm.Open(nil, nonce, sealed, []byte("omnimux-oauth-ed25519-v1"))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("failed to decrypt signing key seed")
	}
	return seed, nil
}

func loadSigningKeysFromDB() error {
	now := time.Now().UTC()
	rows, err := model.ListActiveOmnimuxOAuthSigningKeys(now)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		pub, priv, genErr := ed25519.GenerateKey(rand.Reader)
		if genErr != nil {
			return fmt.Errorf("generate oauth signing key: %w", genErr)
		}
		kidDigest := sha256.Sum256(pub)
		kid := "omk_" + base64.RawURLEncoding.EncodeToString(kidDigest[:12])
		jwk := jwkPublic{
			Kty: "OKP",
			Crv: "Ed25519",
			Alg: "EdDSA",
			Use: "sig",
			Kid: kid,
			X:   base64.RawURLEncoding.EncodeToString(pub),
		}
		jwkRaw, marshalErr := common.Marshal(jwk)
		if marshalErr != nil {
			return marshalErr
		}
		encSeed, encErr := encryptEd25519Seed(priv.Seed())
		if encErr != nil {
			return encErr
		}
		candidate := &model.OmnimuxOAuthSigningKey{
			Slot:                model.OAuthSigningKeySlotActive,
			Kid:                 kid,
			Algorithm:           "EdDSA",
			PublicJWK:           string(jwkRaw),
			EncryptedPrivateKey: encSeed,
			Status:              model.OAuthSigningKeyStatusLive,
			CreatedAt:           now,
		}
		row, ensureErr := model.EnsureOmnimuxOAuthSigningKey(candidate)
		if ensureErr != nil {
			return ensureErr
		}
		rows = []model.OmnimuxOAuthSigningKey{*row}
	}

	nextMap := make(map[string]*cachedSigningKey, len(rows))
	var nextActive *cachedSigningKey
	for i := range rows {
		row := &rows[i]
		var jwk jwkPublic
		if err := common.UnmarshalJsonStr(row.PublicJWK, &jwk); err != nil {
			return fmt.Errorf("parse oauth public jwk %s: %w", row.Kid, err)
		}
		pubBytes, err := base64.RawURLEncoding.DecodeString(jwk.X)
		if err != nil || len(pubBytes) != ed25519.PublicKeySize {
			return fmt.Errorf("invalid oauth public key bytes for %s", row.Kid)
		}
		var priv ed25519.PrivateKey
		if row.Status == model.OAuthSigningKeyStatusLive {
			seed, decErr := decryptEd25519Seed(row.EncryptedPrivateKey)
			if decErr != nil {
				return fmt.Errorf("decrypt oauth private key %s: %w", row.Kid, decErr)
			}
			priv = ed25519.NewKeyFromSeed(seed)
		}
		entry := &cachedSigningKey{
			kid:     row.Kid,
			pub:     ed25519.PublicKey(pubBytes),
			priv:    priv,
			jwk:     jwk,
			isLive:  row.Status == model.OAuthSigningKeyStatusLive,
			expires: row.ExpiresAt,
		}
		nextMap[row.Kid] = entry
		if entry.isLive && nextActive == nil {
			nextActive = entry
		}
	}
	if nextActive == nil {
		return errors.New("no active oauth signing key available")
	}

	jwksCache.mu.Lock()
	jwksCache.active = nextActive
	jwksCache.byKid = nextMap
	jwksCache.mu.Unlock()
	return nil
}

// EnsureSigningKey guarantees that an active Ed25519 JWKS keypair is loaded into memory.
func EnsureSigningKey() error {
	jwksCache.mu.RLock()
	active := jwksCache.active
	jwksCache.mu.RUnlock()
	if active != nil {
		return nil
	}
	return loadSigningKeysFromDB()
}

func activeSigningKey() (*cachedSigningKey, error) {
	if err := EnsureSigningKey(); err != nil {
		return nil, err
	}
	jwksCache.mu.RLock()
	defer jwksCache.mu.RUnlock()
	if jwksCache.active == nil {
		return nil, errors.New("active oauth signing key unavailable")
	}
	return jwksCache.active, nil
}

func publicKeyForKid(kid string) (ed25519.PublicKey, bool) {
	jwksCache.mu.RLock()
	entry := jwksCache.byKid[kid]
	jwksCache.mu.RUnlock()
	if entry != nil && (entry.expires == nil || entry.expires.After(time.Now().UTC())) {
		return entry.pub, true
	}
	if err := loadSigningKeysFromDB(); err != nil {
		return nil, false
	}
	jwksCache.mu.RLock()
	entry = jwksCache.byKid[kid]
	jwksCache.mu.RUnlock()
	if entry == nil {
		return nil, false
	}
	return entry.pub, true
}

func HandleJWKS(c *gin.Context) {
	if err := EnsureSigningKey(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
		return
	}
	jwksCache.mu.RLock()
	keys := make([]jwkPublic, 0, len(jwksCache.byKid))
	now := time.Now().UTC()
	for _, entry := range jwksCache.byKid {
		if entry.expires != nil && !entry.expires.After(now) {
			continue
		}
		keys = append(keys, entry.jwk)
	}
	jwksCache.mu.RUnlock()
	c.Header("Cache-Control", "public, max-age=300")
	c.JSON(http.StatusOK, gin.H{"keys": keys})
}

func IssueAccessToken(grant *model.OmnimuxOAuthGrant, issuer string, now time.Time) (string, int, error) {
	if grant == nil || grant.UserId <= 0 || grant.GrantID == "" {
		return "", 0, errors.New("invalid grant for access token")
	}
	key, err := activeSigningKey()
	if err != nil {
		return "", 0, err
	}
	scopes, err := grant.GetScopes()
	if err != nil {
		return "", 0, err
	}
	jtiBytes := make([]byte, 16)
	if _, err := rand.Read(jtiBytes); err != nil {
		return "", 0, err
	}
	exp := now.Add(time.Duration(AccessTokenTTLSeconds) * time.Second)
	claims := AccessTokenClaims{
		GrantID:     grant.GrantID,
		AuthVersion: grant.UserAuthVersion,
		Scopes:      scopes,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    issuer,
			Subject:   strconv.Itoa(grant.UserId),
			Audience:  jwt.ClaimStrings{grant.Resource},
			ExpiresAt: jwt.NewNumericDate(exp),
			IssuedAt:  jwt.NewNumericDate(now),
			ID:        hex.EncodeToString(jtiBytes),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims)
	tok.Header["kid"] = key.kid
	signed, err := tok.SignedString(key.priv)
	if err != nil {
		return "", 0, err
	}
	return signed, AccessTokenTTLSeconds, nil
}

// VerifyAccessToken validates the JWT signature, issuer, audience, expiry,
// backing grant revocation status, user enabled state, and users.auth_version.
func VerifyAccessToken(raw, expectedIssuer, expectedResource string) (*VerifiedGrant, error) {
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(expectedIssuer) == "" || strings.TrimSpace(expectedResource) == "" {
		return nil, ErrAccessTokenInvalid
	}
	claims := &AccessTokenClaims{}
	parsed, err := jwt.ParseWithClaims(
		raw,
		claims,
		func(token *jwt.Token) (any, error) {
			if token.Method != jwt.SigningMethodEdDSA {
				return nil, ErrAccessTokenInvalid
			}
			kid, _ := token.Header["kid"].(string)
			if kid == "" {
				return nil, ErrAccessTokenInvalid
			}
			pub, ok := publicKeyForKid(kid)
			if !ok {
				return nil, ErrAccessTokenInvalid
			}
			return pub, nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(expectedIssuer),
		jwt.WithAudience(expectedResource),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return nil, ErrAccessTokenExpired
		}
		return nil, ErrAccessTokenInvalid
	}
	if !parsed.Valid || claims.GrantID == "" || claims.Subject == "" {
		return nil, ErrAccessTokenInvalid
	}

	grant, err := model.GetOmnimuxOAuthGrantByID(claims.GrantID)
	if err != nil || grant.RevokedAt != nil {
		return nil, ErrAccessTokenInvalid
	}
	if subtle.ConstantTimeCompare([]byte(grant.Resource), []byte(expectedResource)) != 1 {
		return nil, ErrAccessTokenInvalid
	}
	if strconv.Itoa(grant.UserId) != claims.Subject {
		return nil, ErrAccessTokenInvalid
	}
	user, err := model.GetUserCache(grant.UserId)
	if err != nil || user == nil || user.Status != common.UserStatusEnabled {
		return nil, ErrAccessTokenInvalid
	}
	if user.AuthVersion <= 0 || user.AuthVersion != grant.UserAuthVersion || claims.AuthVersion != grant.UserAuthVersion {
		return nil, ErrAccessTokenInvalid
	}
	grantScopes, err := grant.GetScopes()
	if err != nil {
		return nil, ErrAccessTokenInvalid
	}
	// Intersect token claim scopes with current grant scopes in case scopes were narrowed.
	effective := make([]string, 0, len(claims.Scopes))
	for _, s := range claims.Scopes {
		if slices.Contains(grantScopes, s) {
			effective = append(effective, s)
		}
	}
	return &VerifiedGrant{
		Grant:  grant,
		User:   user,
		Scopes: effective,
		Claims: claims,
	}, nil
}
