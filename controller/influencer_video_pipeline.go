package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const (
	ctxInfluencerVideoPlan = "influencer_video_execution_plan"

	postUpscalePlatformKey       = constant.TaskPlatform("volc-mediakit")
	postUpscaleFailureDegrade    = "degrade_720p"
	postUpscaleFailureRefund     = "fail_refund"
	postUpscaleMaxAttempts       = 3
	postUpscaleWorkers           = 2
	postUpscaleQueueSize         = 32
	postUpscaleHandoffTimeout    = 3 * time.Minute
	postUpscaleStaleSubmitSecs   = 240
	postUpscaleStaleFinalizeSecs = 240
	postUpscaleErrorBodyLimit    = 4096
)

var (
	errPostUpscaleMaxAttemptsExhausted = errors.New("post-upscale max attempts exhausted")
	errPostUpscaleResumeDegrade        = errors.New("post-upscale resume stale degrade")

	postUpscaleClientTokenPattern = regexp.MustCompile(`^[\x21-\x7e]{1,64}$`)

	postUpscaleOnce     sync.Once
	postUpscaleCh       chan *model.Task
	postUpscaleWG       sync.WaitGroup
	postUpscaleInflight sync.Map

	// Test seams for deterministic Stage-2 orchestration verification.
	postUpscaleStage2Submitter func(ctx context.Context, task *model.Task, frozenURL string, probe dto.VideoUpscaleProbeResult) (*postUpscaleStage2Receipt, error)
	postUpscaleStage1Fetcher   func(ctx context.Context, task *model.Task) ([]byte, string, error)
	postUpscaleFrozenReader    func(ctx context.Context, userID int, frozenURL string) ([]byte, error)
	postUpscaleValidateURLHook func(rawURL string) bool
	postUpscaleNow             = time.Now
)

type postUpscaleStage2Receipt struct {
	ChannelID      int
	ChannelKey     string
	UpstreamTaskID string
	TaskPlugin     *model.TaskPluginSnapshot
	PluginState    []byte
	TaskData       []byte
}

type postUpscaleSubmitError struct {
	err       error
	transient bool
}

func (e *postUpscaleSubmitError) Error() string { return e.err.Error() }
func (e *postUpscaleSubmitError) Unwrap() error { return e.err }

type influencerVideoExecutionPlan struct {
	Available          bool
	Synthesized1080p   bool
	TargetResolution   string
	QualityTier        string
	Stage1Resolution   string
	RouteModel         string
	RouteGroup         string
	BillingGroup       string
	Stage2Model        string
	Stage2Group        string
	Stage2Scene        string
	Stage2EnhanceStyle string
	Stage2BitrateLevel string
	FallbackModel      string
	FallbackGroup      string
	FallbackResolution string
	FallbackFromModel  string
	FallbackFromGroup  string
}

func postUpscaleStage2Scene() string {
	val := strings.ToLower(strings.TrimSpace(os.Getenv("INFLUENCER_1080P_POST_UPSCALE_SCENE")))
	switch val {
	case "common", "ugc", "short_series", "aigc", "old_film":
		return val
	default:
		return "aigc"
	}
}

func postUpscaleStage2EnhanceStyle() string {
	val := strings.ToLower(strings.TrimSpace(os.Getenv("INFLUENCER_1080P_POST_UPSCALE_STYLE")))
	switch val {
	case "hd", "natural":
		return val
	default:
		return "natural"
	}
}

func postUpscaleStage2BitrateLevel() string {
	val := strings.ToLower(strings.TrimSpace(os.Getenv("INFLUENCER_1080P_POST_UPSCALE_BITRATE_LEVEL")))
	switch val {
	case "":
		return "high"
	case "default", "none":
		return ""
	case "low", "medium", "high":
		return val
	default:
		return "high"
	}
}

func postUpscaleFailurePolicy() string {
	val := strings.ToLower(strings.TrimSpace(os.Getenv("INFLUENCER_1080P_POST_UPSCALE_FAILURE_POLICY")))
	if val == postUpscaleFailureRefund {
		return postUpscaleFailureRefund
	}
	return postUpscaleFailureDegrade
}

func resolveInfluencerVideo1080pBillingGroup() (string, bool) {
	const private1080p = "inf-seedance-2-5-1080p"
	if service.CanRouteInfluencerPrivateGroup(private1080p) {
		return private1080p, true
	}
	fallback := influencerMotionGroups["1080p"]
	if fallback != "" && ratio_setting.ContainsGroupRatio(fallback) {
		return fallback, true
	}
	return "", false
}

func resolveInfluencerVideoRouteGroupForModel(c *gin.Context, modelName, resolution, mode string, requireReferenceVideo bool) string {
	base := service.InfluencerPrivateGroupPrefix + modelName + "-" + resolution
	candidates := []string{base}
	if strings.EqualFold(strings.TrimSpace(mode), influencerMotionModeRecreate) {
		candidates = []string{base + "-recreate", base}
	}
	for _, candidate := range candidates {
		if !service.CanRouteInfluencerPrivateGroup(candidate) {
			continue
		}
		if c != nil && c.Request != nil {
			if influencerCLIVideoRouteAvailable(c, modelName, candidate, resolution, requireReferenceVideo) {
				return candidate
			}
			continue
		}
		if influencerVideoGroupHasChannel(nil, modelName, candidate) {
			return candidate
		}
	}
	return modelName + "-" + resolution + "-plus"
}

func isComparableVideoFallbackQuote(quote *model.BillingQuote) bool {
	if quote == nil {
		return false
	}
	if quote.Kind != model.BillingQuoteKindLinear && quote.Kind != model.BillingQuoteKindTiered {
		return false
	}
	return strings.TrimSpace(quote.Unit) != "" && strings.TrimSpace(quote.QuantityField) != ""
}

func resolveInfluencerQuoteUnitUSD(quote *model.BillingQuote, group, resolution string) (float64, bool) {
	if !isComparableVideoFallbackQuote(quote) {
		return 0, false
	}
	gq, ok := quote.Groups[group]
	if !ok {
		return 0, false
	}
	if quote.Kind == model.BillingQuoteKindLinear {
		if gq.UnitUSD != nil && *gq.UnitUSD > 0 {
			return *gq.UnitUSD, true
		}
		return 0, false
	}
	target := strings.ToLower(strings.TrimSpace(resolution))
	var matched []model.BillingQuoteGroupTier
	for _, tier := range gq.Tiers {
		resRaw, hasRes := tier.When["resolution"]
		if hasRes {
			resVal, ok := resRaw.(string)
			if ok && strings.ToLower(strings.TrimSpace(resVal)) == target {
				matched = append(matched, tier)
			}
			continue
		}
		if strings.ToLower(strings.TrimSpace(tier.Tier)) == target {
			matched = append(matched, tier)
		}
	}
	if len(matched) == 1 {
		// Fail closed if the matched tier carries extra dimensions (e.g. audio/video flags)
		// that this resolution-only check cannot prove match the actual request.
		for k := range matched[0].When {
			if k != "resolution" {
				return 0, false
			}
		}
		if matched[0].UnitUSD > 0 {
			return matched[0].UnitUSD, true
		}
		return 0, false
	}
	if len(matched) > 1 {
		return 0, false
	}
	if len(gq.Tiers) == 1 && len(gq.Tiers[0].When) == 0 && gq.Tiers[0].UnitUSD > 0 {
		return gq.Tiers[0].UnitUSD, true
	}
	return 0, false
}

