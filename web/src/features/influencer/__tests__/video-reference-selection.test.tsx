import { act, cleanup, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { handleServerError } from '@/lib/handle-server-error'

import {
  downloadResearchVideoFile,
  extractFirstHttpUrl,
  extractResearchVideo,
  fetchTaskRecord,
  inspectMotionVideo,
  researchExtractErrorKey,
  ResearchVideoExtractError,
} from '../api'
import { useVideoReferenceSelection } from '../hooks/use-video-reference-selection'
import {
  readBrowserVideoMetadata,
  type BrowserVideoMetadata,
} from '../lib/browser-video-metadata'
import { validateBrowserMotionMetadata } from '../lib/motion'
import type { MotionVideoMetadata } from '../types'

vi.mock('../api', async () => {
  const actual = await vi.importActual<typeof import('../api')>('../api')
  return {
    fetchTaskRecord: vi.fn(),
    inspectMotionVideo: vi.fn(),
    extractResearchVideo: vi.fn(),
    downloadResearchVideoFile: vi.fn(),
    extractFirstHttpUrl: actual.extractFirstHttpUrl,
    researchExtractErrorKey: actual.researchExtractErrorKey,
    ResearchVideoExtractError: actual.ResearchVideoExtractError,
  }
})
vi.mock('../lib/browser-video-metadata', () => ({
  readBrowserVideoMetadata: vi.fn(),
}))
vi.mock('@/lib/handle-server-error', () => ({ handleServerError: vi.fn() }))
const raw: BrowserVideoMetadata = {
  duration: 8,
  video_duration: 8,
  width: 720,
  height: 1280,
  frame_rate: 30,
  video_codec: 'h264',
  audio_codec: 'aac',
  container: 'mp4',
  size_bytes: 4,
}
const checked = validateBrowserMotionMetadata(raw)
if (!checked.ok) throw new Error('Bad fixture')
const metadata: MotionVideoMetadata = checked
const uploadReference =
  vi.fn<
    (
      file: File,
      metadata: MotionVideoMetadata,
      signal?: AbortSignal
    ) => Promise<{ url: string; metadata: MotionVideoMetadata }>
  >()
const task = {
  id: 1,
  task_id: 'clip-1',
  action: 'influencer_motion',
  status: 'SUCCESS',
  artifacts: [
    {
      key: 'video',
      content_url: 'https://media.example/clip.mp4?access=permission',
    },
  ],
}
const file = () => new File(['clip'], 'clip.mp4', { type: 'video/mp4' })
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((done, fail) => {
    resolve = done
    reject = fail
  })
  return { promise, resolve, reject }
}
beforeEach(() => {
  vi.mocked(readBrowserVideoMetadata).mockResolvedValue(raw)
  vi.mocked(fetchTaskRecord).mockResolvedValue(task)
  uploadReference.mockImplementation(async (_file, metadata) => ({
    url: 'https://files.example/clip.mp4',
    metadata,
  }))
})
afterEach(() => {
  cleanup()
  vi.resetAllMocks()
})

