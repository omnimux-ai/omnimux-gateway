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
import { useQuery } from '@tanstack/react-query'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { fetchUpscaleOptions, type UpscaleSubmitBody } from '../api'
import { toastInfluencerError } from '../lib/error-copy'
import {
  isVideoTask,
  parseUpscaleMeta,
  taskAbsoluteImageUrl,
  taskImageUrl,
  taskVideoUrl,
} from '../lib/history'
import { taskTitle } from '../lib/reference-candidates'
import type {
  MotionCharacterSource,
  TaskRecord,
  UpscaleImageModelOption,
  UpscaleMediaType,
  UpscaleOptionsPayload,
  UpscaleVideoModelOption,
} from '../types'
import { useCharacterUploads } from './use-character-uploads'
import { useUploadLibrary } from './use-upload-library'

const TEN_MIB = 10 * 1024 * 1024
const VOLC_VIDEO_MAX_BYTES = 200 * 1024 * 1024
const VOLC_VIDEO_MAX_SECONDS = 600
const VIDEO_CONTAINERS = ['mp4', 'mov', 'mkv', 'avi', 'ts', 'flv', 'wmv', 'm4v']

export const DEFAULT_UPSCALE_OPTIONS: UpscaleOptionsPayload = {
  availability: {
    image_upscale: true,
    video_upscale: true,
  },
  upscale: {
    image: {
      default_model: 'volc-image-upscale',
      models: [
        {
          id: 'volc-image-upscale',
          available: true,
          max_images: 1,
          scale_factor: 2,
          min_width: 50,
          max_width: 2128,
          min_height: 50,
          max_height: 4064,
          max_bytes: 5 * 1024 * 1024,
          formats: ['jpeg', 'png', 'bmp'],
        },
        {
          id: 'nano-banana-3',
          available: true,
          max_images: 14,
          resolutions: ['2K', '4K', '8K'],
          default_resolution: '2K',
          output_formats: ['png', 'jpeg'],
          max_bytes: TEN_MIB,
          formats: ['png', 'jpg', 'jpeg', 'webp'],
        },
      ],
    },
    video: {
      default_model: 'volc-video-upscale-gen',
      max_input_bytes: VOLC_VIDEO_MAX_BYTES,
      max_input_seconds: VOLC_VIDEO_MAX_SECONDS,
      containers: VIDEO_CONTAINERS,
      models: [
        {
          id: 'volc-video-upscale-gen',
          available: true,
          resolutions: ['720p', '1080p', '2k', '4k'],
          default_resolution: '720p',
          supports_resolution_limit: false,
          fps_min: 15,
          fps_max: 120,
          bitrate_levels: ['low', 'medium', 'high'],
          bitrate_min_kbps: 10,
          bitrate_max_kbps: 150000,
          require_sdr: true,
          min_short_edge: 360,
          max_short_edge: 1080,
          min_long_edge: 360,
          max_long_edge: 1920,
        },
        {
          id: 'volc-video-upscale-standard',
          available: true,
          resolutions: [
            '240p',
            '360p',
            '480p',
            '540p',
            '720p',
            '1080p',
            '2k',
            '4k',
          ],
          supports_resolution_limit: true,
          resolution_limit_min: 128,
          resolution_limit_max: 2160,
          fps_min: 15,
          fps_max: 120,
          bitrate_levels: ['low', 'medium', 'high'],
          bitrate_min_kbps: 10,
          bitrate_max_kbps: 150000,
          scenes: ['common', 'ugc', 'short_series', 'aigc', 'old_film'],
          enhance_styles: ['hd', 'natural'],
          require_sdr: false,
          min_short_edge: 360,
          max_short_edge: 1440,
          min_long_edge: 360,
          max_long_edge: 2560,
        },
        {
          id: 'volc-video-upscale-fast',
          available: true,
          resolutions: [
            '240p',
            '360p',
            '480p',
            '540p',
            '720p',
            '1080p',
            '2k',
            '4k',
          ],
          supports_resolution_limit: true,
          resolution_limit_min: 128,
          resolution_limit_max: 2160,
          fps_min: 15,
          fps_max: 120,
          bitrate_levels: ['low', 'medium', 'high'],
          bitrate_min_kbps: 10,
          bitrate_max_kbps: 150000,
          require_sdr: false,
          min_short_edge: 360,
          max_short_edge: 1440,
          min_long_edge: 360,
          max_long_edge: 2560,
        },
      ],
    },
  },
}

