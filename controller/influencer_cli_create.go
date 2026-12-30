package controller

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
)

type influencerCLIReferenceImage struct {
	URL  string `json:"url"`
	Slot string `json:"slot,omitempty"`
}

type influencerCLICharacterRequest struct {
	RequestID                  string                        `json:"request_id"`
	Surface                    string                        `json:"surface,omitempty"`
	Tier                       string                        `json:"tier,omitempty"`
	Selection                  influencer.Selection          `json:"selection"`
	Brief                      string                        `json:"brief,omitempty"`
	ImageURL                   string                        `json:"image_url,omitempty"`
	Model                      string                        `json:"model,omitempty"`
	ModelVersion               string                        `json:"model_version,omitempty"`
	ViewMode                   string                        `json:"view_mode,omitempty"`
	Prompt                     string                        `json:"prompt,omitempty"`
	AspectRatio                string                        `json:"aspect_ratio,omitempty"`
	Framing                    string                        `json:"framing,omitempty"`
	Resolution                 string                        `json:"resolution,omitempty"`
	ReferenceImages            []influencerCLIReferenceImage `json:"reference_images,omitempty"`
	IdentityLock               *bool                         `json:"identity_lock,omitempty"`
	UseFreeOnboardingMultiview bool                          `json:"use_free_onboarding_multiview,omitempty"`
}

type influencerCLICharacterModelSpec struct {
	ID                 string
	Versions           []string
	DefaultVersion     string
	SupportsReference  bool
	MaxReferenceImages int
	Resolutions        []string
	DefaultResolution  string
	AspectRatios       []string
}

const influencerDefaultDesignImageModel = "gpt-image-2.6"

func isNanoBananaImageModel(modelName string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(modelName)), "nano-banana")
}

var influencerCLICharacterModelSpecs = []influencerCLICharacterModelSpec{
	{
		ID:                 "gpt-image-2.6",
		Versions:           []string{"flare", "sunburst"},
		DefaultVersion:     "flare",
		SupportsReference:  true,
		MaxReferenceImages: 4,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1", "3:2", "4:3"},
	},
	{
		ID:                 "nano-banana-3",
		SupportsReference:  true,
		MaxReferenceImages: 4,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1", "3:2", "4:3"},
	},
	{
		ID:                 "nano-banana-2-lite",
		SupportsReference:  true,
		MaxReferenceImages: 4,
		Resolutions:        []string{"1K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1"},
	},
	{
		ID:                 "nano-banana-2-1",
		SupportsReference:  false,
		MaxReferenceImages: 0,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "2K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1", "3:2", "4:3"},
	},
	{
		ID:                 "nano-banana-2",
		SupportsReference:  true,
		MaxReferenceImages: 4,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1", "3:2", "4:3"},
	},
	{
		ID:                 "nano-banana-pro",
		SupportsReference:  true,
		MaxReferenceImages: 4,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1", "3:2", "4:3"},
	},
	{
		ID:                 "seedream-5-5",
		SupportsReference:  false,
		MaxReferenceImages: 0,
		Resolutions:        []string{"1K", "1.5K", "2K"},
		DefaultResolution:  "2K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1"},
	},
	{
		ID:                 influencerImageModel,
		SupportsReference:  true,
		MaxReferenceImages: 1,
		Resolutions:        []string{"1K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"16:9"},
	},
}

func findInfluencerCLICharacterModelSpec(modelName string) (influencerCLICharacterModelSpec, bool) {
	trimmed := strings.TrimSpace(modelName)
	for _, spec := range influencerCLICharacterModelSpecs {
		if spec.ID == trimmed {
			return spec, true
		}
	}
	return influencerCLICharacterModelSpec{}, false
}

func resolveInfluencerCLIImageModelGroup(c *gin.Context, modelName string) (string, bool) {
	return resolveInfluencerCLIImageModelGroupForSurface(c, modelName, resolveDefaultInfluencerSurface(c))
}

func resolveInfluencerCLIImageModelGroupForSurface(c *gin.Context, modelName string, surface service.InfluencerSurface) (string, bool) {
	if modelName == influencerImageModel {
		if influencerCLIImageRouteAvailable(c, false) {
			return influencerImageGroup, true
		}
		return "", false
	}
	if model.DB == nil {
		return "", false
	}
	var bindings []model.Ability
	if err := model.DB.WithContext(c.Request.Context()).Where("model = ? AND enabled = ?", modelName, true).Find(&bindings).Error; err != nil || len(bindings) == 0 {
		return "", false
	}
	channelIDs := make([]int, 0, len(bindings))
	for _, binding := range bindings {
		if !slices.Contains(channelIDs, binding.ChannelId) {
			channelIDs = append(channelIDs, binding.ChannelId)
		}
	}
	var channels []model.Channel
	if err := model.DB.WithContext(c.Request.Context()).Select("id", "status").Where("id IN ? AND status = ?", channelIDs, common.ChannelStatusEnabled).Find(&channels).Error; err != nil || len(channels) == 0 {
		return "", false
	}
	enabledChannels := make(map[int]bool, len(channels))
	for _, ch := range channels {
		enabledChannels[ch.Id] = true
	}
	availableGroups := make(map[string]bool)
	for _, binding := range bindings {
		if enabledChannels[binding.ChannelId] {
			availableGroups[binding.Group] = true
		}
	}
	if len(availableGroups) == 0 {
		return "", false
	}

	if privGroup, ok := service.ResolveInfluencerModelPrivateGroup(modelName, surface); ok && availableGroups[privGroup] && service.CanRouteInfluencerPrivateGroup(privGroup) {
		return privGroup, true
	}

	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	if userGroup == "" {
		userGroup = c.GetString("group")
	}

	candidates := make([]string, 0, 8)
	for _, g := range service.GetUserAutoGroup(userGroup) {
		if !slices.Contains(candidates, g) {
			candidates = append(candidates, g)
		}
	}
	if userGroup != "" && !slices.Contains(candidates, userGroup) {
		candidates = append(candidates, userGroup)
	}
	usable := service.GetUserUsableGroups(userGroup)
	usableKeys := make([]string, 0, len(usable))
	for k := range usable {
		usableKeys = append(usableKeys, k)
	}
	slices.Sort(usableKeys)
	for _, k := range usableKeys {
		if !slices.Contains(candidates, k) {
			candidates = append(candidates, k)
		}
	}

	for _, candidate := range candidates {
		if availableGroups[candidate] && service.IsUserSelectableGroup(userGroup, candidate) {
			return candidate, true
		}
	}
	return "", false
}

func resolveInfluencerCLIOptionsModels(c *gin.Context, legacyText, legacyRef bool, surface service.InfluencerSurface, groupRatios map[string]float64) ([]gin.H, bool, bool) {
	items := make([]gin.H, 0, len(influencerCLICharacterModelSpecs))
	anyNewText := false
	anyNewRef := false
	for _, spec := range influencerCLICharacterModelSpecs {
		available := false
		resolvedGroup := ""
		supportsRef := spec.SupportsReference
		maxRefs := spec.MaxReferenceImages
		if spec.ID == influencerImageModel {
			available = legacyText
			if available {
				resolvedGroup = influencerImageGroup
			}
			supportsRef = legacyRef
			if !legacyRef {
				maxRefs = 0
			}
		} else {
			resolvedGroup, available = resolveInfluencerCLIImageModelGroupForSurface(c, spec.ID, surface)
			if available {
				anyNewText = true
				if supportsRef {
					anyNewRef = true
				}
			}
		}
		entry := gin.H{
			"id":                   spec.ID,
			"available":            available,
			"supports_reference":   supportsRef,
			"max_reference_images": maxRefs,
			"resolutions":          spec.Resolutions,
			"default_resolution":   spec.DefaultResolution,
			"aspect_ratios":        spec.AspectRatios,
		}
		if len(spec.Versions) > 0 {
			entry["versions"] = spec.Versions
			entry["default_version"] = spec.DefaultVersion
		}
		if available && resolvedGroup != "" {
			if quote := sanitizeInfluencerOptionsQuote(model.ResolveModelBillingQuoteForGroup(spec.ID, resolvedGroup, groupRatios), true); quote != nil {
				entry["billing_quote"] = quote
			}
		}
		items = append(items, entry)
	}
	return items, anyNewText, anyNewRef
}

type influencerCLIMultiViewRequest struct {
	RequestID string `json:"request_id"`
	Surface   string `json:"surface,omitempty"`
}

type influencerCLIVideoRequest struct {
	RequestID       string   `json:"request_id"`
	Surface         string   `json:"surface,omitempty"`
	Mode            string   `json:"mode,omitempty"`
	CharacterTaskID string   `json:"character_task_id,omitempty"`
	ImageURLs       []string `json:"image_urls,omitempty"`
	ImageTags       []string `json:"image_tags,omitempty"`
	VideoURL        string   `json:"video_url,omitempty"`
	VideoTaskID     string   `json:"video_task_id,omitempty"`
	Resolution      string   `json:"resolution,omitempty"`
	QualityTier     string   `json:"quality_tier,omitempty"`
	AspectRatio     *string  `json:"aspect_ratio,omitempty"`
	Prompt          string   `json:"prompt,omitempty"`
	// DurationSec is the analysis-derived output length for mode=recreate. Other
	// modes derive their duration from the reference clip and ignore it.
	DurationSec    int    `json:"duration_sec,omitempty"`
	SourceImportID string `json:"source_import_id,omitempty"`
	RecTraceID     string `json:"rec_trace_id,omitempty"`
}

