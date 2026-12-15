package oauth2as

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

const (
	maxDCRBodyBytes      = 16 * 1024
	maxDCRRedirectURIs   = 10
	dcrWindowDuration    = time.Hour
	dcrIPWindowLimit     = 30
	dcrIPHostWindowLimit = 20
	dcrMaxBuckets        = 4096
)

const dcrRedisFixedWindowScript = `
local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
end
local ttl = redis.call('TTL', KEYS[1])
if ttl < 0 then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
end
if count > tonumber(ARGV[1]) then
  return 0
end
return 1
`

var (
	cgnatPrefix       = netip.MustParsePrefix("100.64.0.0/10")
	ipv4ThisNetPrefix = netip.MustParsePrefix("0.0.0.0/8")
)

type dcrWindowBucket struct {
	count   int
	resetAt time.Time
}

var dcrRateLimiter = struct {
	mu      sync.Mutex
	buckets map[string]dcrWindowBucket
}{
	buckets: make(map[string]dcrWindowBucket),
}

func resetDCRRateLimiterForTest() {
	dcrRateLimiter.mu.Lock()
	defer dcrRateLimiter.mu.Unlock()
	dcrRateLimiter.buckets = make(map[string]dcrWindowBucket)
}

func pruneAndBoundDCRBucketsLocked(now time.Time) {
	if len(dcrRateLimiter.buckets) < dcrMaxBuckets {
		return
	}
	for k, b := range dcrRateLimiter.buckets {
		if !b.resetAt.After(now) {
			delete(dcrRateLimiter.buckets, k)
		}
	}
	for len(dcrRateLimiter.buckets) >= dcrMaxBuckets {
		var oldestKey string
		var oldestReset time.Time
		for k, b := range dcrRateLimiter.buckets {
			if oldestKey == "" || b.resetAt.Before(oldestReset) {
				oldestKey = k
				oldestReset = b.resetAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(dcrRateLimiter.buckets, oldestKey)
	}
}

func canTakeDCRBucketLocked(key string, limit int, now time.Time) bool {
	bucket, ok := dcrRateLimiter.buckets[key]
	if !ok || !bucket.resetAt.After(now) {
		return true
	}
	return bucket.count < limit
}

func takeDCRBucketLocked(key string, now time.Time) {
	bucket, ok := dcrRateLimiter.buckets[key]
	if !ok || !bucket.resetAt.After(now) {
		pruneAndBoundDCRBucketsLocked(now)
		dcrRateLimiter.buckets[key] = dcrWindowBucket{count: 1, resetAt: now.Add(dcrWindowDuration)}
		return
	}
	bucket.count++
	dcrRateLimiter.buckets[key] = bucket
}

func takeDCRRedisKey(ctx context.Context, key string, limit int) (bool, error) {
	ttlSeconds := strconv.FormatInt(int64(dcrWindowDuration.Seconds()), 10)
	res, err := common.RDB.Eval(ctx, dcrRedisFixedWindowScript, []string{key}, limit, ttlSeconds).Int64()
	if err != nil {
		return false, err
	}
	return res == 1, nil
}

func allowDCRRegistration(ctx context.Context, ipHash, hostKey string, now time.Time) bool {
	ipKey := "ip:" + ipHash
	ipHostKey := "iphost:" + ipHash + ":" + hostKey
	if common.RedisEnabled && common.RDB != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		okIP, err := takeDCRRedisKey(ctx, "rateLimit:v2:oauth_dcr:"+ipKey, dcrIPWindowLimit)
		if err == nil {
			if !okIP {
				return false
			}
			okHost, hostErr := takeDCRRedisKey(ctx, "rateLimit:v2:oauth_dcr:"+ipHostKey, dcrIPHostWindowLimit)
			if hostErr == nil {
				return okHost
			}
			err = hostErr
		}
		logger.LogWarn(ctx, common.LogText("oauth dcr redis rate limiter fallback to memory: %s", err.Error()))
	}

	dcrRateLimiter.mu.Lock()
	defer dcrRateLimiter.mu.Unlock()
	if !canTakeDCRBucketLocked(ipKey, dcrIPWindowLimit, now) ||
		!canTakeDCRBucketLocked(ipHostKey, dcrIPHostWindowLimit, now) {
		return false
	}
	takeDCRBucketLocked(ipKey, now)
	takeDCRBucketLocked(ipHostKey, now)
	return true
}

type dcrRequest struct {
	ClientName              string   `json:"client_name"`
	RedirectURIs            []string `json:"redirect_uris"`
	GrantTypes              []string `json:"grant_types"`
	ResponseTypes           []string `json:"response_types"`
	TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	JWKSURI                 string   `json:"jwks_uri"`
	SectorIdentifierURI     string   `json:"sector_identifier_uri"`
	LogoURI                 string   `json:"logo_uri"`
}

func isLoopbackHostname(host string) bool {
	lower := strings.ToLower(strings.TrimSuffix(host, "."))
	if lower == "localhost" {
		return true
	}
	addr, err := netip.ParseAddr(lower)
	if err != nil {
		return false
	}
	return addr.Unmap().IsLoopback()
}

func isValidPublicTLD(tld string) bool {
	if len(tld) < 2 {
		return false
	}
	if strings.HasPrefix(tld, "xn--") {
		if len(tld) <= 4 {
			return false
		}
		for i := 4; i < len(tld); i++ {
			ch := tld[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '-') {
				return false
			}
		}
		return true
	}
	for i := range len(tld) {
		ch := tld[i]
		if ch < 'a' || ch > 'z' {
			return false
		}
	}
	return true
}

func isDisallowedPrivateHost(host string) bool {
	lower := strings.ToLower(strings.TrimSuffix(host, "."))
	if lower == "" || lower == "localhost" || strings.HasSuffix(lower, ".localhost") ||
		strings.HasSuffix(lower, ".local") || strings.HasSuffix(lower, ".internal") ||
		strings.HasSuffix(lower, ".arpa") || strings.Contains(lower, "*") {
		return true
	}
	addr, err := netip.ParseAddr(lower)
	if err == nil {
		addr = addr.Unmap()
		if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
			addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
			return true
		}
		if addr.Is4() && (cgnatPrefix.Contains(addr) || ipv4ThisNetPrefix.Contains(addr)) {
			return true
		}
		return false
	}
	if !strings.Contains(lower, ".") || strings.HasPrefix(lower, ".") || strings.Contains(lower, "..") {
		return true
	}
	idx := strings.LastIndex(lower, ".")
	if idx <= 0 || idx+1 >= len(lower) {
		return true
	}
	return !isValidPublicTLD(lower[idx+1:])
}

