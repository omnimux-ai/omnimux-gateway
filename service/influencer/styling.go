package influencer

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

//go:embed data/styling_taxonomy.json
var stylingTaxonomyBytes []byte

// StylingFraming describes one output camera framing option for personal image styling.
type StylingFraming struct {
	ID       string `json:"id"`
	LabelEN  string `json:"label_en"`
	Fragment string `json:"fragment"`
}

// StylingViewMode describes one output view layout option for personal image styling.
type StylingViewMode struct {
	ID                  string   `json:"id"`
	LabelEN             string   `json:"label_en"`
	AllowedAspectRatios []string `json:"allowed_aspect_ratios"`
	DefaultAspectRatio  string   `json:"default_aspect_ratio"`
}

// StylingOption describes a single selectable styling parameter option.
type StylingOption struct {
	ID       string `json:"id"`
	LabelEN  string `json:"label_en"`
	Fragment string `json:"fragment"`
	ImageURL string `json:"imageUrl,omitempty"`
	Swatch   string `json:"swatch,omitempty"`
}

// StylingCategory describes a collapsible parameter group in image styling mode.
type StylingCategory struct {
	ID            string          `json:"id"`
	LabelEN       string          `json:"label_en"`
	Kind          string          `json:"kind,omitempty"`
	Max           int             `json:"max"`
	DefaultOpen   bool            `json:"default_open"`
	DefaultOption string          `json:"default_option,omitempty"`
	TemplateSlot  string          `json:"template_slot,omitempty"`
	Options       []StylingOption `json:"options"`
}

// StylingTaxonomyData is the build-embedded taxonomy for image styling mode.
type StylingTaxonomyData struct {
	Version          int               `json:"version"`
	AspectRatios     []string          `json:"aspect_ratios"`
	ViewModes        []StylingViewMode `json:"view_modes"`
	Framings         []StylingFraming  `json:"framings"`
	CategoryPriority []string          `json:"category_priority"`
	Categories       []StylingCategory `json:"categories"`
}

// StylingReferenceSlot identifies a visual reference image slot in styling requests.
type StylingReferenceSlot struct {
	Slot       string
	TemplateID string
	Variant    string
	Title      string
}

const (
	StylingPromptModeStyling = "styling"
	StylingPromptModeRetouch = "retouch"
)

// StylingExtendedAspectRatios defines the full aspect-ratio vocabulary supported
// by portrait personal styling and AI retouch (`auto` + all 10 gpt-image-2.6 ratios).
var StylingExtendedAspectRatios = []string{
	"auto", "1:1", "3:2", "2:3", "4:3", "3:4", "5:4", "4:5", "16:9", "9:16", "21:9",
}

// StylingPromptInput captures all validated fields required to assemble a styling prompt.
type StylingPromptInput struct {
	Mode                string
	SubjectCount        int
	References          []StylingReferenceSlot
	Selection           Selection
	ViewMode            string
	Framing             string
	AspectRatio         string
	UserPrompt          string
	StyleDescription    string
	StyleIsNonPhotoreal bool
}

var (
	stylingTaxonomy     StylingTaxonomyData
	stylingTaxonomyETag string
)

func init() {
	if err := common.Unmarshal(stylingTaxonomyBytes, &stylingTaxonomy); err != nil {
		panic(fmt.Sprintf("influencer styling taxonomy embedded data is invalid: %v", err))
	}
	if len(stylingTaxonomy.AspectRatios) == 0 || len(stylingTaxonomy.ViewModes) == 0 || len(stylingTaxonomy.Framings) == 0 || len(stylingTaxonomy.Categories) == 0 {
		panic("influencer styling taxonomy must declare aspect_ratios, view_modes, framings, and categories")
	}
	stylingTaxonomyETag = fmt.Sprintf("%x", sha256.Sum256(stylingTaxonomyBytes))[:16]
}

// StylingTaxonomy returns the read-only image styling parameter taxonomy.
func StylingTaxonomy() *StylingTaxonomyData {
	return &stylingTaxonomy
}

// StylingETag returns the content hash of the embedded styling taxonomy.
func StylingETag() string {
	return stylingTaxonomyETag
}

// ValidStylingAspectRatio checks whether ratio is accepted by image styling.
func ValidStylingAspectRatio(ratio string) bool {
	trimmed := strings.TrimSpace(ratio)
	return slices.Contains(StylingExtendedAspectRatios, trimmed) || slices.Contains(stylingTaxonomy.AspectRatios, trimmed)
}

