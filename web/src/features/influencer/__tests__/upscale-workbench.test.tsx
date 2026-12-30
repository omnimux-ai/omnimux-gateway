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
import { QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { createAppQueryClient } from '@/lib/query-client'

import { DEFAULT_UPSCALE_OPTIONS } from '../hooks/use-upscale'
import { InfluencerWorkbench } from '../index'
import { rememberUpload } from '../lib/upload-library'
import type { TaskRecord, UpscaleOptionsPayload } from '../types'
import { mockReferenceLayout } from './reference-layout-fixture'

beforeEach(() => {
  mockReferenceLayout()
  vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue(undefined)
  vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => {})
})

const { get, post, authState, toastError, toastSuccess } = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  authState: {
    auth: {
      user: { id: 1, username: 'tester', role: 1 } as {
        id: number
        username: string
        role: number
      } | null,
      accessToken: 'test-token' as string | null,
    },
  },
  toastError: vi.fn(),
  toastSuccess: vi.fn(),
}))

vi.mock('@/lib/api', () => ({
  api: { get, post },
  getSelf: vi.fn().mockResolvedValue({
    success: true,
    data: { id: 1, username: 'tester', role: 1, quota: 1000 },
  }),
}))
vi.mock('@tanstack/react-router', () => ({
  useSearch: () => ({}),
  useNavigate: () => vi.fn(),
}))
vi.mock('@/stores/auth-store', () => ({
  useAuthStore: Object.assign(
    (select: (value: unknown) => unknown) => select(authState),
    { getState: () => authState }
  ),
}))
vi.mock('sonner', () => ({
  toast: {
    error: toastError,
    info: vi.fn(),
    success: toastSuccess,
    warning: vi.fn(),
  },
}))

const SHEET_TASK: TaskRecord = {
  id: 101,
  task_id: 'sheet-source-1',
  action: 'influencer_sheet',
  status: 'SUCCESS',
  submit_time: 1_776_000_100,
  artifacts: [
    {
      key: 'image',
      content_url: 'https://cdn.example.com/character-1.png',
    },
  ],
  properties: {
    input: JSON.stringify({
      tier: 'total',
      selection: { body: ['curvy'] },
      size: '16:9',
      brief: 'Editorial portrait',
    }),
  },
}

const SHEET_TASK_2: TaskRecord = {
  id: 102,
  task_id: 'sheet-source-2',
  action: 'influencer_sheet',
  status: 'SUCCESS',
  submit_time: 1_776_000_050,
  artifacts: [
    {
      key: 'image',
      content_url: 'https://cdn.example.com/character-2.png',
    },
  ],
  properties: {
    input: JSON.stringify({
      tier: 'total',
      selection: { body: ['curvy'] },
      size: '16:9',
      brief: 'Second portrait',
    }),
  },
}

const IMAGE_UPSCALE_TASK: TaskRecord = {
  id: 201,
  task_id: 'upscale-img-1',
  action: 'influencer_upscale',
  status: 'SUCCESS',
  submit_time: 1_776_000_300,
  artifacts: [
    {
      key: 'image',
      content_url: 'https://cdn.example.com/upscaled-img-1.png',
    },
  ],
  properties: {
    origin_model_name: 'nano-banana-3',
    input: JSON.stringify({
      media_type: 'image',
      model: 'nano-banana-3',
      image_url: 'https://cdn.example.com/character-1.png',
      resolution: '4K',
      output_format: 'jpeg',
    }),
  },
}

const VIDEO_UPSCALE_TASK: TaskRecord = {
  id: 202,
  task_id: 'upscale-vid-1',
  action: 'influencer_upscale',
  status: 'SUCCESS',
  submit_time: 1_776_000_400,
  artifacts: [
    {
      key: 'video',
      content_url: 'https://cdn.example.com/upscaled-vid-1.mp4',
    },
  ],
  properties: {
    origin_model_name: 'volc-video-upscale-standard',
    input: JSON.stringify({
      media_type: 'video',
      model: 'volc-video-upscale-standard',
      video_url: 'https://cdn.example.com/raw-vid.mp4',
      resolution_limit: 1080,
      fps: 60,
      bitrate_level: 'high',
      scene: 'short_series',
      enhance_style: 'hd',
    }),
  },
}

const BASE_TAXONOMY = {
  data: {
    success: true,
    data: {
      version: 1,
      source: 'test',
      tier_group: { options: [], comingSoonImageUrls: [] },
      category_priority: [],
      categories: [],
      prompt_map: { tiers: {}, categories: {} },
    },
    etag: 'test',
  },
}

