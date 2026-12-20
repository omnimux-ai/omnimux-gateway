package controller

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/storage"
	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	relaykitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

const (
	nanoBanana3ModelName = "nano-banana-3"
	nanoBanana3MaxImages = 14
	nanoBanana3MaxBytes  = 10 * 1024 * 1024

	volcVideoMinFPS          = 15
	volcVideoMaxFPS          = 120
	volcVideoMinBitrateKbps  = 10
	volcVideoMaxBitrateKbps  = 150000
	volcVideoMinResLimit     = 128
	volcVideoMaxResLimit     = 2160
	syncUpscaleMaxOutputSize = 64 << 20
)

// influencerUpscaleHTTPClient defaults to nil so production code always uses
// service SSRF-protected clients; unit tests swap it cleanly in t.Cleanup.
var influencerUpscaleHTTPClient *http.Client

type influencerCLIUpscaleRequest struct {
	RequestID       string   `json:"request_id"`
	Surface         string   `json:"surface,omitempty"`
	MediaType       string   `json:"media_type"`
	Model           string   `json:"model,omitempty"`
	SourceTaskID    string   `json:"source_task_id,omitempty"`
	ImageURL        string   `json:"image_url,omitempty"`
	ImageURLs       []string `json:"image_urls,omitempty"`
	VideoURL        string   `json:"video_url,omitempty"`
	Resolution      string   `json:"resolution,omitempty"`
	ResolutionLimit *int     `json:"resolution_limit,omitempty"`
	OutputFormat    string   `json:"output_format,omitempty"`
	FPS             *float64 `json:"fps,omitempty"`
	BitrateLevel    string   `json:"bitrate_level,omitempty"`
	Bitrate         *int     `json:"bitrate,omitempty"`
	Scene           string   `json:"scene,omitempty"`
	EnhanceStyle    string   `json:"enhance_style,omitempty"`
}

func resolveDefaultImageUpscaleModel(volcImgAvail, nb3Avail bool) string {
	if volcImgAvail {
		return service.ModelVolcImageUpscale
	}
	if nb3Avail {
		return nanoBanana3ModelName
	}
	return service.ModelVolcImageUpscale
}

func resolveInfluencerCLIUpscaleOptions(c *gin.Context) (imageAvailable bool, videoAvailable bool, payload gin.H) {
	return resolveInfluencerCLIUpscaleOptionsForSurface(c, resolveDefaultInfluencerSurface(c))
}

func resolveInfluencerCLIUpscaleOptionsForSurface(c *gin.Context, surface service.InfluencerSurface) (imageAvailable bool, videoAvailable bool, payload gin.H) {
	nb3Group, nb3Avail := resolveInfluencerCLIImageModelGroupForSurface(c, nanoBanana3ModelName, surface)
	volcImgGroup, volcImgAvail := resolveInfluencerCLIImageModelGroupForSurface(c, service.ModelVolcImageUpscale, surface)
	genGroup, genAvail := resolveInfluencerCLIImageModelGroupForSurface(c, service.ModelVolcVideoUpscaleGen, surface)
	stdGroup, stdAvail := resolveInfluencerCLIImageModelGroupForSurface(c, service.ModelVolcVideoUpscaleStandard, surface)
	fastGroup, fastAvail := resolveInfluencerCLIImageModelGroupForSurface(c, service.ModelVolcVideoUpscaleFast, surface)

	imageAvailable = nb3Avail || volcImgAvail
	videoAvailable = genAvail || stdAvail || fastAvail

	groupRatios := influencerQuoteGroupRatios(c)
	withQuote := func(modelName, resolvedGroup string, avail bool, entry gin.H) gin.H {
		if avail {
			if quote := sanitizeInfluencerOptionsQuote(model.ResolveModelBillingQuoteForGroup(modelName, resolvedGroup, groupRatios), false); quote != nil {
				entry["billing_quote"] = quote
			}
		}
		return entry
	}

	videoContainers := []string{"mp4", "mov", "mkv", "avi", "ts", "flv", "wmv", "m4v"}
	videoAllResolutions := []string{"240p", "360p", "480p", "540p", "720p", "1080p", "2k", "4k"}
	bitrateLevels := []string{"low", "medium", "high"}

	payload = gin.H{
		"image": gin.H{
			"default_model": resolveDefaultImageUpscaleModel(volcImgAvail, nb3Avail),
			"models": []gin.H{
				withQuote(service.ModelVolcImageUpscale, volcImgGroup, volcImgAvail, gin.H{
					"id":           service.ModelVolcImageUpscale,
					"available":    volcImgAvail,
					"max_images":   1,
					"scale_factor": 2,
					"min_width":    service.VolcMinWidth,
					"max_width":    service.VolcMaxWidth,
					"min_height":   service.VolcMinHeight,
					"max_height":   service.VolcMaxHeight,
					"max_bytes":    service.VolcMaxImageSize,
					"formats":      []string{"jpeg", "png", "bmp"},
				}),
				withQuote(nanoBanana3ModelName, nb3Group, nb3Avail, gin.H{
					"id":                 nanoBanana3ModelName,
					"available":          nb3Avail,
					"max_images":         nanoBanana3MaxImages,
					"resolutions":        []string{"2K", "4K", "8K"},
					"default_resolution": "2K",
					"output_formats":     []string{"png", "jpg", "jpeg"},
				}),
			},
		},
		"video": gin.H{
			"default_model":     service.ModelVolcVideoUpscaleGen,
			"max_input_bytes":   service.VideoUpscaleMaxInputBytes,
			"max_input_seconds": service.VideoUpscaleMaxInputSeconds,
			"containers":        videoContainers,
			"models": []gin.H{
				withQuote(service.ModelVolcVideoUpscaleGen, genGroup, genAvail, gin.H{
					"id":                        service.ModelVolcVideoUpscaleGen,
					"available":                 genAvail,
					"resolutions":               []string{"720p", "1080p", "2k", "4k"},
					"default_resolution":        "720p",
					"supports_resolution_limit": false,
					"fps_min":                   volcVideoMinFPS,
					"fps_max":                   volcVideoMaxFPS,
					"bitrate_levels":            bitrateLevels,
					"bitrate_min_kbps":          volcVideoMinBitrateKbps,
					"bitrate_max_kbps":          volcVideoMaxBitrateKbps,
					"require_sdr":               true,
					"min_short_edge":            360,
					"max_short_edge":            1080,
					"min_long_edge":             360,
					"max_long_edge":             1920,
				}),
				withQuote(service.ModelVolcVideoUpscaleStandard, stdGroup, stdAvail, gin.H{
					"id":                        service.ModelVolcVideoUpscaleStandard,
					"available":                 stdAvail,
					"resolutions":               videoAllResolutions,
					"supports_resolution_limit": true,
					"resolution_limit_min":      volcVideoMinResLimit,
					"resolution_limit_max":      volcVideoMaxResLimit,
					"fps_min":                   volcVideoMinFPS,
					"fps_max":                   volcVideoMaxFPS,
					"bitrate_levels":            bitrateLevels,
					"bitrate_min_kbps":          volcVideoMinBitrateKbps,
					"bitrate_max_kbps":          volcVideoMaxBitrateKbps,
					"scenes":                    []string{"common", "ugc", "short_series", "aigc", "old_film"},
					"enhance_styles":            []string{"hd", "natural"},
					"require_sdr":               false,
					"min_short_edge":            360,
					"max_short_edge":            1440,
					"min_long_edge":             360,
					"max_long_edge":             2560,
				}),
				withQuote(service.ModelVolcVideoUpscaleFast, fastGroup, fastAvail, gin.H{
					"id":                        service.ModelVolcVideoUpscaleFast,
					"available":                 fastAvail,
					"resolutions":               videoAllResolutions,
					"supports_resolution_limit": true,
					"resolution_limit_min":      volcVideoMinResLimit,
					"resolution_limit_max":      volcVideoMaxResLimit,
					"fps_min":                   volcVideoMinFPS,
					"fps_max":                   volcVideoMaxFPS,
					"bitrate_levels":            bitrateLevels,
					"bitrate_min_kbps":          volcVideoMinBitrateKbps,
					"bitrate_max_kbps":          volcVideoMaxBitrateKbps,
					"require_sdr":               false,
					"min_short_edge":            360,
					"max_short_edge":            1440,
					"min_long_edge":             360,
					"max_long_edge":             2560,
				}),
			},
		},
	}
	return imageAvailable, videoAvailable, payload
}