// ValidStylingFraming checks whether framing is accepted by image styling.
func ValidStylingFraming(framing string) bool {
	trimmed := strings.TrimSpace(framing)
	for _, f := range stylingTaxonomy.Framings {
		if f.ID == trimmed {
			return true
		}
	}
	return false
}

// ValidStylingViewMode checks whether mode is accepted by image styling.
func ValidStylingViewMode(mode string) bool {
	trimmed := strings.TrimSpace(mode)
	for _, vm := range stylingTaxonomy.ViewModes {
		if vm.ID == trimmed {
			return true
		}
	}
	return false
}

// StylingViewModeAllowedRatios returns supported aspect ratios for a styling view mode.
func StylingViewModeAllowedRatios(mode string) []string {
	trimmed := strings.TrimSpace(mode)
	if trimmed == IdentityViewModePortrait {
		return slices.Clone(StylingExtendedAspectRatios)
	}
	for _, vm := range stylingTaxonomy.ViewModes {
		if vm.ID == trimmed {
			return slices.Clone(vm.AllowedAspectRatios)
		}
	}
	return nil
}

// StylingViewModeDefaultRatio returns the default aspect ratio for a styling view mode.
func StylingViewModeDefaultRatio(mode string) string {
	trimmed := strings.TrimSpace(mode)
	for _, vm := range stylingTaxonomy.ViewModes {
		if vm.ID == trimmed && vm.DefaultAspectRatio != "" {
			return vm.DefaultAspectRatio
		}
	}
	return "3:4"
}

// StylingCategoryByID returns the styling category matching id, or nil.
func StylingCategoryByID(id string) *StylingCategory {
	for i := range stylingTaxonomy.Categories {
		if stylingTaxonomy.Categories[i].ID == id {
			return &stylingTaxonomy.Categories[i]
		}
	}
	return nil
}

// StylingOptionByID returns the styling option matching catID and optID, or nil.
func StylingOptionByID(catID, optID string) *StylingOption {
	cat := StylingCategoryByID(catID)
	if cat == nil {
		return nil
	}
	for i := range cat.Options {
		if cat.Options[i].ID == optID {
			return &cat.Options[i]
		}
	}
	return nil
}

// ValidateStylingSelection validates and normalizes an image styling selection map.
func ValidateStylingSelection(sel Selection) (Selection, error) {
	out := Selection{}
	for catID, picks := range sel {
		cat := StylingCategoryByID(catID)
		if cat == nil {
			return nil, &ValidationError{Field: catID, Message: fmt.Sprintf("unknown styling category %q", catID)}
		}
		maxN := max(1, cat.Max)
		if len(picks) > maxN {
			return nil, &ValidationError{Field: catID, Message: fmt.Sprintf("category %q accepts at most %d selection(s)", catID, maxN)}
		}
		kept := make([]string, 0, len(picks))
		for _, rawID := range picks {
			id := strings.TrimSpace(rawID)
			// Backward compatibility: older clients or recreated history entries may send keep_original,
			// which now has the same semantic as leaving the category unselected.
			if id == "" || id == "keep_original" {
				continue
			}
			if StylingOptionByID(catID, id) == nil {
				return nil, &ValidationError{Field: catID, Message: fmt.Sprintf("unknown styling option %q", id)}
			}
			if !slices.Contains(kept, id) {
				kept = append(kept, id)
			}
		}
		if len(kept) > 0 {
			out[catID] = kept
		}
	}
	return out, nil
}

func stylingFramingFragment(id string) string {
	trimmed := strings.TrimSpace(id)
	for _, f := range stylingTaxonomy.Framings {
		if f.ID == trimmed {
			return f.Fragment
		}
	}
	return "balanced editorial fashion portrait framing"
}

func stylingAngleLabel(variant string) string {
	v := strings.ToLower(strings.TrimSpace(variant))
	switch {
	case v == "back" || strings.HasSuffix(v, "_back"):
		return "rear view"
	case v == "side" || strings.HasSuffix(v, "_side"):
		return "side profile"
	case v == "above" || strings.HasSuffix(v, "_above"):
		return "high angle"
	case v == "below" || strings.HasSuffix(v, "_below"):
		return "low angle"
	default:
		return ""
	}
}

func formatRefQualifier(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			kept = append(kept, trimmed)
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return " (" + strings.Join(kept, ", ") + ")"
}

