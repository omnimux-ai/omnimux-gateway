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
	assert.Equal(t, []string{"3:4", "9:16", "1:1", "16:9", "3:2", "4:3"}, tax.AspectRatios)
	assert.Len(t, tax.ViewModes, 10)
	assert.Len(t, tax.Framings, 3)
	assert.Len(t, tax.Categories, 12)
	assert.NotNil(t, StylingCategoryByID("hair_colour"))
	assert.NotNil(t, StylingCategoryByID("lighting"))
	assert.NotNil(t, StylingCategoryByID("furniture"))
	assert.NotNil(t, StylingCategoryByID("animal"))
	hairCat := StylingCategoryByID("hair")
	require.NotNil(t, hairCat)
	assert.Equal(t, "hair", hairCat.TemplateSlot)
	lightingCat := StylingCategoryByID("lighting")
	require.NotNil(t, lightingCat)
	assert.Equal(t, "lighting", lightingCat.TemplateSlot)
	assert.Nil(t, StylingOptionByID("body_type", "keep_original"))
	for _, ratio := range []string{"auto", "1:1", "3:2", "2:3", "4:3", "3:4", "5:4", "4:5", "16:9", "9:16", "21:9"} {
		assert.True(t, ValidStylingAspectRatio(ratio), "expected aspect ratio %s to be valid", ratio)
	}
	assert.False(t, ValidStylingAspectRatio("7:5"))
	assert.True(t, ValidStylingViewMode("turnaround_3"))
	assert.True(t, ValidStylingViewMode("multiview_6"))
	assert.True(t, ValidStylingViewMode("outfit_sheet"))
	assert.True(t, ValidStylingViewMode("grey_studio_4"))
	assert.True(t, ValidStylingViewMode("white_grid_6"))
	assert.True(t, ValidStylingViewMode("classic_sheet"))
	assert.False(t, ValidStylingViewMode("panoramic"))
	assert.Equal(t, StylingExtendedAspectRatios, StylingViewModeAllowedRatios(IdentityViewModePortrait))
	assert.Equal(t, []string{"3:4", "9:16", "1:1", "16:9", "3:2", "4:3"}, IdentityViewModeAllowedRatios(IdentityViewModePortrait))
	assert.Equal(t, []string{"16:9"}, StylingViewModeAllowedRatios("turnaround_3"))
	assert.Equal(t, []string{"3:2"}, StylingViewModeAllowedRatios("multiview_6"))
	assert.Equal(t, []string{"3:2"}, StylingViewModeAllowedRatios("outfit_sheet"))
	assert.Equal(t, []string{"3:2"}, StylingViewModeAllowedRatios("grey_studio_4"))
	assert.Equal(t, []string{"16:9"}, StylingViewModeAllowedRatios("white_grid_6"))
	assert.Equal(t, []string{"4:3"}, StylingViewModeAllowedRatios("classic_sheet"))
	assert.Equal(t, "1:1", StylingViewModeDefaultRatio("expression_4"))
	assert.Equal(t, "3:2", StylingViewModeDefaultRatio("multiview_6"))
	assert.Equal(t, "4:3", StylingViewModeDefaultRatio("classic_sheet"))
	assert.Equal(t, "2K", IdentityViewModeDefaultResolution(IdentityViewModeMultiView6))
	assert.Equal(t, "2K", IdentityViewModeDefaultResolution(IdentityViewModeOutfitSheet))
	assert.Equal(t, "2K", IdentityViewModeDefaultResolution(IdentityViewModeGreyStudio4))
	assert.Equal(t, "2K", IdentityViewModeDefaultResolution(IdentityViewModeWhiteGrid6))
	assert.Equal(t, "2K", IdentityViewModeDefaultResolution(IdentityViewModeClassicSheet))
	assert.Equal(t, "1K", IdentityViewModeDefaultResolution(IdentityViewModePortrait))
	assert.Equal(t, "1K", IdentityViewModeDefaultResolution(IdentityViewModeDualSheet))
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
			{Slot: "pose", TemplateID: "pose-stand-front", Variant: "depth", Title: "Standing front"},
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

	assert.Contains(t, depthPrompt, "Reference images 1 to 2 (same person; keep their identity).")
	assert.Contains(t, depthPrompt, "- Outfit: apply the outfit, tailoring, neckline, and garment details from Reference image 3.")
	assert.Contains(t, depthPrompt, "- Pose: follow only the body posture, limb positions, head orientation, and camera angle from Reference image 4 (depth map, Standing front); do not copy its grayscale depth rendering.")
	assert.Contains(t, depthPrompt, "- Scene: use the environment and lighting from Reference image 5.")
	assert.Contains(t, depthPrompt, "- Outfit: prioritize Reference image 3, harmonized with")
	assert.Contains(t, depthPrompt, "- Scene: prioritize Reference image 5, harmonized with")
	assert.Contains(t, depthPrompt, "- Hair Color: caramel brown hair.")
	assert.Contains(t, depthPrompt, "- Framing: waist-up to mid-thigh half-body editorial portrait framing")
	assert.Contains(t, depthPrompt, "- Prompt: Keep soft window highlights on coat lapel.")
	assert.NotContains(t, depthPrompt, "3:4 aspect ratio")
	assert.NotContains(t, depthPrompt, "editorial portrait of the subject")
	assert.NotContains(t, depthPrompt, "Styling details:")

	customPosePrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "pose", Title: "IMG_9912.png"}},
		AspectRatio:  "9:16",
	})
	assert.Equal(t, "Generate a single image.\n- Subject: Reference image 1 (keep the same person's identity).\n- Pose: follow only the body posture, limb positions, head orientation, and camera angle from Reference image 2; do not copy its rendering style, face, outfit, or background.\n- Texture: "+defaultHumanRealismTexture+".", customPosePrompt)
	assert.NotContains(t, customPosePrompt, "3D clay mannequin")
	assert.NotContains(t, customPosePrompt, "IMG_9912.png")
	assert.NotContains(t, customPosePrompt, "editorial portrait")
	assert.NotContains(t, customPosePrompt, "natural balanced editorial")
	assert.NotContains(t, customPosePrompt, "centered single subject")
	assert.NotContains(t, customPosePrompt, "Styling details:")

	makeupRefPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "makeup", TemplateID: "makeup-pure-peach", Variant: "front"}},
		AspectRatio:  "3:4",
	})
	assert.Contains(t, makeupRefPrompt, "- Makeup: apply ONLY the facial makeup look (")
	assert.Contains(t, makeupRefPrompt, "aegyo-sal")
	assert.Contains(t, makeupRefPrompt, "without copying the reference person's face, hair, clothing, or jewelry.")

	clayPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "pose", TemplateID: "shisei-pose-p017", Variant: "clay_back", Title: "Standing back-turned glance"}},
		Framing:      "full_body",
		AspectRatio:  "9:16",
	})
	assert.Contains(t, clayPrompt, "(3D mannequin, Standing back-turned glance, rear view); do not copy its clay or mannequin appearance.")

	mannequinPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "pose", TemplateID: "pose-stand-front", Variant: "mannequin", Title: "Neutral stand"}},
	})
	assert.Contains(t, mannequinPrompt, "(3D mannequin, Neutral stand); do not copy its clay or mannequin appearance.")

	linePrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "pose", TemplateID: "shisei-pose-p001", Variant: "line_front", Title: "Reclining sit"}},
		Framing:      "full_body",
	})
	assert.Contains(t, linePrompt, "(line drawing, Reclining sit); do not copy its sketch or line-art style.")
	assert.NotContains(t, linePrompt, "render as a real photograph")

	photoPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "pose", TemplateID: "shisei-pose-p015", Variant: "photo_side", Title: "Contrapposto stand"}},
		Framing:      "full_body",
	})
	assert.Contains(t, photoPrompt, "(Contrapposto stand, side profile); do not copy the reference person's identity, outfit, or background.")

	companionPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References: []StylingReferenceSlot{
			{Slot: "furniture", TemplateID: "shisei-furn-f024", Variant: "front"},
			{Slot: "animal", TemplateID: "shisei-animal-a004", Variant: "side"},
		},
		Framing:     "full_body",
		AspectRatio: "3:4",
	})
	assert.Contains(t, companionPrompt, "- Furniture: include the piece from Reference image 2 in the scene.")
	assert.Contains(t, companionPrompt, "- Animal: include the animal from Reference image 3 (side profile) in the scene.")

	minimalPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		AspectRatio:  "3:4",
	})
	assert.Equal(t, "Generate a single image.\n- Subject: Reference image 1 (keep the same person's identity).\n- Texture: "+defaultHumanRealismTexture+".", minimalPrompt)
	assert.NotContains(t, minimalPrompt, "lived-in everyday background")
	assert.NotContains(t, minimalPrompt, "wide-angle lens distortion")
	assert.NotContains(t, minimalPrompt, "SUBJECT IDENTITY LOCK")
	assert.NotContains(t, minimalPrompt, "IDENTITY PRIORITY")
	assert.NotContains(t, minimalPrompt, "REFERENCE IMAGE ROLES")
	assert.NotContains(t, minimalPrompt, "STYLING PARAMETERS:")
	assert.NotContains(t, minimalPrompt, "natural balanced editorial")
	assert.NotContains(t, minimalPrompt, "centered single subject")
	assert.NotContains(t, minimalPrompt, "realistic hands")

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

	legacyKeepRefPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "pose", TemplateID: "pose-stand-front", Variant: "mannequin"}},
		Selection:    Selection{"pose": {"keep_original"}, "body_type": {"keep_original"}},
		Framing:      "half_body",
	})
	assert.Contains(t, legacyKeepRefPrompt, "- Pose: follow only the body posture, limb positions, head orientation, and camera angle from Reference image 2 (3D mannequin);")
	assert.NotContains(t, legacyKeepRefPrompt, "follow the provided pose reference image accurately")

	turnaroundPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModeTurnaround3,
		AspectRatio:  "16:9",
	})
	assert.Contains(t, turnaroundPrompt, "16:9 3-view full-body turnaround sheet")
	assert.Contains(t, turnaroundPrompt, "HEADLESS")
	assert.Contains(t, turnaroundPrompt, headlessFullBodyRule)
	assert.Contains(t, turnaroundPrompt, "- Consistency: keep the exact same subject")

	expressionPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModeExpression4,
		AspectRatio:  "1:1",
	})
	assert.Contains(t, expressionPrompt, "1:1 2x2 chest-up expression grid")
	assert.Contains(t, expressionPrompt, "- Top-left: gentle smile facing camera.")
	assert.NotContains(t, expressionPrompt, "HEADLESS")

	dualPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModeDualSheet,
		AspectRatio:  "16:9",
	})
	assert.Contains(t, dualPrompt, "- Left: front chest-up close-up (full head).")
	assert.Contains(t, dualPrompt, "- Right: front full-body standing view from neck base to shoes (HEADLESS)")
	assert.Contains(t, dualPrompt, headlessFullBodyRule)

	multi8Prompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModeMultiView8,
		AspectRatio:  "16:9",
	})
	assert.Contains(t, multi8Prompt, "8-panel 360-degree turnaround sheet")
	assert.Contains(t, multi8Prompt, "ALL HEADLESS")
	assert.Contains(t, multi8Prompt, headlessFullBodyRule)

	hairRefPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "hair", TemplateID: "hair-butterfly-layers", Variant: "front"}},
		Selection:    Selection{"hair_colour": {"hc_caramel"}},
		Framing:      "half_body",
		AspectRatio:  "3:4",
	})
	assert.Contains(t, hairRefPrompt, "- Hairstyle: apply the hairstyle shape, length, and texture from Reference image 2 onto the subject (keep the forehead clear without bangs if Reference image 2 has no bangs).")
	assert.Contains(t, hairRefPrompt, "- Hair Color: caramel brown hair (override hair color from Reference image 2).")
	assert.NotContains(t, hairRefPrompt, "Hairstyle: follow the provided hair reference image accurately.")

	costumePrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References:   []StylingReferenceSlot{{Slot: "costume", TemplateID: "suit-square-neck", Variant: "front"}},
		Framing:      "half_body",
		AspectRatio:  "3:4",
	})
	assert.Contains(t, costumePrompt, "- Outfit: apply the outfit, tailoring, neckline, and garment details from Reference image 2.")

	sceneStylePrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References: []StylingReferenceSlot{
			{Slot: "scene", Variant: "below"},
			{Slot: "style", Variant: "above"},
			{Slot: "accessory", Variant: "front"},
		},
	})
	assert.Contains(t, sceneStylePrompt, "- Scene: use the environment and lighting from Reference image 2 (low angle).")
	assert.Contains(t, sceneStylePrompt, "- Style: apply only the visual art style, rendering medium, color grading, and surface texture from Reference image 3 (high angle); do not copy subject identity or pose.")
	assert.Contains(t, sceneStylePrompt, "- Accessory: include the item from Reference image 4 on the subject.")
	assert.NotContains(t, sceneStylePrompt, "- Texture:")

	// Smartphone candid style adds lived-in scene, lens distortion, grain, and imperfect makeup on top of the baseline.
	candidOpt := StylingOptionByID("style", "smartphone_candid")
	require.NotNil(t, candidOpt)
	assert.Equal(t, "Smartphone candid", candidOpt.LabelEN)
	assert.Equal(t, "https://files.omnimux.ai/asset-catalog/v1/thumbs/style-art-jp-clean-film/90486e8486789136bc79f61614843f735088bc68f0468318fe32687dec8f3d95.webp", candidOpt.ImageURL)
	candidSel, err := ValidateStylingSelection(Selection{"style": {"smartphone_candid"}})
	require.NoError(t, err)
	candidPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		Selection:    candidSel,
	})
	assert.Contains(t, candidPrompt, "lived-in everyday background atmosphere")
	assert.Contains(t, candidPrompt, "subtle wide-angle lens distortion")
	assert.Contains(t, candidPrompt, "understated imperfect daily makeup")
	assert.Contains(t, candidPrompt, "CMOS digital grain")
	assert.Contains(t, candidPrompt, "- Texture: "+defaultHumanRealismTexture+".")

	// Built-in editorial/natural styles keep the default realism texture without smartphone lens or lived-in background overrides.
	for _, styleID := range []string{"magazine_editorial", "natural_photo", "high_key_fashion"} {
		p := BuildStylingPrompt(StylingPromptInput{
			SubjectCount: 1,
			Selection:    Selection{"style": {styleID}},
		})
		assert.Contains(t, p, "- Texture: "+defaultHumanRealismTexture+".")
		assert.NotContains(t, p, "lived-in everyday background")
		assert.NotContains(t, p, "subtle wide-angle lens distortion")
	}

	orthogonalPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		References: []StylingReferenceSlot{
			{Slot: "lighting", TemplateID: "shisei-light-l038", Variant: "diag"},
		},
		StyleDescription:    "Japanese translucent cel animation with clean ink linework",
		StyleIsNonPhotoreal: true,
	})
	assert.Contains(t, orthogonalPrompt, "- Visual style: Japanese translucent cel animation with clean ink linework.")
	assert.Contains(t, orthogonalPrompt, "- Lighting: match the light direction, shadow contrast, color temperature, and illumination atmosphere from Reference image 2")
	assert.Contains(t, orthogonalPrompt, "harmonize with the chosen visual style's rendering medium rather than reverting to studio photography.")
	assert.NotContains(t, orthogonalPrompt, "- Texture:")

	photorealStylePrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount:        1,
		StyleDescription:    "clean natural daylight editorial portrait photography",
		StyleIsNonPhotoreal: false,
	})
	assert.Contains(t, photorealStylePrompt, "- Visual style: clean natural daylight editorial portrait photography.")
	assert.Contains(t, photorealStylePrompt, "- Texture: "+defaultHumanRealismTexture+".")

	autoStylingPrompt := BuildStylingPrompt(StylingPromptInput{
		SubjectCount: 1,
		ViewMode:     IdentityViewModePortrait,
		AspectRatio:  "auto",
		UserPrompt:   "柔和窗光",
	})
	assert.Contains(t, autoStylingPrompt, "- Prompt: 柔和窗光")
	assert.NotContains(t, autoStylingPrompt, "at auto aspect ratio")

	retouchDirectPrompt := BuildStylingPrompt(StylingPromptInput{
		Mode:         StylingPromptModeRetouch,
		SubjectCount: 1,
		Framing:      "half_body",
		AspectRatio:  "auto",
		UserPrompt:   "提取服饰",
	})
	assert.Equal(t, "提取服饰", retouchDirectPrompt)
	assert.NotContains(t, retouchDirectPrompt, "- Texture:")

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

