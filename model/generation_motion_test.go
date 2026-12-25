package model

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerationMotionPreparationCachesReadyAndSurvivesNativeHandoff(t *testing.T) {
	task, scanner := newGenerationObjectSwapFixture(t)
	ctx := context.Background()

	preparation, begun, err := BeginGenerationMotionPreparation(ctx, task, scanner, "swap-runner")
	require.NoError(t, err)
	require.True(t, begun)
	require.Equal(t, GenerationMotionPlanRunning, preparation.State)

	details := json.RawMessage(`{"path":"depth","depth_enabled":true,"depth_used":true,"depth_outcome":"received"}`)
	result := GenerationMotionPreparation{
		State:         GenerationMotionPlanReady,
		Path:          GenerationMotionPathDepth,
		Prompt:        "Planned depth motion prompt",
		VideoURL:      "https://files.example/influencer-reference/depth/depth.mp4",
		StyleVideoURL: "https://files.example/influencer-reference/depth/style_blur.mp4",
		Details:       details,
	}
	require.NoError(t, FinishGenerationMotionPreparation(ctx, task, scanner, "swap-runner", result))

	var stored Task
	require.NoError(t, DB.First(&stored, task.ID).Error)
	require.NotNil(t, stored.PrivateData.MotionPreparation)
	assert.Equal(t, GenerationMotionPlanReady, stored.PrivateData.MotionPreparation.State)
	assert.Equal(t, GenerationMotionPathDepth, stored.PrivateData.MotionPreparation.Path)
	assert.Equal(t, "Planned depth motion prompt", stored.PrivateData.MotionPreparation.Prompt)
	assert.Equal(t, "https://files.example/influencer-reference/depth/depth.mp4", stored.PrivateData.MotionPreparation.VideoURL)
	assert.Equal(t, "https://files.example/influencer-reference/depth/style_blur.mp4", stored.PrivateData.MotionPreparation.StyleVideoURL)

	preparation, begun, err = BeginGenerationMotionPreparation(ctx, task, scanner, "swap-runner")
	require.NoError(t, err)
	assert.False(t, begun, "a completed motion plan must be reused, never repeated")
	assert.Equal(t, GenerationMotionPlanReady, preparation.State)
	assert.Equal(t, GenerationMotionPathDepth, preparation.Path)
	assert.Equal(t, "Planned depth motion prompt", preparation.Prompt)
	assert.Equal(t, "https://files.example/influencer-reference/depth/depth.mp4", preparation.VideoURL)
	assert.Equal(t, "https://files.example/influencer-reference/depth/style_blur.mp4", preparation.StyleVideoURL)
	assert.Error(t, FinishGenerationMotionPreparation(ctx, task, scanner, "swap-runner", result), "a late completion cannot overwrite a final result")

	newScanner := &SystemTask{TaskID: "motion-ready-replacement-scanner"}
	require.NoError(t, DB.Model(&SystemTaskLock{}).Where("type = ?", SystemTaskTypeGenerationQueue).Update("task_id", newScanner.TaskID).Error)
	require.NoError(t, RecoverGenerationClaims(ctx, newScanner, "swap-runner"))
	reclaimed, err := ClaimGenerationTasks(ctx, task.UserId, newScanner.TaskID)
	require.NoError(t, err)
	require.Len(t, reclaimed, 1)
	task, scanner = reclaimed[0], newScanner

	preparation, begun, err = BeginGenerationMotionPreparation(ctx, task, scanner, "swap-runner")
	require.NoError(t, err)
	assert.False(t, begun)
	assert.Equal(t, GenerationMotionPlanReady, preparation.State)
	assert.Equal(t, GenerationMotionPathDepth, preparation.Path)
	assert.Equal(t, "Planned depth motion prompt", preparation.Prompt)
	assert.Equal(t, "https://files.example/influencer-reference/depth/depth.mp4", preparation.VideoURL)

	dispatched, err := BeginGenerationDispatch(ctx, task, scanner, "swap-runner")
	require.NoError(t, err)
	require.True(t, dispatched)
	native := &Task{TaskID: task.TaskID, UserId: task.UserId, Status: TaskStatusSubmitted, PrivateData: TaskPrivateData{UpstreamTaskID: "accepted-motion-video"}}
	require.NoError(t, PersistGenerationSubmission(ctx, native, task))

	require.NoError(t, DB.First(&stored, task.ID).Error)
	require.NotNil(t, stored.PrivateData.MotionPreparation)
	assert.Equal(t, GenerationMotionPlanReady, stored.PrivateData.MotionPreparation.State)
	assert.Equal(t, GenerationMotionPathDepth, stored.PrivateData.MotionPreparation.Path)
	assert.Equal(t, "Planned depth motion prompt", stored.PrivateData.MotionPreparation.Prompt)
	assert.Equal(t, "https://files.example/influencer-reference/depth/depth.mp4", stored.PrivateData.MotionPreparation.VideoURL)
}

