package modelcontracts

import (
	"fmt"
	"slices"
	"strings"
)

const (
	GPTImage26Model         = "gpt-image-2.6"
	GPTImage26ExtModel      = "gpt-image-2.6-ext"
	GPTImage26FlareModel    = "gpt-image-2.6-flare"
	GPTImage26SunburstModel = "gpt-image-2.6-sunburst"
)

// GPTImage26RouteIntent captures the validated request axes used to select
// compatible channels for the GPT Image 2.6 model family.
type GPTImage26RouteIntent struct {
	Version       string // "flare" or "sunburst"
	Resolution    string // "1k", "2k", or "4k"
	HasReferences bool
}

// GPTImage26MappingSpec describes a parsed channel model_mapping entry for
// GPT Image 2.6 family routes, including optional #-delimited directives.
type GPTImage26MappingSpec struct {
	Template           string
	Edits              string   // "", "openai_json", or "none"
	AllowedResolutions []string // empty means all 3 (1k, 2k, 4k)
	AllowedVersions    []string // empty means both (flare, sunburst)
	SizeMode           string   // "", "pixel", or "ratio"
	Size4K             string   // "", "3840", or "4096"
	HasDirectives      bool
}

// IsGPTImage26FamilyModel reports whether name identifies one of the GPT Image 2.6
// family model names handled by the shared async image route.
func IsGPTImage26FamilyModel(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case GPTImage26Model, GPTImage26ExtModel, GPTImage26FlareModel, GPTImage26SunburstModel:
		return true
	default:
		return false
	}
}

// GPTImage26FixedVersion returns the locked variant ("flare" or "sunburst") for
// dedicated variant model IDs, or "" for the unified gpt-image-2.6 entry.
func GPTImage26FixedVersion(originModel string) string {
	switch strings.ToLower(strings.TrimSpace(originModel)) {
	case GPTImage26FlareModel:
		return "flare"
	case GPTImage26SunburstModel:
		return "sunburst"
	default:
		return ""
	}
}

// ParseGPTImage26Mapping parses a model_mapping target such as
// "gpt-image-2.6-1k|gpt-image-2.6-{version}#res=2k,4k&edits=openai_json".
// Unknown directive keys or values return an error so routing fails closed.
func ParseGPTImage26Mapping(raw string) (GPTImage26MappingSpec, error) {
	trimmed := strings.TrimSpace(raw)
	tmpl, directivePart, hasHash := strings.Cut(trimmed, "#")
	spec := GPTImage26MappingSpec{
		Template:      strings.TrimSpace(tmpl),
		HasDirectives: hasHash,
	}
	if spec.Template == "" {
		return GPTImage26MappingSpec{}, fmt.Errorf("empty gpt-image-2.6 upstream model template")
	}
	if !hasHash {
		return spec, nil
	}
	if strings.TrimSpace(directivePart) == "" {
		return GPTImage26MappingSpec{}, fmt.Errorf("empty gpt-image-2.6 upstream model directive")
	}
	for entry := range strings.SplitSeq(directivePart, "&") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			return GPTImage26MappingSpec{}, fmt.Errorf("empty gpt-image-2.6 directive item")
		}
		key, val, ok := strings.Cut(entry, "=")
		if !ok {
			return GPTImage26MappingSpec{}, fmt.Errorf("invalid gpt-image-2.6 directive %q", entry)
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = strings.ToLower(strings.TrimSpace(val))
		switch key {
		case "edits":
			if val != "openai_json" && val != "none" {
				return GPTImage26MappingSpec{}, fmt.Errorf("invalid gpt-image-2.6 edits directive %q", val)
			}
			spec.Edits = val
		case "res":
			list, err := parseGPTImage26EnumList(val, []string{"1k", "2k", "4k"}, "res")
			if err != nil {
				return GPTImage26MappingSpec{}, err
			}
			spec.AllowedResolutions = list
		case "ver":
			list, err := parseGPTImage26EnumList(val, []string{"flare", "sunburst"}, "ver")
			if err != nil {
				return GPTImage26MappingSpec{}, err
			}
			spec.AllowedVersions = list
		case "size":
			if val != "pixel" && val != "ratio" {
				return GPTImage26MappingSpec{}, fmt.Errorf("invalid gpt-image-2.6 size directive %q", val)
			}
			spec.SizeMode = val
		case "size4k":
			if val != "3840" && val != "4096" {
				return GPTImage26MappingSpec{}, fmt.Errorf("invalid gpt-image-2.6 size4k directive %q", val)
			}
			spec.Size4K = val
		default:
			return GPTImage26MappingSpec{}, fmt.Errorf("unknown gpt-image-2.6 directive %q", key)
		}
	}
	return spec, nil
}

func parseGPTImage26EnumList(raw string, allowed []string, label string) ([]string, error) {
	if raw == "" {
		return nil, fmt.Errorf("empty gpt-image-2.6 %s directive", label)
	}
	var out []string
	for item := range strings.SplitSeq(raw, ",") {
		v := strings.TrimSpace(item)
		if !slices.Contains(allowed, v) {
			return nil, fmt.Errorf("invalid gpt-image-2.6 %s value %q", label, v)
		}
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out, nil
}

// IsNativeExt reports whether this mapping targets the native combined Ext
// payload shape (version + resolution + ratio size + optional image_urls).
func (s GPTImage26MappingSpec) IsNativeExt() bool {
	if strings.ContainsAny(s.Template, "|{}") {
		return false
	}
	if !strings.EqualFold(s.Template, GPTImage26ExtModel) {
		return false
	}
	return s.Edits != "openai_json" && s.SizeMode == "" && s.Size4K == ""
}

// Allows reports whether this mapping accepts the given request intent.
func (s GPTImage26MappingSpec) Allows(intent *GPTImage26RouteIntent) bool {
	if intent == nil {
		return true
	}
	if len(s.AllowedResolutions) > 0 {
		res := strings.ToLower(strings.TrimSpace(intent.Resolution))
		if res == "" {
			res = "1k"
		}
		if !slices.Contains(s.AllowedResolutions, res) {
			return false
		}
	}
	if len(s.AllowedVersions) > 0 {
		ver := strings.ToLower(strings.TrimSpace(intent.Version))
		if ver == "" {
			ver = "flare"
		}
		if !slices.Contains(s.AllowedVersions, ver) {
			return false
		}
	}
	if s.Edits == "none" && intent.HasReferences {
		return false
	}
	return true
}

// GPTImage26ChannelMatchesIntent evaluates a channel's mapped upstream model
// against the request intent. An empty mapping keeps legacy pass-through
// behavior; a malformed directive fails closed.
func GPTImage26ChannelMatchesIntent(mappedModel string, intent *GPTImage26RouteIntent) bool {
	if intent == nil || strings.TrimSpace(mappedModel) == "" {
		return true
	}
	spec, err := ParseGPTImage26Mapping(mappedModel)
	if err != nil {
		return false
	}
	return spec.Allows(intent)
}
