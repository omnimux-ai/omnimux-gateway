package referencetemplates

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/storage"
)

const (
	dynamicOverlayKey      = "dynamic-items.json"
	dynamicOverlayMaxBytes = 16 << 20
	dynamicOverlayMaxItems = 2000
)

var (
	dynamicOverlayMu sync.Mutex

	standardDynamicCategoryMeta = map[string]Category{
		string(SlotMakeup):    {ID: string(SlotMakeup), ZH: "妆容", EN: "Makeup"},
		string(SlotHair):      {ID: string(SlotHair), ZH: "发型", EN: "Hairstyle"},
		string(SlotAccessory): {ID: string(SlotAccessory), ZH: "配饰", EN: "Accessories"},
		string(SlotCostume):   {ID: string(SlotCostume), ZH: "服饰", EN: "Costume"},
		string(SlotScene):     {ID: string(SlotScene), ZH: "场景", EN: "Scene"},
		string(SlotFurniture): {ID: string(SlotFurniture), ZH: "道具", EN: "Props"},
	}
)

// DynamicCatalogOverlay holds incrementally ingested public assets merged on top
// of the immutable static release snapshot during projection.
type DynamicCatalogOverlay struct {
	Schema    int     `json:"schema"`
	UpdatedAt string  `json:"updated_at,omitempty"`
	Items     []Asset `json:"items"`
}

func isCatalogObjectNotFound(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, storage.ErrObjectNotFound) || errors.Is(err, os.ErrNotExist) {
		return true
	}
	var coded interface{ ErrorCode() string }
	if errors.As(err, &coded) {
		code := coded.ErrorCode()
		if code == "NoSuchKey" || code == "NotFound" {
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") || strings.Contains(err.Error(), "NoSuchKey")
}

// readDynamicOverlay reads asset-catalog/v1/dynamic-items.json. Missing or corrupt
// overlay documents fail isolated to an empty overlay so static catalog reads stay healthy.
func readDynamicOverlay(ctx context.Context, store storage.StorageDriver) (*DynamicCatalogOverlay, []byte, error) {
	if store == nil {
		return &DynamicCatalogOverlay{Schema: 1}, nil, nil
	}
	readCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	r, _, size, err := store.Get(readCtx, catalogPrefix+dynamicOverlayKey)
	if err != nil {
		if isCatalogObjectNotFound(err) {
			return &DynamicCatalogOverlay{Schema: 1}, nil, nil
		}
		return nil, nil, err
	}
	defer r.Close()
	if size > dynamicOverlayMaxBytes {
		common.SysError(common.LogText("asset catalog dynamic overlay exceeds size limit"))
		return &DynamicCatalogOverlay{Schema: 1}, nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r, dynamicOverlayMaxBytes+1))
	if err != nil || int64(len(raw)) > dynamicOverlayMaxBytes {
		common.SysError(common.LogText("asset catalog dynamic overlay read failed or oversized"))
		return &DynamicCatalogOverlay{Schema: 1}, nil, nil
	}
	var overlay DynamicCatalogOverlay
	if err := common.Unmarshal(raw, &overlay); err != nil || overlay.Schema != 1 {
		common.SysError(common.LogText("asset catalog dynamic overlay is invalid; ignoring"))
		return &DynamicCatalogOverlay{Schema: 1}, nil, nil
	}
	return &overlay, raw, nil
}

