package referencetemplates

// Slot identifies a semantic category of built-in reference template.
// It is intentionally generic so multiple generation workbenches can reuse it.
type Slot string

const (
	SlotPose      Slot = "pose"
	SlotCostume   Slot = "costume"
	SlotPortrait  Slot = "portrait"
	SlotScene     Slot = "scene"
	SlotStyle     Slot = "style"
	SlotLighting  Slot = "lighting"
	SlotHair      Slot = "hair"
	SlotAccessory Slot = "accessory"
	SlotFurniture Slot = "furniture"
	SlotAnimal    Slot = "animal"
	SlotMakeup    Slot = "makeup"
)

// AllSlots enumerates every slot supported by the built-in template catalog in display order.
var AllSlots = []Slot{
	SlotPose,
	SlotCostume,
	SlotPortrait,
	SlotScene,
	SlotStyle,
	SlotLighting,
	SlotHair,
	SlotAccessory,
	SlotFurniture,
	SlotAnimal,
	SlotMakeup,
}

// SourceMode controls how local packs configured via REFERENCE_TEMPLATES_DIR
// combine with the embedded cold-start pack.
type SourceMode string

const (
	SourceModeEmbedded SourceMode = "embedded"
	SourceModeMerge    SourceMode = "merge"
	SourceModeReplace  SourceMode = "replace"
)

// FacetOption describes one filter option inside a slot facet group or modality selector.
type FacetOption struct {
	ID       string `json:"id"`
	LabelKey string `json:"label_key,omitempty"`
	Label    string `json:"label,omitempty"`
	Count    int    `json:"count,omitempty"`
}

// FacetGroup describes one filterable facet dimension on a slot.
type FacetGroup struct {
	Key      string        `json:"key"`
	LabelKey string        `json:"label_key,omitempty"`
	Label    string        `json:"label,omitempty"`
	Options  []FacetOption `json:"options"`
}

// SlotSpec describes metadata and available filter facets for one template slot.
type SlotSpec struct {
	ID            Slot         `json:"id"`
	LabelKey      string       `json:"label_key"`
	DefaultAspect string       `json:"default_aspect"`
	Facets        []FacetGroup `json:"facets"`
}

// VariantSpec defines one concrete image variant inside a catalog manifest.
// A variant supplies either a bundled/local relative File or a trusted CDN URL.
type VariantSpec struct {
	Key      string `json:"key"`
	LabelKey string `json:"label_key,omitempty"`
	Label    string `json:"label,omitempty"`
	File     string `json:"file,omitempty"`
	URL      string `json:"url,omitempty"`
	Modality string `json:"modality,omitempty"`
	Angle    string `json:"angle,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	Format   string `json:"format,omitempty"`
}

// TemplateSpec defines one template group inside a catalog manifest JSON file.
type TemplateSpec struct {
	ID             string            `json:"id"`
	Slot           Slot              `json:"slot"`
	TitleKey       string            `json:"title_key,omitempty"`
	Title          string            `json:"title,omitempty"`
	TitleZH        string            `json:"title_zh,omitempty"`
	Tags           []string          `json:"tags,omitempty"`
	Facets         map[string]string `json:"facets,omitempty"`
	Aspect         string            `json:"aspect,omitempty"`
	Safety         string            `json:"safety"`
	Origin         string            `json:"origin,omitempty"`
	SortOrder      int               `json:"sort_order,omitempty"`
	DefaultVariant string            `json:"default_variant,omitempty"`
	Variants       []VariantSpec     `json:"variants"`
}

// PackManifest is the on-disk schema of catalog.json inside embedded/local/CDN manifests.
type PackManifest struct {
	Version      int            `json:"version"`
	PackName     string         `json:"pack_name,omitempty"`
	SourceRepo   string         `json:"source_repo,omitempty"`
	SourceCommit string         `json:"source_commit,omitempty"`
	License      string         `json:"license,omitempty"`
	Items        []TemplateSpec `json:"items"`
}

// VariantView is the public API shape of a template variant (omitting filesystem paths).
type VariantView struct {
	SHA256   string `json:"sha256,omitempty"`
	Key      string `json:"key"`
	LabelKey string `json:"label_key,omitempty"`
	Label    string `json:"label,omitempty"`
	URL      string `json:"url"`
	Modality string `json:"modality,omitempty"`
	Angle    string `json:"angle,omitempty"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Format   string `json:"format"`
}

// TemplateView is the public API shape of one template card returned by GET /api/reference-templates.
type TemplateView struct {
	ID             string            `json:"id"`
	Slot           Slot              `json:"slot"`
	TitleKey       string            `json:"title_key,omitempty"`
	Title          string            `json:"title,omitempty"`
	TitleZH        string            `json:"title_zh,omitempty"`
	Tags           []string          `json:"tags"`
	Facets         map[string]string `json:"facets"`
	Aspect         string            `json:"aspect"`
	Safety         string            `json:"safety"`
	Origin         string            `json:"origin"`
	SortOrder      int               `json:"sort_order"`
	DefaultVariant string            `json:"default_variant"`
	ThumbURL       string            `json:"thumb_url"`
	Variants       []VariantView     `json:"variants"`
}

// CatalogView is the response payload of GET /api/reference-templates.
type CatalogView struct {
	Slots      []SlotSpec     `json:"slots"`
	Items      []TemplateView `json:"items"`
	Total      int            `json:"total"`
	Page       int            `json:"page,omitempty"`
	PageSize   int            `json:"page_size,omitempty"`
	HasMore    bool           `json:"has_more,omitempty"`
	SlotCounts map[Slot]int   `json:"slot_counts,omitempty"`
	Modalities []FacetOption  `json:"modalities,omitempty"`
	ETag       string         `json:"etag"`
	SourceMode SourceMode     `json:"source_mode"`
}

// QueryFilter filters and optionally paginates templates in QueryCatalog.
type QueryFilter struct {
	Slot     Slot
	Q        string
	Variant  string
	Modality string
	Facets   map[string]string
	Page     int
	PageSize int
}

// AssetContent contains validated image bytes or a trusted CDN redirect target.
type AssetContent struct {
	ID          string
	Variant     string
	ContentType string
	Bytes       []byte
	CDNURL      string
	ETag        string
	Width       int
	Height      int
	Format      string
}
