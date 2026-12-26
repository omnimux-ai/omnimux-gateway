package controller

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/QuantumNous/new-api/setting/billing_setting"

	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
)

// fork: influencer viral-recreation analysis. The workbench posts the reference
// clip plus the caller's own reference images; the server decomposes the clip and
// compiles one Seedance 2.5 prompt. The response is the only place the clip's
// structure is ever exposed to the browser, and the later generation request
// carries images and the prompt only.

// influencerRecreateMaxIntentRunes bounds the caller's free-text intent. It is
// planner context, never a provider parameter.
const influencerRecreateMaxIntentRunes = 1200

// influencerCreditsPerUSD is the product-wide display rule (1 USD = 10 credits).
// The recreation mode shares the motion surface's generation line
// (influencerMotionModel + the resolution tier groups), so there is one public
// generation model id for all three modes.
const influencerCreditsPerUSD = 10

// influencerRecreateQualityChoices lists the supported output resolution tiers.
var influencerRecreateQualityChoices = []string{"480p", "720p", "1080p"}

// ActionInfluencerRecreateAnalysis marks a decomposition job in the shared
// generation queue. It is not a provider submission: the worker plans only.
const ActionInfluencerRecreateAnalysis = "influencer_recreate_analysis"

// influencerRecreateAnalysisQueuePath is the durable queue marker for this job.
const influencerRecreateAnalysisQueuePath = "/pg/influencer/recreate/analyze"

// influencerRecreatePlanner runs the three planning turns; tests replace it so
// the handler's request validation stays provider-free.
var influencerRecreatePlanner = service.PlanInfluencerRecreatePrompt

type influencerRecreateAnalyzeRequest struct {
	VideoURL   string   `json:"video_url"`
	ImageURLs  []string `json:"image_urls"`
	ImageTags  []string `json:"image_tags"`
	Prompt     string   `json:"prompt"`
	Resolution string   `json:"resolution"`
	Surface    string   `json:"surface,omitempty"`
}

