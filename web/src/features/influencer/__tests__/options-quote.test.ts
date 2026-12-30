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

import type { BillingQuote } from '@/features/pricing/types'

import {
  historicalPaywallTarget,
  quoteImageGenerationRoute,
} from '../lib/generation-recovery'
import {
  hasOptionsVideoResolution,
  quoteBillingQuoteImage,
  quoteOptionsVideoCredits,
  resolveOptionsImageRoute,
  resolveOptionsStylingRoute,
} from '../lib/options-quote'
import { resolveStylingRoute } from '../lib/styling'
import type {
  InfluencerWebOptions,
  PricingResponse,
  TaskRecord,
} from '../types'

const GPT_IMAGE_26_QUOTE: BillingQuote = {
  kind: 'tiered',
  unit: 'image',
  quantity_field: 'image_count',
  dimensions: ['resolution'],
  tiers: [
    { tier: '1k', when: { resolution: '1K' }, base_usd: 0.011 },
    { tier: '2k', when: { resolution: '2K' }, base_usd: 0.039 },
    { tier: '4k', when: { resolution: '4K' }, base_usd: 0.052 },
  ],
  groups: {
    default: {
      ratio: 1.3,
      tiers: [
        { tier: '1k', when: { resolution: '1K' }, unit_usd: 0.0143 },
        { tier: '2k', when: { resolution: '2K' }, unit_usd: 0.0507 },
        { tier: '4k', when: { resolution: '4K' }, unit_usd: 0.0676 },
      ],
    },
  },
}

const WEB_OPTIONS: InfluencerWebOptions = {
  version: 1,
  character: {
    models: [
      {
        id: 'gpt-image-2.6',
        available: true,
        billing_quote: GPT_IMAGE_26_QUOTE,
      },
    ],
  },
  styling: {
    default_model: 'gpt-image-2.6',
    models: [
      {
        id: 'gpt-image-2.6',
        available: true,
        billing_quote: GPT_IMAGE_26_QUOTE,
      },
      {
        id: 'nano-banana-3',
        available: true,
        billing_quote: {
          kind: 'tiered',
          unit: 'image',
          groups: {
            default: {
              ratio: 1,
              tiers: [
                { tier: '1k', when: { resolution: '1K' }, unit_usd: 0.03 },
              ],
            },
          },
        },
      },
    ],
  },
  video: {
    min_seconds: 2,
    max_seconds: 30,
    resolutions: {
      '1080p': {
        available: true,
        billing_quote: {
          kind: 'linear',
          unit: 'second',
          groups: { default: { ratio: 0.5, unit_usd: 0.4 } },
        },
        recreate_available: true,
        recreate_billing_quote: {
          kind: 'linear',
          unit: 'second',
          groups: { default: { ratio: 0.376838, unit_usd: 0.3014704 } },
        },
      },
    },
  },
}

const FALLBACK_PRICING: PricingResponse = {
  success: true,
  data: [
    {
      model_name: 'nano-banana-3',
      vendor_id: 1,
      quota_type: 1,
      model_price: 0.04,
      enable_groups: ['default'],
      supported_endpoint_types: ['image-generation'],
    },
  ],
  vendors: [{ id: 1, name: 'Google' }],
  group_ratio: { default: 1 },
}

const USER_GROUPS = {
  default: { ratio: 1, desc: 'Default' },
}

