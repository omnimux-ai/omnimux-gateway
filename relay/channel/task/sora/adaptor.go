package sora

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/relay/channel"
	taskcommon "github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/pkg/errors"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ============================
// Request / Response structures
// ============================

type ContentItem struct {
	Type     string    `json:"type"`                // "text" or "image_url"
	Text     string    `json:"text,omitempty"`      // for text type
	ImageURL *ImageURL `json:"image_url,omitempty"` // for image_url type
}

type ImageURL struct {
	URL string `json:"url"`
}

type responseTask struct {
	ID                 string `json:"id"`
	TaskID             string `json:"task_id,omitempty"` //兼容旧接口
	Object             string `json:"object"`
	Model              string `json:"model"`
	Status             string `json:"status"`
	Progress           int    `json:"progress"`
	CreatedAt          int64  `json:"created_at"`
	CompletedAt        int64  `json:"completed_at,omitempty"`
	ExpiresAt          int64  `json:"expires_at,omitempty"`
	Seconds            string `json:"seconds,omitempty"`
	Size               string `json:"size,omitempty"`
	RemixedFromVideoID string `json:"remixed_from_video_id,omitempty"`
	Error              *struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	} `json:"error,omitempty"`
}

// ============================
// Adaptor implementation
// ============================

type TaskAdaptor struct {
	taskcommon.BaseBilling
	ChannelType int
	apiKey      string
	baseURL     string
}

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	if info != nil {
		a.ChannelType = info.ChannelType
		a.baseURL = info.ChannelBaseUrl
		a.apiKey = info.ApiKey
	}
}

func validateRemixRequest(c *gin.Context) *dto.TaskError {
	var req relaycommon.TaskSubmitReq
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return service.TaskErrorWrapperLocal(fmt.Errorf("field prompt is required"), "invalid_request", http.StatusBadRequest)
	}
	// 存储原始请求到 context，与 ValidateMultipartDirect 路径保持一致
	c.Set("task_request", req)
	return nil
}

func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) (taskErr *dto.TaskError) {
	if IsGrokImagineImage(info) {
		return validateGrokImageRequest(c, info)
	}
	if info.Action == constant.TaskActionRemix {
		return validateRemixRequest(c)
	}
	return relaycommon.ValidateMultipartDirect(c, info)
}

// EstimateBilling 根据用户请求的 seconds 和 size 计算 OtherRatios。
func (a *TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	if IsNanoBanana21ImageModel(info) {
		// MVP: fixed price per resolution tier over the 1K base ModelPrice.
		// An omitted resolution bills the gateway's explicit 2K default.
		return map[string]float64{"size": nanoBanana21ResolutionRatio(nanoBanana21RequestedResolution(c))}
	}
	if IsSeedreamImageModel(info) {
		// MVP: fixed price per size tier over the low-tier base ModelPrice.
		return map[string]float64{"size": seedreamSizeRatio(seedreamRequestedSize(c))}
	}
	if IsGrokImagineImage(info) {
		return map[string]float64{"units": 1}
	}
	if isGrokImagineVideo(info) {
		// ModelPrice is USD per video, not per second.
		return map[string]float64{"units": 1}
	}
	// remix 路径的 OtherRatios 已在 ResolveOriginTask 中设置
	if info != nil && info.TaskRelayInfo != nil && info.Action == constant.TaskActionRemix {
		return nil
	}

	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil
	}

	seconds, _ := strconv.Atoi(req.Seconds)
	if seconds == 0 {
		seconds = req.Duration
	}
	if seconds <= 0 {
		seconds = 4
	}

	size := req.Size
	if size == "" {
		size = "720x1280"
	}

	ratios := map[string]float64{
		"seconds": float64(seconds),
		"size":    1,
	}
	if size == "1792x1024" || size == "1024x1792" {
		ratios["size"] = 1.666667
	}

	// 动态分辨率计费倍率 (OtherRatios):
	// Seedance 2.5: 480P 基准 1.0x (¥0.35/s), 720P 进阶 1.285714x (¥0.45/s, 0.45 / 0.35)
	// Seedance 2.0: 480P 基准 1.0x (¥0.45/s), 720P 进阶 1.555556x (¥0.70/s, 0.70 / 0.45)
	// Seedance 2.5 Flash, Seedance 2.6, and Seedance 2.6 Flash use dedicated per-tier groups
	// and must not inherit the legacy 2.5 multiplier.
	originModel := strings.ToLower(info.OriginModelName)
	isSeedance25Flash := strings.Contains(originModel, "seedance-2-5-flash") || strings.Contains(originModel, "seedance-2.5-flash")
	if is720pResolution(req) && !isSeedance25Flash {
		if strings.Contains(originModel, "seedance-2-5") || strings.Contains(originModel, "seedance-2.5") {
			ratios["resolution"] = 1.285714
		} else if strings.Contains(originModel, "seedance-2-0") || strings.Contains(originModel, "seedance-2.0") {
			ratios["resolution"] = 1.555556
		}
	}
	return ratios
}

func (a *TaskAdaptor) ExtractUsageFacts(c *gin.Context, info *relaycommon.RelayInfo) map[string]any {
	facts, err := a.ExtractUsageFactsValidated(c, info)
	if err != nil {
		return nil
	}
	return facts
}

