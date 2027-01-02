package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"
)

// TaskPollingAdaptor 定义轮询所需的最小适配器接口，避免 service -> relay 的循环依赖
type TaskPollingAdaptor interface {
	Init(info *relaycommon.RelayInfo)
	FetchTask(baseURL string, key string, task *model.Task, proxy string) (*http.Response, error)
	ParseTaskResult(task *model.Task, resp *http.Response, body []byte) (*relaycommon.TaskInfo, error)
	// AdjustBillingOnComplete 在任务到达终态（成功/失败）时由轮询循环调用。
	// 返回正数触发差额结算（补扣/退还），返回 0 保持预扣费金额不变。
	AdjustBillingOnComplete(task *model.Task, taskResult *relaycommon.TaskInfo) int
}

type BatchTaskPollingAdaptor interface {
	TaskPollingAdaptor
	FetchMode() string
	FetchBatchTasks(baseURL, key string, tasks []*model.Task, proxy string) (*http.Response, error)
	ParseBatchResult(tasks []*model.Task, resp *http.Response, body []byte) (map[string]*BatchTaskResult, error)
}

const (
	pollClassOK           = "ok"
	pollClassOtherClient  = "other_client"
	pollClassNotFound     = "not_found"
	pollClassAuth         = "auth"
	pollClassTransient    = "transient"
	pollClassUnrecognized = "unrecognized"
	pollClassHookError    = "hook_error"
	pollClassTransport    = "transport_error"
)

type BatchTaskResult struct {
	TaskInfo   relaycommon.TaskInfo
	Action     string
	SubmitTime int64
	StartTime  int64
	FinishTime int64
	Data       any
}

// GetTaskAdaptorFunc 由 main 包注入，用于获取指定平台的任务适配器。
// 打破 service -> relay -> relay/channel -> service 的循环依赖。
var GetTaskAdaptorFunc func(platform constant.TaskPlatform) TaskPollingAdaptor

// BeforeTaskSuccessFunc 由 main 包注入，在任务成功终态 CAS 写入之前执行（例如深度动作视频回贴原音轨并持久化产物）。
// 返回非 nil 错误时保持任务非终态并触发瞬态重试，不直接切为 SUCCESS。
var BeforeTaskSuccessFunc func(ctx context.Context, task *model.Task) error

// OnTaskCompletedFunc 由 main 包注入，在任务成功终态 CAS 赢家提交结算后异步预热持久化产物。
var OnTaskCompletedFunc func(ctx context.Context, task *model.Task)

// SchedulePostUpscaleStage2Func 由 main 包注入，异步推进两阶段视频任务的阶段二提交与交接。
var SchedulePostUpscaleStage2Func func(ctx context.Context, task *model.Task)

// ErrPostUpscaleClaimLost indicates another worker or poller already claimed
// the task's Stage-2 finalizing or degrading transition.
var ErrPostUpscaleClaimLost = errors.New("post-upscale ownership claim lost")

// HandlePostUpscaleStage2FailureFunc 由 main 包注入，按配置策略处理阶段二失败（降级交付或全额退款）。
var HandlePostUpscaleStage2FailureFunc func(ctx context.Context, task *model.Task, reason string, guard model.PostUpscaleGuard) error

// FinalizeTerminalTaskForPostUpscale runs metrics and billing settlement after a
// post-upscale degradation handler wins the terminal CAS transition.
func FinalizeTerminalTaskForPostUpscale(ctx context.Context, task *model.Task) {
	if task == nil {
		return
	}
	TrackFirstVideoSuccess(task)
	finalizeTerminalTask(ctx, nil, task, nil)
}

func postUpscaleStage2TimeoutMinutes() int {
	raw := strings.TrimSpace(os.Getenv("INFLUENCER_1080P_POST_UPSCALE_STAGE2_TIMEOUT_MINUTES"))
	if raw == "" {
		return 20
	}
	parsed, err := strconv.Atoi(raw)
	if err != nil || parsed <= 0 {
		return 20
	}
	return parsed
}

const (
	postUpscaleStaleSubmittingSeconds int64 = 240
	postUpscaleStaleFinalizeSeconds   int64 = 240
)

func updateTaskWithPostUpscaleCAS(task *model.Task, fromStatus model.TaskStatus, snapPU *model.TaskPostUpscalePipeline) (bool, error) {
	if snapPU == nil {
		return task.UpdateWithStatus(fromStatus)
	}
	if curPU := task.PrivateData.PostUpscale; curPU != nil && curPU.State == model.PostUpscaleStateSucceeded {
		return task.UpdateWithPostUpscaleGuard(fromStatus, model.PostUpscaleGuard{
			ExpectedStates:       []string{model.PostUpscaleStateStage2Finalizing},
			CheckAttempt:         true,
			ExpectedAttempt:      snapPU.Stage2Attempts,
			CheckStage2TaskID:    true,
			ExpectedStage2TaskID: snapPU.Stage2UpstreamTaskID,
			CheckFinalizingAt:    true,
			ExpectedFinalizingAt: curPU.Stage2FinalizingAt,
		})
	}
	guard := model.PostUpscaleGuard{
		ExpectedStates: []string{snapPU.State},
	}
	if snapPU.State == model.PostUpscaleStateStage2Polling || snapPU.State == model.PostUpscaleStateStage2Finalizing {
		guard.CheckAttempt = true
		guard.ExpectedAttempt = snapPU.Stage2Attempts
		guard.CheckStage2TaskID = true
		guard.ExpectedStage2TaskID = snapPU.Stage2UpstreamTaskID
	}
	if snapPU.State == model.PostUpscaleStateStage2Finalizing || snapPU.State == model.PostUpscaleStateDegrading720p {
		guard.CheckFinalizingAt = true
		guard.ExpectedFinalizingAt = snapPU.Stage2FinalizingAt
	}
	return task.UpdateWithPostUpscaleGuard(fromStatus, guard)
}

const modelNanoBanana3Upscale = "nano-banana-3"

var (
	influencerImageSweepActions   = []string{"influencer_sheet", "influencer_recreate_analysis"}
	influencerMotionSweepActions  = []string{constant.TaskActionInfluencerMotion}
	influencerUpscaleSweepActions = []string{constant.TaskActionInfluencerUpscale}
)

func isInfluencerVideoUpscaleTask(task *model.Task) bool {
	if task == nil {
		return false
	}
	switch task.Properties.OriginModelName {
	case ModelVolcVideoUpscaleGen, ModelVolcVideoUpscaleStandard, ModelVolcVideoUpscaleFast:
		return true
	case ModelVolcImageUpscale, modelNanoBanana3Upscale:
		return false
	default:
		var meta struct {
			MediaType string `json:"media_type"`
		}
		if common.UnmarshalJsonStr(task.Properties.Input, &meta) == nil {
			return strings.TrimSpace(meta.MediaType) == "video"
		}
		return false
	}
}

func influencerTaskTimeoutMinutes(task *model.Task) int {
	if task == nil {
		return 0
	}
	switch task.Action {
	case "influencer_sheet", "influencer_recreate_analysis":
		return constant.InfluencerImageTaskTimeoutMinutes
	case constant.TaskActionInfluencerMotion:
		if task.PrivateData.PostUpscale != nil {
			return constant.InfluencerVideoUpscaleTaskTimeoutMinutes
		}
		return constant.InfluencerVideoTaskTimeoutMinutes
	case constant.TaskActionInfluencerUpscale:
		if isInfluencerVideoUpscaleTask(task) {
			return constant.InfluencerVideoUpscaleTaskTimeoutMinutes
		}
		return constant.InfluencerImageTaskTimeoutMinutes
	default:
		return 0
	}
}

func effectiveInfluencerModalityTimeout(modalityMinutes, globalMinutes int) int {
	if modalityMinutes <= 0 {
		return 0
	}
	if globalMinutes > 0 && globalMinutes <= modalityMinutes {
		return 0
	}
	return modalityMinutes
}

