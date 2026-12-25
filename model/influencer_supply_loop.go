package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service/influencer"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// fork: influencer-rec-m5 — SQLite / MySQL >= 5.7.8 / PostgreSQL >= 9.6 compatible tables.
// JSON payloads use TEXT serialized through common.Marshal/common.UnmarshalJsonStr.
// No boolean default tags are used so GORM AutoMigrate stays idempotent across dialects.
// Channel B (private_remake_task) rows strip canonical_url, source_creator_key, and title before persistence.

const (
	InfluencerSupplyCircuitBreakersOptionKey = "InfluencerSupplyCircuitBreakers"
)

// InfluencerImportVideoAnalysis caches deduplicated L1/L2 tagging results keyed by media_fingerprint.
type InfluencerImportVideoAnalysis struct {
	MediaFingerprint    string  `json:"media_fingerprint" gorm:"type:varchar(128);primaryKey"`
	SourceChannel       string  `json:"source_channel" gorm:"type:varchar(32);not null;index"`
	Platform            string  `json:"platform" gorm:"type:varchar(32);not null;index"`
	CanonicalURL        string  `json:"canonical_url" gorm:"type:varchar(512);not null"`
	SourceCreatorKey    string  `json:"source_creator_key" gorm:"type:varchar(191);not null;index"`
	Title               string  `json:"title" gorm:"type:varchar(255);not null"`
	AnalysisStage       string  `json:"analysis_stage" gorm:"type:varchar(32);not null;index"`
	IsFemaleSolo        bool    `json:"is_female_solo" gorm:"not null;index"`
	ActionTypesJSON     string  `json:"action_types_json" gorm:"type:text;not null"`
	AestheticStylesJSON string  `json:"aesthetic_styles_json" gorm:"type:text;not null"`
	OutfitTagsJSON      string  `json:"outfit_tags_json" gorm:"type:text;not null"`
	SceneTagsJSON       string  `json:"scene_tags_json" gorm:"type:text;not null"`
	UseCasesJSON        string  `json:"use_cases_json" gorm:"type:text;not null"`
	Framing             string  `json:"framing" gorm:"type:varchar(32);not null"`
	MotionIntensity     string  `json:"motion_intensity" gorm:"type:varchar(32);not null"`
	DurationBucket      string  `json:"duration_bucket" gorm:"type:varchar(32);not null"`
	DurationSec         int     `json:"duration_sec" gorm:"not null"`
	RemakeFeasibility   float64 `json:"remake_feasibility" gorm:"not null"`
	Confidence          float64 `json:"confidence" gorm:"not null"`
	AnalyzedAt          int64   `json:"analyzed_at" gorm:"not null;index"`
	UpdatedAt           int64   `json:"updated_at" gorm:"not null"`
}

func (InfluencerImportVideoAnalysis) TableName() string { return "influencer_import_video_analysis" }

// InfluencerUserImportLink tracks one user's imported video link or opted-in private remake clip.
type InfluencerUserImportLink struct {
	ID                    int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID                int    `json:"user_id" gorm:"not null;index:idx_iuil_user_created,priority:1"`
	ImportID              string `json:"import_id" gorm:"type:varchar(64);not null;uniqueIndex:idx_iuil_import_id"`
	TaskID                string `json:"task_id" gorm:"type:varchar(128);not null;index"`
	MediaFingerprint      string `json:"media_fingerprint" gorm:"type:varchar(128);not null;index:idx_iuil_fp_analyzed,priority:1"`
	SourceChannel         string `json:"source_channel" gorm:"type:varchar(32);not null;index"`
	Platform              string `json:"platform" gorm:"type:varchar(32);not null;index"`
	CanonicalURL          string `json:"canonical_url" gorm:"type:varchar(512);not null"`
	SourceCreatorKey      string `json:"source_creator_key" gorm:"type:varchar(191);not null;index"`
	Title                 string `json:"title" gorm:"type:varchar(255);not null"`
	DurationSec           int    `json:"duration_sec" gorm:"not null"`
	ConvertedToRemake     bool   `json:"converted_to_remake" gorm:"not null;index"`
	TelemetryOptOut       bool   `json:"telemetry_opt_out" gorm:"not null;index"`
	ConsumedUncachedQuota bool   `json:"consumed_uncached_quota" gorm:"column:consumed_uncached_quota;not null"`
	AnalyzedAt            int64  `json:"analyzed_at" gorm:"not null;index:idx_iuil_fp_analyzed,priority:2"`
	CreatedAt             int64  `json:"created_at" gorm:"not null;index:idx_iuil_user_created,priority:2"`
}

func (InfluencerUserImportLink) TableName() string { return "influencer_user_import_links" }

// InfluencerCrawlGapDirective stores anonymized 72h TTL acquisition directives from unmet demand.
type InfluencerCrawlGapDirective struct {
	DirectiveID         string  `json:"directive_id" gorm:"type:varchar(64);primaryKey"`
	Surface             string  `json:"surface" gorm:"type:varchar(16);not null;index:idx_icgd_surface_status,priority:1"`
	TagBucket           string  `json:"tag_bucket" gorm:"type:varchar(96);not null;index"`
	ActionType          string  `json:"action_type" gorm:"type:varchar(64);not null"`
	AestheticStyle      string  `json:"aesthetic_style" gorm:"type:varchar(64);not null"`
	Priority            string  `json:"priority" gorm:"type:varchar(32);not null;index"`
	GapScore            float64 `json:"gap_score" gorm:"not null;index"`
	UniqueUsers7d       int     `json:"unique_users_7d" gorm:"column:unique_users_7d;not null"`
	ImportCount7d       int     `json:"import_count_7d" gorm:"column:import_count_7d;not null"`
	RemakeCount7d       int     `json:"remake_count_7d" gorm:"column:remake_count_7d;not null"`
	ActiveSupplyCount   int     `json:"active_supply_count" gorm:"not null"`
	TargetPlatformsJSON string  `json:"target_platforms_json" gorm:"type:text;not null"`
	SeedQueriesJSON     string  `json:"seed_queries_json" gorm:"type:text;not null"`
	TargetUserIDsJSON   string  `json:"target_user_ids_json" gorm:"column:target_user_ids_json;type:text"`
	TargetCount         int     `json:"target_count" gorm:"not null"`
	CollectedCount      int     `json:"collected_count" gorm:"not null"`
	Status              string  `json:"status" gorm:"type:varchar(32);not null;index:idx_icgd_surface_status,priority:2"`
	ExpiresAt           int64   `json:"expires_at" gorm:"not null;index"`
	CreatedAt           int64   `json:"created_at" gorm:"not null"`
	UpdatedAt           int64   `json:"updated_at" gorm:"not null"`
}

func (InfluencerCrawlGapDirective) TableName() string { return "influencer_crawl_gap_directives" }

// InfluencerSeedCreator tracks Channel A public creators promoted into P0/P1/P2 tiers.
type InfluencerSeedCreator struct {
	SeedCreatorID             string `json:"seed_creator_id" gorm:"type:varchar(64);primaryKey"`
	Platform                  string `json:"platform" gorm:"type:varchar(32);not null;uniqueIndex:idx_isc_platform_author,priority:1"`
	AuthorKey                 string `json:"author_key" gorm:"type:varchar(128);not null;uniqueIndex:idx_isc_platform_author,priority:2"`
	Tier                      string `json:"tier" gorm:"type:varchar(16);not null;index"`
	UniqueRemakeUsers14d      int    `json:"unique_remake_users_14d" gorm:"column:unique_remake_users_14d;not null"`
	TotalRemakes14d           int    `json:"total_remakes_14d" gorm:"column:total_remakes_14d;not null"`
	PrimaryTagsJSON           string `json:"primary_tags_json" gorm:"type:text;not null"`
	TriggerUserIDs7dJSON      string `json:"trigger_user_ids_7d_json" gorm:"column:trigger_user_ids_7d_json;type:text;not null"`
	WeeklyIngestedCount       int    `json:"weekly_ingested_count" gorm:"not null"`
	WeeklyCap                 int    `json:"weekly_cap" gorm:"not null"`
	WeeklyResetAt             int64  `json:"weekly_reset_at" gorm:"not null"`
	ConsecutiveEmptyRounds    int    `json:"consecutive_empty_rounds" gorm:"not null"`
	ConsecutiveLowCVRRounds   int    `json:"consecutive_low_cvr_rounds" gorm:"not null"`
	LastLowCVRTemplateIDsJSON string `json:"last_low_cvr_template_ids_json" gorm:"type:text;not null"`
	Status                    string `json:"status" gorm:"type:varchar(32);not null;index"`
	LastCrawledAt             int64  `json:"last_crawled_at" gorm:"not null"`
	EvictedAt                 int64  `json:"evicted_at" gorm:"not null"`
	UpdatedAt                 int64  `json:"updated_at" gorm:"not null"`
}

func (InfluencerSeedCreator) TableName() string { return "influencer_seed_creators" }

// InfluencerPlatformCircuitState persists platform-scoped profile crawl circuit-breaker state.
type InfluencerPlatformCircuitState struct {
	Platform          string  `json:"platform"`
	Status            string  `json:"status"`
	CooldownUntil     int64   `json:"cooldown_until"`
	FailureRatePct    float64 `json:"failure_rate_pct"`
	ConsecutiveBlocks int     `json:"consecutive_blocks"`
	UpdatedAt         int64   `json:"updated_at"`
}

func EncodeFloatSliceJSON(items []float64) string {
	if len(items) == 0 {
		return "[]"
	}
	raw, err := common.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func DecodeFloatSliceJSON(raw string) []float64 {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []float64
	if err := common.UnmarshalJsonStr(raw, &out); err != nil {
		return nil
	}
	return out
}

func deterministicSeedCreatorID(platform, authorKey string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(platform) + ":" + strings.ToLower(authorKey)))
	return "seed_" + hex.EncodeToString(sum[:8])
}

func influencerMondayStartUTC8(now time.Time) int64 {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	local := now.In(loc)
	weekdayOffset := (int(local.Weekday()) + 6) % 7 // Monday = 0, Sunday = 6
	monday := local.AddDate(0, 0, -weekdayOffset)
	return time.Date(monday.Year(), monday.Month(), monday.Day(), 0, 0, 0, 0, loc).Unix()
}

func sanitizePrivateImportLink(row *InfluencerUserImportLink) {
	if row.SourceChannel != influencer.ImportChannelPrivateRemake {
		row.SourceChannel = influencer.ImportChannelPublicLink
		return
	}
	row.CanonicalURL = ""
	row.SourceCreatorKey = ""
	row.Title = ""
}

