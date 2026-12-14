import { Search, Sparkles } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

import { useReferenceTemplates } from '../hooks/use-reference-templates'
import type {
  ReferenceTemplateItem,
  ReferenceTemplateSelection,
  ReferenceTemplateSlot,
  ReferenceTemplateVariant,
} from '../types'

interface ReferenceTemplateBrowserProps {
  slot: ReferenceTemplateSlot
  selectedUrl?: string
  onSelect: (selection: ReferenceTemplateSelection) => void
  defaultVariant?: string
  compact?: boolean
  className?: string
}

function resolveItemTitle(
  item: ReferenceTemplateItem,
  t: (key: string) => string
): string {
  if (item.title_key) {
    return t(item.title_key)
  }
  return item.title || item.id
}

function resolveVariantLabel(
  variant: ReferenceTemplateVariant,
  t: (key: string) => string
): string {
  if (variant.label_key) {
    return t(variant.label_key)
  }
  return variant.label || variant.key
}

function activeVariantForItem(
  item: ReferenceTemplateItem,
  globalVariant: string,
  perItemVariant: Record<string, string>
): ReferenceTemplateVariant {
  const override = perItemVariant[item.id]
  if (override) {
    const matched = item.variants.find((v) => v.key === override)
    if (matched) {
      return matched
    }
  }
  if (globalVariant) {
    const matched = item.variants.find((v) => v.key === globalVariant)
    if (matched) {
      return matched
    }
  }
  return (
    item.variants.find((v) => v.key === item.default_variant) ??
    item.variants[0]
  )
}

const ASPECT_CLASSES: Record<string, string> = {
  '4:3': 'aspect-[4/3]',
  '1:1': 'aspect-square',
  '3:4': 'aspect-[3/4]',
}

const COMPACT_SKELETON_KEYS = ['s1', 's2', 's3', 's4', 's5', 's6']
const FULL_SKELETON_KEYS = ['s1', 's2', 's3', 's4', 's5', 's6', 's7', 's8']

