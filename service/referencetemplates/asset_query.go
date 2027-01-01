package referencetemplates

import (
	"crypto/sha256"
	"math/rand/v2"
	"slices"
	"strings"
)

// SurfaceIndex only references rows of the same immutable release.
type SurfaceIndex struct {
	Version     string       `json:"version"`
	Categories  []Category   `json:"categories"`
	Slots       []SlotSpec   `json:"slots"`
	SlotCounts  map[Slot]int `json:"slot_counts"`
	Collections []Collection `json:"collections"`
	Presets     []PresetView `json:"presets"`
	Usages      []string     `json:"usages"`
	Markets     []string     `json:"markets"`
	MediaTypes  []string     `json:"media_types"`
	Items       []*Asset     `json:"-"`
	groups      map[string][]*Asset

	hasWeightedCostumes bool
}

type PresetView struct {
	Preset
	CoverURL string `json:"cover_url,omitempty"`
}

type AssetFilter struct {
	QueryFilter
	Category, Subcategory, Usage, MediaType, Collection, Market string
	ShuffleSeed                                                 string
}

type AssetPage struct {
	Version    string        `json:"version"`
	Slots      []SlotSpec    `json:"slots"`
	SlotCounts map[Slot]int  `json:"slot_counts"`
	Modalities []FacetOption `json:"modalities"`
	Items      []*Asset      `json:"items"`
	Page       int           `json:"page"`
	PageSize   int           `json:"page_size"`
	Total      int           `json:"total"`
	HasMore    bool          `json:"has_more"`
}

func (c *AssetCatalog) Surface(surface string) *SurfaceIndex {
	return c.views[surface]
}

func (c *AssetCatalog) buildViews() {
	c.views = make(map[string]*SurfaceIndex)
	for _, surface := range []string{"web", "app", "desktop", "cli"} {
		idx := &SurfaceIndex{
			Version: c.Version, Categories: []Category{}, Collections: []Collection{}, Presets: []PresetView{},
			Usages: []string{}, Markets: []string{}, MediaTypes: []string{}, Items: []*Asset{},
			SlotCounts: map[Slot]int{}, groups: map[string][]*Asset{},
		}
		var templates []TemplateView
		cats := map[string]map[string]bool{}
		for i := range c.Items {
			a := &c.Items[i]
			if !a.Visible(surface) {
				continue
			}
			idx.Items = append(idx.Items, a)
			if surface == "app" && isWeightedCostume(a) {
				idx.hasWeightedCostumes = true
			}
			if !slices.Contains(idx.Markets, a.Market) {
				idx.Markets = append(idx.Markets, a.Market)
			}
			if !slices.Contains(idx.MediaTypes, a.MediaType) {
				idx.MediaTypes = append(idx.MediaTypes, a.MediaType)
			}
			for _, usage := range a.Usages {
				if !slices.Contains(idx.Usages, usage) {
					idx.Usages = append(idx.Usages, usage)
				}
			}
			if cats[a.Category] == nil {
				cats[a.Category] = map[string]bool{}
			}
			cats[a.Category][a.SubCategory] = true
			for _, sub := range a.SubCategories {
				cats[a.Category][sub] = true
			}
			if ValidSlot(a.Slot) && slices.Contains(a.Usages, string(a.Slot)) {
				templates = append(templates, a.TemplateView)
				idx.SlotCounts[a.Slot]++
			}
		}
		idx.Slots = buildSlotSpecs(templates)
		for _, cat := range c.Categories {
			keys := cats[cat.ID]
			if keys == nil {
				continue
			}
			cat.SubCategories = slices.DeleteFunc(slices.Clone(cat.SubCategories), func(sub Category) bool { return !keys[sub.ID] })
			idx.Categories = append(idx.Categories, cat)
		}
		for _, group := range c.Collections {
			if !slices.Contains(group.Surfaces, surface) || len(group.Items) == 0 {
				continue
			}
			// Older releases may include unclassified items in shared collections.
			group.Items = slices.DeleteFunc(slices.Clone(group.Items), func(ref CollectionItem) bool {
				_, visible := c.FindVisible(ref.AssetID, surface)
				return !visible
			})
			if len(group.Items) == 0 {
				continue
			}
			idx.Collections = append(idx.Collections, group)
			for _, ref := range group.Items {
				idx.groups[group.ID] = append(idx.groups[group.ID], c.current[ref.AssetID])
			}
		}
		for _, preset := range c.Presets {
			if !slices.Contains(preset.Surfaces, surface) || slices.ContainsFunc(preset.References, func(ref AssetRef) bool {
				_, ok := c.Resolve(surface, ref)
				return !ok
			}) {
				continue
			}
			ref := preset.References[0]
			asset := c.revisions[assetRevision{ref.AssetID, ref.Revision}]
			cover := asset.ThumbURL
			for _, look := range seedLooks {
				if look.ID == preset.ID && look.CoverURL != "" && slices.Equal(look.References, preset.References) {
					cover = look.CoverURL
					break
				}
			}
			idx.Presets = append(idx.Presets, PresetView{Preset: preset, CoverURL: cover})
		}
		c.views[surface] = idx
	}
}

const (
	appCostumeBrowseWeightFacet = "app_browse_weight"
	appCostumeBrowseWeight      = 3
)

func isWeightedCostume(asset *Asset) bool {
	return asset.Facets[appCostumeBrowseWeightFacet] == "3" && slices.Contains(asset.Usages, string(SlotCostume))
}

