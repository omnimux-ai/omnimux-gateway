package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/samber/hot"
)

const (
	influencerRecreateCacheEnabledEnv = "INFLUENCER_RECREATE_CACHE_ENABLED"
	influencerRecreateCacheKeyPrefix  = "influencer:recreate:plan:v1:"
	influencerRecreateCacheTTL        = 24 * time.Hour
	influencerRecreatePublicCacheTTL  = 7 * 24 * time.Hour
	influencerRecreateCacheRedisOpTTL = 2 * time.Second
)

var (
	influencerRecreateMemCacheOnce sync.Once
	influencerRecreateMemCacheInst *hot.HotCache[string, string]
)

func influencerRecreateMemCache() *hot.HotCache[string, string] {
	influencerRecreateMemCacheOnce.Do(func() {
		influencerRecreateMemCacheInst = hot.NewHotCache[string, string](hot.LRU, 512).
			WithTTL(influencerRecreateCacheTTL).
			WithJanitor().
			Build()
	})
	return influencerRecreateMemCacheInst
}

func resetInfluencerRecreatePlanCache() {
	influencerRecreateMemCache().Purge()
}

func influencerRecreateCacheEnabled() bool {
	val := strings.ToLower(strings.TrimSpace(os.Getenv(influencerRecreateCacheEnabledEnv)))
	return val != "0" && val != "false" && val != "no"
}

func influencerRecreateSHA256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return fmt.Sprintf("%x", sum)
}

func influencerRecreateBytesSHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum)
}

func influencerRecreateStaticVideoCacheURI(rawURL string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	return "uri:" + trimmed, true
}

func influencerRecreateDirectCacheKey(in InfluencerRecreatePlanInput, modelName, videoIdentity string) string {
	if !influencerRecreateCacheEnabled() || in.UserID <= 0 || strings.TrimSpace(videoIdentity) == "" {
		return ""
	}
	orderedImages := make([]string, len(in.ImageURLs))
	for i, rawURL := range in.ImageURLs {
		tag := ""
		if i < len(in.ImageTags) {
			tag = strings.TrimSpace(in.ImageTags[i])
		}
		orderedImages[i] = strings.TrimSpace(rawURL) + "\x00" + tag
	}
	payload, err := common.Marshal(struct {
		Kind       string   `json:"kind"`
		UserID     int      `json:"user_id"`
		Model      string   `json:"model"`
		PromptHash string   `json:"prompt_hash"`
		VideoID    string   `json:"video_id"`
		Resolution string   `json:"resolution"`
		Intent     string   `json:"intent"`
		Images     []string `json:"images"`
	}{
		Kind:       "direct",
		UserID:     in.UserID,
		Model:      strings.TrimSpace(modelName),
		PromptHash: influencerRecreateSHA256Hex(influencerRecreateDirectSystem),
		VideoID:    videoIdentity,
		Resolution: in.Resolution,
		Intent:     influencerRecreateDefaultIntent(in.UserPrompt),
		Images:     orderedImages,
	})
	if err != nil {
		return ""
	}
	return influencerRecreateCacheKeyPrefix + "direct:" + influencerRecreateBytesSHA256Hex(payload)
}

func influencerRecreateAnalysisCacheKey(userID int, modelName, videoSHA256, userPrompt string, durationSec int) string {
	if !influencerRecreateCacheEnabled() || userID <= 0 || strings.TrimSpace(videoSHA256) == "" {
		return ""
	}
	payload, err := common.Marshal(struct {
		Kind        string `json:"kind"`
		UserID      int    `json:"user_id"`
		Model       string `json:"model"`
		PromptHash  string `json:"prompt_hash"`
		VideoSHA256 string `json:"video_sha256"`
		DurationSec int    `json:"duration_sec"`
		Intent      string `json:"intent"`
	}{
		Kind:        "analysis",
		UserID:      userID,
		Model:       strings.TrimSpace(modelName),
		PromptHash:  influencerRecreateSHA256Hex(influencerRecreateAnalysisSystem),
		VideoSHA256: videoSHA256,
		DurationSec: durationSec,
		Intent:      influencerRecreateDefaultIntent(userPrompt),
	})
	if err != nil {
		return ""
	}
	return influencerRecreateCacheKeyPrefix + "analysis:" + influencerRecreateBytesSHA256Hex(payload)
}

func influencerRecreatePublicAnalysisCacheKey(modelName, videoIdentity string, durationSec int) string {
	if !influencerRecreateCacheEnabled() || strings.TrimSpace(videoIdentity) == "" ||
		durationSec < InfluencerRecreateMinSeconds || durationSec > InfluencerRecreateMaxSeconds {
		return ""
	}
	payload, err := common.Marshal(struct {
		Kind        string `json:"kind"`
		Model       string `json:"model"`
		PromptHash  string `json:"prompt_hash"`
		VideoID     string `json:"video_id"`
		DurationSec int    `json:"duration_sec"`
		Intent      string `json:"intent"`
	}{
		Kind:        "public_analysis",
		Model:       strings.TrimSpace(modelName),
		PromptHash:  influencerRecreateSHA256Hex(influencerRecreateAnalysisSystem),
		VideoID:     videoIdentity,
		DurationSec: durationSec,
		Intent:      influencerRecreateDefaultIntent(""),
	})
	if err != nil {
		return ""
	}
	return influencerRecreateCacheKeyPrefix + "public-analysis:" + influencerRecreateBytesSHA256Hex(payload)
}

type influencerRecreateCachedDirectPlan struct {
	Prompt           string   `json:"prompt"`
	ShotCount        int      `json:"shot_count"`
	DurationSec      int      `json:"duration_sec"`
	ReferenceSeconds float64  `json:"reference_seconds"`
	RiskFlags        []string `json:"risk_flags,omitempty"`
}

type influencerRecreateCachedAnalysis struct {
	AnalysisJSON     string  `json:"analysis_json"`
	ReferenceSeconds float64 `json:"reference_seconds,omitempty"`
}

func influencerRecreateCacheGet[T any](ctx context.Context, key string) (T, bool) {
	var zero T
	if key == "" {
		return zero, false
	}
	var raw string
	if common.RedisEnabled && common.RDB != nil {
		opCtx, cancel := context.WithTimeout(ctx, influencerRecreateCacheRedisOpTTL)
		defer cancel()
		val, err := common.RDB.Get(opCtx, key).Result()
		if err != nil || strings.TrimSpace(val) == "" {
			return zero, false
		}
		raw = val
	} else {
		val, ok, err := influencerRecreateMemCache().Get(key)
		if err != nil || !ok || strings.TrimSpace(val) == "" {
			return zero, false
		}
		raw = val
	}
	var decoded T
	if err := common.UnmarshalJsonStr(raw, &decoded); err != nil {
		return zero, false
	}
	return decoded, true
}

func influencerRecreateCacheSet[T any](ctx context.Context, key string, value T) {
	influencerRecreateCacheSetWithTTL(ctx, key, value, influencerRecreateCacheTTL)
}

func influencerRecreateCacheSetWithTTL[T any](ctx context.Context, key string, value T, ttl time.Duration) {
	if key == "" || ttl <= 0 {
		return
	}
	encoded, err := common.Marshal(value)
	if err != nil {
		return
	}
	if common.RedisEnabled && common.RDB != nil {
		opCtx, cancel := context.WithTimeout(ctx, influencerRecreateCacheRedisOpTTL)
		defer cancel()
		_ = common.RDB.Set(opCtx, key, string(encoded), ttl).Err()
		return
	}
	influencerRecreateMemCache().SetWithTTL(key, string(encoded), ttl)
}
