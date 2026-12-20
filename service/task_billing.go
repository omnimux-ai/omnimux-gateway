package service

import (
	"context"
	"encoding/base64"
	"fmt"
	"maps"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

// LogTaskConsumption 记录任务消费日志和统计信息（仅记录，不涉及实际扣费）。
// 实际扣费已由 BillingSession（PreConsumeBilling + SettleBilling）完成。
func LogTaskConsumption(c *gin.Context, info *relaycommon.RelayInfo, task *model.Task) {
	versionedAccounting := task.HasVersionedSunburstImageInputs()
	if versionedAccounting {
		claimed, err := model.CommitTaskConsumptionUsage(task, info.PriceData.Quota)
		if err != nil {
			logger.LogWarn(c, common.LogText("failed to record task consumption stage, task %s: %s", task.TaskID, err.Error()))
			return
		}
		if !claimed {
			return
		}
	}
	tokenName := c.GetString("token_name")
	logContent := []*common.Message{common.NewMessage("Action {{action}}", map[string]any{"action": info.Action})}
	// 支持任务仅按次计费
	if common.StringsContains(constant.TaskPricePatches, info.OriginModelName) {
		logContent = append(logContent, common.NewMessage("Billed per request"))
	} else {
		var contents []string
		if otherRatios := info.PriceData.OtherRatios(); len(otherRatios) > 0 {
			for key, ra := range otherRatios {
				if 1.0 != ra {
					contents = append(contents, fmt.Sprintf("%s: %.2f", key, ra))
				}
			}
		}
		if snap := info.TieredBillingSnapshot; snap != nil {
			for key, value := range snap.UsageFacts {
				contents = append(contents, fmt.Sprintf("%s: %v", key, value))
			}
		}
		if len(contents) > 0 {
			logContent = append(logContent, common.NewMessage("Billing parameters: {{params}}", map[string]any{"params": strings.Join(contents, ", ")}))
		}
	}
	other := model.NewLogOther()
	other.SetPublic("is_task", true)
	other.SetPublic("request_path", c.Request.URL.Path)
	if taskDeliveredInline(c, task) {
		other.SetPublic("task_sync", true)
	}
	other.SetPublic("model_price", info.PriceData.ModelPrice)
	if info.PriceData.ModelRatio > 0 {
		other.SetPublic("model_ratio", info.PriceData.ModelRatio)
	}
	other.SetPublic("group_ratio", info.PriceData.GroupRatioInfo.GroupRatio)
	if info.PriceData.GroupRatioInfo.HasSpecialRatio {
		other.SetPublic("user_group_ratio", info.PriceData.GroupRatioInfo.GroupSpecialRatio)
	}
	if info.IsModelMapped {
		other.SetPublic("is_model_mapped", true)
		other.SetPublic("upstream_model_name", info.UpstreamModelName)
	}
	if snap := info.TieredBillingSnapshot; snap != nil {
		other.SetPublic("billing_mode", "tiered_expr")
		other.SetPublic("expr_b64", base64.StdEncoding.EncodeToString([]byte(snap.ExprString)))
		other.SetPublic("matched_tier", snap.EstimatedTier)
		if len(snap.UsageFacts) > 0 {
			other.SetPublic("usage_facts", snap.UsageFacts)
		}
		setTaskImageCount(other, snap.UsageFacts["image_count"])
	} else {
		setTaskImageCount(other, info.PriceData.OtherRatios()["image_count"])
	}
	appendTaskLogInfo(task, other)
	attachQuotaSaturation(c, info, other)
	logGroup := info.UsingGroup
	if override := strings.TrimSpace(common.GetContextKeyString(c, constant.ContextKeyBillingGroupOverride)); override != "" {
		logGroup = override
		other.SetAdmin("pipeline", map[string]any{
			"stage1_group":      info.UsingGroup,
			"stage1_channel_id": info.ChannelId,
		})
	}
	logErr := model.RecordConsumeLog(c, info.UserId, model.RecordConsumeLogParams{
		ChannelId: info.ChannelId,
		ModelName: info.OriginModelName,
		TokenName: tokenName,
		Quota:     info.PriceData.Quota,
		Content:   logContent,
		TokenId:   info.TokenId,
		Group:     logGroup,
		Other:     other,
	})
	if versionedAccounting {
		state := model.TaskConsumptionLogComplete
		if !common.LogConsumeEnabled {
			state = model.TaskConsumptionLogDisabled
		} else if logErr != nil {
			state = model.TaskConsumptionLogUnknown
		}
		if err := model.FinishTaskConsumptionLog(task, state); err != nil {
			logger.LogWarn(c, common.LogText("failed to record task consumption log outcome, task %s: %s", task.TaskID, err.Error()))
		}
		return
	}
	model.UpdateUserUsedQuotaAndRequestCount(info.UserId, info.PriceData.Quota)
	model.UpdateChannelUsedQuota(info.ChannelId, info.PriceData.Quota)
}

// ---------------------------------------------------------------------------
// 异步任务计费辅助函数
// ---------------------------------------------------------------------------

// resolveTokenKey 通过 TokenId 运行时获取令牌 Key（用于 Redis 缓存操作）。
// 如果令牌已被删除或查询失败，返回空字符串。
func resolveTokenKey(ctx context.Context, tokenId int, taskID string) string {
	token, err := model.GetTokenById(tokenId)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("failed to get token key (tokenId=%d, task=%s): %s", tokenId, taskID, err.Error()))
		return ""
	}
	return token.Key
}

