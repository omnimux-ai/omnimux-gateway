package sora

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	taskcommon "github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/gin-gonic/gin"
	"github.com/pkg/errors"
)

// IsGrokImagineImage checks whether the request / model is for grok-imagine-image-* (type-1 async image).
func IsGrokImagineImage(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	for _, name := range []string{info.OriginModelName, info.GetUpstreamModelName()} {
		if isGrokImagineImageName(name) {
			return true
		}
	}
	return false
}

func isGrokImagineImageName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	if strings.Contains(n, "grok-imagine-image") {
		return true
	}
	if IsEvoLinkGPTImageModel(n) || isGPTImage26ImageName(n) || isNanoBanana3ImageName(n) || isMJV82ImageName(n) {
		return true
	}
	switch n {
	case "nano-banana-pro", "nano-banana-2", "nano-banana-2-1", "nano-banana-2-pro", "seedream-5-0-pro", "seedream-5-5", "qwen-image-3-0", "gpt-image-2.5", "gemini-3.1-flash-image", "nano-banana-2-lite":
		return true
	}
	return false
}

// IsAsyncImageModel reports whether modelName should be routed through async task submit.
func IsAsyncImageModel(modelName string) bool {
	return isGrokImagineImageName(modelName)
}

// seedreamImageModelName is the public and upstream id for ByteDance Seedream 5.5.
const seedreamImageModelName = "seedream-5-5"

// seedreamTwoKTierRatio encodes the 2K output tier against the low-tier base
// ModelPrice: 1K/1.5K = base (1x, $0.02/张), 2K = 1.75x ($0.035/张).
// 0.02 * 1.75 = 0.035 keeps both official anchors exact.
const seedreamTwoKTierRatio = 1.75

// seedreamCanonicalSize normalises a validated size tier to the exact casing the
// upstream expects so "2k"/"1.5k" are not forwarded raw. An empty size bills and
// forwards as the documented 2K default.
func seedreamCanonicalSize(size string) string {
	switch strings.ToLower(strings.TrimSpace(size)) {
	case "1k":
		return "1K"
	case "1.5k":
		return "1.5K"
	default:
		return "2K"
	}
}

func isSeedreamImageName(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), seedreamImageModelName)
}

// IsSeedreamImageModel reports whether the request targets the seedream-5-5 MVP.
func IsSeedreamImageModel(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	return isSeedreamImageName(info.OriginModelName) || isSeedreamImageName(info.GetUpstreamModelName())
}

// seedreamSizeRatio maps a Seedream output size tier onto the multiplier applied
// to the low-tier base ModelPrice. An omitted size bills the documented 2K
// default; validation rejects any other spelling before this runs.
func seedreamSizeRatio(size string) float64 {
	switch strings.ToLower(strings.TrimSpace(size)) {
	case "1k", "1.5k":
		return 1
	default:
		return seedreamTwoKTierRatio
	}
}

// seedreamSupportedSizes is the only size set the MVP accepts. Exact-pixel and
// aspect-ratio forms are rejected until phase two adds reference/ratio parsing.
var seedreamSupportedSizes = map[string]struct{}{
	"1k": {}, "1.5k": {}, "2k": {},
}

// mvpPassthroughMaps returns the request body maps that can carry duplicate
// copies of the MVP surface around standard top-level validation: the body
// itself and its metadata/parameters wrappers. Both suppliers forward these
// wrappers, so a nested image_urls/n/layer_decomposition must be caught too;
// otherwise a request that looks text-to-image at the top level could smuggle a
// reference image, a second image, or layer decomposition upstream.
func mvpPassthroughMaps(raw map[string]any) []map[string]any {
	if raw == nil {
		return nil
	}
	maps := []map[string]any{raw}
	var walk func(m map[string]any, depth int)
	walk = func(m map[string]any, depth int) {
		if depth >= 4 {
			return
		}
		for _, key := range []string{"metadata", "parameters"} {
			nested, ok := m[key].(map[string]any)
			if !ok || nested == nil {
				continue
			}
			maps = append(maps, nested)
			walk(nested, depth+1)
		}
	}
	walk(raw, 0)
	return maps
}

// rejectNonJSONImageRequest rejects any non-JSON body for the MVP image models.
// The multipart path rebuilds every file part upstream without exposing it to
// the JSON validator, so a reference image uploaded as image/input_reference/
// file (or a form-urlencoded metadata[image_urls]) would bypass the
// text-to-image gate. These models therefore accept application/json only.
func rejectNonJSONImageRequest(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	if c == nil || c.Request == nil {
		return nil
	}
	contentType := strings.ToLower(strings.TrimSpace(c.GetHeader("Content-Type")))
	if contentType == "" || strings.HasPrefix(contentType, "application/json") {
		return nil
	}
	modelName := ""
	if info != nil {
		modelName = strings.TrimSpace(info.OriginModelName)
		if modelName == "" && info.ChannelMeta != nil {
			modelName = strings.TrimSpace(info.GetUpstreamModelName())
		}
	}
	if modelName == "" && (strings.HasPrefix(contentType, "multipart/form-data") || strings.HasPrefix(contentType, "application/x-www-form-urlencoded")) {
		_ = c.Request.ParseMultipartForm(8 << 20)
		modelName = strings.TrimSpace(c.Request.FormValue("model"))
	}
	switch {
	case isSeedreamImageName(modelName):
		return service.TaskErrorWrapperLocal(fmt.Errorf("%s only accepts application/json requests", seedreamImageModelName), "invalid_request", http.StatusBadRequest)
	case isNanoBanana21ImageName(modelName):
		return service.TaskErrorWrapperLocal(fmt.Errorf("%s only accepts application/json requests", nanoBanana21ImageModelName), "invalid_request", http.StatusBadRequest)
	case isNanoBanana2LiteImageName(modelName):
		return service.TaskErrorWrapperLocal(fmt.Errorf("%s only accepts application/json requests", nanoBanana2LiteImageModelName), "invalid_request", http.StatusBadRequest)
	case isGPTImage26ImageName(modelName):
		return service.TaskErrorWrapperLocal(fmt.Errorf("%s only accepts application/json requests", gptImage26ImageModelName), "invalid_request", http.StatusBadRequest)
	case isNanoBanana3ImageName(modelName):
		return service.TaskErrorWrapperLocal(fmt.Errorf("%s only accepts application/json requests", nanoBanana3ImageModelName), "invalid_request", http.StatusBadRequest)
	case isMJV82ImageName(modelName):
		return service.TaskErrorWrapperLocal(fmt.Errorf("%s only accepts application/json requests", mjV82ImageModelName), "invalid_request", http.StatusBadRequest)
	}
	return nil
}

// validateTextToImageMVPSurface rejects the shared MVP violations that can be
// smuggled through top-level fields or the metadata/parameters wrappers:
// reference images, layer decomposition, and an image count other than one.
// modelLabel only shapes the readable 400 message.
func validateTextToImageMVPSurface(raw map[string]any, req relaycommon.TaskSubmitReq, modelLabel string) *dto.TaskError {
	if refs := referenceImageURLs(req); len(refs) > 0 {
		return service.TaskErrorWrapperLocal(fmt.Errorf("%s currently supports text-to-image only: image_urls/images must be empty", modelLabel), "invalid_request", http.StatusBadRequest)
	}
	for _, m := range mvpPassthroughMaps(raw) {
		if refs := referenceURLsFromBody(m); len(refs) > 0 {
			return service.TaskErrorWrapperLocal(fmt.Errorf("%s currently supports text-to-image only: image_urls/images must be empty", modelLabel), "invalid_request", http.StatusBadRequest)
		}
		if enabled, ok := m["layer_decomposition"].(bool); ok && enabled {
			return service.TaskErrorWrapperLocal(fmt.Errorf("%s layer_decomposition is not supported yet", modelLabel), "invalid_request", http.StatusBadRequest)
		}
		if value, ok := m["n"]; ok {
			n, isNumber := value.(float64)
			if !isNumber || n != 1 {
				return service.TaskErrorWrapperLocal(fmt.Errorf("%s requires n=1", modelLabel), "invalid_request", http.StatusBadRequest)
			}
		}
	}
	return nil
}

// taskRequestResolution returns the typed resolution carried by the request, or
// "" when omitted. Shared by the seedream size tier and the nano-banana
// resolution tier so both read the same validated field.
func taskRequestResolution(c *gin.Context) string {
	if c == nil {
		return ""
	}
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(req.Resolution)
}

// validateSeedreamImageRequest enforces the MVP surface for seedream-5-5:
// text-to-image only (no reference images / layer decomposition), exactly one
// image per request, and a 1K/1.5K/2K size tier. Every rejection is a readable
// 400 so an unsupported request can never reach the upstream or a billing path.
func validateSeedreamImageRequest(c *gin.Context, info *relaycommon.RelayInfo, req relaycommon.TaskSubmitReq) *dto.TaskError {
	var raw map[string]any
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	if taskErr := validateTextToImageMVPSurface(raw, req, seedreamImageModelName); taskErr != nil {
		return taskErr
	}
	size := strings.TrimSpace(req.Size)
	if size == "" {
		size, _ = raw["size"].(string)
		size = strings.TrimSpace(size)
	}
	if size == "" {
		size = strings.TrimSpace(req.Resolution)
	}
	if size == "" {
		size, _ = raw["resolution"].(string)
		size = strings.TrimSpace(size)
	}
	if size != "" {
		if _, ok := seedreamSupportedSizes[strings.ToLower(size)]; !ok {
			return service.TaskErrorWrapperLocal(fmt.Errorf("seedream-5-5 size must be one of 1K, 1.5K, 2K"), "invalid_request", http.StatusBadRequest)
		}
	}
	if info != nil && info.TaskRelayInfo != nil {
		info.Action = constant.TaskActionGenerate
	}
	c.Set("task_request", req)
	return nil
}

// nanoBanana21ImageModelName is the single public id for Google Gemini Nano
// Banana 2.1 (2026-10-06). The upstream ids differ per supplier and are set by
// channel model_mapping (APIMart `gemini-nano-banana-2.1-ext`, EvoLink
// `gemini-nano-banana-2.1`).
const nanoBanana21ImageModelName = "nano-banana-2-1"

// Tier ratios are expressed against the 1K base ModelPrice so the official
// Vertex anchors stay exact: 1K $0.034 (x1) / 2K $0.051 (/0.034 = 1.5) /
// 4K $0.114 (/0.034 ≈ 3.352941). Kept as division constants, not rounded
// decimals, so the anchors do not drift.
const (
	nanoBanana21TwoKTierRatio  = 0.051 / 0.034
	nanoBanana21FourKTierRatio = 0.114 / 0.034
)

func isNanoBanana21ImageName(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), nanoBanana21ImageModelName)
}

// IsNanoBanana21ImageModel reports whether the request targets nano-banana-2-1.
func IsNanoBanana21ImageModel(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	return isNanoBanana21ImageName(info.OriginModelName) || isNanoBanana21ImageName(info.GetUpstreamModelName())
}

// nanoBanana21CanonicalResolution normalises a validated resolution to the exact
// casing upstreams expect. An empty value is the gateway's explicit 2K default,
// which offsets APIMart's 1K default versus EvoLink's 2K default.
func nanoBanana21CanonicalResolution(resolution string) string {
	switch strings.ToLower(strings.TrimSpace(resolution)) {
	case "1k":
		return "1K"
	case "4k":
		return "4K"
	default:
		return "2K"
	}
}

// nanoBanana21RequestedResolution returns the resolution carried by the request
// (the typed field, which validation reads), or "" when omitted so billing and
// body building both fall back to the documented 2K default.
func nanoBanana21RequestedResolution(c *gin.Context) string {
	return taskRequestResolution(c)
}

// nanoBanana21ResolutionRatio maps a resolution tier onto the multiplier applied
// to the 1K base ModelPrice. Omitted resolution bills the 2K default.
func nanoBanana21ResolutionRatio(resolution string) float64 {
	switch strings.ToLower(strings.TrimSpace(resolution)) {
	case "1k":
		return 1
	case "4k":
		return nanoBanana21FourKTierRatio
	default:
		return nanoBanana21TwoKTierRatio
	}
}

// nanoBanana21SupportedSizes is the aspect-ratio surface the MVP accepts: auto
// or one of the 14 Gemini ratios. Pixel/aspect forms outside this set are
// rejected until phase two parses them.
var nanoBanana21SupportedSizes = map[string]struct{}{
	"auto": {}, "1:1": {}, "2:3": {}, "3:2": {}, "3:4": {}, "4:3": {}, "4:5": {},
	"5:4": {}, "9:16": {}, "16:9": {}, "21:9": {}, "1:4": {}, "4:1": {}, "1:8": {}, "8:1": {},
}

// nanoBanana21SupportedResolutions is the only resolution set the MVP accepts.
var nanoBanana21SupportedResolutions = map[string]struct{}{
	"1k": {}, "2k": {}, "4k": {},
}

// validateNanoBanana21ImageRequest enforces the MVP surface for nano-banana-2-1:
// text-to-image only (no reference images / layer decomposition), exactly one
// image per request, an optional resolution of 1K/2K/4K, and an optional size of
// auto or a supported aspect ratio. Every rejection is a readable 400 so an
// unsupported request can never reach the upstream or a billing path.
func validateNanoBanana21ImageRequest(c *gin.Context, info *relaycommon.RelayInfo, req relaycommon.TaskSubmitReq) *dto.TaskError {
	var raw map[string]any
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	if taskErr := validateTextToImageMVPSurface(raw, req, nanoBanana21ImageModelName); taskErr != nil {
		return taskErr
	}
	for _, m := range mvpPassthroughMaps(raw) {
		if enabled, ok := m["official_fallback"].(bool); ok && enabled {
			return service.TaskErrorWrapperLocal(fmt.Errorf("%s does not support official_fallback: the Ext route is fixed per-image price only", nanoBanana21ImageModelName), "invalid_request", http.StatusBadRequest)
		}
		if modelParams, ok := m["model_params"]; ok && modelParams != nil {
			return service.TaskErrorWrapperLocal(fmt.Errorf("%s does not support model_params (web_search/image_search/thinking_level): the MVP is fixed per-image billing only", nanoBanana21ImageModelName), "invalid_request", http.StatusBadRequest)
		}
	}
	resolution := strings.TrimSpace(req.Resolution)
	if resolution == "" {
		resolution, _ = raw["resolution"].(string)
		resolution = strings.TrimSpace(resolution)
	}
	if resolution != "" {
		if _, ok := nanoBanana21SupportedResolutions[strings.ToLower(resolution)]; !ok {
			return service.TaskErrorWrapperLocal(fmt.Errorf("nano-banana-2-1 resolution must be one of 1K, 2K, 4K"), "invalid_request", http.StatusBadRequest)
		}
	}
	size := strings.TrimSpace(req.Size)
	if size == "" {
		size, _ = raw["size"].(string)
		size = strings.TrimSpace(size)
	}
	if size != "" {
		if _, ok := nanoBanana21SupportedSizes[strings.ToLower(size)]; !ok {
			return service.TaskErrorWrapperLocal(fmt.Errorf("nano-banana-2-1 size must be auto or a supported aspect ratio"), "invalid_request", http.StatusBadRequest)
		}
	}
	if info != nil && info.TaskRelayInfo != nil {
		info.Action = constant.TaskActionGenerate
	}
	c.Set("task_request", req)
	return nil
}

