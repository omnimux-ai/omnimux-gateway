package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/task/apimart"
	"github.com/QuantumNous/new-api/relay/channel/task/fal"
	"github.com/QuantumNous/new-api/relay/channel/task/goeasy"
	"github.com/QuantumNous/new-api/relay/channel/task/gxgenai"
	jspluginadaptor "github.com/QuantumNous/new-api/relay/channel/task/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel/task/sora"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	relaytypes "github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/expr-lang/expr/ast"
	"github.com/gin-gonic/gin"
)

const maxTaskErrorBodyBytes = 64 << 10

type TaskSubmitResult struct {
	UpstreamTaskID string
	TaskData       []byte
	ClientResponse any
	Platform       constant.TaskPlatform
	Quota          int
	Immediate      *relaycommon.TaskInfo
	PluginState    []byte
	//PerCallPrice   types.PriceData
}

// ResolveOriginTask 处理基于已有任务的提交（remix / continuation）：
// 查找原始任务、从中提取模型名称、将渠道锁定到原始任务的渠道
// （通过 info.LockedChannel，重试时复用同一渠道并轮换 key），
// 以及提取 OtherRatios（时长、分辨率）。
// 该函数在控制器的重试循环之前调用一次，其结果通过 info 字段和上下文持久化。
func ResolveOriginTask(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	// 检测 remix action
	path := c.Request.URL.Path
	if strings.Contains(path, "/v1/videos/") && strings.HasSuffix(path, "/remix") {
		info.Action = constant.TaskActionRemix
	}

	// 提取 remix 任务的 video_id
	if info.Action == constant.TaskActionRemix {
		videoID := c.Param("video_id")
		if strings.TrimSpace(videoID) == "" {
			return service.TaskErrorWrapperLocal(fmt.Errorf("video_id is required"), "invalid_request", http.StatusBadRequest)
		}
		info.OriginTaskID = videoID
	}

	if info.OriginTaskID == "" {
		return nil
	}

	// 查找原始任务
	originTask, exist, err := model.GetByTaskId(info.UserId, info.OriginTaskID)
	if err != nil {
		return service.TaskErrorWrapper(err, "get_origin_task_failed", http.StatusInternalServerError)
	}
	if !exist {
		return service.TaskErrorWrapperLocal(errors.New("task_origin_not_exist"), "task_not_exist", http.StatusBadRequest)
	}

	// 从原始任务推导模型名称
	if info.OriginModelName == "" {
		if originTask.Properties.OriginModelName != "" {
			info.OriginModelName = originTask.Properties.OriginModelName
		} else if originTask.Properties.UpstreamModelName != "" {
			info.OriginModelName = originTask.Properties.UpstreamModelName
		} else {
			var taskData map[string]any
			_ = common.Unmarshal(originTask.Data, &taskData)
			if m, ok := taskData["model"].(string); ok && m != "" {
				info.OriginModelName = m
			}
		}
	}

	// 锁定到原始任务的渠道（重试时复用同一渠道，轮换 key）
	ch, err := model.GetChannelById(originTask.ChannelId, true)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "channel_not_found", http.StatusBadRequest)
	}
	if ch.Status != common.ChannelStatusEnabled {
		return service.TaskErrorWrapperLocal(errors.New("the channel of the origin task is disabled"), "task_channel_disable", http.StatusBadRequest)
	}
	info.LockedChannel = ch

	if originTask.ChannelId != info.ChannelId {
		key, _, newAPIError := ch.GetNextEnabledKey()
		if newAPIError != nil {
			return service.TaskErrorWrapper(newAPIError, "channel_no_available_key", newAPIError.StatusCode)
		}
		common.SetContextKey(c, constant.ContextKeyChannelKey, key)
		common.SetContextKey(c, constant.ContextKeyChannelType, ch.Type)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, ch.GetBaseURL())
		common.SetContextKey(c, constant.ContextKeyChannelId, originTask.ChannelId)

		info.ChannelBaseUrl = ch.GetBaseURL()
		info.ChannelId = originTask.ChannelId
		info.ChannelType = ch.Type
		info.ApiKey = key
	}

	// 提取 remix 参数（时长、分辨率 → OtherRatios / 表达式用量事实）
	if info.Action == constant.TaskActionRemix {
		if originTask.PrivateData.BillingContext != nil {
			// 新的 remix 逻辑：直接从原始任务的 BillingContext 中提取 OtherRatios（如果存在）
			for s, f := range originTask.PrivateData.BillingContext.OtherRatios {
				info.PriceData.AddOtherRatio(s, f)
			}
			if snap := originTask.PrivateData.BillingContext.TieredSnapshot; snap != nil && len(snap.UsageFacts) > 0 {
				facts := make(map[string]any, len(snap.UsageFacts))
				for key, val := range snap.UsageFacts {
					facts[key] = val
				}
				if rawSec, ok := facts["seconds"]; ok {
					if sec, ok := service.ParseBoundedTaskSeconds(rawSec); ok {
						facts["seconds"] = sec
					} else {
						delete(facts, "seconds")
					}
				}
				c.Set("origin_task_usage_facts", facts)
			}
		} else {
			// 旧的 remix 逻辑：直接从 task data 解析 seconds 和 size（如果存在）
			var taskData map[string]any
			_ = common.Unmarshal(originTask.Data, &taskData)
			secondsStr, _ := taskData["seconds"].(string)
			seconds, _ := strconv.Atoi(secondsStr)
			if seconds <= 0 {
				seconds = 4
			}
			// 历史任务数据可能包含未经校验的时长，作为计费乘数前必须钳制
			if seconds > relaycommon.MaxTaskDurationSeconds {
				seconds = relaycommon.MaxTaskDurationSeconds
			}
			sizeStr, _ := taskData["size"].(string)
			info.PriceData.AddOtherRatio("seconds", float64(seconds))
			info.PriceData.AddOtherRatio("size", 1)
			if sizeStr == "1792x1024" || sizeStr == "1024x1792" {
				info.PriceData.AddOtherRatio("size", 1.666667)
			}
		}
	}

	return nil
}