// Product routes use enabled catalog bindings and the account's usable groups;
// no request-provided model, group or routing header participates in selection.
func influencerCLIRouteAvailable(c *gin.Context, modelName, group string) bool {
	return len(influencerCLIEnabledRouteChannelIDs(c, modelName, group)) > 0
}

func influencerCLIVideoRouteAvailable(c *gin.Context, modelName, group, resolution string, requireReferenceVideo bool) bool {
	channelIDs := influencerCLIEnabledRouteChannelIDs(c, modelName, group)
	if len(channelIDs) == 0 {
		return false
	}
	rules := modelcontracts.ActiveVideoCapabilities()
	if rules == nil || !rules.Managed(modelName) {
		return true
	}
	slots := map[string]int{"prompt": 1, "reference_images": 1}
	if requireReferenceVideo {
		slots["reference_videos"] = 1
	}
	probeReq := modelcontracts.VideoRequest{
		Operation: "video_multi_ref",
		Slots:     slots,
		Parameters: map[string]any{
			"resolution":   resolution,
			"duration":     influencerMotionMinSeconds,
			"aspect_ratio": influencerMotionAspectRatio,
		},
	}
	for _, channelID := range channelIDs {
		if rules.Accepts(modelName, channelID, probeReq) {
			return true
		}
	}
	return false
}

func influencerCLIEnabledRouteChannelIDs(c *gin.Context, modelName, group string) []int {
	userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
	if userGroup == "" {
		userGroup = c.GetString("group")
	}
	if model.DB == nil || (!service.IsUserSelectableGroup(userGroup, group) && !service.CanRouteInfluencerPrivateGroup(group)) {
		return nil
	}
	var bindings []model.Ability
	if err := model.DB.WithContext(c.Request.Context()).Where(&model.Ability{Model: modelName, Group: group, Enabled: true}).Find(&bindings).Error; err != nil || len(bindings) == 0 {
		return nil
	}
	ids := make([]int, 0, len(bindings))
	for _, binding := range bindings {
		ids = append(ids, binding.ChannelId)
	}
	var channels []model.Channel
	if err := model.DB.WithContext(c.Request.Context()).Select("id", "status").Where("id IN ?", ids).Find(&channels).Error; err != nil {
		return nil
	}
	enabledIDs := make([]int, 0, len(channels))
	for _, channel := range channels {
		if channel.Status != common.ChannelStatusEnabled {
			continue
		}
		enabledIDs = append(enabledIDs, channel.Id)
	}
	return enabledIDs
}

// Capability reads use the same native preparation as submission, isolated from
// the caller's headers, channel exclusions, response and routing context.
func influencerCLIImageRouteAvailable(c *gin.Context, reference bool) bool {
	probe, _ := gin.CreateTestContext(httptest.NewRecorder())
	probe.Keys = c.Copy().Keys
	probe.Request = c.Request.Clone(c.Request.Context())
	if constraints, ok := common.GetContextKeyType[*dto.ChannelConstraints](c, constant.ContextKeyChannelConstraints); ok && constraints != nil {
		common.SetContextKey(probe, constant.ContextKeyChannelConstraints, &dto.ChannelConstraints{
			Pins:    append([]dto.ChannelPin(nil), constraints.Pins...),
			Filters: append([]dto.ChannelFilter(nil), constraints.Filters...),
		})
	}
	mode := "text"
	if reference {
		mode = "reference"
	}
	probe.Set(ctxInfluencerImageMode, mode)
	probe.Set(helper.ImageTaskRequestSizeContextKey, influencerImagePixels)
	return prepareInfluencerSheetRouting(probe, influencerImageModel, influencerImageGroup, reference)
}

func normalizeCharacterDesignResolution(raw string, allowed []string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	for _, option := range allowed {
		if strings.EqualFold(trimmed, option) {
			return option, true
		}
	}
	return "", false
}

func characterModelMatchesDesign(spec influencerCLICharacterModelSpec, viewMode, aspectRatio, reqRes, reqModelVersion string, refCount int) bool {
	if refCount > spec.MaxReferenceImages {
		return false
	}
	if reqModelVersion != "" && spec.ID != "gpt-image-2.6" {
		return false
	}
	if spec.ID == influencerImageModel && viewMode != influencer.IdentityViewModeDualSheet {
		return false
	}
	if !slices.Contains(spec.AspectRatios, aspectRatio) {
		return false
	}
	if reqRes != "" {
		if _, ok := normalizeCharacterDesignResolution(reqRes, spec.Resolutions); !ok {
			return false
		}
	}
	return true
}

func resolveCharacterDesignResolutionForSpec(spec influencerCLICharacterModelSpec, viewMode, reqRes string) string {
	if reqRes != "" {
		if norm, ok := normalizeCharacterDesignResolution(reqRes, spec.Resolutions); ok {
			return norm
		}
	}
	preferred := influencer.IdentityViewModeDefaultResolution(viewMode)
	if norm, ok := normalizeCharacterDesignResolution(preferred, spec.Resolutions); ok {
		return norm
	}
	return spec.DefaultResolution
}