func TestGenerationMotionPreparationCrashRecoveryDoesNotReplay(t *testing.T) {
	task, scanner := newGenerationObjectSwapFixture(t)
	ctx := context.Background()

	preparation, begun, err := BeginGenerationMotionPreparation(ctx, task, scanner, "swap-runner")
	require.NoError(t, err)
	require.True(t, begun)
	require.Equal(t, GenerationMotionPlanRunning, preparation.State)

	newScanner := &SystemTask{TaskID: "motion-replacement-scanner"}
	require.NoError(t, DB.Model(&SystemTaskLock{}).Where("type = ?", SystemTaskTypeGenerationQueue).Updates(map[string]any{"task_id": newScanner.TaskID, "locked_by": "replacement-runner"}).Error)
	require.NoError(t, RecoverGenerationClaims(ctx, newScanner, "replacement-runner"))
	claimed, err := ClaimGenerationTasks(ctx, task.UserId, newScanner.TaskID)
	require.NoError(t, err)
	require.Len(t, claimed, 1)

	assert.Error(t, FinishGenerationMotionPreparation(ctx, task, scanner, "swap-runner", GenerationMotionPreparation{
		State:   GenerationMotionPlanReady,
		Path:    GenerationMotionPathLegacy,
		Prompt:  "late response",
		Details: []byte(`{"path":"legacy_two_turn"}`),
	}))

	preparation, begun, err = BeginGenerationMotionPreparation(ctx, claimed[0], newScanner, "replacement-runner")
	require.NoError(t, err)
	assert.False(t, begun, "an interrupted running motion plan must transition to unknown instead of replaying")
	assert.Equal(t, GenerationMotionPlanUnknown, preparation.State)
	assert.NotZero(t, preparation.FinishedAt)

	assert.Error(t, FinishGenerationMotionPreparation(ctx, claimed[0], newScanner, "replacement-runner", GenerationMotionPreparation{
		State:   GenerationMotionPlanReady,
		Path:    GenerationMotionPathLegacy,
		Prompt:  "late response",
		Details: []byte(`{}`),
	}))

	preparation, begun, err = BeginGenerationMotionPreparation(ctx, claimed[0], newScanner, "replacement-runner")
	require.NoError(t, err)
	assert.False(t, begun)
	assert.Equal(t, GenerationMotionPlanUnknown, preparation.State)
}

func TestGenerationMotionPreparationFailurePreservesDetailsAndStops(t *testing.T) {
	for _, state := range []string{GenerationMotionPlanFailed, GenerationMotionPlanUnknown} {
		t.Run(state, func(t *testing.T) {
			task, scanner := newGenerationObjectSwapFixture(t)
			ctx := context.Background()

			_, begun, err := BeginGenerationMotionPreparation(ctx, task, scanner, "swap-runner")
			require.NoError(t, err)
			require.True(t, begun)

			details := json.RawMessage(`{"depth_enabled":true,"depth_used":false,"fallback_allowed":false,"depth_outcome":"failed"}`)
			require.NoError(t, FinishGenerationMotionPreparation(ctx, task, scanner, "swap-runner", GenerationMotionPreparation{
				State:   state,
				Details: details,
			}))

			preparation, begun, err := BeginGenerationMotionPreparation(ctx, task, scanner, "swap-runner")
			require.NoError(t, err)
			assert.False(t, begun)
			assert.Equal(t, state, preparation.State)
			assert.Empty(t, preparation.Prompt)
			assert.Empty(t, preparation.VideoURL)
			assert.JSONEq(t, string(details), string(preparation.Details))
		})
	}
}