// ApplyChannelPin copies plugin-declared origin-task facts from the prepare
// context onto RelayInfo and, when the resolved pin retries on the same
// channel, writes LockedChannel. ResolveOriginTask is unchanged.
func ApplyChannelPin(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	if info == nil {
		return nil
	}
	if info.TaskRelayInfo == nil {
		info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
	}
	if tasks, ok := common.GetContextKeyType[[]*model.Task](c, constant.ContextKeyOriginTasks); ok {
		refs := make([]relaycommon.OriginTaskRef, 0, len(tasks))
		for _, task := range tasks {
			if task == nil {
				continue
			}
			refs = append(refs, relaycommon.OriginTaskRef{
				TaskID:         task.TaskID,
				UpstreamTaskID: task.GetUpstreamTaskID(),
				Action:         task.Action,
				Status:         string(task.Status),
				Data:           append([]byte(nil), task.Data...),
			})
		}
		info.OriginTasks = refs
	}
	pin, found, _ := service.GetChannelConstraints(c).ResolvedPin()
	if !found || pin.RetryMode != dto.PinRetrySameChannel {
		return nil
	}
	ch, err := model.CacheGetChannel(pin.ChannelId)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "origin_task_channel_disabled", http.StatusBadRequest)
	}
	if ch.Status != common.ChannelStatusEnabled {
		return service.TaskErrorWrapperLocal(errors.New("the channel of the origin task is disabled"), "origin_task_channel_disabled", http.StatusBadRequest)
	}
	info.LockedChannel = ch
	return nil
}

// ApplyOriginTaskAffinity is the compatibility name for ApplyChannelPin.
func ApplyOriginTaskAffinity(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	return ApplyChannelPin(c, info)
}

// EstimateTaskSubmissionPrice runs native validation and pricing on prepared
// queue input. An unfinished video plan can supply only stable pricing fields.
func EstimateTaskSubmissionPrice(c *gin.Context, info *relaycommon.RelayInfo, planPending bool) *dto.TaskError {
	_, _, taskErr := prepareTaskSubmissionPrice(c, info, true, planPending)
	return taskErr
}

