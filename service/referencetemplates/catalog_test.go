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

func TestEmbeddedCatalogIntegrityAndFilter(t *testing.T) {
	t.Setenv(envReferenceTemplatesDir, "")
	t.Setenv(envReferenceTemplatesMode, "")
	ResetCache()
	t.Cleanup(ResetCache)

	view, err := QueryCatalog(QueryFilter{})
	require.NoError(t, err)
	assert.Equal(t, SourceModeEmbedded, view.SourceMode)
	assert.Equal(t, 17, view.Total)
	assert.Len(t, view.Items, 17)
	assert.Len(t, view.Slots, len(AllSlots))

	for _, item := range view.Items {
		assert.Equal(t, "sfw", item.Safety)
		assert.Equal(t, "omnimux-original", item.Origin)
		assert.NotEmpty(t, item.ThumbURL)
		assert.NotEmpty(t, item.Variants)
		for _, v := range item.Variants {
			assert.Equal(t, "webp", v.Format)
			assert.Positive(t, v.Width)
			assert.Positive(t, v.Height)
			asset, err := GetAsset(item.ID, v.Key)
			require.NoError(t, err)
			assert.Equal(t, "image/webp", asset.ContentType)
			assert.NotEmpty(t, asset.Bytes)
		}
	}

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
	require.Len(t, trench.Items, 1)
	assert.Equal(t, "costume-smart-trench", trench.Items[0].ID)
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
	ResetCache()
	t.Cleanup(ResetCache)

	merged, err := QueryCatalog(QueryFilter{})
	require.NoError(t, err)
	assert.Equal(t, SourceModeMerge, merged.SourceMode)
	assert.Equal(t, 18, merged.Total)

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

func TestLocalPackSecurityGuards(t *testing.T) {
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

	for _, rejected := range []string{"bad-traversal", "bad-symlink", "bad-svg", "bad-unsafe"} {
		_, assetErr := GetAsset(rejected, "default")
		assert.Error(t, assetErr)
	}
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
	ResetCache()
	t.Cleanup(ResetCache)

	dataURL, err := ResolveUpstreamImage("pose-stand-front", "mannequin")
	require.NoError(t, err)
	assert.Contains(t, dataURL, "data:image/webp;base64,")
}
