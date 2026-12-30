package influencer

import (
	"fmt"
	"sort"
	"strings"
)

// Selection is the client-submitted per-category pick map.
type Selection map[string][]string

// ValidationError is returned for rule violations; the HTTP layer renders it
// as a 400 with a human-readable English message (same copy family as the
// upstream reference product).
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// promptOrder is the fixed category order used for prompt assembly.
var promptOrder = []string{
	"gender", "ethnicity_origin_base", "age", "skin_tone", "height",
	"body_type", "proportions", "freak_head", "freak_neck", "eye_shape",
	"eye_color", "freak_face", "facial_hair", "hair", "hair_colour",
	"distinctive", "aesthetic", "accessory",
}

func has(sel Selection, cat, opt string) bool {
	for _, v := range sel[cat] {
		if v == opt {
			return true
		}
	}
	return false
}

func hasAny(sel Selection, cat string, opts ...string) bool {
	for _, v := range sel[cat] {
		for _, o := range opts {
			if v == o {
				return true
			}
		}
	}
	return false
}

func contains(arr []string, v string) bool {
	for _, a := range arr {
		if a == v {
			return true
		}
	}
	return false
}

// conflictMessage implements the 4 hard constraints: 2 from the upstream
// conflict table plus 2 neck/teeth exclusions from the same rules dataset.
func conflictMessage(tier string, sel Selection) string {
	switch {
	case has(sel, "body_type", "body_heavy") && hasAny(sel, "height", "h_tall", "h_very_tall"):
		return "Heavy build cannot be combined with Tall or Very tall."
	case tier != "normal" &&
		hasAny(sel, "body_type", "body_heavy", "body_muscular", "body_ultra") &&
		hasAny(sel, "proportions", "pr_shortlegs", "pr_longlimbs"):
		return "This build cannot be combined with Short legs or Long limbs in this mode."
	case has(sel, "body_type", "body_ultra") && has(sel, "freak_neck", "neck_long"):
		return "Extreme muscular build cannot be combined with Long neck."
	case has(sel, "freak_neck", "neck_long") && has(sel, "freak_face", "ff_teeth_11"):
		return "Long neck cannot be combined with Buck teeth."
	}
	return ""
}

// NormalizeSelection applies the same normalization the UI enforces:
// - unknown category / option is rejected
// - options not visible in the tier are dropped
// - acc_none is exclusive and clears other accessory picks
// - same-slot options in a multi-select category replace each other (last wins)
// - category max keeps the LAST picked options (matching UI append semantics)
func NormalizeSelection(tier string, sel Selection) (Selection, *ValidationError) {
	if !ValidTier(tier) {
		return nil, &ValidationError{Field: "tier", Message: "invalid tier"}
	}
	out := Selection{}
	for catID, picks := range sel {
		c := CategoryByID(catID)
		if c == nil {
			return nil, &ValidationError{Field: catID, Message: fmt.Sprintf("unknown category %q", catID)}
		}
		maxN := c.Max
		if maxN <= 0 {
			maxN = 1
		}
		kept := make([]string, 0, len(picks))
		for _, id := range picks {
			o := OptionByID(catID, id)
			if o == nil {
				return nil, &ValidationError{Field: catID, Message: fmt.Sprintf("unknown option %q", id)}
			}
			if IsAnimalTier(tier) && catID == "animal_breed" && !contains(o.VisibleIn, tier) {
				return nil, &ValidationError{Field: catID, Message: fmt.Sprintf("breed %q does not match selected species", id)}
			}
			if !contains(o.VisibleIn, tier) {
				continue
			}
			if catID == "accessory" && id == "acc_none" {
				kept = []string{id}
				continue
			}
			if catID == "accessory" && contains(kept, "acc_none") {
				kept = kept[:0]
			}
			if o.Slot != nil && *o.Slot != "" {
				filtered := kept[:0]
				for _, prev := range kept {
					po := OptionByID(catID, prev)
					if po != nil && po.Slot != nil && *po.Slot == *o.Slot {
						continue
					}
					filtered = append(filtered, prev)
				}
				kept = filtered
			}
			if len(kept) >= maxN {
				continue
			}
			if !contains(kept, id) {
				kept = append(kept, id)
			}
		}
		if len(kept) > 0 {
			out[catID] = kept
		}
	}
	return out, nil
}

// ValidateSelection normalizes then enforces the hard conflicts.
func ValidateSelection(tier string, sel Selection) (Selection, error) {
	norm, verr := NormalizeSelection(tier, sel)
	if verr != nil {
		return nil, verr
	}
	if IsAnimalTier(tier) {
		return norm, nil
	}
	if msg := conflictMessage(tier, norm); msg != "" {
		return nil, &ValidationError{Field: "selection", Message: msg}
	}
	return norm, nil
}

// tierLead returns the prompt lead for the exaggeration tier.
func tierLead(tier string) string {
	switch tier {
	case "total":
		return "Extreme caricature, exaggerated proportions, character reference of a"
	case "freak":
		return "Stylized, slightly exaggerated character reference of a"
	default:
		return "Character reference of a"
	}
}

// promptTail is the minimal closing block every legacy character sheet shares,
// mirrored by PROMPT_TAIL in the workbench preview.
const promptTail = `.
LAYOUT: ONE 16:9 landscape canvas with 2 side-by-side views separated by a thin white gap on a seamless pure white background (#FFFFFF), no borders, labels, text, or extra panels.
- LEFT HALF: front-facing chest-up close-up looking at the camera (full head).
- RIGHT HALF: front-facing full-body standing view centered neck base to shoes (HEADLESS, including both hands) with generous empty white headroom above the neck base and clean margin below the shoes, preserving natural selected proportions.
- FULL-BODY RULE: ` + headlessFullBodyRule + `
- CONSISTENCY: both views depict the exact same single character with identical skin tone, selected proportions, and outfit (facial identity and hairstyle shown in the left close-up only; right full-body view remains headless).`

