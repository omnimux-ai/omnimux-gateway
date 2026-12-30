package controller

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/influencer"
	"github.com/QuantumNous/new-api/service/referencetemplates"
	"github.com/gin-gonic/gin"
)

const (
	maxStylingPromptRunes        = 2000
	maxStylingSubjectImages      = 10
	maxStylingRetouchTotalImages = maxStylingSubjectImages
	maxStylingRetouchReferences  = maxStylingRetouchTotalImages - 1
)

var stylingAllowedModels = map[string]struct{}{
	"gpt-image-2.6":      {},
	"nano-banana-2-lite": {},
	"nano-banana-3":      {},
	"nano-banana-2":      {},
	"nano-banana-pro":    {},
}

var stylingAllowedRefSlots = map[string]struct{}{
	"costume":   {},
	"pose":      {},
	"scene":     {},
	"style":     {},
	"lighting":  {},
	"accessory": {},
	"furniture": {},
	"animal":    {},
	"hair":      {},
	"makeup":    {},
}

type influencerStylingRefInput struct {
	Slot       string `json:"slot"`
	URL        string `json:"url"`
	TemplateID string `json:"template_id,omitempty"`
	Revision   string `json:"revision,omitempty"`
	Variant    string `json:"variant,omitempty"`
	Title      string `json:"title,omitempty"`
}

type influencerStylingRequest struct {
	Model         string                         `json:"model"`
	Group         string                         `json:"group"`
	Mode          string                         `json:"mode,omitempty"`
	SubjectImages []string                       `json:"subject_images"`
	SubjectPins   []*referencetemplates.AssetRef `json:"subject_pins,omitempty"`
	References    []influencerStylingRefInput    `json:"references,omitempty"`
	Selection     influencer.Selection           `json:"selection,omitempty"`
	ViewMode      string                         `json:"view_mode,omitempty"`
	Framing       string                         `json:"framing,omitempty"`
	AspectRatio   string                         `json:"aspect_ratio,omitempty"`
	UserPrompt    string                         `json:"user_prompt,omitempty"`
}

func validStylingModel(modelName string) bool {
	_, ok := stylingAllowedModels[modelName]
	return ok
}

// PrepareInfluencerStyling normalizes the styling model and supplier-aligned group
// before Distribute runs quota and channel selection.
func PrepareInfluencerStyling(c *gin.Context) {
	var req influencerStylingRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		c.Abort()
		return
	}
	if strings.TrimSpace(req.Model) == "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "model is required")
		c.Abort()
		return
	}
	modelName, suffixGroup := influencerModelGroup(req.Model)
	if !validStylingModel(modelName) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported styling generation model")
		c.Abort()
		return
	}
	group, ok := resolveInfluencerWebImageGroup(c, modelName, req.Group, suffixGroup)
	if !ok {
		c.Abort()
		return
	}
	var normalized map[string]any
	if err := common.UnmarshalBodyReusable(c, &normalized); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		c.Abort()
		return
	}
	normalized["model"] = modelName
	normalized["group"] = group
	if err := influencerRewriteBody(c, normalized); err != nil {
		influencerError(c, http.StatusInternalServerError, "internal_error", "failed to normalize request")
		c.Abort()
		return
	}
	if !prepareInfluencerSheetRouting(c, modelName, group, true) {
		c.Abort()
		return
	}
}

// PostInfluencerStyling validates personal styling parameters, locks subject identity
// and reference roles into a cohesive edit prompt, and enqueues image generation.
func PostInfluencerStyling(c *gin.Context) {
	var req influencerStylingRequest
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Model) == "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "model is required")
		return
	}
	modelName, suffixGroup := influencerModelGroup(req.Model)
	if !validStylingModel(modelName) {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported styling generation model")
		return
	}
	group, ok := resolveInfluencerWebImageGroup(c, modelName, req.Group, suffixGroup)
	if !ok {
		return
	}
	out, meta, code, err := buildInfluencerStyling(c.Request.Context(), c.GetInt("id"), modelName, group, req)
	if err != nil {
		influencerError(c, http.StatusBadRequest, code, err.Error())
		return
	}
	// Styling submits standard multi-image edit requests via RelayTask, never the
	// legacy gpt-image-2.5 single-reference preflight route.
	c.Set("influencer_reference_preflight", "")
	if !prepareInfluencerSheetRouting(c, modelName, group, true) {
		return
	}
	influencerRelaySubmit(c, "/pg/images/edits", ActionInfluencerSheet, out, meta)
	if status := c.Writer.Status(); status >= http.StatusOK && status < http.StatusMultipleChoices {
		invalidateUserStylingQuickPicks(c.GetInt("id"))
	}
}