func influencerVideoFallbackPriceSafe(c *gin.Context, primaryModel, primaryGroup, fallbackModel, fallbackGroup, primaryResolution, fallbackResolution string) bool {
	ratios := influencerQuoteGroupRatios(c)
	pQuote := model.ResolveModelBillingQuoteForGroup(primaryModel, primaryGroup, ratios)
	fQuote := model.ResolveModelBillingQuoteForGroup(fallbackModel, fallbackGroup, ratios)
	if !isComparableVideoFallbackQuote(pQuote) || !isComparableVideoFallbackQuote(fQuote) {
		return false
	}
	if pQuote.Unit != fQuote.Unit || pQuote.QuantityField != fQuote.QuantityField {
		return false
	}
	primaryUSD, pOK := resolveInfluencerQuoteUnitUSD(pQuote, primaryGroup, primaryResolution)
	fallbackUSD, fOK := resolveInfluencerQuoteUnitUSD(fQuote, fallbackGroup, fallbackResolution)
	if !pOK || !fOK || primaryUSD <= 0 || fallbackUSD <= 0 || fallbackUSD > primaryUSD+1e-6 {
		return false
	}
	// Multi-branch task expressions (e.g. with_input settled credits * multiplier)
	// collapse to the linear none-input rate in ResolveModelBillingQuoteForGroup, so
	// cross-resolution same-model fallbacks must also guard against a higher group ratio.
	if primaryModel == fallbackModel && !strings.EqualFold(strings.TrimSpace(primaryResolution), strings.TrimSpace(fallbackResolution)) {
		if ratios[fallbackGroup] > ratios[primaryGroup]+1e-9 {
			return false
		}
	}
	return true
}

// resolveInfluencerVideoExecutionPlanForTier chooses native single-stage routing when
// available (honoring optional App/Web 720p quality_tier), attaches a price-guarded
// single-hop fallback for App/Web 720p requests (Seedance 2.5 720p for pro; Seedance
// 2.6 Flash 480p for non-recreate fast), and synthesizes 1080p motion/replace via
// Stage-1 720p generation plus Stage-2 volc-video-upscale-standard when no direct
// 1080p reference-video route exists.
func resolveInfluencerVideoExecutionPlanForTier(c *gin.Context, resolution, mode, qualityTier string, surface service.InfluencerSurface) influencerVideoExecutionPlan {
	requireRefVideo := mode != influencerMotionModeRecreate
	directModel := service.ResolveInfluencerVideoModelForTier(resolution, qualityTier, surface)
	directGroup := resolveInfluencerVideoRouteGroupForTier(c, resolution, mode, qualityTier, surface, requireRefVideo)
	directAvail := influencerCLIVideoRouteAvailable(c, directModel, directGroup, resolution, requireRefVideo)
	allowCrossResFlashFallback := directModel == service.InfluencerVideoModelSeedance26Flash && mode != influencerMotionModeRecreate
	if (surface == service.InfluencerSurfaceApp || surface == service.InfluencerSurfaceWeb) &&
		strings.EqualFold(strings.TrimSpace(resolution), "720p") &&
		(directModel == service.InfluencerVideoModelSeedance26 || allowCrossResFlashFallback) {
		fallbackModel := service.InfluencerVideoModelSeedance25
		fallbackResolution := "720p"
		if directModel == service.InfluencerVideoModelSeedance26Flash {
			fallbackModel = service.InfluencerVideoModelSeedance26Flash
			fallbackResolution = "480p"
		}
		fallbackGroup := resolveInfluencerVideoRouteGroupForModel(c, fallbackModel, fallbackResolution, mode, requireRefVideo)
		fallbackAvail := influencerCLIVideoRouteAvailable(c, fallbackModel, fallbackGroup, fallbackResolution, requireRefVideo)
		priceBaseGroup := directGroup
		ratios := influencerQuoteGroupRatios(c)
		if !service.IsInfluencerInternalGroup(priceBaseGroup) || ratios[priceBaseGroup] <= 0 {
			for _, candidate := range service.ResolveInfluencerVideoPrivateGroupsForTier("720p", mode, qualityTier, surface) {
				if ratios[candidate] > 0 {
					priceBaseGroup = candidate
					break
				}
			}
			if !service.IsInfluencerInternalGroup(priceBaseGroup) {
				if candidate := service.InfluencerPrivateGroupPrefix + directModel + "-720p"; ratios[candidate] > 0 {
					priceBaseGroup = candidate
				}
			}
		}
		fallbackPriceOK := fallbackAvail && influencerVideoFallbackPriceSafe(c, directModel, priceBaseGroup, fallbackModel, fallbackGroup, "720p", fallbackResolution)
		if directAvail {
			plan := influencerVideoExecutionPlan{
				Available:        true,
				TargetResolution: resolution,
				QualityTier:      qualityTier,
				Stage1Resolution: resolution,
				RouteModel:       directModel,
				RouteGroup:       directGroup,
				BillingGroup:     directGroup,
			}
			if fallbackPriceOK {
				plan.FallbackModel = fallbackModel
				plan.FallbackGroup = fallbackGroup
				if !strings.EqualFold(fallbackResolution, resolution) {
					plan.FallbackResolution = fallbackResolution
				}
			}
			return plan
		}
		if fallbackPriceOK {
			return influencerVideoExecutionPlan{
				Available:         true,
				TargetResolution:  resolution,
				QualityTier:       qualityTier,
				Stage1Resolution:  fallbackResolution,
				RouteModel:        fallbackModel,
				RouteGroup:        fallbackGroup,
				BillingGroup:      fallbackGroup,
				FallbackFromModel: directModel,
				FallbackFromGroup: priceBaseGroup,
			}
		}
	}
	if directAvail || mode == influencerMotionModeRecreate || resolution != "1080p" {
		return influencerVideoExecutionPlan{
			Available:        directAvail,
			TargetResolution: resolution,
			QualityTier:      qualityTier,
			Stage1Resolution: resolution,
			RouteModel:       directModel,
			RouteGroup:       directGroup,
			BillingGroup:     directGroup,
		}
	}

	// Keep synthesized 1080p Stage 1 in the 1080p model family (seedance-2-5) so
	// billing_expr, 1080p pricing, and degraded 720p refunds remain consistent
	// even when App native 720p routes to seedance-2-6 or seedance-2-6-flash.
	stage1Model := directModel
	stage1Group := resolveInfluencerVideoRouteGroupForModel(c, stage1Model, "720p", mode, true)
	stage1Avail := influencerCLIVideoRouteAvailable(c, stage1Model, stage1Group, "720p", true)
	stage2Group, stage2Avail := resolveInfluencerCLIImageModelGroupForSurface(c, service.ModelVolcVideoUpscaleStandard, surface)
	billingGroup, billingOK := resolveInfluencerVideo1080pBillingGroup()
	if !stage1Avail || !stage2Avail || !billingOK {
		return influencerVideoExecutionPlan{
			Available:        false,
			TargetResolution: resolution,
			QualityTier:      qualityTier,
			Stage1Resolution: resolution,
			RouteModel:       directModel,
			RouteGroup:       directGroup,
			BillingGroup:     directGroup,
		}
	}
	return influencerVideoExecutionPlan{
		Available:          true,
		Synthesized1080p:   true,
		TargetResolution:   "1080p",
		QualityTier:        qualityTier,
		Stage1Resolution:   "720p",
		RouteModel:         stage1Model,
		RouteGroup:         stage1Group,
		BillingGroup:       billingGroup,
		Stage2Model:        service.ModelVolcVideoUpscaleStandard,
		Stage2Group:        stage2Group,
		Stage2Scene:        postUpscaleStage2Scene(),
		Stage2EnhanceStyle: postUpscaleStage2EnhanceStyle(),
		Stage2BitrateLevel: postUpscaleStage2BitrateLevel(),
	}
}

