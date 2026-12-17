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

// StylingPromptInput captures all validated fields required to assemble a styling prompt.
type StylingPromptInput struct {
	SubjectCount int
	References   []StylingReferenceSlot
	Selection    Selection
	ViewMode     string
	Framing      string
	AspectRatio  string
	UserPrompt   string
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
	return slices.Contains(stylingTaxonomy.AspectRatios, strings.TrimSpace(ratio))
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

func parseVariantAngleHint(variant string) string {
	v := strings.ToLower(strings.TrimSpace(variant))
	switch {
	case v == "back" || strings.HasSuffix(v, "_back"):
		return " Note the rear camera perspective shown in this reference."
	case v == "side" || strings.HasSuffix(v, "_side"):
		return " Note the side profile angle shown in this reference."
	case v == "above" || strings.HasSuffix(v, "_above"):
		return " Note the high-angle downward perspective shown in this reference."
	case v == "below" || strings.HasSuffix(v, "_below"):
		return " Note the low-angle upward perspective shown in this reference."
	default:
		return ""
	}
}

func stylingReferenceInstruction(imgIndex int, ref StylingReferenceSlot) string {
	idx := strconv.Itoa(imgIndex)
	vLower := strings.ToLower(strings.TrimSpace(ref.Variant))
	angleHint := parseVariantAngleHint(vLower)

	switch ref.Slot {
	case "costume":
		return "Reference image " + idx + " defines the target outfit and garment construction (apply tailoring, silhouette, exact neckline geometry, sleeve length, shoulder proportions, and fabric details accurately onto the dressed subject; ignore any mannequin stand or plain studio background)." + angleHint
	case "pose":
		switch {
		case vLower == "depth" || strings.HasPrefix(vLower, "depth_"):
			return "Reference image " + idx + " is a grayscale spatial depth map defining ONLY the exact body posture, limb angles, torso twist, and head orientation — transfer that 3D pose accurately onto the subject with full photorealistic rendering (never copy flat grey/black depth shading)." + angleHint
		case vLower == "line" || strings.HasPrefix(vLower, "line_"):
			return "Reference image " + idx + " is a monochrome figure line drawing defining ONLY the body posture, hand gesture, and camera angle — transfer that pose onto the photorealistic subject (render as a real photograph, never as a sketch or black-and-white line art)." + angleHint
		case vLower == "photo" || strings.HasPrefix(vLower, "photo_"):
			return "Reference image " + idx + " is a real pose reference photo defining ONLY the body posture, stance, and gaze direction — strictly keep our subject's own face, hair, and target outfit rather than copying the reference model's identity or clothes." + angleHint
		default:
			return "Reference image " + idx + " defines ONLY the target body posture, gesture, and camera viewing angle (3D clay mannequin pose guide — ignore the faceless grey figure surface and plain background)." + angleHint
		}
	case "scene":
		return "Reference image " + idx + " defines the shooting environment, spatial geometry, props, and ambient lighting — place the styled subject naturally inside this setting with realistic scale, contact shadows, and light wrap." + angleHint
	case "style":
		return "Reference image " + idx + " defines ONLY the photographic visual aesthetic, lighting mood, color grading, contrast, and texture — apply this look while preserving the subject's true face and selected outfit." + angleHint
	case "accessory":
		return "Reference image " + idx + " defines a featured accessory or prop item — integrate this exact design naturally onto the subject at realistic scale and material reflection." + angleHint
	case "furniture":
		return "Reference image " + idx + " defines a featured furniture piece or studio set prop — place and integrate this exact piece naturally in the scene with realistic scale, perspective, and contact shadows relative to the styled subject." + angleHint
	case "animal":
		return "Reference image " + idx + " defines a companion animal or creature — include this exact animal naturally beside, near, or held by the styled subject at realistic anatomical scale, texture, and matching scene lighting." + angleHint
	case "hair":
		return "Reference image " + idx + " defines ONLY the target hairstyle silhouette, length, layering, bangs, crown volume, and curl/wave texture — transfer this exact hairstyle cleanly onto the subject's head while completely ignoring any faceless mannequin head or stand, reference model face, skin tone, makeup, clothing, or plain studio background, and preserve the subject's true facial structure and hairline identity; when the hairstyle reference has no bangs (swept back or parted cleanly away from the forehead), keep the forehead clear with that exact hairline and do not add fringe, wispy strands, or air bangs." + angleHint
	default:
		return "Reference image " + idx + " serves as an additional styling reference."
	}
}

// BuildStylingPrompt constructs the identity-locking multi-reference prompt for personal image styling.
func BuildStylingPrompt(in StylingPromptInput) string {
	viewMode := strings.TrimSpace(in.ViewMode)
	if viewMode == "" {
		viewMode = IdentityViewModePortrait
	}

	var b strings.Builder
	switch viewMode {
	case IdentityViewModeDualSheet:
		b.WriteString("Create ONE character styling reference sheet on a 16:9 landscape canvas with two side-by-side views (left: chest-up close-up, right: front full-body standing) featuring the real person shown in ")
	case IdentityViewModeTurnaround3:
		b.WriteString("Create ONE 3-view character turnaround reference sheet on a 16:9 landscape canvas with three equal-width vertical full-body standing columns featuring the real person shown in ")
	case IdentityViewModeExpression4:
		b.WriteString("Create ONE 4-panel facial expression reference sheet on a 1:1 square canvas arranged in a clean 2x2 close-up grid featuring the real person shown in ")
	case IdentityViewModeMultiView8:
		b.WriteString("Create ONE 8-panel 360-degree character turnaround sheet on a wide 16:9 canvas arranged in two rows featuring the real person shown in ")
	default:
		b.WriteString("Create one cohesive, photorealistic editorial portrait photograph styling the real person shown in ")
	}
	if in.SubjectCount <= 1 {
		b.WriteString("Reference image 1.")
	} else {
		b.WriteString("Reference images 1 to ")
		b.WriteString(strconv.Itoa(in.SubjectCount))
		b.WriteString(" (multi-angle photos of the same single individual).")
	}
	b.WriteString("\nSUBJECT IDENTITY LOCK: Preserve the exact person from ")
	if in.SubjectCount <= 1 {
		b.WriteString("Reference image 1")
	} else {
		b.WriteString("Reference images 1 to ")
		b.WriteString(strconv.Itoa(in.SubjectCount))
	}
	b.WriteString(": maintain authentic facial structure, eyes, nose, mouth, skin tone, hairline character, age, and recognizable likeness without drifting into a different person or generic beauty-filter face.")

	refBySlot := make(map[string]StylingReferenceSlot, len(in.References))
	if len(in.References) > 0 {
		b.WriteString("\n\nREFERENCE IMAGE ROLES:")
		for i, ref := range in.References {
			refBySlot[ref.Slot] = ref
			b.WriteString("\n- ")
			b.WriteString(stylingReferenceInstruction(in.SubjectCount+i+1, ref))
		}
	}

	var paramsBuilder strings.Builder
	hasAnimal := false
	hasFurniture := false
	for _, catID := range stylingTaxonomy.CategoryPriority {
		cat := StylingCategoryByID(catID)
		if cat == nil {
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
		_, hasVisualRef := refBySlot[catID]
		if len(picks) == 0 {
			if hasVisualRef {
				if catID == "animal" {
					hasAnimal = true
				} else if catID == "furniture" {
					hasFurniture = true
				}
				paramsBuilder.WriteString("\n- ")
				paramsBuilder.WriteString(cat.LabelEN)
				paramsBuilder.WriteString(": follow the provided ")
				paramsBuilder.WriteString(catID)
				paramsBuilder.WriteString(" reference image accurately.")
			}
			continue
		}
		fragments := make([]string, 0, len(picks))
		for _, optID := range picks {
			if opt := StylingOptionByID(catID, optID); opt != nil {
				fragments = append(fragments, opt.Fragment)
			}
		}
		if len(fragments) == 0 {
			if hasVisualRef {
				if catID == "animal" {
					hasAnimal = true
				} else if catID == "furniture" {
					hasFurniture = true
				}
				paramsBuilder.WriteString("\n- ")
				paramsBuilder.WriteString(cat.LabelEN)
				paramsBuilder.WriteString(": follow the provided ")
				paramsBuilder.WriteString(catID)
				paramsBuilder.WriteString(" reference image accurately.")
			}
			continue
		}
		if catID == "animal" {
			hasAnimal = true
		} else if catID == "furniture" {
			hasFurniture = true
		}
		paramsBuilder.WriteString("\n- ")
		paramsBuilder.WriteString(cat.LabelEN)
		paramsBuilder.WriteString(": ")
		if hasVisualRef {
			paramsBuilder.WriteString("visual ")
			paramsBuilder.WriteString(catID)
			paramsBuilder.WriteString(" reference image takes priority; harmonize subtly with ")
			paramsBuilder.WriteString(strings.Join(fragments, ", "))
			paramsBuilder.WriteString(".")
		} else {
			paramsBuilder.WriteString(strings.Join(fragments, ", "))
			if catID == "hair_colour" {
				if _, hasHairRef := refBySlot["hair"]; hasHairRef {
					paramsBuilder.WriteString(" (override the reference hair color while keeping natural root depth)")
				}
			}
			paramsBuilder.WriteString(".")
		}
	}
	if paramsBuilder.Len() > 0 {
		b.WriteString("\n\nSTYLING PARAMETERS:")
		b.WriteString(paramsBuilder.String())
	}

	b.WriteString("\n\nCOMPOSITION: ")
	if _, ok := refBySlot["animal"]; ok {
		hasAnimal = true
	}
	if _, ok := refBySlot["furniture"]; ok {
		hasFurniture = true
	}
	switch viewMode {
	case IdentityViewModeDualSheet:
		b.WriteString("Two side-by-side views on a clean seamless studio backdrop (#FFFFFF) separated by a thin clean white gap at 16:9 aspect ratio:\n")
		b.WriteString("LEFT HALF: large front-facing chest-up portrait highlighting facial identity, makeup, neckline, and upper accessories.\n")
		b.WriteString("RIGHT HALF: front-facing full-body standing view centered cleanly showing complete silhouette, outfit, stance, and footwear within 90-94% panel height.\n")
		b.WriteString("LAYOUT PRIORITY: these fixed 16:9 two-view panels take strict precedence over conflicting framing notes; keep identical face, hair, makeup, outfit, and references across both panels with zero text, labels, borders, or extra views.")
	case IdentityViewModeTurnaround3:
		b.WriteString("Three equal standing full-body columns aligned at identical head and shoe-sole baselines on a clean seamless light studio backdrop (#FFFFFF) at 16:9 aspect ratio:\n")
		b.WriteString("1. Left: front-facing full-body standing view.\n")
		b.WriteString("2. Center: 90-degree side profile full-body standing view.\n")
		b.WriteString("3. Right: full-body back view showing rear hairstyle and garment tailoring.\n")
		b.WriteString("LAYOUT PRIORITY: these fixed 3-column turnaround panels take strict precedence over conflicting single-frame hints; keep identical person, outfit, hair, makeup, and references across all three views with zero text, labels, or watermarks.")
	case IdentityViewModeExpression4:
		b.WriteString("Four chest-up close-up portraits arranged in a clean 2x2 grid separated by thin white dividing lines on a neutral seamless studio backdrop at 1:1 aspect ratio:\n")
		b.WriteString("1. Top-left: warm natural smile facing straight into the camera.\n")
		b.WriteString("2. Top-right: poised, confident gaze directly at the lens.\n")
		b.WriteString("3. Bottom-left: playful subtle wink with charming expression.\n")
		b.WriteString("4. Bottom-right: subtle three-quarter turn glancing calmly toward the camera.\n")
		b.WriteString("LAYOUT PRIORITY: this fixed 1:1 2x2 close-up grid takes strict precedence over conflicting scene or full-body hints; preserve identical person, makeup, hairstyle, and styling across every panel with zero text or labels.")
	case IdentityViewModeMultiView8:
		b.WriteString("Eight-panel 360-degree studio turnaround sheet separated by thin white dividing lines on a neutral grey seamless backdrop at 16:9 aspect ratio:\n")
		b.WriteString("Top row (five full-body standing panels at identical scale): 1. Front view, 2. Three-quarter front view, 3. Side profile view, 4. Three-quarter back view, 5. Back view.\n")
		b.WriteString("Bottom row (three large chest-up close-up portraits): 6. Front serene closed-lip smile, 7. Three-quarter thoughtful gaze, 8. Front poised confident gaze.\n")
		b.WriteString("LAYOUT PRIORITY: this fixed 16:9 8-panel turnaround sheet takes strict precedence over conflicting single-frame hints; keep identical person, styling, outfit, and references in every panel with zero text, labels, or watermarks.")
	default:
		if strings.TrimSpace(in.Framing) != "" {
			b.WriteString(stylingFramingFragment(in.Framing))
		} else {
			b.WriteString("natural balanced editorial framing matched cleanly to the outfit silhouette and pose")
		}
		if ratio := strings.TrimSpace(in.AspectRatio); ratio != "" {
			b.WriteString(", formatted at ")
			b.WriteString(ratio)
			b.WriteString(" aspect ratio")
		}
		if hasAnimal || hasFurniture {
			b.WriteString(". Keep the styled subject and referenced companion/prop composed naturally with natural fabric folds, coherent perspective, realistic hands and feet, unretouched natural skin pores, and zero text, labels, watermarks, or split panels.")
		} else {
			b.WriteString(". Keep single subject centered cleanly with natural fabric folds, coherent perspective, realistic hands and feet, unretouched natural skin pores, and zero text, labels, watermarks, or split panels.")
		}
	}

	if extra := strings.TrimSpace(in.UserPrompt); extra != "" {
		b.WriteString("\n\nADDITIONAL STYLING NOTES:\n")
		b.WriteString(extra)
	}
	b.WriteString("\n\nIDENTITY PRIORITY: Subject facial likeness and identity lock from the subject reference photo(s) take strict precedence over any conflicting aesthetic or style hints.")
	return b.String()
}
