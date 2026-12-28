package referencetemplates

import (
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/service/influencer"
)

const (
	StylingQuickPicksLimit          = 8
	StylingQuickPicksPersonalCap    = 2
	StylingQuickPicksGlobalUserCap  = 3
	StylingQuickPicksGlobalMinUsers = 2
	StylingQuickPicksGlobalMinScore = 3.0
	StylingQuickPicksRecentBoost    = 7 * 24 * time.Hour
	StylingQuickPicksLookbackWindow = 30 * 24 * time.Hour
	smartphoneCandidBuiltInOptionID = "smartphone_candid"
)

// StylingQuickPickSlots enumerates all styling categories backed by the 3x3 quick-pick grid.
var StylingQuickPickSlots = []Slot{
	SlotPose,
	SlotCostume,
	SlotScene,
	SlotStyle,
	SlotLighting,
	SlotHair,
	SlotAccessory,
	SlotFurniture,
	SlotAnimal,
}

// StylingQuickPick represents one card inside a styling category's 8-card quick-pick tray.
type StylingQuickPick struct {
	Kind       string `json:"kind"` // "template" | "option"
	Slot       string `json:"slot"`
	ID         string `json:"id"`
	Source     string `json:"source"` // "personal" | "popular" | "curated" | "catalog"
	Title      string `json:"title"`
	TitleZH    string `json:"title_zh,omitempty"`
	TitleKey   string `json:"title_key,omitempty"`
	ThumbURL   string `json:"thumb_url"`
	URL        string `json:"url"`
	Revision   string `json:"revision,omitempty"`
	Variant    string `json:"variant,omitempty"`
	PromptOnly bool   `json:"prompt_only,omitempty"`
	OptionID   string `json:"option_id,omitempty"`
}

// StylingQuickPickEvent records one submitted styling reference use.
type StylingQuickPickEvent struct {
	UserID    int
	Slot      string
	ItemID    string
	CreatedAt time.Time
}

// StylingQuickPickSnapshot is the per-surface response returned to the workbench.
type StylingQuickPickSnapshot struct {
	CatalogVersion string                        `json:"catalog_version"`
	Limit          int                           `json:"limit"`
	Slots          map[string][]StylingQuickPick `json:"slots"`
}

var curatedQuickPickIDs = map[Slot][]string{
	SlotStyle: {
		"style-art-jp-oxygen-daylight",
		"style-art-haute-editorial",
		"style-art-film-35mm-warm",
		"style-art-kr-dewy-soft",
		"style-art-hk-90s-night",
		"style-art-jp-translucent-cel",
		"style-art-new-chinese-ink",
		smartphoneCandidBuiltInOptionID,
		"style-art-3d-blindbox-figurine",
		"style-art-quiet-luxury-muted",
		"style-art-ccd-direct-flash",
		"style-art-cn-anime-refined",
		"style-art-transparent-watercolor",
		"style-art-jp-clean-film",
	},
	SlotLighting: {
		"shisei-light-l035",
		"shisei-light-l036",
		"shisei-light-l038",
		"shisei-light-l013",
		"shisei-light-l002",
		"shisei-light-l016",
		"shisei-light-l024",
		"shisei-light-l048",
		"shisei-light-l050",
		"shisei-light-l051",
		"shisei-light-l015",
		"shisei-light-l037",
	},
	SlotScene: {
		"shisei-scene-e008",
		"shisei-scene-e017",
		"scene-city-001be78b97c4",
		"scene-indoor-000df0975b21",
		"scene-nature-006549c57ed6",
		"scene-travel-002f73baaeff",
		"scene-leisure-00657999fce5",
		"scene-workplace-000ef345fcea",
		"scene-city-00bfffa8c92a",
		"scene-indoor-003b96b89fb8",
		"scene-nature-00a3c03f261b",
		"scene-leisure-00fdd89cb131",
	},
	SlotPose: {
		"pose-stand-front",
		"pose-stand-three-quarter",
		"pose-sit-relaxed",
		"pose-editorial-walk",
		"shisei-pose-p015",
		"shisei-pose-p001",
		"shisei-pose-p007",
		"shisei-pose-p031",
		"shisei-pose-p058",
		"shisei-pose-p002",
		"shisei-pose-p033",
		"shisei-pose-p060",
	},
	SlotCostume: {
		"costume-smart-trench",
		"costume-summer-linen",
		"costume-new-chinese",
		"costume-evening-blazer",
		"shisei-costume-c001",
		"shisei-costume-c002",
	},
	SlotHair: {
		"hair-butterfly-layers",
		"hair-hime-cut",
		"hair-clavicle-layered",
		"hair-french-lazy-perm",
		"hair-vintage-wool-curls",
	},
	SlotAccessory: {
		"accessory-metal-sunglasses",
		"accessory-silk-scarf",
		"shisei-acc-c407",
		"shisei-acc-c445",
		"shisei-acc-c405",
		"shisei-acc-c447",
		"shisei-acc-c406",
		"shisei-acc-c446",
	},
	SlotFurniture: {
		"shisei-furn-f024",
		"shisei-furn-f003",
		"shisei-furn-f017",
		"prop-iced-latte",
		"prop-vintage-film-camera",
		"shisei-furn-f001",
		"shisei-furn-f026",
		"prop-ceramic-coffee-cup",
		"shisei-furn-f036",
		"prop-iced-americano",
	},
	SlotAnimal: {
		"shisei-animal-a001",
		"shisei-animal-a004",
		"shisei-animal-a007",
		"shisei-animal-a008",
		"shisei-animal-a002",
		"shisei-animal-a005",
		"shisei-animal-a010",
		"shisei-animal-a003",
		"shisei-animal-a006",
	},
}