func resolveInfluencerVideoExecutionPlan(c *gin.Context, resolution, mode string, surface service.InfluencerSurface) influencerVideoExecutionPlan {
	return resolveInfluencerVideoExecutionPlanForTier(c, resolution, mode, "", surface)
}

func attachInfluencerVideoPlan(c *gin.Context, task *model.Task) {
	if c == nil || task == nil || task.Action != ActionInfluencerMotion || task.PrivateData.GenerationQueue == nil {
		return
	}
	raw, exists := c.Get(ctxInfluencerVideoPlan)
	if !exists {
		return
	}
	plan, ok := raw.(influencerVideoExecutionPlan)
	if !ok {
		return
	}
	if !plan.Synthesized1080p {
		if plan.FallbackModel != "" && plan.FallbackGroup != "" {
			task.PrivateData.GenerationQueue.FallbackRoute = &model.GenerationFallbackRoute{
				Model:      plan.FallbackModel,
				Group:      plan.FallbackGroup,
				Resolution: plan.FallbackResolution,
			}
		}
		if plan.FallbackFromModel != "" {
			task.PrivateData.FallbackFromModel = plan.FallbackFromModel
			task.PrivateData.FallbackFromGroup = plan.FallbackFromGroup
		}
		return
	}
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	if userGroup == "" {
		userGroup = c.GetString("group")
	}
	stage1Ratio := service.GetUserGroupRatio(userGroup, plan.RouteGroup)
	task.PrivateData.GenerationQueue.BillingGroup = plan.BillingGroup
	task.PrivateData.PostUpscale = &model.TaskPostUpscalePipeline{
		State:               model.PostUpscaleStatePending,
		TargetResolution:    plan.TargetResolution,
		Stage1Resolution:    plan.Stage1Resolution,
		BillingGroup:        plan.BillingGroup,
		Stage1Group:         plan.RouteGroup,
		Stage1GroupRatio:    stage1Ratio,
		Stage1GroupRatioSet: true,
		Stage2Model:         plan.Stage2Model,
		Stage2Group:         plan.Stage2Group,
		Stage2Scene:         plan.Stage2Scene,
		Stage2EnhanceStyle:  plan.Stage2EnhanceStyle,
		Stage2BitrateLevel:  plan.Stage2BitrateLevel,
	}
}

func startPostUpscaleWorkers() {
	postUpscaleCh = make(chan *model.Task, postUpscaleQueueSize)
	for range postUpscaleWorkers {
		go postUpscaleWorker()
	}
}

func postUpscaleWorker() {
	for task := range postUpscaleCh {
		func(t *model.Task) {
			defer postUpscaleWG.Done()
			defer postUpscaleInflight.Delete(t.TaskID)
			ctx, cancel := context.WithTimeout(context.Background(), postUpscaleHandoffTimeout)
			defer cancel()
			if err := runPostUpscaleStage2Handoff(ctx, t); err != nil {
				logger.LogWarn(ctx, fmt.Sprintf("task %s post-upscale Stage 2 handoff error: %v", t.TaskID, err))
			}
		}(task)
	}
}

func waitForPostUpscaleIdle() {
	postUpscaleWG.Wait()
}

// SchedulePostUpscaleStage2 enqueues Stage-2 handoff off the polling loop so
// slow downloads or upstream submissions never stall async_task_poll.
func SchedulePostUpscaleStage2(_ context.Context, task *model.Task) {
	if task == nil || task.TaskID == "" || task.PrivateData.PostUpscale == nil {
		return
	}
	postUpscaleOnce.Do(startPostUpscaleWorkers)
	if _, loaded := postUpscaleInflight.LoadOrStore(task.TaskID, struct{}{}); loaded {
		return
	}
	snapshot := *task
	snapshot.PrivateData.PostUpscale = task.PrivateData.ClonePostUpscale()
	postUpscaleWG.Add(1)
	select {
	case postUpscaleCh <- &snapshot:
	default:
		postUpscaleInflight.Delete(task.TaskID)
		postUpscaleWG.Done()
	}
}

func postUpscaleClientToken(taskID string) string {
	trimmed := strings.TrimPrefix(strings.TrimSpace(taskID), "task_")
	candidate := "omx-s2-" + trimmed
	if postUpscaleClientTokenPattern.MatchString(candidate) {
		return candidate
	}
	sum := sha256.Sum256([]byte(taskID))
	return fmt.Sprintf("omx-s2-%x", sum[:16])
}

func isIsolatedPublicURLWithoutRequest(rawURL string) bool {
	publicHost, ok := canonicalFileDeliveryHostname(rawURL)
	if !ok {
		return false
	}
	applicationURLs := append([]string{system_setting.ServerAddress}, common.SessionCookieTrustedURLs...)
	for _, rawAppURL := range applicationURLs {
		if strings.TrimSpace(rawAppURL) == "" {
			continue
		}
		appHost, appOK := canonicalFileDeliveryHostname(rawAppURL)
		if !appOK || appHost == publicHost {
			return false
		}
	}
	return true
}

func defaultPostUpscaleValidateURL(rawURL string) bool {
	if postUpscaleValidateURLHook != nil {
		return postUpscaleValidateURLHook(rawURL)
	}
	return isInfluencerMediaURL(rawURL) && isIsolatedPublicURLWithoutRequest(rawURL) && service.ValidateSSRFProtectedFetchURL(rawURL) == nil
}