const UNAVAILABLE_UPSCALE_OPTIONS: UpscaleOptionsPayload = {
  availability: {
    image_upscale: false,
    video_upscale: false,
  },
  upscale: {
    image: {
      default_model: DEFAULT_UPSCALE_OPTIONS.upscale.image.default_model,
      models: DEFAULT_UPSCALE_OPTIONS.upscale.image.models.map((item) => ({
        ...item,
        available: false,
      })),
    },
    video: {
      ...DEFAULT_UPSCALE_OPTIONS.upscale.video,
      models: DEFAULT_UPSCALE_OPTIONS.upscale.video.models.map((item) => ({
        ...item,
        available: false,
      })),
    },
  },
}

export interface UpscaleSourceTask {
  taskId: string
  previewUrl: string
  label: string
}

export type UpscaleVideoSource =
  | {
      kind: 'upload'
      url: string
      fileName: string
      durationSec?: number
      width?: number
      height?: number
    }
  | {
      kind: 'history'
      taskId: string
      previewUrl: string
      label: string
    }

export type UpscaleSubmitValidation =
  | { ok: true; body: UpscaleSubmitBody }
  | { ok: false; message: string }

function fileExtension(name: string): string {
  const dot = name.lastIndexOf('.')
  if (dot < 0) return ''
  return name.slice(dot + 1).toLowerCase()
}

function allowedImageFormatsForModel(model: UpscaleImageModelOption): string[] {
  if (model.formats?.length) {
    return model.formats.map((item) => item.toLowerCase())
  }
  return model.id === 'volc-image-upscale'
    ? ['jpeg', 'jpg', 'png', 'bmp']
    : ['png', 'jpg', 'jpeg', 'webp']
}

function normalizeImageExtension(ext: string, mime: string): string {
  if (ext === 'jpg' || ext === 'jpeg' || mime === 'image/jpeg') return 'jpeg'
  if (ext === 'png' || mime === 'image/png') return 'png'
  if (ext === 'webp' || mime === 'image/webp') return 'webp'
  if (ext === 'bmp' || mime === 'image/bmp') return 'bmp'
  return ext
}

export function imageUpscaleAccept(modelId: string): string {
  return modelId === 'volc-image-upscale'
    ? 'image/png,image/jpeg,image/bmp,.png,.jpg,.jpeg,.bmp'
    : 'image/png,image/jpeg,image/webp,.png,.jpg,.jpeg,.webp'
}

export function videoUpscaleAccept(containers: readonly string[]): string {
  return containers
    .map((ext) => `.${ext.replace(/^\./, '').toLowerCase()}`)
    .join(',')
}

interface BrowserUpscaleVideoMeta {
  durationSec: number | null
  width?: number
  height?: number
}

function readBrowserVideoMetadata(
  file: File
): Promise<BrowserUpscaleVideoMeta> {
  if (
    typeof document === 'undefined' ||
    typeof URL === 'undefined' ||
    typeof URL.createObjectURL !== 'function'
  ) {
    return Promise.resolve({ durationSec: null })
  }
  return new Promise((resolve) => {
    const video = document.createElement('video')
    const url = URL.createObjectURL(file)
    let settled = false
    const finish = (value: BrowserUpscaleVideoMeta) => {
      if (settled) return
      settled = true
      clearTimeout(timer)
      video.removeAttribute('src')
      URL.revokeObjectURL(url)
      resolve(value)
    }
    const timer = setTimeout(() => finish({ durationSec: null }), 2500)
    video.preload = 'metadata'
    video.addEventListener(
      'loadedmetadata',
      () => {
        const duration =
          Number.isFinite(video.duration) && video.duration > 0
            ? video.duration
            : null
        const width =
          Number.isFinite(video.videoWidth) && video.videoWidth > 0
            ? video.videoWidth
            : undefined
        const height =
          Number.isFinite(video.videoHeight) && video.videoHeight > 0
            ? video.videoHeight
            : undefined
        finish({ durationSec: duration, width, height })
      },
      { once: true }
    )
    video.addEventListener('error', () => finish({ durationSec: null }), {
      once: true,
    })
    video.src = url
  })
}

function parseFiniteInt(raw: string): number | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  if (!/^-?\d+$/.test(trimmed)) return Number.NaN
  return Number.parseInt(trimmed, 10)
}

function parseFiniteNumber(raw: string): number | null {
  const trimmed = raw.trim()
  if (!trimmed) return null
  const num = Number(trimmed)
  return Number.isFinite(num) ? num : Number.NaN
}

function firstAvailableModelId<T extends { id: string; available: boolean }>(
  models: readonly T[],
  preferredId: string
): string {
  const preferred = models.find((item) => item.id === preferredId)
  if (preferred?.available) return preferred.id
  const firstAvailable = models.find((item) => item.available)
  return firstAvailable?.id ?? preferred?.id ?? models[0]?.id ?? preferredId
}