type preparedUpscaleRequest struct {
	resolvedGroup string
	queuePath     string
	out           map[string]any
	meta          map[string]any
	cleanupFns    []func()
	accepted      bool
}

func (p *preparedUpscaleRequest) release() {
	if p == nil || p.accepted {
		return
	}
	for _, fn := range p.cleanupFns {
		if fn != nil {
			fn()
		}
	}
}

func attachPreparedVideoUpscaleProbe(c *gin.Context, task *model.Task) {
	if task == nil || task.PrivateData.GenerationQueue == nil {
		return
	}
	if rawProbe, exists := common.GetContextKey(c, constant.ContextKeyVideoUpscaleProbe); exists && rawProbe != nil {
		switch typed := rawProbe.(type) {
		case *dto.VideoUpscaleProbeResult:
			if typed != nil {
				copied := *typed
				task.PrivateData.GenerationQueue.VideoUpscaleProbe = &copied
			}
		case dto.VideoUpscaleProbeResult:
			copied := typed
			task.PrivateData.GenerationQueue.VideoUpscaleProbe = &copied
		}
	}
}

func normalizeUpscaleRequestFields(c *gin.Context, req *influencerCLIUpscaleRequest, surface service.InfluencerSurface) bool {
	req.MediaType = strings.ToLower(strings.TrimSpace(req.MediaType))
	req.Model = strings.TrimSpace(req.Model)
	req.SourceTaskID = strings.TrimSpace(req.SourceTaskID)
	req.ImageURL = strings.TrimSpace(req.ImageURL)
	req.VideoURL = strings.TrimSpace(req.VideoURL)
	req.Resolution = strings.TrimSpace(req.Resolution)
	req.OutputFormat = strings.TrimSpace(req.OutputFormat)
	req.BitrateLevel = strings.TrimSpace(req.BitrateLevel)
	req.Scene = strings.TrimSpace(req.Scene)
	req.EnhanceStyle = strings.TrimSpace(req.EnhanceStyle)
	for i := range req.ImageURLs {
		req.ImageURLs[i] = strings.TrimSpace(req.ImageURLs[i])
		if req.ImageURLs[i] == "" {
			influencerError(c, http.StatusBadRequest, "invalid_request", "image_urls cannot contain empty URLs")
			return false
		}
	}

	if req.MediaType != "image" && req.MediaType != "video" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "media_type must be image or video")
		return false
	}
	if req.Model == "" {
		if req.MediaType == "image" {
			if req.Resolution != "" || req.OutputFormat != "" || len(req.ImageURLs) > 1 {
				req.Model = nanoBanana3ModelName
			} else {
				_, volcImgAvail := resolveInfluencerCLIImageModelGroupForSurface(c, service.ModelVolcImageUpscale, surface)
				_, nb3Avail := resolveInfluencerCLIImageModelGroupForSurface(c, nanoBanana3ModelName, surface)
				req.Model = resolveDefaultImageUpscaleModel(volcImgAvail, nb3Avail)
			}
		} else {
			req.Model = service.ModelVolcVideoUpscaleGen
		}
	}
	return true
}

// GetInfluencerUpscaleOptions returns read-only image and video upscale capability
// options for dashboard sessions without requiring PAT scopes or CLI switches.
func GetInfluencerUpscaleOptions(c *gin.Context) {
	imageAvailable, videoAvailable, payload := resolveInfluencerCLIUpscaleOptions(c)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"availability": gin.H{
				"image_upscale": imageAvailable,
				"video_upscale": videoAvailable,
			},
			"upscale": payload,
		},
	})
}