func restoreStage1TaskIdentity(dst *model.Task, pu *model.TaskPostUpscalePipeline) {
	if dst == nil || pu == nil {
		return
	}
	if pu.Stage1Platform != "" {
		dst.Platform = pu.Stage1Platform
	}
	if pu.Stage1ChannelID > 0 {
		dst.ChannelId = pu.Stage1ChannelID
	}
	if pu.Stage1UpstreamTaskID != "" {
		dst.PrivateData.UpstreamTaskID = pu.Stage1UpstreamTaskID
	}
	dst.PrivateData.Key = pu.Stage1Key
	if pu.Stage1ResultURL != "" {
		dst.PrivateData.ResultURL = pu.Stage1ResultURL
	}
	if len(pu.Stage1Data) > 0 {
		dst.Data = append([]byte(nil), pu.Stage1Data...)
	}
	if len(pu.Stage1PluginState) > 0 {
		dst.PrivateData.PluginState = append(json.RawMessage(nil), pu.Stage1PluginState...)
	} else {
		dst.PrivateData.PluginState = nil
	}
	if pu.Stage1TaskPlugin != nil {
		exec := &model.TaskExecutionSnapshot{}
		if dst.PrivateData.Execution != nil {
			*exec = *dst.PrivateData.Execution
		}
		tp := *pu.Stage1TaskPlugin
		if tp.Author != nil {
			author := *tp.Author
			tp.Author = &author
		}
		exec.TaskPlugin = &tp
		dst.PrivateData.Execution = exec
	} else if dst.PrivateData.Execution != nil {
		exec := *dst.PrivateData.Execution
		exec.TaskPlugin = nil
		dst.PrivateData.Execution = &exec
	}
}

func stage1TaskView(task *model.Task) *model.Task {
	view := *task
	pu := task.PrivateData.PostUpscale
	if pu == nil {
		return &view
	}
	restoreStage1TaskIdentity(&view, pu)
	return &view
}

func fetchStage1VideoBytes(ctx context.Context, task *model.Task) ([]byte, string, error) {
	if postUpscaleStage1Fetcher != nil {
		return postUpscaleStage1Fetcher(ctx, task)
	}
	s1 := stage1TaskView(task)
	if taskHasPluginExecution(s1) {
		descriptor, err := taskVideoContentDescriptor(ctx, s1)
		if err == nil && descriptor != nil {
			buffered, fetchErr := fetchTaskMediaForPersistContext(ctx, nil, s1, descriptor, service.InfluencerVideoMaxBytes, nil)
			if fetchErr == nil && len(buffered.data) > 0 {
				return buffered.data, buffered.mimeType, nil
			}
			if fetchErr != nil {
				return nil, "", fetchErr
			}
		} else if err != nil {
			return nil, "", err
		}
	}
	rawURL := strings.TrimSpace(s1.GetRawUpstreamURL())
	if rawURL == "" {
		return nil, "", errors.New("stage 1 video URL is unavailable")
	}
	data, err := service.FetchVideoUpscaleBytes(ctx, rawURL, service.InfluencerVideoMaxBytes, influencerUpscaleHTTPClient)
	if err != nil {
		return nil, "", err
	}
	return data, "video/mp4", nil
}

func readPostUpscaleFrozenBytes(ctx context.Context, userID int, frozenURL string) ([]byte, error) {
	if postUpscaleFrozenReader != nil {
		return postUpscaleFrozenReader(ctx, userID, frozenURL)
	}
	return service.ReadFrozenInfluencerReferenceVideo(ctx, userID, frozenURL)
}

func claimPostUpscaleStage2Attempt(ctx context.Context, taskID string, userID int) (*model.Task, int, error) {
	var (
		claimed *model.Task
		attempt int
		outErr  error
	)
	now := postUpscaleNow().Unix()
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&model.Task{}).Where("user_id = ? AND task_id = ?", userID, taskID).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
				return err
			}
		}
		var current model.Task
		if err := model.LockForUpdate(tx).Where("user_id = ? AND task_id = ?", userID, taskID).First(&current).Error; err != nil {
			return err
		}
		pu := current.PrivateData.PostUpscale
		if pu == nil || current.Status != model.TaskStatusInProgress {
			return nil
		}
		switch pu.State {
		case model.PostUpscaleStateDegrading720p:
			if pu.Stage2FinalizingAt == 0 || now-pu.Stage2FinalizingAt > postUpscaleStaleFinalizeSecs {
				claimed = &current
				attempt = pu.Stage2Attempts
				outErr = errPostUpscaleResumeDegrade
			}
			return nil
		case model.PostUpscaleStateStage2Queued:
			if now < pu.Stage2NextRetryAt {
				return nil
			}
		case model.PostUpscaleStateStage2Submitting:
			if pu.Stage2SubmitStartedAt > 0 && now-pu.Stage2SubmitStartedAt <= postUpscaleStaleSubmitSecs {
				return nil
			}
		default:
			return nil
		}
		if pu.Stage2Attempts >= postUpscaleMaxAttempts {
			claimed = &current
			attempt = pu.Stage2Attempts
			outErr = errPostUpscaleMaxAttemptsExhausted
			return nil
		}
		pu.State = model.PostUpscaleStateStage2Submitting
		pu.Stage2SubmitStartedAt = now
		pu.Stage2Attempts++
		attempt = pu.Stage2Attempts
		if err := tx.Model(&model.Task{}).
			Where("id = ? AND status = ?", current.ID, model.TaskStatusInProgress).
			Update("private_data", current.PrivateData).Error; err != nil {
			return err
		}
		claimed = &current
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return claimed, attempt, outErr
}

func claimPostUpscaleStage2Finalizing(ctx context.Context, task *model.Task) (int64, bool, error) {
	if task == nil || task.PrivateData.PostUpscale == nil {
		return 0, false, nil
	}
	snapPU := task.PrivateData.PostUpscale
	now := postUpscaleNow().Unix()
	var (
		claimTS int64
		claimed bool
	)
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&model.Task{}).Where("id = ?", task.ID).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
				return err
			}
		}
		var current model.Task
		if err := model.LockForUpdate(tx).First(&current, task.ID).Error; err != nil {
			return err
		}
		pu := current.PrivateData.PostUpscale
		if pu == nil || current.Status != model.TaskStatusInProgress ||
			pu.Stage2Attempts != snapPU.Stage2Attempts ||
			pu.Stage2UpstreamTaskID != snapPU.Stage2UpstreamTaskID {
			return nil
		}
		switch pu.State {
		case model.PostUpscaleStateStage2Polling:
			claimTS = now
		case model.PostUpscaleStateStage2Finalizing:
			if pu.Stage2FinalizingAt > 0 && now-pu.Stage2FinalizingAt <= postUpscaleStaleFinalizeSecs {
				return nil
			}
			claimTS = now
			if pu.Stage2FinalizingAt >= claimTS {
				claimTS = pu.Stage2FinalizingAt + 1
			}
		default:
			return nil
		}
		pu.State = model.PostUpscaleStateStage2Finalizing
		pu.Stage2FinalizingAt = claimTS
		if err := tx.Model(&model.Task{}).
			Where("id = ? AND status = ?", current.ID, model.TaskStatusInProgress).
			Update("private_data", current.PrivateData).Error; err != nil {
			return err
		}
		claimed = true
		return nil
	})
	return claimTS, claimed, err
}

func releasePostUpscaleStage2Finalizing(ctx context.Context, task *model.Task, claimTS int64) error {
	if task == nil || claimTS == 0 {
		return nil
	}
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&model.Task{}).Where("id = ?", task.ID).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
				return err
			}
		}
		var current model.Task
		if err := model.LockForUpdate(tx).First(&current, task.ID).Error; err != nil {
			return err
		}
		pu := current.PrivateData.PostUpscale
		if pu == nil || current.Status != model.TaskStatusInProgress ||
			pu.State != model.PostUpscaleStateStage2Finalizing || pu.Stage2FinalizingAt != claimTS {
			return nil
		}
		pu.State = model.PostUpscaleStateStage2Polling
		pu.Stage2FinalizingAt = 0
		return tx.Model(&model.Task{}).
			Where("id = ? AND status = ?", current.ID, model.TaskStatusInProgress).
			Update("private_data", current.PrivateData).Error
	})
}