export interface UseUpscaleOptions {
  isGuest: boolean
  authUserId: number | undefined
  enabled?: boolean
}

/**
 * Manages `/influencer` Upscale workbench state, capability sync, file
 * validation, mutual exclusions, and submission payload assembly.
 */
export function useUpscale({
  isGuest,
  authUserId,
  enabled = true,
}: UseUpscaleOptions) {
  const { t } = useTranslation()
  const uploadLibrary = useUploadLibrary()

  const optionsQuery = useQuery({
    queryKey: ['influencer', 'upscale-options', authUserId],
    queryFn: fetchUpscaleOptions,
    enabled: enabled && !isGuest,
    staleTime: 60_000,
    retry: 1,
    meta: { errorToast: false, fullPageError: false },
  })

  const options = useMemo<UpscaleOptionsPayload>(() => {
    if (isGuest) return DEFAULT_UPSCALE_OPTIONS
    if (optionsQuery.data) return optionsQuery.data
    return UNAVAILABLE_UPSCALE_OPTIONS
  }, [isGuest, optionsQuery.data])

  const optionsPending =
    !isGuest && optionsQuery.isPending && !optionsQuery.data
  const optionsRetrying = !isGuest && optionsQuery.isFetching && !optionsPending
  const optionsError = !isGuest && optionsQuery.isError && !optionsQuery.data
  const retryOptions = useCallback(() => {
    void optionsQuery.refetch()
  }, [optionsQuery])

  const [mediaType, setMediaTypeState] = useState<UpscaleMediaType>('image')
  const [imageModelId, setImageModelIdState] = useState<string>(
    DEFAULT_UPSCALE_OPTIONS.upscale.image.default_model
  )
  const [videoModelId, setVideoModelIdState] = useState<string>(
    DEFAULT_UPSCALE_OPTIONS.upscale.video.default_model
  )

  const [imageSourceTask, setImageSourceTask] =
    useState<UpscaleSourceTask | null>(null)
  const [imageItems, setImageItems] = useState<MotionCharacterSource[]>([])
  const [videoSource, setVideoSource] = useState<UpscaleVideoSource | null>(
    null
  )

  const [imageResolution, setImageResolution] = useState<string>('2K')
  const [outputFormat, setOutputFormat] = useState<string>('png')

  const [videoResolution, setVideoResolutionState] = useState<string>('720p')
  const [resolutionLimit, setResolutionLimitState] = useState<string>('')
  const [fps, setFps] = useState<string>('')
  const [bitrateLevel, setBitrateLevel] = useState<string>('')
  const [bitrate, setBitrate] = useState<string>('')
  const [scene, setScene] = useState<string>('')
  const [enhanceStyle, setEnhanceStyle] = useState<string>('')

  const [imagePickerOpen, setImagePickerOpen] = useState(false)
  const [videoPickerOpen, setVideoPickerOpen] = useState(false)
  const [videoUploading, setVideoUploading] = useState(false)
  const [videoUploadProgress, setVideoUploadProgress] = useState<
    number | undefined
  >(undefined)
  const videoAbortRef = useRef<AbortController | null>(null)
  const syncedDefaultsRef = useRef<string | null>(null)

  const imageModels = options.upscale.image.models
  const videoModels = options.upscale.video.models
  const imageModelIdRef = useRef(imageModelId)
  imageModelIdRef.current = imageModelId
  const videoModelIdRef = useRef(videoModelId)
  videoModelIdRef.current = videoModelId

  const syncVideoModelFields = useCallback(
    (target: UpscaleVideoModelOption | undefined) => {
      if (!target) return
      if (!target.supports_resolution_limit) {
        setResolutionLimitState('')
      }
      if (!target.scenes?.length) {
        setScene('')
      }
      if (!target.enhance_styles?.length) {
        setEnhanceStyle('')
      }
      setVideoResolutionState((prev) => {
        if (!prev) {
          return target.supports_resolution_limit
            ? ''
            : (target.default_resolution ?? target.resolutions[0] ?? '720p')
        }
        return target.resolutions.includes(prev)
          ? prev
          : (target.default_resolution ?? target.resolutions[0] ?? '720p')
      })
    },
    []
  )

  useEffect(() => {
    if (isGuest || !optionsQuery.data) return
    const syncKey = `${authUserId ?? 'anon'}:${optionsQuery.dataUpdatedAt}`
    if (syncedDefaultsRef.current === syncKey) return
    syncedDefaultsRef.current = syncKey
    const freshImageModels = optionsQuery.data.upscale.image.models
    const currentImage = freshImageModels.find(
      (item) => item.id === imageModelIdRef.current
    )
    const nextImageId = currentImage?.available
      ? imageModelIdRef.current
      : firstAvailableModelId(
          freshImageModels,
          optionsQuery.data.upscale.image.default_model
        )
    if (nextImageId !== imageModelIdRef.current) {
      setImageModelIdState(nextImageId)
      const targetImage = freshImageModels.find(
        (item) => item.id === nextImageId
      )
      if (targetImage && targetImage.max_images <= 1) {
        setImageItems((prev) => (prev.length > 1 ? prev.slice(0, 1) : prev))
      }
    }

    const freshVideoModels = optionsQuery.data.upscale.video.models
    const currentVideo = freshVideoModels.find(
      (item) => item.id === videoModelIdRef.current
    )
    const nextVideoId = currentVideo?.available
      ? videoModelIdRef.current
      : firstAvailableModelId(
          freshVideoModels,
          optionsQuery.data.upscale.video.default_model
        )
    if (nextVideoId !== videoModelIdRef.current) {
      setVideoModelIdState(nextVideoId)
      syncVideoModelFields(
        freshVideoModels.find((item) => item.id === nextVideoId)
      )
    }
  }, [
    authUserId,
    isGuest,
    optionsQuery.data,
    optionsQuery.dataUpdatedAt,
    syncVideoModelFields,
  ])

  const activeImageModel = useMemo<UpscaleImageModelOption>(
    () =>
      imageModels.find((item) => item.id === imageModelId) ?? imageModels[0],
    [imageModelId, imageModels]
  )

  const activeVideoModel = useMemo<UpscaleVideoModelOption>(
    () =>
      videoModels.find((item) => item.id === videoModelId) ?? videoModels[0],
    [videoModelId, videoModels]
  )

  const maxImagesRef = useRef(activeImageModel.max_images)
  maxImagesRef.current = activeImageModel.max_images
  const imageItemsRef = useRef(imageItems)
  imageItemsRef.current = imageItems

  const imageUploader = useCharacterUploads({
    uploadImage: (file, onProgress, signal) =>
      uploadLibrary.upload(file, 'image', undefined, onProgress, signal, {
        preserveOriginal: true,
      }),
    addCharacter: (source) => {
      setImageSourceTask(null)
      setImageItems((prev) => {
        if (maxImagesRef.current <= 1) return [source]
        if (prev.some((item) => item.url === source.url)) return prev
        if (prev.length >= maxImagesRef.current) return prev
        return [...prev, source]
      })
    },
    imageLimit: () => Math.max(1, maxImagesRef.current),
    selectedCount: () =>
      maxImagesRef.current <= 1 ? 0 : imageItemsRef.current.length,
    onLimit: (allowed) => {
      toast.warning(
        t('Select up to {{count}} images at once', { count: allowed })
      )
    },
  })

  const closePickers = useCallback(() => {
    setImagePickerOpen(false)
    setVideoPickerOpen(false)
  }, [])

  const setMediaType = useCallback((next: UpscaleMediaType) => {
    setMediaTypeState(next)
    setImagePickerOpen(false)
    setVideoPickerOpen(false)
  }, [])

  const setImageModelId = useCallback(
    (nextId: string) => {
      setImageModelIdState(nextId)
      const target = imageModels.find((item) => item.id === nextId)
      if (target && target.max_images <= 1) {
        setImageItems((prev) => (prev.length > 1 ? prev.slice(0, 1) : prev))
      }
    },
    [imageModels]
  )

  const setVideoModelId = useCallback(
    (nextId: string) => {
      setVideoModelIdState(nextId)
      syncVideoModelFields(videoModels.find((item) => item.id === nextId))
    },
    [syncVideoModelFields, videoModels]
  )

  const setVideoResolution = useCallback((next: string) => {
    setVideoResolutionState(next)
    if (next) {
      setResolutionLimitState('')
    }
  }, [])

  const setResolutionLimit = useCallback(
    (next: string) => {
      setResolutionLimitState(next)
      if (next.trim() !== '') {
        setVideoResolutionState('')
      } else if (
        !videoResolution &&
        !activeVideoModel.supports_resolution_limit
      ) {
        setVideoResolutionState(activeVideoModel.default_resolution ?? '720p')
      }
    },
    [activeVideoModel, videoResolution]
  )

  const clearImages = useCallback(() => {
    setImageSourceTask(null)
    setImageItems([])
  }, [])

  const removeImageAt = useCallback((index: number) => {
    setImageSourceTask(null)
    setImageItems((prev) => prev.filter((_, idx) => idx !== index))
  }, [])

  const toggleImageSource = useCallback(
    (source: MotionCharacterSource) => {
      setImageSourceTask(null)
      setImageItems((prev) => {
        const exists = prev.some((item) => item.url === source.url)
        if (exists) {
          return prev.filter((item) => item.url !== source.url)
        }
        if (maxImagesRef.current <= 1) {
          return [source]
        }
        if (prev.length >= maxImagesRef.current) {
          toast.warning(
            t('Select up to {{count}} images at once', {
              count: maxImagesRef.current,
            })
          )
          return prev
        }
        return [...prev, source]
      })
    },
    [t]
  )

  const selectHistoryImageTask = useCallback(
    (task: TaskRecord, fallbackUrl: string) => {
      const previewUrl =
        taskImageUrl(task) || taskAbsoluteImageUrl(task) || fallbackUrl
      if (!task.task_id || !previewUrl) return
      setImageItems([])
      setImageSourceTask({
        taskId: task.task_id,
        previewUrl,
        label: taskTitle(task) || t('Character'),
      })
      setImagePickerOpen(false)
    },
    [t]
  )

  const pickImageFiles = useCallback(
    async (files: File[]) => {
      const allowedFormats = allowedImageFormatsForModel(activeImageModel)
      const maxBytes = activeImageModel.max_bytes ?? TEN_MIB
      const valid: File[] = []
      for (const file of files) {
        if (file.size <= 0) {
          toast.error(t('Selected file is empty'))
          return
        }
        if (file.size > maxBytes) {
          toast.error(
            t('Image exceeds the {{mb}} MB limit', {
              mb: Math.max(1, Math.round(maxBytes / (1024 * 1024))),
            })
          )
          return
        }
        const normalized = normalizeImageExtension(
          fileExtension(file.name),
          file.type.toLowerCase()
        )
        const acceptsNormalized =
          allowedFormats.includes(normalized) ||
          (normalized === 'jpeg' && allowedFormats.includes('jpg'))
        if (!acceptsNormalized) {
          toast.error(
            t('Unsupported image format. Choose PNG, JPEG, WEBP, or BMP.')
          )
          return
        }
        valid.push(file)
      }
      if (!valid.length) return
      const filesToUpload =
        activeImageModel.max_images <= 1 ? [valid[0]] : valid
      if (activeImageModel.max_images <= 1) {
        setImageSourceTask(null)
        setImageItems([])
      }
      await imageUploader.pickFiles(filesToUpload)
    },
    [activeImageModel, imageUploader, t]
  )

  const clearVideo = useCallback(() => {
    videoAbortRef.current?.abort()
    videoAbortRef.current = null
    setVideoUploading(false)
    setVideoUploadProgress(undefined)
    setVideoSource(null)
  }, [])

  const pickVideoFile = useCallback(
    async (file: File) => {
      if (file.size <= 0) {
        toast.error(t('Selected file is empty'))
        return
      }
      const maxBytes = options.upscale.video.max_input_bytes
      if (maxBytes > 0 && file.size > maxBytes) {
        toast.error(
          t('Video exceeds the {{mb}} MB limit', {
            mb: Math.max(1, Math.round(maxBytes / (1024 * 1024))),
          })
        )
        return
      }
      const ext = fileExtension(file.name)
      const allowedContainers = options.upscale.video.containers.map((item) =>
        item.toLowerCase()
      )
      if (!ext || !allowedContainers.includes(ext)) {
        toast.error(t('Unsupported video container'))
        return
      }
      const videoMeta = await readBrowserVideoMetadata(file)
      const durationSec = videoMeta.durationSec
      if (
        durationSec !== null &&
        options.upscale.video.max_input_seconds > 0 &&
        durationSec > options.upscale.video.max_input_seconds
      ) {
        toast.error(
          t('Video duration exceeds {{seconds}} seconds', {
            seconds: options.upscale.video.max_input_seconds,
          })
        )
        return
      }

      videoAbortRef.current?.abort()
      const controller = new AbortController()
      videoAbortRef.current = controller
      setVideoUploading(true)
      setVideoUploadProgress(0)
      try {
        const url = await uploadLibrary.upload(
          file,
          'video',
          undefined,
          (loaded, total) => {
            if (total > 0) {
              setVideoUploadProgress(Math.round((loaded / total) * 100))
            }
          },
          controller.signal
        )
        if (controller.signal.aborted) return
        setVideoSource({
          kind: 'upload',
          url,
          fileName: file.name,
          durationSec:
            durationSec !== null ? Math.round(durationSec) : undefined,
          width: videoMeta.width,
          height: videoMeta.height,
        })
        setVideoPickerOpen(false)
      } catch (error) {
        if (error instanceof DOMException && error.name === 'AbortError') {
          return
        }
        toastInfluencerError(t, error, 'Upload failed. Please try again.')
      } finally {
        if (videoAbortRef.current === controller) {
          videoAbortRef.current = null
          setVideoUploading(false)
          setVideoUploadProgress(undefined)
        }
      }
    },
    [options.upscale.video, t, uploadLibrary]
  )

  const selectUploadedVideo = useCallback(
    (source: {
      url: string
      fileName: string
      metadata?: { durationSec?: number; width?: number; height?: number }
    }) => {
      setVideoSource({
        kind: 'upload',
        url: source.url,
        fileName: source.fileName,
        durationSec: source.metadata?.durationSec,
        width: source.metadata?.width,
        height: source.metadata?.height,
      })
      setVideoPickerOpen(false)
    },
    []
  )

  const selectHistoryVideoTask = useCallback(
    (task: TaskRecord) => {
      const previewUrl = taskVideoUrl(task)
      if (!task.task_id || !previewUrl) return
      setVideoSource({
        kind: 'history',
        taskId: task.task_id,
        previewUrl,
        label: taskTitle(task) || t('Motion video'),
      })
      setVideoPickerOpen(false)
    },
    [t]
  )

  const applySourceTask = useCallback(
    (task: TaskRecord): boolean => {
      if (!task.task_id) return false
      if (isVideoTask(task)) {
        const previewUrl = taskVideoUrl(task)
        if (!previewUrl) return false
        setMediaType('video')
        setVideoSource({
          kind: 'history',
          taskId: task.task_id,
          previewUrl,
          label: taskTitle(task) || t('Motion video'),
        })
        return true
      }
      const previewUrl = taskImageUrl(task) || taskAbsoluteImageUrl(task)
      if (!previewUrl) return false
      setMediaType('image')
      setImageItems([])
      setImageSourceTask({
        taskId: task.task_id,
        previewUrl,
        label: taskTitle(task) || t('Character'),
      })
      return true
    },
    [setMediaType, t]
  )

  const restoreFromTask = useCallback(
    (task: TaskRecord, historyItems: readonly TaskRecord[] = []): boolean => {
      const meta = parseUpscaleMeta(task)
      if (!meta) return false
      setMediaType(meta.media_type)
      if (meta.media_type === 'image') {
        if (meta.model && imageModels.some((item) => item.id === meta.model)) {
          setImageModelId(meta.model)
        }
        setImageResolution(meta.resolution ?? '2K')
        setOutputFormat(meta.output_format ?? 'png')
        if (meta.source_task_id) {
          const refTask = historyItems.find(
            (item) => item.task_id === meta.source_task_id
          )
          setImageItems([])
          setImageSourceTask({
            taskId: meta.source_task_id,
            previewUrl:
              (refTask &&
                (taskImageUrl(refTask) || taskAbsoluteImageUrl(refTask))) ||
              taskImageUrl(task) ||
              '',
            label: (refTask && taskTitle(refTask)) || meta.source_task_id,
          })
        } else {
          setImageSourceTask(null)
          let urls: string[] = []
          if (meta.image_urls?.length) {
            urls = meta.image_urls
          } else if (meta.image_url) {
            urls = [meta.image_url]
          }
          setImageItems(
            urls.map((url, idx) => ({
              url,
              previewUrl: url,
              fileName: `${t('Source image')} ${idx + 1}`,
            }))
          )
        }
        return true
      }

      if (meta.model && videoModels.some((item) => item.id === meta.model)) {
        setVideoModelId(meta.model)
      }
      if (meta.resolution_limit != null) {
        setResolutionLimitState(String(meta.resolution_limit))
        setVideoResolutionState('')
      } else {
        setResolutionLimitState('')
        setVideoResolutionState(meta.resolution ?? '720p')
      }
      setFps(meta.fps != null ? String(meta.fps) : '')
      setBitrateLevel(meta.bitrate_level ?? '')
      setBitrate(meta.bitrate != null ? String(meta.bitrate) : '')
      setScene(meta.scene ?? '')
      setEnhanceStyle(meta.enhance_style ?? '')

      if (meta.source_task_id) {
        const refTask = historyItems.find(
          (item) => item.task_id === meta.source_task_id
        )
        setVideoSource({
          kind: 'history',
          taskId: meta.source_task_id,
          previewUrl:
            (refTask && taskVideoUrl(refTask)) || taskVideoUrl(task) || '',
          label: (refTask && taskTitle(refTask)) || meta.source_task_id,
        })
      } else if (meta.video_url) {
        setVideoSource({
          kind: 'upload',
          url: meta.video_url,
          fileName: t('Source video'),
        })
      } else {
        setVideoSource(null)
      }
      return true
    },
    [
      imageModels,
      setImageModelId,
      setMediaType,
      setVideoModelId,
      t,
      videoModels,
    ]
  )

  const resetForAccountSwitch = useCallback(() => {
    videoAbortRef.current?.abort()
    videoAbortRef.current = null
    imageUploader.cancel()
    setVideoUploading(false)
    setVideoUploadProgress(undefined)
    setImageSourceTask(null)
    setImageItems([])
    setVideoSource(null)
    setImagePickerOpen(false)
    setVideoPickerOpen(false)
    syncedDefaultsRef.current = null
  }, [imageUploader])

  const imageSlotCharacters = useMemo<MotionCharacterSource[]>(() => {
    if (imageSourceTask) {
      return [
        {
          url: imageSourceTask.previewUrl || `task:${imageSourceTask.taskId}`,
          previewUrl: imageSourceTask.previewUrl,
          fileName: imageSourceTask.label,
          sourceTaskId: imageSourceTask.taskId,
        },
      ]
    }
    return imageItems
  }, [imageItems, imageSourceTask])

  const hasImageSource = Boolean(imageSourceTask) || imageItems.length > 0
  const hasVideoSource = videoSource !== null

  const disabledReason = useMemo<string | undefined>(() => {
    if (isGuest) return undefined
    if (optionsPending) return t('Loading upscale options')
    if (optionsError) return t('Failed to load upscale options')
    if (mediaType === 'image') {
      if (!options.availability.image_upscale || !activeImageModel.available) {
        return t('Image upscale is temporarily unavailable')
      }
      if (imageUploader.uploading) {
        return t('Wait for the current upload or submission to finish')
      }
      if (!hasImageSource) {
        return t('Add a source image first')
      }
      return undefined
    }
    if (!options.availability.video_upscale || !activeVideoModel.available) {
      return t('Video upscale is temporarily unavailable')
    }
    if (videoUploading) {
      return t('Wait for the current upload or submission to finish')
    }
    if (!hasVideoSource) {
      return t('Add a source video first')
    }
    return undefined
  }, [
    activeImageModel.available,
    activeVideoModel.available,
    hasImageSource,
    hasVideoSource,
    imageUploader.uploading,
    isGuest,
    mediaType,
    options.availability.image_upscale,
    options.availability.video_upscale,
    optionsError,
    optionsPending,
    t,
    videoUploading,
  ])

  const serviceUnavailable =
    !isGuest &&
    !optionsPending &&
    !optionsError &&
    (mediaType === 'image'
      ? !options.availability.image_upscale || !activeImageModel.available
      : !options.availability.video_upscale || !activeVideoModel.available)

  const buildSubmitBody = useCallback((): UpscaleSubmitValidation => {
    if (mediaType === 'image') {
      if (!options.availability.image_upscale || !activeImageModel.available) {
        return {
          ok: false,
          message: t('Image upscale is temporarily unavailable'),
        }
      }
      const body: UpscaleSubmitBody = {
        media_type: 'image',
        model: activeImageModel.id,
      }
      if (imageSourceTask) {
        body.source_task_id = imageSourceTask.taskId
      } else if (imageItems.length === 1) {
        body.image_url = imageItems[0].url
      } else if (imageItems.length > 1) {
        body.image_urls = imageItems.map((item) => item.url)
      } else {
        return { ok: false, message: t('Add a source image first') }
      }
      if (activeImageModel.resolutions?.length && imageResolution) {
        body.resolution = imageResolution
      }
      if (activeImageModel.output_formats?.length && outputFormat) {
        body.output_format = outputFormat
      }
      return { ok: true, body }
    }

    if (!options.availability.video_upscale || !activeVideoModel.available) {
      return {
        ok: false,
        message: t('Video upscale is temporarily unavailable'),
      }
    }
    const body: UpscaleSubmitBody = {
      media_type: 'video',
      model: activeVideoModel.id,
    }
    if (!videoSource) {
      return { ok: false, message: t('Add a source video first') }
    }
    if (videoSource.kind === 'history') {
      body.source_task_id = videoSource.taskId
    } else {
      body.video_url = videoSource.url
    }

    const parsedLimit = parseFiniteInt(resolutionLimit)
    if (resolutionLimit.trim() !== '') {
      if (!activeVideoModel.supports_resolution_limit) {
        return {
          ok: false,
          message: t('This mode does not support a short-edge limit'),
        }
      }
      const minLimit = activeVideoModel.resolution_limit_min ?? 128
      const maxLimit = activeVideoModel.resolution_limit_max ?? 2160
      if (
        parsedLimit === null ||
        Number.isNaN(parsedLimit) ||
        parsedLimit < minLimit ||
        parsedLimit > maxLimit
      ) {
        return {
          ok: false,
          message: t('Short-edge limit must be between {{min}} and {{max}}', {
            min: minLimit,
            max: maxLimit,
          }),
        }
      }
      body.resolution_limit = parsedLimit
    } else if (videoResolution) {
      body.resolution = videoResolution
    }

    const parsedFps = parseFiniteNumber(fps)
    if (fps.trim() !== '') {
      if (
        parsedFps === null ||
        Number.isNaN(parsedFps) ||
        parsedFps < activeVideoModel.fps_min ||
        parsedFps > activeVideoModel.fps_max
      ) {
        return {
          ok: false,
          message: t('FPS must be between {{min}} and {{max}}', {
            min: activeVideoModel.fps_min,
            max: activeVideoModel.fps_max,
          }),
        }
      }
      body.fps = parsedFps
    }

    if (bitrateLevel) {
      body.bitrate_level = bitrateLevel
    }

    const parsedBitrate = parseFiniteInt(bitrate)
    if (bitrate.trim() !== '') {
      if (
        parsedBitrate === null ||
        Number.isNaN(parsedBitrate) ||
        parsedBitrate < activeVideoModel.bitrate_min_kbps ||
        parsedBitrate > activeVideoModel.bitrate_max_kbps
      ) {
        return {
          ok: false,
          message: t(
            'Target bitrate must be between {{min}} and {{max}} kbps',
            {
              min: activeVideoModel.bitrate_min_kbps,
              max: activeVideoModel.bitrate_max_kbps,
            }
          ),
        }
      }
      body.bitrate = parsedBitrate
    }

    if (scene && activeVideoModel.scenes?.includes(scene)) {
      body.scene = scene
    }
    if (
      enhanceStyle &&
      activeVideoModel.enhance_styles?.includes(enhanceStyle)
    ) {
      body.enhance_style = enhanceStyle
    }

    return { ok: true, body }
  }, [
    activeImageModel,
    activeVideoModel,
    bitrate,
    bitrateLevel,
    enhanceStyle,
    fps,
    imageItems,
    imageResolution,
    imageSourceTask,
    mediaType,
    options.availability.image_upscale,
    options.availability.video_upscale,
    outputFormat,
    resolutionLimit,
    scene,
    t,
    videoResolution,
    videoSource,
  ])

  const imageUploading = imageUploader.uploading
  const isImageUploading = useCallback(() => imageUploading, [imageUploading])
  const isVideoUploading = useCallback(() => videoUploading, [videoUploading])

  return {
    options,
    optionsPending,
    optionsRetrying,
    optionsError,
    retryOptions,
    serviceUnavailable,
    mediaType,
    setMediaType,
    imageModels,
    videoModels,
    activeImageModel,
    activeVideoModel,
    imageModelId,
    setImageModelId,
    videoModelId,
    setVideoModelId,
    imageSourceTask,
    imageItems,
    imageSlotCharacters,
    uploadedImages: uploadLibrary.images.map((item) => ({
      url: item.url,
      fileName: item.fileName,
    })),
    uploadedVideos: uploadLibrary.videos.map((item) => ({
      kind: 'upload' as const,
      url: item.url,
      fileName: item.fileName,
      metadata: item.metadata,
    })),
    imageUploads: imageUploader.uploads,
    retryImageUpload: imageUploader.retry,
    dismissImageUpload: imageUploader.dismiss,
    imageUploading,
    isImageUploading,
    pickImageFiles,
    toggleImageSource,
    selectHistoryImageTask,
    removeImageAt,
    clearImages,
    videoSource,
    videoUploading,
    videoUploadProgress,
    isVideoUploading,
    pickVideoFile,
    selectUploadedVideo,
    selectHistoryVideoTask,
    clearVideo,
    imageResolution,
    setImageResolution,
    outputFormat,
    setOutputFormat,
    videoResolution,
    setVideoResolution,
    resolutionLimit,
    setResolutionLimit,
    fps,
    setFps,
    bitrateLevel,
    setBitrateLevel,
    bitrate,
    setBitrate,
    scene,
    setScene,
    enhanceStyle,
    setEnhanceStyle,
    imagePickerOpen,
    openImagePicker: () => setImagePickerOpen(true),
    closeImagePicker: () => setImagePickerOpen(false),
    videoPickerOpen,
    openVideoPicker: () => setVideoPickerOpen(true),
    closeVideoPicker: () => setVideoPickerOpen(false),
    closePickers,
    applySourceTask,
    restoreFromTask,
    resetForAccountSwitch,
    disabledReason,
    canSubmit: !disabledReason,
    buildSubmitBody,
  }
}

export type UpscaleForm = ReturnType<typeof useUpscale>
