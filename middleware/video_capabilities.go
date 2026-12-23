package middleware

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/modelcontracts"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel/task/apimart"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const (
	contextKeyManagedVideoProtocol    = "managed_video_protocol"
	contextKeySeedanceVideoResolution = "seedance_video_resolution"
	contextKeySeedanceVideoDecoder    = "seedance_video_decoder"
)

func managedVideoProtocol(c *gin.Context, modelName string) (string, error) {
	if c.Request.Method != http.MethodPost {
		return "", nil
	}
	path := c.Request.URL.Path
	switch path {
	case "/v1/videos", "/v1/video/generations", "/pg/video/generations":
	default:
		return "", nil
	}
	if protocol := c.GetString(contextKeyManagedVideoProtocol); protocol != "" {
		return protocol, nil
	}
	contract, _ := modelcontracts.For(modelName)
	if !contract.RequiresVideoCapabilities &&
		!modelcontracts.ActiveVideoCapabilities().Managed(modelName) {
		return "", nil
	}
	if protocol := c.GetHeader(modelcontracts.VideoProtocolHeader); protocol != "" {
		if protocol == modelcontracts.VideoProtocolOpenAI ||
			protocol == modelcontracts.VideoProtocolGenerations && path != "/v1/videos" {
			return protocol, nil
		}
		return "", errors.New("unsupported video request protocol for this endpoint")
	}
	if path == "/v1/videos" || contract.GatewayProtocol == modelcontracts.VideoProtocolOpenAI ||
		modelcontracts.ActiveVideoCapabilities().HasAutoDLH3Video(modelName) {
		return modelcontracts.VideoProtocolOpenAI, nil
	}
	return modelcontracts.VideoProtocolGenerations, nil
}

