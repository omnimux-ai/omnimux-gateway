package model

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/service/influencer"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// fork: influencer-template-search — SQLite / MySQL >= 5.7.8 / PostgreSQL >= 9.6 compatible tables.
// JSON payloads use TEXT serialized via common.Marshal/common.UnmarshalJsonStr.
// No boolean default tags are used so GORM AutoMigrate stays idempotent across dialects.

// InfluencerSearchQueryEvent records one submitted template search query for hot-keyword
// aggregation and demand-driven collection scheduling.
type InfluencerSearchQueryEvent struct {
	ID              int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	Surface         string `json:"surface" gorm:"type:varchar(16);not null;index:idx_isqe_surface_created,priority:1;index:idx_isqe_surface_norm,priority:1"`
	UserID          int    `json:"user_id" gorm:"not null;index"`
	ActorHash       string `json:"actor_hash" gorm:"type:varchar(64);not null;index:idx_isqe_actor_created,priority:1"`
	NormalizedQuery string `json:"normalized_query" gorm:"type:varchar(96);not null;index:idx_isqe_surface_norm,priority:2"`
	DisplayQuery    string `json:"display_query" gorm:"type:varchar(96);not null"`
	Source          string `json:"source" gorm:"type:varchar(24);not null"`
	ResultCount     int    `json:"result_count" gorm:"not null"`
	WomenOnlySafe   bool   `json:"women_only_safe" gorm:"not null"`
	CreatedAt       int64  `json:"created_at" gorm:"not null;index:idx_isqe_surface_created,priority:2;index:idx_isqe_actor_created,priority:2"`
}

func (InfluencerSearchQueryEvent) TableName() string { return "influencer_search_query_events" }

// InfluencerSearchCrawlTarget stores one active women-only user search demand target
// consumed by scheduled template collection.
type InfluencerSearchCrawlTarget struct {
	QueryID             string  `json:"query_id" gorm:"type:varchar(64);primaryKey"`
	Surface             string  `json:"surface" gorm:"type:varchar(16);not null;uniqueIndex:idx_isct_surface_norm,priority:1;index:idx_isct_surface_status,priority:1"`
	NormalizedQuery     string  `json:"normalized_query" gorm:"type:varchar(96);not null;uniqueIndex:idx_isct_surface_norm,priority:2"`
	DisplayQuery        string  `json:"display_query" gorm:"type:varchar(96);not null"`
	Priority            string  `json:"priority" gorm:"type:varchar(32);not null;index"`
	DemandScore         float64 `json:"demand_score" gorm:"not null;index"`
	SearchCount14d      int     `json:"search_count_14d" gorm:"column:search_count_14d;not null"`
	UniqueActors14d     int     `json:"unique_actors_14d" gorm:"column:unique_actors_14d;not null"`
	MinResultCount      int     `json:"min_result_count" gorm:"not null"`
	ZeroResultCount     int     `json:"zero_result_count" gorm:"not null"`
	TargetPlatformsJSON string  `json:"target_platforms_json" gorm:"type:text;not null"`
	TargetUserIDsJSON   string  `json:"target_user_ids_json" gorm:"type:text;not null"`
	TargetCount         int     `json:"target_count" gorm:"not null"`
	CollectedCount      int     `json:"collected_count" gorm:"not null"`
	Status              string  `json:"status" gorm:"type:varchar(32);not null;index:idx_isct_surface_status,priority:2"`
	LastSearchedAt      int64   `json:"last_searched_at" gorm:"not null"`
	ExpiresAt           int64   `json:"expires_at" gorm:"not null;index"`
	CreatedAt           int64   `json:"created_at" gorm:"not null"`
	UpdatedAt           int64   `json:"updated_at" gorm:"not null"`
}

func (InfluencerSearchCrawlTarget) TableName() string { return "influencer_search_crawl_targets" }

// InfluencerSearchRecordInput captures one validated search submission.
type InfluencerSearchRecordInput struct {
	Surface           string
	EventSurface      string
	UserID            int
	ActorHash         string
	DisplayQuery      string
	NormalizedQuery   string
	Source            string
	ResultCount       int
	AllowReopenOnZero bool
	WomenOnlySafe     bool
	DailyCap          int
	TTLHours          int
	TargetCount       int
	Now               time.Time
}

