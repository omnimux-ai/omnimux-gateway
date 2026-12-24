package model

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service/influencer"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// fork: influencer-rec-m4 — SQLite / MySQL >= 5.7.8 / PostgreSQL >= 9.6 compatible tables.
// JSON payloads use TEXT serialized through common.Marshal/common.UnmarshalJsonStr.
// No boolean default tags are used so GORM AutoMigrate stays idempotent across dialects.

const (
	InfluencerDislikeTTLSeconds = 30 * 24 * 3600
	InfluencerEventTTLSeconds   = 90 * 24 * 3600
)

var ErrInfluencerEditorialSurfaceConflict = errors.New("editorial campaign belongs to a different surface")

// InfluencerTemplateFeature stores normalized recommendation features and horse-racing state.
type InfluencerTemplateFeature struct {
	ID                       int64   `json:"id" gorm:"primaryKey;autoIncrement"`
	Surface                  string  `json:"surface" gorm:"type:varchar(16);not null;uniqueIndex:idx_itf_surface_tpl,priority:1;index:idx_itf_stage_filter,priority:1"`
	TemplateID               string  `json:"template_id" gorm:"type:varchar(128);not null;uniqueIndex:idx_itf_surface_tpl,priority:2"`
	Category                 string  `json:"category" gorm:"type:varchar(64);not null;index:idx_itf_stage_filter,priority:4"`
	TagsJSON                 string  `json:"tags_json" gorm:"type:text;not null"`
	ActionTypesJSON          string  `json:"action_types_json" gorm:"type:text;not null"`
	AestheticStylesJSON      string  `json:"aesthetic_styles_json" gorm:"type:text;not null"`
	OutfitTagsJSON           string  `json:"outfit_tags_json" gorm:"type:text;not null"`
	SceneTagsJSON            string  `json:"scene_tags_json" gorm:"type:text;not null"`
	UseCasesJSON             string  `json:"use_cases_json" gorm:"type:text;not null"`
	Framing                  string  `json:"framing" gorm:"type:varchar(32);not null"`
	MotionIntensity          string  `json:"motion_intensity" gorm:"type:varchar(32);not null"`
	DurationBucket           string  `json:"duration_bucket" gorm:"type:varchar(32);not null"`
	IsFemaleSolo             bool    `json:"is_female_solo" gorm:"not null;index:idx_itf_stage_filter,priority:3"`
	RemakeFeasibility        float64 `json:"remake_feasibility" gorm:"not null"`
	SourceCreatorKey         string  `json:"source_creator_key" gorm:"type:varchar(191);not null;index"`
	PoolStage                string  `json:"pool_stage" gorm:"type:varchar(32);not null;index:idx_itf_stage_filter,priority:2"`
	ColdStartScopeType       string  `json:"cold_start_scope_type" gorm:"type:varchar(32);not null"`
	ColdStartTargetUsersJSON string  `json:"cold_start_target_users_json" gorm:"type:text;not null"`
	ColdStartTargetTagsJSON  string  `json:"cold_start_target_tags_json" gorm:"type:text;not null"`
	ColdStartStartedAt       int64   `json:"cold_start_started_at" gorm:"not null"`
	ColdStartWidenedAt       int64   `json:"cold_start_widened_at" gorm:"not null"`
	Impressions7d            int64   `json:"impressions_7d" gorm:"column:impressions_7d;not null"`
	RemakeSubmits7d          int64   `json:"remake_submits_7d" gorm:"column:remake_submits_7d;not null"`
	TotalColdStartImps       int64   `json:"total_cold_start_imps" gorm:"column:total_cold_start_imps;not null"`
	BayesianCVR              float64 `json:"bayesian_cvr" gorm:"column:bayesian_cvr;not null;index"`
	GapDirectiveID           string  `json:"gap_directive_id" gorm:"type:varchar(64);not null"`
	SeedCreatorID            string  `json:"seed_creator_id" gorm:"type:varchar(64);not null"`
	SearchQueryID            string  `json:"search_query_id" gorm:"type:varchar(64)"`
	EmbeddingJSON            string  `json:"embedding_json,omitempty" gorm:"type:text"`
	CreatedAt                int64   `json:"created_at" gorm:"not null;index"`
	UpdatedAt                int64   `json:"updated_at" gorm:"not null"`
}

func (InfluencerTemplateFeature) TableName() string { return "influencer_template_features" }

// InfluencerUserProfile stores explicit preferences, decayed tag weights, and feedback state.
type InfluencerUserProfile struct {
	UserID                int    `json:"user_id" gorm:"primaryKey;autoIncrement:false"`
	CreatorRole           string `json:"creator_role" gorm:"type:varchar(64);not null"`
	CreatorTrack          string `json:"creator_track" gorm:"type:varchar(64);default:''"`
	BodyPresetID          string `json:"body_preset_id" gorm:"type:varchar(64);not null"`
	OnboardingStatus      string `json:"onboarding_status" gorm:"type:varchar(32);not null"`
	OnboardingTagsJSON    string `json:"onboarding_tags_json" gorm:"type:text;not null"`
	InferredStyleTagsJSON string `json:"inferred_style_tags_json" gorm:"type:text"`
	DetectedFraming       string `json:"detected_framing" gorm:"type:varchar(32);default:''"`
	ShortTagWeightsJSON   string `json:"short_tag_weights_json" gorm:"type:text;not null"`
	LongTagWeightsJSON    string `json:"long_tag_weights_json" gorm:"type:text;not null"`
	ImportTagBoostJSON    string `json:"import_tag_boost_json" gorm:"type:text;not null"`
	StylingPrefTagsJSON   string `json:"styling_pref_tags_json" gorm:"type:text;not null"`
	DislikedTemplatesJSON string `json:"disliked_templates_json" gorm:"type:text;not null"`
	DislikedTagsJSON      string `json:"disliked_tags_json" gorm:"type:text;not null"`
	PendingPushbackJSON   string `json:"pending_pushback_json" gorm:"type:text;not null"`
	TotalRemakeSubmits    int    `json:"total_remake_submits" gorm:"column:total_remake_submits;not null"`
	ActiveInteractions30d int    `json:"active_interactions_30d" gorm:"column:active_interactions_30d;not null"`
	OnboardingCompletedAt int64  `json:"onboarding_completed_at" gorm:"not null"`
	UpdatedAt             int64  `json:"updated_at" gorm:"not null"`
}

