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

import { formatCredits } from '@/features/pricing/lib/credits'

import { DEFAULT_UPSCALE_OPTIONS } from '../hooks/use-upscale'
import {
  quoteImageUpscaleCredits,
  quoteVideoUpscaleCredits,
} from '../lib/upscale-quote'
import type { UpscaleImageModelOption, UpscaleVideoModelOption } from '../types'

function getDefaultImageUpscaleModel(
  id: 'volc-image-upscale' | 'nano-banana-3'
): UpscaleImageModelOption {
  const found = DEFAULT_UPSCALE_OPTIONS.upscale.image.models.find(
    (model) => model.id === id
  )
  if (!found) {
    throw new Error(`Missing default image upscale model: ${id}`)
  }
  return found
}

const VOLC_IMAGE_MODEL: UpscaleImageModelOption = {
  ...getDefaultImageUpscaleModel('volc-image-upscale'),
  available: true,
  billing_quote: {
    kind: 'linear',
    unit: 'image',
    quantity_field: 'image_count',
    base_usd: 0.0008823529411764706,
    groups: {
      default: {
        ratio: 1,
        unit_usd: 0.0008823529411764706,
      },
    },
  },
}

const VOLC_VIDEO_STANDARD: UpscaleVideoModelOption = {
  ...DEFAULT_UPSCALE_OPTIONS.upscale.video.models[1],
  available: true,
  billing_quote: {
    kind: 'tiered',
    unit: 'second',
    quantity_field: 'seconds',
    dimensions: ['fps_tier', 'resolution'],
    groups: {
      default: {
        ratio: 1,
        tiers: [
          {
            tier: '720p_30',
            when: { resolution: '720p', fps_tier: 'lte30' },
            unit_usd: 0.001838,
          },
          {
            tier: '1080p_60',
            when: { resolution: '1080p', fps_tier: '30_60' },
            unit_usd: 0.007353,
          },
          {
            tier: '2k_120',
            when: { resolution: '2k', fps_tier: '60_120' },
            unit_usd: 0.029412,
          },
          {
            tier: '4k_30',
            when: { resolution: '4k', fps_tier: 'lte30' },
            unit_usd: 0.014706,
          },
        ],
      },
    },
  },
}