func TestGenerationMotionPreparationRejectsInvalidCompletion(t *testing.T) {
	task, scanner := newGenerationObjectSwapFixture(t)
	ctx := context.Background()

	_, begun, err := BeginGenerationMotionPreparation(ctx, task, scanner, "swap-runner")
	require.NoError(t, err)
	require.True(t, begun)

	for _, tc := range []struct {
		name   string
		result GenerationMotionPreparation
	}{
		{
			name:   "running state",
			result: GenerationMotionPreparation{State: GenerationMotionPlanRunning},
		},
		{
			name:   "ready missing prompt",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Path: GenerationMotionPathLegacy, Details: []byte(`{}`)},
		},
		{
			name:   "ready missing details",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Path: GenerationMotionPathLegacy, Prompt: "missing audit"},
		},
		{
			name:   "ready invalid details json",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Path: GenerationMotionPathLegacy, Prompt: "invalid audit", Details: []byte(`not json`)},
		},
		{
			name:   "ready non-object details json",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Path: GenerationMotionPathLegacy, Prompt: "non-object audit", Details: []byte(`[]`)},
		},
		{
			name:   "ready missing path",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Prompt: "missing path", Details: []byte(`{}`)},
		},
		{
			name:   "ready invalid path",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Path: "custom", Prompt: "bad path", Details: []byte(`{}`)},
		},
		{
			name:   "ready depth missing video url",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Path: GenerationMotionPathDepth, Prompt: "depth prompt", Details: []byte(`{}`)},
		},
		{
			name:   "ready legacy cannot store video url",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Path: GenerationMotionPathLegacy, Prompt: "legacy prompt", VideoURL: "https://files.example/depth.mp4", Details: []byte(`{}`)},
		},
		{
			name:   "ready static fallback cannot store video url",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Path: GenerationMotionPathStaticFallback, Prompt: "fallback prompt", VideoURL: "https://files.example/depth.mp4", Details: []byte(`{}`)},
		},
		{
			name:   "ready legacy cannot store style video url",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Path: GenerationMotionPathLegacy, Prompt: "legacy prompt", StyleVideoURL: "https://files.example/style.mp4", Details: []byte(`{}`)},
		},
		{
			name:   "ready static fallback cannot store style video url",
			result: GenerationMotionPreparation{State: GenerationMotionPlanReady, Path: GenerationMotionPathStaticFallback, Prompt: "fallback prompt", StyleVideoURL: "https://files.example/style.mp4", Details: []byte(`{}`)},
		},
		{
			name:   "failed cannot store prompt",
			result: GenerationMotionPreparation{State: GenerationMotionPlanFailed, Prompt: "failure cannot become video instructions", Details: []byte(`{}`)},
		},
		{
			name:   "failed cannot store style video url",
			result: GenerationMotionPreparation{State: GenerationMotionPlanFailed, StyleVideoURL: "https://files.example/style.mp4", Details: []byte(`{}`)},
		},
		{
			name:   "unknown cannot store video url",
			result: GenerationMotionPreparation{State: GenerationMotionPlanUnknown, VideoURL: "https://files.example/depth.mp4", Details: []byte(`{}`)},
		},
		{
			name:   "unknown cannot store style video url",
			result: GenerationMotionPreparation{State: GenerationMotionPlanUnknown, StyleVideoURL: "https://files.example/style.mp4", Details: []byte(`{}`)},
		},
		{
			name:   "failed invalid path",
			result: GenerationMotionPreparation{State: GenerationMotionPlanFailed, Path: "unknown_path", Details: []byte(`{}`)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Error(t, FinishGenerationMotionPreparation(ctx, task, scanner, "swap-runner", tc.result))
		})
	}

	var stored Task
	require.NoError(t, DB.First(&stored, task.ID).Error)
	require.NotNil(t, stored.PrivateData.MotionPreparation)
	assert.Equal(t, GenerationMotionPlanRunning, stored.PrivateData.MotionPreparation.State)
}

