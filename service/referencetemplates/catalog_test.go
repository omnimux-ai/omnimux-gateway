package referencetemplates

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/storage"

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
	assert.True(t, IsCatalogTemplateAssetURL(t.Context(), "https://gateway.example/api/reference-templates/pose-stand-front/asset/depth?size=1"))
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

func TestAssetSeedCDNChangeRefreshesCacheWithoutBreakingPins(t *testing.T) {
	t.Setenv("ASSET_CATALOG_ENABLED", "")
	t.Setenv(envReferenceTemplatesDir, "")
	t.Setenv(envReferenceTemplatesDisableShisei, "")
	t.Setenv(envReferenceTemplatesCDNBase, "")
	ResetCache()
	t.Cleanup(ResetCache)
	initial, err := CurrentCatalog(t.Context())
	require.NoError(t, err)
	require.Len(t, initial.Surface("web").Presets, 10)
	assert.Empty(t, initial.Surface("app").Presets)
	for _, forbidden := range []string{"higgsfield", "deliverables/", "referencevideourl", "jobsettype"} {
		assert.NotContains(t, strings.ToLower(string(embeddedStylingPresets)), forbidden)
	}
	for _, look := range initial.Surface("web").Presets {
		item, found := initial.Find(look.References[0].AssetID)
		require.True(t, found)
		if strings.HasPrefix(look.CoverURL, "/images/influencer/styling/") {
			assert.FileExists(t, filepath.Join("../../web/public", look.CoverURL))
		} else {
			assert.Equal(t, item.ThumbURL, look.CoverURL)
		}
	}
	item, found := initial.Find("shisei-pose-p001")
	require.True(t, found)
	legacy, err := GetTemplate(item.ID)
	require.NoError(t, err)
	require.NotEmpty(t, legacy.ThumbURL)
	for _, row := range initial.Surface("web").Items {
		if row.ThumbURL == "" {
			continue
		}
		require.NotEqual(t, row.MediaURL, row.ThumbURL, "seed list must not preload %s", row.ID)
		for _, variant := range row.Variants {
			require.NotEqual(t, variant.URL, row.ThumbURL, "seed list must not preload %s/%s", row.ID, variant.Key)
		}
	}
	t.Setenv(envReferenceTemplatesCDNBase, "https://media.example")
	changed, err := CurrentCatalog(t.Context())
	require.NoError(t, err)
	assert.NotEqual(t, initial.Version, changed.Version)
	pinned, ok := changed.Resolve("web", AssetRef{AssetID: item.ID, Revision: item.Revision, Usage: "pose", Variant: "clay_front"})
	require.True(t, ok)
	assert.True(t, strings.HasPrefix(pinned.URL, "https://media.example/"))
	t.Setenv(envReferenceTemplatesDisableShisei, "true")
	local, err := CurrentCatalog(t.Context())
	require.NoError(t, err)
	assert.Len(t, local.Surface("web").Presets, 4)
}

