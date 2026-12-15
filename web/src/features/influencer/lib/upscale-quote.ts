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
import type { BillingQuote } from '@/features/pricing/types'

import type { UpscaleImageModelOption, UpscaleVideoModelOption } from '../types'

const CREDITS_PER_USD = 10

export interface UpscaleCreditQuote {
  usd: number
  credits: number
}

function readPositiveNumber(value: unknown): number | null {
  return typeof value === 'number' && Number.isFinite(value) && value > 0
    ? value
    : null
}

function resolveScopedGroup(
  billingQuote: BillingQuote
): BillingQuote['groups'][string] | null {
  const entries = Object.entries(billingQuote.groups ?? {}).filter(([, entry]) =>
    Boolean(entry && Number.isFinite(entry.ratio) && entry.ratio >= 0)
  )
  if (entries.length === 0) return null
  if (entries.length === 1) return entries[0][1]
  return billingQuote.groups.default ?? null
}

function resolveScalarUnitUsd(
  billingQuote: BillingQuote,
  group: BillingQuote['groups'][string]
): number | null {
  if (group.unit_usd != null) {
    return readPositiveNumber(group.unit_usd)
  }
  const base = readPositiveNumber(billingQuote.base_usd)
  if (base === null) return null
  return Number.isFinite(group.ratio) && group.ratio > 0
    ? base * group.ratio
    : null
}

function readTierUnitUsd(
  tier: { unit_usd?: number; base_usd?: number },
  fallbackRatio?: number
): number | null {
  if (tier.unit_usd != null) {
    return readPositiveNumber(tier.unit_usd)
  }
  const base = readPositiveNumber(tier.base_usd)
  if (base === null) return null
  if (fallbackRatio != null && Number.isFinite(fallbackRatio) && fallbackRatio > 0) {
    return base * fallbackRatio
  }
  return null
}

function pickUniqueTierUnitUsd(
  matchedTiers: Array<{ unit_usd?: number; base_usd?: number }>,
  fallbackRatio?: number
): number | null {
  if (matchedTiers.length === 0) return null
  let picked: number | null = null
  for (const tier of matchedTiers) {
    const unitUsd = readTierUnitUsd(tier, fallbackRatio)
    if (unitUsd === null) return null
    if (picked !== null && Math.abs(picked - unitUsd) > 1e-12) {
      return null
    }
    picked = unitUsd
  }
  return picked
}

/** Matches Volcengine AI MediaKit billing tier cutoffs in `plugins/tasks/volc-mediakit/plugin.js`. */
export function shortEdgeToBillingTier(shortEdge?: number): string {
  if (shortEdge == null || !Number.isFinite(shortEdge) || shortEdge <= 0) {
    return ''
  }
  if (shortEdge <= 720) return '720p'
  if (shortEdge <= 1080) return '1080p'
  if (shortEdge <= 1440) return '2k'
  return '4k'
}

export function resolutionToBillingTier(options: {
  resolution?: string
  resolutionLimit?: string
  defaultResolution?: string
  sourceShortEdge?: number
}): string {
  const limitRaw = (options.resolutionLimit ?? '').trim()
  if (limitRaw) {
    const parsedLimit = Number(limitRaw)
    if (!Number.isFinite(parsedLimit) || parsedLimit <= 0) {
      return ''
    }
    return shortEdgeToBillingTier(parsedLimit)
  }
  const token = (options.resolution ?? '').trim().toLowerCase()
  if (token) {
    if (
      token === '240p' ||
      token === '360p' ||
      token === '480p' ||
      token === '540p' ||
      token === '720p'
    ) {
      return '720p'
    }
    if (token === '1080p' || token === '2k' || token === '4k') return token
    return ''
  }
  const defToken = (options.defaultResolution ?? '').trim().toLowerCase()
  if (defToken) {
    return resolutionToBillingTier({ resolution: defToken })
  }
  return shortEdgeToBillingTier(options.sourceShortEdge)
}

export function fpsToBillingTier(fpsRaw?: string): 'lte30' | '30_60' | '60_120' {
  const trimmed = (fpsRaw ?? '').trim()
  if (!trimmed) return 'lte30'
  const fps = Number(trimmed)
  if (!Number.isFinite(fps) || fps <= 0 || fps <= 30) return 'lte30'
  if (fps <= 60) return '30_60'
  return '60_120'
}