func PostInfluencerCLICharacter(c *gin.Context) {
	defer discardUnacceptedInfluencerImages(c)
	var req influencerCLICharacterRequest
	if !decodeInfluencerCLIRequest(
		c,
		&req,
		"request_id",
		"surface",
		"tier",
		"selection",
		"brief",
		"image_url",
		"model",
		"model_version",
		"view_mode",
		"prompt",
		"aspect_ratio",
		"framing",
		"resolution",
		"reference_images",
		"identity_lock",
		"use_free_onboarding_multiview",
	) {
		return
	}
	surface, ok := resolveInfluencerRequestSurface(c, req.Surface)
	if !ok {
		return
	}

	req.Tier = strings.TrimSpace(req.Tier)
	req.Brief = strings.TrimSpace(req.Brief)
	req.ImageURL = strings.TrimSpace(req.ImageURL)
	req.Model = common.ResolveModelWireAlias(strings.TrimSpace(req.Model))
	req.ModelVersion = strings.TrimSpace(req.ModelVersion)
	req.ViewMode = strings.TrimSpace(req.ViewMode)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.AspectRatio = strings.TrimSpace(req.AspectRatio)
	req.Framing = strings.TrimSpace(req.Framing)
	req.Resolution = strings.TrimSpace(req.Resolution)

	if service.UsesSharedAppBilling(surface) {
		common.SetContextKey(c, constant.ContextKeyAppBillingSurface, "app")
	}
	if req.UseFreeOnboardingMultiview && surface != service.InfluencerSurfaceApp {
		influencerError(c, http.StatusBadRequest, "invalid_request", "use_free_onboarding_multiview is only available on app surface")
		return
	}
	if req.UseFreeOnboardingMultiview && !setting.IsAppBillingEnabled() {
		influencerError(c, http.StatusServiceUnavailable, "app_billing_disabled", "app billing is currently disabled")
		return
	}

	if surface == service.InfluencerSurfaceApp && req.Tier != "" && influencer.IsAnimalTier(req.Tier) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "animal character tiers are not supported on app surface")
		return
	}

	isDesignFlow := req.Model != "" ||
		req.ModelVersion != "" ||
		req.ViewMode != "" ||
		req.Prompt != "" ||
		req.AspectRatio != "" ||
		req.Framing != "" ||
		req.Resolution != "" ||
		len(req.ReferenceImages) > 0 ||
		req.IdentityLock != nil

	if !isDesignFlow {
		if req.UseFreeOnboardingMultiview {
			influencerError(c, http.StatusBadRequest, "invalid_request", "use_free_onboarding_multiview requires gpt-image-2.6 flare 2K turnaround_3 or multiview_8 with a reference image")
			return
		}
		if req.Tier == "" {
			req.Tier = "normal"
		}
		if req.Selection == nil {
			req.Selection = influencer.Selection{}
		}
		intent := req
		intent.RequestID = ""
		if strings.TrimSpace(req.Surface) == "" {
			intent.Surface = ""
		} else {
			intent.Surface = string(surface)
		}
		payloadHash, ok := influencerCLIHash(c, req.RequestID, gin.H{"kind": "character", "input": intent})
		if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerWriteForSurface(c, surface) {
			return
		}
		request := influencerSheetRequest{Model: influencerImageModel, Tier: req.Tier, Selection: req.Selection, Brief: req.Brief, ImageURL: req.ImageURL}
		out, meta, code, err := buildInfluencerSheet(request)
		if err != nil {
			influencerError(c, http.StatusBadRequest, code, err.Error())
			return
		}
		if !prepareInfluencerImageInputs(c, request, out) {
			return
		}
		if !prepareInfluencerSheetRouting(c, influencerImageModel, influencerImageGroup, req.ImageURL != "") {
			return
		}
		path := "/pg/images/generations"
		if req.ImageURL != "" {
			path = "/pg/images/edits"
		}
		acceptInfluencerCLIRequest(c, req.RequestID, payloadHash, influencerImageGroup, path, ActionInfluencerSheet, out, meta)
		return
	}

	if req.Prompt != "" && req.Brief != "" && req.Prompt != req.Brief {
		influencerError(c, http.StatusBadRequest, "invalid_request", "prompt and brief must match when both are provided")
		return
	}
	prompt := req.Prompt
	if prompt == "" {
		prompt = req.Brief
	}
	if utf8.RuneCountInString(prompt) > 4000 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "prompt exceeds 4000 characters")
		return
	}

	if req.ImageURL != "" && len(req.ReferenceImages) > 0 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "provide either image_url or reference_images, not both")
		return
	}
	refs := make([]influencerCLIReferenceImage, 0, max(len(req.ReferenceImages), 1))
	if len(req.ReferenceImages) > 0 {
		seenSlots := make(map[string]struct{}, len(req.ReferenceImages))
		for _, item := range req.ReferenceImages {
			refURL := strings.TrimSpace(item.URL)
			slot := strings.TrimSpace(item.Slot)
			if refURL == "" {
				influencerError(c, http.StatusBadRequest, "invalid_request", "reference_images url is required")
				return
			}
			if !influencer.ValidIdentityReferenceSlot(slot) {
				influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported reference slot: "+slot)
				return
			}
			if slot != "" {
				if _, dup := seenSlots[slot]; dup {
					influencerError(c, http.StatusBadRequest, "invalid_request", "duplicate reference slot: "+slot)
					return
				}
				seenSlots[slot] = struct{}{}
			}
			refs = append(refs, influencerCLIReferenceImage{URL: refURL, Slot: slot})
		}
	} else if req.ImageURL != "" {
		refs = append(refs, influencerCLIReferenceImage{URL: req.ImageURL, Slot: influencer.IdentityRefSlotFront})
	}
	if len(refs) > 4 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "at most 4 reference images are supported")
		return
	}

	viewMode := req.ViewMode
	if viewMode == "" {
		viewMode = influencer.IdentityViewModeDualSheet
	}
	if !influencer.ValidIdentityViewMode(viewMode) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported view_mode: "+viewMode)
		return
	}
	allowedRatios := influencer.IdentityViewModeAllowedRatios(viewMode)
	aspectRatio := req.AspectRatio
	if aspectRatio == "" {
		aspectRatio = allowedRatios[0]
	}
	if !slices.Contains(allowedRatios, aspectRatio) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "aspect_ratio is not supported for selected view_mode")
		return
	}

	framing := req.Framing
	if viewMode == influencer.IdentityViewModePortrait {
		if framing == "" {
			framing = "half_body"
		}
		if !influencer.ValidStylingFraming(framing) {
			influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported framing: "+framing)
			return
		}
	} else if framing != "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "framing is only supported for portrait view_mode")
		return
	}

	tier := req.Tier
	if tier == "" {
		tier = "normal"
	}
	selection, verr := influencer.ValidateSelection(tier, req.Selection)
	if verr != nil {
		influencerError(c, http.StatusBadRequest, "invalid_selection", verr.Error())
		return
	}
	if len(selection) == 0 && prompt == "" && len(refs) == 0 && !influencer.IsAnimalTier(tier) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "provide a prompt, pick at least one option, or attach a reference image")
		return
	}

	identityLock := len(refs) > 0
	if req.IdentityLock != nil {
		identityLock = *req.IdentityLock
	}

	normalizedReqRes := ""
	if req.Resolution != "" {
		norm, ok := normalizeCharacterDesignResolution(req.Resolution, []string{"1K", "1.5K", "2K"})
		if !ok {
			influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported resolution tier")
			return
		}
		normalizedReqRes = norm
	}

	normalizedModelVersion := ""
	if req.ModelVersion != "" {
		normVer := strings.ToLower(req.ModelVersion)
		if normVer != "flare" && normVer != "sunburst" {
			influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported model_version: "+req.ModelVersion)
			return
		}
		normalizedModelVersion = normVer
	}

	var explicitSpec influencerCLICharacterModelSpec
	if req.Model != "" {
		var found bool
		explicitSpec, found = findInfluencerCLICharacterModelSpec(req.Model)
		if !found {
			influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported character model: "+req.Model)
			return
		}
		if !characterModelMatchesDesign(explicitSpec, viewMode, aspectRatio, normalizedReqRes, normalizedModelVersion, len(refs)) {
			influencerError(c, http.StatusBadRequest, "invalid_request", "selected model does not support the requested view_mode, resolution, model_version, or reference images")
			return
		}
	} else {
		anyCatalogMatch := false
		for _, spec := range influencerCLICharacterModelSpecs {
			if isNanoBananaImageModel(spec.ID) {
				continue
			}
			if characterModelMatchesDesign(spec, viewMode, aspectRatio, normalizedReqRes, normalizedModelVersion, len(refs)) {
				anyCatalogMatch = true
				break
			}
		}
		if !anyCatalogMatch {
			influencerError(c, http.StatusBadRequest, "invalid_request", "no character model supports the requested combination of view_mode, resolution, model_version, and reference images")
			return
		}
	}

	designIntent := gin.H{
		"kind":             "character_design",
		"tier":             tier,
		"selection":        selection,
		"prompt":           prompt,
		"model":            req.Model,
		"view_mode":        viewMode,
		"aspect_ratio":     aspectRatio,
		"framing":          framing,
		"resolution":       normalizedReqRes,
		"reference_images": refs,
		"identity_lock":    identityLock,
	}
	if normalizedModelVersion != "" {
		designIntent["model_version"] = normalizedModelVersion
	}
	if strings.TrimSpace(req.Surface) != "" {
		designIntent["surface"] = string(surface)
	}
	if req.UseFreeOnboardingMultiview {
		designIntent["use_free_onboarding_multiview"] = true
	}
	payloadHash, ok := influencerCLIHash(c, req.RequestID, designIntent)
	if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerWriteForSurface(c, surface) {
		return
	}

	var selectedSpec influencerCLICharacterModelSpec
	var resolvedGroup string
	if req.Model != "" {
		selectedSpec = explicitSpec
		if selectedSpec.ID == influencerImageModel {
			if !influencerCLIImageRouteAvailable(c, len(refs) > 0) {
				if len(refs) > 0 {
					influencerError(c, http.StatusServiceUnavailable, "reference_route_unavailable", "reference image route is unavailable")
				} else {
					influencerError(c, http.StatusServiceUnavailable, "generation_route_unavailable", "image generation route is unavailable")
				}
				return
			}
			resolvedGroup = influencerImageGroup
		} else {
			var routeOK bool
			resolvedGroup, routeOK = resolveInfluencerCLIImageModelGroupForSurface(c, selectedSpec.ID, surface)
			if !routeOK {
				if len(refs) > 0 {
					influencerError(c, http.StatusServiceUnavailable, "reference_route_unavailable", "reference image route is unavailable")
				} else {
					influencerError(c, http.StatusServiceUnavailable, "generation_route_unavailable", "image generation route is unavailable")
				}
				return
			}
		}
	} else {
		foundRoute := false
		if gptSpec, ok := findInfluencerCLICharacterModelSpec(influencerDefaultDesignImageModel); ok &&
			characterModelMatchesDesign(gptSpec, viewMode, aspectRatio, normalizedReqRes, normalizedModelVersion, len(refs)) {
			if group, routeOK := resolveInfluencerCLIImageModelGroupForSurface(c, gptSpec.ID, surface); routeOK {
				selectedSpec = gptSpec
				resolvedGroup = group
				foundRoute = true
			}
		} else {
			for _, candidate := range influencerCLICharacterModelSpecs {
				if candidate.ID == influencerDefaultDesignImageModel || isNanoBananaImageModel(candidate.ID) {
					continue
				}
				if !characterModelMatchesDesign(candidate, viewMode, aspectRatio, normalizedReqRes, normalizedModelVersion, len(refs)) {
					continue
				}
				if candidate.ID == influencerImageModel {
					if influencerCLIImageRouteAvailable(c, len(refs) > 0) {
						selectedSpec = candidate
						resolvedGroup = influencerImageGroup
						foundRoute = true
						break
					}
					continue
				}
				if group, ok := resolveInfluencerCLIImageModelGroupForSurface(c, candidate.ID, surface); ok {
					selectedSpec = candidate
					resolvedGroup = group
					foundRoute = true
					break
				}
			}
		}
		if !foundRoute {
			if len(refs) > 0 {
				influencerError(c, http.StatusServiceUnavailable, "reference_route_unavailable", "reference image route is unavailable")
			} else {
				influencerError(c, http.StatusServiceUnavailable, "generation_route_unavailable", "image generation route is unavailable")
			}
			return
		}
	}

	resolvedResolution := resolveCharacterDesignResolutionForSpec(selectedSpec, viewMode, normalizedReqRes)

	resolvedVersionCheck := normalizedModelVersion
	if selectedSpec.ID == "gpt-image-2.6" && resolvedVersionCheck == "" {
		resolvedVersionCheck = "flare"
	}
	isMultiview2KFlare := selectedSpec.ID == "gpt-image-2.6" &&
		resolvedVersionCheck == "flare" &&
		strings.EqualFold(resolvedResolution, "2K") &&
		(viewMode == "turnaround_3" || viewMode == "multiview_8")
	if req.UseFreeOnboardingMultiview {
		if !isMultiview2KFlare || len(refs) == 0 {
			influencerError(c, http.StatusBadRequest, "invalid_request", "use_free_onboarding_multiview requires gpt-image-2.6 flare 2K turnaround_3 or multiview_8 with a reference image")
			return
		}
		common.SetContextKey(c, constant.ContextKeyAppBenefitCandidate, &dto.AppBenefitCandidate{
			Kind:       dto.AppBenefitFreeMultiview,
			Strict:     true,
			DeviceHash: service.HashAppDeviceID(c.GetHeader("X-Starmiro-Device-Id")),
		})
	} else if service.UsesSharedAppBilling(surface) && isMultiview2KFlare {
		common.SetContextKey(c, constant.ContextKeyAppBenefitCandidate, &dto.AppBenefitCandidate{
			Kind:   dto.AppBenefitQuarterly2KMultiview,
			Strict: false,
		})
	}

	promptRefs := make([]influencer.IdentityReferenceInput, 0, len(refs))
	refURLs := make([]string, 0, len(refs))
	for _, ref := range refs {
		promptRefs = append(promptRefs, influencer.IdentityReferenceInput{Slot: ref.Slot})
		refURLs = append(refURLs, ref.URL)
	}
	compiledPrompt := influencer.BuildIdentityDesignPrompt(influencer.IdentityDesignPromptInput{
		ViewMode:     viewMode,
		AspectRatio:  aspectRatio,
		Framing:      framing,
		Prompt:       prompt,
		Tier:         tier,
		Selection:    selection,
		References:   promptRefs,
		IdentityLock: identityLock,
	})

	if selectedSpec.ID == influencerImageModel {
		singleImageURL := ""
		if len(refURLs) > 0 {
			singleImageURL = refURLs[0]
		}
		request := influencerSheetRequest{Model: influencerImageModel, Tier: tier, Selection: selection, Brief: prompt, ImageURL: singleImageURL}
		out, meta, code, err := buildInfluencerSheet(request)
		if err != nil {
			influencerError(c, http.StatusBadRequest, code, err.Error())
			return
		}
		if err := helper.ValidateGPTImagePrompt(influencerImageModel, compiledPrompt); err != nil {
			influencerError(c, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		out["prompt"] = compiledPrompt
		if !prepareInfluencerImageInputs(c, request, out) {
			return
		}
		if !prepareInfluencerSheetRouting(c, influencerImageModel, influencerImageGroup, singleImageURL != "") {
			return
		}
		meta["model"] = selectedSpec.ID
		meta["view_mode"] = viewMode
		meta["aspect_ratio"] = aspectRatio
		meta["resolution"] = resolvedResolution
		meta["identity_lock"] = identityLock
		if prompt != "" {
			meta["user_prompt"] = prompt
		}
		if len(refs) > 0 {
			meta["reference_images"] = refs
		}
		path := "/pg/images/generations"
		if singleImageURL != "" {
			path = "/pg/images/edits"
		}
		acceptInfluencerCLIRequest(c, req.RequestID, payloadHash, influencerImageGroup, path, ActionInfluencerSheet, out, meta)
		return
	}

	ctx := c.Request.Context()
	userID := c.GetInt("id")
	for _, refURL := range refURLs {
		if _, err := service.ResolveInfluencerImageSourceExpiry(ctx, userID, refURL); err != nil {
			influencerError(c, http.StatusBadRequest, "invalid_reference_image", err.Error())
			return
		}
		if err := service.ValidateInfluencerReference(ctx, refURL, influencerReferenceHTTPClient); err != nil {
			influencerError(c, http.StatusBadRequest, "invalid_reference_image", err.Error())
			return
		}
	}

	out := map[string]any{
		"model":  selectedSpec.ID,
		"prompt": compiledPrompt,
		"n":      1,
	}
	resolvedCharacterVersion := ""
	switch selectedSpec.ID {
	case "gpt-image-2.6":
		resolvedCharacterVersion = "flare"
		if normalizedModelVersion != "" {
			resolvedCharacterVersion = normalizedModelVersion
		}
		out["size"] = aspectRatio
		out["resolution"] = strings.ToLower(resolvedResolution)
		out["version"] = resolvedCharacterVersion
	case "nano-banana-2-1":
		out["size"] = aspectRatio
		out["resolution"] = strings.ToUpper(resolvedResolution)
	case "nano-banana-2-lite":
		out["aspect_ratio"] = aspectRatio
	case "nano-banana-3", "nano-banana-2", "nano-banana-pro":
		out["aspect_ratio"] = aspectRatio
		out["resolution"] = strings.ToUpper(resolvedResolution)
	case "seedream-5-5":
		out["size"] = strings.ToUpper(resolvedResolution)
	}

	path := "/pg/images/generations"
	maxAttempts := influencerGenerationAttemptLimit()
	if len(refURLs) > 0 {
		out["image_urls"] = refURLs
		path = "/pg/images/edits"
	}

	routing := &model.GenerationRoutingPolicy{
		Mode:        model.GenerationRoutingGroup,
		Groups:      []string{resolvedGroup},
		MaxAttempts: maxAttempts,
	}
	c.Set(ctxInfluencerRouting, routing)
	applyInfluencerRoutingContext(c, routing)

	meta := map[string]any{
		"tier":          tier,
		"selection":     selection,
		"brief":         prompt,
		"model":         selectedSpec.ID,
		"view_mode":     viewMode,
		"aspect_ratio":  aspectRatio,
		"resolution":    resolvedResolution,
		"identity_lock": identityLock,
		"size":          aspectRatio,
	}
	if resolvedCharacterVersion != "" {
		meta["model_version"] = resolvedCharacterVersion
	}
	if prompt != "" {
		meta["user_prompt"] = prompt
	}
	if framing != "" {
		meta["framing"] = framing
	}
	if len(refs) > 0 {
		meta["reference_images"] = refs
	}
	acceptInfluencerCLIRequest(c, req.RequestID, payloadHash, resolvedGroup, path, ActionInfluencerSheet, out, meta)
}

func PostInfluencerCLIMultiView(c *gin.Context) {
	defer discardUnacceptedInfluencerImages(c)
	var req influencerCLIMultiViewRequest
	if !decodeInfluencerCLIRequest(c, &req, "request_id", "surface") {
		return
	}
	surface, ok := resolveInfluencerRequestSurface(c, req.Surface)
	if !ok {
		return
	}
	if service.UsesSharedAppBilling(surface) {
		common.SetContextKey(c, constant.ContextKeyAppBillingSurface, "app")
	}
	parentID := strings.TrimSpace(c.Param("task_id"))
	mvIntent := gin.H{"kind": "multiview", "parent_task_id": parentID}
	if strings.TrimSpace(req.Surface) != "" {
		mvIntent["surface"] = string(surface)
	}
	payloadHash, ok := influencerCLIHash(c, req.RequestID, mvIntent)
	if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerWriteForSurface(c, surface) {
		return
	}
	parent, ok := ownedInfluencerCLITask(c, parentID)
	if !ok {
		return
	}
	if !influencerCLIOriginalCharacter(parent) {
		influencerError(c, http.StatusBadRequest, "invalid_parent_character", "multiview requires a completed original character")
		return
	}
	parentMeta, _ := parseInfluencerTaskMeta(parent.Properties.Input)
	if parentMeta.Tier == "" {
		parentMeta.Tier = "normal"
	}
	selection, err := influencer.ValidateSelection(parentMeta.Tier, parentMeta.Selection)
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_parent_character", "the saved character's options are unsupported")
		return
	}
	imageURL, ok := influencerCLIArtifactURL(c, parent, "image")
	if !ok {
		return
	}
	request := influencerSheetRequest{Model: influencerImageModel, Tier: parentMeta.Tier, Selection: selection, Brief: parentMeta.Brief, ImageURL: imageURL, ImageMode: "reference"}
	out, meta, code, err := buildInfluencerSheet(request)
	if err != nil {
		influencerError(c, http.StatusBadRequest, code, err.Error())
		return
	}
	out["prompt"] = influencer.BuildMultiViewPromptForTier(parentMeta.Tier, selection, parentMeta.Brief)
	if !prepareInfluencerImageInputs(c, request, out) {
		return
	}
	if !prepareInfluencerSheetRouting(c, influencerImageModel, influencerImageGroup, true) {
		return
	}
	meta["kind"], meta["parent_task_id"], meta["size"] = influencerTaskKindMultiView, parent.TaskID, influencerMultiViewSize
	if parentMeta.Seed > 0 {
		meta["seed"] = parentMeta.Seed
	}
	acceptInfluencerCLIRequest(c, req.RequestID, payloadHash, influencerImageGroup, "/pg/images/edits", ActionInfluencerSheet, out, meta)
}