// readDynamicOverlayStrict reads the existing overlay for writes, returning an error
// on transient storage failures so upserts never overwrite live items with an empty list.
func readDynamicOverlayStrict(ctx context.Context, store storage.StorageDriver) (*DynamicCatalogOverlay, error) {
	r, _, size, err := store.Get(ctx, catalogPrefix+dynamicOverlayKey)
	if err != nil {
		if isCatalogObjectNotFound(err) {
			return &DynamicCatalogOverlay{Schema: 1, Items: []Asset{}}, nil
		}
		return nil, err
	}
	defer r.Close()
	if size > dynamicOverlayMaxBytes {
		return nil, errors.New("dynamic catalog overlay exceeds size limit")
	}
	raw, err := io.ReadAll(io.LimitReader(r, dynamicOverlayMaxBytes+1))
	if err != nil || int64(len(raw)) > dynamicOverlayMaxBytes {
		return nil, errors.New("dynamic catalog overlay read failed or exceeds size limit")
	}
	var overlay DynamicCatalogOverlay
	if err := common.Unmarshal(raw, &overlay); err != nil || overlay.Schema != 1 {
		return nil, errors.New("dynamic catalog overlay is corrupt")
	}
	if overlay.Items == nil {
		overlay.Items = []Asset{}
	}
	return &overlay, nil
}

// RefreshCatalog forces an immediate in-process reload of the managed catalog
// (including dynamic-items.json). It is a no-op when ASSET_CATALOG_ENABLED is false.
func RefreshCatalog(ctx context.Context) error {
	if !envBool("ASSET_CATALOG_ENABLED") {
		return nil
	}
	return activeDirectory.refresh(ctx)
}

// CatalogMediaPublicURL returns a trusted HTTPS URL under /asset-catalog/ for objectKey
// when driver publishes public URLs matching configured catalogMediaPrefixes().
func CatalogMediaPublicURL(driver storage.StorageDriver, objectKey string) (string, bool) {
	if driver == nil {
		return "", false
	}
	cleanKey := strings.TrimPrefix(strings.TrimSpace(objectKey), "/")
	if !strings.HasPrefix(cleanKey, catalogPrefix) {
		return "", false
	}
	origins := catalogMediaPrefixes()
	candidate := strings.TrimSpace(driver.GetPublicURL(cleanKey))
	if candidate != "" && allowedLocation(candidate, origins) {
		return candidate, true
	}
	// Fall back to canonical CDN base when driver uses the shared template host.
	baseURL, err := url.Parse(activeCDNBase())
	if err != nil || baseURL.Scheme != "https" || baseURL.Host == "" {
		return "", false
	}
	fallback := strings.TrimRight(baseURL.String(), "/") + "/" + cleanKey
	if allowedLocation(fallback, origins) {
		return fallback, true
	}
	return "", false
}

// UpsertDynamicAssets validates and prepends newly extracted assets into
// asset-catalog/v1/dynamic-items.json, then triggers an immediate in-process refresh.
func UpsertDynamicAssets(ctx context.Context, driver storage.StorageDriver, incoming []Asset) error {
	if driver == nil {
		return errors.New("storage driver is required")
	}
	if len(incoming) == 0 {
		return nil
	}
	seed, err := loadSeedCatalog()
	if err != nil {
		return err
	}
	origins := catalogMediaPrefixes()
	for i := range incoming {
		if !incoming[i].valid(seed, origins) {
			return fmt.Errorf("dynamic asset %q failed validation", incoming[i].ID)
		}
	}

	dynamicOverlayMu.Lock()
	defer dynamicOverlayMu.Unlock()

	existing, err := readDynamicOverlayStrict(ctx, driver)
	if err != nil {
		return err
	}
	incomingIDs := make(map[string]struct{}, len(incoming))
	merged := make([]Asset, 0, min(dynamicOverlayMaxItems, len(incoming)+len(existing.Items)))
	for _, item := range incoming {
		if _, dup := incomingIDs[item.ID]; dup {
			continue
		}
		incomingIDs[item.ID] = struct{}{}
		merged = append(merged, item)
	}
	for _, item := range existing.Items {
		if len(merged) >= dynamicOverlayMaxItems {
			break
		}
		if _, overwritten := incomingIDs[item.ID]; overwritten {
			continue
		}
		merged = append(merged, item)
	}

	updated := DynamicCatalogOverlay{
		Schema:    1,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Items:     merged,
	}
	encoded, err := common.Marshal(updated)
	if err != nil {
		return err
	}
	if len(encoded) > dynamicOverlayMaxBytes {
		return errors.New("dynamic catalog overlay exceeds size limit after upsert")
	}
	if _, err := driver.Upload(ctx, catalogPrefix+dynamicOverlayKey, encoded, "application/json"); err != nil {
		return err
	}
	if envBool("ASSET_CATALOG_ENABLED") {
		activeDirectory.mu.Lock()
		activeDirectory.nextAttempt = time.Time{}
		activeDirectory.mu.Unlock()
		if err := activeDirectory.refresh(ctx); err != nil {
			common.SysError(common.LogText("Asset catalog refresh after dynamic upsert failed: %s", err.Error()))
		}
	}
	return nil
}

