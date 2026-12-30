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
import { isCancel } from 'axios'
import i18next from 'i18next'

import type { ReferenceTemplatePin } from '@/features/reference-templates'
import { api, type ApiRequestConfig } from '@/lib/api'
import {
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'

import { PRIMARY_IMAGE_MODEL, SUNBURST_MODEL } from './lib/catalog'
import { motionAspectRatio } from './lib/motion'
import { isTerminalStatus } from './lib/task-status'
import type {
  InfluencerTaxonomy,
  InfluencerWebOptions,
  ImageMode,
  MotionAspectRatio,
  MotionMode,
  MotionVideoMetadata,
  PricingResponse,
  PublishedPresetRow,
  Selection,
  StylingAspectRatio,
  StylingReferenceMeta,
  StylingTaxonomy,
  StylingViewModeId,
  TaskRecord,
  UpscaleOptionsPayload,
  UpscaleSubmitBody,
} from './types'

export type { UpscaleSubmitBody } from './types'

const TAXONOMY_PATH = '/api/influencer/taxonomy'
const OPTIONS_PATH = '/api/influencer/v1/options'
const SHEET_PATH = '/pg/influencer/sheet'
const STYLING_PATH = '/pg/influencer/styling'
const MULTIVIEW_PATH = '/pg/influencer/multiview'
const PRICING_PATH = '/api/pricing'
const TASK_LIST_PATH = '/api/task/self'
export const INFLUENCER_ACTION = 'influencer_sheet'
export const SHEET_SIZE = '16:9'
/** Fixed request target of the reviewed Sunburst image contract. */
export const IMAGE_SIZE = '1024x576'
/** Video tasks from the workbench's video tab carry their own action. */
export const INFLUENCER_MOTION_ACTION = 'influencer_motion'
const MOTION_PATH = '/pg/influencer/motion'
/** Upscale tasks submitted from the upscale workbench tab carry their own action. */
export const INFLUENCER_UPSCALE_ACTION = 'influencer_upscale'
const UPSCALE_PATH = '/pg/influencer/upscale'
const GROUPS_PATH = '/api/user/self/groups'
const UPLOAD_PATH = '/api/v1/files/upload/stream'
const PRESETS_PATH = '/api/influencer/presets'

export async function fetchTaxonomy(): Promise<{
  taxonomy: InfluencerTaxonomy
  etag: string
  styling?: StylingTaxonomy
  styling_etag?: string
}> {
  const res = await api.get(TAXONOMY_PATH)
  requireServerSuccess(res.data as Record<string, unknown>)
  const body = res.data as {
    data: InfluencerTaxonomy
    etag: string
    styling?: StylingTaxonomy
    styling_etag?: string
  }
  return {
    taxonomy: body.data,
    etag: body.etag,
    styling: body.styling,
    styling_etag: body.styling_etag,
  }
}

type UserGroups = Record<string, { ratio: number; desc?: string }>

async function readPricing(
  config?: ApiRequestConfig
): Promise<PricingResponse> {
  const res = await api.get(PRICING_PATH, config)
  const body = res.data as PricingResponse
  requireServerSuccess(body as unknown as Record<string, unknown>)
  return body
}

async function readUserGroups(config?: ApiRequestConfig): Promise<UserGroups> {
  const res = await api.get(GROUPS_PATH, config)
  const body = res.data as { success: boolean; data: UserGroups }
  requireServerSuccess(body as unknown as Record<string, unknown>)
  return body.data ?? {}
}

export function fetchPricing(): Promise<PricingResponse> {
  return readPricing()
}

export function fetchUserGroups(): Promise<UserGroups> {
  return readUserGroups()
}

function normalizePublicRequestGroup(group?: string): string | undefined {
  const trimmed = group?.trim()
  if (!trimmed || /^inf-/i.test(trimmed)) return undefined
  return trimmed
}

export async function fetchInfluencerOptions(
  config?: ApiRequestConfig
): Promise<InfluencerWebOptions | null> {
  const res = await api.get(OPTIONS_PATH, {
    ...config,
    params: {
      ...(config?.params as Record<string, unknown> | undefined),
      surface: 'web',
    },
  })
  const body = res.data as {
    success?: boolean
    data?: InfluencerWebOptions
  }
  const payload = body?.data
  if (
    !body?.success ||
    !payload ||
    (!payload.character && !payload.styling && !payload.video)
  ) {
    return null
  }
  return payload
}

/** At payment confirmation, start new reads even if page queries are still running. */
export function fetchPaymentImageCatalog(): Promise<
  [PricingResponse, UserGroups]
> {
  const config = { disableDuplicate: true, timeout: 5_000 }
  return Promise.all([readPricing(config), readUserGroups(config)])
}

export interface SheetSubmitBody {
  model: string
  group?: string
  tier: string
  selection: Selection
  brief: string
  seed?: number
  size: string
  image_url?: string
  image_mode?: ImageMode
  mask_url?: string
  edit_instruction?: string
}

export async function submitSheet(body: SheetSubmitBody): Promise<string> {
  const publicGroup = normalizePublicRequestGroup(body.group)
  const headers: Record<string, string> = {}
  if (publicGroup) {
    headers['X-Omnimux-Group'] = publicGroup
  }
  const sunburst = body.model === SUNBURST_MODEL
  const primary = body.model === PRIMARY_IMAGE_MODEL
  const imageUrl = body.image_url?.trim() || undefined
  const payload: SheetSubmitBody = {
    ...body,
    brief: '',
    size: sunburst ? IMAGE_SIZE : SHEET_SIZE,
    image_url: imageUrl,
  }
  if (publicGroup) {
    payload.group = publicGroup
  } else {
    delete payload.group
  }
  // Legacy draft and history fields are never creation intent in this form.
  delete payload.mask_url
  delete payload.edit_instruction
  if (sunburst) {
    payload.image_mode = imageUrl ? 'reference' : 'text'
    delete payload.seed
  } else {
    // Reviewed 2.6 and audited economy routes reject workbench-only fields;
    // text vs reference is derived from `image_url` by the gateway.
    delete payload.image_mode
    if (primary) {
      delete payload.seed
    }
  }
  const res = await api.post(SHEET_PATH, payload, {
    headers,
    skipErrorHandler: true,
  } as Record<string, unknown>)
  const data = res.data as {
    task_id?: string
    id?: string
    error?: { message?: string }
    message?: string
  }
  const taskId = data?.task_id ?? data?.id
  if (!taskId) {
    throw new Error(
      data?.error?.message ??
        data?.message ??
        'Could not submit the task. Please try again.'
    )
  }
  return taskId
}

export interface MultiViewSubmitBody {
  model: string
  group?: string
  /** The character sheet the board is derived from. */
  parentTaskId: string
  /** Absolute public artifact URL of the parent render. */
  imageUrl: string
  size?: string
}

/**
 * Submits a multi-view turnaround sheet derived from an existing character
 * sheet. The gateway reads the character description from the parent task, so
 * the caller only supplies the reference image and the parent id.
 */
export async function submitMultiView(
  body: MultiViewSubmitBody
): Promise<string> {
  const publicGroup = normalizePublicRequestGroup(body.group)
  const headers: Record<string, string> = {}
  if (publicGroup) {
    headers['X-Omnimux-Group'] = publicGroup
  }
  const payload: Record<string, unknown> = {
    model: body.model,
    parent_task_id: body.parentTaskId,
    image_url: body.imageUrl,
    size: body.size ?? '16:9',
  }
  if (publicGroup) {
    payload.group = publicGroup
  }
  const res = await api.post(MULTIVIEW_PATH, payload, {
    headers,
    skipErrorHandler: true,
  } as Record<string, unknown>)
  const data = res.data as {
    task_id?: string
    id?: string
    error?: { message?: string }
    message?: string
  }
  const taskId = data?.task_id ?? data?.id
  if (!taskId) {
    throw new Error(
      data?.error?.message ??
        data?.message ??
        'Could not submit the multi-view task. Please try again.'
    )
  }
  return taskId
}

/** Output framing options the bound video lines evidence per resolution. */
export interface MotionOptions {
  version: string
  resolutions: Record<string, { aspect_ratios: MotionAspectRatio[] }>
}

/**
 * Read-only capability surface for the video form. The gateway stays the
 * source of truth: the panel offers only what the bound lines can produce.
 * A fetch failure falls back to the typed local mirror rather than widening
 * the offer beyond the last verified contract.
 */
export async function fetchMotionOptions(): Promise<MotionOptions | null> {
  try {
    const res = await api.get(`${MOTION_PATH}/options`)
    const data = res.data as {
      success?: boolean
      data?: {
        version?: string
        resolutions?: Record<string, { aspect_ratios?: string[] }>
      }
    }
    const body = data?.data
    if (!data?.success || !body?.resolutions) return null
    const resolutions: MotionOptions['resolutions'] = {}
    for (const [key, value] of Object.entries(body.resolutions)) {
      const ratios = (value?.aspect_ratios ?? []).filter(
        (v): v is MotionAspectRatio =>
          v === '16:9' ||
          v === '9:16' ||
          v === '1:1' ||
          v === '4:3' ||
          v === '3:4' ||
          v === '21:9'
      )
      if (ratios.length) resolutions[key] = { aspect_ratios: ratios }
    }
    if (!Object.keys(resolutions).length) return null
    return { version: body.version ?? '', resolutions }
  } catch {
    return null
  }
}

export interface MotionSubmitBody {
  /** Browser-read clip facts; required by the server for `recreate`. */
  video_metadata?: import('./lib/browser-video-metadata').BrowserVideoMetadata
  mode: MotionMode
  /** For `recreate` this is the caller's raw intent, not a compiled prompt. */
  prompt: string
  subject_image_url: string
  subject_image_urls?: string[]
  subject_image_tags?: string[]
  subject_character_type?: 'human' | 'cat' | 'dog'
  source_task_id?: string
  /** The reference clip; `recreate` keeps it as worker input, never provider input. */
  video_url?: string
  duration_sec: number
  aspect_ratio: MotionAspectRatio | 'adaptive'
  resolution: string
}

/** The gateway checks the original bytes, including codecs unavailable in the browser. */
export async function inspectMotionVideo(
  videoUrl: string,
  mode: MotionMode,
  signal?: AbortSignal
): Promise<MotionVideoMetadata> {
  const res = await api.post(
    `${MOTION_PATH}/inspect`,
    {
      video_url: videoUrl,
      mode,
    },
    { signal }
  )
  const body = res.data as {
    success?: boolean
    data?: { duration: number; width: number; height: number }
  }
  requireServerSuccess(body as Record<string, unknown>)
  const metadata = body.data
  if (
    !metadata ||
    !Number.isFinite(metadata.duration) ||
    metadata.duration <= 0 ||
    !Number.isInteger(metadata.width) ||
    metadata.width <= 0 ||
    !Number.isInteger(metadata.height) ||
    metadata.height <= 0
  ) {
    throw new Error('Could not prepare video')
  }
  return {
    rawDurationSec: metadata.duration,
    durationSec: Math.round(metadata.duration),
    width: metadata.width,
    height: metadata.height,
    aspectRatio: motionAspectRatio(metadata.width, metadata.height),
  }
}

/**
 * Submits a character video. The gateway picks the price tier from the
 * resolution, frames the prompt for the mode and adds the clip's own sound as
 * reference audio, so the body carries only what the user chose.
 */
export async function submitMotion(body: MotionSubmitBody): Promise<string> {
  let res
  try {
    res = await api.post(MOTION_PATH, body, {
      skipErrorHandler: true,
    } as Record<string, unknown>)
  } catch (error) {
    // Keep the gateway reason and its stable code for the workbench.
    throw createServerError(error)
  }
  const data = res.data as {
    task_id?: string
    id?: string
    error?: { message?: string }
    message?: string
  }
  const taskId = data?.task_id ?? data?.id
  if (!taskId) {
    throw new Error(
      data?.error?.message ??
        data?.message ??
        'Could not submit the video task. Please try again.'
    )
  }
  return taskId
}

/**
 * Reads dashboard-session upscale options for the workbench UI without requiring
 * CLI feature flags or PAT scopes.
 */
export async function fetchUpscaleOptions(): Promise<UpscaleOptionsPayload> {
  let res
  try {
    res = await api.get(`${UPSCALE_PATH}/options`, {
      skipErrorHandler: true,
    } as Record<string, unknown>)
  } catch (error) {
    throw createServerError(error)
  }
  const body = res.data as {
    success?: boolean
    data?: UpscaleOptionsPayload
    message?: string
  }
  if (!body?.success || !body.data?.upscale) {
    throw new Error(body?.message ?? 'Failed to load upscale options')
  }
  return body.data
}

/** Submits a dashboard-session image or video upscale task to the generation queue. */
export async function submitUpscale(body: UpscaleSubmitBody): Promise<string> {
  let res
  try {
    res = await api.post(UPSCALE_PATH, body, {
      skipErrorHandler: true,
    } as Record<string, unknown>)
  } catch (error) {
    throw createServerError(error)
  }
  const data = res.data as {
    task_id?: string
    id?: string
    error?: { message?: string }
    message?: string
  }
  const taskId = data?.task_id ?? data?.id
  if (!taskId) {
    throw new Error(
      data?.error?.message ??
        data?.message ??
        'Could not submit the upscale task. Please try again.'
    )
  }
  return taskId
}

export interface TaskListParams {
  /** Which workbench surface to list; defaults to character sheets. */
  action?: string
  /** 1-based page number. The gateway parses it from the `p` query key
   * (`common.GetPageQuery`); a `page` key is ignored and would pin every
   * request to page 1. */
  page?: number
  page_size?: number
  task_id?: string
  /** The artifact projection runs a plugin hook per successful task
   * (`controller.resolveTaskArtifacts`), so a caller that only needs a status
   * passes false. */
  with_artifacts?: boolean
}

export interface TaskPage {
  items: TaskRecord[]
  total: number
}

export async function fetchInfluencerTasks(
  params: TaskListParams = {},
  signal?: AbortSignal
): Promise<TaskPage> {
  const res = await api.get(TASK_LIST_PATH, {
    signal,
    params: {
      p: params.page ?? 1,
      page_size: params.page_size ?? 30,
      action: params.action ?? INFLUENCER_ACTION,
      task_id: params.task_id,
      with_artifacts: params.with_artifacts ?? true,
    },
  })
  const body = res.data as {
    success: boolean
    data: { items?: TaskRecord[]; total?: number }
  }
  requireServerSuccess(body as unknown as Record<string, unknown>)
  return { items: body.data?.items ?? [], total: body.data?.total ?? 0 }
}

/** Single-record read used by task polling and by the `?recreate=` deep link. */
export async function fetchTaskRecord(
  taskId: string,
  opts: { with_artifacts?: boolean; action?: string; signal?: AbortSignal } = {}
): Promise<TaskRecord | null> {
  const { items } = await fetchInfluencerTasks(
    {
      action: opts.action,
      task_id: taskId,
      page_size: 1,
      with_artifacts: opts.with_artifacts ?? false,
    },
    opts.signal
  )
  return items.find((t) => t.task_id === taskId) ?? items[0] ?? null
}

/** Enrich a confirmed terminal record once without undoing its status on read failure. */
export async function loadTaskRecord(
  taskId: string,
  action?: string
): Promise<TaskRecord | null> {
  const record = await fetchTaskRecord(taskId, { action })
  if (!record || record.task_id !== taskId) return null
  if (!isTerminalStatus(record.status)) return record
  try {
    const settled = await fetchTaskRecord(taskId, {
      action,
      with_artifacts: true,
    })
    return settled?.task_id === taskId && settled.status === record.status
      ? settled
      : record
  } catch {
    return record
  }
}

/** Mirrors the gateway's default file retention, used only when a response omits `expires_at`. */
export const DEFAULT_UPLOAD_RETENTION_MS = 72 * 60 * 60 * 1000

export interface UploadedReference {
  url: string
  /** Epoch milliseconds after which the gateway may delete the stored file. */
  expiresAt: number
}

export type UploadProgress = (loaded: number, total: number) => void

function putWithProgress(
  url: string,
  file: File,
  headers: Headers,
  signal: AbortSignal | undefined,
  onProgress: UploadProgress
): Promise<void> {
  return new Promise((resolve, reject) => {
    if (typeof XMLHttpRequest === 'undefined') {
      reject(new Error('Upload progress is unavailable'))
      return
    }
    const request = new XMLHttpRequest()
    const abort = () => request.abort()
    const cleanup = () => signal?.removeEventListener('abort', abort)
    request.open('PUT', url, true)
    request.withCredentials = false
    headers.forEach((value, name) => request.setRequestHeader(name, value))
    request.upload.addEventListener('progress', (event) => {
      if (event.lengthComputable) onProgress(event.loaded, event.total)
    })
    request.addEventListener(
      'load',
      () => {
        cleanup()
        if (request.status >= 200 && request.status < 300) {
          resolve()
        } else {
          reject(
            new Error(
              i18next.t('File upload failed ({{status}}). Please try again.', {
                status: request.status,
              })
            )
          )
        }
      },
      { once: true }
    )
    request.addEventListener(
      'error',
      () => {
        cleanup()
        reject(new Error('File upload failed. Please try again.'))
      },
      { once: true }
    )
    request.addEventListener(
      'abort',
      () => {
        cleanup()
        reject(new DOMException('Cancelled', 'AbortError'))
      },
      { once: true }
    )
    signal?.addEventListener('abort', abort, { once: true })
    request.send(file)
  })
}

interface UploadTicket {
  file_id: string
  upload_url: string
  upload_method: string
  upload_headers: Record<string, string>
}

export async function uploadReferenceAsset(
  file: File,
  signal?: AbortSignal,
  options?: {
    purpose: 'influencer_reference_video'
    videoMetadata: import('./lib/browser-video-metadata').BrowserVideoMetadata
  },
  onProgress?: UploadProgress
): Promise<UploadedReference> {
  if (signal?.aborted) throw new DOMException('Cancelled', 'AbortError')
  const extension = file.name.split('.').pop()?.toLowerCase() ?? ''
  const extensionMimeMap: Record<string, string> = {
    mp4: 'video/mp4',
    mov: 'video/quicktime',
    mkv: 'video/x-matroska',
    avi: 'video/x-msvideo',
    ts: 'video/mp2t',
    flv: 'video/x-flv',
    wmv: 'video/x-ms-wmv',
    m4v: 'video/x-m4v',
    png: 'image/png',
    jpg: 'image/jpeg',
    jpeg: 'image/jpeg',
    webp: 'image/webp',
    bmp: 'image/bmp',
  }
  const fallbackMime = extensionMimeMap[extension] ?? ''
  let videoMime = { mp4: 'video/mp4', mov: 'video/quicktime' }[
    extension as 'mp4' | 'mov'
  ]
  if (options) {
    videoMime =
      options.videoMetadata.container === 'mov'
        ? 'video/quicktime'
        : 'video/mp4'
  }
  // OSes can map .ts to text/vnd.trolltech.linguist; prefer the known video/* MIME over a non-video file.type.
  const resolvedMimeType =
    videoMime ||
    (fallbackMime.startsWith('video/') && !file.type.startsWith('video/')
      ? fallbackMime
      : file.type) ||
    fallbackMime ||
    'application/octet-stream'
  let ticket: UploadTicket | undefined
  let response: { data: unknown } | undefined
  try {
    const issued = await api.post(
      '/api/v1/files/upload/presign',
      {
        file_name: file.name,
        mime_type: resolvedMimeType,
        file_size: file.size,
        ...(options
          ? { purpose: options.purpose, video_metadata: options.videoMetadata }
          : {}),
      },
      { signal }
    )
    const envelope = issued.data as {
      success?: boolean
      msg?: string
      data?: UploadTicket
    }
    if (envelope.success === false) {
      throw createServerError(envelope, envelope.msg)
    }
    ticket = envelope.data
    if (
      !ticket?.file_id ||
      !ticket.upload_url ||
      ticket.upload_method !== 'PUT'
    ) {
      throw new Error(
        'The upload session is invalid. Please refresh and try again.'
      )
    }
  } catch (error: unknown) {
    const status = (error as { response?: { status?: number } })?.response
      ?.status
    if (status !== 501) throw error
    const form = new FormData()
    if (options && file.type !== videoMime) {
      form.append('file', new Blob([file], { type: videoMime }), file.name)
    } else {
      form.append('file', file)
    }
    if (options) {
      form.append('purpose', options.purpose)
      form.append('video_metadata', JSON.stringify(options.videoMetadata))
    }
    const multipartOptions = onProgress
      ? {
          signal,
          onUploadProgress: (event: { loaded: number; total?: number }) =>
            onProgress(event.loaded, event.total ?? file.size),
        }
      : { signal }
    response = await api.post(UPLOAD_PATH, form, multipartOptions)
  }
  if (ticket) {
    const destination = new URL(ticket.upload_url)
    if (
      destination.protocol !== 'https:' ||
      destination.username ||
      destination.password ||
      !destination.hostname.endsWith('.r2.cloudflarestorage.com')
    ) {
      throw new Error(
        'The upload session is invalid. Please refresh and try again.'
      )
    }
    const headers = new Headers()
    for (const [name, value] of Object.entries(ticket.upload_headers ?? {})) {
      if (['host', 'content-length'].includes(name.toLowerCase())) continue
      if (['authorization', 'cookie'].includes(name.toLowerCase())) {
        throw new Error(
          'The upload session is invalid. Please refresh and try again.'
        )
      }
      headers.set(name, value)
    }
    // XHR is the only browser API that reports PUT progress. Keep the simpler
    // fetch path for small files, where a percentage would flash and vanish.
    if (
      onProgress &&
      file.size >= 1024 * 1024 &&
      typeof XMLHttpRequest !== 'undefined'
    ) {
      await putWithProgress(
        ticket.upload_url,
        file,
        headers,
        signal,
        onProgress
      )
    } else {
      const uploaded = await fetch(ticket.upload_url, {
        method: 'PUT',
        body: file,
        headers,
        credentials: 'omit',
        redirect: 'error',
        signal,
      })
      if (!uploaded.ok) {
        throw new Error(
          i18next.t('File upload failed ({{status}}). Please try again.', {
            status: uploaded.status,
          })
        )
      }
    }
    response = await api.post(
      '/api/v1/files/upload/confirm',
      {
        file_id: ticket.file_id,
        file_size: file.size,
      },
      { signal }
    )
  }
  if (!response) {
    throw new Error('The upload returned no response. Please try again.')
  }
  const body = response.data as {
    success?: boolean
    data?: { file_url?: string; expires_at?: string }
    msg?: string
  }
  if (body.success === false) {
    throw createServerError(body, body.msg)
  }
  const url = body.data?.file_url
  if (!url) {
    throw new Error('The upload returned no file URL. Please try again.')
  }
  const expiresAt = Date.parse(body.data?.expires_at ?? '')
  return {
    url,
    expiresAt: Number.isFinite(expiresAt)
      ? expiresAt
      : Date.now() + DEFAULT_UPLOAD_RETENTION_MS,
  }
}

/** The characters published into the inspiration library by an administrator. */
export async function fetchPublishedPresets(): Promise<PublishedPresetRow[]> {
  const res = await api.get(PRESETS_PATH)
  const body = res.data as {
    success: boolean
    data?: { items?: PublishedPresetRow[] }
  }
  requireServerSuccess(body as unknown as Record<string, unknown>)
  return body.data?.items ?? []
}

export interface PublishPresetInput {
  /** The finished history record being published. */
  taskId: string
  name: string
  /** The character render, uploaded as bytes so the gateway can persist it. */
  preview: Blob
  /** The multi-view board, when the character has one. */
  sheet?: Blob
}

/**
 * Publishes one of the caller's finished characters. The tier, option
 * selection, brief and seed are read from the task server-side, so the request
 * carries only the artwork and the display name.
 */
export interface StylingSubmitBody {
  model: string
  group?: string
  subject_images: string[]
  subject_pins?: (ReferenceTemplatePin | null)[]
  references?: StylingReferenceMeta[]
  selection?: Selection
  view_mode?: StylingViewModeId
  framing?: string
  aspect_ratio: StylingAspectRatio
  user_prompt?: string
}

export async function submitStyling(body: StylingSubmitBody): Promise<string> {
  const publicGroup = normalizePublicRequestGroup(body.group)
  const headers: Record<string, string> = {}
  if (publicGroup) {
    headers['X-Omnimux-Group'] = publicGroup
  }
  // The editor retains preview URLs. Only the gateway should choose the
  // current delivery URL for a pinned revision, including on a saved retry.
  const references = body.references?.map((ref) => {
    if (!ref.template_id || !ref.revision) return ref
    const { slot, template_id, revision, variant, title } = ref
    return { slot, template_id, revision, variant, title }
  })
  const payload: Record<string, unknown> = {
    ...body,
    references,
  }
  if (publicGroup) {
    payload.group = publicGroup
  } else {
    delete payload.group
  }
  const res = await api.post(STYLING_PATH, payload, {
    headers,
    skipErrorHandler: true,
  } as Record<string, unknown>)
  const data = res.data as {
    task_id?: string
    id?: string
    error?: { message?: string }
    message?: string
  }
  const taskId = data?.task_id ?? data?.id
  if (!taskId) {
    throw new Error(
      data?.error?.message ??
        data?.message ??
        'Could not submit styling generation. Please try again.'
    )
  }
  return taskId
}

export async function publishInfluencerPreset(
  input: PublishPresetInput
): Promise<PublishedPresetRow> {
  const form = new FormData()
  form.append('task_id', input.taskId)
  form.append('name', input.name)
  form.append('preview', input.preview)
  if (input.sheet) form.append('sheet', input.sheet)
  const res = await api.post(PRESETS_PATH, form, {
    skipErrorHandler: true,
  } as Record<string, unknown>)
  const body = res.data as {
    success?: boolean
    data?: PublishedPresetRow
    message?: string
    msg?: string
  }
  if (!body?.success || !body.data) {
    throw createServerError(body, 'Request failed')
  }
  return body.data
}

export async function deletePublishedPreset(id: string): Promise<void> {
  const res = await api.delete(`${PRESETS_PATH}/${id}`, {
    skipErrorHandler: true,
  } as Record<string, unknown>)
  requireServerSuccess(res.data as Record<string, unknown>)
}

const RESEARCH_VIDEO_PATH = '/api/research/v1/video'
const RESEARCH_MEDIA_PREFIX = '/api/research/v1/media?'
const RESEARCH_EXTRACT_TIMEOUT_MS = 60_000
const RESEARCH_DOWNLOAD_TOTAL_TIMEOUT_MS = 60_000
const RESEARCH_DOWNLOAD_IDLE_TIMEOUT_MS = 30_000
const RESEARCH_VIDEO_TRAILING_PUNCT = /[.,!?;:)'"\]】）》》，。！？；、]+$/g

export interface ResearchVideoExtractResult {
  platform: string
  id: string
  url: string
  title: string
  duration_sec?: number | null
  file_size_bytes?: number | null
  stream_url: string
  download_url?: string
  expires_at?: string
  import_id?: string
}

export class ResearchVideoExtractError extends Error {
  readonly code: string
  readonly httpStatus?: number
  readonly retryable?: boolean

  constructor(
    code: string,
    message = '',
    httpStatus?: number,
    retryable?: boolean
  ) {
    super(message || code || 'upstream_unavailable')
    this.name = 'ResearchVideoExtractError'
    this.code = code || 'upstream_unavailable'
    this.httpStatus = httpStatus
    this.retryable = retryable
  }
}

export function extractFirstHttpUrl(raw: string): string {
  const trimmed = raw.trim()
  if (!trimmed) return ''
  const match = trimmed.match(/https?:\/\/[A-Za-z0-9\-._~:/?#[\]@!$&'()*+,;=%]+/i)
  if (!match) return ''
  const candidate = match[0].replace(RESEARCH_VIDEO_TRAILING_PUNCT, '')
  try {
    const parsed = new URL(candidate)
    if (
      (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') ||
      !parsed.hostname
    ) {
      return ''
    }
    return candidate
  } catch {
    return ''
  }
}

export function researchExtractErrorKey(
  error: ResearchVideoExtractError
): string {
  if (error.code === 'unauthorized') {
    return 'Login flow expired. Please sign in again.'
  }
  if (error.code === 'insufficient_balance') {
    return 'Insufficient balance. Please top up credits and try again.'
  }
  if (error.code === 'unsupported_platform') {
    return 'Unsupported video link. Paste a link from a supported platform or upload a local video.'
  }
  if (error.code === 'invalid_request') {
    if (/photo/i.test(error.message)) {
      return 'Photo posts are not supported. Paste a video link instead.'
    }
    return 'Could not recognize a valid video link. Check the link and try again.'
  }
  if (error.code === 'rate_limited') {
    return 'Too many requests. Please wait a moment and try again.'
  }
  if (error.code === 'file_too_large') {
    return 'Video file exceeds 200 MB limit.'
  }
  return 'Could not extract this video. Please check the link or upload a local file.'
}

type ResearchEnvelope<T> = {
  success?: boolean
  code?: string
  message?: string
  retryable?: boolean
  data?: T
}

function isAbortLikeError(error: unknown): boolean {
  if (isCancel(error)) return true
  const value = error as { name?: string; code?: string } | null
  return (
    value?.name === 'AbortError' ||
    value?.name === 'CanceledError' ||
    value?.code === 'ERR_CANCELED'
  )
}

export async function extractResearchVideo(
  url: string,
  signal?: AbortSignal
): Promise<ResearchVideoExtractResult> {
  let envelope: ResearchEnvelope<ResearchVideoExtractResult> | undefined
  let status: number | undefined
  try {
    const response = await api.post<ResearchEnvelope<ResearchVideoExtractResult>>(
      RESEARCH_VIDEO_PATH,
      { url, quality: 'highest' },
      {
        skipErrorHandler: true,
        signal,
        timeout: RESEARCH_EXTRACT_TIMEOUT_MS,
        headers: { 'X-Client-Surface': 'web' },
      } as ApiRequestConfig
    )
    status = response.status
    envelope = response.data
  } catch (error) {
    if (isAbortLikeError(error)) throw error
    const err = error as {
      response?: {
        status?: number
        data?: ResearchEnvelope<ResearchVideoExtractResult>
      }
    }
    status = err.response?.status
    envelope = err.response?.data
    if (status === 401) {
      throw new ResearchVideoExtractError(
        'unauthorized',
        envelope?.message || '',
        401
      )
    }
    if (!envelope) {
      throw new ResearchVideoExtractError('upstream_unavailable', '', status)
    }
  }
  if (envelope?.success && envelope.data?.stream_url) {
    return envelope.data
  }
  throw new ResearchVideoExtractError(
    status === 401 ? 'unauthorized' : envelope?.code || 'upstream_unavailable',
    envelope?.message || '',
    status,
    envelope?.retryable
  )
}

function normalizeDownloadedFileName(rawName: string, ext: '.mp4' | '.mov'): string {
  const cleaned = rawName
    .trim()
    .replaceAll(/[^A-Za-z0-9._-]+/g, '-')
    .replaceAll(/^[._-]+|[._-]+$/g, '')
    .slice(0, 64)
  const base = cleaned.replace(/\.(mp4|mov)$/i, '') || 'reference-video'
  return `${base}${ext}`
}

export async function downloadResearchVideoFile(options: {
  streamUrl: string
  fileName: string
  maxBytes: number
  signal?: AbortSignal
  timeoutMs?: number
  idleTimeoutMs?: number
  onProgress?: (loaded: number, total: number) => void
}): Promise<File> {
  if (!options.streamUrl.startsWith(RESEARCH_MEDIA_PREFIX)) {
    throw new ResearchVideoExtractError(
      'upstream_unavailable',
      'invalid media proxy path'
    )
  }
  const totalTimeoutMs =
    options.timeoutMs ?? RESEARCH_DOWNLOAD_TOTAL_TIMEOUT_MS
  const idleTimeoutMs =
    options.idleTimeoutMs ?? RESEARCH_DOWNLOAD_IDLE_TIMEOUT_MS
  const controller = new AbortController()
  let timedOut = false
  const onExternalAbort = () => controller.abort()
  if (options.signal?.aborted) {
    controller.abort()
  } else {
    options.signal?.addEventListener('abort', onExternalAbort, { once: true })
  }
  const totalTimer = setTimeout(() => {
    timedOut = true
    controller.abort()
  }, totalTimeoutMs)
  let idleTimer: ReturnType<typeof setTimeout> | undefined
  const resetIdleTimer = () => {
    if (idleTimer) clearTimeout(idleTimer)
    idleTimer = setTimeout(() => {
      timedOut = true
      controller.abort()
    }, idleTimeoutMs)
  }
  const cleanupTimers = () => {
    clearTimeout(totalTimer)
    if (idleTimer) {
      clearTimeout(idleTimer)
      idleTimer = undefined
    }
    options.signal?.removeEventListener('abort', onExternalAbort)
  }
  const throwIfTimedOut = (error: unknown): never => {
    if (timedOut && !options.signal?.aborted) {
      throw new ResearchVideoExtractError(
        'upstream_unavailable',
        'download timeout',
        undefined,
        true
      )
    }
    throw error
  }

  try {
    resetIdleTimer()
    let response: Response
    try {
      response = await fetch(options.streamUrl, {
        method: 'GET',
        credentials: 'same-origin',
        redirect: 'error',
        signal: controller.signal,
      })
    } catch (error) {
      return throwIfTimedOut(error)
    }
    if (!response.ok) {
      if (response.status === 413) {
        throw new ResearchVideoExtractError('file_too_large', '', 413)
      }
      if (response.status === 429) {
        throw new ResearchVideoExtractError('rate_limited', '', 429, true)
      }
      if (response.status === 401) {
        throw new ResearchVideoExtractError('unauthorized', '', 401)
      }
      throw new ResearchVideoExtractError(
        'upstream_unavailable',
        '',
        response.status
      )
    }
    const contentTypeHeader = (
      response.headers.get('content-type') || ''
    )
      .trim()
      .toLowerCase()
    if (contentTypeHeader && !contentTypeHeader.startsWith('video/')) {
      throw new ResearchVideoExtractError(
        'upstream_unavailable',
        'invalid video content type',
        response.status
      )
    }
    const isQuickTime = contentTypeHeader.startsWith('video/quicktime')
    const mime = isQuickTime ? 'video/quicktime' : 'video/mp4'
    const ext = isQuickTime ? '.mov' : '.mp4'
    const safeName = normalizeDownloadedFileName(options.fileName, ext)

    const contentLengthHeader = Number(response.headers.get('content-length'))
    const total =
      Number.isFinite(contentLengthHeader) && contentLengthHeader > 0
        ? contentLengthHeader
        : 0
    if (total > options.maxBytes) {
      throw new ResearchVideoExtractError('file_too_large', '', 413)
    }

    const reader = response.body?.getReader?.()
    if (!reader) {
      let blob: Blob
      try {
        resetIdleTimer()
        blob = await response.blob()
      } catch (error) {
        return throwIfTimedOut(error)
      }
      if (blob.size > options.maxBytes) {
        throw new ResearchVideoExtractError('file_too_large', '', 413)
      }
      options.onProgress?.(blob.size, total || blob.size)
      return new File([blob], safeName, { type: mime })
    }

    const chunks: Uint8Array<ArrayBuffer>[] = []
    let loaded = 0
    try {
      for (;;) {
        resetIdleTimer()
        let chunk: ReadableStreamReadResult<Uint8Array>
        try {
          chunk = await reader.read()
        } catch (error) {
          return throwIfTimedOut(error)
        }
        if (chunk.done) break
        if (!chunk.value) continue
        loaded += chunk.value.byteLength
        if (loaded > options.maxBytes) {
          await reader.cancel().catch(() => undefined)
          throw new ResearchVideoExtractError('file_too_large', '', 413)
        }
        chunks.push(new Uint8Array(chunk.value))
        options.onProgress?.(loaded, total)
      }
    } finally {
      reader.releaseLock?.()
    }
    return new File(chunks, safeName, { type: mime })
  } finally {
    cleanupTimers()
  }
}

export interface ExploreFeedCategory {
  id: string
  label: string
}

export interface ExploreFeedResponse {
  version: string
  categories: ExploreFeedCategory[]
  items: import('./types').MotionExplorePreset[]
  next_cursor: string | null
  has_more: boolean
}

export interface ExploreCatalogResponse {
  version: string
  presets: import('./types').MotionExplorePreset[]
  community: import('./types').MotionExplorePreset[]
}

/** Fetches paginated cloud video templates from the live explore feed. */
export async function fetchExploreFeed(
  params: { category?: string; cursor?: string; pageSize?: number } = {},
  signal?: AbortSignal
): Promise<ExploreFeedResponse> {
  const query: Record<string, string | number> = {
    surface: 'web',
    page_size: params.pageSize ?? 24,
  }
  if (params.category) query.category = params.category
  if (params.cursor) query.cursor = params.cursor
  const res = await api.get<{
    success: boolean
    data?: ExploreFeedResponse
  }>('/api/influencer/v1/explore/feed', {
    params: query,
    signal,
    skipAuthRefresh: true,
    skipErrorHandler: true,
    disableDuplicate: true,
  })
  const data = requireServerSuccess(res.data)?.data
  if (!data) {
    throw new Error('Explore feed response is incomplete')
  }
  return {
    version: data.version ?? '',
    categories: Array.isArray(data.categories) ? data.categories : [],
    items: Array.isArray(data.items) ? data.items : [],
    next_cursor: data.next_cursor ?? null,
    has_more: Boolean(data.has_more),
  }
}

/** Fetches the official web explore preset catalog. */
export async function fetchExploreCatalog(
  signal?: AbortSignal
): Promise<ExploreCatalogResponse> {
  const res = await api.get<{
    success: boolean
    data?: ExploreCatalogResponse
  }>('/api/influencer/explore', {
    params: { surface: 'web' },
    signal,
    skipAuthRefresh: true,
    skipErrorHandler: true,
    disableDuplicate: true,
  })
  const data = requireServerSuccess(res.data)?.data
  if (!data) {
    throw new Error('Explore catalog response is incomplete')
  }
  return {
    version: data.version ?? '',
    presets: Array.isArray(data.presets) ? data.presets : [],
    community: Array.isArray(data.community) ? data.community : [],
  }
}

interface RawMotionStyleItem {
  id: string
  name: string
  summary?: string
  mode?: string
  prompt: string
  preview_image_url?: string
  preview_video_url?: string
}

/** Fetches live motion visual styles from the gateway, mapping to workbench DTOs. */
export async function fetchMotionVisualStyles(
  signal?: AbortSignal
): Promise<import('./types').MotionVisualStyle[]> {
  const res = await api.get<{
    success: boolean
    data?: { motion_styles?: RawMotionStyleItem[] }
  }>('/api/influencer/styles', {
    params: { kind: 'motion' },
    signal,
    skipAuthRefresh: true,
    skipErrorHandler: true,
  })
  const data = requireServerSuccess(res.data)?.data
  const rawList = Array.isArray(data?.motion_styles) ? data.motion_styles : []
  return rawList.map((item) => ({
    id: item.id,
    nameKey: item.name,
    summaryKey: item.summary ?? '',
    prompt: item.prompt,
    mode: 'motion' as const,
    previewImageUrl: item.preview_image_url ?? '',
    previewVideoUrl: item.preview_video_url ?? '',
  }))
}

/** Fetches dynamic 8-card styling quick-pick recommendations for the given surface. */
export async function fetchStylingQuickPicks(
  surface = 'web',
  signal?: AbortSignal
): Promise<import('./types').StylingQuickPicksResponse> {
  const res = await api.get<{
    success: boolean
    data?: import('./types').StylingQuickPicksResponse
  }>('/api/influencer/styling/quick-picks', {
    params: { surface },
    signal,
    skipAuthRefresh: true,
    skipErrorHandler: true,
  })
  const data = requireServerSuccess(res.data)?.data
  return {
    catalog_version: data?.catalog_version ?? '',
    limit: data?.limit ?? 8,
    slots: data?.slots ?? {},
  }
}