func influencerCLIArtifactURL(c *gin.Context, task *model.Task, kind string) (string, bool) {
	if task.Status != model.TaskStatusSuccess {
		influencerError(c, http.StatusBadRequest, "creation_material_unavailable", "reference creation has not completed")
		return "", false
	}
	artifacts, err := influencerCLIArtifacts(task)
	if err != nil {
		influencerError(c, http.StatusServiceUnavailable, "artifact_projection_unavailable", "reference creation artifacts are temporarily unavailable")
		return "", false
	}
	for _, artifact := range artifacts {
		if artifact.Type == kind && artifact.ContentURL != "" {
			return artifact.ContentURL, true
		}
	}
	influencerError(c, http.StatusBadRequest, "creation_material_unavailable", "reference creation has no usable "+kind+" artifact")
	return "", false
}

func PostInfluencerCLIVideo(c *gin.Context) {
	var req influencerCLIVideoRequest
	if !decodeInfluencerCLIRequest(c, &req, "request_id", "surface", "mode", "character_task_id", "image_urls", "image_tags", "video_url", "video_task_id", "resolution", "quality_tier", "aspect_ratio", "prompt", "duration_sec", "source_import_id", "rec_trace_id") {
		return
	}
	surface, ok := resolveInfluencerRequestSurface(c, req.Surface)
	if !ok {
		return
	}
	c.Set("influencer_request_surface", string(surface))
	if service.UsesSharedAppBilling(surface) {
		common.SetContextKey(c, constant.ContextKeyAppBillingSurface, "app")
	}
	req.Mode, req.Resolution = strings.TrimSpace(req.Mode), strings.TrimSpace(req.Resolution)
	if req.Mode == "" {
		req.Mode = "motion"
	}
	if req.Resolution == "" {
		req.Resolution = influencerMotionDefaultResolution
	}
	normalizedTier, tierOK := service.NormalizeInfluencerVideoQualityTier(req.QualityTier)
	if tierOK {
		req.QualityTier = normalizedTier
	} else {
		req.QualityTier = strings.TrimSpace(req.QualityTier)
	}
	req.CharacterTaskID, req.VideoTaskID, req.VideoURL, req.Prompt = strings.TrimSpace(req.CharacterTaskID), strings.TrimSpace(req.VideoTaskID), strings.TrimSpace(req.VideoURL), strings.TrimSpace(req.Prompt)
	req.SourceImportID = strings.TrimSpace(req.SourceImportID)
	req.RecTraceID = strings.TrimSpace(req.RecTraceID)
	if req.SourceImportID != "" && !isValidResearchImportID(req.SourceImportID) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid source_import_id")
		return
	}
	if len(req.RecTraceID) > influencerFeedMaxTraceLen {
		influencerError(c, http.StatusBadRequest, "invalid_request", "rec_trace_id is too long")
		return
	}
	for i := range req.ImageURLs {
		req.ImageURLs[i] = strings.TrimSpace(req.ImageURLs[i])
		if req.ImageURLs[i] == "" {
			influencerError(c, http.StatusBadRequest, "invalid_request", "image_urls cannot contain empty images")
			return
		}
	}
	if len(req.ImageTags) > len(req.ImageURLs) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "image_tags exceeds image_urls")
		return
	}
	for i := range req.ImageTags {
		req.ImageTags[i] = strings.TrimSpace(req.ImageTags[i])
		if utf8.RuneCountInString(req.ImageTags[i]) > influencerMotionMaxTagLen {
			influencerError(c, http.StatusBadRequest, "invalid_request", "image_tags entry is too long")
			return
		}
	}
	if req.AspectRatio != nil {
		value := strings.TrimSpace(*req.AspectRatio)
		req.AspectRatio = &value
	}
	intent := req
	intent.RequestID = ""
	intent.SourceImportID = ""
	intent.RecTraceID = ""
	if strings.TrimSpace(req.Surface) == "" {
		intent.Surface = ""
	} else {
		intent.Surface = string(surface)
	}
	payloadHash, ok := influencerCLIHash(c, req.RequestID, gin.H{"kind": "video", "input": intent})
	if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerWriteForSurface(c, surface) {
		return
	}
	// Validate mode and resolution before checking capability availability so bad inputs still return 400.
	if req.Mode != "motion" && req.Mode != "replace" && req.Mode != influencerMotionModeRecreate {
		influencerError(c, http.StatusBadRequest, "invalid_request", "mode must be motion, replace or recreate")
		return
	}
	// fork: viral recreation sends no reference clip to the video model, so the
	// clip is optional here; motion and replace still require exactly one source.
	if req.Mode != influencerMotionModeRecreate {
		if (req.VideoURL == "") == (req.VideoTaskID == "") {
			influencerError(c, http.StatusBadRequest, "invalid_request", "provide exactly one of video_url or video_task_id")
			return
		}
	} else if req.VideoURL != "" || req.VideoTaskID != "" || strings.TrimSpace(req.Prompt) == "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "viral recreation takes a compiled prompt and images, not a reference video")
		return
	}
	if _, ok := influencerMotionGroups[req.Resolution]; !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "resolution must be 480p, 720p, or 1080p")
		return
	}
	if !tierOK {
		influencerError(c, http.StatusBadRequest, "invalid_request", "quality_tier must be fast or pro")
		return
	}
	if req.QualityTier != "" {
		if req.Resolution != "720p" {
			influencerError(c, http.StatusBadRequest, "invalid_request", "quality_tier is only supported for 720p video generation")
			return
		}
		if surface != service.InfluencerSurfaceApp && surface != service.InfluencerSurfaceWeb {
			influencerError(c, http.StatusBadRequest, "invalid_request", "quality_tier is only supported on app and web surfaces")
			return
		}
	}
	// Resolve the surface-scoped video execution plan (native route preferred;
	// synthesized 720p + post-upscale fallback for 1080p motion/replace).
	plan := resolveInfluencerVideoExecutionPlanForTier(c, req.Resolution, req.Mode, req.QualityTier, surface)
	if !plan.Available {
		influencerError(c, http.StatusServiceUnavailable, "creation_route_unavailable", "a compatible video route is currently unavailable")
		return
	}
	routeGroup := plan.RouteGroup
	images := append([]string{}, req.ImageURLs...)
	imageTags := append([]string{}, req.ImageTags...)
	if req.CharacterTaskID != "" {
		character, ok := ownedInfluencerCLITask(c, req.CharacterTaskID)
		if !ok {
			return
		}
		if !influencerCLIOriginalCharacter(character) {
			influencerError(c, http.StatusBadRequest, "invalid_source_character", "character_task_id must reference a completed original character")
			return
		}
		imageURL, ok := influencerCLIArtifactURL(c, character, "image")
		if !ok {
			return
		}
		images = append([]string{imageURL}, images...)
		if len(imageTags) > 0 {
			imageTags = append([]string{"角色"}, imageTags...)
		}
	}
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
		req.VideoURL, available = influencerCLIArtifactURL(c, video, "video")
		if !available {
			return
		}
	}
	// The common path inspects/fixes media exactly once and carries all ordered images/audio.
	out, meta, prepared, ok := prepareInfluencerMotionRequestWithSurface(c, influencerMotionRequest{Mode: req.Mode, Prompt: req.Prompt, SubjectImageURLs: images, SubjectImageTags: imageTags, SourceTaskID: req.CharacterTaskID, VideoURL: req.VideoURL, Resolution: req.Resolution, QualityTier: req.QualityTier, AspectRatio: req.AspectRatio, DurationSec: req.DurationSec}, true, surface)
	if !ok {
		return
	}
	accepted := false
	defer func() {
		if !accepted {
			prepared.Discard()
		}
	}()
	// CLI motion retains its 4-second minimum on the source clip and bills/renders
	// via the 5s output floor; replace requires 5-30s (checked via video metadata).
	minVideoSeconds := service.GetInfluencerSurfacePolicy(surface).VideoMinInputSeconds
	if req.Mode != influencerMotionModeRecreate && (prepared.Metadata.Duration < minVideoSeconds || (prepared.Metadata.VideoDuration != 0 && prepared.Metadata.VideoDuration < minVideoSeconds)) {
		influencerError(c, http.StatusBadRequest, "reference_video_invalid", fmt.Sprintf("reference video must be between %.0f and 30 seconds, including its actual visual duration", minVideoSeconds))
		return
	}
	if req.VideoTaskID != "" {
		meta["video_task_id"] = req.VideoTaskID
	}
	if req.SourceImportID != "" {
		meta["source_import_id"] = req.SourceImportID
	}
	if req.RecTraceID != "" {
		meta["rec_trace_id"] = req.RecTraceID
	}
	accepted = acceptInfluencerCLIRequest(c, req.RequestID, payloadHash, routeGroup, "/pg/video/generations", ActionInfluencerMotion, out, meta)
}