func clearPostUpscaleDegradingClaim(ctx context.Context, taskID string, userID int, claimTS int64) {
	if claimTS == 0 || model.DB == nil {
		return
	}
	_ = model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&model.Task{}).Where("user_id = ? AND task_id = ?", userID, taskID).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
				return err
			}
		}
		var current model.Task
		if err := model.LockForUpdate(tx).Where("user_id = ? AND task_id = ?", userID, taskID).First(&current).Error; err != nil {
			return err
		}
		pu := current.PrivateData.PostUpscale
		if pu == nil || current.Status != model.TaskStatusInProgress ||
			pu.State != model.PostUpscaleStateDegrading720p || pu.Stage2FinalizingAt != claimTS {
			return nil
		}
		pu.Stage2FinalizingAt = 0
		return tx.Model(&model.Task{}).
			Where("id = ? AND status = ?", current.ID, model.TaskStatusInProgress).
			Update("private_data", current.PrivateData).Error
	})
}

func claimPostUpscaleFailureTransition(ctx context.Context, taskID string, userID int, guard model.PostUpscaleGuard, policy, maskedReason string) (*model.Task, int64, bool, error) {
	now := postUpscaleNow().Unix()
	var (
		claimed *model.Task
		claimTS int64
		ok      bool
	)
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&model.Task{}).Where("user_id = ? AND task_id = ?", userID, taskID).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
				return err
			}
		}
		var current model.Task
		if err := model.LockForUpdate(tx).Where("user_id = ? AND task_id = ?", userID, taskID).First(&current).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		if current.Status == model.TaskStatusSuccess || current.Status == model.TaskStatusFailure {
			return nil
		}
		pu := current.PrivateData.PostUpscale
		if pu == nil {
			return nil
		}
		switch pu.State {
		case model.PostUpscaleStateSucceeded, model.PostUpscaleStateDegraded720p, model.PostUpscaleStateFailed:
			return nil
		}
		if !guard.Matches(pu) {
			return nil
		}
		if policy == postUpscaleFailureDegrade {
			wasDegrading := pu.State == model.PostUpscaleStateDegrading720p
			claimTS = now
			if wasDegrading && pu.Stage2FinalizingAt >= claimTS {
				claimTS = pu.Stage2FinalizingAt + 1
			}
			pu.State = model.PostUpscaleStateDegrading720p
			pu.Stage2FinalizingAt = claimTS
			if maskedReason != "" && (!wasDegrading || pu.Stage2FailReason == "") {
				pu.Stage2FailReason = maskedReason
			}
			if err := tx.Model(&model.Task{}).
				Where("id = ? AND status = ?", current.ID, current.Status).
				Update("private_data", current.PrivateData).Error; err != nil {
				return err
			}
		} else {
			claimTS = pu.Stage2FinalizingAt
		}
		claimed = &current
		ok = true
		return nil
	})
	return claimed, claimTS, ok, err
}

func persistPostUpscaleStage1Frozen(ctx context.Context, task *model.Task, attempt int, frozenURL, faceLockStatus, muxStatus string) error {
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&model.Task{}).Where("id = ?", task.ID).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
				return err
			}
		}
		var current model.Task
		if err := model.LockForUpdate(tx).First(&current, task.ID).Error; err != nil {
			return err
		}
		pu := current.PrivateData.PostUpscale
		if pu == nil || current.Status != model.TaskStatusInProgress ||
			pu.State != model.PostUpscaleStateStage2Submitting || pu.Stage2Attempts != attempt {
			return errors.New("post-upscale freeze ownership lost")
		}
		pu.Stage1FrozenURL = frozenURL
		if faceLockStatus != "" {
			current.PrivateData.MotionFaceLockStatus = faceLockStatus
		}
		if muxStatus != "" {
			current.PrivateData.MotionAudioMuxStatus = muxStatus
		}
		return tx.Model(&model.Task{}).
			Where("id = ? AND status = ?", current.ID, model.TaskStatusInProgress).
			Update("private_data", current.PrivateData).Error
	})
}

func transitionPostUpscaleToPolling(ctx context.Context, task *model.Task, attempt int, receipt *postUpscaleStage2Receipt) error {
	now := postUpscaleNow().Unix()
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&model.Task{}).Where("id = ?", task.ID).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
				return err
			}
		}
		var current model.Task
		if err := model.LockForUpdate(tx).First(&current, task.ID).Error; err != nil {
			return err
		}
		pu := current.PrivateData.PostUpscale
		if pu == nil || current.Status != model.TaskStatusInProgress ||
			pu.State != model.PostUpscaleStateStage2Submitting || pu.Stage2Attempts != attempt {
			return errors.New("post-upscale polling transition ownership lost")
		}
		current.Platform = postUpscalePlatformKey
		current.ChannelId = receipt.ChannelID
		current.PrivateData.UpstreamTaskID = receipt.UpstreamTaskID
		current.PrivateData.Key = receipt.ChannelKey
		current.PrivateData.PollFailures = 0
		if receipt.TaskPlugin != nil {
			exec := current.PrivateData.Execution
			if exec == nil {
				exec = &model.TaskExecutionSnapshot{}
				current.PrivateData.Execution = exec
			}
			exec.TaskPlugin = receipt.TaskPlugin
		}
		if len(receipt.PluginState) > 0 {
			current.PrivateData.PluginState = append([]byte(nil), receipt.PluginState...)
		} else {
			current.PrivateData.PluginState = nil
		}
		if len(receipt.TaskData) > 0 {
			current.Data = append([]byte(nil), receipt.TaskData...)
		}
		current.Progress = "75%"
		pu.State = model.PostUpscaleStateStage2Polling
		pu.Stage2ChannelID = receipt.ChannelID
		pu.Stage2UpstreamTaskID = receipt.UpstreamTaskID
		pu.Stage2SubmittedAt = now
		pu.Stage2FailReason = ""
		return tx.Model(&model.Task{}).
			Where("id = ? AND status = ?", current.ID, model.TaskStatusInProgress).
			Select("platform", "channel_id", "progress", "private_data", "data").
			Updates(&current).Error
	})
}

func requeuePostUpscaleStage2Retry(ctx context.Context, task *model.Task, attempt int, reason string) error {
	backoffSec := int64(15)
	if attempt >= 2 {
		backoffSec = 45
	}
	nextRetryAt := postUpscaleNow().Unix() + backoffSec
	return model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&model.Task{}).Where("id = ?", task.ID).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
				return err
			}
		}
		var current model.Task
		if err := model.LockForUpdate(tx).First(&current, task.ID).Error; err != nil {
			return err
		}
		pu := current.PrivateData.PostUpscale
		if pu == nil || current.Status != model.TaskStatusInProgress ||
			pu.State != model.PostUpscaleStateStage2Submitting || pu.Stage2Attempts != attempt {
			return nil
		}
		pu.State = model.PostUpscaleStateStage2Queued
		pu.Stage2NextRetryAt = nextRetryAt
		pu.Stage2FailReason = common.MaskSensitiveInfo(reason)
		return tx.Model(&model.Task{}).
			Where("id = ? AND status = ?", current.ID, model.TaskStatusInProgress).
			Update("private_data", current.PrivateData).Error
	})
}

