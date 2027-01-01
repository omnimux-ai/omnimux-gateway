package controller

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const influencerCLIWriteScope = "influencer_creation:write"

// ActionInfluencerUpscale marks image/video upscale tasks accepted through
// the influencer CLI/API surface.
const ActionInfluencerUpscale = constant.TaskActionInfluencerUpscale

var influencerCLIRequestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,128}$`)

// RegisterInfluencerCLIRoutes adds the owner-scoped product API to a UserAuth group.
// The existing playground routes remain session-only.
func RegisterInfluencerCLIRoutes(group *gin.RouterGroup) {
	read := middleware.RequireInfluencerCreation("read")
	write := middleware.RequireInfluencerCreation("write")
	group.Use(func(c *gin.Context) {
		c.Set("influencer_creation_api", true)
		c.Header("Cache-Control", "private, no-store")
	})
	group.GET("/options", read, GetInfluencerCLIOptions)
	group.POST("/characters", write, PostInfluencerCLICharacter)
	group.GET("/characters", read, GetInfluencerCLICharacters)
	group.GET("/characters/:task_id", read, GetInfluencerCLICharacter)
	group.POST("/characters/:task_id/multiview", write, PostInfluencerCLIMultiView)
	group.POST("/styling", write, PostInfluencerCLIStyling)
	group.POST("/style-extracts", write, PostInfluencerCLIStyleExtract)
	group.POST("/videos", write, PostInfluencerCLIVideo)
	group.POST("/videos/inspect", read, middleware.UploadRateLimit(), middleware.UserCriticalRateLimit("influencer_motion_inspect"), PostInfluencerCLIVideoInspect)
	group.POST("/upscales", write, PostInfluencerCLIUpscale)
	group.POST("/link-imports", write, middleware.UserCriticalRateLimit("influencer_link_import"), PostInfluencerCLILinkImport)
	// fork: viral recreation analysis — same planner as the workbench surface.
	group.POST("/recreations/analyze", write, PostInfluencerRecreateAnalyze)
	// The accepted job is polled by id; it performs no provider submission.
	group.GET("/recreations/:task_id", read, GetInfluencerRecreateAnalysis)
	group.GET("/tasks", read, GetInfluencerCLITasks)
	group.GET("/tasks/:task_id", read, GetInfluencerCLITask)
	group.GET("/tasks/:task_id/caption", read, GetInfluencerWorkCaption)
	group.POST("/tasks/:task_id/caption", write, middleware.UserCriticalRateLimit("influencer_work_caption"), PostInfluencerWorkCaption)
	group.GET("/tasks/:task_id/artifacts", read, GetInfluencerCLIArtifacts)
	group.GET("/requests/:request_id", read, GetInfluencerCLIRequest)
	group.POST("/files/status", read, middleware.GlobalWebRateLimit(nil), PostInfluencerCLIFilesStatus)
	// fork: app-exclusive billing routes (isolated from Gateway web billing UI).
	group.GET("/billing/catalog", read, GetInfluencerBillingCatalog)
	group.GET("/billing/me", read, GetInfluencerBillingMe)
	group.POST("/billing/apple/verify", write, middleware.CriticalRateLimit(), PostInfluencerBillingAppleVerify)
	group.POST("/billing/apple/restore", write, middleware.CriticalRateLimit(), PostInfluencerBillingAppleRestore)
	group.GET("/billing/orders", read, GetInfluencerBillingOrders)
	// fork: app-referral isolated mobile invite campaign routes.
	group.GET("/referral/me", read, GetInfluencerReferralMe)
	group.POST("/referral/bind", write, middleware.UserCriticalRateLimit("app_referral_bind"), PostInfluencerReferralBind)
	// fork: influencer-rec-m4 — preferences, favorites, and idempotent feed events.
	group.PUT("/profile", write, middleware.UserCriticalRateLimit("influencer_profile_update"), PutInfluencerProfile)
	group.GET("/profile/preferences", read, GetInfluencerProfilePreferences)
	group.PUT("/profile/preferences", write, PutInfluencerProfilePreferences)
	group.POST("/profile/analyze-screenshot", write, middleware.UserCriticalRateLimit("influencer_screenshot_analyze"), PostInfluencerAnalyzeScreenshot)
	group.GET("/explore/favorites", read, GetInfluencerExploreFavorites)
	group.PUT("/explore/favorites/:templateId", write, PutInfluencerExploreFavorite)
	group.DELETE("/explore/favorites/:templateId", write, DeleteInfluencerExploreFavorite)
	group.POST("/events/batch", write, PostInfluencerFeedEventsBatch)
}

func decodeInfluencerCLIRequest(c *gin.Context, request any, fields ...string) bool {
	var input map[string]any
	if err := common.UnmarshalBodyReusable(c, &input); err != nil || input == nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "a JSON object is required")
		return false
	}
	allowed := make(map[string]bool, len(fields))
	for _, field := range fields {
		allowed[field] = true
	}
	for field := range input {
		if !allowed[field] {
			influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported product field: "+field)
			return false
		}
	}
	if err := common.UnmarshalBodyReusable(c, request); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid product parameters")
		return false
	}
	return true
}

// PutInfluencerProfile handles PUT /api/influencer/v1/profile.
// It updates only users.display_name so mobile clients holding influencer_creation:write
// can edit their visible name without broadening token scopes to /api/user/self.
func PutInfluencerProfile(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	var req struct {
		DisplayName string `json:"display_name"`
	}
	if !decodeInfluencerCLIRequest(c, &req, "display_name") {
		return
	}
	for _, r := range req.DisplayName {
		if unicode.IsControl(r) || (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069) {
			influencerError(c, http.StatusBadRequest, "invalid_display_name", "display_name must not contain control characters")
			return
		}
	}
	trimmed := strings.TrimSpace(req.DisplayName)
	runeCount := utf8.RuneCountInString(trimmed)
	if runeCount < 1 || runeCount > model.UserNameMaxLength {
		influencerError(c, http.StatusBadRequest, "invalid_display_name", "display_name must be 1 to 20 characters")
		return
	}
	userID := c.GetInt("id")
	if err := model.UpdateUserDisplayName(userID, trimmed); err != nil {
		influencerError(c, http.StatusInternalServerError, "profile_update_failed", "failed to update display_name")
		return
	}
	user, err := model.GetSelfUserById(userID)
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "profile_read_failed", "failed to reload profile")
		return
	}
	setting := user.GetSetting()
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"id":           user.Id,
			"username":     user.Username,
			"display_name": user.DisplayName,
			"avatar_url":   setting.AvatarURL,
		},
	})
}

func influencerCLIHash(c *gin.Context, requestID string, intent any) (string, bool) {
	if !influencerCLIRequestID.MatchString(requestID) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "request_id must contain 8 to 128 ASCII letters, digits, dots, underscores, colons or hyphens")
		return "", false
	}
	body, err := common.Marshal(intent)
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid product parameters")
		return "", false
	}
	return fmt.Sprintf("%x", sha256.Sum256(body)), true
}

// Existing receipts are resolved before fetching materials or checking the write switch.
func replayInfluencerCLIRequest(c *gin.Context, requestID, payloadHash string) bool {
	userID := c.GetInt("id")
	key := sha256.Sum256([]byte(requestID))
	var match model.InfluencerGenerationRequest
	// The full recovery path can write the terminal expiry fence. A miss,
	// including the check just before 403, only needs an owner-scoped read.
	lookup := model.DB.WithContext(c.Request.Context()).Select("request_id").
		Where("user_id = ? AND request_key = ?", userID, fmt.Sprintf("%x", key)).Limit(1).Find(&match)
	if lookup.Error != nil {
		writeInfluencerCLIRequestError(c, lookup.Error)
		return true
	}
	if lookup.RowsAffected == 0 || match.RequestID != requestID {
		return false
	}
	receipt, err := model.GetInfluencerGenerationRequest(c.Request.Context(), userID, requestID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false
	}
	if err != nil {
		if errors.Is(err, model.ErrInfluencerRequestExpired) && receipt != nil {
			c.JSON(http.StatusGone, gin.H{"success": false, "code": "creation_request_expired", "message": "the accepted request is outside its recovery period; this identifier cannot create another task", "operation_id": receipt.RequestID, "task_id": receipt.TaskID})
		} else {
			writeInfluencerCLIRequestError(c, err)
		}
		return true
	}
	if receipt.PayloadHash != payloadHash {
		writeInfluencerCLIRequestError(c, model.ErrInfluencerRequestConflict)
		return true
	}
	task, ok := ownedInfluencerCLITask(c, receipt.TaskID)
	if ok {
		writeInfluencerCLITask(c, task, receipt, true)
	}
	return true
}

func resolveDefaultInfluencerSurface(c *gin.Context) service.InfluencerSurface {
	if c != nil && !c.GetBool("use_access_token") {
		if _, hasSession := middleware.GetSessionAuthIdentity(c); hasSession {
			return service.InfluencerSurfaceWeb
		}
	}
	return service.InfluencerSurfaceCLI
}

func resolveInfluencerRequestSurface(c *gin.Context, raw string) (service.InfluencerSurface, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return resolveDefaultInfluencerSurface(c), true
	}
	surface, ok := service.ParseInfluencerSurface(trimmed)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported surface: "+trimmed)
		return "", false
	}
	return surface, true
}

func requireInfluencerWriteForSurface(c *gin.Context, surface service.InfluencerSurface) bool {
	if !service.IsInfluencerSurfaceWriteEnabled(surface) {
		msg := "new command-line creations are currently disabled; accepted requests remain recoverable"
		if surface != service.InfluencerSurfaceCLI {
			msg = "new creations for this surface are currently disabled; accepted requests remain recoverable"
		}
		influencerError(c, http.StatusServiceUnavailable, "influencer_creation_disabled", msg)
		return false
	}
	return true
}

func requireInfluencerCLIWriteAvailability(c *gin.Context) bool {
	return requireInfluencerWriteForSurface(c, resolveDefaultInfluencerSurface(c))
}

func influencerQuoteGroupRatios(c *gin.Context) map[string]float64 {
	userGroup := ""
	if c != nil {
		userGroup = common.GetContextKeyString(c, constant.ContextKeyUserGroup)
		if userGroup == "" {
			userGroup = c.GetString("group")
		}
	}
	return service.InfluencerQuoteGroupRatios(userGroup)
}

func sanitizeInfluencerOptionsQuote(quote *model.BillingQuote, hideAllGroupNames bool) *model.BillingQuote {
	if quote == nil {
		return nil
	}
	cloned := *quote
	if len(quote.Groups) > 0 {
		cloned.Groups = make(map[string]model.BillingQuoteGroup, len(quote.Groups))
		for groupName, entry := range quote.Groups {
			outKey := groupName
			if hideAllGroupNames || service.IsInfluencerInternalGroup(groupName) {
				outKey = "default"
			}
			cloned.Groups[outKey] = entry
		}
	}
	return &cloned
}

func writeInfluencerCLIRequestError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, model.ErrInfluencerRequestConflict):
		influencerError(c, http.StatusConflict, "creation_request_conflict", "request_id already belongs to different creation inputs")
	case errors.Is(err, model.ErrInfluencerRequestExpired):
		influencerError(c, http.StatusGone, "creation_request_expired", "the accepted request is outside its recovery period; this identifier cannot create another task")
	case errors.Is(err, model.ErrInfluencerRequestUnauthorized):
		influencerError(c, http.StatusForbidden, "influencer_creation_scope_denied", "creation permission is no longer valid")
	case errors.Is(err, model.ErrInfluencerRequestInvalid):
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid creation request")
	case errors.Is(err, gorm.ErrRecordNotFound):
		influencerError(c, http.StatusNotFound, "creation_request_not_found", "request has not been accepted")
	default:
		influencerError(c, http.StatusServiceUnavailable, "generation_queue_unavailable", "creation records are temporarily unavailable")
	}
}

// The result retains prepared media for a committed or uncertain acceptance.
func acceptInfluencerCLIRequest(c *gin.Context, requestID, payloadHash, group, path, action string, out, meta map[string]any) bool {
	task, err := buildInfluencerGenerationTask(c.GetInt("id"), group, path, action, out, meta, c.GetString("influencer_reference_preflight"))
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "internal_error", "failed to prepare creation")
		return false
	}
	task.PrivateData.GenerationQueue.Routing = generationRequestRouting(c, group, path)
	if billingSurface := common.GetContextKeyString(c, constant.ContextKeyAppBillingSurface); billingSurface != "" {
		task.PrivateData.GenerationQueue.BillingSurface = billingSurface
	}
	if cand, ok := common.GetContextKeyType[*dto.AppBenefitCandidate](c, constant.ContextKeyAppBenefitCandidate); ok && cand != nil {
		cp := *cand
		task.PrivateData.GenerationQueue.AppBenefitCandidate = &cp
	}
	attachInfluencerVideoPlan(c, task)
	attachPreparedVideoUpscaleProbe(c, task)
	attachInfluencerImageInputs(c, task)
	if apiErr := checkInfluencerGenerationFunding(c, task, out, meta); apiErr != nil {
		// Another request with this ID can commit while the quote is running.
		if apiErr.GetErrorCode() == types.ErrorCodeInsufficientUserQuota && replayInfluencerCLIRequest(c, requestID, payloadHash) {
			return false
		}
		writeInfluencerFundingError(c, apiErr)
		return false
	}
	requestSurface := c.GetString("influencer_request_surface")
	videoURL, _ := meta["video_url"].(string)
	var templateID string
	if action == ActionInfluencerMotion && requestSurface == influencerExploreSurfaceApp {
		// Persist a verified catalog match or a confirmed absence at acceptance.
		task.PrivateData.WorkCaptionSource = &model.InfluencerWorkCaptionSource{}
		if videoURL != "" {
			lookupCtx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
			match, lookupErr := findInfluencerExploreAppCaptionVideoMatch(lookupCtx, videoURL)
			cancel()
			if lookupErr != nil {
				// A later eligibility check can retry the exact lookup after an outage.
				task.PrivateData.WorkCaptionSource = nil
				common.SysError("failed to look up creation reference template")
			} else if match != nil && !match.Ambiguous {
				templateID = match.Item.ID
				task.PrivateData.WorkCaptionSource = &model.InfluencerWorkCaptionSource{
					TemplateID: templateID, VideoRef: match.VideoRef,
				}
			}
		}
	}
	task, replay, err := model.CommitInfluencerGenerationRequest(c.Request.Context(), task, requestID, payloadHash, c.GetInt("access_token_id"), influencerCLIWriteScope)
	if err != nil {
		writeInfluencerCLIRequestError(c, err)
		// A transport/commit failure may hide a durable acceptance. Keep tracked
		// media until its normal expiry; definitive rejections may discard it.
		retain := !errors.Is(err, model.ErrInfluencerRequestConflict) && !errors.Is(err, model.ErrInfluencerRequestExpired) && !errors.Is(err, model.ErrInfluencerRequestUnauthorized) && !errors.Is(err, model.ErrInfluencerRequestInvalid)
		c.Set("influencer_image_inputs_retained", retain)
		return retain
	}
	if !replay {
		service.TrackFirstVideoStart(task, "cli")
		if action == ActionInfluencerMotion {
			recordInfluencerMotionVideoReferences(c.Request.Context(), task.UserId, meta)
			recTraceID, _ := meta["rec_trace_id"].(string)
			if templateID == "" && videoURL != "" {
				if matched, ok, lookupErr := lookupInfluencerExploreVideoReference(c.Request.Context(), videoURL); lookupErr == nil && ok {
					templateID = matched.ID
				}
			}
			if recTraceID != "" || templateID != "" {
				recordInfluencerRemakeSubmitAttribution(c.Request.Context(), task.UserId, recTraceID, templateID, task.TaskID, requestSurface)
			}
			sourceImportID, _ := meta["source_import_id"].(string)
			if sourceImportID == "" && templateID == "" && !isTelemetryOptOutHeader(c.GetHeader("X-Telemetry-Opt-Out")) {
				durSec := 0
				if d, ok := meta["duration_sec"].(int); ok {
					durSec = d
				} else if d, ok := meta["duration_sec"].(float64); ok {
					durSec = int(d)
				}
				recordPrivateRemakeImportLink(c.Request.Context(), task.UserId, task.TaskID, videoURL, durSec)
			}
		}
		c.Set("influencer_image_inputs_retained", true)
		// A scheduled scanner also discovers this durable row after process failure.
		if _, _, err := service.EnqueueSystemTask(model.SystemTaskTypeGenerationQueue, nil); err != nil {
			common.SysError("generation scanner wakeup failed")
		}
	}
	if sourceImportID, _ := meta["source_import_id"].(string); sourceImportID != "" {
		researchImportTaskLink(task.UserId, sourceImportID, task.TaskID)
	}
	receipt := &model.InfluencerGenerationRequest{UserID: task.UserId, RequestID: requestID, TaskID: task.TaskID}
	writeInfluencerCLITask(c, task, receipt, replay)
	return !replay
}

func ownedInfluencerCLITask(c *gin.Context, taskID string) (*model.Task, bool) {
	task, exists, err := model.GetByTaskId(c.GetInt("id"), taskID)
	if err != nil {
		writeInfluencerTaskReadError(c, err, "creation records are temporarily unavailable")
		return nil, false
	}
	if !exists || task == nil || !task.ResultRetrievable() || (task.Action != ActionInfluencerSheet && task.Action != ActionInfluencerMotion && task.Action != ActionInfluencerUpscale) {
		influencerError(c, http.StatusNotFound, "task_not_found", "creation not found")
		return nil, false
	}
	return task, true
}

func influencerCLITaskKind(task *model.Task) string {
	if task.Action == ActionInfluencerUpscale {
		var meta struct {
			MediaType string `json:"media_type"`
		}
		_ = common.UnmarshalJsonStr(task.Properties.Input, &meta)
		if meta.MediaType == "video" {
			return "video_upscale"
		}
		return "image_upscale"
	}
	if task.Action == ActionInfluencerMotion {
		return "video"
	}
	meta, _ := parseInfluencerTaskMeta(task.Properties.Input)
	if meta.Kind == influencerTaskKindMultiView {
		return "multiview"
	}
	if meta.Kind == influencerTaskKindStyling {
		return "styling"
	}
	if meta.Kind == influencerTaskKindStyleExtract {
		return "style_extract"
	}
	return "character"
}

func influencerCLITaskStatus(task *model.Task) string {
	if task.PrivateData.ImageResultUnverified && task.Status != model.TaskStatusSuccess && task.Status != model.TaskStatusFailure {
		return "reconciling"
	}
	switch task.Status {
	case model.TaskStatusWaiting:
		return "waiting"
	case model.TaskStatusClaimed:
		return "submitting"
	case model.TaskStatusDispatching:
		if task.FailReason != "" {
			return "reconciling"
		}
		return "submitting"
	case model.TaskStatusNotStart, model.TaskStatusSubmitted, model.TaskStatusQueued:
		return "queued"
	case model.TaskStatusInProgress:
		return "running"
	case model.TaskStatusSuccess:
		return "succeeded"
	case model.TaskStatusFailure:
		return "failed"
	default:
		return "unknown"
	}
}

// Only product inputs are projected. Frozen media, provider data and routing stay private.
func influencerCLIProductInput(task *model.Task) map[string]any {
	var meta map[string]any
	_ = common.UnmarshalJsonStr(task.Properties.Input, &meta)
	result := map[string]any{}
	fields := []string{"tier", "selection", "brief", "parent_task_id"}
	if task.Action == ActionInfluencerUpscale {
		fields = []string{
			"media_type", "model", "source_task_id", "image_url", "image_urls", "video_url",
			"resolution", "resolution_limit", "output_format", "fps", "bitrate_level",
			"bitrate", "scene", "enhance_style",
		}
	} else if task.Action == ActionInfluencerMotion {
		fields = []string{"mode", "prompt", "resolution", "duration_sec"}
		if value, ok := meta["size"]; ok {
			result["aspect_ratio"] = value
		}
		if sourceID, ok := meta["source_task_id"].(string); ok && sourceID != "" {
			result["character_task_id"] = sourceID
		}
	} else {
		if value, ok := meta["image_url"]; ok && influencerCLITaskKind(task) != "multiview" {
			result["image_url"] = value
		}
		for _, field := range []string{"mode", "model", "model_version", "view_mode", "aspect_ratio", "framing", "resolution", "identity_lock", "reference_images", "subject_images", "references", "preset_id", "dimension", "source_kind", "source_time_sec"} {
			if value, ok := meta[field]; ok {
				result[field] = value
			}
		}
		if _, hasAspect := result["aspect_ratio"]; !hasAspect && influencerCLITaskKind(task) == "style_extract" {
			if value, ok := meta["size"]; ok {
				result["aspect_ratio"] = value
			}
		}
		if value, ok := meta["user_prompt"].(string); ok && value != "" {
			result["prompt"] = value
		}
	}
	for _, field := range fields {
		if value, ok := meta[field]; ok {
			result[field] = value
		}
	}
	return result
}

func influencerCLIArtifacts(task *model.Task) ([]dto.TaskArtifactDto, error) {
	return influencerCLIArtifactsWithOptions(task, true)
}

func influencerCLIArtifactsForList(task *model.Task) ([]dto.TaskArtifactDto, error) {
	return influencerCLIArtifactsWithOptions(task, false)
}

func influencerCLIArtifactsWithOptions(task *model.Task, probeStoredMime bool) ([]dto.TaskArtifactDto, error) {
	if task.Status != model.TaskStatusSuccess {
		return []dto.TaskArtifactDto{}, nil
	}
	items, legacyVideoURL, err := resolveTaskArtifactsWithOptions(task, probeStoredMime)
	if err != nil {
		return nil, err
	}
	if legacyVideoURL != "" {
		items = append(items, dto.TaskArtifactDto{Key: "video", Type: "video", MimeType: "video/mp4", ContentURL: legacyVideoURL})
	}
	if items == nil {
		items = []dto.TaskArtifactDto{}
	}
	return items, nil
}

func projectInfluencerCLITask(task *model.Task, receipt *model.InfluencerGenerationRequest) (gin.H, error) {
	artifacts, err := influencerCLIArtifacts(task)
	if err != nil {
		return nil, err
	}
	return projectInfluencerCLITaskWithArtifacts(task, receipt, artifacts), nil
}

func projectInfluencerCLITaskForList(task *model.Task, receipt *model.InfluencerGenerationRequest, preloadedArtifacts []dto.TaskArtifactDto) (gin.H, error) {
	artifacts := preloadedArtifacts
	if artifacts == nil {
		var err error
		artifacts, err = influencerCLIArtifactsForList(task)
		if err != nil {
			return nil, err
		}
	}
	return projectInfluencerCLITaskWithArtifacts(task, receipt, artifacts), nil
}

func projectInfluencerCLITaskWithArtifacts(task *model.Task, receipt *model.InfluencerGenerationRequest, artifacts []dto.TaskArtifactDto) gin.H {
	if artifacts == nil {
		artifacts = []dto.TaskArtifactDto{}
	}
	artifactStatus := "pending"
	if task.Status == model.TaskStatusFailure || task.Status == model.TaskStatusSuccess {
		artifactStatus = "unavailable"
	}
	if task.Status == model.TaskStatusSuccess && len(artifacts) > 0 {
		artifactStatus = "ready"
	}
	expiresAt := int64(0)
	requestID := ""
	if receipt != nil {
		requestID = receipt.RequestID
		expiresAt = receipt.RecoveryExpiresAt
	}
	if (task.Status == model.TaskStatusFailure || task.Status == model.TaskStatusSuccess) && expiresAt == 0 && task.FinishTime > 0 {
		expiresAt = task.FinishTime + int64(7*24*time.Hour/time.Second)
	}
	failReason := task.FailReason
	if task.Status == model.TaskStatusSuccess && taskFailReasonIsLegacyResultURL(failReason) {
		failReason = ""
	}
	result := gin.H{"request_id": requestID, "task_id": task.TaskID, "kind": influencerCLITaskKind(task), "status": influencerCLITaskStatus(task), "raw_status": task.Status, "fail_reason": common.MaskSensitiveInfo(failReason), "artifact_status": artifactStatus, "input": influencerCLIProductInput(task), "recovery_expires_at": expiresAt, "created_at": task.SubmitTime, "finished_at": task.FinishTime, "artifacts": artifacts}
	result["result_unverified"] = task.PrivateData.ImageResultUnverified
	if pu := task.PrivateData.PostUpscale; pu != nil {
		if task.Status == model.TaskStatusInProgress &&
			(pu.State == model.PostUpscaleStateStage2Queued ||
				pu.State == model.PostUpscaleStateStage2Submitting ||
				pu.State == model.PostUpscaleStateStage2Polling ||
				pu.State == model.PostUpscaleStateStage2Finalizing ||
				pu.State == model.PostUpscaleStateDegrading720p) {
			result["stage"] = "upscaling"
		}
		if task.Status == model.TaskStatusSuccess && pu.DeliveredResolution != "" {
			result["delivered_resolution"] = pu.DeliveredResolution
		}
		if task.Status == model.TaskStatusSuccess && pu.State == model.PostUpscaleStateDegraded720p {
			result["resolution_degraded"] = true
		}
	}
	if meta, ok := parseInfluencerTaskMeta(task.Properties.Input); ok && meta.Parent != "" {
		result["parent_task_id"] = meta.Parent
	}
	if task.Quota > 0 {
		result["raw_quota"] = task.Quota
		result["credits"] = float64(task.Quota) / 50000
		result["quota_status"] = "recorded"
		if task.Status == model.TaskStatusFailure || task.PrivateData.ImageResultUnverified {
			result["quota_status"] = "reconciling"
		}
	}
	return result
}

func isClientContextCanceled(c *gin.Context, err error) bool {
	if errors.Is(err, context.Canceled) {
		return true
	}
	return c != nil && c.Request != nil && errors.Is(c.Request.Context().Err(), context.Canceled)
}

func writeInfluencerTaskReadError(c *gin.Context, err error, message string) {
	if isClientContextCanceled(c, err) {
		influencerError(c, http.StatusRequestTimeout, "request_cancelled", "request was canceled")
		return
	}
	influencerError(c, http.StatusServiceUnavailable, "task_read_unavailable", message)
}

func influencerCLITaskReceipt(c *gin.Context, task *model.Task) (*model.InfluencerGenerationRequest, bool) {
	var receipt model.InfluencerGenerationRequest
	err := model.DB.WithContext(c.Request.Context()).Where("user_id = ? AND task_id = ?", task.UserId, task.TaskID).First(&receipt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, true
	}
	if err != nil {
		writeInfluencerTaskReadError(c, err, "creation records are temporarily unavailable")
		return nil, false
	}
	return &receipt, true
}

func influencerCLITaskReceipts(c *gin.Context, userID int, taskIDs []string) (map[string]*model.InfluencerGenerationRequest, bool) {
	uniqueIDs := make([]string, 0, len(taskIDs))
	seen := make(map[string]struct{}, len(taskIDs))
	for _, taskID := range taskIDs {
		if taskID == "" {
			continue
		}
		if _, exists := seen[taskID]; exists {
			continue
		}
		seen[taskID] = struct{}{}
		uniqueIDs = append(uniqueIDs, taskID)
	}
	result := make(map[string]*model.InfluencerGenerationRequest, len(uniqueIDs))
	if len(uniqueIDs) == 0 {
		return result, true
	}
	var rows []*model.InfluencerGenerationRequest
	if err := model.DB.WithContext(c.Request.Context()).Where("user_id = ? AND task_id IN ?", userID, uniqueIDs).Find(&rows).Error; err != nil {
		writeInfluencerTaskReadError(c, err, "creation records are temporarily unavailable")
		return nil, false
	}
	for _, row := range rows {
		if row != nil && row.TaskID != "" {
			result[row.TaskID] = row
		}
	}
	return result, true
}

func writeInfluencerCLITask(c *gin.Context, task *model.Task, receipt *model.InfluencerGenerationRequest, replay bool) {
	if receipt == nil {
		var ok bool
		receipt, ok = influencerCLITaskReceipt(c, task)
		if !ok {
			return
		}
	}
	data, err := projectInfluencerCLITask(task, receipt)
	if err != nil {
		operationID := ""
		if receipt != nil {
			operationID = receipt.RequestID
		}
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "artifact_projection_unavailable", "message": "creation is recorded but its artifacts are temporarily unavailable", "operation_id": operationID, "task_id": task.TaskID})
		return
	}
	data["replayed"] = replay
	c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
}

func GetInfluencerCLIRequest(c *gin.Context) {
	receipt, err := model.GetInfluencerGenerationRequest(c.Request.Context(), c.GetInt("id"), c.Param("request_id"))
	if err != nil {
		if errors.Is(err, model.ErrInfluencerRequestExpired) && receipt != nil {
			c.JSON(http.StatusGone, gin.H{"success": false, "code": "creation_request_expired", "message": "the accepted request is outside its recovery period; this identifier cannot create another task", "operation_id": receipt.RequestID, "task_id": receipt.TaskID})
		} else {
			writeInfluencerCLIRequestError(c, err)
		}
		return
	}
	if task, ok := ownedInfluencerCLITask(c, receipt.TaskID); ok {
		writeInfluencerCLITask(c, task, receipt, true)
	}
}

func GetInfluencerCLITask(c *gin.Context) {
	if task, ok := ownedInfluencerCLITask(c, c.Param("task_id")); ok {
		writeInfluencerCLITask(c, task, nil, false)
	}
}

func GetInfluencerCLIArtifacts(c *gin.Context) {
	GetInfluencerCLITask(c)
}

func influencerCLIOriginalCharacter(task *model.Task) bool {
	meta, valid := parseInfluencerTaskMeta(task.Properties.Input)
	return task.Action == ActionInfluencerSheet && task.Status == model.TaskStatusSuccess && valid && meta.Kind != influencerTaskKindMultiView && meta.Kind != influencerTaskKindStyling && meta.Kind != influencerTaskKindStyleExtract && (meta.ImageMode == "" || meta.ImageMode == "text" || meta.ImageMode == "reference") && (meta.Tier == "" || influencer.ValidTier(meta.Tier)) && task.ResultRetrievable()
}

func GetInfluencerCLICharacter(c *gin.Context) {
	task, ok := ownedInfluencerCLITask(c, c.Param("task_id"))
	if !ok {
		return
	}
	if !influencerCLIOriginalCharacter(task) {
		influencerError(c, http.StatusNotFound, "character_not_found", "a completed original character was not found")
		return
	}
	artifacts, err := influencerCLIArtifacts(task)
	if err != nil {
		influencerError(c, http.StatusServiceUnavailable, "artifact_projection_unavailable", "character artifacts are temporarily unavailable")
		return
	}
	if !influencerCLIHasArtifact(artifacts, "image") {
		influencerError(c, http.StatusNotFound, "character_not_found", "character has no reusable image")
		return
	}
	receipt, ok := influencerCLITaskReceipt(c, task)
	if !ok {
		return
	}
	data := projectInfluencerCLITaskWithArtifacts(task, receipt, artifacts)
	// Filtering persisted metadata in Go keeps legacy rows and all supported DBs compatible.
	var candidates []*model.Task
	if err := model.DB.WithContext(c.Request.Context()).Where("user_id = ? AND action = ?", c.GetInt("id"), ActionInfluencerSheet).Order("id DESC").Find(&candidates).Error; err != nil {
		writeInfluencerTaskReadError(c, err, "character relations are temporarily unavailable")
		return
	}
	matchingChildren := make([]*model.Task, 0)
	childTaskIDs := make([]string, 0)
	for _, candidate := range candidates {
		meta, valid := parseInfluencerTaskMeta(candidate.Properties.Input)
		if !valid || meta.Kind != influencerTaskKindMultiView || meta.Parent != task.TaskID || !candidate.ResultRetrievable() {
			continue
		}
		matchingChildren = append(matchingChildren, candidate)
		childTaskIDs = append(childTaskIDs, candidate.TaskID)
	}
	childReceipts, ok := influencerCLITaskReceipts(c, c.GetInt("id"), childTaskIDs)
	if !ok {
		return
	}
	children := make([]gin.H, 0, len(matchingChildren))
	for _, candidate := range matchingChildren {
		child, err := projectInfluencerCLITaskForList(candidate, childReceipts[candidate.TaskID], nil)
		if err != nil {
			influencerError(c, http.StatusServiceUnavailable, "artifact_projection_unavailable", "character relations are temporarily unavailable")
			return
		}
		children = append(children, child)
	}
	data["multiviews"] = children
	c.JSON(http.StatusOK, gin.H{"success": true, "data": data})
}

func influencerCLIHasArtifact(artifacts []dto.TaskArtifactDto, kind string) bool {
	for _, artifact := range artifacts {
		if artifact.Type == kind && artifact.ContentURL != "" {
			return true
		}
	}
	return false
}

func GetInfluencerCLICharacters(c *gin.Context) { listInfluencerCLITasks(c, true) }
func GetInfluencerCLITasks(c *gin.Context)      { listInfluencerCLITasks(c, false) }

func listInfluencerCLITasks(c *gin.Context, charactersOnly bool) {
	page, pageSize := 1, 20
	var err error
	if c.Query("page") != "" {
		page, err = strconv.Atoi(c.Query("page"))
	}
	if err != nil || page < 1 || page > 1000000 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "page must be a positive integer")
		return
	}
	if c.Query("page_size") != "" {
		pageSize, err = strconv.Atoi(c.Query("page_size"))
	}
	if err != nil || pageSize < 1 || pageSize > 100 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "page_size must be between 1 and 100")
		return
	}
	kind, status := c.Query("kind"), c.Query("status")
	if kind != "" && !slices.Contains([]string{"character", "multiview", "styling", "style_extract", "video", "image_upscale", "video_upscale"}, kind) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid creation kind")
		return
	}
	if status != "" && !slices.Contains([]string{"waiting", "submitting", "reconciling", "queued", "running", "succeeded", "failed", "unknown"}, status) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid creation status")
		return
	}
	userID := c.GetInt("id")
	query := model.DB.WithContext(c.Request.Context()).Where("user_id = ? AND action IN ?", userID, []string{ActionInfluencerSheet, ActionInfluencerMotion, ActionInfluencerUpscale})
	if charactersOnly {
		query = query.Where("action = ? AND status = ?", ActionInfluencerSheet, model.TaskStatusSuccess)
	}
	var candidates []*model.Task
	if err := query.Order("id DESC").Find(&candidates).Error; err != nil {
		writeInfluencerTaskReadError(c, err, "creation records are temporarily unavailable")
		return
	}
	pageTasks := make([]*model.Task, 0, min(pageSize, len(candidates)))
	pageTaskIDs := make([]string, 0, min(pageSize, len(candidates)))
	var pageArtifacts [][]dto.TaskArtifactDto
	if charactersOnly {
		pageArtifacts = make([][]dto.TaskArtifactDto, 0, min(pageSize, len(candidates)))
	}
	total := 0
	for _, task := range candidates {
		if !task.ResultRetrievable() || (charactersOnly && !influencerCLIOriginalCharacter(task)) || (kind != "" && influencerCLITaskKind(task) != kind) || (status != "" && influencerCLITaskStatus(task) != status) {
			continue
		}
		var preloaded []dto.TaskArtifactDto
		if charactersOnly {
			artifacts, err := influencerCLIArtifactsForList(task)
			if err != nil {
				influencerError(c, http.StatusServiceUnavailable, "artifact_projection_unavailable", "character artifacts are temporarily unavailable")
				return
			}
			if !influencerCLIHasArtifact(artifacts, "image") {
				continue
			}
			preloaded = artifacts
		}
		total++
		if total <= (page-1)*pageSize || len(pageTasks) >= pageSize {
			continue
		}
		pageTasks = append(pageTasks, task)
		pageTaskIDs = append(pageTaskIDs, task.TaskID)
		if charactersOnly {
			pageArtifacts = append(pageArtifacts, preloaded)
		}
	}
	receipts, ok := influencerCLITaskReceipts(c, userID, pageTaskIDs)
	if !ok {
		return
	}
	items := make([]gin.H, 0, len(pageTasks))
	for i, task := range pageTasks {
		var preloaded []dto.TaskArtifactDto
		if charactersOnly {
			preloaded = pageArtifacts[i]
		}
		item, err := projectInfluencerCLITaskForList(task, receipts[task.TaskID], preloaded)
		if err != nil {
			influencerError(c, http.StatusServiceUnavailable, "artifact_projection_unavailable", "creation artifacts are temporarily unavailable")
			return
		}
		items = append(items, item)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"items": items, "total": total, "page": page, "page_size": pageSize}})
}

func GetInfluencerCLIOptions(c *gin.Context) {
	surface, ok := resolveInfluencerRequestSurface(c, c.Query("surface"))
	if !ok {
		return
	}
	surfacePolicy := service.GetInfluencerSurfacePolicy(surface)
	groupRatios := influencerQuoteGroupRatios(c)
	imageAvailable := influencerCLIImageRouteAvailable(c, false)
	referenceAvailable := influencerCLIImageRouteAvailable(c, true)
	models, anyNewTextAvailable, anyNewRefAvailable := resolveInfluencerCLIOptionsModels(c, imageAvailable, referenceAvailable, surface, groupRatios)
	stylingAvailable, stylingOptions := resolveInfluencerCLIStylingOptions(c, surface, groupRatios)
	styleExtractAvailable, styleExtractOptions := resolveInfluencerCLIStyleExtractOptions(c, surface, groupRatios)
	imageUpscaleAvailable, videoUpscaleAvailable, upscaleOptions := resolveInfluencerCLIUpscaleOptionsForSurface(c, surface)
	video := map[string]any{}
	for resolution := range influencerMotionGroups {
		plan := resolveInfluencerVideoExecutionPlan(c, resolution, influencerMotionKind, surface)
		available := plan.Available
		resEntry := gin.H{"aspect_ratios": influencerMotionOutputRatios[resolution], "available": available}
		if available {
			if quote := sanitizeInfluencerOptionsQuote(model.ResolveModelBillingQuoteForGroup(plan.RouteModel, plan.BillingGroup, groupRatios), true); quote != nil {
				resEntry["billing_quote"] = quote
			}
		}
		recreatePlan := resolveInfluencerVideoExecutionPlan(c, resolution, influencerMotionModeRecreate, surface)
		recreateAvailable := recreatePlan.Available
		resEntry["recreate_available"] = recreateAvailable
		if recreateAvailable {
			if quote := sanitizeInfluencerOptionsQuote(model.ResolveModelBillingQuoteForGroup(recreatePlan.RouteModel, recreatePlan.BillingGroup, groupRatios), true); quote != nil {
				resEntry["recreate_billing_quote"] = quote
			}
		}
		video[resolution] = resEntry
	}
	defaultsPayload := gin.H{"tier": "normal", "mode": "motion", "resolution": influencerMotionDefaultResolution, "aspect_ratio": "9:16", "wait_timeout_seconds": 600}
	videoPayload := gin.H{"modes": []string{"motion", "replace"}, "resolutions": video, "min_seconds": surfacePolicy.VideoMinInputSeconds, "max_seconds": 30, "min_images": 1, "max_images": influencerMotionMaxImages, "max_prompt_characters": 4000, "preserves_reference_audio": true, "server_inspects_media": true, "supports_image_tags": true, "max_image_tag_characters": influencerMotionMaxTagLen}
	if surface == service.InfluencerSurfaceApp || surface == service.InfluencerSurfaceWeb {
		const tierResolution = "720p"
		qualityTiers := map[string]any{}
		for _, tier := range []string{service.InfluencerVideoQualityTierFast, service.InfluencerVideoQualityTierPro} {
			plan := resolveInfluencerVideoExecutionPlanForTier(c, tierResolution, influencerMotionKind, tier, surface)
			maxImages := influencerMotionMaxImages
			if plan.RouteModel == service.InfluencerVideoModelSeedance26Flash {
				maxImages = 10
			}
			tierEntry := gin.H{"resolution": tierResolution, "available": plan.Available, "max_images": maxImages}
			if plan.Available {
				if quote := sanitizeInfluencerOptionsQuote(model.ResolveModelBillingQuoteForGroup(plan.RouteModel, plan.BillingGroup, groupRatios), true); quote != nil {
					tierEntry["billing_quote"] = quote
				}
			}
			recreatePlan := resolveInfluencerVideoExecutionPlanForTier(c, tierResolution, influencerMotionModeRecreate, tier, surface)
			recreateAvailable := recreatePlan.Available
			tierEntry["recreate_available"] = recreateAvailable
			if recreateAvailable {
				if quote := sanitizeInfluencerOptionsQuote(model.ResolveModelBillingQuoteForGroup(recreatePlan.RouteModel, recreatePlan.BillingGroup, groupRatios), true); quote != nil {
					tierEntry["recreate_billing_quote"] = quote
				}
			}
			qualityTiers[tier] = tierEntry
		}
		defaultsPayload["quality_tier"] = service.InfluencerVideoQualityTierFast
		videoPayload["default_quality_tier"] = service.InfluencerVideoQualityTierFast
		videoPayload["quality_tiers"] = qualityTiers
	}
	optionsData := gin.H{
		"version": 1, "taxonomy": influencer.Taxonomy(), "taxonomy_etag": influencer.ETag(),
		"defaults":         defaultsPayload,
		"creation_enabled": service.IsInfluencerSurfaceWriteEnabled(surface),
		"availability":     gin.H{"character": imageAvailable || anyNewTextAvailable, "reference_image": referenceAvailable || anyNewRefAvailable, "multiview": referenceAvailable, "styling": stylingAvailable, "style_extract": styleExtractAvailable, "image_upscale": imageUpscaleAvailable, "video_upscale": videoUpscaleAvailable},
		"character": gin.H{
			"types":                surfacePolicy.AllowedCharacterTypes,
			"default_model":        influencerDefaultDesignImageModel,
			"aspect_ratio":         "16:9",
			"aspect_ratios":        []string{"16:9", "3:4", "9:16", "1:1", "3:2", "4:3"},
			"max_brief_characters": 4000,
			"view_modes":           influencer.IdentityViewModes,
			"default_view_mode":    influencer.IdentityViewModeDualSheet,
			"reference_slots":      influencer.IdentityReferenceSlots,
			"max_reference_images": 4,
			"framings":             []string{"closeup", "half_body", "full_body"},
			"models":               models,
		},
		"styling":       stylingOptions,
		"style_extract": styleExtractOptions,
		"video":         videoPayload,
		"upscale":       upscaleOptions,
		"media":         gin.H{"reference_image_max_bytes": 5 * 1024 * 1024, "reference_image_mime_types": []string{"image/jpeg", "image/png", "image/webp"}, "video_containers": []string{"mp4", "mov"}, "video_codecs": []string{"h264", "hevc"}, "min_dimension": 300, "max_dimension": 6000, "min_pixels": 407696, "max_pixels": 8295044, "min_fps": 24, "max_fps": 60, "min_aspect_ratio": 0.4, "max_aspect_ratio": 2.5},
	}
	if surface == service.InfluencerSurfaceApp {
		optionsData["referral"] = buildAppReferralOptionsCapability(c.Request.Context())
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": optionsData})
}

// PostInfluencerCLIVideoInspect checks an owner-controlled or public catalog
// reference video via PAT auth without creating a task or charging quota.
func PostInfluencerCLIVideoInspect(c *gin.Context) {
	userID := c.GetInt("id")
	if userID <= 0 {
		influencerError(c, http.StatusUnauthorized, "unauthorized", "unauthorized")
		return
	}
	var req struct {
		Mode        string `json:"mode"`
		VideoURL    string `json:"video_url"`
		VideoTaskID string `json:"video_task_id"`
		Surface     string `json:"surface,omitempty"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8192)
	if !decodeInfluencerCLIRequest(c, &req, "mode", "video_url", "video_task_id", "surface") {
		return
	}
	surface, ok := resolveInfluencerRequestSurface(c, req.Surface)
	if !ok {
		return
	}
	minVideoSeconds := service.GetInfluencerSurfacePolicy(surface).VideoMinInputSeconds
	req.Mode = strings.TrimSpace(req.Mode)
	if req.Mode == "" {
		req.Mode = "motion"
	}
	req.VideoURL = strings.TrimSpace(req.VideoURL)
	req.VideoTaskID = strings.TrimSpace(req.VideoTaskID)
	if _, err := service.GetInfluencerVideoInputRules(req.Mode); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if (req.VideoURL == "") == (req.VideoTaskID == "") {
		influencerError(c, http.StatusBadRequest, "invalid_request", "provide exactly one of video_url or video_task_id")
		return
	}
	videoURL := req.VideoURL
	if req.VideoTaskID != "" {
		video, ok := ownedInfluencerCLITask(c, req.VideoTaskID)
		if !ok {
			return
		}
		if video.Action != ActionInfluencerMotion {
			influencerError(c, http.StatusBadRequest, "invalid_source_video", "video_task_id must reference a completed influencer video")
			return
		}
		var available bool
		videoURL, available = influencerCLIArtifactURL(c, video, "video")
		if !available {
			return
		}
	}
	if !isInfluencerMediaURL(videoURL) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "reference video URL is invalid")
		return
	}
	inspectionURL, ok := resolveInfluencerVideoReferenceSource(c, videoURL, userID)
	if !ok {
		return
	}
	metadata, err := influencerVideoReferenceInspector(c.Request.Context(), inspectionURL, req.Mode)
	if err != nil {
		influencerError(c, service.InfluencerVideoInspectionStatus(err), "reference_video_invalid", err.Error())
		return
	}
	// CLI motion enforces a 4-second minimum on the source clip; mirror it here so
	// inspect does not pass a 2-3.99s clip that POST /videos would reject.
	if req.Mode != influencerMotionModeRecreate && (metadata.Duration < minVideoSeconds || (metadata.VideoDuration != 0 && metadata.VideoDuration < minVideoSeconds)) {
		influencerError(c, http.StatusBadRequest, "reference_video_invalid", fmt.Sprintf("reference video must be between %.0f and 30 seconds, including its actual visual duration", minVideoSeconds))
		return
	}
	common.ApiSuccess(c, metadata)
}
