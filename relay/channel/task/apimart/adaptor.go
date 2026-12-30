package apimart

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/relay/channel"
	taskcommon "github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	hosttypes "github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/pkg/errors"
)

// TaskAdaptor implements APIMart async media:
//
//	POST /v1/videos/generations   (video: kling, seedance, …)
//	POST /v1/midjourney/generations (midjourney)
//	POST /v1/music/generations   (suno)
//	POST /v1/music/generations/sounds (suno sound effects)
//	GET  /v1/tasks/{task_id}     (unified poll)
//
// Docs: https://docs.apimart.ai/en

const (
	kindVideo       = "video"
	kindMidjourney  = "midjourney"
	kindMusic       = "music"
	kindSoundEffect = "sound"

	defaultBaseURL = "https://api.apimart.ai"
	// fork: upstream retired the v4 default (400: "Suno 旧版本 v4 已下线"), so the
	// injected default tracks the versions APIMart still serves.
	defaultSunoVersion    = "v6"
	contextKeyApimartKind = "apimart_task_kind"

	contextKeyOmniHumanAudioSeconds = "apimart_omnihuman_audio_seconds"
	omniHumanCreditsPerSecond       = 5.0
	omniHumanMaxBilledSeconds       = 301.0
)

type cachedOmniHumanAudio struct {
	URL     string
	Seconds float64
}

var probeOmniHumanAudioDuration = func(ctx context.Context, rawURL string) (float64, error) {
	return service.ProbeAudioInputURL(ctx, rawURL, service.OmniHumanMaxAudioBytes, service.OmniHumanMinAudioSeconds, service.OmniHumanMaxAudioSeconds, nil)
}

type TaskAdaptor struct {
	taskcommon.BaseBilling
	ChannelType  int
	baseURL      string
	apiKey       string
	managedVideo bool
}

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.ChannelType = info.ChannelType
	a.baseURL = strings.TrimRight(info.ChannelBaseUrl, "/")
	a.apiKey = info.ApiKey
}

func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) *taskdto.TaskError {
	if info != nil && info.TaskRelayInfo != nil {
		info.AutoDurationBilling = false
	}
	var raw map[string]any
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}

	modelName := strings.TrimSpace(info.OriginModelName)
	if modelName == "" {
		if m, ok := raw["model"].(string); ok {
			modelName = strings.TrimSpace(m)
			info.OriginModelName = modelName
		}
	}
	if modelName == "" {
		return service.TaskErrorWrapperLocal(fmt.Errorf("model is required"), "invalid_request", http.StatusBadRequest)
	}

	kind := detectKind(modelName, requestPath(c))
	filter, managed := service.GetChannelConstraints(c).VideoFilter()
	a.managedVideo = managed && filter.VideoRequest != nil && filter.VideoRequest.Protocol == modelcontracts.VideoProtocolGenerations
	if a.managedVideo {
		kind = kindVideo
	}
	c.Set(contextKeyApimartKind, kind)
	info.Action = constant.TaskActionGenerate

	// Validate video contract, tier billing policy, and duration inputs using the
	// same estimator as EstimateBillingValidated so both stages agree fail-closed.
	if kind == kindVideo {
		effectiveModel := modelName
		if a.managedVideo {
			requestModel := modelcontracts.ActiveVideoCapabilities().NativeRequestModel(modelName)
			normalized, _, err := normalizeManagedVideoRequest(requestModel, raw)
			if err != nil {
				return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
			}
			raw = normalized
			if requestModel != "" {
				effectiveModel = requestModel
			}
		} else if isPhaseOneVideoModel(modelName) {
			normalized, err := validatePhaseOneVideoRequest(modelName, raw)
			if err != nil {
				return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
			}
			raw = normalized
		} else if isOmniHuman20Request(info, effectiveModel) {
			normalized, err := validatePhaseOneVideoRequest("omnihuman-2-0", raw)
			if err != nil {
				return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
			}
			raw = normalized
			effectiveModel = "omnihuman-2-0"
		}
		if isOmniHuman20Request(info, effectiveModel) {
			if _, err := ensureOmniHumanAudioProbed(c, raw); err != nil {
				if errors.Is(err, service.ErrInfluencerVideoBusy) || errors.Is(err, service.ErrInfluencerVideoUnavailable) {
					taskErr := service.TaskErrorWrapperLocal(err, "service_unavailable", http.StatusServiceUnavailable)
					taskErr.NoRetry = true
					return taskErr
				}
				return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
			}
		}
		_, autoDuration, err := estimateVideoBillingForRequest(c, info, effectiveModel, raw)
		if err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if info != nil && info.TaskRelayInfo != nil {
			info.AutoDurationBilling = autoDuration
		}
	}

	// Store raw for BuildRequestBody (preserves extra fields: duration, version, aspect_ratio, …)
	c.Set("task_request_raw", raw)
	return nil
}

func requestPath(c *gin.Context) string {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return ""
	}
	return c.Request.URL.Path
}

func ensureOmniHumanAudioProbed(c *gin.Context, raw map[string]any) (float64, error) {
	audios := stringSliceValue(raw["audio_urls"])
	if len(audios) != 1 {
		return 0, fmt.Errorf("audio_url is required for omnihuman-2-0")
	}
	audioURL := audios[0]
	if c != nil {
		if cachedVal, exists := c.Get(contextKeyOmniHumanAudioSeconds); exists {
			if cached, ok := cachedVal.(cachedOmniHumanAudio); ok && cached.URL == audioURL && cached.Seconds > 0 {
				return cached.Seconds, nil
			}
		}
	}
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	seconds, err := probeOmniHumanAudioDuration(ctx, audioURL)
	if err != nil {
		return 0, err
	}
	if c != nil {
		c.Set(contextKeyOmniHumanAudioSeconds, cachedOmniHumanAudio{URL: audioURL, Seconds: seconds})
	}
	return seconds, nil
}

func isOmniHuman20Request(info *relaycommon.RelayInfo, candidateModel string) bool {
	if canonical, ok := canonicalPhaseOneVideoModel(candidateModel); ok && canonical == "omnihuman-2-0" {
		return true
	}
	if info == nil {
		return false
	}
	if canonical, ok := canonicalPhaseOneVideoModel(info.OriginModelName); ok && canonical == "omnihuman-2-0" {
		return true
	}
	if canonical, ok := canonicalPhaseOneVideoModel(info.GetUpstreamModelName()); ok && canonical == "omnihuman-2-0" {
		return true
	}
	return false
}

func estimateVideoBillingForRequest(c *gin.Context, info *relaycommon.RelayInfo, originModel string, body map[string]any) (map[string]float64, bool, error) {
	policy := ""
	if info != nil && info.ChannelMeta != nil {
		policy = info.ChannelOtherSettings.VideoTierBillingPolicy
	}
	origin := strings.TrimSpace(originModel)
	rateModel := origin
	if upstream := strings.TrimSpace(info.GetUpstreamModelName()); upstream != "" {
		rateModel = upstream
	}
	var probedAudioSec float64
	if isOmniHuman20Request(info, origin) {
		if c != nil {
			if cachedVal, exists := c.Get(contextKeyOmniHumanAudioSeconds); exists {
				audios := stringSliceValue(body["audio_urls"])
				if cached, ok := cachedVal.(cachedOmniHumanAudio); ok && len(audios) == 1 && cached.URL == audios[0] {
					probedAudioSec = cached.Seconds
				}
			}
		}
	}
	return estimateVideoBillingWithPolicyAndAudio(policy, origin, rateModel, body, probedAudioSec)
}

func detectKind(modelName, path string) string {
	m := strings.ToLower(strings.TrimSpace(modelName))
	p := strings.ToLower(path)
	switch {
	// fork: sound effects are a sub-path of the Suno music family, so they must
	// be matched before the broader suno/music test below.
	case strings.Contains(m, "sounds") || strings.Contains(m, "sound-effect") || strings.Contains(m, "sfx") || strings.HasSuffix(p, "/music/generations/sounds"):
		return kindSoundEffect
	case strings.Contains(m, "suno") || strings.Contains(p, "/music") || strings.Contains(p, "/suno"):
		return kindMusic
	case strings.Contains(m, "midjourney") || strings.HasPrefix(m, "mj_") || strings.Contains(p, "/midjourney") || strings.Contains(p, "/mj"):
		return kindMidjourney
	default:
		return kindVideo
	}
}

func (a *TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	ratios, err := a.EstimateBillingValidated(c, info)
	if err != nil {
		return nil
	}
	return ratios
}

