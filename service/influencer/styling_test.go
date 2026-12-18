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
	assert.Len(t, tax.ViewModes, 5)
	assert.Len(t, tax.Framings, 3)
	assert.Len(t, tax.Categories, 11)
	assert.NotNil(t, StylingCategoryByID("hair_colour"))
	assert.NotNil(t, StylingCategoryByID("furniture"))
	assert.NotNil(t, StylingCategoryByID("animal"))
	assert.Nil(t, StylingOptionByID("body_type", "keep_original"))
	for _, ratio := range []string{"auto", "1:1", "3:2", "2:3", "4:3", "3:4", "5:4", "4:5", "16:9", "9:16", "21:9"} {
		assert.True(t, ValidStylingAspectRatio(ratio), "expected aspect ratio %s to be valid", ratio)
	}
	assert.False(t, ValidStylingAspectRatio("7:5"))
	assert.True(t, ValidStylingViewMode("turnaround_3"))
	assert.False(t, ValidStylingViewMode("panoramic"))
	assert.Equal(t, StylingExtendedAspectRatios, StylingViewModeAllowedRatios(IdentityViewModePortrait))
	assert.Equal(t, []string{"16:9"}, StylingViewModeAllowedRatios("turnaround_3"))
	assert.Equal(t, "1:1", StylingViewModeDefaultRatio("expression_4"))
	assert.True(t, ValidStylingFraming("half_body"))
	assert.False(t, ValidStylingFraming("aerial"))

	sel, err := ValidateStylingSelection(Selection{
		"body_type":   {"keep_original"},
		"makeup":      {"fresh_daily"},
		"hair_colour": {"hc_chestnut"},
		"accessory":   {"sunglasses", "silk_scarf", "hair_clip"},
		"furniture":   {"ming_armchair"},
		"animal":      {"companion_dog"},
	})
	require.NoError(t, err)
	assert.NotContains(t, sel, "body_type")
	assert.Equal(t, []string{"hc_chestnut"}, sel["hair_colour"])
	assert.Equal(t, []string{"sunglasses", "silk_scarf", "hair_clip"}, sel["accessory"])
	assert.Equal(t, []string{"ming_armchair"}, sel["furniture"])
	assert.Equal(t, []string{"companion_dog"}, sel["animal"])

	_, err = ValidateStylingSelection(Selection{
		"unknown_group": {"keep_original"},
	})
	assert.Error(t, err)

	_, err = ValidateStylingSelection(Selection{
		"body_type": {"slim", "athletic"},
	})
	assert.Error(t, err)

	_, err = ValidateStylingSelection(Selection{
		"accessory": {"sunglasses", "silk_scarf", "hair_clip", "beret_hat"},
	})
	assert.Error(t, err)
}