func prepareTaskSubmissionPrice(c *gin.Context, info *relaycommon.RelayInfo, estimateOnly, planPending bool) (constant.TaskPlatform, channel.TaskAdaptor, *dto.TaskError) {
	info.InitChannelMeta(c)
	// Freeze the fully prepared request before any provider can replace its
	// parsed cache. Motion planning already updated it and removed internal
	// routing fields; the older queue JSON is only a fallback for unprepared
	// requests. Each provider receives its own complete copy.
	if c.GetBool("generation_queue_native_routing") {
		info.TieredBillingSnapshot = nil
		const canonicalRequestKey = "generation_queue_canonical_task_request"
		frozen, exists := c.Get(canonicalRequestKey)
		if !exists {
			prepared, preparedExists := c.Get("task_request")
			canonical, complete := prepared.(map[string]any)
			if !preparedExists || !complete {
				if err := common.UnmarshalBodyReusable(c, &canonical); err != nil {
					return "", nil, service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
				}
			}
			encoded, err := common.Marshal(canonical)
			if err != nil {
				return "", nil, service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
			}
			frozen = encoded
			c.Set(canonicalRequestKey, frozen)
		}
		encoded, valid := frozen.([]byte)
		if !valid {
			return "", nil, service.TaskErrorWrapperLocal(errors.New("prepared generation request is invalid"), "invalid_request", http.StatusBadRequest)
		}
		var original map[string]any
		if err := common.Unmarshal(encoded, &original); err != nil {
			return "", nil, service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		c.Set("task_request", original)
		delete(c.Keys, "task_quality")
	}

	// 1. 确定 platform → 创建适配器 → 验证请求
	platform := constant.TaskPlatform(c.GetString("platform"))
	if platform == "" || c.GetBool("generation_queue_native_routing") {
		platform = GetTaskPlatform(c)
	}
	platform, adaptor := getTaskAdaptorForRequest(c, platform)
	if adaptor == nil {
		code, message := TaskPlatformUnavailableError(platform)
		return "", nil, service.TaskErrorWrapperLocal(errors.New(message), code, http.StatusBadRequest)
	}
	// buildSubmitRequest runs during validation and the unreleased plugin
	// contract exposes this host-generated id to that hook.
	if info.PublicTaskID == "" {
		info.PublicTaskID = model.GenerateTaskID()
	}
	var quotePlugin *jspluginadaptor.TaskAdaptor
	if estimateOnly {
		switch typed := adaptor.(type) {
		case *jspluginadaptor.TaskAdaptor:
			if planPending {
				return "", nil, service.TaskErrorWrapperLocal(errors.New("plugin quote requires the planned video request"), "generation_quote_unavailable", http.StatusServiceUnavailable)
			}
			quotePlugin = typed
		case *sora.TaskAdaptor:
			if info.OriginModelName == "gpt-image-2.5-sunburst" {
				value, _ := c.Get("influencer_image_inputs")
				inputs, _ := value.(*model.GenerationImageInputs)
				if inputs == nil || info.ChannelOtherSettings.ImageTaskContract == nil ||
					(inputs.Mode != "text" && inputs.Source == nil) || (inputs.Mode == "masked_edit" && inputs.Mask == nil) {
					return "", nil, service.TaskErrorWrapperLocal(errors.New("image quote requires frozen product inputs"), "generation_quote_unavailable", http.StatusServiceUnavailable)
				}
			}
		case *apimart.TaskAdaptor, *goeasy.TaskAdaptor, *gxgenai.TaskAdaptor, *fal.TaskAdaptor:
			// These adaptors validate and estimate from the request and channel metadata.
		default:
			return "", nil, service.TaskErrorWrapperLocal(errors.New("task adaptor requires dispatch preparation"), "generation_quote_unavailable", http.StatusServiceUnavailable)
		}
	}
	adaptor.Init(info)
	// Plugin submit hooks run during ValidateRequestAndSetAction and cache the
	// upstream body. OriginModelName is already seeded on that line (protocol
	// resolved_task_model, legacy submit, or GenRelayInfo original_model), so
	// map before validation. The empty-name CoverTaskActionToModelName
	// synthesis happens after validate and cannot move; skip the late block
	// when early mapping ran so a chain is never applied twice.
	if info.OriginModelName == "" && helper.IsGPTImageStandardRoute(c, info) {
		info.OriginModelName = common.GetContextKeyString(c, constant.ContextKeyOriginalModel)
	}
	mappedBeforeValidate := info.OriginModelName != ""
	if mappedBeforeValidate {
		info.UpstreamModelName = info.OriginModelName
		if err := helper.ModelMappedHelper(c, info, nil); err != nil {
			return "", nil, service.TaskErrorWrapperLocal(err, "model_mapping_failed", http.StatusBadRequest)
		}
	}
	// fork: the reviewed standard quote rejects unsupported input before a
	// plugin can cache a supplier request and before native funding is reserved.
	if helper.IsGPTImageStandardRoute(c, info) && sora.IsEvoLinkGPTImageModel(info.GetUpstreamModelName()) {
		if err := helper.ValidateGPTImageStandardRequest(c, info); err != nil {
			return "", nil, service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if _, native := adaptor.(*sora.TaskAdaptor); !native {
			return "", nil, service.TaskErrorWrapperLocal(errors.New("standard image group requires the reviewed native image adaptor"), "invalid_request", http.StatusBadRequest)
		}
	}
	var taskErr *dto.TaskError
	if quotePlugin != nil {
		taskErr = quotePlugin.ValidateRequestForQuote(c, info)
	} else {
		taskErr = adaptor.ValidateRequestAndSetAction(c, info)
	}
	if taskErr != nil {
		return "", nil, taskErr
	}

	// 2. 确定模型名称
	modelName := info.OriginModelName
	if modelName == "" {
		modelName = service.CoverTaskActionToModelName(platform, info.Action)
	}

	if !mappedBeforeValidate {
		info.OriginModelName = modelName
		info.UpstreamModelName = modelName
		if err := helper.ModelMappedHelper(c, info, nil); err != nil {
			return "", nil, service.TaskErrorWrapperLocal(err, "model_mapping_failed", http.StatusBadRequest)
		}
	}

	// 渠道可声明「按请求参数选上游模型」（见 docs/ops/model-tier-pricing-decisions-zh.md §21）。
	// 任务链路拿不到 dto.ImageRequest，参数直接取自可复用的请求体。
	if info.ChannelMeta != nil && info.ChannelMeta.ChannelOtherSettings.AdvancedCustom != nil {
		var sizeProbe struct {
			Size string `json:"size"`
		}
		if err := common.UnmarshalBodyReusable(c, &sizeProbe); err == nil && sizeProbe.Size != "" {
			helper.ApplyModelByParamLookup(info, func(param string) string {
				if param == "size" {
					return sizeProbe.Size
				}
				return ""
			})
		}
	}

	if helper.IsGPTImageStandardRoute(c, info) && sora.IsEvoLinkGPTImageModel(info.GetUpstreamModelName()) {
		if err := helper.ValidateGPTImageStandardRequest(c, info); err != nil {
			return "", nil, service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if _, native := adaptor.(*sora.TaskAdaptor); !native {
			return "", nil, service.TaskErrorWrapperLocal(errors.New("standard image group requires the reviewed native image adaptor"), "invalid_request", http.StatusBadRequest)
		}
	}

	// 4. 价格计算：仅允许计费表达式路径，禁止旧版按次/倍率回退
	info.OriginModelName = modelName
	pluginKey := c.GetString("task_plugin_key")
	pinnedValue, _ := c.Get(jsplugin.ContextKeyPinnedPlugin)
	pinnedPlugin, _ := pinnedValue.(jsplugin.PinnedPlugin)
	if pinnedPlugin.Plugin != nil {
		pluginKey = pinnedPlugin.Plugin.Meta.Key
	}
	exprStr, exists := billing_setting.ResolveTaskBillingExpr(pluginKey, modelName, info.UpstreamModelName)
	if planPending && taskPricingNeedsVideoPlan(exprStr) {
		return "", nil, service.TaskErrorWrapperLocal(errors.New("task pricing requires the planned video request"), "generation_quote_unavailable", http.StatusServiceUnavailable)
	}
	if !exists || strings.TrimSpace(exprStr) == "" {
		return "", nil, service.TaskErrorWrapper(helper.ModelPriceNotConfiguredError(c, modelName, info.UserId), "model_price_error", http.StatusBadRequest)
	}
	provider, supported := adaptor.(channel.TaskUsageFactsProvider)
	// fork: 请求域固定价（按次）只依赖请求自身，提交时即可定价、结算期保留预扣，
	// 因此不需要适配器提供用量事实。只有与用量键混写的固定价才继续拒绝——
	// 那种表达式会让同一次执行同时产生按次与按量两种语义。
	requestScopedFixed := billingexpr.IsRequestScopedFixedPricing(exprStr)
	if billingexpr.UsesFixedPricing(exprStr) && !requestScopedFixed {
		return "", nil, service.TaskErrorWrapper(fmt.Errorf("fixed pricing is not supported for task usage expressions"), "model_price_error", http.StatusBadRequest)
	}
	tokenProvider, supportsTokenUsage := adaptor.(channel.TaskTokenUsageProvider)
	usesTokenVars := billingexpr.UsesTokenVars(exprStr)
	usesUsageVars := len(billingexpr.UsedUsageKeys(exprStr)) > 0
	tokenUsageMode := usesTokenVars && !usesUsageVars && supportsTokenUsage && !requestScopedFixed
	if (usesTokenVars && !tokenUsageMode) || (!requestScopedFixed && !tokenUsageMode && !supported) {
		return "", nil, service.TaskErrorWrapper(fmt.Errorf("task model %s has no usage expression or meter", modelName), "model_price_error", http.StatusBadRequest)
	}
	sharedModel := pinnedPlugin.Generation.SharedModel(modelName) || pinnedPlugin.Generation.SharedModel(info.UpstreamModelName)
	if sharedModel && pinnedPlugin.Plugin != nil {
		schema, _ := pinnedPlugin.Plugin.Meta.UsageForModels(info.UpstreamModelName, modelName)
		if !billing_setting.TaskExprCompatible(exprStr, schema) {
			return "", nil, service.TaskErrorWrapper(fmt.Errorf("task model %s pricing is not configured for plugin %s", modelName, pluginKey), "model_price_error", http.StatusBadRequest)
		}
	}
	var facts map[string]any
	var preExtractedFacts map[string]any
	hasPreExtractedFacts := false
	var err error
	if sora.IsNanoBanana3Model(info) {
		if validatedProvider, ok := adaptor.(channel.TaskValidatedUsageFactsProvider); ok {
			preExtractedFacts, err = validatedProvider.ExtractUsageFactsValidated(c, info)
			if err != nil {
				return "", nil, service.TaskErrorWrapperLocal(err, "plugin_usage_invalid", http.StatusBadRequest)
			}
			hasPreExtractedFacts = true
			if mode, _ := preExtractedFacts["mode"].(string); mode == "layer_decomposition" {
				usedKeys := billingexpr.UsedUsageKeys(exprStr)
				if !usedKeys["mode"] || !usedKeys["stage"] || !usedKeys["credits"] {
					return "", nil, service.TaskErrorWrapper(fmt.Errorf("task model %s layer_decomposition pricing is not configured", modelName), "model_price_error", http.StatusBadRequest)
				}
			}
		}
	}
	requestInput := billingexpr.RequestInput{}
	tokenParams := billingexpr.TokenParams{}
	if requestScopedFixed {
		requestInput, err = helper.ResolveTaskBillingRequestInput(c, info, exprStr)
		if err != nil {
			return "", nil, service.TaskErrorWrapperLocal(err, "plugin_usage_invalid", http.StatusBadRequest)
		}
	} else if tokenUsageMode {
		tokens, tokenErr := tokenProvider.ExtractTokenUsage(c, info)
		if tokenErr != nil {
			return "", nil, service.TaskErrorWrapperLocal(tokenErr, "plugin_usage_invalid", http.StatusBadRequest)
		}
		tokenParams = billingexpr.TokenParams{P: float64(tokens), Len: float64(tokens)}
	} else {
		if hasPreExtractedFacts {
			facts = preExtractedFacts
		} else if validatedProvider, ok := adaptor.(channel.TaskValidatedUsageFactsProvider); ok {
			facts, err = validatedProvider.ExtractUsageFactsValidated(c, info)
			if err != nil {
				return "", nil, service.TaskErrorWrapperLocal(err, "plugin_usage_invalid", http.StatusBadRequest)
			}
		} else {
			facts = provider.ExtractUsageFacts(c, info)
		}
		requestInput = billingexpr.RequestInput{Usage: facts}
	}
	cost, trace, runErr := billingexpr.RunExprWithRequest(exprStr, tokenParams, requestInput)
	if runErr != nil || math.IsNaN(cost) || math.IsInf(cost, 0) || cost < 0 {
		if runErr == nil {
			runErr = fmt.Errorf("invalid task expression result")
		}
		return "", nil, service.TaskErrorWrapper(runErr, "model_price_error", http.StatusBadRequest)
	}
	groupRatioInfo := helper.HandleGroupRatio(c, info)
	beforeGroup := cost * common.QuotaPerUnit
	taskUsageBilling := true
	if requestScopedFixed || tokenUsageMode {
		beforeGroup = cost / 1_000_000 * common.QuotaPerUnit
		taskUsageBilling = false
	}
	quota, clamp := common.QuotaRoundChecked(beforeGroup * groupRatioInfo.GroupRatio)
	noteTaskQuotaClamp(info, clamp)
	freeModel := false
	if clamp == nil && info.QuotaClamp == nil && !operation_setting.GetQuotaSetting().EnableFreeModelPreConsume {
		if groupRatioInfo.GroupRatio == 0 || cost == 0 {
			quota = 0
			freeModel = true
		}
	}
	priceData := types.PriceData{
		FreeModel:         freeModel,
		Quota:             quota,
		QuotaToPreConsume: quota,
		GroupRatioInfo:    groupRatioInfo,
	}
	info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{
		EstimatedImageCount:       trace.ImageCount,
		BillingMode:               billing_setting.BillingModeTieredExpr,
		ModelName:                 modelName,
		ExprString:                exprStr,
		ExprHash:                  billingexpr.ExprHashString(exprStr),
		GroupRatio:                groupRatioInfo.GroupRatio,
		EstimatedQuotaBeforeGroup: beforeGroup,
		EstimatedQuotaAfterGroup:  quota,
		EstimatedTier:             trace.MatchedTier,
		EstimatedBillingUnit:      trace.BillingUnit,
		EstimatedFixedPrice:       trace.FixedPrice,
		QuotaPerUnit:              common.QuotaPerUnit,
		ExprVersion:               billingexpr.ExprVersion(exprStr),
		TaskUsageBilling:          taskUsageBilling,
		UsageFacts:                facts,
	}
	info.PriceData = priceData

	return platform, adaptor, nil
}

// An unfinished video can be priced from the validated duration and framing.
// Require literal probes of those fields so dynamic paths cannot inspect the
// temporary prompt or media that the planner will remove or replace.
func taskPricingNeedsVideoPlan(expression string) bool {
	if !billingexpr.UsedVars(expression)["param"] {
		return false
	}
	program, err := billingexpr.CompileFromCache(expression)
	if err != nil {
		return true
	}
	var references, stableCalls int
	ast.Find(program.Node(), func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.IdentifierNode:
			if n.Value == "param" {
				references++
			}
		case *ast.CallNode:
			callee, ok := n.Callee.(*ast.IdentifierNode)
			if !ok || callee.Value != "param" || len(n.Arguments) != 1 {
				break
			}
			if field, ok := n.Arguments[0].(*ast.StringNode); ok {
				switch field.Value {
				case "seconds", "duration", "resolution", "aspect_ratio":
					stableCalls++
				}
			}
		}
		return false
	})
	return references != stableCalls
}

// RelayTaskSubmit 完成 task 提交的全部流程（每次尝试调用一次）：
// 刷新渠道元数据 → 确定 platform/adaptor → 验证请求 →
// 估算计费(EstimateBilling) → 计算价格 → 预扣费（仅首次）→
// 构建/发送/解析上游请求 → 提交后计费调整(AdjustBillingOnSubmit)。
// 共享控制器编排负责未落库退款、最终额度预留、落库和结算。
func RelayTaskSubmit(c *gin.Context, info *relaycommon.RelayInfo) (*TaskSubmitResult, *dto.TaskError) {
	if apiErr := service.CheckGenerationDebt(info); apiErr != nil {
		return nil, service.TaskErrorFromAPIError(c, apiErr)
	}
	platform, adaptor, taskErr := prepareTaskSubmissionPrice(c, info, false, false)
	if taskErr != nil {
		return nil, taskErr
	}

	// 7. 预扣费（仅首次 — 重试时 info.Billing 已存在，跳过）
	if gate, exists := c.Get("generation_queue_quote_gate"); exists {
		if validate, ok := gate.(func() error); ok {
			if err := validate(); err != nil {
				failure := service.TaskErrorWrapperLocal(err, "generation_quote_changed", http.StatusConflict)
				failure.NoTaskCreated = true
				return nil, failure
			}
		}
	}
	if info.Billing == nil && !info.PriceData.FreeModel {
		info.ForcePreConsume = true
		if apiErr := service.PreConsumeBilling(c, info.PriceData.Quota, info); apiErr != nil {
			return nil, service.TaskErrorFromAPIError(c, apiErr)
		}
	}

	// 8. 构建请求体
	requestBody, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		failure := service.TaskErrorWrapper(err, "build_request_failed", http.StatusInternalServerError)
		failure.NoTaskCreated = true
		return nil, failure
	}

	// fork: preserve native validation/preconsume/build ordering before the optional queue gate.
	if info.BeforeTaskSend != nil {
		if err := info.BeforeTaskSend(platform); err != nil {
			return nil, service.TaskErrorWrapperLocal(err, "generation_snapshot_failed", http.StatusInternalServerError)
		}
	}
	// 9. 发送请求
	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		if errors.Is(err, model.ErrVoiceCloneOwnedByOther) {
			failure := service.TaskErrorWrapperLocal(model.ErrVoiceCloneOwnedByOther, "voice_speaker_forbidden", http.StatusForbidden)
			failure.NoTaskCreated = true
			return nil, failure
		}
		var notSent *channel.TaskRequestNotSentError
		isNotSent := errors.As(err, &notSent)
		// fork: map sent upstream timeouts to 504 so decideTaskRetry stops
		// non-idempotent POST submissions via system_retry_exclusion instead of
		// risking duplicate upstream jobs, while preserving pre-send retries.
		statusCode := http.StatusInternalServerError
		if !isNotSent {
			var apiErr *relaytypes.NewAPIError
			var netErr net.Error
			if (errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusGatewayTimeout) ||
				errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
				statusCode = http.StatusGatewayTimeout
			}
		}
		failure := service.TaskErrorWrapper(err, "do_request_failed", statusCode)
		failure.NoTaskCreated = isNotSent
		return nil, failure
	}
	if resp == nil {
		return nil, service.TaskErrorWrapperLocal(errors.New("upstream returned an empty response"), "fail_to_fetch_task", http.StatusBadGateway)
	}
	defer resp.Body.Close()
	// Any 2xx is a successful submission: task APIs commonly answer 201 Created
	// or 202 Accepted, and parseSubmitResponse receives the exact status code.
	if resp.StatusCode/100 != 2 {
		info.TaskSubmitHTTPStatus = resp.StatusCode
		pinned, _ := common.GetContextKeyType[jsplugin.PinnedRoute](c, jsplugin.ContextKeyPinnedRoute)
		structured := pinned.Route.Type == jsplugin.RouteTypeSubmit && pinned.Route.UpstreamError == jsplugin.RouteUpstreamErrorStructured
		bodyLimit := int64(maxTaskErrorBodyBytes)
		if structured {
			bodyLimit++
		}
		responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, bodyLimit))
		classifyBody := responseBody[:min(len(responseBody), maxTaskErrorBodyBytes)]
		code := "fail_to_fetch_task"
		if resp.StatusCode == http.StatusBadRequest && extractUpstreamTaskErrorCode(classifyBody) == "video_reference_disabled" {
			code = "video_reference_disabled"
		}
		noTaskCreated := code == "video_reference_disabled" || IsDeterministicTaskSubmitRejectionStatus(resp.StatusCode) ||
			isDeterministicUpstreamPreDispatchRejection(resp.StatusCode, classifyBody)
		if structured {
			var projectionBody []byte
			if readErr == nil && len(responseBody) <= maxTaskErrorBodyBytes {
				projectionBody = responseBody
			}
			message := fmt.Sprintf("task submission returned HTTP %d", resp.StatusCode)
			return nil, &dto.TaskError{
				Code:          code,
				StatusCode:    resp.StatusCode,
				NoTaskCreated: noTaskCreated,
				Message:       message,
				Error:         errors.New(message),
				Upstream:      structuredTaskUpstreamError(resp.StatusCode, resp.Header, projectionBody),
			}
		}
		errMsg := string(responseBody)
		// fork: sanitize raw 5xx HTML gateway pages and empty bodies so callers do
		// not receive edge HTML error pages while keeping JSON/text errors intact.
		if resp.StatusCode >= http.StatusInternalServerError {
			trimmed := strings.TrimSpace(errMsg)
			lowerTrimmed := strings.ToLower(trimmed)
			contentType := strings.ToLower(resp.Header.Get("Content-Type"))
			if trimmed == "" || strings.Contains(contentType, "text/html") ||
				strings.HasPrefix(lowerTrimmed, "<!doctype html") || strings.HasPrefix(lowerTrimmed, "<html") {
				if statusText := http.StatusText(resp.StatusCode); statusText != "" {
					errMsg = fmt.Sprintf("upstream gateway error (HTTP %d %s)", resp.StatusCode, statusText)
				} else {
					errMsg = fmt.Sprintf("upstream gateway error (HTTP %d)", resp.StatusCode)
				}
			}
		}
		failure := service.TaskErrorWrapper(errors.New(errMsg), code, resp.StatusCode)
		failure.NoTaskCreated = noTaskCreated
		return nil, failure
	}

	// 10. Parse only. The controller presents the response after the durable
	// task barrier and billing settlement.
	parsed, taskErr := adaptor.ParseResponse(c, resp, info)
	if taskErr != nil {
		return nil, taskErr
	}
	if parsed == nil {
		return nil, service.TaskErrorWrapperLocal(errors.New("task adaptor returned an empty response"), "plugin_submit_response_invalid", http.StatusBadGateway)
	}

	// 11. 提交后计费调整：让适配器根据上游实际返回调整 OtherRatios
	finalQuota := info.PriceData.Quota
	if info.AppBenefitApplied != "" {
		finalQuota = 0
	} else if parsed.Immediate != nil && parsed.Immediate.Status == model.TaskStatusFailure {
		finalQuota = 0
	} else if snap := info.TieredBillingSnapshot; snap != nil {
		if parsed.Immediate != nil && parsed.Immediate.Status == model.TaskStatusSuccess && len(parsed.Immediate.UsageFacts) > 0 {
			settlement, facts, err := service.EvaluateTaskCompletionUsage(snap, parsed.Immediate.UsageFacts)
			if err != nil {
				logger.LogWarn(c, common.LogText("task immediate usage settlement failed; retaining reserved quota: %v", err))
			} else {
				finalQuota = settlement.ActualQuotaAfterGroup
				snap.UsageFacts = facts
				snap.EstimatedTier = settlement.MatchedTier
				noteTaskQuotaClamp(info, settlement.Clamp)
			}
		} else if !snap.TaskUsageBilling && billingexpr.UsesTokenVars(snap.ExprString) && !billingexpr.IsRequestScopedFixedPricing(snap.ExprString) {
			if tokenProvider, ok := adaptor.(channel.TaskTokenUsageProvider); ok {
				if actualTokens, hasActual := tokenProvider.ExtractSubmittedTokenUsage(parsed.TaskData); hasActual && actualTokens >= 0 {
					params := billingexpr.TokenParams{P: float64(actualTokens), Len: float64(actualTokens)}
					cost, trace, runErr := billingexpr.RunExprWithRequest(snap.ExprString, params, billingexpr.RequestInput{})
					if runErr == nil && !math.IsNaN(cost) && !math.IsInf(cost, 0) && cost >= 0 {
						beforeGroup := cost / 1_000_000 * snap.QuotaPerUnit
						adjusted, clamp := common.QuotaRoundChecked(beforeGroup * snap.GroupRatio)
						finalQuota = adjusted
						snap.EstimatedQuotaBeforeGroup = beforeGroup
						snap.EstimatedQuotaAfterGroup = adjusted
						snap.EstimatedTier = trace.MatchedTier
						noteTaskQuotaClamp(info, clamp)
					}
				}
			}
		}
	} else {
		if adjustedRatios := adaptor.AdjustBillingOnSubmit(info, parsed.TaskData); len(adjustedRatios) > 0 {
			if adjustedQuota, ok := recalcQuotaFromRatios(info, adjustedRatios); ok {
				// 基于调整后的 ratios 重新计算 quota
				finalQuota = adjustedQuota
				info.PriceData.ReplaceOtherRatios(adjustedRatios)
				info.PriceData.Quota = finalQuota
			}
		}
	}

	info.PriceData.Quota = finalQuota

	return &TaskSubmitResult{
		UpstreamTaskID: parsed.UpstreamTaskID,
		TaskData:       parsed.TaskData,
		ClientResponse: parsed.ClientResponse,
		Platform:       platform,
		Quota:          finalQuota,
		Immediate:      parsed.Immediate,
		PluginState:    parsed.PluginState,
	}, nil
}