func TestGenerationMotionPreparationFencesAccountClaimAndLease(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, task *Task, scanner *SystemTask) string
	}{
		{
			name: "expired lease",
			mutate: func(t *testing.T, _ *Task, scanner *SystemTask) string {
				require.NoError(t, DB.Model(&SystemTaskLock{}).Where("task_id = ?", scanner.TaskID).Update("locked_until", common.GetTimestamp()-1).Error)
				return "swap-runner"
			},
		},
		{
			name: "claim owner changed",
			mutate: func(t *testing.T, task *Task, _ *SystemTask) string {
				private := task.PrivateData
				queue := *private.GenerationQueue
				queue.ClaimOwner = "new-owner"
				private.GenerationQueue = &queue
				require.NoError(t, DB.Model(&Task{}).Where("id = ?", task.ID).Update("private_data", private).Error)
				return "swap-runner"
			},
		},
		{
			name: "other scanner lease",
			mutate: func(t *testing.T, _ *Task, scanner *SystemTask) string {
				require.NoError(t, DB.Model(&SystemTaskLock{}).Where("task_id = ?", scanner.TaskID).Updates(map[string]any{
					"task_id":   "other-scanner",
					"locked_by": "other-runner",
				}).Error)
				return "swap-runner"
			},
		},
		{
			name: "different runner",
			mutate: func(_ *testing.T, _ *Task, _ *SystemTask) string {
				return "wrong-runner"
			},
		},
		{
			name: "different account",
			mutate: func(t *testing.T, task *Task, _ *SystemTask) string {
				other := User{Username: "other_motion_owner", AffCode: "other_motion_owner", Status: common.UserStatusEnabled}
				require.NoError(t, DB.Create(&other).Error)
				task.UserId = other.Id
				return "swap-runner"
			},
		},
		{
			name: "send already recorded",
			mutate: func(t *testing.T, task *Task, _ *SystemTask) string {
				private := task.PrivateData
				queue := *private.GenerationQueue
				queue.SendStartedAt = common.GetTimestamp()
				private.GenerationQueue = &queue
				require.NoError(t, DB.Model(&Task{}).Where("id = ?", task.ID).Update("private_data", private).Error)
				return "swap-runner"
			},
		},
		{
			name: "disabled account",
			mutate: func(t *testing.T, task *Task, _ *SystemTask) string {
				require.NoError(t, DB.Model(&User{}).Where("id = ?", task.UserId).Update("status", common.UserStatusDisabled).Error)
				return "swap-runner"
			},
		},
		{
			name: "task no longer claimed",
			mutate: func(t *testing.T, task *Task, _ *SystemTask) string {
				require.NoError(t, DB.Model(&Task{}).Where("id = ?", task.ID).Update("status", TaskStatusDispatching).Error)
				return "swap-runner"
			},
		},
		{
			name: "missing generation queue",
			mutate: func(t *testing.T, task *Task, _ *SystemTask) string {
				private := task.PrivateData
				private.GenerationQueue = nil
				require.NoError(t, DB.Model(&Task{}).Where("id = ?", task.ID).Update("private_data", private).Error)
				return "swap-runner"
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task, scanner := newGenerationObjectSwapFixture(t)
			ctx := context.Background()
			_, begun, err := BeginGenerationMotionPreparation(ctx, task, scanner, "swap-runner")
			require.NoError(t, err)
			require.True(t, begun)

			runner := tc.mutate(t, task, scanner)
			_, begun, err = BeginGenerationMotionPreparation(ctx, task, scanner, runner)
			assert.Error(t, err)
			assert.False(t, begun)
			assert.Error(t, FinishGenerationMotionPreparation(ctx, task, scanner, runner, GenerationMotionPreparation{
				State:   GenerationMotionPlanReady,
				Path:    GenerationMotionPathLegacy,
				Prompt:  "forbidden completion",
				Details: []byte(`{}`),
			}))

			var stored Task
			require.NoError(t, DB.First(&stored, task.ID).Error)
			require.NotNil(t, stored.PrivateData.MotionPreparation)
			assert.Equal(t, GenerationMotionPlanRunning, stored.PrivateData.MotionPreparation.State)
		})
	}
}

