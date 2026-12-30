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
import { evaluateBillingExpression } from '@/features/pricing/lib/billing-expression/runtime'
import { usdToCredits } from '@/features/pricing/lib/credits'
import { validateTaskExpression } from '@/features/pricing/lib/plugin-pricing'
import {
  evaluateTaskVisualConfig,
  tryParseTaskVisualConfig,
} from '@/features/pricing/lib/task-expr'
import type { BillingUsageSchema } from '@/features/pricing/types'

import type {
  PlaygroundModel,
  PlaygroundParamSchema,
  PlaygroundParams,
} from '../types'
import { isPerCall } from './billing-dimension'

export type PlaygroundQuote = {
  usd: number
  credits: number
}

const REFERENCE_MEDIA_PARAM_KEYS = [
  'image',
  'images',
  'input_reference',
  'image_urls',
  'video_urls',
  'reference_images',
  'reference_videos',
  'reference_audios',
  'reference_image',
  'first_frame',
  'last_frame',
  'first_frame_image',
  'last_frame_image',
  'source_videos',
] as const

const NATIVE_DEFAULT_TIER_BY_MODEL: Record<string, string> = {
  'nano-banana-2-1': '2K',
  'nano-banana-3': '1K',
  'seedream-5-5': '2K',
  'seedance-2-0': '480p',
  'seedance-2.0': '480p',
  'doubao-seedance-2.0': '480p',
  'seedance-2-0-fast': '480p',
  'seedance-2.0-fast': '480p',
  'seedance-2-0-mini': '480p',
  'seedance-2.0-mini': '480p',
  'seedance-2-5': '720p',
  'seedance-2.5': '720p',
  'seedance-2-5-flash': '720p',
  'seedance-2.5-flash': '720p',
  'seedance-2-6-flash': '720p',
  'seedance-2.6-flash': '720p',
  'wan-3.0': '720p',
  'wan3.0': '720p',
}

function toQuote(usd: number): PlaygroundQuote | null {
  if (!Number.isFinite(usd) || usd < 0) return null
  return { usd, credits: usdToCredits(usd) }
}

function isAbsentValue(raw: unknown): boolean {
  return (
    raw === undefined ||
    raw === null ||
    (typeof raw === 'string' && raw.trim() === '')
  )
}

function parsePositiveNumber(raw: unknown): number | null {
  if (typeof raw === 'boolean') return null
  const numeric = Number(raw)
  if (!Number.isFinite(numeric) || numeric <= 0) return null
  return numeric
}

const VIDEO_ONLY_INPUT_MEDIA_MODELS = new Set([
  'seedance-2-5-flash',
  'seedance-2.5-flash',
  'seedance-2-6',
  'seedance-2.6',
  'seedance-2-6-flash',
  'seedance-2.6-flash',
  'magi-2-5',
  'magi-2.5',
])

const VIDEO_MEDIA_PARAM_KEYS = [
  'video_urls',
  'reference_videos',
  'source_videos',
] as const

const SEEDANCE_26_FLASH_FLAT_ECONOMY_GROUPS = new Set([
  'seedance-2-6-flash-480p',
  'seedance-2-6-flash-720p',
  'seedance-2-6-flash-1080p',
  'inf-seedance-2-6-flash-720p',
])

function hasVideoReferenceMedia(
  params: PlaygroundParams,
  schema: PlaygroundParamSchema
): boolean {
  const candidateKeys = new Set<string>(VIDEO_MEDIA_PARAM_KEYS)
  for (const control of schema.controls) {
    if (
      control.kind === 'media' &&
      typeof control.accept === 'string' &&
      control.accept.toLowerCase().includes('video/')
    ) {
      candidateKeys.add(control.key)
    }
  }
  for (const key of candidateKeys) {
    const value = params[key]
    if (typeof value === 'string' && value.trim() !== '') return true
    if (Array.isArray(value) && value.length > 0) return true
  }
  return false
}

function hasReferenceMedia(
  params: PlaygroundParams,
  schema: PlaygroundParamSchema
): boolean {
  const candidateKeys = new Set<string>(REFERENCE_MEDIA_PARAM_KEYS)
  for (const control of schema.controls) {
    if (control.kind === 'media') candidateKeys.add(control.key)
  }
  for (const key of candidateKeys) {
    const value = params[key]
    if (typeof value === 'string' && value.trim() !== '') return true
    if (Array.isArray(value) && value.length > 0) return true
  }
  return false
}