func (idx *SurfaceIndex) usesWeightedCostumeBrowse(q AssetFilter) bool {
	return idx.hasWeightedCostumes && q.Usage == string(SlotCostume) && q.ShuffleSeed != "" &&
		q.Collection == "" && strings.TrimSpace(q.Q) == ""
}

func mergeWeightedCostumeBrowse(rows []*Asset, rng *rand.Rand) {
	ordinary := make([]*Asset, 0, len(rows))
	var promoted []*Asset
	for _, asset := range rows {
		if isWeightedCostume(asset) {
			promoted = append(promoted, asset)
		} else {
			ordinary = append(ordinary, asset)
		}
	}

	// Each shuffled group is uniform. Multiplying its remaining size by
	// its weight gives each of its remaining items the intended odds.
	next := 0
	for len(promoted) > 0 && len(ordinary) > 0 {
		promotedWeight := len(promoted) * appCostumeBrowseWeight
		if rng.IntN(promotedWeight+len(ordinary)) < promotedWeight {
			rows[next] = promoted[0]
			promoted = promoted[1:]
		} else {
			rows[next] = ordinary[0]
			ordinary = ordinary[1:]
		}
		next++
	}
	next += copy(rows[next:], promoted)
	copy(rows[next:], ordinary)
}

func (idx *SurfaceIndex) Search(q AssetFilter) AssetPage {
	out := AssetPage{Version: idx.Version, Slots: idx.Slots, SlotCounts: idx.SlotCounts, Page: max(1, q.Page), PageSize: q.PageSize, Items: []*Asset{}}
	if out.PageSize <= 0 {
		out.PageSize = 24
	}
	out.PageSize = min(60, out.PageSize)
	rows := idx.Items
	needle := strings.ToLower(strings.TrimSpace(q.Q))
	if q.Collection != "" {
		rows = idx.groups[q.Collection]
	} else if q.ShuffleSeed != "" && needle == "" {
		// fork: permute a private copy before filtering and paging. A browse
		// session keeps the same relative order across facets and page sizes.
		seed := sha256.Sum256([]byte(idx.Version + "\x00" + q.ShuffleSeed))
		rows = slices.Clone(rows)
		rng := rand.New(rand.NewChaCha8(seed))
		rng.Shuffle(len(rows), func(i, j int) {
			rows[i], rows[j] = rows[j], rows[i]
		})
		if idx.usesWeightedCostumeBrowse(q) {
			mergeWeightedCostumeBrowse(rows, rng)
		}
	}
	start := len(rows)
	if out.Page-1 <= len(rows)/out.PageSize {
		start = (out.Page - 1) * out.PageSize
	}
	var matching []TemplateView
	hasExplicitLighting := idx.SlotCounts[SlotLighting] > 0
	hasArtStyles := slices.ContainsFunc(idx.Items, func(a *Asset) bool {
		return a.Slot == SlotStyle && !strings.EqualFold(a.Facets["style_kind"], "lighting") && slices.Contains(a.Usages, string(SlotStyle))
	})
	for _, a := range rows {
		if q.Market != "" && q.Market != a.Market || q.Category != "" && q.Category != a.Category || q.MediaType != "" && q.MediaType != a.MediaType ||
			q.Subcategory != "" && a.SubCategory != q.Subcategory && !slices.Contains(a.SubCategories, q.Subcategory) ||
			!matchesFacets(a.Facets, q.Facets) {
			continue
		}
		if q.Usage != "" {
			switch q.Usage {
			case string(SlotLighting):
				isLighting := slices.Contains(a.Usages, string(SlotLighting)) ||
					(!hasExplicitLighting && slices.Contains(a.Usages, string(SlotStyle)) && strings.EqualFold(a.Facets["style_kind"], "lighting"))
				if !isLighting {
					continue
				}
			case string(SlotStyle):
				if !slices.Contains(a.Usages, string(SlotStyle)) {
					continue
				}
				if strings.TrimSpace(q.Facets["style_kind"]) == "" {
					// Keep migrated lighting assets out of the separated style shelf while
					// honoring explicit legacy facet.style_kind=lighting requests.
					if a.Slot == SlotLighting || (hasArtStyles && strings.EqualFold(a.Facets["style_kind"], "lighting")) {
						continue
					}
				}
			default:
				if !slices.Contains(a.Usages, q.Usage) {
					continue
				}
			}
		}
		if needle != "" && !matchesSearchQuery(a.TemplateView, needle) && !strings.Contains(strings.ToLower(a.Description), needle) {
			continue
		}
		if q.Variant != "" {
			if _, found := a.variant(q.Variant); !found {
				continue
			}
		}
		if slices.ContainsFunc(a.Variants, func(v VariantView) bool { return v.Modality != "" }) {
			matching = append(matching, a.TemplateView)
		}
		if q.Modality != "" && q.Modality != "all" && !slices.ContainsFunc(a.Variants, func(v VariantView) bool {
			return strings.EqualFold(v.Modality, q.Modality) && (q.Variant == "" || q.Variant == v.Key)
		}) {
			continue
		}
		if out.Total >= start && len(out.Items) < out.PageSize {
			out.Items = append(out.Items, a)
		}
		out.Total++
	}
	out.HasMore = start+len(out.Items) < out.Total
	out.Modalities = collectModalities(matching)
	if out.Modalities == nil {
		out.Modalities = []FacetOption{}
	}
	return out
}
