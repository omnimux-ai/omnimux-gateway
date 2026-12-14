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
import { describe, expect, it } from 'vitest'

import {
  quoteVideoCredits,
  VIDEO_MODEL,
  VIDEO_QUOTE_GROUPS,
  videoQuoteGroup,
} from '../lib/video-quote'
import type { PricingResponse, PricingRow } from '../types'

const ALL_GROUPS = [
  'seedance-2-5-480p-plus',
  'seedance-2-5-720p-plus',
  'seedance-2-5-1080p-plus',
]

function videoPricing(overrides: Partial<PricingRow> = {}): PricingResponse {
  return {
    success: true,
    data: [
      {
        model_name: VIDEO_MODEL,
        vendor_id: 23,
        quota_type: 1,
        model_price: 0.8,
        enable_groups: ALL_GROUPS,
        ...overrides,
      },
    ],
    vendors: [],
    group_ratio: {
      'seedance-2-5-480p-plus': 0.15625,
      'seedance-2-5-720p-plus': 0.55,
      'seedance-2-5-1080p-plus': 0.376838,
    },
  }
}

const USER_GROUPS = {
  'seedance-2-5-480p-plus': { ratio: 0.15625 },
  'seedance-2-5-720p-plus': { ratio: 0.55 },
  'seedance-2-5-1080p-plus': { ratio: 0.376838 },
}

describe('videoQuoteGroup', () => {
  it.each(['480p', '720p', '1080p'])(
    'maps the workbench %s tier to its pinned plus group',
    (resolution) => {
      expect(videoQuoteGroup(resolution)).toBe(VIDEO_QUOTE_GROUPS[resolution])
    }
  )

  it('rejects unsupported resolutions the workbench does not sell', () => {
    expect(videoQuoteGroup('360p')).toBeNull()
  })
})

describe('quoteVideoCredits', () => {
  it('prices a 20s 720p clip from the account group ratio', () => {
    const quote = quoteVideoCredits(videoPricing(), USER_GROUPS, '720p', 20)
    expect(quote).not.toBeNull()
    expect(quote?.usd).toBeCloseTo(8.8, 6)
    expect(quote?.credits).toBeCloseTo(88, 6)
  })

  it('prices all three resolution tiers from their plus group ratios', () => {
    expect(
      quoteVideoCredits(videoPricing(), USER_GROUPS, '480p', 10)?.credits
    ).toBeCloseTo(12.5, 6)
    expect(
      quoteVideoCredits(videoPricing(), USER_GROUPS, '720p', 7)?.credits
    ).toBeCloseTo(30.8, 6)
    expect(
      quoteVideoCredits(videoPricing(), USER_GROUPS, '1080p', 10)?.credits
    ).toBeCloseTo(30.14704, 5)
  })

  it('uses the account special ratio instead of applying the discount twice', () => {
    const quote = quoteVideoCredits(
      videoPricing(),
      { 'seedance-2-5-720p-plus': { ratio: 0.44 } },
      '720p',
      20
    )
    expect(quote?.credits).toBeCloseTo(70.4, 6)
  })

  it('ignores the catalog-wide group_ratio when the account ratio is supplied', () => {
    const pricing = videoPricing()
    pricing.group_ratio = { 'seedance-2-5-720p-plus': 1 }
    const quote = quoteVideoCredits(pricing, USER_GROUPS, '720p', 20)
    expect(quote?.credits).toBeCloseTo(88, 6)
  })

  it('accepts both duration boundaries', () => {
    expect(
      quoteVideoCredits(videoPricing(), USER_GROUPS, '720p', 5)?.credits
    ).toBeCloseTo(22, 6)
    expect(
      quoteVideoCredits(videoPricing(), USER_GROUPS, '720p', 30)?.credits
    ).toBeCloseTo(132, 6)
  })

  it.each([4, 31, 7.5, 0, -4])(
    'returns null for an out-of-range duration of %s',
    (seconds) => {
      expect(
        quoteVideoCredits(videoPricing(), USER_GROUPS, '720p', seconds)
      ).toBeNull()
    }
  )

  it('returns null when the video model is not in the catalog', () => {
    const pricing = videoPricing({ model_name: 'gpt-image-2.5' })
    expect(quoteVideoCredits(pricing, USER_GROUPS, '720p', 20)).toBeNull()
  })

  it('returns null when the tier group is not enabled for the model', () => {
    const pricing = videoPricing({ enable_groups: ['vip'] })
    expect(quoteVideoCredits(pricing, USER_GROUPS, '720p', 20)).toBeNull()
  })

  it('returns null when an expression-billed model has no billing expression', () => {
    const pricing = videoPricing({ billing_mode: 'tiered_expr' })
    expect(quoteVideoCredits(pricing, USER_GROUPS, '720p', 20)).toBeNull()
  })

  it('prices a tiered_expr video model with and without a usage schema', () => {
    const withSchema = videoPricing({
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("base", u("seconds") * 0.8)',
      billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
    })
    const quote = quoteVideoCredits(withSchema, USER_GROUPS, '720p', 20)
    expect(quote?.usd).toBeCloseTo(8.8, 6)
    expect(quote?.credits).toBeCloseTo(88, 6)

    const withoutSchema = videoPricing({
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("base", u("seconds") * 0.8)',
    })
    expect(
      quoteVideoCredits(withoutSchema, USER_GROUPS, '720p', 7)?.credits
    ).toBeCloseTo(30.8, 6)
  })

  it('selects the matching resolution tier in tiered_expr mode', () => {
    const tiered = videoPricing({
      billing_mode: 'tiered_expr',
      billing_expr:
        'u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.8) : tier("720p", u("seconds") * 0.4)',
      billing_usage_schema: {
        seconds: { type: 'number', unit: 'second' },
        resolution: { enum: ['720p', '1080p'] },
      },
    })
    const quote = quoteVideoCredits(
      tiered,
      { 'seedance-2-5-1080p-plus': { ratio: 0.44 } },
      '1080p',
      20
    )
    expect(quote?.credits).toBeCloseTo(70.4, 6)
  })

  it.each([
    'tier("base", p * 2)',
    'tier("request", fixed(0.8))',
    'tier("broken", ???)',
  ])('returns null for unsupported task expression %s', (billingExpr) => {
    const pricing = videoPricing({
      billing_mode: 'tiered_expr',
      billing_expr: billingExpr,
      billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
    })
    expect(quoteVideoCredits(pricing, USER_GROUPS, '1080p', 20)).toBeNull()
  })

  it.each([0, -0.5, Number.NaN, Number.POSITIVE_INFINITY])(
    'returns null for an unusable group ratio of %s',
    (ratio) => {
      expect(
        quoteVideoCredits(
          videoPricing(),
          { 'seedance-2-5-720p-plus': { ratio } },
          '720p',
          20
        )
      ).toBeNull()
    }
  )

  it.each([0, -1, Number.NaN, Number.POSITIVE_INFINITY, undefined])(
    'returns null for an unusable per-second price of %s',
    (modelPrice) => {
      expect(
        quoteVideoCredits(
          videoPricing({ model_price: modelPrice }),
          USER_GROUPS,
          '1080p',
          20
        )
      ).toBeNull()
    }
  )

  it('returns null when the pricing or groups payload is missing', () => {
    expect(quoteVideoCredits(undefined, USER_GROUPS, '1080p', 20)).toBeNull()
    expect(quoteVideoCredits(videoPricing(), undefined, '1080p', 20)).toBeNull()
    expect(quoteVideoCredits(videoPricing(), {}, '1080p', 20)).toBeNull()
  })
})
