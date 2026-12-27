package influencer

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const expectedDualViewSheetTail = `.
LAYOUT: ONE 16:9 landscape canvas with 2 side-by-side views separated by a thin white gap on a seamless pure white background (#FFFFFF), no borders, labels, text, or extra panels.
- LEFT HALF: front-facing chest-up close-up looking at the camera.
- RIGHT HALF: front-facing full-body standing view centered neck base to shoes (HEADLESS, including both hands) with clean white margins, preserving selected proportions without cropping.
- FULL-BODY RULE: ` + headlessFullBodyRule + `
- CONSISTENCY: both views depict the exact same single character with identical face, hairstyle, selected proportions, and outfit.`

func TestReferencePromptAllowsNewCharacterAndPreservesExaggeration(t *testing.T) {
	p := BuildReferencePrompt("total", Selection{"gender": {"male"}}, "wear a blue coat")
	assert.Contains(t, p, "Extreme caricature, exaggerated proportions")
	assert.Contains(t, p, "Male")
	assert.Contains(t, p, "wear a blue coat")
	assert.Contains(t, p, "Explicit brief takes priority over selected traits; selected traits take priority over image inspiration")
	assert.Contains(t, p, "a different person")
	assert.Contains(t, p, "silhouette, palette, outfit, mood")
	assert.Contains(t, p, "Do not copy the reference background, text, or logos")
	assert.Contains(t, p, "one single new character")
	assert.Contains(t, p, "pure white background")
	assert.NotContains(t, p, "exact same character")
}

func TestReferenceOnlyPromptIsCompleteCharacterInstruction(t *testing.T) {
	const instruction = "Reference image is style inspiration only (silhouette, palette, outfit, mood); create one single new character (a different person is allowed, do not lock the reference identity). Explicit brief takes priority over selected traits; selected traits take priority over image inspiration. Do not copy the reference background, text, or logos. "
	for _, tc := range []struct {
		name, tier, brief, character string
		selection                    Selection
	}{
		{"reference only", "freak", "", "Stylized, slightly exaggerated character reference of an original character inspired by the reference image", nil},
		{"reference and brief", "normal", "  wear a blue coat  ", "Character reference of an original character inspired by the reference image. wear a blue coat", nil},
		{"reference and traits", "total", "wear a blue coat", "Extreme caricature, exaggerated proportions, character reference of a Male. wear a blue coat", Selection{"gender": {"male"}}},
		{"empty category is not a subject", "normal", "", "Character reference of an original character inspired by the reference image", Selection{"gender": {}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, instruction+tc.character+expectedDualViewSheetTail, BuildReferencePrompt(tc.tier, tc.selection, tc.brief))
		})
	}
}

func TestNoReferencePromptHasExactDualViewInstruction(t *testing.T) {
	assert.Equal(t, "Character reference of a Female. freckles, smiling"+expectedDualViewSheetTail, BuildPrompt("normal", Selection{"gender": {"female"}}, "  freckles, smiling  "))
}