func stylingReferenceInstruction(imgIndex int, ref StylingReferenceSlot) string {
	idx := strconv.Itoa(imgIndex)
	vLower := strings.ToLower(strings.TrimSpace(ref.Variant))
	angle := stylingAngleLabel(vLower)
	catalogTitle := ""
	if strings.TrimSpace(ref.TemplateID) != "" {
		catalogTitle = strings.TrimSpace(ref.Title)
	}

	switch ref.Slot {
	case "pose":
		switch {
		case vLower == "depth" || strings.HasPrefix(vLower, "depth_"):
			return "- Pose: follow only the body posture, limb positions, head orientation, and camera angle from Reference image " + idx + formatRefQualifier("depth map", catalogTitle, angle) + "; do not copy its grayscale depth rendering."
		case vLower == "line" || strings.HasPrefix(vLower, "line_"):
			return "- Pose: follow only the body posture, limb positions, head orientation, and camera angle from Reference image " + idx + formatRefQualifier("line drawing", catalogTitle, angle) + "; do not copy its sketch or line-art style."
		case vLower == "clay" || strings.HasPrefix(vLower, "clay_") || vLower == "mannequin" || strings.HasPrefix(vLower, "mannequin_"):
			return "- Pose: follow only the body posture, limb positions, head orientation, and camera angle from Reference image " + idx + formatRefQualifier("3D mannequin", catalogTitle, angle) + "; do not copy its clay or mannequin appearance."
		case vLower == "photo" || strings.HasPrefix(vLower, "photo_"):
			return "- Pose: follow only the body posture, limb positions, head orientation, and camera angle from Reference image " + idx + formatRefQualifier(catalogTitle, angle) + "; do not copy the reference person's identity, outfit, or background."
		default:
			return "- Pose: follow only the body posture, limb positions, head orientation, and camera angle from Reference image " + idx + formatRefQualifier(catalogTitle, angle) + "; do not copy its rendering style, face, outfit, or background."
		}
	case "costume":
		return "- Outfit: apply the outfit, tailoring, neckline, and garment details from Reference image " + idx + formatRefQualifier(angle) + "."
	case "scene":
		return "- Scene: use the environment and lighting from Reference image " + idx + formatRefQualifier(angle) + "."
	case "style":
		return "- Style: apply only the visual art style, rendering medium, color grading, and surface texture from Reference image " + idx + formatRefQualifier(angle) + "; do not copy subject identity or pose."
	case "lighting":
		return "- Lighting: match the light direction, shadow contrast, color temperature, and illumination atmosphere from Reference image " + idx + formatRefQualifier(angle) + "; do not copy the mannequin, gray sphere, or studio backdrop."
	case "hair":
		return "- Hairstyle: apply the hairstyle shape, length, and texture from Reference image " + idx + formatRefQualifier(angle) + " onto the subject (keep the forehead clear without bangs if Reference image " + idx + " has no bangs)."
	case "makeup":
		return "- Makeup: apply ONLY the facial makeup look (skin finish, brow shape and color, eyeshadow, eyeliner, lashes, aegyo-sal, blush placement and hue, contour and highlight, and lip color and finish) from Reference image " + idx + formatRefQualifier(angle) + " onto the subject; strictly preserve the subject's own facial bone structure, identity, hairstyle, outfit, accessories, and background without copying the reference person's face, hair, clothing, or jewelry."
	case "accessory":
		return "- Accessory: include the item from Reference image " + idx + formatRefQualifier(angle) + " on the subject."
	case "furniture":
		return "- Furniture: include the piece from Reference image " + idx + formatRefQualifier(angle) + " in the scene."
	case "animal":
		return "- Animal: include the animal from Reference image " + idx + formatRefQualifier(angle) + " in the scene."
	default:
		return "- Reference image " + idx + ": use as an additional reference."
	}
}

