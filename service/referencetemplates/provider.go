package referencetemplates

import (
	"bytes"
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
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	_ "golang.org/x/image/webp"
)

const (
	envReferenceTemplatesDir  = "REFERENCE_TEMPLATES_DIR"
	envReferenceTemplatesMode = "REFERENCE_TEMPLATES_MODE"

	maxCatalogJSONBytes   = 4 * 1024 * 1024
	maxTemplateAssetBytes = 5 * 1024 * 1024
	maxTemplateDimension  = 8192
)

//go:embed data/catalog.json data/assets/*/*.webp
var embeddedPackFS embed.FS

var (
	safeTokenPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

	errTemplateNotFound   = errors.New("reference template not found")
	errInvalidTemplateDir = errors.New("invalid reference templates directory")
)

type loadedTemplate struct {
	view     TemplateView
	variants map[string]AssetContent
}

type loadedCatalog struct {
	mode     SourceMode
	etag     string
	slots    []SlotSpec
	ordered  []TemplateView
	byID     map[string]loadedTemplate
	cacheKey string
}

var (
	catalogMu  sync.RWMutex
	cachedPack *loadedCatalog
)

// ResetCache clears the in-memory cached template catalog (intended for tests).
func ResetCache() {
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
	matched := filterTemplates(cat.ordered, q)
	out := make([]TemplateView, len(matched))
	for i := range matched {
		out[i] = cloneTemplateView(matched[i])
	}
	slots := slices.Clone(cat.slots)
	return &CatalogView{
		Slots:      slots,
		Items:      out,
		Total:      len(out),
		ETag:       cat.etag,
		SourceMode: cat.mode,
	}, nil
}

// GetAsset returns validated bytes and metadata for one template item variant.
func GetAsset(id, variant string) (*AssetContent, error) {
	cat, err := loadActiveCatalog()
	if err != nil {
		return nil, err
	}
	cleanID := strings.TrimSpace(id)
	entry, ok := cat.byID[cleanID]
	if !ok {
		return nil, errTemplateNotFound
	}
	targetVariant := strings.TrimSpace(variant)
	if targetVariant == "" {
		targetVariant = entry.view.DefaultVariant
	}
	asset, ok := entry.variants[targetVariant]
	if !ok {
		return nil, errTemplateNotFound
	}
	copied := asset
	return &copied, nil
}

// ResolveUpstreamImage converts a validated template asset into a compact data URL
// so upstream AI providers receive the image regardless of local server reachability.
func ResolveUpstreamImage(id, variant string) (string, error) {
	asset, err := GetAsset(id, variant)
	if err != nil {
		return "", err
	}
	return "data:" + asset.ContentType + ";base64," + base64.StdEncoding.EncodeToString(asset.Bytes), nil
}

func loadActiveCatalog() (*loadedCatalog, error) {
	dir := strings.TrimSpace(os.Getenv(envReferenceTemplatesDir))
	rawMode := strings.ToLower(strings.TrimSpace(os.Getenv(envReferenceTemplatesMode)))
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
	cacheKey := dir + "|" + string(mode)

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

	built, err := buildCatalogSnapshot(dir, mode, cacheKey)
	if err != nil {
		return nil, err
	}
	cachedPack = built
	return built, nil
}

func buildCatalogSnapshot(dir string, mode SourceMode, cacheKey string) (*loadedCatalog, error) {
	byID := make(map[string]loadedTemplate)
	order := make([]string, 0, 32)
	hasher := sha256.New()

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
		embEntries, embDigest, err := loadEmbeddedEntries()
		if err != nil {
			return nil, err
		}
		appendPack(embEntries, embDigest)
	}

	if dir != "" {
		localEntries, localDigest, err := loadLocalDirEntries(dir)
		if err != nil {
			return nil, err
		}
		if mode == SourceModeReplace && len(localEntries) == 0 {
			return nil, fmt.Errorf("%w: directory contains no valid SFW templates", errInvalidTemplateDir)
		}
		appendPack(localEntries, localDigest)
	}

	ordered := make([]TemplateView, 0, len(order))
	for _, id := range order {
		ordered = append(ordered, byID[id].view)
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

	etag := fmt.Sprintf("%x", hasher.Sum(nil))[:16]
	return &loadedCatalog{
		mode:     mode,
		etag:     etag,
		slots:    buildSlotSpecs(ordered),
		ordered:  ordered,
		byID:     byID,
		cacheKey: cacheKey,
	}, nil
}

