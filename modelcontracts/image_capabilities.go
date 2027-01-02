package modelcontracts

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	kitdto "github.com/QuantumNous/new-api/relaykit/dto"
)

var semanticKTierRe = regexp.MustCompile(`^\d+(?:\.\d+)?[kK]$`)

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

// ProjectImageOperationForCapabilities narrows one contract image operation to
// the union of capabilities actually served by matching channel declarations.
// Returns (Operation{}, false) when no capability serves op.
func ProjectImageOperationForCapabilities(op Operation, caps []kitdto.ImageModelCapability) (Operation, bool) {
	matching := make([]kitdto.ImageModelCapability, 0, len(caps))
	for _, cap := range caps {
		if cap.Validate() != nil {
			continue
		}
		if !slices.Contains(cap.Operations, op.ID) {
			continue
		}
		if op.ID == kitdto.ImageOpImageToImage &&
			(cap.EditsProtocol == "" || cap.EditsProtocol == kitdto.ImageEditsProtocolNone) {
			continue
		}
		matching = append(matching, cap)
	}
	if len(matching) == 0 {
		return Operation{}, false
	}

	cloned := cloneOperation(op)
	anySupportsAuto := slices.ContainsFunc(matching, func(c kitdto.ImageModelCapability) bool {
		return c.SupportsAutoSize()
	})
	resUnion, allDeclareRes := unionNonEmptyLower(matching, func(c kitdto.ImageModelCapability) []string {
		return c.Resolutions
	})
	verUnion, allDeclareVer := unionNonEmptyLower(matching, func(c kitdto.ImageModelCapability) []string {
		return c.Versions
	})
	maxRefs, allDeclareMaxRefs := maxPositiveInt(matching, func(c kitdto.ImageModelCapability) int {
		return c.MaxReferences
	})

	for i := range cloned.Parameters {
		param := &cloned.Parameters[i]
		switch param.Name {
		case "aspect_ratio":
			if !anySupportsAuto {
				dropAutoEnumValue(param)
			}
		case "size":
			if allKTierEnumValues(param.Enum) {
				if allDeclareRes {
					narrowEnumToSet(param, resUnion)
				}
			} else if !anySupportsAuto {
				dropAutoEnumValue(param)
			}
		case "resolution":
			if allDeclareRes {
				narrowEnumToSet(param, resUnion)
			}
		case "version":
			if allDeclareVer {
				narrowEnumToSet(param, verUnion)
			}
		}
	}

	if allDeclareRes && len(cloned.Output.Sizes) > 0 {
		filtered := make([]string, 0, len(cloned.Output.Sizes))
		for _, size := range cloned.Output.Sizes {
			trimmed := strings.TrimSpace(size)
			if semanticKTierRe.MatchString(trimmed) {
				if _, ok := resUnion[strings.ToLower(trimmed)]; ok {
					filtered = append(filtered, size)
				}
			} else {
				filtered = append(filtered, size)
			}
		}
		if len(filtered) > 0 {
			cloned.Output.Sizes = filtered
		}
	}

	if allDeclareMaxRefs && maxRefs > 0 {
		for i := range cloned.Inputs {
			input := &cloned.Inputs[i]
			if input.Type != "image" || input.Role == "mask" {
				continue
			}
			if input.Max == nil || *input.Max > maxRefs {
				v := maxRefs
				input.Max = &v
			}
			if input.Min != nil && *input.Min > maxRefs {
				v := maxRefs
				input.Min = &v
			}
		}
	}

	return cloned, true
}

