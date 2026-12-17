package influencer

import (
	"slices"
	"strconv"
	"strings"
)

const (
	IdentityViewModePortrait    = "portrait"
	IdentityViewModeDualSheet   = "dual_sheet"
	IdentityViewModeTurnaround3 = "turnaround_3"
	IdentityViewModeExpression4 = "expression_4"
	IdentityViewModeMultiView8  = "multiview_8"

	IdentityRefSlotFront    = "front"
	IdentityRefSlotHalf     = "half"
	IdentityRefSlotFull     = "full"
	IdentityRefSlotSideFull = "side_full"
)

var (
	IdentityViewModes = []string{
		IdentityViewModePortrait,
		IdentityViewModeDualSheet,
		IdentityViewModeTurnaround3,
		IdentityViewModeExpression4,
		IdentityViewModeMultiView8,
	}

	IdentityReferenceSlots = []string{
		IdentityRefSlotFront,
		IdentityRefSlotHalf,
		IdentityRefSlotFull,
		IdentityRefSlotSideFull,
	}
)

// IdentityReferenceInput describes one optional uploaded portrait/body reference slot.
type IdentityReferenceInput struct {
	Slot string
}

// IdentityDesignPromptInput holds validated parameters used to build an identity image prompt.
type IdentityDesignPromptInput struct {
	ViewMode     string
	AspectRatio  string
	Framing      string
	Prompt       string
	Tier         string
	Selection    Selection
	References   []IdentityReferenceInput
	IdentityLock bool
}

// ValidIdentityViewMode reports whether mode is one of the supported character view modes.
func ValidIdentityViewMode(mode string) bool {
	return slices.Contains(IdentityViewModes, strings.TrimSpace(mode))
}

// ValidIdentityReferenceSlot reports whether slot is empty or one of the 4 capture angle slots.
func ValidIdentityReferenceSlot(slot string) bool {
	trimmed := strings.TrimSpace(slot)
	return trimmed == "" || slices.Contains(IdentityReferenceSlots, trimmed)
}

// IdentityViewModeAllowedRatios returns the supported aspect ratios for mode.
func IdentityViewModeAllowedRatios(mode string) []string {
	switch strings.TrimSpace(mode) {
	case IdentityViewModePortrait:
		return []string{"3:4", "9:16", "1:1"}
	case IdentityViewModeExpression4:
		return []string{"1:1"}
	case IdentityViewModeDualSheet, IdentityViewModeTurnaround3, IdentityViewModeMultiView8:
		return []string{"16:9"}
	default:
		return nil
	}
}

// IdentityViewModeDefaultResolution returns the recommended output resolution tier for mode.
func IdentityViewModeDefaultResolution(mode string) string {
	switch strings.TrimSpace(mode) {
	case IdentityViewModeTurnaround3, IdentityViewModeExpression4, IdentityViewModeMultiView8:
		return "2K"
	default:
		return "1K"
	}
}

func identityReferenceSlotRole(slot string) string {
	switch strings.TrimSpace(slot) {
	case IdentityRefSlotFront:
		return "front-facing face portrait defining facial identity, features, and expression"
	case IdentityRefSlotHalf:
		return "upper-body portrait defining hairstyle, neckline, and shoulder proportions"
	case IdentityRefSlotFull:
		return "front full-body standing photo defining overall stature, leg-to-torso ratio, and front outfit"
	case IdentityRefSlotSideFull:
		return "side-profile full-body standing photo defining side facial silhouette, posture curve, and side garment drape"
	default:
		return "subject reference photo"
	}
}

func buildIdentityCharacterDescription(tier string, sel Selection, userPrompt string, hasRefs, identityLock bool) string {
	var parts []string
	if IsAnimalTier(tier) {
		parts = append(parts, animalIdentity(tier))
		if desc := animalDescription(tier, sel, false); desc != "" {
			parts = append(parts, desc)
		}
	} else {
		for _, catID := range promptOrder {
			for _, id := range sel[catID] {
				parts = append(parts, Fragment(catID, id))
			}
		}
	}
	character := strings.Join(parts, ", ")
	prompt := strings.TrimSpace(userPrompt)
	if prompt != "" {
		if character != "" {
			character += ". " + prompt
		} else {
			character = prompt
		}
	}
	if character == "" {
		if hasRefs && identityLock {
			character = "the exact person shown in the subject reference photo(s)"
		} else if hasRefs {
			character = "an original character inspired by the reference photo(s)"
		} else {
			character = "a natural realistic character"
		}
	}
	if !IsAnimalTier(tier) && (tier == "freak" || tier == "total") && !(hasRefs && identityLock) {
		return tierLead(tier) + ": " + character
	}
	return character
}

