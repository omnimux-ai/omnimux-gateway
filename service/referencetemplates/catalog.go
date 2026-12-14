package referencetemplates

import (
	"maps"
	"net/url"
	"slices"
	"strings"
)

const templateSentinelOrigin = "https://template.omnimux.invalid"

var validSlotSet = map[Slot]int{
	SlotPose:      1,
	SlotCostume:   2,
	SlotPortrait:  3,
	SlotScene:     4,
	SlotStyle:     5,
	SlotAccessory: 6,
}

// ValidSlot reports whether slot is one of the supported reference template categories.
func ValidSlot(slot Slot) bool {
	_, ok := validSlotSet[slot]
	return ok
}

// TemplateAssetPath builds the public relative URL path for a template variant asset.
func TemplateAssetPath(id, variant string) string {
	base := "/api/reference-templates/" + url.PathEscape(id) + "/asset"
	if strings.TrimSpace(variant) == "" {
		return base
	}
	return base + "/" + url.PathEscape(variant)
}

// TemplateSentinelURL builds the compact internal sentinel URI persisted in task bodies.
func TemplateSentinelURL(id, variant string) string {
	return templateSentinelOrigin + TemplateAssetPath(id, variant)
}

// ParseTemplateReferenceURL recognizes either a public relative template URL or the internal sentinel URI.
func ParseTemplateReferenceURL(rawURL string) (id string, variant string, ok bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return "", "", false
	}

	var rawPath string
	if strings.HasPrefix(trimmed, "/api/reference-templates/") {
		rawPath, _, _ = strings.Cut(trimmed, "?")
		rawPath, _, _ = strings.Cut(rawPath, "#")
	} else if parsed, err := url.Parse(trimmed); err == nil && strings.EqualFold(parsed.Scheme, "https") && strings.EqualFold(parsed.Host, "template.omnimux.invalid") {
		rawPath = parsed.EscapedPath()
	} else {
		return "", "", false
	}

	rest, found := strings.CutPrefix(rawPath, "/api/reference-templates/")
	if !found || rest == "" {
		return "", "", false
	}
	parts := strings.Split(strings.TrimSuffix(rest, "/"), "/")
	if len(parts) != 2 && len(parts) != 3 {
		return "", "", false
	}
	if parts[1] != "asset" {
		return "", "", false
	}
	decodedID, err := url.PathUnescape(parts[0])
	if err != nil || !safeTokenPattern.MatchString(decodedID) {
		return "", "", false
	}
	if len(parts) == 3 {
		decodedVariant, err := url.PathUnescape(parts[2])
		if err != nil || !safeTokenPattern.MatchString(decodedVariant) {
			return "", "", false
		}
		return decodedID, decodedVariant, true
	}
	return decodedID, "", true
}

func defaultSlotSpecs() []SlotSpec {
	return []SlotSpec{
		{
			ID:            SlotPose,
			LabelKey:      "Pose",
			DefaultAspect: "3:4",
			Facets: []FacetGroup{
				{
					Key:      "gender",
					LabelKey: "Subject",
					Options: []FacetOption{
						{ID: "unisex", LabelKey: "Unisex"},
						{ID: "female", LabelKey: "Female"},
						{ID: "male", LabelKey: "Male"},
					},
				},
				{
					Key:      "framing",
					LabelKey: "Framing",
					Options: []FacetOption{
						{ID: "full_body", LabelKey: "Full body"},
						{ID: "half_body", LabelKey: "Half body"},
						{ID: "closeup", LabelKey: "Close-up"},
					},
				},
				{
					Key:      "posture",
					LabelKey: "Posture",
					Options: []FacetOption{
						{ID: "standing", LabelKey: "Standing"},
						{ID: "sitting", LabelKey: "Sitting"},
						{ID: "walking", LabelKey: "Walking"},
					},
				},
				{
					Key:      "angle",
					LabelKey: "Camera angle",
					Options: []FacetOption{
						{ID: "front", LabelKey: "Front"},
						{ID: "three_quarter", LabelKey: "Three-quarter"},
						{ID: "side", LabelKey: "Side profile"},
					},
				},
			},
		},
		{
			ID:            SlotCostume,
			LabelKey:      "Outfit",
			DefaultAspect: "3:4",
			Facets: []FacetGroup{
				{
					Key:      "style",
					LabelKey: "Style",
					Options: []FacetOption{
						{ID: "urban", LabelKey: "Urban commute"},
						{ID: "new_chinese", LabelKey: "New Chinese"},
						{ID: "resort", LabelKey: "Resort casual"},
						{ID: "evening", LabelKey: "Evening formal"},
					},
				},
				{
					Key:      "season",
					LabelKey: "Season",
					Options: []FacetOption{
						{ID: "spring", LabelKey: "Spring"},
						{ID: "summer", LabelKey: "Summer"},
						{ID: "autumn", LabelKey: "Autumn"},
						{ID: "all_season", LabelKey: "All season"},
					},
				},
			},
		},
		{
			ID:            SlotPortrait,
			LabelKey:      "Character reference",
			DefaultAspect: "3:4",
			Facets: []FacetGroup{
				{
					Key:      "hair",
					LabelKey: "Hairstyle",
					Options: []FacetOption{
						{ID: "short", LabelKey: "Short hair"},
						{ID: "medium", LabelKey: "Medium hair"},
						{ID: "long", LabelKey: "Long hair"},
					},
				},
				{
					Key:      "mood",
					LabelKey: "Mood",
					Options: []FacetOption{
						{ID: "natural", LabelKey: "Natural"},
						{ID: "editorial", LabelKey: "Editorial look"},
						{ID: "warm", LabelKey: "Warm tone"},
					},
				},
			},
		},
		{
			ID:            SlotScene,
			LabelKey:      "Scene",
			DefaultAspect: "4:3",
			Facets: []FacetGroup{
				{
					Key:      "environment",
					LabelKey: "Setting",
					Options: []FacetOption{
						{ID: "indoor", LabelKey: "Indoor"},
						{ID: "outdoor", LabelKey: "Outdoor"},
					},
				},
				{
					Key:      "lighting",
					LabelKey: "Lighting",
					Options: []FacetOption{
						{ID: "daylight", LabelKey: "Daylight"},
						{ID: "warm", LabelKey: "Warm light"},
					},
				},
			},
		},
		{
			ID:            SlotStyle,
			LabelKey:      "Style reference",
			DefaultAspect: "3:4",
			Facets: []FacetGroup{
				{
					Key:      "aesthetic",
					LabelKey: "Aesthetic",
					Options: []FacetOption{
						{ID: "monochrome", LabelKey: "Monochrome"},
						{ID: "film", LabelKey: "35mm film"},
					},
				},
			},
		},
		{
			ID:            SlotAccessory,
			LabelKey:      "Accessories",
			DefaultAspect: "1:1",
			Facets: []FacetGroup{
				{
					Key:      "category",
					LabelKey: "Category",
					Options: []FacetOption{
						{ID: "eyewear", LabelKey: "Eyewear"},
						{ID: "scarf", LabelKey: "Silk scarf"},
					},
				},
			},
		},
	}
}