func collectTimedOutInfluencerBucket(actions []string, now int64, scanCutoffMinutes int, seen map[int64]struct{}, limit int) []*model.Task {
	if scanCutoffMinutes <= 0 || limit <= 0 || len(actions) == 0 {
		return nil
	}
	cutoffUnix := now - int64(scanCutoffMinutes)*60
	const (
		pageSize = 100
		maxPages = 20
	)
	var (
		collected       []*model.Task
		afterSubmitTime int64
		afterID         int64
	)
	for pageIdx := 0; pageIdx < maxPages && len(collected) < limit; pageIdx++ {
		page := model.GetTimedOutUnfinishedTasksByActionsAfter(actions, cutoffUnix, afterSubmitTime, afterID, pageSize)
		if len(page) == 0 {
			break
		}
		for _, task := range page {
			if task == nil {
				continue
			}
			afterSubmitTime = task.SubmitTime
			afterID = task.ID
			if _, exists := seen[task.ID]; exists {
				continue
			}
			// Once an original-reconciliation image task is flagged unverified,
			// skip it in modality scans so older unverified rows cannot starve newer expired tasks.
			if imageTaskRequiresOriginalReconciliation(task) && task.PrivateData.ImageResultUnverified {
				continue
			}
			timeoutMin := effectiveInfluencerModalityTimeout(influencerTaskTimeoutMinutes(task), constant.TaskTimeoutMinutes)
			if timeoutMin <= 0 || task.SubmitTime <= 0 || task.SubmitTime >= now-int64(timeoutMin)*60 {
				continue
			}
			seen[task.ID] = struct{}{}
			collected = append(collected, task)
			if len(collected) >= limit {
				break
			}
		}
		if len(page) < pageSize {
			break
		}
	}
	return collected
}

// sweepTimedOutTasks 在主轮询之前独立清理超时任务。
// 全局任务与达人分模态桶各按最多 100 条分桶推进，避免跨模态或已挂起记录饥饿阻塞；
// 使用 per-task CAS (UpdateWithStatus) 防止覆盖被正常轮询已推进的任务。
func sweepTimedOutTasks(ctx context.Context) {
	now := time.Now().Unix()
	var tasks []*model.Task
	seen := make(map[int64]struct{})
	if constant.TaskTimeoutMinutes > 0 {
		cutoff := now - int64(constant.TaskTimeoutMinutes)*60
		for _, task := range model.GetTimedOutUnfinishedTasks(cutoff, 100) {
			if task != nil {
				seen[task.ID] = struct{}{}
				tasks = append(tasks, task)
			}
		}
	}

	if imageTimeout := effectiveInfluencerModalityTimeout(constant.InfluencerImageTaskTimeoutMinutes, constant.TaskTimeoutMinutes); imageTimeout > 0 {
		tasks = append(tasks, collectTimedOutInfluencerBucket(influencerImageSweepActions, now, imageTimeout, seen, 100)...)
	}
	if videoTimeout := effectiveInfluencerModalityTimeout(constant.InfluencerVideoTaskTimeoutMinutes, constant.TaskTimeoutMinutes); videoTimeout > 0 {
		tasks = append(tasks, collectTimedOutInfluencerBucket(influencerMotionSweepActions, now, videoTimeout, seen, 100)...)
	}
	upscaleImgTimeout := effectiveInfluencerModalityTimeout(constant.InfluencerImageTaskTimeoutMinutes, constant.TaskTimeoutMinutes)
	upscaleVidTimeout := effectiveInfluencerModalityTimeout(constant.InfluencerVideoUpscaleTaskTimeoutMinutes, constant.TaskTimeoutMinutes)
	upscaleScanCutoff := 0
	for _, minutes := range []int{upscaleImgTimeout, upscaleVidTimeout} {
		if minutes > 0 && (upscaleScanCutoff == 0 || minutes < upscaleScanCutoff) {
			upscaleScanCutoff = minutes
		}
	}
	if upscaleScanCutoff > 0 {
		tasks = append(tasks, collectTimedOutInfluencerBucket(influencerUpscaleSweepActions, now, upscaleScanCutoff, seen, 100)...)
	}
	if len(tasks) == 0 {
		return
	}

	reason := "Task timed out"
	legacyReason := "Task timed out (a task left by the old system is not refunded; contact the administrator)"
	timedOutCount := 0

	for _, task := range tasks {
		// fork: elapsed time cannot prove an accepted image request failed.
		// Keep its original upstream ID and reservation available for reconciliation.
		if imageTaskRequiresOriginalReconciliation(task) {
			if !task.PrivateData.ImageResultUnverified {
				task.PrivateData.ImageResultUnverified = true
				if _, err := task.UpdateWithStatus(task.Status); err != nil {
					logger.LogError(ctx, common.LogText("sweepTimedOutTasks CAS update error for task %s: %v", task.TaskID, err))
				}
			}
			continue
		}
		if pu := task.PrivateData.PostUpscale; pu != nil {
			if pu.State != model.PostUpscaleStatePending && HandlePostUpscaleStage2FailureFunc != nil {
				guard := model.PostUpscaleGuard{
					ExpectedStates: []string{
						model.PostUpscaleStateStage2Queued,
						model.PostUpscaleStateStage2Submitting,
						model.PostUpscaleStateStage2Polling,
						model.PostUpscaleStateStage2Finalizing,
						model.PostUpscaleStateDegrading720p,
					},
					AllowStaleFinalizingBefore: now - postUpscaleStaleFinalizeSeconds,
				}
				if err := HandlePostUpscaleStage2FailureFunc(ctx, task, "Post-upscale stage timed out", guard); err != nil {
					logger.LogError(ctx, common.LogText("sweepTimedOutTasks post-upscale fallback error for task %s: %v", task.TaskID, err))
				}
				continue
			}
			isLegacy := task.SubmitTime > 0 && task.SubmitTime < model.TaskRefundLegacyCutoff
			oldStatus := task.Status
			task.Status = model.TaskStatusFailure
			task.Progress = "100%"
			task.FinishTime = now
			pu.State = model.PostUpscaleStateFailed
			if isLegacy {
				task.FailReason = legacyReason
				pu.Stage2FailReason = legacyReason
				task.Quota = 0
			} else {
				task.FailReason = reason
				pu.Stage2FailReason = reason
			}
			won, err := task.UpdateWithPostUpscaleGuard(oldStatus, model.PostUpscaleGuard{
				ExpectedStates: []string{model.PostUpscaleStatePending},
			})
			if err != nil {
				logger.LogError(ctx, common.LogText("sweepTimedOutTasks CAS update error for task %s: %v", task.TaskID, err))
				continue
			}
			if !won {
				logger.LogInfo(ctx, common.LogText("sweepTimedOutTasks: task %s already transitioned, skip", task.TaskID))
				continue
			}
			timedOutCount++
			if !isLegacy && task.Quota != 0 {
				RefundTaskQuota(ctx, task, reason)
			}
			continue
		}
		isLegacy := task.SubmitTime > 0 && task.SubmitTime < model.TaskRefundLegacyCutoff

		oldStatus := task.Status
		task.Status = model.TaskStatusFailure
		task.Progress = "100%"
		task.FinishTime = now
		if isLegacy {
			task.FailReason = legacyReason
			// 旧系统任务明确不退款，随终态 CAS 一并清掉 quota，
			// 避免留下可再次退款的计费状态。
			task.Quota = 0
		} else {
			task.FailReason = reason
		}

		won, err := task.UpdateWithStatus(oldStatus)
		if err != nil {
			logger.LogError(ctx, common.LogText("sweepTimedOutTasks CAS update error for task %s: %v", task.TaskID, err))
			continue
		}
		if !won {
			logger.LogInfo(ctx, common.LogText("sweepTimedOutTasks: task %s already transitioned, skip", task.TaskID))
			continue
		}
		timedOutCount++
		if !isLegacy && task.Quota != 0 {
			RefundTaskQuota(ctx, task, reason)
		}
	}

	if timedOutCount > 0 {
		logger.LogInfo(ctx, common.LogText("sweepTimedOutTasks: timed out %d tasks", timedOutCount))
	}
}

