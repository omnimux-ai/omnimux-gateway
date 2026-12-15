package referencetemplates

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	_ "golang.org/x/image/webp"
)

const (
	envReferenceTemplatesDir           = "REFERENCE_TEMPLATES_DIR"
	envReferenceTemplatesMode          = "REFERENCE_TEMPLATES_MODE"
	envReferenceTemplatesDisableShisei = "REFERENCE_TEMPLATES_DISABLE_SHISEI"
	envReferenceTemplatesCDNBase       = "REFERENCE_TEMPLATES_CDN_BASE"

	defaultCDNBaseURL     = "https://files.omnimux.ai"
	defaultPageSize       = 24
	maxPageSize           = 60
	maxCatalogJSONBytes   = 16 * 1024 * 1024
	maxTemplateAssetBytes = 5 * 1024 * 1024
	maxTemplateDimension  = 8192
)

//go:embed data/catalog.json data/shisei_manifest.json data/assets/*/*.webp
var embeddedPackFS embed.FS

//go:embed data/styling-presets.json
var embeddedStylingPresets []byte

var (
	safeTokenPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

	errTemplateNotFound   = errors.New("reference template not found")
	errInvalidTemplateDir = errors.New("invalid reference templates directory")
)

type variantRecord struct {
	view          VariantView
	etag          string
	contentType   string
	embedPath     string
	localRootReal string
	localRelPath  string
	cdnURL        string
	sourceURL     string
	contentDigest string
	hideFromWeb   bool
}

type templateRefKey struct {
	id      string
	variant string
}

type loadedTemplate struct {
	view        TemplateView
	variants    map[string]variantRecord
	hideFromWeb bool
}

type loadedCatalog struct {
	mode       SourceMode
	etag       string
	slots      []SlotSpec
	slotCounts map[Slot]int
	ordered    []TemplateView
	byID       map[string]loadedTemplate
	byURL      map[string]templateRefKey
	permalinks map[templateRefKey]variantRecord
	cacheKey   string
	seedOnce   sync.Once
	seed       *AssetCatalog
}

var (
	catalogMu  sync.RWMutex
	cachedPack *loadedCatalog
)

// ResetCache clears the in-memory cached template catalog (intended for tests).
func ResetCache() {
	activeDirectory.reset()
	catalogMu.Lock()
	defer catalogMu.Unlock()
	cachedPack = nil
}

// QueryCatalog returns template metadata filtered by q, omitting any internal file paths.
func QueryCatalog(q QueryFilter) (*CatalogView, error) {
	cat, err := loadActiveCatalog()
	if err != nil {
		return nil, err
	}
	matchedBeforeModality := filterTemplatesWithoutModality(cat.ordered, q)
	modalities := collectModalities(matchedBeforeModality)
	matched := filterByModality(matchedBeforeModality, q.Modality)
	total := len(matched)

	page := 0
	pageSize := 0
	hasMore := false
	window := matched
	if q.Page > 0 || q.PageSize > 0 {
		page = max(1, q.Page)
		pageSize = q.PageSize
		if pageSize <= 0 {
			pageSize = defaultPageSize
		} else if pageSize > maxPageSize {
			pageSize = maxPageSize
		}
		if page-1 > total/pageSize {
			window = nil
		} else if start := (page - 1) * pageSize; start >= total {
			window = nil
		} else {
			end := min(total, start+pageSize)
			window = matched[start:end]
			hasMore = end < total
		}
	}

	out := make([]TemplateView, len(window))
	for i := range window {
		out[i] = cloneTemplateView(window[i])
	}
	return &CatalogView{
		Slots:      slices.Clone(cat.slots),
		Items:      out,
		Total:      total,
		Page:       page,
		PageSize:   pageSize,
		HasMore:    hasMore,
		SlotCounts: maps.Clone(cat.slotCounts),
		Modalities: modalities,
		ETag:       cat.etag,
		SourceMode: cat.mode,
	}, nil
}

