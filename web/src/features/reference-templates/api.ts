import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  ReferenceTemplateCatalog,
  ReferenceTemplateItem,
  ReferenceTemplatePage,
  ReferenceTemplatePin,
  ReferenceTemplateQuery,
  ResolvedReferenceTemplate,
} from './types'

const CATALOG_ROOT = '/api/assets/v1'
const PUBLIC_CATALOG_OPTIONS = {
  // Query cancellation owns these public reads. The shared Axios GET
  // deduplication could otherwise reuse a request with a cancelled signal.
  disableDuplicate: true,
  headers: { 'Cache-Control': 'no-cache' },
  skipAuthRefresh: true,
  skipErrorHandler: true,
} as const

function requireCatalogData<T>(payload: { success: boolean; data?: T }): T {
  const data = requireServerSuccess(payload)?.data
  if (!data) throw new Error('Asset catalog response is incomplete')
  return data
}

function requireCatalogVersion(actual: string, requested?: string): void {
  if (!actual) throw new Error('Asset catalog response is missing its version')
  if (requested && actual !== requested) {
    throw Object.assign(new Error('Asset catalog has changed'), { status: 409 })
  }
}

function isSelectableImage(item: ReferenceTemplateItem): boolean {
  return Boolean(
    item.id &&
    item.revision &&
    item.media_type === 'image' &&
    item.variants?.length > 0
  )
}

export async function fetchReferenceTemplateCatalog(
  signal?: AbortSignal
): Promise<ReferenceTemplateCatalog> {
  const response = await api.get<{
    success: boolean
    data?: ReferenceTemplateCatalog
  }>(`${CATALOG_ROOT}/catalog`, {
    ...PUBLIC_CATALOG_OPTIONS,
    params: { surface: 'web' },
    signal,
  })
  const catalog = requireCatalogData(response.data)
  requireCatalogVersion(catalog.version)
  return catalog
}

export async function fetchReferenceTemplates(
  query: ReferenceTemplateQuery = {},
  signal?: AbortSignal
): Promise<ReferenceTemplatePage> {
  const params: Record<string, string> = { surface: 'web', media_type: 'image' }
  if (query.slot) {
    params.usage = query.slot
  }
  if (query.version) params.version = query.version
  if (query.category) params.category = query.category
  if (query.subcategory) params.subcategory = query.subcategory
  if (query.q?.trim()) {
    params.q = query.q.trim()
  } else if (query.shuffleSeed) {
    params.shuffle_seed = query.shuffleSeed
  }
  if (query.variant?.trim()) {
    params.variant = query.variant.trim()
  }
  if (query.modality?.trim()) {
    params.modality = query.modality.trim()
  }
  if (query.page && query.page > 0) {
    params.page = String(query.page)
  }
  if (query.page_size && query.page_size > 0) {
    params.page_size = String(query.page_size)
  }
  if (query.facets) {
    for (const [key, value] of Object.entries(query.facets)) {
      const clean = value.trim()
      if (clean && clean !== 'all') {
        params[`facet.${key}`] = clean
      }
    }
  }
  const response = await api.get<{
    success: boolean
    data?: ReferenceTemplatePage
  }>(`${CATALOG_ROOT}/items`, {
    ...PUBLIC_CATALOG_OPTIONS,
    params,
    signal,
  })
  const page = requireCatalogData(response.data)
  requireCatalogVersion(page.version, query.version)
  return {
    ...page,
    items: page.items.filter(isSelectableImage),
  }
}

export async function fetchReferenceTemplateItem(
  id: string,
  version: string,
  signal?: AbortSignal
): Promise<ReferenceTemplateItem> {
  const response = await api.get<{
    success: boolean
    data?: { version: string; item: ReferenceTemplateItem }
  }>(`${CATALOG_ROOT}/items/${encodeURIComponent(id)}`, {
    ...PUBLIC_CATALOG_OPTIONS,
    params: { surface: 'web', version },
    signal,
  })
  const detail = requireCatalogData(response.data)
  requireCatalogVersion(detail.version, version)
  if (!isSelectableImage(detail.item)) {
    throw new Error('Asset detail has no selectable image')
  }
  return detail.item
}

export async function resolveReferenceTemplateMedia(
  items: readonly ReferenceTemplatePin[],
  signal?: AbortSignal
): Promise<ResolvedReferenceTemplate[]> {
  const response = await api.post<{
    success: boolean
    data?: { version: string; items: ResolvedReferenceTemplate[] }
  }>(
    `${CATALOG_ROOT}/resolve`,
    { surface: 'web', items },
    {
      skipAuthRefresh: true,
      skipErrorHandler: true,
      signal,
    }
  )
  const resolved = requireCatalogData(response.data).items
  if (
    resolved.length !== items.length ||
    resolved.some((item, index) => {
      const pin = items[index]
      return (
        !item.url ||
        (item.asset_id !== pin.asset_id &&
          item.requested_asset_id !== pin.asset_id) ||
        item.revision !== pin.revision ||
        (Boolean(pin.variant) && item.variant !== pin.variant)
      )
    })
  ) {
    throw new Error('Asset catalog returned a different media reference')
  }
  return resolved
}
