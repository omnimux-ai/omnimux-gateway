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
import type { BillingQuote, BillingQuoteGroup } from '@/features/pricing/types'

import type {
  InfluencerWebOptions,
  MotionMode,
  PricingResponse,
} from '../types'
import { PRIMARY_IMAGE_MODEL, type ImageRoute } from './catalog'
import {
  resolveStylingRoute,
  STYLING_MODELS,
  type StylingRouteQuote,
} from './styling'

const CREDITS_PER_USD = 10

export function isInfluencerPrivateGroup(group?: string | null): boolean {
  return Boolean(group && /^inf-/i.test(group.trim()))
}

function selectQuoteGroupEntry(
  quote: BillingQuote | undefined
): BillingQuoteGroup | undefined {
  if (!quote?.groups) return undefined
  if (quote.groups.default) return quote.groups.default
  const values = Object.values(quote.groups)
  return values[0]
}

export function hasOptionsVideoResolution(
  options: InfluencerWebOptions | null | undefined,
  resolution: string
): boolean {
  return Boolean(
    options?.video?.resolutions &&
    Object.hasOwn(options.video.resolutions, resolution)
  )
}

export function quoteBillingQuoteImage(
  quote: BillingQuote | undefined,
  opts?: { resolution?: string; version?: string; imageCount?: number }
): { usd: number; credits: number } | null {
  const groupEntry = selectQuoteGroupEntry(quote)
  if (!groupEntry) return null

  let unitUsd = groupEntry.unit_usd
  if (groupEntry.tiers?.length) {
    const targetRes = (opts?.resolution ?? '1K').trim().toLowerCase()
    const targetVer = (opts?.version ?? 'flare').trim().toLowerCase()
    const resMatches = groupEntry.tiers.filter((tier) => {
      const key = String(tier.when?.resolution ?? tier.tier ?? '')
        .trim()
        .toLowerCase()
      return key === targetRes
    })
    const versioned = resMatches.find(
      (tier) =>
        String(tier.when?.version ?? '')
          .trim()
          .toLowerCase() === targetVer
    )
    const matched = versioned ?? resMatches[0] ?? groupEntry.tiers[0]
    unitUsd = matched?.unit_usd
  }

  if (unitUsd == null || !Number.isFinite(unitUsd) || unitUsd < 0) {
    return null
  }
  const imageCount = opts?.imageCount ?? 1
  if (!Number.isFinite(imageCount) || imageCount <= 0) return null
  const usd = unitUsd * imageCount
  if (!Number.isFinite(usd)) return null
  return { usd, credits: usd * CREDITS_PER_USD }
}

export function quoteBillingQuoteVideo(
  quote: BillingQuote | undefined,
  seconds: number,
  bounds?: { minSeconds?: number; maxSeconds?: number }
): { usd: number; credits: number } | null {
  const minSeconds = bounds?.minSeconds ?? 2
  const maxSeconds = bounds?.maxSeconds ?? 30
  if (
    !Number.isInteger(seconds) ||
    seconds < minSeconds ||
    seconds > maxSeconds
  ) {
    return null
  }
  const groupEntry = selectQuoteGroupEntry(quote)
  const unitUsd = groupEntry?.unit_usd ?? groupEntry?.tiers?.[0]?.unit_usd
  if (unitUsd == null || !Number.isFinite(unitUsd) || unitUsd <= 0) {
    return null
  }
  const usd = unitUsd * seconds
  if (!Number.isFinite(usd)) return null
  return { usd, credits: usd * CREDITS_PER_USD }
}

export function resolveOptionsImageRoute(
  options: InfluencerWebOptions | null | undefined
): { route: ImageRoute; quote: { usd: number; credits: number } } | null {
  const entry = options?.character?.models?.find(
    (model) => model.id === PRIMARY_IMAGE_MODEL
  )
  if (!entry || !entry.available || !entry.billing_quote) return null
  const quote = quoteBillingQuoteImage(entry.billing_quote, {
    resolution: '1K',
  })
  if (!quote) return null
  return {
    route: { model: PRIMARY_IMAGE_MODEL },
    quote,
  }
}

export function resolveOptionsStylingRoute(
  options: InfluencerWebOptions | null | undefined,
  pricing: PricingResponse | undefined,
  userGroups: Record<string, { ratio: number; desc?: string }> | undefined,
  preferredModel?: string
): StylingRouteQuote | null {
  const candidates = preferredModel
    ? [
        preferredModel,
        ...STYLING_MODELS.filter((model) => model !== preferredModel),
      ]
    : [...STYLING_MODELS]

  for (const modelName of candidates) {
    const entry = options?.styling?.models?.find(
      (model) => model.id === modelName
    )
    if (!entry || !entry.available || !entry.billing_quote) continue
    const quote = quoteBillingQuoteImage(entry.billing_quote, {
      resolution: '1K',
    })
    if (modelName === PRIMARY_IMAGE_MODEL) {
      if (quote) {
        return { model: modelName, quote }
      }
      continue
    }
    const fallback = resolveStylingRoute(pricing, userGroups, modelName)
    if (fallback && fallback.model === modelName && fallback.group) {
      return {
        model: modelName,
        group: fallback.group,
        quote: quote ?? fallback.quote,
      }
    }
  }
  return null
}

export function quoteOptionsVideoCredits(
  options: InfluencerWebOptions | null | undefined,
  resolution: string,
  seconds: number,
  mode?: MotionMode
): { usd: number; credits: number } | null {
  const resEntry = options?.video?.resolutions?.[resolution]
  if (!resEntry) return null
  let selectedQuote: BillingQuote | undefined
  if (mode === 'recreate') {
    if (resEntry.recreate_available === false) return null
    selectedQuote =
      resEntry.recreate_billing_quote ??
      (resEntry.available ? resEntry.billing_quote : undefined)
  } else {
    if (!resEntry.available) return null
    selectedQuote = resEntry.billing_quote
  }
  return quoteBillingQuoteVideo(selectedQuote, seconds, {
    minSeconds: options?.video?.min_seconds,
    maxSeconds: options?.video?.max_seconds,
  })
}
