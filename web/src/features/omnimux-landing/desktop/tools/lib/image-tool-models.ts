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
import { contractOperations } from '@/features/model-playground/lib/contract-schema'
import {
  acceptTypes,
  screenMediaSelection,
  type MediaSelectionIssue,
} from '@/features/model-playground/lib/media-validation'
import { operationsFor } from '@/features/model-playground/lib/operation-matrix'
import {
  buildOperationSchema,
  buildParamSchema,
} from '@/features/model-playground/lib/param-schema'
import { toSubmitBody } from '@/features/model-playground/lib/submit-body'
import type {
  ParamControl,
  PlaygroundOperation,
  PlaygroundParamSchema,
  PlaygroundParams,
} from '@/features/model-playground/types'
import { getCheapestAvailableGroup } from '@/features/pricing/lib/model-helpers'
import type { ContractOperation, PricingModel } from '@/features/pricing/types'
import { api } from '@/lib/api'

const PRICING_ENDPOINT = '/api/pricing'

const PREFERRED_IMAGE_MODEL_ORDER = [
  'gpt-image-2.6',
  'seedream-5-5',
  'mj-v8-2',
] as const

function isNanoBananaImageModel(modelName: string): boolean {
  return modelName.trim().toLowerCase().startsWith('nano-banana')
}

export interface LiveImageCatalog {
  models: PricingModel[]
  usableGroup: Record<string, string>
  groupRatio: Record<string, number>
}

export interface ResolvedImageSchema {
  operation: PlaygroundOperation | undefined
  schema: PlaygroundParamSchema
  mediaControl: ParamControl | null
  parameterControls: ParamControl[]
}

export interface StoredToolDraft {
  modelId: string
  prompt: string
  params: PlaygroundParams
  mode?: string
}

interface PricingEnvelope {
  success?: boolean
  message?: string
  data?: PricingModel[]
  usable_group?: Record<string, string>
  group_ratio?: Record<string, number>
}

/** Fetches the live gateway catalog without falling back to static dummy rows. */
export async function fetchLiveImageModels(): Promise<LiveImageCatalog> {
  const res = await api.get(PRICING_ENDPOINT)
  const body = res.data as PricingEnvelope
  if (!body?.success || !Array.isArray(body.data)) {
    throw new Error(body?.message || 'Pricing catalog unavailable')
  }
  return {
    models: body.data,
    usableGroup: body.usable_group ?? {},
    groupRatio: body.group_ratio ?? {},
  }
}

function isUpscaleOnlyImageModel(model: PricingModel): boolean {
  const name = model.model_name.toLowerCase()
  if (name.includes('upscale')) return true

  const ops = operationsFor(model)
  if (ops.length > 0 && ops.every((op) => op === 'image_upscale')) {
    return true
  }

  const declared = model.contract?.operations
  if (Array.isArray(declared) && declared.length > 0) {
    const execOps = declared.filter(
      (item): item is ContractOperation =>
        typeof item === 'object' && item !== null && item.executable === true
    )
    if (
      execOps.length > 0 &&
      execOps.every((op) => op.id === 'image_upscale')
    ) {
      return true
    }
  }
  return false
}

function hasExplicitImageCapability(model: PricingModel): boolean {
  if (
    model.contract?.execution_status === 'unavailable' ||
    model.contract?.execution_status === 'stub'
  ) {
    return false
  }
  if (model.contract?.family && model.contract.family !== 'image') {
    return false
  }

  const allOps = contractOperations(model.contract)
  if (allOps.length > 0) {
    const execImageOps = allOps.filter(
      (op) => op.executable && op.output.type === 'image'
    )
    if (execImageOps.length === 0) return false
    return !execImageOps.every((op) => op.id === 'image_upscale')
  }

  if (model.output_modalities?.includes('video')) return false
  if (model.contract?.family === 'image') return true
  if (model.output_modalities?.includes('image')) return true

  const tags = (model.tags ?? '')
    .split(',')
    .map((tag) => tag.trim().toLowerCase())
    .filter(Boolean)
  return tags.includes('image generation')
}

