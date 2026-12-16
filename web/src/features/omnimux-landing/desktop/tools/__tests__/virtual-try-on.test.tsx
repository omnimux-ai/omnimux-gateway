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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { StrictMode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { PricingModel } from '@/features/pricing/types'

import { ToolsHubPage } from '../tools-hub-page'
import { VirtualTryOnPage } from '../virtual-try-on-page'

const mockNavigate = vi.fn()
const mockApiGet = vi.fn()
const mockApiPost = vi.fn()
const authState = { user: null as { id: number; username: string } | null }

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => mockNavigate,
  Link: (props: {
    to: string
    className?: string
    children: React.ReactNode
  }) => (
    <a href={props.to} className={props.className}>
      {props.children}
    </a>
  ),
}))
vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (select: (state: { auth: typeof authState }) => unknown) =>
    select({ auth: authState }),
}))
vi.mock('@/hooks/use-sidebar-config', () => ({
  useIsSidebarModuleVisible: () => false,
}))
vi.mock('@/lib/chatwoot', () => ({
  syncChatwootLocale: vi.fn(),
}))
vi.mock('@/lib/api', () => ({
  api: {
    get: (...args: unknown[]) => mockApiGet(...args),
    post: (...args: unknown[]) => mockApiPost(...args),
  },
}))

function makeModel(overrides: Partial<PricingModel>): PricingModel {
  return {
    id: 1,
    model_name: 'gpt-image-2.6',
    quota_type: 1,
    model_ratio: 0,
    completion_ratio: 0,
    enable_groups: ['default'],
    ...overrides,
  }
}

const GPT_IMAGE_26 = makeModel({
  id: 101,
  model_name: 'gpt-image-2.6',
  contract: {
    model_id: 'gpt-image-2.6',
    family: 'image',
    aspect_ratios: ['1:1', '3:4', '16:9'],
    reference_images: {
      min: 0,
      max: 16,
      formats: ['png', 'jpeg'],
      max_bytes_each: 20 * 1024 * 1024,
    },
    operations: [
      {
        id: 'image_to_image',
        executable: true,
        inputs: [
          { slot: 'prompt', type: 'text', required: true },
          {
            slot: 'reference_image',
            type: 'image',
            required: true,
            min: 1,
            max: 16,
            allowedMimes: ['png', 'jpeg'],
            maxSizeMb: 20,
          },
        ],
        parameters: [
          {
            name: 'aspect_ratio',
            type: 'enum',
            enum: ['1:1', '3:4', '16:9'],
            default: '1:1',
          },
        ],
        output: { type: 'image' },
      },
    ],
  },
})

const STRICT_TRYON_MODEL = makeModel({
  id: 106,
  model_name: 'gemini-3.1-flash-image',
  contract: {
    model_id: 'gemini-3.1-flash-image',
    family: 'image',
    aspect_ratios: ['1:1', '3:4', '16:9'],
    reference_images: {
      min: 0,
      max: 14,
      formats: ['png', 'jpeg'],
      max_bytes_each: 7 * 1024 * 1024,
    },
    operations: [
      {
        id: 'image_to_image',
        executable: true,
        inputs: [
          { slot: 'prompt', type: 'text', required: true },
          {
            slot: 'reference_image',
            type: 'image',
            required: true,
            min: 1,
            max: 14,
            allowedMimes: ['png', 'jpeg'],
            maxSizeMb: 7,
          },
        ],
        parameters: [
          {
            name: 'aspect_ratio',
            type: 'enum',
            enum: ['1:1', '3:4', '16:9'],
            default: '1:1',
          },
        ],
        output: { type: 'image' },
      },
    ],
  },
})

