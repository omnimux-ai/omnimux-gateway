package influencer

import (
	"slices"
	"strconv"
	"strings"
)

const (
	IdentityViewModePortrait     = "portrait"
	IdentityViewModeMultiView6   = "multiview_6"
	IdentityViewModeOutfitSheet  = "outfit_sheet"
	IdentityViewModeGreyStudio4  = "grey_studio_4"
	IdentityViewModeWhiteGrid6   = "white_grid_6"
	IdentityViewModeClassicSheet = "classic_sheet"
	IdentityViewModeDualSheet    = "dual_sheet"
	IdentityViewModeTurnaround3  = "turnaround_3"
	IdentityViewModeMultiView8   = "multiview_8"
	IdentityViewModeExpression4  = "expression_4"

	IdentityRefSlotFront    = "front"
	IdentityRefSlotHalf     = "half"
	IdentityRefSlotFull     = "full"
	IdentityRefSlotSideFull = "side_full"

	headlessFullBodyRule = "All full-body panels use an invisible ghost-mannequin presentation (completely headless ghost mannequin: no head, no face, no neck above collar, zero trailing hair on shoulders, chest, or back). Open necklines finish cleanly at the neck base as a flat horizontal skin-tone plane; stand or high collars stay empty hollow collars. Keep true natural unstretched body proportions at the exact scale of a full standing figure with an invisible head: leave generous empty backdrop headroom between the neck base and top panel border plus clean margin below the shoes, never vertically stretch, elongate, or zoom the body to fill the top headroom, and align shoulder lines and shoe soles evenly across full-body panels. No on-image text or panel labels."
)

var (
	IdentityViewModes = []string{
		IdentityViewModePortrait,
		IdentityViewModeMultiView6,
		IdentityViewModeOutfitSheet,
		IdentityViewModeGreyStudio4,
		IdentityViewModeWhiteGrid6,
		IdentityViewModeClassicSheet,
		IdentityViewModeDualSheet,
		IdentityViewModeTurnaround3,
		IdentityViewModeMultiView8,
		IdentityViewModeExpression4,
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
		return []string{"3:4", "9:16", "1:1", "16:9", "3:2", "4:3"}
	case IdentityViewModeExpression4:
		return []string{"1:1"}
	case IdentityViewModeDualSheet, IdentityViewModeTurnaround3, IdentityViewModeMultiView8, IdentityViewModeWhiteGrid6:
		return []string{"16:9"}
	case IdentityViewModeMultiView6, IdentityViewModeOutfitSheet, IdentityViewModeGreyStudio4:
		return []string{"3:2"}
	case IdentityViewModeClassicSheet:
		return []string{"4:3"}
	default:
		return nil
	}
}