// GetTemplate returns a cloned TemplateView for id, or errTemplateNotFound if missing.
func GetTemplate(id string) (*TemplateView, error) {
	cleanID := strings.TrimSpace(id)
	if !safeTokenPattern.MatchString(cleanID) {
		return nil, errTemplateNotFound
	}
	cat, err := loadActiveCatalog()
	if err != nil {
		return nil, err
	}
	entry, ok := cat.byID[cleanID]
	if !ok || entry.hideFromWeb {
		return nil, errTemplateNotFound
	}
	cloned := cloneTemplateView(entry.view)
	return &cloned, nil
}

// LookupVariant returns the validated metadata for one template variant without reading file bytes.
func LookupVariant(id, variant string) (*VariantView, bool) {
	cat, err := loadActiveCatalog()
	if err != nil {
		return nil, false
	}
	entry, ok := cat.byID[strings.TrimSpace(id)]
	if !ok {
		return nil, false
	}
	target := resolveTargetVariant(entry, variant)
	rec, ok := entry.variants[target]
	if !ok {
		return nil, false
	}
	copied := rec.view
	return &copied, true
}

// IsTrustedTemplateAssetURL reports whether rawURL is an exact CDN asset URL owned by the active template catalog.
func IsTrustedTemplateAssetURL(rawURL string) (id string, variant string, ok bool) {
	cat, err := loadActiveCatalog()
	if err != nil {
		return "", "", false
	}
	ref, found := cat.byURL[strings.TrimSpace(rawURL)]
	if !found {
		return "", "", false
	}
	return ref.id, ref.variant, true
}

// GetWebAsset applies the legacy Web projection to a public media request.
func GetWebAsset(id, variant string) (*AssetContent, error) {
	return getAsset(id, variant, true)
}

// GetAsset also serves validated inputs to the generation queue and CLI.
func GetAsset(id, variant string) (*AssetContent, error) {
	return getAsset(id, variant, false)
}

func getAsset(id, variant string, web bool) (*AssetContent, error) {
	cat, err := loadActiveCatalog()
	if err != nil {
		return nil, err
	}
	cleanID := strings.TrimSpace(id)
	rec, pinned := cat.permalinks[templateRefKey{id: cleanID, variant: strings.TrimSpace(variant)}]
	if !pinned {
		entry, ok := cat.byID[cleanID]
		if !ok {
			return nil, errTemplateNotFound
		}
		targetVariant := resolveTargetVariant(entry, variant)
		rec, ok = entry.variants[targetVariant]
		if !ok || web && (entry.hideFromWeb || rec.hideFromWeb) {
			return nil, errTemplateNotFound
		}
	}
	if rec.cdnURL != "" {
		return &AssetContent{
			ID:          cleanID,
			Variant:     rec.view.Key,
			ContentType: rec.contentType,
			CDNURL:      rec.cdnURL,
			ETag:        rec.etag,
			Width:       rec.view.Width,
			Height:      rec.view.Height,
			Format:      rec.view.Format,
		}, nil
	}

	var rawBytes []byte
	var errRead error
	switch {
	case rec.embedPath != "":
		rawBytes, errRead = embeddedPackFS.ReadFile(rec.embedPath)
	case rec.localRootReal != "" && rec.localRelPath != "":
		rawBytes, errRead = readValidatedLocalFile(rec.localRootReal, rec.localRelPath, maxTemplateAssetBytes)
	default:
		return nil, errTemplateNotFound
	}
	if errRead != nil {
		return nil, errTemplateNotFound
	}
	return &AssetContent{
		ID:          cleanID,
		Variant:     rec.view.Key,
		ContentType: rec.contentType,
		Bytes:       rawBytes,
		ETag:        rec.etag,
		Width:       rec.view.Width,
		Height:      rec.view.Height,
		Format:      rec.view.Format,
	}, nil
}

