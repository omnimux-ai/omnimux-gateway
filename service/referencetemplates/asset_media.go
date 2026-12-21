package referencetemplates

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
)

// Use the same identity for validation, withdrawal and cold-start checks.
// Normalize only the origin and untrusted URL suffixes, preserving path case.
func mediaLocator(u url.URL) string {
	u.RawQuery, u.Fragment, u.ForceQuery = "", "", false
	u.Host = strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(u.Host), ":443"), ".")
	u.RawPath = ""
	if u.Path != "" {
		u.Path = path.Clean(u.Path)
	}
	return u.String()
}

func allowedLocation(raw string, origins map[string]bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(u.Path, "\\\x00") || path.Clean(u.Path) != u.Path || u.Path == "/" {
		return false
	}
	locator := mediaLocator(*u)
	for origin := range origins {
		if strings.HasPrefix(locator, origin+"/") {
			return true
		}
	}
	return false
}

// A public snapshot must not pass through arbitrary source metadata.
func (a Asset) validMetadata(origins map[string]bool) bool {
	for key, value := range a.Meta {
		switch key {
		case "prompt_text", "voice_type", "voice_name", "language", "voice_category", "resource_id", "section", "license":
			if _, ok := value.(string); !ok {
				return false
			}
		case "source_cover_url", "source_media_url":
			raw, ok := value.(string)
			if !ok || !allowedLocation(raw, origins) {
				return false
			}
		case "playable":
			if _, ok := value.(bool); !ok {
				return false
			}
		case "duration", "bytes":
			switch value.(type) {
			case string, float64:
			default:
				return false
			}
		case "dims":
			dims, ok := value.(map[string]any)
			if !ok {
				return false
			}
			for k, v := range dims {
				if _, ok := v.(string); !ok || !slices.Contains([]string{"type", "region", "gender", "age", "figure", "name", "industry", "scene", "pose", "outfit"}, k) {
					return false
				}
			}
		case "preview":
			preview, ok := value.(map[string]any)
			if !ok || !a.validVoicePreview(preview, origins) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (a Asset) validVoicePreview(meta map[string]any, origins map[string]bool) bool {
	if meta["purpose"] != "official-voice-preview" || a.Category != "audio" || a.Meta["source_media_url"] != nil {
		return false
	}
	for _, u := range a.Usages {
		if u != "preview" && u != "browse" {
			return false
		}
	}
	if meta["state"] == "unverified" {
		return a.MediaType == "other" && len(meta) == 2 && a.CoverURL == "" && a.MediaURL == "" && len(a.Variants) == 0 && a.Meta["playable"] != true
	}
	if a.MediaType != "audio" || meta["state"] != "verified-file" || a.MediaURL == "" || meta["primary_url"] != a.MediaURL || len(a.Variants) != 1 || a.Variants[0].URL != a.MediaURL {
		return false
	}
	if len(meta) == 3 {
		return true
	}
	candidates, ok := meta["candidates"].([]any)
	if !ok || len(meta) != 4 {
		return false
	}
	for _, candidate := range candidates {
		if raw, ok := candidate.(string); !ok || !allowedLocation(raw, origins) {
			return false
		}
	}
	return true
}

func (a Asset) valid(seed *loadedCatalog, origins map[string]bool) bool {
	if a.Market != MarketCN && a.Market != MarketNonCN {
		return false
	}
	if !safeTokenPattern.MatchString(a.ID) || !safeTokenPattern.MatchString(a.Revision) || !safeTokenPattern.MatchString(a.Category) || len(a.Surfaces) == 0 || !slices.Contains([]string{"image", "video", "audio", "other"}, a.MediaType) {
		return false
	}
	for _, alias := range a.Aliases {
		if !safeTokenPattern.MatchString(alias) {
			return false
		}
	}
	for _, surface := range a.Surfaces {
		if !slices.Contains([]string{"web", "app", "cli", "desktop"}, surface) {
			return false
		}
	}
	if !a.validMetadata(origins) || len(a.Usages) == 0 {
		return false
	}
	if a.Safety == "legacy-desktop" || a.Origin == "legacy-desktop" {
		if a.Safety != "legacy-desktop" || a.Origin != "legacy-desktop" || !slices.Equal(a.Surfaces, []string{"desktop"}) {
			return false
		}
	} else if a.Safety != "sfw" {
		return false
	}
	creative := false
	legacySlot := false
	for _, usage := range a.Usages {
		if ValidSlot(Slot(usage)) {
			legacySlot = true
			creative = true
		} else if usage == "hair" {
			creative = true
		} else if !slices.Contains([]string{"preview", "save", "share", "download", "browse"}, usage) {
			return false
		}
	}
	if legacySlot && (a.Visible("web") || a.Visible("cli")) && (!ValidSlot(a.Slot) || !slices.Contains(a.Usages, string(a.Slot))) {
		return false
	}
	if creative && (a.MediaType != "image" || a.Safety != "sfw" || len(a.Variants) == 0) {
		return false
	}
	seen := map[string]bool{}
	local := map[string]bool{}
	for _, v := range a.Variants {
		if !safeTokenPattern.MatchString(v.Key) || seen[v.Key] || v.SHA256 != "" && !digestPattern.MatchString(v.SHA256) {
			return false
		}
		seen[v.Key] = true
		if strings.HasPrefix(v.URL, "/") {
			// Embedded permalinks are served exclusively by the legacy Web
			// template handler. Client-exclusive media needs its own CDN URL.
			if !a.Visible("web") || !ValidSlot(a.Slot) || !slices.Contains(a.Usages, string(a.Slot)) {
				return false
			}
			original, found := seed.byID[a.ID].variants[v.Key]
			if !found || original.view.URL != v.URL || original.cdnURL != "" || v.SHA256 != "" && original.contentDigest != v.SHA256 {
				return false
			}
			local[v.URL] = true
		} else if !allowedLocation(v.URL, origins) {
			return false
		}
		if creative {
			if v.Width < 1 || v.Height < 1 || v.Width > maxTemplateDimension || v.Height > maxTemplateDimension {
				return false
			}
			if !local[v.URL] {
				parsed, _ := url.Parse(v.URL)
				if !slices.Contains([]string{".jpg", ".jpeg", ".png", ".webp"}, strings.ToLower(path.Ext(parsed.Path))) {
					return false
				}
			}
		}
	}
	if len(a.Variants) > 0 && !seen[a.DefaultVariant] {
		return false
	}
	for _, raw := range []string{a.ThumbURL, a.MediaURL, a.CoverURL} {
		if raw != "" && !local[raw] && !allowedLocation(raw, origins) {
			return false
		}
	}
	return true
}

// Only approved creative references enter the legacy template trust index.
// A listing, poster, ordinary video or voice preview is never enough.
func (c *AssetCatalog) addTemplate(a Asset, seed *loadedCatalog, current bool, identities map[string]string) error {
	if !a.Visible("web") && !a.Visible("cli") {
		return nil
	}
	if !ValidSlot(a.Slot) || !slices.Contains(a.Usages, string(a.Slot)) {
		return nil
	}
	// Only previously published embedded paths retain their exact bytes.
	// A later move to an App-only CDN must not break an App's old pin or
	// expose the new rendition through the legacy Web metadata endpoint.
	if !current {
		for _, v := range a.Variants {
			if strings.HasPrefix(v.URL, "/") {
				if c.legacy.permalinks == nil {
					c.legacy.permalinks = make(map[templateRefKey]variantRecord)
				}
				c.legacy.permalinks[templateRefKey{id: a.ID, variant: v.Key}] = seed.byID[a.ID].variants[v.Key]
			}
		}
	}
	if now := c.current[a.ID]; now != nil && (!slices.Contains(now.Usages, string(a.Slot)) || !now.Visible("web") && !now.Visible("cli")) {
		return nil
	}
	cat := c.legacy
	entry, existing := cat.byID[a.ID]
	web := a.Visible("web")
	if now := c.current[a.ID]; now != nil {
		web = web && now.Visible("web")
	}
	if !existing {
		entry = loadedTemplate{view: a.TemplateView, variants: make(map[string]variantRecord), hideFromWeb: !web}
	}
	for _, v := range a.Variants {
		rec := seed.byID[a.ID].variants[v.Key]
		if !strings.HasPrefix(v.URL, "/") {
			rec = variantRecord{view: v, cdnURL: v.URL, etag: fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(v.URL)))}
			ref := templateRefKey{id: a.ID, variant: v.Key}
			if old, found := cat.byURL[v.URL]; found && old != ref {
				if current || v.Key != old.variant || identities[a.ID] == "" || identities[a.ID] != identities[old.id] {
					return errInvalidRelease
				}
			} else {
				cat.byURL[v.URL] = ref
			}
		}
		// Historical embedded permalinks and queued sentinels must keep reading
		// their original bytes even after a newer revision moved to a CDN.
		if _, found := entry.variants[v.Key]; !found || rec.cdnURL == "" {
			rec.hideFromWeb = !web
			entry.variants[v.Key] = rec
		}
	}
	cat.byID[a.ID] = entry
	for _, alias := range a.Aliases {
		if _, found := cat.byID[alias]; !found {
			cat.byID[alias] = entry
		}
	}
	if current && a.Visible("web") {
		cat.ordered = append(cat.ordered, a.TemplateView)
		cat.slotCounts[a.Slot]++
	}
	return nil
}

func (c *AssetCatalog) indexCreativeMedia(a *Asset) {
	if !slices.ContainsFunc(a.Usages, func(usage string) bool {
		return ValidSlot(Slot(usage)) || usage == "hair"
	}) {
		return
	}
	if c.creativeMedia == nil {
		c.creativeMedia = make(map[string]struct{})
	}
	add := func(raw string) {
		if u, err := url.Parse(raw); err == nil && u.Scheme == "https" && u.Host != "" {
			c.creativeMedia[mediaLocator(*u)] = struct{}{}
		}
	}
	for _, v := range a.Variants {
		add(v.URL)
	}
	for _, raw := range []string{a.ThumbURL, a.CoverURL, a.MediaURL} {
		add(raw)
	}
}

// IsCatalogTemplateAssetURL recognizes public template media across surfaces for
// input restrictions. Callers must still resolve a pin to grant catalog trust.
func IsCatalogTemplateAssetURL(ctx context.Context, raw string) bool {
	if _, _, ok := ParseTemplateReferenceURL(raw); ok {
		return true
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	// Clients resolve relative template paths against the gateway origin.
	// A path match can exclude a subject image, never establish trust.
	if err == nil {
		if _, _, ok := ParseTemplateReferenceURL(path.Clean(u.Path)); ok {
			return true
		}
	}
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return false
	}
	c, err := CurrentCatalog(ctx)
	if err != nil {
		return false
	}
	_, ok := c.creativeMedia[mediaLocator(*u)]
	return ok
}

// CheckAssetURL prevents withdrawn public references from falling through to
// normal user-upload handling. Managed catalogs without a valid initial release
// cannot vouch for any template reference.
func CheckAssetURL(ctx context.Context, raw string) error {
	if !envBool("ASSET_CATALOG_ENABLED") {
		return nil
	}
	// Only a denial is inferred from an absolute path. Never trust an
	// unrecognized host as a source of embedded templates.
	u, parseErr := url.Parse(strings.TrimSpace(raw))
	if parseErr != nil {
		return errTemplateNotFound
	}
	locator := mediaLocator(*u)
	c := activeDirectory.snapshot.Load()
	id, _, template := ParseTemplateReferenceURL(path.Clean(u.Path))
	if c == nil {
		// The private upload host can also serve public templates. Keep its
		// ordinary file paths independent when the catalog cannot cold-start.
		managed := template || strings.HasPrefix(u.Path, "/reference-templates/") || strings.HasPrefix(u.Path, "/asset-catalog/")
		for prefix := range catalogMediaPrefixes() {
			if strings.HasPrefix(locator, prefix+"/") {
				managed = true
				break
			}
		}
		if !managed {
			return nil
		}
		var err error
		c, err = CurrentCatalog(ctx)
		if err != nil {
			return err
		}
	}
	if template && c.revoked[id] {
		return errTemplateNotFound
	}
	if c.withheld[locator] {
		return errTemplateNotFound
	}
	return nil
}
