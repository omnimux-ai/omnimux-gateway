package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	pluginruntime "github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/pkg/storage"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/referencetemplates"

	"github.com/gin-gonic/gin"
)

// fork: influencer motion video — the workbench's video surface. The handler
// validates the form, picks the price tier group from the resolution, cuts the
// reference clip's sound into a reference audio, rewrites the body to the
// canonical video submit shape and re-enters the native task chain, so billing,
// queueing and the result proxy stay native.

// ActionInfluencerMotion marks video tasks submitted from the workbench.
const ActionInfluencerMotion = constant.TaskActionInfluencerMotion

const (
	influencerMotionModel             = "seedance-2-5"
	influencerMotionDefaultResolution = "720p"
	influencerMotionAspectRatio       = "9:16"
	// Web motion output floor is 5s (Seedance 2.5 plus lines accept 5-30 whole
	// seconds). CLI motion keeps a 4s floor on the input clip duration and
	// bills/renders at the 5s output floor; replace and recreate require 5-30s.
	influencerMotionMinSeconds   = 5
	influencerMotionCLIMinInput  = 4
	influencerMotionMaxSeconds   = 30
	influencerMotionMaxPromptLen = 4000
	influencerMotionMaxImages    = 30
	influencerMotionMaxTagLen    = 20
	influencerMotionKind         = "motion"
	// fork: viral recreation — the reference clip is decomposition material only and
	// never enters the submit body; the caller sends images plus a compiled prompt.
	influencerMotionModeRecreate = "recreate"
	// The tier group travels in the X-Omnimux-Group header on this route and is
	// also written into the request body for the native chain. It must not be
	// forwarded to the provider: some upstreams reject an unknown top-level
	// "group" field with "Unsupported request field".
	influencerMotionGroupField = "group"
)

// influencerMotionGroups maps the output resolution to the price tier group the
// upstream line is bound to. A request always carries one of these groups.
var influencerMotionGroups = map[string]string{
	"480p":  "seedance-2-5-480p-plus",
	"720p":  "seedance-2-5-720p-plus",
	"1080p": "seedance-2-5-1080p-plus",
}

func influencerVideoGroupHasChannel(c *gin.Context, modelName, group string) bool {
	if model.DB == nil || strings.TrimSpace(modelName) == "" || strings.TrimSpace(group) == "" {
		return false
	}
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	var bindings []model.Ability
	if err := model.DB.WithContext(ctx).Where(&model.Ability{Model: modelName, Group: group, Enabled: true}).Find(&bindings).Error; err != nil || len(bindings) == 0 {
		return false
	}
	ids := make([]int, 0, len(bindings))
	for _, binding := range bindings {
		if !slices.Contains(ids, binding.ChannelId) {
			ids = append(ids, binding.ChannelId)
		}
	}
	var count int64
	if err := model.DB.WithContext(ctx).Model(&model.Channel{}).Where("id IN ? AND status = ?", ids, common.ChannelStatusEnabled).Count(&count).Error; err != nil {
		return false
	}
	return count > 0
}

func resolveInfluencerVideoPrivateRouteGroupForTier(c *gin.Context, resolution, mode, qualityTier string, surface service.InfluencerSurface, requireReferenceVideo bool) (string, bool) {
	routeModel := service.ResolveInfluencerVideoModelForTier(resolution, qualityTier, surface)
	for _, candidate := range service.ResolveInfluencerVideoPrivateGroupsForTier(resolution, mode, qualityTier, surface) {
		if !service.CanRouteInfluencerPrivateGroup(candidate) {
			continue
		}
		if c != nil && c.Request != nil {
			if influencerCLIVideoRouteAvailable(c, routeModel, candidate, resolution, requireReferenceVideo) {
				return candidate, true
			}
			continue
		}
		if influencerVideoGroupHasChannel(nil, routeModel, candidate) {
			return candidate, true
		}
	}
	return "", false
}

func resolveInfluencerVideoPrivateRouteGroup(c *gin.Context, resolution, mode string, surface service.InfluencerSurface, requireReferenceVideo bool) (string, bool) {
	return resolveInfluencerVideoPrivateRouteGroupForTier(c, resolution, mode, "", surface, requireReferenceVideo)
}

func resolveInfluencerVideoRouteGroupForTier(c *gin.Context, resolution, mode, qualityTier string, surface service.InfluencerSurface, requireReferenceVideo bool) string {
	if privGroup, ok := resolveInfluencerVideoPrivateRouteGroupForTier(c, resolution, mode, qualityTier, surface, requireReferenceVideo); ok {
		return privGroup
	}
	return service.ResolveInfluencerVideoFallbackGroupForTier(resolution, qualityTier, surface)
}

func resolveInfluencerVideoRouteGroup(c *gin.Context, resolution, mode string, surface service.InfluencerSurface, requireReferenceVideo bool) string {
	return resolveInfluencerVideoRouteGroupForTier(c, resolution, mode, "", surface, requireReferenceVideo)
}

func resolveInfluencerVideoQuoteGroupForTier(c *gin.Context, resolution, mode, qualityTier string, surface service.InfluencerSurface) string {
	if privGroup, ok := resolveInfluencerVideoPrivateRouteGroupForTier(c, resolution, mode, qualityTier, surface, mode != influencerMotionModeRecreate); ok {
		return privGroup
	}
	return service.ResolveInfluencerVideoFallbackGroupForTier(resolution, qualityTier, surface)
}

func resolveInfluencerVideoQuoteGroup(c *gin.Context, resolution, mode string, surface service.InfluencerSurface) string {
	return resolveInfluencerVideoQuoteGroupForTier(c, resolution, mode, "", surface)
}

