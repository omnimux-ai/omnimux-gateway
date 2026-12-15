import { describe, expect, it } from 'vitest'

import {
  pickImageQuoteGroup,
  quoteCredits,
  quoteHistoricalImageRoute,
  resolveImageRoute,
} from '../lib/catalog'
import type { PricingRow } from '../types'

describe('one-image quote', () => {
  const row: PricingRow = {
    model_name: 'gpt-image-2.5-sunburst',
    vendor_id: 2,
    quota_type: 1,
    model_price: 0.3,
    billing_mode: 'tiered_expr',
    billing_expr: 'tier("image", fixed(0.013072)) * image_count',
    enable_groups: ['gpt-image-2.5-sunburst-image'],
  }
  it('quotes the active image expression rather than its inactive legacy price', () => {
    const quote = quoteCredits(row, 'gpt-image-2.5-sunburst-image', {
      'gpt-image-2.5-sunburst-image': 0.112455,
    })
    expect(quote?.usd).toBe(0.00147)
    expect(quote?.credits).toBe(0.0147)
  })
  it.each([
    '',
    'tier("image", ???)',
    'tier("tokens", p * 2)',
    'tier("image", fixed(0.01))',
    'tier("image", fixed(0.01)) * image_count * image_count',
    'true ? tier("image", fixed(0.01)) * image_count : tier("image", fixed(0.02)) * image_count',
    'tier("request", fixed(0.01)) * image_count',
    'tier("image", fixed(0.01)) * (param("quality") == "high" ? 2 : 1)',
  ])(
    'leaves an unknown expression price blank rather than using a stale flat price: %s',
    (billing_expr) => {
      expect(
        quoteCredits({ ...row, billing_expr }, 'gpt-image-2.5-sunburst-image', {
          'gpt-image-2.5-sunburst-image': 1,
        })
      ).toBeNull()
    }
  )
  it('preserves an explicitly free expression and rejects invalid group ratios', () => {
    const free = {
      ...row,
      billing_expr: 'tier("image", fixed(0)) * image_count',
    }
    expect(
      quoteCredits(free, 'gpt-image-2.5-sunburst-image', {
        'gpt-image-2.5-sunburst-image': 1,
      })
    ).toEqual({ usd: 0, credits: 0 })
    expect(
      quoteCredits(row, 'gpt-image-2.5-sunburst-image', {
        'gpt-image-2.5-sunburst-image': -1,
      })
    ).toBeNull()
  })
  it.each([
    [1, 0.013072],
    [0.9, 0.011764],
    [0.8, 0.010458],
    [0.112455, 0.00147],
  ])('uses native quota rounding at group ratio %s', (ratio, usd) => {
    expect(quoteCredits(row, 'image', { image: ratio })?.usd).toBe(usd)
  })
  it('rounds a positive half quota upward and rejects saturated quotes', () => {
    expect(
      quoteCredits(
        {
          ...row,
          billing_expr: 'tier("image", fixed(0.000003)) * image_count',
        },
        'image',
        { image: 1 }
      )?.usd
    ).toBe(0.000004)
    expect(
      quoteCredits(
        { ...row, billing_expr: 'tier("image", fixed(5000)) * image_count' },
        'image',
        { image: 1 }
      )
    ).toBeNull()
  })
  it('keeps legacy per-call pricing when expression billing is not active', () => {
    expect(
      quoteCredits(
        { ...row, billing_mode: 'ratio' },
        'gpt-image-2.5-sunburst-image',
        {
          'gpt-image-2.5-sunburst-image': 0.112455,
        }
      )?.credits
    ).toBeCloseTo(0.337365, 6)
  })
  it('leaves the quote blank when its anchor price is missing rather than borrowing a cheaper supplier price', () => {
    expect(
      quoteCredits(row, 'gpt-image-2.5-sunburst-image', { default: 0.01 })
    ).toBeNull()
    expect(quoteCredits(row, undefined, { default: 0.01 })).toBeNull()
  })
})

