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
import { TOKEN_VARIABLES } from '@/features/pricing/lib/billing-expression/types'
import { quoteFixedImageExpression } from '@/features/pricing/lib/credits'
import { validateTaskExpression } from '@/features/pricing/lib/plugin-pricing'
import {
  evaluateTaskVisualConfig,
  tryParseTaskVisualConfig,
} from '@/features/pricing/lib/task-expr'
import type { BillingUsageSchema } from '@/features/pricing/types'

import type { PricingRow, PricingResponse } from '../types'

export const PRIMARY_IMAGE_MODEL = 'gpt-image-2.6'
export const SUNBURST_MODEL = 'gpt-image-2.5-sunburst'
export const IMAGE_QUOTE_GROUP = 'gpt-image-2.5-sunburst-image'
/**
 * Audited image route that predates the Sunburst workbench. The gateway still
 * sells it (GoEasy economy line), so the workbench keeps generating when the
 * Sunburst route is staged off or otherwise unusable for this account.
 */
export const ECONOMY_MODEL = 'gpt-image-2.5'
export const ECONOMY_QUOTE_GROUP = 'gpt-image-2.5-economy'

const IMAGE_ENDPOINT = 'image-generation'
const IMAGE_TAG = 'Image Generation'
const PRIMARY_IMAGE_USAGE_FACTS: Readonly<Record<string, string | number>> = {
  image_count: 1,
  version: 'flare',
  resolution: '1K',
}

export interface ImageRoute {
  model: string
  group?: string
}

/** Legacy fallback order when gpt-image-2.6 is unavailable. */
const IMAGE_ROUTES: readonly ImageRoute[] = [
  { model: SUNBURST_MODEL, group: IMAGE_QUOTE_GROUP },
  { model: ECONOMY_MODEL, group: ECONOMY_QUOTE_GROUP },
]

/**
 * Image-generation models, read straight from the gateway pricing payload.
 *
 * The gateway is the single source of truth: whatever it advertises as image
 * generation is offered here, with no local allow/deny list. Adding or
 * delisting a model upstream is therefore reflected without a code change.
 */
export function imageModels(
  pricing: PricingResponse | undefined
): PricingRow[] {
  if (!pricing) return []
  return (pricing.data ?? []).filter(
    (m) =>
      (m.supported_endpoint_types ?? []).includes(IMAGE_ENDPOINT) ||
      (m.tags ?? []).includes(IMAGE_TAG)
  )
}

export function vendorName(
  pricing: PricingResponse | undefined,
  vendorId: number
): string {
  const v = pricing?.vendors?.find((x) => x.id === vendorId)
  return v?.name ?? `Vendor ${vendorId}`
}

function evaluateFixedImageUnitUsd(expr: string): number | null {
  const compiled = compileBillingExpression(expr)
  if (
    compiled.status !== 'ready' ||
    [...compiled.variables].some((name) => name !== 'image_count') ||
    [...compiled.functions].some((name) => name !== 'tier' && name !== 'fixed')
  ) {
    return null
  }
  const evaluated = evaluateBillingExpression(compiled, { imageCount: 1 })
  if (evaluated.status !== 'success' || evaluated.billingUnit !== 'request') {
    return null
  }
  return evaluated.cost / 1_000_000
}

function evaluatePrimaryImageUnitUsd(row: PricingRow): number | null {
  const rawExpr = row.billing_expr?.trim()
  if (!rawExpr) return null
  const { billingExpr, requestRuleExpr } =
    splitBillingExprAndRequestRules(rawExpr)
  if (!billingExpr.trim() || requestRuleExpr.trim() !== '') return null

  const usageSchema: BillingUsageSchema | undefined = row.billing_usage_schema
  const facts: Record<string, string | number> = {
    ...PRIMARY_IMAGE_USAGE_FACTS,
  }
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
      return res && Number.isFinite(res.total) && res.total >= 0
        ? res.total
        : null
    }
    const validation = validateTaskExpression(billingExpr, usageSchema)
    if (validation.status === 'valid') {
      const res = evaluateBillingExpression(billingExpr, { usage: facts })
      if (res.status !== 'success') return null
      const cost =
        res.billingUnit === 'request' ? res.cost / 1_000_000 : res.cost
      return Number.isFinite(cost) && cost >= 0 ? cost : null
    }
    if (
      validation.status === 'invalid' &&
      validation.issue.kind === 'fixed_unsupported'
    ) {
      return evaluateFixedImageUnitUsd(billingExpr)
    }
    return null
  }

  const compiled = compileBillingExpression(billingExpr)
  if (compiled.status !== 'ready') return null
  if (compiled.functions.has('u')) {
    if (TOKEN_VARIABLES.some((v) => compiled.variables.has(v))) {
      return null
    }
    const res = evaluateBillingExpression(compiled, { usage: facts })
    if (res.status !== 'success') return null
    const cost = res.billingUnit === 'request' ? res.cost / 1_000_000 : res.cost
    return Number.isFinite(cost) && cost >= 0 ? cost : null
  }
  return evaluateFixedImageUnitUsd(billingExpr)
}