// ResolveUpstreamImage converts a local/embedded template to a compact data URL,
// or returns the validated trusted CDN URL directly for CDN-hosted templates.
func ResolveUpstreamImage(id, variant string) (string, error) {
	asset, err := GetAsset(id, variant)
	if err != nil {
		return "", err
	}
	if asset.CDNURL != "" {
		return asset.CDNURL, nil
	}
	return "data:" + asset.ContentType + ";base64," + base64.StdEncoding.EncodeToString(asset.Bytes), nil
}

func resolveTargetVariant(entry loadedTemplate, rawVariant string) string {
	target := strings.TrimSpace(rawVariant)
	if target == "" {
		target = entry.view.DefaultVariant
	}
	return target
}

func envBool(name string) bool {
	val := strings.ToLower(strings.TrimSpace(os.Getenv(name)))
	return val == "1" || val == "true" || val == "yes"
}

func activeCDNBase() string {
	raw := strings.TrimRight(strings.TrimSpace(os.Getenv(envReferenceTemplatesCDNBase)), "/")
	if raw == "" {
		return defaultCDNBaseURL
	}
	parsed, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" || parsed.User != nil {
		return defaultCDNBaseURL
	}
	return raw
}

func loadActiveCatalog() (*loadedCatalog, error) {
	if !envBool("ASSET_CATALOG_ENABLED") {
		return loadSeedCatalog()
	}
	c, err := CurrentCatalog(context.Background())
	if err != nil {
		return nil, err
	}
	return c.legacy, nil
}

func loadSeedCatalog() (*loadedCatalog, error) {
	dir := strings.TrimSpace(os.Getenv(envReferenceTemplatesDir))
	rawMode := strings.ToLower(strings.TrimSpace(os.Getenv(envReferenceTemplatesMode)))
	disableShisei := envBool(envReferenceTemplatesDisableShisei)
	cdnBase := activeCDNBase()
	mode := SourceModeEmbedded
	if dir != "" {
		switch rawMode {
		case "", string(SourceModeMerge):
			mode = SourceModeMerge
		case string(SourceModeReplace):
			mode = SourceModeReplace
		default:
			return nil, fmt.Errorf("%w: unsupported %s=%q", errInvalidTemplateDir, envReferenceTemplatesMode, rawMode)
		}
	}
	cacheKey := dir + "|" + string(mode) + "|" + strconv.FormatBool(disableShisei) + "|" + cdnBase

	catalogMu.RLock()
	if cachedPack != nil && cachedPack.cacheKey == cacheKey {
		pack := cachedPack
		catalogMu.RUnlock()
		return pack, nil
	}
	catalogMu.RUnlock()

	catalogMu.Lock()
	defer catalogMu.Unlock()
	if cachedPack != nil && cachedPack.cacheKey == cacheKey {
		return cachedPack, nil
	}

	built, err := buildCatalogSnapshot(dir, mode, disableShisei, cdnBase, cacheKey)
	if err != nil {
		return nil, err
	}
	cachedPack = built
	return built, nil
}

