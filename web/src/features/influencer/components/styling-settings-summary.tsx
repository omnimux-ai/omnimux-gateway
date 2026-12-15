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

import { useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'

import {
  resolveStylingViewMode,
  STYLING_REF_LABELS,
  STYLING_REF_SLOTS,
} from '../lib/styling'
import type {
  Selection,
  StylingAspectRatio,
  StylingRefSlot,
  StylingReferenceMeta,
  StylingTaxonomy,
  StylingViewModeId,
} from '../types'

interface Props {
  taxonomy?: StylingTaxonomy
  references: Partial<Record<StylingRefSlot, StylingReferenceMeta>>
  selection: Selection
  viewMode: StylingViewModeId
  aspectRatio: StylingAspectRatio
  disabled?: boolean
  onReset: () => void
}

export function StylingSettingsSummary(props: Props) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [overflows, setOverflows] = useState(false)
  const previewRef = useRef<HTMLParagraphElement>(null)

  const viewModeLabel = resolveStylingViewMode(
    props.viewMode,
    props.taxonomy
  ).labelKey

  const tokens: string[] = [props.aspectRatio, t(viewModeLabel)]
  for (const slot of STYLING_REF_SLOTS) {
    const ref = props.references[slot]
    if (!ref) continue
    const refTitle = ref.title ? t(ref.title) : t('Selected')
    tokens.push(`${t(STYLING_REF_LABELS[slot])} ${refTitle}`)
  }
  for (const cat of props.taxonomy?.categories ?? []) {
    const picks = props.selection[cat.id] ?? []
    for (const id of picks) {
      if (id === 'keep_original') continue
      const opt = cat.options.find((item) => item.id === id)
      if (opt) tokens.push(t(opt.label_en))
    }
  }
  const summaryText = tokens.join(' / ')

  useLayoutEffect(() => {
    const el = previewRef.current
    if (!el) return
    const measure = () => {
      setOverflows(el.scrollHeight > el.clientHeight + 1)
    }
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    return () => observer.disconnect()
  }, [summaryText, open])

  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className='inf-settings-summary'
      aria-label={t('Summary')}
    >
      <div className='inf-settings-head'>
        <span className='inf-settings-title'>{t('Summary')}</span>
        {overflows || open ? (
          <CollapsibleTrigger
            render={<Button variant='ghost' className='inf-settings-action' />}
          >
            {open ? t('Show less') : t('Show more')}
          </CollapsibleTrigger>
        ) : null}
        <Button
          variant='ghost'
          className='inf-settings-action'
          disabled={props.disabled}
          onClick={props.onReset}
        >
          {t('Reset')}
        </Button>
      </div>
      {!open ? (
        <p ref={previewRef} className='inf-settings-preview' aria-live='polite'>
          {summaryText}
        </p>
      ) : null}
      <CollapsibleContent>
        <p className='inf-settings-expanded' aria-live='polite'>
          {summaryText}
        </p>
      </CollapsibleContent>
    </Collapsible>
  )
}
