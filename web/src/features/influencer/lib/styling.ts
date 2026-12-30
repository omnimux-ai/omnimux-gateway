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

import { splitBillingExprAndRequestRules } from '@/features/pricing/lib/billing-expr'
import { compileBillingExpression } from '@/features/pricing/lib/billing-expression/parser'
import { evaluateBillingExpression } from '@/features/pricing/lib/billing-expression/runtime'
import { validateTaskExpression } from '@/features/pricing/lib/plugin-pricing'
import {
  evaluateTaskVisualConfig,
  tryParseTaskVisualConfig,
} from '@/features/pricing/lib/task-expr'
import type { BillingUsageSchema } from '@/features/pricing/types'

import type {
  PricingResponse,
  PricingRow,
  Selection,
  StylingAspectRatio,
  StylingCategoryItem,
  StylingFramingId,
  StylingOptionItem,
  StylingQuickPick,
  StylingRefSlot,
  StylingReferenceMeta,
  StylingTaxonomy,
  StylingViewModeId,
} from '../types'

export const STYLING_MODELS = [
  'gpt-image-2.6',
  'nano-banana-3',
  'nano-banana-2',
  'nano-banana-pro',
] as const

export type StylingModelId = (typeof STYLING_MODELS)[number]

export const STYLING_REF_SLOTS: readonly StylingRefSlot[] = [
  'costume',
  'pose',
  'scene',
  'style',
  'lighting',
  'hair',
  'accessory',
  'furniture',
  'animal',
]

export const STYLING_REF_LABELS: Record<StylingRefSlot, string> = {
  costume: 'Outfit',
  pose: 'Pose',
  scene: 'Scene',
  style: 'Style reference',
  lighting: 'Lighting',
  hair: 'Hairstyle',
  accessory: 'Accessories',
  furniture: 'Furniture',
  animal: 'Animals',
}

export const STYLING_ASPECT_RATIOS: readonly StylingAspectRatio[] = [
  '3:4',
  '9:16',
  '1:1',
  '16:9',
  '3:2',
  '4:3',
]

export const STYLING_FRAMINGS: ReadonlyArray<{
  id: StylingFramingId
  labelKey: string
}> = [
  { id: 'closeup', labelKey: 'Close-up' },
  { id: 'half_body', labelKey: 'Half body' },
  { id: 'full_body', labelKey: 'Full body' },
]

export interface StylingViewModeItem {
  id: StylingViewModeId
  labelKey: string
  allowedAspectRatios: readonly StylingAspectRatio[]
  defaultAspectRatio: StylingAspectRatio
}

export const DEFAULT_VISIBLE_STYLING_VIEW_MODES = 6

export const STYLING_VIEW_MODE_TOOLTIPS: Record<StylingViewModeId, string> = {
  portrait: 'Single image with selectable aspect ratio',
  multiview_6: '3x2 grid: 3 head close-ups above 3 headless full-body views',
  outfit_sheet: '3 headless full-body views beside garment breakdown and palette',
  grey_studio_4: 'Grey studio: large portrait beside 3 headless full-body views',
  white_grid_6: 'White backdrop: 3 headless full-body views beside 3 headshots',
  classic_sheet: 'Visual profile, 3 headless full-body views, and detail stack',
  dual_sheet: 'Front close-up beside headless front full-body view',
  turnaround_3: 'Front, side, and back headless full-body turnaround',
  multiview_8: '5 headless 360 full-body views above 3 head close-ups',
  expression_4: '2x2 chest-up expression grid',
}

export const STYLING_VIEW_MODES: readonly StylingViewModeItem[] = [
  {
    id: 'portrait',
    labelKey: 'Single',
    allowedAspectRatios: ['3:4', '9:16', '1:1', '16:9', '3:2', '4:3'],
    defaultAspectRatio: '3:4',
  },
  {
    id: 'multiview_6',
    labelKey: '6-view',
    allowedAspectRatios: ['3:2'],
    defaultAspectRatio: '3:2',
  },
  {
    id: 'outfit_sheet',
    labelKey: 'Outfit sheet',
    allowedAspectRatios: ['3:2'],
    defaultAspectRatio: '3:2',
  },
  {
    id: 'grey_studio_4',
    labelKey: 'Grey 4-panel',
    allowedAspectRatios: ['3:2'],
    defaultAspectRatio: '3:2',
  },
  {
    id: 'white_grid_6',
    labelKey: 'White 6-panel',
    allowedAspectRatios: ['16:9'],
    defaultAspectRatio: '16:9',
  },
  {
    id: 'classic_sheet',
    labelKey: 'Classic sheet',
    allowedAspectRatios: ['4:3'],
    defaultAspectRatio: '4:3',
  },
  {
    id: 'dual_sheet',
    labelKey: 'Dual sheet',
    allowedAspectRatios: ['16:9'],
    defaultAspectRatio: '16:9',
  },
  {
    id: 'turnaround_3',
    labelKey: '3-view',
    allowedAspectRatios: ['16:9'],
    defaultAspectRatio: '16:9',
  },
  {
    id: 'multiview_8',
    labelKey: '8-view',
    allowedAspectRatios: ['16:9'],
    defaultAspectRatio: '16:9',
  },
  {
    id: 'expression_4',
    labelKey: '4-expressions',
    allowedAspectRatios: ['1:1'],
    defaultAspectRatio: '1:1',
  },
]