func normalizeStylingImageURL(ctx context.Context, userID int, rawURL string) (upstreamURL, metaURL, templateID, variant string, err error) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", "", "", "", fmt.Errorf("image URL is required")
	}
	if err := referencetemplates.CheckAssetURL(ctx, trimmed); err != nil {
		return "", "", "", "", err
	}
	if id, v, ok := referencetemplates.ParseTemplateReferenceURL(trimmed); ok {
		asset, err := referencetemplates.GetAsset(id, v)
		if err != nil {
			return "", "", "", "", fmt.Errorf("reference template %q is unavailable", id)
		}
		if asset.CDNURL != "" {
			return asset.CDNURL, asset.CDNURL, asset.ID, asset.Variant, nil
		}
		return referencetemplates.TemplateSentinelURL(asset.ID, asset.Variant),
			referencetemplates.TemplateAssetPath(asset.ID, asset.Variant),
			asset.ID,
			asset.Variant,
			nil
	}
	if id, v, ok := referencetemplates.IsTrustedTemplateAssetURL(trimmed); ok {
		return trimmed, trimmed, id, v, nil
	}
	if _, err := service.ResolveInfluencerImageSourceExpiry(ctx, userID, trimmed); err != nil {
		return "", "", "", "", err
	}
	if err := service.ValidateInfluencerReference(ctx, trimmed, influencerReferenceHTTPClient); err != nil {
		return "", "", "", "", err
	}
	return trimmed, trimmed, "", "", nil
}

type influencerStylingBuildOptions struct {
	Resolution               string
	ModelVersion             string
	PresetID                 string
	CatalogSurface           string
	RejectTemplateSubjects   bool
	RequireSubstantiveChange bool
}

// Resolve pinned inputs against the approved release before treating their media
// as catalog-owned. Private uploads and arbitrary client URLs use the normal checks.
func resolveStylingCatalogPin(ctx context.Context, surface string, pin referencetemplates.AssetRef, allowAppFallback bool) (referencetemplates.ResolvedAsset, string, error) {
	directory, err := referencetemplates.CurrentCatalog(ctx)
	if err != nil {
		return referencetemplates.ResolvedAsset{}, "", err
	}
	resolved, ok := directory.Resolve(surface, pin)
	if !ok && allowAppFallback && surface == "web" {
		resolved, ok = directory.Resolve("app", pin)
	}
	if !ok {
		return referencetemplates.ResolvedAsset{}, "", fmt.Errorf("asset revision unavailable for %s", pin.Usage)
	}
	if err := referencetemplates.CheckAssetURL(ctx, resolved.URL); err != nil {
		return referencetemplates.ResolvedAsset{}, "", err
	}
	return resolved, stylingCatalogQueueURL(resolved.URL), nil
}

func stylingCatalogQueueURL(raw string) string {
	if id, variant, embedded := referencetemplates.ParseTemplateReferenceURL(raw); embedded {
		return referencetemplates.TemplateSentinelURL(id, variant)
	}
	return raw
}

func stylingHasSubstantiveChange(selection influencer.Selection, refCount int, userPrompt, viewMode string) bool {
	if refCount > 0 || strings.TrimSpace(userPrompt) != "" {
		return true
	}
	if mode := strings.TrimSpace(viewMode); mode != "" && mode != influencer.IdentityViewModePortrait {
		return true
	}
	for _, picks := range selection {
		for _, pick := range picks {
			if strings.TrimSpace(pick) != "" && pick != "keep_original" {
				return true
			}
		}
	}
	return false
}