// IdentityViewModeDefaultResolution returns the recommended output resolution tier for mode.
func IdentityViewModeDefaultResolution(mode string) string {
	switch strings.TrimSpace(mode) {
	case IdentityViewModeTurnaround3, IdentityViewModeExpression4, IdentityViewModeMultiView6, IdentityViewModeMultiView8, IdentityViewModeOutfitSheet, IdentityViewModeGreyStudio4, IdentityViewModeWhiteGrid6, IdentityViewModeClassicSheet:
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
		return "Generate a single 16:9 sheet with 2 side-by-side views separated by a thin white gap on a plain white backdrop, no on-image text or panel labels:\n- Left: front chest-up close-up (full head).\n- Right: front full-body standing view from neck base to shoes (HEADLESS), with generous empty white headroom above the neck base and clean margin below the shoes.\n- Full-body rule: " + headlessFullBodyRule
	case IdentityViewModeTurnaround3:
		return "Generate a single 16:9 3-view full-body turnaround sheet at identical height on a plain white backdrop, no on-image text or panel labels:\n- Left: front view (HEADLESS).\n- Center: 90-degree side profile (facing left, HEADLESS).\n- Right: back view (facing directly away, HEADLESS).\n- Full-body rule: " + headlessFullBodyRule
	case IdentityViewModeExpression4:
		return "Generate a single 1:1 2x2 chest-up expression grid on a plain neutral backdrop, no text or labels:\n- Top-left: gentle smile facing camera.\n- Top-right: calm direct gaze.\n- Bottom-left: subtle wink.\n- Bottom-right: three-quarter glance."
	case IdentityViewModeMultiView6:
		return "Generate a single 3:2 6-panel character reference sheet arranged in a 3x2 equal grid separated by crisp thin white lines on a plain seamless neutral grey backdrop, no on-image text or panel labels:\n- Top row (3 chest-up close-up portraits with full head): 1. Front facing camera, 2. Three-quarter view (45° left), 3. Strict 90-degree side profile (facing left).\n- Bottom row (3 full-body standing views at identical scale, ALL HEADLESS): 4. Front (HEADLESS), 5. Strict 90-degree side profile facing left (HEADLESS), 6. Back facing directly away (HEADLESS).\n- Full-body rule: " + headlessFullBodyRule
	case IdentityViewModeMultiView8:
		return "Generate a single 16:9 8-panel 360-degree turnaround sheet separated by thin white lines on a plain neutral grey backdrop, no on-image text or panel labels:\n- Top row (5 full-body standing views at identical scale, ALL HEADLESS): 1. Front (HEADLESS), 2. 3/4 front (45° left, HEADLESS), 3. 90° side profile (facing left, HEADLESS), 4. 3/4 back (135°, distinct from side profile, HEADLESS), 5. Back (facing directly away, HEADLESS).\n- Bottom row (3 chest-up portraits with full head): 6. Front eyes-closed serene smile, 7. 3/4 thoughtful gaze, 8. Front calm direct gaze.\n- Full-body rule: " + headlessFullBodyRule
	case IdentityViewModeOutfitSheet:
		return "Generate a single 3:2 outfit reference sheet on a seamless light neutral backdrop, no on-image text or panel labels:\n- Left (~55% width, 3 equal-height full-body standing views, ALL HEADLESS): Front (HEADLESS), 90° side profile facing left (HEADLESS), Back facing directly away (HEADLESS).\n- Right (~45% width): tidy 2x2 grid of floating invisible ghost-mannequin garment breakdowns (main outfit front, main outfit back, neckline and fabric detail, footwear and accessories detail — zero person or visible skin) above a horizontal 5-swatch flat color palette bar matching the outfit.\n- Full-body rule: " + headlessFullBodyRule
	case IdentityViewModeWhiteGrid6:
		return "Generate a single 16:9 6-panel vertical character sheet on a seamless pure white backdrop (#FFFFFF) separated by thin dividing lines, no on-image text or panel labels:\n- Panels 1 to 3 (left half, 3 full-body standing views at identical scale, ALL HEADLESS): 1. Front (HEADLESS), 2. 90° side profile facing left (HEADLESS), 3. Back facing directly away (HEADLESS).\n- Panels 4 to 6 (right half, 3 head-and-shoulders close-ups with full head): 4. Front facing camera, 5. Three-quarter view (45° left), 6. 90° side profile facing left.\n- Full-body rule: " + headlessFullBodyRule
	case IdentityViewModeGreyStudio4:
		return "Generate a single 3:2 4-panel studio casting sheet on a seamless neutral light grey backdrop, no on-image text or panel labels:\n- Panel 1 (left ~35% width): large chest-up portrait close-up looking at camera (full head).\n- Panels 2 to 4 (right ~65% width, 3 equal-height full-body standing views, ALL HEADLESS): 2. Front (HEADLESS), 3. 90° side profile facing left (HEADLESS), 4. Back facing directly away (HEADLESS).\n- Full-body rule: " + headlessFullBodyRule
	case IdentityViewModeClassicSheet:
		return "Generate a single 4:3 classic 3-column character sheet on a clean warm-white backdrop, no on-image text, panel labels, or watermarks:\n- Left column (~25% width): visual profile card featuring a front chest-up portrait (full head) above minimal flat color palette swatches matching the styling (zero printed text).\n- Center column (~50% width, 3 equal-height full-body standing views, ALL HEADLESS): Front (HEADLESS), 90° side profile facing left (HEADLESS), Back facing directly away (HEADLESS).\n- Right column (~25% width, 3 stacked detail panels): Top — three-quarter head-and-shoulders close-up (full head); Middle — upper garment neckline and fabric detail; Bottom — footwear and styling detail.\n- Full-body rule: " + headlessFullBodyRule
	default:
		return "Generate a single image."
	}
}