func (a *TaskAdaptor) ExtractUsageFactsValidated(c *gin.Context, info *relaycommon.RelayInfo) (map[string]any, error) {
	if info == nil {
		return nil, fmt.Errorf("relay info is required")
	}
	if IsGPTImage26Model(info) {
		params, err := resolveGPTImage26Params(c, info)
		if err != nil {
			return nil, err
		}
		facts := map[string]any{
			"image_count": float64(1),
			"resolution":  strings.ToUpper(params.Resolution),
		}
		if modelcontracts.GPTImage26FixedVersion(info.OriginModelName) == "" {
			facts["version"] = params.Version
		}
		return facts, nil
	}
	if IsNanoBanana3Model(info) {
		return nanoBanana3UsageFacts(c, info)
	}
	if IsMJV82ImageModel(info) {
		return map[string]any{"image_count": float64(1)}, nil
	}
	if IsNanoBanana21ImageModel(info) {
		return map[string]any{
			"image_count": float64(1),
			"resolution":  nanoBanana21CanonicalResolution(nanoBanana21RequestedResolution(c)),
		}, nil
	}
	if IsSeedreamImageModel(info) {
		return map[string]any{
			"image_count": float64(1),
			"size":        seedreamCanonicalSize(seedreamRequestedSize(c)),
		}, nil
	}
	if IsGrokImagineImage(info) {
		count, err := resolveSoraImageCount(c)
		if err != nil {
			return nil, err
		}
		return map[string]any{"image_count": float64(count)}, nil
	}
	if isGrokImagineVideo(info) {
		return map[string]any{"units": float64(1)}, nil
	}
	if info.TaskRelayInfo != nil && info.Action == constant.TaskActionRemix {
		return extractRemixUsageFacts(c, info)
	}

	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil, err
	}
	seconds := req.Duration
	if s := strings.TrimSpace(req.Seconds); s != "" {
		parsed, convErr := strconv.Atoi(s)
		if convErr != nil {
			return nil, fmt.Errorf("seconds must be an integer")
		}
		seconds = parsed
	}
	if seconds < 0 || seconds > relaycommon.MaxTaskDurationSeconds {
		return nil, fmt.Errorf("seconds must be between 1 and %d", relaycommon.MaxTaskDurationSeconds)
	}
	if seconds == 0 {
		seconds = 4
	}
	size := strings.TrimSpace(req.Size)
	if size == "" {
		size = "720x1280"
	}
	inputMedia := "none"
	if len(referenceImageURLs(req)) > 0 {
		inputMedia = "with_input"
	}
	return map[string]any{
		"seconds":     float64(seconds),
		"size":        size,
		"resolution":  soraNormalizedResolution(req),
		"input_media": inputMedia,
	}, nil
}

func resolveSoraImageCount(c *gin.Context) (int, error) {
	if c == nil || c.Request == nil {
		return 1, nil
	}
	contentType := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type")))
	if strings.HasPrefix(contentType, "multipart/form-data") || strings.HasPrefix(contentType, "application/x-www-form-urlencoded") {
		formData, err := common.ParseMultipartFormReusable(c)
		if err != nil || formData == nil || len(formData.Value["n"]) == 0 {
			return 1, nil
		}
		rawN := strings.TrimSpace(formData.Value["n"][0])
		if rawN == "" {
			return 1, nil
		}
		n, err := strconv.Atoi(rawN)
		if err != nil {
			return 0, fmt.Errorf("n must be an integer between 1 and %d", kitdto.MaxImageN)
		}
		if n == 0 {
			return 1, nil
		}
		if n < 1 || n > kitdto.MaxImageN {
			return 0, fmt.Errorf("n must be an integer between 1 and %d", kitdto.MaxImageN)
		}
		return n, nil
	}
	if c.Request.Body == nil || c.Request.Body == http.NoBody {
		return 1, nil
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return 1, nil
	}
	bodyBytes, err := storage.Bytes()
	if err != nil {
		return 0, err
	}
	if len(bytes.TrimSpace(bodyBytes)) == 0 {
		return 1, nil
	}
	var imageReq kitdto.ImageRequest
	if err := common.Unmarshal(bodyBytes, &imageReq); err != nil {
		return 0, err
	}
	return imageReq.ImageCount(false)
}

func extractRemixUsageFacts(c *gin.Context, info *relaycommon.RelayInfo) (map[string]any, error) {
	seconds := 4.0
	size := "720x1280"
	resolution := "480p"
	inputMedia := "none"

	if c != nil {
		if raw, exists := c.Get("origin_task_usage_facts"); exists {
			if originFacts, ok := raw.(map[string]any); ok {
				if sec, ok := originFacts["seconds"].(float64); ok && sec > 0 && sec <= float64(relaycommon.MaxTaskDurationSeconds) {
					seconds = sec
				}
				if s, ok := originFacts["size"].(string); ok && strings.TrimSpace(s) != "" {
					size = strings.TrimSpace(s)
				}
				if res, ok := originFacts["resolution"].(string); ok && strings.TrimSpace(res) != "" {
					resolution = strings.TrimSpace(res)
				}
				if im, ok := originFacts["input_media"].(string); ok && strings.TrimSpace(im) != "" {
					inputMedia = strings.TrimSpace(im)
				}
				return map[string]any{
					"seconds":     seconds,
					"size":        size,
					"resolution":  resolution,
					"input_media": inputMedia,
				}, nil
			}
		}
	}

	if ratios := info.PriceData.OtherRatios(); len(ratios) > 0 {
		if sec, ok := ratios["seconds"]; ok && sec > 0 && sec <= float64(relaycommon.MaxTaskDurationSeconds) {
			seconds = sec
		}
		if sizeRatio, ok := ratios["size"]; ok && sizeRatio > 1.5 {
			size = "1792x1024"
		}
	} else if c != nil {
		if req, err := relaycommon.GetTaskRequest(c); err == nil {
			if s := strings.TrimSpace(req.Seconds); s != "" {
				if parsed, convErr := strconv.Atoi(s); convErr == nil && parsed > 0 && parsed <= relaycommon.MaxTaskDurationSeconds {
					seconds = float64(parsed)
				}
			} else if req.Duration > 0 && req.Duration <= relaycommon.MaxTaskDurationSeconds {
				seconds = float64(req.Duration)
			}
			if strings.TrimSpace(req.Size) != "" {
				size = strings.TrimSpace(req.Size)
			}
		}
	}
	return map[string]any{
		"seconds":     seconds,
		"size":        size,
		"resolution":  resolution,
		"input_media": inputMedia,
	}, nil
}

