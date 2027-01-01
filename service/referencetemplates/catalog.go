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
	SlotFurniture: 7,
	SlotAnimal:    8,
	SlotHair:      9,
	SlotLighting:  10,
	SlotMakeup:    11,
}

var modalityOrder = map[string]int{
	"clay":  1,
	"line":  2,
	"depth": 3,
	"photo": 4,
}

var modalityLabelKeys = map[string]string{
	"clay":  "Clay",
	"line":  "Line art",
	"depth": "Depth map",
	"photo": "Photo",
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
						{ID: "female", LabelKey: "Female"},
						{ID: "male", LabelKey: "Male"},
						{ID: "unisex", LabelKey: "Unisex"},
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
						{ID: "kneeling", LabelKey: "Kneeling"},
						{ID: "squatting", LabelKey: "Squatting"},
						{ID: "lying", LabelKey: "Lying"},
						{ID: "leaning", LabelKey: "Leaning"},
						{ID: "walking", LabelKey: "Walking"},
						{ID: "gesture", LabelKey: "Gesture"},
						{ID: "duo", LabelKey: "Duo"},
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
					Key:      "gender",
					LabelKey: "Subject",
					Options: []FacetOption{
						{ID: "female", LabelKey: "Female"},
						{ID: "male", LabelKey: "Male"},
						{ID: "unisex", LabelKey: "Unisex"},
					},
				},
				{
					Key:      "category",
					LabelKey: "Category",
					Options: []FacetOption{
						{ID: "modern", LabelKey: "Modern daily"},
						{ID: "chinese", LabelKey: "Chinese classic"},
						{ID: "world", LabelKey: "Ethnic wear"},
						{ID: "fantasy", LabelKey: "Fantasy"},
						{ID: "formal", LabelKey: "Formal"},
						{ID: "work", LabelKey: "Workwear"},
						{ID: "vintage", LabelKey: "Western retro"},
						{ID: "sport", LabelKey: "Sportswear"},
						{ID: "lounge", LabelKey: "Loungewear"},
						{ID: "festive", LabelKey: "Festive"},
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
					Key:      "category",
					LabelKey: "Category",
					Options: []FacetOption{
						{ID: "city", LabelKey: "City street"},
						{ID: "nature", LabelKey: "Nature"},
						{ID: "indoor", LabelKey: "Indoor"},
						{ID: "travel", LabelKey: "Travel"},
						{ID: "workplace", LabelKey: "Workplace"},
						{ID: "leisure", LabelKey: "Leisure"},
						{ID: "historical", LabelKey: "Heritage"},
						{ID: "urban", LabelKey: "Urban"},
						{ID: "studio", LabelKey: "Studio"},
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
					Key:      "category",
					LabelKey: "Category",
					Options: []FacetOption{
						{ID: "film_retro", LabelKey: "Film & retro"},
						{ID: "editorial_photo", LabelKey: "Editorial photo"},
						{ID: "anime_illustration", LabelKey: "Anime & illustration"},
						{ID: "traditional_art", LabelKey: "Traditional art"},
						{ID: "stylized_3d", LabelKey: "Stylized 3D"},
					},
				},
			},
		},
		{
			ID:            SlotLighting,
			LabelKey:      "Lighting",
			DefaultAspect: "3:4",
			Facets: []FacetGroup{
				{
					Key:      "category",
					LabelKey: "Category",
					Options: []FacetOption{
						{ID: "portrait_light", LabelKey: "Portrait light"},
						{ID: "time_of_day", LabelKey: "Time of day"},
						{ID: "window_light", LabelKey: "Window light"},
						{ID: "ambient_light", LabelKey: "Ambient light"},
						{ID: "cinematic", LabelKey: "Cinematic FX"},
					},
				},
			},
		},
		{
			ID:            SlotHair,
			LabelKey:      "Hairstyle",
			DefaultAspect: "3:4",
			Facets: []FacetGroup{
				{
					Key:      "type",
					LabelKey: "Length",
					Options: []FacetOption{
						{ID: "long", LabelKey: "Long hair"},
						{ID: "medium", LabelKey: "Medium hair"},
						{ID: "short", LabelKey: "Short hair"},
						{ID: "updo", LabelKey: "Updo"},
						{ID: "braid", LabelKey: "Braided"},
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
						{ID: "earring", LabelKey: "Earrings"},
						{ID: "necklace", LabelKey: "Necklaces"},
						{ID: "choker", LabelKey: "Chokers"},
						{ID: "chinese_jewelry", LabelKey: "Chinese jewelry"},
						{ID: "hat", LabelKey: "Hats"},
						{ID: "bag", LabelKey: "Bags"},
						{ID: "handheld", LabelKey: "Handheld"},
						{ID: "instrument", LabelKey: "Instruments"},
						{ID: "chinese_prop", LabelKey: "Chinese props"},
						{ID: "scarf", LabelKey: "Silk scarf"},
					},
				},
			},
		},
		{
			ID:            SlotFurniture,
			LabelKey:      "Furniture",
			DefaultAspect: "1:1",
			Facets: []FacetGroup{
				{
					Key:      "category",
					LabelKey: "Category",
					Options: []FacetOption{
						{ID: "cafe_floral", LabelKey: "Cafe & floral"},
						{ID: "retro_lifestyle", LabelKey: "Retro lifestyle"},
						{ID: "streamer_bedroom", LabelKey: "Cozy desk"},
						{ID: "studio_seating_ootd", LabelKey: "Studio seating"},
						{ID: "talent_new_chinese", LabelKey: "New Chinese props"},
						{ID: "seating", LabelKey: "Seating"},
						{ID: "table", LabelKey: "Tables"},
						{ID: "chinese_furn", LabelKey: "Chinese style"},
						{ID: "set_piece", LabelKey: "Set piece"},
					},
				},
			},
		},
		{
			ID:            SlotAnimal,
			LabelKey:      "Animals",
			DefaultAspect: "4:3",
			Facets: []FacetGroup{
				{
					Key:      "category",
					LabelKey: "Category",
					Options: []FacetOption{
						{ID: "dog", LabelKey: "Dogs"},
						{ID: "cat", LabelKey: "Cats"},
						{ID: "horse", LabelKey: "Horses"},
						{ID: "bird", LabelKey: "Birds"},
						{ID: "small_pet", LabelKey: "Small pets"},
						{ID: "wildlife", LabelKey: "Wildlife"},
						{ID: "mythic", LabelKey: "Mythic"},
					},
				},
			},
		},
		{
			ID:            SlotMakeup,
			LabelKey:      "Makeup",
			DefaultAspect: "3:4",
			Facets: []FacetGroup{
				{
					Key:      "gender",
					LabelKey: "Subject",
					Options: []FacetOption{
						{ID: "female", LabelKey: "Female"},
						{ID: "male", LabelKey: "Male"},
						{ID: "unisex", LabelKey: "Unisex"},
					},
				},
				{
					Key:      "category",
					LabelKey: "Category",
					Options: []FacetOption{
						{ID: "bare_daily", LabelKey: "Bare & daily"},
						{ID: "live_camera", LabelKey: "Live camera"},
						{ID: "mood_editorial", LabelKey: "Mood editorial"},
						{ID: "stage_glam", LabelKey: "Stage glam"},
						{ID: "chinese_heritage", LabelKey: "Chinese heritage"},
					},
				},
			},
		},
	}
}