func sanitizePrivateImportAnalysis(row *InfluencerImportVideoAnalysis) {
	if row.SourceChannel != influencer.ImportChannelPrivateRemake {
		row.SourceChannel = influencer.ImportChannelPublicLink
		return
	}
	row.CanonicalURL = ""
	row.SourceCreatorKey = ""
	row.Title = ""
}

func normalizeAnalysisJSONDefaults(row *InfluencerImportVideoAnalysis) {
	if row.ActionTypesJSON == "" {
		row.ActionTypesJSON = "[]"
	}
	if row.AestheticStylesJSON == "" {
		row.AestheticStylesJSON = "[]"
	}
	if row.OutfitTagsJSON == "" {
		row.OutfitTagsJSON = "[]"
	}
	if row.SceneTagsJSON == "" {
		row.SceneTagsJSON = "[]"
	}
	if row.UseCasesJSON == "" {
		row.UseCasesJSON = "[]"
	}
	if row.Framing == "" {
		row.Framing = "half_body"
	}
	if row.MotionIntensity == "" {
		row.MotionIntensity = "medium"
	}
	if row.DurationBucket == "" {
		row.DurationBucket = influencer.DurationBucketForSeconds(row.DurationSec)
	}
}

func normalizeSourceCreatorKeyField(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	platform, author, hasColon := strings.Cut(trimmed, ":")
	if !hasColon {
		return truncateRunes(strings.ToLower(trimmed), 191)
	}
	return influencer.NormalizeSourceCreatorKey(platform, author)
}

// RecordInfluencerUserImportLink inserts a link/private import row idempotently by import_id.
func RecordInfluencerUserImportLink(ctx context.Context, row *InfluencerUserImportLink) error {
	if DB == nil || row == nil {
		return nil
	}
	row.ImportID = truncateRunes(row.ImportID, 64)
	row.MediaFingerprint = truncateRunes(row.MediaFingerprint, 128)
	row.Platform = truncateRunes(strings.ToLower(row.Platform), 32)
	row.CanonicalURL = truncateRunes(row.CanonicalURL, 512)
	row.SourceCreatorKey = normalizeSourceCreatorKeyField(row.SourceCreatorKey)
	row.Title = truncateRunes(row.Title, 255)
	row.TaskID = truncateRunes(row.TaskID, 128)
	if row.ImportID == "" || row.UserID <= 0 || row.MediaFingerprint == "" {
		return errors.New("import_id, user_id, and media_fingerprint are required")
	}
	if row.CreatedAt <= 0 {
		row.CreatedAt = time.Now().Unix()
	}
	sanitizePrivateImportLink(row)
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "import_id"}},
		DoNothing: true,
	}).Create(row).Error
}

// MarkInfluencerUserImportConverted marks an owner-scoped import row as converted to a remake task.
func MarkInfluencerUserImportConverted(ctx context.Context, userID int, importID, taskID string) error {
	if DB == nil || userID <= 0 {
		return nil
	}
	importID = truncateRunes(importID, 64)
	taskID = truncateRunes(taskID, 128)
	if importID == "" || taskID == "" {
		return nil
	}
	return DB.WithContext(ctx).Model(&InfluencerUserImportLink{}).
		Where("user_id = ? AND import_id = ?", userID, importID).
		Updates(map[string]any{
			"converted_to_remake": true,
			"task_id":             taskID,
		}).Error
}

// UpsertInfluencerImportVideoAnalysis stores or refreshes a deduplicated analysis record.
func UpsertInfluencerImportVideoAnalysis(ctx context.Context, row *InfluencerImportVideoAnalysis) error {
	if DB == nil || row == nil {
		return nil
	}
	row.MediaFingerprint = truncateRunes(row.MediaFingerprint, 128)
	row.Platform = truncateRunes(strings.ToLower(row.Platform), 32)
	row.CanonicalURL = truncateRunes(row.CanonicalURL, 512)
	row.SourceCreatorKey = normalizeSourceCreatorKeyField(row.SourceCreatorKey)
	row.Title = truncateRunes(row.Title, 255)
	if row.MediaFingerprint == "" {
		return errors.New("media_fingerprint is required")
	}
	nowSec := time.Now().Unix()
	if row.AnalyzedAt <= 0 {
		row.AnalyzedAt = nowSec
	}
	row.UpdatedAt = nowSec
	sanitizePrivateImportAnalysis(row)
	normalizeAnalysisJSONDefaults(row)
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "media_fingerprint"}},
		UpdateAll: true,
	}).Create(row).Error
}