func probeVideoBytesForUpscale(ctx context.Context, videoBytes []byte, modelName string) (dto.VideoUpscaleProbeResult, error) {
	spec, ok := service.VideoUpscaleInputSpecForModel(modelName)
	if !ok {
		return dto.VideoUpscaleProbeResult{}, fmt.Errorf("unsupported video upscale model %q", modelName)
	}
	tempFile, err := os.CreateTemp("", "post-upscale-probe-*")
	if err != nil {
		return dto.VideoUpscaleProbeResult{}, err
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)
	if _, writeErr := tempFile.Write(videoBytes); writeErr != nil {
		_ = tempFile.Close()
		return dto.VideoUpscaleProbeResult{}, writeErr
	}
	if closeErr := tempFile.Close(); closeErr != nil {
		return dto.VideoUpscaleProbeResult{}, closeErr
	}
	probe, err := service.ProbeVideoUpscaleFile(ctx, tempPath)
	if err != nil {
		return dto.VideoUpscaleProbeResult{}, err
	}
	if err := service.ValidateVideoUpscaleInput(spec, probe); err != nil {
		return dto.VideoUpscaleProbeResult{}, err
	}
	return probe, nil
}

func selectPostUpscaleChannel(ctx context.Context, modelName, group string) (*model.Channel, error) {
	if model.DB == nil {
		return nil, errors.New("database unavailable")
	}
	var bindings []model.Ability
	if err := model.DB.WithContext(ctx).
		Where(&model.Ability{Model: modelName, Group: group, Enabled: true}).
		Find(&bindings).Error; err != nil || len(bindings) == 0 {
		return nil, errors.New("no enabled video upscale binding")
	}
	channelIDs := make([]int, 0, len(bindings))
	for _, b := range bindings {
		if !slices.Contains(channelIDs, b.ChannelId) {
			channelIDs = append(channelIDs, b.ChannelId)
		}
	}
	var channels []model.Channel
	if err := model.DB.WithContext(ctx).
		Where("id IN ? AND status = ?", channelIDs, common.ChannelStatusEnabled).
		Order("priority DESC, id ASC").
		Find(&channels).Error; err != nil || len(channels) == 0 {
		return nil, errors.New("no enabled video upscale channel")
	}
	for i := range channels {
		if strings.TrimSpace(channels[i].GetSetting().TaskPluginKey) == string(postUpscalePlatformKey) {
			return &channels[i], nil
		}
	}
	return nil, errors.New("no enabled volc-mediakit video upscale channel")
}

func defaultSubmitPostUpscaleStage2(ctx context.Context, task *model.Task, frozenURL string, probe dto.VideoUpscaleProbeResult) (*postUpscaleStage2Receipt, error) {
	pu := task.PrivateData.PostUpscale
	if pu == nil {
		return nil, errors.New("post-upscale metadata is missing")
	}
	ch, err := selectPostUpscaleChannel(ctx, pu.Stage2Model, pu.Stage2Group)
	if err != nil {
		return nil, &postUpscaleSubmitError{err: err, transient: false}
	}
	gen := pluginruntime.DefaultRegistry.Generation()
	plugin, found := relay.ResolveTaskPluginForPlatform(gen, postUpscalePlatformKey)
	if !found || plugin == nil {
		return nil, &postUpscaleSubmitError{err: errors.New("volc-mediakit plugin unavailable"), transient: false}
	}
	adaptor := relay.GetTaskAdaptor(postUpscalePlatformKey)
	if adaptor == nil {
		return nil, &postUpscaleSubmitError{err: errors.New("volc-mediakit adaptor unavailable"), transient: false}
	}
	baseURL := strings.TrimSpace(ch.GetBaseURL())
	if baseURL == "" {
		baseURL = strings.TrimSpace(constant.GetChannelBaseURL(ch.Type))
	}
	if baseURL == "" {
		baseURL = strings.TrimSpace(plugin.Meta.BaseURL)
	}
	upstreamModel := pu.Stage2Model
	if rawMapping := strings.TrimSpace(ch.GetModelMapping()); rawMapping != "" {
		var mapped map[string]string
		if common.UnmarshalJsonStr(rawMapping, &mapped) == nil {
			if target := strings.TrimSpace(mapped[pu.Stage2Model]); target != "" {
				upstreamModel = target
			}
		}
	}
	reqMap := map[string]any{
		"model":        pu.Stage2Model,
		"video_url":    frozenURL,
		"resolution":   pu.TargetResolution,
		"client_token": postUpscaleClientToken(task.TaskID),
	}
	if pu.Stage2Scene != "" {
		reqMap["scene"] = pu.Stage2Scene
	}
	if pu.Stage2EnhanceStyle != "" {
		reqMap["enhance_style"] = pu.Stage2EnhanceStyle
	}
	if pu.Stage2BitrateLevel != "" {
		reqMap["bitrate_level"] = pu.Stage2BitrateLevel
	}
	reqBytes, err := common.Marshal(reqMap)
	if err != nil {
		return nil, &postUpscaleSubmitError{err: err, transient: false}
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewReader(reqBytes)).WithContext(ctx)
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("task_request", reqMap)
	probe.SourceURL = frozenURL
	common.SetContextKey(c, constant.ContextKeyVideoUpscaleProbe, &probe)

	apiKey := ch.Key
	channelKey := ""
	multiKeyIndex := 0
	if ch.ChannelInfo.IsMultiKey {
		nextKey, nextIdx, apiErr := ch.GetNextEnabledKey()
		if apiErr != nil {
			return nil, &postUpscaleSubmitError{err: apiErr, transient: false}
		}
		apiKey = nextKey
		channelKey = nextKey
		multiKeyIndex = nextIdx
	}
	info := &relaycommon.RelayInfo{
		UserId:          task.UserId,
		UsingGroup:      pu.Stage2Group,
		OriginModelName: pu.Stage2Model,
		TaskRelayInfo: &relaycommon.TaskRelayInfo{
			Action:       "video_upscale",
			PublicTaskID: task.TaskID,
		},
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:          ch.Type,
			ChannelId:            ch.Id,
			ChannelIsMultiKey:    ch.ChannelInfo.IsMultiKey,
			ChannelMultiKeyIndex: multiKeyIndex,
			ChannelBaseUrl:       baseURL,
			ApiKey:               apiKey,
			ChannelSetting:       ch.GetSetting(),
			HeadersOverride:      ch.GetHeaderOverride(),
			ChannelOtherSettings: ch.GetOtherSettings(),
			UpstreamModelName:    upstreamModel,
			IsModelMapped:        upstreamModel != pu.Stage2Model,
		},
	}
	adaptor.Init(info)
	if taskErr := adaptor.ValidateRequestAndSetAction(c, info); taskErr != nil {
		return nil, &postUpscaleSubmitError{err: errors.New(taskErr.Message), transient: false}
	}
	bodyReader, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		return nil, &postUpscaleSubmitError{err: err, transient: false}
	}
	resp, err := adaptor.DoRequest(c, info, bodyReader)
	if err != nil {
		return nil, &postUpscaleSubmitError{err: err, transient: true}
	}
	if resp == nil {
		return nil, &postUpscaleSubmitError{err: errors.New("upscale submit returned empty response"), transient: true}
	}
	defer service.CloseResponseBodyGracefully(resp)
	if resp.StatusCode/100 != 2 {
		rawErr, _ := io.ReadAll(io.LimitReader(resp.Body, postUpscaleErrorBodyLimit))
		transient := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError
		msg := strings.TrimSpace(string(rawErr))
		if msg == "" {
			msg = fmt.Sprintf("upscale submit returned HTTP %d", resp.StatusCode)
		}
		return nil, &postUpscaleSubmitError{err: errors.New(msg), transient: transient}
	}
	parsed, taskErr := adaptor.ParseResponse(c, resp, info)
	if taskErr != nil {
		transient := taskErr.StatusCode == http.StatusTooManyRequests || taskErr.StatusCode >= http.StatusInternalServerError
		return nil, &postUpscaleSubmitError{err: errors.New(taskErr.Message), transient: transient}
	}
	if parsed == nil || strings.TrimSpace(parsed.UpstreamTaskID) == "" {
		return nil, &postUpscaleSubmitError{err: errors.New("upscale submit returned empty task_id"), transient: true}
	}
	meta := plugin.Meta
	genNum := uint64(0)
	if gen != nil {
		genNum = gen.Number
	}
	return &postUpscaleStage2Receipt{
		ChannelID:      ch.Id,
		ChannelKey:     channelKey,
		UpstreamTaskID: parsed.UpstreamTaskID,
		TaskPlugin: &model.TaskPluginSnapshot{
			Key:        meta.Key,
			Name:       meta.Name,
			Version:    meta.Version,
			Author:     &model.TaskPluginAuthorSnapshot{Name: meta.Author.Name, URL: meta.Author.URL},
			APIVersion: meta.APIVersion,
			Generation: genNum,
		},
		PluginState: parsed.PluginState,
		TaskData:    parsed.TaskData,
	}, nil
}