describe('image quote group', () => {
  const mockRow: PricingRow = {
    model_name: 'gpt-image-2.5-sunburst',
    vendor_id: 1,
    quota_type: 1,
    model_price: 0.05,
    enable_groups: ['default', 'gpt-image-2.5-sunburst-image', 'vip'],
  }

  it('keeps the workbench quote anchor when another supplier group has a lower sale ratio', () => {
    const userGroups = {
      default: { ratio: 0.01 },
      'gpt-image-2.5-sunburst-image': { ratio: 0.2 },
      vip: { ratio: 2.0 },
    }
    const group = pickImageQuoteGroup(mockRow, userGroups)
    expect(group).toBe('gpt-image-2.5-sunburst-image')
    expect(
      quoteCredits(mockRow, group ?? undefined, {
        default: 0.01,
        'gpt-image-2.5-sunburst-image': 0.2,
      })?.credits
    ).toBeCloseTo(0.1)
  })

  it('does not infer permission while caller groups are still loading', () => {
    expect(pickImageQuoteGroup(mockRow, undefined)).toBeNull()
    expect(pickImageQuoteGroup(mockRow, {})).toBeNull()
  })

  it('does not fall back to an unrelated group when the quote anchor is unavailable', () => {
    expect(pickImageQuoteGroup(mockRow, { default: { ratio: 1 } })).toBeNull()
    expect(
      pickImageQuoteGroup(
        { ...mockRow, enable_groups: ['default'] },
        { 'gpt-image-2.5-sunburst-image': { ratio: 1 } }
      )
    ).toBeNull()
  })

  it('does not infer routing for a historical unsupported model', () => {
    expect(
      pickImageQuoteGroup(
        { ...mockRow, model_name: 'historical-image-model' },
        { 'gpt-image-2.5-sunburst-image': { ratio: 1 } }
      )
    ).toBeNull()
    expect(pickImageQuoteGroup(undefined, {})).toBeNull()
  })
})

describe('image route resolution', () => {
  const sunburstRow: PricingRow = {
    model_name: 'gpt-image-2.5-sunburst',
    vendor_id: 2,
    quota_type: 1,
    billing_mode: 'tiered_expr',
    billing_expr: 'tier("image", fixed(0.014706)) * image_count',
    enable_groups: ['gpt-image-2.5-sunburst-image'],
  }
  const economyRow: PricingRow = {
    model_name: 'gpt-image-2.5',
    vendor_id: 2,
    quota_type: 1,
    billing_mode: 'tiered_expr',
    billing_expr: 'tier("image", fixed(0.013072)) * image_count',
    enable_groups: ['gpt-image-2.5-economy'],
  }
  const userGroups = {
    'gpt-image-2.5-sunburst-image': { ratio: 1 },
    'gpt-image-2.5-economy': { ratio: 0.112455 },
  }
  const groupRatio = {
    'gpt-image-2.5-sunburst-image': 1,
    'gpt-image-2.5-economy': 0.112455,
  }

  it('prefers the verified Sunburst route when the gateway sells it', () => {
    expect(
      resolveImageRoute([economyRow, sunburstRow], userGroups, groupRatio)
    ).toEqual({
      model: 'gpt-image-2.5-sunburst',
      group: 'gpt-image-2.5-sunburst-image',
    })
  })

  it('falls back to the audited economy route when Sunburst is not advertised', () => {
    expect(resolveImageRoute([economyRow], userGroups, groupRatio)).toEqual({
      model: 'gpt-image-2.5',
      group: 'gpt-image-2.5-economy',
    })
  })

  it('falls back when the Sunburst group is not usable for this account', () => {
    expect(
      resolveImageRoute(
        [sunburstRow, economyRow],
        { 'gpt-image-2.5-economy': { ratio: 0.112455 } },
        groupRatio
      )
    ).toEqual({ model: 'gpt-image-2.5', group: 'gpt-image-2.5-economy' })
  })

  it('closes image generation when no route can be quoted', () => {
    expect(resolveImageRoute([], userGroups, groupRatio)).toBeNull()
    expect(
      resolveImageRoute(
        [{ ...economyRow, enable_groups: ['default'] }],
        { default: { ratio: 1 } },
        { default: 1 }
      )
    ).toBeNull()
  })

  it('does not borrow the Sunburst anchor for the economy row', () => {
    expect(
      pickImageQuoteGroup(
        economyRow,
        { 'gpt-image-2.5-sunburst-image': { ratio: 1 } },
        'gpt-image-2.5-economy'
      )
    ).toBeNull()
  })
})