// InfluencerSearchRecordResult summarizes event persistence and crawl queueing outcome.
type InfluencerSearchRecordResult struct {
	Recorded        bool   `json:"recorded"`
	DuplicateToday  bool   `json:"duplicate_today"`
	QueuedForCrawl  bool   `json:"queued_for_crawl"`
	Capped          bool   `json:"capped"`
	QueryID         string `json:"query_id,omitempty"`
	Priority        string `json:"priority,omitempty"`
	DisplayQuery    string `json:"display_query"`
	NormalizedQuery string `json:"normalized_query"`
}

// InfluencerSearchCrawlRecomputeOptions configures 14d search-demand aggregation.
type InfluencerSearchCrawlRecomputeOptions struct {
	TTLHours    int
	TargetCount int
}

// InfluencerSearchCrawlRecomputeSummary summarizes one search crawl recomputation pass.
type InfluencerSearchCrawlRecomputeSummary struct {
	ExpiredTargets int64 `json:"expired_targets"`
	ActiveTargets  int   `json:"active_targets"`
	ZeroResultP0   int   `json:"zero_result_p0"`
}

func searchPriorityRank(priority string) int {
	switch priority {
	case influencer.SearchCrawlPriorityP0ZeroResult:
		return 0
	case influencer.SearchCrawlPriorityP1HighDemand:
		return 1
	default:
		return 2
	}
}

func appendUniqueTargetUserID(rawJSON string, userID int) string {
	if userID <= 0 {
		if strings.TrimSpace(rawJSON) == "" {
			return "[]"
		}
		return rawJSON
	}
	ids := DecodeIntSliceJSON(rawJSON)
	if slices.Contains(ids, userID) {
		return EncodeIntSliceJSON(ids)
	}
	ids = append(ids, userID)
	if len(ids) > influencer.MaxSearchTargetUserIDs {
		ids = ids[len(ids)-influencer.MaxSearchTargetUserIDs:]
	}
	return EncodeIntSliceJSON(ids)
}

