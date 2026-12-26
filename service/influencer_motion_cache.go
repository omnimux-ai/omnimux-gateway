package service

import (
	"context"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/samber/hot"
)

const (
	influencerMotionPlanCacheEnabledEnv = "INFLUENCER_MOTION_PLAN_CACHE_ENABLED"
	influencerMotionPlanCacheKeyPrefix  = "influencer:motion:depth-plan:v1:"
	influencerMotionPlanCacheTTL        = 24 * time.Hour
	influencerMotionPlanPublicCacheTTL  = 7 * 24 * time.Hour
	influencerMotionPlanCacheRedisOpTTL = 2 * time.Second
)

var (
	influencerMotionPlanMemCacheOnce sync.Once
	influencerMotionPlanMemCacheInst *hot.HotCache[string, string]
)

func influencerMotionPlanMemCache() *hot.HotCache[string, string] {
	influencerMotionPlanMemCacheOnce.Do(func() {
		influencerMotionPlanMemCacheInst = hot.NewHotCache[string, string](hot.LRU, 512).
			WithTTL(influencerMotionPlanCacheTTL).
			WithJanitor().
			Build()
	})
	return influencerMotionPlanMemCacheInst
}

func resetInfluencerMotionPlanCache() {
	influencerMotionPlanMemCache().Purge()
}

func influencerMotionPlanCacheEnabled() bool {
	val := strings.ToLower(strings.TrimSpace(os.Getenv(influencerMotionPlanCacheEnabledEnv)))
	return val != "0" && val != "false" && val != "no"
}

type influencerMotionCachedDepthPlan struct {
	Prompt string `json:"prompt"`
}

func influencerMotionDepthCacheKey(in InfluencerMotionPlanInput, modelName, videoIdentity string) string {
	// Strict tenant isolation: unauthenticated / zero UserID requests never share cache entries.
	if !influencerMotionPlanCacheEnabled() || in.UserID <= 0 || strings.TrimSpace(videoIdentity) == "" {
		return ""
	}
	orderedImages := make([]string, len(in.ImageURLs))
	for i, rawURL := range in.ImageURLs {
		tag := "未标注"
		if i == 0 {
			tag = "角色"
		}
		if i < len(in.ImageTags) && strings.TrimSpace(in.ImageTags[i]) != "" {
			tag = strings.TrimSpace(in.ImageTags[i])
		}
		orderedImages[i] = strings.TrimSpace(rawURL) + "\x00" + tag
	}
	payload, err := common.Marshal(struct {
		Kind        string   `json:"kind"`
		UserID      int      `json:"user_id"`
		Model       string   `json:"model"`
		PromptHash  string   `json:"prompt_hash"`
		VideoID     string   `json:"video_id"`
		DurationSec int      `json:"duration_sec"`
		UserPrompt  string   `json:"user_prompt"`
		Images      []string `json:"images"`
	}{
		Kind:        "depth_joint",
		UserID:      in.UserID,
		Model:       strings.TrimSpace(modelName),
		PromptHash:  influencerRecreateSHA256Hex(influencerMotionDepthJointSystem),
		VideoID:     strings.TrimSpace(videoIdentity),
		DurationSec: in.DurationSec,
		UserPrompt:  strings.TrimSpace(in.UserPrompt),
		Images:      orderedImages,
	})
	if err != nil {
		return ""
	}
	return influencerMotionPlanCacheKeyPrefix + influencerRecreateBytesSHA256Hex(payload)
}

func influencerMotionPlanCacheGet(ctx context.Context, key string) (influencerMotionCachedDepthPlan, bool) {
	var zero influencerMotionCachedDepthPlan
	if key == "" {
		return zero, false
	}
	var raw string
	if common.RedisEnabled && common.RDB != nil {
		opCtx, cancel := context.WithTimeout(ctx, influencerMotionPlanCacheRedisOpTTL)
		defer cancel()
		val, err := common.RDB.Get(opCtx, key).Result()
		if err != nil || strings.TrimSpace(val) == "" {
			return zero, false
		}
		raw = val
	} else {
		val, ok, err := influencerMotionPlanMemCache().Get(key)
		if err != nil || !ok || strings.TrimSpace(val) == "" {
			return zero, false
		}
		raw = val
	}
	var decoded influencerMotionCachedDepthPlan
	if err := common.UnmarshalJsonStr(raw, &decoded); err != nil {
		return zero, false
	}
	return decoded, true
}

func influencerMotionPlanCacheSet(ctx context.Context, key string, value influencerMotionCachedDepthPlan, publicCatalog bool) {
	if key == "" {
		return
	}
	ttl := influencerMotionPlanCacheTTL
	if publicCatalog {
		ttl = influencerMotionPlanPublicCacheTTL
	}
	encoded, err := common.Marshal(value)
	if err != nil {
		return
	}
	if common.RedisEnabled && common.RDB != nil {
		opCtx, cancel := context.WithTimeout(ctx, influencerMotionPlanCacheRedisOpTTL)
		defer cancel()
		_ = common.RDB.Set(opCtx, key, string(encoded), ttl).Err()
		return
	}
	influencerMotionPlanMemCache().SetWithTTL(key, string(encoded), ttl)
}
