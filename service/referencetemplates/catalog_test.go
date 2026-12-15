package referencetemplates

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustEncodeTinyPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: 120, G: 130, B: 140, A: 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func writeTestLocalPack(t *testing.T, dir string, catalogJSON string, assets map[string][]byte) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "catalog.json"), []byte(catalogJSON), 0o600))
	for rel, content := range assets {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o700))
		require.NoError(t, os.WriteFile(full, content, 0o600))
	}
}

func TestEmbeddedAndShiseiCatalogIntegrityAndPagination(t *testing.T) {
	t.Setenv(envReferenceTemplatesDir, "")
	t.Setenv(envReferenceTemplatesMode, "")
	t.Setenv(envReferenceTemplatesDisableShisei, "")
	t.Setenv(envReferenceTemplatesCDNBase, "")
	ResetCache()
	t.Cleanup(ResetCache)

	view, err := QueryCatalog(QueryFilter{})
	require.NoError(t, err)
	assert.Equal(t, SourceModeEmbedded, view.SourceMode)
	assert.Equal(t, 863, view.Total)
	assert.Len(t, view.Items, 863)
	assert.Len(t, view.Slots, len(AllSlots))
	assert.Equal(t, 111, view.SlotCounts[SlotPose])
	assert.Equal(t, 396, view.SlotCounts[SlotCostume])
	assert.Equal(t, 94, view.SlotCounts[SlotAccessory])
	assert.Equal(t, 66, view.SlotCounts[SlotScene])
	assert.Equal(t, 52, view.SlotCounts[SlotStyle])
	assert.Equal(t, 3, view.SlotCounts[SlotPortrait])
	assert.Equal(t, 41, view.SlotCounts[SlotFurniture])
	assert.Equal(t, 100, view.SlotCounts[SlotAnimal])

	origCount := 0
	shiseiCount := 0
	for _, item := range view.Items {
		assert.Equal(t, "sfw", item.Safety)
		assert.NotEmpty(t, item.ThumbURL)
		assert.NotEmpty(t, item.Variants)
		assert.NotContains(t, item.TitleZH, "·")
		assert.NotContains(t, item.Title, "·")
		switch item.Origin {
		case "omnimux-original":
			origCount++
			for _, v := range item.Variants {
				assert.Equal(t, "webp", v.Format)
				assert.Positive(t, v.Width)
				assert.Positive(t, v.Height)
				asset, assetErr := GetAsset(item.ID, v.Key)
				require.NoError(t, assetErr)
				assert.Equal(t, "image/webp", asset.ContentType)
				assert.NotEmpty(t, asset.Bytes)
			}
		case "shisei-cc0":
			shiseiCount++
			assert.Contains(t, item.ThumbURL, "https://files.omnimux.ai/reference-templates/shisei/v1/")
			idFromURL, varFromURL, trusted := IsTrustedTemplateAssetURL(item.ThumbURL)
			assert.True(t, trusted)
			assert.Equal(t, item.ID, idFromURL)
			assert.Equal(t, item.DefaultVariant, varFromURL)
		default:
			t.Fatalf("unexpected origin %q on %q", item.Origin, item.ID)
		}
	}
	assert.Equal(t, 17, origCount)
	assert.Equal(t, 846, shiseiCount)

	// Subject facet must come first on Costume and Pose so Subject renders above Category/Framing/Posture.
	slotFacets := make(map[Slot][]string, len(view.Slots))
	for _, spec := range view.Slots {
		keys := make([]string, 0, len(spec.Facets))
		for _, fg := range spec.Facets {
			keys = append(keys, fg.Key)
		}
		slotFacets[spec.ID] = keys
	}
	assert.Equal(t, []string{"gender", "category"}, slotFacets[SlotCostume])
	assert.Equal(t, []string{"gender", "framing", "posture"}, slotFacets[SlotPose])

	// Verify pagination windowing on large costume slot.
	page1, err := QueryCatalog(QueryFilter{Slot: SlotCostume, Page: 1, PageSize: 24})
	require.NoError(t, err)
	assert.Equal(t, 396, page1.Total)
	assert.Equal(t, 1, page1.Page)
	assert.Equal(t, 24, page1.PageSize)
	assert.True(t, page1.HasMore)
	assert.Len(t, page1.Items, 24)

	pageLast, err := QueryCatalog(QueryFilter{Slot: SlotCostume, Page: 17, PageSize: 24})
	require.NoError(t, err)
	assert.Equal(t, 396, pageLast.Total)
	assert.False(t, pageLast.HasMore)
	assert.Len(t, pageLast.Items, 12)

	// Bilingual Chinese query search + pose modality filtering.
	bilingual, err := QueryCatalog(QueryFilter{Slot: SlotCostume, Q: "牛仔夹克"})
	require.NoError(t, err)
	assert.NotEmpty(t, bilingual.Items)

	linePoses, err := QueryCatalog(QueryFilter{Slot: SlotPose, Modality: "line"})
	require.NoError(t, err)
	assert.Equal(t, 107, linePoses.Total)
	assert.NotEmpty(t, linePoses.Modalities)

	poses, err := QueryCatalog(QueryFilter{
		Slot:    SlotPose,
		Variant: "depth",
		Facets:  map[string]string{"posture": "sitting"},
	})
	require.NoError(t, err)
	require.Len(t, poses.Items, 1)
	assert.Equal(t, "pose-sit-relaxed", poses.Items[0].ID)

	trench, err := QueryCatalog(QueryFilter{
		Slot: SlotCostume,
		Q:    "trench",
	})
	require.NoError(t, err)
	require.NotEmpty(t, trench.Items)
	assert.Equal(t, "costume-smart-trench", trench.Items[0].ID)

	// Disabling Shisei reverts cleanly to the 17 embedded original items.
	t.Setenv(envReferenceTemplatesDisableShisei, "1")
	ResetCache()
	embOnly, err := QueryCatalog(QueryFilter{})
	require.NoError(t, err)
	assert.Equal(t, 17, embOnly.Total)
}