// RecordInfluencerSearchQuery persists a women-only search event inside a transaction,
// enforcing per-actor same-day deduplication and the UTC+8 daily distinct-query cap,
// then upserting the query into influencer_search_crawl_targets.
func RecordInfluencerSearchQuery(ctx context.Context, in InfluencerSearchRecordInput) (InfluencerSearchRecordResult, error) {
	result := InfluencerSearchRecordResult{
		DisplayQuery:    truncateRunes(in.DisplayQuery, 96),
		NormalizedQuery: truncateRunes(strings.ToLower(in.NormalizedQuery), 96),
	}
	if DB == nil || result.NormalizedQuery == "" || strings.TrimSpace(in.ActorHash) == "" {
		return result, nil
	}
	// Rejected non-female/URL/short queries never consume daily quota or pollute event tables.
	if !in.WomenOnlySafe {
		return result, nil
	}
	surface := strings.ToLower(strings.TrimSpace(in.Surface))
	if surface != influencer.FeedSurfaceWeb {
		surface = influencer.FeedSurfaceApp
	}
	eventSurface := strings.ToLower(strings.TrimSpace(in.EventSurface))
	if eventSurface != influencer.FeedSurfaceWeb && eventSurface != influencer.FeedSurfaceApp {
		eventSurface = surface
	}
	eventSurfaces := influencerSharedEventSurfaces(surface)
	now := in.Now
	if now.IsZero() {
		now = time.Now()
	}
	nowSec := now.Unix()
	dailyCap := in.DailyCap
	if dailyCap <= 0 {
		dailyCap = influencer.DefaultSearchQueryDailyActorCap
	}
	ttlHours := in.TTLHours
	if ttlHours <= 0 {
		ttlHours = influencer.DefaultSearchQueryTTLHours
	}
	targetCount := in.TargetCount
	if targetCount <= 0 {
		targetCount = influencer.DefaultSearchCrawlTargetCount
	}
	resCount := max(0, in.ResultCount)
	source := truncateRunes(strings.ToLower(strings.TrimSpace(in.Source)), 24)
	if source == "" {
		source = "input"
	}
	actorHash := truncateRunes(strings.TrimSpace(in.ActorHash), 64)
	dayStart := InfluencerDayStartUTC8(now)
	windowStart := nowSec - 14*24*3600
	queryID := influencer.ComputeSearchCrawlQueryID(surface, result.NormalizedQuery)
	platformsJSON := EncodeStringSliceJSON(influencer.DefaultSearchTargetPlatforms(result.NormalizedQuery))
	expiresAt := nowSec + int64(ttlHours)*3600

	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Seed and lock the user's profile row so concurrent writes for a brand-new user
		// serialize on PostgreSQL and MySQL (anonymous callers have no profile row lock).
		if in.UserID > 0 {
			seedProfile := InfluencerUserProfile{UserID: in.UserID, UpdatedAt: nowSec}
			normalizeInfluencerUserProfileDefaults(&seedProfile)
			if err := tx.Clauses(clause.OnConflict{
				Columns:   []clause.Column{{Name: "user_id"}},
				DoNothing: true,
			}).Create(&seedProfile).Error; err != nil {
				return err
			}
			var lockProfile InfluencerUserProfile
			if err := lockForUpdate(tx).Select("user_id").Where("user_id = ?", in.UserID).First(&lockProfile).Error; err != nil {
				return err
			}
		}

		var todayEvents []struct {
			Surface         string
			NormalizedQuery string
		}
		if err := tx.Model(&InfluencerSearchQueryEvent{}).
			Select("surface", "normalized_query").
			Where("actor_hash = ? AND created_at >= ?", actorHash, dayStart).
			Find(&todayEvents).Error; err != nil {
			return err
		}
		distinctQueries := make(map[string]struct{}, len(todayEvents))
		for _, row := range todayEvents {
			if slices.Contains(eventSurfaces, row.Surface) && row.NormalizedQuery == result.NormalizedQuery {
				result.DuplicateToday = true
				result.QueryID = queryID
				return nil
			}
			distinctQueries[row.NormalizedQuery] = struct{}{}
		}
		if len(distinctQueries) >= dailyCap {
			result.Capped = true
			return nil
		}

		ev := InfluencerSearchQueryEvent{
			Surface:         eventSurface,
			UserID:          max(0, in.UserID),
			ActorHash:       actorHash,
			NormalizedQuery: result.NormalizedQuery,
			DisplayQuery:    result.DisplayQuery,
			Source:          source,
			ResultCount:     resCount,
			WomenOnlySafe:   true,
			CreatedAt:       nowSec,
		}
		if err := tx.Create(&ev).Error; err != nil {
			return err
		}
		result.Recorded = true

		var windowEvents []InfluencerSearchQueryEvent
		if err := tx.Select("actor_hash", "result_count").
			Where("surface IN ? AND normalized_query = ? AND women_only_safe = ? AND created_at >= ?", eventSurfaces, result.NormalizedQuery, true, windowStart).
			Order("id DESC").
			Limit(1000).
			Find(&windowEvents).Error; err != nil {
			return err
		}
		actors := make(map[string]bool, len(windowEvents))
		searchCount := len(windowEvents)
		minResult := resCount
		zeroCount := 0
		for _, row := range windowEvents {
			if row.ActorHash != "" {
				actors[row.ActorHash] = true
			}
			if row.ResultCount < minResult {
				minResult = row.ResultCount
			}
			if row.ResultCount == 0 {
				zeroCount++
			}
		}
		if searchCount == 0 {
			searchCount = 1
			actors[actorHash] = true
			if resCount == 0 {
				zeroCount = 1
			}
		}
		uniqueActors := len(actors)
		priority, demandScore := influencer.ClassifySearchCrawlPriority(uniqueActors, searchCount, minResult)

		seed := InfluencerSearchCrawlTarget{
			QueryID:             queryID,
			Surface:             surface,
			NormalizedQuery:     result.NormalizedQuery,
			DisplayQuery:        result.DisplayQuery,
			Priority:            priority,
			DemandScore:         demandScore,
			SearchCount14d:      searchCount,
			UniqueActors14d:     uniqueActors,
			MinResultCount:      minResult,
			ZeroResultCount:     zeroCount,
			TargetPlatformsJSON: platformsJSON,
			TargetUserIDsJSON:   appendUniqueTargetUserID("[]", in.UserID),
			TargetCount:         targetCount,
			CollectedCount:      0,
			Status:              influencer.SearchCrawlStatusPending,
			LastSearchedAt:      nowSec,
			ExpiresAt:           expiresAt,
			CreatedAt:           nowSec,
			UpdatedAt:           nowSec,
		}
		createRes := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "query_id"}},
			DoNothing: true,
		}).Create(&seed)
		if createRes.Error != nil {
			return createRes.Error
		}
		if createRes.RowsAffected == 1 {
			result.QueuedForCrawl = true
			result.QueryID = queryID
			result.Priority = priority
			return nil
		}

		var existing InfluencerSearchCrawlTarget
		if err := lockForUpdate(tx).Where("query_id = ? AND surface = ?", queryID, surface).First(&existing).Error; err != nil {
			return err
		}
		nextStatus := existing.Status
		nextCollected := existing.CollectedCount
		if existing.Status == influencer.SearchCrawlStatusExpired ||
			(existing.Status == influencer.SearchCrawlStatusFulfilled && in.AllowReopenOnZero && resCount == 0) {
			nextStatus = influencer.SearchCrawlStatusPending
			nextCollected = 0
		}
		if err := tx.Model(&InfluencerSearchCrawlTarget{}).
			Where("query_id = ? AND surface = ?", queryID, surface).
			Updates(map[string]any{
				"display_query":         result.DisplayQuery,
				"priority":              priority,
				"demand_score":          demandScore,
				"search_count_14d":      searchCount,
				"unique_actors_14d":     uniqueActors,
				"min_result_count":      minResult,
				"zero_result_count":     zeroCount,
				"target_platforms_json": platformsJSON,
				"target_user_ids_json":  appendUniqueTargetUserID(existing.TargetUserIDsJSON, in.UserID),
				"collected_count":       nextCollected,
				"status":                nextStatus,
				"last_searched_at":      max(existing.LastSearchedAt, nowSec),
				"expires_at":            max(existing.ExpiresAt, expiresAt),
				"updated_at":            nowSec,
			}).Error; err != nil {
			return err
		}
		result.QueuedForCrawl = nextStatus == influencer.SearchCrawlStatusPending
		result.QueryID = queryID
		result.Priority = priority
		return nil
	})
	if err != nil {
		return result, err
	}
	return result, nil
}

