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
	Model           string
	Operation       string // text_to_image | image_to_image | image_upscale | layer_decomposition
	Version         string // flare | sunburst for GPT Image 2.6 family
	Resolution      string // lowercase tier: 1k | 1.5k | 2k | 4k | 8k
	AspectRatio     string // lowercase "auto" or W:H ratio
	Quality         string
	Complexity      string
	OutputFormat    string
	Background      string
	ThinkingLevel   string
	MediaResolution string
	Count           int
	HasSeed         bool
	HasSize         bool
	HasResolution   bool
	HasVersion      bool
	ReferenceCount  int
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
	if len(capability.UnsupportedParams) > 0 {
		if strings.TrimSpace(intent.Quality) != "" && slices.Contains(capability.UnsupportedParams, "quality") {
			return false
		}
		if strings.TrimSpace(intent.Complexity) != "" && slices.Contains(capability.UnsupportedParams, "complexity") {
			return false
		}
		if strings.TrimSpace(intent.OutputFormat) != "" && slices.Contains(capability.UnsupportedParams, "output_format") {
			return false
		}
		if strings.TrimSpace(intent.Background) != "" && slices.Contains(capability.UnsupportedParams, "background") {
			return false
		}
		if strings.TrimSpace(intent.ThinkingLevel) != "" && slices.Contains(capability.UnsupportedParams, "thinking_level") {
			return false
		}
		if strings.TrimSpace(intent.MediaResolution) != "" && slices.Contains(capability.UnsupportedParams, "media_resolution") {
			return false
		}
		if strings.TrimSpace(intent.AspectRatio) != "" && slices.Contains(capability.UnsupportedParams, "aspect_ratio") {
			return false
		}
		if intent.Count > 1 && slices.Contains(capability.UnsupportedParams, "n") {
			return false
		}
		if intent.HasSeed && slices.Contains(capability.UnsupportedParams, "seed") {
			return false
		}
		if intent.HasSize && slices.Contains(capability.UnsupportedParams, "size") {
			return false
		}
		if intent.HasResolution && slices.Contains(capability.UnsupportedParams, "resolution") {
			return false
		}
		if intent.HasVersion && slices.Contains(capability.UnsupportedParams, "version") {
			return false
		}
	}
	if ratio := strings.ToLower(strings.TrimSpace(intent.AspectRatio)); ratio != "" && len(capability.AspectRatios) > 0 {
		if !slices.ContainsFunc(capability.AspectRatios, func(allowed string) bool {
			return strings.EqualFold(strings.TrimSpace(allowed), ratio)
		}) {
			return false
		}
	}
	return true
}

// ImageCapabilitiesEquivalent reports whether two declarations expose the same
// normalized operations, protocol, size behavior, ratios, resolutions, versions,
// unsupported parameters, and reference ceiling.
func ImageCapabilitiesEquivalent(a, b kitdto.ImageModelCapability) bool {
	return imageCapabilitySignature(a) == imageCapabilitySignature(b)
}

func imageCapabilitySignature(c kitdto.ImageModelCapability) string {
	ops := normalizedSortedSlice(c.Operations, false)
	res := normalizedSortedSlice(c.Resolutions, true)
	vers := normalizedSortedSlice(c.Versions, true)
	ratios := normalizedSortedSlice(c.AspectRatios, true)
	unsupported := normalizedSortedSlice(c.UnsupportedParams, true)
	edits := strings.TrimSpace(c.EditsProtocol)
	if edits == "" {
		edits = kitdto.ImageEditsProtocolNone
	}
	sizeMode := strings.TrimSpace(c.SizeMode)
	if sizeMode == "" {
		sizeMode = kitdto.ImageSizeModeRatio
	}
	return fmt.Sprintf("ops=%s|edits=%s|size=%s|4k=%s|res=%s|ver=%s|ar=%s|unsup=%s|max=%d",
		strings.Join(ops, ","),
		edits,
		sizeMode,
		strings.TrimSpace(c.Size4K),
		strings.Join(res, ","),
		strings.Join(vers, ","),
		strings.Join(ratios, ","),
		strings.Join(unsupported, ","),
		c.MaxReferences,
	)
}