// GetInfluencerImportVideoAnalysis fetches cached tagging analysis by media_fingerprint.
func GetInfluencerImportVideoAnalysis(ctx context.Context, mediaFingerprint string) (*InfluencerImportVideoAnalysis, error) {
	if DB == nil || strings.TrimSpace(mediaFingerprint) == "" {
		return nil, nil
	}
	var row InfluencerImportVideoAnalysis
	err := DB.WithContext(ctx).Where("media_fingerprint = ?", strings.TrimSpace(mediaFingerprint)).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// ClaimUnanalyzedImportLinksForFingerprint atomically marks matching unanalyzed non-opt-out rows
// as analyzed so import_tag_boost is credited strictly once per row.
// consumedUncached distinguishes uncached tagging work from zero-cost cache hits so cache hits
// never consume the user's daily UTC+8 uncached quota across batches.
func ClaimUnanalyzedImportLinksForFingerprint(ctx context.Context, mediaFingerprint string, nowSec int64, allowPrivate bool, consumedUncached bool) ([]InfluencerUserImportLink, error) {
	if DB == nil || strings.TrimSpace(mediaFingerprint) == "" {
		return nil, nil
	}
	if nowSec <= 0 {
		nowSec = time.Now().Unix()
	}
	q := DB.WithContext(ctx).
		Where("media_fingerprint = ? AND telemetry_opt_out = ? AND analyzed_at = 0", strings.TrimSpace(mediaFingerprint), false)
	if !allowPrivate {
		q = q.Where("source_channel = ?", influencer.ImportChannelPublicLink)
	}
	var candidates []InfluencerUserImportLink
	if err := q.Find(&candidates).Error; err != nil {
		return nil, err
	}
	claimed := make([]InfluencerUserImportLink, 0, len(candidates))
	for _, item := range candidates {
		res := DB.WithContext(ctx).Model(&InfluencerUserImportLink{}).
			Where("id = ? AND analyzed_at = 0 AND telemetry_opt_out = ?", item.ID, false).
			Updates(map[string]any{
				"analyzed_at":             nowSec,
				"consumed_uncached_quota": consumedUncached,
			})
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected == 1 {
			item.AnalyzedAt = nowSec
			item.ConsumedUncachedQuota = consumedUncached
			claimed = append(claimed, item)
		}
	}
	return claimed, nil
}

// SamplePendingImportLinksForTagging separates cache hits (zero model cost) from deduplicated
// uncached links capped at dailyLimitPerUser per user per UTC+8 day.
func SamplePendingImportLinksForTagging(ctx context.Context, now time.Time, dailyLimitPerUser int, allowPrivate bool) (cached []InfluencerUserImportLink, uncached []InfluencerUserImportLink, err error) {
	if DB == nil {
		return nil, nil, nil
	}
	if dailyLimitPerUser <= 0 {
		dailyLimitPerUser = influencer.DefaultDailyImportSampleLimit
	}
	q := DB.WithContext(ctx).
		Where("telemetry_opt_out = ? AND analyzed_at = 0", false)
	if !allowPrivate {
		q = q.Where("source_channel = ?", influencer.ImportChannelPublicLink)
	}
	var pending []InfluencerUserImportLink
	if err := q.Find(&pending).Error; err != nil {
		return nil, nil, err
	}
	if len(pending) == 0 {
		return nil, nil, nil
	}

	sort.SliceStable(pending, func(i, j int) bool {
		if pending[i].ConvertedToRemake != pending[j].ConvertedToRemake {
			return pending[i].ConvertedToRemake
		}
		pi := pending[i].SourceChannel == influencer.ImportChannelPublicLink
		pj := pending[j].SourceChannel == influencer.ImportChannelPublicLink
		if pi != pj {
			return pi
		}
		if pending[i].CreatedAt != pending[j].CreatedAt {
			return pending[i].CreatedAt > pending[j].CreatedAt
		}
		return pending[i].ID < pending[j].ID
	})

	fpSet := make(map[string]bool, len(pending))
	fps := make([]string, 0, len(pending))
	userSet := make(map[int]bool)
	users := make([]int, 0)
	for _, p := range pending {
		if !fpSet[p.MediaFingerprint] {
			fpSet[p.MediaFingerprint] = true
			fps = append(fps, p.MediaFingerprint)
		}
		if !userSet[p.UserID] {
			userSet[p.UserID] = true
			users = append(users, p.UserID)
		}
	}

	var existingAnalyses []InfluencerImportVideoAnalysis
	if err := DB.WithContext(ctx).
		Select("media_fingerprint", "analysis_stage").
		Where("media_fingerprint IN ?", fps).
		Find(&existingAnalyses).Error; err != nil {
		return nil, nil, err
	}
	cachedFPs := make(map[string]bool, len(existingAnalyses))
	for _, a := range existingAnalyses {
		if a.AnalysisStage == influencer.AnalysisStageL1Text || a.AnalysisStage == influencer.AnalysisStageL2VLM {
			cachedFPs[a.MediaFingerprint] = true
		}
	}

	dayStart := InfluencerDayStartUTC8(now)
	type userCountRow struct {
		UserID int
		Cnt    int
	}
	var countRows []userCountRow
	if err := DB.WithContext(ctx).Model(&InfluencerUserImportLink{}).
		Select("user_id, COUNT(*) as cnt").
		Where("user_id IN ? AND analyzed_at >= ? AND consumed_uncached_quota = ? AND telemetry_opt_out = ?", users, dayStart, true, false).
		Group("user_id").
		Scan(&countRows).Error; err != nil {
		return nil, nil, err
	}
	usedToday := make(map[int]int, len(countRows))
	for _, r := range countRows {
		usedToday[r.UserID] = r.Cnt
	}

	seenUncachedFP := map[string]bool{}
	for _, item := range pending {
		if cachedFPs[item.MediaFingerprint] {
			cached = append(cached, item)
			continue
		}
		if usedToday[item.UserID] >= dailyLimitPerUser {
			continue
		}
		usedToday[item.UserID]++
		if seenUncachedFP[item.MediaFingerprint] {
			continue
		}
		seenUncachedFP[item.MediaFingerprint] = true
		uncached = append(uncached, item)
	}
	return cached, uncached, nil
}

// CreditUserImportTagBoost adds +8 (plus +6 when converted to remake) into import_tag_boost_json.
func CreditUserImportTagBoost(ctx context.Context, userID int, tags []string, converted bool, nowSec int64) error {
	if DB == nil || userID <= 0 || len(tags) == 0 {
		return nil
	}
	_ = nowSec
	delta := influencer.DefaultImportTagBoostBase
	if converted {
		delta += influencer.DefaultImportTagBoostConvertedAdd
	}
	return MutateInfluencerUserProfile(ctx, userID, func(p *InfluencerUserProfile) error {
		boost := DecodeFloatMapJSON(p.ImportTagBoostJSON)
		for _, t := range tags {
			key := strings.ToLower(strings.TrimSpace(t))
			if key == "" {
				continue
			}
			boost[key] += delta
		}
		p.ImportTagBoostJSON = EncodeFloatMapJSON(boost)
		return nil
	})
}

// InfluencerSupplyGapOptions configures 7d supply-gap directive aggregation.
type InfluencerSupplyGapOptions struct {
	Surface        string
	MinUniqueUsers int
	MaxDirectives  int
	TTLHours       int
	TargetCount    int
}

// InfluencerSupplyGapSummary summarizes one gap-aggregation pass.
type InfluencerSupplyGapSummary struct {
	ExpiredDirectives int64 `json:"expired_directives"`
	ActiveDirectives  int   `json:"active_directives"`
	ZeroSupplyCount   int   `json:"zero_supply_count"`
	ActiveUsers       int   `json:"active_users"`
}

func gapDirectivePriorityRank(priority string) int {
	switch priority {
	case influencer.GapPriorityP0ZeroSupply:
		return 0
	case influencer.GapPriorityP1HighGap:
		return 1
	case influencer.GapPriorityP1UserActive:
		return 2
	default:
		return 3
	}
}

// RecomputeInfluencerSupplyGaps aggregates 7d women-only import demand and 72h qualified active-user
// feed events into merged (action_type, aesthetic_style) acquisition directives with target_user_ids.
func RecomputeInfluencerSupplyGaps(ctx context.Context, nowSec int64, opts InfluencerSupplyGapOptions) (InfluencerSupplyGapSummary, error) {
	var summary InfluencerSupplyGapSummary
	if DB == nil {
		return summary, nil
	}
	if opts.Surface == "" {
		opts.Surface = influencer.FeedSurfaceApp
	}
	if opts.MinUniqueUsers <= 0 {
		opts.MinUniqueUsers = influencer.DefaultGapMinUniqueUsers
	}
	if opts.MaxDirectives <= 0 {
		opts.MaxDirectives = influencer.DefaultGapMaxDirectives
	}
	if opts.TTLHours <= 0 {
		opts.TTLHours = influencer.DefaultGapDirectiveTTLHours
	}
	explicitTargetCount := opts.TargetCount > 0
	defaultImportTargetCount := opts.TargetCount
	if defaultImportTargetCount <= 0 {
		defaultImportTargetCount = 5
	}

	expRes := DB.WithContext(ctx).Model(&InfluencerCrawlGapDirective{}).
		Where("surface = ? AND status IN ? AND expires_at > 0 AND expires_at <= ?", opts.Surface, []string{influencer.GapStatusPending, influencer.GapStatusRunning}, nowSec).
		Updates(map[string]any{"status": influencer.GapStatusExpired, "updated_at": nowSec})
	if expRes.Error != nil {
		return summary, expRes.Error
	}
	summary.ExpiredDirectives = expRes.RowsAffected

	window7dStart := nowSec - 7*24*3600
	window72hStart := nowSec - int64(influencer.DefaultUserDemandFallbackWindowHours)*3600
	window24hStart := nowSec - int64(influencer.DefaultUserDemandActiveWindowHours)*3600

	var links []InfluencerUserImportLink
	if err := DB.WithContext(ctx).
		Where("telemetry_opt_out = ? AND analyzed_at > 0 AND created_at >= ?", false, window7dStart).
		Find(&links).Error; err != nil {
		return summary, err
	}

	analysisByFP := map[string]InfluencerImportVideoAnalysis{}
	if len(links) > 0 {
		fps := make([]string, 0, len(links))
		seenFP := map[string]bool{}
		for _, l := range links {
			if !seenFP[l.MediaFingerprint] {
				seenFP[l.MediaFingerprint] = true
				fps = append(fps, l.MediaFingerprint)
			}
		}
		var analyses []InfluencerImportVideoAnalysis
		if err := DB.WithContext(ctx).Where("media_fingerprint IN ? AND is_female_solo = ?", fps, true).Find(&analyses).Error; err != nil {
			return summary, err
		}
		analysisByFP = make(map[string]InfluencerImportVideoAnalysis, len(analyses))
		for _, a := range analyses {
			analysisByFP[a.MediaFingerprint] = a
		}
	}

	positiveEventTypes := []string{
		"remake_submit", "work_save", "upscale", "import_video_tag",
		"template_favorite", "remake_click",
		"preview_loop_ge2", "preview_complete", "template_open", "category_select",
	}
	var events []InfluencerFeedEvent
	if err := DB.WithContext(ctx).
		Where("surface IN ? AND user_id > 0 AND created_at >= ? AND event_type IN ?", influencerSharedEventSurfaces(opts.Surface), window72hStart, positiveEventTypes).
		Find(&events).Error; err != nil {
		return summary, err
	}
	if len(links) == 0 && len(events) == 0 {
		return summary, nil
	}

	// Load active supply and 7d performance per (action_type, aesthetic_style) bucket on opts.Surface.
	var feats []InfluencerTemplateFeature
	if err := DB.WithContext(ctx).
		Select("template_id", "action_types_json", "aesthetic_styles_json", "pool_stage", "is_female_solo", "impressions_7d", "remake_submits_7d").
		Where("surface = ?", opts.Surface).
		Find(&feats).Error; err != nil {
		return summary, err
	}
	supplyCount := map[string]int{}
	bucketImps := map[string]int64{}
	bucketSubs := map[string]int64{}
	var surfaceImps, surfaceSubs int64
	featByTplID := make(map[string]InfluencerTemplateFeature, len(feats))
	for _, f := range feats {
		featByTplID[f.TemplateID] = f
		if f.PoolStage != influencer.PoolStageActive || !f.IsFemaleSolo {
			continue
		}
		surfaceImps += f.Impressions7d
		surfaceSubs += f.RemakeSubmits7d
		actions := DecodeStringSliceJSON(f.ActionTypesJSON)
		aesthetics := DecodeStringSliceJSON(f.AestheticStylesJSON)
		for _, a := range actions {
			for _, e := range aesthetics {
				bk := a + ":" + e
				supplyCount[bk]++
				bucketImps[bk] += f.Impressions7d
				bucketSubs[bk] += f.RemakeSubmits7d
			}
		}
	}
	surfaceBaselineCVR := influencer.DefaultBayesianBaseP0
	if surfaceImps >= 100 && surfaceSubs > 0 {
		surfaceBaselineCVR = float64(surfaceSubs) / float64(surfaceImps)
	}

	involvedUIDSet := map[int]bool{}
	for _, l := range links {
		if l.UserID > 0 {
			involvedUIDSet[l.UserID] = true
		}
	}
	for _, ev := range events {
		if ev.UserID > 0 {
			involvedUIDSet[ev.UserID] = true
		}
	}
	dislikedTagsByUser := map[int]map[string]bool{}
	if len(involvedUIDSet) > 0 {
		uids := make([]int, 0, len(involvedUIDSet))
		for uid := range involvedUIDSet {
			uids = append(uids, uid)
		}
		var profiles []InfluencerUserProfile
		if err := DB.WithContext(ctx).
			Select("user_id", "disliked_tags_json").
			Where("user_id IN ?", uids).
			Find(&profiles).Error; err != nil {
			return summary, err
		}
		for _, p := range profiles {
			dm := DecodeFloatMapJSON(p.DislikedTagsJSON)
			if len(dm) == 0 {
				continue
			}
			bad := map[string]bool{}
			for k, v := range dm {
				if v < 0 {
					bad[strings.ToLower(strings.TrimSpace(k))] = true
				}
			}
			if len(bad) > 0 {
				dislikedTagsByUser[p.UserID] = bad
			}
		}
	}

	type userIntentAgg struct {
		strongCount  int
		import72h    int
		mediumWeight float64
		bucketWeight map[string]float64
		bucketAction map[string]string
		bucketAes    map[string]string
	}
	ensureUserAgg := func(m map[int]*userIntentAgg, uid int) *userIntentAgg {
		u, ok := m[uid]
		if !ok {
			u = &userIntentAgg{
				bucketWeight: map[string]float64{},
				bucketAction: map[string]string{},
				bucketAes:    map[string]string{},
			}
			m[uid] = u
		}
		return u
	}
	userIntents := map[int]*userIntentAgg{}

	type bucketAgg struct {
		action            string
		aesthetic         string
		users             map[int]bool
		activeUsers       map[int]bool
		imports           int
		remakes           int
		activeIntentScore float64
		platforms         map[string]bool
	}
	buckets := map[string]*bucketAgg{}
	ensureBucket := func(act, aes string) *bucketAgg {
		k := act + ":" + aes
		agg, exists := buckets[k]
		if !exists {
			agg = &bucketAgg{
				action:      act,
				aesthetic:   aes,
				users:       map[int]bool{},
				activeUsers: map[int]bool{},
				platforms:   map[string]bool{},
			}
			buckets[k] = agg
		}
		return agg
	}
	userDayBucket := map[string]int{}
	loc := time.FixedZone("Asia/Shanghai", 8*3600)

	for _, l := range links {
		a, ok := analysisByFP[l.MediaFingerprint]
		if !ok {
			continue
		}
		actions := DecodeStringSliceJSON(a.ActionTypesJSON)
		aesthetics := DecodeStringSliceJSON(a.AestheticStylesJSON)
		if len(actions) == 0 || len(aesthetics) == 0 {
			continue
		}
		bad := dislikedTagsByUser[l.UserID]
		dayKey := time.Unix(l.CreatedAt, 0).In(loc).Format("2006-01-02")
		isRecent72h := l.CreatedAt >= window72hStart
		recencyFactor := 0.5
		if l.CreatedAt >= window24hStart {
			recencyFactor = 1.0
		}
		for _, act := range actions {
			for _, aes := range aesthetics {
				if bad[strings.ToLower(act)] || bad[strings.ToLower(aes)] {
					continue
				}
				bucketKey := act + ":" + aes
				udKey := dayKey + ":" + bucketKey + ":" + itoaSimple(l.UserID)
				if userDayBucket[udKey] >= influencer.DefaultGapUserDailyCap {
					continue
				}
				userDayBucket[udKey]++
				agg := ensureBucket(act, aes)
				agg.users[l.UserID] = true
				agg.imports++
				if l.ConvertedToRemake {
					agg.remakes++
				}
				// Channel B contributes only anonymous tag counts, never platform provenance.
				if l.SourceChannel == influencer.ImportChannelPublicLink && l.Platform != "" && l.Platform != "private" {
					agg.platforms[l.Platform] = true
				}
				if isRecent72h && l.UserID > 0 {
					u := ensureUserAgg(userIntents, l.UserID)
					u.import72h++
					delta := influencer.FeedEventWeight("import_video_tag") * recencyFactor
					if l.ConvertedToRemake {
						delta += 4.0 * recencyFactor
					}
					u.bucketWeight[bucketKey] += delta
					u.bucketAction[bucketKey] = act
					u.bucketAes[bucketKey] = aes
				}
			}
		}
	}

	for _, ev := range events {
		weight := influencer.FeedEventWeight(ev.EventType)
		if weight <= 0 {
			continue
		}
		recencyFactor := 0.5
		if ev.CreatedAt >= window24hStart {
			recencyFactor = 1.0
		}
		var actions, aesthetics []string
		if feat, ok := featByTplID[ev.TemplateID]; ok {
			if !feat.IsFemaleSolo {
				continue
			}
			actions = DecodeStringSliceJSON(feat.ActionTypesJSON)
			aesthetics = DecodeStringSliceJSON(feat.AestheticStylesJSON)
		}
		if len(actions) == 0 || len(aesthetics) == 0 {
			rawTags := influencer.NormalizeExploreTags(DecodeStringSliceJSON(ev.TagsJSON))
			hasExplicitTag := false
			for _, t := range rawTags {
				if slices.Contains(influencer.ActionTypeTags, t) || slices.Contains(influencer.AestheticStyleTags, t) {
					hasExplicitTag = true
					break
				}
			}
			normCat := influencer.NormalizeHomeFeedCategory(ev.Category, nil)
			hasCanonicalCategory := normCat != "" &&
				normCat != influencer.FeedCategoryRecommended &&
				normCat != influencer.FeedCategoryFavorites &&
				normCat != "all" &&
				slices.Contains(influencer.HomeFeedCategoryOrder, normCat)
			if !hasCanonicalCategory && !hasExplicitTag {
				continue
			}
			inferred := influencer.InferExploreFeatureMetadata(normCat, rawTags, 12, 720, 1280)
			if !inferred.IsFemaleSolo {
				continue
			}
			if len(actions) == 0 {
				actions = inferred.ActionTypes
			}
			if len(aesthetics) == 0 {
				aesthetics = inferred.AestheticStyles
			}
		}
		if len(actions) == 0 || len(aesthetics) == 0 {
			continue
		}
		bad := dislikedTagsByUser[ev.UserID]
		hasNonDisliked := false
		for _, act := range actions {
			for _, aes := range aesthetics {
				if bad[strings.ToLower(act)] || bad[strings.ToLower(aes)] {
					continue
				}
				hasNonDisliked = true
			}
		}
		if !hasNonDisliked {
			continue
		}
		u := ensureUserAgg(userIntents, ev.UserID)
		if influencer.IsStrongDemandFeedEvent(ev.EventType) {
			u.strongCount++
		} else if influencer.IsMediumDemandFeedEvent(ev.EventType) {
			u.mediumWeight += weight * recencyFactor
		}
		for _, act := range actions {
			for _, aes := range aesthetics {
				if bad[strings.ToLower(act)] || bad[strings.ToLower(aes)] {
					continue
				}
				bk := act + ":" + aes
				u.bucketWeight[bk] += weight * recencyFactor
				u.bucketAction[bk] = act
				u.bucketAes[bk] = aes
			}
		}
	}

	// Select each qualified active user's Top-2 non-disliked interest buckets and merge demand across users.
	qualifiedActiveUsers := 0
	for uid, u := range userIntents {
		isQualified := u.strongCount >= 1 || u.import72h >= 1 || u.mediumWeight >= influencer.DefaultUserDemandMediumWeightThreshold
		if !isQualified || len(u.bucketWeight) == 0 {
			continue
		}
		qualifiedActiveUsers++
		type weightedBucket struct {
			key    string
			weight float64
		}
		picks := make([]weightedBucket, 0, len(u.bucketWeight))
		for k, w := range u.bucketWeight {
			if w > 0 {
				picks = append(picks, weightedBucket{key: k, weight: w})
			}
		}
		sort.SliceStable(picks, func(i, j int) bool {
			if picks[i].weight != picks[j].weight {
				return picks[i].weight > picks[j].weight
			}
			return picks[i].key < picks[j].key
		})
		if len(picks) > influencer.DefaultUserDemandMaxBucketsPerUser {
			picks = picks[:influencer.DefaultUserDemandMaxBucketsPerUser]
		}
		for _, pick := range picks {
			agg := ensureBucket(u.bucketAction[pick.key], u.bucketAes[pick.key])
			agg.users[uid] = true
			agg.activeUsers[uid] = true
			agg.activeIntentScore += pick.weight
		}
	}
	summary.ActiveUsers = qualifiedActiveUsers

	type rankedDirective struct {
		key         string
		agg         *bucketAgg
		priority    string
		score       float64
		supply      int
		targetCount int
		targetUsers []int
	}
	ranked := make([]rankedDirective, 0, len(buckets))
	for k, agg := range buckets {
		sup := supplyCount[k]
		activeUserCnt := len(agg.activeUsers)
		basePriority, legacyEligible := influencer.ClassifyGapPriority(len(agg.users), agg.imports, agg.remakes, sup, opts.MinUniqueUsers)
		if !legacyEligible && activeUserCnt == 0 {
			continue
		}
		score := influencer.ComputeSupplyGapScore(len(agg.users), agg.imports, agg.remakes, sup)
		if activeUserCnt > 0 {
			score += (float64(activeUserCnt)*1.5 + agg.activeIntentScore*0.1) / float64(sup+1)
		}
		if bImps := bucketImps[k]; bImps > 0 {
			bCVR := influencer.ComputeBayesianCVR(bucketSubs[k], bImps, surfaceBaselineCVR)
			score *= influencer.ComputeCVRConversionFactor(bCVR, surfaceBaselineCVR)
		}
		prio := basePriority
		switch {
		case sup <= 0 && (len(agg.users) >= opts.MinUniqueUsers || agg.remakes >= 1 || activeUserCnt >= 1):
			prio = influencer.GapPriorityP0ZeroSupply
		case legacyEligible && basePriority == influencer.GapPriorityP1HighGap:
			prio = influencer.GapPriorityP1HighGap
		case activeUserCnt >= 1:
			prio = influencer.GapPriorityP1UserActive
		case prio == "":
			prio = influencer.GapPriorityP2Trending
		}

		targetCount := defaultImportTargetCount
		if explicitTargetCount {
			targetCount = opts.TargetCount
		} else if activeUserCnt > 0 {
			activeTarget := max(2, min(influencer.DefaultBudgetPerBucketCap, activeUserCnt*influencer.DefaultBudgetPerActiveUser))
			if legacyEligible {
				targetCount = max(defaultImportTargetCount, activeTarget)
			} else {
				targetCount = activeTarget
			}
		}
		targetUsers := make([]int, 0, len(agg.activeUsers))
		for uid := range agg.activeUsers {
			targetUsers = append(targetUsers, uid)
		}
		slices.Sort(targetUsers)
		ranked = append(ranked, rankedDirective{
			key:         k,
			agg:         agg,
			priority:    prio,
			score:       score,
			supply:      sup,
			targetCount: targetCount,
			targetUsers: targetUsers,
		})
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		pi := gapDirectivePriorityRank(ranked[i].priority)
		pj := gapDirectivePriorityRank(ranked[j].priority)
		if pi != pj {
			return pi < pj
		}
		if ranked[i].score != ranked[j].score {
			return ranked[i].score > ranked[j].score
		}
		return ranked[i].key < ranked[j].key
	})
	if len(ranked) > opts.MaxDirectives {
		ranked = ranked[:opts.MaxDirectives]
	}

	expiresAt := nowSec + int64(opts.TTLHours)*3600
	for _, r := range ranked {
		platforms := make([]string, 0, len(r.agg.platforms))
		for p := range r.agg.platforms {
			platforms = append(platforms, p)
		}
		sort.Strings(platforms)
		if len(platforms) == 0 {
			platforms = []string{"douyin", "xiaohongshu", "tiktok"}
		}
		queries := []string{r.agg.aesthetic + " " + r.agg.action}
		id := influencer.ComputeGapDirectiveID(opts.Surface, r.agg.action, r.agg.aesthetic)
		targetUsersJSON := EncodeIntSliceJSON(r.targetUsers)

		var existing InfluencerCrawlGapDirective
		findErr := DB.WithContext(ctx).Where("directive_id = ?", id).First(&existing).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			row := InfluencerCrawlGapDirective{
				DirectiveID:         id,
				Surface:             opts.Surface,
				TagBucket:           r.key,
				ActionType:          r.agg.action,
				AestheticStyle:      r.agg.aesthetic,
				Priority:            r.priority,
				GapScore:            r.score,
				UniqueUsers7d:       len(r.agg.users),
				ImportCount7d:       r.agg.imports,
				RemakeCount7d:       r.agg.remakes,
				ActiveSupplyCount:   r.supply,
				TargetPlatformsJSON: EncodeStringSliceJSON(platforms),
				SeedQueriesJSON:     EncodeStringSliceJSON(queries),
				TargetUserIDsJSON:   targetUsersJSON,
				TargetCount:         r.targetCount,
				CollectedCount:      0,
				Status:              influencer.GapStatusPending,
				ExpiresAt:           expiresAt,
				CreatedAt:           nowSec,
				UpdatedAt:           nowSec,
			}
			if err := DB.WithContext(ctx).Create(&row).Error; err != nil {
				return summary, err
			}
		} else if findErr != nil {
			return summary, findErr
		} else {
			nextStatus := existing.Status
			collected := existing.CollectedCount
			nextTargetCount := r.targetCount
			nextExpiresAt := expiresAt
			if existing.Status == influencer.GapStatusExpired || (existing.ExpiresAt > 0 && existing.ExpiresAt <= nowSec) {
				nextStatus = influencer.GapStatusPending
				collected = 0
			} else if existing.Status == influencer.GapStatusFulfilled {
				prevUsers := DecodeIntSliceJSON(existing.TargetUserIDsJSON)
				hasNewTargetUser := false
				for _, uid := range r.targetUsers {
					if !slices.Contains(prevUsers, uid) {
						hasNewTargetUser = true
						break
					}
				}
				if hasNewTargetUser {
					nextStatus = influencer.GapStatusPending
					nextTargetCount = max(existing.TargetCount, r.targetCount)
					if nextTargetCount <= collected {
						nextTargetCount = collected + max(1, influencer.DefaultBudgetPerActiveUser)
					}
				} else {
					// Preserve fulfilled state inside TTL so the same 72h interactions do not re-trigger crawling.
					nextTargetCount = existing.TargetCount
					nextExpiresAt = existing.ExpiresAt
				}
			} else if nextTargetCount > 0 && collected >= nextTargetCount {
				nextStatus = influencer.GapStatusFulfilled
			}
			if err := DB.WithContext(ctx).Model(&InfluencerCrawlGapDirective{}).Where("directive_id = ? AND surface = ?", id, opts.Surface).Updates(map[string]any{
				"priority":              r.priority,
				"gap_score":             r.score,
				"unique_users_7d":       len(r.agg.users),
				"import_count_7d":       r.agg.imports,
				"remake_count_7d":       r.agg.remakes,
				"active_supply_count":   r.supply,
				"target_platforms_json": EncodeStringSliceJSON(platforms),
				"seed_queries_json":     EncodeStringSliceJSON(queries),
				"target_user_ids_json":  targetUsersJSON,
				"target_count":          nextTargetCount,
				"collected_count":       collected,
				"status":                nextStatus,
				"expires_at":            nextExpiresAt,
				"updated_at":            nowSec,
			}).Error; err != nil {
				return summary, err
			}
		}
		summary.ActiveDirectives++
		if r.priority == influencer.GapPriorityP0ZeroSupply {
			summary.ZeroSupplyCount++
		}
	}
	return summary, nil
}