func buildInfluencerStyling(ctx context.Context, userID int, modelName, group string, req influencerStylingRequest) (map[string]any, map[string]any, string, error) {
	return buildInfluencerStylingWithOptions(ctx, userID, modelName, group, req, influencerStylingBuildOptions{})
}

func buildInfluencerStylingWithOptions(ctx context.Context, userID int, modelName, group string, req influencerStylingRequest, opts influencerStylingBuildOptions) (map[string]any, map[string]any, string, error) {
	if len(req.SubjectImages) == 0 || len(req.SubjectImages) > maxStylingSubjectImages {
		return nil, nil, "invalid_request", fmt.Errorf("subject_images requires 1 to %d reference images", maxStylingSubjectImages)
	}
	if len(req.SubjectPins) != 0 && (opts.RejectTemplateSubjects || len(req.SubjectPins) != len(req.SubjectImages)) {
		return nil, nil, "invalid_request", fmt.Errorf("subject_pins must match subject_images")
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "", influencer.StylingPromptModeStyling, influencer.StylingPromptModeRetouch:
	default:
		return nil, nil, "invalid_request", fmt.Errorf("unsupported mode %q", req.Mode)
	}
	isRetouch := mode == influencer.StylingPromptModeRetouch
	if isRetouch {
		if len(req.References) > maxStylingRetouchReferences {
			return nil, nil, "invalid_request", fmt.Errorf("too many retouch reference images")
		}
		if len(req.SubjectImages)+len(req.References) > maxStylingRetouchTotalImages {
			return nil, nil, "invalid_request", fmt.Errorf("retouch mode supports at most %d total images", maxStylingRetouchTotalImages)
		}
	} else if len(req.References) > len(stylingAllowedRefSlots) {
		return nil, nil, "invalid_request", fmt.Errorf("too many styling reference images")
	}
	if spec, ok := findInfluencerCLIStylingModelSpec(modelName); ok && len(req.SubjectImages)+len(req.References) > spec.MaxReferenceImages {
		return nil, nil, "invalid_request", fmt.Errorf("total styling images exceeds %d for %s", spec.MaxReferenceImages, modelName)
	}
	if utf8.RuneCountInString(strings.TrimSpace(req.UserPrompt)) > maxStylingPromptRunes {
		return nil, nil, "invalid_request", fmt.Errorf("user_prompt exceeds %d characters", maxStylingPromptRunes)
	}

	selection, verr := influencer.ValidateStylingSelection(req.Selection)
	if verr != nil {
		return nil, nil, "invalid_selection", verr
	}
	viewMode := strings.TrimSpace(req.ViewMode)
	if viewMode == "" {
		viewMode = influencer.IdentityViewModePortrait
	}
	if !influencer.ValidStylingViewMode(viewMode) {
		return nil, nil, "invalid_request", fmt.Errorf("unsupported view_mode %q", viewMode)
	}
	if mode == influencer.StylingPromptModeRetouch && viewMode != influencer.IdentityViewModePortrait {
		return nil, nil, "invalid_request", fmt.Errorf("retouch mode only supports portrait view_mode")
	}
	if mode == influencer.StylingPromptModeRetouch && strings.TrimSpace(req.UserPrompt) == "" && len(req.References) == 0 {
		return nil, nil, "invalid_request", fmt.Errorf("retouch mode requires a prompt or reference image")
	}
	if opts.RequireSubstantiveChange && !stylingHasSubstantiveChange(selection, len(req.References), req.UserPrompt, viewMode) {
		return nil, nil, "invalid_request", fmt.Errorf("provide a prompt, attach a reference image, or change at least one styling option")
	}

	framing := strings.TrimSpace(req.Framing)
	if framing != "" && !influencer.ValidStylingFraming(framing) {
		return nil, nil, "invalid_request", fmt.Errorf("unsupported framing %q", framing)
	}
	if viewMode != influencer.IdentityViewModePortrait || mode == influencer.StylingPromptModeRetouch {
		framing = ""
	}

	aspectRatio := strings.TrimSpace(req.AspectRatio)
	if aspectRatio == "" {
		if mode == influencer.StylingPromptModeRetouch {
			aspectRatio = "auto"
		} else {
			aspectRatio = influencer.StylingViewModeDefaultRatio(viewMode)
		}
	}
	if !influencer.ValidStylingAspectRatio(aspectRatio) {
		return nil, nil, "invalid_request", fmt.Errorf("unsupported aspect_ratio %q", aspectRatio)
	}
	if allowed := influencer.StylingViewModeAllowedRatios(viewMode); len(allowed) > 0 && !slices.Contains(allowed, aspectRatio) {
		return nil, nil, "invalid_request", fmt.Errorf("aspect_ratio %q is not supported for view_mode %q", aspectRatio, viewMode)
	}

	upstreamURLs := make([]string, 0, len(req.SubjectImages)+len(req.References))
	metaSubjects := make([]string, 0, len(req.SubjectImages))
	var subjectPins []*referencetemplates.AssetRef
	if len(req.SubjectPins) > 0 {
		subjectPins = make([]*referencetemplates.AssetRef, len(req.SubjectPins))
	}
	surface := opts.CatalogSurface
	if surface == "" {
		surface = "web"
	}
	hasCatalogPins := false
	for i, raw := range req.SubjectImages {
		if len(subjectPins) > 0 && req.SubjectPins[i] != nil {
			pin := req.SubjectPins[i]
			if surface != "web" || pin.Usage != string(referencetemplates.SlotPortrait) {
				return nil, nil, "invalid_reference_image", fmt.Errorf("subject_pins requires portrait references")
			}
			resolved, upstreamURL, err := resolveStylingCatalogPin(ctx, surface, *pin, false)
			if err != nil {
				return nil, nil, "invalid_reference_image", err
			}
			subjectPins[i] = &referencetemplates.AssetRef{
				AssetID: resolved.AssetID, Revision: resolved.Revision, Variant: resolved.Variant, Usage: pin.Usage,
			}
			upstreamURLs = append(upstreamURLs, upstreamURL)
			metaSubjects = append(metaSubjects, resolved.URL)
			hasCatalogPins = true
			continue
		}
		if opts.RejectTemplateSubjects && referencetemplates.IsCatalogTemplateAssetURL(ctx, raw) {
			return nil, nil, "invalid_reference_image", fmt.Errorf("subject_images cannot use reference templates")
		}
		upstreamURL, metaURL, _, _, err := normalizeStylingImageURL(ctx, userID, raw)
		if err != nil {
			return nil, nil, "invalid_reference_image", err
		}
		upstreamURLs = append(upstreamURLs, upstreamURL)
		metaSubjects = append(metaSubjects, metaURL)
	}

	seenSlots := make(map[string]struct{}, len(req.References))
	promptRefs := make([]influencer.StylingReferenceSlot, 0, len(req.References))
	metaRefs := make([]influencerStylingMetaRef, 0, len(req.References))
	styleDescription := ""
	styleIsNonPhotoreal := false
	for _, ref := range req.References {
		slot := strings.TrimSpace(ref.Slot)
		if _, allowed := stylingAllowedRefSlots[slot]; !allowed {
			return nil, nil, "invalid_request", fmt.Errorf("unsupported reference slot %q", slot)
		}
		if !isRetouch {
			if _, dup := seenSlots[slot]; dup {
				return nil, nil, "invalid_request", fmt.Errorf("duplicate reference slot %q", slot)
			}
			seenSlots[slot] = struct{}{}
		}

		// Preserve the chosen variant across a publication between selection
		// and submission. Legacy callers still submit URL-only references.
		var upstreamURL, metaURL, tplID, tplVariant, resolvedTitle string
		promptSlot := slot
		promptOnly := false
		if ref.Revision != "" {
			pin := referencetemplates.AssetRef{
				AssetID: ref.TemplateID, Revision: ref.Revision, Variant: ref.Variant, Usage: slot,
			}
			resolved, pinnedURL, err := resolveStylingCatalogPin(ctx, surface, pin, true)
			if err != nil && slot == "style" {
				// Legacy presets and history tasks pinned lighting templates under slot "style".
				pin.Usage = "lighting"
				resolved, pinnedURL, err = resolveStylingCatalogPin(ctx, surface, pin, true)
			}
			if err != nil {
				return nil, nil, "invalid_reference_image", err
			}
			if ref.URL != "" && ref.URL != resolved.URL {
				return nil, nil, "invalid_reference_image", fmt.Errorf("asset revision unavailable for %s", slot)
			}
			upstreamURL, metaURL, tplID, tplVariant, resolvedTitle = pinnedURL, resolved.URL, resolved.AssetID, resolved.Variant, strings.TrimSpace(resolved.Title)
			hasCatalogPins = true

			if slot == "style" {
				if pin.Usage == "lighting" {
					promptSlot = "lighting"
				}
				if directory, dirErr := referencetemplates.CurrentCatalog(ctx); dirErr == nil {
					asset, found := directory.FindVisible(resolved.AssetID, surface)
					if !found && surface == "web" {
						asset, found = directory.FindVisible(resolved.AssetID, "app")
					}
					if found && strings.EqualFold(asset.Facets["style_kind"], "lighting") {
						promptSlot = "lighting"
					} else if pin.Usage == "style" && found && strings.EqualFold(asset.Facets["style_kind"], "art_style") && strings.TrimSpace(asset.Description) != "" {
						promptOnly = true
						styleDescription = strings.TrimSpace(asset.Description)
						styleIsNonPhotoreal = slices.Contains([]string{"anime_illustration", "traditional_art", "stylized_3d"}, asset.SubCategory)
					}
				}
			}
		} else {
			if surface == "app" && (ref.TemplateID != "" || referencetemplates.IsCatalogTemplateAssetURL(ctx, ref.URL)) {
				return nil, nil, "invalid_reference_image", fmt.Errorf("mobile catalog references require a revision")
			}
			var err error
			upstreamURL, metaURL, tplID, tplVariant, err = normalizeStylingImageURL(ctx, userID, ref.URL)
			if err != nil {
				return nil, nil, "invalid_reference_image", err
			}
			if tplID == "" {
				tplID = strings.TrimSpace(ref.TemplateID)
			}
			if tplVariant == "" {
				tplVariant = strings.TrimSpace(ref.Variant)
			}
		}
		title := strings.TrimSpace(ref.Title)
		if title == "" {
			title = resolvedTitle
		}

		if !promptOnly {
			upstreamURLs = append(upstreamURLs, upstreamURL)
			promptRefs = append(promptRefs, influencer.StylingReferenceSlot{
				Slot:       promptSlot,
				TemplateID: tplID,
				Variant:    tplVariant,
				Title:      title,
			})
		}
		metaRefs = append(metaRefs, influencerStylingMetaRef{
			Slot:       slot,
			URL:        metaURL,
			Revision:   ref.Revision,
			TemplateID: tplID,
			Variant:    tplVariant,
			Title:      title,
			PromptOnly: promptOnly,
		})
	}

	userPrompt := strings.TrimSpace(req.UserPrompt)
	prompt := influencer.BuildStylingPrompt(influencer.StylingPromptInput{
		Mode:                mode,
		SubjectCount:        len(metaSubjects),
		References:          promptRefs,
		Selection:           selection,
		ViewMode:            viewMode,
		Framing:             framing,
		AspectRatio:         aspectRatio,
		UserPrompt:          userPrompt,
		StyleDescription:    styleDescription,
		StyleIsNonPhotoreal: styleIsNonPhotoreal,
	})

	out := map[string]any{
		"model":      modelName,
		"prompt":     prompt,
		"image_urls": upstreamURLs,
		"n":          1,
	}
	if group != "" && !service.IsInfluencerInternalGroup(group) {
		out["group"] = group
	}
	switch modelName {
	case "gpt-image-2.6":
		res := "1k"
		if opts.Resolution != "" {
			res = strings.ToLower(opts.Resolution)
		}
		ver := "flare"
		if opts.ModelVersion != "" {
			ver = opts.ModelVersion
		}
		out["size"] = aspectRatio
		out["resolution"] = res
		out["version"] = ver
	case "nano-banana-3":
		res := "1K"
		if opts.Resolution != "" {
			res = strings.ToUpper(opts.Resolution)
		}
		out["aspect_ratio"] = aspectRatio
		out["resolution"] = res
	case "nano-banana-2", "nano-banana-pro":
		if aspectRatio != "" && aspectRatio != "auto" {
			out["aspect_ratio"] = aspectRatio
		}
		if opts.Resolution != "" {
			out["resolution"] = strings.ToUpper(opts.Resolution)
		}
	case "nano-banana-2-lite":
		if aspectRatio != "" && aspectRatio != "auto" {
			out["aspect_ratio"] = aspectRatio
		}
	}

	meta := map[string]any{
		"kind":           influencerTaskKindStyling,
		"model":          modelName,
		"selection":      selection,
		"subject_images": metaSubjects,
		"references":     metaRefs,
		"view_mode":      viewMode,
		"aspect_ratio":   aspectRatio,
		"user_prompt":    userPrompt,
		"size":           aspectRatio,
	}
	if mode != "" {
		meta["mode"] = mode
	}
	if framing != "" {
		meta["framing"] = framing
	}
	if opts.Resolution != "" {
		meta["resolution"] = strings.ToUpper(opts.Resolution)
	}
	if opts.ModelVersion != "" {
		meta["model_version"] = opts.ModelVersion
	}
	if opts.PresetID != "" {
		meta["preset_id"] = opts.PresetID
	}
	if len(subjectPins) > 0 {
		meta["subject_pins"] = subjectPins
	}
	if hasCatalogPins {
		meta["asset_surface"] = surface
	}
	return out, meta, "", nil
}