// PostInfluencerRecreateAnalyze validates the inputs and queues decomposition.
// The workbench polls for the compiled prompt and structured breakdown.
func PostInfluencerRecreateAnalyze(c *gin.Context) {
	var req influencerRecreateAnalyzeRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		if c.GetBool("influencer_creation_api") && !requireInfluencerCLIWriteAvailability(c) {
			return
		}
		influencerError(c, http.StatusBadRequest, "invalid_request", "参考视频参数无法解析")
		return
	}
	surface, ok := resolveInfluencerRequestSurface(c, req.Surface)
	if !ok {
		return
	}
	if c.GetBool("influencer_creation_api") && !requireInfluencerWriteForSurface(c, surface) {
		return
	}
	video := strings.TrimSpace(req.VideoURL)
	if !isInfluencerMediaURL(video) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "请先上传参考复刻视频")
		return
	}
	images := make([]string, 0, len(req.ImageURLs))
	for _, raw := range req.ImageURLs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if !isInfluencerMediaURL(trimmed) {
			influencerError(c, http.StatusBadRequest, "invalid_request", "参考图必须是已上传的公网地址")
			return
		}
		images = append(images, trimmed)
	}
	if len(images) == 0 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "至少需要一张参考图")
		return
	}
	if len(images) > service.InfluencerRecreateMaxImages {
		influencerError(c, http.StatusBadRequest, "invalid_request", fmt.Sprintf("参考图最多 %d 张", service.InfluencerRecreateMaxImages))
		return
	}
	if len(req.ImageTags) > len(images) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "参考图标签数量超出参考图")
		return
	}
	tags := make([]string, 0, len(req.ImageTags))
	for _, tag := range req.ImageTags {
		tag = strings.TrimSpace(tag)
		if utf8.RuneCountInString(tag) > influencerMotionMaxTagLen {
			influencerError(c, http.StatusBadRequest, "invalid_request", "参考图标签过长")
			return
		}
		tags = append(tags, tag)
	}
	intent := strings.TrimSpace(req.Prompt)
	if utf8.RuneCountInString(intent) > influencerRecreateMaxIntentRunes {
		influencerError(c, http.StatusBadRequest, "invalid_request", "创作意图过长")
		return
	}
	resolution := strings.TrimSpace(req.Resolution)
	if resolution == "" {
		resolution = influencerMotionDefaultResolution
	}
	if _, ok := influencerMotionGroups[resolution]; !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "分辨率必须是 480p、720p 或 1080p")
		return
	}
	userID := c.GetInt("id")
	if userID <= 0 {
		influencerError(c, http.StatusUnauthorized, "unauthorized", "未授权访问")
		return
	}
	// fork: a request cannot enqueue a withdrawn public reference image.
	for _, image := range images {
		if err := referencetemplates.CheckAssetURL(c.Request.Context(), image); err != nil {
			influencerError(c, http.StatusBadRequest, "invalid_reference_image", "参考图不可用")
			return
		}
		if err := verifyManagedInfluencerImageFile(c.Request.Context(), userID, image); err != nil {
			if errors.Is(err, errManagedInfluencerImageUnavailable) || errors.Is(err, errManagedInfluencerImageArchived) {
				influencerError(c, http.StatusBadRequest, "invalid_reference_image", err.Error())
				return
			}
			influencerError(c, http.StatusServiceUnavailable, "reference_image_unavailable", "参考图片记录暂不可用，请稍后重试")
			return
		}
	}
	referenceURL, allowed := resolveInfluencerVideoReferenceSource(c, video, userID)
	if !allowed {
		return
	}
	if !allowInfluencerRecreateAnalysis(c, true) {
		c.Header("Retry-After", "3600")
		influencerError(c, http.StatusTooManyRequests, "recreate_analysis_limit", "今天的参考视频拆解次数已用完，请明天再试")
		return
	}
	var (
		trustedDurationSec int
		publicCatalogVideo bool
	)
	if exploreItem, ok, exploreErr := lookupInfluencerExploreVideoReference(c.Request.Context(), referenceURL); exploreErr == nil && ok {
		publicCatalogVideo = true
		trustedDurationSec = influencerExploreTrustedDurationSec(exploreItem)
	}
	// The analysis runs as a durable queue job: three model turns take longer than
	// a proxied request may live, so the browser receives a task id and polls.
	task, err := enqueueInfluencerRecreateAnalysis(c, influencerRecreateAnalysisSnapshot{
		VideoURL:           referenceURL,
		ImageURLs:          images,
		ImageTags:          tags,
		Prompt:             intent,
		Resolution:         resolution,
		Surface:            string(surface),
		TrustedDurationSec: trustedDurationSec,
		PublicCatalogVideo: publicCatalogVideo,
	})
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "recreation_analysis_unavailable", "拆解任务暂时无法创建，请稍后重试")
		return
	}
	c.JSON(http.StatusAccepted, gin.H{
		"success": true,
		"data": gin.H{
			"task_id":  task.TaskID,
			"status":   "waiting",
			"progress": task.Progress,
		},
	})
}

// influencerRecreateAnalysisSnapshot is the durable, validated job input. It
// carries no credential and no provider parameter.
type influencerRecreateAnalysisSnapshot struct {
	VideoURL           string   `json:"video_url"`
	ImageURLs          []string `json:"image_urls"`
	ImageTags          []string `json:"image_tags"`
	Prompt             string   `json:"prompt"`
	Resolution         string   `json:"resolution"`
	Surface            string   `json:"surface,omitempty"`
	TrustedDurationSec int      `json:"trusted_duration_sec,omitempty"`
	PublicCatalogVideo bool     `json:"public_catalog_video,omitempty"`
}