// NormalizeQuickPickSlot maps legacy lighting references stored under slot "style"
// back onto the independent "lighting" slot.
func NormalizeQuickPickSlot(slot, itemID string) string {
	cleanSlot := strings.TrimSpace(slot)
	cleanID := strings.TrimSpace(itemID)
	if cleanSlot == string(SlotStyle) && strings.HasPrefix(cleanID, "shisei-light-") {
		return string(SlotLighting)
	}
	return cleanSlot
}

func eventRecencyWeight(createdAt, now time.Time) (float64, bool) {
	age := now.Sub(createdAt)
	if age > StylingQuickPicksLookbackWindow || age < -time.Hour {
		return 0, false
	}
	if age < 0 {
		age = 0
	}
	if age <= StylingQuickPicksRecentBoost {
		return 2.0, true
	}
	return 1.0, true
}

// RankPersonalQuickPicks scores one user's recent styling reference submissions.
func RankPersonalQuickPicks(events []StylingQuickPickEvent, now time.Time) map[string][]string {
	type agg struct {
		score    float64
		lastUsed time.Time
	}
	bySlot := make(map[string]map[string]*agg)
	for _, ev := range events {
		itemID := strings.TrimSpace(ev.ItemID)
		slot := NormalizeQuickPickSlot(ev.Slot, itemID)
		if slot == "" || itemID == "" {
			continue
		}
		weight, ok := eventRecencyWeight(ev.CreatedAt, now)
		if !ok {
			continue
		}
		slotMap := bySlot[slot]
		if slotMap == nil {
			slotMap = make(map[string]*agg)
			bySlot[slot] = slotMap
		}
		entry := slotMap[itemID]
		if entry == nil {
			entry = &agg{}
			slotMap[itemID] = entry
		}
		entry.score += weight
		if ev.CreatedAt.After(entry.lastUsed) {
			entry.lastUsed = ev.CreatedAt
		}
	}

	out := make(map[string][]string, len(bySlot))
	for slot, slotMap := range bySlot {
		ids := make([]string, 0, len(slotMap))
		for id := range slotMap {
			ids = append(ids, id)
		}
		slices.SortFunc(ids, func(a, b string) int {
			ea, eb := slotMap[a], slotMap[b]
			if ea.score != eb.score {
				if ea.score > eb.score {
					return -1
				}
				return 1
			}
			if !ea.lastUsed.Equal(eb.lastUsed) {
				if ea.lastUsed.After(eb.lastUsed) {
					return -1
				}
				return 1
			}
			return strings.Compare(a, b)
		})
		out[slot] = ids
	}
	return out
}