type influencerCLIStylingRequest struct {
	RequestID                   string                      `json:"request_id"`
	Surface                     string                      `json:"surface,omitempty"`
	Mode                        string                      `json:"mode,omitempty"`
	Model                       string                      `json:"model,omitempty"`
	ModelVersion                string                      `json:"model_version,omitempty"`
	Resolution                  string                      `json:"resolution,omitempty"`
	AspectRatio                 string                      `json:"aspect_ratio,omitempty"`
	ViewMode                    string                      `json:"view_mode,omitempty"`
	Framing                     string                      `json:"framing,omitempty"`
	SubjectImages               []string                    `json:"subject_images"`
	References                  []influencerStylingRefInput `json:"references,omitempty"`
	Selection                   influencer.Selection        `json:"selection,omitempty"`
	PresetID                    string                      `json:"preset_id,omitempty"`
	Prompt                      string                      `json:"prompt,omitempty"`
	UseFreeOnboardingSingleView bool                        `json:"use_free_onboarding_single_view,omitempty"`
}

type influencerCLIStylingModelSpec struct {
	ID                 string
	Versions           []string
	DefaultVersion     string
	MaxReferenceImages int
	Resolutions        []string
	DefaultResolution  string
	AspectRatios       []string
}

var influencerCLIStylingModelSpecs = []influencerCLIStylingModelSpec{
	{
		ID:                 "gpt-image-2.6",
		Versions:           []string{"flare", "sunburst"},
		DefaultVersion:     "flare",
		MaxReferenceImages: 16,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       slices.Clone(influencer.StylingExtendedAspectRatios),
	},
	{
		ID:                 "nano-banana-3",
		MaxReferenceImages: 14,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       slices.Clone(influencer.StylingExtendedAspectRatios),
	},
	{
		ID:                 "nano-banana-2-lite",
		MaxReferenceImages: 14,
		Resolutions:        []string{"1K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"auto", "3:4", "9:16", "1:1", "16:9"},
	},
	{
		ID:                 "nano-banana-2",
		MaxReferenceImages: 14,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"auto", "3:4", "9:16", "1:1", "16:9", "3:2", "4:3"},
	},
	{
		ID:                 "nano-banana-pro",
		MaxReferenceImages: 14,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"auto", "3:4", "9:16", "1:1", "16:9", "3:2", "4:3"},
	},
}