// TaskPollSummary is the result recorded on an async_task_poll system task row,
// summarizing one polling pass.
type TaskPollSummary struct {
	UnfinishedTasks  int `json:"unfinished_tasks"`
	PlatformsScanned int `json:"platforms_scanned"`
	NullTasksFailed  int `json:"null_tasks_failed"`
}

// RunTaskPollingOnce performs one async-task (Suno/video) polling pass
// synchronously. It honors ctx cancellation (the system-task runner cancels it
// when the lease is lost) and, when report is non-nil, reports progress as
// (processedPlatforms, totalPlatforms). It returns immediately if the task
// adaptor factory has not been wired yet, to avoid a nil call during startup.
func RunTaskPollingOnce(ctx context.Context, report func(processed, total int)) TaskPollSummary {
	summary := TaskPollSummary{}
	if GetTaskAdaptorFunc == nil {
		return summary
	}
	if ctx == nil {
		ctx = context.Background()
	}

	common.SysLog(common.LogText("task progress polling started"))
	sweepTimedOutTasks(ctx)
	allTasks := model.GetAllUnFinishSyncTasks(constant.TaskQueryLimit)
	summary.UnfinishedTasks = len(allTasks)
	now := time.Now().Unix()
	stage2TimeoutSec := int64(postUpscaleStage2TimeoutMinutes()) * 60
	platformTask := make(map[constant.TaskPlatform][]*model.Task)
	for _, t := range allTasks {
		if pu := t.PrivateData.PostUpscale; pu != nil {
			switch pu.State {
			case model.PostUpscaleStateStage2Queued:
				if now >= pu.Stage2NextRetryAt && SchedulePostUpscaleStage2Func != nil {
					SchedulePostUpscaleStage2Func(ctx, t)
				}
				continue
			case model.PostUpscaleStateStage2Submitting:
				if pu.Stage2SubmitStartedAt > 0 && now-pu.Stage2SubmitStartedAt > postUpscaleStaleSubmittingSeconds && SchedulePostUpscaleStage2Func != nil {
					SchedulePostUpscaleStage2Func(ctx, t)
				}
				continue
			case model.PostUpscaleStateDegrading720p:
				if (pu.Stage2FinalizingAt == 0 || now-pu.Stage2FinalizingAt > postUpscaleStaleFinalizeSeconds) && SchedulePostUpscaleStage2Func != nil {
					SchedulePostUpscaleStage2Func(ctx, t)
				}
				continue
			case model.PostUpscaleStateStage2Finalizing:
				if pu.Stage2FinalizingAt > 0 && now-pu.Stage2FinalizingAt <= postUpscaleStaleFinalizeSeconds {
					continue
				}
				if stage2TimeoutSec > 0 && pu.Stage2SubmittedAt > 0 && now-pu.Stage2SubmittedAt > stage2TimeoutSec && HandlePostUpscaleStage2FailureFunc != nil {
					guard := model.PostUpscaleGuard{
						ExpectedStates:             []string{model.PostUpscaleStateStage2Finalizing},
						CheckAttempt:               true,
						ExpectedAttempt:            pu.Stage2Attempts,
						CheckStage2TaskID:          true,
						ExpectedStage2TaskID:       pu.Stage2UpstreamTaskID,
						AllowStaleFinalizingBefore: now - postUpscaleStaleFinalizeSeconds,
					}
					if err := HandlePostUpscaleStage2FailureFunc(ctx, t, "1080p upscale timed out", guard); err != nil {
						logger.LogError(ctx, common.LogText("post-upscale timeout handling failed for task %s: %v", t.TaskID, err))
					}
					continue
				}
			case model.PostUpscaleStateStage2Polling:
				if stage2TimeoutSec > 0 && pu.Stage2SubmittedAt > 0 && now-pu.Stage2SubmittedAt > stage2TimeoutSec && HandlePostUpscaleStage2FailureFunc != nil {
					guard := model.PostUpscaleGuard{
						ExpectedStates:       []string{model.PostUpscaleStateStage2Polling},
						CheckAttempt:         true,
						ExpectedAttempt:      pu.Stage2Attempts,
						CheckStage2TaskID:    true,
						ExpectedStage2TaskID: pu.Stage2UpstreamTaskID,
					}
					if err := HandlePostUpscaleStage2FailureFunc(ctx, t, "1080p upscale timed out", guard); err != nil {
						logger.LogError(ctx, common.LogText("post-upscale timeout handling failed for task %s: %v", t.TaskID, err))
					}
					continue
				}
			}
		}
		platformTask[t.Platform] = append(platformTask[t.Platform], t)
	}

	totalPlatforms := len(platformTask)
	processedPlatforms := 0
	for platform, tasks := range platformTask {
		if ctx.Err() != nil {
			break
		}
		if report != nil {
			report(processedPlatforms, totalPlatforms)
		}
		processedPlatforms++
		if len(tasks) == 0 {
			continue
		}
		summary.PlatformsScanned++
		taskChannelM := make(map[int][]string)
		taskM := make(map[string]*model.Task)
		nullTaskIds := make([]int64, 0)
		for _, task := range tasks {
			upstreamID := task.GetUpstreamTaskID()
			if upstreamID == "" {
				// 统计失败的未完成任务
				nullTaskIds = append(nullTaskIds, task.ID)
				continue
			}
			taskM[upstreamID] = task
			taskChannelM[task.ChannelId] = append(taskChannelM[task.ChannelId], upstreamID)
		}
		if len(nullTaskIds) > 0 {
			summary.NullTasksFailed += len(nullTaskIds)
			err := model.TaskBulkUpdateByID(nullTaskIds, map[string]any{
				"status":   "FAILURE",
				"progress": "100%",
			})
			if err != nil {
				logger.LogError(ctx, common.LogText("Fix null task_id task error: %v", err))
			} else {
				logger.LogInfo(ctx, common.LogText("Fix null task_id task success: %v", nullTaskIds))
			}
		}
		if len(taskChannelM) == 0 {
			continue
		}

		DispatchPlatformUpdate(ctx, platform, taskChannelM, taskM)
	}
	if report != nil && ctx.Err() == nil {
		report(totalPlatforms, totalPlatforms)
	}
	common.SysLog(common.LogText("task progress polling finished"))
	return summary
}

// DispatchPlatformUpdate 按平台分发轮询更新
func DispatchPlatformUpdate(ctx context.Context, platform constant.TaskPlatform, taskChannelM map[int][]string, taskM map[string]*model.Task) {
	if ctx == nil {
		ctx = context.Background()
	}
	if platform == constant.TaskPlatformMidjourney {
		// MJ 轮询由其自身处理，这里预留入口
		return
	}
	adaptor := GetTaskAdaptorFunc(platform)
	if batchAdaptor, ok := adaptor.(BatchTaskPollingAdaptor); ok && batchAdaptor.FetchMode() == "batch" {
		if err := UpdateBatchTasks(ctx, batchAdaptor, taskChannelM, taskM); err != nil {
			common.SysLog(common.LogText("UpdateBatchTasks fail: %s", err))
		}
		return
	}
	if err := UpdateVideoTasks(ctx, platform, taskChannelM, taskM); err != nil {
		common.SysLog(common.LogText("UpdateVideoTasks fail: %s", err))
	}
}

func UpdateBatchTasks(ctx context.Context, adaptor BatchTaskPollingAdaptor, taskChannelM map[int][]string, taskM map[string]*model.Task) error {
	for channelId, taskIds := range taskChannelM {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := updateBatchTasks(ctx, adaptor, channelId, taskIds, taskM)
		if err != nil {
			logger.LogError(ctx, common.LogText("channel #%d failed to update async tasks: %s", channelId, err.Error()))
		}
	}
	return nil
}