func loadEmbeddedEntries() ([]loadedTemplate, []byte, error) {
	raw, err := embeddedPackFS.ReadFile("data/catalog.json")
	if err != nil {
		return nil, nil, fmt.Errorf("read embedded template catalog: %w", err)
	}
	var manifest PackManifest
	if err := common.Unmarshal(raw, &manifest); err != nil {
		return nil, nil, fmt.Errorf("parse embedded template catalog: %w", err)
	}
	entries := make([]loadedTemplate, 0, len(manifest.Items))
	for _, spec := range manifest.Items {
		loaded, err := buildTemplateEntry(spec, "omnimux-original", func(rel string) ([]byte, error) {
			return embeddedPackFS.ReadFile("data/" + rel)
		})
		if err != nil {
			return nil, nil, fmt.Errorf("embedded item %q: %w", spec.ID, err)
		}
		entries = append(entries, loaded)
	}
	sum := sha256.Sum256(raw)
	return entries, sum[:], nil
}

func loadLocalDirEntries(rootDir string) ([]loadedTemplate, []byte, error) {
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
		loaded, err := buildTemplateEntry(spec, "local-pack", func(rel string) ([]byte, error) {
			return readValidatedLocalFile(rootReal, rel, maxTemplateAssetBytes)
		})
		if err != nil {
			common.SysLog(fmt.Sprintf("[referencetemplates] skipped local item %q: %v", spec.ID, err))
			continue
		}
		for _, v := range loaded.view.Variants {
			_, _ = hasher.Write([]byte(loaded.variants[v.Key].ETag))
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

func buildTemplateEntry(spec TemplateSpec, defaultOrigin string, readFile func(rel string) ([]byte, error)) (loadedTemplate, error) {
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
	variantsData := make(map[string]AssetContent, len(spec.Variants))
	for _, v := range spec.Variants {
		if !safeTokenPattern.MatchString(v.Key) {
			return loadedTemplate{}, fmt.Errorf("invalid variant key %q", v.Key)
		}
		if _, dup := variantsData[v.Key]; dup {
			return loadedTemplate{}, fmt.Errorf("duplicate variant key %q", v.Key)
		}
		rawBytes, err := readFile(v.File)
		if err != nil {
			return loadedTemplate{}, fmt.Errorf("variant %q read failed: %w", v.Key, err)
		}
		contentType, format, width, height, err := decodeValidatedImage(rawBytes)
		if err != nil {
			return loadedTemplate{}, fmt.Errorf("variant %q invalid image: %w", v.Key, err)
		}
		sum := sha256.Sum256(rawBytes)
		etag := fmt.Sprintf(`"%x"`, sum[:8])
		urlPath := TemplateAssetPath(spec.ID, v.Key)
		variantsView = append(variantsView, VariantView{
			Key:      v.Key,
			LabelKey: strings.TrimSpace(v.LabelKey),
			Label:    strings.TrimSpace(v.Label),
			URL:      urlPath,
			Width:    width,
			Height:   height,
			Format:   format,
		})
		variantsData[v.Key] = AssetContent{
			ID:          spec.ID,
			Variant:     v.Key,
			ContentType: contentType,
			Bytes:       rawBytes,
			ETag:        etag,
			Width:       width,
			Height:      height,
			Format:      format,
		}
	}

	defaultVariant := strings.TrimSpace(spec.DefaultVariant)
	if defaultVariant == "" {
		defaultVariant = variantsView[0].Key
	}
	if _, ok := variantsData[defaultVariant]; !ok {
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
			Tags:           tags,
			Facets:         facets,
			Aspect:         aspect,
			Safety:         "sfw",
			Origin:         origin,
			SortOrder:      spec.SortOrder,
			DefaultVariant: defaultVariant,
			ThumbURL:       TemplateAssetPath(spec.ID, defaultVariant),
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
	case SlotScene:
		return "4:3"
	case SlotAccessory:
		return "1:1"
	default:
		return "3:4"
	}
}