// ValidateRedirectURI enforces strict OAuth 2.1 redirect URI hygiene:
// - non-empty, <= 2048 chars, no fragment, no userinfo, no wildcards;
// - http:// allowed ONLY for RFC 8252 loopback hosts (127.0.0.1, ::1, localhost);
// - https:// allowed ONLY for non-private, non-loopback public hosts.
func ValidateRedirectURI(raw string) error {
	if raw == "" || len(raw) > 2048 || strings.TrimSpace(raw) != raw {
		return errors.New("redirect_uri format is invalid")
	}
	if strings.ContainsAny(raw, "#*") {
		return errors.New("redirect_uri must not contain fragments or wildcards")
	}
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.User != nil {
		return errors.New("redirect_uri must be an absolute URI without userinfo")
	}
	host := parsed.Hostname()
	if host == "" {
		return errors.New("redirect_uri host is required")
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "http":
		if !isLoopbackHostname(host) {
			return errors.New("http redirect_uri is restricted to RFC 8252 loopback hosts")
		}
	case "https":
		if isDisallowedPrivateHost(host) {
			return errors.New("https redirect_uri must target a public non-loopback host")
		}
	default:
		return errors.New("redirect_uri scheme must be https or loopback http")
	}
	return nil
}

func hashTokenSHA256(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomOAuthIdentifier(prefix string, randomLen int) (string, error) {
	suffix, err := common.GenerateRandomCharsKey(randomLen)
	if err != nil {
		return "", err
	}
	return prefix + suffix, nil
}

func randomBytesHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func HandleRegister(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if c.Request == nil || c.Request.Body == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_client_metadata", "error_description": "request body is required"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, maxDCRBodyBytes+1))
	if err != nil || len(body) > maxDCRBodyBytes {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_client_metadata", "error_description": "request body is too large"})
		return
	}
	var req dcrRequest
	if err := common.Unmarshal(body, &req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_client_metadata", "error_description": "malformed JSON body"})
		return
	}
	if strings.TrimSpace(req.JWKSURI) != "" || strings.TrimSpace(req.SectorIdentifierURI) != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_client_metadata", "error_description": "remote jwks_uri and sector_identifier_uri are not supported"})
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > maxDCRRedirectURIs {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_redirect_uri", "error_description": "between 1 and 10 redirect_uris are required"})
		return
	}

	normalizedURIs := make([]string, 0, len(req.RedirectURIs))
	var firstHost string
	for _, rawURI := range req.RedirectURIs {
		if err := ValidateRedirectURI(rawURI); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_redirect_uri", "error_description": err.Error()})
			return
		}
		if !slices.Contains(normalizedURIs, rawURI) {
			normalizedURIs = append(normalizedURIs, rawURI)
		}
		if firstHost == "" {
			if u, parseErr := url.Parse(rawURI); parseErr == nil {
				firstHost = strings.ToLower(u.Hostname())
			}
		}
	}

	authMethod := strings.TrimSpace(req.TokenEndpointAuthMethod)
	if authMethod == "" {
		authMethod = "none"
	}
	switch authMethod {
	case "none", "client_secret_basic", "client_secret_post":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_client_metadata", "error_description": "unsupported token_endpoint_auth_method"})
		return
	}

	grantTypes := req.GrantTypes
	if len(grantTypes) == 0 {
		grantTypes = []string{"authorization_code", "refresh_token"}
	} else {
		for _, g := range grantTypes {
			if g != "authorization_code" && g != "refresh_token" {
				c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_client_metadata", "error_description": "unsupported grant_type"})
				return
			}
		}
		if !slices.Contains(grantTypes, "authorization_code") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_client_metadata", "error_description": "authorization_code grant_type is required"})
			return
		}
	}

	for _, rt := range req.ResponseTypes {
		if rt != "code" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_client_metadata", "error_description": "only response_type=code is supported"})
			return
		}
	}

	clientName := strings.TrimSpace(req.ClientName)
	if clientName == "" {
		clientName = "MCP Client"
	}
	if utf8.RuneCountInString(clientName) > 128 {
		clientName = string([]rune(clientName)[:128])
	}

	ipHash := hashTokenSHA256("dcr-ip:" + c.ClientIP())
	now := time.Now().UTC()
	if !allowDCRRegistration(c.Request.Context(), ipHash, firstHost, now) {
		c.Header("Retry-After", "3600")
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too_many_requests", "error_description": "client registration rate limit exceeded"})
		return
	}

	clientID, err := randomOAuthIdentifier("omc_", 24)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
		return
	}

	var plainSecret string
	var secretHash string
	if authMethod != "none" {
		plainSecret, err = randomOAuthIdentifier("omcs_", 43)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
			return
		}
		secretHash = hashTokenSHA256(plainSecret)
	}

	record := &model.OmnimuxOAuthClient{
		ClientID:                clientID,
		ClientSecretHash:        secretHash,
		ClientName:              clientName,
		TokenEndpointAuthMethod: authMethod,
		IsDynamic:               true,
		CreatedByIPHash:         ipHash,
		CreatedAt:               now,
	}
	if err := record.SetRedirectURIs(normalizedURIs); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
		return
	}
	if err := record.SetGrantTypes(grantTypes); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
		return
	}
	if err := model.CreateOmnimuxOAuthClient(record); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
		return
	}

	resp := gin.H{
		"client_id":                  record.ClientID,
		"client_id_issued_at":        now.Unix(),
		"client_name":                record.ClientName,
		"redirect_uris":              normalizedURIs,
		"grant_types":                grantTypes,
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": record.TokenEndpointAuthMethod,
	}
	if plainSecret != "" {
		resp["client_secret"] = plainSecret
		resp["client_secret_expires_at"] = 0
	}
	c.JSON(http.StatusCreated, resp)
}
