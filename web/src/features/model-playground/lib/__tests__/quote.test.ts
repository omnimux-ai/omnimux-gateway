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
import { describe, expect, test } from 'vitest'

import type { PricingModel } from '@/features/pricing/types'

import { buildParamSchema, defaultParams } from '../param-schema'
import { estimateQuote } from '../quote'

function model(overrides: Partial<PricingModel>): PricingModel {
  return {
    id: 1,
    model_name: 'test-model',
    quota_type: 1,
    model_ratio: 1,
    completion_ratio: 1,
    enable_groups: ['default'],
    ...overrides,
  }
}

describe('estimateQuote', () => {
  test('prices a fixed per-call image model from model_price', () => {
    const subject = model({
      model_name: 'gpt-image-flat',
      tags: 'Image Generation',
      model_price: 0.015,
    })
    const quote = estimateQuote(subject, {}, buildParamSchema(subject))
    expect(quote?.usd).toBeCloseTo(0.015, 6)
    expect(quote?.credits).toBeCloseTo(0.15, 6)
  })

  test('prices a per-call video model from its flat price instead of showing a placeholder', () => {
    const subject = model({
      model_name: 'minimax-h3-task',
      tags: 'Video Generation,task',
      model_price: 0.3781,
    })
    const schema = buildParamSchema(subject)
    const quote = estimateQuote(subject, defaultParams(schema), schema)

    expect(quote?.usd).toBeCloseTo(0.3781, 6)
    expect(quote?.credits).toBeCloseTo(3.781, 5)
  })

  test('keeps the flat price for a per-call video model whose length is unestablished', () => {
    const subject = model({
      model_name: 'grok-imagine-video-1-5-task',
      tags: 'Video Generation,task',
      model_price: 0.228571,
    })
    const schema = buildParamSchema(subject)
    const quote = estimateQuote(subject, defaultParams(schema), schema)

    expect(quote?.usd).toBeCloseTo(0.228571, 6)
  })

  test('shows no placeholder price for a per-call video model with nothing configured', () => {
    const subject = model({
      model_name: 'seedance-2-0-task',
      tags: 'Video Generation,task',
    })
    const schema = buildParamSchema(subject)
    expect(estimateQuote(subject, defaultParams(schema), schema)).toBeNull()
  })

  test('prices a per-second video model from the tiered expression and the chosen duration', () => {
    const subject = model({
      model_name: 'seedance-flat',
      tags: 'Video Generation,async,task',
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("720p", u("duration") * 0.138)',
      billing_usage_schema: { duration: { type: 'number', unit: 'second' } },
    })
    const schema = buildParamSchema(subject)
    const params = { ...defaultParams(schema), duration: '5' }
    const quote = estimateQuote(subject, params, schema)
    expect(quote?.usd).toBeCloseTo(0.69, 4)
    expect(quote?.credits).toBeCloseTo(6.9, 4)
  })

  test('returns null for a duration-billed video model that only carries a flat price', () => {
    const subject = model({
      model_name: 'seedance-unknown',
      tags: 'Video Generation,async,task',
      model_price: 0.13,
    })
    const schema = buildParamSchema(subject)
    expect(estimateQuote(subject, defaultParams(schema), schema)).toBeNull()
  })

  test('returns null for a token-billed model with no usage schema', () => {
    const subject = model({ model_name: 'chat', quota_type: 0, model_ratio: 1 })
    const schema = buildParamSchema(subject)
    expect(estimateQuote(subject, defaultParams(schema), schema)).toBeNull()
  })

  test('prices wan-3.0 from the catalog base rate, the tier ratio and the duration', () => {
    const subject = model({
      model_name: 'wan-3.0',
      tags: 'Video Generation,async,task',
      model_price: 0.176471,
    })
    const schema = buildParamSchema(subject)

    // 720p tier: 0.176471 USD/s × 0.5 = 0.0882355 USD/s → 0.4411775 USD / 5s.
    const hd = estimateQuote(
      subject,
      { duration: '5', resolution: '720p' },
      schema,
      0.5
    )
    expect(hd?.usd).toBeCloseTo(0.4411775, 7)
    expect(hd?.credits).toBeCloseTo(4.411775, 6)

    // 1080p tier: 0.176471 USD/s × 1.5 = 0.2647065 USD/s → 1.3235325 USD / 5s.
    const fullHd = estimateQuote(
      subject,
      { duration: '5', resolution: '1080p' },
      schema,
      1.5
    )
    expect(fullHd?.usd).toBeCloseTo(1.3235325, 7)
    expect(fullHd?.credits).toBeCloseTo(13.235325, 6)
  })

  test('keeps the wan-3.0 base rate when the request selects no tier group', () => {
    const subject = model({
      model_name: 'wan-3.0',
      tags: 'Video Generation,async,task',
      model_price: 0.176471,
    })
    const schema = buildParamSchema(subject)

    // No tier resolved, so the quote is the model's own base rate: the tier
    // multiplier is never invented here.
    const quote = estimateQuote(
      subject,
      { duration: '5', resolution: '480p' },
      schema,
      1
    )
    expect(quote?.usd).toBeCloseTo(0.882355, 6)
    expect(quote?.credits).toBeCloseTo(8.82355, 5)
  })

  test('returns null for wan-3.0 when the catalog carries no base rate', () => {
    const subject = model({
      model_name: 'wan-3.0',
      tags: 'Video Generation,async,task',
    })
    const schema = buildParamSchema(subject)
    expect(
      estimateQuote(subject, { duration: '5', resolution: '720p' }, schema, 0.5)
    ).toBeNull()
  })

  test('prices single-resolution per-second contract video models like magi-2', () => {
    const subject = model({
      model_name: 'magi-2',
      tags: 'Video Generation,async,task',
      model_price: 0.08,
      contract: {
        model_id: 'magi-2',
        family: 'video',
        resolutions: ['1080p'],
        billing: {
          unit: 'per_second',
          pricing_basis: 'duration_seconds',
          unit_price_usd: 0.08,
        },
      },
    })
    const schema = buildParamSchema(subject)
    const quote = estimateQuote(subject, { duration: '10' }, schema, 1)
    expect(quote?.usd).toBeCloseTo(0.8, 6)
    expect(quote?.credits).toBeCloseTo(8, 6)
  })

  test('prices seedance-2-5-flash per tier group and returns null for auto duration (-1)', () => {
    const subject = model({
      model_name: 'seedance-2-5-flash',
      tags: 'Video Generation,async,task',
      model_price: 0.145588,
      enable_groups: ['seedance-2-5-flash-480p', 'seedance-2-5-flash-720p'],
    })
    const schema = buildParamSchema(subject)

    const quote480 = estimateQuote(
      subject,
      { duration: '5', resolution: '480p' },
      schema,
      0.44
    )
    expect(quote480?.usd).toBeCloseTo(0.145588 * 5 * 0.44, 6)

    expect(
      estimateQuote(subject, { duration: '-1', resolution: '720p' }, schema, 1)
    ).toBeNull()
    expect(
      estimateQuote(subject, { duration: '0', resolution: '720p' }, schema, 1)
    ).toBeNull()
    expect(
      estimateQuote(subject, { duration: true, resolution: '720p' }, schema, 1)
    ).toBeNull()
  })

  test('returns null when the expression cannot be parsed instead of inventing a price', () => {
    const subject = model({
      model_name: 'broken',
      tags: 'Video Generation,async,task',
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("x", ???)',
      billing_usage_schema: { duration: { type: 'number', unit: 'second' } },
    })
    const schema = buildParamSchema(subject)
    expect(estimateQuote(subject, { duration: '5' }, schema)).toBeNull()
  })

  test('scales the quote when groupRatio multiplier is supplied', () => {
    const subject = model({
      model_name: 'seedance-flat',
      tags: 'Video Generation,async,task',
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("720p", u("duration") * 0.138)',
      billing_usage_schema: { duration: { type: 'number', unit: 'second' } },
    })
    const schema = buildParamSchema(subject)
    const params = { ...defaultParams(schema), duration: '5' }
    // Base is 0.69 USD, with groupRatio 0.5 should be 0.345 USD
    const quote = estimateQuote(subject, params, schema, 0.5)
    expect(quote?.usd).toBeCloseTo(0.345, 4)
    expect(quote?.credits).toBeCloseTo(3.45, 4)
  })

  test('maps duration, n, reference media, and native defaults for tiered_expr task models', () => {
    const magi2 = model({
      model_name: 'magi-2',
      tags: 'Video Generation,async,task',
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("base", u("seconds") * 0.08)',
      billing_usage_schema: { seconds: { type: 'number', unit: 'second' } },
    })
    const magiQuote = estimateQuote(
      magi2,
      { duration: '10' },
      buildParamSchema(magi2),
      0.5
    )
    expect(magiQuote?.usd).toBeCloseTo(0.4, 6)
    expect(magiQuote?.credits).toBeCloseTo(4, 6)

    const seedance20 = model({
      model_name: 'seedance-2-0',
      tags: 'Video Generation,async,task',
      billing_mode: 'tiered_expr',
      billing_expr:
        'u("resolution") == "720p" && u("input_media") == "with_input" ? tier("720p_ref", u("seconds") * 0.2) : u("resolution") == "720p" ? tier("720p", u("seconds") * 0.15) : tier("480p", u("seconds") * 0.1)',
      billing_usage_schema: {
        seconds: { type: 'number', unit: 'second' },
        resolution: { enum: ['480p', '720p', '1080p'] },
        input_media: { enum: ['none', 'with_input'] },
      },
    })
    const seedanceSchema = buildParamSchema(seedance20)
    expect(estimateQuote(seedance20, {}, seedanceSchema)?.usd).toBeCloseTo(
      0.5,
      6
    )
    expect(
      estimateQuote(
        seedance20,
        {
          duration: '6',
          resolution: '720p',
          reference_images: ['https://a.png'],
        },
        seedanceSchema
      )?.usd
    ).toBeCloseTo(1.2, 6)

    const nb21 = model({
      model_name: 'nano-banana-2-1',
      tags: 'Image Generation,task',
      billing_mode: 'tiered_expr',
      billing_expr:
        'u("resolution") == "4K" ? tier("4K", u("image_count") * 0.12) : tier("2K", u("image_count") * 0.06)',
      billing_usage_schema: {
        image_count: { type: 'number', unit: 'count' },
        resolution: { enum: ['1K', '2K', '4K'] },
      },
    })
    const nb21Quote = estimateQuote(nb21, { n: '2' }, buildParamSchema(nb21), 1)
    expect(nb21Quote?.usd).toBeCloseTo(0.12, 6)
    expect(nb21Quote?.credits).toBeCloseTo(1.2, 6)

    const seedream = model({
      model_name: 'seedream-5-5',
      tags: 'Image Generation,task',
      billing_mode: 'tiered_expr',
      billing_expr:
        'u("size") == "1.5K" ? tier("1.5K", u("image_count") * 0.03) : tier("2K", u("image_count") * 0.05)',
      billing_usage_schema: {
        image_count: { type: 'number', unit: 'count' },
        size: { enum: ['1K', '1.5K', '2K'] },
      },
    })
    expect(
      estimateQuote(seedream, {}, buildParamSchema(seedream))?.usd
    ).toBeCloseTo(0.05, 6)
    expect(
      estimateQuote(
        seedream,
        { resolution: '1.5K', n: '3' },
        buildParamSchema(seedream)
      )?.usd
    ).toBeCloseTo(0.09, 6)

    const nb3 = model({
      model_name: 'nano-banana-3',
      tags: 'Image Generation,task',
      billing_mode: 'tiered_expr',
      billing_expr:
        'u("route") == "official" && u("resolution") == "8K" ? tier("official_8k", u("image_count") * 0.360) : u("route") == "official" && u("resolution") == "4K" ? tier("official_4k", u("image_count") * 0.130) : u("route") == "official" && u("resolution") == "2K" ? tier("official_2k", u("image_count") * 0.060) : u("route") == "official" && u("resolution") == "1K" ? tier("official_1k", u("image_count") * 0.042) : u("route") == "ext" && u("resolution") == "8K" ? tier("ext_8k", u("image_count") * 0.028) : u("route") == "ext" && u("resolution") == "4K" ? tier("ext_4k", u("image_count") * 0.025) : u("route") == "ext" && u("resolution") == "2K" ? tier("ext_2k", u("image_count") * 0.019) : tier("ext_1k", u("image_count") * 0.016)',
      billing_usage_schema: {
        image_count: { type: 'number', unit: 'count' },
        resolution: { enum: ['1K', '2K', '4K', '8K'] },
        route: { enum: ['ext', 'official'] },
      },
      billing_quote: {
        kind: 'tiered',
        unit: 'image',
        quantity_field: 'image_count',
        dimensions: ['resolution', 'route'],
        tiers: [
          {
            tier: 'ext_1k',
            when: { resolution: '1K', route: 'ext' },
            base_usd: 0.016,
          },
          {
            tier: 'ext_8k',
            when: { resolution: '8K', route: 'ext' },
            base_usd: 0.028,
          },
          {
            tier: 'official_2k',
            when: { resolution: '2K', route: 'official' },
            base_usd: 0.06,
          },
          {
            tier: 'official_8k',
            when: { resolution: '8K', route: 'official' },
            base_usd: 0.36,
          },
        ],
        groups: {
          'nano-banana-3-ext': {
            ratio: 1,
            tiers: [
              {
                tier: 'ext_1k',
                when: { resolution: '1K', route: 'ext' },
                unit_usd: 0.016,
              },
              {
                tier: 'ext_8k',
                when: { resolution: '8K', route: 'ext' },
                unit_usd: 0.028,
              },
            ],
          },
          'nano-banana-3-official': {
            ratio: 1,
            tiers: [
              {
                tier: 'official_2k',
                when: { resolution: '2K', route: 'official' },
                unit_usd: 0.06,
              },
              {
                tier: 'official_8k',
                when: { resolution: '8K', route: 'official' },
                unit_usd: 0.36,
              },
            ],
          },
        },
      },
    })
    const nb3Schema = buildParamSchema(nb3)
    expect(
      estimateQuote(nb3, {}, nb3Schema, 1, 'nano-banana-3-ext')?.usd
    ).toBeCloseTo(0.016, 6)
    expect(
      estimateQuote(
        nb3,
        { resolution: '8K' },
        nb3Schema,
        1,
        'nano-banana-3-ext'
      )?.usd
    ).toBeCloseTo(0.028, 6)
    expect(
      estimateQuote(
        nb3,
        { resolution: '2K' },
        nb3Schema,
        1,
        'nano-banana-3-official'
      )?.usd
    ).toBeCloseTo(0.06, 6)
    expect(
      estimateQuote(
        nb3,
        { resolution: '8K' },
        nb3Schema,
        0.9,
        'nano-banana-3-official'
      )?.usd
    ).toBeCloseTo(0.324, 6)
    const nb3UpscaleSchema = {
      ...nb3Schema,
      operation: 'image_upscale' as const,
    }
    expect(
      estimateQuote(
        nb3,
        {
          resolution: '2K',
          reference_image: [
            'https://cdn.example/1.png',
            'https://cdn.example/2.png',
            'https://cdn.example/3.png',
          ],
        },
        nb3UpscaleSchema,
        1,
        'nano-banana-3-ext'
      )?.usd
    ).toBeCloseTo(0.057, 6)
  })

  test('returns null for auto/non-positive duration on tiered_expr video models', () => {
    const seedance25 = model({
      model_name: 'seedance-2-5',
      tags: 'Video Generation,async,task',
      billing_mode: 'tiered_expr',
      billing_expr: 'tier("base", u("seconds") * 0.8)',
      billing_usage_schema: {
        seconds: { type: 'number', unit: 'second' },
        resolution: { enum: ['480p', '720p', '1080p'] },
        input_media: { enum: ['none', 'with_input'] },
      },
    })
    const schema = buildParamSchema(seedance25)
    expect(estimateQuote(seedance25, { duration: '-1' }, schema)).toBeNull()
    expect(estimateQuote(seedance25, { duration: '0' }, schema)).toBeNull()
    expect(
      estimateQuote(seedance25, { duration: '5' }, schema)?.usd
    ).toBeCloseTo(4, 6)
  })

  test('buckets volc-video-upscale resolution, resolution_limit, and fps into 12-tier pricing', () => {
    const mediaKit = model({
      model_name: 'volc-video-upscale-standard',
      tags: 'Video Generation,async,task',
      billing_mode: 'tiered_expr',
      billing_expr:
        'u("resolution") == "1080p" && u("fps_tier") == "30_60" ? tier("1080p_60", u("seconds") * 0.08) : u("resolution") == "720p" && u("fps_tier") == "lte30" ? tier("720p_30", u("seconds") * 0.04) : tier("fallback", u("seconds") * 0.12)',
      billing_usage_schema: {
        seconds: { type: 'number', unit: 'second' },
        resolution: { enum: ['720p', '1080p', '2k', '4k'] },
        fps_tier: { enum: ['lte30', '30_60', '60_120'] },
      },
    })
    const schema = buildParamSchema(mediaKit)

    // 480p and omitted fps bucket onto 720p + lte30.
    expect(
      estimateQuote(mediaKit, { duration: '10', resolution: '480p' }, schema)
        ?.usd
    ).toBeCloseTo(0.4, 6)

    // resolution_limit=1080 and fps=60 bucket onto 1080p + 30_60.
    expect(
      estimateQuote(
        mediaKit,
        { duration: '5', resolution: '', resolution_limit: 1080, fps: 60 },
        schema
      )?.usd
    ).toBeCloseTo(0.4, 6)
  })

  test('quotes seedance-2-6-flash across economy flat groups and standard video-ref hold', () => {
    const s26f = model({
      model_name: 'seedance-2-6-flash',
      tags: 'Video Generation,async,task',
      billing_mode: 'tiered_expr',
      billing_expr:
        'u("input_media") == "with_input" ? (u("stage") == "settled" ? tier("video_ref_settled", u("credits") * 1.5) : (u("resolution") == "1080p" ? tier("1080p_ref_hold", 7.5 + u("seconds") * 0.4) : u("resolution") == "720p" ? tier("720p_ref_hold", 3.75 + u("seconds") * 0.2) : tier("480p_ref_hold", 2.0 + u("seconds") * 0.1))) : (u("resolution") == "1080p" ? tier("1080p", u("seconds") * 0.4) : u("resolution") == "720p" ? tier("720p", u("seconds") * 0.2) : tier("480p", u("seconds") * 0.1))',
      billing_usage_schema: {
        seconds: { type: 'number', unit: 'second' },
        resolution: { enum: ['480p', '720p', '1080p'] },
        input_media: { enum: ['none', 'with_input'] },
        stage: { enum: ['estimate', 'settled'] },
        credits: { type: 'number', unit: 'credit' },
      },
    })
    const schema = buildParamSchema(s26f)
    // Image-only input does NOT trigger video_ref_hold.
    expect(
      estimateQuote(
        s26f,
        {
          duration: '4',
          resolution: '480p',
          first_frame: 'https://cdn.example/frame.png',
        },
        schema,
        1,
        'default'
      )?.usd
    ).toBeCloseTo(0.4, 6)
    // Video input on standard default triggers conservative hold.
    expect(
      estimateQuote(
        s26f,
        {
          duration: '4',
          resolution: '480p',
          video_urls: ['https://cdn.example/ref.mp4'],
        },
        schema,
        1,
        'default'
      )?.usd
    ).toBeCloseTo(2.4, 6)
    // Video input on economy flat tier stays flat per-second.
    expect(
      estimateQuote(
        s26f,
        {
          duration: '4',
          resolution: '480p',
          video_urls: ['https://cdn.example/ref.mp4'],
        },
        schema,
        0.36,
        'seedance-2-6-flash-480p'
      )?.usd
    ).toBeCloseTo(0.144, 6)
  })
})