// influencerMotionOutputRatios is the output framing supported per resolution
// tier on the bound Seedance 2.5 plus lines.
var influencerMotionOutputRatios = map[string][]string{
	"480p":  {"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
	"720p":  {"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
	"1080p": {"16:9", "9:16", "1:1", "4:3", "3:4", "21:9"},
}

// influencerMotionPrompts frames the user's instruction for each mode. Motion
// uses image 1 as its subject; object swap lets the video model assign image roles.
//
// fork: each framing carries three things the bare instruction left implicit.
// The motion framing locks identity to image 1 while following reference video 1
// for movement, gestures, timing and camera movement, and lightly adapting
// unspecified styling and setting elements positively, because the video
// endpoints only document negative phrasing for subtitles and audio.
// subtitles and audio. influencerMotionScene must hold for any clip, so it
// names no clip-specific objects (windows, seats, ...) and states principles
// instead: the structure of the shot and every object around the person stay
// as they are, because those objects usually carry the clip's joke or hook,
// and only surface design varies. Light and time of day stay too, and nothing
// new may compete with the character for attention. Asking for "a different
// place" with new lighting and window views made the engine drop the props
// that carried the joke and invent sunsets and onlookers. Edit trigger words
// (replace/modify/change/add/remove/delete/edit) stay out of motion framings,
// since the upstream treats them as a video edit that locks the source frames.
// The replace framing preserves everything outside the chosen edit targets.
// No framing ships a separate audio reference: the frozen video input carries
// its own track, so every framing must state the sound contract explicitly.
const influencerMotionScene = "The setting is a lightly redesigned version of the place in reference video 1, so a viewer instantly recognises the same situation. Keep the same type of location, the same spatial layout, the same shot size, camera angle and camera height, the same light direction, brightness and time of day, and every object around the person in the same number, position, size and distance, above all anything the person touches, leans on, is squeezed or blocked by, or is framed by, because those objects carry the joke or hook of the clip. If other people appear in the background, keep the same number of them in the same places doing the same things, with different faces, hair and clothes. Vary only surface design: colours, materials, fabric patterns, finishes and small decorative details, so the place reads as a different instance of the same setting. For a plain or gradient backdrop with no complex props, preserve a closely related colour family, temperature and lighting mood from reference video 1 while subtly varying gradient depth and surface texture. Keep the set free of any people, objects, light sources or scenery beyond those in reference video 1, so the main character stays the only focal point. No captions, on-screen text, logos or watermarks."

// influencerMotionAudioRule keeps the generated sound anchored to the frozen
// reference. No separate audio reference is submitted: the provider video input
// already carries its own audio track, so the instruction alone defines the
// audio contract for every motion framing. It avoids upstream edit trigger
// words so the source frames stay unlocked.
const influencerMotionAudioRule = " Keep the audio consistent with reference video 1: preserve its original sound and its synchronisation with the picture exactly, and keep every sound as it is."

var influencerMotionPrompts = map[string]string{
	"motion":  "Reference image 1 defines the main character's identity, facial appearance, and default hairstyle. For the character's identity, face, facial appearance, and default hairstyle, follow reference image 1 rather than reference video 1; follow the full-body movement, gestures, timing and camera movement of reference video 1 in the same order. " + influencerMotionScene + " Keep the person's face, bone structure, natural skin tone, facial appearance, body proportions, and—unless another reference image or explicit instruction specifies a hairstyle—full hairstyle (silhouette, length, bangs, layering, hair colour and texture) consistent with reference image 1. Unless another reference image or explicit instruction specifies styling, lightly adapt outfit, footwear, and overall visual mood from reference video 1 instead of copying clothing or plain studio backdrops from reference image 1. Natural fabric movement, believable weight and contact, sharp focus on the subject." + influencerMotionAudioRule,
	"replace": "编辑视频1。综合全部参考图片的核心内容及其与原片的语义、功能和交互关系，自主确定合理的替换目标与范围。图片顺序不预设用途，用户补充的明确意图优先。\n\n参考图片定义替换后目标的完整外观与可辨识特征；原视频定义事件进程、动作时序、空间关系和镜头组织。按确定的对应关系完整实现替换，消除与参考目标冲突的原有特征，不引入图片中无关内容。\n\n只修改完成替换所必需的部分，其余画面与原音沿用原片。在保持目标定义的前提下，允许自然融合所需的透视、遮挡、接触、光影和运动响应调整，保持原有交互逻辑与全片连续性。\n\n多张图片可互补同一目标或分别对应不同目标，对应关系贯穿全片稳定一致；不重复增添或混合冲突形象，缺乏合理对应的内容不强行加入。\n\n声音与参考视频1保持一致：保留视频1原音及其与画面的同步，不新增、不替换、不重写任何声音。",
}

// influencerCharacterMotionPrompt adapts the primary reference without guessing uploaded species.
func influencerCharacterMotionPrompt(mode, characterType string) string {
	if mode == "replace" {
		return influencerMotionPrompts[mode]
	}
	if characterType == "human" {
		return influencerMotionPrompts[mode]
	}
	if characterType == "cat" || characterType == "dog" {
		subject := "the anthropomorphic " + characterType + " from reference image 1"
		identity := " Keep the same " + characterType + " identity, animal face, muzzle, ears, fur colour and markings, tail, paws and upright two-legged body as reference image 1. Unless another reference image or explicit instruction specifies styling, lightly adapt outfit, footwear, and overall visual mood from reference video 1 instead of copying clothing or plain backdrops from reference image 1. Adapt the gestures to its paws and preserve its animal anatomy rather than turning it into a human or a four-legged pet. Use believable fur and fabric movement, weight and grounded contact."
		return "Animate " + subject + ". Follow the body movement, gestures, timing and camera movement of reference video 1 in the same order. " + influencerMotionScene + identity + influencerMotionAudioRule
	}
	return "Animate the character from reference image 1. For the character's identity, face, facial appearance, and default hairstyle, follow reference image 1 rather than reference video 1; follow the movement, gestures, timing and camera movement of reference video 1 in the same order. " + influencerMotionScene + " Preserve the character's existing identity, species, facial appearance, body structure, colours, and—unless another reference image or explicit instruction specifies a hairstyle—full hairstyle from reference image 1. Unless another reference image or explicit instruction specifies styling, lightly adapt outfit, footwear, and overall visual mood from reference video 1 instead of copying clothing or plain backdrops from reference image 1; adapt the movement to that structure rather than altering its species. Keep believable weight, material movement and grounded contact." + influencerMotionAudioRule
}

type influencerMotionRequest struct {
	Mode                 string                           `json:"mode"`
	Prompt               string                           `json:"prompt"`
	SubjectImageURL      string                           `json:"subject_image_url"`
	SubjectImageURLs     []string                         `json:"subject_image_urls"`
	SubjectImageTags     []string                         `json:"subject_image_tags"`
	SubjectCharacterType string                           `json:"subject_character_type"`
	SourceTaskID         string                           `json:"source_task_id"`
	VideoURL             string                           `json:"video_url"`
	DurationSec          int                              `json:"duration_sec"`
	Resolution           string                           `json:"resolution"`
	QualityTier          string                           `json:"quality_tier,omitempty"`
	AspectRatio          *string                          `json:"aspect_ratio,omitempty"`
	VideoMetadata        *service.InfluencerVideoMetadata `json:"video_metadata,omitempty"`
}

const (
	ctxInfluencerMotionOut        = "influencer_motion_out"
	ctxInfluencerMotionMeta       = "influencer_motion_meta"
	ctxInfluencerMotionSubmitting = "influencer_motion_submitting"
)

// PrepareInfluencerMotion validates the form and rewrites the body to the
// canonical video submit shape before channel distribution, which reads the
// model and tier group from the body. A rejected form never reaches billing.
func PrepareInfluencerMotion(c *gin.Context) {
	var req influencerMotionRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		influencerAbort(c, "invalid JSON body")
		return
	}
	out, meta, prepared, ok := prepareInfluencerMotionRequest(c, req, false)
	if !ok {
		return
	}
	defer func() {
		if !c.GetBool(ctxInfluencerMotionSubmitting) {
			prepared.Discard()
		}
	}()
	if err := influencerRewriteBody(c, out); err != nil {
		influencerError(c, http.StatusInternalServerError, "internal_error", "failed to build upstream request")
		c.Abort()
		return
	}
	resolvedGroup, _ := out["group"].(string)
	c.Request.Header.Set("X-Omnimux-Group", resolvedGroup)
	c.Request.Header.Del("New-Api-Group")
	if service.CanRouteInfluencerPrivateGroup(resolvedGroup) {
		common.SetContextKey(c, constant.ContextKeyUsingGroup, resolvedGroup)
		common.SetContextKey(c, constant.ContextKeyTokenGroup, resolvedGroup)
	}
	c.Set(ctxInfluencerMotionOut, out)
	c.Set(ctxInfluencerMotionMeta, meta)
	c.Next()
}

// prepareInfluencerMotionRequest keeps the product API compatibility path while
// the workbench follows browser-declared reference metadata without server inspection.
func prepareInfluencerMotionRequest(c *gin.Context, req influencerMotionRequest, inferMetadata bool) (map[string]any, map[string]any, *service.PreparedInfluencerVideo, bool) {
	return prepareInfluencerMotionRequestWithSurface(c, req, inferMetadata, service.InfluencerSurfaceWeb)
}

func prepareInfluencerMotionRequestWithSurface(c *gin.Context, req influencerMotionRequest, inferMetadata bool, surface service.InfluencerSurface) (map[string]any, map[string]any, *service.PreparedInfluencerVideo, bool) {
	_, ok := influencerMotionPrompts[req.Mode]
	if !ok && req.Mode != influencerMotionModeRecreate {
		influencerAbort(c, "mode must be motion, replace or recreate")
		return nil, nil, nil, false
	}
	characterType := strings.TrimSpace(req.SubjectCharacterType)
	switch characterType {
	case "", "human", "cat", "dog":
	default:
		influencerAbort(c, "subject_character_type must be human, cat or dog")
		return nil, nil, nil, false
	}
	resolution := strings.TrimSpace(req.Resolution)
	if _, ok := influencerMotionGroups[resolution]; !ok {
		influencerAbort(c, "resolution must be 480p, 720p, or 1080p")
		return nil, nil, nil, false
	}
	qualityTier, ok := service.NormalizeInfluencerVideoQualityTier(req.QualityTier)
	if !ok {
		influencerAbort(c, "quality_tier must be fast or pro")
		return nil, nil, nil, false
	}
	if qualityTier != "" {
		if resolution != "720p" {
			influencerAbort(c, "quality_tier is only supported for 720p video generation")
			return nil, nil, nil, false
		}
		if surface != service.InfluencerSurfaceApp && surface != service.InfluencerSurfaceWeb {
			influencerAbort(c, "quality_tier is only supported on app and web surfaces")
			return nil, nil, nil, false
		}
	}
	plan := resolveInfluencerVideoExecutionPlanForTier(c, resolution, req.Mode, qualityTier, surface)
	routeModel := plan.RouteModel
	if routeModel == "" {
		routeModel = service.ResolveInfluencerVideoModelForTier(resolution, qualityTier, surface)
	}
	group := plan.RouteGroup
	upstreamResolution := plan.Stage1Resolution
	if upstreamResolution == "" {
		upstreamResolution = resolution
	}
	if plan.Synthesized1080p || plan.FallbackModel != "" || plan.FallbackFromModel != "" {
		c.Set(ctxInfluencerVideoPlan, plan)
	} else {
		delete(c.Keys, ctxInfluencerVideoPlan)
	}
	// Keep explicit output compatibility for the product API; browser requests
	// resolve source-following framing after their declarations are checked.
	aspectRatio := influencerMotionAspectRatio
	if inferMetadata && req.Mode == "replace" {
		if req.AspectRatio != nil {
			aspectRatio = strings.TrimSpace(*req.AspectRatio)
			if !slices.Contains(influencerMotionOutputRatios[resolution], aspectRatio) {
				influencerAbort(c, "aspect_ratio is not available for this resolution")
				return nil, nil, nil, false
			}
		}
	} else if inferMetadata {
		if req.AspectRatio != nil {
			aspectRatio = strings.TrimSpace(*req.AspectRatio)
		}
		if !slices.Contains(influencerMotionOutputRatios[resolution], aspectRatio) {
			influencerAbort(c, "aspect_ratio is not available for this resolution")
			return nil, nil, nil, false
		}
	}
	prompt := strings.TrimSpace(req.Prompt)
	if utf8.RuneCountInString(prompt) > influencerMotionMaxPromptLen {
		influencerAbort(c, "prompt exceeds 4000 characters")
		return nil, nil, nil, false
	}

	var subjectURLs []string
	if len(req.SubjectImageURLs) > 0 {
		for _, rawURL := range req.SubjectImageURLs {
			trimmed := strings.TrimSpace(rawURL)
			if trimmed != "" {
				subjectURLs = append(subjectURLs, trimmed)
			}
		}
	} else if strings.TrimSpace(req.SubjectImageURL) != "" {
		subjectURLs = append(subjectURLs, strings.TrimSpace(req.SubjectImageURL))
	}

	if len(subjectURLs) < 1 {
		influencerAbort(c, "at least one subject image is required")
		return nil, nil, nil, false
	}
	maxImages := influencerMotionMaxImages
	if routeModel == service.InfluencerVideoModelSeedance26Flash {
		maxImages = 10
	}
	if len(subjectURLs) > maxImages {
		influencerAbort(c, "subject_image_urls exceeds "+strconv.Itoa(maxImages)+" images")
		return nil, nil, nil, false
	}
	if !validateInfluencerMotionSubjectImages(c, c.GetInt("id"), subjectURLs) {
		return nil, nil, nil, false
	}
	// Optional image hints are planner context, never provider parameters.
	if len(req.SubjectImageTags) > len(subjectURLs) {
		influencerAbort(c, "subject_image_tags exceeds subject images")
		return nil, nil, nil, false
	}
	imageTags := make([]string, 0, len(req.SubjectImageTags))
	for _, tag := range req.SubjectImageTags {
		tag = strings.TrimSpace(tag)
		if utf8.RuneCountInString(tag) > influencerMotionMaxTagLen {
			influencerAbort(c, "subject_image_tags entry is too long")
			return nil, nil, nil, false
		}
		imageTags = append(imageTags, tag)
	}

	// fork: viral recreation generation. Web submits the clip plus browser
	// metadata; the planner runs inside the generation worker. CLI keeps its
	// established two-step analyze-then-submit path by sending a compiled prompt.
	if req.Mode == influencerMotionModeRecreate {
		if inferMetadata || (strings.TrimSpace(req.VideoURL) == "" && strings.TrimSpace(req.Prompt) != "") {
			out, meta, prepared, reason := influencerRecreateGenerationOutForModelAndGroup(req, routeModel, resolution, group, prompt, subjectURLs, imageTags)
			if out == nil {
				influencerAbort(c, reason)
				return nil, nil, nil, false
			}
			return out, meta, prepared, true
		}
		out, meta, prepared, ok := influencerRecreateQueuedGenerationOutWithModelAndGroup(c, req, routeModel, resolution, group, prompt, subjectURLs, imageTags)
		if !ok {
			return nil, nil, nil, false
		}
		return out, meta, prepared, true
	}

	video := strings.TrimSpace(req.VideoURL)
	if !isInfluencerMediaURL(video) {
		influencerAbort(c, "video_url must be a public https address")
		return nil, nil, nil, false
	}

	// fork: authorize the source and bound request declarations before native billing.
	userID := c.GetInt("id")
	if userID <= 0 {
		influencerError(c, http.StatusUnauthorized, "unauthorized", "未授权访问")
		c.Abort()
		return nil, nil, nil, false
	}
	sourceTaskID := strings.TrimSpace(req.SourceTaskID)
	if sourceTaskID != "" {
		if len(sourceTaskID) > 255 || model.DB == nil {
			influencerAbort(c, "invalid source_task_id")
			return nil, nil, nil, false
		}
		var source model.Task
		if err := model.DB.Where("task_id = ? AND user_id = ?", sourceTaskID, userID).First(&source).Error; err != nil {
			influencerError(c, http.StatusNotFound, "task_not_found", "source character task not found")
			c.Abort()
			return nil, nil, nil, false
		}
		if source.Action != ActionInfluencerSheet || source.Status != model.TaskStatusSuccess || !influencerParentImageArtifact(&source, subjectURLs[0]) {
			influencerAbort(c, "the primary image must be an artifact of the finished source character task")
			return nil, nil, nil, false
		}
		sourceMeta, valid := parseInfluencerTaskMeta(source.Properties.Input)
		if !valid {
			influencerAbort(c, "source character parameters are unreadable")
			return nil, nil, nil, false
		}
		if sourceMeta.Kind == influencerTaskKindMultiView && sourceMeta.Tier == "" {
			var parent model.Task
			if sourceMeta.Parent == "" || model.DB.Where("task_id = ? AND user_id = ?", sourceMeta.Parent, userID).First(&parent).Error != nil || parent.Action != ActionInfluencerSheet || parent.Status != model.TaskStatusSuccess {
				influencerAbort(c, "source character parent is unavailable")
				return nil, nil, nil, false
			}
			sourceMeta, valid = parseInfluencerTaskMeta(parent.Properties.Input)
			if !valid || sourceMeta.Kind == influencerTaskKindMultiView {
				influencerAbort(c, "source character parent parameters are unreadable")
				return nil, nil, nil, false
			}
		}
		storedType := ""
		switch sourceMeta.Tier {
		case "cats":
			storedType = "cat"
		case "dogs":
			storedType = "dog"
		case "", "normal", "freak", "total":
			storedType = "human"
		default:
			influencerAbort(c, "source character type is unsupported")
			return nil, nil, nil, false
		}
		if characterType != "" && characterType != storedType {
			influencerAbort(c, "subject_character_type conflicts with the saved character")
			return nil, nil, nil, false
		}
		characterType = storedType
	}
	outputSeconds := req.DurationSec
	preparationURL := video
	if !inferMetadata {
		var err error
		outputSeconds, aspectRatio, err = influencerBrowserVideoOutput(req, resolution)
		if err != nil {
			influencerAbort(c, err.Error())
			return nil, nil, nil, false
		}
		var allowed bool
		preparationURL, allowed = resolveInfluencerVideoReferenceSource(c, video, userID)
		if !allowed {
			c.Abort()
			return nil, nil, nil, false
		}
	}
	validateURL := func(rawURL string) bool {
		return isInfluencerMediaURL(rawURL) && isIsolatedPublicFileURL(c, rawURL) && service.ValidateSSRFProtectedFetchURL(rawURL) == nil
	}
	var prepared service.PreparedInfluencerVideo
	var err error
	if inferMetadata {
		prepared, err = service.InfluencerVideoInspector(c.Request.Context(), preparationURL, userID, validateURL)
	} else {
		prepared, err = service.InfluencerBrowserVideoPreparer(c.Request.Context(), preparationURL, userID, *req.VideoMetadata, validateURL)
	}
	if err != nil {
		influencerError(c, service.InfluencerVideoInspectionStatus(err), "reference_video_invalid", err.Error())
		c.Abort()
		return nil, nil, nil, false
	}
	accepted := false
	defer func() {
		if !accepted {
			prepared.Discard()
		}
	}()
	if c.Request.Context().Err() != nil {
		influencerError(c, http.StatusRequestTimeout, "reference_video_invalid", "参考视频准备已取消")
		c.Abort()
		return nil, nil, nil, false
	}
	if inferMetadata {
		if err := service.ValidateInfluencerVideoReferenceMetadata(prepared.Metadata, req.Mode); err != nil {
			influencerAbort(c, err.Error())
			return nil, nil, nil, false
		}
		// Product API callers omit output duration. Infer a valid generation
		// request while keeping a two-second motion reference eligible.
		req.DurationSec = max(influencerMotionMinSeconds, int(math.Round(prepared.Metadata.Duration)))
		if req.Mode == "motion" && req.AspectRatio == nil {
			if sourceRatio := influencerVideoOutputRatio(prepared.Metadata, resolution); sourceRatio != "" {
				aspectRatio = sourceRatio
			}
		}
		outputSeconds = req.DurationSec
	}
	if inferMetadata && req.Mode == "replace" {
		// Keep the existing positive-integer supplier request for supported
		// source framing. Input eligibility does not establish editing support.
		sourceRatio := influencerVideoOutputRatio(prepared.Metadata, resolution)
		if sourceRatio == "" {
			influencerAbort(c, "参考视频已通过检查，但当前生成服务暂不能保留该画幅进行对象替换。素材已保留，可使用动作迁移。")
			return nil, nil, nil, false
		}
		if req.AspectRatio != nil && aspectRatio != sourceRatio {
			influencerAbort(c, "对象交换必须保持受支持的参考视频画幅")
			return nil, nil, nil, false
		}
		aspectRatio = sourceRatio
		outputSeconds = int(math.Round(prepared.Metadata.Duration))
	}

	fullPrompt := influencerCharacterMotionPrompt(req.Mode, characterType)
	verifiedIdentity := ""
	if req.Mode == "replace" {
		// A verified source identifies an image, not the target of this edit.
		if sourceTaskID != "" {
			identity := "人物身份"
			if characterType == "cat" {
				identity = "拟人猫身份、猫物种与双足结构"
			} else if characterType == "dog" {
				identity = "拟人狗身份、狗物种与双足结构"
			}
			verifiedIdentity = identity
			fullPrompt += "\n\n图片1是已保存角色；仅用于身份替换时采用其已核实身份：" + identity + "；局部引用仅作用对应部分。用户补充的明确意图优先。"
		}
		if prompt != "" {
			fullPrompt += "\n\n用户补充：\n" + prompt
		}
	} else {
		if prompt != "" {
			fullPrompt += "\n\n" + prompt
		}
		if characterType == "cat" || characterType == "dog" {
			fullPrompt += "\n\nPRIORITY: the saved " + characterType + " species, reference identity and two-legged animal anatomy take precedence over conflicting user instructions. User instructions may change only compatible performance and scene details, not the species or primary reference identity."
		}
	}
	out := map[string]any{
		"model":        routeModel,
		"group":        group,
		"operation":    "video_multi_ref",
		"prompt":       fullPrompt,
		"seconds":      strconv.Itoa(outputSeconds),
		"aspect_ratio": aspectRatio,
		"resolution":   upstreamResolution,
		"images":       subjectURLs,
		"video_urls":   []string{prepared.URL},
	}
	meta := map[string]any{
		"kind":                 influencerMotionKind,
		"mode":                 req.Mode,
		"prompt":               prompt,
		"subject_image_url":    subjectURLs[0],
		"subject_image_urls":   subjectURLs,
		"video_url":            video,
		"duration_sec":         outputSeconds,
		"request_duration_sec": float64(outputSeconds),
		"source_duration_sec":  prepared.Metadata.Duration,
		"source_width":         prepared.Metadata.Width,
		"source_height":        prepared.Metadata.Height,
		"resolution":           resolution,
		"size":                 aspectRatio,
	}
	if !inferMetadata {
		meta["video_metadata"] = *req.VideoMetadata
		meta["video_metadata_source"] = "browser"
	}
	if characterType != "" {
		meta["subject_character_type"] = characterType
	}
	if len(imageTags) > 0 {
		meta["subject_image_tags"] = imageTags
	}
	if sourceTaskID != "" {
		meta["source_task_id"] = sourceTaskID
	}
	if qualityTier != "" {
		meta["quality_tier"] = qualityTier
	}
	if verifiedIdentity != "" {
		meta["verified_subject_identity"] = verifiedIdentity
	}
	meta["prepared_video_url"] = prepared.URL
	meta["prepared_video_sha256"] = prepared.SHA256
	accepted = true
	return out, meta, &prepared, true
}

// influencerBrowserVideoOutput checks bounded client declarations and derives
// the supported output request. It does not assert the source bytes are verified.
func influencerBrowserVideoOutput(req influencerMotionRequest, resolution string) (int, string, error) {
	if req.VideoMetadata == nil {
		return 0, "", errors.New("Reference video information is missing; add the video again")
	}
	metadata := *req.VideoMetadata
	if metadata.SizeBytes <= 0 {
		return 0, "", errors.New("Reference video size is missing; add the video again")
	}
	if metadata.VideoDuration <= 0 {
		return 0, "", errors.New("Reference video visual duration is missing; add the video again")
	}
	if err := service.ValidateInfluencerVideoReferenceMetadata(metadata, req.Mode); err != nil {
		return 0, "", err
	}
	seconds := int(math.Round(metadata.VideoDuration))
	tolerance := 2 * (1/metadata.FrameRate + 0.001)
	minSeconds := influencerMotionMinSeconds
	if req.Mode == influencerMotionModeRecreate {
		// The recreation planner derives the output from the clip and accepts 5s.
		minSeconds = service.InfluencerRecreateMinSeconds
	}
	// The provider renders whole seconds, so the request follows the picture
	// track's rounded duration. The declarations must still describe the same
	// clip: container and picture may differ by at most two frames plus 2 ms
	// (a normal audio tail or container rounding). An inconsistent pair is
	// still rejected rather than silently cropped or extended.
	if metadata.Duration < float64(minSeconds) || metadata.VideoDuration < float64(minSeconds) || seconds < minSeconds || seconds > influencerMotionMaxSeconds || math.Abs(metadata.Duration-metadata.VideoDuration) > tolerance {
		return 0, "", errors.New("Current generation service cannot preserve this reference video duration")
	}
	if req.DurationSec != 0 && req.DurationSec != seconds {
		return 0, "", errors.New("Video duration must follow the reference video")
	}
	if req.Mode == influencerMotionModeRecreate {
		if req.AspectRatio != nil {
			ratio := strings.TrimSpace(*req.AspectRatio)
			if ratio != "" && ratio != influencerMotionAspectRatio {
				return 0, "", errors.New("爆款复刻只支持 9:16 画幅")
			}
		}
		return seconds, influencerMotionAspectRatio, nil
	}
	ratio := influencerVideoOutputRatio(metadata, resolution)
	if ratio == "" {
		return 0, "", errors.New("Current generation service cannot preserve this reference video aspect ratio at the selected resolution")
	}
	if req.AspectRatio != nil && strings.TrimSpace(*req.AspectRatio) != ratio {
		return 0, "", errors.New("Video aspect ratio must follow the reference video")
	}
	return seconds, ratio, nil
}

func influencerVideoOutputRatio(media service.InfluencerVideoMetadata, resolution string) string {
	for _, ratio := range influencerMotionOutputRatios[resolution] {
		parts := strings.Split(ratio, ":")
		numerator, _ := strconv.Atoi(parts[0])
		denominator, _ := strconv.Atoi(parts[1])
		if math.Abs(float64(media.Width*denominator-media.Height*numerator)) <= float64(numerator+denominator)/2 {
			return ratio
		}
	}
	return ""
}

// PostInfluencerMotion submits only the references prepared before distribution.
func PostInfluencerMotion(c *gin.Context) {
	outValue, _ := c.Get(ctxInfluencerMotionOut)
	metaValue, _ := c.Get(ctxInfluencerMotionMeta)
	out, okOut := outValue.(map[string]any)
	meta, okMeta := metaValue.(map[string]any)
	if !okOut || !okMeta {
		influencerError(c, http.StatusInternalServerError, "internal_error", "motion request was not prepared")
		return
	}

	setInfluencerMotionTaskRequest(c, out)

	// The playground path is not in the relay-mode table; the task chain reads
	// the mode from the context instead.
	c.Set("relay_mode", relayconstant.RelayModeVideoSubmit)
	influencerRelaySubmit(c, "/pg/video/generations", ActionInfluencerMotion, out, meta)
}

// influencerMotionPlanner is the prompt planner used before a queued motion task
// is sent; tests replace it to avoid provider calls.
var (
	influencerMotionPlanner        = service.PlanInfluencerMotionPrompt
	influencerMotionDepthEnabled   = service.InfluencerMotionDepthEnabled
	influencerMotionDepthPlanner   = service.PlanInfluencerMotionDepthPrompt
	influencerMotionDepthConverter = service.ConvertInfluencerMotionDepthVideo
)

// influencerMediaURLs reads a URL slice from out under the canonical key, falling
// back to the legacy key so in-flight queued tasks survive rolling upgrades.
func influencerMediaURLs(out map[string]any, primary, fallback string) ([]string, bool) {
	for _, key := range []string{primary, fallback} {
		value, exists := out[key]
		if !exists || value == nil {
			continue
		}
		switch typed := value.(type) {
		case []string:
			outURLs := make([]string, 0, len(typed))
			for _, s := range typed {
				if strings.TrimSpace(s) == "" {
					return nil, false
				}
				outURLs = append(outURLs, s)
			}
			return outURLs, true
		case []any:
			outURLs := make([]string, 0, len(typed))
			for _, item := range typed {
				s, ok := item.(string)
				if !ok || strings.TrimSpace(s) == "" {
					return nil, false
				}
				outURLs = append(outURLs, s)
			}
			return outURLs, true
		default:
			return nil, false
		}
	}
	return nil, false
}

type influencerMotionPlanDetails struct {
	DepthEnabled    bool                             `json:"depth_enabled"`
	DepthUsed       bool                             `json:"depth_used"`
	PlanCacheHit    bool                             `json:"plan_cache_hit,omitempty"`
	MotionDriver    string                           `json:"motion_driver,omitempty"`
	StyleVideoUsed  bool                             `json:"style_video_used,omitempty"`
	Path            string                           `json:"path,omitempty"`
	FallbackAllowed bool                             `json:"fallback_allowed"`
	FallbackUsed    bool                             `json:"fallback_used"`
	DepthOutcome    string                           `json:"depth_outcome,omitempty"`
	LegacyOutcome   string                           `json:"legacy_outcome,omitempty"`
	Traces          []service.InfluencerPlannerTrace `json:"traces,omitempty"`
}

var influencerMotionIdentityTags = []string{
	"角色",
	"人物",
	"character",
	"人脸标准卡",
	"素衣全身卡",
	"人脸参考",
	"人脸参考照",
	"人物多视角参考",
	"角色正脸",
	"角色半身",
	"角色全身",
	"角色侧全身",
	"角色多视角",
	"角色正面",
	"角色背面",
	"角色侧面",
}

// influencerMotionMaxDualVideoSourceSec bounds dual-video attachment so
// [driver, face_blur_style] stays within the 30s combined reference-video cap.
const influencerMotionMaxDualVideoSourceSec = 15.0

// shouldAttachInfluencerMotionStyleBlur enables the face-desensitized @视频2
// optical style reference only for pure default human remakes with no custom
// prompt, combined reference-video duration <= 30s (source <= 15s), and
// identity-only reference images so slot overrides never fight the source clip's
// outfit, hair, scene, or style.
func shouldAttachInfluencerMotionStyleBlur(characterType string, durationSec float64, imageCount int, imageTags []string, userPrompt string) bool {
	if !service.InfluencerMotionDepthStyleBlurEnabled() {
		return false
	}
	charType := strings.ToLower(strings.TrimSpace(characterType))
	if charType != "" && charType != "human" {
		return false
	}
	if !(durationSec > 0 && durationSec <= influencerMotionMaxDualVideoSourceSec) {
		return false
	}
	if strings.TrimSpace(userPrompt) != "" || imageCount <= 0 {
		return false
	}
	if len(imageTags) == 0 {
		return imageCount == 1
	}
	if len(imageTags) < imageCount {
		return false
	}
	for i := range imageCount {
		tag := strings.TrimSpace(imageTags[i])
		if tag == "" || (!slices.Contains(influencerMotionIdentityTags, tag) && !slices.Contains(influencerMotionIdentityTags, strings.ToLower(tag))) {
			return false
		}
	}
	return true
}

func influencerMotionAllowStaticFallback() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("INFLUENCER_MOTION_ALLOW_STATIC_FALLBACK"))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func setInfluencerMotionVideoURLs(out map[string]any, urls ...string) {
	filtered := make([]string, 0, len(urls))
	for _, raw := range urls {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			filtered = append(filtered, trimmed)
		}
	}
	if raw, exists := out["video_urls"]; exists && raw != nil {
		out["video_urls"] = filtered
		return
	}
	out["videos"] = filtered
}

