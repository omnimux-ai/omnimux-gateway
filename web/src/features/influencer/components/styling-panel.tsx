/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import { ChevronDown, Frame, Plus, X } from 'lucide-react'
import { useEffect, useState, type ReactNode, type RefObject } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { cn } from '@/lib/utils'

import type { StylingState } from '../hooks/use-styling'
import { categoryIconSpec } from '../lib/category-icon-keys'
import {
  DEFAULT_VISIBLE_STYLING_VIEW_MODES,
  MAX_STYLING_PROMPT_LENGTH,
  resolveQuickPickTitle,
  resolveStylingViewMode,
  resolveStylingViewModes,
  STYLING_ASPECT_RATIOS,
  STYLING_VIEW_MODE_TOOLTIPS,
  visibleStylingOptions,
} from '../lib/styling'
import type {
  LookLocks,
  StylingAspectRatio,
  StylingQuickPick,
  StylingRefSlot,
  StylingReferenceMeta,
  StylingTaxonomy,
  StylingViewModeId,
} from '../types'
import { AccHead } from './builder-panel'
import { MediaSlot } from './media-slot'
import { OptionCard, OptionCardThumbnail } from './option-card'
import { PanelCard } from './panel-card'
import type { StylingPickerTarget } from './styling-reference-picker'
import { ViewModePreview } from './view-mode-preview'

interface Props {
  taxonomy?: StylingTaxonomy
  quickPicks?: Partial<Record<StylingRefSlot, StylingQuickPick[]>>
  state: StylingState
  locks: LookLocks
  assetsRef: RefObject<HTMLDivElement | null>
  disabled?: boolean
  uploading?: boolean
  onOpenPicker: (target: StylingPickerTarget) => void
  onUploadSubjectFiles: (files: File[]) => void
  onClearSubjects: () => void
  onPickQuickTemplate?: (slot: StylingRefSlot, pick: StylingQuickPick) => void
  onActivatePinnedReference: (slot: StylingRefSlot) => void
  onClearReference: (slot: StylingRefSlot) => void
  onPreviewImage?: (url: string, label?: string) => void
  onToggleGroup: (catId: string) => void
  onPickOption: (catId: string, optId: string, max: number) => void
  onViewModeChange: (viewMode: StylingViewModeId) => void
  onAspectRatioChange: (ratio: StylingAspectRatio) => void
  onPromptOpenChange: (open: boolean) => void
  onUserPromptChange: (value: string) => void
}

const MODALITY_KEYS: Record<string, string> = {
  mannequin: 'Mannequin',
  clay: 'Clay',
  line: 'Line art',
  depth: 'Depth map',
  photo: 'Photo',
}

const ANGLE_KEYS: Record<string, string> = {
  front: 'Front',
  diag: 'Three-quarter',
  side: 'Side profile',
  back: 'Back view',
  eye: 'Eye level',
  above: 'High angle',
  below: 'Low angle',
}

function variantBadgeKeys(ref: StylingReferenceMeta): string[] {
  const raw = ref.variant?.trim()
  if (!raw || raw === 'default') return []
  const parts = raw.split('_')
  const keys: string[] = []
  for (const part of parts) {
    if (MODALITY_KEYS[part]) {
      keys.push(MODALITY_KEYS[part])
    } else if (ANGLE_KEYS[part]) {
      if (parts.length === 1 || part !== 'front') {
        keys.push(ANGLE_KEYS[part])
      }
    }
  }
  return keys
}

function matchesPinnedReference(
  pinned: StylingReferenceMeta | undefined,
  pick: StylingQuickPick
): boolean {
  if (!pinned || pick.kind !== 'template') return false
  if (pinned.template_id && pinned.template_id === pick.id) return true
  return Boolean(pinned.url && pinned.url === pick.url)
}