export function resolveStylingViewModes(
  taxonomy?: StylingTaxonomy
): StylingViewModeItem[] {
  if (taxonomy?.view_modes?.length) {
    return taxonomy.view_modes.map((item) => ({
      id: item.id,
      labelKey: item.label_en,
      allowedAspectRatios: item.allowed_aspect_ratios,
      defaultAspectRatio: item.default_aspect_ratio,
    }))
  }
  return [...STYLING_VIEW_MODES]
}

export function resolveStylingViewMode(
  id: StylingViewModeId | undefined,
  taxonomy?: StylingTaxonomy
): StylingViewModeItem {
  const list = resolveStylingViewModes(taxonomy)
  return list.find((item) => item.id === id) ?? list[0]
}

export const MAX_STYLING_SUBJECTS = 3
export const MAX_STYLING_PROMPT_LENGTH = 2000
export const MAX_BUILT_IN_SLOT_CARDS = 8

export interface StylingRouteQuote {
  model: string
  group?: string
  quote: { usd: number; credits: number } | null
}

const CREDITS_PER_USD = 10

function stylingFactsForModel(
  modelName: string
): Record<string, string | number> {
  if (modelName === 'gpt-image-2.6') {
    return { image_count: 1, version: 'flare', resolution: '1K' }
  }
  if (modelName === 'nano-banana-3') {
    return { image_count: 1, resolution: '1K' }
  }
  return { image_count: 1 }
}

function evaluateRowUnitUsd(row: PricingRow): number | null {
  if (row.billing_mode === 'tiered_expr') {
    const rawExpr = row.billing_expr?.trim()
    if (!rawExpr) return null
    const { billingExpr } = splitBillingExprAndRequestRules(rawExpr)
    if (!billingExpr.trim()) return null

    const usageSchema: BillingUsageSchema | undefined = row.billing_usage_schema
    const facts = stylingFactsForModel(row.model_name)
    if (usageSchema) {
      for (const [field, def] of Object.entries(usageSchema)) {
        if (!Object.hasOwn(facts, field) && def.enum?.length) {
          facts[field] = def.enum[0]
        }
      }
    }
    if (usageSchema && Object.keys(usageSchema).length > 0) {
      const config = tryParseTaskVisualConfig(billingExpr, usageSchema)
      if (config) {
        const res = evaluateTaskVisualConfig(config, facts, usageSchema)
        return res && Number.isFinite(res.total) && res.total > 0
          ? res.total
          : null
      }
      if (validateTaskExpression(billingExpr, usageSchema).status === 'valid') {
        const res = evaluateBillingExpression(billingExpr, { usage: facts })
        return res.status === 'success' && res.cost > 0 ? res.cost : null
      }
      return null
    }
    const compiled = compileBillingExpression(billingExpr)
    if (compiled.status === 'ready') {
      const evaluated = evaluateBillingExpression(compiled, { usage: facts })
      if (evaluated.status === 'success' && evaluated.cost > 0) {
        return evaluated.billingUnit === 'request'
          ? evaluated.cost / 1_000_000
          : evaluated.cost
      }
    }
    return null
  }

  if (
    row.model_price != null &&
    Number.isFinite(row.model_price) &&
    row.model_price > 0
  ) {
    return row.model_price
  }
  return null
}