func buildCatalogSnapshot(dir string, mode SourceMode, disableShisei bool, cdnBase, cacheKey string) (*loadedCatalog, error) {
	byID := make(map[string]loadedTemplate)
	order := make([]string, 0, 1024)
	hasher := sha256.New()

	// The CDN override changes response URLs even with an identical manifest.
	_, _ = fmt.Fprintf(hasher, "cdn:%s\x00", cdnBase)
	appendPack := func(entries []loadedTemplate, digest []byte) {
		_, _ = hasher.Write(digest)
		for _, entry := range entries {
			if _, exists := byID[entry.view.ID]; !exists {
				order = append(order, entry.view.ID)
			}
			byID[entry.view.ID] = entry
		}
	}

	if mode != SourceModeReplace {
		embEntries, embDigest, err := loadEmbeddedManifestEntries("data/catalog.json", "omnimux-original", cdnBase, true)
		if err != nil {
			return nil, err
		}
		appendPack(embEntries, embDigest)

		if !disableShisei {
			shiseiEntries, shiseiDigest, err := loadEmbeddedManifestEntries("data/shisei_manifest.json", "shisei-cc0", cdnBase, false)
			if err != nil {
				return nil, err
			}
			appendPack(shiseiEntries, shiseiDigest)
		}
	}

	if dir != "" {
		localEntries, localDigest, err := loadLocalDirEntries(dir, cdnBase)
		if err != nil {
			return nil, err
		}
		if mode == SourceModeReplace && len(localEntries) == 0 {
			return nil, fmt.Errorf("%w: directory contains no valid SFW templates", errInvalidTemplateDir)
		}
		appendPack(localEntries, localDigest)
	}

	ordered := make([]TemplateView, 0, len(order))
	slotCounts := make(map[Slot]int, len(AllSlots))
	byURL := make(map[string]templateRefKey)
	for _, id := range order {
		entry := byID[id]
		ordered = append(ordered, entry.view)
		slotCounts[entry.view.Slot]++
		for _, rec := range entry.variants {
			if rec.cdnURL != "" {
				byURL[rec.cdnURL] = templateRefKey{id: entry.view.ID, variant: rec.view.Key}
			}
		}
	}
	slices.SortFunc(ordered, func(a, b TemplateView) int {
		if wa, wb := validSlotSet[a.Slot], validSlotSet[b.Slot]; wa != wb {
			return wa - wb
		}
		if a.SortOrder != b.SortOrder {
			return a.SortOrder - b.SortOrder
		}
		return strings.Compare(a.ID, b.ID)
	})

	slots := buildSlotSpecs(ordered)
	for _, spec := range slots {
		_, _ = fmt.Fprintf(hasher, "\x00slot:%s", spec.ID)
		for _, group := range spec.Facets {
			_, _ = fmt.Fprintf(hasher, "\x00facet:%s:%s:%s", group.Key, group.LabelKey, group.Label)
			for _, opt := range group.Options {
				_, _ = fmt.Fprintf(hasher, "\x00opt:%s:%s:%s:%d", opt.ID, opt.LabelKey, opt.Label, opt.Count)
			}
		}
	}
	_, _ = hasher.Write(embeddedStylingPresets)
	etag := fmt.Sprintf("%x", hasher.Sum(nil))[:16]
	return &loadedCatalog{
		mode:       mode,
		etag:       etag,
		slots:      slots,
		slotCounts: slotCounts,
		ordered:    ordered,
		byID:       byID,
		byURL:      byURL,
		cacheKey:   cacheKey,
	}, nil
}

func loadEmbeddedManifestEntries(manifestPath, defaultOrigin, cdnBase string, validateImages bool) ([]loadedTemplate, []byte, error) {
	raw, err := embeddedPackFS.ReadFile(manifestPath)
	if err != nil {
		return nil, nil, fmt.Errorf("read embedded template manifest %s: %w", manifestPath, err)
	}
	var manifest PackManifest
	if err := common.Unmarshal(raw, &manifest); err != nil {
		return nil, nil, fmt.Errorf("parse embedded template manifest %s: %w", manifestPath, err)
	}
	entries := make([]loadedTemplate, 0, len(manifest.Items))
	for _, spec := range manifest.Items {
		loaded, err := buildTemplateEntry(spec, defaultOrigin, cdnBase, func(rel string) (string, string, []byte, error) {
			embedFile := "data/" + rel
			if !validateImages {
				return embedFile, "", nil, nil
			}
			b, readErr := embeddedPackFS.ReadFile(embedFile)
			return embedFile, "", b, readErr
		})
		if err != nil {
			return nil, nil, fmt.Errorf("embedded item %q (%s): %w", spec.ID, manifestPath, err)
		}
		entries = append(entries, loaded)
	}
	sum := sha256.Sum256(raw)
	return entries, sum[:], nil
}

