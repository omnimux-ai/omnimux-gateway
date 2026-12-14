import {
  keepPreviousData,
  useInfiniteQuery,
  useQuery,
} from '@tanstack/react-query'

import { fetchReferenceTemplates } from '../api'
import type { ReferenceTemplateQuery } from '../types'

export function referenceTemplatesQueryKey(query: ReferenceTemplateQuery) {
  return [
    'reference-templates',
    query.slot ?? '',
    query.q ?? '',
    query.variant ?? '',
    query.modality ?? '',
    query.facets ?? {},
    query.page ?? 0,
    query.page_size ?? 0,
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

export function useInfiniteReferenceTemplates(
  query: Omit<ReferenceTemplateQuery, 'page'>,
  options?: { enabled?: boolean; pageSize?: number }
) {
  const pageSize = options?.pageSize ?? 24
  return useInfiniteQuery({
    queryKey: [
      'reference-templates-infinite',
      query.slot ?? '',
      query.q ?? '',
      query.variant ?? '',
      query.modality ?? '',
      query.facets ?? {},
      pageSize,
    ] as const,
    initialPageParam: 1,
    queryFn: ({ pageParam, signal }) =>
      fetchReferenceTemplates(
        {
          ...query,
          page: pageParam,
          page_size: pageSize,
        },
        signal
      ),
    getNextPageParam: (lastPage) =>
      lastPage.has_more ? (lastPage.page ?? 1) + 1 : undefined,
    enabled: options?.enabled ?? true,
    staleTime: 5 * 60_000,
    placeholderData: keepPreviousData,
  })
}

export function useReferenceTemplateCounts(enabled = true) {
  return useQuery({
    queryKey: ['reference-templates-counts'] as const,
    queryFn: ({ signal }) =>
      fetchReferenceTemplates({ page: 1, page_size: 1 }, signal),
    select: (data) => data.slot_counts ?? {},
    enabled,
    staleTime: 10 * 60_000,
  })
}
