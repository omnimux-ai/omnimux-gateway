package referencetemplates

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service/influencer"
)

// Market is an editorial language assignment, independent of translated titles.
const (
	MarketCN    = "cn"
	MarketNonCN = "non-cn"
)

// Asset separates a library category from the operations allowed for its media.
// Existing template IDs and variant keys remain usable by saved creations.
type Asset struct {
	TemplateView
	publishedIn   string         // snapshot digest, kept across warm history reuse
	Market        string         `json:"market"`
	Revision      string         `json:"revision"`
	Aliases       []string       `json:"aliases,omitempty"`
	Category      string         `json:"category"`
	SubCategory   string         `json:"sub_category,omitempty"`
	SubCategories []string       `json:"sub_categories,omitempty"`
	MediaType     string         `json:"media_type"`
	CoverURL      string         `json:"cover_url,omitempty"`
	MediaURL      string         `json:"media_url,omitempty"`
	Description   string         `json:"description,omitempty"`
	Meta          map[string]any `json:"meta,omitempty"`
	Usages        []string       `json:"usages"`
	Surfaces      []string       `json:"surfaces"`
}

type Category struct {
	ID            string     `json:"id"`
	ZH            string     `json:"zh"`
	EN            string     `json:"en"`
	SubCategories []Category `json:"sub_categories,omitempty"`
}

type Collection struct {
	ID       string           `json:"id"`
	Title    string           `json:"title"`
	Surfaces []string         `json:"surfaces"`
	Items    []CollectionItem `json:"items"`
}

type CollectionItem struct {
	AssetID string `json:"asset_id"`
	Variant string `json:"variant,omitempty"`
	Usage   string `json:"usage,omitempty"`
	Title   string `json:"title,omitempty"`
}

// Preset keeps recipe parameters separate from the referenced media.
type Preset struct {
	ID          string               `json:"id"`
	Title       string               `json:"title"`
	Surfaces    []string             `json:"surfaces"`
	Framing     string               `json:"framing"`
	AspectRatio string               `json:"aspect_ratio"`
	Selection   influencer.Selection `json:"selection"`
	References  []AssetRef           `json:"references"`
}

// Only bundled recipes supply their own artwork. A newly published recipe
// always derives its cover from the approved thumbnail of a pinned asset.
var seedLooks = func() []PresetView {
	var looks []PresetView
	if err := common.Unmarshal(embeddedStylingPresets, &looks); err != nil {
		panic(fmt.Sprintf("invalid embedded styling presets: %v", err))
	}
	return looks
}()

func (c *AssetCatalog) validPreset(p Preset) bool {
	if !safeTokenPattern.MatchString(p.ID) || strings.TrimSpace(p.Title) == "" || len(p.Surfaces) == 0 || len(p.References) == 0 || !influencer.ValidStylingFraming(p.Framing) || !influencer.ValidStylingAspectRatio(p.AspectRatio) {
		return false
	}
	if _, err := influencer.ValidateStylingSelection(p.Selection); err != nil {
		return false
	}
	used := map[string]bool{}
	for _, ref := range p.References {
		if !ValidSlot(Slot(ref.Usage)) || ref.Usage == string(SlotPortrait) || used[ref.Usage] || c.current[ref.AssetID] == nil {
			return false
		}
		used[ref.Usage] = true
		// Validate the declared grants independently from language filtering.
		// A legacy recipe may still be usable on one of its other surfaces.
		pinned := c.revisions[assetRevision{ref.AssetID, ref.Revision}]
		if pinned == nil || c.current[pinned.ID] == nil {
			return false
		}
		if _, ok := pinned.variant(ref.Variant); !ok {
			return false
		}
		for _, surface := range p.Surfaces {
			if !pinned.grants(surface, ref.Usage) || !c.current[pinned.ID].grants(surface, ref.Usage) {
				return false
			}
		}
	}
	return true
}

type AssetRef struct {
	AssetID  string `json:"asset_id"`
	Revision string `json:"revision"`
	Variant  string `json:"variant,omitempty"`
	Usage    string `json:"usage"`
}

type ResolvedAsset struct {
	Market           string `json:"market"`
	Usage            string `json:"usage"`
	RequestedAssetID string `json:"requested_asset_id,omitempty"`
	AssetID          string `json:"asset_id"`
	Revision         string `json:"revision"`
	Variant          string `json:"variant"`
	URL              string `json:"url"`
	Title            string `json:"title"`
}