func TestLocalPackMergeAndReplaceModes(t *testing.T) {
	dir := t.TempDir()
	pngBytes := mustEncodeTinyPNG(t, 32, 48)
	catalogJSON := `{
		"version": 1,
		"items": [
			{
				"id": "pose-stand-front",
				"slot": "pose",
				"title": "Custom studio front",
				"facets": {"posture": "standing", "camera": "low_angle"},
				"safety": "sfw",
				"sort_order": 5,
				"default_variant": "mannequin",
				"variants": [
					{"key": "mannequin", "label": "Mannequin", "file": "assets/front.png"}
				]
			},
			{
				"id": "custom-atelier-backdrop",
				"slot": "scene",
				"title": "Stone atelier",
				"facets": {"environment": "indoor", "lighting": "diffused"},
				"safety": "sfw",
				"sort_order": 15,
				"variants": [
					{"key": "default", "label": "Default", "file": "assets/atelier.png"}
				]
			}
		]
	}`
	writeTestLocalPack(t, dir, catalogJSON, map[string][]byte{
		"assets/front.png":   pngBytes,
		"assets/atelier.png": pngBytes,
	})

	t.Setenv(envReferenceTemplatesDir, dir)
	t.Setenv(envReferenceTemplatesMode, "merge")
	t.Setenv(envReferenceTemplatesDisableShisei, "")
	ResetCache()
	t.Cleanup(ResetCache)

	merged, err := QueryCatalog(QueryFilter{})
	require.NoError(t, err)
	assert.Equal(t, SourceModeMerge, merged.SourceMode)
	assert.Equal(t, 864, merged.Total)

	frontAsset, err := GetAsset("pose-stand-front", "mannequin")
	require.NoError(t, err)
	assert.Equal(t, "image/png", frontAsset.ContentType)
	assert.Equal(t, 32, frontAsset.Width)

	var poseSpec *SlotSpec
	for i := range merged.Slots {
		if merged.Slots[i].ID == SlotPose {
			poseSpec = &merged.Slots[i]
			break
		}
	}
	require.NotNil(t, poseSpec)
	assert.True(t, func() bool {
		for _, fg := range poseSpec.Facets {
			if fg.Key == "camera" {
				return true
			}
		}
		return false
	}())

	_, hasCustomCamera := KnownFacetKeys()["camera"]
	assert.True(t, hasCustomCamera)

	t.Setenv(envReferenceTemplatesMode, "replace")
	ResetCache()

	replaced, err := QueryCatalog(QueryFilter{})
	require.NoError(t, err)
	assert.Equal(t, SourceModeReplace, replaced.SourceMode)
	assert.Equal(t, 2, replaced.Total)

	ResetCache()
	replacedAgain, err := QueryCatalog(QueryFilter{})
	require.NoError(t, err)
	assert.Equal(t, replaced.ETag, replacedAgain.ETag)
}