describe('browser-only video selection', () => {
  it('reads once before upload and persists that same complete result without a server probe', async () => {
    const read = deferred<BrowserVideoMetadata>()
    vi.mocked(readBrowserVideoMetadata).mockReturnValueOnce(read.promise)
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    const source = file()
    let pending!: Promise<unknown>
    act(() => {
      pending = result.current.pickVideo(source)
    })
    expect(result.current.phase).toBe('reading')
    expect(uploadReference).not.toHaveBeenCalled()
    await act(async () => {
      read.resolve(raw)
      await pending
    })
    expect(readBrowserVideoMetadata).toHaveBeenCalledExactlyOnceWith(
      source,
      expect.any(AbortSignal)
    )
    expect(uploadReference).toHaveBeenCalledExactlyOnceWith(
      source,
      expect.objectContaining({ browserMetadata: raw, version: 1 }),
      expect.any(AbortSignal)
    )
    expect(onCommit).toHaveBeenCalledWith(
      expect.objectContaining({
        kind: 'upload',
        metadata: expect.objectContaining({ browserMetadata: raw }),
      })
    )
    expect(inspectMotionVideo).not.toHaveBeenCalled()
  })
  it.each(['motion', 'replace'] as const)(
    'uploads the reported AAC-tail reference once in %s mode and preserves its original metadata',
    async (mode) => {
      const candidate: BrowserVideoMetadata = Object.freeze({
        ...raw,
        duration: 7.072,
        video_duration: 7.041667,
        width: 480,
        height: 854,
        frame_rate: 24,
        size_bytes: 6650581,
      })
      vi.mocked(readBrowserVideoMetadata).mockResolvedValueOnce(candidate)
      const onCommit = vi.fn()
      const { result } = renderHook(() =>
        useVideoReferenceSelection({ mode, onCommit, upload: uploadReference })
      )
      const source = new File(
        [new Uint8Array(candidate.size_bytes)],
        'video (1).mp4',
        {
          type: 'video/mp4',
        }
      )
      let verdict: unknown
      await act(async () => {
        verdict = await result.current.pickVideo(source)
      })
      expect(verdict).toMatchObject({
        ok: true,
        rawDurationSec: 7.072,
        durationSec: 7,
        aspectRatio: '9:16',
      })
      expect(uploadReference).toHaveBeenCalledExactlyOnceWith(
        source,
        expect.objectContaining({ browserMetadata: candidate, durationSec: 7 }),
        expect.any(AbortSignal)
      )
      expect(onCommit).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({
          metadata: expect.objectContaining({ browserMetadata: candidate }),
        })
      )
      expect(uploadReference.mock.calls[0][1].browserMetadata).toBe(candidate)
      expect(inspectMotionVideo).not.toHaveBeenCalled()
      expect(handleServerError).not.toHaveBeenCalled()
    }
  )
  it('uploads a reported audio-padding tail without audio and keeps its declarations', async () => {
    const candidate: BrowserVideoMetadata = Object.freeze({
      ...raw,
      duration: 7.072,
      video_duration: 7.041667,
      frame_rate: 24,
      audio_codec: '',
    })
    vi.mocked(readBrowserVideoMetadata).mockResolvedValueOnce(candidate)
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    let verdict: unknown
    await act(async () => {
      verdict = await result.current.pickVideo(file())
    })
    expect(verdict).toMatchObject({ ok: true, durationSec: 7 })
    expect(uploadReference).toHaveBeenCalledOnce()
    expect(onCommit).toHaveBeenCalledOnce()
    expect(handleServerError).not.toHaveBeenCalled()
  })
  it.each(['motion', 'replace'] as const)(
    'uploads the reported fractional %s reference and commits six seconds',
    async (mode) => {
      const candidate: BrowserVideoMetadata = Object.freeze({
        ...raw,
        duration: 5.717007,
        video_duration: 5.708333,
        width: 720,
        height: 1280,
        frame_rate: 24,
        size_bytes: 2863940,
      })
      vi.mocked(readBrowserVideoMetadata).mockResolvedValueOnce(candidate)
      const onCommit = vi.fn()
      const { result } = renderHook(() =>
        useVideoReferenceSelection({ mode, onCommit, upload: uploadReference })
      )
      let verdict: unknown
      await act(async () => {
        verdict = await result.current.pickVideo(file())
      })
      expect(verdict).toMatchObject({
        ok: true,
        rawDurationSec: 5.717007,
        durationSec: 6,
        aspectRatio: '9:16',
      })
      expect(uploadReference).toHaveBeenCalledExactlyOnceWith(
        expect.any(File),
        expect.objectContaining({ browserMetadata: candidate, durationSec: 6 }),
        expect.any(AbortSignal)
      )
      expect(onCommit).toHaveBeenCalledOnce()
      expect(handleServerError).not.toHaveBeenCalled()
    }
  )
  it('reports an inconsistent declaration and preserves the prior source without uploading', async () => {
    const tail = {
      duration: 7.2,
      video_duration: 7.041667,
      audio_codec: 'aac',
    }
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    await act(async () => {
      await result.current.pickVideo(file())
    })
    const selected = onCommit.mock.calls[0][0]
    uploadReference.mockClear()
    vi.mocked(readBrowserVideoMetadata).mockResolvedValueOnce({
      ...raw,
      ...tail,
      frame_rate: 24,
    })
    let verdict: unknown
    await act(async () => {
      verdict = await result.current.pickVideo(file())
    })
    expect(verdict).toEqual({ ok: false, reason: 'output-duration' })
    expect(uploadReference).not.toHaveBeenCalled()
    expect(onCommit).toHaveBeenCalledOnce()
    expect(onCommit.mock.calls[0][0]).toBe(selected)
    expect(handleServerError).toHaveBeenCalledOnce()
    expect(inspectMotionVideo).not.toHaveBeenCalled()
  })
  it.each([
    [{ ...raw, duration: 1, video_duration: 1 }, 'duration'],
    [{ ...raw, duration: 2, video_duration: 2 }, 'duration'],
    [{ ...raw, duration: 3.999, video_duration: 3.999 }, 'duration'],
    [{ ...raw, duration: 7.2, video_duration: 7.041667 }, 'output-duration'],
    [{ ...raw, frame_rate: 23 }, 'frame-rate'],
    [{ ...raw, width: 300, height: 300 }, 'pixels'],
    [{ ...raw, width: 1200, height: 960 }, 'output-aspect'],
    [{ ...raw, video_codec: 'av1' }, 'codec'],
  ])(
    'rejects unsupported input or unpreservable output with zero upload',
    async (candidate, reason) => {
      vi.mocked(readBrowserVideoMetadata).mockResolvedValueOnce(candidate)
      const onCommit = vi.fn()
      const { result } = renderHook(() =>
        useVideoReferenceSelection({ onCommit, upload: uploadReference })
      )
      let verdict: unknown
      await act(async () => {
        verdict = await result.current.pickVideo(file())
      })
      expect(verdict).toEqual({ ok: false, reason })
      expect(uploadReference).not.toHaveBeenCalled()
      expect(inspectMotionVideo).not.toHaveBeenCalled()
      expect(onCommit).not.toHaveBeenCalled()
      expect(handleServerError).toHaveBeenCalledOnce()
    }
  )
  it('rejects 3:4 when outputCapabilities omit it without replacing the prior source', async () => {
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({
        onCommit,
        upload: uploadReference,
        resolution: '1080p',
        outputAspects: { '1080p': ['16:9', '9:16'] },
      })
    )
    await act(async () => {
      await result.current.pickVideo(file())
    })
    vi.mocked(readBrowserVideoMetadata).mockResolvedValueOnce({
      ...raw,
      width: 960,
      height: 1280,
    })
    await act(async () => {
      await result.current.pickVideo(file())
    })
    expect(onCommit).toHaveBeenCalledOnce()
    expect(uploadReference).toHaveBeenCalledOnce()
    expect(handleServerError).toHaveBeenCalledOnce()
  })
  it.each(['timeout', 'unreadable', 'unsupported'])(
    'never uploads after a local %s failure',
    async (reason) => {
      vi.mocked(readBrowserVideoMetadata).mockRejectedValueOnce(
        new Error(reason)
      )
      const { result } = renderHook(() =>
        useVideoReferenceSelection({
          onCommit: vi.fn(),
          upload: uploadReference,
        })
      )
      await act(async () => {
        await result.current.pickVideo(file())
      })
      expect(uploadReference).not.toHaveBeenCalled()
      expect(handleServerError).toHaveBeenCalledOnce()
    }
  )
  it('rejects file basics without starting the reader or upload', async () => {
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit: vi.fn(), upload: uploadReference })
    )
    await act(async () => {
      await result.current.pickVideo(
        new File(['x'], 'x.webm', { type: 'video/webm' })
      )
    })
    expect(readBrowserVideoMetadata).not.toHaveBeenCalled()
    expect(uploadReference).not.toHaveBeenCalled()
  })
  it('cancels local reading, suppresses late results and unlocks immediately', async () => {
    const read = deferred<BrowserVideoMetadata>()
    vi.mocked(readBrowserVideoMetadata).mockReturnValueOnce(read.promise)
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    let pending!: Promise<unknown>
    act(() => {
      pending = result.current.pickVideo(file())
      expect(result.current.isPreparing()).toBe(true)
    })
    const signal = vi.mocked(readBrowserVideoMetadata).mock.calls[0][1]
    act(() => result.current.cancel())
    expect(signal?.aborted).toBe(true)
    await act(async () => {
      read.resolve(raw)
      await pending
    })
    expect(uploadReference).not.toHaveBeenCalled()
    expect(onCommit).not.toHaveBeenCalled()
    expect(handleServerError).not.toHaveBeenCalled()
    expect(result.current.isPreparing()).toBe(false)
  })
  it('passes the live abort signal into upload and suppresses its stale completion', async () => {
    const upload = deferred<{ url: string; metadata: MotionVideoMetadata }>()
    uploadReference.mockReturnValueOnce(upload.promise)
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    let pending!: Promise<unknown>
    await act(async () => {
      pending = result.current.pickVideo(file())
    })
    const signal = uploadReference.mock.calls[0][2]
    act(() => result.current.cancel())
    expect(signal?.aborted).toBe(true)
    await act(async () => {
      upload.resolve({ url: 'https://files.example/late.mp4', metadata })
      await pending
    })
    expect(onCommit).not.toHaveBeenCalled()
    expect(handleServerError).not.toHaveBeenCalled()
  })
  it('reuses current complete uploaded metadata without a read, and rechecks legacy records locally', async () => {
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    await act(async () => {
      await result.current.pickUploaded({
        kind: 'upload',
        url: 'https://files.example/current.mp4',
        fileName: 'current.mp4',
        metadata,
      })
    })
    expect(readBrowserVideoMetadata).not.toHaveBeenCalled()
    await act(async () => {
      await result.current.pickUploaded({
        kind: 'upload',
        url: 'https://files.example/legacy.mp4',
        fileName: 'legacy.mp4',
        metadata: {
          rawDurationSec: 8,
          durationSec: 8,
          width: 720,
          height: 1280,
          aspectRatio: '9:16',
        },
      })
    })
    expect(readBrowserVideoMetadata).toHaveBeenCalledExactlyOnceWith(
      'https://files.example/legacy.mp4',
      expect.any(AbortSignal)
    )
    expect(uploadReference).not.toHaveBeenCalled()
  })
  it('reads the full-quality original rather than its preview and refreshes mutable remote URLs', async () => {
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit: vi.fn(), upload: uploadReference })
    )
    const source = {
      kind: 'remote' as const,
      url: 'https://media.example/original.mp4',
      previewUrl: 'https://media.example/preview.mp4',
      name: 'Original',
    }
    await act(async () => {
      await result.current.pickRemote(source)
      await result.current.pickRemote(source)
    })
    expect(readBrowserVideoMetadata).toHaveBeenCalledTimes(2)
    expect(readBrowserVideoMetadata).toHaveBeenLastCalledWith(
      source.url,
      expect.any(AbortSignal)
    )
  })
  it('refreshes history permissions then reads the exact same artifact', async () => {
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    await act(async () => {
      await result.current.pickHistory(task)
    })
    expect(readBrowserVideoMetadata).toHaveBeenCalledWith(
      task.artifacts[0].content_url,
      expect.any(AbortSignal)
    )
    expect(onCommit).toHaveBeenCalledWith(
      expect.objectContaining({ taskId: 'clip-1', artifactKey: 'video' })
    )
    expect(uploadReference).not.toHaveBeenCalled()
  })
  it('reuses persisted history metadata instead of reading the video again', async () => {
    const onCommit = vi.fn()
    vi.mocked(fetchTaskRecord).mockResolvedValue({
      ...task,
      artifacts: [
        {
          key: 'video',
          content_url: 'https://media.example/clip.mp4?access=permission',
          video_metadata: raw,
        },
      ],
    })
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    await act(async () => {
      await result.current.pickHistory(task)
    })
    expect(readBrowserVideoMetadata).not.toHaveBeenCalled()
    expect(onCommit).toHaveBeenCalledWith(
      expect.objectContaining({
        taskId: 'clip-1',
        artifactKey: 'video',
        metadata: expect.objectContaining({
          version: 1,
          durationSec: 8,
          width: 720,
          height: 1280,
          aspectRatio: '9:16',
        }),
      })
    )
  })
  it('falls back to the browser read when persisted history metadata is incomplete', async () => {
    const onCommit = vi.fn()
    vi.mocked(fetchTaskRecord).mockResolvedValue({
      ...task,
      artifacts: [
        {
          key: 'video',
          content_url: 'https://media.example/clip.mp4?access=permission',
          video_metadata: { ...raw, frame_rate: 0 },
        },
      ],
    })
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    await act(async () => {
      await result.current.pickHistory(task)
    })
    expect(readBrowserVideoMetadata).toHaveBeenCalledExactlyOnceWith(
      'https://media.example/clip.mp4?access=permission',
      expect.any(AbortSignal)
    )
    expect(onCommit).toHaveBeenCalledWith(
      expect.objectContaining({ taskId: 'clip-1', artifactKey: 'video' })
    )
  })
  it('does not substitute another artifact after history refresh', async () => {
    vi.mocked(fetchTaskRecord).mockResolvedValue({
      ...task,
      artifacts: [
        {
          key: 'other',
          type: 'video',
          content_url: 'https://media.example/other.mp4',
        },
      ],
    })
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    await act(async () => {
      await result.current.pickHistory(task)
    })
    expect(onCommit).not.toHaveBeenCalled()
    expect(readBrowserVideoMetadata).not.toHaveBeenCalled()
    expect(handleServerError).toHaveBeenCalledOnce()
  })
})

