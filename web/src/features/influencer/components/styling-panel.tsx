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

import {
  ChevronDown,
  Frame,
  Images,
  Layers,
  Plus,
  SlidersHorizontal,
  X,
} from 'lucide-react'
import type { RefObject } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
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
  StylingAspectRatio,
  StylingFramingId,
  StylingRefSlot,
  StylingReferenceMeta,
  StylingTaxonomy,
} from '../types'
import { PanelCard } from './panel-card'
import type { StylingPickerTarget } from './styling-reference-picker'

interface Props {
  taxonomy?: StylingTaxonomy
  state: StylingState
  assetsRef: RefObject<HTMLElement | null>
  disabled?: boolean
  onOpenPicker: (target: StylingPickerTarget) => void
  onRemoveSubject: (url: string) => void
  onClearReference: (slot: StylingRefSlot) => void
  onToggleGroup: (catId: string) => void
  onPickOption: (catId: string, optId: string, max: number) => void
  onFramingChange: (framing: StylingFramingId) => void
  onAspectRatioChange: (ratio: StylingAspectRatio) => void
  onPromptOpenChange: (open: boolean) => void
  onUserPromptChange: (value: string) => void
}

const VARIANT_LABELS: Record<string, string> = {
  mannequin: 'Mannequin',
  depth: 'Depth map',
  front: 'Front',
  back: 'Back view',
}

function variantBadgeLabel(ref: StylingReferenceMeta): string | null {
  if (!ref.variant || ref.variant === 'default') return null
  return VARIANT_LABELS[ref.variant] ?? null
}