func soraNormalizedResolution(req relaycommon.TaskSubmitReq) string {
	res := strings.ToLower(strings.TrimSpace(req.Resolution))
	if res == "" && req.Metadata != nil {
		if mRes, ok := req.Metadata["resolution"].(string); ok {
			res = strings.ToLower(strings.TrimSpace(mRes))
		}
	}
	switch {
	case strings.Contains(res, "4k") || strings.Contains(res, "2160"):
		return "4k"
	case strings.Contains(res, "1080"):
		return "1080p"
	case strings.Contains(res, "720"):
		return "720p"
	case strings.Contains(res, "480"):
		return "480p"
	case is720pResolution(req):
		return "720p"
	default:
		return "480p"
	}
}

var (
	_ channel.TaskUsageFactsProvider          = (*TaskAdaptor)(nil)
	_ channel.TaskValidatedUsageFactsProvider = (*TaskAdaptor)(nil)
)

// seedreamRequestedSize returns the output size tier carried by the request,
// preferring the canonical size field over the resolution alias. An empty result
// is treated as the 2K default by seedreamSizeRatio.
func seedreamRequestedSize(c *gin.Context) string {
	if c == nil {
		return ""
	}
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return ""
	}
	if size := strings.TrimSpace(req.Size); size != "" {
		return size
	}
	return taskRequestResolution(c)
}

func is720pResolution(req relaycommon.TaskSubmitReq) bool {
	res := strings.ToLower(strings.TrimSpace(req.Resolution))
	if strings.HasPrefix(res, "720") || strings.Contains(res, "720p") || strings.Contains(res, "hd") {
		return true
	}
	if strings.Contains(res, "1080") || strings.Contains(res, "2k") || strings.Contains(res, "4k") {
		return true
	}
	sz := strings.ToLower(strings.TrimSpace(req.Size))
	if strings.Contains(sz, "720") && !strings.Contains(sz, "480") {
		return true
	}
	if strings.Contains(sz, "1080") || strings.Contains(sz, "1792") || strings.Contains(sz, "1280") {
		return true
	}
	if req.Metadata != nil {
		if mRes, ok := req.Metadata["resolution"].(string); ok {
			mRes = strings.ToLower(strings.TrimSpace(mRes))
			if strings.HasPrefix(mRes, "720") || strings.Contains(mRes, "720p") {
				return true
			}
		}
	}
	return false
}

func resolveSeedanceUpstreamModel(upstreamModel, originModel string, is720p bool) string {
	// Pidoi Seedance 2.5: upstream SKU naming is `sd-2.5-<res>p-<tier>`,
	// e.g. sd-2.5-720p-plus / sd-2.5-480p-pro. We must keep the upstream SKU's
	// resolution in lockstep with the resolution we bill the user for:
	//   - request 720p  → upstream must be a 720p SKU (else upstream renders
	//     lower quality than billed);
	//   - request 480p  → upstream must be a 480p SKU.
	// A model_mapping entry that already resolves to the correct resolution
	// passes through untouched (plus, pro, wen variants all stay). A bare
	// `sd-2.5` (no resolution) or a mismatched resolution gets rewritten to
	// the matching `-pro` default for that resolution.
	isSeedance25 := strings.Contains(upstreamModel, "sd-2.5") ||
		strings.Contains(originModel, "seedance-2-5") || strings.Contains(originModel, "seedance-2.5")
	if isSeedance25 && strings.Contains(upstreamModel, "sd-2.5") {
		upRes := seedanceSKUResolution(upstreamModel)
		if is720p {
			if upRes == "720p" || upRes == "1080p" {
				return upstreamModel
			}
			return "sd-2.5-720p-pro"
		}
		if upRes == "480p" {
			return upstreamModel
		}
		return "sd-2.5-480p-pro"
	}
	// Pidoi Seedance 2.0: seedace-2.0-480p vs seedace-2.0-720p
	if strings.Contains(upstreamModel, "seedace-2.0") || strings.Contains(originModel, "seedance-2-0") || strings.Contains(originModel, "seedance-2.0") {
		if strings.Contains(upstreamModel, "seedace-2.0") {
			if is720p {
				return "seedace-2.0-720p"
			}
			return "seedace-2.0-480p"
		}
	}
	return upstreamModel
}

// seedanceSKUResolution extracts the resolution token ("480p", "720p",
// "1080p") from a Pidoi Seedance SKU like `sd-2.5-720p-plus`. Returns ""
// when the SKU carries no resolution (bare `sd-2.5`).
func seedanceSKUResolution(upstreamModel string) string {
	for _, res := range []string{"1080p", "720p", "480p"} {
		if strings.Contains(upstreamModel, res) {
			return res
		}
	}
	return ""
}

