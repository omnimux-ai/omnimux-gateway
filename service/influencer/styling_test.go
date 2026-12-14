package influencer

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStylingTaxonomyAndValidation(t *testing.T) {
	tax := StylingTaxonomy()
	require.NotNil(t, tax)
	assert.NotEmpty(t, StylingETag())
	assert.Equal(t, []string{"3:4", "9:16", "1:1", "16:9"}, tax.AspectRatios)
	assert.Len(t, tax.Framings, 3)
	assert.Len(t, tax.Categories, 8)
	assert.True(t, ValidStylingAspectRatio("3:4"))
	assert.False(t, ValidStylingAspectRatio("21:9"))
	assert.True(t, ValidStylingFraming("half_body"))
	assert.False(t, ValidStylingFraming("aerial"))

	sel, err := ValidateStylingSelection(Selection{
		"body_type": {"keep_original"},
		"makeup":    {"fresh_daily"},
		"accessory": {"sunglasses", "silk_scarf", "classic_watch"},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"sunglasses", "silk_scarf", "classic_watch"}, sel["accessory"])

	_, err = ValidateStylingSelection(Selection{
		"unknown_group": {"keep_original"},
	})
	assert.Error(t, err)

	_, err = ValidateStylingSelection(Selection{
		"body_type": {"slim", "athletic"},
	})
	assert.Error(t, err)

	_, err = ValidateStylingSelection(Selection{
		"accessory": {"sunglasses", "silk_scarf", "classic_watch", "beret_hat"},
	})
	assert.Error(t, err)
}

func TestBuildStylingPromptPrecedenceAndDepthPose(t *testing.T) {
	depthPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 2,
		References: []StylingReferenceSlot{
			{Slot: "costume", TemplateID: "costume-smart-trench", Variant: "default"},
			{Slot: "pose", TemplateID: "pose-stand-front", Variant: "depth"},
			{Slot: "scene", TemplateID: "scene-sunlit-studio", Variant: "default"},
		},
		Selection: Selection{
			"body_type": {"keep_original"},
			"makeup":    {"keep_original"},
			"costume":   {"french_chic"},
			"scene":     {"art_gallery"},
			"style":     {"natural_photo"},
		},
		Framing:     "half_body",
		AspectRatio: "3:4",
		UserPrompt:  "Keep soft window highlights on coat lapel.",
	})

	assert.Contains(t, depthPrompt, "Reference images 1 to 2")
	assert.Contains(t, depthPrompt, "SUBJECT IDENTITY LOCK")
	assert.Contains(t, depthPrompt, "Reference image 3 defines the target outfit")
	assert.Contains(t, depthPrompt, "Reference image 4 is a grayscale spatial depth map")
	assert.Contains(t, depthPrompt, "visual costume reference image takes priority")
	assert.Contains(t, depthPrompt, "visual scene reference image takes priority")
	assert.Contains(t, depthPrompt, "preserve the subject's natural body build")
	assert.Contains(t, depthPrompt, "3:4 aspect ratio")
	assert.Contains(t, depthPrompt, "Keep soft window highlights on coat lapel.")

	mannequinPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References: []StylingReferenceSlot{
			{Slot: "pose", TemplateID: "pose-sit-relaxed", Variant: "mannequin"},
		},
		Framing:     "full_body",
		AspectRatio: "9:16",
	})
	assert.Contains(t, mannequinPrompt, "Reference image 1.")
	assert.Contains(t, mannequinPrompt, "mannequin pose guide")
	assert.NotContains(t, mannequinPrompt, "grayscale spatial depth map")
	assert.Contains(t, mannequinPrompt, "9:16 aspect ratio")
}