func updateBatchTasks(ctx context.Context, adaptor BatchTaskPollingAdaptor, channelId int, taskIds []string, taskM map[string]*model.Task) error {
	logger.LogInfo(ctx, common.LogText("channel #%d has %d unfinished tasks", channelId, len(taskIds)))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(taskIds) == 0 {
		return nil
	}
	ch, err := model.CacheGetChannel(channelId)
	if err != nil {
		common.SysLog(common.LogText("CacheGetChannel: %v", err))
		// Collect DB primary key IDs for bulk update (taskIds are upstream IDs, not task_id column values)
		var failedIDs []int64
		for _, upstreamID := range taskIds {
			if t, ok := taskM[upstreamID]; ok {
				if imageTaskRequiresOriginalReconciliation(t) {
					if saveErr := recordPollFailure(ctx, nil, t, t.Status, pollClassTransport, 0, "channel information unavailable"); saveErr != nil {
						logger.LogError(ctx, common.LogText("Failed to update task %s: %s", t.TaskID, saveErr.Error()))
					}
					continue
				}
				failedIDs = append(failedIDs, t.ID)
			}
		}
		err = model.TaskBulkUpdateByID(failedIDs, map[string]any{
			"fail_reason": "Failed to get the channel information. Please contact the administrator",
			"status":      "FAILURE",
			"progress":    "100%",
		})
		if err != nil {
			common.SysLog(common.LogText("UpdateSunoTask error: %v", err))
		}
		return err
	}
	proxy := ch.GetSetting().Proxy
	baseURL := ch.GetBaseURL()
	if baseURL == "" {
		baseURL = constant.GetChannelBaseURL(ch.Type)
	}
	tasks := make([]*model.Task, 0, len(taskIds))
	for _, upstreamID := range taskIds {
		if task := taskM[upstreamID]; task != nil {
			tasks = append(tasks, task)
		}
	}
	// The channel type tells plugin adaptors whether the upstream is another
	// New API gateway, the same signal submission derives from the request.
	info := &relaycommon.RelayInfo{}
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelType:     ch.Type,
		ChannelId:       ch.Id,
		ChannelBaseUrl:  baseURL,
		ChannelSetting:  ch.GetSetting(),
		HeadersOverride: ch.GetHeaderOverride(),
	}
	info.ApiKey = ch.Key
	adaptor.Init(info)
	resp, err := adaptor.FetchBatchTasks(baseURL, ch.Key, tasks, proxy)
	if err != nil {
		common.SysLog(common.LogText("Get Task Do req error: %v", err))
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassTransport, 0, err.Error())
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		common.SysLog(common.LogText("Get Suno Task parse body error: %v", err))
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassTransport, resp.StatusCode, err.Error())
	}
	switch classifyPollHTTP(resp.StatusCode) {
	case pollClassNotFound:
		for _, task := range tasks {
			if task != nil {
				logger.LogWarn(ctx, common.LogText("task %s poll %s (failures=%d, http=%d): %s", task.TaskID, pollClassNotFound, task.PrivateData.PollFailures, resp.StatusCode, unrecognizedPollDetail("", responseBody)))
			}
		}
		return failTasksFromPoll(ctx, adaptor, tasks, "Upstream task not found")
	case pollClassAuth:
		logger.LogWarn(ctx, common.LogText("task poll auth failure channel_id=%d http=%d", channelId, resp.StatusCode))
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassAuth, resp.StatusCode, "")
	case pollClassTransient:
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassTransient, resp.StatusCode, "")
	}
	responseItems, err := adaptor.ParseBatchResult(tasks, resp, responseBody)
	if err != nil {
		return recordPollFailureForTasks(ctx, adaptor, tasks, pollClassHookError, resp.StatusCode, err.Error())
	}
	for upstreamID, responseItem := range responseItems {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		task := taskM[upstreamID]
		if task == nil {
			logger.LogWarn(ctx, common.LogText("Batch task response ignored: unknown task_id=%s", upstreamID))
			continue
		}
		snap := task.Snapshot()
		httpClass := classifyPollHTTP(resp.StatusCode)
		parsedStatus := model.TaskStatus(responseItem.TaskInfo.Status)
		if parsedStatus == model.TaskStatusUnknown || parsedStatus == "" || !knownPollStatus(parsedStatus) {
			if err := recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, responseItem.TaskInfo.Reason); err != nil {
				common.SysLog(common.LogText("UpdateSunoTask task error: %s", err.Error()))
			}
			continue
		}
		if httpClass == pollClassOtherClient && isNonTerminalPollStatus(parsedStatus) {
			if err := recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, responseItem.TaskInfo.Reason); err != nil {
				common.SysLog(common.LogText("UpdateSunoTask task error: %s", err.Error()))
			}
			continue
		}
		if isNonTerminalPollStatus(parsedStatus) {
			task.PrivateData.PollFailures = 0
		}
		if len(responseItem.TaskInfo.PluginState) > 0 {
			task.PrivateData.PluginState = responseItem.TaskInfo.PluginState
		}
		task.Status = lo.If(parsedStatus != "", parsedStatus).Else(task.Status)
		task.FailReason = lo.If(responseItem.TaskInfo.Reason != "", responseItem.TaskInfo.Reason).Else(task.FailReason)
		task.SubmitTime = lo.If(responseItem.SubmitTime != 0, responseItem.SubmitTime).Else(task.SubmitTime)
		task.StartTime = lo.If(responseItem.StartTime != 0, responseItem.StartTime).Else(task.StartTime)
		task.FinishTime = lo.If(responseItem.FinishTime != 0, responseItem.FinishTime).Else(task.FinishTime)
		if responseItem.TaskInfo.Progress != "" {
			task.Progress = responseItem.TaskInfo.Progress
		}
		if responseItem.TaskInfo.Reason != "" || task.Status == model.TaskStatusFailure {
			logger.LogInfo(ctx, common.LogText("%s failed: %s", task.TaskID, task.FailReason))
			task.Status = model.TaskStatusFailure
			task.Progress = "100%"
		}
		if responseItem.TaskInfo.Status == model.TaskStatusSuccess {
			task.Progress = "100%"
		}
		if responseItem.Data != nil {
			task.SetData(responseItem.Data)
		} else if task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure {
			logger.LogWarn(ctx, common.LogText(
				"Batch task %s reached terminal status without data; preserving existing task data",
				task.TaskID,
			))
		}
		if responseItem.TaskInfo.Url != "" {
			task.PrivateData.ResultURL = responseItem.TaskInfo.Url
		}

		isDone := task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure
		terminalTransition := isDone && snap.Status != task.Status
		won, updateErr := task.UpdateWithStatus(snap.Status)
		if updateErr != nil {
			common.SysLog(common.LogText("UpdateSunoTask task error: %s", updateErr.Error()))
			continue
		}
		if !won {
			logger.LogWarn(ctx, common.LogText("Batch task %s already transitioned by another process, skip billing", task.TaskID))
			continue
		}
		if terminalTransition {
			TrackFirstVideoSuccess(task)
			finalizeTerminalTask(ctx, adaptor, task, &responseItem.TaskInfo)
		}
	}
	return nil
}