function resolveTierDefault(
  modelName: string,
  candidates: string[] | undefined
): string | undefined {
  if (!candidates?.length) return undefined
  const normalized = modelName.trim().toLowerCase()
  const candidatesKeys = normalized.endsWith('-task')
    ? [normalized, normalized.slice(0, -'-task'.length)]
    : [normalized]
  for (const key of candidatesKeys) {
    const preferred = NATIVE_DEFAULT_TIER_BY_MODEL[key]
    if (preferred && candidates.includes(preferred)) {
      return preferred
    }
  }
  if (candidates.length === 1) return candidates[0]
  return undefined
}

function resolveGroupDimensionDefault(
  model: PlaygroundModel,
  field: string,
  selectedGroup?: string
): string | undefined {
  if (!selectedGroup) return undefined
  const groupTiers = model.billing_quote?.groups?.[selectedGroup]?.tiers
  if (!groupTiers?.length) return undefined
  const values = new Set<string>()
  for (const tier of groupTiers) {
    const raw = tier.when?.[field]
    if (typeof raw === 'string' && raw.trim() !== '') {
      values.add(raw.trim())
    }
  }
  return values.size === 1 ? [...values][0] : undefined
}

function isMediaKitUpscale(
  modelName: string,
  operation: PlaygroundParamSchema['operation']
): boolean {
  return (
    operation === 'video_upscale' ||
    modelName.trim().toLowerCase().startsWith('volc-video-upscale-')
  )
}

function bucketMediaKitResolution(
  rawResolution: unknown,
  rawResolutionLimit: unknown,
  allowed?: string[]
): string | undefined {
  if (!allowed?.length) return undefined
  if (typeof rawResolution === 'string' && rawResolution.trim() !== '') {
    const token = rawResolution.trim().toLowerCase()
    const exact = allowed.find((item) => item.toLowerCase() === token)
    if (exact) return exact
    if (
      ['240p', '360p', '480p', '540p', '720p'].includes(token) &&
      allowed.includes('720p')
    ) {
      return '720p'
    }
  }
  const limit = parsePositiveNumber(rawResolutionLimit)
  if (limit !== null) {
    if (limit <= 720 && allowed.includes('720p')) return '720p'
    if (limit <= 1080 && allowed.includes('1080p')) return '1080p'
    if (limit <= 1440 && allowed.includes('2k')) return '2k'
    if (allowed.includes('4k')) return '4k'
  }
  return allowed.includes('720p') ? '720p' : allowed[0]
}

function deriveMediaKitFpsTier(
  rawFps: unknown,
  allowed?: string[]
): string | undefined {
  const fps = parsePositiveNumber(rawFps)
  let tier = 'lte30'
  if (fps !== null) {
    if (fps <= 30) tier = 'lte30'
    else if (fps <= 60) tier = '30_60'
    else tier = '60_120'
  }
  if (!allowed?.length || allowed.includes(tier)) return tier
  return allowed[0]
}

/**
 * Projects form parameters onto the billing usage schema, mapping playground
 * control keys (`duration`, `n`, `size`, reference media) to gateway task
 * usage keys (`seconds`, `image_count`, `resolution`, `input_media`).
 */