// recalcQuotaFromRatios 根据 adjustedRatios 重新计算 quota。
// 公式: baseQuota × ∏(ratio) — 其中 baseQuota 是不含 OtherRatios 的基础额度。
func recalcQuotaFromRatios(info *relaycommon.RelayInfo, ratios map[string]float64) (int, bool) {
	// 从 PriceData 获取不含 OtherRatios 的基础价格
	baseQuota := info.PriceData.RemoveOtherRatiosFromFloat(float64(info.PriceData.Quota))
	priceData := info.PriceData
	if !priceData.ReplaceOtherRatios(ratios) {
		return 0, false
	}
	// 应用新的 ratios
	result := priceData.ApplyOtherRatiosToFloat(baseQuota)
	quota, clamp := common.QuotaFromFloatChecked(result)
	noteTaskQuotaClamp(info, clamp)
	return quota, true
}

// noteTaskQuotaClamp records the first quota saturation event onto the task's
// RelayInfo so LogTaskConsumption can surface it on the submit log's
// admin_info. First non-nil clamp wins.
func noteTaskQuotaClamp(info *relaycommon.RelayInfo, clamp *common.QuotaClamp) {
	if clamp == nil || info == nil {
		return
	}
	if info.QuotaClamp == nil {
		info.QuotaClamp = clamp
	}
}