// ComputeInfluencerActiveSupplyBudget counts distinct qualified active users across demand tables
// and recent 72h feed events, then sizes the daily crawl budget with sublinear dampening.
func ComputeInfluencerActiveSupplyBudget(ctx context.Context, surface string, nowSec int64, opts influencer.DynamicBudgetInput) (influencer.DynamicBudgetResult, error) {
	if DB == nil {
		return influencer.ComputeDynamicDailyCrawlBudget(opts), nil
	}
	if surface == "" {
		surface = influencer.FeedSurfaceApp
	}
	if nowSec <= 0 {
		nowSec = time.Now().Unix()
	}
	activeUserSet := map[int]bool{}
	mergedRemaining := 0

	gaps, err := ListActiveGapDirectives(ctx, surface, nowSec)
	if err != nil {
		return influencer.DynamicBudgetResult{}, err
	}
	for _, g := range gaps {
		for _, uid := range DecodeIntSliceJSON(g.TargetUserIDsJSON) {
			if uid > 0 {
				activeUserSet[uid] = true
			}
		}
		if rem := g.TargetCount - g.CollectedCount; rem > 0 {
			mergedRemaining += rem
		}
	}

	searches, err := ListActiveSearchCrawlTargets(ctx, surface, nowSec, influencer.DefaultSearchCrawlMaxTargets)
	if err != nil {
		return influencer.DynamicBudgetResult{}, err
	}
	for _, sq := range searches {
		for _, uid := range DecodeIntSliceJSON(sq.TargetUserIDsJSON) {
			if uid > 0 {
				activeUserSet[uid] = true
			}
		}
		if rem := sq.TargetCount - sq.CollectedCount; rem > 0 {
			mergedRemaining += rem
		}
	}

	seeds, _, err := ListEligibleSeedCreators(ctx, nil)
	if err != nil {
		return influencer.DynamicBudgetResult{}, err
	}
	for _, sc := range seeds {
		for _, uid := range DecodeIntSliceJSON(sc.TriggerUserIDs7dJSON) {
			if uid > 0 {
				activeUserSet[uid] = true
			}
		}
	}

	window72hStart := nowSec - int64(influencer.DefaultUserDemandFallbackWindowHours)*3600
	window24hStart := nowSec - int64(influencer.DefaultUserDemandActiveWindowHours)*3600
	positiveEventTypes := []string{
		"remake_submit", "work_save", "upscale", "import_video_tag",
		"template_favorite", "remake_click",
		"preview_loop_ge2", "preview_complete", "template_open", "category_select",
	}
	var events []InfluencerFeedEvent
	if err := DB.WithContext(ctx).
		Select("user_id", "event_type", "template_id", "category", "tags_json", "created_at").
		Where("surface IN ? AND user_id > 0 AND created_at >= ? AND event_type IN ?", influencerSharedEventSurfaces(surface), window72hStart, positiveEventTypes).
		Find(&events).Error; err != nil {
		return influencer.DynamicBudgetResult{}, err
	}
	var featRows []InfluencerTemplateFeature
	if err := DB.WithContext(ctx).
		Select("template_id", "is_female_solo", "action_types_json", "aesthetic_styles_json").
		Where("surface = ?", surface).
		Find(&featRows).Error; err != nil {
		return influencer.DynamicBudgetResult{}, err
	}
	featByTpl := make(map[string]InfluencerTemplateFeature, len(featRows))
	for _, f := range featRows {
		featByTpl[f.TemplateID] = f
	}
	evUIDSet := map[int]bool{}
	for _, ev := range events {
		if ev.UserID > 0 {
			evUIDSet[ev.UserID] = true
		}
	}
	dislikedByUID := map[int]map[string]bool{}
	if len(evUIDSet) > 0 {
		uids := make([]int, 0, len(evUIDSet))
		for uid := range evUIDSet {
			uids = append(uids, uid)
		}
		var profiles []InfluencerUserProfile
		if err := DB.WithContext(ctx).Select("user_id", "disliked_tags_json").Where("user_id IN ?", uids).Find(&profiles).Error; err != nil {
			return influencer.DynamicBudgetResult{}, err
		}
		for _, p := range profiles {
			dm := DecodeFloatMapJSON(p.DislikedTagsJSON)
			if len(dm) == 0 {
				continue
			}
			bad := map[string]bool{}
			for k, v := range dm {
				if v < 0 {
					bad[strings.ToLower(strings.TrimSpace(k))] = true
				}
			}
			if len(bad) > 0 {
				dislikedByUID[p.UserID] = bad
			}
		}
	}
	medWeightByUser := map[int]float64{}
	for _, ev := range events {
		var actions, aesthetics []string
		if feat, ok := featByTpl[ev.TemplateID]; ok {
			if !feat.IsFemaleSolo {
				continue
			}
			actions = DecodeStringSliceJSON(feat.ActionTypesJSON)
			aesthetics = DecodeStringSliceJSON(feat.AestheticStylesJSON)
		}
		if len(actions) == 0 || len(aesthetics) == 0 {
			rawTags := influencer.NormalizeExploreTags(DecodeStringSliceJSON(ev.TagsJSON))
			hasTag := false
			for _, t := range rawTags {
				if slices.Contains(influencer.ActionTypeTags, t) || slices.Contains(influencer.AestheticStyleTags, t) {
					hasTag = true
					break
				}
			}
			normCat := influencer.NormalizeHomeFeedCategory(ev.Category, nil)
			hasCat := normCat != "" &&
				normCat != influencer.FeedCategoryRecommended &&
				normCat != influencer.FeedCategoryFavorites &&
				normCat != "all" &&
				slices.Contains(influencer.HomeFeedCategoryOrder, normCat)
			if !hasCat && !hasTag {
				continue
			}
			inferred := influencer.InferExploreFeatureMetadata(normCat, rawTags, 12, 720, 1280)
			if !inferred.IsFemaleSolo {
				continue
			}
			if len(actions) == 0 {
				actions = inferred.ActionTypes
			}
			if len(aesthetics) == 0 {
				aesthetics = inferred.AestheticStyles
			}
		}
		bad := dislikedByUID[ev.UserID]
		hasNonDisliked := false
		for _, act := range actions {
			for _, aes := range aesthetics {
				if !bad[strings.ToLower(act)] && !bad[strings.ToLower(aes)] {
					hasNonDisliked = true
					break
				}
			}
			if hasNonDisliked {
				break
			}
		}
		if !hasNonDisliked {
			continue
		}
		if influencer.IsStrongDemandFeedEvent(ev.EventType) {
			activeUserSet[ev.UserID] = true
			continue
		}
		if influencer.IsMediumDemandFeedEvent(ev.EventType) {
			factor := 0.5
			if ev.CreatedAt >= window24hStart {
				factor = 1.0
			}
			medWeightByUser[ev.UserID] += influencer.FeedEventWeight(ev.EventType) * factor
		}
	}
	for uid, w := range medWeightByUser {
		if w >= influencer.DefaultUserDemandMediumWeightThreshold {
			activeUserSet[uid] = true
		}
	}

	opts.ActiveUsers = len(activeUserSet)
	opts.MergedBucketTargetSum = mergedRemaining
	opts.HasExplicitDemand = true
	return influencer.ComputeDynamicDailyCrawlBudget(opts), nil
}