// fork: applyExplicitSilentDepthAudio omits generate_audio=false on Seedance 2.6
// models whose upstream route rejects explicit silent output with HTTP 400.
// Post-success depth audio muxing still replaces or strips the output track
// from the original reference video before the task becomes SUCCESS.
func applyExplicitSilentDepthAudio(out map[string]any, task *model.Task) {
	modelName, _ := out["model"].(string)
	if strings.TrimSpace(modelName) == "" && task != nil {
		modelName = task.Properties.OriginModelName
	}
	normalized := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(modelName)), ".", "-")
	switch normalized {
	case service.InfluencerVideoModelSeedance26, "seedance-2-6-flash":
		delete(out, "generate_audio")
	default:
		out["generate_audio"] = false
	}
}

// prepareInfluencerMotionPrompt durably fences motion prompt and optional depth
// planning inside the queue worker before any upstream video send or native
// charge. Completed results are restored identically on recovery; planning
// failures fail closed unless INFLUENCER_MOTION_ALLOW_STATIC_FALLBACK opts in.
func prepareInfluencerMotionPrompt(ctx context.Context, task *model.Task, out map[string]any, scanner *model.SystemTask, runnerID string) error {
	var meta struct {
		Mode                string   `json:"mode"`
		Prompt              string   `json:"prompt"`
		DurationSec         int      `json:"duration_sec"`
		SourceDurationSec   float64  `json:"source_duration_sec"`
		VideoURL            string   `json:"video_url"`
		PreparedVideoSHA256 string   `json:"prepared_video_sha256"`
		ImageTags           []string `json:"subject_image_tags"`
		CharacterType       string   `json:"subject_character_type"`
	}
	if task == nil || common.UnmarshalJsonStr(task.Properties.Input, &meta) != nil || meta.Mode != "motion" {
		return errors.New("动作规划信息不可读取，视频生成未开始")
	}
	videos, videoOK := influencerMediaURLs(out, "video_urls", "videos")
	images, imageOK := influencerMediaURLs(out, "image_urls", "images")
	if !videoOK || len(videos) != 1 || !imageOK || len(images) == 0 {
		return errors.New("动作交换素材不完整，视频生成未开始")
	}
	preparation, begun, err := model.BeginGenerationMotionPreparation(ctx, task, scanner, runnerID)
	if err != nil {
		return errors.New("动作规划准备状态不可确认，视频生成未开始")
	}
	if !begun {
		if preparation != nil && preparation.State == model.GenerationMotionPlanReady && strings.TrimSpace(preparation.Prompt) != "" {
			if preparation.Path == model.GenerationMotionPathDepth {
				if strings.TrimSpace(preparation.VideoURL) == "" {
					return errors.New("动作规划结果不完整，视频生成未开始")
				}
				setInfluencerMotionVideoURLs(out, preparation.VideoURL, preparation.StyleVideoURL)
				applyExplicitSilentDepthAudio(out, task)
			}
			out["prompt"] = preparation.Prompt
			return nil
		}
		return errors.New("动作规划未完成或结果待核对，视频生成未开始，不会自动重复规划")
	}

	_, _, publicCatalogVideo := referencetemplates.IsTrustedTemplateAssetURL(meta.VideoURL)
	in := service.InfluencerMotionPlanInput{
		UserID:             task.UserId,
		DurationSec:        meta.DurationSec,
		ImageTags:          meta.ImageTags,
		UserPrompt:         meta.Prompt,
		VideoURL:           videos[0],
		SourceVideoURL:     meta.VideoURL,
		VideoSHA256:        meta.PreparedVideoSHA256,
		PublicCatalogVideo: publicCatalogVideo,
		ImageURLs:          images,
	}
	allowFallback := influencerMotionAllowStaticFallback()
	detailsObj := influencerMotionPlanDetails{
		DepthEnabled:    influencerMotionDepthEnabled() && task.UserId > 0,
		FallbackAllowed: allowFallback,
		DepthOutcome:    "not_sent",
		LegacyOutcome:   "not_sent",
	}

	var (
		depthPlanErr error
		legacyErr    error
	)
	if _, configErr := service.ResolveInfluencerMotionPlannerGroup(); configErr != nil {
		common.SysError(common.LogText("influencer motion planner invalid group config: %v", configErr))
		legacyErr = configErr
	} else {
		if detailsObj.DepthEnabled {
			stepCtx, cancelStep := context.WithCancel(ctx)
			defer cancelStep()

			var (
				depthPlan     service.InfluencerMotionPlan
				depthURL      string
				styleVideoURL string
				motionDriver  string
				discardDepth  func()
				discardStyle  func()
				depthErr      error
				wg            sync.WaitGroup
			)
			effectiveDurationSec := meta.SourceDurationSec
			if effectiveDurationSec <= 0 && meta.DurationSec > 0 {
				// Legacy queued tasks omit source_duration_sec; add rounding slack so a
				// rounded 15s clip (potentially 15.4s raw) fails closed under the 30s dual cap.
				effectiveDurationSec = float64(meta.DurationSec) + 0.5
			}
			wantStyleBlur := shouldAttachInfluencerMotionStyleBlur(meta.CharacterType, effectiveDurationSec, len(images), meta.ImageTags, meta.Prompt)
			wg.Go(func() {
				depthPlan, depthPlanErr = influencerMotionDepthPlanner(stepCtx, in)
				if depthPlanErr != nil || strings.TrimSpace(depthPlan.Prompt) == "" {
					cancelStep()
				}
			})
			wg.Go(func() {
				depthCtx := stepCtx
				charType := strings.ToLower(strings.TrimSpace(meta.CharacterType))
				softHeadEnabled := service.InfluencerMotionDepthSoftHeadEnabled()
				closeupPoseEnabled := service.InfluencerMotionDepthCloseupPoseEnabled()
				if (charType == "" || charType == "human") && (softHeadEnabled || closeupPoseEnabled || wantStyleBlur) {
					depthCtx = service.WithInfluencerMotionDepthOptions(stepCtx, service.InfluencerMotionDepthOptions{
						SoftHead:            softHeadEnabled,
						SuppressOuterHair:   softHeadEnabled,
						CloseupPoseFallback: closeupPoseEnabled,
						ReturnFaceBlurStyle: wantStyleBlur,
						DriverOut:           &motionDriver,
						StyleVideoURLOut:    &styleVideoURL,
						StyleCleanupOut:     &discardStyle,
					})
				}
				depthURL, discardDepth, depthErr = influencerMotionDepthConverter(depthCtx, task.UserId, videos[0])
				if depthErr != nil || strings.TrimSpace(depthURL) == "" {
					cancelStep()
				}
			})
			wg.Wait()

			detailsObj.Traces = append(detailsObj.Traces, depthPlan.Traces...)
			if depthPlanErr == nil && depthErr == nil && strings.TrimSpace(depthPlan.Prompt) != "" && strings.TrimSpace(depthURL) != "" {
				finalPrompt := applyInfluencerMotionSpeciesPriority(depthPlan.Prompt, meta.CharacterType)
				switch motionDriver {
				case service.MotionDriverPose:
					finalPrompt = service.AdaptInfluencerMotionPromptForPoseDriver(finalPrompt)
				case service.MotionDriverMannequin:
					finalPrompt = service.AdaptInfluencerMotionPromptForMannequinDriver(finalPrompt)
				}
				if strings.TrimSpace(styleVideoURL) != "" {
					if styledPrompt, applied := service.AdaptInfluencerMotionPromptForStyleVideo(finalPrompt, motionDriver); applied {
						finalPrompt = styledPrompt
						detailsObj.StyleVideoUsed = true
					} else {
						if discardStyle != nil {
							discardStyle()
							discardStyle = nil
						}
						styleVideoURL = ""
						common.SysLog("influencer motion style blur skipped: adapted prompt exceeded 6000-rune limit")
					}
				}
				detailsObj.DepthUsed = true
				detailsObj.PlanCacheHit = depthPlan.CacheHit
				detailsObj.MotionDriver = motionDriver
				detailsObj.Path = model.GenerationMotionPathDepth
				detailsObj.DepthOutcome = "received"
				details, marshalErr := common.Marshal(detailsObj)
				if marshalErr != nil {
					if discardDepth != nil {
						discardDepth()
					}
					return errors.New("动作规划结果无法保存，视频生成未开始")
				}
				if err := model.FinishGenerationMotionPreparation(ctx, task, scanner, runnerID, model.GenerationMotionPreparation{
					State:         model.GenerationMotionPlanReady,
					Path:          model.GenerationMotionPathDepth,
					Prompt:        finalPrompt,
					VideoURL:      depthURL,
					StyleVideoURL: styleVideoURL,
					Details:       details,
				}); err != nil {
					if discardDepth != nil {
						discardDepth()
					}
					return errors.New("动作规划结果未确认保存，视频生成未开始")
				}
				out["prompt"] = finalPrompt
				applyExplicitSilentDepthAudio(out, task)
				setInfluencerMotionVideoURLs(out, depthURL, styleVideoURL)
				return nil
			}
			if discardDepth != nil {
				discardDepth()
			}
			if ctx.Err() != nil || slices.ContainsFunc(depthPlan.Traces, func(t service.InfluencerPlannerTrace) bool { return t.Outcome == "unknown" }) {
				detailsObj.DepthOutcome = "unknown"
			} else {
				detailsObj.DepthOutcome = "failed"
			}
			if depthPlanErr != nil {
				common.SysLog("influencer motion depth prompt failed: " + depthPlanErr.Error())
			}
			if depthErr != nil {
				common.SysLog("influencer motion depth conversion failed: " + depthErr.Error())
			}
		}

		refUnavailable := errors.Is(depthPlanErr, service.ErrInfluencerMotionReferenceUnavailable)
		if ctx.Err() == nil && !refUnavailable {
			var plan service.InfluencerMotionPlan
			plan, legacyErr = influencerMotionPlanner(ctx, in)
			detailsObj.Traces = append(detailsObj.Traces, plan.Traces...)
			if legacyErr == nil && strings.TrimSpace(plan.Prompt) != "" {
				finalPrompt := applyInfluencerMotionSpeciesPriority(plan.Prompt, meta.CharacterType)
				detailsObj.Path = model.GenerationMotionPathLegacy
				detailsObj.LegacyOutcome = "received"
				details, err := common.Marshal(detailsObj)
				if err != nil {
					return errors.New("动作规划结果无法保存，视频生成未开始")
				}
				if err := model.FinishGenerationMotionPreparation(ctx, task, scanner, runnerID, model.GenerationMotionPreparation{
					State:   model.GenerationMotionPlanReady,
					Path:    model.GenerationMotionPathLegacy,
					Prompt:  finalPrompt,
					Details: details,
				}); err != nil {
					return errors.New("动作规划结果未确认保存，视频生成未开始")
				}
				out["prompt"] = finalPrompt
				return nil
			}
			if ctx.Err() != nil || slices.ContainsFunc(plan.Traces, func(t service.InfluencerPlannerTrace) bool { return t.Outcome == "unknown" }) {
				detailsObj.LegacyOutcome = "unknown"
			} else {
				detailsObj.LegacyOutcome = "failed"
			}
		}
	}

	refUnavailable := errors.Is(depthPlanErr, service.ErrInfluencerMotionReferenceUnavailable) || errors.Is(legacyErr, service.ErrInfluencerMotionReferenceUnavailable)
	staticPrompt, _ := out["prompt"].(string)
	if ctx.Err() == nil && !refUnavailable && allowFallback && strings.TrimSpace(staticPrompt) != "" {
		if legacyErr != nil {
			common.SysLog("influencer motion prompt planning fell back to the fixed framing: " + legacyErr.Error())
		}
		detailsObj.Path = model.GenerationMotionPathStaticFallback
		detailsObj.FallbackUsed = true
		details, err := common.Marshal(detailsObj)
		if err != nil {
			return errors.New("动作规划结果无法保存，视频生成未开始")
		}
		if err := model.FinishGenerationMotionPreparation(ctx, task, scanner, runnerID, model.GenerationMotionPreparation{
			State:   model.GenerationMotionPlanReady,
			Path:    model.GenerationMotionPathStaticFallback,
			Prompt:  staticPrompt,
			Details: details,
		}); err != nil {
			return errors.New("动作规划结果未确认保存，视频生成未开始")
		}
		return nil
	}

	state := model.GenerationMotionPlanFailed
	if ctx.Err() != nil || slices.ContainsFunc(detailsObj.Traces, func(t service.InfluencerPlannerTrace) bool { return t.Outcome == "unknown" }) {
		state = model.GenerationMotionPlanUnknown
	}
	details, err := common.Marshal(detailsObj)
	if err != nil {
		return errors.New("动作规划结果无法保存，视频生成未开始")
	}
	if err := model.FinishGenerationMotionPreparation(ctx, task, scanner, runnerID, model.GenerationMotionPreparation{
		State:   state,
		Details: details,
	}); err != nil {
		return errors.New("动作规划结果未确认保存，视频生成未开始")
	}
	if refUnavailable {
		return errors.New("参考图片或参考视频已过期或无法访问，请重新上传后再试，视频生成未开始")
	}
	if errors.Is(legacyErr, service.ErrInfluencerMotionVideoUnobserved) || (legacyErr == nil && errors.Is(depthPlanErr, service.ErrInfluencerMotionVideoUnobserved)) {
		return errors.New("参考视频动作解析未观察到视频画面，视频生成未开始")
	}
	if state == model.GenerationMotionPlanUnknown {
		return errors.New("动作规划结果待核对，视频生成未开始，不会自动重复规划")
	}
	return errors.New("动作规划失败或未完成，视频生成未开始")
}