describe('options-quote convergence helpers', () => {
  it('quotes 1K, 2K, and 4K tiers at 1.3 ratio from billing_quote', () => {
    const q1 = quoteBillingQuoteImage(GPT_IMAGE_26_QUOTE, { resolution: '1K' })
    const q2 = quoteBillingQuoteImage(GPT_IMAGE_26_QUOTE, { resolution: '2K' })
    const q4 = quoteBillingQuoteImage(GPT_IMAGE_26_QUOTE, { resolution: '4K' })
    expect(q1?.usd).toBeCloseTo(0.0143, 8)
    expect(q1?.credits).toBeCloseTo(0.143, 8)
    expect(q2?.usd).toBeCloseTo(0.0507, 8)
    expect(q2?.credits).toBeCloseTo(0.507, 8)
    expect(q4?.usd).toBeCloseTo(0.0676, 8)
    expect(q4?.credits).toBeCloseTo(0.676, 8)
  })

  it('resolves gpt-image-2.6 character route without exposing a public group', () => {
    const resolved = resolveOptionsImageRoute(WEB_OPTIONS)
    expect(resolved).not.toBeNull()
    expect(resolved?.route).toEqual({ model: 'gpt-image-2.6' })
    expect(resolved?.route.group).toBeUndefined()
    expect(resolved?.quote.credits).toBeCloseTo(0.143, 8)
  })

  it('omits group for gpt-image-2.6 styling and preserves public group for fallback models', () => {
    const primary = resolveOptionsStylingRoute(
      WEB_OPTIONS,
      FALLBACK_PRICING,
      USER_GROUPS,
      'gpt-image-2.6'
    )
    expect(primary?.model).toBe('gpt-image-2.6')
    expect(primary?.group).toBeUndefined()
    expect(primary?.quote?.credits).toBeCloseTo(0.143, 8)

    const fallbackOptions: InfluencerWebOptions = {
      ...WEB_OPTIONS,
      styling: {
        ...WEB_OPTIONS.styling,
        models: [
          {
            id: 'gpt-image-2.6',
            available: false,
          },
          ...(WEB_OPTIONS.styling?.models?.slice(1) ?? []),
        ],
      },
    }
    const fallback = resolveOptionsStylingRoute(
      fallbackOptions,
      FALLBACK_PRICING,
      USER_GROUPS,
      'gpt-image-2.6'
    )
    expect(fallback).toBeNull()

    const defaultWithoutPrimary = resolveOptionsStylingRoute(
      fallbackOptions,
      FALLBACK_PRICING,
      USER_GROUPS
    )
    expect(defaultWithoutPrimary).toBeNull()

    const legacyFallbackOnly = resolveStylingRoute(
      FALLBACK_PRICING,
      USER_GROUPS
    )
    expect(legacyFallbackOnly).toBeNull()

    const explicitNano = resolveOptionsStylingRoute(
      fallbackOptions,
      FALLBACK_PRICING,
      USER_GROUPS,
      'nano-banana-3'
    )
    expect(explicitNano?.model).toBe('nano-banana-3')
    expect(explicitNano?.group).toBe('default')
    expect(explicitNano?.quote?.credits).toBeCloseTo(0.3, 8)
  })

  it('prefers recreate_billing_quote for recreate video mode and billing_quote otherwise', () => {
    const motionQuote = quoteOptionsVideoCredits(
      WEB_OPTIONS,
      '1080p',
      5,
      'motion'
    )
    expect(motionQuote?.usd).toBeCloseTo(2.0, 8)
    expect(motionQuote?.credits).toBeCloseTo(20, 8)

    const recreateQuote = quoteOptionsVideoCredits(
      WEB_OPTIONS,
      '1080p',
      5,
      'recreate'
    )
    expect(recreateQuote?.usd).toBeCloseTo(1.507352, 8)
    expect(recreateQuote?.credits).toBeCloseTo(15.07352, 8)
  })

  it('recovers historical gpt-image-2.6 tasks persisted under inf-* via options and strips inf-* from replay body', () => {
    const failedStylingTask: TaskRecord = {
      id: 9,
      task_id: 'task-style-priv',
      action: 'influencer_sheet',
      group: 'inf-gpt-image-2.6',
      status: 'FAILURE',
      fail_reason: 'Insufficient quota',
      properties: {
        origin_model_name: 'gpt-image-2.6',
        input: JSON.stringify({
          kind: 'styling',
          subject_images: ['https://cdn.example.com/sub.png'],
          aspect_ratio: '3:4',
          view_mode: 'portrait',
        }),
      },
    }
    const stylingTarget = historicalPaywallTarget(
      { task: failedStylingTask },
      [failedStylingTask],
      undefined,
      undefined,
      undefined,
      WEB_OPTIONS
    )
    expect(stylingTarget.origin).toBe('image')
    expect(stylingTarget.required).toBeCloseTo(0.143, 8)
    expect(stylingTarget.generation?.origin).toBe('styling')
    if (stylingTarget.generation?.origin === 'styling') {
      expect(stylingTarget.generation.body.group).toBeUndefined()
    }

    const failedSheetTask: TaskRecord = {
      id: 10,
      task_id: 'task-sheet-priv',
      action: 'influencer_sheet',
      group: 'inf-gpt-image-2.6',
      status: 'FAILURE',
      fail_reason: 'Insufficient quota',
      properties: {
        origin_model_name: 'gpt-image-2.6',
        input: JSON.stringify({
          tier: 'normal',
          selection: { gender: ['female'] },
          size: '16:9',
        }),
      },
    }
    const sheetTarget = historicalPaywallTarget(
      { task: failedSheetTask },
      [failedSheetTask],
      undefined,
      undefined,
      undefined,
      WEB_OPTIONS
    )
    expect(sheetTarget.origin).toBe('image')
    expect(sheetTarget.required).toBeCloseTo(0.143, 8)
    expect(sheetTarget.generation?.origin).toBe('image')
    if (sheetTarget.generation?.origin === 'image') {
      expect(sheetTarget.generation.body.group).toBeUndefined()
    }
  })

  it('rejects private gpt-image-2.6 styling paywall quote and recovery when gpt-image-2.6 is unavailable while nano-banana-3 is available', () => {
    const fallbackOnlyOptions: InfluencerWebOptions = {
      ...WEB_OPTIONS,
      styling: {
        ...WEB_OPTIONS.styling,
        models: [
          { id: 'gpt-image-2.6', available: false },
          ...(WEB_OPTIONS.styling?.models?.slice(1) ?? []),
        ],
      },
    }
    const routeQuote = quoteImageGenerationRoute(
      {
        origin: 'styling',
        body: {
          model: 'gpt-image-2.6',
          subject_images: ['https://cdn.example.com/sub.png'],
          aspect_ratio: '3:4',
        },
      },
      FALLBACK_PRICING,
      USER_GROUPS,
      fallbackOnlyOptions
    )
    expect(routeQuote).toBeNull()

    const failedTask: TaskRecord = {
      id: 11,
      task_id: 'task-style-unavail',
      action: 'influencer_sheet',
      group: 'inf-gpt-image-2.6',
      status: 'FAILURE',
      fail_reason: 'Insufficient quota',
      properties: {
        origin_model_name: 'gpt-image-2.6',
        input: JSON.stringify({
          kind: 'styling',
          subject_images: ['https://cdn.example.com/sub.png'],
          aspect_ratio: '3:4',
          view_mode: 'portrait',
        }),
      },
    }
    const target = historicalPaywallTarget(
      { task: failedTask },
      [failedTask],
      FALLBACK_PRICING,
      USER_GROUPS,
      undefined,
      fallbackOnlyOptions
    )
    expect(target).toEqual({ origin: 'image', required: null })
  })

  it('respects explicit recreate_available=false, prefers version=flare tiers, and skips unquotable primary styling options', () => {
    const disabledRecreateOptions: InfluencerWebOptions = {
      ...WEB_OPTIONS,
      video: {
        ...WEB_OPTIONS.video,
        resolutions: {
          '720p': {
            available: true,
            billing_quote: {
              kind: 'linear',
              unit: 'second',
              groups: { default: { ratio: 0.25, unit_usd: 0.2 } },
            },
            recreate_available: false,
          },
        },
      },
    }
    expect(hasOptionsVideoResolution(disabledRecreateOptions, '720p')).toBe(
      true
    )
    expect(
      quoteOptionsVideoCredits(disabledRecreateOptions, '720p', 5, 'recreate')
    ).toBeNull()

    const versionedQuote: BillingQuote = {
      kind: 'tiered',
      unit: 'image',
      groups: {
        default: {
          ratio: 1.3,
          tiers: [
            {
              tier: 'sunburst_1k',
              when: { resolution: '1K', version: 'sunburst' },
              unit_usd: 0.05,
            },
            {
              tier: 'flare_1k',
              when: { resolution: '1K', version: 'flare' },
              unit_usd: 0.0143,
            },
          ],
        },
      },
    }
    const flare = quoteBillingQuoteImage(versionedQuote, { resolution: '1K' })
    expect(flare?.credits).toBeCloseTo(0.143, 8)

    const unquotablePrimaryOptions: InfluencerWebOptions = {
      ...WEB_OPTIONS,
      styling: {
        ...WEB_OPTIONS.styling,
        models: [
          {
            id: 'gpt-image-2.6',
            available: true,
            billing_quote: { kind: 'dynamic', groups: {} },
          },
          ...(WEB_OPTIONS.styling?.models?.slice(1) ?? []),
        ],
      },
    }
    const resolvedFallback = resolveOptionsStylingRoute(
      unquotablePrimaryOptions,
      FALLBACK_PRICING,
      USER_GROUPS,
      'gpt-image-2.6'
    )
    expect(resolvedFallback).toBeNull()
  })
})
