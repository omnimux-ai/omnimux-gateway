import { Loader2, Maximize2, Search, Sparkles } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

import { useInfiniteReferenceTemplates } from '../hooks/use-reference-templates'
import type {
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
    return t(item.title_key)
  }
  if (lang.toLowerCase().startsWith('zh') && item.title_zh) {
    return item.title_zh
  }
  return item.title || item.title_zh || item.id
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
  const [previewItem, setPreviewItem] =
    useState<ReferenceTemplateItem | null>(null)
  const [previewVariantKey, setPreviewVariantKey] = useState<string>('')
  const loadMoreRef = useRef<HTMLDivElement>(null)

  useEffect(() => {
    setSearchText('')
    setDebouncedQuery('')
    setFacets({})
    setPerItemVariant({})
    setServerModality('')
    setPreviewItem(null)
    setLocalVariant(
      props.defaultVariant ?? (props.slot === 'pose' ? 'mannequin' : '')
    )
  }, [props.slot, props.defaultVariant])

  useEffect(() => {
    const clean = searchText.trim()
    if (!clean) {
      setDebouncedQuery('')
      return
    }
    const timer = window.setTimeout(() => setDebouncedQuery(clean), 200)
    return () => window.clearTimeout(timer)
  }, [searchText])

  const {
    data,
    isLoading,
    isError,
    refetch,
    hasNextPage,
    isFetchingNextPage,
    fetchNextPage,
  } = useInfiniteReferenceTemplates({
    slot: props.slot,
    q: debouncedQuery,
    modality: serverModality,
    facets,
  })

  const firstPage = data?.pages[0]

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
    () => firstPage?.slots.find((entry) => entry.id === props.slot),
    [firstPage?.slots, props.slot]
  )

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
    searchText.trim().length > 0 ||
    Object.values(facets).some((value) => Boolean(value && value !== 'all'))

  const activePoseMode =
    serverModalities.length > 0
      ? serverModality || serverModalities[0]?.id || 'clay'
      : localVariant

  useEffect(() => {
    const sentinel = loadMoreRef.current
    if (!sentinel || !hasNextPage || isFetchingNextPage) return
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          void fetchNextPage()
        }
      },
      { rootMargin: '120px' }
    )
    observer.observe(sentinel)
    return () => observer.disconnect()
  }, [hasNextPage, isFetchingNextPage, fetchNextPage])

  const handleReset = () => {
    setSearchText('')
    setDebouncedQuery('')
    setFacets({})
    setServerModality('')
  }

  const openLightbox = (
    item: ReferenceTemplateItem,
    currentVariant: ReferenceTemplateVariant
  ) => {
    setPreviewItem(item)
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
  } else if (isError) {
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
          {items.map((item) => {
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
                    onClick={() =>
                      props.onSelect({
                        id: item.id,
                        slot: item.slot,
                        variant: activeVariant.key,
                        url: activeVariant.url,
                        title,
                      })
                    }
                    className='w-full cursor-pointer text-left focus-visible:outline-none'
                    aria-label={title}
                    aria-pressed={isSelected}
                  >
                    <div
                      className={cn(
                        'bg-muted w-full overflow-hidden',
                        aspectClass
                      )}
                    >
                      <img
                        src={activeVariant.url}
                        alt={title}
                        loading='lazy'
                        className='h-full w-full object-cover transition-transform duration-200 group-hover:scale-[1.02]'
                      />
                    </div>
                  </button>

                  {props.slot === 'pose' && item.variants.length > 1 ? (
                    <span className='bg-background/85 text-foreground pointer-events-none absolute top-1.5 left-1.5 rounded-full px-2 py-0.5 text-[10px] font-medium backdrop-blur-xs'>
                      {t(
                        MODALITY_LABELS[activeVariant.modality ?? ''] ??
                          activeVariant.label_key ??
                          activeVariant.key
                      )}
                    </span>
                  ) : null}

                  <button
                    type='button'
                    onClick={() => openLightbox(item, activeVariant)}
                    aria-label={`${t('Preview')} ${title}`}
                    title={t('Preview')}
                    className='bg-background/85 text-foreground hover:bg-background absolute top-1.5 right-1.5 rounded-full p-1.5 opacity-90 backdrop-blur-xs transition-opacity md:opacity-0 md:group-hover:opacity-100 md:focus-visible:opacity-100'
                  >
                    <Maximize2 className='size-3' aria-hidden='true' />
                  </button>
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
                              'rounded px-1.5 py-0.5 text-[10px] font-medium transition-colors',
                              picked
                                ? 'bg-primary/15 text-primary'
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
              className='h-7 text-xs'
            >
              {isFetchingNextPage ? (
                <Loader2
                  className='mr-1.5 size-3 animate-spin'
                  aria-hidden='true'
                />
              ) : null}
              {t('Load more')}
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
  const lightboxTitle = previewItem ? resolveItemTitle(previewItem, t, lang) : ''
  const lightboxModalities = useMemo(() => {
    if (!previewItem) return []
    const out: string[] = []
    for (const v of previewItem.variants) {
      if (v.modality && !out.includes(v.modality)) out.push(v.modality)
    }
    return out
  }, [previewItem])

  let modalityToggle: React.ReactNode = null
  if (serverModalities.length > 1) {
    modalityToggle = (
      <div
        role='radiogroup'
        aria-label={t('Template type')}
        className='bg-muted inline-flex items-center rounded-full p-0.5'
      >
        {serverModalities.map((mod) => {
          const active =
            (serverModality || serverModalities[0].id) === mod.id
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
      <div className='flex flex-wrap items-center gap-2'>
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
            className='h-8 pl-8 text-xs'
          />
        </div>

        {modalityToggle}
      </div>

      {slotSpec?.facets && slotSpec.facets.length > 0 ? (
        <div className='flex flex-col gap-1.5'>
          {slotSpec.facets.map((group) => {
            const activeValue = facets[group.key] ?? ''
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
                  onClick={() =>
                    setFacets((prev) => {
                      const next = { ...prev }
                      delete next[group.key]
                      return next
                    })
                  }
                  className={cn(
                    'shrink-0 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors',
                    !activeValue
                      ? 'border-primary/50 bg-primary/10 text-primary'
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
                      onClick={() =>
                        setFacets((prev) => ({
                          ...prev,
                          [group.key]: selected ? '' : opt.id,
                        }))
                      }
                      className={cn(
                        'inline-flex shrink-0 items-center gap-1 rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors',
                        selected
                          ? 'border-primary/50 bg-primary/10 text-primary'
                          : 'border-border/70 text-muted-foreground hover:text-foreground'
                      )}
                    >
                      <span>{label}</span>
                      {typeof opt.count === 'number' && opt.count > 0 ? (
                        <span className='opacity-65 tabular-nums'>
                          {opt.count}
                        </span>
                      ) : null}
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
        open={Boolean(previewItem && activeLightboxVariant)}
        onOpenChange={(open) => {
          if (!open) setPreviewItem(null)
        }}
        title={lightboxTitle}
        contentClassName='sm:max-w-2xl'
        footer={
          previewItem && activeLightboxVariant ? (
            <Button
              type='button'
              onClick={() => {
                props.onSelect({
                  id: previewItem.id,
                  slot: previewItem.slot,
                  variant: activeLightboxVariant.key,
                  url: activeLightboxVariant.url,
                  title: lightboxTitle,
                })
                setPreviewItem(null)
              }}
            >
              {t('Use template')}
            </Button>
          ) : null
        }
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
                          ? 'border-primary bg-primary/15 text-primary'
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
                          ? 'border-primary bg-primary/15 text-primary'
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
        ) : null}
      </Dialog>
    </div>
  )
}