// IsEvoLinkGPTImageModel identifies the exact upstream models whose reference
// requests use the image_urls generation contract, including on an edit action.
// Callers selecting a channel must check its type and mapped upstream model.
func IsEvoLinkGPTImageModel(modelName string) bool {
	switch strings.ToLower(strings.TrimSpace(modelName)) {
	case "gpt-image-2.5-flare", "gpt-image-2.5-sunburst":
		return true
	default:
		return false
	}
}

// gpt-image-2.6 standard per-image contract limits:
// 1K/2K/4K resolution tiers, 10 aspect ratios + auto (no pixel sizes),
// up to 16 reference images (20971520 bytes / 20 MiB each), n=1,
// static output formats png/jpeg/webp, version flare/sunburst.
const (
	gptImage26ImageModelName    = modelcontracts.GPTImage26Model
	gptImage26ExtUpstreamModel  = modelcontracts.GPTImage26ExtModel
	gptImage26FlareModelName    = modelcontracts.GPTImage26FlareModel
	gptImage26SunburstModelName = modelcontracts.GPTImage26SunburstModel
	gptImage26MaxReferences     = 16
	gptImage26MaxReferenceBytes = 20 * 1024 * 1024 // 20971520 bytes (20 MiB)
	gptImage26MaxPromptChars    = 32000
	ctxKeyGPTImage26Params      = "gpt_image_26_params"
)

type gptImage26Params struct {
	Prompt             string
	Version            string
	ExplicitVersion    bool
	Resolution         string
	ExplicitResolution bool
	Size               string
	ExplicitSize       bool
	Quality            string
	Complexity         string
	OutputFormat       string
	ImageURLs          []string
}

var (
	gptImage26SupportedVersions = map[string]struct{}{
		"flare": {}, "sunburst": {},
	}
	gptImage26SupportedResolutions = map[string]struct{}{
		"1k": {}, "2k": {}, "4k": {},
	}
	gptImage26SupportedSizes = map[string]struct{}{
		"auto": {}, "1:1": {}, "3:2": {}, "2:3": {}, "4:3": {}, "3:4": {},
		"5:4": {}, "4:5": {}, "16:9": {}, "9:16": {}, "21:9": {},
	}
	gptImage26SupportedQualities = map[string]struct{}{
		"auto": {}, "low": {}, "medium": {}, "high": {}, "xhigh": {}, "max": {},
	}
	gptImage26SupportedComplexities = map[string]struct{}{
		"low": {}, "medium": {}, "high": {},
	}
	gptImage26SupportedOutputFormats = map[string]string{
		"png":  "png",
		"jpeg": "jpeg",
		"jpg":  "jpeg",
		"webp": "webp",
	}
	gptImage26SplitPixelSizes = map[string]map[string]string{
		"1k": {
			"auto": "1024x1024",
			"1:1":  "1024x1024",
			"4:3":  "1152x896",
			"3:4":  "896x1152",
			"16:9": "1536x864",
			"9:16": "864x1536",
			"3:2":  "1536x1024",
			"2:3":  "1024x1536",
			"5:4":  "1280x1024",
			"4:5":  "1024x1280",
			"21:9": "1792x768",
		},
		"2k": {
			"auto": "2048x2048",
			"1:1":  "2048x2048",
			"4:3":  "2048x1536",
			"3:4":  "1536x2048",
			"16:9": "2048x1152",
			"9:16": "1152x2048",
			"3:2":  "2048x1360",
			"2:3":  "1360x2048",
			"5:4":  "2560x2048",
			"4:5":  "2048x2560",
			"21:9": "2048x880",
		},
		"4k": {
			"auto": "3840x3840",
			"1:1":  "3840x3840",
			"4:3":  "3840x2880",
			"3:4":  "2880x3840",
			"16:9": "3840x2160",
			"9:16": "2160x3840",
			"3:2":  "3840x2560",
			"2:3":  "2560x3840",
			"5:4":  "3840x3072",
			"4:5":  "3072x3840",
			"21:9": "3840x1648",
		},
	}
	gptImage26SplitPixelSizes4K4096 = map[string]string{
		"auto": "4096x4096",
		"1:1":  "4096x4096",
		"4:3":  "4096x3072",
		"3:4":  "3072x4096",
		"16:9": "4096x2304",
		"9:16": "2304x4096",
		"3:2":  "4096x2730",
		"2:3":  "2730x4096",
		"5:4":  "4096x3276",
		"4:5":  "3276x4096",
		"21:9": "4096x1756",
	}
	gptImage26ReferenceAliases = []string{
		"image_urls", "images", "image", "image_url", "input_reference", "input_image", "input_images",
	}
)

func isGPTImage26ImageName(name string) bool {
	return modelcontracts.IsGPTImage26FamilyModel(name)
}

// IsGPTImage26Model reports whether the request targets the GPT Image 2.6 family.
func IsGPTImage26Model(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	return isGPTImage26ImageName(info.OriginModelName) || isGPTImage26ImageName(info.GetUpstreamModelName())
}

func collectGPTImage26References(raw map[string]any) ([]string, error) {
	return collectValidatedImageReferences(raw, gptImage26ImageModelName, gptImage26MaxReferenceBytes)
}

func collectValidatedImageReferences(raw map[string]any, modelLabel string, maxBytesEach int) ([]string, error) {
	var refs []string
	var appendValue func(value any) error
	appendValue = func(value any) error {
		switch typed := value.(type) {
		case string:
			trimmed := strings.TrimSpace(typed)
			if trimmed == "" {
				return fmt.Errorf("image references must contain valid HTTP(S) or PNG/JPEG/WebP Base64 Data URLs")
			}
			refs = append(refs, trimmed)
			return nil
		case []any:
			for _, item := range typed {
				if err := appendValue(item); err != nil {
					return err
				}
			}
			return nil
		case []string:
			for _, item := range typed {
				if err := appendValue(item); err != nil {
					return err
				}
			}
			return nil
		case map[string]any:
			for _, key := range []string{"url", "image_url"} {
				if rawURL, ok := typed[key].(string); ok && strings.TrimSpace(rawURL) != "" {
					refs = append(refs, strings.TrimSpace(rawURL))
					return nil
				}
			}
			return fmt.Errorf("image references must contain valid HTTP(S) or PNG/JPEG/WebP Base64 Data URLs")
		default:
			return fmt.Errorf("image references must contain valid HTTP(S) or PNG/JPEG/WebP Base64 Data URLs")
		}
	}
	for _, m := range mvpPassthroughMaps(raw) {
		for _, key := range gptImage26ReferenceAliases {
			if value, exists := m[key]; exists && value != nil {
				if err := appendValue(value); err != nil {
					return nil, err
				}
			}
		}
	}
	allowedDataMIME := map[string]struct{}{
		"image/jpeg": {},
		"image/jpg":  {},
		"image/png":  {},
		"image/webp": {},
	}
	for _, ref := range refs {
		lower := strings.ToLower(ref)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			target, parseErr := url.Parse(ref)
			if parseErr != nil || target.Hostname() == "" || target.User != nil {
				return nil, fmt.Errorf("image references must contain valid HTTP(S) or PNG/JPEG/WebP Base64 Data URLs")
			}
			continue
		}
		if strings.HasPrefix(lower, "data:") {
			header, payload, ok := strings.Cut(ref, ",")
			if !ok || strings.TrimSpace(payload) == "" {
				return nil, fmt.Errorf("image references must contain valid PNG, JPEG, or WebP Base64 Data URLs")
			}
			lowerHeader := strings.ToLower(strings.TrimSpace(header))
			mime, isBase64 := strings.CutSuffix(lowerHeader, ";base64")
			mime = strings.TrimSpace(strings.TrimPrefix(mime, "data:"))
			if !isBase64 {
				return nil, fmt.Errorf("image references must contain valid PNG, JPEG, or WebP Base64 Data URLs")
			}
			if _, ok := allowedDataMIME[mime]; !ok {
				return nil, fmt.Errorf("%s reference images support only PNG, JPEG, and WebP", modelLabel)
			}
			if base64.StdEncoding.DecodedLen(len(payload)) > maxBytesEach+2 {
				return nil, fmt.Errorf("%s reference image exceeds %d MiB limit", modelLabel, maxBytesEach/(1024*1024))
			}
			decoded, err := base64.StdEncoding.DecodeString(payload)
			if err != nil || len(decoded) == 0 {
				return nil, fmt.Errorf("image references must contain valid PNG, JPEG, or WebP Base64 Data URLs")
			}
			if len(decoded) > maxBytesEach {
				return nil, fmt.Errorf("%s reference image exceeds %d MiB limit", modelLabel, maxBytesEach/(1024*1024))
			}
			continue
		}
		return nil, fmt.Errorf("image references must contain valid HTTP(S) or PNG/JPEG/WebP Base64 Data URLs")
	}
	return refs, nil
}

func parseGPTImage26Params(raw map[string]any, info *relaycommon.RelayInfo, req relaycommon.TaskSubmitReq) (gptImage26Params, error) {
	if raw == nil {
		return gptImage26Params{}, fmt.Errorf("request body must be a JSON object")
	}
	overridden, err := applyTaskParamOverride(raw, info)
	if err != nil {
		return gptImage26Params{}, err
	}
	raw = overridden
	prompt, ok := raw["prompt"].(string)
	if !ok {
		prompt = req.Prompt
	}
	if strings.TrimSpace(prompt) == "" {
		return gptImage26Params{}, fmt.Errorf("prompt is required")
	}
	if !utf8.ValidString(prompt) || utf8.RuneCountInString(prompt) > gptImage26MaxPromptChars {
		return gptImage26Params{}, fmt.Errorf("prompt must contain at most 32000 Unicode characters")
	}

	for _, m := range mvpPassthroughMaps(raw) {
		if value, exists := m["n"]; exists && value != nil {
			n, isNumber := value.(float64)
			if !isNumber || n != 1 {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 requires n=1")
			}
		}
		for _, dimKey := range []string{"width", "height"} {
			if value, exists := m[dimKey]; exists && value != nil {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 does not support width/height; use size or aspect_ratio with a supported ratio")
			}
		}
		for _, markupKey := range []string{"markup", "markup_url"} {
			if value, exists := m[markupKey]; exists && value != nil {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 does not support markup editing on this route")
			}
		}
		for _, maskKey := range []string{"mask", "mask_url"} {
			if value, exists := m[maskKey]; exists && value != nil {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 does not support mask editing on this route")
			}
		}
		if value, exists := m["svg"]; exists && value != nil {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 does not support SVG output on this route")
		}
		for _, gifKey := range []string{"frame_count", "frame_duration_ms"} {
			if value, exists := m[gifKey]; exists && value != nil {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 does not support GIF animation parameters on this route")
			}
		}
		if enabled, ok := m["official_fallback"].(bool); ok && enabled {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 does not support official_fallback on this fixed per-image route")
		}
		if enabled, ok := m["layer_decomposition"].(bool); ok && enabled {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 does not support layer_decomposition")
		}
		if value, exists := m["model_params"]; exists && value != nil {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 does not support model_params on this route")
		}
		if value, exists := m["background"]; exists && value != nil {
			bg, isStr := value.(string)
			if !isStr {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 background must be opaque or auto")
			}
			bg = strings.ToLower(strings.TrimSpace(bg))
			if bg == "transparent" {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 does not support transparent backgrounds on this route")
			}
			if bg != "" && bg != "opaque" && bg != "auto" {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 background must be opaque or auto")
			}
		}
	}

	fixedVer := ""
	if info != nil {
		fixedVer = modelcontracts.GPTImage26FixedVersion(info.OriginModelName)
	}
	version := "flare"
	explicitVersion := false
	if fixedVer != "" {
		version = fixedVer
	}
	if value, exists := raw["version"]; exists && value != nil {
		rawVer, ok := value.(string)
		if !ok {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 version must be flare or sunburst")
		}
		ver := strings.ToLower(strings.TrimSpace(rawVer))
		if ver != "" {
			if _, ok := gptImage26SupportedVersions[ver]; !ok {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 version must be flare or sunburst")
			}
			if fixedVer != "" && ver != fixedVer {
				return gptImage26Params{}, fmt.Errorf("%s does not accept version %q", strings.TrimSpace(info.OriginModelName), rawVer)
			}
			version = ver
			explicitVersion = true
		}
	}

	resolution := "1k"
	explicitResolution := false
	rawResValue, hasRawRes := raw["resolution"]
	if hasRawRes && rawResValue != nil {
		rawRes, ok := rawResValue.(string)
		if !ok {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 resolution must be one of 1k, 2k, 4k")
		}
		res := strings.ToLower(strings.TrimSpace(rawRes))
		if res != "" {
			if _, ok := gptImage26SupportedResolutions[res]; !ok {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 resolution must be one of 1k, 2k, 4k")
			}
			resolution = res
			explicitResolution = true
		}
	} else if trimmed := strings.TrimSpace(req.Resolution); trimmed != "" {
		res := strings.ToLower(trimmed)
		if _, ok := gptImage26SupportedResolutions[res]; !ok {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 resolution must be one of 1k, 2k, 4k")
		}
		resolution = res
		explicitResolution = true
	}

	var sizeParts [2]string
	for idx, key := range []string{"size", "aspect_ratio"} {
		value, exists := raw[key]
		if !exists || value == nil {
			continue
		}
		rawSize, ok := value.(string)
		if !ok {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 size/aspect_ratio must be auto or one of the 10 supported aspect ratios")
		}
		norm := strings.ToLower(strings.TrimSpace(rawSize))
		if norm == "" {
			continue
		}
		if _, ok := gptImage26SupportedSizes[norm]; !ok {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 size/aspect_ratio must be auto or one of the 10 supported aspect ratios")
		}
		sizeParts[idx] = norm
	}
	if sizeParts[0] == "" && strings.TrimSpace(req.Size) != "" {
		norm := strings.ToLower(strings.TrimSpace(req.Size))
		if _, ok := gptImage26SupportedSizes[norm]; !ok {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 size/aspect_ratio must be auto or one of the 10 supported aspect ratios")
		}
		sizeParts[0] = norm
	}
	if sizeParts[0] != "" && sizeParts[1] != "" && sizeParts[0] != sizeParts[1] {
		return gptImage26Params{}, fmt.Errorf("size and aspect_ratio must match when both are provided")
	}
	size := sizeParts[0]
	if size == "" {
		size = sizeParts[1]
	}
	explicitSize := size != ""
	if size == "" {
		size = "auto"
	}

	quality := ""
	if value, exists := raw["quality"]; exists && value != nil {
		rawQ, ok := value.(string)
		if !ok {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 quality must be one of auto, low, medium, high, xhigh, max")
		}
		q := strings.ToLower(strings.TrimSpace(rawQ))
		if q != "" {
			if _, ok := gptImage26SupportedQualities[q]; !ok {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 quality must be one of auto, low, medium, high, xhigh, max")
			}
			quality = q
		}
	}

	complexity := ""
	if value, exists := raw["complexity"]; exists && value != nil {
		rawComp, ok := value.(string)
		if !ok {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 complexity must be one of low, medium, high")
		}
		comp := strings.ToLower(strings.TrimSpace(rawComp))
		if comp != "" {
			if _, ok := gptImage26SupportedComplexities[comp]; !ok {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 complexity must be one of low, medium, high")
			}
			complexity = comp
		}
	}

	outputFormat := ""
	if value, exists := raw["output_format"]; exists && value != nil {
		rawFmt, ok := value.(string)
		if !ok {
			return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 output_format must be one of png, jpeg, webp")
		}
		f := strings.ToLower(strings.TrimSpace(rawFmt))
		if f != "" {
			canonicalFmt, ok := gptImage26SupportedOutputFormats[f]
			if !ok {
				return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 output_format must be one of png, jpeg, webp")
			}
			outputFormat = canonicalFmt
		}
	}

	refs, err := collectGPTImage26References(raw)
	if err != nil {
		return gptImage26Params{}, err
	}
	if len(refs) == 0 && len(raw) == 0 {
		refs = referenceImageURLs(req)
	}
	if len(refs) > gptImage26MaxReferences {
		return gptImage26Params{}, fmt.Errorf("gpt-image-2.6 supports at most 16 reference images")
	}

	return gptImage26Params{
		Prompt:             prompt,
		Version:            version,
		ExplicitVersion:    explicitVersion,
		Resolution:         resolution,
		ExplicitResolution: explicitResolution,
		Size:               size,
		ExplicitSize:       explicitSize,
		Quality:            quality,
		Complexity:         complexity,
		OutputFormat:       outputFormat,
		ImageURLs:          refs,
	}, nil
}

