import {
  skipToken,
  useInfiniteQuery,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useCallback, useEffect, useMemo, useState } from 'react'

import { getServerErrorStatus } from '@/lib/server-error-message'

import {
  fetchReferenceTemplateCatalog,
  fetchReferenceTemplateItem,
  fetchReferenceTemplates,
} from '../api'
import type { ReferenceTemplateQuery } from '../types'

const CATALOG_KEY = ['public-reference-catalog', 'web'] as const
const CATALOG_STALE_MS = 5 * 60_000
const CATALOG_GC_MS = 15 * 60_000
const CATALOG_META = { errorToast: false, fullPageError: false } as const

export function useReferenceTemplateShuffleSeed(open: boolean) {
  const [browse, setBrowse] = useState<{ open: boolean; seed?: string }>({
    open: false,
  })
  if (open !== browse.open) {
    setBrowse({
      open,
      seed: open
        ? crypto.getRandomValues(new Uint32Array(4)).join('-')
        : browse.seed,
    })
  }
  return browse.seed
}

export function useReferenceTemplateCatalog(enabled = true) {
  return useQuery({
    queryKey: CATALOG_KEY,
    queryFn: ({ signal }) => fetchReferenceTemplateCatalog(signal),
    enabled,
    staleTime: CATALOG_STALE_MS,
    gcTime: CATALOG_GC_MS,
    meta: CATALOG_META,
  })
}

export function useReferenceTemplateItem(
  id: string | undefined,
  version: string | undefined
) {
  return useQuery({
    queryKey: ['public-reference-item', 'web', id, version],
    queryFn:
      id && version
        ? ({ signal }) => fetchReferenceTemplateItem(id, version, signal)
        : skipToken,
    staleTime: CATALOG_STALE_MS,
    gcTime: CATALOG_GC_MS,
    retry: false,
    meta: CATALOG_META,
  })
}

interface PageCursor {
  page: number
  version?: string
}

export function useInfiniteReferenceTemplates(
  query: Omit<ReferenceTemplateQuery, 'page' | 'version' | 'page_size'>,
  options?: { enabled?: boolean; pageSize?: number }
) {
  const client = useQueryClient()
  const pageSize = options?.pageSize ?? 24
  const key = useMemo(
    () => ['public-reference-pages', 'web', query, pageSize] as const,
    [query, pageSize]
  )
  const result = useInfiniteQuery({
    queryKey: key,
    initialPageParam: { page: 1 } as PageCursor,
    queryFn: ({ pageParam, signal }) =>
      fetchReferenceTemplates(
        {
          ...query,
          ...pageParam,
          page_size: pageSize,
        },
        signal
      ),
    getNextPageParam: (lastPage) =>
      lastPage.has_more
        ? { page: lastPage.page + 1, version: lastPage.version }
        : undefined,
    enabled: options?.enabled ?? true,
    staleTime: CATALOG_STALE_MS,
    gcTime: CATALOG_GC_MS,
    retry: false,
    meta: CATALOG_META,
  })

  const reload = useCallback(() => {
    void client.invalidateQueries({ queryKey: CATALOG_KEY, exact: true })
    return client.resetQueries({ queryKey: key, exact: true })
  }, [client, key])
  useEffect(() => {
    if (getServerErrorStatus(result.error) === 409) void reload()
  }, [result.error, reload])

  return { ...result, reload }
}
