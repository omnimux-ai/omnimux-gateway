import { isCancelledError } from '@tanstack/react-query'
import { isCancel } from 'axios'
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import type { TextTranslator } from '@/i18n/translator'
import { handleServerError } from '@/lib/handle-server-error'
import { DEFAULT_MOTION_RESOLUTION } from '@/stores/motion-preferences-store'

import {
  downloadResearchVideoFile,
  extractFirstHttpUrl,
  extractResearchVideo,
  fetchTaskRecord,
  researchExtractErrorKey,
  ResearchVideoExtractError,
  type ResearchVideoExtractResult,
} from '../api'
import { readBrowserVideoMetadata } from '../lib/browser-video-metadata'
import { influencerErrorText } from '../lib/error-copy'
import {
  checkVideoFileBasic,
  MOTION_VIDEO_MAX_BYTES,
  motionMaxVideoSeconds,
  motionMinVideoSeconds,
  motionVideoFailureMessage,
  reusableMotionMetadata,
  validateBrowserMotionMetadata,
  validateMotionReference,
  type VideoValidationResult,
} from '../lib/motion'
import { referenceVideoCandidate } from '../lib/reference-candidates'
import type {
  MotionAspectRatio,
  MotionMode,
  MotionVideoMetadata,
  MotionVideoSource,
  TaskRecord,
} from '../types'

export type VideoPreparationPhase =
  | 'extracting'
  | 'downloading'
  | 'reading'
  | 'checking'
  | 'uploading'

export type VideoPreparationSource = 'upload' | 'link' | 'history' | 'remote'

/** Concise phase label shared by the link extraction bar and background slot overlay. */
export function formatVideoLinkStageLabel(
  t: TextTranslator,
  phase: VideoPreparationPhase | null | undefined,
  downloadProgress: number | undefined,
  uploadProgress: number | undefined
): string {
  if (phase === 'downloading') {
    return downloadProgress !== undefined
      ? t('Downloading {{percent}}%', {
          percent: Math.round(downloadProgress),
        })
      : t('Downloading…')
  }
  if (phase === 'reading' || phase === 'checking') {
    return t('Checking…')
  }
  if (phase === 'uploading') {
    return uploadProgress !== undefined
      ? t('Uploading {{percent}}%', {
          percent: Math.round(uploadProgress),
        })
      : t('Uploading…')
  }
  return t('Extracting…')
}

interface Props {
  mode?: MotionMode
  resolution?: string
  outputAspects?: Record<string, MotionAspectRatio[]>
  onCommit: (source: MotionVideoSource) => void
  /** The same complete local result is persisted alongside the uploaded URL. */
  upload: (
    file: File,
    metadata: MotionVideoMetadata,
    signal?: AbortSignal
  ) => Promise<{ url: string; metadata: MotionVideoMetadata }>
}

type SelectableSource = Exclude<MotionVideoSource, { kind: 'preset' }>

function isSilentAbort(error: unknown): boolean {
  if (isCancelledError(error) || isCancel(error)) return true
  const value = error as { name?: string; code?: string } | null
  return (
    value?.name === 'AbortError' ||
    value?.name === 'CanceledError' ||
    value?.code === 'ERR_CANCELED'
  )
}

function buildExtractedFileName(extracted: ResearchVideoExtractResult): string {
  const platform = extracted.platform?.trim() || 'video'
  const id = extracted.id?.trim() || 'clip'
  return `${platform}-${id}.mp4`
}