func cloneOperation(op Operation) Operation {
	cloned := op
	if op.Inputs != nil {
		cloned.Inputs = make([]Input, len(op.Inputs))
		for i, input := range op.Inputs {
			inCopy := input
			if input.Min != nil {
				v := *input.Min
				inCopy.Min = &v
			}
			if input.Max != nil {
				v := *input.Max
				inCopy.Max = &v
			}
			if input.AllowedMimes != nil {
				inCopy.AllowedMimes = slices.Clone(input.AllowedMimes)
			}
			if input.MaxSizeMb != nil {
				v := *input.MaxSizeMb
				inCopy.MaxSizeMb = &v
			}
			if input.MinDurationSec != nil {
				v := *input.MinDurationSec
				inCopy.MinDurationSec = &v
			}
			if input.MaxDurationSec != nil {
				v := *input.MaxDurationSec
				inCopy.MaxDurationSec = &v
			}
			cloned.Inputs[i] = inCopy
		}
	}
	if op.InputGroups != nil {
		cloned.InputGroups = make([]InputGroup, len(op.InputGroups))
		for i, group := range op.InputGroups {
			cloned.InputGroups[i] = InputGroup{
				Slots:    slices.Clone(group.Slots),
				MinTotal: group.MinTotal,
			}
		}
	}
	if op.Parameters != nil {
		cloned.Parameters = make([]Parameter, len(op.Parameters))
		for i, param := range op.Parameters {
			pCopy := param
			if param.Enum != nil {
				pCopy.Enum = slices.Clone(param.Enum)
			}
			if param.Minimum != nil {
				v := *param.Minimum
				pCopy.Minimum = &v
			}
			if param.Maximum != nil {
				v := *param.Maximum
				pCopy.Maximum = &v
			}
			if param.Step != nil {
				v := *param.Step
				pCopy.Step = &v
			}
			if param.LimitSource != nil {
				ls := *param.LimitSource
				pCopy.LimitSource = &ls
			}
			cloned.Parameters[i] = pCopy
		}
	}
	if op.Output.Formats != nil {
		cloned.Output.Formats = slices.Clone(op.Output.Formats)
	}
	if op.Output.Sizes != nil {
		cloned.Output.Sizes = slices.Clone(op.Output.Sizes)
	}
	return cloned
}

func unionNonEmptyLower(caps []kitdto.ImageModelCapability, pick func(kitdto.ImageModelCapability) []string) (map[string]struct{}, bool) {
	union := make(map[string]struct{})
	for _, cap := range caps {
		values := pick(cap)
		if len(values) == 0 {
			return nil, false
		}
		for _, v := range values {
			trimmed := strings.ToLower(strings.TrimSpace(v))
			if trimmed != "" {
				union[trimmed] = struct{}{}
			}
		}
	}
	if len(union) == 0 {
		return nil, false
	}
	return union, true
}

func maxPositiveInt(caps []kitdto.ImageModelCapability, pick func(kitdto.ImageModelCapability) int) (int, bool) {
	maxVal := 0
	for _, cap := range caps {
		v := pick(cap)
		if v <= 0 {
			return 0, false
		}
		if v > maxVal {
			maxVal = v
		}
	}
	return maxVal, maxVal > 0
}

func allKTierEnumValues(values []any) bool {
	if len(values) == 0 {
		return false
	}
	for _, value := range values {
		s, ok := value.(string)
		if !ok || !semanticKTierRe.MatchString(strings.TrimSpace(s)) {
			return false
		}
	}
	return true
}

func dropAutoEnumValue(param *Parameter) {
	if param.Fixed != nil && strings.EqualFold(strings.TrimSpace(fmt.Sprint(param.Fixed)), "auto") {
		param.Fixed = nil
	}
	if len(param.Enum) == 0 {
		return
	}
	narrowed := make([]any, 0, len(param.Enum))
	for _, value := range param.Enum {
		if strings.EqualFold(strings.TrimSpace(fmt.Sprint(value)), "auto") {
			continue
		}
		narrowed = append(narrowed, value)
	}
	if len(narrowed) == 0 {
		return
	}
	applyNarrowedEnum(param, narrowed)
}

func narrowEnumToSet(param *Parameter, allowed map[string]struct{}) {
	if len(param.Enum) == 0 || len(allowed) == 0 {
		return
	}
	narrowed := make([]any, 0, len(param.Enum))
	for _, value := range param.Enum {
		if _, ok := allowed[strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))]; ok {
			narrowed = append(narrowed, value)
		}
	}
	if len(narrowed) == 0 {
		return
	}
	applyNarrowedEnum(param, narrowed)
}

func applyNarrowedEnum(param *Parameter, narrowed []any) {
	param.Enum = narrowed
	if len(narrowed) == 1 {
		param.Fixed = narrowed[0]
		param.Default = narrowed[0]
		return
	}
	if param.Fixed != nil && !enumContainsFold(narrowed, param.Fixed) {
		param.Fixed = nil
	}
	if param.Default == nil || !enumContainsFold(narrowed, param.Default) {
		param.Default = narrowed[0]
	}
}

func enumContainsFold(values []any, target any) bool {
	needle := strings.ToLower(strings.TrimSpace(fmt.Sprint(target)))
	for _, value := range values {
		if strings.ToLower(strings.TrimSpace(fmt.Sprint(value))) == needle {
			return true
		}
	}
	return false
}
