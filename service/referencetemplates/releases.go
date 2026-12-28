package referencetemplates

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"reflect"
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
	mu             sync.Mutex
	snapshot       atomic.Pointer[AssetCatalog]
	digest         [32]byte
	source         *releaseData
	dynamicOverlay *DynamicCatalogOverlay
	withdrawals    []string
	sources        []string
	nextAttempt    time.Time
}

func (d *directory) reset() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.snapshot.Store(nil)
	d.digest = [32]byte{}
	d.source = nil
	d.dynamicOverlay = nil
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
	err := activeDirectory.refresh(ctx)
	if snap := activeDirectory.snapshot.Load(); snap != nil {
		return snap, nil
	}
	if err == nil {
		err = errInvalidRelease
	}
	return nil, err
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
	// Bound each object read. The history retained for a cold restart can
	// legitimately take longer than one read deadline in aggregate.
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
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
		(len(policy.Revoked) == 0) != (len(policy.Sources) == 0) {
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
	changed := len(policy.Revoked) > len(d.withdrawals) || len(policy.Sources) > len(d.sources)
	d.withdrawals = policy.Revoked
	d.sources = policy.Sources
	if d.source != nil && (changed || d.snapshot.Load() == nil) {
		// A replica can skip the release linking an old ID to the one just
		// withdrawn. Resolve the ledger against the last good listing before
		// even attempting the active pointer. Unknown aliases fail closed.
		for _, version := range policy.Sources {
			if d.source.known[version] {
				continue
			}
			d.snapshot.Store(nil)
			if err := d.source.includeWithdrawalSource(ctx, store, version); err != nil {
				return err
			}
		}
		restricted, err := d.source.project(policy.Revoked, d.dynamicOverlay)
		if err != nil {
			// Stop serving the old view but still read a replacement pointer.
			// Otherwise a failed projection could prevent every future repair.
			d.snapshot.Store(nil)
		} else {
			d.snapshot.Store(restricted)
		}
	}
	raw, err := readObject(ctx, store, "active.json", 1<<20)
	if err != nil {
		return err
	}
	dynamicOverlay, dynamicRaw, dynErr := readDynamicOverlay(ctx, store)
	if dynErr != nil {
		common.SysError(common.LogText("Asset catalog dynamic overlay refresh skipped: %s", dynErr.Error()))
		if d.dynamicOverlay != nil {
			dynamicOverlay = d.dynamicOverlay
		} else {
			dynamicOverlay = &DynamicCatalogOverlay{Schema: 1}
		}
	}
	digestInput := make([]byte, 0, len(raw)+len(ledger)+len(dynamicRaw)+2)
	digestInput = append(digestInput, raw...)
	digestInput = append(digestInput, ledger...)
	if len(dynamicRaw) > 0 {
		digestInput = append(digestInput, '|')
		digestInput = append(digestInput, dynamicRaw...)
	}
	digest := sha256.Sum256(digestInput)
	if digest == d.digest && d.snapshot.Load() != nil {
		return nil
	}
	var p pointer
	if common.Unmarshal(raw, &p) != nil || !digestPattern.MatchString(p.Version) {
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
	source, err := loadRelease(ctx, store, p, policy.Sources, seed, d.source)
	if err != nil {
		return err
	}
	c, err := source.project(policy.Revoked, dynamicOverlay)
	if err != nil {
		return err
	}
	d.source = source
	d.dynamicOverlay = dynamicOverlay
	d.digest = digest
	d.snapshot.Store(c)
	return nil
}

// A name can move to another asset, disappear, or become independent after
// a merge. Record consecutive ownership once even if media revisions repeat.
// Publication numbers start at 1 (oldest), so appending keeps prior numbers.
type namePeriod struct {
	owner          string
	newest, oldest int
}

type releaseData struct {
	names      map[string][]namePeriod
	versions   []string
	origins    map[string]bool
	known      map[string]bool
	listing    AssetCatalog
	seed       *loadedCatalog
	historical []*Asset
	denyOnly   []*Asset
	aliases    map[string][]string
	identities map[string]string
}

func readRelease(ctx context.Context, store storage.StorageDriver, version string) (*AssetCatalog, error) {
	body, err := readObject(ctx, store, "releases/"+version+".json", 64<<20)
	if err != nil {
		return nil, err
	}
	var snap AssetCatalog
	if fmt.Sprintf("%x", sha256.Sum256(body)) != version || common.Unmarshal(body, &snap) != nil || snap.Schema != 1 || snap.Items == nil {
		return nil, errInvalidRelease
	}
	return &snap, nil
}

// The directory lock protects this unpublished source metadata. Existing
// readers use immutable projections. Never index staged rows for discovery.
func (d *releaseData) includeWithdrawalSource(ctx context.Context, store storage.StorageDriver, version string) error {
	snap, err := readRelease(ctx, store, version)
	if err != nil {
		return err
	}
	for i := range snap.Items {
		a := &snap.Items[i]
		for _, alias := range a.Aliases {
			d.aliases[alias] = append(d.aliases[alias], a.ID)
			d.aliases[a.ID] = append(d.aliases[a.ID], alias)
		}
		d.denyOnly = append(d.denyOnly, a)
	}
	d.known[version] = true
	return nil
}

// Historical aliases connect the same image across renames in either
// direction. Only actually published releases can establish these links.
func publishedIdentities(aliases map[string][]string) map[string]string {
	group := make(map[string]string, len(aliases))
	for id := range aliases {
		if group[id] != "" {
			continue
		}
		group[id] = id
		queue := []string{id}
		for i := 0; i < len(queue); i++ {
			for _, next := range aliases[queue[i]] {
				if group[next] == "" {
					group[next] = id
					queue = append(queue, next)
				}
			}
		}
	}
	return group
}

func catalogMediaPrefixes() map[string]bool {
	// Public references share the default host with private uploads. Keep
	// the same namespace boundaries when validating and when unavailable.
	baseURL, _ := url.Parse(activeCDNBase())
	base := mediaLocator(*baseURL)
	origins := map[string]bool{base + "/reference-templates": true, base + "/asset-catalog": true}
	for s := range strings.SplitSeq(os.Getenv("ASSET_CATALOG_MEDIA_ORIGINS"), ",") {
		u, err := url.Parse(strings.TrimRight(strings.TrimSpace(s), "/"))
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			continue
		}
		if prefix := mediaLocator(*u); prefix != base {
			origins[prefix] = true
		}
	}
	return origins
}