let upscaleOptions: UpscaleOptionsPayload = structuredClone(
  DEFAULT_UPSCALE_OPTIONS
)
let sheetHistory: TaskRecord[] = [SHEET_TASK, SHEET_TASK_2]
let upscaleHistory: TaskRecord[] = [VIDEO_UPSCALE_TASK, IMAGE_UPSCALE_TASK]

function setupApiMock() {
  get.mockImplementation(
    (url: string, config?: { params?: Record<string, unknown> }) => {
      if (url === '/pg/influencer/upscale/options') {
        return Promise.resolve({
          data: { success: true, data: upscaleOptions },
        })
      }
      if (url.includes('/taxonomy')) return Promise.resolve(BASE_TAXONOMY)
      if (url.includes('/pricing')) {
        return Promise.resolve({
          data: { success: true, data: [], vendors: [], group_ratio: {} },
        })
      }
      if (url.includes('/groups')) {
        return Promise.resolve({ data: { success: true, data: {} } })
      }
      if (url.includes('/presets')) {
        return Promise.resolve({ data: { success: true, data: [] } })
      }
      if (url.includes('/task/self')) {
        const params = config?.params ?? {}
        if (params.action === 'influencer_upscale') {
          return Promise.resolve({
            data: {
              success: true,
              data: { items: upscaleHistory, total: upscaleHistory.length },
            },
          })
        }
        if (params.action === 'influencer_sheet') {
          return Promise.resolve({
            data: {
              success: true,
              data: { items: sheetHistory, total: sheetHistory.length },
            },
          })
        }
        return Promise.resolve({
          data: { success: true, data: { items: [], total: 0 } },
        })
      }
      return Promise.resolve({ data: { success: true, data: {} } })
    }
  )
}

function renderWorkbench(onInternalServerError?: () => void) {
  const client = createAppQueryClient(onInternalServerError)
  return {
    client,
    ...render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    ),
  }
}

