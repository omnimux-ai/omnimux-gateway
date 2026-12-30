package middleware

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-contrib/static"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func useRateLimitMiniRedis(t *testing.T) (*miniredis.Miniredis, *redis.Client) {
	t.Helper()

	previousRedisEnabled := common.RedisEnabled
	previousRedisClient := common.RDB
	redisServer := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: redisServer.Addr()})
	require.NoError(t, redisClient.Ping(context.Background()).Err())

	common.RedisEnabled = true
	common.RDB = redisClient
	t.Cleanup(func() {
		_ = redisClient.Close()
		common.RedisEnabled = previousRedisEnabled
		common.RDB = previousRedisClient
	})

	return redisServer, redisClient
}

func performRateLimitRequest(router http.Handler, path string, remoteAddr string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.RemoteAddr = remoteAddr
	router.ServeHTTP(recorder, request)
	return recorder
}

func TestRedisIPRateLimiterThresholdTTLAndNamespace(t *testing.T) {
	gin.SetMode(gin.TestMode)
	redisServer, _ := useRateLimitMiniRedis(t)

	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	router.GET("/limited", rateLimitFactory(2, 37, "TEST"), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	remoteAddr := "192.0.2.10:12345"
	legacyKey := "rateLimit:TEST192.0.2.10"
	_, err := redisServer.Push(legacyKey, "legacy-list-entry")
	require.NoError(t, err)
	assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/limited", remoteAddr).Code)
	assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/limited", remoteAddr).Code)
	limitedResponse := performRateLimitRequest(router, "/limited", remoteAddr)
	assert.Equal(t, http.StatusTooManyRequests, limitedResponse.Code)
	assert.Equal(t, "37", limitedResponse.Header().Get("Retry-After"))

	key := redisIPRateLimitKey("TEST", "192.0.2.10")
	count, err := redisServer.Get(key)
	require.NoError(t, err)
	assert.Equal(t, "3", count)
	assert.Equal(t, 37*time.Second, redisServer.TTL(key))
	assert.True(t, redisServer.Exists(legacyKey), "the v2 counter must not touch an old list key")
}

func TestRedisUserRateLimiterUsesSharedFixedWindow(t *testing.T) {
	gin.SetMode(gin.TestMode)
	redisServer, _ := useRateLimitMiniRedis(t)

	router := gin.New()
	router.GET(
		"/limited",
		func(c *gin.Context) { c.Set("id", 42) },
		userRateLimitFactory(1, 23, "USER"),
		func(c *gin.Context) { c.Status(http.StatusNoContent) },
	)

	assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/limited", "192.0.2.20:12345").Code)
	assert.Equal(t, http.StatusTooManyRequests, performRateLimitRequest(router, "/limited", "198.51.100.20:12345").Code)

	key := redisUserRateLimitKey("USER", 42)
	assert.True(t, redisServer.Exists(key))
	assert.Equal(t, 23*time.Second, redisServer.TTL(key))
}

func TestRedisEmailVerificationRateLimiterPreservesResponseAndTTL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	redisServer, _ := useRateLimitMiniRedis(t)

	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	router.GET("/verify", EmailVerificationRateLimit(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	remoteAddr := "192.0.2.30:12345"
	assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/verify", remoteAddr).Code)
	assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/verify", remoteAddr).Code)
	response := performRateLimitRequest(router, "/verify", remoteAddr)
	assert.Equal(t, http.StatusTooManyRequests, response.Code)
	assert.JSONEq(t, `{"success":false,"message":"Please wait 30 seconds before requesting another verification code.","message_key":"Please wait {{seconds}} seconds before requesting another verification code.","message_params":{"seconds":30}}`, response.Body.String())

	key := redisIPRateLimitKey(EmailVerificationRateLimitMark, "192.0.2.30")
	assert.True(t, redisServer.Exists(key))
	assert.Equal(t, time.Duration(EmailVerificationDuration)*time.Second, redisServer.TTL(key))
}

func TestRedisFixedWindowIsAtomicUnderConcurrency(t *testing.T) {
	redisServer, _ := useRateLimitMiniRedis(t)
	const (
		requestCount = 20
		maximumCount = 7
		duration     = int64(41)
	)
	key := redisIPRateLimitKey("CONCURRENT", "192.0.2.40")

	var allowedCount atomic.Int64
	errorsFound := make(chan error, requestCount)
	var waitGroup sync.WaitGroup
	waitGroup.Add(requestCount)
	for range requestCount {
		go func() {
			defer waitGroup.Done()
			allowed, _, _, err := redisFixedWindowTake(context.Background(), key, maximumCount, duration)
			if err != nil {
				errorsFound <- err
				return
			}
			if allowed {
				allowedCount.Add(1)
			}
		}()
	}
	waitGroup.Wait()
	close(errorsFound)
	for err := range errorsFound {
		require.NoError(t, err)
	}

	assert.Equal(t, int64(maximumCount), allowedCount.Load())
	count, err := redisServer.Get(key)
	require.NoError(t, err)
	assert.Equal(t, "20", count)
	assert.Equal(t, time.Duration(duration)*time.Second, redisServer.TTL(key))
}

func TestRedisFixedWindowResetsAtBoundary(t *testing.T) {
	redisServer, _ := useRateLimitMiniRedis(t)
	const duration = int64(10)
	key := redisIPRateLimitKey("BOUNDARY", "192.0.2.50")

	for range 2 {
		allowed, _, _, err := redisFixedWindowTake(context.Background(), key, 2, duration)
		require.NoError(t, err)
		assert.True(t, allowed)
	}
	allowed, _, _, err := redisFixedWindowTake(context.Background(), key, 2, duration)
	require.NoError(t, err)
	assert.False(t, allowed)

	// This reset is intentional fixed-window behavior. A client can consume one
	// full allowance immediately before and another immediately after a boundary.
	redisServer.FastForward(time.Duration(duration) * time.Second)
	for range 2 {
		allowed, _, _, err = redisFixedWindowTake(context.Background(), key, 2, duration)
		require.NoError(t, err)
		assert.True(t, allowed)
	}
}

func TestRedisFixedWindowRepairsCounterWithoutTTL(t *testing.T) {
	redisServer, _ := useRateLimitMiniRedis(t)
	const duration = int64(29)
	key := redisIPRateLimitKey("MISSING-TTL", "192.0.2.51")
	redisServer.Set(key, "5")

	allowed, count, ttl, err := redisFixedWindowTake(context.Background(), key, 3, duration)
	require.NoError(t, err)
	assert.False(t, allowed)
	assert.Equal(t, int64(6), count)
	assert.Equal(t, duration, ttl)
	assert.Equal(t, time.Duration(duration)*time.Second, redisServer.TTL(key))

	redisServer.FastForward(time.Duration(duration) * time.Second)
	assert.False(t, redisServer.Exists(key), "a recovered counter must not remain permanently rate-limited")
}

func TestRedisFailurePolicies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	_, redisClient := useRateLimitMiniRedis(t)
	require.NoError(t, redisClient.Close())

	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	router.GET("/ip", rateLimitFactory(1, 30, "FAIL-IP"), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	router.GET(
		"/user",
		func(c *gin.Context) { c.Set("id", 7) },
		userRateLimitFactory(1, 30, "FAIL-USER"),
		func(c *gin.Context) { c.Status(http.StatusNoContent) },
	)
	router.GET("/email", EmailVerificationRateLimit(), func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})

	ipResponse := performRateLimitRequest(router, "/ip", "192.0.2.60:12345")
	assert.Equal(t, http.StatusInternalServerError, ipResponse.Code)
	assert.Empty(t, ipResponse.Body.String())
	userResponse := performRateLimitRequest(router, "/user", "192.0.2.61:12345")
	assert.Equal(t, http.StatusInternalServerError, userResponse.Code)
	assert.Empty(t, userResponse.Body.String())
	assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/email", "192.0.2.62:12345").Code)
}

func TestRedisRateLimiterRequestContextErrors(t *testing.T) {
	useRateLimitMiniRedis(t)

	canceledContext := func() context.Context {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx
	}
	expiredContext := func() context.Context {
		ctx, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
		cancel()
		return ctx
	}

	tests := []struct {
		name       string
		path       string
		requestCtx func() context.Context
		wantStatus int
		wantLogged bool
	}{
		{name: "IP limiter client canceled", path: "/ip", requestCtx: canceledContext, wantStatus: 499},
		{name: "user limiter client canceled", path: "/user", requestCtx: canceledContext, wantStatus: 499},
		{name: "IP limiter deadline exceeded", path: "/ip", requestCtx: expiredContext, wantStatus: http.StatusInternalServerError, wantLogged: true},
		{name: "user limiter deadline exceeded", path: "/user", requestCtx: expiredContext, wantStatus: http.StatusInternalServerError, wantLogged: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			common.LogWriterMu.Lock()
			previousErrorWriter := gin.DefaultErrorWriter
			gin.DefaultErrorWriter = &logs
			common.LogWriterMu.Unlock()
			restoreErrorWriter := func() {
				common.LogWriterMu.Lock()
				gin.DefaultErrorWriter = previousErrorWriter
				common.LogWriterMu.Unlock()
			}
			t.Cleanup(restoreErrorWriter)

			downstreamCalled := false
			downstream := func(c *gin.Context) {
				downstreamCalled = true
				c.Status(http.StatusNoContent)
			}
			router := gin.New()
			require.NoError(t, router.SetTrustedProxies(nil))
			router.GET("/ip", rateLimitFactory(1, 30, "CTX-IP"), downstream)
			router.GET("/user", func(c *gin.Context) { c.Set("id", 9) }, userRateLimitFactory(1, 30, "CTX-USER"), downstream)

			recorder := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(tt.requestCtx(), http.MethodGet, tt.path, nil)
			request.RemoteAddr = "192.0.2.63:12345"
			router.ServeHTTP(recorder, request)
			restoreErrorWriter()

			assert.Equal(t, tt.wantStatus, recorder.Code)
			assert.Empty(t, recorder.Body.String())
			assert.False(t, downstreamCalled)
			assert.Equal(t, tt.wantLogged, strings.Contains(logs.String(), "rate limit check failed"), logs.String())
		})
	}
}

