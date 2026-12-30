import { Loader2, Maximize2, Search, Sparkles } from 'lucide-react'
import {
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { getServerErrorStatus } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import {
  useInfiniteReferenceTemplates,
  useReferenceTemplateCatalog,
  useReferenceTemplateItem,
} from '../hooks/use-reference-templates'
import type {
  ReferenceTemplateFacetGroup,
  ReferenceTemplateFacetOption,
  ReferenceTemplateItem,
  ReferenceTemplateSelection,
  ReferenceTemplateSlot,
  ReferenceTemplateVariant,
} from '../types'

interface ReferenceTemplateBrowserProps {
  slot: ReferenceTemplateSlot
  selectedUrl?: string
  selectedUrls?: string[]
  searchQuery?: string
  shuffleSeed?: string
  hideSearchInput?: boolean
  onSearchReset?: () => void
  onSelect: (selection: ReferenceTemplateSelection) => void
  defaultVariant?: string
  compact?: boolean
  className?: string
}

const MODALITY_LABELS: Record<string, string> = {
  clay: 'Clay',
  line: 'Line art',
  depth: 'Depth map',
  photo: 'Photo',
}

const ANGLE_SHORT_KEYS: Record<string, string> = {
  front: 'Front',
  diag: '3/4',
  side: 'Side',
  back: 'Back view',
  eye: 'Eye level',
  above: 'High angle',
  below: 'Low angle',
}

function resolveItemTitle(
  item: ReferenceTemplateItem,
  t: (key: string) => string,
  lang: string
): string {
  if (item.title_key) {
    const translated = t(item.title_key)
    if (translated && translated !== item.title_key) {
      return translated
    }
  }
  if (lang.toLowerCase().startsWith('zh') && item.title_zh) {
    return item.title_zh
  }
  return item.title || item.title_key || item.title_zh || item.id
}

function resolveVariantLabel(
  variant: ReferenceTemplateVariant,
  t: (key: string) => string
): string {
  if (variant.angle && ANGLE_SHORT_KEYS[variant.angle]) {
    return t(ANGLE_SHORT_KEYS[variant.angle])
  }
  if (variant.label_key) {
    return t(variant.label_key)
  }
  return variant.label || variant.key
}

function resolveFacetOptionLabel(
  opt: ReferenceTemplateFacetOption,
  t: (key: string) => string
): string {
  if (opt.label_key) {
    return t(opt.label_key)
  }
  return opt.label || opt.id
}

function variantsForModality(
  item: ReferenceTemplateItem,
  activeModality: string
): ReferenceTemplateVariant[] {
  if (!activeModality) {
    return item.variants
  }
  const hasModalityMeta = item.variants.some((v) => Boolean(v.modality))
  if (hasModalityMeta) {
    const matched = item.variants.filter((v) => v.modality === activeModality)
    if (matched.length > 0) {
      return matched
    }
  }
  const byKey = item.variants.filter((v) => v.key === activeModality)
  return byKey.length > 0 ? byKey : item.variants
}

function activeVariantForItem(
  item: ReferenceTemplateItem,
  activeModality: string,
  perItemVariant: Record<string, string>
): ReferenceTemplateVariant {
  const pool = variantsForModality(item, activeModality)
  const override = perItemVariant[item.id]
  if (override) {
    const matched = pool.find((v) => v.key === override)
    if (matched) {
      return matched
    }
  }
  return (
    pool.find((v) => v.key === item.default_variant) ??
    pool.find((v) => v.angle === 'front') ??
    pool[0]
  )
}

const ASPECT_CLASSES: Record<string, string> = {
  '4:3': 'aspect-[4/3]',
  '1:1': 'aspect-square',
  '3:4': 'aspect-[3/4]',
}

const COMPACT_SKELETON_KEYS = ['s1', 's2', 's3', 's4', 's5', 's6']
const FULL_SKELETON_KEYS = ['s1', 's2', 's3', 's4', 's5', 's6', 's7', 's8']
const EAGER_TEMPLATE_CARDS = 8
const MAX_WARMED_THUMB_URLS = 500
const warmedThumbUrls = new Set<string>()

function warmThumbUrls(urls: readonly string[]): void {
  if (typeof window === 'undefined' || typeof Image === 'undefined') return
  for (const raw of urls) {
    const url = raw.trim()
    if (!url || warmedThumbUrls.has(url)) continue
    warmedThumbUrls.add(url)
    if (warmedThumbUrls.size > MAX_WARMED_THUMB_URLS) {
      const oldest = warmedThumbUrls.values().next().value
      if (oldest !== undefined) warmedThumbUrls.delete(oldest)
    }
    const img = new window.Image()
    img.decoding = 'async'
    img.src = url
  }
}

export function ReferenceTemplateBrowser(props: ReferenceTemplateBrowserProps) {
  const { t, i18n } = useTranslation()
  const lang = i18n.language || i18n.resolvedLanguage || 'en'
  const [searchText, setSearchText] = useState('')
  const [debouncedQuery, setDebouncedQuery] = useState('')
  const [facets, setFacets] = useState<Record<string, string>>({})
  const [serverModality, setServerModality] = useState<string>('')
  const [localVariant, setLocalVariant] = useState<string>(
    props.defaultVariant ?? (props.slot === 'pose' ? 'mannequin' : '')
  )
  const [perItemVariant, setPerItemVariant] = useState<Record<string, string>>(
    {}
  )
  const [subcategory, setSubcategory] = useState('')
  const [previewSelection, setPreviewSelection] = useState<{
    item: ReferenceTemplateItem
    version: string
  } | null>(null)
  const [previewVariantKey, setPreviewVariantKey] = useState<string>('')
  const loadMoreRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    setSearchText('')
    setDebouncedQuery('')
    setFacets({})
    setSubcategory('')
    setPerItemVariant({})
    setServerModality('')
    setPreviewSelection(null)
    setLocalVariant(
      props.defaultVariant ?? (props.slot === 'pose' ? 'mannequin' : '')
    )
  }, [props.slot, props.defaultVariant])

  const effectiveSearch =
    props.searchQuery !== undefined ? props.searchQuery : searchText

  useEffect(() => {
    const clean = effectiveSearch.trim()
    if (!clean) {
      setDebouncedQuery('')
      return
    }
    const timer = window.setTimeout(() => setDebouncedQuery(clean), 200)
    return () => window.clearTimeout(timer)
  }, [effectiveSearch])

  const { data: catalog } = useReferenceTemplateCatalog(
    props.slot === 'scene' || props.slot === 'style'
  )
  const query = useMemo(
    () => ({
      slot: props.slot,
      q: debouncedQuery,
      shuffleSeed: debouncedQuery ? undefined : props.shuffleSeed,
      modality: serverModality,
      facets,
      category: subcategory ? props.slot : undefined,
      subcategory,
    }),
    [
      props.slot,
      debouncedQuery,
      props.shuffleSeed,
      serverModality,
      facets,
      subcategory,
    ]
  )
  const {
    data,
    isLoading,
    isError,
    refetch,
    hasNextPage,
    isFetchNextPageError,
    isFetchingNextPage,
    fetchNextPage,
    reload,
  } = useInfiniteReferenceTemplates(query)

  const firstPage = data?.pages[0]
  const detail = useReferenceTemplateItem(
    previewSelection?.item.id,
    previewSelection?.version
  )
  const previewIsOutdated = Boolean(
    firstPage &&
    previewSelection &&
    firstPage.version !== previewSelection.version
  )
  const previewItem = previewIsOutdated ? undefined : detail.data
  useEffect(() => {
    const staleVersion = getServerErrorStatus(detail.error) === 409
    if (!staleVersion && !previewIsOutdated) return
    setPreviewSelection(null)
    if (staleVersion) void reload()
  }, [detail.error, previewIsOutdated, reload])

  const items = useMemo(() => {
    const list: ReferenceTemplateItem[] = []
    const seen = new Set<string>()
    for (const page of data?.pages ?? []) {
      for (const item of page.items) {
        if (seen.has(item.id)) continue
        seen.add(item.id)
        list.push(item)
      }
    }
    return list
  }, [data?.pages])

  const slotSpec = useMemo(
    () => firstPage?.slots?.find((entry) => entry.id === props.slot),
    [firstPage?.slots, props.slot]
  )
  const taxonomySubcategories = useMemo(() => {
    if (
      (props.slot !== 'scene' && props.slot !== 'style') ||
      catalog?.version !== firstPage?.version
    ) {
      return []
    }
    return (
      catalog?.categories.find((entry) => entry.id === props.slot)
        ?.sub_categories ?? []
    )
  }, [props.slot, catalog, firstPage?.version])
  const filterGroups = useMemo<ReferenceTemplateFacetGroup[]>(() => {
    const groups = (slotSpec?.facets ?? []).filter(
      (group) => group.key !== 'style_kind'
    )
    if (taxonomySubcategories.length < 2) return groups
    return [
      ...groups.filter((group) => group.key !== 'category'),
      {
        key: 'category',
        label_key: 'Category',
        options: taxonomySubcategories.map((category) => ({
          id: category.id,
          label: lang.toLowerCase().startsWith('zh')
            ? category.zh
            : category.en,
        })),
      },
    ]
  }, [lang, slotSpec, taxonomySubcategories])

  const serverModalities = useMemo(
    () => (props.slot === 'pose' ? (firstPage?.modalities ?? []) : []),
    [props.slot, firstPage?.modalities]
  )

  const fallbackVariants = useMemo(() => {
    if (
      props.slot !== 'pose' ||
      serverModalities.length > 0 ||
      items.length === 0
    ) {
      return []
    }
    const ordered: ReferenceTemplateVariant[] = []
    const seen = new Set<string>()
    for (const item of items) {
      if (item.variants.length < 2) continue
      for (const variant of item.variants) {
        if (!seen.has(variant.key)) {
          seen.add(variant.key)
          ordered.push(variant)
        }
      }
    }
    return ordered
  }, [props.slot, serverModalities.length, items])

  const selectedSet = useMemo(() => {
    const set = new Set<string>()
    if (props.selectedUrl) set.add(props.selectedUrl)
    for (const u of props.selectedUrls ?? []) {
      if (u) set.add(u)
    }
    return set
  }, [props.selectedUrl, props.selectedUrls])

  const totalCount = firstPage?.total ?? items.length
  const hasFilters =
    effectiveSearch.trim().length > 0 ||
    Boolean(subcategory) ||
    Object.values(facets).some((value) => Boolean(value && value !== 'all'))

  const activePoseMode =
    serverModalities.length > 0
      ? serverModality || serverModalities[0]?.id || 'clay'
      : localVariant

  useEffect(() => {
    const sentinel = loadMoreRef.current
    if (
      !sentinel ||
      !hasNextPage ||
      isFetchingNextPage ||
      isFetchNextPageError
    ) {
      return
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          void fetchNextPage()
        }
      },
      { rootMargin: '480px' }
    )
    observer.observe(sentinel)
    return () => observer.disconnect()
  }, [hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage])

  useEffect(() => {
    if (items.length <= EAGER_TEMPLATE_CARDS) return
    const candidates = items
      .slice(EAGER_TEMPLATE_CARDS, EAGER_TEMPLATE_CARDS + 16)
      .map((item) => item.thumb_url)
      .filter((url): url is string => Boolean(url))
    if (candidates.length === 0) return
    const rafId = window.requestAnimationFrame(() => warmThumbUrls(candidates))
    return () => window.cancelAnimationFrame(rafId)
  }, [items])

  const handleReset = () => {
    setSearchText('')
    setDebouncedQuery('')
    setFacets({})
    setSubcategory('')
    setServerModality('')
    props.onSearchReset?.()
  }

  const openLightbox = (
    item: ReferenceTemplateItem,
    currentVariant: ReferenceTemplateVariant
  ) => {
    if (!firstPage) return
    setPreviewSelection({ item, version: firstPage.version })
    setPreviewVariantKey(currentVariant.key)
  }

  const gridClassName = cn(
    'grid gap-2.5',
    props.compact
      ? 'grid-cols-2 sm:grid-cols-3 lg:grid-cols-4'
      : 'grid-cols-2 sm:grid-cols-4'
  )

  let bodyContent: React.ReactNode
  if (isLoading) {
    const skeletonKeys = props.compact
      ? COMPACT_SKELETON_KEYS
      : FULL_SKELETON_KEYS
    bodyContent = (
      <div className={gridClassName}>
        {skeletonKeys.map((key) => (
          <Skeleton key={key} className='aspect-[3/4] w-full rounded-xl' />
        ))}
      </div>
    )
  } else if (isError && items.length === 0) {
    bodyContent = (
      <EmptyState
        className='min-h-[180px]'
        icon={Sparkles}
        title={t('Failed to load reference templates')}
        action={
          <Button size='sm' variant='outline' onClick={() => void refetch()}>
            {t('Retry')}
          </Button>
        }
      />
    )
  } else if (items.length === 0) {
    bodyContent = (
      <EmptyState
        className='min-h-[180px]'
        icon={Sparkles}
        title={t('No matching templates')}
        action={
          hasFilters ? (
            <Button size='sm' variant='outline' onClick={handleReset}>
              {t('Reset')}
            </Button>
          ) : undefined
        }
      />
    )
  } else {
    bodyContent = (
      <div className='flex flex-col gap-3'>
        <div className={gridClassName}>
          {items.map((item, index) => {
            const activeVariant = activeVariantForItem(
              item,
              activePoseMode,
              perItemVariant
            )
            const cardVariants =
              props.slot === 'pose'
                ? variantsForModality(item, activePoseMode)
                : item.variants
            const title = resolveItemTitle(item, t, lang)
            const isSelected =
              selectedSet.has(activeVariant.url) ||
              item.variants.some((v) => selectedSet.has(v.url))
            const showCardVariants = cardVariants.length > 1
            const cardImage = perItemVariant[item.id]
              ? activeVariant.url
              : item.thumb_url
            const aspectClass = ASPECT_CLASSES[item.aspect] ?? 'aspect-[3/4]'

            return (
              <div
                key={item.id}
                className={cn(
                  'bg-card group flex flex-col overflow-hidden rounded-xl border transition-all',
                  isSelected
                    ? 'border-primary ring-primary/25 ring-2'
                    : 'border-border/70 hover:border-border'
                )}
              >
                <div className='relative w-full overflow-hidden'>
                  <button
                    type='button'
                    onClick={() => {
                      if (!cardImage) {
                        openLightbox(item, activeVariant)
                        return
                      }
                      props.onSelect({
                        id: item.id,
                        slot: props.slot,
                        revision: item.revision,
                        variant: activeVariant.key,
                        url: activeVariant.url,
                        thumbUrl:
                          activeVariant.key === item.default_variant
                            ? item.thumb_url || activeVariant.url
                            : activeVariant.url,
                        title,
                      })
                    }}
                    className='w-full cursor-pointer text-left focus-visible:outline-none'
                    aria-label={cardImage ? title : `${t('Preview')} ${title}`}
                    aria-pressed={isSelected}
                  >
                    <div
                      className={cn(
                        'bg-muted relative w-full overflow-hidden',
                        aspectClass
                      )}
                    >
                      {cardImage ? (
                        <TemplateCardImage
                          primarySrc={cardImage}
                          fallbackSrc={activeVariant.url}
                          alt={title}
                          eager={index < EAGER_TEMPLATE_CARDS}
                          fetchPriority={
                            index < EAGER_TEMPLATE_CARDS ? 'high' : undefined
                          }
                        />
                      ) : (
                        <span className='text-foreground flex h-full items-center justify-center gap-1 text-xs'>
                          <Maximize2 className='size-3' aria-hidden='true' />
                          {t('Preview')}
                        </span>
                      )}
                    </div>
                  </button>

                  {cardImage ? (
                    <button
                      type='button'
                      onClick={() => openLightbox(item, activeVariant)}
                      aria-label={`${t('Preview')} ${title}`}
                      title={t('Preview')}
                      className='bg-background/85 text-foreground hover:bg-background absolute top-1.5 right-1.5 inline-flex size-11 items-center justify-center rounded-full p-1.5 opacity-90 backdrop-blur-xs transition-opacity md:size-auto md:opacity-0 md:group-hover:opacity-100 md:focus-visible:opacity-100'
                    >
                      <Maximize2 className='size-3' aria-hidden='true' />
                    </button>
                  ) : null}
                </div>

                <div className='flex flex-col gap-1 px-2.5 py-2'>
                  <span className='truncate text-xs font-medium' title={title}>
                    {title}
                  </span>
                  {showCardVariants ? (
                    <div className='flex flex-wrap items-center gap-1'>
                      {cardVariants.slice(0, 4).map((variant) => {
                        const picked = activeVariant.key === variant.key
                        const vLabel = resolveVariantLabel(variant, t)
                        return (
                          <button
                            key={variant.key}
                            type='button'
                            aria-pressed={picked}
                            onClick={() =>
                              setPerItemVariant((prev) => ({
                                ...prev,
                                [item.id]: variant.key,
                              }))
                            }
                            className={cn(
                              'min-h-11 min-w-11 rounded px-1.5 py-0.5 text-xs font-medium transition-colors md:min-h-6 md:min-w-0 md:text-[10px]',
                              picked
                                ? 'bg-primary/15 text-foreground'
                                : 'text-muted-foreground hover:text-foreground'
                            )}
                          >
                            {vLabel}
                          </button>
                        )
                      })}
                    </div>
                  ) : null}
                </div>
              </div>
            )
          })}
        </div>

        <div
          ref={loadMoreRef}
          className='flex items-center justify-between gap-2 py-1'
        >
          <span className='text-muted-foreground text-[11px] tabular-nums'>
            {items.length} / {totalCount}
          </span>
          {hasNextPage ? (
            <Button
              type='button'
              size='sm'
              variant='outline'
              disabled={isFetchingNextPage}
              onClick={() => void fetchNextPage()}
              className='h-11 text-xs md:h-7'
            >
              {isFetchingNextPage ? (
                <Loader2
                  className='mr-1.5 size-3 animate-spin'
                  aria-hidden='true'
                />
              ) : null}
              {isFetchNextPageError ? t('Retry') : t('Load more')}
            </Button>
          ) : null}
        </div>
      </div>
    )
  }

  const activeLightboxVariant = previewItem
    ? (previewItem.variants.find((v) => v.key === previewVariantKey) ??
      previewItem.variants[0])
    : null
  const lightboxTitle = previewSelection
    ? resolveItemTitle(previewSelection.item, t, lang)
    : ''
  const lightboxModalities = useMemo(() => {
    if (!previewItem) return []
    const out: string[] = []
    for (const v of previewItem.variants) {
      if (v.modality && !out.includes(v.modality)) out.push(v.modality)
    }
    return out
  }, [previewItem])

  let previewFooter: React.ReactNode = null
  if (previewItem && activeLightboxVariant) {
    previewFooter = (
      <Button
        type='button'
        onClick={() => {
          props.onSelect({
            id: previewItem.id,
            slot: props.slot,
            revision: previewItem.revision,
            variant: activeLightboxVariant.key,
            url: activeLightboxVariant.url,
            thumbUrl:
              activeLightboxVariant.key === previewItem.default_variant
                ? previewItem.thumb_url || activeLightboxVariant.url
                : activeLightboxVariant.url,
            title: lightboxTitle,
          })
          setPreviewSelection(null)
        }}
      >
        {t('Use template')}
      </Button>
    )
  } else if (detail.isError) {
    previewFooter = (
      <Button type='button' onClick={() => void detail.refetch()}>
        {t('Retry')}
      </Button>
    )
  }

  let modalityToggle: React.ReactNode = null
  if (serverModalities.length > 1) {
    modalityToggle = (
      <div
        role='radiogroup'
        aria-label={t('Template type')}
        className='bg-muted inline-flex items-center rounded-full p-0.5'
      >
        {serverModalities.map((mod) => {
          const active = (serverModality || serverModalities[0].id) === mod.id
          return (
            <button
              key={mod.id}
              type='button'
              role='radio'
              aria-checked={active}
              onClick={() => {
                setServerModality(mod.id)
                setPerItemVariant({})
              }}
              className={cn(
                'rounded-full px-2.5 py-1 text-xs font-medium transition-colors',
                active
                  ? 'bg-background text-foreground shadow-xs'
                  : 'text-muted-foreground hover:text-foreground'
              )}
            >
              {resolveFacetOptionLabel(mod, t)}
            </button>
          )
        })}
      </div>
    )
  } else if (fallbackVariants.length > 1) {
    modalityToggle = (
      <div
        role='radiogroup'
        aria-label={t('Template type')}
        className='bg-muted inline-flex items-center rounded-full p-0.5'
      >
        {fallbackVariants.map((variant) => {
          const active =
            (localVariant || fallbackVariants[0].key) === variant.key
          return (
            <button
              key={variant.key}
              type='button'
              role='radio'
              aria-checked={active}
              onClick={() => {
                setLocalVariant(variant.key)
                setPerItemVariant({})
              }}
              className={cn(
                'rounded-full px-2.5 py-1 text-xs font-medium transition-colors',
                active
                  ? 'bg-background text-foreground shadow-xs'
                  : 'text-muted-foreground hover:text-foreground'
              )}
            >
              {variant.label_key
                ? t(variant.label_key)
                : variant.label || variant.key}
            </button>
          )
        })}
      </div>
    )
  }

  return (
    <div className={cn('flex flex-col gap-3', props.className)}>
      {!props.hideSearchInput || modalityToggle ? (
        <div className='flex flex-wrap items-center gap-2'>
          {!props.hideSearchInput ? (
            <div className='relative min-w-[180px] flex-1'>
              <Search
                aria-hidden='true'
                className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2'
              />
              <Input
                type='search'
                value={searchText}
                onChange={(event) => setSearchText(event.target.value)}
                placeholder={t('Search templates')}
                aria-label={t('Search templates')}
                className='h-11 pl-8 text-sm md:h-8 md:text-xs'
              />
            </div>
          ) : null}

          {modalityToggle}
        </div>
      ) : null}

      {filterGroups.length > 0 ? (
        <div className='flex flex-col gap-1.5'>
          {filterGroups.map((group) => {
            const isSubcategory =
              group.key === 'category' && taxonomySubcategories.length >= 2
            const activeValue = isSubcategory
              ? subcategory
              : (facets[group.key] ?? '')
            const selectFilter = (value: string) => {
              if (isSubcategory) {
                setSubcategory(value)
              } else {
                setFacets((current) => ({ ...current, [group.key]: value }))
              }
            }
            return (
              <div
                key={group.key}
                className='flex flex-wrap items-center gap-1.5'
                aria-label={group.label_key ? t(group.label_key) : group.label}
              >
                <span className='text-muted-foreground shrink-0 text-[11px] font-medium'>
                  {group.label_key ? t(group.label_key) : group.label}
                </span>
                <button
                  type='button'
                  aria-pressed={!activeValue}
                  onClick={() => selectFilter('')}
                  className={cn(
                    'min-h-11 shrink-0 rounded-full border px-2.5 py-0.5 text-xs font-medium transition-colors md:min-h-6 md:text-[11px]',
                    !activeValue
                      ? 'border-primary/50 bg-primary/10 text-foreground'
                      : 'border-border/70 text-muted-foreground hover:text-foreground'
                  )}
                >
                  {t('All')}
                </button>
                {group.options.map((opt) => {
                  const selected = activeValue === opt.id
                  const label = resolveFacetOptionLabel(opt, t)
                  return (
                    <button
                      key={opt.id}
                      type='button'
                      aria-pressed={selected}
                      onClick={() => selectFilter(selected ? '' : opt.id)}
                      className={cn(
                        'min-h-11 shrink-0 rounded-full border px-2.5 py-0.5 text-xs font-medium transition-colors md:min-h-6 md:text-[11px]',
                        selected
                          ? 'border-primary/50 bg-primary/10 text-foreground'
                          : 'border-border/70 text-muted-foreground hover:text-foreground'
                      )}
                    >
                      {label}
                    </button>
                  )
                })}
              </div>
            )
          })}
        </div>
      ) : null}

      {bodyContent}

      <Dialog
        open={Boolean(previewSelection)}
        onOpenChange={(open) => {
          if (!open) setPreviewSelection(null)
        }}
        title={lightboxTitle}
        contentClassName='sm:max-w-2xl [&>[data-slot=dialog-close]]:size-11'
        footer={previewFooter}
      >
        {previewItem && activeLightboxVariant ? (
          <div className='flex flex-col gap-3'>
            <div className='bg-muted/50 flex max-h-[58dvh] items-center justify-center overflow-hidden rounded-xl'>
              <img
                src={activeLightboxVariant.url}
                alt={lightboxTitle}
                className='max-h-[58dvh] w-auto object-contain'
              />
            </div>

            {lightboxModalities.length > 1 ? (
              <div className='flex flex-wrap items-center gap-1.5'>
                {lightboxModalities.map((mod) => {
                  const active = activeLightboxVariant.modality === mod
                  return (
                    <button
                      key={mod}
                      type='button'
                      aria-pressed={active}
                      onClick={() => {
                        const matchSameAngle = previewItem.variants.find(
                          (v) =>
                            v.modality === mod &&
                            v.angle === activeLightboxVariant.angle
                        )
                        const firstInMod = previewItem.variants.find(
                          (v) => v.modality === mod
                        )
                        const target = matchSameAngle ?? firstInMod
                        if (target) setPreviewVariantKey(target.key)
                      }}
                      className={cn(
                        'rounded-full border px-2.5 py-1 text-xs font-medium transition-colors',
                        active
                          ? 'border-primary bg-primary/15 text-foreground'
                          : 'border-border text-muted-foreground hover:text-foreground'
                      )}
                    >
                      {t(MODALITY_LABELS[mod] ?? mod)}
                    </button>
                  )
                })}
              </div>
            ) : null}

            {previewItem.variants.length > 1 ? (
              <div className='flex flex-wrap items-center gap-1.5'>
                {variantsForModality(
                  previewItem,
                  activeLightboxVariant.modality ?? ''
                ).map((variant) => {
                  const active = activeLightboxVariant.key === variant.key
                  return (
                    <button
                      key={variant.key}
                      type='button'
                      aria-pressed={active}
                      onClick={() => setPreviewVariantKey(variant.key)}
                      className={cn(
                        'rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors',
                        active
                          ? 'border-primary bg-primary/15 text-foreground'
                          : 'border-border text-muted-foreground hover:text-foreground'
                      )}
                    >
                      {resolveVariantLabel(variant, t)}
                    </button>
                  )
                })}
              </div>
            ) : null}
          </div>
        ) : (
          !detail.isError && <Skeleton className='aspect-[4/3] w-full' />
        )}
      </Dialog>
    </div>
  )
}