// taskIsSubscription 判断任务是否通过订阅计费。
func taskIsSubscription(task *model.Task) bool {
	return task.PrivateData.BillingSource == BillingSourceSubscription && task.PrivateData.SubscriptionId > 0
}

func taskIsAppBilling(task *model.Task) bool {
	return task.PrivateData.BillingSource == BillingSourceApp && task.PrivateData.AppBillingReservationKey != ""
}

// taskAdjustFunding returns the actual applied delta. Subscription funding and
// its refund allocation persist with the task quota in one transaction.
func taskAdjustFunding(task *model.Task, actualQuota int) (int, error) {
	if taskIsAppBilling(task) {
		var delta int64
		var err error
		if actualQuota == 0 {
			delta, err = model.RefundAppBillingReservation(context.Background(), task.PrivateData.AppBillingReservationKey)
		} else {
			delta, err = model.SettleAppBillingReservation(
				context.Background(),
				task.PrivateData.AppBillingReservationKey,
				int64(actualQuota),
				setting.AppBillingAllowGatewayWalletFallback(),
			)
		}
		if err != nil {
			return 0, err
		}
		return int(delta), nil
	}
	if taskIsSubscription(task) {
		result, err := model.SettleTaskSubscriptionQuota(task, actualQuota)
		if err != nil {
			return 0, err
		}
		return result.QuotaDelta, nil
	}
	delta := actualQuota - task.Quota
	if delta > 0 {
		return delta, model.DecreaseUserQuota(task.UserId, delta, false)
	}
	return delta, model.IncreaseUserQuota(task.UserId, -delta, false)
}

// taskAdjustTokenQuota 调整任务的令牌额度，delta > 0 表示扣费，delta < 0 表示退还。
// 需要通过 resolveTokenKey 运行时获取 key（不从 PrivateData 中读取）。
func taskAdjustTokenQuota(ctx context.Context, task *model.Task, delta int) {
	if task.PrivateData.TokenId <= 0 || delta == 0 {
		return
	}
	tokenKey := resolveTokenKey(ctx, task.PrivateData.TokenId, task.TaskID)
	if tokenKey == "" {
		return
	}
	var err error
	if delta > 0 {
		err = model.DecreaseTokenQuota(task.PrivateData.TokenId, tokenKey, delta)
	} else {
		err = model.IncreaseTokenQuota(task.PrivateData.TokenId, tokenKey, -delta)
	}
	if err != nil {
		logger.LogWarn(ctx, common.LogText("failed to adjust token quota (delta=%d, task=%s): %s", delta, task.TaskID, err.Error()))
	}
}