export function StylingPanel({
  taxonomy,
  state,
  assetsRef,
  disabled,
  onOpenPicker,
  onRemoveSubject,
  onClearReference,
  onToggleGroup,
  onPickOption,
  onFramingChange,
  onAspectRatioChange,
  onPromptOpenChange,
  onUserPromptChange,
}: Props) {
  const { t } = useTranslation()

  const aspectRatios = taxonomy?.aspect_ratios?.length
    ? taxonomy.aspect_ratios
    : STYLING_ASPECT_RATIOS

  const framings = taxonomy?.framings?.length
    ? taxonomy.framings.map((item) => ({
        id: item.id,
        labelKey: item.label_en,
      }))
    : STYLING_FRAMINGS

  const categories = taxonomy?.categories ?? []

  return (
    <div className='inf-panel-pad inf-styling-panel flex flex-col gap-3'>
      <PanelCard
        panelRef={assetsRef}
        icon={Images}
        label={t('Character reference')}
        action={
          <span className='inf-badge'>
            {state.subjectImages.length}/{MAX_STYLING_SUBJECTS}
          </span>
        }
      >
        <div className='grid grid-cols-3 gap-2'>
          {state.subjectImages.map((item, index) => (
            <div key={item.url} className='inf-styling-thumb-tile group'>
              <img
                src={item.url}
                alt={item.title ?? t('Character reference')}
                className='h-full w-full object-cover'
              />
              <button
                type='button'
                disabled={disabled}
                onClick={() => onRemoveSubject(item.url)}
                aria-label={`${t('Remove')} ${item.title || index + 1}`}
                className='inf-styling-thumb-remove'
              >
                <X className='size-3' aria-hidden='true' />
              </button>
            </div>
          ))}
          {state.subjectImages.length < MAX_STYLING_SUBJECTS ? (
            <button
              type='button'
              disabled={disabled}
              onClick={() => onOpenPicker({ kind: 'subject' })}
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
            const ref = state.references[slot]
            const variantKey = ref ? variantBadgeLabel(ref) : null
            return (
              <div
                key={slot}
                className={cn(
                  'inf-styling-slot-row',
                  ref && 'inf-styling-slot-row-filled'
                )}
              >
                <button
                  type='button'
                  disabled={disabled}
                  onClick={() => onOpenPicker({ kind: 'slot', slot })}
                  className='flex min-w-0 flex-1 items-center gap-2 text-left'
                >
                  {ref ? (
                    <img
                      src={ref.url}
                      alt={ref.title ?? t(STYLING_REF_LABELS[slot])}
                      className='inf-styling-slot-thumb'
                    />
                  ) : (
                    <span className='inf-styling-slot-empty'>
                      <Plus className='size-3.5' aria-hidden='true' />
                    </span>
                  )}
                  <span className='flex min-w-0 flex-1 flex-col'>
                    <span className='text-xs font-medium'>
                      {t(STYLING_REF_LABELS[slot])}
                    </span>
                    {ref ? (
                      <span className='text-muted-foreground truncate text-[11px]'>
                        {ref.title ? t(ref.title) : t('Selected')}
                      </span>
                    ) : null}
                  </span>
                </button>

                {variantKey ? (
                  <span className='inf-styling-variant-tag'>
                    {t(variantKey)}
                  </span>
                ) : null}

                {ref ? (
                  <button
                    type='button'
                    disabled={disabled}
                    onClick={() => onClearReference(slot)}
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

      <PanelCard icon={SlidersHorizontal} label={t('Styling options')}>
        <div className='flex flex-col gap-2'>
          {categories.map((cat) => {
            const open = state.openGroups.includes(cat.id)
            const selected = state.selection[cat.id] ?? []
            const hasVisualRef =
              cat.id in state.references &&
              Boolean(state.references[cat.id as StylingRefSlot])
            return (
              <Collapsible
                key={cat.id}
                open={open}
                onOpenChange={() => onToggleGroup(cat.id)}
                className='inf-styling-cat'
              >
                <CollapsibleTrigger className='inf-styling-cat-trigger'>
                  <span className='flex min-w-0 items-center gap-1.5'>
                    <span className='truncate text-xs font-medium'>
                      {t(cat.label_en)}
                    </span>
                    {hasVisualRef ? (
                      <span className='inf-styling-ref-priority-badge'>
                        {t('Ref first')}
                      </span>
                    ) : null}
                  </span>
                  <span className='flex items-center gap-1.5'>
                    {selected.length > 0 ? (
                      <span className='inf-badge'>{selected.length}</span>
                    ) : null}
                    <ChevronDown
                      className={cn(
                        'size-3.5 transition-transform',
                        open && 'rotate-180'
                      )}
                      aria-hidden='true'
                    />
                  </span>
                </CollapsibleTrigger>
                <CollapsibleContent className='pt-1.5 pb-1'>
                  <div className='flex flex-wrap gap-1.5'>
                    {cat.options.map((opt) => {
                      const active = selected.includes(opt.id)
                      return (
                        <button
                          key={opt.id}
                          type='button'
                          disabled={disabled}
                          onClick={() =>
                            onPickOption(cat.id, opt.id, cat.max)
                          }
                          aria-pressed={active}
                          className={cn(
                            'inf-styling-chip',
                            active && 'inf-styling-chip-active'
                          )}
                        >
                          {t(opt.label_en)}
                        </button>
                      )
                    })}
                  </div>
                </CollapsibleContent>
              </Collapsible>
            )
          })}
        </div>
      </PanelCard>

      <PanelCard icon={Frame} label={t('Composition')}>
        <div className='flex flex-col gap-3'>
          <div className='flex flex-col gap-1.5'>
            <span className='text-muted-foreground text-[11px] font-medium'>
              {t('Aspect ratio')}
            </span>
            <div className='grid grid-cols-4 gap-1.5'>
              {aspectRatios.map((ratio) => {
                const active = state.aspectRatio === ratio
                return (
                  <button
                    key={ratio}
                    type='button'
                    disabled={disabled}
                    aria-pressed={active}
                    onClick={() => onAspectRatioChange(ratio)}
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
                const active = state.framing === item.id
                return (
                  <button
                    key={item.id}
                    type='button'
                    disabled={disabled}
                    aria-pressed={active}
                    onClick={() => onFramingChange(item.id)}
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
                checked={state.promptOpen}
                onCheckedChange={onPromptOpenChange}
                disabled={disabled}
              />
            </div>
            {state.promptOpen ? (
              <Textarea
                value={state.userPrompt}
                onChange={(event) => onUserPromptChange(event.target.value)}
                maxLength={MAX_STYLING_PROMPT_LENGTH}
                rows={3}
                disabled={disabled}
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
