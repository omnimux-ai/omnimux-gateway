export type ReferenceTemplateSlot =
  | 'pose'
  | 'costume'
  | 'portrait'
  | 'scene'
  | 'style'
  | 'accessory'

export interface ReferenceTemplateFacetOption {
  id: string
  label_key?: string
  label?: string
}

export interface ReferenceTemplateFacetGroup {
  key: string
  label_key?: string
  label?: string
  options: ReferenceTemplateFacetOption[]
}

export interface ReferenceTemplateSlotSpec {
  id: ReferenceTemplateSlot
  label_key: string
  default_aspect: string
  facets: ReferenceTemplateFacetGroup[]
}

export interface ReferenceTemplateVariant {
  key: string
  label_key?: string
  label?: string
  url: string
  width: number
  height: number
  format: string
}

export interface ReferenceTemplateItem {
  id: string
  slot: ReferenceTemplateSlot
  title_key?: string
  title?: string
  tags: string[]
  facets: Record<string, string>
  aspect: string
  safety: string
  origin: string
  sort_order: number
  default_variant: string
  thumb_url: string
  variants: ReferenceTemplateVariant[]
}

export interface ReferenceTemplateCatalog {
  slots: ReferenceTemplateSlotSpec[]
  items: ReferenceTemplateItem[]
  total: number
  etag: string
  source_mode: 'embedded' | 'merge' | 'replace'
}

export interface ReferenceTemplateQuery {
  slot?: ReferenceTemplateSlot
  q?: string
  variant?: string
  facets?: Record<string, string>
}

export interface ReferenceTemplateSelection {
  id: string
  slot: ReferenceTemplateSlot
  variant: string
  url: string
  title: string
}