func animalViewModeLayoutHeader(viewMode string) string {
	switch strings.TrimSpace(viewMode) {
	case IdentityViewModeDualSheet:
		return "Generate a single 16:9 sheet with 2 side-by-side views separated by a thin white gap on a plain white backdrop, no text or labels:\n- Left: front chest-up close-up (full animal head, ears, muzzle, and fur).\n- Right: front bipedal full-body standing view (head to paws, preserving ears, limbs, and full tail)."
	case IdentityViewModeTurnaround3:
		return "Generate a single 16:9 3-view full-body turnaround sheet at identical height on a plain white backdrop, no text or labels:\n- Left: front view (full animal head to paws).\n- Center: 90-degree side profile (facing left, full animal head to paws).\n- Right: back view (facing directly away, do not turn head toward camera, full animal head to paws)."
	case IdentityViewModeExpression4:
		return "Generate a single 1:1 2x2 chest-up expression grid on a plain neutral backdrop, no text or labels:\n- Top-left: gentle smile facing camera.\n- Top-right: calm direct gaze.\n- Bottom-left: subtle wink.\n- Bottom-right: three-quarter glance."
	case IdentityViewModeMultiView6:
		return "Generate a single 3:2 6-panel character reference sheet arranged in a 3x2 equal grid separated by crisp thin white lines on a plain seamless neutral grey backdrop, no text or labels:\n- Top row (3 chest-up close-up portraits with full animal head): 1. Front facing camera, 2. Three-quarter view (45° left), 3. Strict 90-degree side profile (facing left).\n- Bottom row (3 bipedal full-body standing views at identical scale, full head to paws): 4. Front, 5. Strict 90-degree side profile facing left, 6. Back facing directly away (do not turn head toward camera)."
	case IdentityViewModeMultiView8:
		return "Generate a single 16:9 8-panel 360-degree turnaround sheet separated by thin white lines on a plain neutral grey backdrop, no text or labels:\n- Top row (5 bipedal full-body standing views at identical scale, full head to paws): 1. Front, 2. 3/4 front (45° left), 3. 90° side profile (facing left), 4. 3/4 back (135°, distinct from side profile), 5. Back (facing directly away, do not turn head toward camera).\n- Bottom row (3 chest-up portraits with full animal head): 6. Front eyes-closed serene smile, 7. 3/4 thoughtful gaze, 8. Front calm direct gaze."
	case IdentityViewModeOutfitSheet:
		return "Generate a single 3:2 outfit reference sheet on a seamless light neutral backdrop, no text or labels:\n- Left (~55% width, 3 equal-height bipedal full-body standing views, full animal head to paws): Front, 90° side profile facing left, Back facing directly away (do not turn head toward camera).\n- Right (~45% width): tidy 2x2 grid of floating invisible ghost-mannequin garment breakdowns (main outfit front, main outfit back, neckline and fabric detail, footwear and accessories detail — zero person, animal, or visible skin) above a horizontal 5-swatch flat color palette bar matching the outfit."
	case IdentityViewModeWhiteGrid6:
		return "Generate a single 16:9 6-panel vertical character sheet on a seamless pure white backdrop (#FFFFFF) separated by thin dividing lines, no text or labels:\n- Panels 1 to 3 (left half, 3 bipedal full-body standing views at identical scale, full head to paws): 1. Front, 2. 90° side profile facing left, 3. Back facing directly away (do not turn head toward camera).\n- Panels 4 to 6 (right half, 3 head-and-shoulders close-ups with full animal head): 4. Front facing camera, 5. Three-quarter view (45° left), 6. 90° side profile facing left."
	case IdentityViewModeGreyStudio4:
		return "Generate a single 3:2 4-panel studio casting sheet on a seamless neutral light grey backdrop, no text or labels:\n- Panel 1 (left ~35% width): large chest-up portrait close-up looking at camera (full animal head).\n- Panels 2 to 4 (right ~65% width, 3 equal-height bipedal full-body standing views, full head to paws): 2. Front, 3. 90° side profile facing left, 4. Back facing directly away (do not turn head toward camera)."
	case IdentityViewModeClassicSheet:
		return "Generate a single 4:3 classic 3-column character sheet on a clean warm-white backdrop, no text, labels, or watermarks:\n- Left column (~25% width): visual profile card featuring a front chest-up portrait (full animal head) above minimal flat color palette swatches matching the styling (zero printed text).\n- Center column (~50% width, 3 equal-height bipedal full-body standing views, full head to paws): Front, 90° side profile facing left, Back facing directly away (do not turn head toward camera).\n- Right column (~25% width, 3 stacked detail panels): Top — three-quarter head-and-shoulders close-up (full animal head); Middle — upper garment neckline and fabric detail; Bottom — footwear and styling detail."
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

func viewModeHasPortraitPanels(viewMode string) bool {
	switch strings.TrimSpace(viewMode) {
	case IdentityViewModeTurnaround3, IdentityViewModeOutfitSheet:
		return false
	default:
		return true
	}
}

// BuildIdentityDesignPrompt compiles a minimal, reference-binding identity generation
// prompt from view mode, optional 1-4 angle reference photos, lock/inspiration mode, and prompt text.
func BuildIdentityDesignPrompt(in IdentityDesignPromptInput) string {
	viewMode := strings.TrimSpace(in.ViewMode)
	if viewMode == "" {
		viewMode = IdentityViewModeDualSheet
	}

	header := viewModeLayoutHeader(viewMode)
	if IsAnimalTier(in.Tier) {
		header = animalViewModeLayoutHeader(viewMode)
	}
	lines := []string{header}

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
		if !IsAnimalTier(in.Tier) && viewMode != IdentityViewModeExpression4 {
			if viewModeHasPortraitPanels(viewMode) {
				lines = append(lines, "- Consistency: keep the exact same character with identical facial identity and hairstyle in close-up portrait panels, and identical skin tone, natural body proportions, and outfit across all headless full-body panels.")
			} else {
				lines = append(lines, "- Consistency: keep the exact same character with identical skin tone, natural body proportions, and outfit across all headless full-body panels.")
			}
		} else {
			lines = append(lines, "- Consistency: keep the exact same character, face, hairstyle, proportions, and outfit across every view.")
		}
	}
	if prompt := strings.TrimSpace(in.Prompt); prompt != "" {
		lines = append(lines, "- Prompt: "+prompt)
	}
	return strings.Join(lines, "\n")
}