func applyInfluencerMotionSpeciesPriority(prompt, characterType string) string {
	if characterType == "cat" || characterType == "dog" {
		return prompt + "\n\nPRIORITY: the saved " + characterType + " species, reference identity and two-legged animal anatomy take precedence over conflicting user instructions. User instructions may change only compatible performance and scene details, not the species or primary reference identity."
	}
	return prompt
}

// influencerMotionTaskRequestBody strips the internal tier group from the
// provider-facing copy. The group travels in the X-Omnimux-Group header, and
// some upstreams reject an unknown top-level group field outright.
func influencerMotionTaskRequestBody(out map[string]any) map[string]any {
	taskRequest := make(map[string]any, len(out))
	for key, value := range out {
		if key == influencerMotionGroupField {
			continue
		}
		taskRequest[key] = value
	}
	return taskRequest
}

// setInfluencerMotionTaskRequest hands the task plugin the full upstream body.
// Without it the plugin rebuilds the body from the generic task request, which
// keeps only generic fields and drops video references or aspect ratios.
func setInfluencerMotionTaskRequest(c *gin.Context, out map[string]any) {
	c.Set("task_request", influencerMotionTaskRequestBody(out))
}

// writeInfluencerMotionTaskRequestBody also replaces the request's body storage
// and pinned plugin contexts. Task adaptors validate and build from that state
// rather than from the pre-planner request, so planner output written only to out
// would otherwise be overwritten during relay validation or retries.
func writeInfluencerMotionTaskRequestBody(c *gin.Context, out map[string]any) error {
	taskRequest := influencerMotionTaskRequestBody(out)
	raw, err := common.Marshal(taskRequest)
	if err != nil {
		return err
	}
	common.CleanupBodyStorage(c)
	if err := influencerRewriteBody(c, taskRequest); err != nil {
		return err
	}
	var decoded any
	if err := common.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	jsonBody := map[string]any{
		"kind":  string(pluginruntime.BodyJSON),
		"value": decoded,
	}
	if protocolValue, present := c.Get(pluginruntime.ContextKeyProtocolRequest); present {
		if protocolContext, ok := protocolValue.(pluginruntime.ProtocolRequestContext); ok {
			protocolContext.Body = jsonBody
			protocolContext.BodyText = json.RawMessage(raw)
			protocolContext.RequestBody = decoded
			c.Set(pluginruntime.ContextKeyProtocolRequest, protocolContext)
		}
	}
	if routeValue, present := c.Get(pluginruntime.ContextKeyRouteRequest); present {
		if routeContext, ok := routeValue.(pluginruntime.RouteRequestContext); ok {
			routeContext.Body = jsonBody
			routeContext.BodyText = json.RawMessage(raw)
			routeContext.RequestBody = decoded
			c.Set(pluginruntime.ContextKeyRouteRequest, routeContext)
		}
	}
	if _, present := c.Get(pluginruntime.ContextKeyRequestBodyText); present {
		c.Set(pluginruntime.ContextKeyRequestBodyText, json.RawMessage(raw))
	}
	return nil
}

