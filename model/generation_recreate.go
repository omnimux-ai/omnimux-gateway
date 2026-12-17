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
	GenerationRecreatePlanRunning = "running"
	GenerationRecreatePlanReady   = "ready"
	GenerationRecreatePlanFailed  = "failed"
	GenerationRecreatePlanUnknown = "unknown"

	GenerationRecreatePathDirect    = "direct"
	GenerationRecreatePathThreeTurn = "three_turn"
)

var validGenerationRecreatePaths = []string{
	GenerationRecreatePathDirect,
	GenerationRecreatePathThreeTurn,
}

// GenerationRecreatePreparation records durable viral-recreation prompt
// planning state before video submission so worker restarts never replay paid
// planner calls. Details carries credential-free audit metadata only.
type GenerationRecreatePreparation struct {
	State       string          `json:"state"`
	Path        string          `json:"path,omitempty"`
	StartedAt   int64           `json:"started_at"`
	FinishedAt  int64           `json:"finished_at,omitempty"`
	Prompt      string          `json:"prompt,omitempty"`
	DurationSec int             `json:"duration_sec,omitempty"`
	Details     json.RawMessage `json:"details,omitempty"`
}

func cloneGenerationRecreatePreparation(src *GenerationRecreatePreparation) *GenerationRecreatePreparation {
	if src == nil {
		return nil
	}
	cloned := *src
	if src.Details != nil {
		cloned.Details = append(json.RawMessage(nil), src.Details...)
	}
	return &cloned
}

// BeginGenerationRecreatePreparation durably fences one recreate planning
// lifecycle. An interrupted running record transitions to unknown so the worker
// never automatically replays planning calls after a crash or lease loss.
func BeginGenerationRecreatePreparation(ctx context.Context, task *Task, scanner *SystemTask, runnerID string) (*GenerationRecreatePreparation, bool, error) {
	var (
		saved *GenerationRecreatePreparation
		begun bool
	)
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockGenerationPreparationTask(tx, task, scanner, runnerID, "recreate preparation")
		if err != nil {
			return err
		}
		preparation := current.PrivateData.RecreatePreparation
		if preparation == nil {
			created := &GenerationRecreatePreparation{
				State:     GenerationRecreatePlanRunning,
				StartedAt: common.GetTimestamp(),
			}
			current.PrivateData.RecreatePreparation = created
			if err := tx.Model(&Task{}).Where("id = ? AND status = ?", current.ID, TaskStatusClaimed).Update("private_data", current.PrivateData).Error; err != nil {
				return err
			}
			saved = cloneGenerationRecreatePreparation(created)
			begun = true
			return nil
		}
		switch preparation.State {
		case GenerationRecreatePlanRunning:
			preparation.State = GenerationRecreatePlanUnknown
			preparation.FinishedAt = common.GetTimestamp()
			if err := tx.Model(&Task{}).Where("id = ? AND status = ?", current.ID, TaskStatusClaimed).Update("private_data", current.PrivateData).Error; err != nil {
				return err
			}
			saved = cloneGenerationRecreatePreparation(preparation)
			return nil
		case GenerationRecreatePlanReady, GenerationRecreatePlanFailed, GenerationRecreatePlanUnknown:
			saved = cloneGenerationRecreatePreparation(preparation)
			return nil
		default:
			return errors.New("invalid recreate preparation state")
		}
	})
	if err != nil {
		return nil, false, err
	}
	task.PrivateData.RecreatePreparation = cloneGenerationRecreatePreparation(saved)
	return saved, begun, nil
}

// FinishGenerationRecreatePreparation accepts only the current claim's
// completion for a running recreate preparation record, atomically saving any
// non-empty planner traces under the same claim fence.
func FinishGenerationRecreatePreparation(ctx context.Context, task *Task, scanner *SystemTask, runnerID string, result GenerationRecreatePreparation, plannerTraces json.RawMessage) error {
	if result.State != GenerationRecreatePlanReady && result.State != GenerationRecreatePlanFailed && result.State != GenerationRecreatePlanUnknown {
		return errors.New("invalid recreate preparation state")
	}
	if result.State == GenerationRecreatePlanReady {
		if strings.TrimSpace(result.Prompt) == "" || len(result.Details) == 0 {
			return errors.New("ready recreate preparation requires prompt and audit details")
		}
		if result.DurationSec < 5 || result.DurationSec > 30 {
			return errors.New("ready recreate preparation requires valid duration_sec")
		}
		if !slices.Contains(validGenerationRecreatePaths, result.Path) {
			return errors.New("ready recreate preparation requires valid path")
		}
	} else {
		if result.Prompt != "" || result.DurationSec != 0 {
			return errors.New("failed or unknown recreate preparation cannot store prompt or duration")
		}
		if result.Path != "" && !slices.Contains(validGenerationRecreatePaths, result.Path) {
			return errors.New("invalid recreate preparation path")
		}
	}
	if len(result.Details) > 0 {
		var details map[string]any
		if err := common.Unmarshal(result.Details, &details); err != nil || details == nil {
			return errors.New("invalid recreate preparation details")
		}
	}
	var clonedTraces json.RawMessage
	if len(plannerTraces) > 0 {
		clonedTraces = append(json.RawMessage(nil), plannerTraces...)
	}

	var saved *GenerationRecreatePreparation
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := lockGenerationPreparationTask(tx, task, scanner, runnerID, "recreate preparation")
		if err != nil {
			return err
		}
		preparation := current.PrivateData.RecreatePreparation
		if preparation == nil || preparation.State != GenerationRecreatePlanRunning {
			return errors.New("recreate preparation is not running")
		}
		result.StartedAt = preparation.StartedAt
		result.FinishedAt = common.GetTimestamp()
		if len(result.Details) > 0 {
			result.Details = append(json.RawMessage(nil), result.Details...)
		} else {
			result.Details = nil
		}
		current.PrivateData.RecreatePreparation = &result
		if len(clonedTraces) > 0 {
			current.PrivateData.PlannerTraces = clonedTraces
		}
		if err := tx.Model(&Task{}).Where("id = ? AND status = ?", current.ID, TaskStatusClaimed).Update("private_data", current.PrivateData).Error; err != nil {
			return err
		}
		saved = cloneGenerationRecreatePreparation(&result)
		return nil
	})
	if err == nil {
		task.PrivateData.RecreatePreparation = cloneGenerationRecreatePreparation(saved)
		if len(clonedTraces) > 0 {
			task.PrivateData.PlannerTraces = append(json.RawMessage(nil), clonedTraces...)
		}
	}
	return err
}
