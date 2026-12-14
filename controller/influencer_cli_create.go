package controller

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/gin-gonic/gin"
)

type influencerCLIReferenceImage struct {
	URL  string `json:"url"`
	Slot string `json:"slot,omitempty"`
}

type influencerCLICharacterRequest struct {
	RequestID       string                        `json:"request_id"`
	Tier            string                        `json:"tier,omitempty"`
	Selection       influencer.Selection          `json:"selection"`
	Brief           string                        `json:"brief,omitempty"`
	ImageURL        string                        `json:"image_url,omitempty"`
	Model           string                        `json:"model,omitempty"`
	ViewMode        string                        `json:"view_mode,omitempty"`
	Prompt          string                        `json:"prompt,omitempty"`
	AspectRatio     string                        `json:"aspect_ratio,omitempty"`
	Framing         string                        `json:"framing,omitempty"`
	Resolution      string                        `json:"resolution,omitempty"`
	ReferenceImages []influencerCLIReferenceImage `json:"reference_images,omitempty"`
	IdentityLock    *bool                         `json:"identity_lock,omitempty"`
}

type influencerCLICharacterModelSpec struct {
	ID                 string
	SupportsReference  bool
	MaxReferenceImages int
	Resolutions        []string
	DefaultResolution  string
	AspectRatios       []string
}