describe('upscale-quote', () => {
  it('quotes fixed per-image upscale models and formats sub-credit values cleanly', () => {
    expect(VOLC_IMAGE_MODEL.id).toBe('volc-image-upscale')
    const q = quoteImageUpscaleCredits(VOLC_IMAGE_MODEL, { imageCount: 1 })
    expect(q).not.toBeNull()
    expect(formatCredits(q ? q.credits : 0)).toBe('0.0088')
    expect(quoteImageUpscaleCredits({ ...VOLC_IMAGE_MODEL, available: false }, { imageCount: 1 })).toBeNull()
    expect(quoteImageUpscaleCredits({ ...VOLC_IMAGE_MODEL, billing_quote: undefined }, { imageCount: 1 })).toBeNull()
  })

  it('quotes multi-image tiered models accurately', () => {
    const nb3: UpscaleImageModelOption = {
      ...getDefaultImageUpscaleModel('nano-banana-3'),
      available: true,
      billing_quote: {
        kind: 'tiered',
        unit: 'image',
        groups: {
          default: {
            ratio: 0.5,
            tiers: [
              { tier: '2k', when: { resolution: '2K' }, unit_usd: 0.05 },
              { tier: '4k', when: { resolution: '4K' }, unit_usd: 0.1 },
            ],
          },
        },
      },
    }
    const q = quoteImageUpscaleCredits(nb3, { resolution: '4K', imageCount: 3 })
    expect(nb3.id).toBe('nano-banana-3')
    expect(q).not.toBeNull()
    expect(q?.usd).toBeCloseTo(0.3, 12)
    expect(q?.credits).toBeCloseTo(3, 12)
  })

  it('keeps fixed quotes flat and refuses ambiguous multi-route tiers', () => {
    const fixedImage: UpscaleImageModelOption = {
      ...VOLC_IMAGE_MODEL,
      billing_quote: {
        kind: 'fixed',
        unit: 'request',
        base_usd: 0.05,
        groups: {
          default: { ratio: 1, unit_usd: 0.05 },
        },
      },
    }
    const fixedImgQuote = quoteImageUpscaleCredits(fixedImage, {
      imageCount: 4,
    })
    expect(fixedImgQuote?.usd).toBeCloseTo(0.05, 12)
    expect(fixedImgQuote?.credits).toBeCloseTo(0.5, 12)

    const fixedVideo: UpscaleVideoModelOption = {
      ...VOLC_VIDEO_STANDARD,
      billing_quote: {
        kind: 'fixed',
        unit: 'request',
        base_usd: 0.2,
        groups: {
          default: { ratio: 0.5, unit_usd: 0.1 },
        },
      },
    }
    const fixedVidQuote = quoteVideoUpscaleCredits(fixedVideo, {
      durationSec: 12,
    })
    expect(fixedVidQuote?.usd).toBeCloseTo(0.1, 12)
    expect(fixedVidQuote?.credits).toBeCloseTo(1, 12)

    const ambiguousNb3: UpscaleImageModelOption = {
      ...getDefaultImageUpscaleModel('nano-banana-3'),
      available: true,
      billing_quote: {
        kind: 'tiered',
        unit: 'image',
        groups: {
          default: {
            ratio: 1,
            tiers: [
              { tier: 'ext_2k', when: { resolution: '2K', route: 'ext' }, unit_usd: 0.019 },
              { tier: 'official_2k', when: { resolution: '2K', route: 'official' }, unit_usd: 0.06 },
            ],
          },
        },
      },
    }
    expect(
      quoteImageUpscaleCredits(ambiguousNb3, { resolution: '2K', imageCount: 1 })
    ).toBeNull()

    const ambiguousVideo: UpscaleVideoModelOption = {
      ...VOLC_VIDEO_STANDARD,
      billing_quote: {
        kind: 'tiered',
        unit: 'second',
        groups: {
          default: {
            ratio: 1,
            tiers: [
              { tier: 'a', when: { resolution: '720p', fps_tier: 'lte30' }, unit_usd: 0.002 },
              { tier: 'b', when: { resolution: '720p', fps_tier: 'lte30' }, unit_usd: 0.005 },
            ],
          },
        },
      },
    }
    expect(
      quoteVideoUpscaleCredits(ambiguousVideo, {
        resolution: '720p',
        durationSec: 10,
      })
    ).toBeNull()

    expect(
      quoteImageUpscaleCredits(
        {
          ...VOLC_IMAGE_MODEL,
          billing_quote: {
            kind: 'linear',
            unit: 'image',
            base_usd: 0.2,
            groups: {},
          },
        },
        { imageCount: 1 }
      )
    ).toBeNull()

    expect(
      quoteImageUpscaleCredits(
        {
          ...VOLC_IMAGE_MODEL,
          billing_quote: {
            kind: 'linear',
            unit: 'image',
            base_usd: 0.2,
            groups: { free: { ratio: 0, unit_usd: 0 } },
          },
        },
        { imageCount: 1 }
      )
    ).toBeNull()

    expect(
      quoteImageUpscaleCredits(
        {
          ...VOLC_IMAGE_MODEL,
          billing_quote: {
            kind: 'linear',
            unit: 'image',
            base_usd: 0.2,
            groups: { vip: { ratio: 0.5 } },
          },
        },
        { imageCount: 2 }
      )?.usd
    ).toBeCloseTo(0.2, 12)

    expect(
      quoteImageUpscaleCredits(
        {
          ...getDefaultImageUpscaleModel('nano-banana-3'),
          available: true,
          billing_quote: {
            kind: 'tiered',
            unit: 'image',
            tiers: [{ tier: '2k', when: { resolution: '2K' }, base_usd: 0.05 }],
            groups: { free: { ratio: 0 } },
          },
        },
        { resolution: '2K', imageCount: 1 }
      )
    ).toBeNull()

    expect(
      quoteVideoUpscaleCredits(VOLC_VIDEO_STANDARD, {
        resolution: '720p',
        resolutionLimit: '1080',
        fps: '60',
        durationSec: 10,
      })?.credits
    ).toBeCloseTo(0.007353 * 10 * 10, 6)

    expect(
      quoteVideoUpscaleCredits(VOLC_VIDEO_STANDARD, {
        resolution: '6k',
        durationSec: 10,
      })
    ).toBeNull()

    expect(
      quoteVideoUpscaleCredits(VOLC_VIDEO_STANDARD, {
        resolutionLimit: 'abc',
        durationSec: 10,
      })
    ).toBeNull()

    expect(
      quoteVideoUpscaleCredits(VOLC_VIDEO_STANDARD, {
        resolutionLimit: '50',
        durationSec: 10,
      })
    ).toBeNull()

    expect(
      quoteVideoUpscaleCredits(VOLC_VIDEO_STANDARD, {
        resolution: '720p',
        fps: '240',
        durationSec: 10,
      })
    ).toBeNull()
  })

  it('quotes tiered video upscale by resolution, resolution_limit, fps, and known duration', () => {
    // 480p maps to 720p billing bucket with default lte30 fps tier.
    const q480 = quoteVideoUpscaleCredits(VOLC_VIDEO_STANDARD, {
      resolution: '480p',
      durationSec: 10,
    })
    expect(q480?.credits).toBeCloseTo(0.01838 * 10, 6)

    // resolution_limit 900 maps to <=1080 -> 1080p bucket, fps=60 maps to 30_60.
    const qLimit = quoteVideoUpscaleCredits(VOLC_VIDEO_STANDARD, {
      resolutionLimit: '900',
      fps: '60',
      durationSec: 10,
    })
    expect(qLimit?.credits).toBeCloseTo(0.07353 * 10, 6)

    // Missing resolution/resolutionLimit falls back to source short edge.
    const qSource = quoteVideoUpscaleCredits(VOLC_VIDEO_STANDARD, {
      fps: '90',
      durationSec: 5,
      sourceShortEdge: 1440,
    })
    expect(qSource?.credits).toBeCloseTo(0.029412 * 5 * 10, 6)
  })

  it('returns null when duration, tier, or billing_quote is missing instead of fabricating', () => {
    expect(
      quoteVideoUpscaleCredits(VOLC_VIDEO_STANDARD, { resolution: '1080p' })
    ).toBeNull()
    expect(
      quoteVideoUpscaleCredits(VOLC_VIDEO_STANDARD, {
        resolution: '1080p',
        durationSec: 0,
      })
    ).toBeNull()
    expect(
      quoteVideoUpscaleCredits(
        { ...VOLC_VIDEO_STANDARD, billing_quote: { kind: 'dynamic', groups: {} } },
        { resolution: '720p', durationSec: 10 }
      )
    ).toBeNull()
  })
})