var fetchRespBuilders = map[int]func(c *gin.Context) (respBody []byte, taskResp *dto.TaskError){
	relayconstant.RelayModeVideoFetchByID: videoFetchByIDRespBodyBuilder,
}

func RelayTaskFetch(c *gin.Context, relayMode int) (taskResp *dto.TaskError) {
	respBuilder, ok := fetchRespBuilders[relayMode]
	if !ok {
		// Prefer context relay_mode when Path2RelayMode misclassified (e.g. image poll path).
		if alt := c.GetInt("relay_mode"); alt != 0 {
			if b, ok2 := fetchRespBuilders[alt]; ok2 {
				respBuilder = b
				ok = true
			}
		}
	}
	if !ok {
		return service.TaskErrorWrapperLocal(errors.New("invalid_relay_mode"), "invalid_relay_mode", http.StatusBadRequest)
	}

	respBody, taskErr := respBuilder(c)
	if taskErr != nil {
		return taskErr
	}
	if len(respBody) == 0 {
		respBody = []byte("{\"code\":\"success\",\"data\":null}")
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	_, err := io.Copy(c.Writer, bytes.NewBuffer(respBody))
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "copy_response_body_failed", http.StatusInternalServerError)
		return
	}
	return
}

func videoFetchByIDRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	taskId := c.Param("task_id")
	if taskId == "" {
		taskId = c.GetString("task_id")
	}
	userId := c.GetInt("id")

	originTask, exist, err := model.GetByTaskId(userId, taskId)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "get_task_failed", http.StatusInternalServerError)
		return
	}
	if !exist || !originTask.ResultRetrievable() {
		taskResp = service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusBadRequest)
		return
	}

	isOpenAIVideoAPI := strings.HasPrefix(c.Request.RequestURI, "/v1/videos/")

	// Gemini/Vertex 支持实时查询：用户 fetch 时直接从上游拉取最新状态
	if realtimeResp := tryRealtimeFetch(originTask, isOpenAIVideoAPI); len(realtimeResp) > 0 {
		respBody = realtimeResp
		return
	}

	// OpenAI Video API 格式: 走各 adaptor 的 ConvertToOpenAIVideo
	if isOpenAIVideoAPI {
		adaptor := GetTaskAdaptor(originTask.Platform)
		if adaptor == nil {
			taskResp = service.TaskErrorWrapperLocal(fmt.Errorf("invalid channel id: %d", originTask.ChannelId), "invalid_channel_id", http.StatusBadRequest)
			return
		}
		if converter, ok := adaptor.(channel.OpenAIVideoConverter); ok {
			openAIVideoData, err := converter.ConvertToOpenAIVideo(originTask)
			if err != nil {
				taskResp = service.TaskErrorWrapper(err, "convert_to_openai_video_failed", http.StatusInternalServerError)
				return
			}
			respBody = openAIVideoData
			return
		}
		taskResp = service.TaskErrorWrapperLocal(fmt.Errorf("not_implemented:%s", originTask.Platform), "not_implemented", http.StatusNotImplemented)
		return
	}

	// 通用 TaskDto 格式
	taskDto := TaskModel2Dto(originTask)
	if originTask.Status == model.TaskStatusSuccess && originTask.ResultRetrievable() && !relayTaskHasPluginExecution(originTask) && originTask.IsImageTask() {
		if urls := originTask.GetRawUpstreamURLs(); len(urls) > 1 {
			limit := min(len(urls), 64)
			artifacts := make([]dto.TaskArtifactDto, 0, limit)
			for i := range limit {
				key := "image"
				if i > 0 {
					key = fmt.Sprintf("image-%d", i+1)
				}
				contentURL, buildErr := service.BuildTaskArtifactContentURL(originTask.TaskID, key)
				if buildErr != nil {
					artifacts = nil
					break
				}
				mimeType := "image/png"
				lowerURL := strings.ToLower(urls[i])
				pathPart, _, _ := strings.Cut(lowerURL, "?")
				pathPart, _, _ = strings.Cut(pathPart, "#")
				switch {
				case strings.HasSuffix(pathPart, ".jpg"), strings.HasSuffix(pathPart, ".jpeg"):
					mimeType = "image/jpeg"
				case strings.HasSuffix(pathPart, ".webp"):
					mimeType = "image/webp"
				case strings.HasSuffix(pathPart, ".gif"):
					mimeType = "image/gif"
				case strings.HasSuffix(pathPart, ".avif"):
					mimeType = "image/avif"
				}
				artifacts = append(artifacts, dto.TaskArtifactDto{
					Key:        key,
					Type:       "image",
					MimeType:   mimeType,
					ContentURL: contentURL,
				})
			}
			if len(artifacts) > 0 {
				taskDto.Artifacts = artifacts
			}
		}
	}
	respBody, err = common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: taskDto,
	})
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "marshal_response_failed", http.StatusInternalServerError)
	}
	return
}