func (a *TaskAdaptor) readAndValidateBilling(c *gin.Context, info *relaycommon.RelayInfo) (kind string, body map[string]any, rateModel string, ratios map[string]float64, err error) {
	if info == nil {
		return "", nil, "", nil, fmt.Errorf("relay info is required")
	}
	if info.TaskRelayInfo != nil {
		info.AutoDurationBilling = false
	}
	kind = detectKind(info.OriginModelName, requestPath(c))
	if !a.managedVideo && (kind == kindMusic || kind == kindSoundEffect || kind == kindMidjourney) {
		return kind, nil, "", map[string]float64{"units": 1}, nil
	}
	if c != nil {
		if raw, exists := c.Get("task_request_raw"); exists {
			body, _ = raw.(map[string]any)
		}
		if body == nil && c.Request != nil && c.Request.Body != nil {
			body = map[string]any{}
			if err := common.UnmarshalBodyReusable(c, &body); err != nil {
				return "", nil, "", nil, err
			}
		}
	}
	ratios, autoDuration, err := estimateVideoBillingForRequest(c, info, info.OriginModelName, body)
	if err != nil {
		return "", nil, "", nil, err
	}
	if info.TaskRelayInfo != nil {
		info.AutoDurationBilling = autoDuration
	}
	rateModel = strings.TrimSpace(info.OriginModelName)
	if upstream := strings.TrimSpace(info.GetUpstreamModelName()); upstream != "" {
		rateModel = upstream
	}
	return kind, body, rateModel, ratios, nil
}

func (a *TaskAdaptor) EstimateBillingValidated(c *gin.Context, info *relaycommon.RelayInfo) (map[string]float64, error) {
	_, _, _, ratios, err := a.readAndValidateBilling(c, info)
	return ratios, err
}

func (a *TaskAdaptor) ExtractUsageFacts(c *gin.Context, info *relaycommon.RelayInfo) map[string]any {
	facts, err := a.ExtractUsageFactsValidated(c, info)
	if err != nil {
		return nil
	}
	return facts
}

func (a *TaskAdaptor) ExtractUsageFactsValidated(c *gin.Context, info *relaycommon.RelayInfo) (map[string]any, error) {
	kind, body, rateModel, ratios, err := a.readAndValidateBilling(c, info)
	if err != nil {
		return nil, err
	}
	if !a.managedVideo && (kind == kindMusic || kind == kindSoundEffect || kind == kindMidjourney) {
		return map[string]any{"units": float64(1)}, nil
	}
	return extractVideoUsageFacts(info.OriginModelName, rateModel, body, ratios["seconds"])
}

func (a *TaskAdaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	base := a.baseURL
	if base == "" {
		base = defaultBaseURL
	}
	if a.managedVideo {
		return base + "/v1/videos/generations", nil
	}
	// Kind is also recoverable from model name if context is unavailable.
	kind := detectKind(info.OriginModelName, "")
	switch kind {
	case kindSoundEffect:
		return base + "/v1/music/generations/sounds", nil
	case kindMusic:
		return base + "/v1/music/generations", nil
	case kindMidjourney:
		return base + "/v1/midjourney/generations", nil
	default:
		return base + "/v1/videos/generations", nil
	}
}

func (a *TaskAdaptor) BuildRequestHeader(c *gin.Context, req *http.Request, info *relaycommon.RelayInfo) error {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+info.ApiKey)
	return nil
}

func (a *TaskAdaptor) BuildRequestBody(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	raw, _ := c.Get("task_request_raw")
	body, ok := raw.(map[string]any)
	if !ok || body == nil {
		body = map[string]any{}
		_ = common.UnmarshalBodyReusable(c, &body)
	}
	// Shallow copy so we do not mutate the cached map oddly
	out := make(map[string]any, len(body)+4)
	for k, v := range body {
		out[k] = v
	}

	upstream := ""
	if canonical, ok := canonicalPhaseOneVideoModel(info.OriginModelName); ok && !info.IsModelMapped {
		// The documented phase-one map supplies the default APIMart wire name.
		// A channel that sets an explicit model_mapping (IsModelMapped) overrides
		// this fallback so a deliberate SKU — e.g. seedance-2.5-text-to-video —
		// reaches upstream instead of the generic phase-one alias.
		upstream = phaseOneWireModels[canonical]
	} else {
		upstream = strings.TrimSpace(info.UpstreamModelName)
		if upstream == "" {
			upstream = strings.TrimSpace(info.OriginModelName)
		}
		if !info.IsModelMapped {
			upstream = mapUpstreamModel(upstream)
		}
	}
	out["model"] = upstream

	kind := detectKind(info.OriginModelName, c.Request.URL.Path)
	if a.managedVideo {
		kind = kindVideo
	}
	if kind == kindMusic {
		if _, ok := out["version"]; !ok {
			out["version"] = defaultSunoVersion
		}
		// APIMart inspiration mode uses custom=false when only prompt is set
		if _, ok := out["custom"]; !ok {
			out["custom"] = false
		}
		// fork: ignore legacy duration in inspiration mode, where the upstream rejects it.
		if custom, ok := out["custom"].(bool); ok && !custom {
			delete(out, "duration")
		}
	}
	if kind == kindMidjourney {
		// Unified MJ route injects model server-side; still send model for billing clarity.
		if prompt, _ := out["prompt"].(string); strings.TrimSpace(prompt) == "" {
			return nil, fmt.Errorf("prompt is required for midjourney")
		}
	}
	if kind == kindVideo {
		operation := strings.TrimSpace(asString(out["operation"]))
		delete(out, "operation")
		if isHappyWanUpstreamOrOrigin(info.OriginModelName, upstream) {
			normalizeHappyWanRequestBody(out, operation)
		} else if isEvoLinkWanUpstream(upstream) {
			normalizeEvoLinkWanRequestBody(out)
		} else if isWanVideoUpstream(upstream) {
			normalizeWanVideoRequestBody(out)
		} else if isEvoLinkMagi25Upstream(upstream) {
			normalizeEvoLinkMagiRequestBody(out, operation, "magi-2.5")
		} else if isEvoLinkMagi2Upstream(upstream) {
			normalizeEvoLinkMagiRequestBody(out, operation, "magi-2")
		} else if strings.EqualFold(strings.TrimSpace(upstream), "magi-2") {
			op := operation
			if op == "" {
				op = inferEvoLinkOperationFromBody(out)
			}
			if op == opVideoMultiRef && strings.TrimSpace(asString(out["omni_reference_task_type"])) == "" {
				out["omni_reference_task_type"] = "reference"
			}
		} else if isEvoLinkSeedance25FlashUpstream(upstream) {
			normalizeEvoLinkSeedance25FlashRequestBody(out, operation)
		} else if isEvoLinkSeedance26FlashUpstream(upstream) {
			normalizeEvoLinkSeedance26RequestBody(out, operation, "seedance-2.6-flash")
		} else if isEvoLinkSeedance26Upstream(upstream) {
			normalizeEvoLinkSeedance26RequestBody(out, operation, "seedance-2.6")
		} else if isEvoLinkKling45Upstream(upstream) {
			normalizeEvoLinkKling45RequestBody(out, operation)
		} else if isKling45UpstreamOrOrigin(info.OriginModelName, upstream) {
			normalizeKling45APIMartRequestBody(out, operation)
		} else if isMuse20UpstreamOrOrigin(info.OriginModelName, upstream) {
			normalizeMuse20APIMartRequestBody(out, operation)
		} else if isOmniHuman20UpstreamOrOrigin(info.OriginModelName, upstream) {
			normalizeOmniHuman20RequestBody(out, upstream)
		}
		// fork: Omni-Flash-Ext 的按次价只覆盖 ≤1080P 档，超档（4K / 超时长）在入口拒绝，避免上游计费高于售价。
		if isOmniFlashExtModel(upstream) || isOmniFlashExtModel(info.OriginModelName) {
			if err := validateOmniFlashExtCaps(out); err != nil {
				return nil, err
			}
		}
		if !a.managedVideo && !isPhaseOneVideoModel(info.OriginModelName) && !isOmniHuman20UpstreamOrOrigin(info.OriginModelName, upstream) {
			if prompt, _ := out["prompt"].(string); strings.TrimSpace(prompt) == "" {
				return nil, fmt.Errorf("prompt is required for video generation")
			}
		}
	}

	data, err := common.Marshal(out)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(data), nil
}