/** A pending candidate never replaces the last successfully checked source. */
export function useVideoReferenceSelection(props: Props) {
  const { t } = useTranslation()
  const [busy, setBusy] = useState(false)
  const [phase, setPhase] = useState<VideoPreparationPhase | null>(null)
  const [source, setSource] = useState<VideoPreparationSource | null>(null)
  const [downloadProgress, setDownloadProgress] = useState<number | undefined>()
  const [preparingTaskId, setPreparingTaskId] = useState<string>()
  const request = useRef(0)
  const locked = useRef(false)
  const controller = useRef<AbortController | null>(null)
  const callbacks = useRef(props)
  callbacks.current = props

  const cancel = useCallback(() => {
    request.current += 1
    controller.current?.abort()
    controller.current = null
    locked.current = false
    setBusy(false)
    setPhase(null)
    setSource(null)
    setDownloadProgress(undefined)
    setPreparingTaskId(undefined)
  }, [])

  useEffect(
    () => () => {
      request.current += 1
      controller.current?.abort()
      locked.current = false
    },
    []
  )

  const begin = useCallback(
    (taskId?: string, nextSource: VideoPreparationSource = 'upload') => {
      if (locked.current) return null
      locked.current = true
      const id = ++request.current
      const abort = new AbortController()
      controller.current = abort
      setBusy(true)
      setSource(nextSource)
      setDownloadProgress(undefined)
      setPreparingTaskId(taskId)
      return { id, abort }
    },
    []
  )

  const finish = useCallback((id: number) => {
    if (id !== request.current) return
    locked.current = false
    controller.current = null
    setBusy(false)
    setPhase(null)
    setSource(null)
    setDownloadProgress(undefined)
    setPreparingTaskId(undefined)
  }, [])

  const report = useCallback(
    (failure: unknown) => {
      // The local text goes through the influencer helper so a raw Chinese
      // server reason never reaches a non-Chinese UI. The toast itself stays on
      // handleServerError, which de-dupes a failure that is already reported.
      const message = influencerErrorText(t, failure, 'Could not prepare video')
      handleServerError(failure, message, { title: message })
    },
    [t]
  )

  const ingestLocalFile = useCallback(
    async (
      file: File,
      operation: { id: number; abort: AbortController }
    ): Promise<VideoValidationResult> => {
      const mode = callbacks.current.mode ?? 'motion'
      const basic = checkVideoFileBasic(file)
      if (!basic.ok) {
        report(new Error(motionVideoFailureMessage(basic.reason, mode)))
        return basic
      }
      setPhase('reading')
      const raw = await readBrowserVideoMetadata(file, operation.abort.signal)
      if (
        operation.id !== request.current ||
        operation.abort.signal.aborted
      ) {
        return { ok: false, reason: 'corrupt' }
      }
      const checked = validateBrowserMotionMetadata(raw, mode)
      const ready = checked.ok
        ? validateMotionReference(
            checked,
            mode,
            callbacks.current.resolution ?? DEFAULT_MOTION_RESOLUTION,
            callbacks.current.outputAspects
          )
        : checked
      if (!ready.ok) {
        report(new Error(motionVideoFailureMessage(ready.reason, mode)))
        return ready
      }
      setPhase('uploading')
      const prepared = await callbacks.current.upload(
        file,
        ready,
        operation.abort.signal
      )
      if (
        operation.id !== request.current ||
        operation.abort.signal.aborted
      ) {
        return { ok: false, reason: 'corrupt' }
      }
      callbacks.current.onCommit({
        kind: 'upload',
        url: prepared.url,
        fileName: file.name,
        metadata: ready,
      })
      return ready
    },
    [report]
  )

  const pickVideo = useCallback(
    async (file: File): Promise<VideoValidationResult> => {
      const operation = begin(undefined, 'upload')
      if (!operation) return { ok: false, reason: 'corrupt' }
      try {
        return await ingestLocalFile(file, operation)
      } catch (failure) {
        if (
          operation.id === request.current &&
          !operation.abort.signal.aborted
        ) {
          report(failure)
        }
        return { ok: false, reason: 'corrupt' }
      } finally {
        finish(operation.id)
      }
    },
    [begin, finish, ingestLocalFile, report]
  )

  const pickVideoFromUrl = useCallback(
    async (
      rawInput: string,
      options?: { onInsufficientBalance?: () => void }
    ): Promise<boolean> => {
      const url = extractFirstHttpUrl(rawInput)
      if (!url) {
        report(
          new Error(
            t(
              'Could not recognize a valid video link. Check the link and try again.'
            )
          )
        )
        return false
      }
      const operation = begin(undefined, 'link')
      if (!operation) return false
      try {
        setPhase('extracting')
        const extracted = await extractResearchVideo(
          url,
          operation.abort.signal
        )
        if (
          operation.id !== request.current ||
          operation.abort.signal.aborted
        ) {
          return false
        }
        const mode = callbacks.current.mode ?? 'motion'
        if (
          typeof extracted.file_size_bytes === 'number' &&
          extracted.file_size_bytes > MOTION_VIDEO_MAX_BYTES
        ) {
          report(new Error(motionVideoFailureMessage('size', mode)))
          return false
        }
        if (
          typeof extracted.duration_sec === 'number' &&
          extracted.duration_sec > 0
        ) {
          const minSec = motionMinVideoSeconds(mode)
          const maxSec = motionMaxVideoSeconds(mode)
          if (extracted.duration_sec < minSec - 1) {
            report(
              new Error(
                motionVideoFailureMessage(
                  mode === 'recreate' ? 'duration-short' : 'duration',
                  mode
                )
              )
            )
            return false
          }
          if (extracted.duration_sec > maxSec + 1) {
            report(
              new Error(
                motionVideoFailureMessage(
                  mode === 'recreate' ? 'duration-long' : 'duration',
                  mode
                )
              )
            )
            return false
          }
        }
        setPhase('downloading')
        setDownloadProgress(0)
        const file = await downloadResearchVideoFile({
          streamUrl: extracted.stream_url,
          fileName: buildExtractedFileName(extracted),
          maxBytes: MOTION_VIDEO_MAX_BYTES,
          signal: operation.abort.signal,
          onProgress: (loaded, total) => {
            if (operation.id !== request.current) return
            setDownloadProgress(
              total > 0
                ? Math.min(100, Math.round((loaded / total) * 100))
                : undefined
            )
          },
        })
        if (
          operation.id !== request.current ||
          operation.abort.signal.aborted
        ) {
          return false
        }
        setDownloadProgress(undefined)
        const result = await ingestLocalFile(file, operation)
        return result.ok
      } catch (failure) {
        if (
          operation.id !== request.current ||
          operation.abort.signal.aborted ||
          isSilentAbort(failure)
        ) {
          return false
        }
        if (
          failure instanceof ResearchVideoExtractError &&
          failure.code === 'insufficient_balance' &&
          options?.onInsufficientBalance
        ) {
          options.onInsufficientBalance()
          return false
        }
        if (failure instanceof ResearchVideoExtractError) {
          report(new Error(t(researchExtractErrorKey(failure))))
          return false
        }
        report(failure)
        return false
      } finally {
        finish(operation.id)
      }
    },
    [begin, finish, ingestLocalFile, report, t]
  )

  const prepare = useCallback(
    async (
      source: SelectableSource,
      operation: { id: number; abort: AbortController },
      mode?: MotionMode,
      resolution?: string
    ): Promise<boolean> => {
      setPhase('reading')
      const referenceMode = mode ?? callbacks.current.mode ?? 'motion'
      let metadata = reusableMotionMetadata(source.metadata, referenceMode)
      if (!metadata) {
        const raw = await readBrowserVideoMetadata(
          source.url,
          operation.abort.signal
        )
        const checked = validateBrowserMotionMetadata(raw, referenceMode)
        if (!checked.ok) {
          throw new Error(
            motionVideoFailureMessage(checked.reason, referenceMode)
          )
        }
        metadata = checked
      }
      if (operation.id !== request.current || operation.abort.signal.aborted) {
        return false
      }
      const checked = validateMotionReference(
        metadata,
        referenceMode,
        resolution ?? callbacks.current.resolution ?? DEFAULT_MOTION_RESOLUTION,
        callbacks.current.outputAspects
      )
      if (!checked.ok) {
        throw new Error(
          motionVideoFailureMessage(checked.reason, referenceMode)
        )
      }
      metadata = checked
      callbacks.current.onCommit({ ...source, metadata })
      return true
    },
    []
  )

  const pickRemote = useCallback(
    async (
      nextSource: SelectableSource,
      mode?: MotionMode,
      resolution?: string
    ): Promise<boolean> => {
      const operation = begin(
        nextSource.kind === 'remote' ? nextSource.taskId : undefined,
        'remote'
      )
      if (!operation) return false
      try {
        return await prepare(nextSource, operation, mode, resolution)
      } catch (failure) {
        if (
          operation.id === request.current &&
          !operation.abort.signal.aborted
        ) {
          report(failure)
        }
        return false
      } finally {
        finish(operation.id)
      }
    },
    [begin, finish, prepare, report]
  )

  const pickHistory = useCallback(
    async (task: TaskRecord): Promise<void> => {
      const candidate = referenceVideoCandidate(task)
      if (!candidate) return
      const operation = begin(candidate.taskId, 'history')
      if (!operation) return
      try {
        setPhase('reading')
        const refreshed = await fetchTaskRecord(candidate.taskId, {
          action: 'influencer_motion',
          with_artifacts: true,
          signal: operation.abort.signal,
        })
        if (operation.id !== request.current) return
        const current = refreshed ? referenceVideoCandidate(refreshed) : null
        if (
          !current ||
          current.taskId !== candidate.taskId ||
          current.artifactKey !== candidate.artifactKey ||
          !current.referenceUrl
        ) {
          throw new Error(
            'This video is unavailable. Choose another video or upload a file.'
          )
        }
        await prepare(
          {
            kind: 'remote',
            url: current.referenceUrl,
            name: current.title,
            previewUrl: current.previewUrl,
            taskId: current.taskId,
            artifactKey: current.artifactKey,
            ...(current.metadata ? { metadata: current.metadata } : {}),
          },
          operation
        )
      } catch (failure) {
        if (
          operation.id === request.current &&
          !operation.abort.signal.aborted
        ) {
          report(failure)
        }
      } finally {
        finish(operation.id)
      }
    },
    [begin, finish, prepare, report]
  )

  const isPreparing = useCallback(() => locked.current, [])
  return {
    busy,
    phase,
    source,
    downloadProgress,
    preparingTaskId,
    cancel,
    pickVideo,
    pickVideoFromUrl,
    pickHistory,
    pickRemote,
    pickUploaded: pickRemote,
    isPreparing,
  }
}