// PostInfluencerUpscale accepts browser-session image or video upscaling
// requests from the workbench, reusing the CLI validation/probe/freeze pipeline.
func PostInfluencerUpscale(c *gin.Context) {
	if c.GetBool("use_access_token") || c.GetInt("id") <= 0 {
		influencerError(c, http.StatusUnauthorized, "unauthorized", "a dashboard login session is required")
		return
	}
	var req influencerCLIUpscaleRequest
	if !decodeInfluencerCLIRequest(
		c,
		&req,
		"media_type",
		"model",
		"source_task_id",
		"image_url",
		"image_urls",
		"video_url",
		"resolution",
		"resolution_limit",
		"output_format",
		"fps",
		"bitrate_level",
		"bitrate",
		"scene",
		"enhance_style",
	) {
		return
	}
	if !normalizeUpscaleRequestFields(c, &req, resolveDefaultInfluencerSurface(c)) {
		return
	}

	var (
		prep *preparedUpscaleRequest
		ok   bool
	)
	if req.MediaType == "image" {
		prep, ok = prepareInfluencerImageUpscale(c, req)
	} else {
		prep, ok = prepareInfluencerVideoUpscale(c, req)
	}
	if !ok {
		return
	}
	defer prep.release()

	task, err := buildInfluencerGenerationTask(c.GetInt("id"), prep.resolvedGroup, prep.queuePath, ActionInfluencerUpscale, prep.out, prep.meta, c.GetString("influencer_reference_preflight"))
	if err != nil {
		influencerError(c, http.StatusInternalServerError, "internal_error", "failed to prepare upscale")
		return
	}
	task.PrivateData.GenerationQueue.Routing = generationRequestRouting(c, prep.resolvedGroup, prep.queuePath)
	attachPreparedVideoUpscaleProbe(c, task)
	attachInfluencerImageInputs(c, task)
	if apiErr := checkInfluencerGenerationFunding(c, task, prep.out, prep.meta); apiErr != nil {
		writeInfluencerFundingError(c, apiErr)
		return
	}
	if err := task.InsertWithContext(c.Request.Context()); err != nil {
		influencerError(c, http.StatusServiceUnavailable, "generation_queue_unavailable", "failed to save generation request")
		return
	}
	prep.accepted = true
	service.TrackFirstVideoStart(task, "workbench")
	c.Set("influencer_image_inputs_retained", true)
	if _, _, err := service.EnqueueSystemTask(model.SystemTaskTypeGenerationQueue, nil); err != nil {
		common.SysError("generation scanner wakeup failed")
	}
	c.JSON(http.StatusOK, gin.H{
		"id":           task.TaskID,
		"task_id":      task.TaskID,
		"status":       "queued",
		"queue_status": task.Status,
		"created_at":   task.SubmitTime,
		"model":        task.Properties.OriginModelName,
	})
}

// PostInfluencerCLIUpscale accepts image or video upscaling requests via
// POST /api/influencer/v1/upscales with idempotency, ownership, and SSRF checks.
func PostInfluencerCLIUpscale(c *gin.Context) {
	var req influencerCLIUpscaleRequest
	if !decodeInfluencerCLIRequest(
		c,
		&req,
		"request_id",
		"surface",
		"media_type",
		"model",
		"source_task_id",
		"image_url",
		"image_urls",
		"video_url",
		"resolution",
		"resolution_limit",
		"output_format",
		"fps",
		"bitrate_level",
		"bitrate",
		"scene",
		"enhance_style",
	) {
		return
	}
	surface, ok := resolveInfluencerRequestSurface(c, req.Surface)
	if !ok {
		return
	}
	if surface == service.InfluencerSurfaceApp {
		common.SetContextKey(c, constant.ContextKeyAppBillingSurface, "app")
	}
	if !normalizeUpscaleRequestFields(c, &req, surface) {
		return
	}

	kind := "image_upscale"
	if req.MediaType == "video" {
		kind = "video_upscale"
	}
	intent := req
	intent.RequestID = ""
	if strings.TrimSpace(req.Surface) == "" {
		intent.Surface = ""
	} else {
		intent.Surface = string(surface)
	}
	payloadHash, ok := influencerCLIHash(c, req.RequestID, gin.H{"kind": kind, "input": intent})
	if !ok || replayInfluencerCLIRequest(c, req.RequestID, payloadHash) || !requireInfluencerWriteForSurface(c, surface) {
		return
	}

	var prep *preparedUpscaleRequest
	if req.MediaType == "image" {
		prep, ok = prepareInfluencerImageUpscaleForSurface(c, req, surface)
		if ok && surface == service.InfluencerSurfaceApp && req.Model == service.ModelVolcImageUpscale {
			common.SetContextKey(c, constant.ContextKeyAppBenefitCandidate, &dto.AppBenefitCandidate{
				Kind:   dto.AppBenefitUnlimitedImageUpscale,
				Strict: false,
			})
		}
	} else {
		prep, ok = prepareInfluencerVideoUpscaleForSurface(c, req, surface)
	}
	if !ok {
		return
	}
	defer prep.release()
	submitted := acceptInfluencerCLIRequest(c, req.RequestID, payloadHash, prep.resolvedGroup, prep.queuePath, ActionInfluencerUpscale, prep.out, prep.meta)
	prep.accepted = submitted || c.GetBool("influencer_image_inputs_retained")
}

func prepareInfluencerImageUpscale(c *gin.Context, req influencerCLIUpscaleRequest) (*preparedUpscaleRequest, bool) {
	return prepareInfluencerImageUpscaleForSurface(c, req, resolveDefaultInfluencerSurface(c))
}

