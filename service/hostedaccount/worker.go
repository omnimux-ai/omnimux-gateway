package hostedaccount

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/hostedgateway"
	"gorm.io/gorm"
)

func RegisterWorkers() {
	service.RegisterSystemTaskHandler(syncHandler{})
	service.RegisterSystemTaskHandler(deliverHandler{})
	service.RegisterSystemTaskHandler(warmupHandler{})
	service.RegisterSystemTaskHandler(pollHandler{})
}

func workersEnabled() bool {
	return common.GetEnvOrDefaultBool("HOSTED_WORKERS_ENABLED", true)
}

type syncHandler struct{}

func (syncHandler) Type() string { return model.SystemTaskTypeHostedSync }
func (syncHandler) Enabled() bool {
	return workersEnabled() && hostedgateway.NewFromEnv().Ready()
}
func (syncHandler) Interval() time.Duration { return 5 * time.Minute }
func (syncHandler) NewPayload() any         { return nil }
func (syncHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	n, err := DefaultService().SyncPhones(ctx)
	finishWorker(task, runnerID, map[string]any{"upserted": n}, err)
}

type deliverHandler struct{}

func (deliverHandler) Type() string { return model.SystemTaskTypeHostedDeliver }
func (deliverHandler) Enabled() bool {
	return workersEnabled()
}
func (deliverHandler) Interval() time.Duration { return 30 * time.Second }
func (deliverHandler) NewPayload() any         { return nil }
func (deliverHandler) Run(_ context.Context, task *model.SystemTask, runnerID string) {
	n, err := DefaultService().DeliverOpenOrders()
	finishWorker(task, runnerID, map[string]any{"orders": n}, err)
}

type warmupHandler struct{}

func (warmupHandler) Type() string { return model.SystemTaskTypeHostedWarmup }
func (warmupHandler) Enabled() bool {
	return workersEnabled()
}
func (warmupHandler) Interval() time.Duration {
	if warmupFastForward() {
		return 30 * time.Second
	}
	return 24 * time.Hour
}
func (warmupHandler) NewPayload() any { return nil }
func (warmupHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	_, _ = model.ApplyHostedGraceSweep(common.GetTimestamp())
	n, err := DefaultService().RunWarmupTick(ctx)
	finishWorker(task, runnerID, map[string]any{"warmup": n}, err)
}

type pollHandler struct{}

func (pollHandler) Type() string { return model.SystemTaskTypeHostedPoll }
func (pollHandler) Enabled() bool {
	return workersEnabled() && hostedgateway.NewFromEnv().Ready()
}
func (pollHandler) Interval() time.Duration { return 30 * time.Second }
func (pollHandler) NewPayload() any         { return nil }
func (pollHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	svc := DefaultService()
	dispatched, err := svc.DispatchDueTasks(ctx)
	polled := 0
	if err == nil {
		polled, err = svc.PollGatewayJobs(ctx)
	}
	finishWorker(task, runnerID, map[string]any{"dispatched": dispatched, "polled": polled}, err)
}

func finishWorker(task *model.SystemTask, runnerID string, result any, runErr error) {
	msg := ""
	status := model.SystemTaskStatusSucceeded
	if runErr != nil {
		msg = runErr.Error()
		status = model.SystemTaskStatusFailed
		logger.LogWarn(context.Background(), "hosted worker: "+msg)
	}
	_ = model.FinishSystemTask(task.TaskID, runnerID, status, result, msg)
}

func MapRegion(groupName, countryName string) (platform, region string, ok bool) {
	g := strings.ToLower(strings.TrimSpace(groupName))
	c := strings.ToLower(strings.TrimSpace(countryName))
	if strings.Contains(g, "美区") || c == "usa" || c == "united states" || c == "us" {
		return model.HostedPlatformTikTok, model.HostedRegionUS, true
	}
	return "", "", false
}