func runPostUpscaleStage2Handoff(ctx context.Context, task *model.Task) error {
	current, attempt, err := claimPostUpscaleStage2Attempt(ctx, task.TaskID, task.UserId)
	if current == nil {
		return err
	}
	pu := current.PrivateData.PostUpscale
	if pu == nil {
		return nil
	}
	if errors.Is(err, errPostUpscaleResumeDegrade) {
		return HandlePostUpscaleStage2Failure(ctx, current, pu.Stage2FailReason, model.PostUpscaleGuard{
			ExpectedStates:             []string{model.PostUpscaleStateDegrading720p},
			AllowStaleFinalizingBefore: postUpscaleNow().Unix() - postUpscaleStaleFinalizeSecs,
		})
	}
	if errors.Is(err, errPostUpscaleMaxAttemptsExhausted) {
		return HandlePostUpscaleStage2Failure(ctx, current, "stage 2 max attempts exhausted", model.PostUpscaleGuard{
			ExpectedStates:  []string{pu.State},
			CheckAttempt:    true,
			ExpectedAttempt: attempt,
		})
	}
	if err != nil {
		return err
	}
	attemptGuard := model.PostUpscaleGuard{
		ExpectedStates:  []string{model.PostUpscaleStateStage2Submitting},
		CheckAttempt:    true,
		ExpectedAttempt: attempt,
	}

	var videoBytes []byte
	frozenURL := strings.TrimSpace(pu.Stage1FrozenURL)
	if frozenURL == "" {
		rawBytes, rawMime, fetchErr := fetchStage1VideoBytes(ctx, current)
		if fetchErr != nil || len(rawBytes) == 0 {
			if fetchErr == nil {
				fetchErr = errors.New("stage 1 returned an empty video")
			}
			if attempt < postUpscaleMaxAttempts {
				_ = requeuePostUpscaleStage2Retry(ctx, current, attempt, fetchErr.Error())
				return fetchErr
			}
			return HandlePostUpscaleStage2Failure(ctx, current, "stage 1 fetch failed: "+fetchErr.Error(), attemptGuard)
		}
		finalBytes := rawBytes
		finalMime := strings.TrimSpace(rawMime)
		if finalMime == "" {
			finalMime = "video/mp4"
		}
		faceLockStatus := ""
		muxStatus := ""
		if current.PrivateData.MotionPreparation != nil &&
			current.PrivateData.MotionPreparation.Path == model.GenerationMotionPathDepth {
			var lockedMime, muxedMime string
			finalBytes, lockedMime, faceLockStatus = applyDepthMotionFaceLockBytes(ctx, current, rawBytes, finalMime)
			if strings.TrimSpace(lockedMime) != "" {
				finalMime = strings.TrimSpace(lockedMime)
			}
			finalBytes, muxedMime, muxStatus = muxDepthMotionVideoBytes(ctx, current, finalBytes, finalMime)
			if strings.TrimSpace(muxedMime) != "" {
				finalMime = strings.TrimSpace(muxedMime)
			}
		}
		if len(finalBytes) > service.InfluencerVideoMaxBytes {
			return HandlePostUpscaleStage2Failure(ctx, current, fmt.Sprintf("stage 1 video exceeds %d bytes", service.InfluencerVideoMaxBytes), attemptGuard)
		}
		ext := "mp4"
		if strings.EqualFold(finalMime, "video/quicktime") {
			ext = "mov"
		}
		newFrozenURL, discardFrozen, freezeErr := service.FreezeInfluencerMediaBytes(ctx, current.UserId, finalBytes, ext, finalMime, defaultPostUpscaleValidateURL)
		if freezeErr != nil {
			if attempt < postUpscaleMaxAttempts {
				_ = requeuePostUpscaleStage2Retry(ctx, current, attempt, freezeErr.Error())
				return freezeErr
			}
			return HandlePostUpscaleStage2Failure(ctx, current, "stage 1 freeze failed: "+freezeErr.Error(), attemptGuard)
		}
		if err := persistPostUpscaleStage1Frozen(ctx, current, attempt, newFrozenURL, faceLockStatus, muxStatus); err != nil {
			if discardFrozen != nil {
				discardFrozen()
			}
			return err
		}
		frozenURL = newFrozenURL
		pu.Stage1FrozenURL = frozenURL
		videoBytes = finalBytes
	} else {
		readBytes, readErr := readPostUpscaleFrozenBytes(ctx, current.UserId, frozenURL)
		if readErr != nil || len(readBytes) == 0 {
			if readErr == nil {
				readErr = errors.New("stage 1 frozen video is empty")
			}
			if attempt < postUpscaleMaxAttempts {
				_ = requeuePostUpscaleStage2Retry(ctx, current, attempt, readErr.Error())
				return readErr
			}
			return HandlePostUpscaleStage2Failure(ctx, current, "stage 1 frozen read failed: "+readErr.Error(), attemptGuard)
		}
		videoBytes = readBytes
	}

	probe, probeErr := probeVideoBytesForUpscale(ctx, videoBytes, pu.Stage2Model)
	if probeErr != nil {
		if errors.Is(probeErr, service.ErrInfluencerVideoBusy) && attempt < postUpscaleMaxAttempts {
			_ = requeuePostUpscaleStage2Retry(ctx, current, attempt, probeErr.Error())
			return probeErr
		}
		return HandlePostUpscaleStage2Failure(ctx, current, "stage 1 media probe failed: "+probeErr.Error(), attemptGuard)
	}

	submitFn := defaultSubmitPostUpscaleStage2
	if postUpscaleStage2Submitter != nil {
		submitFn = postUpscaleStage2Submitter
	}
	receipt, submitErr := submitFn(ctx, current, frozenURL, probe)
	if submitErr != nil {
		var typed *postUpscaleSubmitError
		isTransient := errors.As(submitErr, &typed) && typed.transient
		if isTransient && attempt < postUpscaleMaxAttempts {
			_ = requeuePostUpscaleStage2Retry(ctx, current, attempt, submitErr.Error())
			return submitErr
		}
		return HandlePostUpscaleStage2Failure(ctx, current, submitErr.Error(), attemptGuard)
	}
	return transitionPostUpscaleToPolling(ctx, current, attempt, receipt)
}

