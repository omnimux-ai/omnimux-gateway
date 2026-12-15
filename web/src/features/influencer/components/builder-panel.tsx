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

import { ChevronDown, Shapes } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'

import { categoryIconSpec } from '../lib/category-icon-keys'
import { visOpts } from '../lib/taxonomy'
import type { InfluencerTaxonomy, LookLocks, Selection } from '../types'
import { CategoryGlyph, type IconSpec } from './category-icons'
import { OptionCard } from './option-card'

interface AccHeadProps {
  icon: IconSpec | null
  name: string
  count?: number
  badge?: ReactNode
  action?: ReactNode
  open: boolean
  onToggle: () => void
}

/** Shared accordion header: icon, category name, optional count, chevron (plus optional sibling action). */
export function AccHead(props: AccHeadProps) {
  const trigger = (
    <Button
      variant='ghost'
      type='button'
      className='inf-acc-head'
      onClick={props.onToggle}
      aria-expanded={props.open}
    >
      <span className='inf-acc-icon'>
        {props.icon ? (
          <CategoryGlyph icon={props.icon} className='h-4 w-4' />
        ) : (
          <Shapes className='h-4 w-4' aria-hidden='true' />
        )}
      </span>
      <span className='inf-acc-name'>{props.name}</span>
      {props.badge}
      {typeof props.count === 'number' ? (
        <span className='inf-acc-count'>{props.count}</span>
      ) : null}
      <ChevronDown
        className='inf-acc-chev h-4 w-4'
        aria-hidden='true'
        style={{ transform: props.open ? 'rotate(180deg)' : 'none' }}
      />
    </Button>
  )
  if (!props.action) return trigger
  return (
    <div className='flex items-center gap-1'>
      <div className='min-w-0 flex-1'>{trigger}</div>
      {props.action}
    </div>
  )
}

interface Props {
  referenceSlot?: ReactNode
  taxonomy: InfluencerTaxonomy
  tier: string
  selection: Selection
  /** Categories the visitor owns by hand; their tiles carry the lock badge. */
  locks: LookLocks
  openGroups: Set<string>
  onTier: (tier: string) => void
  onPick: (catId: string, optId: string) => void
  onToggleGroup: (catId: string) => void
}

/**
 * The character builder's section stack: a column of collapsible cards, each
 * holding an inset tray of white option tiles — the card-layered arrangement
 * measured off the reference product's left panel.
 */
export function BuilderPanel(props: Props) {
  const { t } = useTranslation()
  const tax = props.taxonomy
  // The exaggeration tier is always the first card and is not part of the
  // parent's open-group set, so it carries its own disclosure state.
  const [tierOpen, setTierOpen] = useState(true)
  const orderedCats = [...tax.categories].sort((a, b) => {
    const pa = tax.category_priority.indexOf(a.id)
    const pb = tax.category_priority.indexOf(b.id)
    return (pa < 0 ? 99 : pa) - (pb < 0 ? 99 : pb)
  })

  return (
    <div className='inf-panel-pad inf-sidebar-content flex shrink-0 flex-col gap-2'>
      {/* One description node names the lock badge for every locked tile. */}
      <span id='inf-lock-desc' className='sr-only'>
        {t('Locked')}
      </span>
      {props.referenceSlot}
      {/* 夸张度与已选特征不受参考图片影响。 */}
      <div className='inf-acc inf-acc-tier'>
        <AccHead
          icon={categoryIconSpec('tier')}
          name={t('Character type')}
          count={tax.tier_group.options.length}
          open={tierOpen}
          onToggle={() => setTierOpen((open) => !open)}
        />
        {tierOpen ? (
          <div className='inf-acc-body'>
            {tax.tier_group.options.map((o) => (
              <OptionCard
                key={o.id}
                categoryId='tier'
                kind='media'
                option={o}
                selected={props.tier === o.id}
                onClick={() => props.onTier(o.id)}
              />
            ))}
          </div>
        ) : null}
      </div>

      {/* 2. 其余特征类别（性别、体型、发型、发色、风格、族裔等） */}
      {orderedCats.map((c) => {
        const opts = visOpts(c, props.tier)
        if (!opts.length) return null
        const open = props.openGroups.has(c.id)
        return (
          <div key={c.id} className='inf-acc'>
            <AccHead
              icon={categoryIconSpec(c.id)}
              name={t(c.label_en)}
              count={opts.length}
              open={open}
              onToggle={() => props.onToggleGroup(c.id)}
            />
            {open ? (
              <div className='inf-acc-body'>
                {opts.map((o) => (
                  <OptionCard
                    key={o.id}
                    categoryId={c.id}
                    kind={c.kind}
                    option={o}
                    selected={(props.selection[c.id] ?? []).includes(o.id)}
                    locked={(props.locks[c.id] ?? []).includes(o.id)}
                    lockDescriptionId='inf-lock-desc'
                    onClick={() => props.onPick(c.id, o.id)}
                  />
                ))}
              </div>
            ) : null}
          </div>
        )
      })}
    </div>
  )
}