func TestGlobalWebRateLimitCountsFrontendFilesInStaticBucket(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousWebEnable, previousWebNum, previousWebDuration := common.GlobalWebRateLimitEnable, common.GlobalWebRateLimitNum, common.GlobalWebRateLimitDuration
	previousStaticEnable, previousStaticNum, previousStaticDuration := common.GlobalStaticRateLimitEnable, common.GlobalStaticRateLimitNum, common.GlobalStaticRateLimitDuration
	t.Cleanup(func() {
		common.GlobalWebRateLimitEnable, common.GlobalWebRateLimitNum, common.GlobalWebRateLimitDuration = previousWebEnable, previousWebNum, previousWebDuration
		common.GlobalStaticRateLimitEnable, common.GlobalStaticRateLimitNum, common.GlobalStaticRateLimitDuration = previousStaticEnable, previousStaticNum, previousStaticDuration
	})
	common.GlobalWebRateLimitEnable, common.GlobalWebRateLimitNum, common.GlobalWebRateLimitDuration = true, 2, 41
	common.GlobalStaticRateLimitNum, common.GlobalStaticRateLimitDuration = 2, 43

	frontendDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(frontendDir, "static", "js"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(frontendDir, "static", "js", "app.js"), []byte("app"), 0o644))
	frontendFS := static.LocalFile(frontendDir, false)

	const clientIP = "192.0.2.70"
	const remoteAddr = clientIP + ":12345"

	t.Run("static limiter disabled by default", func(t *testing.T) {
		redisServer, _ := useRateLimitMiniRedis(t)
		common.GlobalStaticRateLimitEnable = false
		router := gin.New()
		require.NoError(t, router.SetTrustedProxies(nil))
		router.NoRoute(GlobalWebRateLimit(frontendFS), func(c *gin.Context) { c.Status(http.StatusNoContent) })

		for range 5 {
			assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/static/js/app.js", remoteAddr).Code)
		}
		assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/channels", remoteAddr).Code)
		assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/static/js/missing.js", remoteAddr).Code)
		pageResponse := performRateLimitRequest(router, "/channels", remoteAddr)
		assert.Equal(t, http.StatusTooManyRequests, pageResponse.Code)
		assert.Equal(t, "41", pageResponse.Header().Get("Retry-After"))

		webCount, err := redisServer.Get(redisIPRateLimitKey("GW", clientIP))
		require.NoError(t, err)
		assert.Equal(t, "3", webCount)
		assert.False(t, redisServer.Exists(redisIPRateLimitKey("GS", clientIP)))
	})

	t.Run("static limiter enabled uses its own bucket", func(t *testing.T) {
		redisServer, _ := useRateLimitMiniRedis(t)
		common.GlobalStaticRateLimitEnable = true
		router := gin.New()
		require.NoError(t, router.SetTrustedProxies(nil))
		router.NoRoute(GlobalWebRateLimit(frontendFS), func(c *gin.Context) { c.Status(http.StatusNoContent) })

		assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/static/js/app.js", remoteAddr).Code)
		assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/static/js/app.js", remoteAddr).Code)
		staticResponse := performRateLimitRequest(router, "/static/js/app.js", remoteAddr)
		assert.Equal(t, http.StatusTooManyRequests, staticResponse.Code)
		assert.Equal(t, "43", staticResponse.Header().Get("Retry-After"))
		assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/channels", remoteAddr).Code)

		staticCount, err := redisServer.Get(redisIPRateLimitKey("GS", clientIP))
		require.NoError(t, err)
		assert.Equal(t, "3", staticCount)
		webCount, err := redisServer.Get(redisIPRateLimitKey("GW", clientIP))
		require.NoError(t, err)
		assert.Equal(t, "1", webCount)
	})

	t.Run("API routes without frontend files keep the page budget", func(t *testing.T) {
		redisServer, _ := useRateLimitMiniRedis(t)
		common.GlobalStaticRateLimitEnable = true
		router := gin.New()
		require.NoError(t, router.SetTrustedProxies(nil))
		router.GET("/api/influencer/presets", GlobalWebRateLimit(nil), func(c *gin.Context) {
			c.Status(http.StatusNoContent)
		})

		for range 2 {
			assert.Equal(t, http.StatusNoContent, performRateLimitRequest(router, "/api/influencer/presets", remoteAddr).Code)
		}
		response := performRateLimitRequest(router, "/api/influencer/presets", remoteAddr)
		assert.Equal(t, http.StatusTooManyRequests, response.Code)
		assert.Equal(t, "41", response.Header().Get("Retry-After"))
		assert.True(t, redisServer.Exists(redisIPRateLimitKey("GW", clientIP)))
		assert.False(t, redisServer.Exists(redisIPRateLimitKey("GS", clientIP)))
	})
}