// AssetCatalog is immutable after publication. Only current listings are
// discoverable. The other indexes support pinned selections and legacy URLs.
type AssetCatalog struct {
	Schema        int          `json:"schema"`
	Version       string       `json:"-"`
	Items         []Asset      `json:"items"`
	Categories    []Category   `json:"categories"`
	Collections   []Collection `json:"collections"`
	Presets       []Preset     `json:"presets,omitempty"`
	views         map[string]*SurfaceIndex
	current       map[string]*Asset
	mobile        map[string]mobileGrant
	revisions     map[assetRevision]*Asset
	creativeMedia map[string]struct{}
	withheld      map[string]bool
	revoked       map[string]bool
	legacy        *loadedCatalog
}

// An alias must satisfy the grant for that name as well as the target's
// current grant. In particular a preview cannot become a creative input.
type mobileGrant struct {
	explicit, target *Asset
}

func (g mobileGrant) allows(usage string) bool {
	return g.explicit != nil && g.explicit.Visible("app") && slices.Contains(g.explicit.Usages, usage)
}

type assetRevision struct {
	id, revision string
}

func (a Asset) Visible(surface string) bool {
	return (surface != "app" || a.Market == MarketCN) && slices.Contains(a.Surfaces, surface)
}

func (c *AssetCatalog) Find(id string) (Asset, bool) {
	a := c.current[id]
	if a == nil {
		return Asset{}, false
	}
	return *a, true
}

func (c *AssetCatalog) FindVisible(id, surface string) (Asset, bool) {
	a := c.current[id]
	if a == nil || !a.Visible(surface) {
		return Asset{}, false
	}
	if surface == "app" {
		grant := c.mobile[id]
		if grant.target != a || !grant.explicit.Visible(surface) || slices.ContainsFunc(a.Usages, func(usage string) bool {
			return !slices.Contains(grant.explicit.Usages, usage)
		}) {
			return Asset{}, false
		}
	}
	return *a, true
}

func (a Asset) grants(surface, usage string) bool {
	return slices.Contains(a.Surfaces, surface) && slices.Contains(a.Usages, usage)
}

func (a Asset) variant(key string) (VariantView, bool) {
	if key == "" {
		key = a.DefaultVariant
	}
	for _, v := range a.Variants {
		if v.Key == key {
			return v, true
		}
	}
	return VariantView{}, false
}

func (c *AssetCatalog) Resolve(surface string, ref AssetRef) (ResolvedAsset, bool) {
	a := c.revisions[assetRevision{ref.AssetID, ref.Revision}]
	if a == nil || ref.Usage == "browse" || !a.Visible(surface) || !slices.Contains(a.Usages, ref.Usage) {
		return ResolvedAsset{}, false
	}
	// A previous revision must not restore a use removed by a later release.
	now := c.current[a.ID]
	if surface == "app" {
		origin, requested := c.mobile[a.ID], c.mobile[ref.AssetID]
		if origin.target == nil || requested.target != origin.target ||
			!origin.allows(ref.Usage) || !requested.allows(ref.Usage) {
			return ResolvedAsset{}, false
		}
		now = origin.target
	}
	if now != nil && (!now.Visible(surface) || !slices.Contains(now.Usages, ref.Usage)) {
		return ResolvedAsset{}, false
	}
	v, ok := a.variant(ref.Variant)
	if !ok && (ref.Variant != "" || len(a.Variants) > 0) {
		return ResolvedAsset{}, false
	}
	raw := v.URL
	if !ok {
		raw = a.MediaURL
		if (ref.Usage == "preview" || ref.Usage == "share" && a.MediaType == "other") && raw == "" {
			raw = a.CoverURL
		}
	}
	// A text-only style can be saved without fetching a file.
	if raw == "" && !(ref.Usage == "save" && a.MediaType == "other") {
		return ResolvedAsset{}, false
	}
	title := a.Title
	if title == "" {
		title = a.TitleZH
	}
	if title == "" {
		title = a.TitleKey
	}
	resolved := ResolvedAsset{Market: a.Market, Usage: ref.Usage, AssetID: a.ID, Revision: a.Revision, Variant: v.Key, URL: raw, Title: title}
	if ref.AssetID != a.ID {
		resolved.RequestedAssetID = ref.AssetID
	}
	return resolved, true
}