/** Estimate one image from the active catalog price; unknown expressions stay blank. */
export function quoteCredits(
  row: PricingRow | undefined,
  group: string | undefined,
  groupRatio: Record<string, number> | undefined
): { usd: number; credits: number } | null {
  if (!row || !group) return null
  const ratio = groupRatio?.[group]
  if (ratio == null || !Number.isFinite(ratio) || ratio < 0) return null
  let unitPrice = row.model_price
  if (row.billing_mode === 'tiered_expr') {
    if (row.model_name === SUNBURST_MODEL) {
      return quoteFixedImageExpression(row.billing_expr ?? '', ratio)
    }
    const evaluated =
      row.model_name === PRIMARY_IMAGE_MODEL
        ? evaluatePrimaryImageUnitUsd(row)
        : evaluateFixedImageUnitUsd(row.billing_expr ?? '')
    if (evaluated == null) return null
    unitPrice = evaluated
  }
  if (unitPrice == null || !Number.isFinite(unitPrice) || unitPrice < 0) {
    return null
  }
  const usd = unitPrice * ratio
  if (!Number.isFinite(usd)) return null
  return { usd, credits: usd * 10 }
}

function primaryImageCandidateGroups(
  row: PricingRow | undefined,
  userGroups: Record<string, { ratio: number; desc?: string }> | undefined
): string[] {
  if (!row || row.model_name !== PRIMARY_IMAGE_MODEL || !userGroups) {
    return []
  }
  const seen = new Set<string>()
  const candidates: string[] = []
  for (const g of row.enable_groups ?? []) {
    if (!g || g === 'auto' || seen.has(g) || !userGroups[g]) continue
    seen.add(g)
    candidates.push(g)
  }
  const defaultIndex = candidates.indexOf('default')
  if (defaultIndex > 0) {
    candidates.splice(defaultIndex, 1)
    candidates.unshift('default')
  }
  return candidates
}

/** Existing image price anchor; the gateway owns compatible supplier selection. */
export function pickImageQuoteGroup(
  row: PricingRow | undefined,
  userGroups: Record<string, { ratio: number; desc?: string }> | undefined,
  group?: string
): string | null {
  if (row?.model_name === PRIMARY_IMAGE_MODEL) {
    if (group !== undefined) {
      if (
        !group ||
        group === 'auto' ||
        !row.enable_groups?.includes(group) ||
        !userGroups?.[group]
      ) {
        return null
      }
      return group
    }
    return primaryImageCandidateGroups(row, userGroups)[0] ?? null
  }
  const targetGroup = group ?? IMAGE_QUOTE_GROUP
  const expectedModel =
    targetGroup === IMAGE_QUOTE_GROUP ? SUNBURST_MODEL : ECONOMY_MODEL
  if (row?.model_name !== expectedModel) return null
  if (!row.enable_groups?.includes(targetGroup) || !userGroups?.[targetGroup]) {
    return null
  }
  return targetGroup
}

/**
 * The gateway is the source of truth for which image route this account can
 * actually buy. Prefer the live gpt-image-2.6 route, then fall back to the
 * legacy Sunburst and economy routes when 2.6 is unavailable.
 */
export function resolveImageRoute(
  models: PricingRow[],
  userGroups: Record<string, { ratio: number; desc?: string }> | undefined,
  groupRatio: Record<string, number> | undefined
): ImageRoute | null {
  const primaryRow = models.find((m) => m.model_name === PRIMARY_IMAGE_MODEL)
  for (const group of primaryImageCandidateGroups(primaryRow, userGroups)) {
    if (quoteCredits(primaryRow, group, groupRatio)) {
      return { model: PRIMARY_IMAGE_MODEL, group }
    }
  }
  for (const route of IMAGE_ROUTES) {
    const row = models.find((m) => m.model_name === route.model)
    const group = pickImageQuoteGroup(row, userGroups, route.group)
    if (!group) continue
    if (!quoteCredits(row, group, groupRatio)) continue
    return { model: route.model, group }
  }
  return null
}

/** Quote an exact historical route without the new-task fallback. */
export function quoteHistoricalImageRoute(
  route: ImageRoute,
  pricing: PricingResponse | undefined,
  groups: Record<string, { ratio: number }> | undefined,
  reference: boolean
): { usd: number; credits: number } | null {
  if (
    !route.model ||
    !route.group ||
    route.group === 'auto' ||
    route.model.includes('@')
  ) {
    return null
  }
  if (
    route.model !== PRIMARY_IMAGE_MODEL &&
    (reference || route.model === SUNBURST_MODEL) &&
    !IMAGE_ROUTES.some(
      ({ model, group }) => model === route.model && group === route.group
    )
  ) {
    return null
  }
  const row = imageModels(pricing).find(
    (entry) => entry.model_name === route.model
  )
  if (!row?.enable_groups?.includes(route.group) || !groups?.[route.group]) {
    return null
  }
  return quoteCredits(row, route.group, pricing?.group_ratio)
}

export interface GroupOption {
  name: string
  ratio: number
  desc?: string
}

/** Groups the picked model can run in, intersected with the user's usable groups. */
export function availableGroups(
  row: PricingRow | undefined,
  userGroups: Record<string, { ratio: number; desc?: string }>,
  groupRatio: Record<string, number> | undefined
): GroupOption[] {
  const names = row?.enable_groups?.length
    ? row.enable_groups
    : Object.keys(userGroups)
  const seen = new Set<string>()
  const out: GroupOption[] = []
  for (const name of names) {
    if (seen.has(name)) continue
    seen.add(name)
    if (userGroups && Object.keys(userGroups).length && !userGroups[name]) {
      continue
    }
    out.push({
      name,
      ratio: groupRatio?.[name] ?? userGroups[name]?.ratio ?? 1,
      desc: userGroups[name]?.desc,
    })
  }
  return out
}