// enqueueInfluencerRecreateAnalysis persists the job with the generation queue so
// claim, lease, recovery and per-account concurrency stay shared.
func enqueueInfluencerRecreateAnalysis(c *gin.Context, snapshot influencerRecreateAnalysisSnapshot) (*model.Task, error) {
	body, err := common.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	task := &model.Task{
		TaskID:     model.GenerateTaskID(),
		UserId:     c.GetInt("id"),
		Group:      c.GetString("group"),
		Action:     ActionInfluencerRecreateAnalysis,
		Status:     model.TaskStatusWaiting,
		Progress:   "0%",
		SubmitTime: time.Now().Unix(),
		Properties: model.Properties{Input: string(body), OriginModelName: influencerMotionModel},
		PrivateData: model.TaskPrivateData{GenerationQueue: &model.GenerationQueueRequest{
			Path: influencerRecreateAnalysisQueuePath,
			Body: body,
		}},
	}
	if err := task.InsertWithContext(c.Request.Context()); err != nil {
		return nil, err
	}
	if _, _, err := service.EnqueueSystemTask(model.SystemTaskTypeGenerationQueue, nil); err != nil {
		common.SysError("generation scanner wakeup failed")
	}
	return task, nil
}

// GetInfluencerRecreateAnalysis is the poll surface for one accepted job. It only
// reads the owner's row and never starts or repeats model work.
func GetInfluencerRecreateAnalysis(c *gin.Context) {
	taskID := strings.TrimSpace(c.Param("task_id"))
	if taskID == "" || len(taskID) > 191 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "缺少拆解任务号")
		return
	}
	task, exists, err := model.GetByTaskId(c.GetInt("id"), taskID)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "internal_error", "拆解任务暂时无法读取")
		return
	}
	if !exists || task.Action != ActionInfluencerRecreateAnalysis {
		influencerError(c, http.StatusNotFound, "task_not_found", "拆解任务不存在")
		return
	}
	out := gin.H{"task_id": task.TaskID, "progress": task.Progress}
	switch task.Status {
	case model.TaskStatusSuccess:
		out["status"] = "success"
		var data map[string]any
		if common.Unmarshal(task.Data, &data) == nil {
			for key, value := range data {
				out[key] = value
			}
		}
	case model.TaskStatusFailure:
		out["status"] = "failed"
		out["message"] = task.FailReason
	default:
		out["status"] = "running"
	}
	common.ApiSuccess(c, out)
}