// taskBillingOther 从 task 的 BillingContext 构建日志 Other 字段。
func taskBillingOther(task *model.Task) *model.LogOther {
	other := model.NewLogOther()
	if taskIsSubscription(task) {
		other.SetPublic("billing_source", BillingSourceSubscription)
		other.SetPublic("subscription_id", task.PrivateData.SubscriptionId)
		other.SetPublic("subscription_consumed", int64(task.Quota)-task.PrivateData.SubscriptionWalletConsumed)
		other.SetPublic("wallet_quota_deducted", task.PrivateData.SubscriptionWalletConsumed)
	} else if taskIsAppBilling(task) {
		other.SetPublic("billing_source", BillingSourceApp)
		if task.PrivateData.AppBenefitApplied != "" {
			other.SetPublic("app_benefit", task.PrivateData.AppBenefitApplied)
		}
	}
	// 前端列表按 is_task 选择任务档位渲染分支,缺失会把差额/退款日志误判成普通 relay 动态计费
	other.SetPublic("is_task", true)
	if bc := task.PrivateData.BillingContext; bc != nil {
		other.SetPublic("model_price", bc.ModelPrice)
		if bc.ModelRatio > 0 {
			other.SetPublic("model_ratio", bc.ModelRatio)
		}
		other.SetPublic("group_ratio", bc.GroupRatio)
		if priceData := taskBillingContextPriceData(bc); priceData != nil {
			for k, v := range priceData.OtherRatios() {
				if !other.SetPublic(k, v) {
					common.SysError(common.LogText("task billing other ratio key rejected: %s", k))
				}
			}
		}
		if snap := bc.TieredSnapshot; snap != nil {
			other.SetPublic("billing_mode", "tiered_expr")
			other.SetPublic("expr_b64", base64.StdEncoding.EncodeToString([]byte(snap.ExprString)))
			other.SetPublic("matched_tier", snap.EstimatedTier)
			if len(snap.UsageFacts) > 0 {
				other.SetPublic("usage_facts", snap.UsageFacts)
			}
			setTaskImageCount(other, snap.UsageFacts["image_count"])
		} else if priceData := taskBillingContextPriceData(bc); priceData != nil {
			setTaskImageCount(other, priceData.OtherRatios()["image_count"])
		}
	}
	props := task.Properties
	if props.UpstreamModelName != "" && props.UpstreamModelName != props.OriginModelName {
		other.SetPublic("is_model_mapped", true)
		other.SetPublic("upstream_model_name", props.UpstreamModelName)
	}
	appendTaskLogInfo(task, other)
	return other
}

// setTaskImageCount publishes the billed image quantity of an image task as
// other.image_count, the same field the HTTP image relay writes, so the log
// detail shows one "billable image count" regardless of the serving path. The
// value is a host-validated count fact (at most dto.MaxImageN), never a quota.
func setTaskImageCount(other *model.LogOther, value any) {
	count, ok := value.(float64)
	if !ok || count < 0 || count > float64(dto.MaxImageN) {
		return
	}
	other.SetPublic("image_count", common.QuotaRound(count))
}

