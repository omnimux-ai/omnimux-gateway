package sora

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

// geminiPixelSizeHost is GoEasy's OpenAI-compatible sync image host. Channels on
// this host are type 1 (OpenAI); their Gemini-family image SKUs only accept an
// explicit pixel `size` ("auto" or WIDTHxHEIGHT) and reject the ratio `size` /
// `quality` resolution tier contract that APIMart and EvoLink expect, so the
// relay rewrites the body before it leaves the gateway.
const geminiPixelSizeHost = "api.goeasyapi.xyz"

// geminiImageNeedsPixelSize reports whether the attempt targets GoEasy's sync
// `/v1/images/generations` endpoint.
func geminiImageNeedsPixelSize(info *relaycommon.RelayInfo) bool {
	if info == nil || info.ChannelMeta == nil {
		return false
	}
	parsed, err := url.Parse(strings.TrimSpace(info.ChannelBaseUrl))
	if err != nil {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == geminiPixelSizeHost || strings.HasSuffix(host, "."+geminiPixelSizeHost)
}

// geminiImageRatioBasePixels maps each public aspect ratio to the 1K-tier pixel
// box. Higher resolution tiers scale the same box by their tier multiplier so
// the output keeps the requested ratio at the requested tier.
var geminiImageRatioBasePixels = map[string][2]int{
	"1:1":  {1024, 1024},
	"2:3":  {848, 1264},
	"3:2":  {1264, 848},
	"3:4":  {896, 1200},
	"4:3":  {1200, 896},
	"4:5":  {928, 1152},
	"5:4":  {1152, 928},
	"9:16": {768, 1376},
	"16:9": {1376, 768},
	"21:9": {1536, 672},
	"1:4":  {512, 2048},
	"4:1":  {2048, 512},
	"1:8":  {256, 2048},
	"8:1":  {2048, 256},
}

func geminiImageTierScale(tier string) int {
	switch strings.ToLower(strings.TrimSpace(tier)) {
	case "2k":
		return 2
	case "4k":
		return 4
	case "8k":
		return 8
	default:
		return 1
	}
}

// isGeminiPixelSize reports whether value already is a WIDTHxHEIGHT pixel size.
func isGeminiPixelSize(value string) bool {
	width, height, found := strings.Cut(strings.ToLower(strings.TrimSpace(value)), "x")
	if !found {
		return false
	}
	for _, part := range []string{width, height} {
		if part == "" {
			return false
		}
		if _, err := strconv.Atoi(part); err != nil {
			return false
		}
	}
	return true
}

func lookupChannelImageCapability(info *relaycommon.RelayInfo) (kitdto.ImageModelCapability, bool) {
	if info == nil || info.ChannelMeta == nil {
		return kitdto.ImageModelCapability{}, false
	}
	return info.ChannelOtherSettings.LookupImageCapability(info.OriginModelName)
}

// imageUsesGeminiPixelSize prefers the declarative channel capability and falls
// back to the legacy host check only while a channel lacks image_capabilities.
func imageUsesGeminiPixelSize(info *relaycommon.RelayInfo) bool {
	if cap, ok := lookupChannelImageCapability(info); ok {
		return cap.SizeMode == kitdto.ImageSizeModeGeminiPixel
	}
	return geminiImageNeedsPixelSize(info)
}

// validateGeminiPixelSizeImageRequest rejects size/aspect_ratio values the
// pixel-size host cannot translate. It runs before pre-consumption so an
// unsupported value is a readable local 400 instead of a build-stage 500.
func validateGeminiPixelSizeImageRequest(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	if !imageUsesGeminiPixelSize(info) {
		return nil
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(info.GetUpstreamModelName())), "gemini-") {
		return nil
	}
	var raw map[string]any
	if err := common.UnmarshalBodyReusable(c, &raw); err != nil || raw == nil {
		return nil
	}
	normalized := map[string]string{}
	for _, key := range []string{"size", "aspect_ratio"} {
		value, ok := raw[key].(string)
		if !ok {
			continue
		}
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" || value == "auto" || isGeminiPixelSize(value) {
			continue
		}
		if _, ok := geminiImageRatioBasePixels[value]; !ok {
			return service.TaskErrorWrapperLocal(fmt.Errorf("%s %q is not supported by the upstream image contract", key, value), "invalid_request", http.StatusBadRequest)
		}
		normalized[key] = value
	}
	if sizeRatio, hasSize := normalized["size"]; hasSize {
		if aspectRatio, hasAspect := normalized["aspect_ratio"]; hasAspect && sizeRatio != aspectRatio {
			return service.TaskErrorWrapperLocal(fmt.Errorf("size %q and aspect_ratio %q must match", sizeRatio, aspectRatio), "invalid_request", http.StatusBadRequest)
		}
	}
	return nil
}

// rewriteGeminiImagePixelSize rewrites a Gemini-family image body into the pixel
// size contract GoEasy's sync endpoint accepts. Bodies for any other upstream
// model are left untouched, so gpt-image-2.6 and seedream-5-5 keep their
// existing wire format on the same channel.
func rewriteGeminiImagePixelSize(body map[string]any) error {
	model, _ := body["model"].(string)
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "gemini-") {
		return nil
	}
	pixels := ""
	ratio := ""
	for _, key := range []string{"size", "aspect_ratio"} {
		value, ok := body[key].(string)
		if !ok {
			continue
		}
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" || value == "auto" {
			continue
		}
		if isGeminiPixelSize(value) {
			if pixels == "" {
				pixels = value
			}
			continue
		}
		if ratio == "" {
			ratio = value
		}
	}
	tier := ""
	for _, key := range []string{"quality", "resolution"} {
		value, ok := body[key].(string)
		if !ok || strings.TrimSpace(value) == "" {
			continue
		}
		// quality on these models may carry the gateway's resolution tier
		// (1K/2K/4K/8K) or the public OpenAI quality word (low/medium/high).
		// Only the tier is consumed; an OpenAI quality word stays in the body.
		if !isGeminiTier(value) {
			continue
		}
		tier = value
		break
	}
	if pixels == "" {
		box := [2]int{1024, 1024}
		if ratio != "" {
			base, ok := geminiImageRatioBasePixels[ratio]
			if !ok {
				return fmt.Errorf("size %q is not supported by the upstream image contract", ratio)
			}
			box = base
		}
		scale := geminiImageTierScale(tier)
		pixels = fmt.Sprintf("%dx%d", box[0]*scale, box[1]*scale)
	}
	body["size"] = pixels
	if value, ok := body["quality"].(string); ok && isGeminiTier(value) {
		delete(body, "quality")
	}
	delete(body, "resolution")
	delete(body, "aspect_ratio")
	delete(body, "official_fallback")
	return nil
}

func isGeminiTier(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1k", "2k", "4k", "8k":
		return true
	default:
		return false
	}
}