func prepareInfluencerImageUpscaleForSurface(c *gin.Context, req influencerCLIUpscaleRequest, surface service.InfluencerSurface) (*preparedUpscaleRequest, bool) {
	if req.VideoURL != "" || req.ResolutionLimit != nil || req.FPS != nil ||
		req.BitrateLevel != "" || req.Bitrate != nil || req.Scene != "" || req.EnhanceStyle != "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "video upscale parameters are not allowed when media_type is image")
		return nil, false
	}

	sourceCount := 0
	if req.SourceTaskID != "" {
		sourceCount++
	}
	if req.ImageURL != "" {
		sourceCount++
	}
	if len(req.ImageURLs) > 0 {
		sourceCount++
	}
	if sourceCount != 1 {
		influencerError(c, http.StatusBadRequest, "invalid_request", "provide exactly one of source_task_id, image_url, or image_urls")
		return nil, false
	}

	modelName := strings.TrimSpace(req.Model)
	if modelName != nanoBanana3ModelName && modelName != service.ModelVolcImageUpscale {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported image upscale model: "+modelName)
		return nil, false
	}

	var resolvedResolution, resolvedFormat string
	if modelName == service.ModelVolcImageUpscale {
		if len(req.ImageURLs) > 1 {
			influencerError(c, http.StatusBadRequest, "invalid_request", "volc-image-upscale accepts only a single input image")
			return nil, false
		}
		if req.Resolution != "" || req.OutputFormat != "" {
			influencerError(c, http.StatusBadRequest, "invalid_request", "volc-image-upscale performs fixed 2x enhancement and does not accept resolution or output_format")
			return nil, false
		}
	} else {
		if len(req.ImageURLs) > nanoBanana3MaxImages {
			influencerError(c, http.StatusBadRequest, "invalid_request", "nano-banana-3 accepts at most 14 input images")
			return nil, false
		}
		resolvedResolution = "2K"
		if req.Resolution != "" {
			switch strings.ToUpper(req.Resolution) {
			case "2K", "4K", "8K":
				resolvedResolution = strings.ToUpper(req.Resolution)
			default:
				influencerError(c, http.StatusBadRequest, "invalid_request", "nano-banana-3 upscale resolution must be 2K, 4K, or 8K")
				return nil, false
			}
		}
		if req.OutputFormat != "" {
			switch strings.ToLower(req.OutputFormat) {
			case "png":
				resolvedFormat = "png"
			case "jpg", "jpeg":
				resolvedFormat = "jpeg"
			default:
				influencerError(c, http.StatusBadRequest, "invalid_request", "output_format must be png or jpeg")
				return nil, false
			}
		}
	}

	resolvedGroup, available := resolveInfluencerCLIImageModelGroupForSurface(c, modelName, surface)
	if !available {
		influencerError(c, http.StatusServiceUnavailable, "creation_route_unavailable", "a compatible image upscale route is currently unavailable")
		return nil, false
	}

	ctx := c.Request.Context()
	userID := c.GetInt("id")
	validateFrozenURL := func(rawURL string) bool {
		return isInfluencerMediaURL(rawURL) && isIsolatedPublicFileURL(c, rawURL) && service.ValidateSSRFProtectedFetchURL(rawURL) == nil
	}
	prep := &preparedUpscaleRequest{resolvedGroup: resolvedGroup}
	prepared := false
	defer func() {
		if !prepared {
			prep.release()
		}
	}()

	var imageURLs []string
	if req.SourceTaskID != "" {
		src, ok := ownedInfluencerCLITask(c, req.SourceTaskID)
		if !ok {
			return nil, false
		}
		if _, hasArtifact := influencerCLIArtifactURL(c, src, "image"); !hasArtifact {
			return nil, false
		}
		imgBytes, err := readOwnedUpscaleTaskArtifactBytes(ctx, src, "image", nanoBanana3MaxBytes)
		if err != nil {
			influencerError(c, http.StatusBadRequest, "creation_material_unavailable", err.Error())
			return nil, false
		}
		cfgFormat, err := validateUpscaleImagePayload(modelName, imgBytes)
		if err != nil {
			influencerError(c, http.StatusBadRequest, "invalid_reference_image", err.Error())
			return nil, false
		}
		ext := cfgFormat
		if ext == "jpeg" {
			ext = "jpg"
		}
		frozenURL, discard, err := service.FreezeInfluencerMediaBytes(ctx, userID, imgBytes, ext, "image/"+cfgFormat, validateFrozenURL)
		if err != nil {
			influencerError(c, service.InfluencerVideoInspectionStatus(err), "invalid_reference_image", err.Error())
			return nil, false
		}
		prep.cleanupFns = append(prep.cleanupFns, discard)
		imageURLs = []string{frozenURL}
	} else {
		rawList := req.ImageURLs
		if req.ImageURL != "" {
			rawList = []string{req.ImageURL}
		}
		imageURLs = make([]string, 0, len(rawList))
		for _, rawURL := range rawList {
			if err := validateInfluencerUpscaleImageURL(ctx, userID, modelName, rawURL); err != nil {
				influencerError(c, http.StatusBadRequest, "invalid_reference_image", err.Error())
				return nil, false
			}
			imageURLs = append(imageURLs, rawURL)
		}
	}

	routing := &model.GenerationRoutingPolicy{
		Mode:        model.GenerationRoutingGroup,
		Groups:      []string{resolvedGroup},
		MaxAttempts: 1,
	}
	c.Set(ctxInfluencerRouting, routing)
	applyInfluencerRoutingContext(c, routing)

	meta := map[string]any{
		"media_type": "image",
		"model":      modelName,
	}
	if req.SourceTaskID != "" {
		meta["source_task_id"] = req.SourceTaskID
	} else if req.ImageURL != "" {
		meta["image_url"] = req.ImageURL
	} else {
		meta["image_urls"] = req.ImageURLs
	}

	var queuePath string
	var out map[string]any
	if modelName == service.ModelVolcImageUpscale {
		queuePath = "/pg/images/edits"
		out = map[string]any{
			"model": service.ModelVolcImageUpscale,
			"image": imageURLs[0],
			"n":     1,
		}
	} else {
		queuePath = "/pg/images/generations"
		out = map[string]any{
			"model":      nanoBanana3ModelName,
			"task":       "upscale",
			"image_urls": imageURLs,
			"resolution": resolvedResolution,
		}
		meta["resolution"] = resolvedResolution
		if resolvedFormat != "" {
			out["output_format"] = resolvedFormat
			meta["output_format"] = resolvedFormat
		}
	}

	prep.queuePath = queuePath
	prep.out = out
	prep.meta = meta
	prepared = true
	return prep, true
}

func prepareInfluencerVideoUpscale(c *gin.Context, req influencerCLIUpscaleRequest) (*preparedUpscaleRequest, bool) {
	return prepareInfluencerVideoUpscaleForSurface(c, req, resolveDefaultInfluencerSurface(c))
}

