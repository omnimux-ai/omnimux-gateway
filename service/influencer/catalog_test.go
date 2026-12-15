package influencer

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedCatalogsIntegrityAndTaxonomyCompatibility(t *testing.T) {
	assert.Len(t, BuiltinPresetsETag(), 16)
	assert.Len(t, BuiltinWebExploreETag(), 16)
	assert.Len(t, StylingPresetsETag(), 16)
	assert.Len(t, MotionVisualStylesETag(), 16)

	for _, raw := range [][]byte{
		builtinPresetsBytes,
		builtinWebExploreBytes,
		stylingPresetsBytes,
		motionVisualStylesBytes,
	} {
		lower := strings.ToLower(string(raw))
		assert.NotContains(t, lower, "higgsfield")
		assert.NotContains(t, lower, "deliverables/")
		assert.NotContains(t, lower, "referencevideourl")
		assert.NotContains(t, lower, "jobsettype")
	}

	presets := BuiltinPresets()
	require.Len(t, presets, 40)
	seenPreset := make(map[string]struct{}, len(presets))
	for _, preset := range presets {
		require.NotEmpty(t, preset.ID)
		_, dup := seenPreset[preset.ID]
		assert.False(t, dup, "duplicate preset id %s", preset.ID)
		seenPreset[preset.ID] = struct{}{}
		assert.True(t, ValidTier(preset.Tier), "invalid tier %s on preset %s", preset.Tier, preset.ID)
		_, verr := NormalizeSelection(preset.Tier, preset.Selection)
		require.Nil(t, verr, "preset %s selection failed validation: %v", preset.ID, verr)
		for catID, optIDs := range preset.Selection {
			for _, optID := range optIDs {
				opt := OptionByID(catID, optID)
				require.NotNil(t, opt, "preset %s missing option %s.%s", preset.ID, catID, optID)
				assert.True(t, slices.Contains(opt.VisibleIn, preset.Tier), "preset %s option %s.%s not visible in %s", preset.ID, catID, optID, preset.Tier)
			}
		}
		assert.NotEmpty(t, preset.Preview.Path)
		assert.NotEmpty(t, preset.Sheet.Path)
	}
	// Defensive copy check.
	presets[0].Selection["mutated"] = []string{"x"}
	assert.NotContains(t, BuiltinPresets()[0].Selection, "mutated")

	explore := BuiltinWebExplore()
	assert.Len(t, explore.Hero, 5)
	assert.Len(t, explore.Presets, 35)
	assert.Len(t, explore.Community, 24)
	presetByID := make(map[string]struct{}, len(explore.Presets))
	for _, item := range explore.Presets {
		presetByID[item.ID] = struct{}{}
		assert.Contains(t, []string{"motion", "replace", "recreate"}, item.Mode)
		assert.NotEmpty(t, item.VideoURL)
		assert.NotEmpty(t, item.ThumbPath)
	}
	for _, heroID := range explore.Hero {
		_, ok := presetByID[heroID]
		assert.True(t, ok, "hero id %s missing from web presets", heroID)
	}

	styling := StylingPresets()
	require.Len(t, styling, 10)
	for _, sp := range styling {
		assert.True(t, ValidStylingFraming(sp.Framing), "styling preset %s invalid framing %s", sp.ID, sp.Framing)
		assert.True(t, ValidStylingAspectRatio(sp.AspectRatio), "styling preset %s invalid ratio %s", sp.ID, sp.AspectRatio)
		_, err := ValidateStylingSelection(sp.Selection)
		require.NoError(t, err, "styling preset %s selection invalid", sp.ID)
	}

	styles := MotionVisualStyles()
	require.Len(t, styles, 20)
	for _, st := range styles {
		assert.Equal(t, "motion", st.Mode)
		assert.True(t, st.UsePromptOnly)
		assert.NotEmpty(t, st.Prompt)
		assert.NotEmpty(t, st.PreviewImageURL)
		assert.NotEmpty(t, st.PreviewVideoURL)
	}
}