function comparePreferredModels(a: PricingModel, b: PricingModel): number {
  const isNanoA = isNanoBananaImageModel(a.model_name)
  const isNanoB = isNanoBananaImageModel(b.model_name)
  if (isNanoA !== isNanoB) return isNanoA ? 1 : -1

  const indexA = PREFERRED_IMAGE_MODEL_ORDER.indexOf(
    a.model_name as (typeof PREFERRED_IMAGE_MODEL_ORDER)[number]
  )
  const indexB = PREFERRED_IMAGE_MODEL_ORDER.indexOf(
    b.model_name as (typeof PREFERRED_IMAGE_MODEL_ORDER)[number]
  )
  if (indexA !== -1 && indexB !== -1) return indexA - indexB
  if (indexA !== -1) return -1
  if (indexB !== -1) return 1
  return a.model_name.localeCompare(b.model_name)
}

/** Keeps live image generation/editing models and removes non-image, unavailable, or upscale-only routes. */
export function filterImageGeneratorModels(
  models: PricingModel[]
): PricingModel[] {
  return models
    .filter(
      (model) =>
        hasExplicitImageCapability(model) && !isUpscaleOnlyImageModel(model)
    )
    .sort(comparePreferredModels)
}

export type ReferenceCountIssue =
  | { code: 'required'; min: number }
  | { code: 'too_few'; min: number }
  | { code: 'too_many'; max: number }

/** Validates client-side reference image requirements against the active operation contract. */
export function validateImageReferenceCount(
  model: PricingModel,
  refCount: number
): ReferenceCountIssue | null {
  const execOps = contractOperations(model.contract).filter(
    (op) => op.executable && op.output.type === 'image'
  )
  if (execOps.length > 0) {
    const hasText = execOps.some((op) => op.id === 'text_to_image')
    const editOp = execOps.find((op) => op.id === 'image_to_image')
    let checkedOp: ContractOperation | null = null
    if (!hasText && editOp) {
      checkedOp = editOp
    } else if (refCount > 0 && editOp) {
      checkedOp = editOp
    } else if (!hasText) {
      checkedOp = execOps[0]
    }
    if (!checkedOp) return null

    const imageInput = checkedOp.inputs.find((input) => input.type === 'image')
    if (!imageInput) return null
    const min = imageInput.min ?? (imageInput.required ? 1 : 0)
    if (refCount === 0 && min > 0) {
      return { code: 'required', min }
    }
    if (refCount < min) {
      return { code: 'too_few', min }
    }
    if (imageInput.max !== undefined && refCount > imageInput.max) {
      return { code: 'too_many', max: imageInput.max }
    }
    return null
  }

  const schema = buildParamSchema(model)
  const media = schema.controls.find((control) => control.kind === 'media')
  if (media?.maxCount !== undefined && refCount > media.maxCount) {
    return { code: 'too_many', max: media.maxCount }
  }
  return null
}

/** Keeps image models whose reference slot supports at least two images (portrait + garment). */
export function filterTryOnModels(models: PricingModel[]): PricingModel[] {
  return filterImageGeneratorModels(models).filter((model) => {
    const execOps = contractOperations(model.contract).filter(
      (op) => op.executable && op.output.type === 'image'
    )
    if (execOps.length > 0) {
      const editOp = execOps.find((op) => op.id === 'image_to_image')
      if (!editOp) return false
      const editSchema = buildOperationSchema(model, 'image_to_image')
      const media = editSchema.controls.find(
        (control) => control.kind === 'media'
      )
      return (
        media !== undefined &&
        (media.maxCount === undefined || media.maxCount >= 2)
      )
    }

    const schema = buildParamSchema(model)
    const media = schema.controls.find((control) => control.kind === 'media')
    if (!media) return false
    return media.maxCount === undefined || media.maxCount >= 2
  })
}

function isInteractiveParamControl(control: ParamControl): boolean {
  if (control.key === 'prompt' || control.kind === 'media') return false
  if (control.lockedReasonKey) return false
  if (control.options) {
    return control.options.length >= 2
  }
  if (control.kind === 'slider') {
    const min = control.min ?? 0
    const max = control.max ?? 0
    return max > min
  }
  return control.kind === 'switch'
}