func (c *AssetCatalog) index(a *Asset, current bool) error {
	// Both legacy packs and incomplete releases can use the original as
	// their thumbnail. Only expose independent thumbnails in public lists.
	if current && a.MediaType == "image" && a.ThumbURL != "" && (a.ThumbURL == a.MediaURL ||
		slices.ContainsFunc(a.Variants, func(v VariantView) bool { return v.URL == a.ThumbURL })) {
		a.ThumbURL = ""
	}
	for _, id := range append([]string{a.ID}, a.Aliases...) {
		key := assetRevision{id, a.Revision}
		// Latest membership takes precedence after an approved merge.
		if c.revisions[key] != nil && current {
			return errInvalidRelease
		}
		if c.revisions[key] == nil {
			c.revisions[key] = a
		}
		if current {
			if c.current[id] != nil {
				return errInvalidRelease
			}
			c.current[id] = a
		}
	}
	c.indexCreativeMedia(a)
	return nil
}

func seedCatalog(pack *loadedCatalog) *AssetCatalog {
	c := &AssetCatalog{Schema: 1, Version: pack.etag, legacy: pack, current: map[string]*Asset{}, revisions: map[assetRevision]*Asset{}, Collections: []Collection{}}
	names := map[Slot]string{SlotPose: "姿势", SlotCostume: "服饰", SlotPortrait: "角色", SlotScene: "场景", SlotStyle: "风格", SlotLighting: "灯光", SlotHair: "发型", SlotAccessory: "配饰", SlotFurniture: "家具", SlotAnimal: "动物", SlotMakeup: "妆容"}
	for _, s := range pack.slots {
		id := string(s.ID)
		if s.ID == SlotPortrait {
			id = "character"
		}
		c.Categories = append(c.Categories, Category{ID: id, ZH: names[s.ID], EN: s.LabelKey})
	}
	c.Items = make([]Asset, 0, len(pack.ordered))
	for _, v := range pack.ordered {
		category := string(v.Slot)
		if v.Slot == SlotPortrait {
			category = "character"
		}
		// The seed is also used in self-hosted installations without a publisher.
		usages := []string{"preview", string(v.Slot)}
		if v.Origin == "shisei-cc0" {
			usages = append(usages, "save", "share", "download")
		}
		sub := v.Facets["category"]
		switch {
		case v.Slot == SlotPortrait:
			sub = "portrait"
		case v.Slot == SlotPose:
			sub = v.Facets["posture"]
		case v.Slot == SlotScene && sub == "urban":
			sub = "city"
		}
		a := Asset{
			TemplateView: v, Market: MarketNonCN, Category: category, SubCategory: sub, MediaType: "image",
			Revision: pack.byID[v.ID].revision(), Usages: usages,
			Surfaces: []string{"web", "desktop", "cli"},
		}
		v0, _ := a.variant("")
		a.MediaURL = v0.URL
		c.Items = append(c.Items, a)
		_ = c.index(&c.Items[len(c.Items)-1], true)
	}
	// An external pack can replace or disable built-in examples. Never
	// substitute a different rendition in a recipe or merge seed recipes
	// into a published release.
	for _, look := range seedLooks {
		if c.validPreset(look.Preset) {
			c.Presets = append(c.Presets, look.Preset)
		}
	}
	c.buildViews()
	return c
}

// Match the importer's ordered (key, content hash or locator) pairs so that
// selections made before enabling the publisher survive the switch.
func (entry loadedTemplate) revision() string {
	pairs := make([][2]string, 0, len(entry.variants))
	for key, rec := range entry.variants {
		// A deployment can route the same manifest through another CDN.
		identity := rec.sourceURL
		if identity == "" {
			identity = rec.contentDigest
		}
		pairs = append(pairs, [2]string{key, identity})
	}
	slices.SortFunc(pairs, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	identity := make([]any, 1, len(pairs)+1)
	identity[0] = entry.view.DefaultVariant
	for _, pair := range pairs {
		identity = append(identity, pair)
	}
	raw, _ := common.Marshal(identity)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