func findInfluencerCLIStylingModelSpec(modelName string) (influencerCLIStylingModelSpec, bool) {
	trimmed := strings.TrimSpace(modelName)
	for _, spec := range influencerCLIStylingModelSpecs {
		if spec.ID == trimmed {
			return spec, true
		}
	}
	return influencerCLIStylingModelSpec{}, false
}

func stylingModelMatchesRequest(spec influencerCLIStylingModelSpec, modelVersion, reqRes, aspectRatio string, totalImages int) bool {
	if totalImages > spec.MaxReferenceImages {
		return false
	}
	if !slices.Contains(spec.AspectRatios, aspectRatio) {
		return false
	}
	if reqRes != "" && !slices.Contains(spec.Resolutions, reqRes) {
		return false
	}
	if modelVersion != "" && !slices.Contains(spec.Versions, modelVersion) {
		return false
	}
	return true
}

func resolveInfluencerCLIStylingOptions(c *gin.Context, surface service.InfluencerSurface, groupRatios map[string]float64) (bool, gin.H) {
	anyAvailable := false
	models := make([]gin.H, 0, len(influencerCLIStylingModelSpecs))
	for _, spec := range influencerCLIStylingModelSpecs {
		resolvedGroup, available := resolveInfluencerCLIImageModelGroupForSurface(c, spec.ID, surface)
		if available {
			anyAvailable = true
		}
		entry := gin.H{
			"id":                   spec.ID,
			"available":            available,
			"max_reference_images": spec.MaxReferenceImages,
			"resolutions":          spec.Resolutions,
			"default_resolution":   spec.DefaultResolution,
			"aspect_ratios":        spec.AspectRatios,
		}
		if len(spec.Versions) > 0 {
			entry["versions"] = spec.Versions
			entry["default_version"] = spec.DefaultVersion
		}
		if available && resolvedGroup != "" {
			if quote := sanitizeInfluencerOptionsQuote(model.ResolveModelBillingQuoteForGroup(spec.ID, resolvedGroup, groupRatios), true); quote != nil {
				entry["billing_quote"] = quote
			}
		}
		models = append(models, entry)
	}
	return anyAvailable, gin.H{
		"taxonomy":                             influencer.StylingTaxonomy(),
		"taxonomy_etag":                        influencer.StylingETag(),
		"default_model":                        "gpt-image-2.6",
		"modes":                                []string{influencer.StylingPromptModeStyling, influencer.StylingPromptModeRetouch},
		"aspect_ratios":                        slices.Clone(influencer.StylingExtendedAspectRatios),
		"default_aspect_ratio":                 "auto",
		"view_modes":                           influencer.IdentityViewModes,
		"default_view_mode":                    influencer.IdentityViewModePortrait,
		"framings":                             []string{"closeup", "half_body", "full_body"},
		"default_framing":                      "half_body",
		"reference_slots":                      []string{"costume", "pose", "scene", "style", "lighting", "accessory", "furniture", "animal", "hair", "makeup"},
		"max_subject_images":                   maxStylingSubjectImages,
		"max_reference_images":                 len(stylingAllowedRefSlots),
		"retouch_supports_multiple_references": true,
		"retouch_max_reference_images":         maxStylingRetouchReferences,
		"retouch_max_total_images":             maxStylingRetouchTotalImages,
		"max_prompt_characters":                maxStylingPromptRunes,
		"models":                               models,
	}
}

const (
	styleExtractModel        = "gpt-image-2.6"
	styleExtractModelVersion = "flare"
	styleExtractResolution   = "1k"
	styleExtractAspectRatio  = "3:4"
)

var styleExtractDimensions = []string{"outfit", "hair", "accessory", "scene", "style"}

func styleExtractPromptForDimension(dimension string) (string, bool) {
	switch dimension {
	case "outfit":
		return "Extract ONLY the outfit actually worn by the main subject into a realistic commercial apparel photograph using an invisible 3D form presentation (ghost mannequin effect) on a seamless light neutral grey studio background. Keep all visible garments assembled as one unified worn ensemble, strictly preserving silhouette, upper-to-lower proportions, tucking, layering order, overlapping edges, waistline, neckline cut, sleeve structure, natural gravity folds, stitching, fabric texture, patterns, and true colors under soft even studio lighting (neutralizing original ambient color cast). Maintain realistic three-dimensional garment volume with natural inner depth and soft interior shadows inside the neckline, cuffs, and hems, with no person, visible skin, mannequin, dress form, hanger, rod, or flat-lay collapse. Present front-facing, upright, and centered with clean studio margins without clipping any visible garment parts. Strictly respect the visible garment length and category from the input: if the input frame crops off at the waist, hips, or upper thigh, finish cleanly with a neat natural hem near the visible crop level — never extend an upper-body top into a dress, never extrapolate a cropped dress into a floor-length gown, and never invent unseen lower garments. Conservatively reconstruct only small areas occluded by hair, arms, or pose strictly from visible tailoring without inventing logos or extra details. Exclude handheld props and detached accessories unless structurally attached to the garment. No text, labels, borders, or watermarks.", true
	case "hair":
		return "Extract ONLY the exact hairstyle, hair color, parting, hairline silhouette, bangs structure if present, length, curl/wave texture, and hair volume cleanly isolated on a neutral faceless mannequin head silhouette against a seamless neutral grey studio background; remove background clutter, jewelry, and wardrobe. No text, no watermarks.", true
	case "accessory":
		return "Extract ONLY the worn or carried fashion accessories (eyewear, bags, earrings, necklaces, hair ornaments, belts, footwear accents) arranged clearly in an editorial flat-lay on a seamless neutral studio surface; preserve exact materials, metal finish, shape, and proportions while removing the person and scene background. No text, no watermarks.", true
	case "scene":
		return "Extract ONLY the empty environment, spatial architecture, lighting mood, ambient color cast, depth, and surface textures as an unobstructed background plate; remove all people and transient foreground subjects while faithfully preserving the original scene composition and atmosphere. No text, no watermarks.", true
	case "style":
		return "Synthesize a pure photography aesthetic and color-grading mood reference card matching this image's tonal curve, shadow softness, highlight rolloff, contrast, grain texture, and lighting signature, composed with subtle studio light geometry and zero text or logos.", true
	case "makeup":
		return "Extract ONLY the makeup look actually worn by the female subject (eyebrows, eyeshadow, eyeliner, lashes, blush placement, contour, lip color/finish, and complexion glow) onto a clean front-facing close-up beauty makeup reference portrait with hair pulled smoothly back away from the face against a seamless light neutral grey studio background under even neutral daylight. Remove background clutter, wardrobe, and jewelry. No text, labels, borders, or watermarks.", true
	case "furniture":
		return "Extract ONLY the main handheld prop, furniture piece, or decorative foreground object clearly visible in the scene into a clean commercial studio product photograph isolated and centered on a seamless light neutral grey studio background under soft even studio lighting. Preserve exact shape, material texture, color, and proportions with no people, hands, body parts, background clutter, text, labels, borders, or watermarks.", true
	default:
		return "", false
	}
}

func elementExtractPromptForSlot(slot string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(slot)) {
	case "costume", "outfit":
		return styleExtractPromptForDimension("outfit")
	case "hair":
		return styleExtractPromptForDimension("hair")
	case "accessory":
		return styleExtractPromptForDimension("accessory")
	case "makeup":
		return styleExtractPromptForDimension("makeup")
	case "scene":
		return styleExtractPromptForDimension("scene")
	case "furniture", "prop":
		return styleExtractPromptForDimension("furniture")
	default:
		return "", false
	}
}

func resolveStyleExtractQuoteUnitUSD(quote *model.BillingQuote) (float64, bool) {
	if quote == nil || len(quote.Groups) == 0 {
		return 0, false
	}
	var entry model.BillingQuoteGroup
	if def, ok := quote.Groups["default"]; ok {
		entry = def
	} else {
		for _, candidate := range quote.Groups {
			entry = candidate
			break
		}
	}
	if entry.UnitUSD != nil && *entry.UnitUSD > 0 {
		return *entry.UnitUSD, true
	}
	var fallbackUSD float64
	for _, tier := range entry.Tiers {
		if tier.UnitUSD <= 0 {
			continue
		}
		if fallbackUSD == 0 {
			fallbackUSD = tier.UnitUSD
		}
		ver := strings.ToLower(fmt.Sprint(tier.When["version"]))
		res := strings.ToUpper(fmt.Sprint(tier.When["resolution"]))
		if res == "" || res == "<nil>" {
			res = strings.ToUpper(fmt.Sprint(tier.When["size"]))
		}
		if strings.EqualFold(strings.TrimSpace(tier.Tier), "1k") && (ver == "" || ver == "<nil>" || ver == styleExtractModelVersion) {
			return tier.UnitUSD, true
		}
		if (ver == "" || ver == "<nil>" || ver == styleExtractModelVersion) && res == "1K" {
			return tier.UnitUSD, true
		}
	}
	if fallbackUSD > 0 {
		return fallbackUSD, true
	}
	return 0, false
}

func resolveInfluencerCLIStyleExtractOptions(c *gin.Context, surface service.InfluencerSurface, groupRatios map[string]float64) (bool, gin.H) {
	resolvedGroup, available := resolveInfluencerCLIImageModelGroupForSurface(c, styleExtractModel, surface)
	opts := gin.H{
		"available":     available,
		"model":         styleExtractModel,
		"model_version": styleExtractModelVersion,
		"resolution":    strings.ToUpper(styleExtractResolution),
		"aspect_ratio":  styleExtractAspectRatio,
		"dimensions":    styleExtractDimensions,
	}
	if available && resolvedGroup != "" {
		if quote := sanitizeInfluencerOptionsQuote(model.ResolveModelBillingQuoteForGroup(styleExtractModel, resolvedGroup, groupRatios), true); quote != nil {
			opts["billing_quote"] = quote
			if unitUSD, ok := resolveStyleExtractQuoteUnitUSD(quote); ok {
				opts["unit_price_usd"] = unitUSD
				opts["credits_per_extract"] = math.Round(unitUSD*10*100) / 100
			}
		}
	}
	return available, opts
}