function buildUsageFacts(
  params: PlaygroundParams,
  usageSchema: BillingUsageSchema,
  schema: PlaygroundParamSchema,
  model: PlaygroundModel,
  selectedGroup?: string
): Record<string, string | number> | null {
  const modelName = model.model_name
  const facts: Record<string, string | number> = {}
  for (const [field, definition] of Object.entries(usageSchema)) {
    const raw = params[field]
    if (!isAbsentValue(raw) && !Array.isArray(raw)) {
      if (field === 'duration' || field === 'seconds') {
        const seconds = parsePositiveNumber(raw)
        if (seconds === null) return null
        facts[field] = seconds
        continue
      }
      if (definition.type === 'boolean' || typeof raw === 'boolean') {
        facts[field] = raw === true || raw === 'true' ? 1 : 0
        continue
      }
      if (typeof raw === 'number') {
        if (
          (field === 'image_count' || field === 'units') &&
          (!Number.isFinite(raw) || raw <= 0)
        ) {
          return null
        }
        facts[field] = raw
        continue
      }
      const numeric = Number(raw)
      if (definition.type === 'number') {
        if (!Number.isFinite(numeric)) return null
        if ((field === 'image_count' || field === 'units') && numeric <= 0) {
          return null
        }
        facts[field] = numeric
      } else if (
        field === 'resolution' &&
        isMediaKitUpscale(modelName, schema.operation)
      ) {
        const resolved = bucketMediaKitResolution(
          raw,
          params.resolution_limit,
          definition.enum
        )
        if (resolved !== undefined) {
          facts[field] = resolved
        }
      } else {
        facts[field] = String(raw)
      }
      continue
    }

    if (field === 'seconds' || field === 'duration') {
      const durationRaw = params.duration
      if (isAbsentValue(durationRaw)) {
        facts[field] = 5
        continue
      }
      const seconds = parsePositiveNumber(durationRaw)
      if (seconds === null) return null
      facts[field] = seconds
      continue
    }

    if (field === 'image_count') {
      if (schema.operation === 'image_upscale') {
        const refs = Array.isArray(params.reference_image)
          ? params.reference_image.filter(
              (item): item is string =>
                typeof item === 'string' && item.trim() !== ''
            )
          : []
        facts[field] = Math.max(1, refs.length)
        continue
      }
      const countRaw = params.n ?? params.count
      if (isAbsentValue(countRaw)) {
        facts[field] = 1
        continue
      }
      const count = parsePositiveNumber(countRaw)
      if (count === null) return null
      facts[field] = count
      continue
    }

    if (field === 'units') {
      const countRaw = params.n ?? params.count
      if (isAbsentValue(countRaw)) {
        facts[field] = 1
        continue
      }
      const units = parsePositiveNumber(countRaw)
      if (units === null) return null
      facts[field] = units
      continue
    }

    if (field === 'input_media') {
      const normalizedName = modelName.trim().toLowerCase()
      if (
        (normalizedName === 'seedance-2-6-flash' ||
          normalizedName === 'seedance-2.6-flash') &&
        selectedGroup &&
        SEEDANCE_26_FLASH_FLAT_ECONOMY_GROUPS.has(selectedGroup)
      ) {
        facts[field] = 'none'
      } else if (VIDEO_ONLY_INPUT_MEDIA_MODELS.has(normalizedName)) {
        facts[field] = hasVideoReferenceMedia(params, schema)
          ? 'with_input'
          : 'none'
      } else {
        facts[field] = hasReferenceMedia(params, schema) ? 'with_input' : 'none'
      }
      continue
    }

    if (field === 'credits') {
      facts[field] = 0
      continue
    }

    if (field === 'resolution' || field === 'size') {
      const alternateKeys =
        field === 'resolution'
          ? ['size', 'quality_tier', 'image_size']
          : ['resolution', 'quality_tier', 'image_size']
      let matchedAlt: string | undefined
      for (const altKey of alternateKeys) {
        const altRaw = params[altKey]
        if (typeof altRaw === 'string' && altRaw.trim() !== '') {
          const matched = definition.enum?.find(
            (item) => item.toLowerCase() === altRaw.trim().toLowerCase()
          )
          if (matched) {
            matchedAlt = matched
            break
          }
        }
      }
      const resolved = isMediaKitUpscale(modelName, schema.operation)
        ? bucketMediaKitResolution(
            matchedAlt ?? params.resolution,
            params.resolution_limit,
            definition.enum
          )
        : (matchedAlt ?? resolveTierDefault(modelName, definition.enum))
      if (resolved !== undefined) {
        facts[field] = resolved
      }
      continue
    }

    if (field === 'fps_tier') {
      const derived = deriveMediaKitFpsTier(params.fps, definition.enum)
      if (derived !== undefined) {
        facts[field] = derived
      }
      continue
    }

    if (field === 'stage' && definition.enum?.includes('estimate')) {
      facts[field] = 'estimate'
      continue
    }

    if (field === 'mode' && definition.enum?.includes('default')) {
      facts[field] = 'default'
      continue
    }

    const groupDefault = resolveGroupDimensionDefault(
      model,
      field,
      selectedGroup
    )
    if (groupDefault !== undefined) {
      facts[field] = groupDefault
      continue
    }

    if (definition.enum?.length === 1) {
      facts[field] = definition.enum[0]
    }
  }
  return facts
}

