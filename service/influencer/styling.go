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
	if len(stylingTaxonomy.AspectRatios) == 0 || len(stylingTaxonomy.Framings) == 0 || len(stylingTaxonomy.Categories) == 0 {
		panic("influencer styling taxonomy must declare aspect_ratios, framings, and categories")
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
		return "Reference image " + idx + " defines the target outfit and garment construction (apply tailoring, silhouette, and fabric details accurately onto the dressed subject; ignore any mannequin stand or plain studio background)." + angleHint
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
	default:
		return "Reference image " + idx + " serves as an additional styling reference."
	}
}

// BuildStylingPrompt constructs the identity-locking multi-reference prompt for personal image styling.
func BuildStylingPrompt(in StylingPromptInput) string {
	var b strings.Builder
	b.WriteString("Create one cohesive, photorealistic editorial portrait photograph styling the real person shown in ")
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
			paramsBuilder.WriteString(".")
		}
	}
	if paramsBuilder.Len() > 0 {
		b.WriteString("\n\nSTYLING PARAMETERS:")
		b.WriteString(paramsBuilder.String())
	}

	b.WriteString("\n\nCOMPOSITION: ")
	b.WriteString(stylingFramingFragment(in.Framing))
	if ratio := strings.TrimSpace(in.AspectRatio); ratio != "" {
		b.WriteString(", formatted at ")
		b.WriteString(ratio)
		b.WriteString(" aspect ratio")
	}
	if _, ok := refBySlot["animal"]; ok {
		hasAnimal = true
	}
	if _, ok := refBySlot["furniture"]; ok {
		hasFurniture = true
	}
	if hasAnimal || hasFurniture {
		b.WriteString(". Keep the styled subject and referenced companion/prop composed naturally with natural fabric folds, coherent perspective, realistic hands and feet, unretouched natural skin pores, and zero text, labels, watermarks, or split panels.")
	} else {
		b.WriteString(". Keep single subject centered cleanly with natural fabric folds, coherent perspective, realistic hands and feet, unretouched natural skin pores, and zero text, labels, watermarks, or split panels.")
	}

	if extra := strings.TrimSpace(in.UserPrompt); extra != "" {
		b.WriteString("\n\nADDITIONAL STYLING NOTES:\n")
		b.WriteString(extra)
	}
	b.WriteString("\n\nIDENTITY PRIORITY: Subject facial likeness and identity lock from the subject reference photo(s) take strict precedence over any conflicting aesthetic or style hints.")
	return b.String()
}