// taskDeliveredInline reports whether the submitting HTTP request itself
// returns the task deliverable: the upstream completed immediately, or the
// request came through a synchronous host protocol (openai_image or
// openai_audio_speech) where the host waits for an asynchronous upstream task
// before answering. The usage log presents such requests as synchronous instead
// of as asynchronous jobs.
func taskDeliveredInline(c *gin.Context, task *model.Task) bool {
	if task != nil && (task.Status == model.TaskStatusSuccess || task.Status == model.TaskStatusFailure) {
		return true
	}
	pinnedValue, exists := c.Get(jsplugin.ContextKeyPinnedEndpoint)
	if !exists {
		return false
	}
	pinned, ok := pinnedValue.(jsplugin.PinnedEndpoint)
	return ok && (pinned.Protocol == jsplugin.ProtocolOpenAIImage || pinned.Protocol == jsplugin.ProtocolOpenAIAudioSpeech)
}

func appendTaskLogInfo(task *model.Task, other *model.LogOther) {
	if task == nil || other == nil {
		return
	}
	if task.TaskID != "" {
		other.SetPublic("task_id", task.TaskID)
	}
	if task.PrivateData.ResultDiscarded {
		// The result was delivered inline and the upstream snapshot was not
		// persisted, so no artifact can be retrieved for this task.
		other.SetPublic("result_discarded", true)
	}
	if task.PrivateData.Execution != nil {
		AppendTaskPluginAuditInfo(other, task.PrivateData.Execution.TaskPlugin)
	}
	if preparation := task.PrivateData.ObjectSwapPreparation; preparation != nil {
		var plan InfluencerObjectSwapPlan
		if common.Unmarshal(preparation.Details, &plan) == nil {
			other.SetAdmin("object_swap_understanding", map[string]any{
				"state": preparation.State,
				"trace": plan.Trace,
			})
		}
	}
	if pu := task.PrivateData.PostUpscale; pu != nil {
		other.SetAdmin("post_upscale", map[string]any{
			"state":                   pu.State,
			"target_resolution":       pu.TargetResolution,
			"delivered_resolution":    pu.DeliveredResolution,
			"stage1_channel_id":       pu.Stage1ChannelID,
			"stage1_upstream_task_id": pu.Stage1UpstreamTaskID,
			"stage2_channel_id":       pu.Stage2ChannelID,
			"stage2_model":            pu.Stage2Model,
			"stage2_upstream_task_id": pu.Stage2UpstreamTaskID,
		})
	}
	if task.PrivateData.UpstreamTaskID == "" && task.PrivateData.NodeName == "" {
		return
	}
	if task.PrivateData.UpstreamTaskID != "" {
		other.SetRoot("upstream_task_id", task.PrivateData.UpstreamTaskID)
	}
	if task.PrivateData.NodeName != "" {
		other.SetRoot("node_name", task.PrivateData.NodeName)
	}
}

func taskBillingContextPriceData(bc *model.TaskBillingContext) *types.PriceData {
	if bc == nil || len(bc.OtherRatios) == 0 {
		return nil
	}
	priceData := &types.PriceData{}
	if !priceData.ReplaceOtherRatios(bc.OtherRatios) {
		return nil
	}
	return priceData
}

func taskBillingChannelID(task *model.Task) int {
	if task != nil && task.PrivateData.PostUpscale != nil && task.PrivateData.PostUpscale.Stage1ChannelID > 0 {
		return task.PrivateData.PostUpscale.Stage1ChannelID
	}
	if task == nil {
		return 0
	}
	return task.ChannelId
}

func taskBillingGroup(task *model.Task) string {
	if task != nil && task.PrivateData.PostUpscale != nil && strings.TrimSpace(task.PrivateData.PostUpscale.BillingGroup) != "" {
		return task.PrivateData.PostUpscale.BillingGroup
	}
	if task == nil {
		return ""
	}
	return task.Group
}

// taskModelName 从 BillingContext 或 Properties 中获取模型名称。
func taskModelName(task *model.Task) string {
	if bc := task.PrivateData.BillingContext; bc != nil && bc.OriginModelName != "" {
		return bc.OriginModelName
	}
	return task.Properties.OriginModelName
}