func prepareInfluencerVideoUpscaleForSurface(c *gin.Context, req influencerCLIUpscaleRequest, surface service.InfluencerSurface) (*preparedUpscaleRequest, bool) {
	if req.ImageURL != "" || len(req.ImageURLs) > 0 || req.OutputFormat != "" {
		influencerError(c, http.StatusBadRequest, "invalid_request", "image upscale parameters are not allowed when media_type is video")
		return nil, false
	}
	if (req.SourceTaskID == "") == (req.VideoURL == "") {
		influencerError(c, http.StatusBadRequest, "invalid_request", "provide exactly one of source_task_id or video_url")
		return nil, false
	}

	modelName := strings.TrimSpace(req.Model)
	spec, ok := service.VideoUpscaleInputSpecForModel(modelName)
	if !ok {
		influencerError(c, http.StatusBadRequest, "invalid_request", "unsupported video upscale model: "+modelName)
		return nil, false
	}

	out := map[string]any{"model": modelName}
	meta := map[string]any{
		"media_type": "video",
		"model":      modelName,
	}
	if req.SourceTaskID != "" {
		meta["source_task_id"] = req.SourceTaskID
	} else {
		meta["video_url"] = req.VideoURL
	}

	if err := applyValidatedVideoUpscaleParams(modelName, req, out, meta); err != nil {
		influencerError(c, http.StatusBadRequest, "invalid_request", err.Error())
		return nil, false
	}

	resolvedGroup, available := resolveInfluencerCLIImageModelGroupForSurface(c, modelName, surface)
	if !available {
		influencerError(c, http.StatusServiceUnavailable, "creation_route_unavailable", "a compatible video upscale route is currently unavailable")
		return nil, false
	}

	ctx := c.Request.Context()
	userID := c.GetInt("id")
	var videoBytes []byte
	var err error
	if req.SourceTaskID != "" {
		src, owned := ownedInfluencerCLITask(c, req.SourceTaskID)
		if !owned {
			return nil, false
		}
		if _, hasArtifact := influencerCLIArtifactURL(c, src, "video"); !hasArtifact {
			return nil, false
		}
		videoBytes, err = readOwnedUpscaleTaskArtifactBytes(ctx, src, "video", service.VideoUpscaleMaxInputBytes)
		if err != nil {
			influencerError(c, http.StatusBadRequest, "creation_material_unavailable", err.Error())
			return nil, false
		}
	} else {
		videoBytes, err = readOrFetchUpscaleVideoBytes(ctx, userID, req.VideoURL)
		if err != nil {
			influencerError(c, http.StatusBadRequest, "reference_video_invalid", err.Error())
			return nil, false
		}
	}

	tempFile, err := os.CreateTemp("", "influencer-video-upscale-*")
	if err != nil {
		influencerError(c, http.StatusServiceUnavailable, "reference_video_unavailable", "视频准备暂不可用，请稍后重试")
		return nil, false
	}
	tempPath := tempFile.Name()
	defer os.Remove(tempPath)
	if _, writeErr := tempFile.Write(videoBytes); writeErr != nil {
		_ = tempFile.Close()
		influencerError(c, http.StatusServiceUnavailable, "reference_video_unavailable", "视频准备暂不可用，请稍后重试")
		return nil, false
	}
	if closeErr := tempFile.Close(); closeErr != nil {
		influencerError(c, http.StatusServiceUnavailable, "reference_video_unavailable", "视频准备暂不可用，请稍后重试")
		return nil, false
	}

	probe, err := service.ProbeVideoUpscaleFile(ctx, tempPath)
	if err != nil {
		influencerError(c, service.InfluencerVideoInspectionStatus(err), "reference_video_invalid", err.Error())
		return nil, false
	}
	if err := service.ValidateVideoUpscaleInput(spec, probe); err != nil {
		influencerError(c, http.StatusBadRequest, "reference_video_invalid", err.Error())
		return nil, false
	}

	validateFrozenURL := func(rawURL string) bool {
		return isInfluencerMediaURL(rawURL) && isIsolatedPublicFileURL(c, rawURL) && service.ValidateSSRFProtectedFetchURL(rawURL) == nil
	}
	ext, mimeType := videoUpscaleFileMeta(probe.Container)
	frozenURL, discard, err := service.FreezeInfluencerMediaBytes(ctx, userID, videoBytes, ext, mimeType, validateFrozenURL)
	if err != nil {
		influencerError(c, service.InfluencerVideoInspectionStatus(err), "reference_video_invalid", err.Error())
		return nil, false
	}

	probe.SourceURL = frozenURL
	out["video_url"] = frozenURL
	common.SetContextKey(c, constant.ContextKeyVideoUpscaleProbe, &probe)

	routing := &model.GenerationRoutingPolicy{
		Mode:        model.GenerationRoutingGroup,
		Groups:      []string{resolvedGroup},
		MaxAttempts: 1,
	}
	c.Set(ctxInfluencerRouting, routing)
	applyInfluencerRoutingContext(c, routing)

	return &preparedUpscaleRequest{
		resolvedGroup: resolvedGroup,
		queuePath:     "/pg/videos",
		out:           out,
		meta:          meta,
		cleanupFns:    []func(){discard},
	}, true
}

func applyValidatedVideoUpscaleParams(modelName string, req influencerCLIUpscaleRequest, out, meta map[string]any) error {
	isGen := modelName == service.ModelVolcVideoUpscaleGen
	isStandard := modelName == service.ModelVolcVideoUpscaleStandard

	allowedResolutions := []string{"240p", "360p", "480p", "540p", "720p", "1080p", "2k", "4k"}
	if isGen {
		allowedResolutions = []string{"720p", "1080p", "2k", "4k"}
	}

	if req.Resolution != "" {
		res := strings.ToLower(req.Resolution)
		if !slices.Contains(allowedResolutions, res) {
			return fmt.Errorf("unsupported resolution %q for %s", req.Resolution, modelName)
		}
		out["resolution"] = res
		meta["resolution"] = res
	} else if isGen && req.ResolutionLimit == nil {
		out["resolution"] = "720p"
		meta["resolution"] = "720p"
	}

	if req.ResolutionLimit != nil {
		if isGen {
			return fmt.Errorf("resolution_limit is not supported for %s", modelName)
		}
		if req.Resolution != "" {
			return errors.New("resolution and resolution_limit are mutually exclusive")
		}
		limit := *req.ResolutionLimit
		if limit < volcVideoMinResLimit || limit > volcVideoMaxResLimit {
			return fmt.Errorf("resolution_limit must be between %d and %d", volcVideoMinResLimit, volcVideoMaxResLimit)
		}
		out["resolution_limit"] = limit
		meta["resolution_limit"] = limit
	}

	if req.FPS != nil {
		fps := *req.FPS
		if math.IsNaN(fps) || math.IsInf(fps, 0) || fps < volcVideoMinFPS || fps > volcVideoMaxFPS {
			return fmt.Errorf("fps must be between %d and %d", volcVideoMinFPS, volcVideoMaxFPS)
		}
		out["fps"] = fps
		meta["fps"] = fps
	}

	if req.BitrateLevel != "" {
		level := strings.ToLower(req.BitrateLevel)
		if !slices.Contains([]string{"low", "medium", "high"}, level) {
			return errors.New("bitrate_level must be low, medium, or high")
		}
		out["bitrate_level"] = level
		meta["bitrate_level"] = level
	}

	if req.Bitrate != nil {
		bitrate := *req.Bitrate
		if bitrate < volcVideoMinBitrateKbps || bitrate > volcVideoMaxBitrateKbps {
			return fmt.Errorf("bitrate must be between %d and %d kbps", volcVideoMinBitrateKbps, volcVideoMaxBitrateKbps)
		}
		out["bitrate"] = bitrate
		meta["bitrate"] = bitrate
	}

	if req.Scene != "" {
		if !isStandard {
			return fmt.Errorf("scene is not supported for %s", modelName)
		}
		scene := strings.ToLower(req.Scene)
		if !slices.Contains([]string{"common", "ugc", "short_series", "aigc", "old_film"}, scene) {
			return errors.New("unsupported scene for volc-video-upscale-standard")
		}
		out["scene"] = scene
		meta["scene"] = scene
	}

	if req.EnhanceStyle != "" {
		if !isStandard {
			return fmt.Errorf("enhance_style is not supported for %s", modelName)
		}
		style := strings.ToLower(req.EnhanceStyle)
		if !slices.Contains([]string{"hd", "natural"}, style) {
			return errors.New("enhance_style must be hd or natural")
		}
		out["enhance_style"] = style
		meta["enhance_style"] = style
	}

	return nil
}