// runInfluencerRecreateAnalysis is the queue worker branch for one job. A failed
// plan is a user-visible failure, never a silent fallback: a wrong prompt still
// bills a video. Recovery resets CLAIMED rows, so an interrupted worker simply
// re-runs the absorbed planning turns.
func runInfluencerRecreateAnalysis(ctx context.Context, task *model.Task) {
	current, exists, err := model.GetByTaskId(task.UserId, task.TaskID)
	if err != nil || !exists || current.Status != model.TaskStatusClaimed || current.PrivateData.GenerationQueue == nil || task.PrivateData.GenerationQueue == nil || current.PrivateData.GenerationQueue.ClaimOwner != task.PrivateData.GenerationQueue.ClaimOwner {
		return
	}
	var snapshot influencerRecreateAnalysisSnapshot
	if err := common.UnmarshalJsonStr(string(current.PrivateData.GenerationQueue.Body), &snapshot); err != nil {
		_ = model.RejectGenerationDispatch(ctx, task, "拆解任务参数不可读取")
		return
	}
	// A public reference may have been withdrawn since the task was accepted.
	for _, image := range snapshot.ImageURLs {
		if err := referencetemplates.CheckAssetURL(ctx, image); err != nil {
			_ = model.RejectGenerationDispatch(ctx, task, "参考图不可用")
			return
		}
	}
	plan, err := influencerRecreatePlanner(ctx, service.InfluencerRecreatePlanInput{
		UserID:             task.UserId,
		VideoURL:           snapshot.VideoURL,
		Resolution:         snapshot.Resolution,
		ImageURLs:          snapshot.ImageURLs,
		ImageTags:          snapshot.ImageTags,
		UserPrompt:         snapshot.Prompt,
		DirectMode:         false,
		TrustedDurationSec: snapshot.TrustedDurationSec,
		PublicCatalogVideo: snapshot.PublicCatalogVideo,
	})
	if len(plan.Traces) > 0 {
		if rawTraces, traceErr := common.Marshal(plan.Traces); traceErr == nil {
			task.PrivateData.PlannerTraces = rawTraces
		}
	}
	if err != nil {
		reason := err.Error()
		if errors.Is(err, service.ErrInfluencerRecreateTimeout) || errors.Is(err, context.DeadlineExceeded) {
			reason = "参考视频拆解超时，请稍后重试"
		}
		_ = model.RejectGenerationDispatch(ctx, task, reason)
		return
	}
	userGroup := "default"
	if user, userErr := model.GetUserById(task.UserId, false); userErr == nil && user.Group != "" {
		userGroup = user.Group
	}
	task.Status = model.TaskStatusSuccess
	task.Progress = "100%"
	task.FinishTime = time.Now().Unix()
	snapshotSurface, ok := service.ParseInfluencerSurface(snapshot.Surface)
	if !ok {
		snapshotSurface = service.InfluencerSurfaceWeb
	}
	task.SetData(influencerRecreateAnalysisResult(plan, snapshot.Resolution, len(snapshot.ImageURLs), userGroup, snapshotSurface))
	if won, updateErr := task.UpdateWithStatus(model.TaskStatusClaimed); updateErr != nil || !won {
		common.SysError("influencer recreation analysis result could not be saved")
	}
}

// influencerRecreateAnalysisResult projects a plan into the poll payload.
func influencerRecreateAnalysisResult(plan service.InfluencerRecreatePlan, resolution string, imageCount int, userGroup string, surfaces ...service.InfluencerSurface) map[string]any {
	surface := service.InfluencerSurfaceWeb
	if len(surfaces) > 0 && surfaces[0] != "" {
		surface = surfaces[0]
	}
	analysis := any(nil)
	if strings.TrimSpace(plan.AnalysisJSON) != "" {
		var parsed map[string]any
		if common.UnmarshalJsonStr(plan.AnalysisJSON, &parsed) == nil {
			analysis = parsed
		}
	}
	imageAnalysis := any(nil)
	if strings.TrimSpace(plan.ImageJSON) != "" {
		var parsed []any
		if common.UnmarshalJsonStr(plan.ImageJSON, &parsed) == nil {
			imageAnalysis = parsed
		}
	}
	return map[string]any{
		"prompt":         plan.Prompt,
		"analysis":       analysis,
		"image_analysis": imageAnalysis,
		"meta": gin.H{
			"shot_count":             plan.ShotCount,
			"hook":                   plan.Hook,
			"risk_flags":             plan.RiskFlags,
			"duration_sec":           plan.DurationSec,
			"reference_duration_sec": plan.ReferenceSeconds,
			"duration_source":        "reference_video",
			"resolution":             resolution,
			"aspect_ratio":           influencerMotionAspectRatio,
			"image_count":            imageCount,
			"pricing":                influencerRecreatePricingFor(plan.DurationSec, userGroup, surface),
		},
	}
}

// influencerRecreateQueuedGenerationOut builds the initial body for a Web
// recreation task. The reference clip stays in task input for the worker's
// planner; the provider body never carries it and receives the compiled prompt
// only after PlanInfluencerRecreatePrompt succeeds.
func influencerRecreateQueuedGenerationOut(c *gin.Context, req influencerMotionRequest, resolution, intent string, subjectURLs, imageTags []string) (map[string]any, map[string]any, *service.PreparedInfluencerVideo, bool) {
	return influencerRecreateQueuedGenerationOutWithGroup(c, req, resolution, influencerMotionGroups[resolution], intent, subjectURLs, imageTags)
}

