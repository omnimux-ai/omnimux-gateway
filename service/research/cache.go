package research

import (
	"context"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const (
	defaultCaptionCacheTTL = 15 * time.Minute
	maxCaptionCacheEntries = 5000
	captionCacheKeyPrefix  = "research:v1:caption:"
)

type captionCacheEntry struct {
	tracks  []CaptionTrack
	expires time.Time
}

// CaptionCache stores short-lived caption track URLs server-side only.
// Entries are never returned to API callers.
type CaptionCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[string]captionCacheEntry
	now     func() time.Time
}

var defaultCaptionCache = &CaptionCache{
	ttl:     defaultCaptionCacheTTL,
	entries: make(map[string]captionCacheEntry),
	now:     time.Now,
}

// DefaultCaptionCache returns the shared process caption cache.
func DefaultCaptionCache() *CaptionCache {
	return defaultCaptionCache
}

// NewCaptionCache constructs an isolated cache instance (for unit tests).
func NewCaptionCache(ttl time.Duration, nowFn func() time.Time) *CaptionCache {
	if ttl <= 0 {
		ttl = defaultCaptionCacheTTL
	}
	if nowFn == nil {
		nowFn = time.Now
	}
	return &CaptionCache{
		ttl:     ttl,
		entries: make(map[string]captionCacheEntry),
		now:     nowFn,
	}
}

func captionCacheKey(platform, videoID string) string {
	return captionCacheKeyPrefix + platform + ":" + videoID
}

// Get retrieves cached caption tracks for platform+videoID if present and unexpired.
func (c *CaptionCache) Get(ctx context.Context, platform, videoID string) ([]CaptionTrack, bool) {
	if c == nil || platform == "" || videoID == "" {
		return nil, false
	}
	key := captionCacheKey(platform, videoID)
	if common.RedisEnabled && common.RDB != nil {
		raw, err := common.RDB.Get(ctx, key).Result()
		if err == nil && raw != "" {
			var tracks []CaptionTrack
			if common.UnmarshalJsonStr(raw, &tracks) == nil && len(tracks) > 0 {
				return tracks, true
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || c.now().After(entry.expires) {
		delete(c.entries, key)
		return nil, false
	}
	cloned := make([]CaptionTrack, len(entry.tracks))
	copy(cloned, entry.tracks)
	return cloned, true
}

// Set stores caption tracks with a bounded short TTL.
func (c *CaptionCache) Set(ctx context.Context, platform, videoID string, tracks []CaptionTrack) {
	if c == nil || platform == "" || videoID == "" || len(tracks) == 0 {
		return
	}
	key := captionCacheKey(platform, videoID)
	if common.RedisEnabled && common.RDB != nil {
		if encoded, err := common.Marshal(tracks); err == nil {
			_ = common.RDB.Set(ctx, key, string(encoded), c.ttl).Err()
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= maxCaptionCacheEntries {
		for k, entry := range c.entries {
			if now.After(entry.expires) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxCaptionCacheEntries {
			c.entries = make(map[string]captionCacheEntry)
		}
	}
	cloned := make([]CaptionTrack, len(tracks))
	copy(cloned, tracks)
	c.entries[key] = captionCacheEntry{
		tracks:  cloned,
		expires: now.Add(c.ttl),
	}
}
