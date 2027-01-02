package dto

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var imageAspectRatioRe = regexp.MustCompile(`^\d+:\d+$`)

var ValidImageUnsupportedParams = []string{
	"aspect_ratio",
	"size",
	"resolution",
	"quality",
	"complexity",
	"background",
	"thinking_level",
	"media_resolution",
	"output_format",
	"seed",
	"n",
	"version",
}

const (
	ImageOpTextToImage        = "text_to_image"
	ImageOpImageToImage       = "image_to_image"
	ImageOpImageUpscale       = "image_upscale"
	ImageOpLayerDecomposition = "layer_decomposition"

	ImageEditsProtocolNone            = "none"
	ImageEditsProtocolImageURLsJSON   = "image_urls_json"
	ImageEditsProtocolOpenAIJSONEdits = "openai_json_edits"
	ImageEditsProtocolOpenAIMultipart = "openai_multipart"

	ImageSizeModeRatio       = "ratio"
	ImageSizeModePixel       = "pixel"
	ImageSizeModeGeminiPixel = "gemini_pixel"
	ImageSizeModeTierOnly    = "tier_only"
)

// ImageModelCapability declares the verified operations and wire protocol for
// one public image model on a physical channel.
type ImageModelCapability struct {
	Operations        []string `json:"operations"`
	EditsProtocol     string   `json:"edits_protocol,omitempty"`
	SizeMode          string   `json:"size_mode,omitempty"`
	Size4K            string   `json:"size_4k,omitempty"`
	Resolutions       []string `json:"resolutions,omitempty"`
	Versions          []string `json:"versions,omitempty"`
	AspectRatios      []string `json:"aspect_ratios,omitempty"`
	UnsupportedParams []string `json:"unsupported_params,omitempty"`
	MaxReferences     int      `json:"max_references,omitempty"`
}

// SupportsAutoSize reports whether the channel's upstream wire protocol preserves
// an explicit "auto" aspect ratio rather than collapsing it to a fixed pixel box.
func (c ImageModelCapability) SupportsAutoSize() bool {
	if slices.Contains(c.UnsupportedParams, "aspect_ratio") {
		return false
	}
	switch c.SizeMode {
	case ImageSizeModePixel, ImageSizeModeGeminiPixel, ImageSizeModeTierOnly:
		return false
	}
	if len(c.AspectRatios) > 0 {
		return slices.ContainsFunc(c.AspectRatios, func(ratio string) bool {
			return strings.EqualFold(strings.TrimSpace(ratio), "auto")
		})
	}
	return true
}