// BuildIdentityDesignPrompt compiles the structured identity generation prompt from
// view mode, optional 1-4 angle reference photos, lock/inspiration mode, and prompt text.
func BuildIdentityDesignPrompt(in IdentityDesignPromptInput) string {
	viewMode := strings.TrimSpace(in.ViewMode)
	if viewMode == "" {
		viewMode = IdentityViewModeDualSheet
	}
	aspectRatio := strings.TrimSpace(in.AspectRatio)
	if aspectRatio == "" {
		if ratios := IdentityViewModeAllowedRatios(viewMode); len(ratios) > 0 {
			aspectRatio = ratios[0]
		} else {
			aspectRatio = "16:9"
		}
	}

	var b strings.Builder

	switch viewMode {
	case IdentityViewModePortrait:
		b.WriteString("Create one cohesive, photorealistic character portrait photograph.")
	case IdentityViewModeDualSheet:
		b.WriteString("Create ONE character reference image on a 16:9 landscape canvas with exactly two side-by-side views in a single row: LEFT HALF and RIGHT HALF, approximately equal width, separated only by a narrow white gap; no borders, labels, text, inset panels or additional views.")
	case IdentityViewModeTurnaround3:
		b.WriteString("Create ONE 3-view character turnaround reference sheet on a 16:9 landscape canvas with exactly three equal-width vertical full-body columns side by side, separated only by thin clean white lines; no text, labels, numbers, borders, or extra inset panels.")
	case IdentityViewModeExpression4:
		b.WriteString("Create ONE 4-panel facial expression reference sheet on a 1:1 square canvas arranged in a clean 2x2 grid separated only by thin white lines; no text, labels, borders, or extra panels.")
	case IdentityViewModeMultiView8:
		b.WriteString("Create a professional 8-panel 360-degree character turnaround reference sheet on one wide 16:9 canvas arranged in two rows separated by clean thin white dividing lines; no text, no labels, no logos.")
	}

	hasRefs := len(in.References) > 0
	if hasRefs {
		b.WriteString("\n\n")
		if in.IdentityLock {
			b.WriteString("SUBJECT IDENTITY LOCK: Strictly preserve the exact same single person across every view from the provided reference photo(s) — maintain authentic facial bone structure, eyes, nose, lips, jawline, skin tone, hairline, and proportions without drifting into a different person.")
		} else {
			b.WriteString("STYLE INSPIRATION ONLY: Use the reference image(s) only as inspiration for silhouette, styling, colour palette, outfit, and overall mood. Create a fresh original person and do not lock the reference person's face or copy the reference background, text, or logos.")
		}
		b.WriteString("\nREFERENCE IMAGE ROLES:")
		for i, ref := range in.References {
			b.WriteString("\n- Reference image ")
			b.WriteString(strconv.Itoa(i + 1))
			b.WriteString(": ")
			b.WriteString(identityReferenceSlotRole(ref.Slot))
			b.WriteString(".")
		}
	}

	b.WriteString("\n\nCHARACTER DESIGN:\n")
	b.WriteString(buildIdentityCharacterDescription(in.Tier, in.Selection, in.Prompt, hasRefs, in.IdentityLock))

	b.WriteString("\n\nLAYOUT AND COMPOSITION:\n")
	switch viewMode {
	case IdentityViewModePortrait:
		b.WriteString("Single subject composition using ")
		b.WriteString(stylingFramingFragment(in.Framing))
		b.WriteString(", formatted at ")
		b.WriteString(aspectRatio)
		b.WriteString(" aspect ratio. Keep the single subject cleanly centered with realistic hands and natural perspective; zero split panels, zero borders, and zero text or watermarks.")
	case IdentityViewModeDualSheet:
		b.WriteString("LEFT HALF: a large front-facing chest-up portrait looking straight into the camera, face as the visual focus, both eyes and chin fully visible, cropped naturally at the upper chest.\n")
		b.WriteString("RIGHT HALF: a front-facing full-body standing view of the exact same character centered within this half, showing the complete silhouette from top of hairstyle to soles of both shoes including both hands within 90-94% panel height with clean margins.\n")
		b.WriteString("BACKGROUND: both views isolated on a seamless pure white background (#FFFFFF), flat, even and shadow-free, with only a subtle soft contact shadow directly beneath the feet.\n")
		b.WriteString("LAYOUT PRIORITY: these fixed 16:9 two-view framing and pure white background requirements take strict precedence over conflicting scene, setting, or composition hints in the character design prompt; interpret the prompt purely as appearance, hair, makeup, and wardrobe guidance.")
	case IdentityViewModeTurnaround3:
		b.WriteString("Three equal standing full-body columns aligned at identical head and shoe-sole baselines from left to right:\n")
		b.WriteString("1. Left column: front-facing full-body standing view looking straight into the camera.\n")
		b.WriteString("2. Center column: clean 90-degree side profile full-body standing view (strictly left-facing 90-degree profile distinct from front and back columns) showing side facial contour, posture, and side garment silhouette.\n")
		b.WriteString("3. Right column: full-body back view showing rear hairstyle, back tailoring, and full standing stance.\n")
		b.WriteString("BACKGROUND: seamless pure white or light neutral studio backdrop (#FFFFFF) with only a subtle contact shadow beneath the feet.\n")
		b.WriteString("LAYOUT PRIORITY: this fixed 3-column full-body turnaround geometry and clean studio backdrop take strict precedence over any conflicting background or scene descriptions in the prompt; apply the prompt strictly to face, hair, makeup, body, and outfit.")
	case IdentityViewModeExpression4:
		b.WriteString("Four chest-up close-up portraits of the exact same person with identical makeup, hairstyle, outfit, and studio lighting in a 2x2 grid:\n")
		b.WriteString("1. Top-left: warm gentle natural smile facing straight into the camera.\n")
		b.WriteString("2. Top-right: calm, poised, confident gaze directly at the lens.\n")
		b.WriteString("3. Bottom-left: playful subtle wink with relaxed charming expression.\n")
		b.WriteString("4. Bottom-right: subtle three-quarter turn glancing calmly back toward the camera.\n")
		b.WriteString("BACKGROUND: clean seamless neutral light studio backdrop with no props or environment clutter.\n")
		b.WriteString("LAYOUT PRIORITY: this fixed 1:1 2x2 close-up expression grid and neutral studio backdrop take strict precedence over any conflicting scene or full-body composition hints in the prompt.")
	case IdentityViewModeMultiView8:
		b.WriteString("Top row — five full-body standing panels at identical scale, head to toe, advancing sequentially through one continuous clockwise turnaround rotation: 1. Front view, 2. Three-quarter front view (45 degrees left), 3. Side profile view (strict left-facing 90-degree silhouette), 4. Three-quarter back view (turned 135 degrees away from camera showing rear shoulder contour, never duplicating panel 3's angle), 5. Back view.\n")
		b.WriteString("Bottom row — three large chest-up close-up portraits: 6. Front headshot with eyes gently closed and serene closed-lip smile, 7. Three-quarter headshot with thoughtful gaze, 8. Front headshot looking straight into the lens, poised and confident.\n")
		b.WriteString("BACKGROUND: plain seamless neutral grey studio background in every panel with consistent soft diffused studio lighting.\n")
		b.WriteString("LAYOUT PRIORITY: this fixed 16:9 8-panel turnaround sheet layout and neutral studio backdrop take strict precedence over any conflicting scene or background descriptions in the prompt.")
	}

	b.WriteString("\n\nQUALITY AND CONSISTENCY: shot on a full-frame camera with crisp focus, natural skin micro-texture with realistic pores, fine individual hair strands, realistic fabric drape and folds, and consistent face, skin tone, hair, and wardrobe across every panel without waxy smoothing, plastic skin, text, labels, or watermarks.")
	return b.String()
}