// RefundTaskQuota 统一的任务失败退款逻辑。
// 当异步任务失败时，退还资金与令牌额度，并回减用户和渠道用量。
// 返回资金来源是否已成功退还；失败时保留 quota，供显式重试或人工对账。
func RefundTaskQuota(ctx context.Context, task *model.Task, reason string) bool {
	return refundTaskQuota(ctx, task, reason, true)
}

// ReleaseUnloggedTaskReservation returns a reservation whose consumption was
// never recorded. fork: a generation dispatch that expired before its result
// was persisted never accumulated user or channel usage, so only funding is
// returned; rolling usage back would drive those counters below their truth.
func ReleaseUnloggedTaskReservation(ctx context.Context, task *model.Task, reason string) bool {
	return refundTaskQuota(ctx, task, reason, false)
}

func refundTaskQuota(ctx context.Context, task *model.Task, reason string, rollbackUsage bool) bool {
	quota := task.Quota
	if quota == 0 && !taskIsSubscription(task) && !taskIsAppBilling(task) {
		return true
	}

	// 1. 退还资金来源（钱包或订阅）
	delta, err := taskAdjustFunding(task, 0)
	if err != nil {
		logger.LogWarn(ctx, common.LogText("failed to refund the funding source, task %s: %s", task.TaskID, err.Error()))
		return false
	}
	quota = -delta
	if quota == 0 {
		if taskIsAppBilling(task) && task.PrivateData.AppBenefitApplied != "" {
			other := taskBillingOther(task)
			other.SetPublic("task_id", task.TaskID)
			other.SetPublic("reason", reason)
			model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
				UserId:    task.UserId,
				LogType:   model.LogTypeRefund,
				ChannelId: taskBillingChannelID(task),
				ModelName: taskModelName(task),
				Quota:     0,
				TokenId:   task.PrivateData.TokenId,
				Group:     taskBillingGroup(task),
				Other:     other,
			})
		}
		return true
	}

	// 2. 退还令牌额度
	taskAdjustTokenQuota(ctx, task, -quota)

	// 3. 回减预扣时累计的用户和渠道用量，请求次数保持不变
	billingChannelID := taskBillingChannelID(task)
	billingGroup := taskBillingGroup(task)
	if rollbackUsage {
		model.UpdateUserUsedQuota(task.UserId, -quota)
		model.UpdateChannelUsedQuota(billingChannelID, -quota)
	}

	// 4. 记录日志
	other := taskBillingOther(task)
	other.SetPublic("task_id", task.TaskID)
	other.SetPublic("reason", reason)
	if !rollbackUsage {
		other.SetPublic("reservation_release", true)
	}
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   model.LogTypeRefund,
		ChannelId: billingChannelID,
		ModelName: taskModelName(task),
		Quota:     quota,
		TokenId:   task.PrivateData.TokenId,
		Group:     billingGroup,
		Other:     other,
	})

	// 5. 资金退款完成后再清除持久化标记。
	// 回写失败必须显式告警，避免漏掉潜在的重复退款风险。
	task.Quota = 0
	if !taskIsSubscription(task) {
		if err := task.UpdateQuota(); err != nil {
			logger.LogError(ctx, common.LogText("refund succeeded but clearing the task quota failed, task %s: %s", task.TaskID, err.Error()))
		}
	}
	return true
}