function pickUsableGroup(
  row: PricingRow,
  userGroups: Record<string, { ratio: number; desc?: string }> | undefined,
  preferredGroup?: string
): string | null {
  const enabled = row.enable_groups ?? []
  if (!enabled.length || !userGroups) return null
  if (
    preferredGroup &&
    enabled.includes(preferredGroup) &&
    userGroups[preferredGroup]
  ) {
    return preferredGroup
  }
  if (enabled.includes('default') && userGroups.default) {
    return 'default'
  }
  for (const group of enabled) {
    if (group !== 'auto' && userGroups[group]) {
      return group
    }
  }
  return null
}

export function resolveStylingRoute(
  pricing: PricingResponse | undefined,
  userGroups: Record<string, { ratio: number; desc?: string }> | undefined,
  preferredModel?: string,
  preferredGroup?: string
): StylingRouteQuote | null {
  const rows = pricing?.data ?? []
  const candidates = preferredModel
    ? [
        preferredModel,
        ...STYLING_MODELS.filter((model) => model !== preferredModel),
      ]
    : [...STYLING_MODELS]

  for (const modelName of candidates) {
    const row = rows.find((item) => item.model_name === modelName)
    if (!row) continue
    const group = pickUsableGroup(row, userGroups, preferredGroup)
    if (!group) continue
    const ratio = pricing?.group_ratio?.[group] ?? userGroups?.[group]?.ratio
    if (ratio == null || !Number.isFinite(ratio) || ratio < 0) {
      return { model: modelName, group, quote: null }
    }
    const unitUsd = evaluateRowUnitUsd(row)
    if (unitUsd == null) {
      return { model: modelName, group, quote: null }
    }
    const usd = unitUsd * ratio
    return {
      model: modelName,
      group,
      quote: Number.isFinite(usd)
        ? { usd, credits: usd * CREDITS_PER_USD }
        : null,
    }
  }
  return null
}

export function availableStylingModels(
  pricing: PricingResponse | undefined,
  userGroups: Record<string, { ratio: number; desc?: string }> | undefined
): string[] {
  const rows = pricing?.data ?? []
  return STYLING_MODELS.filter((modelName) => {
    const row = rows.find((item) => item.model_name === modelName)
    return row ? pickUsableGroup(row, userGroups) !== null : false
  })
}

/** Cap template-capable categories at 8 built-in cards and strip legacy placeholders. */
export function visibleStylingOptions(
  cat: StylingCategoryItem
): StylingOptionItem[] {
  const clean = cat.options.filter((opt) => opt.id !== 'keep_original')
  return cat.template_slot ? clean.slice(0, MAX_BUILT_IN_SLOT_CARDS) : clean
}

export function defaultStylingSelection(taxonomy?: StylingTaxonomy): Selection {
  const next: Selection = {}
  for (const cat of taxonomy?.categories ?? []) {
    if (cat.default_option && cat.default_option !== 'keep_original') {
      next[cat.id] = [cat.default_option]
    }
  }
  return next
}

export function defaultStylingOpenGroups(taxonomy?: StylingTaxonomy): string[] {
  const open = (taxonomy?.categories ?? [])
    .filter((cat) => cat.default_open)
    .map((cat) => cat.id)
  return open.length ? open : ['body_type', 'makeup']
}

export function referencesRecordToList(
  references: Partial<Record<StylingRefSlot, StylingReferenceMeta>>
): StylingReferenceMeta[] {
  const out: StylingReferenceMeta[] = []
  for (const slot of STYLING_REF_SLOTS) {
    const entry = references[slot]
    if (entry?.url) {
      out.push(entry)
    }
  }
  return out
}

export function stylingReferencesFromArray(
  list?: StylingReferenceMeta[]
): Partial<Record<StylingRefSlot, StylingReferenceMeta>> {
  const out: Partial<Record<StylingRefSlot, StylingReferenceMeta>> = {}
  for (const item of list ?? []) {
    if (!item?.slot || !item.url) continue
    // Legacy history tasks stored lighting templates under slot "style".
    const slot: StylingRefSlot =
      item.slot === 'style' && item.template_id?.startsWith('shisei-light-')
        ? 'lighting'
        : item.slot
    out[slot] = { ...item, slot }
  }
  return out
}

export function resolveQuickPickTitle(
  pick: StylingQuickPick,
  t: (key: string) => string,
  lang: string
): string {
  if (pick.title_key) {
    const translated = t(pick.title_key)
    if (translated && translated !== pick.title_key) {
      return translated
    }
  }
  if (lang.toLowerCase().startsWith('zh') && pick.title_zh) {
    return pick.title_zh
  }
  return pick.title || pick.title_key || pick.title_zh || pick.id
}