func TestAssetPublicationRetainsPinnedImagesAcrossRollbackAndRevocation(t *testing.T) {
	ctx := t.Context()
	testStorage := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(testStorage)
	t.Cleanup(storage.ResetGlobalDriver)
	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	t.Setenv("REFERENCE_TEMPLATES_DIR", "")
	t.Setenv("REFERENCE_TEMPLATES_CDN_BASE", "")
	t.Setenv("ASSET_CATALOG_MEDIA_ORIGINS", "https://media.example")
	ResetCache()
	t.Cleanup(ResetCache)

	upload := func(path string, obj any) string {
		data, err := common.Marshal(obj)
		require.NoError(t, err)
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		_, err = testStorage.Upload(ctx, catalogPrefix+strings.ReplaceAll(path, "$hash", hash), data, "application/json")
		require.NoError(t, err)
		return hash
	}
	writeWithdrawals := func(ids []string, sources ...string) {
		upload("revocations.json", map[string]any{"schema": 1, "revoked": ids, "sources": sources})
	}
	writeWithdrawals([]string{})
	publish := func(p pointer) error {
		upload("active.json", p)
		return activeDirectory.refresh(ctx)
	}
	v := VariantView{Key: "back", URL: "https://media.example/1.webp", Format: "webp", Width: 200, Height: 300}
	a := Asset{TemplateView: TemplateView{ID: "coat", Slot: SlotCostume, Title: "New coat", Safety: "sfw", DefaultVariant: "back", ThumbURL: v.URL, Variants: []VariantView{v}}, Aliases: []string{"old-coat"}, Revision: "r1", Category: "costume", MediaType: "image", Usages: []string{"costume", "preview"}, Surfaces: []string{"web", "desktop"}}
	release := func(items ...Asset) string {
		return upload("releases/$hash.json", AssetCatalog{Schema: 1, Items: items, Categories: []Category{{ID: "costume", ZH: "服饰", EN: "Costumes"}}})
	}
	t.Run("language scope applies to discovery and historical pins", func(t *testing.T) {
		coat := a
		coat.Surfaces = []string{"web", "app"}
		coat.Market = MarketCN
		legacy := coat
		legacy.ID, legacy.Aliases, legacy.Market = "legacy", nil, ""
		legacy.Variants = []VariantView{{Key: "back", URL: "https://media.example/other.webp", Format: "webp", Width: 200, Height: 300}}
		ref := AssetRef{AssetID: "old-coat", Revision: "r1", Usage: "costume", Variant: "back"}
		recipe := seedLooks[0].Preset
		recipe.Surfaces = coat.Surfaces
		recipe.References = []AssetRef{{AssetID: legacy.ID, Revision: "r1", Usage: "costume", Variant: "back"}}
		first := upload("releases/$hash.json", AssetCatalog{
			Schema: 1, Items: []Asset{legacy, coat}, Categories: []Category{{ID: "costume", ZH: "服饰", EN: "Costumes"}},
			Collections: []Collection{{ID: "picks", Title: "Collection", Surfaces: coat.Surfaces,
				Items: []CollectionItem{{AssetID: legacy.ID}, {AssetID: "old-coat"}}}},
			Presets: []Preset{recipe},
		})
		require.NoError(t, publish(pointer{Version: first}))
		c, err := CurrentCatalog(ctx)
		require.NoError(t, err)
		app := c.Surface("app")
		assert.Equal(t, []string{MarketCN}, app.Markets)
		require.Len(t, app.Items, 1)
		assert.Equal(t, coat.ID, app.Items[0].ID)
		require.Len(t, app.Collections, 1)
		assert.Equal(t, []CollectionItem{{AssetID: "old-coat"}}, app.Collections[0].Items)
		assert.Equal(t, 1, app.Search(AssetFilter{Collection: "picks"}).Total)
		assert.Empty(t, app.Presets)
		web := c.Surface("web")
		assert.Len(t, web.Presets, 1)
		assert.Equal(t, 2, web.Search(AssetFilter{Collection: "picks"}).Total)
		assert.Equal(t, web.Items, web.Search(AssetFilter{Collection: "picks", ShuffleSeed: "visit"}).Items)
		assert.Equal(t, 1, web.Search(AssetFilter{Market: MarketNonCN}).Total)
		resolved, ok := c.Resolve("app", ref)
		require.True(t, ok)
		assert.Equal(t, MarketCN, resolved.Market)
		assert.Equal(t, ref.Usage, resolved.Usage)
		_, ok = c.Resolve("app", recipe.References[0])
		assert.False(t, ok)

		// Ordinary removal keeps a CN pin. A change of market must survive
		// the same removal even when the published name or revision changed.
		removed := release(legacy)
		require.NoError(t, publish(pointer{Version: removed, History: []string{first}}))
		c, err = CurrentCatalog(ctx)
		require.NoError(t, err)
		_, ok = c.Resolve("app", ref)
		assert.True(t, ok)
		coat.Market = MarketNonCN
		require.NoError(t, publish(pointer{Version: release(coat), History: []string{first}}))
		c, err = CurrentCatalog(ctx)
		require.NoError(t, err)
		_, ok = c.Resolve("app", ref)
		assert.False(t, ok)
		coat.ID, coat.Aliases, coat.Revision = "renamed", []string{"coat"}, "r2"
		changed := release(coat)
		require.NoError(t, publish(pointer{Version: changed, History: []string{first}}))
		require.NoError(t, publish(pointer{Version: removed, History: []string{changed, first}}))
		c, err = CurrentCatalog(ctx)
		require.NoError(t, err)
		_, ok = c.Resolve("app", ref)
		assert.False(t, ok)
		_, ok = c.Resolve("web", ref)
		assert.True(t, ok)
		// Rolling back a single rename still has a unique current target.
		coat.Market = MarketCN
		renamed := release(coat)
		require.NoError(t, publish(pointer{Version: first, History: []string{renamed}}))
		for _, cold := range []bool{false, true} {
			if cold {
				ResetCache()
			}
			c, err = CurrentCatalog(ctx)
			require.NoError(t, err)
			resolved, ok = c.Resolve("app", AssetRef{AssetID: coat.ID, Revision: coat.Revision, Usage: "costume", Variant: "back"})
			require.True(t, ok)
			assert.Equal(t, coat.Revision, resolved.Revision)
			_, ok = c.FindVisible(coat.ID, "app")
			assert.True(t, ok)
		}
		// A rollback can select a restricted predecessor after two renames.
		newest := coat
		newest.ID, newest.Aliases, newest.Revision = "latest", []string{coat.ID}, "r3"
		prior := a
		prior.Market, prior.Surfaces = MarketNonCN, coat.Surfaces
		restricted := release(prior)
		newestVersion := release(newest)
		ref = AssetRef{AssetID: newest.ID, Revision: newest.Revision, Usage: "costume", Variant: "back"}
		for _, target := range []pointer{
			{Version: restricted, History: []string{newestVersion, renamed}},
			{Version: removed, History: []string{restricted, newestVersion, renamed}},
		} {
			require.NoError(t, publish(target))
			c, err = CurrentCatalog(ctx)
			require.NoError(t, err)
			_, ok = c.Resolve("app", ref)
			assert.False(t, ok)
		}
		coat.Market = "unknown"
		assert.Error(t, publish(pointer{Version: release(coat)}))
	})

	t.Run("split assets retain separate mobile grants after delisting", func(t *testing.T) {
		row := func(id, rev, market string) Asset {
			coat := a
			coat.ID, coat.Aliases, coat.Revision = id, nil, rev
			coat.Market, coat.Surfaces = market, []string{"web", "app"}
			coat.Variants = []VariantView{{Key: "back", URL: "https://media.example/" + id + ".webp", Format: "webp", Width: 200, Height: 300}}
			return coat
		}
		firstCN, secondCN := row("first-cn", "first-r1", MarketCN), row("second-cn", "second-r1", MarketCN)
		firstCN.Usages = []string{"costume"}
		first := release(firstCN, secondCN)
		for _, merged := range []Asset{
			row("merged", "merge-r1", MarketCN), row(secondCN.ID, "merge-r1", MarketCN),
		} {
			merged.Aliases = []string{firstCN.ID}
			if merged.ID != secondCN.ID {
				merged.Aliases = append(merged.Aliases, secondCN.ID)
			}
			merge := release(merged)
			require.NoError(t, publish(pointer{Version: merge, History: []string{first}}))

			old := AssetRef{AssetID: secondCN.ID, Revision: secondCN.Revision, Usage: "costume", Variant: "back"}
			previewOnly := row(secondCN.ID, "second-r2", MarketCN)
			previewOnly.Usages = []string{"preview"}
			both := row(secondCN.ID, "second-r2", MarketCN)
			both.Usages = []string{"costume"}
			for _, restricted := range []Asset{row(secondCN.ID, "second-r2", MarketNonCN), previewOnly, both} {
				allowCostume := restricted.Market == MarketCN && restricted.Usages[0] == "costume"
				split := release(firstCN, restricted)
				require.NoError(t, publish(pointer{Version: split, History: []string{merge, first}}))
				c, err := CurrentCatalog(ctx)
				require.NoError(t, err)
				_, ok := c.Resolve("app", old)
				require.Equal(t, allowCostume, ok)

				for _, delist := range []string{release(row("unrelated", "unrelated-r1", MarketCN)), release(firstCN)} {
					require.NoError(t, publish(pointer{Version: split, History: []string{merge, first}}))
					require.NoError(t, publish(pointer{Version: delist, History: []string{split, merge, first}}))
					for _, cold := range []bool{false, true} {
						if cold {
							ResetCache()
						}
						c, err = CurrentCatalog(ctx)
						require.NoError(t, err)
						_, ok = c.Resolve("web", old)
						assert.True(t, ok)
						_, ok = c.Resolve("app", old)
						assert.Equal(t, allowCostume, ok)
						preview := old
						preview.Usage = "preview"
						_, ok = c.Resolve("app", preview)
						assert.Equal(t, restricted.Usages[0] == "preview", ok)
						_, ok = c.FindVisible(secondCN.ID, "app")
						assert.False(t, ok)
						_, ok = c.Resolve("app", AssetRef{AssetID: firstCN.ID, Revision: firstCN.Revision, Usage: "costume", Variant: "back"})
						assert.True(t, ok)
					}
				}
			}
		}
	})

	t.Run("rollback applies predecessor grant after alias is omitted", func(t *testing.T) {
		coat := a
		coat.ID, coat.Aliases, coat.Market = "initial-coat", nil, MarketNonCN
		coat.Surfaces = []string{"web", "app"}
		first := release(coat)
		require.NoError(t, publish(pointer{Version: first}))

		coat.ID, coat.Aliases, coat.Revision, coat.Market = "renamed-coat", []string{"initial-coat"}, "r2", MarketCN
		second := release(coat)
		require.NoError(t, publish(pointer{Version: second, History: []string{first}}))
		coat.Aliases, coat.Revision = nil, "r3"
		third := release(coat)
		require.NoError(t, publish(pointer{Version: third, History: []string{second, first}}))
		ref := AssetRef{AssetID: coat.ID, Revision: coat.Revision, Usage: "costume", Variant: "back"}
		c, err := CurrentCatalog(ctx)
		require.NoError(t, err)
		_, ok := c.Resolve("app", ref)
		require.True(t, ok)

		require.NoError(t, publish(pointer{Version: first, History: []string{third, second}}))
		for _, cold := range []bool{false, true} {
			if cold {
				ResetCache()
			}
			c, err := CurrentCatalog(ctx)
			require.NoError(t, err)
			_, ok := c.Resolve("web", ref)
			require.True(t, ok)
			_, ok = c.Resolve("app", ref)
			assert.False(t, ok)
		}
	})
	cli := a
	cli.Surfaces = []string{"cli"}
	require.NoError(t, publish(pointer{Version: release(cli)}))
	t.Run("meta dims region allowlist", func(t *testing.T) {
		char := cli
		char.ID = "char-region"
		char.Aliases = nil
		char.Category = "character"
		char.Slot = ""
		char.Market = MarketNonCN
		char.Surfaces = []string{"desktop"}
		char.Usages = []string{"preview"}
		char.Meta = map[string]any{"dims": map[string]any{"type": "digital-human", "region": "Asia"}}
		charCat := func(item Asset) string {
			return upload("releases/$hash.json", AssetCatalog{
				Schema: 1, Items: []Asset{item},
				Categories: []Category{{ID: "character", ZH: "角色", EN: "Characters"}},
			})
		}
		require.NoError(t, publish(pointer{Version: charCat(char)}))
		c, err := CurrentCatalog(ctx)
		require.NoError(t, err)
		items := c.Surface("desktop").Items
		require.Len(t, items, 1)
		assert.Equal(t, map[string]any{"type": "digital-human", "region": "Asia"}, items[0].Meta["dims"])

		invalid := char
		invalid.Meta = map[string]any{"dims": map[string]any{"type": "digital-human", "unknown_dim": "x"}}
		assert.Error(t, publish(pointer{Version: charCat(invalid)}))
		ResetCache()
		require.NoError(t, publish(pointer{Version: release(cli)}))
	})
	missingSlot := cli
	missingSlot.Slot = ""
	require.Error(t, publish(pointer{Version: release(missingSlot)}))
	privatePath := cli
	privatePath.ThumbURL = activeCDNBase() + "/uploads/own.webp"
	require.Error(t, publish(pointer{Version: release(privatePath)}))
	embedded := cli
	embedded.ID = "costume-new-chinese"
	embedded.Variants = []VariantView{{Key: "back", URL: TemplateAssetPath(embedded.ID, "back"), Width: 200, Height: 300}}
	require.Error(t, publish(pointer{Version: release(embedded)}))
	embedded.Surfaces = []string{"web", "app"}
	embedded.Market = MarketCN
	require.NoError(t, publish(pointer{Version: release(embedded)}))
	_, err := GetWebAsset(embedded.ID, "back")
	require.NoError(t, err)
	appOnly := embedded
	appOnly.Surfaces = []string{"app"}
	appOnly.Revision = "new-app"
	appOnly.Variants = []VariantView{v}
	embeddedRelease := release(embedded)
	moved := release(appOnly)
	require.NoError(t, publish(pointer{Version: moved, History: []string{embeddedRelease}}))
	movedCatalog, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	pastRef := AssetRef{AssetID: embedded.ID, Revision: embedded.Revision, Variant: "back", Usage: "costume"}
	pastMedia, found := movedCatalog.Resolve("app", pastRef)
	require.True(t, found)
	assert.Equal(t, embedded.Variants[0].URL, pastMedia.URL)
	bytes, err := GetWebAsset(embedded.ID, "back")
	require.NoError(t, err)
	assert.NotEmpty(t, bytes.Bytes)
	_, err = GetTemplate(embedded.ID)
	require.Error(t, err)
	writeWithdrawals([]string{embedded.ID}, moved, embeddedRelease)
	require.NoError(t, publish(pointer{Version: moved, History: []string{embeddedRelease}}))
	_, err = GetWebAsset(embedded.ID, "back")
	require.Error(t, err)
	ResetCache()
	writeWithdrawals([]string{})
	require.NoError(t, publish(pointer{Version: release(cli)}))
	_, err = GetTemplate(cli.ID)
	require.Error(t, err)
	_, err = GetWebAsset(cli.ID, "back")
	require.Error(t, err)
	_, err = GetAsset(cli.ID, "back")
	require.NoError(t, err)
	first := release(a)
	firstRow := a
	firstRow.Variants = []VariantView{v}
	require.NoError(t, publish(pointer{Version: first}))
	_, err = GetWebAsset(a.ID, "back")
	require.NoError(t, err)
	// The same rendition can survive a chain of approved merges. Rolling
	// back to an earlier canonical ID must not invalidate the URL index.
	renamed := a
	renamed.ID, renamed.Aliases = "renamed-coat", []string{"coat"}
	middle := release(renamed)
	renamed.ID, renamed.Aliases = "final-coat", []string{"renamed-coat"}
	last := release(renamed)
	require.NoError(t, publish(pointer{Version: last, History: []string{middle, first}}))
	restricted := renamed
	restricted.Surfaces = []string{"desktop"}
	restricted.Revision = "restricted"
	require.NoError(t, publish(pointer{Version: release(restricted), History: []string{middle, first}}))
	pinned := AssetRef{AssetID: "old-coat", Revision: "r1", Usage: "costume", Variant: "back"}
	limited, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	_, webAllowed := limited.Resolve("web", pinned)
	assert.False(t, webAllowed)
	_, desktopAllowed := limited.Resolve("desktop", pinned)
	assert.True(t, desktopAllowed)
	_, _, webTrusted := IsTrustedTemplateAssetURL(v.URL)
	assert.False(t, webTrusted)
	require.NoError(t, publish(pointer{Version: first, History: []string{last, middle}}))
	owner, _, trusted := IsTrustedTemplateAssetURL(v.URL)
	require.True(t, trusted)
	assert.Equal(t, a.ID, owner)
	renamed.Aliases = nil
	unrelated := release(renamed)
	assert.Error(t, publish(pointer{Version: first, History: []string{unrelated}}))
	require.NoError(t, publish(pointer{Version: first}))
	c, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	old := AssetRef{AssetID: "old-coat", Revision: "r1", Usage: "costume", Variant: "back"}
	assert.Empty(t, c.Surface("web").Items[0].ThumbURL)
	got, ok := c.Resolve("web", old)
	require.True(t, ok)
	assert.Equal(t, "coat", got.AssetID)
	assert.Equal(t, "old-coat", got.RequestedAssetID)
	assert.Equal(t, v.URL, got.URL)
	_, ok = c.Resolve("app", old)
	assert.False(t, ok)
	bad := old
	bad.Usage = "save"
	_, ok = c.Resolve("desktop", bad)
	assert.False(t, ok)
	a.Revision = "r2"
	a.Variants[0].URL = "https://media.example/2.webp"
	second := release(a)
	// A warm append can rely on the already verified, immutable first
	// version, even if its object is temporarily unavailable.
	require.NoError(t, testStorage.Delete(ctx, catalogPrefix+"releases/"+first+".json"))
	require.NoError(t, publish(pointer{Version: second, History: []string{first}}))
	require.Equal(t, first, release(firstRow))
	c, err = CurrentCatalog(ctx)
	require.NoError(t, err)
	got, ok = c.Resolve("web", old)
	require.True(t, ok)
	assert.Equal(t, v.URL, got.URL)
	assert.NoError(t, CheckAssetURL(ctx, v.URL))
	_, _, ok = IsTrustedTemplateAssetURL(v.URL)
	assert.True(t, ok)
	view, err := QueryCatalog(QueryFilter{Slot: SlotCostume})
	require.NoError(t, err)
	require.Len(t, view.Items, 1)
	assert.Equal(t, a.Variants[0].URL, view.Items[0].Variants[0].URL)
	// Failure to read or validate a replacement must leave one consistent
	// version in the old API and the new one.
	assert.Error(t, publish(pointer{Version: strings.Repeat("0", 64)}))
	a.Variants[0].URL = "https://unapproved.example/x.webp"
	assert.Error(t, publish(pointer{Version: release(a)}))
	still, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Equal(t, second, still.Version)

	require.NoError(t, publish(pointer{Version: first, History: []string{second}}))
	rolled, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	pin := old
	pin.Revision = "r2"
	restored, ok := rolled.Resolve("web", pin)
	require.True(t, ok)
	assert.Equal(t, "https://media.example/2.webp", restored.URL)
	unlisted := release([]Asset{}...)
	require.NoError(t, publish(pointer{Version: unlisted, History: []string{second, first}}))
	archived, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Empty(t, archived.Items)
	_, ok = archived.Resolve("web", pin)
	assert.True(t, ok)
	writeWithdrawals([]string{"coat"}, second, first)
	assert.Error(t, publish(pointer{Version: strings.Repeat("0", 64), Revoked: []string{"coat"}}))
	archived, err = CurrentCatalog(ctx)
	require.NoError(t, err)
	_, ok = archived.Resolve("web", pin)
	assert.False(t, ok)
	require.NoError(t, publish(pointer{Version: first, History: []string{second}, Revoked: []string{"coat"}}))
	hidden, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.NotEqual(t, first, hidden.Version)
	assert.Empty(t, hidden.Items)
	_, ok = hidden.Resolve("web", pin)
	assert.False(t, ok)
	_, err = GetAsset("old-coat", "back")
	assert.Error(t, err)
	assert.Error(t, CheckAssetURL(ctx, v.URL))
	assert.Error(t, CheckAssetURL(ctx, restored.URL))
	assert.Error(t, CheckAssetURL(ctx, restored.URL+"?cache=0"))
	assert.Error(t, CheckAssetURL(ctx, "https://MEDIA.example:443/2.webp?cache=1"))
	assert.Error(t, CheckAssetURL(ctx, "https://gateway.example"+TemplateAssetPath("old-coat", "back")))
	assert.Error(t, CheckAssetURL(ctx, TemplateSentinelURL("coat", "back")))
	assert.NoError(t, CheckAssetURL(ctx, "https://gateway.example/uploads/own.png"))
	// A cold replica must deny even if the release pointer predates the
	// takedown and no longer contains the duplicated withdrawal list.
	ResetCache()
	require.NoError(t, publish(pointer{Version: first}))
	hidden, err = CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Empty(t, hidden.Items)
	_, err = GetAsset("coat", "back")
	assert.Error(t, err)
	assert.Error(t, CheckAssetURL(ctx, restored.URL+"?cache=0"))
	// A different public ID may use exactly the same file for preview.
	// The revoked record is present only in the independent ledger.
	duplicate := cli
	duplicate.ID, duplicate.Aliases = "duplicate", nil
	duplicate.Usages, duplicate.Surfaces = []string{"preview"}, []string{"desktop"}
	duplicate.MediaURL = v.URL
	duplicate.Variants = []VariantView{v}
	shared := release(duplicate)
	require.NoError(t, publish(pointer{Version: shared}))
	sharedCatalog, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Empty(t, sharedCatalog.Items)
	_, found = sharedCatalog.Find(duplicate.ID)
	assert.False(t, found)
	_, found = sharedCatalog.Resolve("desktop", AssetRef{AssetID: duplicate.ID, Revision: duplicate.Revision, Usage: "preview"})
	assert.False(t, found)

	// A look may pin an older revision of an otherwise available item.
	// Withdrawing a shared file must retire just that look and old pin.
	ResetCache()
	writeWithdrawals([]string{})
	replacement := c.Items[0]
	require.Equal(t, "r2", replacement.Revision)
	replacement.ThumbURL = replacement.Variants[0].URL
	look := Preset{ID: "daily", Title: "Daily", Surfaces: []string{"web"}, Framing: "half_body", AspectRatio: "3:4", References: []AssetRef{old}}
	withLook := upload("releases/$hash.json", AssetCatalog{Schema: 1, Categories: c.Categories, Items: []Asset{replacement, duplicate}, Presets: []Preset{look}})
	current := pointer{Version: withLook, History: []string{first}}
	require.NoError(t, publish(current))
	public, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	require.Len(t, public.Presets, 1)
	writeWithdrawals([]string{duplicate.ID}, withLook, first)
	require.NoError(t, publish(current))
	public, err = CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Empty(t, public.Presets)
	_, found = public.Resolve("web", old)
	assert.False(t, found)
	_, found = public.Resolve("web", pin)
	assert.True(t, found)
	require.NoError(t, publish(pointer{Version: release(replacement), History: []string{withLook, first}}))

	// The collection still uses the original name after two renames.
	// A withdrawal via a shared file must also cover that indirect alias.
	ResetCache()
	writeWithdrawals([]string{})
	renamed.ID, renamed.Aliases = "final-coat", []string{"renamed-coat"}
	renamed.Variants = []VariantView{v}
	collection := Collection{ID: "favorites", Title: "Favorites", Surfaces: []string{"web"}, Items: []CollectionItem{{AssetID: "old-coat"}}}
	curated := upload("releases/$hash.json", AssetCatalog{Schema: 1, Categories: c.Categories, Items: []Asset{renamed, duplicate}, Collections: []Collection{collection}})
	current = pointer{Version: curated, History: []string{middle, first}}
	require.NoError(t, publish(current))
	public, err = CurrentCatalog(ctx)
	require.NoError(t, err)
	require.Len(t, public.Surface("web").Collections, 1)
	writeWithdrawals([]string{duplicate.ID}, curated, middle, first)
	require.NoError(t, publish(current))
	public, err = CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Empty(t, public.Surface("web").Collections)
	_, found = public.Resolve("web", old)
	assert.False(t, found)

	// The first emergency write can precede alias expansion by the
	// publisher. The retained sources must still hide an old canonical ID.
	a.ID, a.Aliases = "merged-coat", []string{"coat"}
	a.Variants[0].URL = "https://media.example/merged.webp"
	staged := a
	staged.ID, staged.Aliases = "draft", nil
	staged.Variants = []VariantView{{Key: "back", URL: "https://media.example/draft.webp", Width: 200, Height: 300}}
	merged := release(a, staged)
	ResetCache()
	writeWithdrawals([]string{})
	require.NoError(t, publish(pointer{Version: first}))
	writeWithdrawals([]string{"merged-coat"}, merged, second, first)
	// The replica never saw the merged release, and the live pointer is
	// currently broken. Rebuild the old listing using the independent ledger.
	assert.Error(t, publish(pointer{Version: strings.Repeat("0", 64)}))
	hidden, err = CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Empty(t, hidden.Items)
	assert.Error(t, CheckAssetURL(ctx, restored.URL))
	_, ok = hidden.Resolve("web", old)
	assert.False(t, ok)
	ResetCache()
	require.NoError(t, publish(pointer{Version: first}))
	hidden, err = CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Empty(t, hidden.Items)
	assert.Error(t, CheckAssetURL(ctx, restored.URL))
	assert.Error(t, CheckAssetURL(ctx, a.Variants[0].URL))
	_, ok = hidden.Resolve("web", AssetRef{AssetID: "draft", Revision: staged.Revision, Usage: "costume", Variant: "back"})
	assert.False(t, ok)
	_, err = GetTemplate("draft")
	assert.Error(t, err)
	_, ok = hidden.Resolve("web", old)
	assert.False(t, ok)
	writeWithdrawals([]string{"merged-coat"}, first)
	assert.Error(t, publish(pointer{Version: first}))
	writeWithdrawals([]string{})
	assert.Error(t, publish(pointer{Version: first}))
	hidden, err = CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Empty(t, hidden.Items)

	// A withdrawal at the previous 257-release threshold must not prevent
	// the next ordinary release from advancing the active pointer.
	ResetCache()
	history := make([]string, 257)
	for i := range history {
		a.Title = fmt.Sprintf("Release %d", i)
		history[i] = release(a)
	}
	writeWithdrawals([]string{"merged-coat"}, history...)
	require.NoError(t, publish(pointer{Version: history[0], History: history[1:]}))
	writeWithdrawals([]string{"merged-coat"}, append(history, first)...)
	require.NoError(t, publish(pointer{Version: first, History: history}))
	hidden, err = CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Empty(t, hidden.Items)
	assert.Error(t, CheckAssetURL(ctx, v.URL))
}