var influencerCLICharacterModelSpecs = []influencerCLICharacterModelSpec{
	{
		ID:                 "nano-banana-3",
		SupportsReference:  true,
		MaxReferenceImages: 4,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1"},
	},
	{
		ID:                 "gpt-image-2.6",
		SupportsReference:  true,
		MaxReferenceImages: 4,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1"},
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
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1"},
	},
	{
		ID:                 "nano-banana-2",
		SupportsReference:  true,
		MaxReferenceImages: 4,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1"},
	},
	{
		ID:                 "nano-banana-pro",
		SupportsReference:  true,
		MaxReferenceImages: 4,
		Resolutions:        []string{"1K", "2K"},
		DefaultResolution:  "1K",
		AspectRatios:       []string{"16:9", "3:4", "9:16", "1:1"},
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

func resolveInfluencerCLIOptionsModels(c *gin.Context, legacyText, legacyRef bool) ([]gin.H, bool, bool) {
	items := make([]gin.H, 0, len(influencerCLICharacterModelSpecs))
	anyNewText := false
	anyNewRef := false
	for _, spec := range influencerCLICharacterModelSpecs {
		available := false
		supportsRef := spec.SupportsReference
		maxRefs := spec.MaxReferenceImages
		if spec.ID == influencerImageModel {
			available = legacyText
			supportsRef = legacyRef
			if !legacyRef {
				maxRefs = 0
			}
		} else {
			_, available = resolveInfluencerCLIImageModelGroup(c, spec.ID)
			if available {
				anyNewText = true
				if supportsRef {
					anyNewRef = true
				}
			}
		}
		items = append(items, gin.H{
			"id":                   spec.ID,
			"available":            available,
			"supports_reference":   supportsRef,
			"max_reference_images": maxRefs,
			"resolutions":          spec.Resolutions,
			"default_resolution":   spec.DefaultResolution,
			"aspect_ratios":        spec.AspectRatios,
		})
	}
	return items, anyNewText, anyNewRef
}

type influencerCLIMultiViewRequest struct {
	RequestID string `json:"request_id"`
}

type influencerCLIVideoRequest struct {
	RequestID       string   `json:"request_id"`
	Mode            string   `json:"mode,omitempty"`
	CharacterTaskID string   `json:"character_task_id,omitempty"`
	ImageURLs       []string `json:"image_urls,omitempty"`
	VideoURL        string   `json:"video_url,omitempty"`
	VideoTaskID     string   `json:"video_task_id,omitempty"`
	Resolution      string   `json:"resolution,omitempty"`
	AspectRatio     *string  `json:"aspect_ratio,omitempty"`
	Prompt          string   `json:"prompt,omitempty"`
	// DurationSec is the analysis-derived output length for mode=recreate. Other
	// modes derive their duration from the reference clip and ignore it.
	DurationSec int `json:"duration_sec,omitempty"`
}

// Product routes use enabled catalog bindings and the account's usable groups;
// no request-provided model, group or routing header participates in selection.
func influencerCLIRouteAvailable(c *gin.Context, modelName, group string) bool {
	if model.DB == nil || !service.IsUserSelectableGroup(c.GetString("group"), group) {
		return false
	}
	var bindings []model.Ability
	if err := model.DB.WithContext(c.Request.Context()).Where(&model.Ability{Model: modelName, Group: group, Enabled: true}).Find(&bindings).Error; err != nil || len(bindings) == 0 {
		return false
	}
	ids := make([]int, 0, len(bindings))
	for _, binding := range bindings {
		ids = append(ids, binding.ChannelId)
	}
	var channels []model.Channel
	if err := model.DB.WithContext(c.Request.Context()).Select("id", "status").Where("id IN ?", ids).Find(&channels).Error; err != nil {
		return false
	}
	active := false
	for _, channel := range channels {
		if channel.Status != common.ChannelStatusEnabled {
			continue
		}
		active = true
	}
	return active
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

func characterModelMatchesDesign(spec influencerCLICharacterModelSpec, viewMode, aspectRatio, reqRes string, refCount int) bool {
	if refCount > spec.MaxReferenceImages {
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
		"tier",
		"selection",
		"brief",
		"image_url",
		"model",
		"view_mode",
		"prompt",
		"aspect_ratio",
		"framing",
		"resolution",
		"reference_images",
		"identity_lock",
	) {
		return
	}

	req.Tier = strings.TrimSpace(req.Tier)
	req.Brief = strings.TrimSpace(req.Brief)
	req.ImageURL = strings.TrimSpace(req.ImageURL)
	req.Model = strings.TrimSpace(req.Model)
	req.ViewMode = strings.TrimSpace(req.ViewMode)
	req.Prompt = strings.TrimSpace(req.Prompt)
	req.AspectRatio = strings.TrimSpace(req.AspectRatio)
	req.Framing = strings.TrimSpace(req.Framing)
	req.Resolution = strings.TrimSpace(req.Resolution)

	isDesignFlow := req.Model != "" ||
		req.ViewMode != "" ||
		req.Prompt != "" ||
		req.AspectRatio != "" ||
		req.Framing != "" ||
		req.Resolution != "" ||
		len(req.ReferenceImages) > 0 ||
		req.IdentityLock != nil

	if !isDesignFlow {
		if req.Tier == "" {
			req.Tier = "normal"
		}
		if req.Selection == nil {
			req.Selection = influencer.Selection{}
		}
		intent := req
		intent.RequestID = ""
		payloadHash, ok := influencerCLIHash(c, req.RequestID, gin.H{"kind": "character", "input": intent})
		if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerCLIWriteAvailability(c) {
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

	var explicitSpec influencerCLICharacterModelSpec
	if req.Model != "" {
		var found bool
		explicitSpec, found = findInfluencerCLICharacterModelSpec(req.Model)
		if !found {
			influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported character model: "+req.Model)
			return
		}
		if !characterModelMatchesDesign(explicitSpec, viewMode, aspectRatio, normalizedReqRes, len(refs)) {
			influencerError(c, http.StatusBadRequest, "invalid_request", "selected model does not support the requested view_mode, resolution, or reference images")
			return
		}
	} else {
		anyCatalogMatch := false
		for _, spec := range influencerCLICharacterModelSpecs {
			if characterModelMatchesDesign(spec, viewMode, aspectRatio, normalizedReqRes, len(refs)) {
				anyCatalogMatch = true
				break
			}
		}
		if !anyCatalogMatch {
			influencerError(c, http.StatusBadRequest, "invalid_request", "no character model supports the requested combination of view_mode, resolution, and reference images")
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
	payloadHash, ok := influencerCLIHash(c, req.RequestID, designIntent)
	if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerCLIWriteAvailability(c) {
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
			resolvedGroup, routeOK = resolveInfluencerCLIImageModelGroup(c, selectedSpec.ID)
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
		for _, candidate := range influencerCLICharacterModelSpecs {
			if !characterModelMatchesDesign(candidate, viewMode, aspectRatio, normalizedReqRes, len(refs)) {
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
			if group, ok := resolveInfluencerCLIImageModelGroup(c, candidate.ID); ok {
				selectedSpec = candidate
				resolvedGroup = group
				foundRoute = true
				break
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
	switch selectedSpec.ID {
	case "gpt-image-2.6":
		out["size"] = aspectRatio
		out["resolution"] = strings.ToLower(resolvedResolution)
		out["version"] = "flare"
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
		maxAttempts = 1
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
	if !decodeInfluencerCLIRequest(c, &req, "request_id") {
		return
	}
	parentID := strings.TrimSpace(c.Param("task_id"))
	payloadHash, ok := influencerCLIHash(c, req.RequestID, gin.H{"kind": "multiview", "parent_task_id": parentID})
	if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerCLIWriteAvailability(c) {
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
	if !decodeInfluencerCLIRequest(c, &req, "request_id", "mode", "character_task_id", "image_urls", "video_url", "video_task_id", "resolution", "aspect_ratio", "prompt", "duration_sec") {
		return
	}
	req.Mode, req.Resolution = strings.TrimSpace(req.Mode), strings.TrimSpace(req.Resolution)
	if req.Mode == "" {
		req.Mode = "motion"
	}
	if req.Resolution == "" {
		req.Resolution = influencerMotionDefaultResolution
	}
	req.CharacterTaskID, req.VideoTaskID, req.VideoURL, req.Prompt = strings.TrimSpace(req.CharacterTaskID), strings.TrimSpace(req.VideoTaskID), strings.TrimSpace(req.VideoURL), strings.TrimSpace(req.Prompt)
	for i := range req.ImageURLs {
		req.ImageURLs[i] = strings.TrimSpace(req.ImageURLs[i])
		if req.ImageURLs[i] == "" {
			influencerError(c, http.StatusBadRequest, "invalid_request", "image_urls cannot contain empty images")
			return
		}
	}
	if req.AspectRatio != nil {
		value := strings.TrimSpace(*req.AspectRatio)
		req.AspectRatio = &value
	}
	intent := req
	intent.RequestID = ""
	payloadHash, ok := influencerCLIHash(c, req.RequestID, gin.H{"kind": "video", "input": intent})
	if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerCLIWriteAvailability(c) {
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
	group, ok := influencerMotionGroups[req.Resolution]
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "resolution must be 480p, 720p, or 1080p")
		return
	}
	// All three modes share one generation line and its resolution tier group.
	routeModel, routeGroup := influencerMotionModel, group
	if !influencerCLIRouteAvailable(c, routeModel, routeGroup) {
		influencerError(c, http.StatusServiceUnavailable, "creation_route_unavailable", "a compatible video route is currently unavailable")
		return
	}
	images := append([]string{}, req.ImageURLs...)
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
	out, meta, prepared, ok := prepareInfluencerMotionRequest(c, influencerMotionRequest{Mode: req.Mode, Prompt: req.Prompt, SubjectImageURLs: images, SourceTaskID: req.CharacterTaskID, VideoURL: req.VideoURL, Resolution: req.Resolution, AspectRatio: req.AspectRatio, DurationSec: req.DurationSec}, true)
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
	if req.Mode != influencerMotionModeRecreate && (prepared.Metadata.Duration < influencerMotionCLIMinInput || (prepared.Metadata.VideoDuration != 0 && prepared.Metadata.VideoDuration < influencerMotionCLIMinInput)) {
		influencerError(c, http.StatusBadRequest, "reference_video_invalid", "reference video must be between 4 and 30 seconds, including its actual visual duration")
		return
	}
	if req.VideoTaskID != "" {
		meta["video_task_id"] = req.VideoTaskID
	}
	accepted = acceptInfluencerCLIRequest(c, req.RequestID, payloadHash, routeGroup, "/pg/video/generations", ActionInfluencerMotion, out, meta)
}