export function ReferenceTemplateBrowser({
  slot,
  selectedUrl,
  onSelect,
  defaultVariant,
  compact = false,
  className,
}: ReferenceTemplateBrowserProps) {
  const { t } = useTranslation()
  const [searchText, setSearchText] = useState('')
  const [facets, setFacets] = useState<Record<string, string>>({})
  const [globalVariant, setGlobalVariant] = useState<string>(
    defaultVariant ?? (slot === 'pose' ? 'mannequin' : '')
  )
  const [perItemVariant, setPerItemVariant] = useState<Record<string, string>>(
    {}
  )

  useEffect(() => {
    setSearchText('')
    setFacets({})
    setPerItemVariant({})
    setGlobalVariant(defaultVariant ?? (slot === 'pose' ? 'mannequin' : ''))
  }, [slot, defaultVariant])

  const { data, isLoading, isError, refetch } = useReferenceTemplates({
    slot,
    q: searchText,
    facets,
  })

  const slotSpec = useMemo(
    () => data?.slots.find((entry) => entry.id === slot),
    [data?.slots, slot]
  )

  const sharedVariants = useMemo(() => {
    if (slot !== 'pose' || !data?.items.length) {
      return []
    }
    const ordered: ReferenceTemplateVariant[] = []
    const seen = new Set<string>()
    for (const item of data.items) {
      if (item.variants.length < 2) {
        continue
      }
      for (const variant of item.variants) {
        if (!seen.has(variant.key)) {
          seen.add(variant.key)
          ordered.push(variant)
        }
      }
    }
    return ordered
  }, [slot, data?.items])

  const items = data?.items ?? []
  const hasFilters =
    searchText.trim().length > 0 ||
    Object.values(facets).some((value) => Boolean(value && value !== 'all'))

  const handleReset = () => {
    setSearchText('')
    setFacets({})
  }

  let bodyContent: React.ReactNode
  if (isLoading) {
    const skeletonKeys = compact ? COMPACT_SKELETON_KEYS : FULL_SKELETON_KEYS
    bodyContent = (
      <div
        className={cn(
          'grid gap-2.5',
          compact ? 'grid-cols-2 sm:grid-cols-3' : 'grid-cols-2 sm:grid-cols-4'
        )}
      >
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
      <div
        className={cn(
          'grid gap-2.5',
          compact ? 'grid-cols-2 sm:grid-cols-3' : 'grid-cols-2 sm:grid-cols-4'
        )}
      >
        {items.map((item) => {
          const activeVariant = activeVariantForItem(
            item,
            globalVariant,
            perItemVariant
          )
          const title = resolveItemTitle(item, t)
          const isSelected = Boolean(
            selectedUrl && selectedUrl === activeVariant.url
          )
          const showCardVariants = item.variants.length > 1 && slot !== 'pose'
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
              <button
                type='button'
                onClick={() =>
                  onSelect({
                    id: item.id,
                    slot: item.slot,
                    variant: activeVariant.key,
                    url: activeVariant.url,
                    title,
                  })
                }
                className='relative w-full cursor-pointer overflow-hidden text-left focus-visible:outline-none'
                aria-label={title}
              >
                <div className={cn('bg-muted w-full overflow-hidden', aspectClass)}>
                  <img
                    src={activeVariant.url}
                    alt={title}
                    loading='lazy'
                    className='h-full w-full object-cover transition-transform duration-200 group-hover:scale-[1.02]'
                  />
                </div>
                {item.variants.length > 1 && slot === 'pose' ? (
                  <span className='bg-background/85 text-foreground absolute top-2 right-2 rounded-full px-2 py-0.5 text-[10px] font-medium backdrop-blur-xs'>
                    {resolveVariantLabel(activeVariant, t)}
                  </span>
                ) : null}
              </button>

              <div className='flex items-center justify-between gap-1.5 px-2.5 py-2'>
                <span className='truncate text-xs font-medium'>{title}</span>
                {showCardVariants ? (
                  <div className='flex shrink-0 items-center gap-1'>
                    {item.variants.map((variant) => {
                      const picked = activeVariant.key === variant.key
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
                          {resolveVariantLabel(variant, t)}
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
    )
  }

  return (
    <div className={cn('flex flex-col gap-3', className)}>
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

        {sharedVariants.length > 1 ? (
          <div
            role='radiogroup'
            aria-label={t('Template type')}
            className='bg-muted inline-flex items-center rounded-full p-0.5'
          >
            {sharedVariants.map((variant) => {
              const active =
                (globalVariant || sharedVariants[0].key) === variant.key
              return (
                <button
                  key={variant.key}
                  type='button'
                  role='radio'
                  aria-checked={active}
                  onClick={() => {
                    setGlobalVariant(variant.key)
                    setPerItemVariant({})
                  }}
                  className={cn(
                    'rounded-full px-2.5 py-1 text-xs font-medium transition-colors',
                    active
                      ? 'bg-background text-foreground shadow-xs'
                      : 'text-muted-foreground hover:text-foreground'
                  )}
                >
                  {resolveVariantLabel(variant, t)}
                </button>
              )
            })}
          </div>
        ) : null}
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
                <span className='text-muted-foreground mr-0.5 text-[11px] font-medium'>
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
                    'rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors',
                    !activeValue
                      ? 'border-primary/50 bg-primary/10 text-primary'
                      : 'border-border/70 text-muted-foreground hover:text-foreground'
                  )}
                >
                  {t('All')}
                </button>
                {group.options.map((opt) => {
                  const selected = activeValue === opt.id
                  const label = opt.label_key
                    ? t(opt.label_key)
                    : opt.label || opt.id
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
                        'rounded-full border px-2.5 py-0.5 text-[11px] font-medium transition-colors',
                        selected
                          ? 'border-primary/50 bg-primary/10 text-primary'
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
    </div>
  )
}