func loadRelease(ctx context.Context, store storage.StorageDriver, p pointer, sources []string, seed *loadedCatalog, previous *releaseData) (*releaseData, error) {
	origins := catalogMediaPrefixes()
	data := &releaseData{listing: AssetCatalog{Schema: 1, Version: p.Version}, seed: seed, known: make(map[string]bool)}
	data.versions = append([]string{p.Version}, p.History...)
	data.origins = origins
	data.names = make(map[string][]namePeriod)
	// Only reuse the exact validated history of an append-only publication.
	// A rollback or reordered history must establish its own precedence.
	reuse := previous != nil && previous.seed == seed && maps.Equal(previous.origins, origins)
	if reuse && slices.Equal(data.versions, previous.versions) {
		// refresh already applied the cumulative ledger to this source.
		return previous, nil
	}
	reuse = reuse && slices.Equal(p.History, previous.versions)
	c := &data.listing
	retained := make(map[assetRevision]*Asset)
	// Active first, then newest historical references. Retain only distinct
	// revisions; old listings and collection membership are never returned.
	// Both inputs are already bounded to 1 MiB. Deduplicate the overlap
	// without a fixed release-count cutoff or quadratic history scans.
	for n, version := range data.versions {
		if !digestPattern.MatchString(version) || data.known[version] {
			return nil, errInvalidRelease
		}
		data.known[version] = true
		if n > 0 && reuse {
			continue
		}
		snap, err := readRelease(ctx, store, version)
		if err != nil {
			return nil, err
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
			a.publishedIn = version
			// A release predating language curation never grants mobile access.
			if a.Market == "" {
				a.Market = MarketNonCN
			}
			if !a.valid(seed, origins) || !subcategories[a.Category][a.SubCategory] || slices.ContainsFunc(a.SubCategories, func(id string) bool { return !subcategories[a.Category][id] }) {
				return nil, fmt.Errorf("%w at item %d", errInvalidRelease, i)
			}
			for _, id := range append([]string{a.ID}, a.Aliases...) {
				if ids[id] {
					return nil, errInvalidRelease
				}
				ids[id] = true
				number := len(data.versions) - n
				periods := data.names[id]
				last := len(periods) - 1
				if last >= 0 && periods[last].owner == a.ID && periods[last].oldest == number+1 {
					periods[last].oldest = number
				} else {
					data.names[id] = append(periods, namePeriod{a.ID, number, number})
				}
			}
			key := assetRevision{a.ID, a.Revision}
			if n == 0 {
				c.Items = append(c.Items, *a)
				retained[key] = &c.Items[len(c.Items)-1]
			} else {
				data.retainRevision(a, retained)
			}
		}
	}
	if reuse {
		for id, prior := range previous.names {
			current := data.names[id]
			if len(current) == 0 {
				data.names[id] = prior
				continue
			}
			if current[0].owner == prior[0].owner && current[0].oldest == prior[0].newest+1 {
				current[0].oldest = prior[0].oldest
				prior = prior[1:]
			}
			data.names[id] = append(current, prior...)
		}
		for i := range previous.listing.Items {
			data.retainRevision(&previous.listing.Items[i], retained)
		}
		for _, a := range previous.historical {
			data.retainRevision(a, retained)
		}
	}
	// Build identities only from published revisions. Ledger-only sources
	// may extend revocations but cannot confer access to an alias.
	data.aliases = make(map[string][]string)
	for a := range data.mediaRows {
		for _, id := range a.Aliases {
			data.aliases[id] = append(data.aliases[id], a.ID)
			data.aliases[a.ID] = append(data.aliases[a.ID], id)
		}
	}
	data.identities = publishedIdentities(data.aliases)
	for _, version := range sources {
		if !data.known[version] {
			if err := data.includeWithdrawalSource(ctx, store, version); err != nil {
				return nil, err
			}
		}
	}
	return data, nil
}