/** Derives active schema, operation mode, media slot, and user-selectable controls. */
export function resolveImageToolSchema(
  model: PricingModel,
  hasReferences: boolean
): ResolvedImageSchema {
  const execOps = contractOperations(model.contract).filter(
    (op) => op.executable && op.output.type === 'image'
  )
  const declaredMatrixOps = operationsFor(model)

  if (execOps.length > 0) {
    const hasEdit = execOps.some((op) => op.id === 'image_to_image')
    const hasText = execOps.some((op) => op.id === 'text_to_image')
    let targetOp: PlaygroundOperation = 'text_to_image'
    if (hasReferences && hasEdit) {
      targetOp = 'image_to_image'
    } else if (hasText) {
      targetOp = 'text_to_image'
    } else if (declaredMatrixOps.length > 0) {
      targetOp = declaredMatrixOps[0]
    } else if (hasEdit) {
      targetOp = 'image_to_image'
    }

    const schema = buildOperationSchema(model, targetOp)
    let mediaControl =
      schema.controls.find((control) => control.kind === 'media') ?? null
    if (!mediaControl && hasEdit) {
      const editSchema = buildOperationSchema(model, 'image_to_image')
      mediaControl =
        editSchema.controls.find((control) => control.kind === 'media') ?? null
    }
    const wireOperation = declaredMatrixOps.includes(targetOp)
      ? targetOp
      : undefined
    const parameterControls = schema.controls.filter(isInteractiveParamControl)
    return {
      operation: wireOperation,
      schema: { ...schema, operation: wireOperation },
      mediaControl,
      parameterControls,
    }
  }

  const schema = buildParamSchema(model)
  const mediaControl =
    schema.controls.find((control) => control.kind === 'media') ?? null
  const parameterControls = schema.controls.filter(isInteractiveParamControl)

  return { operation: undefined, schema, mediaControl, parameterControls }
}

/** Shapes tool UI state into `/pg/images/*` JSON request payload. */
export function buildImageSubmitPayload(
  model: PricingModel,
  schema: PlaygroundParamSchema,
  operation: PlaygroundOperation | undefined,
  params: PlaygroundParams,
  uploadedUrls: string[]
): PlaygroundParams {
  const next: PlaygroundParams = { ...params }
  const mediaControl = schema.controls.find(
    (control) => control.kind === 'media'
  )
  if (mediaControl) {
    if (uploadedUrls.length > 0) {
      next[mediaControl.key] = uploadedUrls
    } else {
      delete next[mediaControl.key]
    }
  }
  return toSubmitBody(model.model_name, operation, schema, next)
}

/** Selects the cheapest usable token group when the catalog publishes group pricing. */
export function resolveImageModelGroup(
  model: PricingModel,
  usableGroup: Record<string, string>,
  groupRatio: Record<string, number>
): string | undefined {
  const available = Object.keys(usableGroup)
  if (available.length === 0) return undefined
  const group = getCheapestAvailableGroup(model, usableGroup, groupRatio)
  return group || undefined
}

/** Screens already-selected files when switching models or right before network upload. */
export function screenSelectedFilesForControl(
  mediaControl: ParamControl | null,
  files: File[]
): MediaSelectionIssue | null {
  if (!mediaControl || files.length === 0) return null
  const { issue } = screenMediaSelection(
    {
      accept: acceptTypes(mediaControl.accept),
      maxCount: undefined,
      maxBytes: mediaControl.maxBytes,
    },
    0,
    files
  )
  return issue
}

export function saveToolDraft(
  storageKey: string,
  draft: StoredToolDraft
): void {
  try {
    sessionStorage.setItem(storageKey, JSON.stringify(draft))
  } catch {
    // Private browsing or blocked storage keeps working without crashing.
  }
}

export function readToolDraft(storageKey: string): StoredToolDraft | null {
  try {
    const raw = sessionStorage.getItem(storageKey)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<StoredToolDraft>
    if (
      typeof parsed.modelId !== 'string' ||
      typeof parsed.prompt !== 'string'
    ) {
      return null
    }
    return {
      modelId: parsed.modelId,
      prompt: parsed.prompt,
      params:
        parsed.params && typeof parsed.params === 'object' ? parsed.params : {},
      mode: typeof parsed.mode === 'string' ? parsed.mode : undefined,
    }
  } catch {
    return null
  }
}

export function clearToolDraft(storageKey: string): void {
  try {
    sessionStorage.removeItem(storageKey)
  } catch {
    // Ignore cleanup errors when storage is unavailable.
  }
}
