package referencetemplates

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/storage"
)

// fork: only deployments opting into managed snapshots read object storage.
// The legacy local/embedded package is still a standalone catalog.
const catalogPrefix = "asset-catalog/v1/"

var (
	errInvalidRelease = errors.New("invalid asset catalog release")
	digestPattern     = regexp.MustCompile("^[a-f0-9]{64}$")
	activeDirectory   directory
)

type pointer struct {
	Version string   `json:"version"`
	History []string `json:"history"`
	Revoked []string `json:"revoked"`
}

type directory struct {
	mu          sync.Mutex
	snapshot    atomic.Pointer[AssetCatalog]
	digest      [32]byte
	source      *releaseData
	withdrawals []string
	sources     []string
	nextAttempt time.Time
}

func (d *directory) reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.snapshot.Store(nil)
	d.digest = [32]byte{}
	d.source = nil
	d.withdrawals = nil
	d.sources = nil
	d.nextAttempt = time.Time{}
}

// CurrentCatalog never exposes a partially loaded release. If managed mode
// starts without a valid release, fail closed rather than resurrecting seeds.
func CurrentCatalog(ctx context.Context) (*AssetCatalog, error) {
	if !envBool("ASSET_CATALOG_ENABLED") {
		pack, err := loadSeedCatalog()
		if err != nil {
			return nil, err
		}
		pack.seedOnce.Do(func() { pack.seed = seedCatalog(pack) })
		return pack.seed, nil
	}
	if snap := activeDirectory.snapshot.Load(); snap != nil {
		return snap, nil
	}
	if err := activeDirectory.refresh(ctx); err != nil {
		return nil, err
	}
	return activeDirectory.snapshot.Load(), nil
}

