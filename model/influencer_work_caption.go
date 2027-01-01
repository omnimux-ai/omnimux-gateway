package model

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	influencerWorkCaptionLeaseDuration = 30 * time.Second
	influencerWorkCaptionReplayWindow  = 20 * time.Minute
	influencerWorkCaptionReplayLimit   = 32
)

var (
	ErrInfluencerWorkCaptionInProgress = errors.New("work caption request is still in progress")
	ErrInfluencerWorkCaptionConflict   = errors.New("work caption request does not match the current revision")
	ErrInfluencerWorkCaptionFailed     = errors.New("work caption request failed")
	ErrInfluencerWorkCaptionExpired    = errors.New("work caption request expired")
)

// InfluencerWorkCaption stays in the task's private data. Its single lease
// serializes model attempts on one work even across gateway replicas.
type InfluencerWorkCaption struct {
	Source           string                        `json:"source,omitempty"`
	PastedSource     bool                          `json:"pasted_source,omitempty"`
	Caption          string                        `json:"caption,omitempty"`
	Revision         int64                         `json:"revision,omitempty"`
	RequestID        string                        `json:"request_id,omitempty"`
	PreviousRevision int64                         `json:"previous_revision,omitempty"`
	LeaseID          string                        `json:"lease_id,omitempty"`
	ExpiresAt        int64                         `json:"expires_at,omitempty"`
	Failed           bool                          `json:"failed,omitempty"`
	PriorAttempts    []influencerWorkCaptionReplay `json:"prior_attempts,omitempty"`
}

type influencerWorkCaptionReplay struct {
	RequestID string `json:"request_id"`
	Until     int64  `json:"until"`
	Expired   bool   `json:"expired,omitempty"`
}

// CheckRequest returns whether a result can be replayed without spending a
// model call. A replacement is accepted only for the currently displayed
// revision, so a delayed retry cannot overwrite a newer caption.
func (s *InfluencerWorkCaption) CheckRequest(requestID string, previousRevision int64, now time.Time) (bool, error) {
	if s == nil {
		if previousRevision != 0 {
			return false, ErrInfluencerWorkCaptionConflict
		}
		return false, nil
	}
	active := s.LeaseID != "" && s.ExpiresAt > now.UnixMilli()
	if s.RequestID == requestID {
		switch {
		case s.PreviousRevision != previousRevision:
			return false, ErrInfluencerWorkCaptionConflict
		case active:
			return false, ErrInfluencerWorkCaptionInProgress
		case s.LeaseID != "":
			return false, ErrInfluencerWorkCaptionExpired
		case s.Failed:
			return false, ErrInfluencerWorkCaptionFailed
		default:
			return true, nil
		}
	}
	if previousRevision == 0 && s.Caption != "" {
		return true, nil
	}
	if previousRevision != s.Revision {
		return false, ErrInfluencerWorkCaptionConflict
	}
	for _, attempt := range s.PriorAttempts {
		if attempt.RequestID == requestID && attempt.Until > now.UnixMilli() {
			if attempt.Expired {
				return false, ErrInfluencerWorkCaptionExpired
			}
			return false, ErrInfluencerWorkCaptionFailed
		}
	}
	if active {
		return false, ErrInfluencerWorkCaptionInProgress
	}
	return false, nil
}

func ClaimInfluencerWorkCaption(ctx context.Context, userID int, taskID int64, requestID string, previousRevision int64, source string) (state InfluencerWorkCaption, claimed bool, err error) {
	err = updateInfluencerWorkCaption(ctx, userID, taskID, func(current *InfluencerWorkCaption) (bool, error) {
		now := time.Now()
		replay, err := current.CheckRequest(requestID, previousRevision, now)
		state = *current
		if err != nil || replay {
			return false, err
		}
		// Once another request takes this work, retain the previous failed or
		// expired request within the retry window. A delayed transport replay
		// must not spend another call after a newer attempt has also failed.
		current.PriorAttempts = slices.DeleteFunc(current.PriorAttempts, func(attempt influencerWorkCaptionReplay) bool {
			return attempt.Until <= now.UnixMilli()
		})
		if current.RequestID != "" && (current.Failed || current.LeaseID != "") {
			current.PriorAttempts = append(current.PriorAttempts, influencerWorkCaptionReplay{
				RequestID: current.RequestID,
				Until:     now.Add(influencerWorkCaptionReplayWindow).UnixMilli(),
				Expired:   current.LeaseID != "",
			})
			if len(current.PriorAttempts) > influencerWorkCaptionReplayLimit {
				current.PriorAttempts = current.PriorAttempts[len(current.PriorAttempts)-influencerWorkCaptionReplayLimit:]
			}
		}
		current.Source = source
		current.RequestID = requestID
		current.PreviousRevision = previousRevision
		current.LeaseID = common.GetUUID()
		current.ExpiresAt = now.Add(influencerWorkCaptionLeaseDuration).UnixMilli()
		current.Failed = false
		state, claimed = *current, true
		return true, nil
	})
	return state, claimed && err == nil, err
}