const normalHumanPromptTail = promptTail + "\n- TEXTURE: " + defaultHumanRealismTexture + "."

func humanPromptTail(tier string) string {
	if isDefaultHumanRealismTier(tier) {
		return normalHumanPromptTail
	}
	return promptTail
}

// BuildPrompt assembles the generation prompt.
func BuildPrompt(tier string, sel Selection, brief string) string {
	if IsAnimalTier(tier) {
		return buildAnimalPrompt(tier, sel, brief)
	}
	parts := make([]string, 0, 8)
	for _, catID := range promptOrder {
		ids := sel[catID]
		for _, id := range ids {
			parts = append(parts, Fragment(catID, id))
		}
	}
	var b strings.Builder
	b.WriteString(tierLead(tier))
	if len(parts) > 0 {
		b.WriteString(" ")
		b.WriteString(strings.Join(parts, ", "))
	}
	brief = strings.TrimSpace(brief)
	if brief != "" {
		b.WriteString(". ")
		b.WriteString(brief)
	}
	b.WriteString(humanPromptTail(tier))
	return b.String()
}

// BuildReferencePrompt assembles a sheet with optional visual inspiration.
func BuildReferencePrompt(tier string, sel Selection, brief string) string {
	if IsAnimalTier(tier) {
		return "Use the reference image only as style inspiration (palette, outfit, mood); do not lock the reference identity. The selected species takes priority over the brief and image inspiration. Do not copy the reference background, text, or logos. " + BuildPrompt(tier, sel, brief)
	}
	const referenceInstruction = "Reference image is style inspiration only (silhouette, palette, outfit, mood); create one single new character (a different person is allowed, do not lock the reference identity). Explicit brief takes priority over selected traits; selected traits take priority over image inspiration. Do not copy the reference background, text, or logos. "
	for _, catID := range promptOrder {
		if len(sel[catID]) > 0 {
			return referenceInstruction + BuildPrompt(tier, sel, brief)
		}
	}
	prompt := strings.TrimSuffix(tierLead(tier), " a") + " an original character inspired by the reference image"
	if brief = strings.TrimSpace(brief); brief != "" {
		prompt += ". " + brief
	}
	return referenceInstruction + prompt + humanPromptTail(tier)
}

// multiViewLayout is the fixed human 8-panel turnaround-sheet layout with
// consistent headless full-body panels and no camera or rendering boilerplate.
const multiViewLayout = `Generate a single 16:9 8-panel 360-degree character turnaround sheet of the exact same character from the reference image on a plain seamless neutral grey backdrop, separated by thin white dividing lines, no text, labels, or logos.
LAYOUT: two rows on one wide 16:9 image.
Top row (5 full-body standing panels at identical scale along one continuous clockwise turnaround, ALL HEADLESS):
1. Front view (HEADLESS)
2. Three-quarter front view (45 degrees left, HEADLESS)
3. Side profile view (strict left-facing 90-degree silhouette, HEADLESS)
4. Three-quarter back view (135 degrees, distinct from panel 3 and never repeating the same side profile, HEADLESS)
5. Back view (facing directly away, HEADLESS)
FULL-BODY RULE: ` + headlessFullBodyRule + `
Bottom row (3 chest-up close-up portraits):
6. Front headshot, eyes gently closed, serene closed-lip smile
7. Three-quarter headshot, thoughtful gaze
8. Front headshot, calm direct gaze`

// animalMultiViewLayout preserves full animal heads across all 8 panels.
const animalMultiViewLayout = `LAYOUT: two rows on one wide 16:9 image.
Top row (5 full-body standing panels at identical scale along one continuous clockwise turnaround):
1. Front view
2. Three-quarter front view (45 degrees left)
3. Side profile view (strict left-facing 90-degree silhouette)
4. Three-quarter back view (135 degrees, distinct from panel 3 and never repeating the same side profile)
5. Back view (facing directly away, do not turn head toward camera)
Bottom row (3 chest-up close-up portraits):
6. Front headshot, eyes gently closed, serene closed-lip smile
7. Three-quarter headshot, thoughtful gaze
8. Front headshot, calm direct gaze`

// BuildMultiViewPrompt assembles the turnaround-sheet prompt from the fixed
// layout plus the character description.
func BuildMultiViewPrompt(sel Selection, brief string) string {
	parts := make([]string, 0, 8)
	for _, catID := range promptOrder {
		for _, id := range sel[catID] {
			parts = append(parts, Fragment(catID, id))
		}
	}
	character := strings.Join(parts, ", ")
	if brief = strings.TrimSpace(brief); brief != "" {
		if character != "" {
			character += ". " + brief
		} else {
			character = brief
		}
	}
	if character == "" {
		character = "the exact character"
	}

	var b strings.Builder
	b.WriteString(multiViewLayout)
	b.WriteString("\n\nCHARACTER (must match reference image exactly in every panel):\n")
	b.WriteString(character)
	b.WriteString("\n\nCONSISTENCY: keep identical facial identity and hairstyle across all head-shot panels, and identical skin tone, natural body proportions, and outfit across all headless full-body panels; no text, panel labels, or logos.")
	return b.String()
}

// PickedLabels lists human labels for a selection.
func PickedLabels(sel Selection) []string {
	out := []string{}
	keys := make([]string, 0, len(sel))
	for k := range sel {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		for _, id := range sel[k] {
			if o := OptionByID(k, id); o != nil {
				out = append(out, o.LabelEN)
			}
		}
	}
	return out
}