// mapUpstreamModel maps public OmniMux ids to APIMart model ids.
func mapUpstreamModel(name string) string {
	n := strings.TrimSpace(name)
	if canonical, ok := canonicalPhaseOneVideoModel(n); ok {
		return phaseOneWireModels[canonical]
	}
	switch strings.ToLower(n) {
	case "mj_imagine", "mj-imagine":
		return "midjourney"
	// fork: the public sound-effect id rides Suno's music upstream model.
	case "suno-sounds", "suno-sound-effect":
		return "suno"
	default:
		return n
	}
}

// isEvoLinkWanUpstream identifies the EvoLink Wan 3.0 wire SKUs. EvoLink's
// video API names its quality and duration fields `quality` and `duration`,
// while the gateway's task request surface uses `resolution` and `seconds`.
// Without this translation EvoLink silently falls back to its 720p/5s defaults,
// so the customer-facing resolution tier and the supplier cost diverge.
func isEvoLinkWanUpstream(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if !strings.HasPrefix(lower, "wan3.0-") || isWanVideoUpstream(lower) {
		return false
	}
	return strings.Contains(lower, "text-to-video") ||
		strings.Contains(lower, "image-to-video") ||
		strings.Contains(lower, "reference-video") ||
		strings.Contains(lower, "reference-to-video")
}

func isWanVideoUpstream(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "wan3.0-video" || lower == "wan3.0-video-prime"
}

// normalizeWanVideoRequestBody aligns canonical Wan 3.0 wire SKUs
// (wan3.0-video / wan3.0-video-prime) with their upstream schema:
// uppercase `resolution` (defaulting omitted requests to "720P" to match
// billing), `duration` (defaulting omitted requests to defaultVideoSeconds),
// and `aspect_ratio` (migrated from gateway `size`).
func normalizeWanVideoRequestBody(body map[string]any) {
	if value, ok := body["resolution"]; ok && value != nil && strings.TrimSpace(fmt.Sprint(value)) != "" {
		body["resolution"] = strings.ToUpper(strings.TrimSpace(fmt.Sprint(value)))
	} else if value, ok := body["quality"]; ok && value != nil && strings.TrimSpace(fmt.Sprint(value)) != "" {
		body["resolution"] = strings.ToUpper(strings.TrimSpace(fmt.Sprint(value)))
	} else {
		body["resolution"] = "720P"
	}
	delete(body, "quality")

	if value, ok := body["duration"]; !ok || value == nil {
		if sec, hasSec := body["seconds"]; hasSec && sec != nil {
			body["duration"] = sec
		} else {
			body["duration"] = defaultVideoSeconds
		}
	}
	delete(body, "seconds")

	if value, ok := body["size"]; ok {
		if _, exists := body["aspect_ratio"]; !exists && value != nil {
			if size := strings.TrimSpace(fmt.Sprint(value)); size != "" && size != "auto" {
				body["aspect_ratio"] = size
			}
		}
		delete(body, "size")
	}
}

func normalizeEvoLinkWanRequestBody(body map[string]any) {
	if value, ok := body["resolution"]; ok {
		if value != nil {
			if _, exists := body["quality"]; !exists {
				body["quality"] = strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
			}
		}
		delete(body, "resolution")
	} else if value, ok := body["quality"]; ok && value != nil {
		body["quality"] = strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
	}
	if _, ok := body["duration"]; !ok {
		if value, ok := body["seconds"]; ok {
			body["duration"] = value
		}
	}
	delete(body, "seconds")
	if value, ok := body["size"]; ok {
		if _, exists := body["aspect_ratio"]; !exists && value != nil {
			if size := strings.TrimSpace(fmt.Sprint(value)); size != "" && size != "auto" {
				body["aspect_ratio"] = size
			}
		}
		delete(body, "size")
	}
}

func isEvoLinkMagi25Upstream(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return strings.HasPrefix(lower, "magi-2.5-") || strings.HasPrefix(lower, "magi-2-5-")
}

func isEvoLinkMagi2Upstream(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return strings.HasPrefix(lower, "magi-2-") && !strings.HasPrefix(lower, "magi-2-5-")
}

func isEvoLinkSeedance25FlashUpstream(name string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "seedance-2.5-flash")
}

func isEvoLinkSeedance26FlashUpstream(name string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "seedance-2.6-flash")
}

func isEvoLinkSeedance26Upstream(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return strings.HasPrefix(lower, "seedance-2.6-") && !isEvoLinkSeedance26FlashUpstream(lower)
}

func isEvoLinkKling45Upstream(name string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(name)), "kling-v4.5-preview-")
}

func isKling45UpstreamOrOrigin(origin, upstream string) bool {
	for _, candidate := range []string{origin, upstream} {
		if canonical, ok := canonicalPhaseOneVideoModel(candidate); ok && canonical == "kling-4-5" {
			return true
		}
	}
	return false
}

func normalizeKling45APIMartRequestBody(body map[string]any, operation string) {
	if operation == "" {
		operation = inferEvoLinkOperationFromBody(body)
	}
	delete(body, "audio")
	delete(body, "generate_audio")
	delete(body, "size")
	delete(body, "quality")
	// APIMart rejects aspect_ratio on frame-driven Kling 4.5 requests and does
	// not document "adaptive" as an explicit T2V ratio.
	if operation == opFirstFrame || operation == opFirstLastFrame || strings.EqualFold(asString(body["aspect_ratio"]), "adaptive") {
		delete(body, "aspect_ratio")
	}
}

func normalizeEvoLinkKling45RequestBody(body map[string]any, operation string) {
	if operation == "" {
		operation = inferEvoLinkOperationFromBody(body)
	}
	if operation == opFirstFrame || operation == opFirstLastFrame {
		body["model"] = "kling-v4.5-preview-image-to-video"
	} else {
		body["model"] = "kling-v4.5-preview-text-to-video"
	}
	var first, last string
	if raw, exists := body["image_with_roles"]; exists && raw != nil {
		var rows []map[string]any
		switch typed := raw.(type) {
		case []any:
			for _, item := range typed {
				if m, ok := item.(map[string]any); ok {
					rows = append(rows, m)
				}
			}
		case []map[string]any:
			rows = typed
		}
		for _, row := range rows {
			u := strings.TrimSpace(asString(row["url"]))
			if u == "" {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(asString(row["role"]))) {
			case "first", "first_frame":
				if first == "" {
					first = u
				}
			case "last", "last_frame":
				if last == "" {
					last = u
				}
			}
		}
	}
	delete(body, "image_with_roles")
	delete(body, "image_urls")
	if first != "" {
		body["image_start"] = first
	}
	if last != "" {
		body["image_end"] = last
	}
	normalizeEvoLinkCommonVideoFields(body)
	if operation == opFirstFrame || operation == opFirstLastFrame || strings.EqualFold(asString(body["aspect_ratio"]), "adaptive") {
		delete(body, "aspect_ratio")
	}
	for _, field := range []string{"nsfw_check", "audio", "generate_audio", "output_format", "watermark", "return_last_frame", "omni_reference_task_type", "generation_type"} {
		delete(body, field)
	}
}

func isOmniHuman20UpstreamOrOrigin(origin, upstream string) bool {
	for _, candidate := range []string{origin, upstream} {
		if canonical, ok := canonicalPhaseOneVideoModel(candidate); ok && canonical == "omnihuman-2-0" {
			return true
		}
	}
	return false
}

func normalizeOmniHuman20RequestBody(body map[string]any, upstream string) {
	audios := stringSliceValue(body["audio_urls"])
	images := stringSliceValue(body["image_urls"])
	prompt := strings.TrimSpace(asString(body["prompt"]))
	callbackURL := strings.TrimSpace(asString(body["callback_url"]))
	for k := range body {
		delete(body, k)
	}
	targetModel := strings.TrimSpace(upstream)
	if targetModel == "" {
		targetModel = "omnihuman-2.0"
	}
	body["model"] = targetModel
	if len(images) == 1 {
		body["image_urls"] = []string{images[0]}
	}
	if len(audios) == 1 {
		body["audio_url"] = audios[0]
	}
	if prompt != "" {
		body["prompt"] = prompt
	}
	if callbackURL != "" {
		body["callback_url"] = callbackURL
	}
}

func isOmniHuman20Task(task *model.Task) bool {
	if task == nil {
		return false
	}
	for _, name := range []string{task.Properties.OriginModelName, task.Properties.UpstreamModelName} {
		if canonical, ok := canonicalPhaseOneVideoModel(name); ok && canonical == "omnihuman-2-0" {
			return true
		}
	}
	if bc := task.PrivateData.BillingContext; bc != nil {
		if canonical, ok := canonicalPhaseOneVideoModel(bc.OriginModelName); ok && canonical == "omnihuman-2-0" {
			return true
		}
	}
	return false
}