// UpdateVideoTasks 按渠道更新所有视频任务
func UpdateVideoTasks(ctx context.Context, platform constant.TaskPlatform, taskChannelM map[int][]string, taskM map[string]*model.Task) error {
	channelIDs := make([]int, 0, len(taskChannelM))
	for channelID := range taskChannelM {
		channelIDs = append(channelIDs, channelID)
	}
	sort.Ints(channelIDs)

	var wg sync.WaitGroup
	for _, channelId := range channelIDs {
		taskIds := taskChannelM[channelId]
		if len(taskIds) == 0 {
			continue
		}
		taskIds = append([]string(nil), taskIds...)

		wg.Add(1)
		gopool.Go(func() {
			defer wg.Done()
			if err := updateVideoTasks(ctx, platform, channelId, taskIds, taskM); err != nil {
				logger.LogError(ctx, common.LogText("Channel #%d failed to update video async tasks: %s", channelId, err.Error()))
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

func updateVideoTasks(ctx context.Context, platform constant.TaskPlatform, channelId int, taskIds []string, taskM map[string]*model.Task) error {
	logger.LogInfo(ctx, common.LogText("Channel #%d pending video tasks: %d", channelId, len(taskIds)))
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(taskIds) == 0 {
		return nil
	}
	cacheGetChannel, err := model.CacheGetChannel(channelId)
	if err != nil {
		// Collect DB primary key IDs for bulk update (taskIds are upstream IDs, not task_id column values)
		var failedIDs []int64
		for _, upstreamID := range taskIds {
			if t, ok := taskM[upstreamID]; ok {
				if imageTaskRequiresOriginalReconciliation(t) {
					if saveErr := recordPollFailure(ctx, nil, t, t.Status, pollClassTransport, 0, "channel information unavailable"); saveErr != nil {
						logger.LogError(ctx, common.LogText("Failed to update task %s: %s", t.TaskID, saveErr.Error()))
					}
					continue
				}
				failedIDs = append(failedIDs, t.ID)
			}
		}
		errUpdate := model.TaskBulkUpdateByID(failedIDs, map[string]any{
			"fail_reason": "Failed to get the channel information. Please contact the administrator",
			"status":      "FAILURE",
			"progress":    "100%",
		})
		if errUpdate != nil {
			common.SysLog(common.LogText("UpdateVideoTask error: %v", errUpdate))
		}
		return fmt.Errorf("CacheGetChannel failed: %w", err)
	}
	adaptor := GetTaskAdaptorFunc(platform)
	if adaptor == nil {
		return fmt.Errorf("video adaptor not found")
	}
	info := &relaycommon.RelayInfo{}
	info.ChannelMeta = &relaycommon.ChannelMeta{
		ChannelType:     cacheGetChannel.Type,
		ChannelId:       cacheGetChannel.Id,
		ChannelBaseUrl:  cacheGetChannel.GetBaseURL(),
		ChannelSetting:  cacheGetChannel.GetSetting(),
		HeadersOverride: cacheGetChannel.GetHeaderOverride(),
	}
	info.ApiKey = cacheGetChannel.Key
	adaptor.Init(info)
	disablePollingSleep := cacheGetChannel.GetOtherSettings().DisableTaskPollingSleep
	for i, taskId := range taskIds {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := updateVideoSingleTask(ctx, adaptor, cacheGetChannel, taskId, taskM); err != nil {
			logger.LogError(ctx, common.LogText("Failed to update video task %s: %s", taskId, err.Error()))
		}
		if disablePollingSleep || i == len(taskIds)-1 {
			continue
		}

		// sleep 1 second between tasks for this channel only.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(1 * time.Second):
		}
	}
	return nil
}

func updateVideoSingleTask(ctx context.Context, adaptor TaskPollingAdaptor, ch *model.Channel, taskId string, taskM map[string]*model.Task) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	baseURL := constant.GetChannelBaseURL(ch.Type)
	if ch.GetBaseURL() != "" {
		baseURL = ch.GetBaseURL()
	}
	proxy := ch.GetSetting().Proxy

	task := taskM[taskId]
	if task == nil {
		logger.LogError(ctx, common.LogText("Task %s not found in taskM", taskId))
		return fmt.Errorf("task %s not found", taskId)
	}
	key := ch.Key

	privateData := task.PrivateData
	if privateData.Key != "" {
		key = privateData.Key
	}
	snap := task.Snapshot()
	snapResultURLs := append([]string(nil), task.PrivateData.ResultURLs...)
	snapPostUpscale := task.PrivateData.ClonePostUpscale()
	isStage2Polling := snapPostUpscale != nil && (snapPostUpscale.State == model.PostUpscaleStateStage2Polling || snapPostUpscale.State == model.PostUpscaleStateStage2Finalizing)
	// fork: a durable synchronous receipt already contains the original
	// result. Its public task ID must never become a supplier query ID.
	receipt := task.PrivateData.GenerationAcceptedResult
	localReceipt := imageTaskRequiresOriginalReconciliation(task) && receipt != nil && (receipt.Status == model.TaskStatusSuccess || receipt.Status == model.TaskStatusFailure)
	var resp *http.Response
	var err error
	if localReceipt {
		resp = &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(task.Data)))}
	} else {
		resp, err = adaptor.FetchTask(baseURL, key, task, proxy)
	}
	if err != nil {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassTransport, 0, err.Error())
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassTransport, resp.StatusCode, err.Error())
	}

	logger.LogDebug(ctx, "updateVideoSingleTask response: %s", responseBody)

	switch classifyPollHTTP(resp.StatusCode) {
	case pollClassNotFound:
		if imageTaskRequiresOriginalReconciliation(task) {
			return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassNotFound, resp.StatusCode, "original upstream task is not currently retrievable")
		}
		if isStage2Polling && HandlePostUpscaleStage2FailureFunc != nil {
			guard := model.PostUpscaleGuard{
				ExpectedStates:             []string{snapPostUpscale.State},
				CheckAttempt:               true,
				ExpectedAttempt:            snapPostUpscale.Stage2Attempts,
				CheckStage2TaskID:          true,
				ExpectedStage2TaskID:       snapPostUpscale.Stage2UpstreamTaskID,
				AllowStaleFinalizingBefore: time.Now().Unix() - postUpscaleStaleFinalizeSeconds,
			}
			return HandlePostUpscaleStage2FailureFunc(ctx, task, "Upstream upscale task not found", guard)
		}
		logger.LogWarn(ctx, common.LogText("task %s poll %s (failures=%d, http=%d): %s", task.TaskID, pollClassNotFound, task.PrivateData.PollFailures, resp.StatusCode, unrecognizedPollDetail("", responseBody)))
		return failTaskFromPoll(ctx, adaptor, task, snap.Status, "Upstream task not found")
	case pollClassAuth:
		logger.LogWarn(ctx, common.LogText("task poll auth failure channel_id=%d task=%s http=%d", ch.Id, task.TaskID, resp.StatusCode))
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassAuth, resp.StatusCode, "")
	case pollClassTransient:
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassTransient, resp.StatusCode, "")
	}

	taskResult := &relaycommon.TaskInfo{}
	// Some upstream media responses (e.g. APIMart {code,data:{status,result}}) are structurally
	// identical to New API TaskResponse. If the adaptor can parse them (image task poll), let the
	// adaptor win so it can extract upstream media URLs; otherwise fall back to TaskResponse format.
	var responseItems taskdto.TaskResponse[model.Task]
	var parsed *relaycommon.TaskInfo
	var parseErr error
	if localReceipt {
		parsed = &relaycommon.TaskInfo{TaskID: task.TaskID, Status: string(receipt.Status), Url: receipt.URL, Reason: receipt.Reason, Progress: receipt.Progress}
	} else {
		parsed, parseErr = adaptor.ParseTaskResult(task, resp, responseBody)
	}
	if imageTaskRequiresOriginalReconciliation(task) && (parseErr != nil || parsed == nil || parsed.Status == "") {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassHookError, resp.StatusCode, "image result has not been verified")
	}
	if parseErr == nil && parsed != nil && parsed.Status != "" {
		taskResult = parsed
	} else if err = common.Unmarshal(responseBody, &responseItems); err == nil && responseItems.IsSuccess() {
		logger.LogDebug(ctx, "updateVideoSingleTask parsed as new api response format: %+v", responseItems)
		t := responseItems.Data
		taskResult.TaskID = t.TaskID
		taskResult.Status = string(t.Status)
		taskResult.Url = t.GetRawUpstreamURL()
		taskResult.Progress = t.Progress
		taskResult.Reason = t.FailReason
		task.Data = t.Data
	} else if taskResult, err = adaptor.ParseTaskResult(task, resp, responseBody); err != nil {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassHookError, resp.StatusCode, err.Error())
	}

	logger.LogDebug(ctx, "updateVideoSingleTask taskResult: %+v", taskResult)

	parsedStatus := model.TaskStatus(taskResult.Status)
	if parsedStatus == model.TaskStatusUnknown || parsedStatus == "" || !knownPollStatus(parsedStatus) {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, unrecognizedPollDetail(taskResult.Reason, responseBody))
	}
	if classifyPollHTTP(resp.StatusCode) == pollClassOtherClient && isNonTerminalPollStatus(parsedStatus) {
		return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassUnrecognized, resp.StatusCode, unrecognizedPollDetail(taskResult.Reason, responseBody))
	}

	if task.Platform != constant.TaskPlatformMiniMaxSpeech {
		task.Data = redactVideoResponseBody(responseBody)
	}
	if imageTaskRequiresOriginalReconciliation(task) {
		task.PrivateData.ImageResultUnverified = false
		task.PrivateData.PollFailures = 0
	}
	if len(taskResult.PluginState) > 0 {
		task.PrivateData.PluginState = taskResult.PluginState
	}
	if isNonTerminalPollStatus(parsedStatus) {
		task.PrivateData.PollFailures = 0
	}

	now := time.Now().Unix()
	shouldFinalizeBilling := false
	overrideStage2Progress := false

	task.Status = parsedStatus
	switch parsedStatus {
	case model.TaskStatusSubmitted:
		if isStage2Polling {
			task.Progress = "80%"
			overrideStage2Progress = true
		} else {
			task.Progress = taskcommon.ProgressSubmitted
		}
	case model.TaskStatusQueued:
		if isStage2Polling {
			task.Progress = "80%"
			overrideStage2Progress = true
		} else {
			task.Progress = taskcommon.ProgressQueued
		}
	case model.TaskStatusInProgress:
		if isStage2Polling {
			task.Progress = "90%"
			overrideStage2Progress = true
		} else {
			task.Progress = taskcommon.ProgressInProgress
		}
		if task.StartTime == 0 {
			task.StartTime = now
		}
	case model.TaskStatusSuccess:
		resolvedURL := ""
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(taskResult.Url)), "data:") {
			// data: URI (e.g. Vertex base64 encoded video) — keep in Data, not in ResultURL
			resolvedURL = taskcommon.BuildProxyURL(task.TaskID)
		} else if taskResult.Url != "" {
			// Direct upstream URL (e.g. Kling, Ali, Doubao, etc.)
			resolvedURL = taskResult.Url
		} else {
			// No URL from adaptor — construct proxy URL using public task ID
			resolvedURL = taskcommon.BuildProxyURL(task.TaskID)
		}
		if pu := task.PrivateData.PostUpscale; pu != nil && pu.State == model.PostUpscaleStatePending {
			pu.Stage1Platform = task.Platform
			pu.Stage1ChannelID = task.ChannelId
			pu.Stage1UpstreamTaskID = task.PrivateData.UpstreamTaskID
			pu.Stage1Key = task.PrivateData.Key
			if task.PrivateData.Execution != nil && task.PrivateData.Execution.TaskPlugin != nil {
				tp := *task.PrivateData.Execution.TaskPlugin
				if tp.Author != nil {
					author := *tp.Author
					tp.Author = &author
				}
				pu.Stage1TaskPlugin = &tp
			}
			pu.Stage1ResultURL = resolvedURL
			pu.Stage1Data = append(json.RawMessage(nil), task.Data...)
			if len(task.PrivateData.PluginState) > 0 {
				pu.Stage1PluginState = append(json.RawMessage(nil), task.PrivateData.PluginState...)
			}
			pu.Stage1CompletedAt = now
			facts := make(map[string]any)
			if bc := task.PrivateData.BillingContext; bc != nil && bc.TieredSnapshot != nil {
				for k, v := range bc.TieredSnapshot.UsageFacts {
					facts[k] = v
				}
			}
			for k, v := range taskResult.UsageFacts {
				facts[k] = v
			}
			if len(facts) > 0 {
				pu.Stage1UsageFacts = facts
			}
			pu.State = model.PostUpscaleStateStage2Queued
			pu.Stage2NextRetryAt = 0
			task.PrivateData.ResultURL = resolvedURL
			task.PrivateData.PollFailures = 0
			task.Status = model.TaskStatusInProgress
			task.Progress = "70%"
			task.FinishTime = 0
			won, updateErr := updateTaskWithPostUpscaleCAS(task, snap.Status, snapPostUpscale)
			if updateErr != nil {
				logger.LogError(ctx, common.LogText("UpdateWithStatus failed for post-upscale handoff task %s: %s", task.TaskID, updateErr.Error()))
				return updateErr
			}
			if won && SchedulePostUpscaleStage2Func != nil {
				SchedulePostUpscaleStage2Func(ctx, task)
			}
			return nil
		}
		task.Progress = taskcommon.ProgressComplete
		if task.FinishTime == 0 {
			task.FinishTime = now
		}
		task.PrivateData.ResultURL = resolvedURL
		if cleanURLs := cleanPersistableResultURLs(taskResult.Urls); len(cleanURLs) > 1 {
			task.PrivateData.ResultURLs = cleanURLs
		}
		shouldFinalizeBilling = true
	case model.TaskStatusFailure:
		if isStage2Polling && HandlePostUpscaleStage2FailureFunc != nil {
			guard := model.PostUpscaleGuard{
				ExpectedStates:             []string{snapPostUpscale.State},
				CheckAttempt:               true,
				ExpectedAttempt:            snapPostUpscale.Stage2Attempts,
				CheckStage2TaskID:          true,
				ExpectedStage2TaskID:       snapPostUpscale.Stage2UpstreamTaskID,
				AllowStaleFinalizingBefore: now - postUpscaleStaleFinalizeSeconds,
			}
			return HandlePostUpscaleStage2FailureFunc(ctx, task, taskResult.Reason, guard)
		}
		if pu := task.PrivateData.PostUpscale; pu != nil && pu.State == model.PostUpscaleStatePending {
			pu.State = model.PostUpscaleStateFailed
			pu.Stage2FailReason = taskResult.Reason
		}
		logger.LogJson(ctx, common.LogText("Task %s failed", taskId), task)
		task.Status = model.TaskStatusFailure
		task.Progress = taskcommon.ProgressComplete
		if task.FinishTime == 0 {
			task.FinishTime = now
		}
		task.FailReason = taskResult.Reason
		logger.LogInfo(ctx, common.LogText("Task %s failed: %s", task.TaskID, task.FailReason))
		taskResult.Progress = taskcommon.ProgressComplete
		shouldFinalizeBilling = true
	}
	if taskResult.Progress != "" && !overrideStage2Progress {
		task.Progress = taskResult.Progress
	}

	isDone := task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure
	if task.Status == model.TaskStatusSuccess && snap.Status != model.TaskStatusSuccess && BeforeTaskSuccessFunc != nil {
		if preErr := BeforeTaskSuccessFunc(ctx, task); preErr != nil {
			if errors.Is(preErr, ErrPostUpscaleClaimLost) {
				return nil
			}
			task.Status = snap.Status
			task.Progress = snap.Progress
			task.FinishTime = snap.FinishTime
			task.Data = snap.Data
			task.PrivateData.ResultURL = snap.ResultURL
			task.PrivateData.ResultURLs = snapResultURLs
			task.PrivateData.PluginState = snap.PluginState
			task.PrivateData.MotionAudioMuxStatus = ""
			task.PrivateData.MotionFaceLockStatus = ""
			task.PrivateData.PostUpscale = snapPostUpscale
			return recordPollFailure(ctx, adaptor, task, snap.Status, pollClassTransient, 0, "pre-success artifact finalization failed: "+preErr.Error())
		}
	}
	if isDone && snap.Status != task.Status {
		won, err := updateTaskWithPostUpscaleCAS(task, snap.Status, snapPostUpscale)
		if err != nil {
			logger.LogError(ctx, common.LogText("UpdateWithStatus failed for task %s: %s", task.TaskID, err.Error()))
			shouldFinalizeBilling = false
		} else if !won {
			logger.LogWarn(ctx, common.LogText("Task %s CAS lost or no-op update, skip billing", task.TaskID))
			shouldFinalizeBilling = false
		} else {
			TrackFirstVideoSuccess(task)
		}
	} else if !snap.Equal(task.Snapshot()) {
		if _, err := updateTaskWithPostUpscaleCAS(task, snap.Status, snapPostUpscale); err != nil {
			logger.LogError(ctx, common.LogText("Failed to update task %s: %s", task.TaskID, err.Error()))
		}
	} else {
		// No changes, skip update
		logger.LogDebug(ctx, "No update needed for task %s", task.TaskID)
	}

	if shouldFinalizeBilling {
		finalizeTerminalTask(ctx, adaptor, task, taskResult)
	}

	return nil
}