func TestLocalPackSecurityAndCDNGuards(t *testing.T) {
	dir := t.TempDir()
	pngBytes := mustEncodeTinyPNG(t, 16, 16)
	secretPath := filepath.Join(t.TempDir(), "secret.png")
	require.NoError(t, os.WriteFile(secretPath, pngBytes, 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "assets"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "assets", "valid.png"), pngBytes, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "assets", "bad.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), 0o600))
	require.NoError(t, os.Symlink(secretPath, filepath.Join(dir, "assets", "symlink.png")))

	catalogJSON := `{
		"version": 1,
		"items": [
			{"id": "bad-traversal", "slot": "pose", "safety": "sfw", "variants": [{"key": "default", "file": "../../etc/passwd"}]},
			{"id": "bad-symlink", "slot": "pose", "safety": "sfw", "variants": [{"key": "default", "file": "assets/symlink.png"}]},
			{"id": "bad-svg", "slot": "pose", "safety": "sfw", "variants": [{"key": "default", "file": "assets/bad.svg"}]},
			{"id": "bad-unsafe", "slot": "pose", "safety": "nsfw", "variants": [{"key": "default", "file": "assets/valid.png"}]},
			{"id": "bad-cdn-host", "slot": "pose", "safety": "sfw", "variants": [{"key": "default", "url": "https://evil.example/x.webp", "width": 100, "height": 100}]},
			{"id": "../bad-id", "slot": "pose", "safety": "sfw", "variants": [{"key": "default", "file": "assets/valid.png"}]},
			{"id": "safe-custom", "slot": "scene", "title": "Safe custom", "safety": "sfw", "variants": [{"key": "default", "file": "assets/valid.png"}]}
		]
	}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "catalog.json"), []byte(catalogJSON), 0o600))

	t.Setenv(envReferenceTemplatesDir, dir)
	t.Setenv(envReferenceTemplatesMode, "replace")
	ResetCache()
	t.Cleanup(ResetCache)

	view, err := QueryCatalog(QueryFilter{})
	require.NoError(t, err)
	require.Len(t, view.Items, 1)
	assert.Equal(t, "safe-custom", view.Items[0].ID)

	for _, rejected := range []string{"bad-traversal", "bad-symlink", "bad-svg", "bad-unsafe", "bad-cdn-host"} {
		_, assetErr := GetAsset(rejected, "default")
		assert.Error(t, assetErr)
	}

	_, _, untrusted := IsTrustedTemplateAssetURL("https://evil.example/reference-templates/shisei/v1/clay/w900/std_P001_front.webp")
	assert.False(t, untrusted)
}

func TestParseAndResolveTemplateReferenceURL(t *testing.T) {
	id, variant, ok := ParseTemplateReferenceURL("/api/reference-templates/pose-stand-front/asset/depth")
	require.True(t, ok)
	assert.Equal(t, "pose-stand-front", id)
	assert.Equal(t, "depth", variant)

	sentinel := TemplateSentinelURL("costume-new-chinese", "back")
	id2, variant2, ok2 := ParseTemplateReferenceURL(sentinel)
	require.True(t, ok2)
	assert.Equal(t, "costume-new-chinese", id2)
	assert.Equal(t, "back", variant2)

	_, _, externalOK := ParseTemplateReferenceURL("https://evil.example/api/reference-templates/pose-stand-front/asset")
	assert.False(t, externalOK)

	t.Setenv(envReferenceTemplatesDir, "")
	t.Setenv(envReferenceTemplatesMode, "")
	t.Setenv(envReferenceTemplatesDisableShisei, "")
	ResetCache()
	t.Cleanup(ResetCache)

	dataURL, err := ResolveUpstreamImage("pose-stand-front", "mannequin")
	require.NoError(t, err)
	assert.Contains(t, dataURL, "data:image/webp;base64,")

	cdnURL, err := ResolveUpstreamImage("shisei-pose-p001", "clay_front")
	require.NoError(t, err)
	assert.Equal(t, "https://files.omnimux.ai/reference-templates/shisei/v1/clay/w900/std_P001_front.webp", cdnURL)
}

func TestGetTemplateByIDAndDefensiveCopy(t *testing.T) {
	t.Setenv(envReferenceTemplatesDir, "")
	t.Setenv(envReferenceTemplatesMode, "")
	t.Setenv(envReferenceTemplatesDisableShisei, "")
	ResetCache()
	t.Cleanup(ResetCache)

	tpl, err := GetTemplate("pose-stand-front")
	require.NoError(t, err)
	assert.Equal(t, "pose-stand-front", tpl.ID)
	assert.Equal(t, SlotPose, tpl.Slot)
	assert.NotEmpty(t, tpl.Variants)

	tpl.Facets["mutated"] = "x"
	tpl.Variants[0].Key = "mutated"
	tplAgain, err := GetTemplate("pose-stand-front")
	require.NoError(t, err)
	assert.NotContains(t, tplAgain.Facets, "mutated")
	assert.NotEqual(t, "mutated", tplAgain.Variants[0].Key)

	_, err = GetTemplate("missing-template-id")
	assert.Error(t, err)
	_, err = GetTemplate("../invalid")
	assert.Error(t, err)
}
