export type ReferenceTemplateSlot =
  | 'pose'
  | 'costume'
  | 'portrait'
  | 'scene'
  | 'style'
  | 'lighting'
  | 'hair'
  | 'accessory'
  | 'furniture'
  | 'animal'

export interface ReferenceTemplateFacetOption {
  id: string
  label_key?: string
  label?: string
  count?: number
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
  modality?: string
  angle?: string
  width: number
  height: number
  format: string
}

export interface ReferenceTemplateItem {
  id: string
  revision: string
  slot: ReferenceTemplateSlot | ''
  category: string
  sub_category?: string
  media_type: 'image' | 'video' | 'audio' | 'other'
  usages: string[]
  title_key?: string
  title?: string
  title_zh?: string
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

export interface ReferenceTemplateCategory {
  id: string
  zh: string
  en: string
  sub_categories?: ReferenceTemplateCategory[]
}

export interface ReferenceTemplatePin {
  asset_id: string
  revision: string
  variant?: string
  usage: ReferenceTemplateSlot
}

export interface ResolvedReferenceTemplate {
  asset_id: string
  requested_asset_id?: string
  revision: string
  variant: string
  url: string
  title: string
}

export interface ReferenceTemplatePreset {
  id: string
  title: string
  cover_url?: string
  framing: string
  aspect_ratio: string
  selection: Record<string, string[]>
  references: ReferenceTemplatePin[]
}

export interface ReferenceTemplateCatalog {
  version: string
  categories: ReferenceTemplateCategory[]
  slots: ReferenceTemplateSlotSpec[]
  slot_counts: Partial<Record<ReferenceTemplateSlot, number>>
  presets: ReferenceTemplatePreset[]
}

export interface ReferenceTemplatePage {
  version: string
  slots: ReferenceTemplateSlotSpec[]
  items: ReferenceTemplateItem[]
  total: number
  page: number
  page_size: number
  has_more: boolean
  modalities: ReferenceTemplateFacetOption[]
}

export interface ReferenceTemplateQuery {
  slot?: ReferenceTemplateSlot
  q?: string
  shuffleSeed?: string
  variant?: string
  modality?: string
  facets?: Record<string, string>
  category?: string
  subcategory?: string
  version?: string
  page?: number
  page_size?: number
}

export interface ReferenceTemplateSelection {
  id: string
  slot: ReferenceTemplateSlot
  revision: string
  variant: string
  url: string
  thumbUrl?: string
  title: string
}