describe('InfluencerWorkbench HD upscale tab', () => {
  beforeEach(() => {
    localStorage.clear()
    upscaleOptions = structuredClone(DEFAULT_UPSCALE_OPTIONS)
    sheetHistory = [SHEET_TASK, SHEET_TASK_2]
    upscaleHistory = [VIDEO_UPSCALE_TASK, IMAGE_UPSCALE_TASK]
    authState.auth.user = { id: 1, username: 'tester', role: 1 }
    authState.auth.accessToken = 'test-token'
    get.mockReset()
    post.mockReset()
    toastError.mockReset()
    toastSuccess.mockReset()
    setupApiMock()
    post.mockResolvedValue({ data: { task_id: 'upscale-new-1' } })
  })

  it('switches image models, hides resolution/format for 2x sharpen, and trims multi-image selection to 1', async () => {
    const user = userEvent.setup()
    renderWorkbench()

    await user.click(await screen.findByRole('radio', { name: 'HD upscale' }))

    // Default image upscale model is volc-image-upscale (2x sharpen).
    const sharpenRadio = screen.getByRole('radio', { name: '2x sharpen' })
    expect(sharpenRadio).toHaveAttribute('aria-checked', 'true')

    // Switch to nano-banana-3 (Detail enhance) to expose Resolution (2K/4K/8K), Format (PNG/JPEG), and multi-image.
    await user.click(screen.getByRole('radio', { name: 'Detail enhance' }))
    expect(
      screen.getByRole('radiogroup', { name: 'Resolution' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('radiogroup', { name: 'Format' })
    ).toBeInTheDocument()

    // Select 2 history images while Detail enhance (nano-banana-3, max 14) is active.
    await user.click(screen.getByRole('button', { name: 'Add source image' }))
    const picker = await screen.findByRole('complementary', {
      name: 'Select reference images',
    })
    await user.click(
      within(picker).getByRole('button', { name: 'Editorial portrait' })
    )
    await user.click(
      within(picker).getByRole('button', { name: 'Second portrait' })
    )
    await user.click(
      within(picker).getByRole('button', { name: 'Close panel' })
    )
    expect(screen.getAllByRole('button', { name: 'Remove' })).toHaveLength(2)

    // Switch back to volc-image-upscale (2x sharpen): trims to 1 image, hides Resolution/Format and omits read-only Output scale echo.
    expect(sharpenRadio).toHaveTextContent(/^2x sharpen$/)
    await user.click(sharpenRadio)
    expect(screen.getByText('Quality settings')).toBeInTheDocument()
    expect(
      screen.queryByRole('radiogroup', { name: 'Resolution' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('radiogroup', { name: 'Format' })
    ).not.toBeInTheDocument()
    expect(screen.queryByText('Output scale')).not.toBeInTheDocument()
    expect(screen.getAllByRole('button', { name: 'Remove' })).toHaveLength(1)

    // Submitting sends volc-image-upscale without request_id, resolution, or output_format.
    await user.click(screen.getByRole('button', { name: 'Start upscale' }))
    await waitFor(() => expect(post).toHaveBeenCalled())
    const [endpoint, body] = post.mock.calls.find(
      ([url]) => url === '/pg/influencer/upscale'
    ) as [string, Record<string, unknown>]
    expect(endpoint).toBe('/pg/influencer/upscale')
    expect(body).toEqual({
      media_type: 'image',
      model: 'volc-image-upscale',
      image_url: 'https://cdn.example.com/character-1.png',
    })
    expect(body).not.toHaveProperty('request_id')
  })

  it('enforces conditional video parameters and mutual exclusion between resolution and resolution_limit', async () => {
    const user = userEvent.setup()
    rememberUpload(1, {
      kind: 'video',
      url: 'https://cdn.example.com/uploaded-clip.mp4',
      fileName: 'clip.mp4',
      uploadedAt: Date.now(),
      expiresAt: Date.now() + 86_400_000,
      metadata: {
        rawDurationSec: 5,
        durationSec: 5,
        width: 1280,
        height: 720,
        aspectRatio: '16:9',
      },
    })
    renderWorkbench()

    await user.click(await screen.findByRole('radio', { name: 'HD upscale' }))
    await user.click(screen.getByRole('radio', { name: 'Video upscale' }))

    // Default Generative HD hides Scene, Enhance style, Short-edge limit, exposes chip title tooltips, and omits decorative SDR badge.
    expect(screen.queryByText('SDR')).not.toBeInTheDocument()
    expect(
      screen.getByRole('radio', { name: 'Generative HD' })
    ).toHaveAttribute('title', 'Generative HD')
    expect(
      screen.queryByRole('radiogroup', { name: 'Scene' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('radiogroup', { name: 'Enhance style' })
    ).not.toBeInTheDocument()
    const advTrigger = screen.getByRole('button', { name: 'Advanced settings' })
    expect(
      advTrigger.querySelector('.inf-acc-active-dot')
    ).not.toBeInTheDocument()
    await user.click(advTrigger)
    expect(screen.queryByLabelText('Short-edge limit')).not.toBeInTheDocument()

    // Filling Target bitrate marks the Advanced settings trigger with an active indicator dot and uses InputGroup unit addons.
    const initialFpsInput = screen.getByLabelText('FPS')
    expect(initialFpsInput).toHaveAccessibleDescription('fps')
    const initialFpsGroup = initialFpsInput.closest<HTMLElement>(
      '[data-slot="input-group"]'
    )
    expect(initialFpsGroup).not.toBeNull()
    if (initialFpsGroup) {
      expect(within(initialFpsGroup).getByText('fps')).toBeInTheDocument()
    }
    const bitrateInput = screen.getByLabelText('Target bitrate')
    expect(bitrateInput).toHaveAccessibleDescription('kbps')
    const bitrateGroup = bitrateInput.closest<HTMLElement>(
      '[data-slot="input-group"]'
    )
    expect(bitrateGroup).not.toBeNull()
    if (bitrateGroup) {
      expect(within(bitrateGroup).getByText('kbps')).toBeInTheDocument()
    }
    await user.type(bitrateInput, '6000')
    expect(advTrigger.querySelector('.inf-acc-active-dot')).toBeInTheDocument()
    await user.clear(bitrateInput)
    expect(
      advTrigger.querySelector('.inf-acc-active-dot')
    ).not.toBeInTheDocument()

    // Switching to Standard HD shows Scene, Enhance style, and Short-edge limit.
    await user.click(screen.getByRole('radio', { name: /Standard HD/ }))
    expect(
      screen.getByRole('radiogroup', { name: 'Scene' })
    ).toBeInTheDocument()
    expect(
      screen.getByRole('radiogroup', { name: 'Enhance style' })
    ).toBeInTheDocument()

    const limitInput = screen.getByLabelText('Short-edge limit')
    expect(limitInput).toHaveAttribute('placeholder', '128-2160')
    expect(limitInput).toHaveAccessibleDescription('px')
    const limitGroup = limitInput.closest<HTMLElement>(
      '[data-slot="input-group"]'
    )
    expect(limitGroup).not.toBeNull()
    if (limitGroup) {
      expect(within(limitGroup).getByText('px')).toBeInTheDocument()
    }
    await user.type(limitInput, '1080')
    expect(screen.getByRole('radio', { name: '720P' })).toHaveAttribute(
      'aria-checked',
      'false'
    )

    await user.click(screen.getByRole('radio', { name: '1080P' }))
    expect((limitInput as HTMLInputElement).value).toBe('')

    // Switch back to short-edge limit + Scene + Enhance style + FPS, select clip, and verify range check + submit.
    await user.type(limitInput, '900')
    await user.click(screen.getByRole('radio', { name: 'Short series' }))
    await user.click(screen.getByRole('radio', { name: 'Natural' }))

    await user.click(screen.getByRole('button', { name: 'Add source video' }))
    const picker = await screen.findByRole('complementary', {
      name: 'Select reference videos',
    })
    await user.click(within(picker).getByRole('button', { name: 'clip.mp4' }))

    const fpsInput = screen.getByLabelText('FPS')
    await user.type(fpsInput, '5')
    await user.click(screen.getByRole('button', { name: 'Start upscale' }))
    expect(toastError).toHaveBeenCalledWith('FPS must be between 15 and 120')
    expect(post).not.toHaveBeenCalled()

    await user.clear(fpsInput)
    await user.type(fpsInput, '60')
    await user.click(screen.getByRole('button', { name: 'Start upscale' }))
    await waitFor(() => expect(post).toHaveBeenCalled())
    const [, body] = post.mock.calls.find(
      ([url]) => url === '/pg/influencer/upscale'
    ) as [string, Record<string, unknown>]
    expect(body).toEqual({
      media_type: 'video',
      model: 'volc-video-upscale-standard',
      video_url: 'https://cdn.example.com/uploaded-clip.mp4',
      resolution_limit: 900,
      fps: 60,
      scene: 'short_series',
      enhance_style: 'natural',
    })
    expect(body).not.toHaveProperty('resolution')
    expect(body).not.toHaveProperty('request_id')
  })

  it('disables unavailable modes cleanly and prompts login for guests', async () => {
    const user = userEvent.setup()
    upscaleOptions = {
      ...structuredClone(DEFAULT_UPSCALE_OPTIONS),
      availability: { image_upscale: true, video_upscale: false },
      upscale: {
        ...DEFAULT_UPSCALE_OPTIONS.upscale,
        video: {
          ...DEFAULT_UPSCALE_OPTIONS.upscale.video,
          models: DEFAULT_UPSCALE_OPTIONS.upscale.video.models.map((item) => ({
            ...item,
            available: false,
          })),
        },
      },
    }
    const { unmount } = renderWorkbench()

    await user.click(await screen.findByRole('radio', { name: 'HD upscale' }))
    await user.click(screen.getByRole('radio', { name: 'Video upscale' }))

    const generativeRadio = screen.getByRole('radio', { name: 'Generative HD' })
    await waitFor(() => expect(generativeRadio).toBeDisabled())
    expect(generativeRadio).toHaveAttribute('aria-checked', 'false')
    expect(generativeRadio).toHaveAttribute('title', 'Currently unavailable')
    expect(generativeRadio).toHaveAccessibleDescription('Currently unavailable')
    expect(
      screen.queryByRole('radiogroup', { name: 'Resolution' })
    ).not.toBeInTheDocument()

    const startBtn = screen.getByRole('button', {
      name: 'Temporarily unavailable',
    })
    expect(startBtn).toBeDisabled()
    expect(startBtn).toHaveAttribute(
      'title',
      'Video upscale is temporarily unavailable'
    )

    unmount()

    // Guest visitor sees interactive preview controls and opens LoginGateDialog on submit.
    authState.auth.user = null
    authState.auth.accessToken = null
    renderWorkbench()
    await user.click(await screen.findByRole('radio', { name: 'HD upscale' }))
    const guestStart = screen.getByRole('button', { name: 'Log in' })
    expect(guestStart).toBeEnabled()
    await user.click(guestStart)
    expect(
      await screen.findByRole('dialog', { name: 'Log in to generate' })
    ).toBeInTheDocument()
    expect(post).not.toHaveBeenCalled()
  })

  it('shows loading skeleton while options are pending and supports retry after error', async () => {
    const user = userEvent.setup()
    let resolvePending!: (value: unknown) => void
    let failCount = 0

    get.mockImplementation((url: string) => {
      if (url === '/pg/influencer/upscale/options') {
        if (failCount === 0) {
          return new Promise((resolve) => {
            resolvePending = resolve
          })
        }
        return Promise.resolve({
          data: { success: true, data: upscaleOptions },
        })
      }
      if (url.includes('/taxonomy')) return Promise.resolve(BASE_TAXONOMY)
      if (url.includes('/pricing')) {
        return Promise.resolve({
          data: { success: true, data: [], vendors: [], group_ratio: {} },
        })
      }
      if (url.includes('/groups')) {
        return Promise.resolve({ data: { success: true, data: {} } })
      }
      if (url.includes('/presets')) {
        return Promise.resolve({ data: { success: true, data: [] } })
      }
      if (url.includes('/task/self')) {
        return Promise.resolve({
          data: { success: true, data: { items: [], total: 0 } },
        })
      }
      return Promise.resolve({ data: { success: true, data: {} } })
    })

    const { unmount } = renderWorkbench()
    await user.click(await screen.findByRole('radio', { name: 'HD upscale' }))

    // While pending: skeleton placeholder shown, zero "Currently unavailable" flash.
    expect(screen.getByLabelText('Loading upscale options')).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Loading upscale options' })
    ).toBeDisabled()
    expect(screen.queryByText('Currently unavailable')).not.toBeInTheDocument()

    resolvePending({ data: { success: true, data: upscaleOptions } })
    expect(
      await screen.findByRole('radio', { name: 'Detail enhance' })
    ).toBeEnabled()
    unmount()

    // Error state (including HTTP 500) keeps /influencer mounted instead of redirecting to /500, shows Retry, and recovers on click.
    failCount = 1
    let shouldFail = true
    const onInternalServerError = vi.fn()
    get.mockImplementation((url: string) => {
      if (url === '/pg/influencer/upscale/options') {
        if (shouldFail) {
          return Promise.reject({
            isAxiosError: true,
            response: { status: 500, data: { message: 'internal error' } },
          })
        }
        return Promise.resolve({
          data: { success: true, data: upscaleOptions },
        })
      }
      if (url.includes('/taxonomy')) return Promise.resolve(BASE_TAXONOMY)
      if (url.includes('/pricing')) {
        return Promise.resolve({
          data: { success: true, data: [], vendors: [], group_ratio: {} },
        })
      }
      if (url.includes('/groups')) {
        return Promise.resolve({ data: { success: true, data: {} } })
      }
      if (url.includes('/presets')) {
        return Promise.resolve({ data: { success: true, data: [] } })
      }
      if (url.includes('/task/self')) {
        return Promise.resolve({
          data: { success: true, data: { items: [], total: 0 } },
        })
      }
      return Promise.resolve({ data: { success: true, data: {} } })
    })

    renderWorkbench(onInternalServerError)
    await user.click(await screen.findByRole('radio', { name: 'HD upscale' }))

    const retryBtn = await screen.findByRole(
      'button',
      { name: 'Retry' },
      { timeout: 4000 }
    )
    expect(onInternalServerError).not.toHaveBeenCalled()
    expect(
      screen.getByText('Failed to load upscale options')
    ).toBeInTheDocument()

    shouldFail = false
    await user.click(retryBtn)
    expect(
      await screen.findByRole('radio', { name: 'Detail enhance' })
    ).toBeEnabled()
  })

  it('renders upscale history items, supports preview handoff via HD upscale, and restores parameters on Regenerate', async () => {
    const user = userEvent.setup()
    renderWorkbench()

    await user.click(await screen.findByRole('radio', { name: 'History' }))
    const cards = await waitFor(() => {
      const found = document.querySelectorAll('.inf-card')
      expect(found.length).toBe(4)
      return found
    })

    // 1. Open image sheet card preview and hand off to HD upscale.
    const sheetCard = [...cards].find((el) =>
      el.querySelector('img[src*="character-1.png"]')
    ) as HTMLElement
    expect(sheetCard).toBeTruthy()
    await user.click(sheetCard)
    const preview = await screen.findByRole('dialog', { name: 'Preview' })
    await user.click(
      within(preview).getByRole('button', { name: 'HD upscale' })
    )

    expect(screen.getByRole('radio', { name: 'HD upscale' })).toHaveAttribute(
      'aria-checked',
      'true'
    )
    await user.click(screen.getByRole('button', { name: 'Start upscale' }))
    await waitFor(() => expect(post).toHaveBeenCalledTimes(1))
    expect(post.mock.calls[0][1]).toEqual({
      media_type: 'image',
      model: 'volc-image-upscale',
      source_task_id: 'sheet-source-1',
    })

    // 2. Open video upscale history card and click Regenerate to restore Standard HD + limit + FPS + Scene + Style.
    await user.click(screen.getByRole('radio', { name: 'History' }))
    const refreshedCards = await waitFor(() => {
      const found = document.querySelectorAll('.inf-card')
      expect(found.length).toBeGreaterThanOrEqual(4)
      return found
    })
    const videoUpscaleCard = [...refreshedCards].find((el) =>
      el.querySelector('video[src*="upscaled-vid-1.mp4"]')
    ) as HTMLElement
    expect(videoUpscaleCard).toBeTruthy()
    await user.click(videoUpscaleCard)
    const vidDialog = await screen.findByRole('dialog', { name: 'Preview' })
    expect(within(vidDialog).getByText('Video upscale')).toBeInTheDocument()
    expect(within(vidDialog).getByText('1,080 px')).toBeInTheDocument()
    await user.click(
      within(vidDialog).getByRole('button', { name: 'Regenerate' })
    )

    expect(screen.getByRole('radio', { name: 'HD upscale' })).toHaveAttribute(
      'aria-checked',
      'true'
    )
    expect(screen.getByRole('radio', { name: /Standard HD/ })).toHaveAttribute(
      'aria-checked',
      'true'
    )
    expect(screen.getByRole('radio', { name: 'Short series' })).toHaveAttribute(
      'aria-checked',
      'true'
    )
  })

  it('enforces updated upscale fallback bounds, validates video containers, and uploads >100 MiB MKV via fallback MIME', async () => {
    const volcImg = DEFAULT_UPSCALE_OPTIONS.upscale.image.models.find(
      (item) => item.id === 'volc-image-upscale'
    )
    expect(volcImg).toMatchObject({
      min_width: 50,
      max_width: 2128,
      min_height: 50,
      max_height: 4064,
    })
    expect(DEFAULT_UPSCALE_OPTIONS.upscale.video.max_input_bytes).toBe(
      200 * 1024 * 1024
    )
    expect(DEFAULT_UPSCALE_OPTIONS.upscale.video.max_input_seconds).toBe(600)

    const user = userEvent.setup()
    post.mockImplementation((url: string) => {
      if (url === '/api/v1/files/upload/presign') {
        return Promise.reject({ response: { status: 501 } })
      }
      if (url === '/api/v1/files/upload/stream') {
        return Promise.resolve({
          data: {
            success: true,
            data: { file_url: 'https://cdn.example.com/uploaded-150m.mkv' },
          },
        })
      }
      return Promise.resolve({ data: { task_id: 'upscale-mkv-1' } })
    })

    renderWorkbench()
    await user.click(await screen.findByRole('radio', { name: 'HD upscale' }))
    await user.click(screen.getByRole('radio', { name: 'Video upscale' }))

    const fileInput = screen
      .getByRole('button', { name: 'Add source video' })
      .closest('.inf-slot')
      ?.querySelector('input[type="file"]') as HTMLInputElement
    expect(fileInput).toBeTruthy()

    // Unsupported container (.webm) is rejected client-side.
    const badContainer = new File(['bad'], 'clip.webm', { type: 'video/webm' })
    fireEvent.change(fileInput, { target: { files: [badContainer] } })
    expect(toastError).toHaveBeenCalledWith('Unsupported video container')

    // Over 200 MiB file is rejected client-side.
    const oversize = new File(['big'], 'too-big.mkv', { type: '' })
    Object.defineProperty(oversize, 'size', { value: 201 * 1024 * 1024 })
    fireEvent.change(fileInput, { target: { files: [oversize] } })
    expect(toastError).toHaveBeenCalledWith('Video exceeds the 200 MB limit')

    // 150 MiB MKV with empty file.type normalizes to video/x-matroska on presign and falls back cleanly.
    const validMkv = new File(['mkv'], 'clip.mkv', { type: '' })
    Object.defineProperty(validMkv, 'size', { value: 150 * 1024 * 1024 })
    fireEvent.change(fileInput, { target: { files: [validMkv] } })

    await waitFor(() =>
      expect(
        post.mock.calls.some(([url]) => url === '/api/v1/files/upload/stream')
      ).toBe(true)
    )
    const presignCall = post.mock.calls.find(
      ([url]) => url === '/api/v1/files/upload/presign'
    )
    expect(presignCall?.[1]).toMatchObject({
      file_name: 'clip.mkv',
      mime_type: 'video/x-matroska',
      file_size: 150 * 1024 * 1024,
    })

    await user.click(screen.getByRole('button', { name: 'Start upscale' }))
    await waitFor(() =>
      expect(
        post.mock.calls.some(([url]) => url === '/pg/influencer/upscale')
      ).toBe(true)
    )
    expect(
      post.mock.calls.find(([url]) => url === '/pg/influencer/upscale')?.[1]
    ).toMatchObject({
      media_type: 'video',
      model: 'volc-video-upscale-gen',
      video_url: 'https://cdn.example.com/uploaded-150m.mkv',
    })
  })

  it('reconciles stale video fields on background options refetch, handles 403 quota paywall, and deletes failed upscale history', async () => {
    const failedUpscaleTask: TaskRecord = {
      id: 105,
      task_id: 'upscale-failed-quota',
      action: 'influencer_upscale',
      status: 'FAILURE',
      fail_reason: 'Insufficient user quota',
      submit_time: 1_776_000_050,
      properties: {
        input: JSON.stringify({
          media_type: 'image',
          model: 'nano-banana-3',
          image_url: 'https://cdn.example.com/character-1.png',
          resolution: '2K',
          output_format: 'png',
        }),
      },
    }
    upscaleHistory = [failedUpscaleTask]
    rememberUpload(1, {
      kind: 'video',
      url: 'https://cdn.example.com/uploaded-clip.mp4',
      fileName: 'clip.mp4',
      uploadedAt: Date.now(),
      expiresAt: Date.now() + 86_400_000,
    })

    const user = userEvent.setup()
    const { client } = renderWorkbench()

    // Check failed upscale card renders quota action and can be previewed + deleted.
    await user.click(await screen.findByRole('radio', { name: 'History' }))
    expect(
      await screen.findByText('Insufficient user quota')
    ).toBeInTheDocument()
    const topUpBtn = screen.getByRole('button', { name: 'Top up' })
    const failedCard = topUpBtn.closest('.inf-card') as HTMLElement
    await user.click(
      within(failedCard).getByRole('button', { name: 'Preview' })
    )
    const dialog = await screen.findByRole('dialog', { name: 'Preview' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete' }))
    const confirmDialog = await screen.findByRole('alertdialog', {
      name: 'Delete',
    })
    await user.click(
      within(confirmDialog).getByRole('button', { name: 'Delete' })
    )
    expect(toastSuccess).toHaveBeenCalledWith('Removed from gallery')

    // Select Standard HD with standard-only options, then swap availability on refetch -> clears stale fields.
    await user.click(screen.getByRole('radio', { name: 'HD upscale' }))
    await user.click(screen.getByRole('radio', { name: 'Video upscale' }))
    await user.click(screen.getByRole('radio', { name: /Standard HD/ }))
    await user.click(screen.getByRole('button', { name: 'Advanced settings' }))
    await user.type(screen.getByLabelText('Short-edge limit'), '900')
    await user.click(screen.getByRole('radio', { name: 'Short series' }))
    await user.click(screen.getByRole('radio', { name: 'Natural' }))

    upscaleOptions = {
      ...structuredClone(DEFAULT_UPSCALE_OPTIONS),
      upscale: {
        ...structuredClone(DEFAULT_UPSCALE_OPTIONS.upscale),
        video: {
          ...structuredClone(DEFAULT_UPSCALE_OPTIONS.upscale.video),
          models: DEFAULT_UPSCALE_OPTIONS.upscale.video.models.map((item) =>
            item.id === 'volc-video-upscale-standard'
              ? { ...item, available: false }
              : item
          ),
        },
      },
    }
    await client.invalidateQueries({
      queryKey: ['influencer', 'upscale-options'],
    })
    await waitFor(() =>
      expect(
        screen.getByRole('radio', { name: /Generative HD/ })
      ).toHaveAttribute('aria-checked', 'true')
    )

    await user.click(screen.getByRole('button', { name: 'Add source video' }))
    const picker = await screen.findByRole('complementary', {
      name: 'Select reference videos',
    })
    await user.click(within(picker).getByRole('button', { name: 'clip.mp4' }))

    // Simulate 403 insufficient_user_quota -> opens paywall without toast error, and verify clean payload.
    post.mockRejectedValueOnce({
      response: {
        status: 403,
        data: {
          error: {
            code: 'insufficient_user_quota',
            message: 'Insufficient user quota',
          },
        },
      },
    })
    await user.click(screen.getByRole('button', { name: 'Start upscale' }))
    expect(
      await screen.findByRole('dialog', {
        name: 'Top up to continue this generation',
      })
    ).toBeInTheDocument()
    expect(toastError).not.toHaveBeenCalled()
    expect(post).toHaveBeenCalledWith(
      '/pg/influencer/upscale',
      {
        media_type: 'video',
        model: 'volc-video-upscale-gen',
        video_url: 'https://cdn.example.com/uploaded-clip.mp4',
        resolution: '720p',
      },
      expect.anything()
    )
  })

  it('renders estimated credits on GenerateBar when billing_quote is provided and hides them when missing or video duration is unknown', async () => {
    rememberUpload(1, {
      kind: 'video',
      url: 'https://cdn.example.com/clip-with-duration.mp4',
      fileName: 'clip-with-duration.mp4',
      metadata: {
        durationSec: 10,
        rawDurationSec: 10,
        width: 1080,
        height: 1920,
        aspectRatio: '9:16',
      },
      uploadedAt: Date.now(),
      expiresAt: Date.now() + 86_400_000,
    })

    const user = userEvent.setup()
    upscaleOptions = {
      ...structuredClone(DEFAULT_UPSCALE_OPTIONS),
      upscale: {
        image: {
          ...DEFAULT_UPSCALE_OPTIONS.upscale.image,
          models: DEFAULT_UPSCALE_OPTIONS.upscale.image.models.map((item) =>
            item.id === 'volc-image-upscale'
              ? {
                  ...item,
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
              : item
          ),
        },
        video: {
          ...DEFAULT_UPSCALE_OPTIONS.upscale.video,
          models: DEFAULT_UPSCALE_OPTIONS.upscale.video.models.map((item) =>
            item.id === 'volc-video-upscale-gen'
              ? {
                  ...item,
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
                            unit_usd: 0.006127,
                          },
                          {
                            tier: '1080p_30',
                            when: { resolution: '1080p', fps_tier: 'lte30' },
                            unit_usd: 0.012255,
                          },
                        ],
                      },
                    },
                  },
                }
              : item
          ),
        },
      },
    }

    const firstRender = renderWorkbench()

    await user.click(await screen.findByRole('radio', { name: 'HD upscale' }))
    const startBtn = screen.getByRole('button', { name: /Start upscale/ })
    // Default model volc-image-upscale (2x sharpen) shows ✦ 0.0088.
    expect(await screen.findByText('✦ 0.0088')).toBeInTheDocument()

    // Switch to Detail enhance (nano-banana-3) with no billing_quote -> omits credits.
    await user.click(screen.getByRole('radio', { name: 'Detail enhance' }))
    expect(within(startBtn).queryByText(/✦/)).not.toBeInTheDocument()

    // Switch to Video upscale without video duration -> omits credits cleanly.
    await user.click(screen.getByRole('radio', { name: 'Video upscale' }))
    expect(
      within(screen.getByRole('button', { name: 'Start upscale' })).queryByText(
        /✦/
      )
    ).not.toBeInTheDocument()

    // Pick uploaded 10s clip -> renders 720p 10s quote (0.006127 * 10 * 10 = 0.6127).
    await user.click(screen.getByRole('button', { name: 'Add source video' }))
    const picker = await screen.findByRole('complementary', {
      name: 'Select reference videos',
    })
    await user.click(
      within(picker).getByRole('button', { name: 'clip-with-duration.mp4' })
    )
    expect(await screen.findByText('✦ 0.6127')).toBeInTheDocument()

    // Switch resolution to 1080P -> updates quote (0.012255 * 10 * 10 = 1.2255 -> 1.23).
    await user.click(screen.getByRole('radio', { name: '1080P' }))
    expect(await screen.findByText('✦ 1.23')).toBeInTheDocument()

    // Submitting passes quoted credits (1.23) into submitGeneration / insufficient-quota paywall.
    post.mockRejectedValueOnce({
      response: {
        status: 403,
        data: {
          error: {
            code: 'insufficient_user_quota',
            message: 'Insufficient user quota',
          },
        },
      },
    })
    await user.click(screen.getByRole('button', { name: /Start upscale/ }))
    const paywall = await screen.findByRole('dialog', {
      name: 'Top up to continue this generation',
    })
    expect(within(paywall).getByText('1.23')).toBeInTheDocument()
    await user.click(
      within(paywall).getByRole('button', { name: 'Back to editor' })
    )

    // Video upload lacking durationSec hides quote even when billing_quote is configured.
    rememberUpload(1, {
      kind: 'video',
      url: 'https://cdn.example.com/clip-no-duration.mp4',
      fileName: 'clip-no-duration.mp4',
      uploadedAt: Date.now(),
      expiresAt: Date.now() + 86_400_000,
    })
    await user.click(
      screen.getByRole('button', { name: 'Replace Add source video' })
    )
    const picker2 = await screen.findByRole('complementary', {
      name: 'Select reference videos',
    })
    await user.click(
      within(picker2).getByRole('button', { name: 'clip-no-duration.mp4' })
    )
    expect(
      within(screen.getByRole('button', { name: 'Start upscale' })).queryByText(
        /✦/
      )
    ).not.toBeInTheDocument()

    // Unavailable state hides quote even when billing_quote is attached.
    firstRender.unmount()
    upscaleOptions = {
      ...upscaleOptions,
      availability: { image_upscale: true, video_upscale: false },
    }
    const unavailableRender = renderWorkbench()
    await user.click(await screen.findByRole('radio', { name: 'HD upscale' }))
    await user.click(screen.getByRole('radio', { name: 'Video upscale' }))
    expect(
      within(
        screen.getByRole('button', { name: 'Temporarily unavailable' })
      ).queryByText(/✦/)
    ).not.toBeInTheDocument()
    unavailableRender.unmount()

    // Guest state hides quote even when billing_quote is attached.
    authState.auth.user = null
    authState.auth.accessToken = null
    renderWorkbench()
    await user.click(await screen.findByRole('radio', { name: 'HD upscale' }))
    await user.click(screen.getByRole('radio', { name: '2x sharpen' }))
    expect(
      within(screen.getByRole('button', { name: 'Log in' })).queryByText(/✦/)
    ).not.toBeInTheDocument()
  })
})