func loadLocalDirEntries(rootDir, cdnBase string) ([]loadedTemplate, []byte, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", errInvalidTemplateDir, err)
	}
	info, err := os.Stat(absRoot)
	if err != nil || !info.IsDir() {
		return nil, nil, fmt.Errorf("%w: directory unavailable", errInvalidTemplateDir)
	}
	rootReal, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", errInvalidTemplateDir, err)
	}

	raw, err := readValidatedLocalFile(rootReal, "catalog.json", maxCatalogJSONBytes)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: catalog.json %v", errInvalidTemplateDir, err)
	}
	var manifest PackManifest
	if err := common.Unmarshal(raw, &manifest); err != nil {
		return nil, nil, fmt.Errorf("%w: invalid catalog.json: %v", errInvalidTemplateDir, err)
	}

	hasher := sha256.New()
	_, _ = hasher.Write(raw)

	entries := make([]loadedTemplate, 0, len(manifest.Items))
	for _, spec := range manifest.Items {
		loaded, err := buildTemplateEntry(spec, "local-pack", cdnBase, func(rel string) (string, string, []byte, error) {
			b, readErr := readValidatedLocalFile(rootReal, rel, maxTemplateAssetBytes)
			return "", rel, b, readErr
		})
		if err != nil {
			common.SysLog(fmt.Sprintf("[referencetemplates] skipped local item %q: %v", spec.ID, err))
			continue
		}
		for i, rec := range loaded.variants {
			if rec.localRelPath != "" {
				rec.localRootReal = rootReal
				loaded.variants[i] = rec
			}
		}
		for _, v := range loaded.view.Variants {
			_, _ = hasher.Write([]byte(loaded.variants[v.Key].etag))
		}
		entries = append(entries, loaded)
	}
	return entries, hasher.Sum(nil), nil
}

func readValidatedLocalFile(rootReal, rawRel string, maxBytes int64) ([]byte, error) {
	cleaned := strings.TrimSpace(rawRel)
	if cleaned == "" || strings.Contains(cleaned, "\\") || !filepath.IsLocal(cleaned) {
		return nil, errors.New("path must be a safe relative path inside pack root")
	}
	segments := strings.Split(filepath.ToSlash(cleaned), "/")
	cursor := rootReal
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return nil, errors.New("path contains invalid segment")
		}
		cursor = filepath.Join(cursor, seg)
		lstat, err := os.Lstat(cursor)
		if err != nil {
			return nil, err
		}
		if lstat.Mode()&os.ModeSymlink != 0 {
			return nil, errors.New("symlinks are forbidden inside local template packs")
		}
	}
	resolved, err := filepath.EvalSymlinks(cursor)
	if err != nil {
		return nil, err
	}
	if resolved != rootReal && !strings.HasPrefix(resolved, rootReal+string(filepath.Separator)) {
		return nil, errors.New("path escapes template directory")
	}
	stat, err := os.Stat(resolved)
	if err != nil || !stat.Mode().IsRegular() {
		return nil, errors.New("target must be a regular file")
	}
	if stat.Size() <= 0 || stat.Size() > maxBytes {
		return nil, fmt.Errorf("file size %d exceeds limit %d", stat.Size(), maxBytes)
	}
	file, err := os.Open(resolved)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("file exceeds maximum allowed bytes")
	}
	return data, nil
}

func validateCDNVariantURL(rawURL, cdnBase string) (string, string, string, error) {
	trimmed := strings.TrimSpace(rawURL)
	if strings.HasPrefix(trimmed, defaultCDNBaseURL+"/") && cdnBase != defaultCDNBaseURL {
		trimmed = cdnBase + strings.TrimPrefix(trimmed, defaultCDNBaseURL)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", "", "", fmt.Errorf("invalid template CDN URL %q", rawURL)
	}
	if !strings.HasPrefix(trimmed, cdnBase+"/") {
		return "", "", "", fmt.Errorf("template CDN URL %q outside configured base %q", trimmed, cdnBase)
	}
	ext := strings.ToLower(filepath.Ext(parsed.Path))
	switch ext {
	case ".webp":
		return trimmed, "image/webp", "webp", nil
	case ".png":
		return trimmed, "image/png", "png", nil
	case ".jpg", ".jpeg":
		return trimmed, "image/jpeg", "jpeg", nil
	default:
		return "", "", "", fmt.Errorf("unsupported CDN image extension %q", ext)
	}
}

