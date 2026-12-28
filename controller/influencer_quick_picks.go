package controller

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/gin-gonic/gin"
)

const (
	stylingQuickPicksGlobalTTL        = time.Hour
	stylingQuickPicksPersonalTTL      = 5 * time.Minute
	stylingQuickPicksPersonalMaxUsers = 2000
	stylingQuickPicksGlobalScanLimit  = 5000
	stylingQuickPicksUserScanLimit    = 200
)

type cachedQuickPickRanking struct {
	expiresAt time.Time
	rankings  map[string][]string
}

var (
	stylingQuickPicksMu             sync.Mutex
	stylingQuickPicksGlobalCache    cachedQuickPickRanking
	stylingQuickPicksPersonalCaches = make(map[int]cachedQuickPickRanking)
)

func resetStylingQuickPicksCacheForTest() {
	stylingQuickPicksMu.Lock()
	defer stylingQuickPicksMu.Unlock()
	stylingQuickPicksGlobalCache = cachedQuickPickRanking{}
	clear(stylingQuickPicksPersonalCaches)
}

func invalidateUserStylingQuickPicks(userID int) {
	if userID <= 0 {
		return
	}
	stylingQuickPicksMu.Lock()
	defer stylingQuickPicksMu.Unlock()
	delete(stylingQuickPicksPersonalCaches, userID)
}

func extractStylingQuickPickEvents(rows []model.Task) []referencetemplates.StylingQuickPickEvent {
	events := make([]referencetemplates.StylingQuickPickEvent, 0, len(rows))
	for _, row := range rows {
		raw := strings.TrimSpace(row.Properties.Input)
		if raw == "" {
			continue
		}
		var meta influencerTaskMeta
		if err := common.UnmarshalJsonStr(raw, &meta); err != nil {
			continue
		}
		if meta.Kind != influencerTaskKindStyling {
			continue
		}
		createdAt := time.Unix(row.CreatedAt, 0)
		seen := make(map[string]struct{}, len(meta.References)+1)
		for _, ref := range meta.References {
			tplID := strings.TrimSpace(ref.TemplateID)
			slot := referencetemplates.NormalizeQuickPickSlot(ref.Slot, tplID)
			if tplID == "" || slot == "" {
				continue
			}
			key := slot + "\x00" + tplID
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			events = append(events, referencetemplates.StylingQuickPickEvent{
				UserID:    row.UserId,
				Slot:      slot,
				ItemID:    tplID,
				CreatedAt: createdAt,
			})
		}
		if stylePicks := meta.Selection["style"]; slices.Contains(stylePicks, "smartphone_candid") {
			events = append(events, referencetemplates.StylingQuickPickEvent{
				UserID:    row.UserId,
				Slot:      string(referencetemplates.SlotStyle),
				ItemID:    "smartphone_candid",
				CreatedAt: createdAt,
			})
		}
	}
	return events
}

func loadGlobalStylingQuickPicks(ctx context.Context, now time.Time) map[string][]string {
	stylingQuickPicksMu.Lock()
	if now.Before(stylingQuickPicksGlobalCache.expiresAt) && stylingQuickPicksGlobalCache.rankings != nil {
		cached := stylingQuickPicksGlobalCache.rankings
		stylingQuickPicksMu.Unlock()
		return cached
	}
	stylingQuickPicksMu.Unlock()

	if model.DB == nil {
		return nil
	}
	cutoff := now.Add(-referencetemplates.StylingQuickPicksLookbackWindow).Unix()
	var rows []model.Task
	err := model.DB.WithContext(ctx).
		Select("user_id", "created_at", "properties").
		Where("action = ? AND status <> ? AND created_at >= ?", ActionInfluencerSheet, model.TaskStatusFailure, cutoff).
		Order("created_at DESC").
		Limit(stylingQuickPicksGlobalScanLimit).
		Find(&rows).Error
	if err != nil {
		return nil
	}
	ranked := referencetemplates.RankGlobalQuickPicks(extractStylingQuickPickEvents(rows), now)
	stylingQuickPicksMu.Lock()
	stylingQuickPicksGlobalCache = cachedQuickPickRanking{
		expiresAt: now.Add(stylingQuickPicksGlobalTTL),
		rankings:  ranked,
	}
	stylingQuickPicksMu.Unlock()
	return ranked
}

func loadPersonalStylingQuickPicks(ctx context.Context, userID int, now time.Time) map[string][]string {
	if userID <= 0 {
		return nil
	}
	stylingQuickPicksMu.Lock()
	if cached, ok := stylingQuickPicksPersonalCaches[userID]; ok && now.Before(cached.expiresAt) {
		stylingQuickPicksMu.Unlock()
		return cached.rankings
	}
	stylingQuickPicksMu.Unlock()

	if model.DB == nil {
		return nil
	}
	cutoff := now.Add(-referencetemplates.StylingQuickPicksLookbackWindow).Unix()
	var rows []model.Task
	err := model.DB.WithContext(ctx).
		Select("user_id", "created_at", "properties").
		Where("user_id = ? AND action = ? AND status <> ? AND created_at >= ?", userID, ActionInfluencerSheet, model.TaskStatusFailure, cutoff).
		Order("created_at DESC").
		Limit(stylingQuickPicksUserScanLimit).
		Find(&rows).Error
	if err != nil {
		return nil
	}
	ranked := referencetemplates.RankPersonalQuickPicks(extractStylingQuickPickEvents(rows), now)
	stylingQuickPicksMu.Lock()
	if len(stylingQuickPicksPersonalCaches) >= stylingQuickPicksPersonalMaxUsers {
		clear(stylingQuickPicksPersonalCaches)
	}
	stylingQuickPicksPersonalCaches[userID] = cachedQuickPickRanking{
		expiresAt: now.Add(stylingQuickPicksPersonalTTL),
		rankings:  ranked,
	}
	stylingQuickPicksMu.Unlock()
	return ranked
}

// GetInfluencerStylingQuickPicks returns up to 8 visible quick-pick cards per styling category,
// combining the signed-in user's recent submissions, site-wide 30-day popularity, and curated fallback.
func GetInfluencerStylingQuickPicks(c *gin.Context) {
	surface := strings.TrimSpace(c.DefaultQuery("surface", "web"))
	if !slices.Contains([]string{"web", "app", "desktop", "cli"}, surface) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported surface")
		return
	}
	catalog, err := referencetemplates.CurrentCatalog(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"data": referencetemplates.StylingQuickPickSnapshot{
				Limit: referencetemplates.StylingQuickPicksLimit,
				Slots: map[string][]referencetemplates.StylingQuickPick{},
			},
		})
		return
	}
	view := catalog.Surface(surface)
	if view == nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported surface")
		return
	}
	now := time.Now()
	global := loadGlobalStylingQuickPicks(c.Request.Context(), now)
	personal := loadPersonalStylingQuickPicks(c.Request.Context(), c.GetInt("id"), now)
	snapshot := referencetemplates.BuildStylingQuickPicks(view, personal, global, referencetemplates.StylingQuickPicksLimit)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    snapshot,
	})
}