// Validate enforces structural invariants for one model capability declaration.
func (c ImageModelCapability) Validate() error {
	if len(c.Operations) == 0 {
		return fmt.Errorf("image_capabilities operations must not be empty")
	}
	seenOps := make(map[string]struct{}, len(c.Operations))
	hasI2I := false
	for _, op := range c.Operations {
		switch op {
		case ImageOpTextToImage, ImageOpImageToImage, ImageOpImageUpscale, ImageOpLayerDecomposition:
		default:
			return fmt.Errorf("invalid image_capabilities operation %q", op)
		}
		if _, dup := seenOps[op]; dup {
			return fmt.Errorf("duplicate image_capabilities operation %q", op)
		}
		seenOps[op] = struct{}{}
		if op == ImageOpImageToImage {
			hasI2I = true
		}
	}

	switch c.EditsProtocol {
	case "", ImageEditsProtocolNone:
		if hasI2I {
			return fmt.Errorf("image_to_image requires a supported edits_protocol")
		}
	case ImageEditsProtocolImageURLsJSON, ImageEditsProtocolOpenAIJSONEdits:
		if !hasI2I {
			return fmt.Errorf("edits_protocol %q requires image_to_image operation", c.EditsProtocol)
		}
	case ImageEditsProtocolOpenAIMultipart:
		return fmt.Errorf("edits_protocol %q is not yet supported by the image adaptor", c.EditsProtocol)
	default:
		return fmt.Errorf("invalid image_capabilities edits_protocol %q", c.EditsProtocol)
	}

	switch c.SizeMode {
	case "", ImageSizeModeRatio, ImageSizeModePixel, ImageSizeModeGeminiPixel, ImageSizeModeTierOnly:
	default:
		return fmt.Errorf("invalid image_capabilities size_mode %q", c.SizeMode)
	}

	switch c.Size4K {
	case "":
	case "3840", "4096":
		if c.SizeMode != ImageSizeModePixel {
			return fmt.Errorf("image_capabilities size_4k requires size_mode %q", ImageSizeModePixel)
		}
	default:
		return fmt.Errorf("invalid image_capabilities size_4k %q", c.Size4K)
	}

	if err := validateUniqueEnumSlice(c.Resolutions, []string{"1k", "1.5k", "2k", "4k", "8k"}, "resolution"); err != nil {
		return err
	}
	if err := validateUniqueEnumSlice(c.Versions, []string{"flare", "sunburst"}, "version"); err != nil {
		return err
	}
	if err := validateUniqueAspectRatios(c.AspectRatios); err != nil {
		return err
	}
	if err := validateUniqueEnumSlice(c.UnsupportedParams, ValidImageUnsupportedParams, "unsupported_param"); err != nil {
		return err
	}
	if len(c.AspectRatios) > 0 && slices.Contains(c.UnsupportedParams, "aspect_ratio") {
		return fmt.Errorf("image_capabilities cannot declare aspect_ratios while marking aspect_ratio unsupported")
	}
	if c.MaxReferences < 0 {
		return fmt.Errorf("image_capabilities max_references must be non-negative")
	}
	return nil
}

func validateUniqueAspectRatios(values []string) error {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value != "auto" {
			if !imageAspectRatioRe.MatchString(value) {
				return fmt.Errorf("invalid image_capabilities aspect_ratio %q", value)
			}
			parts := strings.Split(value, ":")
			if len(parts) != 2 || strings.TrimLeft(parts[0], "0") == "" || strings.TrimLeft(parts[1], "0") == "" {
				return fmt.Errorf("invalid image_capabilities aspect_ratio %q", value)
			}
		}
		if _, dup := seen[value]; dup {
			return fmt.Errorf("duplicate image_capabilities aspect_ratio %q", value)
		}
		seen[value] = struct{}{}
	}
	return nil
}

func validateUniqueEnumSlice(values, allowed []string, label string) error {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if !slices.Contains(allowed, value) {
			return fmt.Errorf("invalid image_capabilities %s %q", label, value)
		}
		if _, dup := seen[value]; dup {
			return fmt.Errorf("duplicate image_capabilities %s %q", label, value)
		}
		seen[value] = struct{}{}
	}
	return nil
}

// ValidateImageCapabilities validates all per-model entries stored under
// ChannelOtherSettings.ImageCapabilities.
func (s *ChannelOtherSettings) ValidateImageCapabilities() error {
	if s == nil || len(s.ImageCapabilities) == 0 {
		return nil
	}
	for modelName, capability := range s.ImageCapabilities {
		if strings.TrimSpace(modelName) == "" {
			return fmt.Errorf("image_capabilities model key must not be empty")
		}
		if err := capability.Validate(); err != nil {
			return fmt.Errorf("image_capabilities[%q]: %w", modelName, err)
		}
	}
	return nil
}

// LookupImageCapability returns the declared capability for modelName, checking
// the exact spelling first and falling back to a dot/hyphen normalized key.
func (s ChannelOtherSettings) LookupImageCapability(modelName string) (ImageModelCapability, bool) {
	if len(s.ImageCapabilities) == 0 {
		return ImageModelCapability{}, false
	}
	trimmed := strings.TrimSpace(modelName)
	if capability, ok := s.ImageCapabilities[trimmed]; ok {
		return capability, true
	}
	normalized := strings.ReplaceAll(strings.ToLower(trimmed), ".", "-")
	if capability, ok := s.ImageCapabilities[normalized]; ok {
		return capability, true
	}
	return ImageModelCapability{}, false
}