const maxPersistableResultURLLen = 64 << 10

func cleanPersistableResultURLs(rawURLs []string) []string {
	if len(rawURLs) == 0 {
		return nil
	}
	cleanURLs := make([]string, 0, min(len(rawURLs), kitdto.MaxImageN))
	for _, raw := range rawURLs {
		if len(cleanURLs) >= kitdto.MaxImageN {
			break
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || len(trimmed) > maxPersistableResultURLLen {
			continue
		}
		parsed, err := url.Parse(trimmed)
		if err != nil || parsed.Host == "" {
			continue
		}
		if scheme := strings.ToLower(parsed.Scheme); scheme != "http" && scheme != "https" {
			continue
		}
		cleanURLs = append(cleanURLs, trimmed)
	}
	return cleanURLs
}

// finalizeTerminalTask 终态统一收尾（状态 CAS 赢家调用，恰好一次）：采样 + 结算 + 失败兜底退款 + 成功产物持久化钩子。
func finalizeTerminalTask(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, taskResult *relaycommon.TaskInfo) {
	perfmetrics.RecordTaskResult(task, taskResult)
	billingSettled := settleTaskBillingOnComplete(ctx, adaptor, task, taskResult)
	if task.Status == model.TaskStatusFailure && !billingSettled && task.Quota != 0 {
		if task.PrivateData.GenerationReservationUnlogged {
			ReleaseUnloggedTaskReservation(ctx, task, task.FailReason)
		} else {
			RefundTaskQuota(ctx, task, task.FailReason)
		}
	}
	if task.Status == model.TaskStatusSuccess && OnTaskCompletedFunc != nil {
		OnTaskCompletedFunc(ctx, task)
	}
}

func redactVideoResponseBody(body []byte) []byte {
	var m map[string]any
	if err := common.Unmarshal(body, &m); err != nil {
		return body
	}
	resp, _ := m["response"].(map[string]any)
	if resp != nil {
		delete(resp, "bytesBase64Encoded")
		if v, ok := resp["video"].(string); ok {
			resp["video"] = truncateBase64(v)
		}
		if vs, ok := resp["videos"].([]any); ok {
			for i := range vs {
				if vm, ok := vs[i].(map[string]any); ok {
					delete(vm, "bytesBase64Encoded")
				}
			}
		}
	}
	b, err := common.Marshal(m)
	if err != nil {
		return body
	}
	return b
}

func truncateBase64(s string) string {
	const maxKeep = 256
	if len(s) <= maxKeep {
		return s
	}
	return s[:maxKeep] + "..."
}

// settleTaskBillingOnComplete 任务完成时的统一计费调整。
// 返回 true 表示用量结算路径已接管最终计费；失败任务仅在返回 false 时补做全额退款。
// 仅保留计费表达式快照结算路径，不再回退旧版 adaptor 调整或 token 重算。
//
// 表达式求值失败会保留预扣额度，因此也视为已接管，避免错误全退。
func settleTaskBillingOnComplete(ctx context.Context, _ TaskPollingAdaptor, task *model.Task, taskResult *relaycommon.TaskInfo) bool {
	bc := task.PrivateData.BillingContext
	if bc == nil || bc.TieredSnapshot == nil {
		logger.LogWarn(ctx, common.LogText("task %s has no tiered billing snapshot, keeping the pre-consumed quota", task.TaskID))
		return false
	}
	// 用量表达式结算只适用于成功任务；失败任务由调用方全额退款。
	if task.Status == model.TaskStatusFailure {
		return false
	}
	// fork: 请求域定价（按次）在提交时即已定死，没有可结算的用量事实，
	// 与 PerCallBilling 同语义：保留预扣、跳过二次求值。
	if billingexpr.IsRequestScopedFixedPricing(bc.TieredSnapshot.ExprString) {
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s 请求域定价，跳过差额结算", task.TaskID))
		return false
	}
	if pu := task.PrivateData.PostUpscale; pu != nil {
		if pu.State == model.PostUpscaleStateSucceeded {
			result, usageFacts, err := EvaluateTaskCompletionUsage(bc.TieredSnapshot, pu.Stage1UsageFacts)
			if err != nil {
				logger.LogWarn(ctx, common.LogText("task %s post-upscale settlement failed, keeping the pre-consumed quota: %v", task.TaskID, err))
				return true
			}
			bc.TieredSnapshot.UsageFacts = usageFacts
			bc.TieredSnapshot.EstimatedTier = result.MatchedTier
			RecalculateTaskQuota(ctx, task, result.ActualQuotaAfterGroup, common.NewMessage("Settled by the task usage expression"), result.Clamp)
			return true
		}
		if pu.State == model.PostUpscaleStateDegraded720p {
			result, usageFacts, err := EvaluateTaskCompletionUsage(bc.TieredSnapshot, pu.Stage1UsageFacts)
			if err != nil {
				logger.LogWarn(ctx, common.LogText("task %s degraded post-upscale settlement failed, keeping the pre-consumed quota: %v", task.TaskID, err))
				return true
			}
			stage1Ratio := pu.Stage1GroupRatio
			ratioOK := pu.Stage1GroupRatioSet && stage1Ratio >= 0
			if !ratioOK && stage1Ratio > 0 {
				ratioOK = true
			}
			if !ratioOK && pu.Stage1Group != "" && ratio_setting.ContainsGroupRatio(pu.Stage1Group) {
				stage1Ratio = ratio_setting.GetGroupRatio(pu.Stage1Group)
				ratioOK = stage1Ratio >= 0
			}
			if !ratioOK {
				logger.LogWarn(ctx, common.LogText("task %s degraded post-upscale missing stage1 group ratio (%s), keeping the pre-consumed quota", task.TaskID, pu.Stage1Group))
				return true
			}
			actual720p, clamp := common.QuotaRoundChecked(result.ActualQuotaBeforeGroup * stage1Ratio)
			if task.Quota > 0 && actual720p > task.Quota {
				actual720p = task.Quota
			}
			bc.TieredSnapshot.UsageFacts = usageFacts
			bc.TieredSnapshot.EstimatedTier = result.MatchedTier
			RecalculateTaskQuota(ctx, task, actual720p, common.NewMessage("Degraded to 720p after 1080p upscale failure; refunded difference"), clamp)
			return true
		}
	}
	if bc.AutoDurationBilling && !autoDurationCompletionFactsValid(bc.TieredSnapshot.UsageFacts, taskResult) {
		logger.LogWarn(ctx, common.LogText("task %s auto-duration completion usage is invalid or exceeds reserved duration, keeping the pre-consumed quota", task.TaskID))
		return true
	}
	var completionFacts map[string]any
	if taskResult != nil {
		completionFacts = taskResult.UsageFacts
	}
	result, usageFacts, err := EvaluateTaskCompletionUsage(bc.TieredSnapshot, completionFacts)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("task %s expression settlement failed, keeping the pre-consumed quota: %v", task.TaskID, err))
		return true
	}
	if bc.AutoDurationBilling && result.ActualQuotaAfterGroup > task.Quota {
		logger.LogWarn(ctx, common.LogText("task %s auto-duration settled quota %d exceeds pre-consumed quota %d, keeping the pre-consumed quota", task.TaskID, result.ActualQuotaAfterGroup, task.Quota))
		return true
	}
	if result.Clamp != nil {
		logger.LogWarn(ctx, common.LogText("task %s expression settlement quota was clamped: %+v", task.TaskID, result.Clamp))
	}
	bc.TieredSnapshot.UsageFacts = usageFacts
	bc.TieredSnapshot.EstimatedTier = result.MatchedTier
	RecalculateTaskQuota(ctx, task, result.ActualQuotaAfterGroup, common.NewMessage("Settled by the task usage expression"), result.Clamp)
	return true
}

