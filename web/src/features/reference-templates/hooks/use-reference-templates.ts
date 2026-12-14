import { keepPreviousData, useQuery } from '@tanstack/react-query'

import { fetchReferenceTemplates } from '../api'
import type { ReferenceTemplateQuery } from '../types'

export function referenceTemplatesQueryKey(query: ReferenceTemplateQuery) {
  return [
    'reference-templates',
    query.slot ?? '',
    query.q ?? '',
    query.variant ?? '',
    query.facets ?? {},
  ] as const
}

export function useReferenceTemplates(
  query: ReferenceTemplateQuery,
  options?: { enabled?: boolean }
) {
  return useQuery({
    queryKey: referenceTemplatesQueryKey(query),
    queryFn: ({ signal }) => fetchReferenceTemplates(query, signal),
    enabled: options?.enabled ?? true,
    staleTime: 5 * 60_000,
    placeholderData: keepPreviousData,
  })
}