func relayTaskHasPluginExecution(task *model.Task) bool {
	return task != nil &&
		task.PrivateData.Execution != nil &&
		task.PrivateData.Execution.TaskPlugin != nil &&
		strings.TrimSpace(task.PrivateData.Execution.TaskPlugin.Key) != ""
}

// tryRealtimeFetch 尝试从上游实时拉取 Gemini/Vertex 任务状态。
// 仅当渠道类型为 Gemini 或 Vertex 时触发；其他渠道或出错时返回 nil。
// 当非 OpenAI Video API 时，还会构建自定义格式的响应体。
func tryRealtimeFetch(task *model.Task, isOpenAIVideoAPI bool) []byte {
	channelModel, err := model.GetChannelById(task.ChannelId, true)
	if err != nil {
		return nil
	}
	if channelModel.Type != constant.ChannelTypeVertexAi &&
		channelModel.Type != constant.ChannelTypeGemini &&
		channelModel.Type != constant.ChannelTypeGoEasyAPI &&
		channelModel.Type != constant.ChannelTypeFalAI {
		return nil
	}

	baseURL := constant.GetChannelBaseURL(channelModel.Type)
	if channelModel.GetBaseURL() != "" {
		baseURL = channelModel.GetBaseURL()
	}
	proxy := channelModel.GetSetting().Proxy
	adaptor := GetTaskAdaptor(constant.TaskPlatform(strconv.Itoa(channelModel.Type)))
	if adaptor == nil {
		return nil
	}
	adaptor.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType:     channelModel.Type,
		ChannelId:       channelModel.Id,
		ChannelBaseUrl:  baseURL,
		ApiKey:          channelModel.Key,
		ChannelSetting:  channelModel.GetSetting(),
		HeadersOverride: channelModel.GetHeaderOverride(),
	}})

	apiKey := channelModel.Key
	if k := strings.TrimSpace(task.PrivateData.Key); k != "" {
		apiKey = k
	}
	resp, err := adaptor.FetchTask(baseURL, apiKey, task, proxy)
	if err != nil || resp == nil {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}

	ti, err := adaptor.ParseTaskResult(task, resp, body)
	if err != nil || ti == nil {
		return nil
	}

	// fork: Realtime reads must not compete with the polling service's terminal
	// CAS, which owns completion metadata, settlement, and refunds.
	// Only update this response snapshot; persistence belongs to task polling.
	// 将上游最新状态更新到 task
	if ti.Status != "" {
		task.Status = model.TaskStatus(ti.Status)
	}
	if ti.Progress != "" {
		task.Progress = ti.Progress
	}
	if strings.HasPrefix(ti.Url, "data:") {
		// data: URI — kept in Data, not ResultURL
	} else if ti.Url != "" {
		task.PrivateData.ResultURL = ti.Url
	} else if task.Status == model.TaskStatusSuccess {
		// No URL from adaptor — construct proxy URL using public task ID
		task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
	}

	if ti.Reason != "" {
		task.FailReason = ti.Reason
	}

	// OpenAI Video API 由调用者的 ConvertToOpenAIVideo 分支处理
	if isOpenAIVideoAPI {
		return nil
	}

	// 非 OpenAI Video API: 构建自定义格式响应
	format := detectVideoFormat(body)
	out := map[string]any{
		"error":    nil,
		"format":   format,
		"metadata": nil,
		"status":   mapTaskStatusToSimple(task.Status),
		"task_id":  task.TaskID,
		"url":      task.GetResultURL(),
	}
	respBody, _ := common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: out,
	})
	return respBody
}