func TestGenerationMotionPreparationAloneSurvivesValueAndNilRoutingHandoff(t *testing.T) {
	task, scanner := newGenerationObjectSwapFixture(t)
	ctx := context.Background()

	standalone := &Task{
		TaskID: common.GetUUID(),
		UserId: task.UserId,
		Action: "influencer_motion",
		Status: TaskStatusNotStart,
		PrivateData: TaskPrivateData{
			MotionPreparation: &GenerationMotionPreparation{
				State:     GenerationMotionPlanReady,
				Path:      GenerationMotionPathLegacy,
				StartedAt: 10,
				Prompt:    "standalone motion preparation",
				Details:   json.RawMessage(`{"path":"legacy_two_turn"}`),
			},
		},
	}
	require.NoError(t, DB.Create(standalone).Error)
	var reloaded Task
	require.NoError(t, DB.First(&reloaded, standalone.ID).Error)
	require.NotNil(t, reloaded.PrivateData.MotionPreparation, "TaskPrivateData.Value() must not drop MotionPreparation when other fields are zero")
	assert.Equal(t, "standalone motion preparation", reloaded.PrivateData.MotionPreparation.Prompt)

	standaloneSwap := &Task{
		TaskID: common.GetUUID(),
		UserId: task.UserId,
		Action: "influencer_motion",
		Status: TaskStatusNotStart,
		PrivateData: TaskPrivateData{
			ObjectSwapPreparation: &GenerationObjectSwapPreparation{
				State:     GenerationObjectSwapReady,
				StartedAt: 10,
				Prompt:    "standalone swap preparation",
				Details:   json.RawMessage(`{}`),
			},
		},
	}
	require.NoError(t, DB.Create(standaloneSwap).Error)
	var reloadedSwap Task
	require.NoError(t, DB.First(&reloadedSwap, standaloneSwap.ID).Error)
	require.NotNil(t, reloadedSwap.PrivateData.ObjectSwapPreparation, "TaskPrivateData.Value() must not drop ObjectSwapPreparation when other fields are zero")
	assert.Equal(t, "standalone swap preparation", reloadedSwap.PrivateData.ObjectSwapPreparation.Prompt)

	_, begun, err := BeginGenerationMotionPreparation(ctx, task, scanner, "swap-runner")
	require.NoError(t, err)
	require.True(t, begun)
	require.NoError(t, FinishGenerationMotionPreparation(ctx, task, scanner, "swap-runner", GenerationMotionPreparation{
		State:   GenerationMotionPlanReady,
		Path:    GenerationMotionPathLegacy,
		Prompt:  "legacy prompt",
		Details: json.RawMessage(`{"path":"legacy_two_turn"}`),
	}))
	// Verify PersistGenerationSubmission preserves MotionPreparation even when
	// Routing is nil and native carries zero other PrivateData fields.
	task.PrivateData.GenerationQueue.Routing = nil
	private := task.PrivateData
	require.NoError(t, DB.Model(&Task{}).Where("id = ?", task.ID).Update("private_data", private).Error)
	dispatched, err := BeginGenerationDispatch(ctx, task, scanner, "swap-runner")
	require.NoError(t, err)
	require.True(t, dispatched)

	native := &Task{TaskID: task.TaskID, UserId: task.UserId, Status: TaskStatusSubmitted}
	require.NoError(t, PersistGenerationSubmission(ctx, native, task))

	var stored Task
	require.NoError(t, DB.First(&stored, task.ID).Error)
	require.NotNil(t, stored.PrivateData.MotionPreparation)
	assert.Equal(t, GenerationMotionPlanReady, stored.PrivateData.MotionPreparation.State)
	assert.Equal(t, "legacy prompt", stored.PrivateData.MotionPreparation.Prompt)
}