func (a *TaskAdaptor) BuildRequestURL(info *relaycommon.RelayInfo) (string, error) {
	contract, contractErr := imageTaskContractFor(info)
	if contractErr != nil {
		return "", contractErr
	}
	if contract != nil {
		path := "/v1/images/generations"
		if contract.Protocol == "openai_multipart" && IsImageEditRequest(info) {
			path = "/v1/images/edits"
		}
		return strings.TrimRight(a.baseURL, "/") + path, nil
	}
	if info != nil && info.TaskRelayInfo != nil && info.Action == constant.TaskActionRemix {
		return fmt.Sprintf("%s/v1/videos/%s/remix", a.baseURL, info.OriginTaskID), nil
	}
	if IsMJV82ImageModel(info) {
		return fmt.Sprintf("%s/v1/image/generations", strings.TrimRight(a.baseURL, "/")), nil
	}
	if IsGrokImagineImage(info) {
		hasRefs := IsImageEditRequest(info) || (info.TaskRelayInfo != nil && info.HasReferenceImages)
		if cap, hasCap := lookupChannelImageCapability(info); hasCap {
			switch cap.EditsProtocol {
			case kitdto.ImageEditsProtocolOpenAIJSONEdits:
				if hasRefs {
					if IsNanoBanana3Model(info) || IsEvoLinkGPTImageModel(info.GetUpstreamModelName()) {
						return "", fmt.Errorf("openai_json_edits protocol is not supported by %s body serializer", info.OriginModelName)
					}
					return fmt.Sprintf("%s/v1/images/edits", strings.TrimRight(a.baseURL, "/")), nil
				}
			case kitdto.ImageEditsProtocolOpenAIMultipart:
				if hasRefs {
					if !IsGPTImage26Model(info) {
						return "", fmt.Errorf("openai_multipart protocol is not supported by %s body serializer", info.OriginModelName)
					}
					return fmt.Sprintf("%s/v1/images/edits", strings.TrimRight(a.baseURL, "/")), nil
				}
				return fmt.Sprintf("%s/v1/images/generations", strings.TrimRight(a.baseURL, "/")), nil
			case kitdto.ImageEditsProtocolImageURLsJSON, kitdto.ImageEditsProtocolNone, "":
				return fmt.Sprintf("%s/v1/images/generations", strings.TrimRight(a.baseURL, "/")), nil
			}
		}
		if IsGPTImage26Model(info) {
			if gptImage26UsesOpenAIJSONEdits(info.GetUpstreamModelName()) && hasRefs {
				return fmt.Sprintf("%s/v1/images/edits", strings.TrimRight(a.baseURL, "/")), nil
			}
			return fmt.Sprintf("%s/v1/images/generations", strings.TrimRight(a.baseURL, "/")), nil
		}
		if IsImageEditRequest(info) && !IsEvoLinkGPTImageModel(info.GetUpstreamModelName()) && !IsNanoBanana3Model(info) {
			return fmt.Sprintf("%s/v1/images/edits", strings.TrimRight(a.baseURL, "/")), nil
		}
		return fmt.Sprintf("%s/v1/images/generations", strings.TrimRight(a.baseURL, "/")), nil
	}
	if isGrokImagineVideo(info) {
		return fmt.Sprintf("%s/v1/videos/generations", strings.TrimRight(a.baseURL, "/")), nil
	}
	return fmt.Sprintf("%s/v1/videos", a.baseURL), nil
}

// BuildRequestHeader sets required headers.
func (a *TaskAdaptor) BuildRequestHeader(c *gin.Context, req *http.Request, info *relaycommon.RelayInfo) error {
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	contract, contractErr := imageTaskContractFor(info)
	if contractErr != nil {
		return contractErr
	}
	if contract != nil {
		contentType := c.GetString(imageTaskContentTypeKey)
		if contentType == "" {
			return fmt.Errorf("image task request body has not been prepared")
		}
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Accept", "application/json")
		return nil
	}
	if IsGrokImagineImage(info) {
		contentType := ""
		if c != nil {
			contentType = strings.TrimSpace(c.GetString(imageTaskContentTypeKey))
		}
		if contentType == "" {
			contentType = "application/json"
		}
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Accept", "application/json")
		return nil
	}
	if isGrokImagineVideo(info) {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		return nil
	}
	req.Header.Set("Content-Type", c.Request.Header.Get("Content-Type"))
	return nil
}