// RecalculateTaskQuota 通用的异步差额结算。
// actualQuota 是任务完成后的实际应扣额度，与预扣额度 (task.Quota) 做差额结算。
// reason 写入日志内容（例如按 token 重算或 adaptor 调整）。
// clamps 可选：若计算 actualQuota 时发生额度饱和，将其记入日志 admin_info（仅管理员可见）。
func RecalculateTaskQuota(ctx context.Context, task *model.Task, actualQuota int, reason *common.Message, clamps ...*common.QuotaClamp) {
	if actualQuota < 0 {
		return
	}
	preConsumedQuota := task.Quota
	quotaDelta := actualQuota - preConsumedQuota

	if quotaDelta == 0 && !taskIsSubscription(task) && !taskIsAppBilling(task) {
		logger.LogInfo(ctx, common.LogText("task %s pre-consumed quota matches the actual quota (%s, %s)",
			task.TaskID, logger.LogQuota(actualQuota), reason.Error()))
		return
	}

	logger.LogInfo(ctx, common.LogText("task %s settles the difference: delta=%s (actual %s, pre-consumed %s, %s)",
		task.TaskID,
		logger.LogQuota(quotaDelta),
		logger.LogQuota(actualQuota),
		logger.LogQuota(preConsumedQuota),
		reason.Error(),
	))

	// 调整资金来源
	quotaDelta, err := taskAdjustFunding(task, actualQuota)
	if err != nil {
		logger.LogError(ctx, common.LogText("failed to adjust funding for the difference, task %s: %s", task.TaskID, err.Error()))
		return
	}
	if quotaDelta == 0 {
		return
	}
	preConsumedQuota = actualQuota - quotaDelta

	// 调整令牌额度
	taskAdjustTokenQuota(ctx, task, quotaDelta)

	task.Quota = actualQuota
	if !taskIsSubscription(task) {
		if err := task.UpdateQuota(); err != nil {
			logger.LogError(ctx, common.LogText("failed to write back the settled task quota, task %s: %s", task.TaskID, err.Error()))
		}
	}

	// 提交阶段已经累计过一次请求；结算阶段只调整最终用量。
	billingChannelID := taskBillingChannelID(task)
	billingGroup := taskBillingGroup(task)
	model.UpdateUserUsedQuota(task.UserId, quotaDelta)
	model.UpdateChannelUsedQuota(billingChannelID, quotaDelta)

	var logType int
	var logQuota int
	if quotaDelta > 0 {
		logType = model.LogTypeConsume
		logQuota = quotaDelta
	} else {
		logType = model.LogTypeRefund
		logQuota = -quotaDelta
	}
	other := taskBillingOther(task)
	other.SetPublic("task_id", task.TaskID)
	other.SetPublic("pre_consumed_quota", preConsumedQuota)
	other.SetPublic("actual_quota", actualQuota)
	for _, clamp := range clamps {
		attachQuotaSaturationToOther(other, clamp)
	}
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   logType,
		Content:   []*common.Message{reason},
		ChannelId: billingChannelID,
		ModelName: taskModelName(task),
		Quota:     logQuota,
		TokenId:   task.PrivateData.TokenId,
		Group:     billingGroup,
		Other:     other,
		NodeName:  task.PrivateData.NodeName,
	})
}

// RecalculateTaskQuotaByTokens is retained as a fork-sync stub after legacy
// ratio/token fallback retirement; async tasks always settle via tiered expressions.
func RecalculateTaskQuotaByTokens(context.Context, *model.Task, int) bool {
	return false
}

// EvaluateTaskCompletionUsage evaluates actual facts against the frozen task
// expression. It neither mutates the snapshot nor moves funds: synchronous
// submission and polling have different persistence and settlement barriers.
func EvaluateTaskCompletionUsage(snap *billingexpr.BillingSnapshot, facts map[string]any) (billingexpr.TieredResult, map[string]any, error) {
	if snap == nil {
		return billingexpr.TieredResult{}, nil, fmt.Errorf("task billing snapshot is missing")
	}
	usage := make(map[string]any, len(snap.UsageFacts)+len(facts))
	maps.Copy(usage, snap.UsageFacts)
	maps.Copy(usage, facts)
	result, err := billingexpr.ComputeTieredQuotaWithRequest(snap, billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: usage})
	if err == nil && (result.ActualQuotaBeforeGroup < 0 || math.IsNaN(result.ActualQuotaBeforeGroup)) {
		err = fmt.Errorf("task completion expression produced an invalid cost")
	}
	return result, usage, err
}