// ListHotInfluencerSearchQueries aggregates recent women-only search events in Go for cross-DB compatibility.
func ListHotInfluencerSearchQueries(ctx context.Context, surface string, nowSec int64, limit int) ([]influencer.SearchHotCandidate, error) {
	if DB == nil {
		return nil, nil
	}
	if surface != influencer.FeedSurfaceWeb {
		surface = influencer.FeedSurfaceApp
	}
	if nowSec <= 0 {
		nowSec = time.Now().Unix()
	}
	if limit <= 0 {
		limit = influencer.DefaultHotSearchLimit
	}
	windowStart := nowSec - 14*24*3600
	var events []InfluencerSearchQueryEvent
	if err := DB.WithContext(ctx).
		Select("normalized_query", "display_query", "actor_hash", "created_at").
		Where("surface IN ? AND women_only_safe = ? AND created_at >= ?", influencerSharedEventSurfaces(surface), true, windowStart).
		Order("id DESC").
		Limit(5000).
		Find(&events).Error; err != nil {
		return nil, err
	}

	type agg struct {
		display string
		actors  map[string]bool
		count   int
		lastAt  int64
	}
	grouped := make(map[string]*agg)
	for _, ev := range events {
		norm := strings.ToLower(strings.TrimSpace(ev.NormalizedQuery))
		if norm == "" {
			continue
		}
		a, ok := grouped[norm]
		if !ok {
			a = &agg{
				display: ev.DisplayQuery,
				actors:  map[string]bool{},
				lastAt:  ev.CreatedAt,
			}
			grouped[norm] = a
		}
		a.count++
		if ev.ActorHash != "" {
			a.actors[ev.ActorHash] = true
		}
		if ev.CreatedAt > a.lastAt {
			a.lastAt = ev.CreatedAt
			a.display = ev.DisplayQuery
		}
	}

	out := make([]influencer.SearchHotCandidate, 0, len(grouped))
	for norm, a := range grouped {
		out = append(out, influencer.SearchHotCandidate{
			NormalizedQuery: norm,
			DisplayQuery:    a.display,
			SearchCount:     a.count,
			UniqueActors:    len(a.actors),
			LastSearchedAt:  a.lastAt,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].UniqueActors != out[j].UniqueActors {
			return out[i].UniqueActors > out[j].UniqueActors
		}
		if out[i].SearchCount != out[j].SearchCount {
			return out[i].SearchCount > out[j].SearchCount
		}
		return out[i].LastSearchedAt > out[j].LastSearchedAt
	})
	maxCandidates := max(limit*3, 30)
	if len(out) > maxCandidates {
		out = out[:maxCandidates]
	}
	return out, nil
}