func (InfluencerUserProfile) TableName() string { return "influencer_user_profiles" }

// InfluencerUserFavorite records one bookmarked template per (user_id, surface, template_id).
type InfluencerUserFavorite struct {
	ID               int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID           int    `json:"user_id" gorm:"not null;uniqueIndex:idx_iuf_user_surface_tpl,priority:1;index:idx_iuf_user_surface_saved,priority:1"`
	Surface          string `json:"surface" gorm:"type:varchar(16);not null;uniqueIndex:idx_iuf_user_surface_tpl,priority:2;index:idx_iuf_user_surface_saved,priority:2"`
	TemplateID       string `json:"template_id" gorm:"type:varchar(128);not null;uniqueIndex:idx_iuf_user_surface_tpl,priority:3"`
	TagsSnapshotJSON string `json:"tags_snapshot_json" gorm:"type:text;not null"`
	SavedAt          int64  `json:"saved_at" gorm:"not null;index:idx_iuf_user_surface_saved,priority:3"`
}

func (InfluencerUserFavorite) TableName() string { return "influencer_user_favorites" }

// InfluencerFeedEvent stores idempotent client interaction events and server-recorded remake submits.
type InfluencerFeedEvent struct {
	ID            int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID        int    `json:"user_id" gorm:"not null;uniqueIndex:idx_ife_user_event,priority:1;index:idx_ife_user_created,priority:1;index:idx_ife_user_event_created,priority:1"`
	EventID       string `json:"event_id" gorm:"type:varchar(128);not null;uniqueIndex:idx_ife_user_event,priority:2"`
	Surface       string `json:"surface" gorm:"type:varchar(16);not null;index:idx_ife_surface_event_created,priority:1"`
	SessionID     string `json:"session_id" gorm:"type:varchar(128);not null"`
	RecTraceID    string `json:"rec_trace_id" gorm:"type:varchar(64);not null;index"`
	TemplateID    string `json:"template_id" gorm:"type:varchar(96);not null;index:idx_ife_tpl_event_created,priority:1"`
	SourceChannel string `json:"source_channel" gorm:"type:varchar(32);not null;index"`
	EventType     string `json:"event_type" gorm:"type:varchar(48);not null;index:idx_ife_user_event_created,priority:2;index:idx_ife_tpl_event_created,priority:2;index:idx_ife_surface_event_created,priority:2"`
	Category      string `json:"category" gorm:"type:varchar(64);not null"`
	TagsJSON      string `json:"tags_json" gorm:"type:text;not null"`
	Position      int    `json:"position" gorm:"not null"`
	WatchMs       int64  `json:"watch_ms" gorm:"not null"`
	DurationMs    int64  `json:"duration_ms" gorm:"not null"`
	LoopCount     int    `json:"loop_count" gorm:"not null"`
	CreatedAt     int64  `json:"created_at" gorm:"not null;index:idx_ife_user_created,priority:2;index:idx_ife_user_event_created,priority:3;index:idx_ife_tpl_event_created,priority:3;index:idx_ife_surface_event_created,priority:3"`
}

func (InfluencerFeedEvent) TableName() string { return "influencer_feed_events" }

// InfluencerRecAttribution binds (rec_trace_id, template_id) to the serving channel for conversion tracking.
type InfluencerRecAttribution struct {
	ID                 int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	RecTraceID         string `json:"rec_trace_id" gorm:"type:varchar(64);not null;uniqueIndex:idx_ira_trace_tpl,priority:1"`
	TemplateID         string `json:"template_id" gorm:"type:varchar(96);not null;uniqueIndex:idx_ira_trace_tpl,priority:2"`
	UserID             int    `json:"user_id" gorm:"not null;index"`
	Surface            string `json:"surface" gorm:"type:varchar(16);not null"`
	SourceChannel      string `json:"source_channel" gorm:"type:varchar(32);not null;index"`
	Position           int    `json:"position" gorm:"not null"`
	ImpressionRecorded bool   `json:"impression_recorded" gorm:"column:impression_recorded;not null"`
	CreatedAt          int64  `json:"created_at" gorm:"not null;index"`
}

func (InfluencerRecAttribution) TableName() string { return "influencer_rec_attributions" }

// InfluencerEditorialCampaign defines curated editorial boost slots with health auto-pause tracking.
type InfluencerEditorialCampaign struct {
	CampaignID         string `json:"campaign_id" gorm:"type:varchar(64);primaryKey"`
	Surface            string `json:"surface" gorm:"type:varchar(16);not null;index:idx_iec_surface_status,priority:1"`
	TemplateID         string `json:"template_id" gorm:"type:varchar(96);not null;index"`
	Title              string `json:"title" gorm:"type:varchar(128);not null"`
	StartAt            int64  `json:"start_at" gorm:"not null"`
	EndAt              int64  `json:"end_at" gorm:"not null"`
	Priority           int    `json:"priority" gorm:"not null"`
	Status             string `json:"status" gorm:"type:varchar(32);not null;index:idx_iec_surface_status,priority:2"`
	ImpressionsTotal   int64  `json:"impressions_total" gorm:"not null"`
	RemakeSubmitsTotal int64  `json:"remake_submits_total" gorm:"not null"`
	HealthAlertAt      int64  `json:"health_alert_at" gorm:"not null"`
	CreatedAt          int64  `json:"created_at" gorm:"not null"`
	UpdatedAt          int64  `json:"updated_at" gorm:"not null"`
}

func (InfluencerEditorialCampaign) TableName() string { return "influencer_editorial_campaigns" }

