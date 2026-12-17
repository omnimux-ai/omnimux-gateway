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
import {
  IMAGE_SIZE,
  SHEET_SIZE,
  type MotionSubmitBody,
  type MultiViewSubmitBody,
  type SheetSubmitBody,
  type StylingSubmitBody,
  type UpscaleSubmitBody,
} from '../api'
import type {
  InfluencerWebOptions,
  MotionAspectRatio,
  PricingResponse,
  Selection,
  TaskRecord,
} from '../types'
import {
  PRIMARY_IMAGE_MODEL,
  quoteHistoricalImageRoute,
  SUNBURST_MODEL,
  type ImageRoute,
} from './catalog'
import {
  isSuccessStatus,
  parentTaskId,
  parseStylingMeta,
  parseTaskMeta,
  parseUpscaleMeta,
  taskKind,
} from './history'
import type { PaywallOrigin } from './insufficient-credits'
import { canDeriveMultiView, MULTIVIEW_SIZE } from './multiview'
import {
  hasOptionsVideoResolution,
  isInfluencerPrivateGroup,
  quoteOptionsVideoCredits,
  resolveOptionsImageRoute,
  resolveOptionsStylingRoute,
} from './options-quote'
import {
  matchingImageArtifactUrl,
  publicReferenceUrl,
} from './reference-candidates'
import { resolveStylingRoute } from './styling'
import { parseReplayableMotionPayload } from './submit-payload'
import { conflictMessage, isAnimalTier, totalSelected } from './taxonomy'
import { quoteVideoCredits } from './video-quote'

export interface SubmitSheet {
  tier: string
  selection: Selection
  seed?: string
  image_url?: string
}

export type GenerationRequest =
  | { origin: 'image'; body: SheetSubmitBody }
  | { origin: 'styling'; body: StylingSubmitBody }
  | { origin: 'video'; body: MotionSubmitBody }
  | { origin: 'multiview'; body: MultiViewSubmitBody }
  | { origin: 'upscale'; body: UpscaleSubmitBody }

export interface PaywallTarget {
  origin: PaywallOrigin
  required: number | null
  generation?: GenerationRequest
}

export interface HistoryPaywallRequest {
  task: TaskRecord
  parent?: TaskRecord
  accepted?: PaywallTarget
}

export function sheetSubmitBody(
  sheet: SubmitSheet,
  route: ImageRoute
): SheetSubmitBody {
  const imageUrl = sheet.image_url?.trim() || undefined
  const sunburst = route.model === SUNBURST_MODEL
  const mode = imageUrl ? 'reference' : 'text'
  const publicGroup =
    route.group && !isInfluencerPrivateGroup(route.group)
      ? route.group
      : undefined
  return {
    tier: sheet.tier,
    selection: sheet.selection,
    brief: '',
    size: sunburst ? IMAGE_SIZE : SHEET_SIZE,
    image_url: imageUrl,
    image_mode: sunburst ? mode : undefined,
    model: route.model,
    ...(publicGroup ? { group: publicGroup } : {}),
  }
}

export function quoteImageGenerationRoute(
  generation: Exclude<GenerationRequest, { origin: 'video' | 'upscale' }>,
  pricing: PricingResponse | undefined,
  groups: Record<string, { ratio: number }> | undefined,
  options?: InfluencerWebOptions | null
): ReturnType<typeof quoteHistoricalImageRoute> {
  if (generation.origin === 'styling') {
    const isPrivatePrimary =
      generation.body.model === PRIMARY_IMAGE_MODEL &&
      (!generation.body.group ||
        isInfluencerPrivateGroup(generation.body.group))
    if (isPrivatePrimary) {
      const resolved = resolveOptionsStylingRoute(
        options,
        pricing,
        groups,
        PRIMARY_IMAGE_MODEL
      )
      return resolved?.model === PRIMARY_IMAGE_MODEL ? resolved.quote : null
    }
    const resolved = resolveStylingRoute(
      pricing,
      groups,
      generation.body.model,
      generation.body.group
    )
    return resolved?.model === generation.body.model ? resolved.quote : null
  }
  const { model, group } = generation.body
  if (
    model === PRIMARY_IMAGE_MODEL &&
    (!group || isInfluencerPrivateGroup(group))
  ) {
    return resolveOptionsImageRoute(options)?.quote ?? null
  }
  return quoteHistoricalImageRoute(
    { model, group: group ?? '' },
    pricing,
    groups,
    generation.origin === 'multiview' || Boolean(generation.body.image_url)
  )
}