func (a *TaskAdaptor) BuildRequestBody(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	contract, contractErr := imageTaskContractFor(info)
	if contractErr != nil {
		return nil, contractErr
	}
	if contract != nil {
		return buildExplicitImageTaskBody(c, info, contract)
	}
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return nil, errors.Wrap(err, "get_request_body_failed")
	}
	cachedBody, err := storage.Bytes()
	if err != nil {
		return nil, errors.Wrap(err, "read_body_bytes_failed")
	}
	contentType := c.GetHeader("Content-Type")

	if strings.HasPrefix(contentType, "application/json") {
		var bodyMap map[string]interface{}
		if err := common.Unmarshal(cachedBody, &bodyMap); err == nil {
			modelName := info.UpstreamModelName
			if IsGrokImagineImage(info) {
				if c != nil {
					// Reset any multipart Content-Type left on c by a prior retry attempt.
					c.Set(imageTaskContentTypeKey, "")
				}
				if cap, hasCap := lookupChannelImageCapability(info); hasCap && cap.EditsProtocol == kitdto.ImageEditsProtocolOpenAIMultipart && !IsGPTImage26Model(info) {
					if IsImageEditRequest(info) || (info.TaskRelayInfo != nil && info.HasReferenceImages) {
						return nil, fmt.Errorf("openai_multipart protocol is not supported by %s body serializer", info.OriginModelName)
					}
				}
				modelName = grokImagineImageUpstreamModel(modelName)
			} else if isGrokImagineVideo(info) {
				modelName = grokImagineUpstreamModel(modelName)
			} else {
				req, _ := relaycommon.GetTaskRequest(c)
				is720p := is720pResolution(req)
				modelName = resolveSeedanceUpstreamModel(modelName, info.OriginModelName, is720p)
				if strings.Contains(modelName, "sd-2.5") || strings.Contains(modelName, "seedace-2.0") {
					if is720p {
						bodyMap["resolution"] = "720p"
					} else if bodyMap["resolution"] == nil || bodyMap["resolution"] == "" {
						bodyMap["resolution"] = "480p"
					}
				}
			}
			bodyMap["model"] = modelName
			if IsGPTImage26Model(info) {
				return buildGPTImage26RequestBody(c, info, modelName, bodyMap)
			}
			if IsNanoBanana3Model(info) {
				newBody, err := buildNanoBanana3UpstreamBody(c, info, modelName, bodyMap)
				if err != nil {
					return nil, err
				}
				return bytes.NewReader(newBody), nil
			}
			if IsMJV82ImageModel(info) {
				newBody, err := buildMJV82UpstreamBody(c, info, modelName, bodyMap)
				if err != nil {
					return nil, err
				}
				return bytes.NewReader(newBody), nil
			}
			if IsSeedreamImageModel(info) {
				// Forward the same tier billing will charge, derived from the
				// validated request (size, else resolution). Otherwise a
				// resolution-only request would be billed at that tier but the
				// body would fall back to the 2K default (upstream prefers size),
				// generating 2K while charging 1K. Canonical casing also avoids a
				// raw "2k"/"1.5k" spelling the upstream may reject.
				bodyMap["size"] = seedreamCanonicalSize(seedreamRequestedSize(c))
			}
			if IsNanoBanana21ImageModel(info) {
				// Forward the same resolution tier billing charges, defaulting to
				// 2K when omitted. APIMart's Ext route reads `resolution`; EvoLink
				// reads `quality`, so map to the key the mapped upstream expects.
				resolution := nanoBanana21CanonicalResolution(nanoBanana21RequestedResolution(c))
				if strings.HasSuffix(strings.ToLower(info.GetUpstreamModelName()), "-ext") {
					bodyMap["resolution"] = resolution
					// Ext is fixed per-image price only; never let the supplier fall
					// back to its official token-priced route (R5).
					bodyMap["official_fallback"] = false
					delete(bodyMap, "quality")
				} else {
					bodyMap["quality"] = resolution
					delete(bodyMap, "resolution")
					// EvoLink has no official-fallback concept; never forward the
					// APIMart-only field as an unknown parameter.
					delete(bodyMap, "official_fallback")
				}
			}
			if IsGrokImagineImage(info) {
				if (bodyMap["size"] == nil || bodyMap["size"] == "") && bodyMap["aspect_ratio"] != nil {
					bodyMap["size"] = bodyMap["aspect_ratio"]
				}
			}
			// For grok video, if image was passed as a plain string (e.g. "https://..."),
			// normalize it to the object structure expected by xAI/grok2api: {"url": "https://..."}.
			if isGrokImagineVideo(info) {
				if imgStr, ok := bodyMap["image"].(string); ok && strings.TrimSpace(imgStr) != "" {
					bodyMap["image"] = map[string]any{"url": strings.TrimSpace(imgStr)}
				}
			}
			if IsEvoLinkGPTImageModel(modelName) {
				if helper.IsGPTImageStandardRoute(c, info) {
					size, _ := bodyMap["size"].(string)
					pixels, supported := helper.GPTImageStandardPixels(size)
					if !supported {
						return nil, fmt.Errorf("standard image group size is unsupported")
					}
					bodyMap["size"] = pixels
					delete(bodyMap, "aspect_ratio")
					delete(bodyMap, "group") // Native routing has already authorized this field.
				}
				if err := normalizeEvoLinkGPTImageBody(bodyMap); err != nil {
					return nil, err
				}
			} else if IsGrokImagineImage(info) {
				hasRefs := IsImageEditRequest(info) || (info.TaskRelayInfo != nil && info.HasReferenceImages)
				if cap, hasCap := lookupChannelImageCapability(info); hasCap {
					switch cap.EditsProtocol {
					case kitdto.ImageEditsProtocolImageURLsJSON:
						if err := normalizeImageURLsJSONEditBody(bodyMap); err != nil {
							return nil, err
						}
					case kitdto.ImageEditsProtocolOpenAIJSONEdits:
						if hasRefs {
							normalizeImageEditBody(bodyMap)
						}
					case kitdto.ImageEditsProtocolNone, "":
						// No edits protocol declared; keep payload free of edit rewrites.
					}
				} else if hasRefs {
					normalizeImageEditBody(bodyMap)
				}
			} else if IsImageEditRequest(info) {
				normalizeImageEditBody(bodyMap)
			}
			if imageUsesGeminiPixelSize(info) {
				if err := rewriteGeminiImagePixelSize(bodyMap); err != nil {
					return nil, err
				}
			}
			if newBody, err := common.Marshal(bodyMap); err == nil {
				return bytes.NewReader(newBody), nil
			}
		}
		return bytes.NewReader(cachedBody), nil
	}

	if strings.Contains(contentType, "multipart/form-data") {
		formData, err := common.ParseMultipartFormReusable(c)
		if err != nil {
			return bytes.NewReader(cachedBody), nil
		}
		var buf bytes.Buffer
		writer := multipart.NewWriter(&buf)
		modelName := info.UpstreamModelName
		if isGrokImagineVideo(info) {
			modelName = grokImagineUpstreamModel(modelName)
		} else {
			req, _ := relaycommon.GetTaskRequest(c)
			is720p := is720pResolution(req)
			modelName = resolveSeedanceUpstreamModel(modelName, info.OriginModelName, is720p)
			hasResolution := len(formData.Value["resolution"]) > 0 && strings.TrimSpace(formData.Value["resolution"][0]) != ""
			if (strings.Contains(modelName, "sd-2.5") || strings.Contains(modelName, "seedace-2.0")) && !hasResolution {
				if is720p {
					writer.WriteField("resolution", "720p")
				} else {
					writer.WriteField("resolution", "480p")
				}
			}
		}
		writer.WriteField("model", modelName)
		for key, values := range formData.Value {
			if key == "model" {
				continue
			}
			for _, v := range values {
				writer.WriteField(key, v)
			}
		}
		for fieldName, fileHeaders := range formData.File {
			for _, fh := range fileHeaders {
				f, err := fh.Open()
				if err != nil {
					continue
				}
				ct := fh.Header.Get("Content-Type")
				if ct == "" || ct == "application/octet-stream" {
					buf512 := make([]byte, 512)
					n, _ := io.ReadFull(f, buf512)
					ct = http.DetectContentType(buf512[:n])
					// Re-open after sniffing so the full content is copied below
					f.Close()
					f, err = fh.Open()
					if err != nil {
						continue
					}
				}
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s"`, fieldName, fh.Filename))
				h.Set("Content-Type", ct)
				part, err := writer.CreatePart(h)
				if err != nil {
					f.Close()
					continue
				}
				io.Copy(part, f)
				f.Close()
			}
		}
		writer.Close()
		c.Request.Header.Set("Content-Type", writer.FormDataContentType())
		return &buf, nil
	}

	return common.NewReplayableBodyReader(storage), nil
}

