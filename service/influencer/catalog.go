package influencer

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

var (
	//go:embed data/presets_builtin.json
	builtinPresetsBytes []byte
	//go:embed data/motion_explore_web.json
	builtinWebExploreBytes []byte
	//go:embed data/styling_presets.json
	stylingPresetsBytes []byte
	//go:embed data/motion_visual_styles.json
	motionVisualStylesBytes []byte
)

// PresetAsset describes an image asset attached to a built-in character preset.
type PresetAsset struct {
	Path   string `json:"path"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// BuiltinPreset defines one curated character preset embedded in the gateway.
type BuiltinPreset struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Tier      string      `json:"tier"`
	Selection Selection   `json:"selection"`
	Brief     string      `json:"brief"`
	Seed      int64       `json:"seed,omitempty"`
	Preview   PresetAsset `json:"preview"`
	Sheet     PresetAsset `json:"sheet"`
}

// BuiltinPresetsData holds the build-embedded character preset collection.
type BuiltinPresetsData struct {
	Version int             `json:"version"`
	Items   []BuiltinPreset `json:"items"`
}

// BuiltinExploreVideoMetadata holds inspected media attributes for an explore clip.
type BuiltinExploreVideoMetadata struct {
	Duration      float64 `json:"duration"`
	VideoDuration float64 `json:"video_duration"`
	Width         int     `json:"width"`
	Height        int     `json:"height"`
	FrameRate     float64 `json:"frame_rate"`
	VideoCodec    string  `json:"video_codec"`
	AudioCodec    string  `json:"audio_codec"`
	Container     string  `json:"container"`
	SizeBytes     int64   `json:"size_bytes"`
}

// BuiltinExploreItem defines one motion preset or community trend entry for the web catalog.
type BuiltinExploreItem struct {
	ID            string                       `json:"id"`
	Title         string                       `json:"title"`
	Description   string                       `json:"description,omitempty"`
	Prompt        string                       `json:"prompt,omitempty"`
	Mode          string                       `json:"mode"`
	VideoURL      string                       `json:"videoUrl"`
	ThumbPath     string                       `json:"thumbPath"`
	DurationSec   int                          `json:"durationSec"`
	Category      string                       `json:"category,omitempty"`
	Tags          []string                     `json:"tags,omitempty"`
	VideoMetadata *BuiltinExploreVideoMetadata `json:"videoMetadata,omitempty"`
}

// BuiltinExploreCatalog holds the default embedded web explore catalog.
type BuiltinExploreCatalog struct {
	Version   int                  `json:"version"`
	Surface   string               `json:"surface"`
	Hero      []string             `json:"hero"`
	Presets   []BuiltinExploreItem `json:"presets"`
	Community []BuiltinExploreItem `json:"community"`
}

// StylingPresetReference describes a single preconfigured slot reference in a styling look.
type StylingPresetReference struct {
	Slot       string `json:"slot"`
	TemplateID string `json:"template_id,omitempty"`
	Variant    string `json:"variant,omitempty"`
	URL        string `json:"url"`
	Title      string `json:"title,omitempty"`
}

// StylingPreset defines one curated image-styling look preset.
type StylingPreset struct {
	ID          string                            `json:"id"`
	Title       string                            `json:"title"`
	CoverURL    string                            `json:"cover_url"`
	Framing     string                            `json:"framing"`
	AspectRatio string                            `json:"aspect_ratio"`
	References  map[string]StylingPresetReference `json:"references"`
	Selection   Selection                         `json:"selection"`
	UserPrompt  string                            `json:"user_prompt,omitempty"`
}

// StylingPresetsData holds the build-embedded styling look presets.
type StylingPresetsData struct {
	Version int             `json:"version"`
	Items   []StylingPreset `json:"items"`
}

// MotionVisualStyle defines a reusable visual treatment prompt and display previews.
type MotionVisualStyle struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Summary         string `json:"summary"`
	Mode            string `json:"mode"`
	Prompt          string `json:"prompt"`
	PreviewImageURL string `json:"preview_image_url"`
	PreviewVideoURL string `json:"preview_video_url"`
	UsePromptOnly   bool   `json:"use_prompt_only"`
}

// MotionVisualStylesData holds the build-embedded motion visual styles.
type MotionVisualStylesData struct {
	Version int                 `json:"version"`
	Items   []MotionVisualStyle `json:"items"`
}

var (
	builtinPresetsData     BuiltinPresetsData
	builtinPresetsETag     string
	builtinWebExploreData  BuiltinExploreCatalog
	builtinWebExploreETag  string
	stylingPresetsData     StylingPresetsData
	stylingPresetsETag     string
	motionVisualStylesData MotionVisualStylesData
	motionVisualStylesETag string
)

func init() {
	if err := common.Unmarshal(builtinPresetsBytes, &builtinPresetsData); err != nil {
		panic(fmt.Sprintf("influencer builtin presets embedded data is invalid: %v", err))
	}
	if len(builtinPresetsData.Items) == 0 {
		panic("influencer builtin presets embedded data must not be empty")
	}
	seenPresets := make(map[string]struct{}, len(builtinPresetsData.Items))
	for i := range builtinPresetsData.Items {
		id := strings.TrimSpace(builtinPresetsData.Items[i].ID)
		if id == "" {
			panic(fmt.Sprintf("influencer builtin preset[%d] has empty id", i))
		}
		if _, dup := seenPresets[id]; dup {
			panic(fmt.Sprintf("influencer builtin preset id %q is duplicated", id))
		}
		seenPresets[id] = struct{}{}
	}
	builtinPresetsETag = shortSHA256Hex(builtinPresetsBytes)

	if err := common.Unmarshal(builtinWebExploreBytes, &builtinWebExploreData); err != nil {
		panic(fmt.Sprintf("influencer builtin web explore embedded data is invalid: %v", err))
	}
	if len(builtinWebExploreData.Presets) == 0 && len(builtinWebExploreData.Community) == 0 {
		panic("influencer builtin web explore embedded data must not be empty")
	}
	seenExplore := make(map[string]struct{}, len(builtinWebExploreData.Presets)+len(builtinWebExploreData.Community))
	for _, shelf := range [][]BuiltinExploreItem{builtinWebExploreData.Presets, builtinWebExploreData.Community} {
		for i := range shelf {
			id := strings.TrimSpace(shelf[i].ID)
			if id == "" {
				panic("influencer builtin web explore item has empty id")
			}
			if _, dup := seenExplore[id]; dup {
				panic(fmt.Sprintf("influencer builtin web explore id %q is duplicated", id))
			}
			seenExplore[id] = struct{}{}
		}
	}
	builtinWebExploreETag = shortSHA256Hex(builtinWebExploreBytes)

	if err := common.Unmarshal(stylingPresetsBytes, &stylingPresetsData); err != nil {
		panic(fmt.Sprintf("influencer styling presets embedded data is invalid: %v", err))
	}
	if len(stylingPresetsData.Items) == 0 {
		panic("influencer styling presets embedded data must not be empty")
	}
	seenStyling := make(map[string]struct{}, len(stylingPresetsData.Items))
	for i := range stylingPresetsData.Items {
		id := strings.TrimSpace(stylingPresetsData.Items[i].ID)
		if id == "" {
			panic(fmt.Sprintf("influencer styling preset[%d] has empty id", i))
		}
		if _, dup := seenStyling[id]; dup {
			panic(fmt.Sprintf("influencer styling preset id %q is duplicated", id))
		}
		seenStyling[id] = struct{}{}
	}
	stylingPresetsETag = shortSHA256Hex(stylingPresetsBytes)

	if err := common.Unmarshal(motionVisualStylesBytes, &motionVisualStylesData); err != nil {
		panic(fmt.Sprintf("influencer motion visual styles embedded data is invalid: %v", err))
	}
	if len(motionVisualStylesData.Items) == 0 {
		panic("influencer motion visual styles embedded data must not be empty")
	}
	seenMotion := make(map[string]struct{}, len(motionVisualStylesData.Items))
	for i := range motionVisualStylesData.Items {
		id := strings.TrimSpace(motionVisualStylesData.Items[i].ID)
		if id == "" {
			panic(fmt.Sprintf("influencer motion visual style[%d] has empty id", i))
		}
		if _, dup := seenMotion[id]; dup {
			panic(fmt.Sprintf("influencer motion visual style id %q is duplicated", id))
		}
		seenMotion[id] = struct{}{}
	}
	motionVisualStylesETag = shortSHA256Hex(motionVisualStylesBytes)
}

func shortSHA256Hex(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))[:16]
}

func cloneSelection(sel Selection) Selection {
	if sel == nil {
		return Selection{}
	}
	out := make(Selection, len(sel))
	for k, v := range sel {
		out[k] = slices.Clone(v)
	}
	return out
}

func cloneExploreItems(items []BuiltinExploreItem) []BuiltinExploreItem {
	if len(items) == 0 {
		return []BuiltinExploreItem{}
	}
	out := make([]BuiltinExploreItem, len(items))
	for i := range items {
		out[i] = items[i]
		if items[i].Tags != nil {
			out[i].Tags = slices.Clone(items[i].Tags)
		}
		if items[i].VideoMetadata != nil {
			meta := *items[i].VideoMetadata
			out[i].VideoMetadata = &meta
		}
	}
	return out
}

// BuiltinPresets returns a deep copy of the embedded character presets.
func BuiltinPresets() []BuiltinPreset {
	out := make([]BuiltinPreset, len(builtinPresetsData.Items))
	for i := range builtinPresetsData.Items {
		out[i] = builtinPresetsData.Items[i]
		out[i].Selection = cloneSelection(builtinPresetsData.Items[i].Selection)
	}
	return out
}

// BuiltinPresetsETag returns the short content hash for embedded character presets.
func BuiltinPresetsETag() string {
	return builtinPresetsETag
}

// BuiltinWebExplore returns a deep copy of the default web explore catalog.
func BuiltinWebExplore() BuiltinExploreCatalog {
	return BuiltinExploreCatalog{
		Version:   builtinWebExploreData.Version,
		Surface:   builtinWebExploreData.Surface,
		Hero:      slices.Clone(builtinWebExploreData.Hero),
		Presets:   cloneExploreItems(builtinWebExploreData.Presets),
		Community: cloneExploreItems(builtinWebExploreData.Community),
	}
}

// BuiltinWebExploreETag returns the short content hash for the default web explore catalog.
func BuiltinWebExploreETag() string {
	return builtinWebExploreETag
}

// StylingPresets returns a deep copy of the embedded styling look presets.
func StylingPresets() []StylingPreset {
	out := make([]StylingPreset, len(stylingPresetsData.Items))
	for i := range stylingPresetsData.Items {
		out[i] = stylingPresetsData.Items[i]
		out[i].References = maps.Clone(stylingPresetsData.Items[i].References)
		if out[i].References == nil {
			out[i].References = map[string]StylingPresetReference{}
		}
		out[i].Selection = cloneSelection(stylingPresetsData.Items[i].Selection)
	}
	return out
}

// StylingPresetsETag returns the short content hash for styling look presets.
func StylingPresetsETag() string {
	return stylingPresetsETag
}

// MotionVisualStyles returns a copy of the embedded motion visual styles.
func MotionVisualStyles() []MotionVisualStyle {
	return slices.Clone(motionVisualStylesData.Items)
}

// MotionVisualStylesETag returns the short content hash for motion visual styles.
func MotionVisualStylesETag() string {
	return motionVisualStylesETag
}