// An empty caption records a failed attempt and keeps the last usable result.
func FinishInfluencerWorkCaption(ctx context.Context, userID int, taskID int64, leaseID, caption string) (state InfluencerWorkCaption, err error) {
	err = updateInfluencerWorkCaption(ctx, userID, taskID, func(current *InfluencerWorkCaption) (bool, error) {
		if leaseID == "" || current.LeaseID != leaseID || current.ExpiresAt <= time.Now().UnixMilli() {
			return false, ErrInfluencerWorkCaptionExpired
		}
		current.LeaseID = ""
		current.ExpiresAt = 0
		current.Failed = caption == ""
		if !current.Failed {
			current.Caption = caption
			current.Revision++
		}
		state = *current
		return true, nil
	})
	return state, err
}

// WorkCaptionVideoSourceTaskID returns the archived parent ID of an eligible
// completed video. A direct generation or upload can have no parent task.
func (task *Task) WorkCaptionVideoSourceTaskID() (string, bool) {
	if task.Status != TaskStatusSuccess || !task.ResultRetrievable() {
		return "", false
	}
	switch task.Action {
	case constant.TaskActionInfluencerMotion:
		return "", true
	case constant.TaskActionInfluencerUpscale:
		var input struct {
			MediaType    string `json:"media_type"`
			SourceTaskID string `json:"source_task_id"`
		}
		if common.UnmarshalJsonStr(task.Properties.Input, &input) != nil || input.MediaType != "video" {
			return "", false
		}
		return input.SourceTaskID, true
	default:
		return "", false
	}
}

func LoadInfluencerWorkCaptionParent(ctx context.Context, userID int, taskID string) (*Task, error) {
	var parent Task
	err := DB.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard}).
		Select("id", "task_id", "action", "status", "properties", "private_data").
		Where("user_id = ? AND task_id = ? AND status = ?", userID, taskID, TaskStatusSuccess).
		Where("action IN ?", []string{constant.TaskActionInfluencerMotion, constant.TaskActionInfluencerUpscale}).
		Take(&parent).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && parent.TaskID != taskID {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &parent, nil
}

func updateInfluencerWorkCaption(ctx context.Context, userID int, taskID int64, update func(*InfluencerWorkCaption) (bool, error)) error {
	// The private data column includes both the source and generated text.
	// Even debug SQL traces must not print those values.
	return DB.WithContext(ctx).Session(&gorm.Session{Logger: logger.Discard}).Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			// Take the writer lock before reading on custom SQLite DSNs that
			// use deferred transactions. No task data is changed by this probe.
			if err := tx.Model(&Task{}).Where("id = ? AND 1 = 0", taskID).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
				return err
			}
		}
		var task Task
		if err := lockForUpdate(tx).
			Select("id", "action", "status", "properties", "private_data").
			Where("id = ? AND user_id = ? AND status = ?", taskID, userID, TaskStatusSuccess).
			Where("action IN ?", []string{constant.TaskActionInfluencerMotion, constant.TaskActionInfluencerUpscale}).
			Take(&task).Error; err != nil {
			return err
		}
		if _, eligible := task.WorkCaptionVideoSourceTaskID(); !eligible {
			return gorm.ErrRecordNotFound
		}
		state := task.PrivateData.WorkCaption
		if state == nil {
			state = &InfluencerWorkCaption{}
		}
		write, err := update(state)
		if err != nil || !write {
			return err
		}
		task.PrivateData.WorkCaption = state
		return tx.Model(&task).UpdateColumn("private_data", task.PrivateData).Error
	})
}