// prepareInfluencerStylingDispatch expands internal template sentinel URIs into
// data URLs and re-validates user-owned or external HTTPS images before billing/dispatch.
func prepareInfluencerStylingDispatch(ctx context.Context, c *gin.Context, task *model.Task, request *model.GenerationQueueRequest) bool {
	if task == nil || request == nil || task.Action != ActionInfluencerSheet {
		return true
	}
	meta, ok := parseInfluencerTaskMeta(task.Properties.Input)
	if !ok || meta.Kind != influencerTaskKindStyling {
		return true
	}
	var out map[string]any
	if err := common.Unmarshal(request.Body, &out); err != nil {
		failGenerationBeforeDispatch(ctx, task, "造型请求参数解析失败，任务未开始")
		return false
	}

	type queuedPin struct {
		ref              referencetemplates.AssetRef
		url              string
		allowAppFallback bool
	}
	pins := map[int]queuedPin{}
	visualRefCount := 0
	if meta.AssetSurface != "" {
		for i, pin := range meta.SubjectPins {
			if i >= len(meta.SubjectImages) || (pin != nil && (meta.AssetSurface != "web" || pin.Usage != string(referencetemplates.SlotPortrait))) {
				failGenerationBeforeDispatch(ctx, task, "参考材料不可用或已失效，任务未开始")
				return false
			}
			if pin != nil {
				pins[i] = queuedPin{ref: *pin, url: meta.SubjectImages[i], allowAppFallback: false}
			}
		}
		for _, ref := range meta.References {
			if ref.PromptOnly {
				if ref.Revision != "" {
					pin := referencetemplates.AssetRef{
						AssetID: ref.TemplateID, Revision: ref.Revision, Variant: ref.Variant, Usage: ref.Slot,
					}
					if _, _, err := resolveStylingCatalogPin(ctx, meta.AssetSurface, pin, true); err != nil {
						if pin.Usage == "style" {
							pin.Usage = "lighting"
							if _, _, fallbackErr := resolveStylingCatalogPin(ctx, meta.AssetSurface, pin, true); fallbackErr != nil {
								failGenerationBeforeDispatch(ctx, task, "参考材料不可用或已失效，任务未开始")
								return false
							}
						} else {
							failGenerationBeforeDispatch(ctx, task, "参考材料不可用或已失效，任务未开始")
							return false
						}
					}
				}
				continue
			}
			if ref.Revision != "" {
				pins[len(meta.SubjectImages)+visualRefCount] = queuedPin{
					ref: referencetemplates.AssetRef{
						AssetID: ref.TemplateID, Revision: ref.Revision, Variant: ref.Variant, Usage: ref.Slot,
					},
					url:              ref.URL,
					allowAppFallback: true,
				}
			}
			visualRefCount++
		}
	}

	expandList := func(field string) (bool, error) {
		rawList, exists := out[field]
		if !exists {
			return false, nil
		}
		items, ok := rawList.([]any)
		if !ok {
			return false, fmt.Errorf("%s must be a JSON array", field)
		}
		if len(pins) > 0 && len(items) != len(meta.SubjectImages)+visualRefCount {
			return false, fmt.Errorf("queued asset pins do not match images")
		}
		expanded := make([]string, len(items))
		changed := false
		for i, item := range items {
			raw, _ := item.(string)
			trimmed := strings.TrimSpace(raw)
			if trimmed == "" {
				return false, fmt.Errorf("empty image URL in %s", field)
			}
			if err := referencetemplates.CheckAssetURL(ctx, trimmed); err != nil {
				return false, err
			}
			if pin, ok := pins[i]; ok {
				if trimmed != stylingCatalogQueueURL(pin.url) {
					return false, fmt.Errorf("queued asset URL does not match pin")
				}
				resolved, pinnedURL, err := resolveStylingCatalogPin(ctx, meta.AssetSurface, pin.ref, pin.allowAppFallback)
				if err != nil && pin.ref.Usage == "style" {
					fallbackPin := pin.ref
					fallbackPin.Usage = "lighting"
					resolved, pinnedURL, err = resolveStylingCatalogPin(ctx, meta.AssetSurface, fallbackPin, pin.allowAppFallback)
				}
				if err != nil {
					return false, err
				}
				changed = changed || trimmed != pinnedURL
				trimmed = pinnedURL
				if resolved.URL == pinnedURL {
					expanded[i] = trimmed
					continue
				}
			}
			if id, variant, isTpl := referencetemplates.ParseTemplateReferenceURL(trimmed); isTpl {
				resolved, err := referencetemplates.ResolveUpstreamImage(id, variant)
				if err != nil {
					return false, err
				}
				expanded[i] = resolved
				changed = true
				continue
			}
			if _, _, isTrustedCDN := referencetemplates.IsTrustedTemplateAssetURL(trimmed); isTrustedCDN {
				expanded[i] = trimmed
				continue
			}
			if _, err := service.ResolveInfluencerImageSourceExpiry(ctx, task.UserId, trimmed); err != nil {
				return false, err
			}
			if err := service.ValidateInfluencerReference(ctx, trimmed, influencerReferenceHTTPClient); err != nil {
				return false, err
			}
			expanded[i] = trimmed
		}
		if changed {
			out[field] = expanded
		}
		return changed, nil
	}

	changedURLs, err := expandList("image_urls")
	if err != nil {
		failGenerationBeforeDispatch(ctx, task, "参考材料不可用或已失效，任务未开始")
		return false
	}
	changedImages, err := expandList("images")
	if err != nil {
		failGenerationBeforeDispatch(ctx, task, "参考材料不可用或已失效，任务未开始")
		return false
	}
	if changedURLs || changedImages {
		rewritten, err := common.Marshal(out)
		if err != nil {
			failGenerationBeforeDispatch(ctx, task, "造型请求构建失败，任务未开始")
			return false
		}
		request.Body = rewritten
		if err := influencerRewriteBody(c, out); err != nil {
			failGenerationBeforeDispatch(ctx, task, "造型请求构建失败，任务未开始")
			return false
		}
	}
	return true
}