func normalizedSortedSlice(values []string, lower bool) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for _, value := range values {
		v := strings.TrimSpace(value)
		if lower {
			v = strings.ToLower(v)
		}
		if v != "" {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ProjectImageOperationForCapabilities narrows one contract image operation to
// the strict intersection supported by every matching channel declaration so
// mixed groups never advertise parameters or modes rejected by a sibling channel.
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
	allSupportsAuto := !slices.ContainsFunc(matching, func(c kitdto.ImageModelCapability) bool {
		return !c.SupportsAutoSize()
	})
	resSet, hasResSet := intersectDeclaredLower(matching, func(c kitdto.ImageModelCapability) []string {
		return c.Resolutions
	})
	if hasResSet && len(resSet) == 0 {
		return Operation{}, false
	}
	verSet, hasVerSet := intersectDeclaredLower(matching, func(c kitdto.ImageModelCapability) []string {
		return c.Versions
	})
	if hasVerSet && len(verSet) == 0 {
		return Operation{}, false
	}
	ratioSet, hasRatioSet := intersectDeclaredLower(matching, func(c kitdto.ImageModelCapability) []string {
		return c.AspectRatios
	})
	if hasRatioSet && len(ratioSet) == 0 {
		return Operation{}, false
	}
	unsupportedSet := unionAnyLower(matching, func(c kitdto.ImageModelCapability) []string {
		return c.UnsupportedParams
	})
	minMaxRefs, hasMaxRefs := minPositiveInt(matching, func(c kitdto.ImageModelCapability) int {
		return c.MaxReferences
	})

	if len(unsupportedSet) > 0 && len(cloned.Parameters) > 0 {
		kept := make([]Parameter, 0, len(cloned.Parameters))
		for _, param := range cloned.Parameters {
			if _, drop := unsupportedSet[strings.ToLower(strings.TrimSpace(param.Name))]; drop {
				continue
			}
			kept = append(kept, param)
		}
		cloned.Parameters = kept
	}

	for i := range cloned.Parameters {
		param := &cloned.Parameters[i]
		switch param.Name {
		case "aspect_ratio":
			if hasRatioSet && !narrowEnumToSet(param, ratioSet) {
				return Operation{}, false
			}
			if !allSupportsAuto && !dropAutoEnumValue(param) {
				return Operation{}, false
			}
		case "size":
			if allKTierEnumValues(param.Enum) {
				if hasResSet && !narrowEnumToSet(param, resSet) {
					return Operation{}, false
				}
			} else {
				if hasRatioSet && !narrowEnumToSet(param, ratioSet) {
					return Operation{}, false
				}
				if !allSupportsAuto && !dropAutoEnumValue(param) {
					return Operation{}, false
				}
			}
		case "resolution":
			if hasResSet && !narrowEnumToSet(param, resSet) {
				return Operation{}, false
			}
		case "version":
			if hasVerSet && !narrowEnumToSet(param, verSet) {
				return Operation{}, false
			}
		}
	}

	if hasResSet && len(cloned.Output.Sizes) > 0 {
		filtered := make([]string, 0, len(cloned.Output.Sizes))
		hadKTier := false
		keptKTier := false
		for _, size := range cloned.Output.Sizes {
			trimmed := strings.TrimSpace(size)
			if semanticKTierRe.MatchString(trimmed) {
				hadKTier = true
				if _, ok := resSet[strings.ToLower(trimmed)]; ok {
					keptKTier = true
					filtered = append(filtered, size)
				}
			} else {
				filtered = append(filtered, size)
			}
		}
		if hadKTier && !keptKTier && len(filtered) == 0 {
			return Operation{}, false
		}
		cloned.Output.Sizes = filtered
	}

	if hasMaxRefs && minMaxRefs > 0 {
		for i := range cloned.Inputs {
			input := &cloned.Inputs[i]
			if input.Type != "image" || input.Role == "mask" {
				continue
			}
			if input.Max == nil || *input.Max > minMaxRefs {
				v := minMaxRefs
				input.Max = &v
			}
			if input.Min != nil && *input.Min > minMaxRefs {
				v := minMaxRefs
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

func intersectDeclaredLower(caps []kitdto.ImageModelCapability, pick func(kitdto.ImageModelCapability) []string) (map[string]struct{}, bool) {
	var intersection map[string]struct{}
	for _, cap := range caps {
		values := pick(cap)
		if len(values) == 0 {
			continue
		}
		current := make(map[string]struct{}, len(values))
		for _, v := range values {
			trimmed := strings.ToLower(strings.TrimSpace(v))
			if trimmed != "" {
				current[trimmed] = struct{}{}
			}
		}
		if len(current) == 0 {
			continue
		}
		if intersection == nil {
			intersection = current
			continue
		}
		for k := range intersection {
			if _, ok := current[k]; !ok {
				delete(intersection, k)
			}
		}
	}
	return intersection, intersection != nil
}

func unionAnyLower(caps []kitdto.ImageModelCapability, pick func(kitdto.ImageModelCapability) []string) map[string]struct{} {
	union := make(map[string]struct{})
	for _, cap := range caps {
		for _, v := range pick(cap) {
			trimmed := strings.ToLower(strings.TrimSpace(v))
			if trimmed != "" {
				union[trimmed] = struct{}{}
			}
		}
	}
	return union
}

func minPositiveInt(caps []kitdto.ImageModelCapability, pick func(kitdto.ImageModelCapability) int) (int, bool) {
	minVal := 0
	for _, cap := range caps {
		v := pick(cap)
		if v <= 0 {
			continue
		}
		if minVal == 0 || v < minVal {
			minVal = v
		}
	}
	return minVal, minVal > 0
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

func dropAutoEnumValue(param *Parameter) bool {
	if param.Fixed != nil && strings.EqualFold(strings.TrimSpace(fmt.Sprint(param.Fixed)), "auto") {
		param.Fixed = nil
	}
	if len(param.Enum) == 0 {
		return true
	}
	narrowed := make([]any, 0, len(param.Enum))
	for _, value := range param.Enum {
		if strings.EqualFold(strings.TrimSpace(fmt.Sprint(value)), "auto") {
			continue
		}
		narrowed = append(narrowed, value)
	}
	if len(narrowed) == 0 {
		return false
	}
	applyNarrowedEnum(param, narrowed)
	return true
}

func narrowEnumToSet(param *Parameter, allowed map[string]struct{}) bool {
	if len(param.Enum) == 0 {
		return true
	}
	if len(allowed) == 0 {
		return false
	}
	narrowed := make([]any, 0, len(param.Enum))
	for _, value := range param.Enum {
		if _, ok := allowed[strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))]; ok {
			narrowed = append(narrowed, value)
		}
	}
	if len(narrowed) == 0 {
		return false
	}
	applyNarrowedEnum(param, narrowed)
	return true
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
