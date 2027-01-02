package modelcontracts

import (
	"slices"
	"strings"

	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
)

// ImageRouteIntent captures the normalized operation and constraint axes used
// to filter image channels before dispatch.
type ImageRouteIntent struct {
	Model          string
	Operation      string // text_to_image | image_to_image | image_upscale | layer_decomposition
	Version        string // flare | sunburst for GPT Image 2.6 family
	Resolution     string // lowercase tier: 1k | 1.5k | 2k | 4k | 8k
	ReferenceCount int
}

// ToGPTImage26Intent converts the unified intent into the legacy GPT Image 2.6
// intent for compatibility evaluation during staged rollout.
func (i *ImageRouteIntent) ToGPTImage26Intent() *GPTImage26RouteIntent {
	if i == nil {
		return nil
	}
	return &GPTImage26RouteIntent{
		Version:       i.Version,
		Resolution:    i.Resolution,
		HasReferences: i.Operation == kitdto.ImageOpImageToImage || i.ReferenceCount > 0,
	}
}

// ImageCapabilityAllows evaluates a validated channel model capability against
// the normalized request intent.
func ImageCapabilityAllows(capability kitdto.ImageModelCapability, intent *ImageRouteIntent) bool {
	if err := capability.Validate(); err != nil {
		return false
	}
	if intent == nil {
		return true
	}
	op := strings.TrimSpace(intent.Operation)
	if op == "" {
		return false
	}
	if !slices.Contains(capability.Operations, op) {
		return false
	}
	if op == kitdto.ImageOpImageToImage {
		if capability.EditsProtocol == "" || capability.EditsProtocol == kitdto.ImageEditsProtocolNone {
			return false
		}
		if capability.MaxReferences > 0 && intent.ReferenceCount > capability.MaxReferences {
			return false
		}
	}
	if len(capability.Resolutions) > 0 && strings.TrimSpace(intent.Resolution) != "" {
		res := strings.ToLower(strings.TrimSpace(intent.Resolution))
		if !slices.Contains(capability.Resolutions, res) {
			return false
		}
	}
	if len(capability.Versions) > 0 && strings.TrimSpace(intent.Version) != "" {
		ver := strings.ToLower(strings.TrimSpace(intent.Version))
		if !slices.Contains(capability.Versions, ver) {
			return false
		}
	}
	return true
}