func itoaSimple(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// ListActiveGapDirectives returns non-expired pending/running gap directives ordered by priority and gap_score.
func ListActiveGapDirectives(ctx context.Context, surface string, nowSec int64) ([]InfluencerCrawlGapDirective, error) {
	var rows []InfluencerCrawlGapDirective
	err := DB.WithContext(ctx).
		Where("surface = ? AND status IN ? AND expires_at > ?", surface, []string{influencer.GapStatusPending, influencer.GapStatusRunning}, nowSec).
		Order("gap_score DESC, directive_id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool {
		pi := gapDirectivePriorityRank(rows[i].Priority)
		pj := gapDirectivePriorityRank(rows[j].Priority)
		if pi != pj {
			return pi < pj
		}
		if rows[i].GapScore != rows[j].GapScore {
			return rows[i].GapScore > rows[j].GapScore
		}
		return rows[i].DirectiveID < rows[j].DirectiveID
	})
	return rows, nil
}

// InfluencerSeedCreatorOptions configures 14d seed-creator tiering, weekly reset, and eviction.
type InfluencerSeedCreatorOptions struct {
	Surface          string
	P0WeeklyCap      int
	P1WeeklyCap      int
	EvictEmptyRounds int
	EvictLowCVRRound int
}

// InfluencerSeedCreatorSummary reports seed-creator counts updated during one pass.
type InfluencerSeedCreatorSummary struct {
	ResetWeeklyCount int `json:"reset_weekly_count"`
	P0Count          int `json:"p0_count"`
	P1Count          int `json:"p1_count"`
	P2Count          int `json:"p2_count"`
	EvictedCount     int `json:"evicted_count"`
}