func extractOmniHumanActualSeconds(result, dataUsage, dataDirect, flatUsage, flatDirect map[string]any) (float64, bool) {
	var resultUsage map[string]any
	if result != nil {
		resultUsage, _ = result["usage"].(map[string]any)
	}
	// envelopeDurationKeys excludes bare top-level duration/seconds (wall-clock processing time).
	if sec, ok := extractActualVideoDuration(result, dataUsage, dataDirect, flatUsage, flatDirect); ok && sec > 0 && sec <= omniHumanMaxBilledSeconds {
		return math.Ceil(sec*10-1e-9) / 10, true
	}
	for _, usageMap := range []map[string]any{dataUsage, resultUsage, flatUsage} {
		if usageMap == nil {
			continue
		}
		var rawCredits any
		if v, ok := usageMap["credits_used"]; ok && v != nil {
			rawCredits = v
		} else if costObj, ok := usageMap["cost"].(map[string]any); ok && costObj != nil {
			rawCredits = costObj["credits"]
		}
		if credits, ok := parseFiniteSeconds(rawCredits); ok && credits > 0 {
			sec := math.Ceil((credits/omniHumanCreditsPerSecond)*10-1e-9) / 10
			if sec > 0 && sec <= omniHumanMaxBilledSeconds {
				return sec, true
			}
		}
	}
	return 0, false
}

func isMuse20UpstreamOrOrigin(origin, upstream string) bool {
	for _, candidate := range []string{origin, upstream} {
		if canonical, ok := canonicalPhaseOneVideoModel(candidate); ok && canonical == "muse-video-2-0" {
			return true
		}
	}
	return false
}

func normalizeMuse20APIMartRequestBody(body map[string]any, operation string) {
	if operation == "" {
		operation = inferEvoLinkOperationFromBody(body)
	}
	delete(body, "size")
	delete(body, "quality")
	delete(body, "audio")
	if strings.EqualFold(asString(body["aspect_ratio"]), "adaptive") {
		body["aspect_ratio"] = "auto"
	}
	if operation == opFirstFrame || operation == opFirstLastFrame {
		delete(body, "aspect_ratio")
	}
}

func isHappyWanUpstreamOrOrigin(origin, upstream string) bool {
	for _, candidate := range []string{origin, upstream} {
		if canonical, ok := canonicalPhaseOneVideoModel(candidate); ok && canonical == "happywan" {
			return true
		}
	}
	return false
}

func normalizeHappyWanRequestBody(body map[string]any, operation string) {
	delete(body, "output_format")
	if value, ok := body["size"]; ok {
		if _, exists := body["aspect_ratio"]; !exists && value != nil {
			if size := strings.TrimSpace(fmt.Sprint(value)); size != "" {
				body["aspect_ratio"] = size
			}
		}
		delete(body, "size")
	}
	if value, ok := body["generate_audio"]; ok {
		if _, exists := body["audio"]; !exists && value != nil {
			body["audio"] = value
		}
		delete(body, "generate_audio")
	}
	if operation == "" {
		operation = inferEvoLinkOperationFromBody(body)
	}
	if operation == opVideoMultiRef || operation == opVideoEdit || operation == opVideoExtend {
		if strings.TrimSpace(asString(body["omni_reference_task_type"])) == "" {
			body["omni_reference_task_type"] = seedanceTaskType(operation)
		}
		if operation == opVideoMultiRef && strings.TrimSpace(asString(body["generation_type"])) == "" {
			hasReferenceImage := len(stringSliceValue(body["image_urls"])) > 0
			if !hasReferenceImage {
				if rawRoles, exists := body["image_with_roles"]; exists && rawRoles != nil {
					var rows []map[string]any
					switch typed := rawRoles.(type) {
					case []any:
						for _, item := range typed {
							if m, ok := item.(map[string]any); ok {
								rows = append(rows, m)
							}
						}
					case []map[string]any:
						rows = typed
					}
					for _, row := range rows {
						role := strings.ToLower(strings.TrimSpace(asString(row["role"])))
						if (role == "reference" || role == "reference_image") && strings.TrimSpace(asString(row["url"])) != "" {
							hasReferenceImage = true
							break
						}
					}
				}
			}
			if hasReferenceImage {
				// APIMart rejects reference image calls without generation_type="reference".
				body["generation_type"] = "reference"
			}
		}
	}
}

// flattenEvoLinkRoleImages translates gateway `image_with_roles` entries into
// EvoLink's ordered `image_urls` array and removes `image_with_roles`.
func flattenEvoLinkRoleImages(body map[string]any, operation string) {
	raw, exists := body["image_with_roles"]
	if !exists || raw == nil {
		delete(body, "image_with_roles")
		return
	}
	var first, last string
	var refs []string
	var rows []map[string]any
	switch typed := raw.(type) {
	case []any:
		for _, item := range typed {
			if m, ok := item.(map[string]any); ok {
				rows = append(rows, m)
			}
		}
	case []map[string]any:
		rows = typed
	}
	for _, row := range rows {
		u := strings.TrimSpace(asString(row["url"]))
		if u == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(asString(row["role"]))) {
		case "first", "first_frame":
			if first == "" {
				first = u
			}
		case "last", "last_frame":
			if last == "" {
				last = u
			}
		case "reference", "reference_image":
			refs = append(refs, u)
		}
	}
	delete(body, "image_with_roles")

	switch operation {
	case opFirstFrame:
		if first != "" {
			body["image_urls"] = []string{first}
		}
	case opFirstLastFrame:
		var frames []string
		if first != "" {
			frames = append(frames, first)
		}
		if last != "" {
			frames = append(frames, last)
		}
		if len(frames) > 0 {
			body["image_urls"] = frames
		}
	case opVideoMultiRef, opVideoEdit, opVideoExtend:
		if len(refs) == 0 {
			return
		}
		existing := stringSliceValue(body["image_urls"])
		body["image_urls"] = append(existing, refs...)
	}
}

func stringSliceValue(value any) []string {
	switch typed := value.(type) {
	case []string:
		out := make([]string, len(typed))
		copy(out, typed)
		return out
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out
	default:
		return nil
	}
}

func inferEvoLinkOperationFromBody(body map[string]any) string {
	switch strings.ToLower(strings.TrimSpace(asString(body["omni_reference_task_type"]))) {
	case "edit":
		return opVideoEdit
	case "extend":
		return opVideoExtend
	}
	if raw, ok := body["image_with_roles"]; ok && raw != nil {
		hasFirst, hasLast, hasRef := false, false, false
		var rows []map[string]any
		if typed, ok := raw.([]any); ok {
			for _, item := range typed {
				if m, ok := item.(map[string]any); ok {
					rows = append(rows, m)
				}
			}
		} else if typed, ok := raw.([]map[string]any); ok {
			rows = typed
		}
		for _, row := range rows {
			switch strings.ToLower(strings.TrimSpace(asString(row["role"]))) {
			case "first", "first_frame":
				hasFirst = true
			case "last", "last_frame":
				hasLast = true
			case "reference", "reference_image":
				hasRef = true
			}
		}
		if hasFirst && hasLast {
			return opFirstLastFrame
		}
		if hasFirst {
			return opFirstFrame
		}
		if hasLast {
			return opEndFrame
		}
		if hasRef {
			return opVideoMultiRef
		}
	}
	if len(stringSliceValue(body["image_urls"])) > 0 ||
		len(stringSliceValue(body["video_urls"])) > 0 ||
		len(stringSliceValue(body["audio_urls"])) > 0 {
		return opVideoMultiRef
	}
	return opTextToVideo
}

func normalizeEvoLinkCommonVideoFields(body map[string]any) {
	if value, ok := body["resolution"]; ok {
		if value != nil {
			if q := strings.ToLower(strings.TrimSpace(fmt.Sprint(value))); q != "" {
				body["quality"] = q
			}
		}
		delete(body, "resolution")
	} else if value, ok := body["quality"]; ok && value != nil {
		body["quality"] = strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
	}
	if _, ok := body["duration"]; !ok {
		if value, ok := body["seconds"]; ok && value != nil {
			body["duration"] = value
		}
	}
	delete(body, "seconds")
	if value, ok := body["size"]; ok {
		if _, exists := body["aspect_ratio"]; !exists && value != nil {
			if size := strings.TrimSpace(fmt.Sprint(value)); size != "" {
				body["aspect_ratio"] = size
			}
		}
		delete(body, "size")
	}
	if value, ok := body["audio"]; ok {
		if _, exists := body["generate_audio"]; !exists && value != nil {
			body["generate_audio"] = value
		}
		delete(body, "audio")
	}
}

