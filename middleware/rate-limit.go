package middleware

import (
	"context"
	"crypto/sha256"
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
	"github.com/QuantumNous/new-api/logger"
	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

const redisRateLimitNamespace = "rateLimit:v2"

// Redis rate limiting intentionally uses a fixed window. The single Lua script
// makes increment, expiry, and the limit decision atomic, while retaining the
// simple fixed-window behavior: traffic at a window boundary can burst up to
// twice the configured limit. Do not replace this with a sliding-window ZSET
// unless that externally visible behavior is intentionally changed.
const redisFixedWindowScript = `
local count = redis.call('INCR', KEYS[1])
if count == 1 then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
end
local ttl = redis.call('TTL', KEYS[1])
if ttl < 0 then
  redis.call('EXPIRE', KEYS[1], ARGV[2])
  ttl = redis.call('TTL', KEYS[1])
end
if count > tonumber(ARGV[1]) then
  return {0, count, ttl}
end
return {1, count, ttl}
`

// statusClientClosedRequest is the nginx convention for a request the client
// abandoned before the server responded. It is never seen by the client and
// only keeps access logs from counting the abort as a server error.
const statusClientClosedRequest = 499

var inMemoryRateLimiter common.InMemoryRateLimiter

// requestCanceledByClient reports whether a Redis rate limit failure was caused
// by the client closing its request. A deadline or any other Redis failure is
// still a server error, so the limiter keeps failing closed for those.
func requestCanceledByClient(c *gin.Context, err error) bool {
	return errors.Is(err, context.Canceled) && errors.Is(c.Request.Context().Err(), context.Canceled)
}

var defNext = func(c *gin.Context) {
	c.Next()
}

func redisIPRateLimitKey(mark string, clientIP string) string {
	return fmt.Sprintf("%s:ip:%s:%s", redisRateLimitNamespace, mark, clientIP)
}

func redisUserRateLimitKey(mark string, userID int) string {
	return fmt.Sprintf("%s:user:%s:%d", redisRateLimitNamespace, mark, userID)
}

func redisReplyInteger(value any) (int64, error) {
	switch typed := value.(type) {
	case int64:
		return typed, nil
	case string:
		return strconv.ParseInt(typed, 10, 64)
	case []byte:
		return strconv.ParseInt(string(typed), 10, 64)
	default:
		return 0, fmt.Errorf("unexpected Redis integer reply type %T", value)
	}
}

func redisFixedWindowTake(ctx context.Context, key string, maxRequestNum int, duration int64) (bool, int64, int64, error) {
	if common.RDB == nil {
		return false, 0, 0, errors.New("Redis client is not initialized")
	}
	if key == "" {
		return false, 0, 0, errors.New("rate limit key is empty")
	}
	if maxRequestNum <= 0 {
		return false, 0, 0, errors.New("rate limit maximum must be positive")
	}
	if duration <= 0 {
		return false, 0, 0, errors.New("rate limit duration must be positive")
	}

	values, err := common.RDB.Eval(
		ctx,
		redisFixedWindowScript,
		[]string{key},
		maxRequestNum,
		duration,
	).Slice()
	if err != nil {
		return false, 0, 0, err
	}
	if len(values) != 3 {
		return false, 0, 0, fmt.Errorf("unexpected Redis rate limit reply length %d", len(values))
	}

	allowedValue, err := redisReplyInteger(values[0])
	if err != nil {
		return false, 0, 0, err
	}
	count, err := redisReplyInteger(values[1])
	if err != nil {
		return false, 0, 0, err
	}
	ttlSeconds, err := redisReplyInteger(values[2])
	if err != nil {
		return false, 0, 0, err
	}

	return allowedValue == 1, count, ttlSeconds, nil
}

func redisRateLimiter(c *gin.Context, maxRequestNum int, duration int64, mark string) {
	allowed, _, ttlSeconds, err := redisFixedWindowTake(
		c.Request.Context(),
		redisIPRateLimitKey(mark, c.ClientIP()),
		maxRequestNum,
		duration,
	)
	if err != nil {
		if requestCanceledByClient(c, err) {
			c.AbortWithStatus(statusClientClosedRequest)
			return
		}
		logger.LogError(c.Request.Context(), common.LogText("rate limit check failed (mark=%s): %v", mark, err))
		c.Status(http.StatusInternalServerError)
		c.Abort()
		return
	}
	if !allowed {
		writeRateLimited(c, ttlSeconds)
	}
}

func memoryRateLimiter(c *gin.Context, maxRequestNum int, duration int64, mark string) {
	key := mark + c.ClientIP()
	if !inMemoryRateLimiter.Request(key, maxRequestNum, duration) {
		writeRateLimited(c, duration)
		return
	}
}

// writeRateLimited rejects the request with 429 and a Retry-After hint so
// clients can back off instead of treating the rejection as a fatal error.
// The in-memory limiter cannot report the remaining window, so callers
// without a TTL pass the full window duration as a conservative upper bound.
func writeRateLimited(c *gin.Context, retryAfterSeconds int64) {
	if retryAfterSeconds > 0 {
		c.Header("Retry-After", strconv.FormatInt(retryAfterSeconds, 10))
	}
	c.Status(http.StatusTooManyRequests)
	c.Abort()
}

func rateLimitFactory(maxRequestNum int, duration int64, mark string) func(c *gin.Context) {
	if common.RedisEnabled {
		return func(c *gin.Context) {
			redisRateLimiter(c, maxRequestNum, duration, mark)
		}
	}
	// It's safe to call multi times.
	inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
	return func(c *gin.Context) {
		memoryRateLimiter(c, maxRequestNum, duration, mark)
	}
}

// GlobalWebRateLimit limits dashboard pages and other fallback paths per IP.
// Files that exist in the frontend build count against a separate static
// limiter instead, so lazy-loaded chunks and icons do not use up the page
// budget. The static limiter is disabled by default.
func GlobalWebRateLimit(frontendFS static.ServeFileSystem) func(c *gin.Context) {
	webLimit := defNext
	if common.GlobalWebRateLimitEnable {
		webLimit = rateLimitFactory(common.GlobalWebRateLimitNum, common.GlobalWebRateLimitDuration, "GW")
	}
	staticLimit := defNext
	if common.GlobalStaticRateLimitEnable {
		staticLimit = rateLimitFactory(common.GlobalStaticRateLimitNum, common.GlobalStaticRateLimitDuration, "GS")
	}
	return func(c *gin.Context) {
		if frontendFS != nil && frontendFS.Exists("/", c.Request.URL.Path) {
			staticLimit(c)
			return
		}
		webLimit(c)
	}
}

func GlobalAPIRateLimit() func(c *gin.Context) {
	if common.GlobalApiRateLimitEnable {
		return rateLimitFactory(common.GlobalApiRateLimitNum, common.GlobalApiRateLimitDuration, "GA")
	}
	return defNext
}

func CriticalRateLimit() func(c *gin.Context) {
	if common.CriticalRateLimitEnable {
		return rateLimitFactory(common.CriticalRateLimitNum, common.CriticalRateLimitDuration, "CT")
	}
	return defNext
}

func UserCriticalRateLimit(scope string) func(c *gin.Context) {
	if !common.CriticalRateLimitEnable {
		return defNext
	}
	return userRateLimitFactory(
		common.CriticalRateLimitNum,
		common.CriticalRateLimitDuration,
		"UC:"+scope,
	)
}

// fork: TikTokToolVerifyRateLimit bounds Turnstile verification for the
// public TikTok tool pages in its own bucket, so tool traffic never consumes
// the login/registration critical budget.
func TikTokToolVerifyRateLimit() func(c *gin.Context) {
	return rateLimitFactory(10, 10*60, "TTV")
}

const (
	deviceLoginTokenRateLimitNum      = 60
	deviceLoginTokenRateLimitDuration = 60
	deviceLoginTokenRateLimitMark     = "DVT"
)

// fork: DeviceLoginTokenRateLimit bounds RFC 8628 device-token polling in its
// own per-IP bucket so legitimate 5-second polling across a 15-minute flow
// never consumes the shared CriticalRateLimit ("CT") budget used by login,
// code creation, approval, and verification endpoints.
func DeviceLoginTokenRateLimit() func(c *gin.Context) {
	if !common.CriticalRateLimitEnable {
		return defNext
	}
	return rateLimitFactory(
		deviceLoginTokenRateLimitNum,
		deviceLoginTokenRateLimitDuration,
		deviceLoginTokenRateLimitMark,
	)
}

const (
	influencerExploreAdminRateLimitNum      = 600
	influencerExploreAdminRateLimitDuration = 20 * 60
	influencerExploreAdminRateLimitMark     = "IEA"
)

// fork: InfluencerExploreAdminRateLimit bounds authenticated explore-admin
// bulk curation and supply-loop routes in a dedicated per-admin-user bucket
// so batch asset uploads and ingestion never exhaust the shared
// CriticalRateLimit ("CT") budget protecting login and auth endpoints.
// Must be mounted after AdminAuth().
func InfluencerExploreAdminRateLimit() func(c *gin.Context) {
	if !common.CriticalRateLimitEnable {
		return defNext
	}
	return userRateLimitFactory(
		influencerExploreAdminRateLimitNum,
		influencerExploreAdminRateLimitDuration,
		influencerExploreAdminRateLimitMark,
	)
}

func DownloadRateLimit() func(c *gin.Context) {
	return rateLimitFactory(common.DownloadRateLimitNum, common.DownloadRateLimitDuration, "DW")
}

func UploadRateLimit() func(c *gin.Context) {
	return rateLimitFactory(common.UploadRateLimitNum, common.UploadRateLimitDuration, "UP")
}

// userRateLimitFactory creates a rate limiter keyed by authenticated user ID
// instead of client IP, making it resistant to proxy rotation attacks.
// Must be used AFTER authentication middleware (UserAuth).
func userRateLimitFactory(maxRequestNum int, duration int64, mark string) func(c *gin.Context) {
	if common.RedisEnabled {
		return func(c *gin.Context) {
			userID := c.GetInt("id")
			if userID == 0 {
				c.Status(http.StatusUnauthorized)
				c.Abort()
				return
			}
			userRedisRateLimiter(c, maxRequestNum, duration, redisUserRateLimitKey(mark, userID))
		}
	}
	// It's safe to call multi times.
	inMemoryRateLimiter.Init(common.RateLimitKeyExpirationDuration)
	return func(c *gin.Context) {
		userID := c.GetInt("id")
		if userID == 0 {
			c.Status(http.StatusUnauthorized)
			c.Abort()
			return
		}
		key := fmt.Sprintf("%s:user:%d", mark, userID)
		if !inMemoryRateLimiter.Request(key, maxRequestNum, duration) {
			writeRateLimited(c, duration)
			return
		}
	}
}

// userRedisRateLimiter is like redisRateLimiter but accepts a pre-built key
// (to support user-ID-based keys).
func userRedisRateLimiter(c *gin.Context, maxRequestNum int, duration int64, key string) {
	allowed, _, ttlSeconds, err := redisFixedWindowTake(c.Request.Context(), key, maxRequestNum, duration)
	if err != nil {
		if requestCanceledByClient(c, err) {
			c.AbortWithStatus(statusClientClosedRequest)
			return
		}
		logger.LogError(c.Request.Context(), common.LogText("rate limit check failed (key=%s): %v", key, err))
		c.Status(http.StatusInternalServerError)
		c.Abort()
		return
	}
	if !allowed {
		writeRateLimited(c, ttlSeconds)
	}
}

// SearchRateLimit returns a per-user rate limiter for search endpoints.
// Configurable via SEARCH_RATE_LIMIT_ENABLE / SEARCH_RATE_LIMIT / SEARCH_RATE_LIMIT_DURATION.
func SearchRateLimit() func(c *gin.Context) {
	if !common.SearchRateLimitEnable {
		return defNext
	}
	return userRateLimitFactory(common.SearchRateLimitNum, common.SearchRateLimitDuration, "SR")
}

const (
	LoginFailureMaxAttempts         = 10
	LoginFailureWindowSeconds int64 = 15 * 60
	loginFailureMaxEntries          = 10000
	loginFailureRedisPrefix         = redisRateLimitNamespace + ":loginFail:acct:"
)

type loginFailureEntry struct {
	count     int64
	expiresAt time.Time
}

var (
	loginFailureMu  sync.Mutex
	loginFailureMap = make(map[string]loginFailureEntry)
)

func loginFailureRedisKey(identifier string) string {
	normalized := strings.ToLower(strings.TrimSpace(identifier))
	sum := sha256.Sum256([]byte(normalized))
	return loginFailureRedisPrefix + hex.EncodeToString(sum[:])
}

// evictLoginFailureEntriesLocked drops expired entries and bounds memory when
// Redis is unavailable by batch-evicting the soonest-expiring entries down to
// 90% capacity if still at cap.
func evictLoginFailureEntriesLocked(now time.Time) {
	for k, entry := range loginFailureMap {
		if !now.Before(entry.expiresAt) {
			delete(loginFailureMap, k)
		}
	}
	if len(loginFailureMap) < loginFailureMaxEntries {
		return
	}
	type keyExpiry struct {
		key       string
		expiresAt time.Time
	}
	items := make([]keyExpiry, 0, len(loginFailureMap))
	for k, entry := range loginFailureMap {
		items = append(items, keyExpiry{key: k, expiresAt: entry.expiresAt})
	}
	slices.SortFunc(items, func(a, b keyExpiry) int {
		return a.expiresAt.Compare(b.expiresAt)
	})
	target := loginFailureMaxEntries * 9 / 10
	evictCount := len(items) - target
	for i := range evictCount {
		delete(loginFailureMap, items[i].key)
	}
}

// ResetLoginFailureState clears in-memory login failure counters for tests.
func ResetLoginFailureState() {
	loginFailureMu.Lock()
	defer loginFailureMu.Unlock()
	clear(loginFailureMap)
}

// CheckLoginFailureLimit reports whether the given login identifier has
// reached the per-account failed password limit without incrementing it.
// Identifiers are hashed so non-existent accounts behave identically to real ones.
func CheckLoginFailureLimit(ctx context.Context, identifier string) (blocked bool, retryAfter int64, err error) {
	if strings.TrimSpace(identifier) == "" {
		return false, 0, nil
	}
	key := loginFailureRedisKey(identifier)
	if common.RedisEnabled && common.RDB != nil {
		raw, redisErr := common.RDB.Get(ctx, key).Result()
		if errors.Is(redisErr, redis.Nil) {
			return false, 0, nil
		}
		if redisErr == nil {
			count, parseErr := strconv.ParseInt(raw, 10, 64)
			if parseErr == nil {
				if count < LoginFailureMaxAttempts {
					return false, 0, nil
				}
				ttl, ttlErr := common.RDB.TTL(ctx, key).Result()
				if ttlErr == nil {
					// Key expired between GET and TTL (-2).
					if ttl == -2*time.Second {
						return false, 0, nil
					}
					if ttl > 0 {
						seconds := int64(ttl.Seconds())
						if seconds <= 0 {
							seconds = 1
						}
						return true, seconds, nil
					}
				}
				return true, LoginFailureWindowSeconds, nil
			}
			redisErr = parseErr
		}
		logger.LogError(ctx, common.LogText("login failure check failed, using local fallback: %v", redisErr))
	}

	loginFailureMu.Lock()
	defer loginFailureMu.Unlock()
	entry, ok := loginFailureMap[key]
	if !ok {
		return false, 0, nil
	}
	now := time.Now()
	if !now.Before(entry.expiresAt) {
		delete(loginFailureMap, key)
		return false, 0, nil
	}
	if entry.count < LoginFailureMaxAttempts {
		return false, 0, nil
	}
	remaining := int64(entry.expiresAt.Sub(now).Seconds())
	if remaining <= 0 {
		remaining = 1
	}
	return true, remaining, nil
}

// RecordLoginFailure increments the failed password attempt counter for the
// hashed login identifier inside the fixed window.
func RecordLoginFailure(ctx context.Context, identifier string) (count int64, retryAfter int64, err error) {
	if strings.TrimSpace(identifier) == "" {
		return 0, 0, nil
	}
	key := loginFailureRedisKey(identifier)
	if common.RedisEnabled && common.RDB != nil {
		_, redisCount, ttlSeconds, redisErr := redisFixedWindowTake(ctx, key, LoginFailureMaxAttempts, LoginFailureWindowSeconds)
		if redisErr == nil {
			if ttlSeconds <= 0 {
				ttlSeconds = LoginFailureWindowSeconds
			}
			return redisCount, ttlSeconds, nil
		}
		logger.LogError(ctx, common.LogText("login failure record failed, using local fallback: %v", redisErr))
	}

	loginFailureMu.Lock()
	defer loginFailureMu.Unlock()
	now := time.Now()
	entry, ok := loginFailureMap[key]
	if !ok || !now.Before(entry.expiresAt) {
		if !ok && len(loginFailureMap) >= loginFailureMaxEntries {
			evictLoginFailureEntriesLocked(now)
		}
		entry = loginFailureEntry{
			count:     1,
			expiresAt: now.Add(time.Duration(LoginFailureWindowSeconds) * time.Second),
		}
	} else {
		entry.count++
	}
	loginFailureMap[key] = entry
	remaining := int64(entry.expiresAt.Sub(now).Seconds())
	if remaining <= 0 {
		remaining = 1
	}
	return entry.count, remaining, nil
}

// ClearLoginFailures resets the failed password attempt counter after a valid login.
func ClearLoginFailures(ctx context.Context, identifier string) {
	if strings.TrimSpace(identifier) == "" {
		return
	}
	key := loginFailureRedisKey(identifier)
	if common.RedisEnabled && common.RDB != nil {
		if err := common.RDB.Del(ctx, key).Err(); err != nil {
			logger.LogError(ctx, common.LogText("login failure clear failed: %v", err))
		}
	}
	loginFailureMu.Lock()
	delete(loginFailureMap, key)
	loginFailureMu.Unlock()
}