func (d *releaseData) retainRevision(a *Asset, retained map[assetRevision]*Asset) {
	key := assetRevision{a.ID, a.Revision}
	if prev := retained[key]; prev != nil && slices.Equal(prev.Aliases, a.Aliases) &&
		slices.Equal(prev.Variants, a.Variants) && prev.MediaURL == a.MediaURL &&
		prev.CoverURL == a.CoverURL && prev.ThumbURL == a.ThumbURL && reflect.DeepEqual(prev.Meta, a.Meta) {
		return
	}
	// A single retained reference must not keep the full listing alive.
	row := *a
	d.historical = append(d.historical, &row)
	retained[key] = &row
}

func (d *releaseData) expandWithdrawals(queue []string, revoked map[string]bool) []string {
	for i := 0; i < len(queue); i++ {
		for _, id := range d.aliases[queue[i]] {
			if !revoked[id] {
				revoked[id] = true
				queue = append(queue, id)
			}
		}
	}
	return queue
}

// A later release listing the two names separately ends a rename, even
// when one of those assets was subsequently delisted without any edits.
func (d *releaseData) splitSince(left, right string, since int) bool {
	a, b := d.names[left], d.names[right]
	for len(a) > 0 && len(b) > 0 {
		newest := min(a[0].newest, b[0].newest)
		if newest <= since {
			return false
		}
		if newest >= max(a[0].oldest, b[0].oldest) && a[0].owner != b[0].owner {
			return true
		}
		if a[0].oldest >= b[0].oldest {
			a = a[1:]
		} else {
			b = b[1:]
		}
	}
	return false
}

// mobileGrants follows explicit names, not the undirected revocation group.
// Siblings of an undone merge must not lend one another their permissions.
func (d *releaseData) mobileGrants(c *AssetCatalog) map[string]mobileGrant {
	order := make(map[string]int, len(d.versions))
	for n, version := range d.versions {
		order[version] = len(d.versions) - n
	}
	// Bind each name once, newest first. An older canonical ID may already
	// have a newer name, in which case its unclaimed aliases follow it.
	byName := maps.Clone(c.current)
	for _, a := range d.historical {
		if byName[a.ID] == nil {
			byName[a.ID] = a
		}
		for _, alias := range a.Aliases {
			if byName[alias] == nil {
				byName[alias] = byName[a.ID]
			}
		}
	}
	// A rollback can put the predecessor of a rename back on sale. Only
	// reverse a rename toward a newer explicit grant. Never join two owners
	// when an older merged record mentions both of their names.
	rollback := make(map[*Asset]*Asset)
	for _, a := range d.historical {
		owner := byName[a.ID]
		for _, alias := range a.Aliases {
			predecessor := byName[alias]
			if order[predecessor.publishedIn] <= order[owner.publishedIn] || d.splitSince(a.ID, alias, order[a.publishedIn]) {
				continue
			}
			if prev, found := rollback[owner]; found && prev != predecessor {
				rollback[owner] = nil
			} else {
				rollback[owner] = predecessor
			}
		}
	}
	grants := make(map[string]mobileGrant, len(byName))
	for id, explicit := range byName {
		target := explicit
		for target != nil {
			next, changed := rollback[target]
			if !changed {
				break
			}
			target = next
		}
		if target != nil {
			grants[id] = mobileGrant{explicit: explicit, target: target}
		}
	}
	return grants
}