type influencerCLIStyleExtractRequest struct {
	RequestID     string   `json:"request_id"`
	Surface       string   `json:"surface,omitempty"`
	Dimension     string   `json:"dimension"`
	ImageURL      string   `json:"image_url"`
	SourceKind    string   `json:"source_kind,omitempty"`
	SourceTimeSec *float64 `json:"source_time_sec,omitempty"`
}

func PostInfluencerCLIStyleExtract(c *gin.Context) {
	defer discardUnacceptedInfluencerImages(c)
	var req influencerCLIStyleExtractRequest
	if !decodeInfluencerCLIRequest(c, &req, "request_id", "surface", "dimension", "image_url", "source_kind", "source_time_sec") {
		return
	}
	surface, ok := resolveInfluencerRequestSurface(c, req.Surface)
	if !ok {
		return
	}
	if service.UsesSharedAppBilling(surface) {
		common.SetContextKey(c, constant.ContextKeyAppBillingSurface, "app")
	}
	req.Dimension = strings.ToLower(strings.TrimSpace(req.Dimension))
	prompt, dimOK := styleExtractPromptForDimension(req.Dimension)
	if !dimOK {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported style extract dimension")
		return
	}
	req.ImageURL = strings.TrimSpace(req.ImageURL)
	if req.ImageURL == "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "image_url is required")
		return
	}
	req.SourceKind = strings.ToLower(strings.TrimSpace(req.SourceKind))
	switch req.SourceKind {
	case "", "video_frame", "album", "preset":
	default:
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported source_kind")
		return
	}

	intent := req
	intent.RequestID = ""
	if strings.TrimSpace(req.Surface) == "" {
		intent.Surface = ""
	} else {
		intent.Surface = string(surface)
	}
	payloadHash, ok := influencerCLIHash(c, req.RequestID, gin.H{"kind": influencerTaskKindStyleExtract, "input": intent})
	if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerWriteForSurface(c, surface) {
		return
	}

	resolvedGroup, routeOK := resolveInfluencerCLIImageModelGroupForSurface(c, styleExtractModel, surface)
	if !routeOK {
		influencerError(c, http.StatusServiceUnavailable, "reference_route_unavailable", "style extract image route is unavailable")
		return
	}

	upstreamURL, metaURL, _, _, err := normalizeStylingImageURL(c.Request.Context(), c.GetInt("id"), req.ImageURL)
	if err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_reference_image", err.Error())
		return
	}

	out := map[string]any{
		"model":      styleExtractModel,
		"prompt":     prompt,
		"image_urls": []string{upstreamURL},
		"size":       styleExtractAspectRatio,
		"resolution": styleExtractResolution,
		"version":    styleExtractModelVersion,
		"n":          1,
	}
	meta := map[string]any{
		"kind":       influencerTaskKindStyleExtract,
		"dimension":  req.Dimension,
		"model":      styleExtractModel,
		"surface":    string(surface),
		"image_url":  metaURL,
		"image_urls": []string{metaURL},
		"size":       styleExtractAspectRatio,
		"resolution": strings.ToUpper(styleExtractResolution),
	}
	if req.SourceKind != "" {
		meta["source_kind"] = req.SourceKind
	}
	if req.SourceTimeSec != nil {
		meta["source_time_sec"] = *req.SourceTimeSec
	}

	c.Set("influencer_reference_preflight", "")
	routing := &model.GenerationRoutingPolicy{
		Mode:        model.GenerationRoutingGroup,
		Groups:      []string{resolvedGroup},
		MaxAttempts: influencerGenerationAttemptLimit(),
	}
	c.Set(ctxInfluencerRouting, routing)
	applyInfluencerRoutingContext(c, routing)
	acceptInfluencerCLIRequest(c, req.RequestID, payloadHash, resolvedGroup, "/pg/images/edits", ActionInfluencerSheet, out, meta)
}