// RecomputeInfluencerSearchCrawlTargets expires stale pending targets and recomputes 14d metrics
// transactionally per target without rolling back fulfilled states or concurrent inserts.
func RecomputeInfluencerSearchCrawlTargets(ctx context.Context, surface string, nowSec int64, opts InfluencerSearchCrawlRecomputeOptions) (InfluencerSearchCrawlRecomputeSummary, error) {
	var summary InfluencerSearchCrawlRecomputeSummary
	if DB == nil {
		return summary, nil
	}
	if surface != influencer.FeedSurfaceWeb {
		surface = influencer.FeedSurfaceApp
	}
	if nowSec <= 0 {
		nowSec = time.Now().Unix()
	}
	ttlHours := opts.TTLHours
	if ttlHours <= 0 {
		ttlHours = influencer.DefaultSearchQueryTTLHours
	}
	targetCount := opts.TargetCount
	if targetCount <= 0 {
		targetCount = influencer.DefaultSearchCrawlTargetCount
	}

	expRes := DB.WithContext(ctx).Model(&InfluencerSearchCrawlTarget{}).
		Where("surface = ? AND status = ? AND expires_at > 0 AND expires_at <= ?", surface, influencer.SearchCrawlStatusPending, nowSec).
		Updates(map[string]any{
			"status":     influencer.SearchCrawlStatusExpired,
			"updated_at": nowSec,
		})
	if expRes.Error != nil {
		return summary, expRes.Error
	}
	summary.ExpiredTargets = expRes.RowsAffected

	windowStart := nowSec - 14*24*3600
	var events []InfluencerSearchQueryEvent
	if err := DB.WithContext(ctx).
		Select("normalized_query", "display_query", "actor_hash", "user_id", "result_count", "created_at").
		Where("surface IN ? AND women_only_safe = ? AND created_at >= ?", influencerSharedEventSurfaces(surface), true, windowStart).
		Order("id DESC").
		Limit(5000).
		Find(&events).Error; err != nil {
		return summary, err
	}

	type bucket struct {
		display   string
		actors    map[string]bool
		userIDs   []int
		count     int
		minResult int
		zeroCount int
		lastAt    int64
	}
	grouped := make(map[string]*bucket)
	for _, ev := range events {
		display, norm, safe, _ := influencer.EvaluateSearchQuerySafety(ev.DisplayQuery)
		if !safe || norm == "" {
			continue
		}
		b, ok := grouped[norm]
		if !ok {
			b = &bucket{
				display:   display,
				actors:    map[string]bool{},
				minResult: ev.ResultCount,
				lastAt:    ev.CreatedAt,
			}
			grouped[norm] = b
		}
		b.count++
		if ev.ActorHash != "" {
			b.actors[ev.ActorHash] = true
		}
		if ev.UserID > 0 && !slices.Contains(b.userIDs, ev.UserID) && len(b.userIDs) < influencer.MaxSearchTargetUserIDs {
			b.userIDs = append(b.userIDs, ev.UserID)
		}
		if ev.ResultCount < b.minResult {
			b.minResult = ev.ResultCount
		}
		if ev.ResultCount == 0 {
			b.zeroCount++
		}
		if ev.CreatedAt > b.lastAt {
			b.lastAt = ev.CreatedAt
			b.display = display
		}
	}

	for norm, b := range grouped {
		queryID := influencer.ComputeSearchCrawlQueryID(surface, norm)
		priority, score := influencer.ClassifySearchCrawlPriority(len(b.actors), b.count, b.minResult)
		platformsJSON := EncodeStringSliceJSON(influencer.DefaultSearchTargetPlatforms(norm))
		expiresAt := b.lastAt + int64(ttlHours)*3600

		isActive := false
		isP0 := false
		err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			seed := InfluencerSearchCrawlTarget{
				QueryID:             queryID,
				Surface:             surface,
				NormalizedQuery:     norm,
				DisplayQuery:        b.display,
				Priority:            priority,
				DemandScore:         score,
				SearchCount14d:      b.count,
				UniqueActors14d:     len(b.actors),
				MinResultCount:      b.minResult,
				ZeroResultCount:     b.zeroCount,
				TargetPlatformsJSON: platformsJSON,
				TargetUserIDsJSON:   EncodeIntSliceJSON(b.userIDs),
				TargetCount:         targetCount,
				CollectedCount:      0,
				Status:              influencer.SearchCrawlStatusPending,
				LastSearchedAt:      b.lastAt,
				ExpiresAt:           expiresAt,
				CreatedAt:           nowSec,
				UpdatedAt:           nowSec,
			}
			if expiresAt > nowSec {
				createRes := tx.Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "query_id"}},
					DoNothing: true,
				}).Create(&seed)
				if createRes.Error != nil {
					return createRes.Error
				}
				if createRes.RowsAffected == 1 {
					isActive = true
					isP0 = priority == influencer.SearchCrawlPriorityP0ZeroResult
					return nil
				}
			}

			var existing InfluencerSearchCrawlTarget
			findErr := lockForUpdate(tx).Where("query_id = ? AND surface = ?", queryID, surface).First(&existing).Error
			if errors.Is(findErr, gorm.ErrRecordNotFound) {
				return nil
			}
			if findErr != nil {
				return findErr
			}
			nextStatus := existing.Status
			nextExpires := max(existing.ExpiresAt, expiresAt)
			if nextExpires <= nowSec && existing.Status == influencer.SearchCrawlStatusPending {
				nextStatus = influencer.SearchCrawlStatusExpired
			}
			if err := tx.Model(&InfluencerSearchCrawlTarget{}).
				Where("query_id = ? AND surface = ?", queryID, surface).
				Updates(map[string]any{
					"display_query":         b.display,
					"priority":              priority,
					"demand_score":          score,
					"search_count_14d":      b.count,
					"unique_actors_14d":     len(b.actors),
					"min_result_count":      b.minResult,
					"zero_result_count":     b.zeroCount,
					"target_platforms_json": platformsJSON,
					"status":                nextStatus,
					"last_searched_at":      max(existing.LastSearchedAt, b.lastAt),
					"expires_at":            nextExpires,
					"updated_at":            nowSec,
				}).Error; err != nil {
				return err
			}
			isActive = nextStatus == influencer.SearchCrawlStatusPending
			isP0 = isActive && priority == influencer.SearchCrawlPriorityP0ZeroResult
			return nil
		})
		if err != nil {
			return summary, err
		}
		if isActive {
			summary.ActiveTargets++
			if isP0 {
				summary.ZeroResultP0++
			}
		}
	}
	return summary, nil
}