// RecomputeInfluencerSeedCreators aggregates 14d Channel A imports, resets weekly caps each Monday UTC+8,
// promotes P0/P1/P2 tiers, and auto-evicts low-CVR or repeatedly empty creators.
func RecomputeInfluencerSeedCreators(ctx context.Context, nowSec int64, opts InfluencerSeedCreatorOptions) (InfluencerSeedCreatorSummary, error) {
	var summary InfluencerSeedCreatorSummary
	if DB == nil {
		return summary, nil
	}
	if opts.Surface == "" {
		opts.Surface = influencer.FeedSurfaceApp
	}
	if opts.P0WeeklyCap <= 0 {
		opts.P0WeeklyCap = influencer.DefaultSeedP0WeeklyCap
	}
	if opts.P1WeeklyCap <= 0 {
		opts.P1WeeklyCap = influencer.DefaultSeedP1WeeklyCap
	}
	if opts.EvictEmptyRounds <= 0 {
		opts.EvictEmptyRounds = influencer.DefaultSeedEvictEmptyRounds
	}
	if opts.EvictLowCVRRound <= 0 {
		opts.EvictLowCVRRound = influencer.DefaultSeedEvictLowCVRRounds
	}

	mondaySec := influencerMondayStartUTC8(time.Unix(nowSec, 0))
	resetRes := DB.WithContext(ctx).Model(&InfluencerSeedCreator{}).
		Where("weekly_reset_at < ?", mondaySec).
		Updates(map[string]any{
			"weekly_ingested_count": 0,
			"weekly_reset_at":       mondaySec,
			"updated_at":            nowSec,
		})
	if resetRes.Error != nil {
		return summary, resetRes.Error
	}
	summary.ResetWeeklyCount = int(resetRes.RowsAffected)

	window14d := nowSec - 14*24*3600
	window7d := nowSec - 7*24*3600
	var links []InfluencerUserImportLink
	if err := DB.WithContext(ctx).
		Where("telemetry_opt_out = ? AND source_channel = ? AND source_creator_key <> ? AND analyzed_at > 0 AND created_at >= ?", false, influencer.ImportChannelPublicLink, "", window14d).
		Find(&links).Error; err != nil {
		return summary, err
	}

	fps := make([]string, 0, len(links))
	seenFP := map[string]bool{}
	for _, l := range links {
		if !seenFP[l.MediaFingerprint] {
			seenFP[l.MediaFingerprint] = true
			fps = append(fps, l.MediaFingerprint)
		}
	}
	analysisByFP := map[string]InfluencerImportVideoAnalysis{}
	if len(fps) > 0 {
		var analyses []InfluencerImportVideoAnalysis
		if err := DB.WithContext(ctx).Where("media_fingerprint IN ? AND is_female_solo = ?", fps, true).Find(&analyses).Error; err != nil {
			return summary, err
		}
		for _, a := range analyses {
			analysisByFP[a.MediaFingerprint] = a
		}
	}

	type creatorAgg struct {
		platform      string
		authorKey     string
		remakeUsers   map[int]bool
		totalRemakes  int
		triggerUsers  map[int]bool
		primaryTagCnt map[string]int
	}
	creators := map[string]*creatorAgg{}
	for _, l := range links {
		a, ok := analysisByFP[l.MediaFingerprint]
		if !ok {
			continue
		}
		rawPlatform, rawAuthor, hasColon := strings.Cut(strings.TrimSpace(l.SourceCreatorKey), ":")
		platform := strings.ToLower(strings.TrimSpace(rawPlatform))
		authorKey := strings.TrimSpace(rawAuthor)
		if !hasColon || platform == "" || authorKey == "" || !influencer.IsSeedCreatorPlatformSupported(platform) {
			continue
		}
		if platform != "douyin" && !strings.HasPrefix(authorKey, "MS4wLjAB") {
			authorKey = strings.ToLower(authorKey)
		}
		authorKey = truncateRunes(authorKey, 128)
		ckey := platform + ":" + strings.ToLower(authorKey)
		agg, exists := creators[ckey]
		if !exists {
			agg = &creatorAgg{
				platform:      platform,
				authorKey:     authorKey,
				remakeUsers:   map[int]bool{},
				triggerUsers:  map[int]bool{},
				primaryTagCnt: map[string]int{},
			}
			creators[ckey] = agg
		} else if agg.authorKey == strings.ToLower(agg.authorKey) && authorKey != strings.ToLower(authorKey) {
			agg.authorKey = authorKey
		}
		if l.ConvertedToRemake {
			agg.remakeUsers[l.UserID] = true
			agg.totalRemakes++
		}
		if l.CreatedAt >= window7d {
			agg.triggerUsers[l.UserID] = true
		}
		for _, t := range DecodeStringSliceJSON(a.AestheticStylesJSON) {
			agg.primaryTagCnt[t]++
		}
		for _, t := range DecodeStringSliceJSON(a.ActionTypesJSON) {
			agg.primaryTagCnt[t]++
		}
	}

	// Compute historical catalog CVR baseline and per-creator demoted/beating stats.
	var feats []InfluencerTemplateFeature
	if err := DB.WithContext(ctx).
		Select("template_id", "source_creator_key", "pool_stage", "impressions_7d", "bayesian_cvr").
		Where("surface = ? AND source_creator_key <> ?", opts.Surface, "").
		Find(&feats).Error; err != nil {
		return summary, err
	}
	var sumCVR float64
	var cntCVR int
	demotedByCreator := map[string][]string{}
	beatBaseline := map[string]bool{}
	for _, f := range feats {
		if f.Impressions7d >= influencer.DefaultColdStartImps {
			sumCVR += f.BayesianCVR
			cntCVR++
		}
	}
	baselineCVR := influencer.DefaultBayesianBaseP0
	if cntCVR > 0 {
		baselineCVR = sumCVR / float64(cntCVR)
	}
	for _, f := range feats {
		ckey := strings.ToLower(strings.TrimSpace(f.SourceCreatorKey))
		if f.PoolStage == influencer.PoolStageDemoted {
			demotedByCreator[ckey] = append(demotedByCreator[ckey], f.TemplateID)
		} else if f.PoolStage == influencer.PoolStageActive && f.Impressions7d >= influencer.DefaultColdStartImps && f.BayesianCVR > baselineCVR {
			beatBaseline[ckey] = true
		}
	}

	for ckey, agg := range creators {
		tier, capNum := influencer.EvaluateSeedCreatorTier(
			len(agg.remakeUsers),
			agg.totalRemakes,
			beatBaseline[ckey],
			opts.P0WeeklyCap,
			opts.P1WeeklyCap,
		)
		primaryTags := sortedTopMapKeys(agg.primaryTagCnt, 4)
		triggerIDs := make([]int, 0, len(agg.triggerUsers))
		for uid := range agg.triggerUsers {
			triggerIDs = append(triggerIDs, uid)
		}
		sort.Ints(triggerIDs)

		id := deterministicSeedCreatorID(agg.platform, agg.authorKey)
		var existing InfluencerSeedCreator
		findErr := DB.WithContext(ctx).Where("seed_creator_id = ?", id).First(&existing).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			row := InfluencerSeedCreator{
				SeedCreatorID:             id,
				Platform:                  agg.platform,
				AuthorKey:                 agg.authorKey,
				Tier:                      tier,
				UniqueRemakeUsers14d:      len(agg.remakeUsers),
				TotalRemakes14d:           agg.totalRemakes,
				PrimaryTagsJSON:           EncodeStringSliceJSON(primaryTags),
				TriggerUserIDs7dJSON:      EncodeIntSliceJSON(triggerIDs),
				WeeklyIngestedCount:       0,
				WeeklyCap:                 capNum,
				WeeklyResetAt:             mondaySec,
				LastLowCVRTemplateIDsJSON: "[]",
				Status:                    influencer.SeedStatusActive,
				UpdatedAt:                 nowSec,
			}
			if err := DB.WithContext(ctx).Create(&row).Error; err != nil {
				return summary, err
			}
		} else if findErr != nil {
			return summary, findErr
		} else {
			status := existing.Status
			if status == "" {
				status = influencer.SeedStatusActive
			}
			updates := map[string]any{
				"tier":                     tier,
				"unique_remake_users_14d":  len(agg.remakeUsers),
				"total_remakes_14d":        agg.totalRemakes,
				"primary_tags_json":        EncodeStringSliceJSON(primaryTags),
				"trigger_user_ids_7d_json": EncodeIntSliceJSON(triggerIDs),
				"weekly_cap":               capNum,
				"status":                   status,
				"updated_at":               nowSec,
			}
			if existing.AuthorKey != agg.authorKey && strings.EqualFold(existing.AuthorKey, agg.authorKey) && agg.authorKey != strings.ToLower(agg.authorKey) {
				updates["author_key"] = agg.authorKey
			}
			if err := DB.WithContext(ctx).Model(&InfluencerSeedCreator{}).Where("seed_creator_id = ?", id).Updates(updates).Error; err != nil {
				return summary, err
			}
		}
		switch tier {
		case influencer.SeedTierP0:
			summary.P0Count++
		case influencer.SeedTierP1:
			summary.P1Count++
		default:
			summary.P2Count++
		}
	}

	// Evaluate newly demoted templates for all active seed creators (never double-counting the same template_id).
	var allCreators []InfluencerSeedCreator
	if err := DB.WithContext(ctx).Where("status = ?", influencer.SeedStatusActive).Find(&allCreators).Error; err != nil {
		return summary, err
	}
	for _, sc := range allCreators {
		if !influencer.IsSeedCreatorPlatformSupported(sc.Platform) {
			if err := DB.WithContext(ctx).Model(&InfluencerSeedCreator{}).Where("seed_creator_id = ?", sc.SeedCreatorID).Updates(map[string]any{
				"status":     influencer.SeedStatusEvicted,
				"evicted_at": nowSec,
				"updated_at": nowSec,
			}).Error; err != nil {
				return summary, err
			}
			summary.EvictedCount++
			continue
		}
		ckey := strings.ToLower(sc.Platform + ":" + sc.AuthorKey)
		demotedIDs := demotedByCreator[ckey]
		seenLow := DecodeStringSliceJSON(sc.LastLowCVRTemplateIDsJSON)
		seenMap := make(map[string]bool, len(seenLow))
		for _, id := range seenLow {
			seenMap[id] = true
		}
		added := 0
		for _, tplID := range demotedIDs {
			if !seenMap[tplID] {
				seenMap[tplID] = true
				seenLow = append(seenLow, tplID)
				added++
			}
		}
		lowRounds := sc.ConsecutiveLowCVRRounds + added
		updates := map[string]any{}
		if added > 0 {
			updates["consecutive_low_cvr_rounds"] = lowRounds
			updates["last_low_cvr_template_ids_json"] = EncodeStringSliceJSON(seenLow)
			updates["updated_at"] = nowSec
		}
		if influencer.ShouldEvictSeedCreator(sc.ConsecutiveEmptyRounds, lowRounds, opts.EvictEmptyRounds, opts.EvictLowCVRRound) {
			updates["status"] = influencer.SeedStatusEvicted
			updates["evicted_at"] = nowSec
			updates["updated_at"] = nowSec
			summary.EvictedCount++
		}
		if len(updates) > 0 {
			if err := DB.WithContext(ctx).Model(&InfluencerSeedCreator{}).Where("seed_creator_id = ?", sc.SeedCreatorID).Updates(updates).Error; err != nil {
				return summary, err
			}
		}
	}
	return summary, nil
}