func WatchCatalog(ctx context.Context) {
	if !envBool("ASSET_CATALOG_ENABLED") {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := activeDirectory.refresh(ctx); err != nil && ctx.Err() == nil {
			common.SysError(common.LogText("Asset catalog refresh failed: %s", err.Error()))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func readObject(ctx context.Context, store storage.StorageDriver, key string, limit int64) ([]byte, error) {
	r, _, size, err := store.Get(ctx, catalogPrefix+key)
	if err != nil {
		return nil, errors.New("asset catalog object unavailable")
	}
	defer r.Close()
	if size > limit {
		return nil, errInvalidRelease
	}
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, errInvalidRelease
	}
	return raw, nil
}

func (d *directory) refresh(ctx context.Context) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if time.Now().Before(d.nextAttempt) && d.snapshot.Load() == nil {
		return errInvalidRelease
	}
	d.nextAttempt = time.Now().Add(5 * time.Second)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	store := storage.GetStorageDriver()
	// Read the independent, cumulative withdrawal ledger before the release
	// pointer. Cold starts and replicas that skipped a release must also see it.
	ledger, err := readObject(ctx, store, "revocations.json", 1<<20)
	if err != nil {
		return err
	}
	var policy struct {
		Schema  int      `json:"schema"`
		Revoked []string `json:"revoked"`
		Sources []string `json:"sources"`
	}
	if common.Unmarshal(ledger, &policy) != nil || policy.Schema != 1 || policy.Revoked == nil ||
		len(policy.Sources) > 257 || (len(policy.Revoked) == 0) != (len(policy.Sources) == 0) {
		return errInvalidRelease
	}
	// A pointer restored independently of the ledger may omit the only
	// snapshot that links a revoked ID to an old alias or queued CDN URL.
	sources := make(map[string]bool, len(policy.Sources))
	for _, version := range policy.Sources {
		if !digestPattern.MatchString(version) || sources[version] {
			return errInvalidRelease
		}
		sources[version] = true
	}
	for _, version := range d.sources {
		if !sources[version] {
			return errInvalidRelease
		}
	}
	denied := make(map[string]bool, len(policy.Revoked))
	for _, id := range policy.Revoked {
		if !safeTokenPattern.MatchString(id) || denied[id] {
			return errInvalidRelease
		}
		denied[id] = true
	}
	for _, id := range d.withdrawals {
		if !denied[id] {
			return errInvalidRelease
		}
	}
	if len(policy.Revoked) > len(d.withdrawals) && d.source != nil {
		// Reproject the last good release without storage I/O, even when
		// the new pointer is missing or its referenced snapshot is corrupt.
		restricted, err := d.source.project(policy.Revoked)
		if err != nil {
			return err
		}
		d.snapshot.Store(restricted)
	}
	d.withdrawals = policy.Revoked
	d.sources = policy.Sources
	raw, err := readObject(ctx, store, "active.json", 1<<20)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(append(raw, ledger...))
	if digest == d.digest {
		return nil
	}
	var p pointer
	if common.Unmarshal(raw, &p) != nil || !digestPattern.MatchString(p.Version) || len(p.History) > 256 {
		return errInvalidRelease
	}
	for _, id := range p.Revoked {
		if !denied[id] {
			return errInvalidRelease
		}
	}
	seed, err := loadSeedCatalog()
	if err != nil {
		return err
	}
	source, err := loadRelease(ctx, store, p, policy.Sources, seed)
	if err != nil {
		return err
	}
	c, err := source.project(policy.Revoked)
	if err != nil {
		return err
	}
	d.source = source
	d.digest = digest
	d.snapshot.Store(c)
	return nil
}

type releaseData struct {
	listing    AssetCatalog
	seed       *loadedCatalog
	historical []*Asset
	denyOnly   []*Asset
	aliases    map[string][]string
}

func loadRelease(ctx context.Context, store storage.StorageDriver, p pointer, sources []string, seed *loadedCatalog) (*releaseData, error) {
	origins := map[string]bool{activeCDNBase(): true}
	for s := range strings.SplitSeq(os.Getenv("ASSET_CATALOG_MEDIA_ORIGINS"), ",") {
		if s = strings.TrimRight(strings.TrimSpace(s), "/"); s != "" {
			origins[s] = true
		}
	}
	data := &releaseData{listing: AssetCatalog{Schema: 1, Version: p.Version}, seed: seed}
	c := &data.listing
	seen := map[string]bool{}
	var historical []*Asset
	retained := make(map[assetRevision]*Asset)
	aliases := make(map[string][]string)
	// Active first, then newest historical references. Retain only distinct
	// revisions; old listings and collection membership are never returned.
	versions := append([]string{p.Version}, p.History...)
	for _, version := range sources {
		if !slices.Contains(versions, version) {
			versions = append(versions, version)
		}
	}
	if len(versions) > 257 {
		return nil, errInvalidRelease
	}
	for n, version := range versions {
		if !digestPattern.MatchString(version) || seen[version] {
			return nil, errInvalidRelease
		}
		seen[version] = true
		body, err := readObject(ctx, store, "releases/"+version+".json", 64<<20)
		if err != nil {
			return nil, err
		}
		var snap AssetCatalog
		if fmt.Sprintf("%x", sha256.Sum256(body)) != version || common.Unmarshal(body, &snap) != nil || snap.Schema != 1 || snap.Items == nil {
			return nil, errInvalidRelease
		}
		if n == 0 {
			c.Categories = snap.Categories
			c.Collections = snap.Collections
			c.Presets = snap.Presets
			c.Items = make([]Asset, 0, len(snap.Items))
		}
		subcategories := make(map[string]map[string]bool)
		for _, cat := range snap.Categories {
			if !safeTokenPattern.MatchString(cat.ID) || subcategories[cat.ID] != nil || cat.ZH == "" || cat.EN == "" {
				return nil, errInvalidRelease
			}
			subcategories[cat.ID] = map[string]bool{"": true}
			for _, sub := range cat.SubCategories {
				if !safeTokenPattern.MatchString(sub.ID) || subcategories[cat.ID][sub.ID] || sub.ZH == "" || sub.EN == "" || len(sub.SubCategories) > 0 {
					return nil, errInvalidRelease
				}
				subcategories[cat.ID][sub.ID] = true
			}
		}
		ids := map[string]bool{}
		for i := range snap.Items {
			a := &snap.Items[i]
			if !a.valid(seed, origins) || !subcategories[a.Category][a.SubCategory] || slices.ContainsFunc(a.SubCategories, func(id string) bool { return !subcategories[a.Category][id] }) {
				return nil, fmt.Errorf("%w at item %d", errInvalidRelease, i)
			}
			for _, id := range append([]string{a.ID}, a.Aliases...) {
				if ids[id] {
					return nil, errInvalidRelease
				}
				ids[id] = true
				if id != a.ID {
					aliases[id] = append(aliases[id], a.ID)
					aliases[a.ID] = append(aliases[a.ID], id)
				}
			}
			key := assetRevision{a.ID, a.Revision}
			if n == 0 {
				c.Items = append(c.Items, *a)
				retained[key] = &c.Items[len(c.Items)-1]
			} else {
				if prev := retained[key]; prev != nil && slices.Equal(prev.Aliases, a.Aliases) &&
					slices.Equal(prev.Variants, a.Variants) && prev.MediaURL == a.MediaURL &&
					prev.CoverURL == a.CoverURL && prev.ThumbURL == a.ThumbURL {
					continue
				}
				// Copy retained rows so a single historic reference doesn't
				// keep the entire decoded snapshot's backing array alive.
				copyOfAsset := *a
				if n > len(p.History) {
					// A candidate may have been staged but lost the active
					// pointer CAS. The ledger cannot authorize its publication.
					data.denyOnly = append(data.denyOnly, &copyOfAsset)
				} else {
					historical = append(historical, &copyOfAsset)
				}
				retained[key] = &copyOfAsset
			}
		}
	}
	data.historical = historical
	data.aliases = aliases
	return data, nil
}

// project never mutates the source or any earlier view still used by readers.
func (d *releaseData) project(ids []string) (*AssetCatalog, error) {
	seed := d.seed
	revoked := make(map[string]bool, len(ids))
	for _, id := range ids {
		revoked[id] = true
	}
	c := &AssetCatalog{
		Schema: 1, Version: d.listing.Version,
		Categories: d.listing.Categories, Collections: slices.Clone(d.listing.Collections),
		Items: slices.Clone(d.listing.Items), Presets: slices.Clone(d.listing.Presets),
		current: make(map[string]*Asset), revisions: make(map[assetRevision]*Asset),
		withheld: map[string]bool{}, revoked: revoked,
		legacy: &loadedCatalog{mode: SourceModeReplace, byID: map[string]loadedTemplate{}, byURL: map[string]templateRefKey{}, slotCounts: map[Slot]int{}},
	}
	queue := slices.Clone(ids)
	for i := 0; i < len(queue); i++ {
		for _, id := range d.aliases[queue[i]] {
			if !revoked[id] {
				revoked[id] = true
				queue = append(queue, id)
			}
		}
	}
	if len(queue) > 0 {
		slices.Sort(queue)
		c.Version = fmt.Sprintf("%x", sha256.Sum256([]byte(c.Version+"|"+strings.Join(queue, "|"))))
	}
	c.Items = slices.DeleteFunc(c.Items, func(a Asset) bool { return c.withhold(a) })
	for i := range c.Items {
		if err := c.index(&c.Items[i], true); err != nil {
			return nil, err
		}
		if err := c.addTemplate(c.Items[i], seed, true); err != nil {
			return nil, err
		}
	}
	for _, a := range d.historical {
		if c.withhold(*a) {
			continue
		}
		if err := c.index(a, false); err != nil {
			return nil, err
		}
		if err := c.addTemplate(*a, seed, false); err != nil {
			return nil, err
		}
	}
	for _, a := range d.denyOnly {
		c.withhold(*a)
	}
	// Never let a withdrawn attachment reappear in a curated collection.
	collectionIDs := make(map[string]bool)
	for i := range c.Collections {
		group := &c.Collections[i]
		if !safeTokenPattern.MatchString(group.ID) || collectionIDs[group.ID] || group.Title == "" || len(group.Surfaces) == 0 {
			return nil, errInvalidRelease
		}
		collectionIDs[group.ID] = true
		group.Items = slices.DeleteFunc(slices.Clone(group.Items), func(entry CollectionItem) bool { return revoked[entry.AssetID] })
		for _, entry := range group.Items {
			a := c.current[entry.AssetID]
			if a == nil || entry.Usage != "" && !slices.Contains(a.Usages, entry.Usage) ||
				slices.ContainsFunc(group.Surfaces, func(surface string) bool { return !a.Visible(surface) }) {
				return nil, errInvalidRelease
			}
			if _, ok := a.variant(entry.Variant); entry.Variant != "" && !ok {
				return nil, errInvalidRelease
			}
		}
	}
	c.Presets = slices.DeleteFunc(c.Presets, func(preset Preset) bool {
		return slices.ContainsFunc(preset.References, func(ref AssetRef) bool { return revoked[ref.AssetID] })
	})
	presetIDs := make(map[string]bool)
	for _, preset := range c.Presets {
		if presetIDs[preset.ID] || !c.validPreset(preset) {
			return nil, fmt.Errorf("%w: invalid preset %q", errInvalidRelease, preset.ID)
		}
		presetIDs[preset.ID] = true
	}
	c.legacy.slots = buildSlotSpecs(c.legacy.ordered)
	c.legacy.etag = c.Version
	c.buildViews()
	return c, nil
}

func (c *AssetCatalog) withhold(a Asset) bool {
	if !c.revoked[a.ID] {
		return false
	}
	for _, v := range a.Variants {
		c.withheld[v.URL] = true
	}
	for _, raw := range []string{a.MediaURL, a.CoverURL, a.ThumbURL} {
		if raw != "" {
			c.withheld[raw] = true
		}
	}
	return true
}