func normalizeEvoLinkMagiRequestBody(body map[string]any, operation, prefix string) {
	if operation == "" {
		operation = inferEvoLinkOperationFromBody(body)
	}
	switch operation {
	case opFirstFrame, opFirstLastFrame:
		body["model"] = prefix + "-image-to-video"
	case opVideoMultiRef:
		body["model"] = prefix + "-reference-to-video"
	default:
		body["model"] = prefix + "-text-to-video"
	}
	flattenEvoLinkRoleImages(body, operation)
	normalizeEvoLinkCommonVideoFields(body)
}

func normalizeEvoLinkSeedance25FlashRequestBody(body map[string]any, operation string) {
	normalizeEvoLinkSeedance26RequestBody(body, operation, "seedance-2.5-flash")
}

func normalizeEvoLinkSeedance26RequestBody(body map[string]any, operation, modelPrefix string) {
	if operation == "" {
		operation = inferEvoLinkOperationFromBody(body)
	}
	switch operation {
	case opFirstFrame, opFirstLastFrame:
		body["model"] = modelPrefix + "-image-to-video"
	case opVideoMultiRef:
		body["model"] = modelPrefix + "-reference-to-video"
	case opVideoEdit:
		body["model"] = modelPrefix + "-video-edit"
	case opVideoExtend:
		body["model"] = modelPrefix + "-video-extend"
	default:
		body["model"] = modelPrefix + "-text-to-video"
	}
	flattenEvoLinkRoleImages(body, operation)
	normalizeEvoLinkCommonVideoFields(body)
	for _, field := range []string{"omni_reference_task_type", "watermark", "return_last_frame", "nsfw_check"} {
		delete(body, field)
	}
}

func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	return channel.DoTaskApiRequest(a, c, info, requestBody)
}

func (a *TaskAdaptor) ParseResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*channel.TaskSubmitResponse, *taskdto.TaskError) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusInternalServerError)
	}
	_ = resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, service.TaskErrorWrapper(
			fmt.Errorf("upstream status %d: %s", resp.StatusCode, string(responseBody)),
			"upstream_error",
			resp.StatusCode,
		)
	}

	upstreamID, err := parseSubmitTaskID(responseBody)
	if err != nil {
		return nil, service.TaskErrorWrapper(errors.Wrap(err, string(responseBody)), "invalid_upstream_response", http.StatusBadGateway)
	}

	return &channel.TaskSubmitResponse{
		UpstreamTaskID: upstreamID,
		TaskData:       responseBody,
	}, nil
}

func clientObject(kind string) string {
	switch kind {
	case kindMidjourney:
		return "image.generation.task"
	case kindMusic, kindSoundEffect:
		return "audio.generation.task"
	default:
		return "video"
	}
}

