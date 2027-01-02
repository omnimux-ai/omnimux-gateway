package middleware

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/modelcontracts"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

var imageKTierSizeRe = regexp.MustCompile(`^\d+(?:\.\d+)?k$`)
var imageAspectRatioValueRe = regexp.MustCompile(`^\d+:\d+$`)

// Legacy 2.5 models are governed by ImageTaskContract and standard_image_request
// rather than channels.settings.$.image_capabilities.
func isLegacyImageTaskContractModel(modelName string) bool {
	switch strings.ToLower(strings.TrimSpace(modelName)) {
	case "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst":
		return true
	default:
		return false
	}
}

func isManagedImageModel(modelName string) bool {
	if isLegacyImageTaskContractModel(modelName) {
		return false
	}
	if modelcontracts.IsGPTImage26FamilyModel(modelName) {
		return true
	}
	contract, ok := modelcontracts.For(modelName)
	return ok && contract.Family == "image"
}

func isImageCapabilityFilterPath(path string) bool {
	if strings.HasPrefix(path, "/v1/images/") || strings.HasPrefix(path, "/pg/influencer/") {
		return true
	}
	return false
}

func prepareImageCapabilityFilter(c *gin.Context, modelName string) *types.NewAPIError {
	if c == nil || c.Request == nil || c.Request.Method != http.MethodPost {
		return nil
	}
	if !isManagedImageModel(modelName) || !isImageCapabilityFilterPath(c.Request.URL.Path) {
		return nil
	}

	raw := map[string]any{}
	if storage, err := common.GetBodyStorage(c); err == nil {
		if bodyBytes, readErr := storage.Bytes(); readErr == nil && len(bodyBytes) > 0 {
			var decoded map[string]any
			if unmarshalErr := common.Unmarshal(bodyBytes, &decoded); unmarshalErr == nil && decoded != nil {
				raw = decoded
			}
		}
	}

	version := ""
	if modelcontracts.IsGPTImage26FamilyModel(modelName) {
		fixedVer := modelcontracts.GPTImage26FixedVersion(modelName)
		version = "flare"
		if fixedVer != "" {
			version = fixedVer
		}
		if value, exists := raw["version"]; exists && value != nil {
			if rawVer, ok := value.(string); ok {
				ver := strings.ToLower(strings.TrimSpace(rawVer))
				if ver != "" {
					if fixedVer != "" && ver != fixedVer {
						return types.NewErrorWithStatusCode(
							fmt.Errorf("%s does not accept version %q", modelName, rawVer),
							types.ErrorCodeInvalidRequest,
							http.StatusBadRequest,
							types.ErrOptionWithSkipRetry(),
						)
					}
					version = ver
				}
			}
		}
	}

	resolution := ""
	if modelcontracts.IsGPTImage26FamilyModel(modelName) {
		resolution = "1k"
	}
	if value, exists := raw["resolution"]; exists && value != nil {
		if rawRes, ok := value.(string); ok {
			if res := strings.ToLower(strings.TrimSpace(rawRes)); res != "" {
				if modelcontracts.IsGPTImage26FamilyModel(modelName) && res != "1k" && res != "2k" && res != "4k" {
					return types.NewErrorWithStatusCode(
						fmt.Errorf("gpt-image-2.6 resolution must be one of 1k, 2k, 4k"),
						types.ErrorCodeInvalidRequest,
						http.StatusBadRequest,
						types.ErrOptionWithSkipRetry(),
					)
				}
				resolution = res
			}
		}
	} else if rawSize, ok := raw["size"].(string); ok {
		size := strings.ToLower(strings.TrimSpace(rawSize))
		if imageKTierSizeRe.MatchString(size) {
			resolution = size
		}
	}

	aspectRatio := extractImageAspectRatio(raw)
	quality := extractOptionalLowerString(raw, "quality")
	complexity := extractOptionalLowerString(raw, "complexity")
	outputFormat := extractOptionalLowerString(raw, "output_format")
	background := extractOptionalLowerString(raw, "background")
	thinkingLevel := extractOptionalLowerString(raw, "thinking_level")
	mediaResolution := extractOptionalLowerString(raw, "media_resolution")
	count := extractImageCount(raw)

	operation, refCount := classifyImageOperation(c.Request.URL.Path, modelName, raw)
	service.GetChannelConstraints(c).AddFilter(taskdto.ChannelFilter{
		Kind: taskdto.FilterImageCapability,
		ImageRequest: &modelcontracts.ImageRouteIntent{
			Model:           modelName,
			Operation:       operation,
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
			ReferenceCount:  refCount,
		},
	})
	return nil
}

func extractOptionalLowerString(raw map[string]any, key string) string {
	val, ok := raw[key].(string)
	if !ok {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(val))
}

func extractImageAspectRatio(raw map[string]any) string {
	if ar := extractOptionalLowerString(raw, "aspect_ratio"); ar != "" {
		return ar
	}
	sz := extractOptionalLowerString(raw, "size")
	if sz == "auto" || imageAspectRatioValueRe.MatchString(sz) {
		return sz
	}
	return ""
}

func extractImageCount(raw map[string]any) int {
	val, exists := raw["n"]
	if !exists || val == nil {
		return 0
	}
	if n, ok := val.(float64); ok && n >= 1 {
		return int(n)
	}
	return 0
}

func classifyImageOperation(path, modelName string, raw map[string]any) (string, int) {
	mapsToCheck := collectNestedParamMaps(raw)
	refCount := countImageReferences(mapsToCheck)

	if strings.EqualFold(strings.TrimSpace(modelName), "volc-image-upscale") {
		return kitdto.ImageOpImageUpscale, refCount
	}
	for _, m := range mapsToCheck {
		if enabled, ok := m["layer_decomposition"].(bool); ok && enabled {
			return kitdto.ImageOpLayerDecomposition, refCount
		}
		for _, key := range []string{"mode", "generation_type", "task"} {
			val, ok := m[key].(string)
			if !ok {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(val)) {
			case "upscale", "image_upscale":
				return kitdto.ImageOpImageUpscale, refCount
			case "layer_decomposition", "image_layer_decomposition":
				return kitdto.ImageOpLayerDecomposition, refCount
			}
		}
	}
	if strings.Contains(path, "/images/edits") || refCount > 0 {
		return kitdto.ImageOpImageToImage, refCount
	}
	return kitdto.ImageOpTextToImage, 0
}

func collectNestedParamMaps(raw map[string]any) []map[string]any {
	if raw == nil {
		return nil
	}
	maps := []map[string]any{raw}
	var walk func(m map[string]any, depth int)
	walk = func(m map[string]any, depth int) {
		if depth >= 4 {
			return
		}
		for _, nestedKey := range []string{"metadata", "parameters"} {
			nested, ok := m[nestedKey].(map[string]any)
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

func countImageReferences(mapsToCheck []map[string]any) int {
	refKeys := []string{"image_urls", "images", "image", "image_url", "input_reference", "input_image", "input_images"}
	count := 0
	for _, m := range mapsToCheck {
		for _, key := range refKeys {
			val, exists := m[key]
			if !exists || val == nil {
				continue
			}
			switch typed := val.(type) {
			case string:
				if strings.TrimSpace(typed) != "" {
					count++
				}
			case []any:
				for _, item := range typed {
					switch elem := item.(type) {
					case string:
						if strings.TrimSpace(elem) != "" {
							count++
						}
					case map[string]any:
						if len(elem) > 0 {
							count++
						}
					}
				}
			case map[string]any:
				if len(typed) > 0 {
					count++
				}
			}
		}
	}
	return count
}