// prepareVideoCapabilityFilter reads the same request shape the chosen
// adaptor will submit. Downloading or decoding media bytes stays downstream.
func prepareVideoCapabilityFilter(c *gin.Context, modelName string) *types.NewAPIError {
	protocol, err := managedVideoProtocol(c, modelName)
	if err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if protocol == "" {
		return nil
	}

	var intent modelcontracts.VideoRequest
	rules := modelcontracts.ActiveVideoCapabilities()
	if rules.HasAutoDLH3Video(modelName) {
		if protocol != modelcontracts.VideoProtocolOpenAI {
			return videoCapabilityUnavailable(c, modelName)
		}
		value, _ := c.Get(jsplugin.ContextKeyPinnedEndpoint)
		pinned, _ := value.(jsplugin.PinnedEndpoint)
		if pinned.Protocol != protocol || !model.IsFactoryAutoDLVideoPlugin(pinned.Plugin) {
			return videoCapabilityUnavailable(c, modelName)
		}
		intent, err = autodlH3VideoIntent(c)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		intent.Protocol = modelcontracts.VideoProtocolOpenAI
		service.GetChannelConstraints(c).AddFilter(dto.ChannelFilter{Kind: dto.FilterVideoCapability, VideoRequest: &intent})
		return nil
	}
	if protocol == modelcontracts.VideoProtocolOpenAI {
		value, _ := c.Get(jsplugin.ContextKeyPinnedEndpoint)
		pinned, _ := value.(jsplugin.PinnedEndpoint)
		if pinned.Protocol != protocol || !model.IsFactorySoraVideoPlugin(pinned.Plugin) {
			return videoCapabilityUnavailable(c, modelName)
		}
		if rules.HasSeedance25OpenAI(modelName) || rules.HasSeedanceMultimodalOpenAI(modelName) ||
			rules.HasWanOpenAI(modelName) || rules.HasHappyWanOpenAI(modelName) ||
			rules.HasKling45OpenAI(modelName) || rules.HasMuse20OpenAI(modelName) {
			if pinned.Model != modelName {
				return videoCapabilityUnavailable(c, modelName)
			}
			switch pinned.MappedModel {
			case model.Seedance25OpenAIDecoder:
				intent, err = seedanceSingleImageVideoIntent(c)
			case model.SeedanceMultimodalOpenAIDecoder:
				intent, err = seedanceMultimodalOpenAIVideoIntent(c)
			case model.WanOpenAIDecoder:
				intent, err = wanOpenAIVideoIntent(c)
			case model.HappyWanOpenAIDecoder:
				intent, err = happywanOpenAIVideoIntent(c)
			case model.Kling45OpenAIDecoder:
				intent, err = kling45OpenAIVideoIntent(c)
			case model.Muse20OpenAIDecoder:
				intent, err = muse20OpenAIVideoIntent(c)
			default:
				return videoCapabilityUnavailable(c, modelName)
			}
		} else {
			if pinned.Model != model.MuseVideoDecoderModel && pinned.MappedModel != model.MuseVideoDecoderModel {
				return videoCapabilityUnavailable(c, modelName)
			}
			intent, err = orderedImageVideoIntent(c)
		}
	} else {
		requestModel := rules.NativeRequestModel(modelName)
		var raw map[string]any
		if _, claimed := c.Get(jsplugin.ContextKeyPinnedEndpoint); claimed || requestModel == "" {
			return videoCapabilityUnavailable(c, modelName)
		}
		if err = common.UnmarshalBodyReusable(c, &raw); err == nil {
			intent, err = apimart.VideoRoutingRequest(requestModel, raw)
		}
	}
	if err != nil {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	intent.Protocol = protocol
	service.GetChannelConstraints(c).AddFilter(dto.ChannelFilter{Kind: dto.FilterVideoCapability, VideoRequest: &intent})
	return nil
}

func seedanceSingleImageVideoIntent(c *gin.Context) (modelcontracts.VideoRequest, error) {
	value, _ := c.Get("task_request")
	body, ok := value.(map[string]any)
	if !ok || c.GetString("task_action") != "video_multi_ref" {
		return modelcontracts.VideoRequest{}, errors.New("the Seedance video request could not be normalized")
	}
	images, _ := body["images"].([]any)
	return modelcontracts.VideoRequest{
		Operation: "video_multi_ref",
		Slots:     map[string]int{"prompt": 1, "reference_images": len(images)},
		Parameters: map[string]any{
			"duration": body["seconds"], "resolution": body["resolution"], "aspect_ratio": body["aspect_ratio"],
		},
	}, nil
}

func seedanceMultimodalOpenAIVideoIntent(c *gin.Context) (modelcontracts.VideoRequest, error) {
	value, _ := c.Get("task_request")
	body, ok := value.(map[string]any)
	operation := c.GetString("task_action")
	if !ok || operation == "" {
		return modelcontracts.VideoRequest{}, errors.New("the Seedance video request could not be normalized")
	}
	slots := map[string]int{"prompt": 1}
	if first, _ := body["input_reference"].(string); first != "" {
		slots["first_frame"] = 1
	}
	if last, _ := body["last_frame"].(string); last != "" {
		slots["last_frame"] = 1
	}
	for slot, field := range map[string]string{
		"reference_images": "images",
		"reference_videos": "video_urls",
		"reference_audios": "audio_urls",
	} {
		if items, ok := body[field].([]any); ok && len(items) > 0 {
			slots[slot] = len(items)
		}
	}
	params := map[string]any{
		"duration":   body["seconds"],
		"resolution": body["resolution"],
	}
	if ratio, ok := body["aspect_ratio"].(string); ok && ratio != "" {
		params["aspect_ratio"] = ratio
	}
	return modelcontracts.VideoRequest{
		Operation:  operation,
		Slots:      slots,
		Parameters: params,
	}, nil
}

func wanOpenAIVideoIntent(c *gin.Context) (modelcontracts.VideoRequest, error) {
	intent, err := seedanceMultimodalOpenAIVideoIntent(c)
	if err != nil {
		return modelcontracts.VideoRequest{}, errors.New("the Wan 3.0 video request could not be normalized")
	}
	if res, ok := intent.Parameters["resolution"].(string); ok && res != "" {
		intent.Parameters["resolution"] = strings.ToUpper(strings.TrimSpace(res))
	}
	return intent, nil
}

func happywanOpenAIVideoIntent(c *gin.Context) (modelcontracts.VideoRequest, error) {
	intent, err := seedanceMultimodalOpenAIVideoIntent(c)
	if err != nil {
		return modelcontracts.VideoRequest{}, errors.New("the HappyWan video request could not be normalized")
	}
	if res, ok := intent.Parameters["resolution"].(string); ok && res != "" {
		intent.Parameters["resolution"] = strings.ToUpper(strings.TrimSpace(res))
	}
	return intent, nil
}

func kling45OpenAIVideoIntent(c *gin.Context) (modelcontracts.VideoRequest, error) {
	intent, err := seedanceMultimodalOpenAIVideoIntent(c)
	if err != nil {
		return modelcontracts.VideoRequest{}, errors.New("the Kling 4.5 video request could not be normalized")
	}
	if res, ok := intent.Parameters["resolution"].(string); ok && res != "" {
		intent.Parameters["resolution"] = strings.ToLower(strings.TrimSpace(res))
	}
	return intent, nil
}

func muse20OpenAIVideoIntent(c *gin.Context) (modelcontracts.VideoRequest, error) {
	intent, err := seedanceMultimodalOpenAIVideoIntent(c)
	if err != nil {
		return modelcontracts.VideoRequest{}, errors.New("the Muse Video 2.0 request could not be normalized")
	}
	if res, ok := intent.Parameters["resolution"].(string); ok && res != "" {
		intent.Parameters["resolution"] = strings.ToLower(strings.TrimSpace(res))
	}
	value, _ := c.Get("task_request")
	if body, ok := value.(map[string]any); ok {
		if ga, ok := body["generate_audio"].(bool); ok {
			intent.Parameters["generate_audio"] = ga
		}
	}
	return intent, nil
}

func autodlH3VideoIntent(c *gin.Context) (modelcontracts.VideoRequest, error) {
	var body map[string]any
	if value, exists := c.Get("task_request"); exists {
		body, _ = value.(map[string]any)
	} else if err := common.UnmarshalBodyReusable(c, &body); err != nil {
		return modelcontracts.VideoRequest{}, err
	}
	if body == nil {
		return modelcontracts.VideoRequest{}, errors.New("JSON object required")
	}
	metadata, _ := body["metadata"].(map[string]any)
	sources := []map[string]any{body, metadata}
	firstValue := func(names ...string) any {
		for _, name := range names {
			for _, src := range sources {
				if src == nil {
					continue
				}
				if v, ok := src[name]; ok && v != nil && v != "" {
					return v
				}
			}
		}
		return nil
	}
	countMediaValue := func(v any) int {
		switch typed := v.(type) {
		case []any:
			n := 0
			for _, item := range typed {
				if item != nil && item != "" {
					n++
				}
			}
			return n
		case []string:
			n := 0
			for _, item := range typed {
				if strings.TrimSpace(item) != "" {
					n++
				}
			}
			return n
		case string:
			if strings.TrimSpace(typed) != "" {
				return 1
			}
		case map[string]any:
			if len(typed) > 0 {
				return 1
			}
		}
		return 0
	}
	countPrefixSlots := func(prefix string) int {
		seen := make(map[string]struct{})
		for _, src := range sources {
			if src == nil {
				continue
			}
			for key, val := range src {
				if suffix, ok := strings.CutPrefix(key, prefix); ok && suffix != "" && countMediaValue(val) > 0 {
					if _, err := strconv.Atoi(suffix); err == nil {
						seen[key] = struct{}{}
					}
				}
			}
		}
		return len(seen)
	}

	prompt, _ := firstValue("prompt", "prompt_text", "input").(string)
	hasPrompt := strings.TrimSpace(prompt) != ""
	firstFrameCount := countMediaValue(firstValue("first_frame", "first_frame_image"))
	lastFrameCount := countMediaValue(firstValue("last_frame", "last_frame_image"))
	imageCount := countPrefixSlots("ref_image_")
	if v := firstValue("ref_image", "image"); v != nil {
		imageCount += countMediaValue(v)
	}
	if v := firstValue("images"); v != nil {
		imageCount += countMediaValue(v)
	}
	audioCount := countPrefixSlots("ref_audio_")
	if v := firstValue("ref_audio", "audio"); v != nil {
		audioCount += countMediaValue(v)
	}
	if v := firstValue("audios"); v != nil {
		audioCount += countMediaValue(v)
	}
	refVideoCount := countMediaValue(firstValue("ref_video", "video"))

	operation := ""
	switch {
	case refVideoCount > 0:
		operation = "motion"
	case firstFrameCount > 0 && lastFrameCount > 0:
		operation = "first_last_frame"
	case !hasPrompt && imageCount == 1 && audioCount == 1:
		operation = "digital_human"
	case imageCount > 0 || audioCount > 0:
		operation = "video_multi_ref"
	default:
		operation = "text_to_video"
	}
	if rawOp, ok := body["operation"].(string); ok && strings.TrimSpace(rawOp) != "" {
		explicit := strings.TrimSpace(rawOp)
		if explicit == "lip_sync" {
			explicit = "digital_human"
		}
		operation = explicit
	}

	slots := make(map[string]int, 6)
	if hasPrompt {
		slots["prompt"] = 1
	}
	if refVideoCount > 0 {
		slots["reference_videos"] = refVideoCount
	}
	if firstFrameCount > 0 {
		slots["first_frame"] = firstFrameCount
	}
	if lastFrameCount > 0 {
		slots["last_frame"] = lastFrameCount
	}
	switch operation {
	case "digital_human":
		if imageCount > 0 {
			slots["reference_image"] = imageCount
		}
		if audioCount > 0 {
			slots["reference_audio"] = audioCount
		}
	default:
		if imageCount > 0 {
			slots["reference_images"] = imageCount
		}
		if audioCount > 0 {
			slots["reference_audios"] = audioCount
		}
	}

	params := make(map[string]any, 3)
	if duration := firstValue("duration", "seconds", "audio_duration"); duration != nil {
		params["duration"] = duration
	}
	if resRaw := firstValue("resolution", "size"); resRaw != nil {
		if resText, ok := resRaw.(string); ok {
			resLower := strings.ToLower(strings.TrimSpace(resText))
			for _, candidate := range []string{"480p", "736p", "768p", "1088p", "1440p"} {
				if strings.HasPrefix(resLower, candidate) {
					params["resolution"] = candidate
					break
				}
			}
			if _, exists := params["resolution"]; !exists && resLower != "" {
				params["resolution"] = resText
			}
		} else {
			params["resolution"] = resRaw
		}
	}
	if ratio := firstValue("aspect_ratio"); ratio != nil {
		params["aspect_ratio"] = ratio
	}
	return modelcontracts.VideoRequest{
		Operation:  operation,
		Slots:      slots,
		Parameters: params,
	}, nil
}

func orderedImageVideoIntent(c *gin.Context) (modelcontracts.VideoRequest, error) {
	intent := modelcontracts.VideoRequest{
		Operation:  c.GetString("task_action"),
		Slots:      make(map[string]int, 2),
		Parameters: make(map[string]any, 3),
	}
	value, _ := c.Get("task_request")
	body, ok := value.(map[string]any)
	if !ok || intent.Operation == "" {
		return intent, errors.New("the video request could not be normalized")
	}
	if prompt, _ := body["prompt"].(string); strings.TrimSpace(prompt) != "" {
		intent.Slots["prompt"] = 1
	}
	switch intent.Operation {
	case "first_frame":
		if image, _ := body["image"].(string); image != "" {
			intent.Slots["first_frame"] = 1
		}
	case "video_multi_ref":
		if images, ok := body["images"].([]any); ok && len(images) > 0 {
			intent.Slots["reference_images"] = len(images)
		}
		if videos, ok := body["videos"].([]any); ok && len(videos) > 0 {
			intent.Slots["reference_videos"] = len(videos)
		}
		if audios, ok := body["audios"].([]any); ok && len(audios) > 0 {
			intent.Slots["reference_audios"] = len(audios)
		}
	}
	for _, key := range []string{"duration", "output_format", "aspect_ratio"} {
		if value := body[key]; value != nil {
			intent.Parameters[key] = value
		}
	}
	if size, exists := body["size"]; exists && size != nil && size != "" {
		// The protocol decoder converts the two documented frame sizes to the
		// same ratios the catalog publishes. Conflicting fields have no single
		// certified interpretation for channel selection.
		var ratio string
		switch size {
		case "1280x720":
			ratio = "16:9"
		case "720x1280":
			ratio = "9:16"
		case "1:1", "adaptive":
			ratio, _ = size.(string)
		default:
			return intent, errors.New("use a video size or aspect ratio declared by the model contract")
		}
		if value, exists := intent.Parameters["aspect_ratio"]; exists && value != ratio {
			return intent, errors.New("video size and aspect_ratio must agree")
		}
		intent.Parameters["aspect_ratio"] = ratio
	}
	return intent, nil
}

// ValidateSelectedVideoChannel also covers a channel pinned by an origin task
// after initial distribution, and rechecks channel bindings before a retry.
func ValidateSelectedVideoChannel(c *gin.Context, ch *model.Channel, modelName string) *types.NewAPIError {
	constraints, ok := common.GetContextKeyType[*dto.ChannelConstraints](c, constant.ContextKeyChannelConstraints)
	if !ok {
		return nil
	}
	filter, exists := constraints.VideoFilter()
	if !exists {
		return nil
	}
	ok, failure := model.ChannelSatisfiesFilters(ch, modelName, []dto.ChannelFilter{filter})
	if ok {
		return nil
	}
	if failure == dto.FilterVideoCapability {
		err := errors.New(i18n.T(c, i18n.MsgDistributorVideoCapabilityMismatch))
		return types.NewErrorWithStatusCode(err, types.ErrorCode(failure), http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	return videoCapabilityUnavailable(c, modelName)
}

func videoCapabilityUnavailable(c *gin.Context, modelName string) *types.NewAPIError {
	group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	err := errors.New(i18n.T(c, i18n.MsgDistributorNoAvailableChannel, map[string]any{"Group": group, "Model": modelName}))
	return types.NewErrorWithStatusCode(err, types.ErrorCodeModelNotFound, http.StatusServiceUnavailable, types.ErrOptionWithSkipRetry())
}