func PostInfluencerCLIStyling(c *gin.Context) {
	defer discardUnacceptedInfluencerImages(c)
	var req influencerCLIStylingRequest
	if !decodeInfluencerCLIRequest(
		c,
		&req,
		"request_id",
		"surface",
		"mode",
		"model",
		"model_version",
		"resolution",
		"aspect_ratio",
		"view_mode",
		"framing",
		"subject_images",
		"references",
		"selection",
		"preset_id",
		"prompt",
		"use_free_onboarding_single_view",
	) {
		return
	}

	req.RequestID = strings.TrimSpace(req.RequestID)
	req.Surface = strings.TrimSpace(req.Surface)
	req.Mode = strings.ToLower(strings.TrimSpace(req.Mode))
	req.Model = common.ResolveModelWireAlias(strings.TrimSpace(req.Model))
	req.ModelVersion = strings.TrimSpace(req.ModelVersion)
	req.Resolution = strings.TrimSpace(req.Resolution)
	req.AspectRatio = strings.TrimSpace(req.AspectRatio)
	req.ViewMode = strings.TrimSpace(req.ViewMode)
	req.Framing = strings.TrimSpace(req.Framing)
	req.PresetID = strings.TrimSpace(req.PresetID)
	req.Prompt = strings.TrimSpace(req.Prompt)

	var surface service.InfluencerSurface
	if strings.TrimSpace(req.Surface) == "" {
		surface = resolveDefaultInfluencerSurface(c)
	} else {
		parsedSurface, surfaceOK := service.ParseInfluencerSurface(req.Surface)
		if !surfaceOK {
			influencerError(c, http.StatusBadRequest, "invalid_request", "invalid styling asset surface")
			return
		}
		surface = parsedSurface
	}
	catalogSurface := "cli"
	if req.Surface != "" {
		catalogSurface = string(surface)
	} else if surface != service.InfluencerSurfaceCLI {
		catalogSurface = string(surface)
	}

	if len(req.SubjectImages) == 0 || len(req.SubjectImages) > maxStylingSubjectImages {
		influencerError(c, http.StatusBadRequest, "invalid_request", fmt.Sprintf("subject_images requires 1 to %d reference images", maxStylingSubjectImages))
		return
	}
	for i := range req.SubjectImages {
		trimmed := strings.TrimSpace(req.SubjectImages[i])
		if trimmed == "" {
			influencerError(c, http.StatusBadRequest, "invalid_reference_image", "image URL is required")
			return
		}
		if referencetemplates.IsCatalogTemplateAssetURL(c.Request.Context(), trimmed) {
			influencerError(c, http.StatusBadRequest, "invalid_reference_image", "subject_images cannot use reference templates")
			return
		}
		req.SubjectImages[i] = trimmed
	}

	switch req.Mode {
	case "", influencer.StylingPromptModeStyling, influencer.StylingPromptModeRetouch:
	default:
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported mode: "+req.Mode)
		return
	}
	isRetouch := req.Mode == influencer.StylingPromptModeRetouch
	if isRetouch {
		if len(req.References) > maxStylingRetouchReferences {
			influencerError(c, http.StatusBadRequest, "invalid_request", "too many retouch reference images")
			return
		}
		if len(req.SubjectImages)+len(req.References) > maxStylingRetouchTotalImages {
			influencerError(c, http.StatusBadRequest, "invalid_request", fmt.Sprintf("retouch mode supports at most %d total images", maxStylingRetouchTotalImages))
			return
		}
	} else if len(req.References) > len(stylingAllowedRefSlots) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "too many styling reference images")
		return
	}
	seenSlots := make(map[string]struct{}, len(req.References))
	for i := range req.References {
		req.References[i].Slot = strings.TrimSpace(req.References[i].Slot)
		req.References[i].URL = strings.TrimSpace(req.References[i].URL)
		req.References[i].TemplateID = strings.TrimSpace(req.References[i].TemplateID)
		req.References[i].Variant = strings.TrimSpace(req.References[i].Variant)
		req.References[i].Title = strings.TrimSpace(req.References[i].Title)
		slot := req.References[i].Slot
		if _, allowed := stylingAllowedRefSlots[slot]; !allowed {
			influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported reference slot: "+slot)
			return
		}
		if !isRetouch {
			if _, dup := seenSlots[slot]; dup {
				influencerError(c, http.StatusBadRequest, "invalid_request", "duplicate reference slot: "+slot)
				return
			}
			seenSlots[slot] = struct{}{}
		}
		if req.References[i].URL == "" && (req.References[i].TemplateID == "" || req.References[i].Revision == "") {
			influencerError(c, http.StatusBadRequest, "invalid_reference_image", "reference url is required")
			return
		}
	}

	if utf8.RuneCountInString(req.PresetID) > 64 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "preset_id exceeds 64 characters")
		return
	}
	if utf8.RuneCountInString(req.Prompt) > maxStylingPromptRunes {
		influencerError(c, http.StatusBadRequest, "invalid_request", "prompt exceeds 2000 characters")
		return
	}

	viewMode := req.ViewMode
	if viewMode == "" {
		viewMode = influencer.IdentityViewModePortrait
	}
	if !influencer.ValidStylingViewMode(viewMode) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported view_mode: "+viewMode)
		return
	}
	if req.Mode == influencer.StylingPromptModeRetouch && viewMode != influencer.IdentityViewModePortrait {
		influencerError(c, http.StatusBadRequest, "invalid_request", "retouch mode only supports portrait view_mode")
		return
	}
	if req.Mode == influencer.StylingPromptModeRetouch && req.Prompt == "" && len(req.References) == 0 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "retouch mode requires a prompt or reference image")
		return
	}
	if req.UseFreeOnboardingSingleView && surface != service.InfluencerSurfaceApp {
		influencerError(c, http.StatusBadRequest, "invalid_request", "use_free_onboarding_single_view is only available on app surface")
		return
	}
	if req.UseFreeOnboardingSingleView && !setting.IsAppBillingEnabled() {
		influencerError(c, http.StatusServiceUnavailable, "app_billing_disabled", "app billing is currently disabled")
		return
	}
	if req.UseFreeOnboardingSingleView && (isRetouch || viewMode != influencer.IdentityViewModePortrait) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "use_free_onboarding_single_view requires single portrait styling mode")
		return
	}

	framing := req.Framing
	if framing != "" && !influencer.ValidStylingFraming(framing) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported framing: "+framing)
		return
	}
	if viewMode != influencer.IdentityViewModePortrait || req.Mode == influencer.StylingPromptModeRetouch {
		framing = ""
	}

	aspectRatio := req.AspectRatio
	if aspectRatio == "" {
		if req.Mode == influencer.StylingPromptModeRetouch {
			aspectRatio = "auto"
		} else {
			aspectRatio = influencer.StylingViewModeDefaultRatio(viewMode)
		}
	}
	if !influencer.ValidStylingAspectRatio(aspectRatio) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported aspect_ratio: "+aspectRatio)
		return
	}
	if allowed := influencer.StylingViewModeAllowedRatios(viewMode); len(allowed) > 0 && !slices.Contains(allowed, aspectRatio) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "aspect_ratio is not supported for selected view_mode")
		return
	}

	selection, verr := influencer.ValidateStylingSelection(req.Selection)
	if verr != nil {
		influencerError(c, http.StatusBadRequest, "invalid_selection", verr.Error())
		return
	}
	if !stylingHasSubstantiveChange(selection, len(req.References), req.Prompt, viewMode) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "provide a prompt, attach a reference image, or change at least one styling option")
		return
	}

	normalizedReqRes := ""
	if req.Resolution != "" {
		norm, ok := normalizeCharacterDesignResolution(req.Resolution, []string{"1K", "2K"})
		if !ok {
			influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported resolution tier")
			return
		}
		normalizedReqRes = norm
	}

	normalizedModelVersion := ""
	if req.ModelVersion != "" {
		normVer := strings.ToLower(req.ModelVersion)
		if normVer != "flare" && normVer != "sunburst" {
			influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported model_version: "+req.ModelVersion)
			return
		}
		normalizedModelVersion = normVer
	}

	totalImages := len(req.SubjectImages) + len(req.References)
	var explicitSpec influencerCLIStylingModelSpec
	if req.Model != "" {
		var found bool
		explicitSpec, found = findInfluencerCLIStylingModelSpec(req.Model)
		if !found {
			influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported styling generation model")
			return
		}
		if !stylingModelMatchesRequest(explicitSpec, normalizedModelVersion, normalizedReqRes, aspectRatio, totalImages) {
			influencerError(c, http.StatusBadRequest, "invalid_request", "selected model does not support the requested resolution, model_version, aspect_ratio, or reference images")
			return
		}
	} else {
		gptSpec, ok := findInfluencerCLIStylingModelSpec(influencerDefaultDesignImageModel)
		if !ok || !stylingModelMatchesRequest(gptSpec, normalizedModelVersion, normalizedReqRes, aspectRatio, totalImages) {
			influencerError(c, http.StatusBadRequest, "invalid_request", "no styling model supports the requested combination of resolution, model_version, aspect_ratio, and reference images")
			return
		}
	}

	if req.UseFreeOnboardingSingleView && ((req.Model != "" && explicitSpec.ID != "gpt-image-2.6") || (normalizedReqRes != "" && !strings.EqualFold(normalizedReqRes, "1K"))) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "use_free_onboarding_single_view requires gpt-image-2.6 1K portrait styling mode")
		return
	}

	stylingIntent := gin.H{
		"kind":           "styling",
		"model":          req.Model,
		"model_version":  normalizedModelVersion,
		"resolution":     normalizedReqRes,
		"aspect_ratio":   aspectRatio,
		"view_mode":      viewMode,
		"framing":        framing,
		"subject_images": req.SubjectImages,
		"references":     req.References,
		"selection":      selection,
		"preset_id":      req.PresetID,
		"prompt":         req.Prompt,
	}
	if req.Mode != "" {
		stylingIntent["mode"] = req.Mode
	}
	if catalogSurface != "cli" {
		stylingIntent["surface"] = catalogSurface
	}
	if req.UseFreeOnboardingSingleView {
		stylingIntent["use_free_onboarding_single_view"] = true
	}
	payloadHash, ok := influencerCLIHash(c, req.RequestID, stylingIntent)
	if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerWriteForSurface(c, surface) {
		return
	}

	var selectedSpec influencerCLIStylingModelSpec
	var resolvedGroup string
	if req.Model != "" {
		selectedSpec = explicitSpec
		var routeOK bool
		resolvedGroup, routeOK = resolveInfluencerCLIImageModelGroupForSurface(c, selectedSpec.ID, surface)
		if !routeOK {
			influencerError(c, http.StatusServiceUnavailable, "reference_route_unavailable", "styling image route is unavailable")
			return
		}
	} else {
		gptSpec, foundSpec := findInfluencerCLIStylingModelSpec(influencerDefaultDesignImageModel)
		if !foundSpec {
			influencerError(c, http.StatusServiceUnavailable, "reference_route_unavailable", "styling image route is unavailable")
			return
		}
		group, routeOK := resolveInfluencerCLIImageModelGroupForSurface(c, gptSpec.ID, surface)
		if !routeOK {
			influencerError(c, http.StatusServiceUnavailable, "reference_route_unavailable", "styling image route is unavailable")
			return
		}
		selectedSpec = gptSpec
		resolvedGroup = group
	}

	resolvedResolution := selectedSpec.DefaultResolution
	if normalizedReqRes != "" {
		resolvedResolution = normalizedReqRes
	}
	resolvedVersion := selectedSpec.DefaultVersion
	if normalizedModelVersion != "" {
		resolvedVersion = normalizedModelVersion
	}
	if service.UsesSharedAppBilling(surface) {
		common.SetContextKey(c, constant.ContextKeyAppBillingSurface, "app")
		isSingle1KEligible := selectedSpec.ID == "gpt-image-2.6" && strings.EqualFold(resolvedResolution, "1K")
		if req.UseFreeOnboardingSingleView {
			if surface != service.InfluencerSurfaceApp || !isSingle1KEligible || isRetouch || viewMode != influencer.IdentityViewModePortrait {
				influencerError(c, http.StatusBadRequest, "invalid_request", "use_free_onboarding_single_view requires gpt-image-2.6 1K portrait styling mode")
				return
			}
			common.SetContextKey(c, constant.ContextKeyAppBenefitCandidate, &dto.AppBenefitCandidate{
				Kind:       dto.AppBenefitFreeSingleView1K,
				Strict:     true,
				DeviceHash: service.HashAppDeviceID(c.GetHeader("X-Starmiro-Device-Id")),
			})
		} else if isSingle1KEligible {
			common.SetContextKey(c, constant.ContextKeyAppBenefitCandidate, &dto.AppBenefitCandidate{
				Kind:   dto.AppBenefitDailyStyling1K,
				Strict: false,
			})
		}
	}

	// Pass empty group into buildInfluencerStylingWithOptions so internal routing
	// slugs stay in ctxInfluencerRouting/acceptInfluencerCLIRequest and never leak into
	// upstream edit payloads (e.g. nano-banana-2 / nano-banana-pro / nano-banana-2-lite).
	out, meta, code, err := buildInfluencerStylingWithOptions(
		c.Request.Context(),
		c.GetInt("id"),
		selectedSpec.ID,
		"",
		influencerStylingRequest{
			Model:         selectedSpec.ID,
			Mode:          req.Mode,
			SubjectImages: req.SubjectImages,
			References:    req.References,
			Selection:     selection,
			ViewMode:      viewMode,
			Framing:       framing,
			AspectRatio:   aspectRatio,
			UserPrompt:    req.Prompt,
		},
		influencerStylingBuildOptions{
			Resolution:               resolvedResolution,
			ModelVersion:             resolvedVersion,
			PresetID:                 req.PresetID,
			CatalogSurface:           catalogSurface,
			RejectTemplateSubjects:   true,
			RequireSubstantiveChange: true,
		},
	)
	if err != nil {
		influencerError(c, http.StatusBadRequest, code, err.Error())
		return
	}

	c.Set("influencer_reference_preflight", "")
	routing := &model.GenerationRoutingPolicy{
		Mode:        model.GenerationRoutingGroup,
		Groups:      []string{resolvedGroup},
		MaxAttempts: influencerGenerationAttemptLimit(),
	}
	c.Set(ctxInfluencerRouting, routing)
	applyInfluencerRoutingContext(c, routing)
	if acceptInfluencerCLIRequest(c, req.RequestID, payloadHash, resolvedGroup, "/pg/images/edits", ActionInfluencerSheet, out, meta) {
		invalidateUserStylingQuickPicks(c.GetInt("id"))
	}
}