// DoNotAllocate matches a phone ID or an exact group:<name> selector.
func DoNotAllocate(selector string) bool {
	for entry := range strings.SplitSeq(os.Getenv("HOSTED_DO_NOT_ALLOCATE"), ",") {
		if selector != "" && strings.TrimSpace(entry) == selector {
			return true
		}
	}
	return false
}

func (s *Service) SyncPhones(ctx context.Context) (int, error) {
	if !s.GatewayReady() {
		return 0, ErrGatewayUnavailable
	}
	const pageSize = 50
	n := 0
	var syncErr error
	for pageNumber, lastPage := 1, 1; pageNumber <= lastPage; pageNumber++ {
		requestedAt, err := model.ReadDBTimestamp()
		if err != nil {
			return n, errors.Join(syncErr, err)
		}
		page, err := s.gw.PhoneList(ctx, pageNumber, pageSize)
		if err != nil {
			return n, errors.Join(syncErr, err)
		}
		if pageNumber == 1 && page.Total > 0 {
			lastPage = (page.Total-1)/pageSize + 1
		}
		if len(page.Items) == 0 {
			break
		}
		receivedAt, err := model.ReadDBTimestamp()
		if err != nil {
			return n, errors.Join(syncErr, err)
		}
		count, err := syncPhoneInventoryPage(page.Items, requestedAt, receivedAt)
		n += count
		syncErr = errors.Join(syncErr, err)
	}
	return n, syncErr
}

func syncPhoneInventoryPage(items []map[string]any, requestedAt, receivedAt int64) (int, error) {
	n := 0
	var syncErr error
	for _, item := range items {
		phoneID, _ := item["id"].(string)
		if phoneID == "" {
			if v, ok := item["envId"].(string); ok {
				phoneID = v
			}
		}
		if phoneID == "" {
			continue
		}
		groupName := strings.TrimSpace(nestedString(item, "group", "name"))
		// fork: Personal phone groups take precedence over the region's eligibility.
		excludedGroup := groupName != "" && DoNotAllocate("group:"+groupName)
		excluded := excludedGroup || DoNotAllocate(phoneID)
		observedAt := requestedAt
		if excluded {
			// Apply explicit exclusions when observed, even if another sync reached
			// this phone while the request was in flight.
			observedAt = receivedAt
		}
		country := nestedString(item, "equipmentInfo", "countryName")
		platform, region, mapped := MapRegion(groupName, country)
		status := model.HostedAccountAvailable
		if !mapped || excluded {
			status = model.HostedAccountProcuring
		}
		allocatable := mapped && !excluded
		tags, _ := item["tags"].(string)
		var existing model.HostedAccount
		err := model.DB.Where("phone_id = ?", phoneID).First(&existing).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			acc := &model.HostedAccount{
				PhoneID:     phoneID,
				Platform:    platform,
				Region:      region,
				Status:      status,
				Allocatable: allocatable,
				LastSyncAt:  observedAt,
				CreatedAt:   observedAt,
				UpdatedAt:   observedAt,
			}
			if err := model.DB.Create(acc).Error; err == nil {
				n++
				if !excludedGroup {
					syncInventoryTags(acc.ID, observedAt, tags)
				}
				continue
			} else if lookupErr := model.DB.Where("phone_id = ?", phoneID).First(&existing).Error; lookupErr != nil {
				syncErr = errors.Join(syncErr, err)
				continue
			}
		} else if err != nil {
			syncErr = errors.Join(syncErr, err)
			continue
		}
		updates := map[string]any{
			"last_sync_at": observedAt,
			"updated_at":   observedAt,
		}
		query := model.DB.Model(&existing)
		latestAllowedSync := observedAt
		if existing.AssignedUserID == 0 {
			query = query.Where("assigned_user_id = ?", 0)
			if status == model.HostedAccountAvailable {
				// An overlapping sync cannot make stock eligible again with an older
				// snapshot. When both reads start in one second, exclusions win.
				latestAllowedSync--
			}
			updates["platform"] = platform
			updates["region"] = region
			updates["allocatable"] = allocatable
			if excluded {
				// Retain newer database-clock observations. A timestamp ahead of
				// the database can be a legacy value from an application clock.
				updates["last_sync_at"] = gorm.Expr(
					"CASE WHEN last_sync_at > ? AND last_sync_at <= ? THEN last_sync_at ELSE ? END",
					observedAt, model.DBTimestampExpression(), observedAt)
				updates["status"] = gorm.Expr("CASE WHEN status = ? THEN ? ELSE status END",
					model.HostedAccountAvailable, model.HostedAccountProcuring)
			} else if status == model.HostedAccountAvailable {
				updates["status"] = gorm.Expr("CASE WHEN status = ? THEN ? ELSE status END",
					model.HostedAccountProcuring, model.HostedAccountAvailable)
			}
		}
		// Exclusions revoke eligibility even when a legacy row has a future
		// application-clock timestamp written before synchronization used DB time.
		if !excluded || existing.AssignedUserID != 0 {
			query = query.Where("(COALESCE(last_sync_at, 0) <= ? OR last_sync_at > ?)",
				latestAllowedSync, model.DBTimestampExpression())
		}
		result := query.Updates(updates)
		if result.Error != nil {
			syncErr = errors.Join(syncErr, result.Error)
			continue
		}
		n += int(result.RowsAffected)
		if result.RowsAffected > 0 && (!excludedGroup || existing.AssignedUserID != 0) {
			syncInventoryTags(existing.ID, observedAt, tags)
		}
	}
	return n, syncErr
}