func TestManagedCatalogUnavailableOnColdStart(t *testing.T) {
	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	t.Setenv("ASSET_CATALOG_MEDIA_ORIGINS", "https://Media.Example")
	storage.SetGlobalDriver(storage.NewLocalStorageDriver(t.TempDir()))
	t.Cleanup(storage.ResetGlobalDriver)
	ResetCache()
	t.Cleanup(ResetCache)
	require.NoError(t, CheckAssetURL(t.Context(), activeCDNBase()+"/uploads/mine.webp"))
	require.NoError(t, CheckAssetURL(t.Context(), "https://user.example/photo.jpg"))
	require.Error(t, CheckAssetURL(t.Context(), "https://media.example:443/2.webp"))
	require.Error(t, CheckAssetURL(t.Context(), "https://Media.Example/2.webp"))
	require.Error(t, CheckAssetURL(t.Context(), activeCDNBase()+"/reference-templates/old.webp"))
	require.Error(t, CheckAssetURL(t.Context(), activeCDNBase()+"/asset-catalog/v1/image.webp"))
	_, err := CurrentCatalog(context.Background())
	require.Error(t, err)
	_, err = QueryCatalog(QueryFilter{})
	require.Error(t, err)
}

func TestStyleLightingSplitAndFacetCleanup(t *testing.T) {
	assert.True(t, ValidSlot(SlotHair))
	assert.True(t, ValidSlot(SlotLighting))
	assert.Contains(t, AllSlots, SlotHair)
	assert.Contains(t, AllSlots, SlotLighting)

	cat := &AssetCatalog{
		Schema:  1,
		Version: "split-v1",
		Categories: []Category{
			{ID: "style", ZH: "风格", EN: "Style"},
			{ID: "lighting", ZH: "灯光", EN: "Lighting"},
			{ID: "character", ZH: "角色", EN: "Character"},
		},
		Items: []Asset{
			{
				TemplateView: TemplateView{
					ID:     "style-art-film",
					Slot:   SlotStyle,
					Title:  "35mm Film",
					Facets: map[string]string{"style_kind": "art_style", "gender": "female", "category": "film_retro"},
					Safety: "sfw",
				},
				Market: MarketCN, Category: "style", SubCategory: "film_retro",
				MediaType: "image", Revision: "rev1",
				Usages: []string{"preview", "style"}, Surfaces: []string{"web", "app"},
			},
			{
				TemplateView: TemplateView{
					ID:     "shisei-light-l038",
					Slot:   SlotLighting,
					Title:  "Rembrandt",
					Facets: map[string]string{"style_kind": "lighting", "category": "portrait_light"},
					Safety: "sfw",
				},
				Market: MarketCN, Category: "lighting", SubCategory: "portrait_light",
				MediaType: "image", Revision: "rev2",
				Usages: []string{"preview", "lighting", "style"}, Surfaces: []string{"web", "app"},
			},
			{
				TemplateView: TemplateView{
					ID:     "hair-layers",
					Slot:   SlotHair,
					Title:  "Butterfly Layers",
					Facets: map[string]string{"gender": "female", "type": "long"},
					Safety: "sfw",
				},
				Market: MarketCN, Category: "character", SubCategory: "hair",
				MediaType: "image", Revision: "rev3",
				Usages: []string{"preview", "hair"}, Surfaces: []string{"web", "app"},
			},
		},
	}
	cat.buildViews()
	web := cat.Surface("web")
	require.NotNil(t, web)

	// Public slot specs omit internal style_kind and single-value gender on non-pose/costume slots.
	for _, spec := range web.Slots {
		for _, group := range spec.Facets {
			assert.NotEqual(t, "style_kind", group.Key, "slot %s leaked style_kind", spec.ID)
			if spec.ID != SlotPose && spec.ID != SlotCostume {
				assert.NotEqual(t, "gender", group.Key, "slot %s leaked single-value gender", spec.ID)
			}
		}
	}

	stylePage := web.Search(AssetFilter{Usage: "style"})
	require.Len(t, stylePage.Items, 1)
	assert.Equal(t, "style-art-film", stylePage.Items[0].ID)

	lightPage := web.Search(AssetFilter{Usage: "lighting"})
	require.Len(t, lightPage.Items, 1)
	assert.Equal(t, "shisei-light-l038", lightPage.Items[0].ID)

	// Legacy mobile callers explicitly requesting facet.style_kind=lighting still receive lighting rows.
	legacyLightPage := web.Search(AssetFilter{
		Usage:       "style",
		QueryFilter: QueryFilter{Facets: map[string]string{"style_kind": "lighting"}},
	})
	require.Len(t, legacyLightPage.Items, 1)
	assert.Equal(t, "shisei-light-l038", legacyLightPage.Items[0].ID)

	hairPage := web.Search(AssetFilter{Usage: "hair"})
	require.Len(t, hairPage.Items, 1)
	assert.Equal(t, "hair-layers", hairPage.Items[0].ID)

	// Pre-migration fallback: when no explicit SlotLighting items exist, usage=lighting maps legacy lighting styles.
	legacyCat := &AssetCatalog{
		Schema:  1,
		Version: "legacy-v1",
		Items: []Asset{
			{
				TemplateView: TemplateView{
					ID:     "shisei-light-legacy",
					Slot:   SlotStyle,
					Title:  "Legacy Light",
					Facets: map[string]string{"style_kind": "lighting", "category": "portrait_light"},
					Safety: "sfw",
				},
				Market: MarketCN, Category: "style", SubCategory: "portrait_light",
				MediaType: "image", Revision: "revl",
				Usages: []string{"preview", "style"}, Surfaces: []string{"web"},
			},
		},
	}
	legacyCat.buildViews()
	legacyLightFallback := legacyCat.Surface("web").Search(AssetFilter{Usage: "lighting"})
	require.Len(t, legacyLightFallback.Items, 1)
	assert.Equal(t, "shisei-light-legacy", legacyLightFallback.Items[0].ID)
}