interface TemplateCardImageProps {
  primarySrc: string
  fallbackSrc?: string
  alt: string
  eager?: boolean
  fetchPriority?: 'high' | 'auto'
}

function TemplateCardImageInner(props: TemplateCardImageProps) {
  const imgRef = useRef<HTMLImageElement>(null)
  const [usedFallback, setUsedFallback] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [failed, setFailed] = useState(false)

  const activeSrc =
    usedFallback && props.fallbackSrc ? props.fallbackSrc : props.primarySrc

  useLayoutEffect(() => {
    const img = imgRef.current
    if (!img || !img.complete) return
    if (img.naturalWidth > 0) {
      setLoaded(true)
      return
    }
    if (
      !usedFallback &&
      props.fallbackSrc &&
      props.fallbackSrc !== props.primarySrc
    ) {
      setUsedFallback(true)
      setLoaded(false)
      return
    }
    setFailed(true)
  }, [activeSrc, usedFallback, props.fallbackSrc, props.primarySrc])

  if (failed) {
    return (
      <span className='text-muted-foreground flex h-full w-full items-center justify-center'>
        <Sparkles className='size-4' aria-hidden='true' />
      </span>
    )
  }

  return (
    <>
      {!loaded ? (
        <Skeleton
          aria-hidden='true'
          className='absolute inset-0 h-full w-full rounded-none'
        />
      ) : null}
      <img
        ref={imgRef}
        src={activeSrc}
        alt={props.alt}
        loading={props.eager ? 'eager' : 'lazy'}
        fetchPriority={props.fetchPriority}
        decoding='async'
        onLoad={() => setLoaded(true)}
        onError={() => {
          if (
            !usedFallback &&
            props.fallbackSrc &&
            props.fallbackSrc !== props.primarySrc
          ) {
            setUsedFallback(true)
            setLoaded(false)
            return
          }
          setFailed(true)
        }}
        className={cn(
          'h-full w-full object-cover transition-all duration-200 group-hover:scale-[1.02]',
          loaded ? 'opacity-100' : 'opacity-0'
        )}
      />
    </>
  )
}

function TemplateCardImage(props: TemplateCardImageProps) {
  return (
    <TemplateCardImageInner
      key={`${props.primarySrc}\0${props.fallbackSrc ?? ''}`}
      primarySrc={props.primarySrc}
      fallbackSrc={props.fallbackSrc}
      alt={props.alt}
      eager={props.eager}
      fetchPriority={props.fetchPriority}
    />
  )
}