func TestEmbeddedCatalogMatchesWebSourceDriftGuard(t *testing.T) {
	webDir := filepath.Join("..", "..", "web", "src", "features", "influencer")
	if _, err := os.Stat(webDir); os.IsNotExist(err) {
		t.Skip("web source directory not available")
	}

	// 1. Character presets parity.
	presetsRaw, err := os.ReadFile(filepath.Join(webDir, "data", "presets.json"))
	require.NoError(t, err)
	var webPresets struct {
		Items []struct {
			ID        string    `json:"id"`
			Name      string    `json:"name"`
			Tier      string    `json:"tier"`
			Selection Selection `json:"selection"`
		} `json:"items"`
	}
	require.NoError(t, common.Unmarshal(presetsRaw, &webPresets))
	backendPresets := BuiltinPresets()
	require.Len(t, backendPresets, len(webPresets.Items))
	for i := range webPresets.Items {
		assert.Equal(t, webPresets.Items[i].ID, backendPresets[i].ID)
		assert.Equal(t, webPresets.Items[i].Name, backendPresets[i].Name)
		assert.Equal(t, webPresets.Items[i].Tier, backendPresets[i].Tier)
		assert.Equal(t, webPresets.Items[i].Selection, backendPresets[i].Selection)
	}

	// 2. Web motion explore parity.
	exploreRaw, err := os.ReadFile(filepath.Join(webDir, "data", "motion-explore.json"))
	require.NoError(t, err)
	var webExplore struct {
		Hero      []string             `json:"hero"`
		Presets   []BuiltinExploreItem `json:"presets"`
		Community []BuiltinExploreItem `json:"community"`
	}
	require.NoError(t, common.Unmarshal(exploreRaw, &webExplore))
	backendExplore := BuiltinWebExplore()
	assert.Equal(t, webExplore.Hero, backendExplore.Hero)
	require.Len(t, backendExplore.Presets, len(webExplore.Presets))
	for i := range webExplore.Presets {
		assert.Equal(t, webExplore.Presets[i].ID, backendExplore.Presets[i].ID)
		assert.Equal(t, webExplore.Presets[i].VideoURL, backendExplore.Presets[i].VideoURL)
		assert.Equal(t, webExplore.Presets[i].Mode, backendExplore.Presets[i].Mode)
	}
	require.Len(t, backendExplore.Community, len(webExplore.Community))
	for i := range webExplore.Community {
		assert.Equal(t, webExplore.Community[i].ID, backendExplore.Community[i].ID)
		assert.Equal(t, webExplore.Community[i].VideoURL, backendExplore.Community[i].VideoURL)
		assert.Equal(t, webExplore.Community[i].Mode, backendExplore.Community[i].Mode)
	}

	// 3. Styling presets IDs parity.
	stylingRaw, err := os.ReadFile(filepath.Join(webDir, "lib", "styling-presets.ts"))
	require.NoError(t, err)
	stylingMatches := regexp.MustCompile(`id:\s*'(styling-[^']+)'`).FindAllStringSubmatch(string(stylingRaw), -1)
	backendStyling := StylingPresets()
	require.Len(t, backendStyling, len(stylingMatches))
	for i, match := range stylingMatches {
		assert.Equal(t, match[1], backendStyling[i].ID)
	}

	// 4. Motion visual styles IDs parity.
	motionStylesRaw, err := os.ReadFile(filepath.Join(webDir, "lib", "motion-visual-styles.ts"))
	require.NoError(t, err)
	motionMatches := regexp.MustCompile(`id:\s*'(motion-[^']+)'`).FindAllStringSubmatch(string(motionStylesRaw), -1)
	backendMotionStyles := MotionVisualStyles()
	require.Len(t, backendMotionStyles, len(motionMatches))
	for i, match := range motionMatches {
		assert.Equal(t, match[1], backendMotionStyles[i].ID)
	}
}