func buildSlotSpecs(items []TemplateView) []SlotSpec {
	slots := defaultSlotSpecs()
	bySlot := make(map[Slot]*SlotSpec, len(slots))
	facetCounts := make(map[Slot]map[string]map[string]int, len(slots))
	for i := range slots {
		bySlot[slots[i].ID] = &slots[i]
		facetCounts[slots[i].ID] = make(map[string]map[string]int)
	}

	for _, item := range items {
		spec := bySlot[item.Slot]
		if spec == nil {
			continue
		}
		perKey := facetCounts[item.Slot]
		facetKeys := make([]string, 0, len(item.Facets))
		for key := range item.Facets {
			// Keep catalog controls out of the facet groups shown to users.
			if key == "style_kind" || key == appCostumeBrowseWeightFacet {
				continue
			}
			facetKeys = append(facetKeys, key)
		}
		slices.Sort(facetKeys)
		for _, key := range facetKeys {
			val := strings.TrimSpace(item.Facets[key])
			if val == "" {
				continue
			}
			valCounts := perKey[key]
			if valCounts == nil {
				valCounts = make(map[string]int)
				perKey[key] = valCounts
			}
			valCounts[val]++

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

	// Populate active counts and prune zero-count options/groups so filter rows
	// never advertise empty filters or redundant single-value gender facets.
	for i := range slots {
		perKey := facetCounts[slots[i].ID]
		declaresGender := slots[i].ID == SlotPose || slots[i].ID == SlotCostume
		filteredGroups := make([]FacetGroup, 0, len(slots[i].Facets))
		for _, group := range slots[i].Facets {
			valCounts := perKey[group.Key]
			filteredOpts := make([]FacetOption, 0, len(group.Options))
			for _, opt := range group.Options {
				cnt := valCounts[opt.ID]
				if cnt <= 0 {
					continue
				}
				opt.Count = cnt
				filteredOpts = append(filteredOpts, opt)
			}
			if len(filteredOpts) == 0 {
				continue
			}
			if group.Key == "gender" && !declaresGender && len(filteredOpts) <= 1 {
				continue
			}
			group.Options = filteredOpts
			filteredGroups = append(filteredGroups, group)
		}
		slots[i].Facets = filteredGroups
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

// KnownFacetKeys returns all supported facet query parameter keys.
func KnownFacetKeys() map[string]struct{} {
	keys := make(map[string]struct{})
	for _, spec := range defaultSlotSpecs() {
		for _, group := range spec.Facets {
			keys[group.Key] = struct{}{}
		}
	}
	for _, legacy := range []string{"style", "season", "angle", "environment", "lighting", "aesthetic"} {
		keys[legacy] = struct{}{}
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

func collectModalities(items []TemplateView) []FacetOption {
	counts := make(map[string]int)
	for _, item := range items {
		seen := make(map[string]bool)
		for _, v := range item.Variants {
			m := strings.TrimSpace(v.Modality)
			if m == "" || seen[m] {
				continue
			}
			seen[m] = true
			counts[m]++
		}
	}
	if len(counts) == 0 {
		return nil
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int {
		wa, wb := modalityOrder[a], modalityOrder[b]
		if wa != 0 && wb != 0 && wa != wb {
			return wa - wb
		}
		if wa != 0 && wb == 0 {
			return -1
		}
		if wa == 0 && wb != 0 {
			return 1
		}
		return strings.Compare(a, b)
	})
	out := make([]FacetOption, 0, len(keys))
	for _, k := range keys {
		labelKey := modalityLabelKeys[k]
		if labelKey == "" {
			out = append(out, FacetOption{ID: k, Label: humanizeFacetToken(k), Count: counts[k]})
		} else {
			out = append(out, FacetOption{ID: k, LabelKey: labelKey, Count: counts[k]})
		}
	}
	return out
}

func filterTemplatesWithoutModality(items []TemplateView, q QueryFilter) []TemplateView {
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

func filterByModality(items []TemplateView, rawModality string) []TemplateView {
	modality := strings.TrimSpace(rawModality)
	if modality == "" || strings.EqualFold(modality, "all") {
		return items
	}
	out := make([]TemplateView, 0, len(items))
	for _, item := range items {
		if slices.ContainsFunc(item.Variants, func(v VariantView) bool {
			return strings.EqualFold(v.Modality, modality)
		}) {
			out = append(out, item)
		}
	}
	return out
}

func matchesFacets(itemFacets, wanted map[string]string) bool {
	for key, val := range wanted {
		trimmed := strings.TrimSpace(val)
		if trimmed == "" || strings.EqualFold(trimmed, "all") {
			continue
		}
		if key == appCostumeBrowseWeightFacet || !strings.EqualFold(itemFacets[key], trimmed) {
			return false
		}
	}
	return true
}

func matchesSearchQuery(item TemplateView, query string) bool {
	if strings.Contains(strings.ToLower(item.ID), query) ||
		strings.Contains(strings.ToLower(item.TitleKey), query) ||
		strings.Contains(strings.ToLower(item.Title), query) ||
		strings.Contains(strings.ToLower(item.TitleZH), query) {
		return true
	}
	for _, tag := range item.Tags {
		if strings.Contains(strings.ToLower(tag), query) {
			return true
		}
	}
	for key, val := range item.Facets {
		if key != appCostumeBrowseWeightFacet && strings.Contains(strings.ToLower(val), query) {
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