func TestBuildStylingQuickPicksRankingAndFallback(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

	// Recency decay (7d weight 2.0 vs 20d weight 1.0) and legacy lighting slot remap.
	personal := RankPersonalQuickPicks([]StylingQuickPickEvent{
		{UserID: 7, Slot: "scene", ItemID: "scene-old", CreatedAt: now.Add(-20 * 24 * time.Hour)},
		{UserID: 7, Slot: "scene", ItemID: "scene-old", CreatedAt: now.Add(-21 * 24 * time.Hour)},
		{UserID: 7, Slot: "scene", ItemID: "scene-new", CreatedAt: now.Add(-2 * 24 * time.Hour)},
		{UserID: 7, Slot: "scene", ItemID: "scene-new", CreatedAt: now.Add(-3 * 24 * time.Hour)},
		{UserID: 7, Slot: "style", ItemID: "shisei-light-l038", CreatedAt: now.Add(-1 * 24 * time.Hour)},
		{UserID: 7, Slot: "scene", ItemID: "scene-expired", CreatedAt: now.Add(-40 * 24 * time.Hour)},
	}, now)
	assert.Equal(t, []string{"scene-new", "scene-old"}, personal["scene"])
	assert.Equal(t, []string{"shisei-light-l038"}, personal["lighting"])
	assert.Empty(t, personal["style"])

	// Global anti-gaming: 1 user x 10 uses is rejected; 2 users meeting min score >= 3.0 are accepted.
	var globalEvents []StylingQuickPickEvent
	for range 10 {
		globalEvents = append(globalEvents, StylingQuickPickEvent{
			UserID: 1, Slot: "scene", ItemID: "scene-spam", CreatedAt: now.Add(-1 * 24 * time.Hour),
		})
	}
	globalEvents = append(globalEvents,
		StylingQuickPickEvent{UserID: 2, Slot: "scene", ItemID: "scene-hot", CreatedAt: now.Add(-1 * 24 * time.Hour)},
		StylingQuickPickEvent{UserID: 3, Slot: "scene", ItemID: "scene-hot", CreatedAt: now.Add(-2 * 24 * time.Hour)},
	)
	global := RankGlobalQuickPicks(globalEvents, now)
	assert.Equal(t, []string{"scene-hot"}, global["scene"])

	makeAsset := func(id string, slot Slot, sub string, usages []string, facets map[string]string, desc string, surfaces []string) Asset {
		return Asset{
			TemplateView: TemplateView{
				ID:             id,
				Slot:           slot,
				Title:          id,
				Facets:         facets,
				Safety:         "sfw",
				DefaultVariant: "front",
				ThumbURL:       "https://files.example/thumbs/" + id + ".webp",
				Variants: []VariantView{
					{Key: "front", URL: "https://files.example/media/" + id + ".png", Width: 512, Height: 512, Format: "png"},
				},
			},
			Market:      MarketCN,
			Category:    string(slot),
			SubCategory: sub,
			MediaType:   "image",
			Description: desc,
			Revision:    "rev-" + id,
			Usages:      usages,
			Surfaces:    surfaces,
		}
	}

	items := []Asset{
		makeAsset("scene-new", SlotScene, "city", []string{"preview", "scene"}, nil, "", []string{"web"}),
		makeAsset("scene-old", SlotScene, "city", []string{"preview", "scene"}, nil, "", []string{"web"}),
		makeAsset("scene-3rd", SlotScene, "indoor", []string{"preview", "scene"}, nil, "", []string{"web"}),
		makeAsset("scene-hot", SlotScene, "nature", []string{"preview", "scene"}, nil, "", []string{"web"}),
		makeAsset("scene-revoked", SlotScene, "city", []string{"preview", "scene"}, nil, "", []string{"desktop"}),
		makeAsset("scene-a1", SlotScene, "city", []string{"preview", "scene"}, nil, "", []string{"web"}),
		makeAsset("scene-b1", SlotScene, "indoor", []string{"preview", "scene"}, nil, "", []string{"web"}),
		makeAsset("scene-c1", SlotScene, "nature", []string{"preview", "scene"}, nil, "", []string{"web"}),
		makeAsset("scene-d1", SlotScene, "travel", []string{"preview", "scene"}, nil, "", []string{"web"}),
		makeAsset("scene-e1", SlotScene, "leisure", []string{"preview", "scene"}, nil, "", []string{"web"}),
		makeAsset("style-art-jp-oxygen-daylight", SlotStyle, "editorial_photo", []string{"preview", "style"}, map[string]string{"style_kind": "art_style"}, "airy daylight portrait", []string{"web"}),
		makeAsset("shisei-light-l038", SlotLighting, "portrait_light", []string{"preview", "lighting", "style"}, map[string]string{"style_kind": "lighting"}, "", []string{"web"}),
	}
	cat := &AssetCatalog{Schema: 1, Version: "qp-v1", Items: items}
	cat.buildViews()

	// Add a 3rd personal candidate to verify personal cap is strictly 2.
	personal["scene"] = []string{"scene-revoked", "scene-new", "scene-old", "scene-3rd"}
	snap := BuildStylingQuickPicks(cat.Surface("web"), personal, global, StylingQuickPicksLimit)
	assert.Equal(t, "qp-v1", snap.CatalogVersion)
	assert.Equal(t, 8, snap.Limit)

	scenePicks := snap.Slots["scene"]
	require.Len(t, scenePicks, 8)
	assert.Equal(t, "scene-new", scenePicks[0].ID)
	assert.Equal(t, "personal", scenePicks[0].Source)
	assert.Equal(t, "scene-old", scenePicks[1].ID)
	assert.Equal(t, "personal", scenePicks[1].Source)
	assert.Equal(t, "scene-hot", scenePicks[2].ID)
	assert.Equal(t, "popular", scenePicks[2].Source)
	for _, p := range scenePicks {
		assert.NotEqual(t, "scene-revoked", p.ID)
	}

	stylePicks := snap.Slots["style"]
	require.Len(t, stylePicks, 2)
	assert.Equal(t, "style-art-jp-oxygen-daylight", stylePicks[0].ID)
	assert.True(t, stylePicks[0].PromptOnly)
	assert.Equal(t, "smartphone_candid", stylePicks[1].ID)
	assert.Equal(t, "option", stylePicks[1].Kind)

	lightingPicks := snap.Slots["lighting"]
	require.Len(t, lightingPicks, 1)
	assert.Equal(t, "shisei-light-l038", lightingPicks[0].ID)
	assert.Equal(t, "personal", lightingPicks[0].Source)
}