func autoDurationCompletionFactsValid(reservedFacts map[string]any, taskResult *relaycommon.TaskInfo) bool {
	if taskResult == nil || len(taskResult.UsageFacts) == 0 {
		return true
	}
	reportedRaw, exists := taskResult.UsageFacts["seconds"]
	if !exists {
		return true
	}
	reported, ok := ParseBoundedTaskSeconds(reportedRaw)
	if !ok {
		return false
	}
	if reservedRaw, hasReserved := reservedFacts["seconds"]; hasReserved {
		if reserved, reservedOK := ParseBoundedTaskSeconds(reservedRaw); reservedOK && reported > reserved {
			return false
		}
	}
	return true
}

func ParseBoundedTaskSeconds(v any) (float64, bool) {
	var sec float64
	switch t := v.(type) {
	case float64:
		sec = t
	case float32:
		sec = float64(t)
	case int:
		sec = float64(t)
	case int64:
		sec = float64(t)
	case uint:
		sec = float64(t)
	case uint64:
		sec = float64(t)
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, false
		}
		parsed, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, false
		}
		sec = parsed
	default:
		return 0, false
	}
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec <= 0 || sec > float64(relaycommon.MaxTaskDurationSeconds) {
		return 0, false
	}
	return sec, true
}

func classifyPollHTTP(statusCode int) string {
	switch {
	case statusCode >= 200 && statusCode < 300:
		return pollClassOK
	case statusCode == http.StatusNotFound || statusCode == http.StatusGone:
		return pollClassNotFound
	case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
		return pollClassAuth
	case statusCode == http.StatusTooManyRequests || statusCode >= 500:
		return pollClassTransient
	case statusCode >= 400 && statusCode < 500:
		return pollClassOtherClient
	default:
		return pollClassTransient
	}
}