// BuildStylingPrompt constructs a minimal reference-binding prompt for personal image styling,
// or forwards the user's retouch instruction verbatim when Mode is StylingPromptModeRetouch.
func BuildStylingPrompt(in StylingPromptInput) string {
	if strings.EqualFold(strings.TrimSpace(in.Mode), StylingPromptModeRetouch) {
		if userPrompt := strings.TrimSpace(in.UserPrompt); userPrompt != "" {
			return userPrompt
		}
		if len(in.References) > 0 {
			if in.SubjectCount > 1 {
				return fmt.Sprintf("Edit Reference images 1 to %d using the attached reference images as visual guidance.", in.SubjectCount)
			}
			if len(in.References) > 1 {
				return "Edit Reference image 1 using the attached reference images as visual guidance."
			}
			return "Edit Reference image 1 using the attached reference image as visual guidance."
		}
		return ""
	}

	viewMode := strings.TrimSpace(in.ViewMode)
	if viewMode == "" {
		viewMode = IdentityViewModePortrait
	}

	lines := []string{viewModeLayoutHeader(viewMode)}
	if in.SubjectCount > 1 {
		lines = append(lines, "- Subject: Reference images 1 to "+strconv.Itoa(in.SubjectCount)+" (same person; keep their identity).")
	} else {
		lines = append(lines, "- Subject: Reference image 1 (keep the same person's identity).")
	}

	refIndexBySlot := make(map[string]int, len(in.References))
	for i, ref := range in.References {
		imgIdx := in.SubjectCount + i + 1
		refIndexBySlot[ref.Slot] = imgIdx
		line := stylingReferenceInstruction(imgIdx, ref)
		if ref.Slot == "lighting" && in.StyleIsNonPhotoreal {
			line = strings.TrimSuffix(line, ".") + ", adapting the lighting direction and mood to harmonize with the chosen visual style's rendering medium rather than reverting to studio photography."
		}
		lines = append(lines, line)
	}

	styleDesc := strings.TrimSpace(in.StyleDescription)
	if styleDesc != "" {
		lines = append(lines, "- Visual style: "+styleDesc+".")
	}

	for _, catID := range stylingTaxonomy.CategoryPriority {
		cat := StylingCategoryByID(catID)
		if cat == nil {
			continue
		}
		if catID == "style" && styleDesc != "" {
			continue
		}
		picks := make([]string, 0, len(in.Selection[catID]))
		for _, rawID := range in.Selection[catID] {
			if trimmed := strings.TrimSpace(rawID); trimmed != "" && trimmed != "keep_original" {
				picks = append(picks, trimmed)
			}
		}
		if len(picks) == 0 && cat.DefaultOption != "" && cat.DefaultOption != "keep_original" {
			picks = []string{cat.DefaultOption}
		}
		fragments := make([]string, 0, len(picks))
		for _, optID := range picks {
			if opt := StylingOptionByID(catID, optID); opt != nil {
				fragments = append(fragments, opt.Fragment)
			}
		}
		if len(fragments) == 0 {
			continue
		}
		if refIdx, hasVisualRef := refIndexBySlot[catID]; hasVisualRef {
			lines = append(lines, "- "+cat.LabelEN+": prioritize Reference image "+strconv.Itoa(refIdx)+", harmonized with "+strings.Join(fragments, ", ")+".")
			continue
		}
		clause := "- " + cat.LabelEN + ": " + strings.Join(fragments, ", ")
		if catID == "lighting" && in.StyleIsNonPhotoreal {
			clause += ", adapting the lighting direction and mood to harmonize with the chosen visual style's rendering medium rather than reverting to studio photography"
		}
		if catID == "hair_colour" {
			if hairIdx, ok := refIndexBySlot["hair"]; ok {
				clause += " (override hair color from Reference image " + strconv.Itoa(hairIdx) + ")"
			}
		}
		lines = append(lines, clause+".")
	}

	if _, hasStyleRef := refIndexBySlot["style"]; !hasStyleRef && !in.StyleIsNonPhotoreal {
		lines = append(lines, "- Texture: "+defaultHumanRealismTexture+".")
	}
	if viewMode == IdentityViewModePortrait && strings.TrimSpace(in.Framing) != "" {
		lines = append(lines, "- Framing: "+stylingFramingFragment(in.Framing)+".")
	}
	if viewMode != IdentityViewModePortrait {
		if viewMode != IdentityViewModeExpression4 {
			if viewModeHasPortraitPanels(viewMode) {
				lines = append(lines, "- Consistency: keep the exact same subject with identical facial identity and hairstyle in close-up portrait panels, and identical skin tone, natural body proportions, and outfit across all headless full-body panels.")
			} else {
				lines = append(lines, "- Consistency: keep the exact same subject with identical skin tone, natural body proportions, and outfit across all headless full-body panels.")
			}
		} else {
			lines = append(lines, "- Consistency: keep the exact same subject, face, hairstyle, outfit, and styling across every view.")
		}
	}
	if extra := strings.TrimSpace(in.UserPrompt); extra != "" {
		lines = append(lines, "- Prompt: "+extra)
	}
	return strings.Join(lines, "\n")
}