// DoRequest delegates to common helper.
func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	return channel.DoTaskApiRequest(a, c, info, requestBody)
}

// DoResponse handles upstream response, returns taskID etc.
func (a *TaskAdaptor) ParseResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (*channel.TaskSubmitResponse, *dto.TaskError) {
	taskID, taskData, err := a.DoResponse(c, resp, info)
	if err != nil {
		return nil, err
	}
	res := &channel.TaskSubmitResponse{
		UpstreamTaskID: taskID,
		TaskData:       taskData,
	}
	if IsGrokImagineImage(info) {
		if _, isSync := looksLikeSyncImageResponse(taskData); isSync {
			res.ClientResponse = taskData
			var origURL string
			if c != nil {
				if u, exists := c.Get("sync_image_orig_url"); exists {
					if s, ok := u.(string); ok {
						origURL = s
					}
				}
			}
			res.Immediate = &relaycommon.TaskInfo{
				Status:    string(model.TaskStatusSuccess),
				Url:       origURL,
				RemoteUrl: origURL,
				Progress:  taskcommon.ProgressComplete,
			}
		}
	}
	return res, nil
}

func (a *TaskAdaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (taskID string, taskData []byte, taskErr *dto.TaskError) {
	contract, contractErr := imageTaskContractFor(info)
	var responseBody []byte
	var err error
	if contract != nil || contractErr != nil {
		responseBody, err = io.ReadAll(io.LimitReader(resp.Body, service.MaxInlineImageTaskResponseBytes+1))
		if err == nil && int64(len(responseBody)) > service.MaxInlineImageTaskResponseBytes {
			err = fmt.Errorf("image task response exceeds the reviewed size limit")
		}
	} else {
		responseBody, err = io.ReadAll(resp.Body)
	}
	_ = resp.Body.Close()
	if err != nil || contractErr != nil {
		if err == nil {
			err = contractErr
		}
		status := http.StatusInternalServerError
		strictImage := contract != nil || contractErr != nil
		if strictImage {
			status = http.StatusBadGateway
		}
		taskErr = service.TaskErrorWrapper(err, "read_response_body_failed", status)
		taskErr.NoRetry = strictImage
		return
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		taskErr = service.TaskErrorWrapper(
			fmt.Errorf("upstream status %d: %s", resp.StatusCode, string(responseBody)),
			"upstream_error",
			resp.StatusCode,
		)
		return
	}

	if IsGrokImagineImage(info) {
		if contract != nil && contract.DeliveryFormat() == "b64_json" {
			normalized, contentURL, err := explicitInlineImageTaskResponse(c, info, responseBody)
			if err != nil {
				taskErr = service.TaskErrorWrapper(err, "invalid_image_task_response", http.StatusBadGateway)
				taskErr.NoRetry = true
				return
			}
			c.Set("sync_image_orig_url", contentURL)
			return info.PublicTaskID, normalized, nil
		}
		// 1. Synchronous OpenAI format (e.g. grok2api direct)
		if _, isSync := looksLikeSyncImageResponse(responseBody); isSync {
			contract, contractErr := imageTaskContractFor(info)
			if contract != nil && contractErr == nil {
				_, contractErr = explicitImageTaskResponseURL(responseBody)
			}
			if contractErr != nil {
				// A 2xx response may already have created work. An inline-only
				// image cannot be marked deliverable without native persistence.
				taskErr = service.TaskErrorWrapper(fmt.Errorf("image task response has no retrievable image URL"), "invalid_image_task_response", http.StatusBadGateway)
				taskErr.NoRetry = true
				return
			}
			rewrittenBody, origURL, err := rewriteSyncImageResponse(responseBody, info.PublicTaskID)
			if err != nil {
				taskErr = service.TaskErrorWrapper(err, "rewrite_image_response_failed", http.StatusInternalServerError)
				return
			}
			if c != nil && origURL != "" {
				c.Set("sync_image_orig_url", origURL)
			}
			// Return public task ID and use rewrittenBody as taskData so controller records it as completed
			return info.PublicTaskID, rewrittenBody, nil
		}

		// 2. Asynchronous task format (e.g. Evolink / Apimart)
		upstreamID, ok := looksLikeAsyncImageSubmit(responseBody)
		if !ok || upstreamID == "" {
			taskErr = service.TaskErrorWrapper(fmt.Errorf("task_id is empty in async image response: %s", string(responseBody)), "invalid_response", http.StatusInternalServerError)
			return
		}
		return upstreamID, responseBody, nil
	}

	if isGrokImagineVideo(info) {
		var gResp grokSubmitResponse
		if err := common.Unmarshal(responseBody, &gResp); err != nil {
			taskErr = service.TaskErrorWrapper(errors.Wrapf(err, "body: %s", responseBody), "unmarshal_response_body_failed", http.StatusInternalServerError)
			return
		}
		if gResp.Error != nil && strings.TrimSpace(gResp.Error.Message) != "" {
			taskErr = service.TaskErrorWrapper(fmt.Errorf("%s", gResp.Error.Message), "upstream_error", http.StatusBadGateway)
			return
		}
		upstreamID := grokSubmitTaskID(gResp)
		if upstreamID == "" {
			taskErr = service.TaskErrorWrapper(fmt.Errorf("request_id is empty"), "invalid_response", http.StatusInternalServerError)
			return
		}
		return upstreamID, responseBody, nil
	}

	// Parse Sora response
	var dResp responseTask
	if err := common.Unmarshal(responseBody, &dResp); err != nil {
		taskErr = service.TaskErrorWrapper(errors.Wrapf(err, "body: %s", responseBody), "unmarshal_response_body_failed", http.StatusInternalServerError)
		return
	}

	upstreamID := dResp.ID
	if upstreamID == "" {
		upstreamID = dResp.TaskID
	}
	if upstreamID == "" {
		taskErr = service.TaskErrorWrapper(fmt.Errorf("task_id is empty"), "invalid_response", http.StatusInternalServerError)
		return
	}

	return upstreamID, responseBody, nil
}

// FetchTask fetch task status
func (a *TaskAdaptor) FetchTask(baseUrl, key string, task *model.Task, proxy string) (*http.Response, error) {
	if task == nil {
		return nil, fmt.Errorf("invalid task")
	}
	body := map[string]any{
		"task_id":        task.GetUpstreamTaskID(),
		"action":         task.Action,
		"origin_model":   task.Properties.OriginModelName,
		"upstream_model": task.Properties.UpstreamModelName,
	}
	return a.FetchTaskMap(baseUrl, key, body, proxy)
}

func (a *TaskAdaptor) FetchTaskMap(baseUrl, key string, body map[string]any, proxy string) (*http.Response, error) {
	taskID, ok := body["task_id"].(string)
	if !ok || strings.TrimSpace(taskID) == "" {
		return nil, fmt.Errorf("invalid task_id")
	}
	taskID = strings.TrimSpace(taskID)
	baseUrl = strings.TrimRight(baseUrl, "/")

	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("new proxy http client failed: %w", err)
	}

	// Determine task kind by origin model name (injected by polling worker).
	// Video tasks (grok-imagine-video*) poll GET /v1/videos/{id} (validated).
	// Image tasks (grok-imagine-image*) poll unified /v1/tasks/{id} with fallbacks.
	originModel := ""
	if m, ok := body["origin_model"].(string); ok {
		originModel = strings.TrimSpace(m)
	}
	upstreamModel := ""
	if m, ok := body["upstream_model"].(string); ok {
		upstreamModel = strings.TrimSpace(m)
	}
	isMJV82 := isMJV82ImageName(originModel) || isMJV82ImageName(upstreamModel)
	isVideo := strings.Contains(strings.ToLower(originModel), "grok-imagine-video") ||
		strings.Contains(strings.ToLower(originModel), "video")
	isImage := strings.Contains(strings.ToLower(originModel), "image") || IsAsyncImageModel(originModel)

	// 2xx / non-2xx that is NOT a clear "not found" means endpoint exists: return it.
	// 404 / 405 mean the endpoint is not implemented: fall through to the next candidate.
	// Prefer the first response whose status is 200 or a well-formed 4xx/5xx error from the
	// endpoint that actually owns the task; only fall back when the endpoint is absent.
	candidateURLs := make([]string, 0, 3)
	if isMJV82 {
		candidateURLs = []string{
			fmt.Sprintf("%s/v1/image/generations/%s", baseUrl, taskID),
			fmt.Sprintf("%s/v1/tasks/%s", baseUrl, taskID),
		}
	} else if isImage {
		// Async image: unified task endpoint first (Apimart / Evolink), then image-task fallback.
		candidateURLs = []string{
			fmt.Sprintf("%s/v1/tasks/%s", baseUrl, taskID),
			fmt.Sprintf("%s/v1/images/tasks/%s", baseUrl, taskID),
			fmt.Sprintf("%s/v1/videos/%s", baseUrl, taskID), // last resort (some gateways alias)
		}
	} else if isVideo {
		// Video: /v1/videos/{id} only — do NOT probe /v1/tasks (avoids breaking Sora/grok video polling).
		candidateURLs = []string{
			fmt.Sprintf("%s/v1/videos/%s", baseUrl, taskID),
		}
	} else {
		// Unknown kind: Sora default then unified task endpoint.
		candidateURLs = []string{
			fmt.Sprintf("%s/v1/videos/%s", baseUrl, taskID),
			fmt.Sprintf("%s/v1/tasks/%s", baseUrl, taskID),
		}
	}

	var lastResp *http.Response
	var lastErr error
	for _, uri := range candidateURLs {
		req, err := http.NewRequest(http.MethodGet, uri, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Accept", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		// 404 / 405: endpoint not implemented — try the next candidate.
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
			_ = resp.Body.Close()
			continue
		}
		// Any other status (200, 400, 403, 429, 5xx) is a response from a real endpoint.
		// Keep the first one; if all candidates yield 4xx/5xx, prefer the first non-404.
		if lastResp == nil || resp.StatusCode == http.StatusOK {
			if lastResp != nil {
				_ = lastResp.Body.Close()
			}
			lastResp = resp
			if resp.StatusCode == http.StatusOK || isVideo {
				break
			}
			continue
		}
		_ = resp.Body.Close()
	}

	if lastResp != nil {
		return lastResp, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("all task endpoints returned not found for task %s", taskID)
}

func (a *TaskAdaptor) GetModelList() []string {
	return ModelList
}

func (a *TaskAdaptor) GetChannelName() string {
	return ChannelName
}

func (a *TaskAdaptor) ParseTaskResult(task *model.Task, resp *http.Response, respBody []byte) (*relaycommon.TaskInfo, error) {
	result, err := a.ParseTaskResultBody(respBody)
	if err != nil {
		return nil, err
	}
	versionedImageContract := false
	if task != nil && task.Properties.OriginModelName == "gpt-image-2.5-sunburst" {
		inputs := task.PrivateData.ImageInputs
		versionedImageContract = inputs != nil && inputs.Version == 1
		if queue := task.PrivateData.GenerationQueue; queue != nil && queue.ImageInputs != nil && queue.ImageInputs.Version == 1 {
			versionedImageContract = true
		}
	}
	if versionedImageContract && result != nil && result.Status == model.TaskStatusSuccess {
		if err := validateExplicitImageTaskPollResult(respBody, result.Url); err != nil {
			return nil, err
		}
	}
	if task != nil && isNanoBanana3ImageName(task.Properties.OriginModelName) && result != nil && result.Status == model.TaskStatusSuccess {
		delivered := countImageTaskPollOutputs(respBody)
		if isNanoBanana3LayerDecompositionTask(task) {
			if costUSD, ok := extractNanoBanana3SettledCostUSD(respBody); ok {
				if result.UsageFacts == nil {
					result.UsageFacts = make(map[string]any, 3)
				}
				result.UsageFacts["stage"] = "settled"
				result.UsageFacts["credits"] = costUSD
				if delivered > 0 {
					result.UsageFacts["image_count"] = float64(delivered)
				}
			}
			// When upstream omits settled cost, keep stage="estimate" and the
			// reserved image_count=1 so the conservative pre-hold stays intact.
		} else if delivered > 0 {
			if result.UsageFacts == nil {
				result.UsageFacts = make(map[string]any, 1)
			}
			result.UsageFacts["image_count"] = float64(delivered)
		}
	}
	return result, nil
}

func (a *TaskAdaptor) ParseTaskResultBody(respBody []byte) (*relaycommon.TaskInfo, error) {
	if looksLikeImageTaskPoll(respBody) {
		return parseImageTaskPoll(respBody)
	}

	var grok grokPollResponse
	if err := common.Unmarshal(respBody, &grok); err == nil && looksLikeGrokPoll(grok) {
		return parseGrokPoll(grok), nil
	}

	resTask := responseTask{}
	if err := common.Unmarshal(respBody, &resTask); err != nil {
		return nil, errors.Wrap(err, "unmarshal task result failed")
	}

	taskResult := relaycommon.TaskInfo{
		Code: 0,
	}

	switch resTask.Status {
	case "queued", "pending":
		taskResult.Status = model.TaskStatusQueued
	case "processing", "in_progress":
		taskResult.Status = model.TaskStatusInProgress
	case "completed":
		taskResult.Status = model.TaskStatusSuccess
		// Url intentionally left empty — the caller constructs the proxy URL using the public task ID
	case "failed", "cancelled":
		taskResult.Status = model.TaskStatusFailure
		if resTask.Error != nil {
			taskResult.Reason = resTask.Error.Message
		} else {
			taskResult.Reason = "task failed"
		}
	default:
	}
	if resTask.Progress > 0 && resTask.Progress < 100 {
		taskResult.Progress = fmt.Sprintf("%d%%", resTask.Progress)
	}

	return &taskResult, nil
}

func (a *TaskAdaptor) ConvertToOpenAIVideo(task *model.Task) ([]byte, error) {
	data := task.Data
	var err error
	if data, err = sjson.SetBytes(data, "id", task.TaskID); err != nil {
		return nil, errors.Wrap(err, "set id failed")
	}

	// Normalize video URL to public proxy URL if url or video.url exists,
	// preventing container-internal/upstream URLs (e.g. 127.0.0.1 / grok2api:8000) from leaking to clients.
	proxyURL := taskcommon.BuildProxyURL(task.TaskID)
	if gjson.GetBytes(data, "url").Exists() {
		if data, err = sjson.SetBytes(data, "url", proxyURL); err != nil {
			return nil, errors.Wrap(err, "set url failed")
		}
	}
	if gjson.GetBytes(data, "video.url").Exists() {
		if data, err = sjson.SetBytes(data, "video.url", proxyURL); err != nil {
			return nil, errors.Wrap(err, "set video.url failed")
		}
	}

	return data, nil
}