/**
 * Pre-submit price estimate.
 *
 * Returns null whenever the price cannot be derived from the catalog instead of
 * inventing a number; callers render a placeholder in that case. Credits follow
 * the platform rule 1 USD = 10 credits.
 */
export function estimateQuote(
  model: PlaygroundModel,
  params: PlaygroundParams,
  schema: PlaygroundParamSchema,
  groupRatio = 1,
  selectedGroup?: string
): PlaygroundQuote | null {
  const ratioMultiplier =
    Number.isFinite(groupRatio) && groupRatio > 0 ? groupRatio : 1
  const usageSchema = model.billing_usage_schema
  const expression = model.billing_expr

  if (
    model.billing_mode === 'tiered_expr' &&
    expression &&
    usageSchema &&
    Object.keys(usageSchema).length > 0
  ) {
    const { billingExpr } = splitBillingExprAndRequestRules(expression)
    const facts = buildUsageFacts(
      params,
      usageSchema,
      schema,
      model,
      selectedGroup
    )
    if (!facts) return null
    const config = tryParseTaskVisualConfig(billingExpr, usageSchema)
    if (config) {
      const result = evaluateTaskVisualConfig(config, facts, usageSchema)
      if (!result) return null
      return toQuote(result.total * ratioMultiplier)
    }
    if (validateTaskExpression(billingExpr, usageSchema).status !== 'valid') {
      return null
    }
    const evaluated = evaluateBillingExpression(billingExpr, { usage: facts })
    if (evaluated.status !== 'success') return null
    return toQuote(evaluated.cost * ratioMultiplier)
  }

  const isTierGroupPerSecond =
    model.model_name === 'wan-3.0' ||
    model.model_name === 'seedance-2-5-flash' ||
    model.model_name === 'seedance-2.5-flash' ||
    model.model_name === 'seedance-2-6-flash' ||
    model.model_name === 'seedance-2.6-flash'
  const isSingleTierPerSecondContract =
    model.contract?.family === 'video' &&
    model.contract.billing?.unit === 'per_second' &&
    model.contract.billing?.pricing_basis === 'duration_seconds' &&
    (model.contract.resolutions?.length ?? 0) === 1

  if (isTierGroupPerSecond || isSingleTierPerSecondContract) {
    // Public ID carries ONE base rate (`ModelPrice`, USD per output second),
    // either single-resolution (e.g. magi-2 1080p) or with quality tiers
    // realized as token groups (`groupRatio` arrives from the configured group
    // table). Auto-duration (-1) and non-positive/invalid durations stay unpriced.
    const rate = Number(model.model_price)
    if (!Number.isFinite(rate) || rate <= 0) return null
    const rawDuration = params.duration
    let duration: number
    if (
      rawDuration === undefined ||
      rawDuration === null ||
      (typeof rawDuration === 'string' && rawDuration.trim() === '')
    ) {
      duration = 5
    } else if (typeof rawDuration === 'boolean') {
      return null
    } else {
      const parsedDuration = Number(rawDuration)
      if (!Number.isFinite(parsedDuration) || parsedDuration <= 0) return null
      duration = parsedDuration
    }
    return toQuote(rate * duration * ratioMultiplier)
  }

  // A per-call video model charges `model_price` once per invocation, so the
  // flat price is the whole quote. A per-second model carries a rate there
  // instead, and only the tiered expression above can price it — a flat read of
  // that rate would understate the charge, so refuse rather than mislead.
  const perSecondVideo =
    schema.modality === 'video' && !isPerCall(model.model_name)

  if (
    model.quota_type === 1 &&
    !perSecondVideo &&
    Number.isFinite(model.model_price) &&
    (model.model_price ?? 0) > 0
  ) {
    return toQuote((model.model_price as number) * ratioMultiplier)
  }

  return null
}