// detectVideoFormat 从 Gemini/Vertex 原始响应中探测视频格式
func detectVideoFormat(rawBody []byte) string {
	var raw map[string]any
	if err := common.Unmarshal(rawBody, &raw); err != nil {
		return "mp4"
	}
	respObj, ok := raw["response"].(map[string]any)
	if !ok {
		return "mp4"
	}
	vids, ok := respObj["videos"].([]any)
	if !ok || len(vids) == 0 {
		return "mp4"
	}
	v0, ok := vids[0].(map[string]any)
	if !ok {
		return "mp4"
	}
	mt, ok := v0["mimeType"].(string)
	if !ok || mt == "" || strings.Contains(mt, "mp4") {
		return "mp4"
	}
	return mt
}

// mapTaskStatusToSimple 将内部 TaskStatus 映射为简化状态字符串
func mapTaskStatusToSimple(status model.TaskStatus) string {
	switch status {
	case model.TaskStatusSuccess:
		return "succeeded"
	case model.TaskStatusFailure:
		return "failed"
	case model.TaskStatusQueued, model.TaskStatusSubmitted:
		return "queued"
	default:
		return "processing"
	}
}

func TaskModel2Dto(task *model.Task) *dto.TaskDto {
	action := constant.NormalizeTaskAction(task.Action)
	if task.Action == constant.TaskActionGenerate &&
		(task.IsImageTask() ||
			sora.IsAsyncImageModel(task.Properties.OriginModelName) ||
			sora.IsAsyncImageModel(task.Properties.UpstreamModelName)) {
		action = constant.TaskActionTextToImage
	}
	return &dto.TaskDto{
		ID:         task.ID,
		CreatedAt:  task.CreatedAt,
		UpdatedAt:  task.UpdatedAt,
		TaskID:     task.TaskID,
		Platform:   string(task.Platform),
		UserId:     task.UserId,
		Group:      task.Group,
		ChannelId:  task.ChannelId,
		Quota:      task.Quota,
		Action:     action,
		Status:     string(task.Status),
		Stage:      taskStage(task),
		FailReason: task.FailReason,
		ResultURL:  task.GetResultURL(),
		SubmitTime: task.SubmitTime,
		StartTime:  task.StartTime,
		FinishTime: task.FinishTime,
		Progress:   task.Progress,
		Properties: task.Properties,
		Username:   task.Username,
		Data:       task.Data,

		ResultUnverified: task.PrivateData.ImageResultUnverified,
	}
}

