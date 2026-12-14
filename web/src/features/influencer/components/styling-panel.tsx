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

import { Frame, Images, Layers, Plus, X } from 'lucide-react'
import type { RefObject } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { useReferenceTemplateCounts } from '@/features/reference-templates'
import { cn } from '@/lib/utils'

import type { StylingState } from '../hooks/use-styling'
import {
  MAX_STYLING_PROMPT_LENGTH,
  MAX_STYLING_SUBJECTS,
  STYLING_ASPECT_RATIOS,
  STYLING_FRAMINGS,
  STYLING_REF_LABELS,
  STYLING_REF_SLOTS,
} from '../lib/styling'
import type {
  LookLocks,
  StylingAspectRatio,
  StylingFramingId,
  StylingRefSlot,
  StylingReferenceMeta,
  StylingTaxonomy,
} from '../types'
import { AccHead } from './builder-panel'
import { categoryIconSpec } from '../lib/category-icon-keys'
import { OptionCard } from './option-card'
import { PanelCard } from './panel-card'
import type { StylingPickerTarget } from './styling-reference-picker'

interface Props {
  taxonomy?: StylingTaxonomy
  state: StylingState
  locks: LookLocks
  assetsRef: RefObject<HTMLDivElement | null>
  disabled?: boolean
  onOpenPicker: (target: StylingPickerTarget) => void
  onRemoveSubject: (url: string) => void
  onClearReference: (slot: StylingRefSlot) => void
  onPreviewImage?: (url: string, label?: string) => void
  onToggleGroup: (catId: string) => void
  onPickOption: (catId: string, optId: string, max: number) => void
  onFramingChange: (framing: StylingFramingId) => void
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

export function StylingPanel(props: Props) {
  const { t } = useTranslation()
  const { data: slotCounts } = useReferenceTemplateCounts()

  const aspectRatios = props.taxonomy?.aspect_ratios?.length
    ? props.taxonomy.aspect_ratios
    : STYLING_ASPECT_RATIOS

  const framings = props.taxonomy?.framings?.length
    ? props.taxonomy.framings.map((item) => ({
        id: item.id,
        labelKey: item.label_en,
      }))
    : STYLING_FRAMINGS

  const orderedCategories = [...(props.taxonomy?.categories ?? [])].sort(
    (a, b) => {
      const order = props.taxonomy?.category_priority ?? []
      const pa = order.indexOf(a.id)
      const pb = order.indexOf(b.id)
      return (pa < 0 ? 99 : pa) - (pb < 0 ? 99 : pb)
    }
  )

  return (
    <div className='inf-panel-pad inf-styling-panel flex flex-col gap-2'>
      <span id='inf-styling-lock-desc' className='sr-only'>
        {t('Locked')}
      </span>

      <div ref={props.assetsRef} className='flex flex-col gap-2'>
        <PanelCard
          icon={Images}
          label={t('Character reference')}
        action={
          <span className='inf-badge'>
            {props.state.subjectImages.length}/{MAX_STYLING_SUBJECTS}
          </span>
        }
      >
        <div className='grid grid-cols-3 gap-2'>
          {props.state.subjectImages.map((item, index) => (
            <div key={item.url} className='inf-styling-thumb-tile group'>
              <button
                type='button'
                onClick={() =>
                  props.onPreviewImage?.(
                    item.url,
                    item.title ?? t('Character reference')
                  )
                }
                aria-label={item.title ?? t('Character reference')}
                className='block h-full w-full cursor-pointer'
              >
                <img
                  src={item.url}
                  alt={item.title ?? t('Character reference')}
                  className='h-full w-full object-cover'
                />
              </button>
              <button
                type='button'
                disabled={props.disabled}
                onClick={() => props.onRemoveSubject(item.url)}
                aria-label={`${t('Remove')} ${item.title || index + 1}`}
                className='inf-styling-thumb-remove'
              >
                <X className='size-3' aria-hidden='true' />
              </button>
            </div>
          ))}
          {props.state.subjectImages.length < MAX_STYLING_SUBJECTS ? (
            <button
              type='button'
              disabled={props.disabled}
              onClick={() => props.onOpenPicker({ kind: 'subject' })}
              className='inf-styling-add-tile'
              aria-label={t('Add portrait')}
            >
              <Plus className='size-4' aria-hidden='true' />
              <span>{t('Add portrait')}</span>
            </button>
          ) : null}
        </div>
      </PanelCard>

      <PanelCard icon={Layers} label={t('Reference slots')}>
        <div className='flex flex-col gap-1.5'>
          {STYLING_REF_SLOTS.map((slot) => {
            const ref = props.state.references[slot]
            const badgeKeys = ref ? variantBadgeKeys(ref) : []
            const count = slotCounts?.[slot]
            const slotLabel = t(STYLING_REF_LABELS[slot])
            return (
              <div
                key={slot}
                className={cn(
                  'inf-styling-slot-row',
                  ref && 'inf-styling-slot-row-filled'
                )}
              >
                {ref ? (
                  <button
                    type='button'
                    onClick={() =>
                      props.onPreviewImage?.(
                        ref.url,
                        ref.title ? t(ref.title) : slotLabel
                      )
                    }
                    aria-label={`${t('Preview')} ${ref.title ? t(ref.title) : slotLabel}`}
                    className='shrink-0 cursor-pointer overflow-hidden rounded-[7px]'
                  >
                    <img
                      src={ref.url}
                      alt={ref.title ? t(ref.title) : slotLabel}
                      className='inf-styling-slot-thumb'
                    />
                  </button>
                ) : (
                  <span className='inf-styling-slot-empty' aria-hidden='true'>
                    <Plus className='size-3.5' aria-hidden='true' />
                  </span>
                )}

                <button
                  type='button'
                  disabled={props.disabled}
                  aria-label={slotLabel}
                  onClick={() => props.onOpenPicker({ kind: 'slot', slot })}
                  className='flex min-w-0 flex-1 items-center justify-between gap-2 text-left'
                >
                  <span className='flex min-w-0 flex-1 flex-col'>
                    <span className='truncate text-xs font-medium'>
                      {slotLabel}
                    </span>
                    {ref ? (
                      <span className='text-muted-foreground truncate text-[11px]'>
                        {ref.title ? t(ref.title) : t('Selected')}
                      </span>
                    ) : null}
                  </span>
                  {!ref && typeof count === 'number' && count > 0 ? (
                    <span
                      aria-hidden='true'
                      className='text-muted-foreground text-[11px] tabular-nums'
                    >
                      {count}
                    </span>
                  ) : null}
                </button>

                {badgeKeys.map((key) => (
                  <span key={key} className='inf-styling-variant-tag'>
                    {t(key)}
                  </span>
                ))}

                {ref ? (
                  <button
                    type='button'
                    disabled={props.disabled}
                    onClick={() => props.onClearReference(slot)}
                    aria-label={t('Clear')}
                    className='text-muted-foreground hover:text-foreground rounded-md p-1 transition-colors'
                  >
                    <X className='size-3.5' aria-hidden='true' />
                  </button>
                ) : null}
              </div>
            )
          })}
        </div>
      </PanelCard>
      </div>

      {orderedCategories.map((cat) => {
        const open = props.state.openGroups.includes(cat.id)
        const selected = props.state.selection[cat.id] ?? []
        const lockedIds = props.locks[cat.id] ?? []
        const hasVisualRef =
          cat.id in props.state.references &&
          Boolean(props.state.references[cat.id as StylingRefSlot])
        const cardKind = cat.kind ?? 'media'
        return (
          <div key={cat.id} className='inf-acc'>
            <AccHead
              icon={categoryIconSpec(cat.id)}
              name={t(cat.label_en)}
              count={cat.options.length}
              badge={
                hasVisualRef ? (
                  <span className='inf-styling-ref-priority-badge shrink-0'>
                    {t('Ref first')}
                  </span>
                ) : undefined
              }
              action={
                cat.template_slot ? (
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    disabled={props.disabled}
                    onClick={() => {
                      if (cat.template_slot) {
                        props.onOpenPicker({
                          kind: 'slot',
                          slot: cat.template_slot,
                        })
                      }
                    }}
                    className='inf-acc-tpl-btn'
                  >
                    {t('Templates')}
                  </Button>
                ) : undefined
              }
              open={open}
              onToggle={() => props.onToggleGroup(cat.id)}
            />
            {open ? (
              <div className='inf-acc-body'>
                {cat.options.map((opt) => (
                  <OptionCard
                    key={opt.id}
                    categoryId={cat.id}
                    kind={cardKind}
                    option={opt}
                    alwaysLabel={cardKind === 'media'}
                    selected={selected.includes(opt.id)}
                    locked={lockedIds.includes(opt.id)}
                    lockDescriptionId='inf-styling-lock-desc'
                    onClick={() => props.onPickOption(cat.id, opt.id, cat.max)}
                  />
                ))}
              </div>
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
            <div className='grid grid-cols-4 gap-1.5'>
              {aspectRatios.map((ratio) => {
                const active = props.state.aspectRatio === ratio
                return (
                  <button
                    key={ratio}
                    type='button'
                    disabled={props.disabled}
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
              {t('Shot framing')}
            </span>
            <div className='grid grid-cols-3 gap-1.5'>
              {framings.map((item) => {
                const active = props.state.framing === item.id
                return (
                  <button
                    key={item.id}
                    type='button'
                    disabled={props.disabled}
                    aria-pressed={active}
                    onClick={() => props.onFramingChange(item.id)}
                    className={cn(
                      'inf-styling-chip justify-center',
                      active && 'inf-styling-chip-active'
                    )}
                  >
                    {t(item.labelKey)}
                  </button>
                )
              })}
            </div>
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