func sortedTopMapKeys(m map[string]int, limit int) []string {
	type pair struct {
		k string
		v int
	}
	pairs := make([]pair, 0, len(m))
	for k, v := range m {
		pairs = append(pairs, pair{k: k, v: v})
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].v != pairs[j].v {
			return pairs[i].v > pairs[j].v
		}
		return pairs[i].k < pairs[j].k
	})
	if len(pairs) > limit {
		pairs = pairs[:limit]
	}
	out := make([]string, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, p.k)
	}
	return out
}

// ListEligibleSeedCreators returns active P0/P1 seed creators excluding circuit-open platforms and capped creators.
func ListEligibleSeedCreators(ctx context.Context, openCircuitPlatforms map[string]bool) ([]InfluencerSeedCreator, []string, error) {
	var rows []InfluencerSeedCreator
	err := DB.WithContext(ctx).
		Where("status = ? AND tier IN ?", influencer.SeedStatusActive, []string{influencer.SeedTierP0, influencer.SeedTierP1}).
		Order("tier ASC, unique_remake_users_14d DESC, total_remakes_14d DESC").
		Find(&rows).Error
	if err != nil {
		return nil, nil, err
	}
	eligible := make([]InfluencerSeedCreator, 0, len(rows))
	platformSet := map[string]bool{}
	platforms := make([]string, 0)
	for _, sc := range rows {
		p := strings.ToLower(strings.TrimSpace(sc.Platform))
		if !influencer.IsSeedCreatorPlatformSupported(p) {
			continue
		}
		if sc.WeeklyCap > 0 && sc.WeeklyIngestedCount >= sc.WeeklyCap {
			continue
		}
		if p != "" && !platformSet[p] {
			platformSet[p] = true
			platforms = append(platforms, p)
		}
		if openCircuitPlatforms[p] {
			continue
		}
		eligible = append(eligible, sc)
	}
	sort.Strings(platforms)
	return eligible, platforms, nil
}

// RecordSeedCreatorRoundResult updates consecutive_empty_rounds after one crawl round and auto-evicts at threshold.
func RecordSeedCreatorRoundResult(ctx context.Context, seedCreatorID string, ingestedCount int, emptyRound bool, maxEmptyRounds, maxLowCVRRounds int, nowSec int64) (*InfluencerSeedCreator, error) {
	if DB == nil {
		return nil, nil
	}
	if nowSec <= 0 {
		nowSec = time.Now().Unix()
	}
	var updated InfluencerSeedCreator
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Where("seed_creator_id = ?", seedCreatorID).First(&updated).Error; err != nil {
			return err
		}
		if ingestedCount > 0 {
			updated.ConsecutiveEmptyRounds = 0
		} else if emptyRound {
			updated.ConsecutiveEmptyRounds++
		}
		updated.LastCrawledAt = nowSec
		updated.UpdatedAt = nowSec
		updates := map[string]any{
			"consecutive_empty_rounds": updated.ConsecutiveEmptyRounds,
			"last_crawled_at":          nowSec,
			"updated_at":               nowSec,
		}
		if influencer.ShouldEvictSeedCreator(updated.ConsecutiveEmptyRounds, updated.ConsecutiveLowCVRRounds, maxEmptyRounds, maxLowCVRRounds) {
			updated.Status = influencer.SeedStatusEvicted
			updated.EvictedAt = nowSec
			updates["status"] = influencer.SeedStatusEvicted
			updates["evicted_at"] = nowSec
		}
		return tx.Model(&InfluencerSeedCreator{}).Where("seed_creator_id = ?", seedCreatorID).Updates(updates).Error
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// GetInfluencerPlatformCircuitBreakers reads persisted circuit-breaker states and auto-half-opens expired cooldowns.
func GetInfluencerPlatformCircuitBreakers(ctx context.Context, nowSec int64) (map[string]InfluencerPlatformCircuitState, error) {
	out := map[string]InfluencerPlatformCircuitState{}
	if DB == nil {
		return out, nil
	}
	if nowSec <= 0 {
		nowSec = time.Now().Unix()
	}
	var opt Option
	res := DB.WithContext(ctx).Where(&Option{Key: InfluencerSupplyCircuitBreakersOptionKey}).Limit(1).Find(&opt)
	if res.Error != nil {
		return out, res.Error
	}
	if res.RowsAffected == 0 || strings.TrimSpace(opt.Value) == "" {
		return out, nil
	}
	if err := common.UnmarshalJsonStr(opt.Value, &out); err != nil {
		return map[string]InfluencerPlatformCircuitState{}, err
	}
	for p, st := range out {
		if st.Status == influencer.CircuitOpen && st.CooldownUntil > 0 && st.CooldownUntil <= nowSec {
			st.Status = influencer.CircuitHalfOpen
			out[p] = st
		}
	}
	return out, nil
}

// SetInfluencerPlatformCircuitBreaker persists one platform's profile-crawl circuit-breaker state
// atomically in the options table without touching process-global OptionMap state.
func SetInfluencerPlatformCircuitBreaker(ctx context.Context, state InfluencerPlatformCircuitState) error {
	if DB == nil {
		return nil
	}
	platform := strings.ToLower(strings.TrimSpace(state.Platform))
	if platform == "" {
		return errors.New("platform is required")
	}
	nowSec := time.Now().Unix()
	state.Platform = platform
	if state.Status != influencer.CircuitOpen && state.Status != influencer.CircuitHalfOpen {
		state.Status = influencer.CircuitClosed
	}
	state.UpdatedAt = nowSec

	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		seed := Option{Key: InfluencerSupplyCircuitBreakersOptionKey, Value: "{}"}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "key"}},
			DoNothing: true,
		}).Create(&seed).Error; err != nil {
			return err
		}
		var opt Option
		if err := lockForUpdate(tx).Where(&Option{Key: InfluencerSupplyCircuitBreakersOptionKey}).First(&opt).Error; err != nil {
			return err
		}
		states := map[string]InfluencerPlatformCircuitState{}
		if strings.TrimSpace(opt.Value) != "" {
			if err := common.UnmarshalJsonStr(opt.Value, &states); err != nil {
				return err
			}
		}
		states[platform] = state
		raw, err := common.Marshal(states)
		if err != nil {
			return err
		}
		return tx.Model(&Option{}).
			Where(&Option{Key: InfluencerSupplyCircuitBreakersOptionKey}).
			UpdateColumn("value", string(raw)).Error
	})
}

// BackfillInfluencerTemplateEmbeddings initializes nullable M5 embedding_json values on legacy M4 rows.
func BackfillInfluencerTemplateEmbeddings(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	return db.Model(&InfluencerTemplateFeature{}).
		Where("embedding_json IS NULL OR embedding_json = ?", "").
		Update("embedding_json", "[]").Error
}

// InfluencerSupplyIngestRecord holds all candidate metadata for 4-gate quality ingestion.
type InfluencerSupplyIngestRecord struct {
	TemplateID               string
	Category                 string
	Tags                     []string
	ActionTypes              []string
	AestheticStyles          []string
	OutfitTags               []string
	SceneTags                []string
	UseCases                 []string
	Framing                  string
	MotionIntensity          string
	DurationSec              int
	Width                    int
	Height                   int
	IsFemaleSolo             bool
	HeavyFaceOcclusion       bool
	ExcessiveCuts            bool
	RemakeFeasibility        float64
	Embedding                []float64
	PrecomputedMaxSimilarity float64
	SourceCreatorKey         string
	GapDirectiveID           string
	SeedCreatorID            string
	SearchQueryID            string
	TargetUserIDs            []int
}

// InfluencerSupplyIngestResult reports admission outcome and exact failing gate when rejected.
type InfluencerSupplyIngestResult struct {
	Inserted    bool                                 `json:"inserted"`
	GateResult  influencer.TemplateQualityGateResult `json:"gate_result"`
	TemplateID  string                               `json:"template_id"`
	PoolStage   string                               `json:"pool_stage,omitempty"`
	PushbackCnt int                                  `json:"pushback_count"`
}

