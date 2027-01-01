package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// InfluencerWorkCaptionSource identifies the original reference captured on task acceptance.
// An empty value records a new task without a uniquely verified app template.
type InfluencerWorkCaptionSource struct {
	TemplateID string `json:"template_id,omitempty"`
	VideoRef   string `json:"video_ref,omitempty"`
}

// InfluencerExploreOriginalCaption stores private original-post text for a specific catalog media revision.
type InfluencerExploreOriginalCaption struct {
	StorageID      string `json:"-" gorm:"type:varchar(64);primaryKey"`
	Surface        string `json:"-" gorm:"type:varchar(16);not null"`
	TemplateID     string `json:"-" gorm:"type:varchar(128);not null"`
	VideoRef       string `json:"-" gorm:"type:text;not null"`
	SourcePlatform string `json:"-" gorm:"type:varchar(32);not null"`
	SourcePostID   string `json:"-" gorm:"type:varchar(128);not null"`
	Caption        string `json:"-" gorm:"type:text;not null"`
}

func (InfluencerExploreOriginalCaption) TableName() string {
	return "influencer_explore_original_captions"
}

func influencerExploreCaptionStorageID(surface, templateID, videoRef string) string {
	sum := sha256.Sum256([]byte(surface + "\x00" + templateID + "\x00" + videoRef))
	return fmt.Sprintf("%x", sum)
}

func GetInfluencerExploreOriginalCaption(ctx context.Context, surface, templateID, videoRef string) (*InfluencerExploreOriginalCaption, error) {
	if DB == nil {
		return nil, errors.New("original caption storage is unavailable")
	}
	var row InfluencerExploreOriginalCaption
	err := DB.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard}).
		Take(&row, "storage_id = ?", influencerExploreCaptionStorageID(surface, templateID, videoRef)).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if row.Surface != surface || row.TemplateID != templateID || row.VideoRef != videoRef {
		return nil, errors.New("original caption storage identity mismatch")
	}
	return &row, nil
}

// InsertInfluencerExploreOriginalCaption leaves any already recorded pair intact.
func InsertInfluencerExploreOriginalCaption(ctx context.Context, entry InfluencerExploreOriginalCaption) (bool, error) {
	if DB == nil {
		return false, errors.New("original caption storage is unavailable")
	}
	entry.StorageID = influencerExploreCaptionStorageID(entry.Surface, entry.TemplateID, entry.VideoRef)
	result := DB.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard}).
		Clauses(clause.OnConflict{DoNothing: true}).Create(&entry)
	return result.RowsAffected == 1, result.Error
}