export function historicalPaywallTarget(
  request: HistoryPaywallRequest,
  history: readonly TaskRecord[],
  pricing: PricingResponse | undefined,
  groups: Record<string, { ratio: number }> | undefined,
  outputAspects?: Record<string, MotionAspectRatio[]>,
  options?: InfluencerWebOptions | null
): PaywallTarget {
  const { task, accepted } = request
  const kind = taskKind(task)
  if (kind === 'image_upscale' || kind === 'video_upscale') {
    const origin: PaywallOrigin = kind === 'video_upscale' ? 'video' : 'image'
    if (accepted?.generation?.origin === 'upscale') return accepted
    const meta = parseUpscaleMeta(task)
    return meta
      ? {
          origin,
          required: null,
          generation: { origin: 'upscale', body: meta },
        }
      : { origin, required: null }
  }
  if (kind === 'motion') {
    if (accepted?.generation?.origin === 'video') return accepted
    const body = parseReplayableMotionPayload(
      task.properties?.input,
      outputAspects
    )
    if (!body) return { origin: 'video', required: null }
    const videoQuote = hasOptionsVideoResolution(options, body.resolution)
      ? quoteOptionsVideoCredits(
          options,
          body.resolution,
          body.duration_sec,
          body.mode
        )
      : quoteVideoCredits(pricing, groups, body.resolution, body.duration_sec)
    return {
      origin: 'video',
      required: videoQuote?.credits ?? null,
      generation: { origin: 'video', body },
    }
  }

  if (kind === 'styling') {
    const topUpOnly: PaywallTarget = { origin: 'image', required: null }
    const savedModel = task.properties?.origin_model_name?.trim()
    const savedGroup = task.group?.trim()
    const submitted = accepted?.generation
    if (submitted?.origin === 'styling') {
      const quote = quoteImageGenerationRoute(
        submitted,
        pricing,
        groups,
        options
      )
      return quote
        ? { origin: 'image', required: quote.credits, generation: submitted }
        : topUpOnly
    }
    const stylingMeta = parseStylingMeta(task)
    if (!savedModel || !stylingMeta?.subject_images?.length) {
      return topUpOnly
    }
    const isPrivatePrimary =
      savedModel === PRIMARY_IMAGE_MODEL &&
      (!savedGroup || isInfluencerPrivateGroup(savedGroup))
    if (!savedGroup && !isPrivatePrimary) {
      return topUpOnly
    }
    const optStylingRoute = isPrivatePrimary
      ? resolveOptionsStylingRoute(options, pricing, groups, savedModel)
      : null
    const optStylingQuote =
      optStylingRoute?.model === savedModel ? optStylingRoute.quote : null
    const legacyStylingRoute =
      !isPrivatePrimary && savedGroup
        ? resolveStylingRoute(pricing, groups, savedModel, savedGroup)
        : null
    const quote =
      optStylingQuote ??
      (legacyStylingRoute?.model === savedModel
        ? legacyStylingRoute.quote
        : null)
    if (!quote) return topUpOnly
    const publicSavedGroup =
      savedGroup && !isInfluencerPrivateGroup(savedGroup)
        ? savedGroup
        : undefined
    return {
      origin: 'image',
      required: quote.credits,
      generation: {
        origin: 'styling',
        body: {
          model: savedModel,
          ...(publicSavedGroup ? { group: publicSavedGroup } : {}),
          subject_images: stylingMeta.subject_images,
          subject_pins: stylingMeta.subject_pins,
          references: stylingMeta.references,
          selection: stylingMeta.selection,
          view_mode: stylingMeta.view_mode ?? 'portrait',
          ...(stylingMeta.framing ? { framing: stylingMeta.framing } : {}),
          aspect_ratio: stylingMeta.aspect_ratio ?? '3:4',
          user_prompt: stylingMeta.user_prompt,
        },
      },
    }
  }

  const origin = kind === 'multiview' ? 'multiview' : 'image'
  const topUpOnly: PaywallTarget = { origin, required: null }
  const meta = parseTaskMeta(task)
  const savedModel = task.properties?.origin_model_name?.trim()
  const savedGroup = task.group?.trim()
  const submitted = accepted?.generation
  if (submitted?.origin === origin) {
    const { model, group } = submitted.body
    const bothPrivatePrimary =
      model === PRIMARY_IMAGE_MODEL &&
      savedModel === PRIMARY_IMAGE_MODEL &&
      (!group || isInfluencerPrivateGroup(group)) &&
      (!savedGroup || isInfluencerPrivateGroup(savedGroup))
    if (
      (savedModel && savedModel !== model) ||
      (!bothPrivatePrimary && savedGroup && savedGroup !== group)
    ) {
      return topUpOnly
    }
    const quote = quoteImageGenerationRoute(submitted, pricing, groups, options)
    return quote
      ? { origin, required: quote.credits, generation: submitted }
      : topUpOnly
  }

  const isPrivatePrimary =
    savedModel === PRIMARY_IMAGE_MODEL &&
    (!savedGroup || isInfluencerPrivateGroup(savedGroup))
  if (!savedModel || (!savedGroup && !isPrivatePrimary) || !meta) {
    return topUpOnly
  }
  const route: ImageRoute = isPrivatePrimary
    ? { model: savedModel }
    : { model: savedModel, group: savedGroup }
  const imageUrl = meta.image_url?.trim()
  const quote = isPrivatePrimary
    ? (resolveOptionsImageRoute(options)?.quote ?? null)
    : quoteHistoricalImageRoute(
        route,
        pricing,
        groups,
        origin === 'multiview' || Boolean(imageUrl)
      )
  if (!quote) return topUpOnly

  if (origin === 'multiview') {
    const parentId = parentTaskId(task)
    if (!parentId || !imageUrl || meta.size !== MULTIVIEW_SIZE) return topUpOnly
    const parent =
      history.find((item) => item.task_id === parentId) ?? request.parent
    if (
      !parent ||
      parent.task_id !== parentId ||
      !isSuccessStatus(parent) ||
      !canDeriveMultiView(parent)
    ) {
      return topUpOnly
    }
    const parentMeta = parseTaskMeta(parent)
    if (
      !parentMeta ||
      (!isAnimalTier(parentMeta.tier) &&
        !totalSelected(parentMeta.selection) &&
        !parentMeta.brief?.trim() &&
        !parentMeta.image_url?.trim())
    ) {
      return topUpOnly
    }
    const image = matchingImageArtifactUrl(parent, imageUrl)
    if (!image) return topUpOnly
    return {
      origin,
      required: quote.credits,
      generation: {
        origin,
        body: {
          ...route,
          parentTaskId: parentId,
          imageUrl: image,
          size: meta.size,
        },
      },
    }
  }

  if (
    meta.brief?.trim() ||
    meta.seed ||
    meta.mask_url ||
    meta.edit_instruction ||
    (imageUrl && !publicReferenceUrl(imageUrl)) ||
    (meta.image_mode &&
      meta.image_mode !== (imageUrl ? 'reference' : 'text')) ||
    (meta.size !== SHEET_SIZE &&
      !(savedModel === SUNBURST_MODEL && meta.size === IMAGE_SIZE)) ||
    conflictMessage(meta.tier, meta.selection) ||
    (!isAnimalTier(meta.tier) && !totalSelected(meta.selection) && !imageUrl)
  ) {
    return topUpOnly
  }
  return {
    origin,
    required: quote.credits,
    generation: {
      origin,
      body: sheetSubmitBody(
        { tier: meta.tier, selection: meta.selection, image_url: imageUrl },
        route
      ),
    },
  }
}