func TestBuildIdentityDesignPromptMinimalContracts(t *testing.T) {
	portraitNoFraming := BuildIdentityDesignPrompt(IdentityDesignPromptInput{
		ViewMode: IdentityViewModePortrait,
		Prompt:   "minimal studio look",
	})
	assert.Equal(t, "Generate a single image.\n- Texture: "+defaultHumanRealismTexture+".\n- Prompt: minimal studio look", portraitNoFraming)

	portraitWithFraming := BuildIdentityDesignPrompt(IdentityDesignPromptInput{
		ViewMode: IdentityViewModePortrait,
		Framing:  "full_body",
		Tier:     "freak",
		Prompt:   "tall silhouette",
	})
	assert.Contains(t, portraitWithFraming, "- Style tier: stylized, slightly exaggerated proportions.")
	assert.Contains(t, portraitWithFraming, "- Framing: head-to-toe full-body fashion portrait framing")
	assert.Contains(t, portraitWithFraming, "- Prompt: tall silhouette")

	lockedRefs := BuildIdentityDesignPrompt(IdentityDesignPromptInput{
		ViewMode: IdentityViewModeTurnaround3,
		Tier:     "total",
		References: []IdentityReferenceInput{
			{Slot: IdentityRefSlotFront},
			{Slot: IdentityRefSlotHalf},
			{Slot: IdentityRefSlotFull},
			{Slot: IdentityRefSlotSideFull},
		},
		IdentityLock: true,
		Selection:    Selection{"gender": {"female"}},
		Prompt:       "keep outfit",
	})
	assert.Contains(t, lockedRefs, "3-view full-body turnaround sheet")
	assert.Contains(t, lockedRefs, "HEADLESS")
	assert.Contains(t, lockedRefs, headlessFullBodyRule)
	assert.Contains(t, lockedRefs, "- Reference mode: identity lock")
	assert.Contains(t, lockedRefs, "- Reference image 1: front face reference.")
	assert.Contains(t, lockedRefs, "- Reference image 2: upper-body and hairstyle reference.")
	assert.Contains(t, lockedRefs, "- Reference image 3: front full-body proportions and outfit reference.")
	assert.Contains(t, lockedRefs, "- Reference image 4: side-profile full-body posture and silhouette reference.")
	assert.Contains(t, lockedRefs, "- Traits: Female.")
	assert.Contains(t, lockedRefs, "- Consistency: keep the exact same character")
	assert.Contains(t, lockedRefs, "- Texture: "+defaultHumanRealismTexture+".")
	assert.Contains(t, lockedRefs, "- Prompt: keep outfit")
	assert.NotContains(t, lockedRefs, "Style tier:")

	inspiration := BuildIdentityDesignPrompt(IdentityDesignPromptInput{
		ViewMode:     IdentityViewModeDualSheet,
		Tier:         "total",
		References:   []IdentityReferenceInput{{Slot: IdentityRefSlotFront}},
		IdentityLock: false,
	})
	assert.Contains(t, inspiration, "- Left: front chest-up close-up (full head).")
	assert.Contains(t, inspiration, "- Right: front full-body standing view from neck base to shoes (HEADLESS)")
	assert.Contains(t, inspiration, "- Reference mode: style inspiration only")
	assert.Contains(t, inspiration, "- Style tier: extreme caricature, exaggerated proportions.")

	expr4 := BuildIdentityDesignPrompt(IdentityDesignPromptInput{ViewMode: IdentityViewModeExpression4})
	assert.Contains(t, expr4, "1:1 2x2 chest-up expression grid")
	assert.NotContains(t, expr4, "HEADLESS")

	mv8 := BuildIdentityDesignPrompt(IdentityDesignPromptInput{ViewMode: IdentityViewModeMultiView8})
	assert.Contains(t, mv8, "8-panel 360-degree turnaround sheet")
	assert.Contains(t, mv8, "ALL HEADLESS")
	assert.Contains(t, mv8, headlessFullBodyRule)

	headlessCases := []struct {
		mode string
		want string
	}{
		{IdentityViewModeMultiView6, "3:2 6-panel character reference sheet"},
		{IdentityViewModeOutfitSheet, "3:2 outfit reference sheet"},
		{IdentityViewModeGreyStudio4, "3:2 4-panel studio casting sheet"},
		{IdentityViewModeWhiteGrid6, "16:9 6-panel vertical character sheet"},
		{IdentityViewModeClassicSheet, "4:3 classic 3-column character sheet"},
		{IdentityViewModeDualSheet, "2 side-by-side views"},
		{IdentityViewModeTurnaround3, "3-view full-body turnaround sheet"},
		{IdentityViewModeMultiView8, "8-panel 360-degree turnaround sheet"},
	}
	for _, tc := range headlessCases {
		p := BuildIdentityDesignPrompt(IdentityDesignPromptInput{ViewMode: tc.mode})
		sp := BuildStylingPrompt(StylingPromptInput{SubjectCount: 1, ViewMode: tc.mode})
		for _, candidate := range []string{p, sp} {
			assert.Contains(t, candidate, tc.want, tc.mode)
			assert.Contains(t, candidate, "HEADLESS", tc.mode)
			assert.Contains(t, candidate, headlessFullBodyRule, tc.mode)
			assert.Contains(t, candidate, "generous empty backdrop headroom", tc.mode)
			assert.Contains(t, candidate, "never vertically stretch", tc.mode)
			assert.Contains(t, candidate, "No on-image text or panel labels.", tc.mode)
			assert.NotContains(t, candidate, "do not turn head toward camera", tc.mode)
			assert.NotContains(t, candidate, "head-to-shoes", tc.mode)
			assert.NotContains(t, candidate, "head to shoes", tc.mode)
			assert.NotContains(t, candidate, "never cropping", tc.mode)
			assert.NotContains(t, candidate, "skin-tone cut", tc.mode)
			if tc.mode == IdentityViewModeTurnaround3 || tc.mode == IdentityViewModeOutfitSheet {
				assert.NotContains(t, candidate, "close-up portrait panels", tc.mode)
				assert.NotContains(t, candidate, "facial identity", tc.mode)
			} else {
				assert.Contains(t, candidate, "close-up portrait panels", tc.mode)
				assert.Contains(t, candidate, "facial identity", tc.mode)
			}
		}
		assert.Contains(t, p, "- Texture: "+defaultHumanRealismTexture+".", tc.mode)
		assert.NotContains(t, p, "photorealistic", tc.mode)
		assert.NotContains(t, p, "full-frame camera", tc.mode)
		assert.NotContains(t, p, "SUBJECT IDENTITY LOCK", tc.mode)
		assert.NotContains(t, p, "QUALITY AND CONSISTENCY", tc.mode)
	}
	assert.NotContains(t, BuildIdentityDesignPrompt(IdentityDesignPromptInput{ViewMode: IdentityViewModePortrait}), "HEADLESS")
	assert.NotContains(t, BuildStylingPrompt(StylingPromptInput{SubjectCount: 1, ViewMode: IdentityViewModePortrait}), "HEADLESS")
	assert.NotContains(t, BuildStylingPrompt(StylingPromptInput{SubjectCount: 1, ViewMode: IdentityViewModeExpression4}), "HEADLESS")

	animal := BuildIdentityDesignPrompt(IdentityDesignPromptInput{
		ViewMode:  IdentityViewModeDualSheet,
		Tier:      "cats",
		Selection: Selection{"coat_color": {"coat_black"}},
	})
	assert.Contains(t, animal, "- Species: an anthropomorphic bipedal cat character")
	assert.Contains(t, animal, "- Traits: black coat fur.")
	for _, tier := range []string{"cats", "dogs"} {
		for _, tc := range headlessCases {
			ap := BuildIdentityDesignPrompt(IdentityDesignPromptInput{
				ViewMode:  tc.mode,
				Tier:      tier,
				Selection: Selection{"coat_color": {"coat_black"}},
			})
			assert.NotContains(t, ap, "HEADLESS", tier+" "+tc.mode)
			assert.NotContains(t, ap, "skin-tone cut", tier+" "+tc.mode)
			assert.Contains(t, ap, "full animal head", tier+" "+tc.mode)
		}
	}

	// Default realism texture applies to normal human tiers and identity-locked human refs, never stylized non-locked or animal tiers.
	for _, p := range []string{portraitNoFraming, lockedRefs, expr4, mv8} {
		assert.Contains(t, p, "- Texture: "+defaultHumanRealismTexture+".")
		assert.NotContains(t, p, "lived-in everyday background")
		assert.NotContains(t, p, "wide-angle lens distortion")
	}
	for _, p := range []string{portraitWithFraming, inspiration, animal} {
		assert.NotContains(t, p, "- Texture:")
		assert.NotContains(t, p, "pores")
	}
	for _, p := range []string{portraitNoFraming, portraitWithFraming, lockedRefs, inspiration, expr4, mv8, animal} {
		assert.NotContains(t, p, "photorealistic")
		assert.NotContains(t, p, "full-frame camera")
		assert.NotContains(t, p, "SUBJECT IDENTITY LOCK")
		assert.NotContains(t, p, "QUALITY AND CONSISTENCY")
	}
}