export function quoteImageUpscaleCredits(
  model: UpscaleImageModelOption,
  options: { resolution?: string; imageCount: number }
): UpscaleCreditQuote | null {
  const bq = model.billing_quote
  if (!model.available || !bq || bq.kind === 'dynamic') return null
  const count =
    Number.isInteger(options.imageCount) && options.imageCount > 0
      ? options.imageCount
      : 1
  const group = resolveScopedGroup(bq)
  if (!group) return null

  if (bq.kind === 'fixed') {
    const unitUsd = resolveScalarUnitUsd(bq, group)
    if (unitUsd === null) return null
    return { usd: unitUsd, credits: unitUsd * CREDITS_PER_USD }
  }

  if (bq.kind === 'linear') {
    const unitUsd = resolveScalarUnitUsd(bq, group)
    if (unitUsd === null) return null
    const usd = unitUsd * count
    return Number.isFinite(usd) && usd > 0
      ? { usd, credits: usd * CREDITS_PER_USD }
      : null
  }

  if (bq.kind === 'tiered') {
    const resKey = (
      options.resolution ||
      model.default_resolution ||
      ''
    )
      .trim()
      .toLowerCase()
    if (!resKey) return null
    const tiers = group.tiers?.length ? group.tiers : (bq.tiers ?? [])
    const matched = tiers.filter((t) => {
      const whenRes = String(t.when?.resolution ?? '').trim().toLowerCase()
      const tierName = String(t.tier ?? '').trim().toLowerCase()
      return whenRes === resKey || tierName === resKey
    })
    const unitUsd = pickUniqueTierUnitUsd(matched, group.ratio)
    if (unitUsd === null) return null
    const usd = unitUsd * count
    return Number.isFinite(usd) && usd > 0
      ? { usd, credits: usd * CREDITS_PER_USD }
      : null
  }

  return null
}

export function quoteVideoUpscaleCredits(
  model: UpscaleVideoModelOption,
  options: {
    resolution?: string
    resolutionLimit?: string
    fps?: string
    durationSec?: number
    sourceShortEdge?: number
  }
): UpscaleCreditQuote | null {
  const bq = model.billing_quote
  if (!model.available || !bq || bq.kind === 'dynamic') return null

  const trimmedFps = (options.fps ?? '').trim()
  if (trimmedFps !== '') {
    const fpsVal = Number(trimmedFps)
    if (
      !Number.isFinite(fpsVal) ||
      fpsVal <= 0 ||
      fpsVal < model.fps_min ||
      fpsVal > model.fps_max
    ) {
      return null
    }
  }

  const group = resolveScopedGroup(bq)
  if (!group) return null
  if (bq.kind === 'fixed') {
    const unitUsd = resolveScalarUnitUsd(bq, group)
    if (unitUsd === null) return null
    return { usd: unitUsd, credits: unitUsd * CREDITS_PER_USD }
  }

  if (
    options.durationSec == null ||
    !Number.isFinite(options.durationSec) ||
    options.durationSec <= 0
  ) {
    return null
  }

  if (bq.kind === 'linear') {
    const unitUsd = resolveScalarUnitUsd(bq, group)
    if (unitUsd === null) return null
    const usd = unitUsd * options.durationSec
    return Number.isFinite(usd) && usd > 0
      ? { usd, credits: usd * CREDITS_PER_USD }
      : null
  }

  if (bq.kind === 'tiered') {
    const limitRaw = (options.resolutionLimit ?? '').trim()
    if (limitRaw !== '') {
      if (!model.supports_resolution_limit) return null
      const parsedLimit = Number(limitRaw)
      const minLim = model.resolution_limit_min ?? 128
      const maxLim = model.resolution_limit_max ?? 2160
      if (
        !Number.isInteger(parsedLimit) ||
        parsedLimit < minLim ||
        parsedLimit > maxLim
      ) {
        return null
      }
    }
    const resTier = resolutionToBillingTier({
      resolution: options.resolution,
      resolutionLimit: options.resolutionLimit,
      defaultResolution: model.default_resolution,
      sourceShortEdge: options.sourceShortEdge,
    })
    if (!resTier) return null
    const fpsTier = fpsToBillingTier(options.fps)
    const tiers = group.tiers?.length ? group.tiers : (bq.tiers ?? [])
    const matched = tiers.filter((t) => {
      const whenRes = String(t.when?.resolution ?? '').trim().toLowerCase()
      const whenFps = String(t.when?.fps_tier ?? '').trim().toLowerCase()
      return whenRes === resTier && (!whenFps || whenFps === fpsTier)
    })
    const unitUsd = pickUniqueTierUnitUsd(matched, group.ratio)
    if (unitUsd === null) return null
    const usd = unitUsd * options.durationSec
    return Number.isFinite(usd) && usd > 0
      ? { usd, credits: usd * CREDITS_PER_USD }
      : null
  }

  return null
}