const MUSE_PERMISSIVE_MODEL = makeModel({
  id: 107,
  model_name: 'muse-image',
  contract: {
    model_id: 'muse-image',
    family: 'image',
    aspect_ratios: ['1:1', '3:4'],
    reference_images: {
      min: 0,
      max: 10,
      formats: ['png', 'jpeg', 'gif'],
      max_bytes_each: 40 * 1024 * 1024,
    },
    operations: [
      {
        id: 'image_to_image',
        executable: true,
        inputs: [
          { slot: 'prompt', type: 'text', required: true },
          {
            slot: 'reference_image',
            type: 'image',
            required: true,
            min: 1,
            max: 10,
            allowedMimes: ['png', 'jpeg', 'gif'],
            maxSizeMb: 40,
          },
        ],
        parameters: [
          {
            name: 'aspect_ratio',
            type: 'enum',
            enum: ['1:1', '3:4'],
            default: '3:4',
          },
        ],
        output: { type: 'image' },
      },
    ],
  },
})

const SEEDREAM_5_0_PRO = makeModel({
  id: 105,
  model_name: 'seedream-5-0-pro',
  contract: {
    model_id: 'seedream-5-0-pro',
    family: 'image',
    aspect_ratios: ['1:1', '3:4'],
    operations: [
      {
        id: 'image_to_image',
        executable: true,
        inputs: [
          { slot: 'prompt', type: 'text', required: true },
          {
            slot: 'reference_image',
            type: 'image',
            required: true,
            min: 2,
            max: 10,
          },
        ],
        parameters: [
          {
            name: 'aspect_ratio',
            type: 'enum',
            enum: ['1:1', '3:4'],
            default: '1:1',
          },
        ],
        output: { type: 'image' },
      },
    ],
  },
})

const SUNBURST_SINGLE_REF = makeModel({
  id: 103,
  model_name: 'gpt-image-2.5-sunburst',
  contract: {
    model_id: 'gpt-image-2.5-sunburst',
    family: 'image',
    operations: [
      {
        id: 'image_to_image',
        executable: true,
        inputs: [
          { slot: 'prompt', type: 'text', required: true },
          {
            slot: 'reference_image',
            type: 'image',
            required: true,
            min: 1,
            max: 1,
          },
        ],
        parameters: [],
        output: { type: 'image' },
      },
    ],
  },
})

const SEEDREAM_TEXT_ONLY = makeModel({
  id: 102,
  model_name: 'seedream-5-5',
  contract: {
    model_id: 'seedream-5-5',
    family: 'image',
    operations: [
      {
        id: 'text_to_image',
        executable: true,
        inputs: [{ slot: 'prompt', type: 'text', required: true }],
        parameters: [],
        output: { type: 'image' },
      },
    ],
  },
})

function renderWithQuery(node: React.ReactNode) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>{node}</QueryClientProvider>
  )
}