func syncInventoryTags(accountID, observedAt int64, tags string) {
	// Optional metadata is independent of the eligibility write. Older MySQL
	// charsets and column length limits can reject otherwise valid provider text.
	if err := model.DB.Model(&model.HostedAccount{}).
		Where("id = ? AND last_sync_at = ?", accountID, observedAt).UpdateColumn("tags", tags).Error; err != nil {
		logger.LogWarn(context.Background(), "hosted account inventory tags were not synchronized")
	}
}

func (s *Service) PollGatewayJobs(ctx context.Context) (int, error) {
	if !s.GatewayReady() {
		return 0, nil
	}
	var tasks []*model.HostedTask
	err := model.DB.Where("status IN ? AND gateway_job_id <> ''", []string{
		model.HostedTaskQueued, model.HostedTaskRunning,
	}).Find(&tasks).Error
	if err != nil {
		return 0, err
	}
	n := 0
	for _, t := range tasks {
		job, err := s.gw.JobsGet(ctx, t.GatewayJobID, "")
		now := common.GetTimestamp()
		if err != nil {
			if isJobsGetNotFound(err) && strings.TrimSpace(t.GatewayJobID) != "" {
				_ = model.DB.Model(t).Updates(map[string]any{
					"status":     model.HostedTaskSucceeded,
					"updated_at": now,
				}).Error
				n++
			}
			continue
		}
		status := t.Status
		updates := map[string]any{
			"error_code": job.ErrorCode,
			"error_msg":  job.ErrorMsg,
			"updated_at": now,
		}
		switch strings.ToLower(job.Status) {
		case "succeeded", "success":
			status = model.HostedTaskSucceeded
		case "failed", "error":
			status = model.HostedTaskFailed
			t.Status = status
			mergeRefund(t, updates)
		case "cancelled", "canceled":
			status = model.HostedTaskCancelled
			t.Status = status
			mergeRefund(t, updates)
		case "running":
			status = model.HostedTaskRunning
		default:
			status = model.HostedTaskQueued
		}
		updates["status"] = status
		_ = model.DB.Model(t).Updates(updates)
		n++
	}
	return n, nil
}

func nestedString(m map[string]any, keys ...string) string {
	cur := any(m)
	for i, k := range keys {
		obj, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		v, ok := obj[k]
		if !ok {
			return ""
		}
		if i == len(keys)-1 {
			s, _ := v.(string)
			return s
		}
		cur = v
	}
	return ""
}