func influencerRecreateQueuedGenerationOutWithGroup(c *gin.Context, req influencerMotionRequest, resolution, group, intent string, subjectURLs, imageTags []string) (map[string]any, map[string]any, *service.PreparedInfluencerVideo, bool) {
	return influencerRecreateQueuedGenerationOutWithModelAndGroup(c, req, influencerMotionModel, resolution, group, intent, subjectURLs, imageTags)
}

func influencerRecreateQueuedGenerationOutWithModelAndGroup(c *gin.Context, req influencerMotionRequest, modelName, resolution, group, intent string, subjectURLs, imageTags []string) (map[string]any, map[string]any, *service.PreparedInfluencerVideo, bool) {
	video := strings.TrimSpace(req.VideoURL)
	if !isInfluencerMediaURL(video) {
		influencerAbort(c, "video_url must be a public https address")
		return nil, nil, nil, false
	}
	userID := c.GetInt("id")
	if userID <= 0 {
		influencerError(c, http.StatusUnauthorized, "unauthorized", "未授权访问")
		c.Abort()
		return nil, nil, nil, false
	}
	referenceURL, allowed := resolveInfluencerVideoReferenceSource(c, video, userID)
	if !allowed {
		c.Abort()
		return nil, nil, nil, false
	}
	seconds, _, err := influencerBrowserVideoOutput(req, resolution)
	if err != nil {
		influencerAbort(c, err.Error())
		return nil, nil, nil, false
	}
	// Keep the queued path's intent budget identical to the synchronous
	// /recreate/analyze route; the generic motion prompt limit is wider.
	if utf8.RuneCountInString(intent) > influencerRecreateMaxIntentRunes {
		influencerAbort(c, "创作意图过长")
		return nil, nil, nil, false
	}
	resolvedModel := strings.TrimSpace(modelName)
	if resolvedModel == "" {
		resolvedModel = influencerMotionModel
	}
	resolvedGroup := strings.TrimSpace(group)
	if resolvedGroup == "" {
		resolvedGroup = service.ResolveInfluencerVideoFallbackGroup(resolution, service.InfluencerSurfaceWeb)
		if resolvedModel == service.InfluencerVideoModelSeedance26Flash {
			resolvedGroup = service.ResolveInfluencerVideoFallbackGroupForTier(resolution, service.InfluencerVideoQualityTierFast, service.InfluencerSurfaceApp)
		} else if resolvedModel == service.InfluencerVideoModelSeedance26 {
			resolvedGroup = service.ResolveInfluencerVideoFallbackGroup(resolution, service.InfluencerSurfaceApp)
		}
	}
	out := map[string]any{
		"model":        resolvedModel,
		"group":        resolvedGroup,
		"operation":    "video_multi_ref",
		"prompt":       "",
		"seconds":      strconv.Itoa(seconds),
		"aspect_ratio": influencerMotionAspectRatio,
		"resolution":   resolution,
		"images":       subjectURLs,
	}
	meta := map[string]any{
		"kind":               influencerMotionKind,
		"mode":               influencerMotionModeRecreate,
		"prompt":             intent,
		"subject_image_url":  subjectURLs[0],
		"subject_image_urls": subjectURLs,
		"video_url":          video,
		"duration_sec":       seconds,
		"resolution":         resolution,
		"size":               influencerMotionAspectRatio,
	}
	if referenceURL != video {
		meta["video_reference_url"] = referenceURL
	}
	if exploreItem, ok, exploreErr := lookupInfluencerExploreVideoReference(c.Request.Context(), referenceURL); exploreErr == nil && ok {
		meta["public_catalog_video"] = true
		if trustedSec := influencerExploreTrustedDurationSec(exploreItem); trustedSec > 0 {
			meta["trusted_duration_sec"] = trustedSec
			meta["video_duration_source"] = "explore_catalog"
		}
	}
	if req.VideoMetadata != nil {
		meta["video_metadata"] = *req.VideoMetadata
		meta["video_metadata_source"] = "browser"
	}
	if len(imageTags) > 0 {
		meta["subject_image_tags"] = imageTags
	}
	return out, meta, &service.PreparedInfluencerVideo{}, true
}