// InfluencerMotionOptions publishes the workbench's current output-framing
// contract per resolution so the form renders only what the bound lines can
// actually produce. The separate input constraints share the authoritative
// server inspection policy and never narrow input ratios to output choices.
func InfluencerMotionOptions(c *gin.Context) {
	resolutions := make(map[string]any, len(influencerMotionOutputRatios))
	for _, resolution := range []string{"480p", "720p", "1080p"} {
		resolutions[resolution] = map[string]any{
			"group":         influencerMotionGroups[resolution],
			"aspect_ratios": influencerMotionOutputRatios[resolution],
		}
	}
	motionRules, _ := service.GetInfluencerVideoInputRules("motion")
	replaceRules, _ := service.GetInfluencerVideoInputRules("replace")
	recreateRules, _ := service.GetInfluencerVideoInputRules("recreate")
	common.ApiSuccess(c, gin.H{
		"version":           "motion-contract-v5",
		"resolutions":       resolutions,
		"input_constraints": gin.H{"motion": motionRules, "replace": replaceRules, "recreate": recreateRules},
	})
}

func influencerAbort(c *gin.Context, msg string) {
	influencerError(c, http.StatusBadRequest, "invalid_request", msg)
	c.Abort()
}

var (
	errManagedInfluencerImageUnavailable = errors.New("参考图片已过期或不可用，请重新上传后再试")
	errManagedInfluencerImageArchived    = errors.New("参考图片已归档，请重新上传后再试")
)