func buildTemplateEntry(
	spec TemplateSpec,
	defaultOrigin, cdnBase string,
	loadFile func(rel string) (embedPath, localRelPath string, raw []byte, err error),
) (loadedTemplate, error) {
	if !safeTokenPattern.MatchString(spec.ID) {
		return loadedTemplate{}, fmt.Errorf("invalid template id %q", spec.ID)
	}
	if !ValidSlot(spec.Slot) {
		return loadedTemplate{}, fmt.Errorf("unsupported slot %q", spec.Slot)
	}
	if strings.TrimSpace(spec.Safety) != "sfw" {
		return loadedTemplate{}, errors.New("template must declare safety=\"sfw\"")
	}
	if len(spec.Variants) == 0 {
		return loadedTemplate{}, errors.New("template must define at least one variant")
	}

	variantsView := make([]VariantView, 0, len(spec.Variants))
	variantsData := make(map[string]variantRecord, len(spec.Variants))
	for _, v := range spec.Variants {
		if !safeTokenPattern.MatchString(v.Key) {
			return loadedTemplate{}, fmt.Errorf("invalid variant key %q", v.Key)
		}
		if _, dup := variantsData[v.Key]; dup {
			return loadedTemplate{}, fmt.Errorf("duplicate variant key %q", v.Key)
		}

		var rec variantRecord
		if strings.TrimSpace(v.URL) != "" {
			cleanCDN, contentType, format, err := validateCDNVariantURL(v.URL, cdnBase)
			if err != nil {
				return loadedTemplate{}, fmt.Errorf("variant %q invalid CDN URL: %w", v.Key, err)
			}
			if v.Width <= 0 || v.Height <= 0 || v.Width > maxTemplateDimension || v.Height > maxTemplateDimension {
				return loadedTemplate{}, fmt.Errorf("variant %q invalid CDN image dimensions %dx%d", v.Key, v.Width, v.Height)
			}
			sum := sha256.Sum256([]byte(cleanCDN))
			etag := fmt.Sprintf(`"%x"`, sum[:8])
			vv := VariantView{
				Key:      v.Key,
				LabelKey: strings.TrimSpace(v.LabelKey),
				Label:    strings.TrimSpace(v.Label),
				URL:      cleanCDN,
				Modality: strings.TrimSpace(v.Modality),
				Angle:    strings.TrimSpace(v.Angle),
				Width:    v.Width,
				Height:   v.Height,
				Format:   format,
			}
			rec = variantRecord{
				view:        vv,
				etag:        etag,
				contentType: contentType,
				cdnURL:      cleanCDN,
				sourceURL:   strings.TrimSpace(v.URL),
			}
			variantsView = append(variantsView, vv)
			variantsData[v.Key] = rec
			continue
		}

		embedPath, localRelPath, rawBytes, err := loadFile(v.File)
		if err != nil {
			return loadedTemplate{}, fmt.Errorf("variant %q read failed: %w", v.Key, err)
		}
		var contentType, format string
		var width, height int
		if len(rawBytes) > 0 {
			contentType, format, width, height, err = decodeValidatedImage(rawBytes)
			if err != nil {
				return loadedTemplate{}, fmt.Errorf("variant %q invalid image: %w", v.Key, err)
			}
		} else {
			width, height = v.Width, v.Height
			format = strings.TrimSpace(v.Format)
			if format == "" {
				format = "webp"
			}
			contentType = "image/" + format
		}
		if len(rawBytes) == 0 && embedPath != "" {
			rawBytes, err = embeddedPackFS.ReadFile(embedPath)
			if err != nil {
				return loadedTemplate{}, err
			}
		}
		sum := sha256.Sum256(rawBytes)
		etag := fmt.Sprintf(`"%x"`, sum[:8])
		urlPath := TemplateAssetPath(spec.ID, v.Key)
		vv := VariantView{
			Key:      v.Key,
			LabelKey: strings.TrimSpace(v.LabelKey),
			Label:    strings.TrimSpace(v.Label),
			URL:      urlPath,
			Modality: strings.TrimSpace(v.Modality),
			Angle:    strings.TrimSpace(v.Angle),
			Width:    width,
			Height:   height,
			Format:   format,
		}
		variantsView = append(variantsView, vv)
		variantsData[v.Key] = variantRecord{
			view:          vv,
			contentDigest: fmt.Sprintf("%x", sum),
			etag:          etag,
			contentType:   contentType,
			embedPath:     embedPath,
			localRelPath:  localRelPath,
		}
	}

	defaultVariant := strings.TrimSpace(spec.DefaultVariant)
	if defaultVariant == "" {
		defaultVariant = variantsView[0].Key
	}
	defaultRec, ok := variantsData[defaultVariant]
	if !ok {
		return loadedTemplate{}, fmt.Errorf("default_variant %q is missing", defaultVariant)
	}

	origin := strings.TrimSpace(spec.Origin)
	if origin == "" {
		origin = defaultOrigin
	}
	aspect := strings.TrimSpace(spec.Aspect)
	if aspect == "" {
		aspect = defaultAspectForSlot(spec.Slot)
	}
	facets := maps.Clone(spec.Facets)
	if facets == nil {
		facets = map[string]string{}
	}
	tags := slices.Clone(spec.Tags)
	if tags == nil {
		tags = []string{}
	}

	return loadedTemplate{
		view: TemplateView{
			ID:             spec.ID,
			Slot:           spec.Slot,
			TitleKey:       strings.TrimSpace(spec.TitleKey),
			Title:          strings.TrimSpace(spec.Title),
			TitleZH:        strings.TrimSpace(spec.TitleZH),
			Tags:           tags,
			Facets:         facets,
			Aspect:         aspect,
			Safety:         "sfw",
			Origin:         origin,
			SortOrder:      spec.SortOrder,
			DefaultVariant: defaultVariant,
			ThumbURL:       defaultRec.view.URL,
			Variants:       variantsView,
		},
		variants: variantsData,
	}, nil
}