// InfluencerEditorialExposure tracks consecutive unclicked editorial impressions per user, surface, and template.
type InfluencerEditorialExposure struct {
	ID             int64  `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID         int    `json:"user_id" gorm:"not null;uniqueIndex:idx_iee_user_surface_tpl,priority:1"`
	Surface        string `json:"surface" gorm:"type:varchar(16);not null;uniqueIndex:idx_iee_user_surface_tpl,priority:2"`
	TemplateID     string `json:"template_id" gorm:"type:varchar(96);not null;uniqueIndex:idx_iee_user_surface_tpl,priority:3"`
	UnclickedCount int    `json:"unclicked_count" gorm:"not null"`
	UpdatedAt      int64  `json:"updated_at" gorm:"not null"`
}

func (InfluencerEditorialExposure) TableName() string { return "influencer_editorial_exposures" }

// EncodeStringSliceJSON serializes a string slice to compact JSON for cross-DB text columns.
func EncodeStringSliceJSON(items []string) string {
	if len(items) == 0 {
		return "[]"
	}
	raw, err := common.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

// DecodeStringSliceJSON deserializes a JSON string array from a text column.
func DecodeStringSliceJSON(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	if err := common.UnmarshalJsonStr(raw, &out); err != nil {
		return nil
	}
	return out
}

// EncodeIntSliceJSON serializes an int slice to JSON.
func EncodeIntSliceJSON(items []int) string {
	if len(items) == 0 {
		return "[]"
	}
	raw, err := common.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

// DecodeIntSliceJSON deserializes a JSON int array from a text column.
func DecodeIntSliceJSON(raw string) []int {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []int
	if err := common.UnmarshalJsonStr(raw, &out); err != nil {
		return nil
	}
	return out
}

// EncodeFloatMapJSON serializes a tag-weight map to JSON.
func EncodeFloatMapJSON(m map[string]float64) string {
	if len(m) == 0 {
		return "{}"
	}
	raw, err := common.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// DecodeFloatMapJSON deserializes a tag-weight map from JSON.
func DecodeFloatMapJSON(raw string) map[string]float64 {
	out := make(map[string]float64)
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = common.UnmarshalJsonStr(raw, &out)
	return out
}

// EncodeInt64MapJSON serializes an expiry map (e.g. template_id -> expire_at_sec) to JSON.
func EncodeInt64MapJSON(m map[string]int64) string {
	if len(m) == 0 {
		return "{}"
	}
	raw, err := common.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(raw)
}

// DecodeInt64MapJSON deserializes an expiry map from JSON.
func DecodeInt64MapJSON(raw string) map[string]int64 {
	out := make(map[string]int64)
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = common.UnmarshalJsonStr(raw, &out)
	return out
}

// InfluencerTemplateSeed describes a catalog template synced into influencer_template_features.
type InfluencerTemplateSeed struct {
	TemplateID string
	Category   string
	Tags       []string
	Duration   int
	Width      int
	Height     int
}

// UpsertInfluencerTemplateFeatures inserts missing catalog template feature rows while
// preserving existing dynamic stats, pool_stage, and cold-start routing state.
func UpsertInfluencerTemplateFeatures(ctx context.Context, surface string, items []InfluencerTemplateSeed) error {
	if len(items) == 0 {
		return nil
	}
	nowSec := time.Now().Unix()
	for _, item := range items {
		tplID := strings.TrimSpace(item.TemplateID)
		if tplID == "" {
			continue
		}
		inferred := influencer.InferExploreFeatureMetadata(item.Category, item.Tags, item.Duration, item.Width, item.Height)
		row := InfluencerTemplateFeature{
			Surface:                  surface,
			TemplateID:               tplID,
			Category:                 inferred.Category,
			TagsJSON:                 EncodeStringSliceJSON(influencer.NormalizeExploreTags(item.Tags)),
			ActionTypesJSON:          EncodeStringSliceJSON(inferred.ActionTypes),
			AestheticStylesJSON:      EncodeStringSliceJSON(inferred.AestheticStyles),
			OutfitTagsJSON:           EncodeStringSliceJSON(inferred.OutfitTags),
			SceneTagsJSON:            EncodeStringSliceJSON(inferred.SceneTags),
			UseCasesJSON:             EncodeStringSliceJSON(inferred.UseCases),
			Framing:                  inferred.Framing,
			MotionIntensity:          inferred.MotionIntensity,
			DurationBucket:           inferred.DurationBucket,
			IsFemaleSolo:             inferred.IsFemaleSolo,
			RemakeFeasibility:        inferred.RemakeFeasibility,
			PoolStage:                influencer.PoolStageActive,
			ColdStartScopeType:       influencer.ColdStartScopeGlobal,
			ColdStartTargetUsersJSON: "[]",
			ColdStartTargetTagsJSON:  "[]",
			EmbeddingJSON:            "[]",
			BayesianCVR:              influencer.DefaultBayesianBaseP0,
			CreatedAt:                nowSec,
			UpdatedAt:                nowSec,
		}
		res := DB.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "surface"}, {Name: "template_id"}},
			DoNothing: true,
		}).Create(&row)
		if res.Error != nil {
			return res.Error
		}
	}
	return nil
}

// ListInfluencerTemplateFeatures returns all feature rows for surface keyed by template_id.
func ListInfluencerTemplateFeatures(ctx context.Context, surface string) (map[string]InfluencerTemplateFeature, error) {
	var rows []InfluencerTemplateFeature
	if err := DB.WithContext(ctx).Where("surface = ?", surface).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[string]InfluencerTemplateFeature, len(rows))
	for _, r := range rows {
		out[r.TemplateID] = r
	}
	return out, nil
}

// GetOrInitInfluencerUserProfile loads a user's recommendation profile or returns an unsaved default.
func GetOrInitInfluencerUserProfile(ctx context.Context, userID int) (*InfluencerUserProfile, error) {
	var profile InfluencerUserProfile
	err := DB.WithContext(ctx).Where("user_id = ?", userID).First(&profile).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &InfluencerUserProfile{
			UserID:                userID,
			OnboardingStatus:      influencer.OnboardingStatusPending,
			OnboardingTagsJSON:    "[]",
			InferredStyleTagsJSON: "[]",
			ShortTagWeightsJSON:   "{}",
			LongTagWeightsJSON:    "{}",
			ImportTagBoostJSON:    "{}",
			StylingPrefTagsJSON:   "[]",
			DislikedTemplatesJSON: "{}",
			DislikedTagsJSON:      "{}",
			PendingPushbackJSON:   "[]",
			UpdatedAt:             time.Now().Unix(),
		}, nil
	}
	if err != nil {
		return nil, err
	}
	normalizeInfluencerUserProfileDefaults(&profile)
	return &profile, nil
}

// SaveInfluencerUserProfile inserts or updates the full user profile row.
func SaveInfluencerUserProfile(ctx context.Context, profile *InfluencerUserProfile) error {
	normalizeInfluencerUserProfileDefaults(profile)
	profile.UpdatedAt = time.Now().Unix()
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}},
		UpdateAll: true,
	}).Create(profile).Error
}

func normalizeInfluencerUserProfileDefaults(profile *InfluencerUserProfile) {
	if profile.OnboardingStatus == "" {
		profile.OnboardingStatus = influencer.OnboardingStatusPending
	}
	if profile.OnboardingTagsJSON == "" {
		profile.OnboardingTagsJSON = "[]"
	}
	if profile.InferredStyleTagsJSON == "" {
		profile.InferredStyleTagsJSON = "[]"
	}
	if profile.ShortTagWeightsJSON == "" {
		profile.ShortTagWeightsJSON = "{}"
	}
	if profile.LongTagWeightsJSON == "" {
		profile.LongTagWeightsJSON = "{}"
	}
	if profile.ImportTagBoostJSON == "" {
		profile.ImportTagBoostJSON = "{}"
	}
	if profile.StylingPrefTagsJSON == "" {
		profile.StylingPrefTagsJSON = "[]"
	}
	if profile.DislikedTemplatesJSON == "" {
		profile.DislikedTemplatesJSON = "{}"
	}
	if profile.DislikedTagsJSON == "" {
		profile.DislikedTagsJSON = "{}"
	}
	if profile.PendingPushbackJSON == "" {
		profile.PendingPushbackJSON = "[]"
	}
}

// MutateInfluencerUserProfile atomically locks, updates, and persists a user's recommendation profile.
func MutateInfluencerUserProfile(ctx context.Context, userID int, fn func(p *InfluencerUserProfile) error) error {
	nowSec := time.Now().Unix()
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		seed := InfluencerUserProfile{UserID: userID, UpdatedAt: nowSec}
		normalizeInfluencerUserProfileDefaults(&seed)
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoNothing: true,
		}).Create(&seed).Error; err != nil {
			return err
		}
		var profile InfluencerUserProfile
		if err := lockForUpdate(tx).Where("user_id = ?", userID).First(&profile).Error; err != nil {
			return err
		}
		normalizeInfluencerUserProfileDefaults(&profile)
		if err := fn(&profile); err != nil {
			return err
		}
		normalizeInfluencerUserProfileDefaults(&profile)
		profile.UpdatedAt = nowSec
		return tx.Save(&profile).Error
	})
}

// UpdateInfluencerUserPushback updates only pending_pushback_json without resetting UpdatedAt or decaying weights.
func UpdateInfluencerUserPushback(ctx context.Context, userID int, pending []string) error {
	return DB.WithContext(ctx).Model(&InfluencerUserProfile{}).
		Where("user_id = ?", userID).
		UpdateColumn("pending_pushback_json", EncodeStringSliceJSON(pending)).Error
}

// AppendInfluencerUserPendingPushback atomically appends templateID to pending_pushback_json
// (deduplicated, capped at 20) without touching UpdatedAt or decaying existing tag weights.
func AppendInfluencerUserPendingPushback(ctx context.Context, userID int, templateID string) error {
	tplID := strings.TrimSpace(templateID)
	if userID <= 0 || tplID == "" {
		return nil
	}
	nowSec := time.Now().Unix()
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		seed := InfluencerUserProfile{UserID: userID, UpdatedAt: nowSec}
		normalizeInfluencerUserProfileDefaults(&seed)
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoNothing: true,
		}).Create(&seed).Error; err != nil {
			return err
		}
		var profile InfluencerUserProfile
		if err := lockForUpdate(tx).Select("user_id", "pending_pushback_json").Where("user_id = ?", userID).First(&profile).Error; err != nil {
			return err
		}
		items := DecodeStringSliceJSON(profile.PendingPushbackJSON)
		for _, existing := range items {
			if existing == tplID {
				return nil
			}
		}
		items = append([]string{tplID}, items...)
		if len(items) > influencer.DefaultPendingPushbackMax {
			items = items[:influencer.DefaultPendingPushbackMax]
		}
		return tx.Model(&InfluencerUserProfile{}).
			Where("user_id = ?", userID).
			UpdateColumn("pending_pushback_json", EncodeStringSliceJSON(items)).Error
	})
}

// ListInfluencerUserFavorites returns up to limit favorites ordered by saved_at DESC.
func ListInfluencerUserFavorites(ctx context.Context, userID int, surface string, limit int) ([]InfluencerUserFavorite, error) {
	if limit <= 0 || limit > influencer.DefaultFavoriteLimit {
		limit = influencer.DefaultFavoriteLimit
	}
	var rows []InfluencerUserFavorite
	err := DB.WithContext(ctx).
		Where("user_id = ? AND surface = ?", userID, surface).
		Order("saved_at DESC, id DESC").
		Limit(limit).
		Find(&rows).Error
	return rows, err
}

// UpsertInfluencerUserFavorite idempotently bookmarks templateID and returns created=true only on first insert.
func UpsertInfluencerUserFavorite(ctx context.Context, userID int, surface, templateID string, tags []string, savedAtMs int64) (bool, error) {
	if savedAtMs <= 0 {
		savedAtMs = time.Now().UnixMilli()
	}
	row := InfluencerUserFavorite{
		UserID:           userID,
		Surface:          surface,
		TemplateID:       templateID,
		TagsSnapshotJSON: EncodeStringSliceJSON(influencer.NormalizeExploreTags(tags)),
		SavedAt:          savedAtMs,
	}
	res := DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "surface"}, {Name: "template_id"}},
		DoNothing: true,
	}).Create(&row)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// DeleteInfluencerUserFavorite idempotently removes a bookmark and returns its stored tag snapshot.
func DeleteInfluencerUserFavorite(ctx context.Context, userID int, surface, templateID string) (bool, []string, error) {
	var deleted bool
	var snapshot []string
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing InfluencerUserFavorite
		findErr := tx.Where("user_id = ? AND surface = ? AND template_id = ?", userID, surface, templateID).First(&existing).Error
		if errors.Is(findErr, gorm.ErrRecordNotFound) {
			return nil
		}
		if findErr != nil {
			return findErr
		}
		snapshot = DecodeStringSliceJSON(existing.TagsSnapshotJSON)
		res := tx.Delete(&InfluencerUserFavorite{}, existing.ID)
		if res.Error != nil {
			return res.Error
		}
		deleted = res.RowsAffected > 0
		return nil
	})
	return deleted, snapshot, err
}

// RecordInfluencerFeedEventsBatch inserts events idempotently by (user_id, event_id) and returns only newly inserted rows.
func RecordInfluencerFeedEventsBatch(ctx context.Context, events []InfluencerFeedEvent) ([]InfluencerFeedEvent, error) {
	if len(events) == 0 {
		return nil, nil
	}
	inserted := make([]InfluencerFeedEvent, 0, len(events))
	for _, ev := range events {
		if strings.TrimSpace(ev.EventID) == "" || ev.UserID <= 0 {
			continue
		}
		if ev.Surface == "" {
			ev.Surface = influencer.FeedSurfaceApp
		}
		if ev.TagsJSON == "" {
			ev.TagsJSON = "[]"
		}
		res := DB.WithContext(ctx).Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "event_id"}},
			DoNothing: true,
		}).Create(&ev)
		if res.Error != nil {
			return nil, res.Error
		}
		if res.RowsAffected > 0 {
			inserted = append(inserted, ev)
		}
	}
	return inserted, nil
}

// InfluencerDayStartUTC8 returns the Unix second timestamp for 00:00:00 UTC+8 on now's date.
func InfluencerDayStartUTC8(now time.Time) int64 {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	local := now.In(loc)
	return time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc).Unix()
}

// CountUserTagCategorySelectsTodayBatch counts today's (UTC+8) category_select events across all
// requested keys in a single query.
func CountUserTagCategorySelectsTodayBatch(ctx context.Context, userID int, tags []string, now time.Time) (map[string]int, error) {
	counts := make(map[string]int, len(tags))
	if userID <= 0 || len(tags) == 0 {
		return counts, nil
	}
	wanted := make(map[string]bool, len(tags))
	for _, t := range tags {
		if t != "" {
			wanted[t] = true
			counts[t] = 0
		}
	}
	if len(wanted) == 0 {
		return counts, nil
	}
	dayStart := InfluencerDayStartUTC8(now)
	var events []InfluencerFeedEvent
	err := DB.WithContext(ctx).
		Select("category", "tags_json").
		Where("user_id = ? AND event_type = ? AND created_at >= ?", userID, "category_select", dayStart).
		Find(&events).Error
	if err != nil {
		return nil, err
	}
	for _, ev := range events {
		matched := map[string]bool{}
		if ev.Category != "" && wanted[ev.Category] {
			matched[ev.Category] = true
		}
		for _, t := range DecodeStringSliceJSON(ev.TagsJSON) {
			if wanted[t] {
				matched[t] = true
			}
		}
		for k := range matched {
			counts[k]++
		}
	}
	return counts, nil
}

// CountUserTagCategorySelectsToday returns how many category_select events for tag were recorded today (UTC+8).
func CountUserTagCategorySelectsToday(ctx context.Context, userID int, tag string, now time.Time) (int, error) {
	counts, err := CountUserTagCategorySelectsTodayBatch(ctx, userID, []string{tag}, now)
	if err != nil {
		return 0, err
	}
	return counts[tag], nil
}

// ListUserRemadeTemplateIDs7d returns template IDs the user submitted remakes for in the last 7 days.
func ListUserRemadeTemplateIDs7d(ctx context.Context, userID int, nowSec int64) (map[string]bool, error) {
	out := make(map[string]bool)
	var rows []InfluencerFeedEvent
	err := DB.WithContext(ctx).
		Select("template_id").
		Where("user_id = ? AND event_type = ? AND created_at >= ?", userID, "remake_submit", nowSec-7*24*3600).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.TemplateID != "" {
			out[r.TemplateID] = true
		}
	}
	return out, nil
}

// ListUserFatiguedTemplateIDs72h returns templates with >= 3 impressions and 0 opens/clicks in the past 72h.
func ListUserFatiguedTemplateIDs72h(ctx context.Context, userID int, nowSec int64) (map[string]bool, error) {
	out := make(map[string]bool)
	var rows []InfluencerFeedEvent
	err := DB.WithContext(ctx).
		Select("template_id", "event_type").
		Where("user_id = ? AND created_at >= ? AND event_type IN ?", userID, nowSec-72*3600, []string{"template_impression", "template_open", "remake_click", "remake_submit"}).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	imps := map[string]int{}
	clicked := map[string]bool{}
	for _, r := range rows {
		if r.TemplateID == "" {
			continue
		}
		if r.EventType == "template_impression" {
			imps[r.TemplateID]++
		} else {
			clicked[r.TemplateID] = true
		}
	}
	for id, n := range imps {
		if n >= 3 && !clicked[id] {
			out[id] = true
		}
	}
	return out, nil
}

// RecordInfluencerRecAttributions persists (rec_trace_id, template_id) -> source_channel rows in bulk idempotently.
func RecordInfluencerRecAttributions(ctx context.Context, rows []InfluencerRecAttribution) error {
	clean := make([]InfluencerRecAttribution, 0, len(rows))
	for _, row := range rows {
		if row.RecTraceID == "" || row.TemplateID == "" || row.UserID <= 0 {
			continue
		}
		clean = append(clean, row)
	}
	if len(clean) == 0 {
		return nil
	}
	return DB.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "rec_trace_id"}, {Name: "template_id"}},
		DoNothing: true,
	}).CreateInBatches(&clean, 40).Error
}

// LookupInfluencerRecAttribution looks up the serving channel scoped strictly to userID (blocking cross-user hijacking).
func LookupInfluencerRecAttribution(ctx context.Context, userID int, recTraceID, templateID string) (*InfluencerRecAttribution, error) {
	if userID <= 0 || recTraceID == "" || templateID == "" {
		return nil, nil
	}
	var row InfluencerRecAttribution
	err := DB.WithContext(ctx).
		Where("rec_trace_id = ? AND template_id = ? AND user_id = ?", recTraceID, templateID, userID).
		First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// ClaimEditorialImpression atomically claims the first editorial impression for (user_id, rec_trace_id, template_id).
func ClaimEditorialImpression(ctx context.Context, userID int, recTraceID, templateID string) (bool, error) {
	if userID <= 0 || recTraceID == "" || templateID == "" {
		return false, nil
	}
	res := DB.WithContext(ctx).Model(&InfluencerRecAttribution{}).
		Where("user_id = ? AND rec_trace_id = ? AND template_id = ? AND impression_recorded = ?", userID, recTraceID, templateID, false).
		UpdateColumn("impression_recorded", true)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// RecordEditorialExposureEvent updates consecutive unclicked editorial impressions scoped by (user_id, surface, template_id).
func RecordEditorialExposureEvent(ctx context.Context, userID int, surface, templateID string, clicked bool) error {
	if surface == "" {
		surface = influencer.FeedSurfaceApp
	}
	nowSec := time.Now().Unix()
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		seed := InfluencerEditorialExposure{
			UserID:         userID,
			Surface:        surface,
			TemplateID:     templateID,
			UnclickedCount: 0,
			UpdatedAt:      nowSec,
		}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "surface"}, {Name: "template_id"}},
			DoNothing: true,
		}).Create(&seed).Error; err != nil {
			return err
		}
		var row InfluencerEditorialExposure
		if err := lockForUpdate(tx).Where("user_id = ? AND surface = ? AND template_id = ?", userID, surface, templateID).First(&row).Error; err != nil {
			return err
		}
		if clicked {
			row.UnclickedCount = 0
		} else {
			row.UnclickedCount++
		}
		row.UpdatedAt = nowSec
		return tx.Model(&InfluencerEditorialExposure{}).Where("id = ?", row.ID).Updates(map[string]any{
			"unclicked_count": row.UnclickedCount,
			"updated_at":      row.UpdatedAt,
		}).Error
	})
}

// GetExhaustedEditorialTemplateIDs returns editorial template IDs on surface that hit >= maxUnclicked consecutive unclicked impressions.
func GetExhaustedEditorialTemplateIDs(ctx context.Context, userID int, surface string, maxUnclicked int) (map[string]bool, error) {
	if surface == "" {
		surface = influencer.FeedSurfaceApp
	}
	if maxUnclicked <= 0 {
		maxUnclicked = influencer.DefaultEditorialMaxUnck
	}
	out := make(map[string]bool)
	var rows []InfluencerEditorialExposure
	err := DB.WithContext(ctx).
		Select("template_id").
		Where("user_id = ? AND surface = ? AND unclicked_count >= ?", userID, surface, maxUnclicked).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.TemplateID] = true
	}
	return out, nil
}

// ListActiveEditorialCampaigns returns currently running editorial campaigns for surface.
func ListActiveEditorialCampaigns(ctx context.Context, surface string, nowSec int64) ([]InfluencerEditorialCampaign, error) {
	var rows []InfluencerEditorialCampaign
	err := DB.WithContext(ctx).
		Where("surface = ? AND status = ? AND (start_at = 0 OR start_at <= ?) AND (end_at = 0 OR end_at >= ?)", surface, "active", nowSec, nowSec).
		Order("priority DESC, campaign_id ASC").
		Find(&rows).Error
	return rows, err
}

// ListAllEditorialCampaigns returns all editorial campaigns for surface ordered by priority and update time.
func ListAllEditorialCampaigns(ctx context.Context, surface string) ([]InfluencerEditorialCampaign, error) {
	var rows []InfluencerEditorialCampaign
	err := DB.WithContext(ctx).
		Where("surface = ?", surface).
		Order("priority DESC, updated_at DESC").
		Find(&rows).Error
	return rows, err
}

// UpsertInfluencerEditorialCampaign inserts a new campaign or updates only mutable config fields
// while preserving live impression/conversion counters, health_alert_at, created_at, and surface isolation.
func UpsertInfluencerEditorialCampaign(ctx context.Context, c *InfluencerEditorialCampaign) error {
	nowSec := time.Now().Unix()
	if c.Status == "" {
		c.Status = "active"
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing InfluencerEditorialCampaign
		err := tx.Where("campaign_id = ?", c.CampaignID).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if c.CreatedAt == 0 {
				c.CreatedAt = nowSec
			}
			c.UpdatedAt = nowSec
			return tx.Create(c).Error
		}
		if err != nil {
			return err
		}
		if existing.Surface != c.Surface {
			return ErrInfluencerEditorialSurfaceConflict
		}
		if err := tx.Model(&InfluencerEditorialCampaign{}).Where("campaign_id = ?", c.CampaignID).Updates(map[string]any{
			"template_id": c.TemplateID,
			"title":       c.Title,
			"start_at":    c.StartAt,
			"end_at":      c.EndAt,
			"priority":    c.Priority,
			"status":      c.Status,
			"updated_at":  nowSec,
		}).Error; err != nil {
			return err
		}
		c.ImpressionsTotal = existing.ImpressionsTotal
		c.RemakeSubmitsTotal = existing.RemakeSubmitsTotal
		c.HealthAlertAt = existing.HealthAlertAt
		c.CreatedAt = existing.CreatedAt
		c.UpdatedAt = nowSec
		return nil
	})
}

// InfluencerRecMaintenanceOptions configures thresholds for the hourly maintenance pass.
type InfluencerRecMaintenanceOptions struct {
	Surface               string
	ColdStartTargetImps   int64
	ColdStartWidenSeconds int64
	EditorialMinImps      int64
	BaselineFallbackCVR   float64
	AdaptiveColdStart     bool
}

// InfluencerRecMaintenanceSummary records state transitions executed during one maintenance pass.
type InfluencerRecMaintenanceSummary struct {
	RecomputedTemplates int   `json:"recomputed_templates"`
	PromotedToActive    int   `json:"promoted_to_active"`
	DemotedFromCold     int   `json:"demoted_from_cold"`
	WidenedColdStart    int   `json:"widened_cold_start"`
	AutoPausedEditorial int   `json:"auto_paused_editorial"`
	PurgedEvents        int64 `json:"purged_events"`
}

// influencerSharedEventSurfaces returns the telemetry event surfaces that feed
// into the given explore pool surface. Both "app" and "web" share the canonical
// "app" pool while retaining their distinct source surface on event rows.
func influencerSharedEventSurfaces(poolSurface string) []string {
	if poolSurface == influencer.FeedSurfaceApp {
		return []string{influencer.FeedSurfaceApp, influencer.FeedSurfaceWeb}
	}
	return []string{poolSurface}
}

// RunInfluencerRecMaintenancePass recomputes 7d Bayesian CVRs, settles cold-start horse-racing,
// widens narrow-tag cold-start templates after 72h, and auto-pauses underperforming editorial campaigns.
func RunInfluencerRecMaintenancePass(ctx context.Context, nowSec int64, opts InfluencerRecMaintenanceOptions) (InfluencerRecMaintenanceSummary, error) {
	var summary InfluencerRecMaintenanceSummary
	if opts.Surface == "" {
		opts.Surface = influencer.FeedSurfaceApp
	}
	if opts.ColdStartTargetImps <= 0 {
		opts.ColdStartTargetImps = influencer.DefaultColdStartImps
	}
	if opts.ColdStartWidenSeconds <= 0 {
		opts.ColdStartWidenSeconds = influencer.DefaultColdStartWidenH * 3600
	}
	if opts.EditorialMinImps <= 0 {
		opts.EditorialMinImps = influencer.DefaultEditorialMinImps
	}
	if opts.BaselineFallbackCVR <= 0 {
		opts.BaselineFallbackCVR = influencer.DefaultBayesianBaseP0
	}

	windowStart := nowSec - 7*24*3600
	var features []InfluencerTemplateFeature
	if err := DB.WithContext(ctx).Where("surface = ?", opts.Surface).Find(&features).Error; err != nil {
		return summary, err
	}

	// Count 7d impressions, remake_submits, and shallow engagement across all surfaces feeding opts.Surface (sliding window).
	type aggRow struct {
		TemplateID string
		EventType  string
		Cnt        int64
	}
	var aggs []aggRow
	err := DB.WithContext(ctx).Model(&InfluencerFeedEvent{}).
		Select("template_id, event_type, COUNT(*) as cnt").
		Where("surface IN ? AND created_at >= ? AND event_type IN ?", influencerSharedEventSurfaces(opts.Surface), windowStart, []string{
			"template_impression",
			"remake_submit",
			"remake_click",
			"preview_loop_ge2",
			"preview_complete",
			"template_open",
			"template_favorite",
		}).
		Group("template_id, event_type").
		Scan(&aggs).Error
	if err != nil {
		return summary, err
	}
	imps7d := map[string]int64{}
	subs7d := map[string]int64{}
	opens7d := map[string]int64{}
	completes7d := map[string]int64{}
	loops7d := map[string]int64{}
	clicks7d := map[string]int64{}
	favs7d := map[string]int64{}
	var totalImps, totalSubs int64
	for _, a := range aggs {
		switch a.EventType {
		case "template_impression":
			imps7d[a.TemplateID] += a.Cnt
			totalImps += a.Cnt
		case "remake_submit":
			subs7d[a.TemplateID] += a.Cnt
			totalSubs += a.Cnt
		case "template_open":
			opens7d[a.TemplateID] += a.Cnt
		case "preview_complete":
			completes7d[a.TemplateID] += a.Cnt
		case "preview_loop_ge2":
			loops7d[a.TemplateID] += a.Cnt
		case "remake_click":
			clicks7d[a.TemplateID] += a.Cnt
		case "template_favorite":
			favs7d[a.TemplateID] += a.Cnt
		}
	}

	baselineCVR := opts.BaselineFallbackCVR
	if totalImps >= 100 && totalSubs > 0 {
		baselineCVR = float64(totalSubs) / float64(totalImps)
	}
	effectiveColdStartImps := opts.ColdStartTargetImps
	if opts.AdaptiveColdStart {
		eligibleTemplateCount := 0
		for i := range features {
			if features[i].IsFemaleSolo && features[i].PoolStage != influencer.PoolStageDemoted {
				eligibleTemplateCount++
			}
		}
		effectiveColdStartImps = influencer.ComputeAdaptiveColdStartImps(totalImps, eligibleTemplateCount, opts.ColdStartTargetImps)
	}

	// Evaluate cold-start graduates (top 80% active, bottom 20% demoted).
	type graduateCandidate struct {
		feat        InfluencerTemplateFeature
		cvr         float64
		shallowRate float64
		imps        int64
		submits     int64
	}
	readyByCategory := map[string][]graduateCandidate{}
	lowTrafficAdaptive := opts.AdaptiveColdStart && effectiveColdStartImps < 50

	for i := range features {
		f := &features[i]
		// Sliding 7-day metrics reflect the true event window so aged counts drop naturally.
		fImps := imps7d[f.TemplateID]
		fSubs := subs7d[f.TemplateID]
		newCVR := influencer.ComputeBayesianCVR(fSubs, fImps, baselineCVR)
		updates := map[string]any{
			"impressions_7d":    fImps,
			"remake_submits_7d": fSubs,
			"bayesian_cvr":      newCVR,
			"updated_at":        nowSec,
		}
		if canonCat := influencer.NormalizeHomeFeedCategory(f.Category, DecodeStringSliceJSON(f.ActionTypesJSON)); canonCat != "" && canonCat != f.Category {
			updates["category"] = canonCat
			f.Category = canonCat
		}
		if f.PoolStage == influencer.PoolStageColdStart {
			totalCS := max(f.TotalColdStartImps, fImps)
			updates["total_cold_start_imps"] = totalCS
			f.TotalColdStartImps = totalCS
			if totalCS >= effectiveColdStartImps {
				shallowRate := 0.0
				// Compute shallow engagement strictly in low-traffic adaptive mode with valid 7d sample.
				if lowTrafficAdaptive && fImps >= influencer.DefaultColdStartMinImps {
					shallowRate = influencer.ComputeColdStartShallowEngagementRate(
						fImps,
						opens7d[f.TemplateID],
						completes7d[f.TemplateID],
						loops7d[f.TemplateID],
						clicks7d[f.TemplateID],
						favs7d[f.TemplateID],
					)
				}
				readyByCategory[f.Category] = append(readyByCategory[f.Category], graduateCandidate{
					feat:        *f,
					cvr:         newCVR,
					shallowRate: shallowRate,
					imps:        fImps,
					submits:     fSubs,
				})
			} else if f.ColdStartScopeType == influencer.ColdStartScopeNarrowTag &&
				f.ColdStartWidenedAt == 0 &&
				f.ColdStartStartedAt > 0 &&
				nowSec-f.ColdStartStartedAt >= opts.ColdStartWidenSeconds {
				// Failure boundary 1: widen starved narrow-tag cold-start items to aesthetic_bucket after 72h.
				updates["cold_start_scope_type"] = influencer.ColdStartScopeAestheticBucket
				updates["cold_start_widened_at"] = nowSec
				summary.WidenedColdStart++
			} else if f.ColdStartScopeType == influencer.ColdStartScopeAestheticBucket &&
				f.ColdStartWidenedAt > 0 &&
				nowSec-f.ColdStartWidenedAt >= opts.ColdStartWidenSeconds {
				// Second-stage widening: expose starved aesthetic_bucket cold-start items globally after another 72h.
				updates["cold_start_scope_type"] = influencer.ColdStartScopeGlobal
				updates["cold_start_widened_at"] = nowSec
				summary.WidenedColdStart++
			}
		}
		if err := DB.WithContext(ctx).Model(&InfluencerTemplateFeature{}).Where("id = ?", f.ID).Updates(updates).Error; err != nil {
			return summary, err
		}
		summary.RecomputedTemplates++
	}

	for _, group := range readyByCategory {
		sort.SliceStable(group, func(i, j int) bool {
			if lowTrafficAdaptive {
				// Lexicographic tiering guarantees a zero-submit item can never outrank a converting item.
				iHasSub := group[i].submits > 0
				jHasSub := group[j].submits > 0
				if iHasSub != jHasSub {
					return iHasSub
				}
				if !iHasSub {
					if group[i].shallowRate != group[j].shallowRate {
						return group[i].shallowRate > group[j].shallowRate
					}
					if group[i].cvr != group[j].cvr {
						return group[i].cvr > group[j].cvr
					}
					return group[i].feat.TemplateID < group[j].feat.TemplateID
				}
			}
			if group[i].cvr != group[j].cvr {
				return group[i].cvr > group[j].cvr
			}
			if lowTrafficAdaptive && group[i].shallowRate != group[j].shallowRate {
				return group[i].shallowRate > group[j].shallowRate
			}
			return group[i].feat.TemplateID < group[j].feat.TemplateID
		})
		promoteCount := int(math.Ceil(float64(len(group)) * 0.8))
		if len(group) == 1 && group[0].cvr < baselineCVR*0.5 {
			promoteCount = 0
		}
		for idx, item := range group {
			nextStage := influencer.PoolStageActive
			if idx >= promoteCount {
				// Protect high shallow-engagement items only in low-traffic adaptive mode within [15, 50) 7d imps.
				if lowTrafficAdaptive && item.submits == 0 && item.imps >= influencer.DefaultColdStartMinImps && item.imps < 50 && item.shallowRate >= 0.12 {
					summary.PromotedToActive++
				} else {
					nextStage = influencer.PoolStageDemoted
					summary.DemotedFromCold++
				}
			} else {
				summary.PromotedToActive++
			}
			if err := DB.WithContext(ctx).Model(&InfluencerTemplateFeature{}).Where("id = ?", item.feat.ID).Updates(map[string]any{
				"pool_stage": nextStage,
				"updated_at": nowSec,
			}).Error; err != nil {
				return summary, err
			}
		}
	}

	// Failure boundary 3: auto-pause editorial campaigns whose CVR falls below 50% of baseline.
	var campaigns []InfluencerEditorialCampaign
	if err := DB.WithContext(ctx).Where("surface = ? AND status = ?", opts.Surface, "active").Find(&campaigns).Error; err != nil {
		return summary, err
	}
	for i := range campaigns {
		camp := &campaigns[i]
		if camp.ImpressionsTotal < opts.EditorialMinImps {
			continue
		}
		campCVR := float64(camp.RemakeSubmitsTotal) / float64(camp.ImpressionsTotal)
		if campCVR < baselineCVR*0.5 {
			res := DB.WithContext(ctx).Model(&InfluencerEditorialCampaign{}).
				Where("campaign_id = ? AND status = ?", camp.CampaignID, "active").
				Updates(map[string]any{
					"status":          "auto_paused",
					"health_alert_at": nowSec,
					"updated_at":      nowSec,
				})
			if res.Error != nil {
				return summary, res.Error
			}
			if res.RowsAffected > 0 {
				summary.AutoPausedEditorial++
			}
		}
	}

	// Prune events and attributions older than 90 days.
	cutoff := nowSec - InfluencerEventTTLSeconds
	purgeRes := DB.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&InfluencerFeedEvent{})
	if purgeRes.Error != nil {
		return summary, purgeRes.Error
	}
	summary.PurgedEvents = purgeRes.RowsAffected
	if err := DB.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&InfluencerRecAttribution{}).Error; err != nil {
		return summary, err
	}
	return summary, nil
}