func TestDeviceLoginTokenRateLimitIsolatedFromCriticalBucket(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prevEnable := common.CriticalRateLimitEnable
	prevNum := common.CriticalRateLimitNum
	prevDuration := common.CriticalRateLimitDuration
	common.CriticalRateLimitEnable = true
	common.CriticalRateLimitNum = 20
	common.CriticalRateLimitDuration = 20 * 60
	t.Cleanup(func() {
		common.CriticalRateLimitEnable = prevEnable
		common.CriticalRateLimitNum = prevNum
		common.CriticalRateLimitDuration = prevDuration
	})

	t.Run("redis mode isolates DVT from CT bucket and enforces 60 per 60s", func(t *testing.T) {
		redisServer, _ := useRateLimitMiniRedis(t)
		router := gin.New()
		require.NoError(t, router.SetTrustedProxies(nil))
		router.POST("/device/token", DeviceLoginTokenRateLimit(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
		router.POST("/device/code", CriticalRateLimit(), func(c *gin.Context) { c.Status(http.StatusNoContent) })

		const remoteAddr = "192.0.2.77:12345"
		const clientIP = "192.0.2.77"
		post := func(path string) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.RemoteAddr = remoteAddr
			router.ServeHTTP(rec, req)
			return rec
		}

		for range 25 {
			assert.Equal(t, http.StatusNoContent, post("/device/token").Code)
		}
		for range 35 {
			assert.Equal(t, http.StatusNoContent, post("/device/token").Code)
		}
		limited := post("/device/token")
		assert.Equal(t, http.StatusTooManyRequests, limited.Code)
		assert.Equal(t, "60", limited.Header().Get("Retry-After"))
		assert.Equal(t, http.StatusNoContent, post("/device/code").Code)

		dvtKey := redisIPRateLimitKey(deviceLoginTokenRateLimitMark, clientIP)
		dvtCount, err := redisServer.Get(dvtKey)
		require.NoError(t, err)
		assert.Equal(t, "61", dvtCount)
		assert.Equal(t, 60*time.Second, redisServer.TTL(dvtKey))

		ctCount, err := redisServer.Get(redisIPRateLimitKey("CT", clientIP))
		require.NoError(t, err)
		assert.Equal(t, "1", ctCount)
	})

	t.Run("in-memory mode isolates DVT from CT bucket and enforces 60 per 60s", func(t *testing.T) {
		prevRedis := common.RedisEnabled
		common.RedisEnabled = false
		t.Cleanup(func() { common.RedisEnabled = prevRedis })

		router := gin.New()
		require.NoError(t, router.SetTrustedProxies(nil))
		router.POST("/device/token", DeviceLoginTokenRateLimit(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
		router.POST("/device/code", CriticalRateLimit(), func(c *gin.Context) { c.Status(http.StatusNoContent) })

		const remoteAddr = "198.51.100.77:12345"
		post := func(path string) *httptest.ResponseRecorder {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, path, nil)
			req.RemoteAddr = remoteAddr
			router.ServeHTTP(rec, req)
			return rec
		}

		for range 60 {
			assert.Equal(t, http.StatusNoContent, post("/device/token").Code)
		}
		limited := post("/device/token")
		assert.Equal(t, http.StatusTooManyRequests, limited.Code)
		assert.Equal(t, "60", limited.Header().Get("Retry-After"))
		assert.Equal(t, http.StatusNoContent, post("/device/code").Code)
	})

	t.Run("disabled mode bypasses DVT limiter", func(t *testing.T) {
		prevRedis := common.RedisEnabled
		common.RedisEnabled = false
		common.CriticalRateLimitEnable = false
		t.Cleanup(func() {
			common.RedisEnabled = prevRedis
			common.CriticalRateLimitEnable = true
		})

		router := gin.New()
		require.NoError(t, router.SetTrustedProxies(nil))
		router.POST("/device/token", DeviceLoginTokenRateLimit(), func(c *gin.Context) { c.Status(http.StatusNoContent) })

		for range 65 {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/device/token", nil)
			req.RemoteAddr = "203.0.113.77:12345"
			router.ServeHTTP(rec, req)
			assert.Equal(t, http.StatusNoContent, rec.Code)
		}
	})
}

func TestInfluencerExploreAdminRateLimitIsolatedFromCriticalBucket(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prevEnable := common.CriticalRateLimitEnable
	prevNum := common.CriticalRateLimitNum
	prevDuration := common.CriticalRateLimitDuration
	common.CriticalRateLimitEnable = true
	common.CriticalRateLimitNum = 20
	common.CriticalRateLimitDuration = 20 * 60
	t.Cleanup(func() {
		common.CriticalRateLimitEnable = prevEnable
		common.CriticalRateLimitNum = prevNum
		common.CriticalRateLimitDuration = prevDuration
	})

	newRouter := func(userID int) *gin.Engine {
		router := gin.New()
		require.NoError(t, router.SetTrustedProxies(nil))
		setUser := func(c *gin.Context) {
			if rawID := c.GetHeader("X-Test-User-ID"); rawID == "101" {
				c.Set("id", 101)
			} else if rawID == "102" {
				c.Set("id", 102)
			} else if rawID == "201" {
				c.Set("id", 201)
			} else if userID > 0 {
				c.Set("id", userID)
			}
		}
		router.POST("/explore-admin", setUser, InfluencerExploreAdminRateLimit(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
		router.POST("/login", CriticalRateLimit(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
		return router
	}

	post := func(router http.Handler, path, remoteAddr, userHeader string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.RemoteAddr = remoteAddr
		if userHeader != "" {
			req.Header.Set("X-Test-User-ID", userHeader)
		}
		router.ServeHTTP(rec, req)
		return rec
	}

	t.Run("redis mode isolates IEA per-user bucket from CT and enforces 600 per 20m", func(t *testing.T) {
		redisServer, _ := useRateLimitMiniRedis(t)
		router := newRouter(0)

		const remoteAddr = "192.0.2.88:12345"
		const clientIP = "192.0.2.88"
		for range influencerExploreAdminRateLimitNum {
			assert.Equal(t, http.StatusNoContent, post(router, "/explore-admin", remoteAddr, "101").Code)
		}
		limited := post(router, "/explore-admin", remoteAddr, "101")
		assert.Equal(t, http.StatusTooManyRequests, limited.Code)
		assert.Equal(t, "1200", limited.Header().Get("Retry-After"))
		assert.Equal(t, http.StatusNoContent, post(router, "/explore-admin", remoteAddr, "102").Code)
		assert.Equal(t, http.StatusNoContent, post(router, "/login", remoteAddr, "").Code)

		ieaKey := redisUserRateLimitKey(influencerExploreAdminRateLimitMark, 101)
		ieaCount, err := redisServer.Get(ieaKey)
		require.NoError(t, err)
		assert.Equal(t, "601", ieaCount)
		assert.Equal(t, 1200*time.Second, redisServer.TTL(ieaKey))

		ctCount, err := redisServer.Get(redisIPRateLimitKey("CT", clientIP))
		require.NoError(t, err)
		assert.Equal(t, "1", ctCount)
	})

	t.Run("in-memory mode isolates IEA per-user bucket from CT and enforces 600 per 20m", func(t *testing.T) {
		prevRedis := common.RedisEnabled
		common.RedisEnabled = false
		t.Cleanup(func() { common.RedisEnabled = prevRedis })

		router := newRouter(0)
		const remoteAddr = "198.51.100.88:12345"
		for range influencerExploreAdminRateLimitNum {
			assert.Equal(t, http.StatusNoContent, post(router, "/explore-admin", remoteAddr, "201").Code)
		}
		limited := post(router, "/explore-admin", remoteAddr, "201")
		assert.Equal(t, http.StatusTooManyRequests, limited.Code)
		assert.Equal(t, "1200", limited.Header().Get("Retry-After"))
		assert.Equal(t, http.StatusNoContent, post(router, "/login", remoteAddr, "").Code)
	})

	t.Run("missing authenticated user fails closed with 401", func(t *testing.T) {
		useRateLimitMiniRedis(t)
		router := newRouter(0)
		assert.Equal(t, http.StatusUnauthorized, post(router, "/explore-admin", "203.0.113.88:12345", "").Code)
	})

	t.Run("disabled mode bypasses IEA limiter", func(t *testing.T) {
		prevRedis := common.RedisEnabled
		common.RedisEnabled = false
		common.CriticalRateLimitEnable = false
		t.Cleanup(func() {
			common.RedisEnabled = prevRedis
			common.CriticalRateLimitEnable = true
		})

		router := newRouter(0)
		for range influencerExploreAdminRateLimitNum + 5 {
			assert.Equal(t, http.StatusNoContent, post(router, "/explore-admin", "203.0.113.89:12345", "101").Code)
		}
	})
}

func TestLoginFailureLimiterTracksHashesAndClears(t *testing.T) {
	t.Run("redis mode tracks normalized hashed identifiers and clears on success", func(t *testing.T) {
		redisServer, _ := useRateLimitMiniRedis(t)
		ResetLoginFailureState()
		t.Cleanup(ResetLoginFailureState)
		ctx := context.Background()

		for i := range LoginFailureMaxAttempts - 1 {
			count, retryAfter, err := RecordLoginFailure(ctx, "  Alice@Example.com ")
			require.NoError(t, err)
			assert.Equal(t, int64(i+1), count)
			assert.Positive(t, retryAfter)

			blocked, _, err := CheckLoginFailureLimit(ctx, "alice@example.com")
			require.NoError(t, err)
			assert.False(t, blocked)
		}

		// Raw identifier must not appear in Redis keyspace.
		for _, key := range redisServer.Keys() {
			assert.NotContains(t, strings.ToLower(key), "alice")
		}

		count, retryAfter, err := RecordLoginFailure(ctx, "ALICE@example.com")
		require.NoError(t, err)
		assert.Equal(t, int64(LoginFailureMaxAttempts), count)
		assert.Positive(t, retryAfter)

		blocked, waitSeconds, err := CheckLoginFailureLimit(ctx, "alice@example.com")
		require.NoError(t, err)
		assert.True(t, blocked)
		assert.Positive(t, waitSeconds)

		// A distinct identifier stays unaffected.
		otherBlocked, _, err := CheckLoginFailureLimit(ctx, "bob@example.com")
		require.NoError(t, err)
		assert.False(t, otherBlocked)

		// Successful login clears the failure counter.
		ClearLoginFailures(ctx, "alice@example.com")
		blocked, _, err = CheckLoginFailureLimit(ctx, "alice@example.com")
		require.NoError(t, err)
		assert.False(t, blocked)
	})

	t.Run("in-memory fallback enforces limit and isolates identifiers", func(t *testing.T) {
		prevRedis := common.RedisEnabled
		common.RedisEnabled = false
		ResetLoginFailureState()
		t.Cleanup(func() {
			common.RedisEnabled = prevRedis
			ResetLoginFailureState()
		})
		ctx := context.Background()

		for range LoginFailureMaxAttempts {
			_, _, err := RecordLoginFailure(ctx, "user-a")
			require.NoError(t, err)
		}
		blocked, waitSeconds, err := CheckLoginFailureLimit(ctx, "USER-A")
		require.NoError(t, err)
		assert.True(t, blocked)
		assert.Positive(t, waitSeconds)

		otherBlocked, _, err := CheckLoginFailureLimit(ctx, "user-b")
		require.NoError(t, err)
		assert.False(t, otherBlocked)

		ClearLoginFailures(ctx, "user-a")
		blocked, _, err = CheckLoginFailureLimit(ctx, "user-a")
		require.NoError(t, err)
		assert.False(t, blocked)
	})

	t.Run("in-memory eviction drops expired entries and enforces capacity cap", func(t *testing.T) {
		prevRedis := common.RedisEnabled
		common.RedisEnabled = false
		ResetLoginFailureState()
		t.Cleanup(func() {
			common.RedisEnabled = prevRedis
			ResetLoginFailureState()
		})

		now := time.Now()
		loginFailureMu.Lock()
		loginFailureMap["expired-key"] = loginFailureEntry{count: 5, expiresAt: now.Add(-time.Second)}
		for i := range loginFailureMaxEntries {
			loginFailureMap[loginFailureRedisKey("cap-"+strconv.Itoa(i))] = loginFailureEntry{
				count:     1,
				expiresAt: now.Add(time.Minute + time.Duration(i)*time.Millisecond),
			}
		}
		sizeBeforeEvict := len(loginFailureMap)
		evictLoginFailureEntriesLocked(now)
		_, expiredStillPresent := loginFailureMap["expired-key"]
		_, soonestStillPresent := loginFailureMap[loginFailureRedisKey("cap-0")]
		_, latestStillPresent := loginFailureMap[loginFailureRedisKey("cap-"+strconv.Itoa(loginFailureMaxEntries-1))]
		sizeAfterEvict := len(loginFailureMap)
		loginFailureMu.Unlock()

		assert.Equal(t, loginFailureMaxEntries+1, sizeBeforeEvict)
		assert.False(t, expiredStillPresent)
		assert.False(t, soonestStillPresent)
		assert.True(t, latestStillPresent)
		assert.Equal(t, loginFailureMaxEntries*9/10, sizeAfterEvict)
	})

	t.Run("redis outage falls back cleanly to local memory limiter", func(t *testing.T) {
		redisServer, _ := useRateLimitMiniRedis(t)
		ResetLoginFailureState()
		t.Cleanup(ResetLoginFailureState)
		redisServer.Close()
		ctx := context.Background()

		for range LoginFailureMaxAttempts {
			_, _, err := RecordLoginFailure(ctx, "outage-user")
			require.NoError(t, err)
		}
		blocked, waitSeconds, err := CheckLoginFailureLimit(ctx, "outage-user")
		require.NoError(t, err)
		assert.True(t, blocked)
		assert.Positive(t, waitSeconds)
	})
}

func TestTurnstileCheckForRegister(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prevTurnstile := common.TurnstileCheckEnabled
	prevEmailVerify := common.EmailVerificationEnabled
	common.TurnstileCheckEnabled = true
	t.Cleanup(func() {
		common.TurnstileCheckEnabled = prevTurnstile
		common.EmailVerificationEnabled = prevEmailVerify
	})

	newRouter := func() *gin.Engine {
		r := gin.New()
		r.POST("/register", TurnstileCheckForRegister(), func(c *gin.Context) {
			c.Status(http.StatusNoContent)
		})
		r.GET("/verification", TurnstileCheck(), func(c *gin.Context) {
			c.Status(http.StatusNoContent)
		})
		return r
	}

	t.Run("requires turnstile when email verification is disabled", func(t *testing.T) {
		common.EmailVerificationEnabled = false
		w := httptest.NewRecorder()
		newRouter().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/register", nil))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), "Turnstile token is empty")
	})

	t.Run("skips second turnstile on register when email verification is enabled", func(t *testing.T) {
		common.EmailVerificationEnabled = true
		r := newRouter()
		wReg := httptest.NewRecorder()
		r.ServeHTTP(wReg, httptest.NewRequest(http.MethodPost, "/register", nil))
		assert.Equal(t, http.StatusNoContent, wReg.Code)

		// Verification endpoint still enforces Turnstile.
		wVerify := httptest.NewRecorder()
		r.ServeHTTP(wVerify, httptest.NewRequest(http.MethodGet, "/verification", nil))
		assert.Equal(t, http.StatusOK, wVerify.Code)
		assert.Contains(t, wVerify.Body.String(), "Turnstile token is empty")
	})
}