func parseSubmitTaskID(body []byte) (string, error) {
	var envelope struct {
		Code int `json:"code"`
		Data any `json:"data"`
		// Some gateways may return flat id
		TaskID string `json:"task_id"`
		ID     string `json:"id"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := common.Unmarshal(body, &envelope); err != nil {
		return "", err
	}
	if envelope.Error != nil && strings.TrimSpace(envelope.Error.Message) != "" {
		return "", fmt.Errorf("%s", envelope.Error.Message)
	}
	if id := strings.TrimSpace(envelope.TaskID); id != "" {
		return id, nil
	}
	if id := strings.TrimSpace(envelope.ID); id != "" {
		return id, nil
	}
	switch data := envelope.Data.(type) {
	case []any:
		if len(data) == 0 {
			return "", fmt.Errorf("empty data array")
		}
		if m, ok := data[0].(map[string]any); ok {
			if id, _ := m["task_id"].(string); strings.TrimSpace(id) != "" {
				return strings.TrimSpace(id), nil
			}
			if id, _ := m["id"].(string); strings.TrimSpace(id) != "" {
				return strings.TrimSpace(id), nil
			}
		}
	case map[string]any:
		if id, _ := data["task_id"].(string); strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id), nil
		}
		if id, _ := data["id"].(string); strings.TrimSpace(id) != "" {
			return strings.TrimSpace(id), nil
		}
	}
	return "", fmt.Errorf("task_id missing in upstream response")
}

func (a *TaskAdaptor) FetchTask(baseUrl, key string, task *model.Task, proxy string) (*http.Response, error) {
	if task == nil {
		return nil, fmt.Errorf("task is required")
	}
	taskID := task.GetUpstreamTaskID()
	if strings.TrimSpace(taskID) == "" {
		return nil, fmt.Errorf("invalid task_id")
	}
	baseUrl = strings.TrimRight(baseUrl, "/")
	if baseUrl == "" {
		baseUrl = defaultBaseURL
	}
	uri := fmt.Sprintf("%s/v1/tasks/%s", baseUrl, taskID)
	req, err := http.NewRequest(http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("new proxy http client failed: %w", err)
	}
	return client.Do(req)
}

func (a *TaskAdaptor) ParseTaskResult(task *model.Task, resp *http.Response, respBody []byte) (*relaycommon.TaskInfo, error) {
	var envelope struct {
		Code int `json:"code"`
		Data *struct {
			ID                  string         `json:"id"`
			Status              string         `json:"status"`
			Progress            int            `json:"progress"`
			Result              map[string]any `json:"result"`
			Usage               map[string]any `json:"usage"`
			Cost                any            `json:"cost"`
			ActualDuration      any            `json:"actual_duration"`
			VideoDuration       any            `json:"video_duration"`
			BilledDuration      any            `json:"billed_duration"`
			BillableDuration    any            `json:"billable_duration"`
			TotalDuration       any            `json:"total_duration"`
			InputVideoDuration  any            `json:"input_video_duration"`
			OutputVideoDuration any            `json:"output_video_duration"`
			Error               *struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"data"`
		// Flat fallbacks (EvoLink and other flat task status payloads)
		Status              string         `json:"status"`
		ID                  string         `json:"id"`
		Progress            any            `json:"progress"`
		Error               any            `json:"error"`
		Result              map[string]any `json:"result"`
		Results             []any          `json:"results"`
		ResultData          any            `json:"result_data"`
		Usage               map[string]any `json:"usage"`
		Cost                any            `json:"cost"`
		ActualDuration      any            `json:"actual_duration"`
		VideoDuration       any            `json:"video_duration"`
		BilledDuration      any            `json:"billed_duration"`
		BillableDuration    any            `json:"billable_duration"`
		TotalDuration       any            `json:"total_duration"`
		InputVideoDuration  any            `json:"input_video_duration"`
		OutputVideoDuration any            `json:"output_video_duration"`
	}
	if err := common.Unmarshal(respBody, &envelope); err != nil {
		return nil, errors.Wrap(err, "unmarshal apimart task")
	}

	info := &relaycommon.TaskInfo{Code: 0}
	status := strings.ToLower(strings.TrimSpace(envelope.Status))
	resultMap := envelope.Result
	var dataUsage map[string]any
	var dataDirect map[string]any
	if envelope.Data != nil {
		info.TaskID = strings.TrimSpace(envelope.Data.ID)
		status = strings.ToLower(strings.TrimSpace(envelope.Data.Status))
		if envelope.Data.Progress > 0 && envelope.Data.Progress < 100 {
			info.Progress = fmt.Sprintf("%d%%", envelope.Data.Progress)
		}
		if envelope.Data.Error != nil && strings.TrimSpace(envelope.Data.Error.Message) != "" {
			info.Reason = strings.TrimSpace(envelope.Data.Error.Message)
		}
		if envelope.Data.Result != nil {
			resultMap = envelope.Data.Result
		}
		dataUsage = envelope.Data.Usage
		dataDirect = map[string]any{
			"actual_duration":       envelope.Data.ActualDuration,
			"video_duration":        envelope.Data.VideoDuration,
			"billed_duration":       envelope.Data.BilledDuration,
			"billable_duration":     envelope.Data.BillableDuration,
			"total_duration":        envelope.Data.TotalDuration,
			"input_video_duration":  envelope.Data.InputVideoDuration,
			"output_video_duration": envelope.Data.OutputVideoDuration,
		}
	} else {
		switch p := envelope.Progress.(type) {
		case float64:
			if p > 0 && p < 100 {
				info.Progress = fmt.Sprintf("%d%%", int(p))
			}
		case int:
			if p > 0 && p < 100 {
				info.Progress = fmt.Sprintf("%d%%", p)
			}
		case string:
			if ps := strings.TrimSpace(p); ps != "" {
				if n, err := anyToInt(strings.TrimSuffix(ps, "%")); err == nil {
					if n > 0 && n < 100 {
						info.Progress = fmt.Sprintf("%d%%", n)
					}
				} else {
					info.Progress = ps
				}
			}
		}
		switch errVal := envelope.Error.(type) {
		case string:
			if msg := strings.TrimSpace(errVal); msg != "" {
				info.Reason = msg
			}
		case map[string]any:
			if msg := strings.TrimSpace(asString(errVal["message"])); msg != "" {
				info.Reason = msg
			}
		}
	}
	var resultDataMap map[string]any
	var resultDataList []any
	switch rd := envelope.ResultData.(type) {
	case map[string]any:
		resultDataMap = rd
	case []any:
		resultDataList = rd
	}
	var mediaSource map[string]any
	usedResultDataForMedia := false
	if u := extractMediaURL(resultMap); u != "" {
		info.Url = u
		info.RemoteUrl = u
		mediaSource = resultMap
	}
	if info.Url == "" && len(envelope.Results) > 0 {
		if u := firstURLFromList(envelope.Results, []string{"url", "video_url", "audio_url", "image_url"}); u != "" {
			info.Url = u
			info.RemoteUrl = u
		}
	}
	if info.Url == "" && len(resultDataList) > 0 {
		if u := firstURLFromList(resultDataList, []string{"url", "video_url", "audio_url", "image_url"}); u != "" {
			info.Url = u
			info.RemoteUrl = u
		}
	}
	if info.Url == "" && len(resultDataMap) > 0 {
		if u := extractMediaURL(resultDataMap); u != "" {
			info.Url = u
			info.RemoteUrl = u
			mediaSource = resultDataMap
			usedResultDataForMedia = true
		}
	}
	if info.TaskID == "" {
		info.TaskID = strings.TrimSpace(envelope.ID)
	}

	switch status {
	case "completed", "success", "succeeded", "done":
		info.Status = string(model.TaskStatusSuccess)
		info.Progress = taskcommon.ProgressComplete
		resultHasVideo := false
		if resultMap != nil {
			resultVideoURL := false
			if vo, ok := resultMap["video"].(map[string]any); ok {
				resultVideoURL = asURLString(vo["url"]) != "" || asURLString(vo["video_url"]) != ""
			} else {
				resultVideoURL = asURLString(resultMap["video"]) != ""
			}
			resultHasVideo = firstURLFromList(resultMap["videos"], []string{"url", "video_url"}) != "" ||
				resultVideoURL ||
				asURLString(resultMap["video_url"]) != ""
		}
		useResultData := false
		if len(resultDataMap) > 0 {
			if len(resultMap) == 0 || usedResultDataForMedia {
				useResultData = true
			} else {
				hasResultMeta := resultHasVideo
				if !hasResultMeta {
					if u, ok := resultMap["usage"].(map[string]any); ok {
						for _, uv := range u {
							if uv == nil {
								continue
							}
							if s, isStr := uv.(string); isStr && strings.TrimSpace(s) == "" {
								continue
							}
							hasResultMeta = true
							break
						}
					}
				}
				if !hasResultMeta {
					for _, k := range []string{"actual_duration", "video_duration", "duration", "seconds", "billed_duration", "billable_duration", "total_duration", "input_video_duration", "output_video_duration"} {
						v, ok := resultMap[k]
						if !ok || v == nil {
							continue
						}
						if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" {
							continue
						}
						hasResultMeta = true
						break
					}
				}
				useResultData = !hasResultMeta
			}
		}
		nonVideo := isNonVideoResult(task, mediaSource)
		if !nonVideo && (mediaSource == nil || useResultData || !resultHasVideo) {
			nonVideo = isNonVideoResult(task, resultMap) || isNonVideoResult(task, resultDataMap)
		}
		if !nonVideo {
			durationResultMap := resultMap
			if useResultData {
				// result_data is an outer task envelope, so strip bare duration/seconds
				// before passing to mediaDurationKeys; unambiguous keys and nested usage remain.
				durationResultMap = make(map[string]any, len(resultDataMap))
				for k, v := range resultDataMap {
					if k == "duration" || k == "seconds" {
						continue
					}
					durationResultMap[k] = v
				}
			}
			flatDirect := map[string]any{
				"actual_duration":       envelope.ActualDuration,
				"video_duration":        envelope.VideoDuration,
				"billed_duration":       envelope.BilledDuration,
				"billable_duration":     envelope.BillableDuration,
				"total_duration":        envelope.TotalDuration,
				"input_video_duration":  envelope.InputVideoDuration,
				"output_video_duration": envelope.OutputVideoDuration,
			}
			if isOmniHuman20Task(task) {
				if sec, ok := extractOmniHumanActualSeconds(resultMap, dataUsage, dataDirect, envelope.Usage, flatDirect); ok {
					info.UsageFacts = map[string]any{"seconds": sec}
				}
			} else if isMagi25Task(task) {
				if isMagi25VideoInputTask(task) {
					var resultUsage, resultDataUsage map[string]any
					if resultMap != nil {
						resultUsage, _ = resultMap["usage"].(map[string]any)
					}
					if useResultData && resultDataMap != nil {
						resultDataUsage, _ = resultDataMap["usage"].(map[string]any)
					}
					if costUSD, ok := extractUpstreamUsageCostUSD(dataUsage, resultUsage, resultDataUsage, envelope.Usage); ok {
						info.UsageFacts = map[string]any{
							"stage":   "settled",
							"credits": costUSD,
						}
					}
				}
			} else if isSeedance26FlashTask(task) {
				var dataCost any = envelope.Cost
				if envelope.Data != nil && envelope.Data.Cost != nil {
					dataCost = envelope.Data.Cost
				}
				if isSeedance26FlashVideoInputTask(task) {
					var resultUsage, resultDataUsage map[string]any
					if resultMap != nil {
						resultUsage, _ = resultMap["usage"].(map[string]any)
					}
					if useResultData && resultDataMap != nil {
						resultDataUsage, _ = resultDataMap["usage"].(map[string]any)
					}
					if costUSD, ok := extractUpstreamTaskCostUSD(dataCost, dataUsage, resultUsage, resultDataUsage, envelope.Usage); ok {
						info.UsageFacts = map[string]any{
							"stage":   "settled",
							"credits": costUSD,
						}
					}
				} else if sec, ok := extractActualVideoDuration(durationResultMap, dataUsage, dataDirect, envelope.Usage, flatDirect); ok {
					info.UsageFacts = map[string]any{"seconds": sec}
				} else if bc := task.PrivateData.BillingContext; bc != nil && bc.AutoDurationBilling && envelope.Data != nil {
					if costUSD, ok := parsePositiveBoundedCostUSD(dataCost); ok {
						res := "720p"
						if bc.TieredSnapshot != nil {
							if r, _ := bc.TieredSnapshot.UsageFacts["resolution"].(string); strings.TrimSpace(r) != "" {
								res = strings.ToLower(strings.TrimSpace(r))
							}
						}
						if rate := seedance26FlashRates[res]; rate > 0 {
							sec := math.Round((costUSD/rate)*10) / 10
							if sec >= 0.5 && sec <= 30 {
								info.UsageFacts = map[string]any{"seconds": sec}
							}
						}
					}
				}
			} else {
				var sec float64
				var ok bool
				if isHappyWanTask(task) {
					sec, ok = extractHappyWanActualDuration(task, durationResultMap, dataUsage, dataDirect, envelope.Usage, flatDirect)
				} else {
					sec, ok = extractActualVideoDuration(durationResultMap, dataUsage, dataDirect, envelope.Usage, flatDirect)
				}
				if ok {
					info.UsageFacts = map[string]any{"seconds": sec}
				}
			}
		}
	case "failed", "error", "failure", "cancelled", "canceled":
		info.Status = string(model.TaskStatusFailure)
		if info.Reason == "" {
			info.Reason = status
		}
	case "pending", "submitted", "queued":
		info.Status = string(model.TaskStatusQueued)
		if info.Progress == "" {
			info.Progress = taskcommon.ProgressQueued
		}
	case "processing", "in_progress", "running":
		info.Status = string(model.TaskStatusInProgress)
		if info.Progress == "" {
			info.Progress = taskcommon.ProgressInProgress
		}
	default:
		info.Status = string(model.TaskStatusInProgress)
		if info.Progress == "" {
			info.Progress = taskcommon.ProgressInProgress
		}
	}
	return info, nil
}