// influencerRecreateGenerationOut builds the canonical submit body for a
// recreation generation. The request has no video and no audio by construction:
// the clip was decomposition material only and the prompt already carries its
// structure. The returned reason is empty when the request is usable.
func influencerRecreateGenerationOut(req influencerMotionRequest, resolution, prompt string, subjectURLs, imageTags []string) (map[string]any, map[string]any, *service.PreparedInfluencerVideo, string) {
	return influencerRecreateGenerationOutForGroup(req, resolution, influencerMotionGroups[resolution], prompt, subjectURLs, imageTags)
}

func influencerRecreateGenerationOutForGroup(req influencerMotionRequest, resolution, group, prompt string, subjectURLs, imageTags []string) (map[string]any, map[string]any, *service.PreparedInfluencerVideo, string) {
	return influencerRecreateGenerationOutForModelAndGroup(req, influencerMotionModel, resolution, group, prompt, subjectURLs, imageTags)
}

func influencerRecreateGenerationOutForModelAndGroup(req influencerMotionRequest, modelName, resolution, group, prompt string, subjectURLs, imageTags []string) (map[string]any, map[string]any, *service.PreparedInfluencerVideo, string) {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" {
		return nil, nil, nil, "爆款复刻需要先拆解参考视频并生成提示词"
	}
	if reason := service.InfluencerRecreatePromptGate(trimmed, len(subjectURLs)); reason != "" {
		return nil, nil, nil, "提示词不可用：" + reason
	}
	// The submit body repeats the analysis-derived length; the mode has no user
	// duration choice. The shared motion line accepts 5-30 whole seconds.
	seconds := req.DurationSec
	if seconds < service.InfluencerRecreateMinSeconds || seconds > service.InfluencerRecreateMaxSeconds {
		return nil, nil, nil, "爆款复刻时长跟随参考视频（5 到 30 秒）"
	}
	if req.AspectRatio != nil {
		if ratio := strings.TrimSpace(*req.AspectRatio); ratio != "" && ratio != influencerMotionAspectRatio {
			return nil, nil, nil, "爆款复刻只支持 9:16 画幅"
		}
	}
	// fork: the recreation now submits on the same audited line as motion/replace
	// (seedance-2-5, resolution tier groups), so all three modes share one public
	// generation model id. The clip still never travels with this request; the body
	// is the Seedance 2.5 contract (string seconds, `images`) without `video_urls`.
	resolvedModel := strings.TrimSpace(modelName)
	if resolvedModel == "" {
		resolvedModel = influencerMotionModel
	}
	resolvedGroup := strings.TrimSpace(group)
	if resolvedGroup == "" {
		resolvedGroup = service.ResolveInfluencerVideoFallbackGroup(resolution, service.InfluencerSurfaceWeb)
		if resolvedModel == service.InfluencerVideoModelSeedance26Flash {
			resolvedGroup = service.ResolveInfluencerVideoFallbackGroupForTier(resolution, service.InfluencerVideoQualityTierFast, service.InfluencerSurfaceApp)
		} else if resolvedModel == service.InfluencerVideoModelSeedance26 {
			resolvedGroup = service.ResolveInfluencerVideoFallbackGroup(resolution, service.InfluencerSurfaceApp)
		}
	}
	out := map[string]any{
		"model":        resolvedModel,
		"group":        resolvedGroup,
		"operation":    "video_multi_ref",
		"prompt":       trimmed,
		"seconds":      strconv.Itoa(seconds),
		"aspect_ratio": influencerMotionAspectRatio,
		"resolution":   resolution,
		"images":       subjectURLs,
	}
	meta := map[string]any{
		"kind":               influencerMotionKind,
		"mode":               influencerMotionModeRecreate,
		"prompt":             trimmed,
		"subject_image_url":  subjectURLs[0],
		"subject_image_urls": subjectURLs,
		"duration_sec":       seconds,
		"resolution":         resolution,
		"size":               influencerMotionAspectRatio,
	}
	if len(imageTags) > 0 {
		meta["subject_image_tags"] = imageTags
	}
	return out, meta, &service.PreparedInfluencerVideo{}, ""
}