func knownPollStatus(status model.TaskStatus) bool {
	switch status {
	case model.TaskStatusNotStart, model.TaskStatusSubmitted, model.TaskStatusQueued, model.TaskStatusInProgress, model.TaskStatusSuccess, model.TaskStatusFailure:
		return true
	default:
		return false
	}
}

func isNonTerminalPollStatus(status model.TaskStatus) bool {
	switch status {
	case model.TaskStatusNotStart, model.TaskStatusSubmitted, model.TaskStatusQueued, model.TaskStatusInProgress:
		return true
	default:
		return false
	}
}

// unrecognizedPollDetail pairs the plugin's reason with a bounded copy of the
// upstream body so the WARN line is enough to diagnose a parser gap.
func unrecognizedPollDetail(reason string, body []byte) string {
	const maxBodyChars = 512
	redacted := string(redactVideoResponseBody(body))
	if len(redacted) > maxBodyChars {
		redacted = redacted[:maxBodyChars] + "…"
	}
	if strings.TrimSpace(reason) == "" {
		return "body=" + redacted
	}
	return reason + "; body=" + redacted
}

func recordPollFailure(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, fromStatus model.TaskStatus, class string, statusCode int, detail string) error {
	task.PrivateData.PollFailures++
	retainOriginal := imageTaskRequiresOriginalReconciliation(task)
	if retainOriginal {
		task.PrivateData.ImageResultUnverified = true
	}
	// TASK_POLL_MAX_FAILURES <= 0 disables the consecutive-failure cutoff, matching
	// TASK_TIMEOUT_MINUTES semantics; the 72h sweep (TASK_TIMEOUT_MINUTES default
	// 4320) remains the only backstop.
	giveUp := !retainOriginal && constant.TaskPollMaxFailures > 0 && task.PrivateData.PollFailures >= constant.TaskPollMaxFailures
	if giveUp || class == pollClassUnrecognized || class == pollClassHookError {
		// The redacted body is intentionally not persisted to Task.Data on these
		// paths, and the fail reason of a task that is given up is a fixed
		// sentence, so the WARN line is the only operator-visible copy of the
		// class, the status and what the plugin could not interpret.
		logger.LogWarn(ctx, common.LogText("task %s poll %s (failures=%d, http=%d): %s", task.TaskID, class, task.PrivateData.PollFailures, statusCode, detail))
	}
	if giveUp {
		if pu := task.PrivateData.PostUpscale; pu != nil && (pu.State == model.PostUpscaleStateStage2Polling || pu.State == model.PostUpscaleStateStage2Finalizing) && HandlePostUpscaleStage2FailureFunc != nil {
			guard := model.PostUpscaleGuard{
				ExpectedStates:             []string{pu.State},
				CheckAttempt:               true,
				ExpectedAttempt:            pu.Stage2Attempts,
				CheckStage2TaskID:          true,
				ExpectedStage2TaskID:       pu.Stage2UpstreamTaskID,
				AllowStaleFinalizingBefore: time.Now().Unix() - postUpscaleStaleFinalizeSeconds,
			}
			return HandlePostUpscaleStage2FailureFunc(ctx, task, "Failed to query the upstream upscale task status", guard)
		}
		return failTaskFromPoll(ctx, adaptor, task, fromStatus, "Failed to query the upstream task status")
	}
	if _, err := task.UpdateWithStatus(fromStatus); err != nil {
		return err
	}
	return nil
}

// imageTaskRequiresOriginalReconciliation scopes the stronger result contract
// to newly accepted workbench requests. Historical tasks remain unchanged.
func imageTaskRequiresOriginalReconciliation(task *model.Task) bool {
	return task.HasVersionedSunburstImageInputs() && task.PrivateData.UpstreamTaskID != ""
}

func recordPollFailureForTasks(ctx context.Context, adaptor TaskPollingAdaptor, tasks []*model.Task, class string, statusCode int, detail string) error {
	var firstErr error
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if err := recordPollFailure(ctx, adaptor, task, task.Status, class, statusCode, detail); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func failTaskFromPoll(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, fromStatus model.TaskStatus, reason string) error {
	now := time.Now().Unix()
	snapPU := task.PrivateData.ClonePostUpscale()
	if pu := task.PrivateData.PostUpscale; pu != nil && pu.State == model.PostUpscaleStatePending {
		pu.State = model.PostUpscaleStateFailed
		pu.Stage2FailReason = reason
	}
	task.Status = model.TaskStatusFailure
	task.Progress = taskcommon.ProgressComplete
	if task.FinishTime == 0 {
		task.FinishTime = now
	}
	task.FailReason = reason
	won, err := updateTaskWithPostUpscaleCAS(task, fromStatus, snapPU)
	if err != nil {
		return err
	}
	if !won {
		return nil
	}
	finalizeTerminalTask(ctx, adaptor, task, relaycommon.FailTaskInfo(reason))
	return nil
}

func failTasksFromPoll(ctx context.Context, adaptor TaskPollingAdaptor, tasks []*model.Task, reason string) error {
	var firstErr error
	for _, task := range tasks {
		if task == nil {
			continue
		}
		if err := failTaskFromPoll(ctx, adaptor, task, task.Status, reason); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
