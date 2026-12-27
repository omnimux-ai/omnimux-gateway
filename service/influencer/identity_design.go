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

const defaultHumanRealismTexture = "natural unretouched human skin with visible fine pores and peach fuzz, subtle skin-tone variation with a soft flush across the nose and cheeks, fine vertical lip lines, individual hair strands with natural loose flyaways, realistic catchlights in the eyes, and authentic fabric folds and weave texture; no beauty filter or artificial skin smoothing"

func isDefaultHumanRealismTier(tier string) bool {
	trimmed := strings.TrimSpace(tier)
	return trimmed == "" || trimmed == "normal"
}

func viewModeLayoutHeader(viewMode string) string {
	switch strings.TrimSpace(viewMode) {
	case IdentityViewModeDualSheet:
		return "Generate a single 16:9 sheet with 2 side-by-side views separated by a thin white gap on a plain white backdrop, no text or labels:\n- Left: front chest-up close-up.\n- Right: front full-body standing view (head to shoes)."
	case IdentityViewModeTurnaround3:
		return "Generate a single 16:9 3-view full-body turnaround sheet at identical height on a plain white backdrop, no text or labels:\n- Left: front view.\n- Center: 90-degree side profile (facing left).\n- Right: back view (facing away, do not turn head toward camera)."
	case IdentityViewModeExpression4:
		return "Generate a single 1:1 2x2 chest-up expression grid on a plain neutral backdrop, no text or labels:\n- Top-left: gentle smile facing camera.\n- Top-right: calm direct gaze.\n- Bottom-left: subtle wink.\n- Bottom-right: three-quarter glance."
	case IdentityViewModeMultiView8:
		return "Generate a single 16:9 8-panel 360-degree turnaround sheet separated by thin white lines on a plain neutral grey backdrop, no text or labels:\n- Top row (5 full-body standing views at identical scale): 1. Front, 2. 3/4 front (45° left), 3. 90° side profile (facing left), 4. 3/4 back (135°, distinct from side profile), 5. Back (facing away, do not turn head toward camera).\n- Bottom row (3 chest-up portraits): 6. Front eyes-closed serene smile, 7. 3/4 thoughtful gaze, 8. Front calm direct gaze."
	default:
		return "Generate a single image."
	}
}

func identityReferenceSlotRole(slot string) string {
	switch strings.TrimSpace(slot) {
	case IdentityRefSlotFront:
		return "front face reference"
	case IdentityRefSlotHalf:
		return "upper-body and hairstyle reference"
	case IdentityRefSlotFull:
		return "front full-body proportions and outfit reference"
	case IdentityRefSlotSideFull:
		return "side-profile full-body posture and silhouette reference"
	default:
		return "subject reference"
	}
}

// BuildIdentityDesignPrompt compiles a minimal, reference-binding identity generation
// prompt from view mode, optional 1-4 angle reference photos, lock/inspiration mode, and prompt text.
func BuildIdentityDesignPrompt(in IdentityDesignPromptInput) string {
	viewMode := strings.TrimSpace(in.ViewMode)
	if viewMode == "" {
		viewMode = IdentityViewModeDualSheet
	}

	lines := []string{viewModeLayoutHeader(viewMode)}

	hasRefs := len(in.References) > 0
	if hasRefs {
		if in.IdentityLock {
			lines = append(lines, "- Reference mode: identity lock — keep the exact same person from the reference image(s) across all views; do not copy reference backgrounds, text, or layouts.")
		} else {
			lines = append(lines, "- Reference mode: style inspiration only — create a new original person inspired by the silhouette, palette, and outfit of the reference image(s); do not lock the reference face or copy backgrounds, text, or layouts.")
		}
		for i, ref := range in.References {
			lines = append(lines, "- Reference image "+strconv.Itoa(i+1)+": "+identityReferenceSlotRole(ref.Slot)+".")
		}
	}

	if IsAnimalTier(in.Tier) {
		lines = append(lines, "- Species: "+animalIdentity(in.Tier))
		if desc := animalDescription(in.Tier, in.Selection, false); desc != "" {
			lines = append(lines, "- Traits: "+desc+".")
		}
	} else {
		if !(hasRefs && in.IdentityLock) {
			switch in.Tier {
			case "freak":
				lines = append(lines, "- Style tier: stylized, slightly exaggerated proportions.")
			case "total":
				lines = append(lines, "- Style tier: extreme caricature, exaggerated proportions.")
			}
		}
		var parts []string
		for _, catID := range promptOrder {
			for _, id := range in.Selection[catID] {
				parts = append(parts, Fragment(catID, id))
			}
		}
		if len(parts) > 0 {
			lines = append(lines, "- Traits: "+strings.Join(parts, ", ")+".")
		}
	}

	if !IsAnimalTier(in.Tier) && (isDefaultHumanRealismTier(in.Tier) || (hasRefs && in.IdentityLock)) {
		lines = append(lines, "- Texture: "+defaultHumanRealismTexture+".")
	}
	if viewMode == IdentityViewModePortrait && strings.TrimSpace(in.Framing) != "" {
		lines = append(lines, "- Framing: "+stylingFramingFragment(in.Framing)+".")
	}
	if viewMode != IdentityViewModePortrait {
		lines = append(lines, "- Consistency: keep the exact same character, face, hairstyle, proportions, and outfit across every view.")
	}
	if prompt := strings.TrimSpace(in.Prompt); prompt != "" {
		lines = append(lines, "- Prompt: "+prompt)
	}
	return strings.Join(lines, "\n")
}