func validateUpscaleImagePayload(modelName string, imgBytes []byte) (string, error) {
	if modelName == service.ModelVolcImageUpscale {
		meta, err := service.ValidateVolcImageUpscaleBytes(imgBytes)
		if err != nil {
			return "", err
		}
		return meta.Format, nil
	}
	if int64(len(imgBytes)) > nanoBanana3MaxBytes {
		return "", errors.New("image exceeds 10 MiB limit")
	}
	_, format, err := image.DecodeConfig(bytes.NewReader(imgBytes))
	if err != nil {
		return "", errors.New("source image is invalid")
	}
	format = strings.ToLower(format)
	switch format {
	case "png", "jpeg", "webp":
		return format, nil
	default:
		return "", errors.New("unsupported source image format")
	}
}

func findOwnedActiveUpscaleFile(ctx context.Context, userID int, rawURL, unavailableMsg string) (*model.File, error) {
	if model.DB == nil {
		return nil, nil
	}
	var files []model.File
	if err := model.DB.WithContext(ctx).Where("file_url = ?", rawURL).Limit(2).Find(&files).Error; err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, nil
	}
	if len(files) != 1 || files[0].FileUrl != rawURL {
		return nil, errors.New("file URL is ambiguous")
	}
	file := &files[0]
	driver := storage.GetStorageDriver()
	if file.UserId != userID || file.Status != model.FileStatusActive || !file.ExpiresAt.After(time.Now()) ||
		driver == nil || driver.GetPublicURL(file.StorageKey) != rawURL {
		return nil, errors.New(unavailableMsg)
	}
	return file, nil
}

func validateInfluencerUpscaleImageURL(ctx context.Context, userID int, modelName, rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Opaque != "" || !strings.EqualFold(parsed.Scheme, "https") || parsed.User != nil || strings.TrimSpace(parsed.Hostname()) == "" {
		return errors.New("image URL must be a public https:// URL")
	}
	file, lookupErr := findOwnedActiveUpscaleFile(ctx, userID, rawURL, "image file is unavailable or expired")
	if lookupErr != nil {
		return lookupErr
	}
	if file != nil {
		if modelName != service.ModelVolcImageUpscale {
			return nil
		}
		reader, _, _, getErr := storage.GetStorageDriver().Get(ctx, file.StorageKey)
		if getErr != nil {
			return errors.New("image file cannot be read")
		}
		defer reader.Close()
		data, readErr := io.ReadAll(io.LimitReader(reader, service.VolcMaxImageSize+1))
		if readErr != nil {
			return errors.New("image file cannot be read")
		}
		_, err := service.ValidateVolcImageUpscaleBytes(data)
		return err
	}
	if modelName == service.ModelVolcImageUpscale {
		_, err := service.ValidateVolcImageUpscaleURL(ctx, rawURL, influencerUpscaleHTTPClient)
		return err
	}
	return service.ValidateSSRFProtectedFetchURL(rawURL)
}

func readOrFetchUpscaleVideoBytes(ctx context.Context, userID int, rawURL string) ([]byte, error) {
	parsed, parseErr := url.Parse(rawURL)
	if parseErr != nil || parsed.Opaque != "" || !strings.EqualFold(parsed.Scheme, "https") || parsed.User != nil || strings.TrimSpace(parsed.Hostname()) == "" {
		return nil, errors.New("video URL must be a public https:// URL")
	}
	file, err := findOwnedActiveUpscaleFile(ctx, userID, rawURL, "video file is unavailable or expired")
	if err != nil {
		return nil, err
	}
	if file != nil {
		reader, _, _, getErr := storage.GetStorageDriver().Get(ctx, file.StorageKey)
		if getErr != nil {
			return nil, errors.New("video file cannot be read")
		}
		defer reader.Close()
		data, readErr := io.ReadAll(io.LimitReader(reader, service.VideoUpscaleMaxInputBytes+1))
		if readErr != nil || len(data) == 0 || int64(len(data)) > service.VideoUpscaleMaxInputBytes {
			return nil, fmt.Errorf("input video is invalid or exceeds %d MiB limit", service.VideoUpscaleMaxInputBytes>>20)
		}
		return data, nil
	}
	return service.FetchVideoUpscaleBytes(ctx, rawURL, service.VideoUpscaleMaxInputBytes, influencerUpscaleHTTPClient)
}

func readOwnedUpscaleTaskArtifactBytes(ctx context.Context, src *model.Task, artifactKey string, maxBytes int64) ([]byte, error) {
	if data, _, err := service.ReadTaskArtifact(ctx, src, artifactKey, maxBytes); err == nil && len(data) > 0 {
		return data, nil
	}
	if taskHasPluginExecution(src) {
		descriptor, err := buildUpscaleTaskArtifactDescriptor(ctx, src, artifactKey)
		if err == nil && descriptor != nil {
			buffered, fetchErr := fetchTaskMediaForPersistContext(ctx, nil, src, descriptor, maxBytes, nil)
			if fetchErr == nil && len(buffered.data) > 0 {
				return buffered.data, nil
			}
		}
	}
	rawURL := strings.TrimSpace(src.GetRawUpstreamURL())
	if rawURL == "" {
		return nil, errors.New("source task artifact bytes are unavailable")
	}
	if artifactKey == "video" {
		return service.FetchVideoUpscaleBytes(ctx, rawURL, maxBytes, influencerUpscaleHTTPClient)
	}
	return fetchBoundedHTTPSBytes(ctx, rawURL, maxBytes, influencerUpscaleHTTPClient)
}

func buildUpscaleTaskArtifactDescriptor(ctx context.Context, task *model.Task, artifactKey string) (*relaychannel.TaskContentRequest, error) {
	adaptor, err := initTaskArtifactAdaptor(task)
	if err != nil {
		return nil, err
	}
	provider, ok := adaptor.(relaychannel.TaskContentRequestProvider)
	if !ok {
		return nil, errors.New("artifact content plugin is unavailable")
	}
	return provider.BuildContentRequest(ctx, task, artifactKey, relaychannel.TaskArtifactClientRequest{Method: http.MethodGet})
}

func videoUpscaleFileMeta(container string) (ext, mimeType string) {
	lower := strings.ToLower(container)
	switch {
	case strings.Contains(lower, "matroska"), strings.Contains(lower, "webm"):
		return "mkv", "video/x-matroska"
	case strings.Contains(lower, "flv"):
		return "flv", "video/x-flv"
	case strings.Contains(lower, "avi"):
		return "avi", "video/x-msvideo"
	case strings.Contains(lower, "mpegts"):
		return "ts", "video/mp2t"
	case strings.Contains(lower, "asf"):
		return "wmv", "video/x-ms-wmv"
	case lower == "mov":
		return "mov", "video/quicktime"
	default:
		return "mp4", "video/mp4"
	}
}