export function StylingPanel(props: Props) {
  const { t, i18n } = useTranslation()
  const lang = i18n.resolvedLanguage || i18n.language || 'en'

  const aspectRatios = props.taxonomy?.aspect_ratios?.length
    ? props.taxonomy.aspect_ratios
    : STYLING_ASPECT_RATIOS

  const viewModes = resolveStylingViewModes(props.taxonomy)
  const activeViewMode = resolveStylingViewMode(
    props.state.viewMode,
    props.taxonomy
  )
  const primaryViewModes = viewModes.slice(0, DEFAULT_VISIBLE_STYLING_VIEW_MODES)
  const overflowViewModes = viewModes.slice(DEFAULT_VISIBLE_STYLING_VIEW_MODES)
  const activeIsOverflow = overflowViewModes.some(
    (item) => item.id === props.state.viewMode
  )
  const [viewModesExpanded, setViewModesExpanded] = useState(activeIsOverflow)

  useEffect(() => {
    if (activeIsOverflow) {
      setViewModesExpanded(true)
    }
  }, [activeIsOverflow])

  const renderViewModeCard = (item: (typeof viewModes)[number]) => {
    const active = props.state.viewMode === item.id
    const hasFixedRatio = item.allowedAspectRatios.length === 1
    const tooltipKey = STYLING_VIEW_MODE_TOOLTIPS[item.id]
    return (
      <button
        key={item.id}
        type='button'
        disabled={props.disabled}
        aria-pressed={active}
        title={tooltipKey ? t(tooltipKey) : undefined}
        onClick={() => props.onViewModeChange(item.id)}
        className={cn(
          'inf-view-card',
          active && 'inf-view-card-active'
        )}
      >
        <span className='inf-view-thumb'>
          <ViewModePreview mode={item.id} />
        </span>
        <span className='inf-view-meta'>
          <span className='inf-view-name'>{t(item.labelKey)}</span>
          {hasFixedRatio ? (
            <span className='inf-view-ratio' aria-hidden='true'>
              {item.defaultAspectRatio}
            </span>
          ) : null}
        </span>
      </button>
    )
  }

  const orderedCategories = [...(props.taxonomy?.categories ?? [])].sort(
    (a, b) => {
      const order = props.taxonomy?.category_priority ?? []
      const pa = order.indexOf(a.id)
      const pb = order.indexOf(b.id)
      return (pa < 0 ? 99 : pa) - (pb < 0 ? 99 : pb)
    }
  )

  return (
    <div
      ref={props.assetsRef}
      className='inf-panel-pad inf-styling-panel flex flex-col gap-2'
    >
      <span id='inf-styling-lock-desc' className='sr-only'>
        {t('Locked')}
      </span>

      <MediaSlot
        kind='image'
        variant='reference'
        label={t('Character reference')}
        hint=''
        accept='image/jpeg,image/png,image/webp'
        previewUrls={props.state.subjectImages.map((item) => item.url)}
        busy={props.disabled}
        uploading={props.uploading}
        onOpenPicker={() => props.onOpenPicker({ kind: 'subject' })}
        onPreviewImage={
          props.onPreviewImage
            ? (url) => props.onPreviewImage?.(url, t('Character reference'))
            : undefined
        }
        onPick={(file) => {
          if (!props.disabled) props.onUploadSubjectFiles([file])
        }}
        onPickFiles={(files) => {
          if (!props.disabled) props.onUploadSubjectFiles(files)
        }}
        onClear={() => {
          if (!props.disabled) props.onClearSubjects()
        }}
      />

      {orderedCategories.map((cat) => {
        const open = props.state.openGroups.includes(cat.id)
        const selected = props.state.selection[cat.id] ?? []
        const lockedIds = props.locks[cat.id] ?? []
        const slot = cat.template_slot
        const activeRef = slot ? props.state.references[slot] : undefined
        const pinnedRef = slot ? props.state.pinnedReferences[slot] : undefined
        const isTemplateSelected = Boolean(activeRef)
        const hasActive = selected.length > 0 || isTemplateSelected
        const cardKind = cat.kind ?? 'media'
        const slotQuickPicks = slot ? (props.quickPicks?.[slot] ?? []) : []
        const useDynamicPicks = Boolean(slot && slotQuickPicks.length > 0)
        const visibleOptions = visibleStylingOptions(cat)
        const badgeKeys = pinnedRef ? variantBadgeKeys(pinnedRef) : []
        const pinnedLabel = pinnedRef?.title
          ? t(pinnedRef.title)
          : t('Selected')

        const renderPinnedTile = (
          targetSlot: StylingRefSlot,
          keySuffix = 'external'
        ): ReactNode => {
          if (!pinnedRef) return null
          return (
            <div
              key={`pinned-${targetSlot}-${keySuffix}`}
              className='inf-opt-tpl-wrap'
            >
              <Button
                type='button'
                variant='ghost'
                disabled={props.disabled}
                aria-label={pinnedLabel}
                aria-pressed={isTemplateSelected}
                onClick={() => {
                  if (isTemplateSelected) {
                    props.onOpenPicker({ kind: 'slot', slot: targetSlot })
                    return
                  }
                  props.onActivatePinnedReference(targetSlot)
                }}
                className={cn(
                  'inf-opt inf-opt-media inf-opt-labeled inf-opt-tpl-tile',
                  isTemplateSelected ? 'sel' : 'inf-opt-tpl-dim'
                )}
              >
                <span className='inf-opt-visual'>
                  <OptionCardThumbnail
                    className='inf-thumb'
                    src={pinnedRef.thumbUrl || pinnedRef.url}
                    fallbackSrc={pinnedRef.url}
                    eager
                  />
                  {badgeKeys.length > 0 ? (
                    <span className='inf-opt-tpl-badges'>
                      {badgeKeys.map((key) => (
                        <span key={key} className='inf-opt-tpl-badge'>
                          {t(key)}
                        </span>
                      ))}
                    </span>
                  ) : null}
                </span>
                <span className='inf-lbl'>{pinnedLabel}</span>
              </Button>
              <button
                type='button'
                disabled={props.disabled}
                onClick={() => props.onClearReference(targetSlot)}
                aria-label={`${t('Remove')} ${pinnedLabel}`}
                className='inf-opt-tpl-remove'
              >
                <X className='size-3' aria-hidden='true' />
              </button>
            </div>
          )
        }

        const moreTile: ReactNode = slot ? (
          <button
            type='button'
            disabled={props.disabled}
            onClick={() => props.onOpenPicker({ kind: 'slot', slot })}
            aria-label={t('More templates')}
            className='inf-opt inf-opt-more-tpl'
          >
            <Plus className='size-4' aria-hidden='true' />
            <span>{t('More templates')}</span>
          </button>
        ) : null

        const renderBodyCards = (): ReactNode => {
          if (slot && useDynamicPicks) {
            const basePicks = slotQuickPicks.slice(0, 8)
            const pinnedInBase = Boolean(
              pinnedRef &&
              basePicks.some((pick) => matchesPinnedReference(pinnedRef, pick))
            )
            const displayedPicks =
              pinnedRef && !pinnedInBase ? basePicks.slice(0, 7) : basePicks

            let pinnedRendered = false
            return (
              <>
                {pinnedRef && !pinnedInBase ? renderPinnedTile(slot) : null}
                {displayedPicks.map((pick) => {
                  if (pick.kind === 'option') {
                    const optId = pick.option_id || pick.id
                    const title = resolveQuickPickTitle(pick, t, lang)
                    return (
                      <OptionCard
                        key={`opt-${pick.id}`}
                        categoryId={cat.id}
                        kind={cardKind}
                        option={{
                          id: optId,
                          label_en: pick.title,
                          imageUrl: pick.thumb_url || pick.url,
                          fallbackImageUrl: pick.url,
                        }}
                        labelOverride={title}
                        alwaysLabel={cardKind === 'media'}
                        selected={selected.includes(optId)}
                        locked={lockedIds.includes(optId)}
                        lockDescriptionId='inf-styling-lock-desc'
                        eager
                        onClick={() =>
                          props.onPickOption(cat.id, optId, cat.max)
                        }
                      />
                    )
                  }

                  const isMatchPinned =
                    !pinnedRendered && matchesPinnedReference(pinnedRef, pick)
                  if (isMatchPinned && pinnedRef) {
                    pinnedRendered = true
                    return renderPinnedTile(slot, pick.id)
                  }

                  const title = resolveQuickPickTitle(pick, t, lang)
                  return (
                    <OptionCard
                      key={`tpl-${pick.id}`}
                      categoryId={cat.id}
                      kind='media'
                      option={{
                        id: pick.id,
                        label_en: pick.title,
                        imageUrl: pick.thumb_url || pick.url,
                        fallbackImageUrl: pick.url,
                      }}
                      labelOverride={title}
                      alwaysLabel
                      selected={false}
                      eager
                      onClick={() => {
                        props.onPickQuickTemplate?.(slot, pick)
                      }}
                    />
                  )
                })}
                {moreTile}
              </>
            )
          }

          const staticOptions =
            slot && pinnedRef ? visibleOptions.slice(0, 7) : visibleOptions
          return (
            <>
              {slot && pinnedRef ? renderPinnedTile(slot) : null}
              {staticOptions.map((opt) => (
                <OptionCard
                  key={opt.id}
                  categoryId={cat.id}
                  kind={cardKind}
                  option={opt}
                  alwaysLabel={cardKind === 'media'}
                  selected={selected.includes(opt.id)}
                  locked={lockedIds.includes(opt.id)}
                  lockDescriptionId='inf-styling-lock-desc'
                  eager={open}
                  onClick={() => props.onPickOption(cat.id, opt.id, cat.max)}
                />
              ))}
              {moreTile}
            </>
          )
        }

        return (
          <div key={cat.id} className='inf-acc'>
            <AccHead
              icon={categoryIconSpec(cat.id)}
              name={t(cat.label_en)}
              badge={
                hasActive ? (
                  <span className='inf-acc-active-dot' aria-hidden='true' />
                ) : undefined
              }
              open={open}
              onToggle={() => props.onToggleGroup(cat.id)}
            />
            {open ? (
              <div className='inf-acc-body'>{renderBodyCards()}</div>
            ) : null}
          </div>
        )
      })}

      <PanelCard icon={Frame} label={t('Composition')}>
        <div className='flex flex-col gap-3'>
          <div className='flex flex-col gap-1.5'>
            <span className='text-muted-foreground text-[11px] font-medium'>
              {t('Aspect ratio')}
            </span>
            <div className='grid grid-cols-3 gap-1.5'>
              {aspectRatios.map((ratio) => {
                const active = props.state.aspectRatio === ratio
                const allowed =
                  activeViewMode.allowedAspectRatios.includes(ratio)
                return (
                  <button
                    key={ratio}
                    type='button'
                    disabled={props.disabled || !allowed}
                    title={
                      !allowed
                        ? t('This view mode uses {{ratio}}', {
                            ratio: activeViewMode.defaultAspectRatio,
                          })
                        : undefined
                    }
                    aria-pressed={active}
                    onClick={() => props.onAspectRatioChange(ratio)}
                    className={cn(
                      'inf-styling-chip justify-center',
                      active && 'inf-styling-chip-active'
                    )}
                  >
                    {ratio}
                  </button>
                )
              })}
            </div>
          </div>

          <div className='flex flex-col gap-1.5'>
            <span className='text-muted-foreground text-[11px] font-medium'>
              {t('View mode')}
            </span>
            <Collapsible
              open={viewModesExpanded}
              onOpenChange={setViewModesExpanded}
              className='flex flex-col gap-2'
            >
              <div className='inf-view-grid'>
                {primaryViewModes.map(renderViewModeCard)}
              </div>
              {overflowViewModes.length > 0 ? (
                <>
                  <CollapsibleContent>
                    <div className='inf-view-grid'>
                      {overflowViewModes.map(renderViewModeCard)}
                    </div>
                  </CollapsibleContent>
                  <CollapsibleTrigger
                    type='button'
                    className='inf-view-expand'
                    disabled={props.disabled}
                  >
                    <span>
                      {viewModesExpanded
                        ? t('Show less')
                        : t('More layouts ({{count}})', {
                            count: overflowViewModes.length,
                          })}
                    </span>
                    <ChevronDown
                      className={cn(
                        'size-3.5 transition-transform duration-150',
                        viewModesExpanded && 'rotate-180'
                      )}
                      aria-hidden='true'
                    />
                  </CollapsibleTrigger>
                </>
              ) : null}
            </Collapsible>
          </div>

          <div className='flex flex-col gap-2'>
            <div className='flex items-center justify-between gap-2'>
              <label
                htmlFor='inf-styling-prompt-toggle'
                className='text-xs font-medium'
              >
                {t('Prompt')}
              </label>
              <Switch
                id='inf-styling-prompt-toggle'
                checked={props.state.promptOpen}
                onCheckedChange={props.onPromptOpenChange}
                disabled={props.disabled}
              />
            </div>
            {props.state.promptOpen ? (
              <Textarea
                value={props.state.userPrompt}
                onChange={(event) =>
                  props.onUserPromptChange(event.target.value)
                }
                maxLength={MAX_STYLING_PROMPT_LENGTH}
                rows={3}
                disabled={props.disabled}
                placeholder={t('Optional styling notes')}
                className='resize-none text-xs'
              />
            ) : null}
          </div>
        </div>
      </PanelCard>
    </div>
  )
}