// AdjustBillingOnComplete reconciles auto-duration (duration=-1) video tasks
// against the actual output duration reported by upstream. It never exceeds the
// pre-authorized task quota and returns 0 on failure, free groups, or missing/
// invalid/oversized duration so pre-charge or full refund handling applies.
func (a *TaskAdaptor) AdjustBillingOnComplete(task *model.Task, taskResult *relaycommon.TaskInfo) int {
	if task == nil || taskResult == nil {
		return 0
	}
	if task.Status != "" && task.Status != model.TaskStatusSuccess {
		return 0
	}
	if taskResult.Status != "" && taskResult.Status != string(model.TaskStatusSuccess) {
		return 0
	}
	if task.Status != model.TaskStatusSuccess && taskResult.Status != string(model.TaskStatusSuccess) {
		return 0
	}
	bc := task.PrivateData.BillingContext
	if bc == nil || !bc.AutoDurationBilling {
		return 0
	}
	if task.Quota <= 0 || bc.GroupRatio <= 0 || math.IsNaN(bc.GroupRatio) || math.IsInf(bc.GroupRatio, 0) {
		return 0
	}
	if math.IsNaN(bc.ModelPrice) || math.IsInf(bc.ModelPrice, 0) || math.IsNaN(bc.ModelRatio) || math.IsInf(bc.ModelRatio, 0) {
		return 0
	}
	actualSeconds, ok := parseBoundedPositiveSeconds(taskResult.UsageFacts["seconds"])
	if !ok {
		return 0
	}
	reservedSeconds := bc.OtherRatios["seconds"]
	if math.IsNaN(reservedSeconds) || math.IsInf(reservedSeconds, 0) || reservedSeconds <= 0 || actualSeconds >= reservedSeconds {
		return 0
	}

	var baseQuota int
	var clamp *common.QuotaClamp
	if bc.ModelPrice > 0 {
		baseQuota, clamp = common.QuotaFromFloatChecked(bc.ModelPrice * common.QuotaPerUnit * bc.GroupRatio)
	} else if bc.ModelRatio > 0 {
		baseQuota, clamp = common.QuotaFromFloatChecked(bc.ModelRatio / 2 * common.QuotaPerUnit * bc.GroupRatio)
	} else {
		return 0
	}
	if clamp != nil {
		common.SysError(fmt.Sprintf("apimart settle base clamp task=%s: %v", task.TaskID, clamp))
		return 0
	}
	if baseQuota <= 0 {
		return 0
	}

	priceData := &hosttypes.PriceData{}
	for k, v := range bc.OtherRatios {
		if k == "seconds" {
			continue
		}
		priceData.AddOtherRatio(k, v)
	}
	priceData.AddOtherRatio("seconds", actualSeconds)

	actualQuota, clamp := common.QuotaFromFloatChecked(priceData.ApplyOtherRatiosToFloat(float64(baseQuota)))
	if clamp != nil {
		common.SysError(fmt.Sprintf("apimart settle quota clamp task=%s: %v", task.TaskID, clamp))
		return 0
	}
	if actualQuota <= 0 || actualQuota >= task.Quota {
		return 0
	}
	return actualQuota
}

// mediaDurationKeys applies to media artifacts and billing usage sub-objects
// where bare duration/seconds represent output media length.
var mediaDurationKeys = []string{"actual_duration", "video_duration", "duration", "seconds"}

// envelopeDurationKeys applies to outer task envelopes (data.* and flat root),
// where bare duration/seconds frequently carry wall-clock task execution time
// rather than output video length. Only unambiguous media duration keys are
// accepted on outer envelopes; unrecognized layouts fail closed to reserved quota.
var envelopeDurationKeys = []string{"actual_duration", "video_duration"}

func isNonVideoResult(task *model.Task, result map[string]any) bool {
	if task != nil && task.IsImageTask() {
		return true
	}
	if result == nil {
		return false
	}
	candidates := []map[string]any{result}
	if output, ok := result["output"].(map[string]any); ok && len(output) > 0 {
		candidates = append(candidates, output)
	}
	for _, m := range candidates {
		hasVideoObj := false
		if vo, ok := m["video"].(map[string]any); ok {
			hasVideoObj = asURLString(vo["url"]) != "" || asURLString(vo["video_url"]) != ""
		} else {
			hasVideoObj = asURLString(m["video"]) != ""
		}
		if firstURLFromList(m["videos"], []string{"url", "video_url"}) != "" ||
			hasVideoObj ||
			asURLString(m["video_url"]) != "" {
			return false
		}
		if firstURLFromList(m["music"], []string{"audio_url", "url", "video_url"}) != "" ||
			firstURLFromList(m["images"], []string{"url", "image_url"}) != "" ||
			firstURLFromList(m["image_urls"], []string{"url", "image_url"}) != "" {
			return true
		}
	}
	return false
}

func extractDurationFromMap(m map[string]any, keys []string) (seconds float64, found bool, valid bool) {
	if m == nil {
		return 0, false, false
	}
	for _, key := range keys {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		if s, isStr := v.(string); isStr && strings.TrimSpace(s) == "" {
			continue
		}
		sec, ok := parseBoundedPositiveSeconds(v)
		return sec, true, ok
	}
	return 0, false, false
}

func extractActualVideoDuration(result, dataUsage, dataDirect, flatUsage, flatDirect map[string]any) (float64, bool) {
	if result != nil {
		if arr, ok := result["videos"].([]any); ok && len(arr) > 0 {
			if item, ok := arr[0].(map[string]any); ok {
				if sec, found, valid := extractDurationFromMap(item, mediaDurationKeys); found {
					return sec, valid
				}
			}
		}
		if videoObj, ok := result["video"].(map[string]any); ok {
			if sec, found, valid := extractDurationFromMap(videoObj, mediaDurationKeys); found {
				return sec, valid
			}
		}
		if sec, found, valid := extractDurationFromMap(result, mediaDurationKeys); found {
			return sec, valid
		}
		if usageObj, ok := result["usage"].(map[string]any); ok {
			if sec, found, valid := extractDurationFromMap(usageObj, mediaDurationKeys); found {
				return sec, valid
			}
		}
	}
	for _, candidate := range []struct {
		fields map[string]any
		keys   []string
	}{
		{dataUsage, mediaDurationKeys},
		{dataDirect, envelopeDurationKeys},
		{flatUsage, mediaDurationKeys},
		{flatDirect, envelopeDurationKeys},
	} {
		if sec, found, valid := extractDurationFromMap(candidate.fields, candidate.keys); found {
			return sec, valid
		}
	}
	return 0, false
}

var totalBilledDurationKeys = []string{"billed_duration", "billable_duration", "total_duration"}

func isMagi25Task(task *model.Task) bool {
	if task == nil {
		return false
	}
	for _, name := range []string{task.Properties.OriginModelName, task.Properties.UpstreamModelName} {
		if canonical, ok := canonicalPhaseOneVideoModel(name); ok && canonical == "magi-2-5" {
			return true
		}
		if lower := strings.ToLower(strings.TrimSpace(name)); strings.HasPrefix(lower, "magi-2.5-") || strings.HasPrefix(lower, "magi-2-5-") {
			return true
		}
	}
	if bc := task.PrivateData.BillingContext; bc != nil {
		if canonical, ok := canonicalPhaseOneVideoModel(bc.OriginModelName); ok && canonical == "magi-2-5" {
			return true
		}
	}
	return false
}

func isMagi25VideoInputTask(task *model.Task) bool {
	if !isMagi25Task(task) || task == nil || task.PrivateData.BillingContext == nil || task.PrivateData.BillingContext.TieredSnapshot == nil {
		return false
	}
	return task.PrivateData.BillingContext.TieredSnapshot.UsageFacts["input_media"] == "with_input"
}

func isSeedance26FlashTask(task *model.Task) bool {
	if task == nil {
		return false
	}
	for _, name := range []string{task.Properties.OriginModelName, task.Properties.UpstreamModelName} {
		if canonical, ok := canonicalPhaseOneVideoModel(name); ok && canonical == "seedance-2-6-flash" {
			return true
		}
		if lower := strings.ToLower(strings.TrimSpace(name)); strings.HasPrefix(lower, "seedance-2.6-flash") || strings.HasPrefix(lower, "seedance-2-6-flash") {
			return true
		}
	}
	if bc := task.PrivateData.BillingContext; bc != nil {
		if canonical, ok := canonicalPhaseOneVideoModel(bc.OriginModelName); ok && canonical == "seedance-2-6-flash" {
			return true
		}
	}
	return false
}