func fetchBoundedHTTPSBytes(ctx context.Context, rawURL string, maxBytes int64, client *http.Client) ([]byte, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Opaque != "" || !strings.EqualFold(parsed.Scheme, "https") || parsed.User != nil || strings.TrimSpace(parsed.Hostname()) == "" {
		return nil, errors.New("URL must be a public https:// URL")
	}
	httpClient := client
	if httpClient == nil {
		if ssrfErr := service.ValidateSSRFProtectedFetchURL(rawURL); ssrfErr != nil {
			return nil, ssrfErr
		}
		httpClient = service.GetSSRFProtectedHTTPClient()
	}
	clone := *httpClient
	origRedirect := httpClient.CheckRedirect
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !strings.EqualFold(req.URL.Scheme, "https") || req.URL.User != nil {
			return errors.New("redirect to non-https scheme is not allowed")
		}
		if client == nil {
			if ssrfErr := service.ValidateSSRFProtectedFetchURL(req.URL.String()); ssrfErr != nil {
				return ssrfErr
			}
		}
		if origRedirect != nil {
			return origRedirect(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := clone.Do(req)
	if err != nil {
		return nil, err
	}
	defer service.CloseResponseBodyGracefully(resp)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch returned status %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, fmt.Errorf("payload exceeds %d byte limit", maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || int64(len(data)) > maxBytes {
		return nil, errors.New("payload is empty or exceeds size limit")
	}
	return data, nil
}

func quoteSyncImageUpscaleCandidate(quote *gin.Context, task *model.Task) *relaycommon.RelayInfo {
	if common.GetContextKeyInt(quote, constant.ContextKeyChannelId) <= 0 {
		return nil
	}
	imgReq := &relaykitdto.ImageRequest{
		Model: service.ModelVolcImageUpscale,
		N:     common.GetPointer(uint(1)),
	}
	info, err := relaycommon.GenRelayInfo(quote, types.RelayFormatOpenAIImage, imgReq, nil)
	if err != nil {
		return nil
	}
	info.IsPlayground = true
	info.InitChannelMeta(quote)
	if !helper.HasModelBillingConfig(info.GetOriginModelName()) {
		return nil
	}
	priceData, err := helper.ModelPriceHelper(quote, info, 0, imgReq.GetTokenCountMeta())
	if err != nil {
		logger.LogDebug(quote, "sync image upscale quote deferred to dispatch: %v", err)
		return nil
	}
	if !priceData.FreeModel && info.PriceData.Quota == 0 && priceData.QuotaToPreConsume > 0 {
		info.PriceData.Quota = priceData.QuotaToPreConsume
	}
	return info
}

func dispatchSyncImageUpscaleTask(ctx context.Context, c *gin.Context, task *model.Task, scanner *model.SystemTask, runnerID string) {
	begun, err := model.BeginGenerationDispatch(ctx, task, scanner, runnerID)
	if err != nil || !begun {
		return
	}

	request := task.PrivateData.GenerationQueue
	var body map[string]any
	if err := common.Unmarshal(request.Body, &body); err != nil {
		finishSyncImageUpscaleTask(ctx, task, scanner.TaskID, model.TaskStatusFailure, 0, "", "invalid generation request", false, nil)
		return
	}
	if rawImg, _ := body["image"].(string); strings.Contains(rawImg, "/"+model.InternalUploadPathInfluencerReferenceFrozen+"/") {
		if err := verifyOwnedFrozenFileURL(ctx, task.UserId, rawImg); err != nil {
			finishSyncImageUpscaleTask(ctx, task, scanner.TaskID, model.TaskStatusFailure, 0, "", "参考材料不可用或已失效，任务未开始", false, nil)
			return
		}
	}

	c.Request.URL.Path = "/pg/images/edits"
	rec := httptest.NewRecorder()
	engine := gin.New()
	identityKeys := c.Keys
	var selectedChannelID int
	var settlement *model.SyncRelaySettlement
	engine.Use(func(worker *gin.Context) {
		for key, value := range identityKeys {
			worker.Set(key, value)
		}
		worker.Set("relay_mode", relayconstant.RelayModeImagesEdits)
		common.SetContextKey(worker, constant.ContextKeyCaptureSyncSettlement, true)
		if influencerUpscaleHTTPClient != nil {
			worker.Set("test_http_client", influencerUpscaleHTTPClient)
		}
	})
	engine.POST("/pg/images/edits", middleware.Distribute(), func(worker *gin.Context) {
		selectedChannelID = common.GetContextKeyInt(worker, constant.ContextKeyChannelId)
		Relay(worker, types.RelayFormatOpenAIImage)
		if selectedChannelID == 0 {
			selectedChannelID = common.GetContextKeyInt(worker, constant.ContextKeyChannelId)
		}
		if val, exists := common.GetContextKey(worker, constant.ContextKeySyncSettledInfo); exists {
			settlement, _ = val.(*model.SyncRelaySettlement)
		}
	})
	engine.ServeHTTP(rec, c.Request)

	if rec.Code != http.StatusOK {
		failReason := extractSyncUpscaleErrorMessage(rec.Body.Bytes())
		if failReason == "" {
			failReason = "image upscale failed"
		}
		finishSyncImageUpscaleTask(ctx, task, scanner.TaskID, model.TaskStatusFailure, selectedChannelID, "", failReason, false, nil)
		return
	}

	var imgResp relaykitdto.ImageResponse
	if err := common.Unmarshal(rec.Body.Bytes(), &imgResp); err != nil || len(imgResp.Data) == 0 {
		finishSyncImageUpscaleTask(ctx, task, scanner.TaskID, model.TaskStatusFailure, selectedChannelID, "", "upstream returned empty image data", false, settlement)
		return
	}

	first := imgResp.Data[0]
	resultURL := strings.TrimSpace(first.Url)
	b64 := strings.TrimSpace(first.B64Json)
	if resultURL == "" && b64 == "" {
		finishSyncImageUpscaleTask(ctx, task, scanner.TaskID, model.TaskStatusFailure, selectedChannelID, "", "upstream returned empty image payload", false, settlement)
		return
	}

	var imgBytes []byte
	var fetchErr error
	if b64 != "" {
		if _, cut, ok := strings.Cut(b64, ","); ok && strings.HasPrefix(b64, "data:") {
			b64 = cut
		}
		imgBytes, fetchErr = base64.StdEncoding.DecodeString(b64)
	} else {
		imgBytes, fetchErr = fetchBoundedHTTPSBytes(ctx, resultURL, syncUpscaleMaxOutputSize, influencerUpscaleHTTPClient)
	}

	if fetchErr != nil || len(imgBytes) == 0 {
		if resultURL != "" {
			logger.LogWarn(ctx, fmt.Sprintf("task %s sync image upscale artifact download failed (retaining URL fallback): %v", task.TaskID, fetchErr))
			finishSyncImageUpscaleTask(ctx, task, scanner.TaskID, model.TaskStatusSuccess, selectedChannelID, resultURL, "", true, settlement)
			return
		}
		finishSyncImageUpscaleTask(ctx, task, scanner.TaskID, model.TaskStatusFailure, selectedChannelID, "", "failed to decode upstream image", false, settlement)
		return
	}

	mimeType := http.DetectContentType(imgBytes)
	switch {
	case strings.HasPrefix(mimeType, "image/png"),
		strings.HasPrefix(mimeType, "image/jpeg"),
		strings.HasPrefix(mimeType, "image/webp"),
		strings.HasPrefix(mimeType, "image/bmp"):
	default:
		mimeType = "image/png"
	}

	if _, persistErr := service.PersistTaskArtifact(ctx, task, "image", mimeType, imgBytes); persistErr != nil {
		if resultURL != "" {
			logger.LogWarn(ctx, fmt.Sprintf("task %s sync image upscale persist failed (retaining URL fallback): %v", task.TaskID, persistErr))
			finishSyncImageUpscaleTask(ctx, task, scanner.TaskID, model.TaskStatusSuccess, selectedChannelID, resultURL, "", true, settlement)
			return
		}
		finishSyncImageUpscaleTask(ctx, task, scanner.TaskID, model.TaskStatusFailure, selectedChannelID, "", "failed to persist image artifact", false, settlement)
		return
	}

	finishSyncImageUpscaleTask(ctx, task, scanner.TaskID, model.TaskStatusSuccess, selectedChannelID, resultURL, "", true, settlement)
}

func extractSyncUpscaleErrorMessage(body []byte) string {
	var parsed struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if common.Unmarshal(body, &parsed) == nil {
		if msg := strings.TrimSpace(parsed.Error.Message); msg != "" {
			return msg
		}
		if msg := strings.TrimSpace(parsed.Message); msg != "" {
			return msg
		}
	}
	return ""
}

func finishSyncImageUpscaleTask(ctx context.Context, task *model.Task, claimOwner string, status model.TaskStatus, channelID int, resultURL, failReason string, succeeded bool, settlement *model.SyncRelaySettlement) {
	platform := constant.TaskPlatform("")
	if succeeded || settlement != nil {
		platform = constant.TaskPlatform("jimeng")
	}
	if err := model.FinishSyncGenerationDispatch(ctx, task, claimOwner, status, platform, channelID, resultURL, failReason, settlement); err != nil {
		common.SysError("sync image upscale task completion failed: " + err.Error())
		return
	}
	if status == model.TaskStatusFailure && settlement != nil && (settlement.Quota > 0 || settlement.BillingSource == service.BillingSourceSubscription || settlement.BillingSource == service.BillingSourceApp) {
		refundTask := *task
		refundTask.Status = model.TaskStatusFailure
		refundTask.Quota = settlement.Quota
		if channelID > 0 {
			refundTask.ChannelId = channelID
		} else if settlement.ChannelId > 0 {
			refundTask.ChannelId = settlement.ChannelId
		}
		if settlement.Group != "" {
			refundTask.Group = settlement.Group
		}
		refundTask.PrivateData.BillingSource = settlement.BillingSource
		refundTask.PrivateData.SubscriptionId = settlement.SubscriptionId
		refundTask.PrivateData.SubscriptionWalletConsumed = settlement.SubscriptionWalletConsumed
		refundTask.PrivateData.SubscriptionAllowanceEpoch = settlement.SubscriptionAllowanceEpoch
		refundTask.PrivateData.SubscriptionAllowanceAllocated = settlement.SubscriptionAllowanceAllocated
		refundTask.PrivateData.AppBillingReservationKey = settlement.AppBillingReservationKey
		refundTask.PrivateData.AppBenefitApplied = settlement.AppBenefitApplied
		refundTask.PrivateData.TokenId = settlement.TokenId
		if settlement.OriginModelName != "" {
			refundTask.Properties.OriginModelName = settlement.OriginModelName
		}
		if settlement.UpstreamModelName != "" {
			refundTask.Properties.UpstreamModelName = settlement.UpstreamModelName
		}
		refundTask.PrivateData.BillingContext = &model.TaskBillingContext{
			OriginModelName: settlement.OriginModelName,
		}
		service.RefundTaskQuota(ctx, &refundTask, failReason)
	}
}

func preflightInfluencerUpscaleFrozenMedia(ctx context.Context, userID int, out map[string]any) error {
	if rawVideoURL, ok := out["video_url"].(string); ok && strings.TrimSpace(rawVideoURL) != "" {
		return verifyOwnedFrozenFileURL(ctx, userID, rawVideoURL)
	}
	if rawList, ok := out["image_urls"].([]any); ok {
		for _, item := range rawList {
			rawURL, _ := item.(string)
			trimmed := strings.TrimSpace(rawURL)
			if trimmed == "" {
				return errors.New("empty image reference")
			}
			if strings.Contains(trimmed, "/"+model.InternalUploadPathInfluencerReferenceFrozen+"/") {
				if err := verifyOwnedFrozenFileURL(ctx, userID, trimmed); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func verifyOwnedFrozenFileURL(ctx context.Context, userID int, rawURL string) error {
	driver := storage.GetStorageDriver()
	file, err := model.GetUniqueFileByURL(ctx, rawURL)
	if err != nil {
		return err
	}
	if file.UserId != userID || file.Status != model.FileStatusActive || !file.ExpiresAt.After(time.Now()) ||
		!strings.HasPrefix(file.StorageKey, model.InternalUploadPathInfluencerReferenceFrozen+"/") ||
		path.Clean(file.StorageKey) != file.StorageKey ||
		path.Dir(file.StorageKey) != model.InternalUploadPathInfluencerReferenceFrozen ||
		driver.GetPublicURL(file.StorageKey) != rawURL {
		return errors.New("frozen media is unavailable")
	}
	reader, _, _, err := driver.Get(ctx, file.StorageKey)
	if err != nil {
		return err
	}
	_, readErr := io.CopyN(io.Discard, reader, 1)
	closeErr := reader.Close()
	if readErr != nil || closeErr != nil {
		return errors.New("frozen media cannot be read")
	}
	return nil
}