// IngestQualityGatedTemplate enforces all 4 M5 quality gates, inserts cold-start templates idempotently,
// updates seed-creator/gap-directive counters on new insert only, and queues one-time Top 6 pushback.
func IngestQualityGatedTemplate(ctx context.Context, surface string, req InfluencerSupplyIngestRecord, nowSec int64) (InfluencerSupplyIngestResult, error) {
	result := InfluencerSupplyIngestResult{TemplateID: strings.TrimSpace(req.TemplateID)}
	if DB == nil {
		return result, nil
	}
	if surface == "" {
		surface = influencer.FeedSurfaceApp
	}
	if nowSec <= 0 {
		nowSec = time.Now().Unix()
	}

	var seedCreator *InfluencerSeedCreator
	if req.SeedCreatorID != "" {
		var sc InfluencerSeedCreator
		err := DB.WithContext(ctx).Where("seed_creator_id = ?", req.SeedCreatorID).First(&sc).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return result, err
		}
		if err == nil {
			seedCreator = &sc
			if req.SourceCreatorKey == "" {
				req.SourceCreatorKey = sc.Platform + ":" + sc.AuthorKey
			}
			if len(req.TargetUserIDs) == 0 {
				req.TargetUserIDs = DecodeIntSliceJSON(sc.TriggerUserIDs7dJSON)
			}
		}
	}
	if req.SearchQueryID != "" {
		trimmedQueryID := truncateRunes(strings.TrimSpace(req.SearchQueryID), 64)
		var sq InfluencerSearchCrawlTarget
		err := DB.WithContext(ctx).Where("query_id = ? AND surface = ?", trimmedQueryID, surface).First(&sq).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return result, err
		}
		if err == nil {
			for _, uid := range DecodeIntSliceJSON(sq.TargetUserIDsJSON) {
				if uid > 0 && !slices.Contains(req.TargetUserIDs, uid) {
					req.TargetUserIDs = append(req.TargetUserIDs, uid)
				}
			}
		}
	}
	if trimmedGapID := truncateRunes(strings.TrimSpace(req.GapDirectiveID), 64); trimmedGapID != "" {
		var gd InfluencerCrawlGapDirective
		err := DB.WithContext(ctx).Where("directive_id = ? AND surface = ?", trimmedGapID, surface).First(&gd).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return result, err
		}
		if err == nil {
			for _, uid := range DecodeIntSliceJSON(gd.TargetUserIDsJSON) {
				if uid > 0 && !slices.Contains(req.TargetUserIDs, uid) {
					req.TargetUserIDs = append(req.TargetUserIDs, uid)
				}
			}
		}
	}

	var existingFeatRows []InfluencerTemplateFeature
	if err := DB.WithContext(ctx).
		Select("embedding_json").
		Where("surface = ? AND pool_stage <> ? AND template_id <> ?", surface, influencer.PoolStageDemoted, result.TemplateID).
		Find(&existingFeatRows).Error; err != nil {
		return result, err
	}
	existingEmbeddings := make([][]float64, 0, len(existingFeatRows))
	for _, r := range existingFeatRows {
		if vec := DecodeFloatSliceJSON(r.EmbeddingJSON); len(vec) > 0 {
			existingEmbeddings = append(existingEmbeddings, vec)
		}
	}

	gateIn := influencer.TemplateQualityGateInput{
		IsFemaleSolo:             req.IsFemaleSolo,
		Tags:                     req.Tags,
		ActionTypes:              req.ActionTypes,
		AestheticStyles:          req.AestheticStyles,
		DurationSec:              req.DurationSec,
		Width:                    req.Width,
		Height:                   req.Height,
		HeavyFaceOcclusion:       req.HeavyFaceOcclusion,
		ExcessiveCuts:            req.ExcessiveCuts,
		RemakeFeasibility:        req.RemakeFeasibility,
		Embedding:                req.Embedding,
		PrecomputedMaxSimilarity: req.PrecomputedMaxSimilarity,
	}
	if seedCreator != nil {
		gateIn.SeedCreatorTier = seedCreator.Tier
		gateIn.SeedCreatorStatus = seedCreator.Status
		gateIn.SeedCreatorWeeklyIngest = seedCreator.WeeklyIngestedCount
		gateIn.SeedCreatorWeeklyCap = seedCreator.WeeklyCap
	}
	gateRes := influencer.ValidateTemplateQualityGates(gateIn, existingEmbeddings)
	result.GateResult = gateRes
	if !gateRes.Passed {
		return result, nil
	}

	targetTags := make([]string, 0, len(req.ActionTypes)+len(req.AestheticStyles))
	for _, t := range req.ActionTypes {
		targetTags = append(targetTags, strings.ToLower(strings.TrimSpace(t)))
	}
	for _, t := range req.AestheticStyles {
		targetTags = append(targetTags, strings.ToLower(strings.TrimSpace(t)))
	}
	targetTags = influencer.NormalizeExploreTags(targetTags)

	inferred := influencer.InferExploreFeatureMetadata(req.Category, append(append([]string{}, targetTags...), req.Tags...), req.DurationSec, req.Width, req.Height)
	framing := req.Framing
	if framing == "" {
		framing = inferred.Framing
	}
	motion := req.MotionIntensity
	if motion == "" {
		motion = inferred.MotionIntensity
	}
	row := InfluencerTemplateFeature{
		Surface:                  surface,
		TemplateID:               result.TemplateID,
		Category:                 inferred.Category,
		TagsJSON:                 EncodeStringSliceJSON(influencer.NormalizeExploreTags(req.Tags)),
		ActionTypesJSON:          EncodeStringSliceJSON(inferred.ActionTypes),
		AestheticStylesJSON:      EncodeStringSliceJSON(inferred.AestheticStyles),
		OutfitTagsJSON:           EncodeStringSliceJSON(influencer.NormalizeExploreTags(req.OutfitTags)),
		SceneTagsJSON:            EncodeStringSliceJSON(influencer.NormalizeExploreTags(req.SceneTags)),
		UseCasesJSON:             EncodeStringSliceJSON(inferred.UseCases),
		Framing:                  framing,
		MotionIntensity:          motion,
		DurationBucket:           influencer.DurationBucketForSeconds(req.DurationSec),
		IsFemaleSolo:             true,
		RemakeFeasibility:        req.RemakeFeasibility,
		SourceCreatorKey:         normalizeSourceCreatorKeyField(req.SourceCreatorKey),
		PoolStage:                influencer.PoolStageColdStart,
		ColdStartScopeType:       influencer.ColdStartScopeNarrowTag,
		ColdStartTargetUsersJSON: EncodeIntSliceJSON(req.TargetUserIDs),
		ColdStartTargetTagsJSON:  EncodeStringSliceJSON(targetTags),
		ColdStartStartedAt:       nowSec,
		BayesianCVR:              influencer.DefaultBayesianBaseP0,
		GapDirectiveID:           truncateRunes(strings.TrimSpace(req.GapDirectiveID), 64),
		SeedCreatorID:            truncateRunes(req.SeedCreatorID, 64),
		SearchQueryID:            truncateRunes(strings.TrimSpace(req.SearchQueryID), 64),
		EmbeddingJSON:            EncodeFloatSliceJSON(req.Embedding),
		CreatedAt:                nowSec,
		UpdatedAt:                nowSec,
	}

	inserted := false
	capRejected := false
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if row.SeedCreatorID != "" {
			var lockedSC InfluencerSeedCreator
			if err := lockForUpdate(tx).Where("seed_creator_id = ?", row.SeedCreatorID).First(&lockedSC).Error; err == nil {
				if lockedSC.Status == influencer.SeedStatusEvicted ||
					lockedSC.Tier == influencer.SeedTierP2 ||
					(lockedSC.WeeklyCap > 0 && lockedSC.WeeklyIngestedCount >= lockedSC.WeeklyCap) {
					capRejected = true
					return nil
				}
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		res := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "surface"}, {Name: "template_id"}},
			DoNothing: true,
		}).Create(&row)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		inserted = true
		if row.SeedCreatorID != "" {
			if err := tx.Model(&InfluencerSeedCreator{}).
				Where("seed_creator_id = ?", row.SeedCreatorID).
				Updates(map[string]any{
					"weekly_ingested_count":    gorm.Expr("weekly_ingested_count + 1"),
					"consecutive_empty_rounds": 0,
					"updated_at":               nowSec,
				}).Error; err != nil {
				return err
			}
		}
		if row.GapDirectiveID != "" {
			var gd InfluencerCrawlGapDirective
			gErr := lockForUpdate(tx).Where("directive_id = ? AND surface = ?", row.GapDirectiveID, surface).First(&gd).Error
			if gErr != nil && !errors.Is(gErr, gorm.ErrRecordNotFound) {
				return gErr
			}
			if gErr == nil {
				nextCollected := gd.CollectedCount + 1
				nextStatus := gd.Status
				if nextCollected >= gd.TargetCount && gd.TargetCount > 0 {
					nextStatus = influencer.GapStatusFulfilled
				}
				if err := tx.Model(&InfluencerCrawlGapDirective{}).
					Where("directive_id = ? AND surface = ?", row.GapDirectiveID, surface).
					Updates(map[string]any{
						"collected_count": nextCollected,
						"status":          nextStatus,
						"updated_at":      nowSec,
					}).Error; err != nil {
					return err
				}
			}
		}
		if row.SearchQueryID != "" {
			var sq InfluencerSearchCrawlTarget
			sErr := lockForUpdate(tx).Where("query_id = ? AND surface = ?", row.SearchQueryID, surface).First(&sq).Error
			if sErr != nil && !errors.Is(sErr, gorm.ErrRecordNotFound) {
				return sErr
			}
			if sErr == nil {
				nextCollected := sq.CollectedCount + 1
				nextStatus := sq.Status
				if nextCollected >= sq.TargetCount && sq.TargetCount > 0 {
					nextStatus = influencer.SearchCrawlStatusFulfilled
				}
				if err := tx.Model(&InfluencerSearchCrawlTarget{}).
					Where("query_id = ? AND surface = ?", row.SearchQueryID, surface).
					Updates(map[string]any{
						"collected_count": nextCollected,
						"status":          nextStatus,
						"updated_at":      nowSec,
					}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return result, err
	}
	if capRejected {
		result.GateResult = influencer.TemplateQualityGateResult{
			Passed:       false,
			FailedGate:   influencer.GateWeeklyCapTaxonomy,
			Reason:       "seed creator weekly ingestion cap reached or ineligible",
			MaxCosineSim: gateRes.MaxCosineSim,
		}
		return result, nil
	}
	result.Inserted = inserted
	if inserted {
		result.PoolStage = influencer.PoolStageColdStart
	}

	// Queue one-time Top 6 pushback strictly outside the insert transaction.
	if inserted {
		seenUID := map[int]bool{}
		for _, uid := range req.TargetUserIDs {
			if uid <= 0 || seenUID[uid] {
				continue
			}
			seenUID[uid] = true
			if pErr := AppendInfluencerUserPendingPushback(ctx, uid, result.TemplateID); pErr != nil {
				common.SysError("append pending pushback failed: " + pErr.Error())
			} else {
				result.PushbackCnt++
			}
		}
	}
	return result, nil
}