// RankGlobalQuickPicks scores site-wide styling reference submissions while capping
// each user's contribution and enforcing minimum distinct users and score.
func RankGlobalQuickPicks(events []StylingQuickPickEvent, now time.Time) map[string][]string {
	type userItemKey struct {
		userID int
		slot   string
		itemID string
	}
	type userOcc struct {
		weight    float64
		createdAt time.Time
	}
	perUser := make(map[userItemKey][]userOcc)
	for _, ev := range events {
		itemID := strings.TrimSpace(ev.ItemID)
		slot := NormalizeQuickPickSlot(ev.Slot, itemID)
		if ev.UserID <= 0 || slot == "" || itemID == "" {
			continue
		}
		weight, ok := eventRecencyWeight(ev.CreatedAt, now)
		if !ok {
			continue
		}
		key := userItemKey{userID: ev.UserID, slot: slot, itemID: itemID}
		perUser[key] = append(perUser[key], userOcc{weight: weight, createdAt: ev.CreatedAt})
	}

	type itemAgg struct {
		score         float64
		distinctUsers int
	}
	bySlot := make(map[string]map[string]*itemAgg)
	for key, occs := range perUser {
		// Take the user's highest-weight, newest events up to the per-user cap.
		slices.SortFunc(occs, func(a, b userOcc) int {
			if a.weight != b.weight {
				if a.weight > b.weight {
					return -1
				}
				return 1
			}
			if !a.createdAt.Equal(b.createdAt) {
				if a.createdAt.After(b.createdAt) {
					return -1
				}
				return 1
			}
			return 0
		})
		counted := min(len(occs), StylingQuickPicksGlobalUserCap)
		contribution := 0.0
		for i := range counted {
			contribution += occs[i].weight
		}
		slotMap := bySlot[key.slot]
		if slotMap == nil {
			slotMap = make(map[string]*itemAgg)
			bySlot[key.slot] = slotMap
		}
		agg := slotMap[key.itemID]
		if agg == nil {
			agg = &itemAgg{}
			slotMap[key.itemID] = agg
		}
		agg.score += contribution
		agg.distinctUsers++
	}

	out := make(map[string][]string, len(bySlot))
	for slot, slotMap := range bySlot {
		ids := make([]string, 0, len(slotMap))
		for id, agg := range slotMap {
			if agg.distinctUsers >= StylingQuickPicksGlobalMinUsers && agg.score >= StylingQuickPicksGlobalMinScore {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		slices.SortFunc(ids, func(a, b string) int {
			ea, eb := slotMap[a], slotMap[b]
			if ea.score != eb.score {
				if ea.score > eb.score {
					return -1
				}
				return 1
			}
			if ea.distinctUsers != eb.distinctUsers {
				return eb.distinctUsers - ea.distinctUsers
			}
			return strings.Compare(a, b)
		})
		out[slot] = ids
	}
	return out
}

func resolveQuickPickVariant(asset *Asset) (variantKey, url string) {
	if asset.DefaultVariant != "" {
		if v, ok := asset.variant(asset.DefaultVariant); ok && strings.TrimSpace(v.URL) != "" {
			return v.Key, strings.TrimSpace(v.URL)
		}
	}
	for _, v := range asset.Variants {
		if strings.TrimSpace(v.URL) != "" {
			return v.Key, strings.TrimSpace(v.URL)
		}
	}
	return "", ""
}

func assetMatchesQuickPickSlot(asset *Asset, slot Slot, hasExplicitLighting, hasArtStyles bool) bool {
	if asset == nil || asset.MediaType != "image" {
		return false
	}
	switch slot {
	case SlotLighting:
		return slices.Contains(asset.Usages, string(SlotLighting)) ||
			(!hasExplicitLighting && slices.Contains(asset.Usages, string(SlotStyle)) && strings.EqualFold(asset.Facets["style_kind"], "lighting"))
	case SlotStyle:
		if !slices.Contains(asset.Usages, string(SlotStyle)) {
			return false
		}
		if asset.Slot == SlotLighting || (hasArtStyles && strings.EqualFold(asset.Facets["style_kind"], "lighting")) {
			return false
		}
		return true
	default:
		return slices.Contains(asset.Usages, string(slot))
	}
}

// BuildStylingQuickPicks assembles up to limit visible, deduplicated quick-pick cards per slot
// using personal favorites (capped at 2), global popularity, curated fallback, and subcategory round-robin.
func BuildStylingQuickPicks(view *SurfaceIndex, personal, global map[string][]string, limit int) StylingQuickPickSnapshot {
	if limit <= 0 {
		limit = StylingQuickPicksLimit
	}
	snapshot := StylingQuickPickSnapshot{
		Limit: limit,
		Slots: make(map[string][]StylingQuickPick, len(StylingQuickPickSlots)),
	}
	if view == nil {
		return snapshot
	}
	snapshot.CatalogVersion = view.Version

	hasExplicitLighting := view.SlotCounts[SlotLighting] > 0
	hasArtStyles := slices.ContainsFunc(view.Items, func(a *Asset) bool {
		return a.Slot == SlotStyle && !strings.EqualFold(a.Facets["style_kind"], "lighting") && slices.Contains(a.Usages, string(SlotStyle))
	})

	for _, slot := range StylingQuickPickSlots {
		slotKey := string(slot)
		candidates := make(map[string]StylingQuickPick)
		bySubcategory := make(map[string][]string)

		for _, asset := range view.Items {
			if !assetMatchesQuickPickSlot(asset, slot, hasExplicitLighting, hasArtStyles) {
				continue
			}
			variantKey, assetURL := resolveQuickPickVariant(asset)
			if assetURL == "" {
				continue
			}
			thumbURL := strings.TrimSpace(asset.ThumbURL)
			if thumbURL == "" {
				thumbURL = assetURL
			}
			promptOnly := slot == SlotStyle &&
				strings.EqualFold(asset.Facets["style_kind"], "art_style") &&
				strings.TrimSpace(asset.Description) != ""
			title := strings.TrimSpace(asset.Title)
			if title == "" {
				title = asset.ID
			}
			candidates[asset.ID] = StylingQuickPick{
				Kind:       "template",
				Slot:       slotKey,
				ID:         asset.ID,
				Title:      title,
				TitleZH:    strings.TrimSpace(asset.TitleZH),
				TitleKey:   strings.TrimSpace(asset.TitleKey),
				ThumbURL:   thumbURL,
				URL:        assetURL,
				Revision:   asset.Revision,
				Variant:    variantKey,
				PromptOnly: promptOnly,
			}
			subKey := strings.TrimSpace(asset.SubCategory)
			if subKey == "" {
				subKey = "other"
			}
			bySubcategory[subKey] = append(bySubcategory[subKey], asset.ID)
		}

		if slot == SlotStyle {
			if opt := influencer.StylingOptionByID("style", smartphoneCandidBuiltInOptionID); opt != nil && strings.TrimSpace(opt.ImageURL) != "" {
				candidates[smartphoneCandidBuiltInOptionID] = StylingQuickPick{
					Kind:     "option",
					Slot:     slotKey,
					ID:       smartphoneCandidBuiltInOptionID,
					Title:    opt.LabelEN,
					TitleKey: opt.LabelEN,
					ThumbURL: opt.ImageURL,
					URL:      opt.ImageURL,
					OptionID: smartphoneCandidBuiltInOptionID,
				}
			}
		}

		picked := make([]StylingQuickPick, 0, limit)
		seen := make(map[string]struct{}, limit)
		appendIfValid := func(id, source string) bool {
			if len(picked) >= limit {
				return false
			}
			if _, dup := seen[id]; dup {
				return false
			}
			cand, ok := candidates[id]
			if !ok {
				return false
			}
			cand.Source = source
			picked = append(picked, cand)
			seen[id] = struct{}{}
			return true
		}

		personalAdded := 0
		for _, id := range personal[slotKey] {
			if personalAdded >= StylingQuickPicksPersonalCap || len(picked) >= limit {
				break
			}
			if appendIfValid(id, "personal") {
				personalAdded++
			}
		}
		for _, id := range global[slotKey] {
			if len(picked) >= limit {
				break
			}
			appendIfValid(id, "popular")
		}
		for _, id := range curatedQuickPickIDs[slot] {
			if len(picked) >= limit {
				break
			}
			appendIfValid(id, "curated")
		}

		if len(picked) < limit && len(bySubcategory) > 0 {
			subKeys := make([]string, 0, len(bySubcategory))
			for k := range bySubcategory {
				subKeys = append(subKeys, k)
			}
			slices.Sort(subKeys)
			for _, k := range subKeys {
				slices.Sort(bySubcategory[k])
			}
			for round := 0; len(picked) < limit; round++ {
				progressed := false
				for _, k := range subKeys {
					list := bySubcategory[k]
					if round >= len(list) {
						continue
					}
					progressed = true
					appendIfValid(list[round], "catalog")
					if len(picked) >= limit {
						break
					}
				}
				if !progressed {
					break
				}
			}
		}

		snapshot.Slots[slotKey] = picked
	}
	return snapshot
}