// ListActiveSearchCrawlTargets returns active pending search-driven crawl targets ordered by priority
// directly in SQL so P0 zero/low-result terms are never truncated behind higher-count P1 terms.
func ListActiveSearchCrawlTargets(ctx context.Context, surface string, nowSec int64, limit int) ([]InfluencerSearchCrawlTarget, error) {
	if DB == nil {
		return []InfluencerSearchCrawlTarget{}, nil
	}
	if surface != influencer.FeedSurfaceWeb {
		surface = influencer.FeedSurfaceApp
	}
	if nowSec <= 0 {
		nowSec = time.Now().Unix()
	}
	if limit <= 0 {
		limit = influencer.DefaultSearchCrawlMaxTargets
	}
	var rows []InfluencerSearchCrawlTarget
	if err := DB.WithContext(ctx).
		Where("surface = ? AND status = ? AND expires_at > ?", surface, influencer.SearchCrawlStatusPending, nowSec).
		Order("CASE priority WHEN 'P0_ZERO_RESULT' THEN 0 WHEN 'P1_HIGH_DEMAND' THEN 1 ELSE 2 END ASC, demand_score DESC, last_searched_at DESC, query_id ASC").
		Limit(limit).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool {
		pi := searchPriorityRank(rows[i].Priority)
		pj := searchPriorityRank(rows[j].Priority)
		if pi != pj {
			return pi < pj
		}
		if rows[i].DemandScore != rows[j].DemandScore {
			return rows[i].DemandScore > rows[j].DemandScore
		}
		if rows[i].LastSearchedAt != rows[j].LastSearchedAt {
			return rows[i].LastSearchedAt > rows[j].LastSearchedAt
		}
		return rows[i].QueryID < rows[j].QueryID
	})
	return rows, nil
}