// taskStage exposes the workbench's two non-terminal phases for the new
// recreation task model. It is derived from durable task state, so older rows
// and non-recreation tasks stay without a stage.
func taskStage(task *model.Task) string {
	if task == nil || task.Action != "influencer_motion" {
		return ""
	}
	var input struct {
		Mode     string `json:"mode"`
		VideoURL string `json:"video_url"`
	}
	if common.UnmarshalJsonStr(task.Properties.Input, &input) != nil || input.Mode != "recreate" || strings.TrimSpace(input.VideoURL) == "" {
		return ""
	}
	switch task.Status {
	case model.TaskStatusWaiting, model.TaskStatusClaimed, model.TaskStatusNotStart:
		return "analyzing"
	case model.TaskStatusDispatching, model.TaskStatusSubmitted, model.TaskStatusQueued, model.TaskStatusInProgress:
		return "generating"
	default:
		return ""
	}
}

// IsDeterministicTaskSubmitRejectionStatus reports whether an upstream HTTP
// status proves the provider rejected the submission before creating a job.
//
// fork: deterministic HTTP 4xx rejections allow immediate refund or backup
// failover without waiting for reconciliation, while 408 Request Timeout,
// 409 Conflict, and 5xx stay uncertain (false) so they never replay or refund early.
func IsDeterministicTaskSubmitRejectionStatus(statusCode int) bool {
	switch statusCode {
	case http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusPaymentRequired,
		http.StatusForbidden,
		http.StatusNotFound,
		http.StatusMethodNotAllowed,
		http.StatusRequestEntityTooLarge,
		http.StatusUnsupportedMediaType,
		http.StatusUnprocessableEntity,
		http.StatusTooManyRequests:
		return true
	default:
		return false
	}
}

// structuredTaskUpstreamError exposes only a bounded public projection to the
// native presenter. Free-form response text stays outside TaskError and logs.
func structuredTaskUpstreamError(status int, header http.Header, body []byte) *dto.TaskUpstreamError {
	upstream := &dto.TaskUpstreamError{Status: status}
	if values := header.Values("Retry-After"); len(values) == 1 {
		value := strings.Trim(values[0], " \t")
		if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
			upstream.RetryAfter = strconv.FormatUint(seconds, 10)
		} else if date, err := http.ParseTime(value); err == nil {
			upstream.RetryAfter = date.UTC().Format(http.TimeFormat)
		}
	}
	if (status != http.StatusBadRequest && status != http.StatusUnprocessableEntity) || len(body) == 0 {
		return upstream
	}

	var fields map[string]json.RawMessage
	if common.Unmarshal(body, &fields) != nil {
		return upstream
	}
	raw, present := fields["code"]
	if !present {
		var nested map[string]json.RawMessage
		if common.Unmarshal(fields["error"], &nested) != nil {
			return upstream
		}
		raw = nested["code"]
	}
	if code, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 32); err == nil {
		upstream.Code = int32(code)
	} else {
		var name string
		if common.Unmarshal(raw, &name) == nil {
			switch name {
			case "invalid_request_error", "invalid_parameter", "invalid_value", "content_policy_violation":
				upstream.Code = name
			}
		}
	}
	return upstream
}

// extractUpstreamTaskErrorCode inspects deterministic JSON rejections for a top-level
// or nested error.code marker without failing on free-text error bodies or numeric outer codes.
func extractUpstreamTaskErrorCode(body []byte) string {
	var parsed map[string]any
	if err := common.Unmarshal(body, &parsed); err != nil || parsed == nil {
		return ""
	}
	if code, ok := parsed["code"].(string); ok {
		if trimmed := strings.TrimSpace(code); trimmed != "" {
			return trimmed
		}
	}
	if nested, ok := parsed["error"].(map[string]any); ok {
		if code, ok := nested["code"].(string); ok {
			return strings.TrimSpace(code)
		}
	}
	return ""
}

// isDeterministicUpstreamPreDispatchRejection reports whether an upstream HTTP
// 503 JSON payload proves the request was rejected before any downstream task
// was created: either an upstream new-api distributor model_not_found error
// with a distributor stage marker and no retry marker, or a structured
// pre-dispatch DNS resolution or temporary connection failure with no error
// envelope or task payload that explicitly states generation was not initiated.
// Any non-null error envelope that does not match distributor model_not_found,
// any non-null data or task ID, retry-stage markers (case-insensitive), and
// ambiguous wording stay uncertain to preserve the send fence.
func isDeterministicUpstreamPreDispatchRejection(statusCode int, body []byte) bool {
	if statusCode != http.StatusServiceUnavailable {
		return false
	}
	var parsed map[string]any
	if err := common.Unmarshal(body, &parsed); err != nil || parsed == nil {
		return false
	}
	if rawErr, hasErr := parsed["error"]; hasErr && rawErr != nil {
		nested, ok := rawErr.(map[string]any)
		if !ok || nested == nil {
			return false
		}
		errType, _ := nested["type"].(string)
		errCode, _ := nested["code"].(string)
		errMsg, _ := nested["message"].(string)
		if strings.TrimSpace(errType) != "new_api_error" || strings.TrimSpace(errCode) != "model_not_found" {
			return false
		}
		lowerMsg := strings.ToLower(errMsg)
		if strings.Contains(lowerMsg, "(retry)") || strings.Contains(lowerMsg, "（retry）") {
			return false
		}
		return strings.Contains(errMsg, "(distributor)") || strings.Contains(errMsg, "（distributor）")
	}
	if data, exists := parsed["data"]; exists && data != nil {
		return false
	}
	for _, idKey := range []string{"id", "task_id", "taskId"} {
		if val, exists := parsed[idKey]; exists && val != nil {
			return false
		}
	}
	errCode, _ := parsed["code"].(string)
	errMsg, _ := parsed["message"].(string)
	switch strings.ToLower(strings.TrimSpace(errCode)) {
	case "service_unavailable", "generation_failed":
	default:
		return false
	}
	lowerMsg := strings.ToLower(errMsg)
	if strings.Contains(lowerMsg, "(retry)") || strings.Contains(lowerMsg, "（retry）") {
		return false
	}
	for _, uncertain := range []string{"无法确认", "不确定", "可能", "是否"} {
		if strings.Contains(errMsg, uncertain) {
			return false
		}
	}
	return (strings.Contains(errMsg, "域名解析") || strings.Contains(errMsg, "连接暂时失败")) && strings.Contains(errMsg, "未发起生成")
}
