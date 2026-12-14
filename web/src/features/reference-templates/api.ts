import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  ReferenceTemplateCatalog,
  ReferenceTemplateQuery,
} from './types'

export async function fetchReferenceTemplates(
  query: ReferenceTemplateQuery = {},
  signal?: AbortSignal
): Promise<ReferenceTemplateCatalog> {
  const params: Record<string, string> = {}
  if (query.slot) {
    params.slot = query.slot
  }
  if (query.q?.trim()) {
    params.q = query.q.trim()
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
  const response = await api.get('/api/reference-templates', {
    params,
    signal,
  })
  const payload = requireServerSuccess(
    response.data as Record<string, unknown>
  ) as unknown as {
    success: boolean
    data?: ReferenceTemplateCatalog
  }
  return (
    payload.data ?? {
      slots: [],
      items: [],
      total: 0,
      etag: '',
      source_mode: 'embedded',
    }
  )
}