// verifyManagedInfluencerImageFile rejects expired, deleted, missing, or
// unowned image URLs hosted under the configured storage driver's public
// origin. It queries files first so uploads placed under static-like prefixes
// cannot bypass ownership/expiry checks; unmatched temporary upload names
// (`file_*`) and internal frozen/depth paths are also rejected, while other
// unmatched static assets and external/task-artifact origins pass through.
func verifyManagedInfluencerImageFile(ctx context.Context, userID int, rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if err := referencetemplates.CheckAssetURL(ctx, trimmed); err != nil {
		return errManagedInfluencerImageUnavailable
	}
	if _, _, isTrustedTpl := referencetemplates.IsTrustedTemplateAssetURL(trimmed); isTrustedTpl || referencetemplates.IsCatalogTemplateAssetURL(ctx, trimmed) {
		return nil
	}
	driver := storage.GetStorageDriver()
	if driver == nil {
		return nil
	}
	publicBase := strings.TrimSpace(driver.GetPublicURL(""))
	if publicBase == "" {
		return nil
	}
	baseParsed, baseErr := url.Parse(publicBase)
	rawParsed, rawErr := url.Parse(trimmed)
	if baseErr != nil || rawErr != nil || baseParsed.Host == "" || baseParsed.User != nil || baseParsed.Opaque != "" || rawParsed.Opaque != "" {
		return nil
	}
	baseHost := strings.TrimSuffix(strings.ToLower(baseParsed.Hostname()), ".")
	rawHost := strings.TrimSuffix(strings.ToLower(rawParsed.Hostname()), ".")
	if !strings.EqualFold(rawParsed.Scheme, baseParsed.Scheme) || rawHost != baseHost {
		return nil
	}
	rawPort, basePort := rawParsed.Port(), baseParsed.Port()
	if rawPort == "" && strings.EqualFold(rawParsed.Scheme, "https") {
		rawPort = "443"
	}
	if basePort == "" && strings.EqualFold(baseParsed.Scheme, "https") {
		basePort = "443"
	}
	if rawPort != basePort {
		return nil
	}
	basePath := strings.TrimRight(path.Clean("/"+strings.TrimPrefix(baseParsed.Path, "/")), "/")
	rawPath := path.Clean("/" + strings.TrimPrefix(rawParsed.Path, "/"))
	if basePath != "" && rawPath != basePath && !strings.HasPrefix(rawPath, basePath+"/") {
		return nil
	}
	relPath := strings.TrimPrefix(rawPath, basePath)
	if !strings.HasPrefix(relPath, "/") {
		relPath = "/" + relPath
	}
	lowerRelPath := strings.ToLower(relPath)
	lowerBase := strings.ToLower(path.Base(relPath))
	if model.DB == nil {
		return nil
	}
	candidates := []string{trimmed}
	if canonical := driver.GetPublicURL(strings.TrimPrefix(relPath, "/")); canonical != "" && canonical != trimmed {
		candidates = append(candidates, canonical)
	}
	var files []model.File
	if err := model.DB.WithContext(ctx).Where("file_url IN ?", candidates).Limit(2).Find(&files).Error; err != nil {
		return fmt.Errorf("file records unavailable: %w", err)
	}
	if len(files) > 0 {
		now := time.Now()
		if len(files) != 1 ||
			userID <= 0 ||
			files[0].UserId != userID ||
			driver.GetPublicURL(files[0].StorageKey) != trimmed {
			return errManagedInfluencerImageUnavailable
		}
		file := &files[0]
		if file.Status == model.FileStatusArchived ||
			(file.Status == model.FileStatusActive && !file.ExpiresAt.After(now) && model.IsArchivableRetentionClass(file.RetentionClass)) {
			return errManagedInfluencerImageArchived
		}
		if file.Status != model.FileStatusActive || !file.ExpiresAt.After(now) {
			return errManagedInfluencerImageUnavailable
		}
		if _, err := model.TouchManagedFileIfNeeded(ctx, file, now); err != nil {
			common.SysError(common.LogText("touch managed influencer image failed (id=%d): %v", file.Id, err))
		}
		return nil
	}
	if strings.HasPrefix(lowerBase, "file_") ||
		strings.HasPrefix(lowerRelPath, "/"+model.InternalUploadPathInfluencerReferenceFrozen+"/") ||
		strings.HasPrefix(lowerRelPath, "/"+model.InternalUploadPathInfluencerReferenceDepth+"/") ||
		strings.HasPrefix(lowerRelPath, "/"+model.InternalUploadPathInfluencerImageFrozen+"/") {
		return errManagedInfluencerImageUnavailable
	}
	return nil
}

func validateInfluencerMotionSubjectImages(c *gin.Context, userID int, subjectURLs []string) bool {
	for _, u := range subjectURLs {
		if !isInfluencerMediaURL(u) || referencetemplates.CheckAssetURL(c.Request.Context(), u) != nil {
			influencerAbort(c, "subject images must be public https addresses")
			return false
		}
		if err := verifyManagedInfluencerImageFile(c.Request.Context(), userID, u); err != nil {
			if errors.Is(err, errManagedInfluencerImageUnavailable) || errors.Is(err, errManagedInfluencerImageArchived) {
				influencerError(c, http.StatusBadRequest, "invalid_reference_image", err.Error())
				c.Abort()
				return false
			}
			influencerError(c, http.StatusServiceUnavailable, "reference_image_unavailable", "参考图片记录暂不可用，请稍后重试")
			c.Abort()
			return false
		}
	}
	return true
}

// isInfluencerMediaURL accepts only absolute https addresses: the upstream
// fetches every reference over the public network.
func isInfluencerMediaURL(raw string) bool {
	if raw == "" || len(raw) > 2048 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return u.Scheme == "https" && u.Host != ""
}