describe('gpt-image-2.6 quote, route resolution, and history', () => {
  const schema = {
    image_count: { type: 'number' as const, unit: 'count' as const },
    version: { enum: ['flare', 'sunburst'] },
    resolution: { enum: ['1K', '2K', '4K'] },
  }
  const primaryExpr =
    '(u("version") == "sunburst" ? (u("resolution") == "4K" ? 0.05 : 0.015) : (u("resolution") == "4K" ? 0.04 : 0.011)) * u("image_count")'

  const primaryRow: PricingRow = {
    model_name: 'gpt-image-2.6',
    vendor_id: 1,
    quota_type: 1,
    billing_mode: 'tiered_expr',
    billing_expr: primaryExpr,
    billing_usage_schema: schema,
    enable_groups: ['vip', 'default'],
    supported_endpoint_types: ['image-generation'],
  }

  const legacySunburstRow: PricingRow = {
    model_name: 'gpt-image-2.5-sunburst',
    vendor_id: 1,
    quota_type: 1,
    billing_mode: 'tiered_expr',
    billing_expr: 'tier("image", fixed(0.014706)) * image_count',
    enable_groups: ['gpt-image-2.5-sunburst-image'],
  }

  const legacyEconomyRow: PricingRow = {
    model_name: 'gpt-image-2.5',
    vendor_id: 1,
    quota_type: 1,
    billing_mode: 'tiered_expr',
    billing_expr: 'tier("image", fixed(0.013072)) * image_count',
    enable_groups: ['gpt-image-2.5-economy'],
  }

  it('quotes gpt-image-2.6 tiered_expr with and without billing_usage_schema', () => {
    const withSchema = quoteCredits(primaryRow, 'default', { default: 0.5 })
    expect(withSchema?.usd).toBeCloseTo(0.0055, 6)
    expect(withSchema?.credits).toBeCloseTo(0.055, 6)

    const withoutSchema = quoteCredits(
      { ...primaryRow, billing_usage_schema: undefined },
      'default',
      { default: 1 }
    )
    expect(withoutSchema?.usd).toBeCloseTo(0.011, 6)
    expect(withoutSchema?.credits).toBeCloseTo(0.11, 6)

    const tierFunc = quoteCredits(
      {
        ...primaryRow,
        billing_usage_schema: undefined,
        billing_expr:
          'tier("flare", u("resolution") == "2K" ? 0.08 : 0.04) * u("image_count")',
      },
      'default',
      { default: 1 }
    )
    expect(tierFunc?.usd).toBeCloseTo(0.04, 6)
    expect(tierFunc?.credits).toBeCloseTo(0.4, 6)
  })

  it('preserves explicit zero free quotes and flat model_price for gpt-image-2.6', () => {
    const free = quoteCredits(
      {
        ...primaryRow,
        billing_expr:
          '(u("version") == "sunburst" ? 0.05 : 0) * u("image_count")',
      },
      'default',
      { default: 1 }
    )
    expect(free).toEqual({ usd: 0, credits: 0 })

    const flat = quoteCredits(
      {
        ...primaryRow,
        billing_mode: 'ratio',
        billing_expr: undefined,
        model_price: 0.04,
      },
      'default',
      { default: 1 }
    )
    expect(flat?.usd).toBeCloseTo(0.04, 6)
    expect(flat?.credits).toBeCloseTo(0.4, 6)
  })

  it.each([
    '',
    'tier("image", ???)',
    'tier("tokens", p * 2)',
    'u("image_count") * 0.04 * (param("quality") == "high" ? 2 : 1)',
    'u("unknown") * u("image_count")',
  ])(
    'fails closed on unsupported gpt-image-2.6 billing expression: %s',
    (billing_expr) => {
      expect(
        quoteCredits({ ...primaryRow, billing_expr }, 'default', {
          default: 1,
        })
      ).toBeNull()
    }
  )

  it('prefers gpt-image-2.6 over legacy 2.5 routes and prefers default then usable non-auto groups', () => {
    expect(
      resolveImageRoute(
        [legacyEconomyRow, legacySunburstRow, primaryRow],
        {
          vip: { ratio: 0.5 },
          default: { ratio: 1 },
          'gpt-image-2.5-sunburst-image': { ratio: 1 },
          'gpt-image-2.5-economy': { ratio: 1 },
        },
        {
          vip: 0.5,
          default: 1,
          'gpt-image-2.5-sunburst-image': 1,
          'gpt-image-2.5-economy': 1,
        }
      )
    ).toEqual({ model: 'gpt-image-2.6', group: 'default' })

    expect(
      resolveImageRoute(
        [primaryRow],
        { auto: { ratio: 1 }, vip: { ratio: 0.5 } },
        { vip: 0.5 }
      )
    ).toEqual({ model: 'gpt-image-2.6', group: 'vip' })

    expect(
      resolveImageRoute(
        [{ ...primaryRow, enable_groups: ['auto', 'missing_ratio', 'vip'] }],
        { auto: { ratio: 1 }, missing_ratio: { ratio: 1 }, vip: { ratio: 0.5 } },
        { auto: 1, vip: 0.5 }
      )
    ).toEqual({ model: 'gpt-image-2.6', group: 'vip' })
  })

  it('rejects auto and unauthorized groups in pickImageQuoteGroup for gpt-image-2.6', () => {
    expect(pickImageQuoteGroup(primaryRow, { vip: { ratio: 1 }, default: { ratio: 1 } })).toBe('default')
    expect(pickImageQuoteGroup(primaryRow, { vip: { ratio: 1 } }, 'vip')).toBe('vip')
    expect(pickImageQuoteGroup(primaryRow, { auto: { ratio: 1 } }, 'auto')).toBeNull()
    expect(pickImageQuoteGroup(primaryRow, { other: { ratio: 1 } }, 'vip')).toBeNull()
    expect(pickImageQuoteGroup(primaryRow, { vip: { ratio: 1 } }, 'other')).toBeNull()
  })

  it('falls back to legacy 2.5 routes only when gpt-image-2.6 is unavailable', () => {
    expect(
      resolveImageRoute(
        [{ ...primaryRow, billing_expr: '' }, legacySunburstRow],
        {
          default: { ratio: 1 },
          'gpt-image-2.5-sunburst-image': { ratio: 1 },
        },
        { default: 1, 'gpt-image-2.5-sunburst-image': 1 }
      )
    ).toEqual({
      model: 'gpt-image-2.5-sunburst',
      group: 'gpt-image-2.5-sunburst-image',
    })
  })

  it('quotes historical gpt-image-2.6 text, reference, and multiview routes while rejecting auto/unauthorized groups', () => {
    const pricing = {
      success: true,
      data: [primaryRow],
      vendors: [{ id: 1, name: 'OpenAI' }],
      group_ratio: { default: 1, vip: 0.5, auto: 1 },
    }
    const groups = { default: { ratio: 1 }, vip: { ratio: 0.5 }, auto: { ratio: 1 } }

    expect(
      quoteHistoricalImageRoute(
        { model: 'gpt-image-2.6', group: 'default' },
        pricing,
        groups,
        false
      )?.credits
    ).toBeCloseTo(0.11, 6)
    expect(
      quoteHistoricalImageRoute(
        { model: 'gpt-image-2.6', group: 'vip' },
        pricing,
        groups,
        true
      )?.credits
    ).toBeCloseTo(0.055, 6)
    expect(
      quoteHistoricalImageRoute(
        { model: 'gpt-image-2.6', group: 'auto' },
        pricing,
        groups,
        true
      )
    ).toBeNull()
    expect(
      quoteHistoricalImageRoute(
        { model: 'gpt-image-2.6', group: 'unlisted' },
        pricing,
        { unlisted: { ratio: 1 } },
        true
      )
    ).toBeNull()
  })
})