func resolveGPTImage26Params(c *gin.Context, info *relaycommon.RelayInfo) (gptImage26Params, error) {
	if c != nil {
		if cached, exists := c.Get(ctxKeyGPTImage26Params); exists {
			if p, ok := cached.(gptImage26Params); ok {
				return p, nil
			}
		}
	}
	if c == nil || c.Request == nil {
		return gptImage26Params{}, fmt.Errorf("request body must be a JSON object")
	}
	var raw map[string]any
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil || raw == nil {
		if err == nil {
			err = fmt.Errorf("request body must be a JSON object")
		}
		return gptImage26Params{}, err
	}
	req, _ := relaycommon.GetTaskRequest(c)
	return parseGPTImage26Params(raw, info, req)
}

func validateGPTImage26ImageRequest(c *gin.Context, info *relaycommon.RelayInfo, req relaycommon.TaskSubmitReq) *dto.TaskError {
	var raw map[string]any
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil || raw == nil {
		if err == nil {
			err = fmt.Errorf("request body must be a JSON object")
		}
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	params, err := parseGPTImage26Params(raw, info, req)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	if isImageEditRequestPath(c) && len(params.ImageURLs) == 0 {
		return service.TaskErrorWrapperLocal(fmt.Errorf("images or image_urls is required for image edit"), "invalid_request", http.StatusBadRequest)
	}
	if info != nil && info.TaskRelayInfo != nil {
		if isImageEditRequestPath(c) {
			info.Action = constant.TaskActionImageEdit
		} else if len(params.ImageURLs) > 0 {
			info.Action = constant.TaskActionImageToImage
		} else {
			info.Action = constant.TaskActionTextToImage
		}
		info.HasReferenceImages = len(params.ImageURLs) > 0
	}

	billingModel := ""
	var requestHeaders map[string]string
	if info != nil {
		billingModel = info.OriginModelName
		requestHeaders = maps.Clone(info.RequestHeaders)
	}
	billingBody, err := common.Marshal(map[string]any{
		"model":         billingModel,
		"version":       params.Version,
		"resolution":    strings.ToUpper(params.Resolution),
		"size":          params.Size,
		"quality":       params.Quality,
		"complexity":    params.Complexity,
		"output_format": params.OutputFormat,
		"n":             1,
	})
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	imageCount := 1
	if info != nil {
		info.BillingRequestInput = &billingexpr.RequestInput{
			Body:       billingBody,
			Headers:    requestHeaders,
			ImageCount: &imageCount,
		}
	}

	c.Set(ctxKeyGPTImage26Params, params)
	c.Set("task_request", req)
	return nil
}

func gptImage26UsesOpenAIJSONEdits(modelName string) bool {
	spec, err := modelcontracts.ParseGPTImage26Mapping(modelName)
	return err == nil && spec.Edits == "openai_json"
}

func resolveGPTImage26VariantModel(modelName, version, resolution string) (resolved string, dedicatedLowTier bool, openaiJSONEdits bool, err error) {
	spec, err := modelcontracts.ParseGPTImage26Mapping(modelName)
	if err != nil {
		return "", false, false, err
	}
	openaiJSONEdits = spec.Edits == "openai_json"
	ver := strings.ToLower(strings.TrimSpace(version))
	res := strings.ToLower(strings.TrimSpace(resolution))
	if lowTmpl, hdTmpl, hasSplit := strings.Cut(spec.Template, "|"); hasSplit {
		lowTmpl = strings.TrimSpace(lowTmpl)
		hdTmpl = strings.TrimSpace(hdTmpl)
		if lowTmpl == "" || hdTmpl == "" || strings.Contains(hdTmpl, "|") {
			return "", false, false, fmt.Errorf("invalid gpt-image-2.6 split upstream model template")
		}
		if res == "1k" {
			dedicatedLowTier = !strings.Contains(lowTmpl, "{version}")
			resolved = strings.ReplaceAll(lowTmpl, "{version}", ver)
		} else {
			resolved = strings.ReplaceAll(hdTmpl, "{version}", ver)
		}
	} else {
		resolved = strings.ReplaceAll(spec.Template, "{version}", ver)
	}
	if resolved == "" || strings.ContainsAny(resolved, "{}|#") {
		return "", false, false, fmt.Errorf("invalid resolved gpt-image-2.6 upstream model")
	}
	return resolved, dedicatedLowTier, openaiJSONEdits, nil
}

var (
	gptImage26FetchReferenceImage = fetchGPTImage26ReferenceImage
	gptImage26DownloadRequest     = service.DoDownloadRequest
)

func normalizeGPTImage26ReferenceMIME(rawMIME string, data []byte) (string, error) {
	mimeType := strings.ToLower(strings.TrimSpace(rawMIME))
	if base, _, hasParams := strings.Cut(mimeType, ";"); hasParams {
		mimeType = strings.TrimSpace(base)
	}
	if mimeType == "" || mimeType == "application/octet-stream" {
		mimeType = strings.ToLower(strings.TrimSpace(http.DetectContentType(data)))
		if base, _, hasParams := strings.Cut(mimeType, ";"); hasParams {
			mimeType = strings.TrimSpace(base)
		}
	}
	if mimeType == "image/jpg" {
		mimeType = "image/jpeg"
	}
	switch mimeType {
	case "image/png", "image/jpeg", "image/webp":
		return mimeType, nil
	default:
		return "", fmt.Errorf("reference image content type %q is not a supported image (png, jpeg, webp)", mimeType)
	}
}

func gptImage26ImageExtension(mimeType string) string {
	switch mimeType {
	case "image/png":
		return "png"
	case "image/jpeg":
		return "jpg"
	case "image/webp":
		return "webp"
	default:
		return "png"
	}
}

func fetchGPTImage26ReferenceImage(rawURL string, maxBytes int64) ([]byte, string, error) {
	resp, err := gptImage26DownloadRequest(rawURL, "gpt_image_26_multipart_edit")
	if err != nil {
		return nil, "", fmt.Errorf("failed to download reference image: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("failed to download reference image: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return nil, "", fmt.Errorf("reference image size %d exceeds maximum allowed size of %d bytes", resp.ContentLength, maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("failed to read reference image data: %w", err)
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("reference image is empty")
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fmt.Errorf("reference image exceeds maximum allowed size of %d bytes", maxBytes)
	}
	mimeType, err := normalizeGPTImage26ReferenceMIME(resp.Header.Get("Content-Type"), data)
	if err != nil {
		return nil, "", err
	}
	return data, mimeType, nil
}

func loadGPTImage26ReferenceImage(ref string) ([]byte, string, error) {
	trimmed := strings.TrimSpace(ref)
	if trimmed == "" {
		return nil, "", fmt.Errorf("reference image URL is empty")
	}
	maxBytes := int64(gptImage26MaxReferenceBytes)
	if strings.HasPrefix(strings.ToLower(trimmed), "data:") {
		header, payload, ok := strings.Cut(trimmed, ",")
		if !ok {
			return nil, "", fmt.Errorf("invalid data URL reference image")
		}
		meta := header[len("data:"):]
		declaredMIME, rest, _ := strings.Cut(meta, ";")
		isBase64 := false
		for part := range strings.SplitSeq(rest, ";") {
			if strings.EqualFold(strings.TrimSpace(part), "base64") {
				isBase64 = true
				break
			}
		}
		if !isBase64 {
			return nil, "", fmt.Errorf("data URL reference image must use base64 encoding")
		}
		payload = strings.TrimSpace(payload)
		// Allow up to 2 base64 padding bytes before exact post-decode check.
		if int64(base64.StdEncoding.DecodedLen(len(payload))) > maxBytes+2 {
			return nil, "", fmt.Errorf("reference image exceeds maximum allowed size of %d bytes", maxBytes)
		}
		data, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return nil, "", fmt.Errorf("invalid base64 reference image: %w", err)
		}
		if len(data) == 0 {
			return nil, "", fmt.Errorf("reference image is empty")
		}
		if int64(len(data)) > maxBytes {
			return nil, "", fmt.Errorf("reference image exceeds maximum allowed size of %d bytes", maxBytes)
		}
		mimeType, err := normalizeGPTImage26ReferenceMIME(declaredMIME, data)
		if err != nil {
			return nil, "", err
		}
		return data, mimeType, nil
	}
	return gptImage26FetchReferenceImage(trimmed, maxBytes)
}

func prepareGPTImage26ParamsAndCapability(c *gin.Context, info *relaycommon.RelayInfo, modelName string, raw map[string]any) (gptImage26Params, string, modelcontracts.GPTImage26MappingSpec, kitdto.ImageModelCapability, bool, error) {
	var params gptImage26Params
	if c != nil {
		if cached, exists := c.Get(ctxKeyGPTImage26Params); exists {
			if p, ok := cached.(gptImage26Params); ok {
				params = p
			}
		}
	}
	if params.Prompt == "" {
		var req relaycommon.TaskSubmitReq
		if c != nil {
			req, _ = relaycommon.GetTaskRequest(c)
		}
		parsed, err := parseGPTImage26Params(raw, info, req)
		if err != nil {
			return gptImage26Params{}, "", modelcontracts.GPTImage26MappingSpec{}, kitdto.ImageModelCapability{}, false, err
		}
		params = parsed
	}
	if info != nil && info.TaskRelayInfo != nil {
		info.HasReferenceImages = len(params.ImageURLs) > 0
	}
	if strings.TrimSpace(modelName) == "" {
		if info != nil {
			modelName = strings.TrimSpace(info.GetUpstreamModelName())
		}
		if modelName == "" {
			modelName = gptImage26ImageModelName
		}
	}
	cap, hasCap := lookupChannelImageCapability(info)
	if hasCap {
		op := modelcontracts.ImageRouteIntent{
			Model:          info.OriginModelName,
			Operation:      kitdto.ImageOpTextToImage,
			Quality:        strings.ToLower(strings.TrimSpace(params.Quality)),
			Complexity:     strings.ToLower(strings.TrimSpace(params.Complexity)),
			OutputFormat:   strings.ToLower(strings.TrimSpace(params.OutputFormat)),
			Count:          1,
			HasSize:        params.ExplicitSize,
			HasResolution:  params.ExplicitResolution,
			HasVersion:     params.ExplicitVersion,
			ReferenceCount: len(params.ImageURLs),
		}
		if params.ExplicitVersion {
			op.Version = params.Version
		}
		if params.ExplicitResolution {
			op.Resolution = strings.ToLower(strings.TrimSpace(params.Resolution))
		}
		if params.ExplicitSize {
			op.AspectRatio = strings.ToLower(strings.TrimSpace(params.Size))
		}
		if raw != nil {
			if seedVal, exists := raw["seed"]; exists && seedVal != nil {
				op.HasSeed = true
			}
		}
		if len(params.ImageURLs) > 0 {
			op.Operation = kitdto.ImageOpImageToImage
		}
		if !modelcontracts.ImageCapabilityAllows(cap, &op) {
			return gptImage26Params{}, "", modelcontracts.GPTImage26MappingSpec{}, kitdto.ImageModelCapability{}, false, fmt.Errorf("image channel does not accept requested operation or parameters")
		}
	}
	spec, err := modelcontracts.ParseGPTImage26Mapping(modelName)
	if err != nil {
		return gptImage26Params{}, "", modelcontracts.GPTImage26MappingSpec{}, kitdto.ImageModelCapability{}, false, err
	}
	if !hasCap {
		intent := &modelcontracts.GPTImage26RouteIntent{
			Version:       params.Version,
			Resolution:    params.Resolution,
			HasReferences: len(params.ImageURLs) > 0,
		}
		if !spec.Allows(intent) {
			if len(params.ImageURLs) > 0 && spec.Edits == "none" {
				return gptImage26Params{}, "", modelcontracts.GPTImage26MappingSpec{}, kitdto.ImageModelCapability{}, false, fmt.Errorf("upstream mapping does not support reference image edits")
			}
			return gptImage26Params{}, "", modelcontracts.GPTImage26MappingSpec{}, kitdto.ImageModelCapability{}, false, fmt.Errorf("upstream mapping does not accept requested variant or resolution")
		}
	}
	return params, modelName, spec, cap, hasCap, nil
}

func resolveGPTImage26WireSizeAndResolution(spec modelcontracts.GPTImage26MappingSpec, cap kitdto.ImageModelCapability, hasCap, dedicatedLowTier bool, params gptImage26Params) (wireSize string, wireResolution string, err error) {
	sizeMode := spec.SizeMode
	size4K := spec.Size4K
	if hasCap && cap.SizeMode != "" {
		sizeMode = cap.SizeMode
		size4K = cap.Size4K
	}
	res := strings.ToLower(strings.TrimSpace(params.Resolution))
	size := strings.ToLower(strings.TrimSpace(params.Size))
	if dedicatedLowTier || sizeMode == kitdto.ImageSizeModeRatio {
		if dedicatedLowTier {
			return params.Size, "1k", nil
		}
		return params.Size, res, nil
	}
	pixelSize := gptImage26SplitPixelSizes[res][size]
	if res == "4k" && size4K == "4096" {
		pixelSize = gptImage26SplitPixelSizes4K4096[size]
	}
	if pixelSize == "" {
		return "", "", fmt.Errorf("gpt-image-2.6 unsupported resolution %q and size %q", params.Resolution, params.Size)
	}
	return pixelSize, "", nil
}

func buildGPTImage26RequestBody(c *gin.Context, info *relaycommon.RelayInfo, modelName string, raw map[string]any) (io.Reader, error) {
	cap, hasCap := lookupChannelImageCapability(info)
	if hasCap && cap.EditsProtocol == kitdto.ImageEditsProtocolOpenAIMultipart {
		params, resolvedModelName, spec, validatedCap, validatedHasCap, err := prepareGPTImage26ParamsAndCapability(c, info, modelName, raw)
		if err != nil {
			return nil, err
		}
		if len(params.ImageURLs) > 0 {
			resolved, dedicatedLowTier, _, err := resolveGPTImage26VariantModel(resolvedModelName, params.Version, params.Resolution)
			if err != nil {
				return nil, err
			}
			wireSize, wireResolution, err := resolveGPTImage26WireSizeAndResolution(spec, validatedCap, validatedHasCap, dedicatedLowTier, params)
			if err != nil {
				return nil, err
			}
			var buf bytes.Buffer
			writer := multipart.NewWriter(&buf)
			fields := [][2]string{
				{"model", resolved},
				{"prompt", params.Prompt},
				{"n", "1"},
				{"response_format", "url"},
				{"size", wireSize},
			}
			if wireResolution != "" {
				fields = append(fields, [2]string{"resolution", wireResolution})
			}
			if params.OutputFormat != "" {
				fields = append(fields, [2]string{"output_format", params.OutputFormat})
			}
			for _, field := range fields {
				if err := writer.WriteField(field[0], field[1]); err != nil {
					return nil, err
				}
			}
			for i, ref := range params.ImageURLs {
				imgBytes, mimeType, err := loadGPTImage26ReferenceImage(ref)
				if err != nil {
					return nil, err
				}
				ext := gptImage26ImageExtension(mimeType)
				h := make(textproto.MIMEHeader)
				h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="image"; filename="ref-%d.%s"`, i, ext))
				h.Set("Content-Type", mimeType)
				part, err := writer.CreatePart(h)
				if err != nil {
					return nil, err
				}
				if _, err := part.Write(imgBytes); err != nil {
					return nil, err
				}
			}
			if err := writer.Close(); err != nil {
				return nil, err
			}
			if c != nil {
				c.Set(imageTaskContentTypeKey, writer.FormDataContentType())
			}
			return bytes.NewReader(buf.Bytes()), nil
		}
	}
	newBody, err := buildGPTImage26UpstreamBody(c, info, modelName, raw)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(newBody), nil
}

func buildGPTImage26UpstreamBody(c *gin.Context, info *relaycommon.RelayInfo, modelName string, raw map[string]any) ([]byte, error) {
	params, modelName, spec, cap, hasCap, err := prepareGPTImage26ParamsAndCapability(c, info, modelName, raw)
	if err != nil {
		return nil, err
	}
	if !hasCap && spec.IsNativeExt() {
		payload := map[string]any{
			"model":      spec.Template,
			"version":    params.Version,
			"prompt":     params.Prompt,
			"resolution": params.Resolution,
			"size":       params.Size,
			"n":          1,
		}
		if params.Quality != "" {
			payload["quality"] = params.Quality
		}
		if params.Complexity != "" {
			payload["complexity"] = params.Complexity
		}
		if params.OutputFormat != "" {
			payload["output_format"] = params.OutputFormat
		}
		if len(params.ImageURLs) > 0 {
			payload["image_urls"] = params.ImageURLs
		}
		return common.Marshal(payload)
	}
	useOpenAIPayload := strings.ContainsAny(modelName, "{|#") || (hasCap && cap.SizeMode == kitdto.ImageSizeModePixel) || (hasCap && cap.EditsProtocol == kitdto.ImageEditsProtocolOpenAIJSONEdits) || (hasCap && cap.EditsProtocol == kitdto.ImageEditsProtocolOpenAIMultipart)
	if hasCap && spec.IsNativeExt() && cap.SizeMode != kitdto.ImageSizeModePixel && cap.EditsProtocol != kitdto.ImageEditsProtocolOpenAIJSONEdits && cap.EditsProtocol != kitdto.ImageEditsProtocolOpenAIMultipart {
		useOpenAIPayload = false
	}
	if useOpenAIPayload {
		resolved, dedicatedLowTier, openaiJSONEdits, err := resolveGPTImage26VariantModel(modelName, params.Version, params.Resolution)
		if err != nil {
			return nil, err
		}
		if hasCap {
			openaiJSONEdits = cap.EditsProtocol == kitdto.ImageEditsProtocolOpenAIJSONEdits
		}
		wireSize, wireResolution, err := resolveGPTImage26WireSizeAndResolution(spec, cap, hasCap, dedicatedLowTier, params)
		if err != nil {
			return nil, err
		}
		payload := map[string]any{
			"model":           resolved,
			"prompt":          params.Prompt,
			"n":               1,
			"response_format": "url",
			"size":            wireSize,
		}
		if wireResolution != "" {
			payload["resolution"] = wireResolution
		}
		if params.OutputFormat != "" {
			payload["output_format"] = params.OutputFormat
		}
		if len(params.ImageURLs) > 0 {
			if openaiJSONEdits {
				imageRefs := make([]map[string]string, len(params.ImageURLs))
				for i, ref := range params.ImageURLs {
					imageRefs[i] = map[string]string{"image_url": ref}
				}
				payload["images"] = imageRefs
			} else {
				payload["image_urls"] = params.ImageURLs
			}
		}
		return common.Marshal(payload)
	}
	payload := map[string]any{
		"model":      spec.Template,
		"version":    params.Version,
		"prompt":     params.Prompt,
		"resolution": params.Resolution,
		"size":       params.Size,
		"n":          1,
	}
	if params.Quality != "" {
		payload["quality"] = params.Quality
	}
	if params.Complexity != "" {
		payload["complexity"] = params.Complexity
	}
	if params.OutputFormat != "" {
		payload["output_format"] = params.OutputFormat
	}
	if len(params.ImageURLs) > 0 {
		payload["image_urls"] = params.ImageURLs
	}
	return common.Marshal(payload)
}

// nanoBanana3ImageModelName is the single public id for Google Gemini Nano
// Banana 3 across standard per-image and official token-settled routes.
// Shared dual-route limits enforce 1K/2K/4K/8K generation & reference editing
// (plus 2K/4K/8K batch upscale), up to 14 reference images (10 MiB each),
// application/json only, n=1 on generation/editing, and 32000-rune prompts.
const (
	nanoBanana3ImageModelName           = "nano-banana-3"
	nanoBanana3ExtUpstreamModel         = "nano-banana-3-ext"
	nanoBanana3OfficialUpstream         = "gemini-nano-banana-3"
	nanoBanana3ModeUpscale              = "upscale"
	nanoBanana3ModeLayerDecomposition   = "layer_decomposition"
	nanoBanana3DefaultLayerDecompPrompt = "Decompose this image into separate editable layers: clean background and individual foreground subject layers."
	nanoBanana3MaxReferences            = 14
	nanoBanana3MaxReferenceBytes        = 10 * 1024 * 1024 // 10485760 bytes (10 MiB)
	nanoBanana3MaxPromptChars           = 32000
	ctxKeyNanoBanana3Params             = "nano_banana_3_params"
)

type nanoBanana3Params struct {
	Mode            string // "", "upscale", or "layer_decomposition"
	Prompt          string
	Resolution      string // canonical uppercase: 1K/2K/4K/8K
	Size            string // "auto" or ratio
	Background      string // "auto", "opaque", "transparent"
	OutputFormat    string // "", "png", "jpeg"
	ThinkingLevel   string // "minimal", "medium", "high"
	MediaResolution string // "low", "medium", "high"
	ImageURLs       []string
}

var (
	nanoBanana3SupportedResolutions = map[string]string{
		"1k": "1K", "2k": "2K", "4k": "4K", "8k": "8K",
	}
	nanoBanana3UpscaleResolutions = map[string]string{
		"2k": "2K", "4k": "4K", "8k": "8K",
	}
	nanoBanana3LayerDecompResolutions = map[string]string{
		"1k": "1K", "2k": "2K",
	}
	nanoBanana3SupportedBackgrounds = map[string]struct{}{
		"auto": {}, "opaque": {}, "transparent": {},
	}
	nanoBanana3SupportedThinkingLevels = map[string]struct{}{
		"minimal": {}, "medium": {}, "high": {},
	}
	nanoBanana3SupportedMediaResolutions = map[string]struct{}{
		"low": {}, "medium": {}, "high": {},
	}
	nanoBanana3SupportedOutputFormats = map[string]string{
		"png":  "png",
		"jpeg": "jpeg",
		"jpg":  "jpeg",
	}
	nanoBanana3SupportedMimeTypes = map[string]string{
		"image/png":  "png",
		"image/jpeg": "jpeg",
	}
)

// IsNanoBanana3ModelName reports whether name refers to nano-banana-3 or its upstream aliases.
func IsNanoBanana3ModelName(name string) bool {
	return isNanoBanana3ImageName(name)
}

func isNanoBanana3ImageName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case nanoBanana3ImageModelName, nanoBanana3ExtUpstreamModel, nanoBanana3OfficialUpstream:
		return true
	default:
		return false
	}
}

// IsNanoBanana3Model reports whether the request targets nano-banana-3.
func IsNanoBanana3Model(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	return isNanoBanana3ImageName(info.OriginModelName) || isNanoBanana3ImageName(info.GetUpstreamModelName())
}

func applyTaskParamOverride(raw map[string]any, info *relaycommon.RelayInfo) (map[string]any, error) {
	if info == nil || info.ChannelMeta == nil || len(info.ParamOverride) == 0 {
		return raw, nil
	}
	encoded, err := common.Marshal(raw)
	if err != nil {
		return nil, err
	}
	overriddenBytes, err := relaycommon.ApplyParamOverrideWithRelayInfo(encoded, info)
	if err != nil {
		return nil, err
	}
	var overridden map[string]any
	if err := common.Unmarshal(overriddenBytes, &overridden); err != nil || overridden == nil {
		if err == nil {
			err = fmt.Errorf("request body must be a JSON object")
		}
		return nil, err
	}
	return overridden, nil
}

func parseNanoBanana3ModeField(m map[string]any, key string) (string, error) {
	value, exists := m[key]
	if !exists || value == nil {
		return "", nil
	}
	rawStr, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("nano-banana-3 %s must be upscale or layer_decomposition when set", key)
	}
	norm := strings.ToLower(strings.TrimSpace(rawStr))
	if norm == "" {
		return "", nil
	}
	if norm != nanoBanana3ModeUpscale && norm != nanoBanana3ModeLayerDecomposition {
		return "", fmt.Errorf("nano-banana-3 does not support %s=%q", key, norm)
	}
	return norm, nil
}

func parseNanoBanana3Params(raw map[string]any, info *relaycommon.RelayInfo, req relaycommon.TaskSubmitReq, isEditPath bool) (nanoBanana3Params, error) {
	if raw == nil {
		return nanoBanana3Params{}, fmt.Errorf("request body must be a JSON object")
	}
	overridden, err := applyTaskParamOverride(raw, info)
	if err != nil {
		return nanoBanana3Params{}, err
	}
	raw = overridden

	var taskMode, genMode string
	layerDecompRequested := false
	for _, m := range mvpPassthroughMaps(raw) {
		if value, exists := m["n"]; exists && value != nil {
			n, isNumber := value.(float64)
			if !isNumber || n != 1 {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 requires n=1")
			}
		}
		for _, dimKey := range []string{"width", "height"} {
			if value, exists := m[dimKey]; exists && value != nil {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 does not support width/height; use size or aspect_ratio")
			}
		}
		for _, maskKey := range []string{"mask", "mask_url", "markup", "markup_url"} {
			if value, exists := m[maskKey]; exists && value != nil {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 mask editing is not supported yet")
			}
		}
		for _, unsupportedKey := range []string{"svg", "frame_count", "frame_duration_ms", "model_params"} {
			if value, exists := m[unsupportedKey]; exists && value != nil {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 does not support %s on this route", unsupportedKey)
			}
		}
		if value, exists := m["layer_decomposition"]; exists && value != nil {
			enabled, ok := value.(bool)
			if !ok {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 layer_decomposition must be a boolean")
			}
			if enabled {
				layerDecompRequested = true
			}
		}
		for _, boolKey := range []string{"google_search", "google_image_search", "image_search", "official_fallback", "nsfw_check"} {
			if value, exists := m[boolKey]; exists && value != nil {
				enabled, ok := value.(bool)
				if !ok || enabled {
					return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 does not support %s=true on this route", boolKey)
				}
			}
		}
		if t, err := parseNanoBanana3ModeField(m, "task"); err != nil {
			return nanoBanana3Params{}, err
		} else if t != "" {
			taskMode = t
		}
		if g, err := parseNanoBanana3ModeField(m, "generation_type"); err != nil {
			return nanoBanana3Params{}, err
		} else if g != "" {
			genMode = g
		}
	}
	if taskMode != "" && genMode != "" && taskMode != genMode {
		return nanoBanana3Params{}, fmt.Errorf("task and generation_type must match when both are provided")
	}
	mode := taskMode
	if mode == "" {
		mode = genMode
	}
	if mode == "" {
		if op, ok := raw["operation"].(string); ok {
			switch strings.ToLower(strings.TrimSpace(op)) {
			case "image_upscale":
				mode = nanoBanana3ModeUpscale
			case nanoBanana3ModeLayerDecomposition, "image_layer_decomposition":
				mode = nanoBanana3ModeLayerDecomposition
			}
		}
	}
	if layerDecompRequested {
		if mode != "" && mode != nanoBanana3ModeLayerDecomposition {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 layer_decomposition cannot be combined with %s", mode)
		}
		mode = nanoBanana3ModeLayerDecomposition
	}
	if isEditPath && mode == nanoBanana3ModeUpscale {
		return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 upscale is only accepted on /v1/images/generations")
	}

	prompt, ok := raw["prompt"].(string)
	if !ok {
		prompt = req.Prompt
	}

	var sizeParts [2]string
	for idx, key := range []string{"size", "aspect_ratio"} {
		value, exists := raw[key]
		if !exists || value == nil {
			continue
		}
		rawSize, ok := value.(string)
		if !ok {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 %s must be auto or one of the 14 supported aspect ratios", key)
		}
		norm := strings.ToLower(strings.TrimSpace(rawSize))
		if norm == "" {
			continue
		}
		if _, ok := nanoBanana21SupportedSizes[norm]; !ok {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 %s must be auto or a supported aspect ratio", key)
		}
		sizeParts[idx] = norm
	}
	if sizeParts[0] == "" && strings.TrimSpace(req.Size) != "" {
		norm := strings.ToLower(strings.TrimSpace(req.Size))
		if _, ok := nanoBanana21SupportedSizes[norm]; !ok {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 size must be auto or a supported aspect ratio")
		}
		sizeParts[0] = norm
	}
	if sizeParts[0] != "" && sizeParts[1] != "" && sizeParts[0] != sizeParts[1] {
		return nanoBanana3Params{}, fmt.Errorf("size and aspect_ratio must match when both are provided")
	}
	size := sizeParts[0]
	if size == "" {
		size = sizeParts[1]
	}

	rawOutputFmt := ""
	if value, exists := raw["output_format"]; exists && value != nil {
		rawFmt, ok := value.(string)
		if !ok {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 output_format must be png or jpeg")
		}
		f := strings.ToLower(strings.TrimSpace(rawFmt))
		if f != "" {
			canonicalFmt, ok := nanoBanana3SupportedOutputFormats[f]
			if !ok {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 output_format must be png or jpeg")
			}
			rawOutputFmt = canonicalFmt
		}
	}
	rawMimeType := ""
	if value, exists := raw["mime_type"]; exists && value != nil {
		rawMime, ok := value.(string)
		if !ok {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 mime_type must be image/png or image/jpeg")
		}
		mt := strings.ToLower(strings.TrimSpace(rawMime))
		if mt != "" {
			canonicalMime, ok := nanoBanana3SupportedMimeTypes[mt]
			if !ok {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 mime_type must be image/png or image/jpeg")
			}
			rawMimeType = canonicalMime
		}
	}
	if rawOutputFmt != "" && rawMimeType != "" && rawOutputFmt != rawMimeType {
		return nanoBanana3Params{}, fmt.Errorf("output_format and mime_type must match when both are provided")
	}
	outputFormat := rawOutputFmt
	if outputFormat == "" {
		outputFormat = rawMimeType
	}

	rawBackground := ""
	if value, exists := raw["background"]; exists && value != nil {
		s, ok := value.(string)
		if !ok {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 background must be auto, opaque, or transparent")
		}
		bg := strings.ToLower(strings.TrimSpace(s))
		if bg != "" {
			if _, ok := nanoBanana3SupportedBackgrounds[bg]; !ok {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 background must be auto, opaque, or transparent")
			}
			rawBackground = bg
		}
	}

	rawThinking := ""
	if value, exists := raw["thinking_level"]; exists && value != nil {
		s, ok := value.(string)
		if !ok {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 thinking_level must be minimal, medium, or high")
		}
		tl := strings.ToLower(strings.TrimSpace(s))
		if tl != "" {
			if _, ok := nanoBanana3SupportedThinkingLevels[tl]; !ok {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 thinking_level must be minimal, medium, or high")
			}
			rawThinking = tl
		}
	}

	rawMediaRes := ""
	for _, m := range mvpPassthroughMaps(raw) {
		if value, exists := m["media_resolution"]; exists && value != nil {
			s, ok := value.(string)
			if !ok {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 media_resolution must be low, medium, or high")
			}
			mr := strings.ToLower(strings.TrimSpace(s))
			if mr != "" {
				if _, ok := nanoBanana3SupportedMediaResolutions[mr]; !ok {
					return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 media_resolution must be low, medium, or high")
				}
				rawMediaRes = mr
			}
		}
	}

	rawResolution := ""
	if value, exists := raw["resolution"]; exists && value != nil {
		s, ok := value.(string)
		if !ok {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 resolution must be one of 1K, 2K, 4K, 8K")
		}
		rawResolution = strings.ToLower(strings.TrimSpace(s))
	} else if trimmed := strings.TrimSpace(req.Resolution); trimmed != "" {
		rawResolution = strings.ToLower(trimmed)
	}

	refs, err := collectValidatedImageReferences(raw, nanoBanana3ImageModelName, nanoBanana3MaxReferenceBytes)
	if err != nil {
		return nanoBanana3Params{}, err
	}
	if len(refs) == 0 && len(raw) == 0 {
		refs = referenceImageURLs(req)
	}
	if len(refs) > nanoBanana3MaxReferences {
		return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 supports at most 14 reference images")
	}

	if mode == "upscale" {
		if len(refs) == 0 {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 upscale requires 1 to 14 input images")
		}
		if strings.TrimSpace(prompt) != "" {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 upscale does not accept a prompt")
		}
		if size != "" && size != "auto" {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 upscale preserves input aspect ratio and does not accept size/aspect_ratio")
		}
		if rawBackground != "" && rawBackground != "auto" {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 upscale does not accept background")
		}
		if rawThinking != "" {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 upscale does not support thinking_level")
		}
		if rawMediaRes != "" {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 upscale does not support media_resolution")
		}
		resolution := "2K"
		if rawResolution != "" {
			canonicalRes, ok := nanoBanana3UpscaleResolutions[rawResolution]
			if !ok {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 upscale resolution must be one of 2K, 4K, 8K")
			}
			resolution = canonicalRes
		}
		return nanoBanana3Params{
			Mode:         "upscale",
			Resolution:   resolution,
			OutputFormat: outputFormat,
			ImageURLs:    refs,
		}, nil
	}

	if mode == nanoBanana3ModeLayerDecomposition {
		if len(refs) != 1 {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 layer_decomposition requires exactly 1 input image")
		}
		if size != "" && size != "auto" {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 layer_decomposition preserves input aspect ratio and does not accept size/aspect_ratio")
		}
		if rawBackground != "" && rawBackground != "auto" {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 layer_decomposition does not accept background")
		}
		if rawThinking != "" {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 layer_decomposition does not support thinking_level")
		}
		if rawMediaRes != "" {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 layer_decomposition does not support media_resolution")
		}
		if outputFormat != "" && outputFormat != "png" {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 layer_decomposition requires png output_format")
		}
		resolution := "1K"
		if rawResolution != "" {
			canonicalRes, ok := nanoBanana3LayerDecompResolutions[rawResolution]
			if !ok {
				return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 layer_decomposition only supports 1K and 2K resolutions")
			}
			resolution = canonicalRes
		}
		if strings.TrimSpace(prompt) == "" {
			prompt = nanoBanana3DefaultLayerDecompPrompt
		}
		if !utf8.ValidString(prompt) || utf8.RuneCountInString(prompt) > nanoBanana3MaxPromptChars {
			return nanoBanana3Params{}, fmt.Errorf("prompt must contain at most 32000 Unicode characters")
		}
		return nanoBanana3Params{
			Mode:         nanoBanana3ModeLayerDecomposition,
			Prompt:       prompt,
			Resolution:   resolution,
			OutputFormat: outputFormat,
			ImageURLs:    refs,
		}, nil
	}

	if strings.TrimSpace(prompt) == "" {
		return nanoBanana3Params{}, fmt.Errorf("prompt is required")
	}
	if !utf8.ValidString(prompt) || utf8.RuneCountInString(prompt) > nanoBanana3MaxPromptChars {
		return nanoBanana3Params{}, fmt.Errorf("prompt must contain at most 32000 Unicode characters")
	}
	if isEditPath && len(refs) == 0 {
		return nanoBanana3Params{}, fmt.Errorf("images or image_urls is required for image edit")
	}

	resolution := "1K"
	if rawResolution != "" {
		canonicalRes, ok := nanoBanana3SupportedResolutions[rawResolution]
		if !ok {
			return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 resolution must be one of 1K, 2K, 4K, 8K")
		}
		resolution = canonicalRes
	}
	if size == "" {
		size = "auto"
	}
	background := rawBackground
	if background == "" {
		background = "auto"
	}
	if background == "transparent" && outputFormat == "jpeg" {
		return nanoBanana3Params{}, fmt.Errorf("nano-banana-3 transparent background requires png output_format")
	}
	thinking := rawThinking
	if thinking == "" {
		thinking = "medium"
	}
	mediaRes := rawMediaRes
	if mediaRes == "" && len(refs) > 0 {
		mediaRes = "high"
	}

	return nanoBanana3Params{
		Prompt:          prompt,
		Resolution:      resolution,
		Size:            size,
		Background:      background,
		OutputFormat:    outputFormat,
		ThinkingLevel:   thinking,
		MediaResolution: mediaRes,
		ImageURLs:       refs,
	}, nil
}

func resolveNanoBanana3Params(c *gin.Context, info *relaycommon.RelayInfo) (nanoBanana3Params, error) {
	if c != nil {
		if cached, exists := c.Get(ctxKeyNanoBanana3Params); exists {
			if p, ok := cached.(nanoBanana3Params); ok {
				return p, nil
			}
		}
	}
	if c == nil || c.Request == nil {
		return nanoBanana3Params{}, fmt.Errorf("request body must be a JSON object")
	}
	var raw map[string]any
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil || raw == nil {
		if err == nil {
			err = fmt.Errorf("request body must be a JSON object")
		}
		return nanoBanana3Params{}, err
	}
	req, _ := relaycommon.GetTaskRequest(c)
	return parseNanoBanana3Params(raw, info, req, isImageEditRequestPath(c))
}

func validateNanoBanana3ImageRequest(c *gin.Context, info *relaycommon.RelayInfo, req relaycommon.TaskSubmitReq) *dto.TaskError {
	var raw map[string]any
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil || raw == nil {
		if err == nil {
			err = fmt.Errorf("request body must be a JSON object")
		}
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	params, err := parseNanoBanana3Params(raw, info, req, isImageEditRequestPath(c))
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	if imageUsesGeminiPixelSize(info) && (params.Mode == nanoBanana3ModeUpscale || params.Mode == nanoBanana3ModeLayerDecomposition) {
		return service.TaskErrorWrapperLocal(fmt.Errorf("nano-banana-3 %s is not supported by this image channel", params.Mode), "invalid_request", http.StatusBadRequest)
	}
	if info != nil && info.TaskRelayInfo != nil {
		if isImageEditRequestPath(c) {
			info.Action = constant.TaskActionImageEdit
		} else {
			info.Action = constant.TaskActionGenerate
		}
	}
	if params.Mode == nanoBanana3ModeLayerDecomposition && info != nil && info.ChannelMeta != nil {
		// Layer decomposition requires the full official model endpoint; standard
		// extension endpoints drop foreground alpha layers.
		info.UpstreamModelName = nanoBanana3OfficialUpstream
		info.IsModelMapped = true
	}
	c.Set(ctxKeyNanoBanana3Params, params)
	c.Set("task_request", req)
	return nil
}

func nanoBanana3UsageFacts(c *gin.Context, info *relaycommon.RelayInfo) (map[string]any, error) {
	params, err := resolveNanoBanana3Params(c, info)
	if err != nil {
		return nil, err
	}
	if params.Mode == nanoBanana3ModeLayerDecomposition {
		return map[string]any{
			"image_count": float64(1),
			"resolution":  strings.ToUpper(params.Resolution),
			"route":       "official",
			"mode":        nanoBanana3ModeLayerDecomposition,
			"stage":       "estimate",
			"credits":     float64(0),
		}, nil
	}
	count := 1
	if params.Mode == nanoBanana3ModeUpscale {
		count = max(1, len(params.ImageURLs))
	}
	upstreamModel := ""
	if info != nil {
		upstreamModel = info.GetUpstreamModelName()
	}
	return map[string]any{
		"image_count": float64(count),
		"resolution":  strings.ToUpper(params.Resolution),
		"route":       billing_setting.NanoBanana3RouteForUpstreamModel(upstreamModel),
		"mode":        "standard",
		"stage":       "estimate",
		"credits":     float64(0),
	}, nil
}

func buildNanoBanana3UpstreamBody(c *gin.Context, info *relaycommon.RelayInfo, modelName string, raw map[string]any) ([]byte, error) {
	var params nanoBanana3Params
	hasCached := false
	if c != nil {
		if cached, exists := c.Get(ctxKeyNanoBanana3Params); exists {
			if p, ok := cached.(nanoBanana3Params); ok {
				params = p
				hasCached = true
			}
		}
	}
	if !hasCached {
		var req relaycommon.TaskSubmitReq
		if c != nil {
			req, _ = relaycommon.GetTaskRequest(c)
		}
		parsed, err := parseNanoBanana3Params(raw, info, req, isImageEditRequestPath(c))
		if err != nil {
			return nil, err
		}
		params = parsed
	}
	if strings.TrimSpace(modelName) == "" {
		if info != nil {
			modelName = strings.TrimSpace(info.GetUpstreamModelName())
		}
		if modelName == "" {
			modelName = nanoBanana3ImageModelName
		}
	}
	if params.Mode == nanoBanana3ModeLayerDecomposition {
		payload := map[string]any{
			"model":               nanoBanana3OfficialUpstream,
			"prompt":              params.Prompt,
			"image_urls":          params.ImageURLs,
			"resolution":          strings.ToUpper(params.Resolution),
			"layer_decomposition": true,
			"n":                   1,
		}
		return common.Marshal(payload)
	}
	isExt := billing_setting.NanoBanana3RouteForUpstreamModel(modelName) == "ext"
	payload := map[string]any{
		"model":      modelName,
		"resolution": strings.ToUpper(params.Resolution),
	}
	if params.Mode == "upscale" {
		payload["image_urls"] = params.ImageURLs
		if isExt {
			payload["generation_type"] = "upscale"
		} else {
			payload["task"] = "upscale"
			payload["n"] = 1
		}
		if params.OutputFormat != "" {
			payload["output_format"] = params.OutputFormat
		}
		return common.Marshal(payload)
	}
	payload["prompt"] = params.Prompt
	payload["background"] = params.Background
	payload["thinking_level"] = params.ThinkingLevel
	if isExt {
		payload["aspect_ratio"] = params.Size
	} else {
		payload["size"] = params.Size
		payload["n"] = 1
	}
	if len(params.ImageURLs) > 0 {
		payload["image_urls"] = params.ImageURLs
		payload["media_resolution"] = params.MediaResolution
	}
	if params.OutputFormat != "" {
		payload["output_format"] = params.OutputFormat
	}
	if imageUsesGeminiPixelSize(info) {
		if err := rewriteGeminiImagePixelSize(payload); err != nil {
			return nil, err
		}
	}
	return common.Marshal(payload)
}

const (
	mjV82ImageModelName     = "mj-v8-2"
	mjV82UpstreamModelName  = "midjourney-mj-v8.2"
	mjV82DefaultAspectRatio = "1:1"
	mjV82Resolution         = "1080p"
	ctxKeyMJV82Params       = "mj_v8_2_params"
)

type mjV82Params struct {
	Prompt      string
	AspectRatio string
	Resolution  string
}

var mjV82SupportedAspectRatios = map[string]struct{}{
	"1:1": {}, "16:9": {}, "9:16": {}, "4:3": {}, "3:4": {}, "21:9": {},
}

func isMJV82ImageName(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case mjV82ImageModelName, mjV82UpstreamModelName:
		return true
	default:
		return false
	}
}

// IsMJV82ImageModel reports whether the request targets mj-v8-2.
func IsMJV82ImageModel(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	return isMJV82ImageName(info.OriginModelName) || isMJV82ImageName(info.GetUpstreamModelName())
}

func parseMJV82Params(raw map[string]any, info *relaycommon.RelayInfo, req relaycommon.TaskSubmitReq) (mjV82Params, error) {
	if raw == nil {
		return mjV82Params{}, fmt.Errorf("request body must be a JSON object")
	}
	overridden, err := applyTaskParamOverride(raw, info)
	if err != nil {
		return mjV82Params{}, err
	}
	raw = overridden

	if taskErr := validateTextToImageMVPSurface(raw, req, mjV82ImageModelName); taskErr != nil {
		return mjV82Params{}, fmt.Errorf("%s", taskErr.Message)
	}
	for _, m := range mvpPassthroughMaps(raw) {
		for _, dimKey := range []string{"width", "height"} {
			if value, exists := m[dimKey]; exists && value != nil {
				return mjV82Params{}, fmt.Errorf("mj-v8-2 does not support width/height; use size or aspect_ratio")
			}
		}
		for _, blocked := range []string{"mask", "mask_url", "markup", "markup_url", "model_params", "task", "generation_type"} {
			if value, exists := m[blocked]; exists && value != nil {
				return mjV82Params{}, fmt.Errorf("mj-v8-2 does not support %s", blocked)
			}
		}
	}

	prompt := req.Prompt
	if rawPrompt, exists := raw["prompt"]; exists && rawPrompt != nil {
		s, ok := rawPrompt.(string)
		if !ok {
			return mjV82Params{}, fmt.Errorf("prompt must be a string")
		}
		prompt = s
	}
	if strings.TrimSpace(prompt) == "" {
		return mjV82Params{}, fmt.Errorf("prompt is required")
	}
	if !utf8.ValidString(prompt) {
		return mjV82Params{}, fmt.Errorf("prompt must be valid UTF-8")
	}

	var ratioParts [2]string
	for idx, key := range []string{"size", "aspect_ratio"} {
		value, exists := raw[key]
		if !exists || value == nil {
			continue
		}
		s, ok := value.(string)
		if !ok {
			return mjV82Params{}, fmt.Errorf("mj-v8-2 %s must be one of 1:1, 16:9, 9:16, 4:3, 3:4, 21:9", key)
		}
		norm := strings.TrimSpace(s)
		if norm == "" {
			continue
		}
		if _, ok := mjV82SupportedAspectRatios[norm]; !ok {
			return mjV82Params{}, fmt.Errorf("mj-v8-2 %s must be one of 1:1, 16:9, 9:16, 4:3, 3:4, 21:9", key)
		}
		ratioParts[idx] = norm
	}
	if ratioParts[0] == "" && strings.TrimSpace(req.Size) != "" {
		norm := strings.TrimSpace(req.Size)
		if _, ok := mjV82SupportedAspectRatios[norm]; !ok {
			return mjV82Params{}, fmt.Errorf("mj-v8-2 size must be one of 1:1, 16:9, 9:16, 4:3, 3:4, 21:9")
		}
		ratioParts[0] = norm
	}
	if ratioParts[0] != "" && ratioParts[1] != "" && ratioParts[0] != ratioParts[1] {
		return mjV82Params{}, fmt.Errorf("size and aspect_ratio must match when both are provided")
	}
	aspectRatio := ratioParts[0]
	if aspectRatio == "" {
		aspectRatio = ratioParts[1]
	}
	if aspectRatio == "" {
		aspectRatio = mjV82DefaultAspectRatio
	}

	rawResolution := ""
	if value, exists := raw["resolution"]; exists && value != nil {
		s, ok := value.(string)
		if !ok {
			return mjV82Params{}, fmt.Errorf("mj-v8-2 resolution must be 1080p")
		}
		rawResolution = strings.TrimSpace(s)
	} else if trimmed := strings.TrimSpace(req.Resolution); trimmed != "" {
		rawResolution = trimmed
	}
	if rawResolution != "" && !strings.EqualFold(rawResolution, mjV82Resolution) {
		return mjV82Params{}, fmt.Errorf("mj-v8-2 resolution must be 1080p")
	}

	return mjV82Params{
		Prompt:      prompt,
		AspectRatio: aspectRatio,
		Resolution:  mjV82Resolution,
	}, nil
}

func validateMJV82ImageRequest(c *gin.Context, info *relaycommon.RelayInfo, req relaycommon.TaskSubmitReq) *dto.TaskError {
	if isImageEditRequestPath(c) {
		return service.TaskErrorWrapperLocal(fmt.Errorf("mj-v8-2 currently supports text-to-image only; image edits are not supported"), "invalid_request", http.StatusBadRequest)
	}
	var raw map[string]any
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil || raw == nil {
		if err == nil {
			err = fmt.Errorf("request body must be a JSON object")
		}
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	params, err := parseMJV82Params(raw, info, req)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	if info != nil && info.TaskRelayInfo != nil {
		info.Action = constant.TaskActionGenerate
	}
	c.Set(ctxKeyMJV82Params, params)
	c.Set("task_request", req)
	return nil
}

func buildMJV82UpstreamBody(c *gin.Context, info *relaycommon.RelayInfo, modelName string, raw map[string]any) ([]byte, error) {
	var params mjV82Params
	hasCached := false
	if c != nil {
		if cached, exists := c.Get(ctxKeyMJV82Params); exists {
			if p, ok := cached.(mjV82Params); ok {
				params = p
				hasCached = true
			}
		}
	}
	if !hasCached {
		var req relaycommon.TaskSubmitReq
		if c != nil {
			req, _ = relaycommon.GetTaskRequest(c)
		}
		parsed, err := parseMJV82Params(raw, info, req)
		if err != nil {
			return nil, err
		}
		params = parsed
	}
	upstreamModel := strings.TrimSpace(modelName)
	if upstreamModel == "" && info != nil {
		upstreamModel = strings.TrimSpace(info.GetUpstreamModelName())
	}
	if upstreamModel == "" {
		upstreamModel = mjV82ImageModelName
	}
	payload := map[string]any{
		"model":        upstreamModel,
		"prompt":       params.Prompt,
		"aspect_ratio": params.AspectRatio,
		"resolution":   params.Resolution,
	}
	return common.Marshal(payload)
}

func countImageURLsInList(val any) int {
	switch list := val.(type) {
	case []any:
		count := 0
		for _, item := range list {
			switch v := item.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					count++
				}
			case map[string]any:
				itemCount := 0
				for _, k := range []string{"url", "image_url", "image"} {
					if s, ok := v[k].(string); ok && strings.TrimSpace(s) != "" {
						itemCount++
						break
					}
					if subCount := countImageURLsInList(v[k]); subCount > 0 {
						itemCount += subCount
						break
					}
				}
				count += itemCount
			}
		}
		return count
	case []string:
		count := 0
		for _, s := range list {
			if strings.TrimSpace(s) != "" {
				count++
			}
		}
		return count
	default:
		return 0
	}
}

func countImageTaskPollOutputs(respBody []byte) int {
	var envelope struct {
		Data *struct {
			Result map[string]any `json:"result"`
			Images []any          `json:"images"`
		} `json:"data"`
		Result     map[string]any `json:"result"`
		Images     []any          `json:"images"`
		Results    []any          `json:"results"`
		ResultData []any          `json:"result_data"`
	}
	if err := common.Unmarshal(respBody, &envelope); err != nil {
		return 0
	}
	var count int
	if envelope.Data != nil {
		if n := countImageURLsInList(envelope.Data.Images); n > 0 {
			count = n
		} else if envelope.Data.Result != nil {
			if n := countImageURLsInList(envelope.Data.Result["images"]); n > 0 {
				count = n
			} else if n := countImageURLsInList(envelope.Data.Result["image_urls"]); n > 0 {
				count = n
			}
		}
	} else {
		switch {
		case countImageURLsInList(envelope.Images) > 0:
			count = countImageURLsInList(envelope.Images)
		case envelope.Result != nil && countImageURLsInList(envelope.Result["images"]) > 0:
			count = countImageURLsInList(envelope.Result["images"])
		case envelope.Result != nil && countImageURLsInList(envelope.Result["image_urls"]) > 0:
			count = countImageURLsInList(envelope.Result["image_urls"])
		case countImageURLsInList(envelope.Results) > 0:
			count = countImageURLsInList(envelope.Results)
		case countImageURLsInList(envelope.ResultData) > 0:
			count = countImageURLsInList(envelope.ResultData)
		}
	}
	if count == 0 && extractImageMediaURL(envelope.Result, envelope.Images) != "" {
		count = 1
	}
	if count == 0 && envelope.Data != nil && extractImageMediaURL(envelope.Data.Result, envelope.Data.Images) != "" {
		count = 1
	}
	return min(count, kitdto.MaxImageN)
}

// IsImageEditRequest reports whether this task was submitted as an image edit
// rather than a plain text-to-image generation. Action is promoted through the
// embedded TaskRelayInfo pointer, so the nil check has to come first.
func IsImageEditRequest(info *relaycommon.RelayInfo) bool {
	return info != nil && info.TaskRelayInfo != nil && info.Action == constant.TaskActionImageEdit
}

// isImageEditRequestPath reports whether the caller posted to an image-edit
// surface. Both the token-authenticated route (/v1/images/edits) and the
// session-authenticated playground route (/pg/images/edits) end in this suffix.
func isImageEditRequestPath(c *gin.Context) bool {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return false
	}
	path := c.Request.URL.Path
	return strings.Contains(path, "/images/edits") || strings.HasSuffix(path, "/edits")
}

// referenceImageURLs returns the reference material a request carries, whichever
// accepted spelling the caller used.
func referenceImageURLs(req relaycommon.TaskSubmitReq) []string {
	refs := make([]string, 0, len(req.Images)+2)
	for _, raw := range req.Images {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			refs = append(refs, trimmed)
		}
	}
	for _, single := range []string{req.Image, req.InputReference} {
		if trimmed := strings.TrimSpace(single); trimmed != "" {
			refs = append(refs, trimmed)
		}
	}
	return refs
}

// referenceURLsFromBody reads references straight off the decoded body, so a
// spelling the typed struct does not model still reaches the upstream under the
// one canonical field.
func referenceURLsFromBody(body map[string]any) []string {
	refs := []string{}
	var appendValue func(value any)
	appendValue = func(value any) {
		switch typed := value.(type) {
		case string:
			if trimmed := strings.TrimSpace(typed); trimmed != "" {
				refs = append(refs, trimmed)
			}
		case []any:
			for _, item := range typed {
				appendValue(item)
			}
		case []string:
			for _, item := range typed {
				appendValue(item)
			}
		case map[string]any:
			// Object reference spellings such as {"url": "..."} or
			// {"image_url": "..."} or {"image_url": {"url": "..."}} must count
			// as a reference too.
			for _, key := range []string{"url", "image_url"} {
				switch inner := typed[key].(type) {
				case string:
					if trimmed := strings.TrimSpace(inner); trimmed != "" {
						refs = append(refs, trimmed)
					}
				case map[string]any:
					if nestedURL, ok := inner["url"].(string); ok {
						if trimmed := strings.TrimSpace(nestedURL); trimmed != "" {
							refs = append(refs, trimmed)
						}
					}
				}
			}
		}
	}
	for _, key := range []string{"images", "image_urls", "image", "image_url", "input_reference", "input_image", "input_images"} {
		if value, ok := body[key]; ok {
			appendValue(value)
		}
	}
	return refs
}

// normalizeImageEditBody rewrites every accepted reference spelling onto the one
// field the OpenAI images edit surface defines, and drops the legacy keys so an
// upstream never has to reconcile two answers to the same question.
func normalizeImageEditBody(body map[string]any) {
	if refs := referenceURLsFromBody(body); len(refs) > 0 {
		body["images"] = refs
	}
	for _, legacy := range []string{"image_urls", "input_reference", "image", "image_url", "input_image", "input_images"} {
		delete(body, legacy)
	}
}

// normalizeImageURLsJSONEditBody canonicalizes reference images onto image_urls
// for upstreams whose declared edits_protocol is image_urls_json.
func normalizeImageURLsJSONEditBody(body map[string]any) error {
	refKeys := []string{"images", "image_urls", "image", "image_url", "input_reference", "input_image", "input_images"}
	hasRefPayload := false
	for _, key := range refKeys {
		val, exists := body[key]
		if !exists || val == nil {
			continue
		}
		if s, ok := val.(string); ok && strings.TrimSpace(s) == "" {
			continue
		}
		if sl, ok := val.([]any); ok && len(sl) == 0 {
			continue
		}
		if sl, ok := val.([]string); ok && len(sl) == 0 {
			continue
		}
		hasRefPayload = true
		break
	}
	refs := referenceURLsFromBody(body)
	if hasRefPayload && len(refs) == 0 {
		return fmt.Errorf("unrecognized reference image payload for image_urls_json edit")
	}
	if len(refs) > 0 {
		body["image_urls"] = refs
	}
	for _, legacy := range []string{"images", "input_reference", "image", "image_url", "input_image", "input_images"} {
		delete(body, legacy)
	}
	return nil
}

func normalizeEvoLinkGPTImageBody(body map[string]any) error {
	if quality, exists := body["quality"]; exists {
		switch quality {
		case "low", "medium", "high", "xhigh", "max":
		default:
			return fmt.Errorf("quality must be one of low, medium, high, xhigh, max")
		}
	}
	// Preserve the documented medium default when quality was omitted. In
	// particular, a provider-derived auto from another attempt is not low.
	referenceBody := make(map[string]any, 4)
	for _, key := range []string{"images", "image_urls", "image", "input_reference"} {
		value, err := evoLinkImageReferenceValue(body[key])
		if err != nil {
			return err
		}
		referenceBody[key] = value
	}
	if refs := referenceURLsFromBody(referenceBody); len(refs) > 0 {
		body["image_urls"] = refs
	}
	for _, alias := range []string{"images", "image", "input_reference"} {
		delete(body, alias)
	}
	return nil
}

// evoLinkImageReferenceValue preserves reference-object spellings accepted by
// TaskSubmitReq before the shared string-list collector canonicalizes them.
func evoLinkImageReferenceValue(value any) (any, error) {
	switch ref := value.(type) {
	case nil, string:
		return value, nil
	case []any:
		refs := make([]any, len(ref))
		for i, item := range ref {
			converted, err := evoLinkImageReferenceValue(item)
			if err != nil {
				return nil, err
			}
			refs[i] = converted
		}
		return refs, nil
	case map[string]any:
		for _, key := range []string{"url", "image_url"} {
			if url, ok := ref[key].(string); ok && strings.TrimSpace(url) != "" {
				return strings.TrimSpace(url), nil
			}
		}
	}
	return nil, fmt.Errorf("image references must contain URL strings")
}

func grokImagineImageUpstreamModel(name string) string {
	n := strings.TrimSpace(name)
	switch strings.ToLower(n) {
	case "grok-imagine-image-2-0":
		return "grok-imagine-image-2.0"
	default:
		return n
	}
}

const nanoBanana2LiteImageModelName = "nano-banana-2-lite"

func isNanoBanana2LiteImageName(name string) bool {
	return strings.EqualFold(strings.TrimSpace(name), nanoBanana2LiteImageModelName)
}

func IsNanoBanana2LiteImageModel(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	return isNanoBanana2LiteImageName(info.OriginModelName) || isNanoBanana2LiteImageName(info.GetUpstreamModelName())
}

// validateNanoBanana2LiteImageRequest enforces the verified surface for
// nano-banana-2-lite: optional aspect_ratio/size from the Gemini ratio set,
// 1K-only output, optional seed/quality, and JSON reference edits.
func validateNanoBanana2LiteImageRequest(c *gin.Context, info *relaycommon.RelayInfo, req relaycommon.TaskSubmitReq) *dto.TaskError {
	var raw map[string]any
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	for _, m := range mvpPassthroughMaps(raw) {
		if value, exists := m["resolution"]; exists && value != nil {
			res, ok := value.(string)
			if !ok || (strings.TrimSpace(res) != "" && !strings.EqualFold(strings.TrimSpace(res), "1k")) {
				return service.TaskErrorWrapperLocal(fmt.Errorf("nano-banana-2-lite only supports 1K resolution"), "invalid_request", http.StatusBadRequest)
			}
		}
	}
	var ratioParts [2]string
	for idx, key := range []string{"size", "aspect_ratio"} {
		value, exists := raw[key]
		if !exists || value == nil {
			continue
		}
		rawSize, ok := value.(string)
		if !ok {
			return service.TaskErrorWrapperLocal(fmt.Errorf("nano-banana-2-lite %s must be auto or a supported aspect ratio", key), "invalid_request", http.StatusBadRequest)
		}
		norm := strings.ToLower(strings.TrimSpace(rawSize))
		if norm == "" {
			continue
		}
		if _, ok := nanoBanana21SupportedSizes[norm]; !ok && !(imageUsesGeminiPixelSize(info) && isGeminiPixelSize(norm)) {
			return service.TaskErrorWrapperLocal(fmt.Errorf("nano-banana-2-lite %s must be auto or a supported aspect ratio", key), "invalid_request", http.StatusBadRequest)
		}
		ratioParts[idx] = norm
	}
	if ratioParts[0] != "" && ratioParts[1] != "" && ratioParts[0] != ratioParts[1] {
		return service.TaskErrorWrapperLocal(fmt.Errorf("size and aspect_ratio must match when both are provided"), "invalid_request", http.StatusBadRequest)
	}
	for _, m := range mvpPassthroughMaps(raw) {
		if value, exists := m["seed"]; exists && value != nil {
			seed, ok := value.(float64)
			if !ok || math.Trunc(seed) != seed || seed < 0 || seed > 2147483647 {
				return service.TaskErrorWrapperLocal(fmt.Errorf("nano-banana-2-lite seed must be an integer between 0 and 2147483647"), "invalid_request", http.StatusBadRequest)
			}
		}
		if value, exists := m["n"]; exists && value != nil {
			n, ok := value.(float64)
			if !ok || math.Trunc(n) != n || n < 1 || n > 4 {
				return service.TaskErrorWrapperLocal(fmt.Errorf("nano-banana-2-lite n must be an integer between 1 and 4"), "invalid_request", http.StatusBadRequest)
			}
		}
		if value, exists := m["quality"]; exists && value != nil {
			q, ok := value.(string)
			if !ok {
				return service.TaskErrorWrapperLocal(fmt.Errorf("nano-banana-2-lite quality must be low, medium, or high"), "invalid_request", http.StatusBadRequest)
			}
			switch strings.ToLower(strings.TrimSpace(q)) {
			case "", "low", "medium", "high":
			default:
				return service.TaskErrorWrapperLocal(fmt.Errorf("nano-banana-2-lite quality must be low, medium, or high"), "invalid_request", http.StatusBadRequest)
			}
		}
	}
	refs := referenceImageURLs(req)
	if len(refs) == 0 {
		refs = referenceURLsFromBody(raw)
	}
	if isImageEditRequestPath(c) && len(refs) == 0 {
		return service.TaskErrorWrapperLocal(fmt.Errorf("image_urls or images is required for image edit"), "invalid_request", http.StatusBadRequest)
	}
	if info != nil && info.TaskRelayInfo != nil {
		if isImageEditRequestPath(c) || len(refs) > 0 {
			info.Action = constant.TaskActionImageEdit
		} else {
			info.Action = constant.TaskActionGenerate
		}
		info.HasReferenceImages = len(refs) > 0
	}
	c.Set("task_request", req)
	return nil
}

var capabilityAspectRatioRe = regexp.MustCompile(`^\d+:\d+$`)

func validateChannelDeclaredImageCapability(c *gin.Context, info *relaycommon.RelayInfo, cap kitdto.ImageModelCapability, req relaycommon.TaskSubmitReq) *dto.TaskError {
	var raw map[string]any
	if c != nil {
		_ = common.UnmarshalBodyReusable(c, &raw)
	}
	op := kitdto.ImageOpTextToImage
	refCount := len(referenceImageURLs(req))
	if refCount == 0 && raw != nil {
		refCount = len(referenceURLsFromBody(raw))
	}
	if info != nil && strings.EqualFold(strings.TrimSpace(info.OriginModelName), "volc-image-upscale") {
		op = kitdto.ImageOpImageUpscale
	} else {
		for _, m := range mvpPassthroughMaps(raw) {
			if enabled, ok := m["layer_decomposition"].(bool); ok && enabled {
				op = kitdto.ImageOpLayerDecomposition
				break
			}
			for _, key := range []string{"mode", "generation_type", "task"} {
				val, _ := m[key].(string)
				switch strings.ToLower(strings.TrimSpace(val)) {
				case "upscale", "image_upscale":
					op = kitdto.ImageOpImageUpscale
				case "layer_decomposition", "image_layer_decomposition":
					op = kitdto.ImageOpLayerDecomposition
				}
			}
			if op != kitdto.ImageOpTextToImage {
				break
			}
		}
	}
	if op == kitdto.ImageOpTextToImage && (isImageEditRequestPath(c) || refCount > 0) {
		op = kitdto.ImageOpImageToImage
	}
	mapsToCheck := mvpPassthroughMaps(raw)
	resolution := strings.ToLower(strings.TrimSpace(req.Resolution))
	hasResolution := resolution != ""
	for _, m := range mapsToCheck {
		if rawRes, ok := m["resolution"].(string); ok && strings.TrimSpace(rawRes) != "" {
			if resolution == "" {
				resolution = strings.ToLower(strings.TrimSpace(rawRes))
			}
			hasResolution = true
		}
	}
	version := ""
	hasVersion := false
	if info != nil && IsGPTImage26Model(info) {
		version = modelcontracts.GPTImage26FixedVersion(info.OriginModelName)
		for _, m := range mapsToCheck {
			if rawVer, ok := m["version"].(string); ok && strings.TrimSpace(rawVer) != "" {
				version = strings.ToLower(strings.TrimSpace(rawVer))
				hasVersion = true
				break
			}
		}
	}
	aspectRatio := ""
	hasSize := false
	for _, m := range mapsToCheck {
		if sz, ok := m["size"].(string); ok && strings.TrimSpace(sz) != "" {
			hasSize = true
			if aspectRatio == "" {
				szLower := strings.ToLower(strings.TrimSpace(sz))
				if szLower == "auto" || capabilityAspectRatioRe.MatchString(szLower) {
					aspectRatio = szLower
				}
			}
		}
		if ar, ok := m["aspect_ratio"].(string); ok && strings.TrimSpace(ar) != "" && aspectRatio == "" {
			aspectRatio = strings.ToLower(strings.TrimSpace(ar))
		}
	}
	quality, complexity, outputFormat, background, thinkingLevel, mediaResolution := "", "", "", "", "", ""
	count := 0
	hasSeed := false
	for _, m := range mapsToCheck {
		if quality == "" {
			if v, ok := m["quality"].(string); ok {
				quality = strings.ToLower(strings.TrimSpace(v))
			}
		}
		if complexity == "" {
			if v, ok := m["complexity"].(string); ok {
				complexity = strings.ToLower(strings.TrimSpace(v))
			}
		}
		if outputFormat == "" {
			if v, ok := m["output_format"].(string); ok {
				outputFormat = strings.ToLower(strings.TrimSpace(v))
			}
		}
		if background == "" {
			if v, ok := m["background"].(string); ok {
				background = strings.ToLower(strings.TrimSpace(v))
			}
		}
		if thinkingLevel == "" {
			if v, ok := m["thinking_level"].(string); ok {
				thinkingLevel = strings.ToLower(strings.TrimSpace(v))
			}
		}
		if mediaResolution == "" {
			if v, ok := m["media_resolution"].(string); ok {
				mediaResolution = strings.ToLower(strings.TrimSpace(v))
			}
		}
		if count == 0 {
			if n, ok := m["n"].(float64); ok && n > 0 {
				count = int(math.Ceil(n))
			}
		}
		if val, exists := m["seed"]; exists && val != nil {
			hasSeed = true
		}
	}
	intent := &modelcontracts.ImageRouteIntent{
		Model:           info.OriginModelName,
		Operation:       op,
		Version:         version,
		Resolution:      resolution,
		AspectRatio:     aspectRatio,
		Quality:         quality,
		Complexity:      complexity,
		OutputFormat:    outputFormat,
		Background:      background,
		ThinkingLevel:   thinkingLevel,
		MediaResolution: mediaResolution,
		Count:           count,
		HasSeed:         hasSeed,
		HasSize:         hasSize,
		HasResolution:   hasResolution,
		HasVersion:      hasVersion,
		ReferenceCount:  refCount,
	}
	if !modelcontracts.ImageCapabilityAllows(cap, intent) {
		return service.TaskErrorWrapperLocal(
			fmt.Errorf("selected channel does not accept %s or requested parameters for %s", op, info.OriginModelName),
			string(dto.FilterImageCapability),
			http.StatusBadRequest,
		)
	}
	return nil
}

// validateGrokImageRequest validates and parses OpenAI-compatible /v1/images/generations request into task context.
func validateGrokImageRequest(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	if taskErr := rejectNonJSONImageRequest(c, info); taskErr != nil {
		return taskErr
	}
	contract, contractErr := imageTaskContractFor(info)
	if contractErr != nil {
		return service.TaskErrorWrapperLocal(contractErr, "invalid_image_task_contract", http.StatusBadRequest)
	}
	if contract != nil {
		return validateExplicitImageTask(c, info, contract)
	}
	var req relaycommon.TaskSubmitReq
	if err := common.UnmarshalBodyReusable(c, &req); err != nil {
		return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
	}
	if strings.TrimSpace(info.OriginModelName) == "" && strings.TrimSpace(req.Model) != "" {
		info.OriginModelName = strings.TrimSpace(req.Model)
	}
	if strings.TrimSpace(info.OriginModelName) == "" {
		return service.TaskErrorWrapperLocal(fmt.Errorf("model is required"), "invalid_request", http.StatusBadRequest)
	}
	if taskErr := validateGeminiPixelSizeImageRequest(c, info); taskErr != nil {
		return taskErr
	}
	if cap, hasCap := lookupChannelImageCapability(info); hasCap {
		if taskErr := validateChannelDeclaredImageCapability(c, info, cap, req); taskErr != nil {
			return taskErr
		}
	}
	if IsNanoBanana3Model(info) {
		return validateNanoBanana3ImageRequest(c, info, req)
	}
	if IsMJV82ImageModel(info) {
		return validateMJV82ImageRequest(c, info, req)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return service.TaskErrorWrapperLocal(fmt.Errorf("prompt is required"), "invalid_request", http.StatusBadRequest)
	}
	if IsSeedreamImageModel(info) {
		return validateSeedreamImageRequest(c, info, req)
	}
	if IsNanoBanana21ImageModel(info) {
		return validateNanoBanana21ImageRequest(c, info, req)
	}
	if IsNanoBanana2LiteImageModel(info) {
		return validateNanoBanana2LiteImageRequest(c, info, req)
	}
	if IsGPTImage26Model(info) {
		return validateGPTImage26ImageRequest(c, info, req)
	}
	refs := referenceImageURLs(req)
	if IsEvoLinkGPTImageModel(info.GetUpstreamModelName()) {
		var body map[string]any
		if err := common.UnmarshalBodyReusable(c, &body); err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		if err := normalizeEvoLinkGPTImageBody(body); err != nil {
			return service.TaskErrorWrapperLocal(err, "invalid_request", http.StatusBadRequest)
		}
		refs = referenceURLsFromBody(body)
	}

	if len(refs) == 0 {
		// A caller may use a spelling the typed struct does not model, so the
		// edit gate reads the decoded body before rejecting the request.
		var raw map[string]any
		if err := common.UnmarshalBodyReusable(c, &raw); err == nil {
			refs = referenceURLsFromBody(raw)
		}
	}
	if isImageEditRequestPath(c) {
		if len(refs) == 0 {
			return service.TaskErrorWrapperLocal(fmt.Errorf("images is required for image edit"), "invalid_request", http.StatusBadRequest)
		}
		info.Action = constant.TaskActionImageEdit
	} else {
		info.Action = constant.TaskActionGenerate
	}
	c.Set("task_request", req)
	return nil
}

// LooksLikeSyncImageResponse checks if the upstream body is a synchronous OpenAI image response like
// {"created":..., "data":[{"url":"http://..."}]} or {"data":[{"b64_json":"..."}]}.
func LooksLikeSyncImageResponse(body []byte) (firstURL string, isSync bool) {
	return looksLikeSyncImageResponse(body)
}

func looksLikeSyncImageResponse(body []byte) (firstURL string, isSync bool) {
	var envelope struct {
		Created int64 `json:"created"`
		Data    []struct {
			URL           string `json:"url"`
			B64JSON       string `json:"b64_json"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"data"`
	}
	if err := common.Unmarshal(body, &envelope); err != nil {
		return "", false
	}
	if len(envelope.Data) > 0 {
		for _, item := range envelope.Data {
			if strings.TrimSpace(item.URL) != "" {
				return strings.TrimSpace(item.URL), true
			}
			if strings.TrimSpace(item.B64JSON) != "" {
				return "", true
			}
		}
	}
	return "", false
}

// rewriteSyncImageResponse replaces upstream internal URLs with public image proxy URLs.
func rewriteSyncImageResponse(body []byte, publicTaskID string) ([]byte, string, error) {
	var envelope struct {
		ID      string           `json:"id,omitempty"`
		TaskID  string           `json:"task_id,omitempty"`
		Created int64            `json:"created"`
		Data    []map[string]any `json:"data"`
	}
	if err := common.Unmarshal(body, &envelope); err != nil {
		return body, "", err
	}
	if len(envelope.Data) == 0 {
		return body, "", nil
	}

	originalURL := ""
	proxyURL := taskcommon.BuildImageProxyURL(publicTaskID)

	for i, item := range envelope.Data {
		if u, ok := item["url"].(string); ok && strings.TrimSpace(u) != "" {
			if originalURL == "" {
				originalURL = strings.TrimSpace(u)
			}
			envelope.Data[i]["url"] = proxyURL
		}
	}
	if strings.TrimSpace(publicTaskID) != "" {
		envelope.ID = publicTaskID
		envelope.TaskID = publicTaskID
	}

	rewritten, err := common.Marshal(envelope)
	if err != nil {
		return body, originalURL, err
	}
	return rewritten, originalURL, nil
}

// looksLikeAsyncImageSubmit checks if the upstream response matches
// {code:200, data:[{status:"submitted", task_id:...}]},
// {code:"success", data:{status:"IN_PROGRESS", task_id:...}},
// or {task_id:...} / {id:...} with status queued|submitted|pending|processing|in_progress.
func looksLikeAsyncImageSubmit(body []byte) (taskID string, ok bool) {
	var envelope struct {
		Code      any    `json:"code"`
		Data      any    `json:"data"`
		ID        string `json:"id"`
		TaskID    string `json:"task_id"`
		RequestID string `json:"request_id"`
		Status    string `json:"status"`
	}
	if err := common.Unmarshal(body, &envelope); err != nil {
		return "", false
	}
	codeOK := isAsyncImageCodeSuccess(envelope.Code)
	extractItem := func(obj map[string]any) (string, bool) {
		st := ""
		if rawStatus, exists := obj["status"].(string); exists {
			st = strings.ToLower(strings.TrimSpace(rawStatus))
		}
		id := ""
		if rawTaskID, exists := obj["task_id"].(string); exists {
			id = strings.TrimSpace(rawTaskID)
		}
		if id == "" {
			if rawID, exists := obj["id"].(string); exists {
				id = strings.TrimSpace(rawID)
			}
		}
		if id != "" && (isAsyncStatus(st) || (st == "" && codeOK)) {
			return id, true
		}
		return "", false
	}
	switch d := envelope.Data.(type) {
	case []any:
		if len(d) > 0 {
			if obj, isObj := d[0].(map[string]any); isObj {
				if id, matched := extractItem(obj); matched {
					return id, true
				}
			}
		}
	case map[string]any:
		if id, matched := extractItem(d); matched {
			return id, true
		}
	}
	st := strings.ToLower(strings.TrimSpace(envelope.Status))
	id := strings.TrimSpace(envelope.TaskID)
	if id == "" {
		id = strings.TrimSpace(envelope.ID)
	}
	if id == "" {
		id = strings.TrimSpace(envelope.RequestID)
	}
	if id != "" && isAsyncStatus(st) {
		return id, true
	}
	return "", false
}

func isAsyncImageCodeSuccess(code any) bool {
	switch v := code.(type) {
	case nil:
		return true
	case float64:
		return v == 200
	case string:
		s := strings.TrimSpace(v)
		return s == "" || s == "200" || strings.EqualFold(s, "success")
	default:
		return false
	}
}

func isAsyncStatus(st string) bool {
	switch st {
	case "submitted", "queued", "pending", "processing", "in_progress", "running", "done", "completed", "success":
		return true
	default:
		return false
	}
}

func isImagePollStatus(st string) bool {
	if isAsyncStatus(st) {
		return true
	}
	switch st {
	case "failed", "error", "failure", "cancelled", "canceled", "expired":
		return true
	default:
		return false
	}
}

func formatTaskProgress(val any) string {
	switch p := val.(type) {
	case float64:
		if p > 0 && p < 100 {
			return fmt.Sprintf("%d%%", int(p))
		}
	case string:
		return strings.TrimSpace(p)
	}
	return ""
}

// looksLikeImageTaskPoll checks whether the polling response matches Apimart / Evolink / generic image task poll shape.
func looksLikeImageTaskPoll(body []byte) bool {
	var envelope struct {
		Code any `json:"code"`
		Data *struct {
			ID         string         `json:"id"`
			TaskID     string         `json:"task_id"`
			Status     string         `json:"status"`
			FailReason string         `json:"fail_reason"`
			ResultURL  string         `json:"result_url"`
			Error      any            `json:"error"`
			Result     map[string]any `json:"result"`
			Images     []any          `json:"images"`
		} `json:"data"`
		Status     string `json:"status"`
		ID         string `json:"id"`
		TaskID     string `json:"task_id"`
		ResultURL  string `json:"result_url"`
		FailReason string `json:"fail_reason"`
		Images     []any  `json:"images"`
		Results    any    `json:"results"`
	}
	if err := common.Unmarshal(body, &envelope); err != nil {
		return false
	}
	if envelope.Data != nil {
		st := strings.ToLower(strings.TrimSpace(envelope.Data.Status))
		if isImagePollStatus(st) ||
			envelope.Data.Result != nil ||
			len(envelope.Data.Images) > 0 ||
			strings.TrimSpace(envelope.Data.ResultURL) != "" ||
			strings.TrimSpace(envelope.Data.FailReason) != "" ||
			envelope.Data.Error != nil {
			return true
		}
	}
	st := strings.ToLower(strings.TrimSpace(envelope.Status))
	if isImagePollStatus(st) && (envelope.ID != "" || envelope.TaskID != "" || len(envelope.Images) > 0 || envelope.Results != nil || strings.TrimSpace(envelope.ResultURL) != "") {
		return true
	}
	return false
}

// parseImageTaskPoll parses Apimart, Evolink, and generic image task polling response bodies into TaskInfo.
func parseImageTaskPoll(respBody []byte) (*relaycommon.TaskInfo, error) {
	var envelope struct {
		Code any `json:"code"`
		Data *struct {
			ID         string         `json:"id"`
			TaskID     string         `json:"task_id"`
			Status     string         `json:"status"`
			Progress   any            `json:"progress"`
			FailReason string         `json:"fail_reason"`
			ResultURL  string         `json:"result_url"`
			Result     map[string]any `json:"result"`
			Images     []any          `json:"images"`
			Error      *struct {
				Message string `json:"message"`
				Code    string `json:"code"`
			} `json:"error"`
		} `json:"data"`
		// Flat format support (Evolink / other upstream variants)
		ID         string `json:"id"`
		TaskID     string `json:"task_id"`
		Status     string `json:"status"`
		Progress   any    `json:"progress"`
		FailReason string `json:"fail_reason"`
		ResultURL  string `json:"result_url"`
		Error      *struct {
			Message string `json:"message"`
			Code    string `json:"code"`
		} `json:"error"`
		Result     map[string]any `json:"result"`
		Images     []any          `json:"images"`
		Results    []any          `json:"results"`
		ResultData []any          `json:"result_data"`
	}
	if err := common.Unmarshal(respBody, &envelope); err != nil {
		return nil, errors.Wrap(err, "unmarshal image task poll response")
	}

	info := &relaycommon.TaskInfo{Code: 0}
	var rawStatus string
	var rawID string
	var rawProgress string
	var rawErr string
	var fallbackResultURL string
	var mediaResult map[string]any
	var imageList []any

	if envelope.Data != nil {
		rawID = strings.TrimSpace(envelope.Data.TaskID)
		if rawID == "" {
			rawID = strings.TrimSpace(envelope.Data.ID)
		}
		rawStatus = envelope.Data.Status
		rawProgress = formatTaskProgress(envelope.Data.Progress)
		if envelope.Data.Error != nil && strings.TrimSpace(envelope.Data.Error.Message) != "" {
			rawErr = strings.TrimSpace(envelope.Data.Error.Message)
		} else if strings.TrimSpace(envelope.Data.FailReason) != "" {
			rawErr = strings.TrimSpace(envelope.Data.FailReason)
		}
		fallbackResultURL = strings.TrimSpace(envelope.Data.ResultURL)
		mediaResult = envelope.Data.Result
		imageList = envelope.Data.Images
	} else {
		rawID = strings.TrimSpace(envelope.TaskID)
		if rawID == "" {
			rawID = strings.TrimSpace(envelope.ID)
		}
		rawStatus = envelope.Status
		rawProgress = formatTaskProgress(envelope.Progress)
		if envelope.Error != nil && strings.TrimSpace(envelope.Error.Message) != "" {
			rawErr = strings.TrimSpace(envelope.Error.Message)
		} else if strings.TrimSpace(envelope.FailReason) != "" {
			rawErr = strings.TrimSpace(envelope.FailReason)
		}
		fallbackResultURL = strings.TrimSpace(envelope.ResultURL)
		mediaResult = envelope.Result
		imageList = envelope.Images
		// Evolink flat shape: results: ["https://..."], result_data: [{"url": "..."}]
		if len(envelope.Results) > 0 {
			if u := firstURLFromAnyList(envelope.Results); u != "" {
				info.Url = u
				info.RemoteUrl = u
			}
		}
		if info.Url == "" && len(envelope.ResultData) > 0 {
			if u := firstURLFromAnyList(envelope.ResultData); u != "" {
				info.Url = u
				info.RemoteUrl = u
			}
		}
		if info.Url == "" && len(envelope.Images) > 0 {
			imageList = envelope.Images
		}
	}

	info.TaskID = rawID
	info.Reason = rawErr
	info.Progress = rawProgress

	// Extract ordered URLs — preserve flat results/result_data precedence for single URL while collecting all outputs.
	var flatResults, flatResultData []any
	if envelope.Data == nil {
		flatResults = envelope.Results
		flatResultData = envelope.ResultData
	}
	urls := extractImageMediaURLs(mediaResult, imageList, flatResults, flatResultData, fallbackResultURL)
	if len(urls) > 0 {
		info.Urls = urls
	}
	url := extractImageMediaURL(mediaResult, imageList)
	if url == "" {
		url = fallbackResultURL
	}
	if info.Url == "" && len(urls) > 0 {
		info.Url = urls[0]
		info.RemoteUrl = urls[0]
	} else if info.Url == "" && url != "" {
		info.Url = url
		info.RemoteUrl = url
	}

	switch strings.ToLower(strings.TrimSpace(rawStatus)) {
	case "completed", "success", "succeeded", "done":
		info.Status = string(model.TaskStatusSuccess)
		info.Progress = taskcommon.ProgressComplete
	case "failed", "error", "failure", "cancelled", "canceled", "expired":
		info.Status = string(model.TaskStatusFailure)
		if info.Reason == "" {
			info.Reason = rawStatus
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
		if url != "" {
			info.Status = string(model.TaskStatusSuccess)
			info.Progress = taskcommon.ProgressComplete
		} else {
			info.Status = string(model.TaskStatusInProgress)
			if info.Progress == "" {
				info.Progress = taskcommon.ProgressInProgress
			}
		}
	}

	return info, nil
}

func isDataURI(raw string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "data:")
}

func collectImageURLsFromAnyList(val any, seen map[string]struct{}, out *[]string) bool {
	if val == nil || len(*out) >= kitdto.MaxImageN {
		return false
	}
	appendURL := func(raw string) bool {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || isDataURI(trimmed) || len(*out) >= kitdto.MaxImageN {
			return false
		}
		if _, exists := seen[trimmed]; !exists {
			seen[trimmed] = struct{}{}
			*out = append(*out, trimmed)
		}
		return true
	}
	matchedAny := false
	switch list := val.(type) {
	case []any:
		for _, item := range list {
			if len(*out) >= kitdto.MaxImageN {
				return matchedAny
			}
			switch v := item.(type) {
			case string:
				if appendURL(v) {
					matchedAny = true
				}
			case map[string]any:
				for _, k := range []string{"url", "image_url", "image"} {
					if s, ok := v[k].(string); ok {
						if appendURL(s) {
							matchedAny = true
							break
						}
						continue
					}
					if subList, ok := v[k].([]any); ok {
						if collectImageURLsFromAnyList(subList, seen, out) {
							matchedAny = true
							break
						}
					} else if subList, ok := v[k].([]string); ok {
						if collectImageURLsFromAnyList(subList, seen, out) {
							matchedAny = true
							break
						}
					}
				}
			}
		}
	case []string:
		for _, s := range list {
			if len(*out) >= kitdto.MaxImageN {
				return matchedAny
			}
			if appendURL(s) {
				matchedAny = true
			}
		}
	}
	return matchedAny
}

func extractImageMediaURLs(result map[string]any, images []any, flatResults []any, flatResultData []any, fallbackURL string) []string {
	var urls []string
	seen := make(map[string]struct{})
	if len(flatResults) > 0 {
		collectImageURLsFromAnyList(flatResults, seen, &urls)
	}
	if len(flatResultData) > 0 {
		collectImageURLsFromAnyList(flatResultData, seen, &urls)
	}
	if len(images) > 0 {
		collectImageURLsFromAnyList(images, seen, &urls)
	}
	if result != nil {
		collectImageURLsFromAnyList(result["images"], seen, &urls)
		collectImageURLsFromAnyList(result["image_urls"], seen, &urls)
		for _, k := range []string{"image_url", "url", "image"} {
			if s, ok := result[k].(string); ok {
				trimmed := strings.TrimSpace(s)
				if trimmed != "" && !isDataURI(trimmed) && len(urls) < kitdto.MaxImageN {
					if _, exists := seen[trimmed]; !exists {
						seen[trimmed] = struct{}{}
						urls = append(urls, trimmed)
					}
				}
			}
		}
	}
	if trimmed := strings.TrimSpace(fallbackURL); trimmed != "" && !isDataURI(trimmed) && len(urls) < kitdto.MaxImageN {
		if _, exists := seen[trimmed]; !exists {
			seen[trimmed] = struct{}{}
			urls = append(urls, trimmed)
		}
	}
	return urls
}

func isNanoBanana3LayerDecompositionTask(task *model.Task) bool {
	if task == nil || task.PrivateData.BillingContext == nil || task.PrivateData.BillingContext.TieredSnapshot == nil {
		return false
	}
	mode, _ := task.PrivateData.BillingContext.TieredSnapshot.UsageFacts["mode"].(string)
	return strings.EqualFold(strings.TrimSpace(mode), nanoBanana3ModeLayerDecomposition)
}

func extractNanoBanana3SettledCostUSD(respBody []byte) (float64, bool) {
	var envelope struct {
		Data *struct {
			Cost          *float64 `json:"cost"`
			BillingStatus string   `json:"billing_status"`
		} `json:"data"`
		Cost          *float64 `json:"cost"`
		BillingStatus string   `json:"billing_status"`
	}
	if err := common.Unmarshal(respBody, &envelope); err != nil {
		return 0, false
	}
	cost := envelope.Cost
	if envelope.Data != nil {
		cost = envelope.Data.Cost
		if normStatus := strings.ToLower(strings.TrimSpace(envelope.Data.BillingStatus)); normStatus != "" && normStatus != "settled" {
			return 0, false
		}
	}
	if normStatus := strings.ToLower(strings.TrimSpace(envelope.BillingStatus)); normStatus != "" && normStatus != "settled" {
		return 0, false
	}
	if cost == nil || math.IsNaN(*cost) || math.IsInf(*cost, 0) || *cost <= 0 {
		return 0, false
	}
	return min(*cost, float64(common.MaxQuota)), true
}

func extractImageMediaURL(result map[string]any, images []any) string {
	if len(images) > 0 {
		if u := firstURLFromAnyList(images); u != "" {
			return u
		}
	}
	if result != nil {
		if u := firstURLFromAnyList(result["images"]); u != "" {
			return u
		}
		for _, k := range []string{"image_url", "url", "image", "b64_json"} {
			if s, ok := result[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		if arr, ok := result["image_urls"].([]any); ok && len(arr) > 0 {
			if u := firstURLFromAnyList(arr); u != "" {
				return u
			}
		}
	}
	return ""
}

func firstURLFromAnyList(val any) string {
	if val == nil {
		return ""
	}
	switch list := val.(type) {
	case []any:
		for _, item := range list {
			switch v := item.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			case map[string]any:
				for _, k := range []string{"url", "image_url", "image"} {
					if s, ok := v[k].(string); ok && strings.TrimSpace(s) != "" {
						return strings.TrimSpace(s)
					}
					// Some upstreams (e.g. APIMart) return url as an array: {"url": ["https://..."]}
					if arr, ok := v[k].([]any); ok {
						if u := firstURLFromAnyList(arr); u != "" {
							return u
						}
					}
					if arr, ok := v[k].([]string); ok {
						if u := firstURLFromAnyList(arr); u != "" {
							return u
						}
					}
				}
			}
		}
	case []string:
		for _, s := range list {
			if strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}