func isSeedance26FlashVideoInputTask(task *model.Task) bool {
	if !isSeedance26FlashTask(task) || task == nil || task.PrivateData.BillingContext == nil || task.PrivateData.BillingContext.TieredSnapshot == nil {
		return false
	}
	return task.PrivateData.BillingContext.TieredSnapshot.UsageFacts["input_media"] == "with_input"
}

func parsePositiveBoundedCostUSD(raw any) (float64, bool) {
	if raw == nil {
		return 0, false
	}
	var val float64
	switch t := raw.(type) {
	case float64:
		val = t
	case float32:
		val = float64(t)
	case int:
		val = float64(t)
	case int64:
		val = float64(t)
	case json.Number:
		parsed, err := t.Float64()
		if err != nil {
			return 0, false
		}
		val = parsed
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
		if err != nil {
			return 0, false
		}
		val = parsed
	default:
		return 0, false
	}
	if math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 || val > float64(common.MaxQuota) {
		return 0, false
	}
	return val, true
}

func extractUpstreamTaskCostUSD(dataCost any, candidates ...map[string]any) (float64, bool) {
	if costUSD, ok := extractUpstreamUsageCostUSD(candidates...); ok {
		return costUSD, true
	}
	return parsePositiveBoundedCostUSD(dataCost)
}

func extractUpstreamUsageCostUSD(candidates ...map[string]any) (float64, bool) {
	for _, m := range candidates {
		if m == nil {
			continue
		}
		costObj, ok := m["cost"].(map[string]any)
		if !ok || costObj == nil {
			continue
		}
		raw, ok := costObj["usd"]
		if !ok || raw == nil {
			continue
		}
		var val float64
		switch t := raw.(type) {
		case float64:
			val = t
		case float32:
			val = float64(t)
		case int:
			val = float64(t)
		case int64:
			val = float64(t)
		case json.Number:
			parsed, err := t.Float64()
			if err != nil {
				return 0, false
			}
			val = parsed
		case string:
			parsed, err := strconv.ParseFloat(strings.TrimSpace(t), 64)
			if err != nil {
				return 0, false
			}
			val = parsed
		default:
			continue
		}
		if math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 || val > float64(common.MaxQuota) {
			return 0, false
		}
		return val, true
	}
	return 0, false
}

func isHappyWanTask(task *model.Task) bool {
	if task == nil {
		return false
	}
	for _, name := range []string{task.Properties.OriginModelName, task.Properties.UpstreamModelName} {
		if canonical, ok := canonicalPhaseOneVideoModel(name); ok && canonical == "happywan" {
			return true
		}
	}
	if bc := task.PrivateData.BillingContext; bc != nil {
		if canonical, ok := canonicalPhaseOneVideoModel(bc.OriginModelName); ok && canonical == "happywan" {
			return true
		}
	}
	return false
}

func isHappyWanVideoInputTask(task *model.Task) bool {
	if !isHappyWanTask(task) || task == nil || task.PrivateData.BillingContext == nil {
		return false
	}
	bc := task.PrivateData.BillingContext
	if sec, ok := bc.OtherRatios["seconds"]; ok && sec > happywanMaxDurationSeconds {
		return true
	}
	if bc.TieredSnapshot != nil {
		if sec, ok := parseBoundedPositiveSeconds(bc.TieredSnapshot.UsageFacts["seconds"]); ok && sec > happywanMaxDurationSeconds {
			return true
		}
	}
	return false
}

func extractHappyWanActualDuration(task *model.Task, result, dataUsage, dataDirect, flatUsage, flatDirect map[string]any) (float64, bool) {
	var resultUsage map[string]any
	if result != nil {
		resultUsage, _ = result["usage"].(map[string]any)
	}
	isVideoInput := isHappyWanVideoInputTask(task)
	if sec, found, valid := extractTotalBilledVideoDuration(isVideoInput, dataUsage, resultUsage, flatUsage, dataDirect, flatDirect, result); found {
		return sec, valid
	}
	if isVideoInput {
		// Fail closed to the conservative pre-charge rather than refunding from
		// an output-only video duration when total billed seconds are absent.
		return 0, false
	}
	for _, usageMap := range []map[string]any{dataUsage, resultUsage, flatUsage} {
		if sec, found, valid := extractDurationFromMap(usageMap, mediaDurationKeys); found {
			return sec, valid
		}
	}
	return extractActualVideoDuration(result, dataUsage, dataDirect, flatUsage, flatDirect)
}

func extractTotalBilledVideoDuration(requirePositiveInput bool, candidates ...map[string]any) (seconds float64, found bool, valid bool) {
	for _, m := range candidates {
		if m == nil {
			continue
		}
		inRaw, hasIn := m["input_video_duration"]
		outRaw, hasOut := m["output_video_duration"]
		if hasIn && hasOut && inRaw != nil && outRaw != nil {
			var inSec float64
			var inOK bool
			if requirePositiveInput {
				inSec, inOK = parseBoundedPositiveSeconds(inRaw)
				if inSec > happywanMaxDurationSeconds {
					inOK = false
				}
			} else {
				inSec, inOK = parseNonNegativeBoundedSeconds(inRaw, happywanMaxDurationSeconds)
			}
			outSec, outOK := parseBoundedPositiveSeconds(outRaw)
			if !inOK || !outOK || outSec > happywanMaxDurationSeconds {
				return 0, true, false
			}
			total, totalOK := parseBoundedPositiveSeconds(inSec + outSec)
			return total, true, totalOK
		}
		if sec, keyFound, keyValid := extractDurationFromMap(m, totalBilledDurationKeys); keyFound {
			return sec, true, keyValid
		}
	}
	return 0, false, false
}

func extractMediaURL(result map[string]any) string {
	if result == nil {
		return ""
	}
	candidates := []map[string]any{result}
	if output, ok := result["output"].(map[string]any); ok && len(output) > 0 {
		candidates = append(candidates, output)
	}
	// Prefer explicit media keys across result and output before falling back
	// to generic url fields so an outer status link cannot preempt output.video_url.
	for _, m := range candidates {
		if u := firstURLFromList(m["videos"], []string{"url", "video_url"}); u != "" {
			return u
		}
		if u := firstURLFromList(m["images"], []string{"url", "image_url"}); u != "" {
			return u
		}
		if u := firstURLFromList(m["music"], []string{"audio_url", "url", "video_url"}); u != "" {
			return u
		}
		for _, k := range []string{"video_url", "audio_url"} {
			if u := asURLString(m[k]); u != "" {
				return u
			}
		}
		if arr, ok := m["image_urls"].([]any); ok && len(arr) > 0 {
			if u := asURLString(arr[0]); u != "" {
				return u
			}
		}
	}
	for _, m := range candidates {
		for _, k := range []string{"url", "grid_image_url"} {
			if u := asURLString(m[k]); u != "" {
				return u
			}
		}
	}
	return ""
}

func firstURLFromList(v any, keys []string) string {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return ""
	}
	for _, entry := range arr {
		item, ok := entry.(map[string]any)
		if !ok {
			if u := asURLString(entry); u != "" {
				return u
			}
			continue
		}
		for _, k := range keys {
			if u := asURLString(item[k]); u != "" {
				return u
			}
		}
	}
	return ""
}

func asURLString(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case []any:
		if len(t) > 0 {
			if s, ok := t[0].(string); ok {
				return strings.TrimSpace(s)
			}
		}
	case []string:
		if len(t) > 0 {
			return strings.TrimSpace(t[0])
		}
	}
	return ""
}

func (a *TaskAdaptor) GetModelList() []string {
	return []string{
		"kling-v2-6",
		"kling-v3",
		"kling-4-5",
		"muse-video-2-0",
		"seedance-2-0",
		"seedance-2-0-fast",
		"seedance-2-0-mini",
		"seedance-2-5",
		"seedance-2-5-flash",
		"seedance-2-6",
		"seedance-2-6-flash",
		"magi-2",
		"magi-2-5",
		"omnihuman-2-0",
		"wan-3.0",
		"happywan",
		"minimax-h3",
		"grok-imagine-video-1-5",
		"midjourney",
		"suno",
		"suno-sounds",
	}
}

func (a *TaskAdaptor) GetChannelName() string {
	return "apimart"
}

var (
	_ channel.TaskAdaptor                     = (*TaskAdaptor)(nil)
	_ channel.TaskValidatedBillingProvider    = (*TaskAdaptor)(nil)
	_ channel.TaskUsageFactsProvider          = (*TaskAdaptor)(nil)
	_ channel.TaskValidatedUsageFactsProvider = (*TaskAdaptor)(nil)
)