func TestBuildStylingPromptPrecedenceAndModalities(t *testing.T) {
	depthPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 2,
		References: []StylingReferenceSlot{
			{Slot: "costume", TemplateID: "costume-smart-trench", Variant: "default"},
			{Slot: "pose", TemplateID: "pose-stand-front", Variant: "depth"},
			{Slot: "scene", TemplateID: "scene-sunlit-studio", Variant: "default"},
		},
		Selection: Selection{
			"body_type":   {"keep_original"},
			"makeup":      {"keep_original"},
			"hair_colour": {"hc_caramel"},
			"costume":     {"french_chic"},
			"scene":       {"art_gallery"},
			"style":       {"natural_photo"},
		},
		Framing:     "half_body",
		AspectRatio: "3:4",
		UserPrompt:  "Keep soft window highlights on coat lapel.",
	})

	assert.Contains(t, depthPrompt, "Reference images 1 to 2")
	assert.Contains(t, depthPrompt, "preserving the subject's exact facial features")
	assert.Contains(t, depthPrompt, "Reference image 3 defines the target outfit")
	assert.Contains(t, depthPrompt, "Reference image 4 is a grayscale spatial depth map")
	assert.Contains(t, depthPrompt, "visual costume reference image takes priority")
	assert.Contains(t, depthPrompt, "visual scene reference image takes priority")
	assert.Contains(t, depthPrompt, "caramel brown hair")
	assert.Contains(t, depthPrompt, "3:4 aspect ratio")

	clayPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "pose", TemplateID: "shisei-pose-p017", Variant: "clay_back"}},
		Framing:      "full_body",
		AspectRatio:  "9:16",
	})
	assert.Contains(t, clayPrompt, "3D clay mannequin pose guide")
	assert.Contains(t, clayPrompt, "rear camera perspective")

	linePrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "pose", TemplateID: "shisei-pose-p001", Variant: "line_front"}},
		Framing:      "full_body",
	})
	assert.Contains(t, linePrompt, "monochrome figure line drawing")
	assert.Contains(t, linePrompt, "never as a sketch")

	photoPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "pose", TemplateID: "shisei-pose-p015", Variant: "photo_side"}},
		Framing:      "full_body",
	})
	assert.Contains(t, photoPrompt, "real pose reference photo")
	assert.Contains(t, photoPrompt, "side profile angle")

	companionPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References: []StylingReferenceSlot{
			{Slot: "furniture", TemplateID: "shisei-furn-f024", Variant: "front"},
			{Slot: "animal", TemplateID: "shisei-animal-a004", Variant: "side"},
		},
		Framing:     "full_body",
		AspectRatio: "3:4",
	})
	assert.Contains(t, companionPrompt, "Reference image 2 defines a featured furniture piece")
	assert.Contains(t, companionPrompt, "Reference image 3 defines a companion animal")
	assert.Contains(t, companionPrompt, "side profile angle")
	assert.Contains(t, companionPrompt, "Keep the styled subject and referenced companion/prop composed naturally")

	minimalPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		Framing:      "half_body",
		AspectRatio:  "3:4",
	})
	assert.Contains(t, minimalPrompt, "preserving the subject's exact facial features")
	assert.NotContains(t, minimalPrompt, "SUBJECT IDENTITY LOCK")
	assert.NotContains(t, minimalPrompt, "IDENTITY PRIORITY")
	assert.NotContains(t, minimalPrompt, "REFERENCE IMAGE ROLES")
	assert.NotContains(t, minimalPrompt, "STYLING PARAMETERS:")
	assert.NotContains(t, minimalPrompt, "real person")
	assert.NotContains(t, minimalPrompt, "faceless")
	assert.NotContains(t, minimalPrompt, "Keep original")

	companionOptionPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		Selection: Selection{
			"furniture": {"ming_armchair"},
			"animal":    {"sitting_cat"},
		},
		Framing:     "full_body",
		AspectRatio: "3:4",
	})
	assert.Contains(t, companionOptionPrompt, "Ming-style wooden horseshoe armchair")
	assert.Contains(t, companionOptionPrompt, "poised domestic cat")
	assert.Contains(t, companionOptionPrompt, "Keep the styled subject and referenced companion/prop composed naturally")

	legacyKeepRefPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "pose", TemplateID: "pose-stand-front", Variant: "mannequin"}},
		Selection:    Selection{"pose": {"keep_original"}, "body_type": {"keep_original"}},
		Framing:      "half_body",
	})
	assert.Contains(t, legacyKeepRefPrompt, "Pose: follow the provided pose reference image accurately.")

	turnaroundPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModeTurnaround3,
		AspectRatio:  "16:9",
	})
	assert.Contains(t, turnaroundPrompt, "3-view character turnaround reference sheet")
	assert.Contains(t, turnaroundPrompt, "Three equal standing full-body columns")

	expressionPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModeExpression4,
		AspectRatio:  "1:1",
	})
	assert.Contains(t, expressionPrompt, "4-panel facial expression reference sheet")
	assert.Contains(t, expressionPrompt, "Four chest-up close-up portraits arranged in a clean 2x2 grid")

	dualPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModeDualSheet,
		AspectRatio:  "16:9",
	})
	assert.Contains(t, dualPrompt, "LEFT HALF:")
	assert.Contains(t, dualPrompt, "RIGHT HALF:")

	multi8Prompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModeMultiView8,
		AspectRatio:  "16:9",
	})
	assert.Contains(t, multi8Prompt, "8-panel 360-degree character turnaround sheet")

	naturalPortraitPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModePortrait,
		AspectRatio:  "3:4",
	})
	assert.Contains(t, naturalPortraitPrompt, "natural balanced editorial framing")

	hairRefPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "hair", TemplateID: "hair-butterfly-layers", Variant: "front"}},
		Selection:    Selection{"hair_colour": {"hc_caramel"}},
		Framing:      "half_body",
		AspectRatio:  "3:4",
	})
	assert.Contains(t, hairRefPrompt, "exact hairstyle silhouette, length, layering, parting, crown volume, and wave texture")
	assert.Contains(t, hairRefPrompt, "keeping the forehead clear without bangs")
	assert.Contains(t, hairRefPrompt, "keeping the subject's own face, makeup, and current outfit")
	assert.NotContains(t, hairRefPrompt, "SUBJECT IDENTITY LOCK")
	assert.NotContains(t, hairRefPrompt, "IDENTITY PRIORITY")
	assert.NotContains(t, hairRefPrompt, "REFERENCE IMAGE ROLES")
	assert.NotContains(t, hairRefPrompt, "real person")
	assert.NotContains(t, hairRefPrompt, "faceless")
	assert.NotContains(t, hairRefPrompt, "mannequin bust")
	assert.NotContains(t, hairRefPrompt, "exposed")
	assert.NotContains(t, hairRefPrompt, "uncovered")
	assert.NotContains(t, hairRefPrompt, "sheer")
	assert.Contains(t, hairRefPrompt, "Hairstyle: follow the provided hair reference image accurately.")
	assert.Contains(t, hairRefPrompt, "caramel brown hair (override the reference hair color while keeping natural root depth)")

	costumePrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "costume", TemplateID: "suit-square-neck", Variant: "front"}},
		Framing:      "half_body",
		AspectRatio:  "3:4",
	})
	assert.Contains(t, costumePrompt, "exact neckline geometry, sleeve length, shoulder proportions")

	multiHairPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 2,
		References:   []StylingReferenceSlot{{Slot: "hair", TemplateID: "hair-butterfly-layers", Variant: "front"}},
		Framing:      "half_body",
		AspectRatio:  "3:4",
	})
	assert.Contains(t, multiHairPrompt, "current outfit from the subject reference images")

	autoStylingPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModePortrait,
		AspectRatio:  "auto",
		UserPrompt:   "柔和窗光",
	})
	assert.NotContains(t, autoStylingPrompt, "at auto aspect ratio")

	retouchDirectPrompt := BuildStylingPrompt(StylingPromptInput{
		Mode:         StylingPromptModeRetouch,
		SubjectCount: 1,
		Framing:      "half_body",
		AspectRatio:  "auto",
		UserPrompt:   "提取服饰",
	})
	assert.Equal(t, "提取服饰", retouchDirectPrompt)
	assert.NotContains(t, retouchDirectPrompt, "photorealistic editorial portrait")
	assert.NotContains(t, retouchDirectPrompt, "facial features")
	assert.NotContains(t, retouchDirectPrompt, "half-body")
	assert.NotContains(t, retouchDirectPrompt, "centered single subject")

	retouchWithRefPrompt := BuildStylingPrompt(StylingPromptInput{
		Mode:         StylingPromptModeRetouch,
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "style", Title: "修图参考图"}},
		UserPrompt:   "换参考图里的外套",
	})
	assert.Equal(t, "换参考图里的外套", retouchWithRefPrompt)

	retouchRefFallbackPrompt := BuildStylingPrompt(StylingPromptInput{
		Mode:         StylingPromptModeRetouch,
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "style", Title: "修图参考图"}},
	})
	assert.Equal(t, "Edit Reference image 1 using the attached reference image as visual guidance.", retouchRefFallbackPrompt)
}
