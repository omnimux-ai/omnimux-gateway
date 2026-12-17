package model

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const influencerVideoRefBackfilledOptionKey = "influencer_video_references_backfilled"

// InfluencerVideoReference stores an indexed ownership mapping from a user and
// normalized reference video URL hash to the exact URL referenced by motion tasks.
type InfluencerVideoReference struct {
	ID        int64     `json:"id" gorm:"primaryKey;autoIncrement"`
	UserID    int       `json:"user_id" gorm:"not null;uniqueIndex:idx_inf_video_ref_user_hash"`
	URLHash   string    `json:"url_hash" gorm:"type:varchar(64);not null;uniqueIndex:idx_inf_video_ref_user_hash"`
	URL       string    `json:"url" gorm:"type:text;not null"`
	CreatedAt time.Time `json:"created_at" gorm:"index;not null"`
}

func (InfluencerVideoReference) TableName() string {
	return "influencer_video_references"
}

// InfluencerVideoReferenceURLHash returns the lowercase hex SHA-256 of trimmed rawURL.
func InfluencerVideoReferenceURLHash(rawURL string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(rawURL)))
	return fmt.Sprintf("%x", sum)
}

// RecordInfluencerVideoReferences idempotently records ownership links between
// userID and one or more reference video URLs.
func RecordInfluencerVideoReferences(ctx context.Context, userID int, urls ...string) error {
	if DB == nil || userID <= 0 || len(urls) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(urls))
	rows := make([]InfluencerVideoReference, 0, len(urls))
	now := time.Now()
	for _, raw := range urls {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		rows = append(rows, InfluencerVideoReference{
			UserID:    userID,
			URLHash:   InfluencerVideoReferenceURLHash(trimmed),
			URL:       trimmed,
			CreatedAt: now,
		})
	}
	if len(rows) == 0 {
		return nil
	}
	return DB.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&rows).Error
}

// HasInfluencerVideoReference reports whether userID has a recorded reference
// matching rawURL using the indexed (user_id, url_hash) lookup.
func HasInfluencerVideoReference(ctx context.Context, userID int, rawURL string) (bool, error) {
	if DB == nil {
		return false, errors.New("video reference records unavailable")
	}
	trimmed := strings.TrimSpace(rawURL)
	if userID <= 0 || trimmed == "" {
		return false, nil
	}
	var rows []InfluencerVideoReference
	err := DB.WithContext(ctx).
		Select("id").
		Where("user_id = ? AND url_hash = ? AND url = ?", userID, InfluencerVideoReferenceURLHash(trimmed), trimmed).
		Limit(1).
		Find(&rows).Error
	return len(rows) > 0, err
}

// BackfillInfluencerVideoReferences idempotently populates
// influencer_video_references from historical influencer_motion tasks and marks
// completion in options so subsequent startups stay O(1).
func BackfillInfluencerVideoReferences() error {
	if DB == nil || !DB.Migrator().HasTable(&Task{}) || !DB.Migrator().HasTable(&InfluencerVideoReference{}) {
		return nil
	}
	hasOptions := DB.Migrator().HasTable(&Option{})
	if hasOptions {
		var marker Option
		err := DB.Where(&Option{Key: influencerVideoRefBackfilledOptionKey}).First(&marker).Error
		if err == nil && marker.Value == "1" {
			return nil
		}
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}

	type videoRefKey struct {
		userID int
		url    string
	}
	var tasks []Task
	if err := DB.Select("id", "user_id", "properties").
		Where("action = ?", constant.TaskActionInfluencerMotion).
		FindInBatches(&tasks, 200, func(_ *gorm.DB, _ int) error {
			seen := make(map[videoRefKey]struct{}, len(tasks)*2)
			batchRows := make([]InfluencerVideoReference, 0, len(tasks))
			now := time.Now()
			for _, task := range tasks {
				if task.UserId <= 0 {
					continue
				}
				var input struct {
					VideoURL          string `json:"video_url"`
					PreparedVideoURL  string `json:"prepared_video_url"`
					VideoReferenceURL string `json:"video_reference_url"`
				}
				if common.UnmarshalJsonStr(task.Properties.Input, &input) != nil {
					continue
				}
				for _, raw := range []string{input.VideoURL, input.PreparedVideoURL, input.VideoReferenceURL} {
					trimmed := strings.TrimSpace(raw)
					if trimmed == "" {
						continue
					}
					key := videoRefKey{userID: task.UserId, url: trimmed}
					if _, exists := seen[key]; exists {
						continue
					}
					seen[key] = struct{}{}
					batchRows = append(batchRows, InfluencerVideoReference{
						UserID:    task.UserId,
						URLHash:   InfluencerVideoReferenceURLHash(trimmed),
						URL:       trimmed,
						CreatedAt: now,
					})
				}
			}
			if len(batchRows) == 0 {
				return nil
			}
			return DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&batchRows).Error
		}).Error; err != nil {
		return err
	}

	if hasOptions {
		if err := DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&Option{Key: influencerVideoRefBackfilledOptionKey, Value: "1"}).Error; err != nil {
			return err
		}
		if err := DB.Model(&Option{}).Where(&Option{Key: influencerVideoRefBackfilledOptionKey}).Update("value", "1").Error; err != nil {
			return err
		}
	}
	return nil
}