// mergeDynamicItems validates and prepends dynamic overlay items onto c before indexing.
// Returns the merged dynamic ID+revision digest fragment when at least one item was merged.
func mergeDynamicItems(c *AssetCatalog, seed *loadedCatalog, origins map[string]bool, revoked map[string]bool, dynamic *DynamicCatalogOverlay) string {
	if dynamic == nil || len(dynamic.Items) == 0 {
		return ""
	}
	baseIDs := make(map[string]bool, len(c.Items))
	for i := range c.Items {
		baseIDs[c.Items[i].ID] = true
		for _, alias := range c.Items[i].Aliases {
			baseIDs[alias] = true
		}
	}
	catSubcats := make(map[string]map[string]bool, len(c.Categories))
	for _, cat := range c.Categories {
		subs := map[string]bool{"": true}
		for _, sub := range cat.SubCategories {
			subs[sub.ID] = true
		}
		catSubcats[cat.ID] = subs
	}
	categoriesCloned := false
	seenDynamic := make(map[string]bool, len(dynamic.Items))
	prepended := make([]Asset, 0, len(dynamic.Items))
	digestParts := make([]string, 0, len(dynamic.Items))
	for i := range dynamic.Items {
		a := dynamic.Items[i]
		if revoked[a.ID] || baseIDs[a.ID] || seenDynamic[a.ID] || c.sharesWithdrawnMedia(&a) {
			continue
		}
		if slices.ContainsFunc(a.Aliases, func(alias string) bool { return baseIDs[alias] || seenDynamic[alias] || revoked[alias] }) {
			continue
		}
		if a.Market == "" {
			a.Market = MarketNonCN
		}
		if !a.valid(seed, origins) {
			common.SysError(common.LogText("Skipping invalid dynamic catalog item: %s", a.ID))
			continue
		}
		subs, hasCat := catSubcats[a.Category]
		if !hasCat {
			meta, ok := standardDynamicCategoryMeta[a.Category]
			if !ok {
				continue
			}
			if !categoriesCloned {
				c.Categories = slices.Clone(c.Categories)
				categoriesCloned = true
			}
			c.Categories = append(c.Categories, meta)
			subs = map[string]bool{"": true}
			catSubcats[a.Category] = subs
		}
		if !subs[a.SubCategory] {
			a.SubCategory = ""
		}
		if len(a.SubCategories) > 0 {
			filtered := make([]string, 0, len(a.SubCategories))
			for _, sub := range a.SubCategories {
				if subs[sub] {
					filtered = append(filtered, sub)
				}
			}
			a.SubCategories = filtered
		}
		seenDynamic[a.ID] = true
		for _, alias := range a.Aliases {
			seenDynamic[alias] = true
		}
		prepended = append(prepended, a)
		digestParts = append(digestParts, a.ID+"@"+a.Revision)
	}
	if len(prepended) == 0 {
		return ""
	}
	c.Items = append(prepended, c.Items...)
	sum := sha256.Sum256([]byte(strings.Join(digestParts, "|")))
	return fmt.Sprintf("dyn:%x", sum[:8])
}