func TestSlotMakeupAndDynamicCatalogOverlay(t *testing.T) {
	assert.True(t, ValidSlot(SlotMakeup))
	assert.Contains(t, AllSlots, SlotMakeup)

	ctx := t.Context()
	store := storage.NewLocalStorageDriver(t.TempDir())
	storage.SetGlobalDriver(store)
	t.Cleanup(storage.ResetGlobalDriver)
	ResetCache()
	t.Cleanup(ResetCache)
	t.Setenv("ASSET_CATALOG_ENABLED", "true")
	t.Setenv("ASSET_CATALOG_MEDIA_ORIGINS", "https://files.example")

	uploadJSON := func(rel string, obj any) string {
		data, err := common.Marshal(obj)
		require.NoError(t, err)
		hash := fmt.Sprintf("%x", sha256.Sum256(data))
		_, err = store.Upload(ctx, "asset-catalog/v1/"+strings.ReplaceAll(rel, "$hash", hash), data, "application/json")
		require.NoError(t, err)
		return hash
	}

	baseAsset := Asset{
		TemplateView: TemplateView{
			ID:             "base-costume-1",
			Slot:           SlotCostume,
			Title:          "Base Coat",
			Safety:         "sfw",
			DefaultVariant: "front",
			Variants: []VariantView{
				{Key: "front", URL: "https://files.example/asset-catalog/v1/media/base-costume-1.png", Width: 600, Height: 800, Format: "png"},
			},
		},
		Market: MarketCN, Category: "costume", MediaType: "image", Revision: "revbase",
		Usages: []string{"preview", "costume"}, Surfaces: []string{"app", "web", "desktop", "cli"},
	}
	baseHash := uploadJSON("releases/$hash.json", AssetCatalog{
		Schema:      1,
		Categories:  []Category{{ID: "costume", ZH: "服饰", EN: "Costume"}},
		Collections: []Collection{},
		Items:       []Asset{baseAsset},
	})
	uploadJSON("revocations.json", map[string]any{"schema": 1, "revoked": []string{}, "sources": []string{}})
	uploadJSON("active.json", map[string]any{"version": baseHash, "history": []string{}})

	// Without dynamic-items.json, Version matches the static release digest unchanged.
	baseCat, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Equal(t, baseHash, baseCat.Version)

	// Upsert a dynamic makeup asset (missing category in base release), a colliding ID, and an unknown subcategory.
	dynMakeup := Asset{
		TemplateView: TemplateView{
			ID:             "dyn-makeup-demo-1",
			Slot:           SlotMakeup,
			Title:          "Dewy Makeup",
			TitleZH:        "清透水光淡妆",
			Tags:           []string{"dewy", "daily"},
			Facets:         map[string]string{"gender": "female", "source": "template_extract"},
			Aspect:         "3:4",
			Safety:         "sfw",
			Origin:         "admin-video-extract",
			DefaultVariant: "front",
			ThumbURL:       "https://files.example/asset-catalog/v1/thumbs/dyn/dyn-makeup-demo-1/rev1.webp",
			Variants: []VariantView{
				{Key: "front", URL: "https://files.example/asset-catalog/v1/media/dyn/dyn-makeup-demo-1/rev1.png", Width: 640, Height: 853, Format: "png"},
			},
		},
		Market: MarketCN, Category: "makeup", SubCategory: "unknown_sub", MediaType: "image", Revision: "rev1",
		MediaURL: "https://files.example/asset-catalog/v1/media/dyn/dyn-makeup-demo-1/rev1.png",
		Usages:   []string{"preview", "makeup", "save", "share"},
		Surfaces: []string{"app", "web", "desktop", "cli"},
	}
	colliding := dynMakeup
	colliding.ID = "base-costume-1"
	colliding.Title = "Should Not Shadow Base"

	require.NoError(t, UpsertDynamicAssets(ctx, store, []Asset{dynMakeup, colliding}))

	updated, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.NotEqual(t, baseHash, updated.Version)

	// Dynamic makeup asset is discoverable and resolvable across all four surfaces.
	for _, surface := range []string{"app", "web", "desktop", "cli"} {
		view := updated.Surface(surface)
		require.NotNil(t, view, "surface %s missing", surface)
		page := view.Search(AssetFilter{Usage: "makeup"})
		require.Len(t, page.Items, 1, "surface %s missing dynamic makeup item", surface)
		assert.Equal(t, "dyn-makeup-demo-1", page.Items[0].ID)
		assert.Empty(t, page.Items[0].SubCategory)
		assert.Equal(t, "https://files.example/asset-catalog/v1/thumbs/dyn/dyn-makeup-demo-1/rev1.webp", page.Items[0].ThumbURL)

		resolved, ok := updated.Resolve(surface, AssetRef{
			AssetID: "dyn-makeup-demo-1", Revision: "rev1", Variant: "front", Usage: "makeup",
		})
		require.True(t, ok, "surface %s failed to resolve dynamic makeup", surface)
		assert.Equal(t, "https://files.example/asset-catalog/v1/media/dyn/dyn-makeup-demo-1/rev1.png", resolved.URL)
	}

	// Colliding base ID stays untouched.
	baseItem, found := updated.FindVisible("base-costume-1", "app")
	require.True(t, found)
	assert.Equal(t, "Base Coat", baseItem.Title)

	// Revocation ledger suppresses dynamic item too.
	uploadJSON("revocations.json", map[string]any{"schema": 1, "revoked": []string{"dyn-makeup-demo-1"}, "sources": []string{baseHash}})
	require.NoError(t, RefreshCatalog(ctx))
	afterRevoke, err := CurrentCatalog(ctx)
	require.NoError(t, err)
	assert.Empty(t, afterRevoke.Surface("app").Search(AssetFilter{Usage: "makeup"}).Items)
}