// HandlePostUpscaleStage2Failure applies the configured Stage-2 failure policy
// (degrade_720p with partial refund by default, or fail_refund for full refund).
func HandlePostUpscaleStage2Failure(ctx context.Context, task *model.Task, reason string, guard model.PostUpscaleGuard) error {
	if task == nil || task.TaskID == "" {
		return nil
	}
	maskedReason := common.MaskSensitiveInfo(strings.TrimSpace(reason))
	if maskedReason == "" {
		maskedReason = "1080p upscale failed"
	}
	policy := postUpscaleFailurePolicy()
	current, claimTS, claimed, err := claimPostUpscaleFailureTransition(ctx, task.TaskID, task.UserId, guard, policy, maskedReason)
	if err != nil {
		return err
	}
	if !claimed || current == nil || current.PrivateData.PostUpscale == nil {
		return nil
	}
	pu := current.PrivateData.PostUpscale
	fromStatus := current.Status
	now := postUpscaleNow().Unix()

	commitGuard := guard
	if policy == postUpscaleFailureDegrade {
		commitGuard = model.PostUpscaleGuard{
			ExpectedStates:       []string{model.PostUpscaleStateDegrading720p},
			CheckFinalizingAt:    true,
			ExpectedFinalizingAt: claimTS,
		}
		var stage1Bytes []byte
		finalMime := "video/mp4"
		var readErr error
		if strings.TrimSpace(pu.Stage1FrozenURL) != "" {
			stage1Bytes, readErr = readPostUpscaleFrozenBytes(ctx, current.UserId, pu.Stage1FrozenURL)
		} else {
			var rawMime string
			stage1Bytes, rawMime, readErr = fetchStage1VideoBytes(ctx, current)
			if strings.TrimSpace(rawMime) != "" {
				finalMime = strings.TrimSpace(rawMime)
			}
			if readErr == nil && len(stage1Bytes) > 0 &&
				current.PrivateData.MotionPreparation != nil &&
				current.PrivateData.MotionPreparation.Path == model.GenerationMotionPathDepth {
				var lockedMime, muxedMime string
				var faceLockStatus, muxStatus string
				stage1Bytes, lockedMime, faceLockStatus = applyDepthMotionFaceLockBytes(ctx, current, stage1Bytes, finalMime)
				if strings.TrimSpace(lockedMime) != "" {
					finalMime = strings.TrimSpace(lockedMime)
				}
				if faceLockStatus != "" {
					current.PrivateData.MotionFaceLockStatus = faceLockStatus
				}
				stage1Bytes, muxedMime, muxStatus = muxDepthMotionVideoBytes(ctx, current, stage1Bytes, finalMime)
				if strings.TrimSpace(muxedMime) != "" {
					finalMime = strings.TrimSpace(muxedMime)
				}
				if muxStatus != "" {
					current.PrivateData.MotionAudioMuxStatus = muxStatus
				}
			}
		}
		if readErr == nil && len(stage1Bytes) > 0 {
			if _, persistErr := service.PersistTaskArtifact(ctx, current, taskVideoArtifactKey, finalMime, stage1Bytes); persistErr != nil {
				clearPostUpscaleDegradingClaim(ctx, current.TaskID, current.UserId, claimTS)
				return persistErr
			}
			if int64(len(stage1Bytes)) <= maxTaskVideoDerivedBytes {
				persistTaskOutputVideoMetadata(ctx, current, stage1Bytes)
				if posterErr := service.PersistVideoArtifactPoster(ctx, current, stage1Bytes); posterErr != nil {
					logger.LogWarn(ctx, fmt.Sprintf("task %s poster persist failed during 720p degrade: %v", current.TaskID, posterErr))
				}
			}
			// Restore Stage-1 identity so artifact projection never consults the
			// failed Stage-2 upscale plugin response (which returns an empty list).
			restoreStage1TaskIdentity(current, pu)
			pu.State = model.PostUpscaleStateDegraded720p
			pu.Stage2ArtifactStored = false
			pu.DeliveredResolution = pu.Stage1Resolution
			if pu.DeliveredResolution == "" {
				pu.DeliveredResolution = "720p"
			}
			pu.Stage2FailReason = maskedReason
			pu.Stage2CompletedAt = now
			current.Status = model.TaskStatusSuccess
			current.Progress = "100%"
			current.FinishTime = now
			current.FailReason = ""
			won, updateErr := current.UpdateWithPostUpscaleGuard(fromStatus, commitGuard)
			if updateErr != nil {
				clearPostUpscaleDegradingClaim(ctx, current.TaskID, current.UserId, claimTS)
				return updateErr
			}
			if won {
				service.FinalizeTerminalTaskForPostUpscale(ctx, current)
			}
			return nil
		}
		logger.LogWarn(ctx, fmt.Sprintf("task %s stage 1 bytes unrecoverable for 720p degrade (%v); falling back to full refund", current.TaskID, readErr))
	}

	restoreStage1TaskIdentity(current, pu)
	pu.State = model.PostUpscaleStateFailed
	pu.Stage2FailReason = maskedReason
	pu.Stage2CompletedAt = now
	current.Status = model.TaskStatusFailure
	current.Progress = "100%"
	current.FinishTime = now
	current.FailReason = "1080p upscale failed: " + maskedReason
	won, updateErr := current.UpdateWithPostUpscaleGuard(fromStatus, commitGuard)
	if updateErr != nil {
		if policy == postUpscaleFailureDegrade {
			clearPostUpscaleDegradingClaim(ctx, current.TaskID, current.UserId, claimTS)
		}
		return updateErr
	}
	if won && current.Quota != 0 {
		service.RefundTaskQuota(ctx, current, current.FailReason)
	}
	return nil
}