describe('AI Virtual Try-On page', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    authState.user = null
    sessionStorage.clear()
    vi.stubGlobal('URL', {
      ...URL,
      createObjectURL: vi
        .fn()
        .mockReturnValueOnce('blob:model-photo')
        .mockReturnValueOnce('blob:garment-photo')
        .mockReturnValue('blob:extra-photo'),
      revokeObjectURL: vi.fn(),
    })
  })

  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it('lists only multi-ref models, validates missing slots before upload, and submits both images to /pg/images/edits', async () => {
    authState.user = { id: 9, username: 'stylist' }
    let uploadSeq = 0

    mockApiGet.mockImplementation(async (url: string) => {
      if (url === '/api/pricing') {
        return {
          data: {
            success: true,
            data: [
              SEEDREAM_TEXT_ONLY,
              SUNBURST_SINGLE_REF,
              GPT_IMAGE_26,
              SEEDREAM_5_0_PRO,
            ],
            usable_group: { default: 'Standard' },
            group_ratio: { default: 1 },
          },
        }
      }
      if (url === '/api/task/self') {
        return {
          data: {
            success: true,
            data: {
              items: [
                {
                  task_id: 'task_tryon_1',
                  status: 'SUCCESS',
                  progress: '100%',
                  properties: { origin_model_name: 'gpt-image-2.6' },
                },
              ],
            },
          },
        }
      }
      if (url === '/api/task/task_tryon_1/artifacts') {
        return {
          data: {
            success: true,
            data: {
              artifacts: [
                {
                  key: 'image',
                  type: 'image',
                  content_url: 'https://cdn.example.com/tryon-result.png',
                },
              ],
            },
          },
        }
      }
      return { data: { success: true } }
    })

    mockApiPost.mockImplementation(async (url: string) => {
      if (url === '/api/v1/files/upload/stream') {
        uploadSeq += 1
        return {
          data: {
            success: true,
            data: {
              file_url:
                uploadSeq === 1
                  ? 'https://cdn.example.com/model.png'
                  : 'https://cdn.example.com/garment.png',
            },
          },
        }
      }
      if (url === '/pg/images/edits') {
        return { data: { task_id: 'task_tryon_1' } }
      }
      return { data: {} }
    })

    const user = userEvent.setup()
    const { container } = renderWithQuery(<VirtualTryOnPage locale='zh-CN' />)

    const modelSelect = await screen.findByLabelText(/推理模型/)
    await user.click(modelSelect)
    const optionValues = screen
      .getAllByRole('option')
      .map((opt) => opt.textContent?.trim())
    expect(optionValues).toEqual(['gpt-image-2.6', 'seedream-5-0-pro'])
    await user.click(screen.getByRole('option', { name: 'gpt-image-2.6' }))
    expect(screen.getByLabelText(/画幅比例/)).toHaveTextContent('3:4')

    // Missing both uploads blocks submission before network calls.
    fireEvent.click(screen.getByRole('button', { name: '生成试穿效果' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      '请同时上传模特人像图与服装参考图'
    )
    expect(mockApiPost).not.toHaveBeenCalled()

    // Switch to full-outfit mode and upload both images.
    fireEvent.click(screen.getByRole('tab', { name: '整套穿搭' }))
    const modelInput = screen.getByLabelText('选择模特图')
    const garmentInput = screen.getByLabelText('选择服装图')

    fireEvent.change(modelInput, {
      target: {
        files: [
          new File([new Uint8Array([1])], 'model.png', { type: 'image/png' }),
        ],
      },
    })
    fireEvent.change(garmentInput, {
      target: {
        files: [
          new File([new Uint8Array([2])], 'outfit.png', { type: 'image/png' }),
        ],
      },
    })
    fireEvent.change(screen.getByLabelText(/穿搭补充描述/), {
      target: { value: 'linen jacket natural folds' },
    })

    fireEvent.click(screen.getByRole('button', { name: '生成试穿效果' }))

    await waitFor(() => {
      expect(mockApiPost).toHaveBeenCalledWith(
        '/pg/images/edits',
        expect.objectContaining({
          model: 'gpt-image-2.6',
          aspect_ratio: '3:4',
          images: [
            'https://cdn.example.com/model.png',
            'https://cdn.example.com/garment.png',
          ],
          prompt: expect.stringContaining('complete outfit'),
        }),
        expect.anything()
      )
    })

    expect(
      await screen.findByRole('link', { name: '下载成片' })
    ).toHaveAttribute('href', 'https://cdn.example.com/tryon-result.png')
    expect(screen.getByAltText('试穿换装效果')).toHaveAttribute(
      'src',
      'https://cdn.example.com/tryon-result.png'
    )
    expect(
      screen.getByRole('link', { name: '去写入 Amazon 合规标记' })
    ).toHaveAttribute('href', '/zh/tools/synthetic-performer-tagger')

    // Clearing the model slot after generation falls back to the built-in real model photo.
    fireEvent.click(screen.getAllByRole('button', { name: '移除' })[0])
    const fallbackBefore = screen.getByAltText(
      '原始模特造型'
    ) as HTMLImageElement
    expect(fallbackBefore.getAttribute('src')).toBeTruthy()
    expect(fallbackBefore.getAttribute('src')).not.toBe('blob:model-photo')
    expect(screen.getByAltText('试穿换装效果')).toHaveAttribute(
      'src',
      'https://cdn.example.com/tryon-result.png'
    )
    expect(container.querySelectorAll('.tool-compare-layer svg')).toHaveLength(
      0
    )
  })

  it('preserves mode, model, ratio, and styling note in StrictMode across /sign-in redirect', async () => {
    mockApiGet.mockResolvedValue({
      data: {
        success: true,
        data: [GPT_IMAGE_26, SEEDREAM_5_0_PRO],
        usable_group: {},
        group_ratio: {},
      },
    })

    const user = userEvent.setup()
    const first = renderWithQuery(
      <StrictMode>
        <VirtualTryOnPage locale='en' />
      </StrictMode>
    )
    const modelSelect = await screen.findByLabelText(/Try-on model/)
    await user.click(modelSelect)
    await user.click(
      await screen.findByRole('option', { name: 'seedream-5-0-pro' })
    )
    fireEvent.click(screen.getByRole('tab', { name: 'Full outfit' }))
    fireEvent.change(screen.getByRole('textbox'), {
      target: { value: 'tucked blazer styling' },
    })

    fireEvent.click(screen.getByRole('button', { name: 'Sign in to generate' }))
    expect(mockNavigate).toHaveBeenCalledWith({
      href: '/sign-in?redirect=%2Ftools%2Fvirtual-try-on',
    })
    first.unmount()

    renderWithQuery(
      <StrictMode>
        <VirtualTryOnPage locale='en' />
      </StrictMode>
    )
    const restoredModel = await screen.findByLabelText(/Try-on model/)
    expect(restoredModel).toHaveTextContent('seedream-5-0-pro')
    expect(screen.getByRole('tab', { name: 'Full outfit' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect((screen.getByRole('textbox') as HTMLTextAreaElement).value).toBe(
      'tucked blazer styling'
    )
  })

  it('displays AI Virtual Try-On card in /tools hub under image category', () => {
    renderWithQuery(<ToolsHubPage locale='en' />)
    fireEvent.click(screen.getByRole('tab', { name: 'Image Creation' }))
    const main = screen.getByRole('main')
    expect(within(main).getByText('AI Virtual Try-On')).toBeInTheDocument()
  })

  it('re-screens selected files on model switch and direct upload rejections before network calls', async () => {
    authState.user = { id: 9, username: 'stylist' }
    mockApiGet.mockResolvedValue({
      data: {
        success: true,
        data: [STRICT_TRYON_MODEL, MUSE_PERMISSIVE_MODEL],
        usable_group: { default: 'Standard' },
        group_ratio: { default: 1 },
      },
    })

    const user = userEvent.setup()
    renderWithQuery(<VirtualTryOnPage locale='zh-CN' />)
    const modelSelect = await screen.findByLabelText(/推理模型/)
    expect(modelSelect).toHaveTextContent('gemini-3.1-flash-image')

    // Direct bad-MIME & oversized rejections fail immediately without populating slots.
    const badGif = new File([new Uint8Array([1])], 'look.gif', {
      type: 'image/gif',
    })
    fireEvent.change(screen.getByLabelText('选择模特图'), {
      target: { files: [badGif] },
    })
    expect(await screen.findByRole('alert')).toHaveTextContent(
      '不支持的图片格式（image/gif）'
    )
    expect(screen.queryByAltText('look.gif')).toBeNull()

    const bigPng = new File([new Uint8Array([2])], 'oversize.png', {
      type: 'image/png',
    })
    Object.defineProperty(bigPng, 'size', { value: 8 * 1024 * 1024 })
    fireEvent.change(screen.getByLabelText('选择服装图'), {
      target: { files: [bigPng] },
    })
    expect(await screen.findByRole('alert')).toHaveTextContent(
      '单张图片大小不能超过 7 MB'
    )
    expect(screen.queryByAltText('oversize.png')).toBeNull()

    // Upload under permissive model, then switch to stricter model and confirm re-screen blocks submit.
    await user.click(modelSelect)
    await user.click(await screen.findByRole('option', { name: 'muse-image' }))
    fireEvent.change(screen.getByLabelText('选择模特图'), {
      target: { files: [badGif] },
    })
    fireEvent.change(screen.getByLabelText('选择服装图'), {
      target: {
        files: [
          new File([new Uint8Array([3])], 'jacket.png', { type: 'image/png' }),
        ],
      },
    })
    expect(screen.getByAltText('look.gif')).toBeInTheDocument()

    await user.click(modelSelect)
    await user.click(
      await screen.findByRole('option', { name: 'gemini-3.1-flash-image' })
    )
    expect(await screen.findByRole('alert')).toHaveTextContent(
      '不支持的图片格式（image/gif）'
    )
    fireEvent.click(screen.getByRole('button', { name: '生成试穿效果' }))
    expect(mockApiPost).not.toHaveBeenCalled()

    // Repeat with oversized PNG carried across model switch.
    await user.click(modelSelect)
    await user.click(await screen.findByRole('option', { name: 'muse-image' }))
    fireEvent.change(screen.getByLabelText('选择模特图'), {
      target: { files: [bigPng] },
    })
    await user.click(modelSelect)
    await user.click(
      await screen.findByRole('option', { name: 'gemini-3.1-flash-image' })
    )
    expect(await screen.findByRole('alert')).toHaveTextContent(
      '单张图片大小不能超过 7 MB'
    )
    fireEvent.click(screen.getByRole('button', { name: '生成试穿效果' }))
    expect(mockApiPost).not.toHaveBeenCalled()
  })

  it('handles single-slot missing, clearSlot cleanup, single-mode submit, and portrait vs landscape compare ratio', async () => {
    authState.user = { id: 9, username: 'stylist' }
    let uploadSeq = 0

    mockApiGet.mockImplementation(async (url: string) => {
      if (url === '/api/pricing') {
        return {
          data: {
            success: true,
            data: [GPT_IMAGE_26],
            usable_group: { default: 'Standard' },
            group_ratio: { default: 1 },
          },
        }
      }
      if (url === '/api/task/self') {
        return {
          data: {
            success: true,
            data: {
              items: [
                {
                  task_id: 'task_single_1',
                  status: 'SUCCESS',
                  progress: '100%',
                  properties: { origin_model_name: 'gpt-image-2.6' },
                },
              ],
            },
          },
        }
      }
      if (url === '/api/task/task_single_1/artifacts') {
        return {
          data: {
            success: true,
            data: {
              artifacts: [
                {
                  key: 'image',
                  type: 'image',
                  content_url: 'https://cdn.example.com/single-tryon.png',
                },
              ],
            },
          },
        }
      }
      return { data: { success: true } }
    })

    mockApiPost.mockImplementation(async (url: string) => {
      if (url === '/api/v1/files/upload/stream') {
        uploadSeq += 1
        return {
          data: {
            success: true,
            data: {
              file_url: `https://cdn.example.com/slot-${uploadSeq}.png`,
            },
          },
        }
      }
      if (url === '/pg/images/edits') {
        return { data: { task_id: 'task_single_1' } }
      }
      return { data: {} }
    })

    const user = userEvent.setup()
    const { container } = renderWithQuery(<VirtualTryOnPage locale='zh-CN' />)
    await screen.findByLabelText(/推理模型/)

    // Default 3:4 portrait compare container active initially.
    expect(
      container.querySelector('.tool-compare-wrap-portrait')
    ).toBeInTheDocument()

    // Switch ratio to landscape 16:9 flips compare stage back to 4:3, then back to 3:4.
    const ratioSelect = screen.getByLabelText(/画幅比例/)
    await user.click(ratioSelect)
    await user.click(await screen.findByRole('option', { name: '16:9' }))
    expect(container.querySelector('.tool-compare-wrap-portrait')).toBeNull()
    await user.click(ratioSelect)
    await user.click(await screen.findByRole('option', { name: '3:4' }))
    expect(
      container.querySelector('.tool-compare-wrap-portrait')
    ).toBeInTheDocument()

    // Single-slot missing (model only) blocks upload.
    fireEvent.change(screen.getByLabelText('选择模特图'), {
      target: {
        files: [
          new File([new Uint8Array([1])], 'model.png', { type: 'image/png' }),
        ],
      },
    })
    fireEvent.click(screen.getByRole('button', { name: '生成试穿效果' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      '请同时上传模特人像图与服装参考图'
    )
    expect(mockApiPost).not.toHaveBeenCalled()

    // Upload garment, then remove it -> revokes blob URL and re-blocks submit.
    fireEvent.change(screen.getByLabelText('选择服装图'), {
      target: {
        files: [
          new File([new Uint8Array([2])], 'top.png', { type: 'image/png' }),
        ],
      },
    })
    const removeButtons = screen.getAllByRole('button', { name: '移除' })
    expect(removeButtons).toHaveLength(2)
    fireEvent.click(removeButtons[1])
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:garment-photo')
    fireEvent.click(screen.getByRole('button', { name: '生成试穿效果' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      '请同时上传模特人像图与服装参考图'
    )
    expect(mockApiPost).not.toHaveBeenCalled()

    // Re-upload garment and submit default single-garment mode.
    fireEvent.change(screen.getByLabelText('选择服装图'), {
      target: {
        files: [
          new File([new Uint8Array([3])], 'top-v2.png', { type: 'image/png' }),
        ],
      },
    })
    fireEvent.click(screen.getByRole('button', { name: '生成试穿效果' }))
    await waitFor(() => {
      expect(mockApiPost).toHaveBeenCalledWith(
        '/pg/images/edits',
        expect.objectContaining({
          model: 'gpt-image-2.6',
          prompt: expect.stringContaining('single-garment'),
        }),
        expect.anything()
      )
    })
  })

  it('shows error banner on catalog fetch failure and recovers on retry click', async () => {
    mockApiGet
      .mockRejectedValueOnce(new Error('network down'))
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: [GPT_IMAGE_26],
          usable_group: {},
          group_ratio: {},
        },
      })

    renderWithQuery(<VirtualTryOnPage locale='en' />)
    const retryButton = await screen.findByRole('button', { name: 'Retry' })
    fireEvent.click(retryButton)
    const modelSelect = await screen.findByLabelText(/Try-on model/)
    expect(modelSelect).toHaveTextContent('gpt-image-2.6')
  })

  it('renders paired real compare preview images and updates split on slider change', async () => {
    mockApiGet.mockResolvedValue({
      data: {
        success: true,
        data: [GPT_IMAGE_26],
        usable_group: {},
        group_ratio: {},
      },
    })

    const { container } = renderWithQuery(<VirtualTryOnPage locale='zh-CN' />)

    await screen.findByLabelText(/推理模型/)
    const compareImgs = container.querySelectorAll<HTMLImageElement>(
      '.tool-compare-layer img'
    )
    expect(compareImgs).toHaveLength(2)
    expect(container.querySelectorAll('.tool-compare-layer svg')).toHaveLength(
      0
    )

    const [beforeImg, afterImg] = [...compareImgs]
    expect(beforeImg.getAttribute('alt')).toBe('原始模特造型')
    expect(afterImg.getAttribute('alt')).toBe('试穿换装效果')
    expect(beforeImg.getAttribute('src')).toBeTruthy()
    expect(afterImg.getAttribute('src')).toBeTruthy()
    expect(beforeImg.draggable).toBe(false)
    expect(afterImg.draggable).toBe(false)

    const slider = screen.getByRole('slider', { name: '拖动对比试穿前后效果' })
    const stage = container.querySelector('.tool-compare-stage') as HTMLElement
    expect(stage.style.getPropertyValue('--split')).toBe('52%')

    fireEvent.change(slider, { target: { value: '28' } })
    expect(stage.style.getPropertyValue('--split')).toBe('28%')
  })
})