func decodeValidatedImage(raw []byte) (contentType, format string, width, height int, err error) {
	if len(raw) == 0 || len(raw) > maxTemplateAssetBytes {
		return "", "", 0, 0, errors.New("image payload size out of bounds")
	}
	detected := http.DetectContentType(raw)
	switch detected {
	case "image/jpeg", "image/png", "image/webp":
	default:
		return "", "", 0, 0, fmt.Errorf("unsupported mime type %q", detected)
	}
	cfg, fmtName, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", "", 0, 0, err
	}
	switch fmtName {
	case "jpeg":
		contentType = "image/jpeg"
	case "png":
		contentType = "image/png"
	case "webp":
		contentType = "image/webp"
	default:
		return "", "", 0, 0, fmt.Errorf("unsupported decoded image format %q", fmtName)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxTemplateDimension || cfg.Height > maxTemplateDimension {
		return "", "", 0, 0, fmt.Errorf("invalid image dimensions %dx%d", cfg.Width, cfg.Height)
	}
	return contentType, fmtName, cfg.Width, cfg.Height, nil
}

func defaultAspectForSlot(slot Slot) string {
	switch slot {
	case SlotScene, SlotAnimal:
		return "4:3"
	case SlotAccessory, SlotFurniture:
		return "1:1"
	default:
		return "3:4"
	}
}