// influencerRecreatePricing returns the credit amount per selectable quality for
// the derived duration. It reuses the APIMart adapter's own tier factors and the
// live model price, so the amount shown on the generate button is the amount the
// pre-charge will take instead of a parallel estimate.
func influencerRecreatePricing(c *gin.Context, seconds int) map[string]float64 {
	if seconds < service.InfluencerRecreateMinSeconds || seconds > service.InfluencerRecreateMaxSeconds {
		return nil
	}
	surface := service.InfluencerSurfaceWeb
	if raw := strings.TrimSpace(c.Query("surface")); raw != "" {
		if parsed, ok := service.ParseInfluencerSurface(raw); ok {
			surface = parsed
		}
	}
	return influencerRecreatePricingFor(seconds, c.GetString("group"), surface)
}

// influencerRecreatePricingFor evaluates each resolution tier's per-second quote
// from the model resolved for that (resolution, surface) pair and scales it by
// the corresponding route group ratio.
func influencerRecreatePricingFor(seconds int, userGroup string, surfaces ...service.InfluencerSurface) map[string]float64 {
	if seconds < service.InfluencerRecreateMinSeconds || seconds > service.InfluencerRecreateMaxSeconds {
		return nil
	}
	surface := service.InfluencerSurfaceWeb
	if len(surfaces) > 0 && surfaces[0] != "" {
		surface = surfaces[0]
	}
	pricing := make(map[string]float64, len(influencerRecreateQualityChoices))
	for _, resolution := range influencerRecreateQualityChoices {
		modelName := service.ResolveInfluencerVideoModel(resolution, surface)
		exprStr, ok := billing_setting.ResolveTaskBillingExpr("", modelName, "")
		if !ok || strings.TrimSpace(exprStr) == "" || billingexpr.UsesTokenVars(exprStr) {
			continue
		}
		requestScopedFixed := billingexpr.IsRequestScopedFixedPricing(exprStr)
		if billingexpr.UsesFixedPricing(exprStr) && !requestScopedFixed {
			continue
		}
		cost, _, err := billingexpr.RunExprWithRequest(exprStr, billingexpr.TokenParams{}, billingexpr.RequestInput{
			Usage: map[string]any{"seconds": float64(seconds)},
		})
		if err != nil || math.IsNaN(cost) || math.IsInf(cost, 0) || cost <= 0 {
			continue
		}
		baseUSD := cost
		if requestScopedFixed {
			baseUSD = cost / 1_000_000
		}
		group := resolveInfluencerVideoQuoteGroup(nil, resolution, influencerMotionModeRecreate, surface)
		groupRatio := service.GetUserGroupRatio(userGroup, group)
		// Product rule: 1 USD = 10 credits.
		usd := baseUSD * groupRatio
		credits := usd * influencerCreditsPerUSD
		pricing[resolution] = math.Round(credits*100) / 100
	}
	if len(pricing) == 0 {
		return nil
	}
	return pricing
}

// influencerRecreateDailyLimit is the per-account analysis budget. The planner
// calls models that are absorbed into the video price, so a cap keeps one account
// from repeatedly spending on decomposition.
func influencerRecreateDailyLimit() int {
	raw := strings.TrimSpace(os.Getenv("INFLUENCER_RECREATE_DAILY_ANALYSES"))
	if raw == "" {
		return 5
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return 5
	}
	return value
}