func buildSlotSpecs(items []TemplateView) []SlotSpec {
	slots := defaultSlotSpecs()
	bySlot := make(map[Slot]*SlotSpec, len(slots))
	for i := range slots {
		bySlot[slots[i].ID] = &slots[i]
	}

	for _, item := range items {
		spec := bySlot[item.Slot]
		if spec == nil {
			continue
		}
		facetKeys := make([]string, 0, len(item.Facets))
		for key := range item.Facets {
			facetKeys = append(facetKeys, key)
		}
		slices.Sort(facetKeys)
		for _, key := range facetKeys {
			val := strings.TrimSpace(item.Facets[key])
			if val == "" {
				continue
			}
			groupIdx := -1
			for i := range spec.Facets {
				if spec.Facets[i].Key == key {
					groupIdx = i
					break
				}
			}
			if groupIdx < 0 {
				spec.Facets = append(spec.Facets, FacetGroup{
					Key:     key,
					Label:   humanizeFacetToken(key),
					Options: []FacetOption{{ID: val, Label: humanizeFacetToken(val)}},
				})
				continue
			}
			opts := spec.Facets[groupIdx].Options
			exists := slices.ContainsFunc(opts, func(opt FacetOption) bool {
				return opt.ID == val
			})
			if !exists {
				spec.Facets[groupIdx].Options = append(opts, FacetOption{
					ID:    val,
					Label: humanizeFacetToken(val),
				})
			}
		}
	}
	return slots
}

func humanizeFacetToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(strings.ReplaceAll(trimmed, "-", "_"), "_")
	for i, part := range parts {
		if part == "" {
			continue
		}
		if i == 0 {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		} else {
			parts[i] = part
		}
	}
	return strings.Join(parts, " ")
}

func KnownFacetKeys() map[string]struct{} {
	keys := make(map[string]struct{})
	for _, spec := range defaultSlotSpecs() {
		for _, group := range spec.Facets {
			keys[group.Key] = struct{}{}
		}
	}
	if cat, err := loadActiveCatalog(); err == nil {
		for _, spec := range cat.slots {
			for _, group := range spec.Facets {
				keys[group.Key] = struct{}{}
			}
		}
	}
	return keys
}

func filterTemplates(items []TemplateView, q QueryFilter) []TemplateView {
	query := strings.ToLower(strings.TrimSpace(q.Q))
	variant := strings.TrimSpace(q.Variant)
	out := make([]TemplateView, 0, len(items))
	for _, item := range items {
		if q.Slot != "" && item.Slot != q.Slot {
			continue
		}
		if variant != "" {
			hasVariant := slices.ContainsFunc(item.Variants, func(v VariantView) bool {
				return v.Key == variant
			})
			if !hasVariant {
				continue
			}
		}
		if !matchesFacets(item.Facets, q.Facets) {
			continue
		}
		if query != "" && !matchesSearchQuery(item, query) {
			continue
		}
		out = append(out, item)
	}
	return out
}

func matchesFacets(itemFacets, wanted map[string]string) bool {
	for key, val := range wanted {
		trimmed := strings.TrimSpace(val)
		if trimmed == "" || strings.EqualFold(trimmed, "all") {
			continue
		}
		if !strings.EqualFold(itemFacets[key], trimmed) {
			return false
		}
	}
	return true
}

func matchesSearchQuery(item TemplateView, query string) bool {
	if strings.Contains(strings.ToLower(item.ID), query) ||
		strings.Contains(strings.ToLower(item.TitleKey), query) ||
		strings.Contains(strings.ToLower(item.Title), query) {
		return true
	}
	for _, tag := range item.Tags {
		if strings.Contains(strings.ToLower(tag), query) {
			return true
		}
	}
	for _, val := range item.Facets {
		if strings.Contains(strings.ToLower(val), query) {
			return true
		}
	}
	return false
}

func cloneTemplateView(item TemplateView) TemplateView {
	cloned := item
	cloned.Tags = slices.Clone(item.Tags)
	cloned.Facets = maps.Clone(item.Facets)
	if cloned.Facets == nil {
		cloned.Facets = map[string]string{}
	}
	if cloned.Tags == nil {
		cloned.Tags = []string{}
	}
	cloned.Variants = slices.Clone(item.Variants)
	return cloned
}
