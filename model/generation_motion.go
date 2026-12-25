package model

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	GenerationMotionPlanRunning = "running"
	GenerationMotionPlanReady   = "ready"
	GenerationMotionPlanFailed  = "failed"
	GenerationMotionPlanUnknown = "unknown"

	GenerationMotionPathDepth          = "depth"
	GenerationMotionPathLegacy         = "legacy_two_turn"
	GenerationMotionPathStaticFallback = "static_fallback"
)

var validGenerationMotionPaths = []string{
	GenerationMotionPathDepth,
	GenerationMotionPathLegacy,
	GenerationMotionPathStaticFallback,
}

// GenerationMotionPreparation records durable motion prompt and optional depth
// video planning state before video submission. Details contains credential-free audit data.
type GenerationMotionPreparation struct {
	State         string          `json:"state"`
	Path          string          `json:"path,omitempty"`
	StartedAt     int64           `json:"started_at"`
	FinishedAt    int64           `json:"finished_at,omitempty"`
	Prompt        string          `json:"prompt,omitempty"`
	VideoURL      string          `json:"video_url,omitempty"`
	StyleVideoURL string          `json:"style_video_url,omitempty"`
	Details       json.RawMessage `json:"details,omitempty"`
}

func cloneGenerationMotionPreparation(src *GenerationMotionPreparation) *GenerationMotionPreparation {
	if src == nil {
		return nil
	}
	cloned := *src
	if src.Details != nil {
		cloned.Details = append(json.RawMessage(nil), src.Details...)
	}
	return &cloned
}

// BeginGenerationMotionPreparation durably fences one motion planning lifecycle.
// An interrupted running record transitions to unknown so the worker never
// automatically replays the planning calls or charges after a crash.
func BeginGenerationMotionPreparation(ctx context.Context, task *Task, scanner *SystemTask, runnerID string) (*GenerationMotionPreparation, bool, error) {
	var (
		saved *GenerationMotionPreparation
		begun bool
	)
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockGenerationPreparationTask(tx, task, scanner, runnerID, "motion preparation")
		if err != nil {
			return err
		}
		preparation := current.PrivateData.MotionPreparation
		if preparation == nil {
			created := &GenerationMotionPreparation{
				State:     GenerationMotionPlanRunning,
				StartedAt: common.GetTimestamp(),
			}
			current.PrivateData.MotionPreparation = created
			if err := tx.Model(&Task{}).Where("id = ? AND status = ?", current.ID, TaskStatusClaimed).Update("private_data", current.PrivateData).Error; err != nil {
				return err
			}
			saved = cloneGenerationMotionPreparation(created)
			begun = true
			return nil
		}
		switch preparation.State {
		case GenerationMotionPlanRunning:
			preparation.State = GenerationMotionPlanUnknown
			preparation.FinishedAt = common.GetTimestamp()
			if err := tx.Model(&Task{}).Where("id = ? AND status = ?", current.ID, TaskStatusClaimed).Update("private_data", current.PrivateData).Error; err != nil {
				return err
			}
			saved = cloneGenerationMotionPreparation(preparation)
			return nil
		case GenerationMotionPlanReady, GenerationMotionPlanFailed, GenerationMotionPlanUnknown:
			saved = cloneGenerationMotionPreparation(preparation)
			return nil
		default:
			return errors.New("invalid motion preparation state")
		}
	})
	if err != nil {
		return nil, false, err
	}
	task.PrivateData.MotionPreparation = cloneGenerationMotionPreparation(saved)
	return saved, begun, nil
}

// FinishGenerationMotionPreparation accepts only the current claim's completion
// for a running motion preparation record.
func FinishGenerationMotionPreparation(ctx context.Context, task *Task, scanner *SystemTask, runnerID string, result GenerationMotionPreparation) error {
	if result.State != GenerationMotionPlanReady && result.State != GenerationMotionPlanFailed && result.State != GenerationMotionPlanUnknown {
		return errors.New("invalid motion preparation state")
	}
	if result.State == GenerationMotionPlanReady {
		if strings.TrimSpace(result.Prompt) == "" || len(result.Details) == 0 {
			return errors.New("ready motion preparation requires prompt and audit details")
		}
		if !slices.Contains(validGenerationMotionPaths, result.Path) {
			return errors.New("ready motion preparation requires valid path")
		}
		if result.Path == GenerationMotionPathDepth {
			if strings.TrimSpace(result.VideoURL) == "" {
				return errors.New("depth motion preparation requires video URL")
			}
		} else {
			if result.VideoURL != "" {
				return errors.New("non-depth motion preparation cannot record video URL")
			}
			if result.StyleVideoURL != "" {
				return errors.New("non-depth motion preparation cannot record style video URL")
			}
		}
	} else {
		if result.Prompt != "" || result.VideoURL != "" || result.StyleVideoURL != "" {
			return errors.New("failed or unknown motion preparation cannot store prompt or video URL")
		}
		if result.Path != "" && !slices.Contains(validGenerationMotionPaths, result.Path) {
			return errors.New("invalid motion preparation path")
		}
	}
	if len(result.Details) > 0 {
		var details map[string]any
		if err := common.Unmarshal(result.Details, &details); err != nil || details == nil {
			return errors.New("invalid motion preparation details")
		}
	}

	var saved *GenerationMotionPreparation
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockGenerationPreparationTask(tx, task, scanner, runnerID, "motion preparation")
		if err != nil {
			return err
		}
		preparation := current.PrivateData.MotionPreparation
		if preparation == nil || preparation.State != GenerationMotionPlanRunning {
			return errors.New("motion preparation is not running")
		}
		result.StartedAt = preparation.StartedAt
		result.FinishedAt = common.GetTimestamp()
		if len(result.Details) > 0 {
			result.Details = append(json.RawMessage(nil), result.Details...)
		} else {
			result.Details = nil
		}
		current.PrivateData.MotionPreparation = &result
		if err := tx.Model(&Task{}).Where("id = ? AND status = ?", current.ID, TaskStatusClaimed).Update("private_data", current.PrivateData).Error; err != nil {
			return err
		}
		saved = cloneGenerationMotionPreparation(&result)
		return nil
	})
	if err == nil {
		task.PrivateData.MotionPreparation = cloneGenerationMotionPreparation(saved)
	}
	return err
}