// influencerRecreateGlobalDailyLimit is the platform-wide daily budget for the
// standalone free recreation analysis route; zero disables the global counter.
func influencerRecreateGlobalDailyLimit() int {
	raw := strings.TrimSpace(os.Getenv("INFLUENCER_RECREATE_GLOBAL_DAILY_ANALYSES"))
	if raw == "" {
		return 50
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return 50
	}
	return value
}

// allowInfluencerRecreateAnalysis counts analysis attempts in shared Redis and
// optionally enforces the platform-wide daily ceiling. It fails open on a Redis
// error so a cache outage never blocks a product surface while request-level
// rate limits remain active.
func allowInfluencerRecreateAnalysis(c *gin.Context, includeGlobal bool) bool {
	userLimit := influencerRecreateDailyLimit()
	globalLimit := 0
	if includeGlobal {
		globalLimit = influencerRecreateGlobalDailyLimit()
	}
	if (userLimit <= 0 && globalLimit <= 0) || !common.RedisEnabled || common.RDB == nil {
		return true
	}
	userID := c.GetInt("id")
	if userLimit > 0 && userID <= 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	day := time.Now().Format("20060102")
	userKey := fmt.Sprintf("influencer:recreate:analysis:%d:%s", userID, day)
	globalKey := fmt.Sprintf("influencer:recreate:analysis:global:%s", day)

	// Pre-check both counters before incrementing either so hitting one ceiling
	// never consumes the other ceiling's daily allowance.
	if userLimit > 0 {
		used, err := common.RDB.Get(ctx, userKey).Int64()
		if err != nil && !errors.Is(err, redis.Nil) {
			return true
		}
		if used >= int64(userLimit) {
			return false
		}
	}
	if globalLimit > 0 {
		globalUsed, err := common.RDB.Get(ctx, globalKey).Int64()
		if err != nil && !errors.Is(err, redis.Nil) {
			return true
		}
		if globalUsed >= int64(globalLimit) {
			return false
		}
	}
	if userLimit > 0 {
		count, err := common.RDB.Incr(ctx, userKey).Result()
		if err != nil {
			return true
		}
		if count == 1 {
			common.RDB.Expire(ctx, userKey, 48*time.Hour)
		}
		if count > int64(userLimit) {
			return false
		}
	}
	if globalLimit > 0 {
		globalCount, err := common.RDB.Incr(ctx, globalKey).Result()
		if err != nil {
			return true
		}
		if globalCount == 1 {
			common.RDB.Expire(ctx, globalKey, 48*time.Hour)
		}
		if globalCount > int64(globalLimit) {
			return false
		}
	}
	return true
}

// influencerRecreateDailyAllow counts paid queued recreation attempts against
// the per-account budget only, leaving the standalone free global cap isolated.
func influencerRecreateDailyAllow(c *gin.Context) bool {
	return allowInfluencerRecreateAnalysis(c, false)
}

// influencerRecreateQueuedDailyAllow applies the same per-account analysis
// budget as /recreate/analyze to the Web queued path. It runs after the browser
// metadata passes validation and before the generation task is enqueued, so an
// exhausted budget never creates a task.
func influencerRecreateQueuedDailyAllow(c *gin.Context, meta map[string]any) bool {
	if meta["mode"] != influencerMotionModeRecreate {
		return true
	}
	videoURL, ok := meta["video_url"].(string)
	if !ok || strings.TrimSpace(videoURL) == "" {
		// CLI submits a compiled prompt without a reference clip; its budget was
		// already consumed by /recreate/analyze before this request.
		return true
	}
	if influencerRecreateDailyAllow(c) {
		return true
	}
	c.Header("Retry-After", "3600")
	influencerError(c, http.StatusTooManyRequests, "recreate_analysis_limit", "今天的参考视频拆解次数已用完，请明天再试")
	c.Abort()
	return false
}