// project never mutates the source or any earlier view still used by readers.
func (d *releaseData) project(ids []string, dynamic *DynamicCatalogOverlay) (*AssetCatalog, error) {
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
	queue := d.expandWithdrawals(slices.Clone(ids), revoked)
	// Gather every withdrawn rendition before indexing any public row.
	// Distinct IDs (notably voice previews) can share the very same file.
	if len(queue) > 0 {
		for a := range d.mediaRows {
			if revoked[a.ID] {
				for locator := range a.mediaLocators {
					c.withheld[locator] = true
				}
			}
		}
		var shared []string
		for i := range c.Items {
			a := &c.Items[i]
			if !revoked[a.ID] && c.sharesWithdrawnMedia(a) {
				revoked[a.ID] = true
				shared = append(shared, a.ID)
			}
		}
		queue = append(queue, d.expandWithdrawals(shared, revoked)...)
		slices.Sort(queue)
		// A new ledger source may identify a previously unknown shared
		// rendition even if the set of revoked IDs did not change.
		media := slices.Sorted(maps.Keys(c.withheld))
		c.Version = fmt.Sprintf("%x", sha256.Sum256([]byte(c.Version+"|"+strings.Join(queue, "|")+"\n"+strings.Join(media, "\n"))))
	}
	c.Items = slices.DeleteFunc(c.Items, func(a Asset) bool { return revoked[a.ID] })
	if dynDigest := mergeDynamicItems(c, seed, d.origins, revoked, dynamic); dynDigest != "" {
		c.Version = fmt.Sprintf("%x", sha256.Sum256([]byte(c.Version+"|"+dynDigest)))
	}
	live := make(map[string]*Asset)
	for i := range c.Items {
		if identity := d.identities[c.Items[i].ID]; identity != "" {
			if _, split := live[identity]; split {
				// Rollback can undo an earlier merge. Only explicit current
				// IDs are unambiguous in a split group.
				live[identity] = nil
			} else {
				live[identity] = &c.Items[i]
			}
		}
		if err := c.index(&c.Items[i], true); err != nil {
			return nil, err
		}
		if err := c.addTemplate(c.Items[i], seed, true, d.identities); err != nil {
			return nil, err
		}
	}
	c.mobile = d.mobileGrants(c)
	// Apply current permissions to all prior names, including A → B → C
	// where C lists B as an alias but no longer mentions A.
	for id, identity := range d.identities {
		if now := live[identity]; now != nil && c.current[id] == nil {
			c.current[id] = now
		}
	}
	withdrawnRevisions := make(map[assetRevision]bool)
	for _, a := range d.historical {
		if revoked[a.ID] || c.sharesWithdrawnMedia(a) {
			for _, id := range append([]string{a.ID}, a.Aliases...) {
				withdrawnRevisions[assetRevision{id, a.Revision}] = true
			}
			continue
		}
		if now, listed := live[d.identities[a.ID]]; listed && now == nil && c.current[a.ID] == nil {
			continue
		}
		if err := c.index(a, false); err != nil {
			return nil, err
		}
		if err := c.addTemplate(*a, seed, false, d.identities); err != nil {
			return nil, err
		}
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
				slices.ContainsFunc(group.Surfaces, func(surface string) bool { return !slices.Contains(a.Surfaces, surface) }) {
				return nil, errInvalidRelease
			}
			if _, ok := a.variant(entry.Variant); entry.Variant != "" && !ok {
				return nil, errInvalidRelease
			}
		}
	}
	c.Presets = slices.DeleteFunc(c.Presets, func(preset Preset) bool {
		return slices.ContainsFunc(preset.References, func(ref AssetRef) bool {
			key := assetRevision{ref.AssetID, ref.Revision}
			return revoked[ref.AssetID] || withdrawnRevisions[key] && c.revisions[key] == nil
		})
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

func (d *releaseData) mediaRows(yield func(*Asset) bool) {
	for i := range d.listing.Items {
		if !yield(&d.listing.Items[i]) {
			return
		}
	}
	for _, rows := range [][]*Asset{d.historical, d.denyOnly} {
		for _, a := range rows {
			if !yield(a) {
				return
			}
		}
	}
}

func (a *Asset) mediaLocators(yield func(string) bool) {
	visit := func(raw string) bool {
		if raw == "" {
			return true
		}
		u, err := url.Parse(raw)
		return err != nil || yield(mediaLocator(*u))
	}
	for _, v := range a.Variants {
		if !visit(v.URL) {
			return
		}
	}
	if !visit(a.MediaURL) || !visit(a.CoverURL) || !visit(a.ThumbURL) {
		return
	}
	for _, key := range []string{"source_media_url", "source_cover_url"} {
		if raw, ok := a.Meta[key].(string); ok && !visit(raw) {
			return
		}
	}
	preview, _ := a.Meta["preview"].(map[string]any)
	candidates, _ := preview["candidates"].([]any)
	for _, candidate := range candidates {
		if raw, ok := candidate.(string); ok && !visit(raw) {
			return
		}
	}
}

func (c *AssetCatalog) sharesWithdrawnMedia(a *Asset) bool {
	if len(c.withheld) > 0 {
		for locator := range a.mediaLocators {
			if c.withheld[locator] {
				return true
			}
		}
	}
	return false
}