describe('video link extraction selection', () => {
  const extracted = {
    platform: 'douyin',
    id: '741234',
    url: 'https://v.douyin.com/abc/',
    title: 'Sample clip',
    duration_sec: 10,
    file_size_bytes: 1024,
    stream_url: '/api/research/v1/media?p=douyin&t=video&u=abc&s=sig',
  }

  it('extracts URL from share text, downloads via proxy, validates, uploads, and commits', async () => {
    const downloaded = new File(['clip'], 'douyin-741234.mp4', {
      type: 'video/mp4',
    })
    vi.mocked(extractResearchVideo).mockResolvedValueOnce(extracted)
    vi.mocked(downloadResearchVideoFile).mockResolvedValueOnce(downloaded)
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )

    let accepted = false
    await act(async () => {
      accepted = await result.current.pickVideoFromUrl(
        '复制打开抖音看看这条 https://v.douyin.com/abc/，超好看'
      )
    })

    expect(accepted).toBe(true)
    expect(extractResearchVideo).toHaveBeenCalledWith(
      'https://v.douyin.com/abc/',
      expect.any(AbortSignal)
    )
    expect(downloadResearchVideoFile).toHaveBeenCalledWith(
      expect.objectContaining({
        streamUrl: extracted.stream_url,
        fileName: 'douyin-741234.mp4',
      })
    )
    expect(readBrowserVideoMetadata).toHaveBeenCalledWith(
      downloaded,
      expect.any(AbortSignal)
    )
    expect(uploadReference).toHaveBeenCalledOnce()
    expect(onCommit).toHaveBeenCalledWith(
      expect.objectContaining({
        kind: 'upload',
        fileName: 'douyin-741234.mp4',
      })
    )
  })

  it('rejects text with no valid HTTP URL before calling the server', async () => {
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )

    let accepted = true
    await act(async () => {
      accepted = await result.current.pickVideoFromUrl('没有链接的纯文本')
    })

    expect(accepted).toBe(false)
    expect(extractResearchVideo).not.toHaveBeenCalled()
    expect(handleServerError).toHaveBeenCalledOnce()
  })

  it('fast-fails oversized and out-of-range videos before downloading media bytes', async () => {
    vi.mocked(extractResearchVideo)
      .mockResolvedValueOnce({ ...extracted, duration_sec: 45 })
      .mockResolvedValueOnce({ ...extracted, file_size_bytes: 250 * 1024 * 1024 })
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )

    await act(async () => {
      expect(
        await result.current.pickVideoFromUrl('https://v.douyin.com/long/')
      ).toBe(false)
      expect(
        await result.current.pickVideoFromUrl('https://v.douyin.com/big/')
      ).toBe(false)
    })

    expect(downloadResearchVideoFile).not.toHaveBeenCalled()
    expect(onCommit).not.toHaveBeenCalled()
    expect(handleServerError).toHaveBeenCalledTimes(2)
  })

  it('maps unsupported platform and photo post errors and routes insufficient balance to callback without duplicate toast', async () => {
    vi.mocked(extractResearchVideo)
      .mockRejectedValueOnce(
        new ResearchVideoExtractError('unsupported_platform', 'unsupported')
      )
      .mockRejectedValueOnce(
        new ResearchVideoExtractError(
          'invalid_request',
          'TikTok photo posts cannot be extracted as MP4'
        )
      )
      .mockRejectedValueOnce(
        new ResearchVideoExtractError('insufficient_balance', 'low balance', 402)
      )
    const onInsufficientBalance = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit: vi.fn(), upload: uploadReference })
    )

    await act(async () => {
      await result.current.pickVideoFromUrl('https://example.com/a')
      await result.current.pickVideoFromUrl('https://www.tiktok.com/@a/photo/12345678')
      await result.current.pickVideoFromUrl('https://v.douyin.com/pay/', {
        onInsufficientBalance,
      })
    })

    expect(onInsufficientBalance).toHaveBeenCalledOnce()
    expect(handleServerError).toHaveBeenCalledTimes(2)
  })

  it('rejects non-proxy stream_url fail-closed inside the real downloader and aborts cleanly on cancel', async () => {
    const actualApi =
      await vi.importActual<typeof import('../api')>('../api')
    await expect(
      actualApi.downloadResearchVideoFile({
        streamUrl: 'https://evil.example/video.mp4',
        fileName: 'video.mp4',
        maxBytes: 1024,
      })
    ).rejects.toMatchObject({ code: 'upstream_unavailable' })

    const pending = deferred<typeof extracted>()
    vi.mocked(extractResearchVideo).mockReturnValueOnce(pending.promise)
    const onCommit = vi.fn()
    const { result } = renderHook(() =>
      useVideoReferenceSelection({ onCommit, upload: uploadReference })
    )
    let callPromise!: Promise<boolean>
    act(() => {
      callPromise = result.current.pickVideoFromUrl('https://v.douyin.com/slow/')
    })
    act(() => {
      result.current.cancel()
    })
    await act(async () => {
      pending.resolve(extracted)
      expect(await callPromise).toBe(false)
    })
    expect(downloadResearchVideoFile).not.toHaveBeenCalled()
    expect(onCommit).not.toHaveBeenCalled()
    expect(handleServerError).not.toHaveBeenCalled()
  })

  it('exports expected helper URL extraction and error key mapping', () => {
    expect(
      extractFirstHttpUrl('看这里 https://xhslink.com/o/abc123）】快来')
    ).toBe('https://xhslink.com/o/abc123')
    expect(
      researchExtractErrorKey(
        new ResearchVideoExtractError('rate_limited', '')
      )
    ).toBe('Too many requests. Please wait a moment and try again.')
    expect(
      researchExtractErrorKey(
        new ResearchVideoExtractError('unauthorized', '', 401)
      )
    ).toBe('Login flow expired. Please sign in again.')
  })

  it('enforces same-origin, video content-type, size limits, chunk progress, and timeouts in downloadResearchVideoFile', async () => {
    const actualApi =
      await vi.importActual<typeof import('../api')>('../api')
    const fetchSpy = vi.spyOn(globalThis, 'fetch')
    try {
      const chunks = [new Uint8Array([1, 2]), new Uint8Array([3, 4, 5])]
      const stream = new ReadableStream<Uint8Array>({
        start(controller) {
          for (const part of chunks) controller.enqueue(part)
          controller.close()
        },
      })
      fetchSpy.mockResolvedValueOnce(
        new Response(stream, {
          status: 200,
          headers: {
            'content-type': 'video/quicktime',
            'content-length': '5',
          },
        })
      )
      const progress: Array<[number, number]> = []
      const downloaded = await actualApi.downloadResearchVideoFile({
        streamUrl: '/api/research/v1/media?p=douyin&t=video&u=ok&s=sig',
        fileName: 'douyin-1.mp4',
        maxBytes: 10,
        onProgress: (loaded, total) => progress.push([loaded, total]),
      })
      expect(fetchSpy).toHaveBeenCalledWith(
        '/api/research/v1/media?p=douyin&t=video&u=ok&s=sig',
        expect.objectContaining({
          method: 'GET',
          credentials: 'same-origin',
          redirect: 'error',
        })
      )
      expect(downloaded.name).toBe('douyin-1.mov')
      expect(downloaded.type).toBe('video/quicktime')
      expect(progress).toEqual([
        [2, 5],
        [5, 5],
      ])

      fetchSpy.mockResolvedValueOnce(
        new Response('<html>oops</html>', {
          status: 200,
          headers: { 'content-type': 'text/html' },
        })
      )
      await expect(
        actualApi.downloadResearchVideoFile({
          streamUrl: '/api/research/v1/media?p=douyin&t=video&u=html&s=sig',
          fileName: 'bad.mp4',
          maxBytes: 1024,
        })
      ).rejects.toMatchObject({ code: 'upstream_unavailable' })

      fetchSpy.mockResolvedValueOnce(
        new Response(new Uint8Array(4), {
          status: 200,
          headers: {
            'content-type': 'video/mp4',
            'content-length': '999',
          },
        })
      )
      await expect(
        actualApi.downloadResearchVideoFile({
          streamUrl: '/api/research/v1/media?p=douyin&t=video&u=big&s=sig',
          fileName: 'big.mp4',
          maxBytes: 100,
        })
      ).rejects.toMatchObject({ code: 'file_too_large' })

      const oversizedStream = new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(new Uint8Array(6))
          controller.enqueue(new Uint8Array(6))
          controller.close()
        },
      })
      fetchSpy.mockResolvedValueOnce(
        new Response(oversizedStream, {
          status: 200,
          headers: { 'content-type': 'video/mp4' },
        })
      )
      await expect(
        actualApi.downloadResearchVideoFile({
          streamUrl: '/api/research/v1/media?p=douyin&t=video&u=over&s=sig',
          fileName: 'over.mp4',
          maxBytes: 10,
        })
      ).rejects.toMatchObject({ code: 'file_too_large' })

      fetchSpy.mockImplementationOnce(
        (_input, init) =>
          new Promise((_resolve, reject) => {
            init?.signal?.addEventListener('abort', () => {
              reject(new DOMException('Aborted', 'AbortError'))
            })
          })
      )
      await expect(
        actualApi.downloadResearchVideoFile({
          streamUrl: '/api/research/v1/media?p=douyin&t=video&u=hang&s=sig',
          fileName: 'hang.mp4',
          maxBytes: 1024,
          timeoutMs: 25,
          idleTimeoutMs: 25,
        })
      ).rejects.toMatchObject({
        code: 'upstream_unavailable',
        retryable: true,
      })
    } finally {
      fetchSpy.mockRestore()
    }
  })
})
