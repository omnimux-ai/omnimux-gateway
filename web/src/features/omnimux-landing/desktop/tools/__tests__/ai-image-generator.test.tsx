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

import { ImageGeneratorPage } from '../image-generator-page'
import {
  filterImageGeneratorModels,
  filterTryOnModels,
} from '../lib/image-tool-models'
import { ToolsHubPage } from '../tools-hub-page'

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
    aspect_ratios: ['auto', '1:1', '3:4', '16:9'],
    resolutions: ['1K', '2K'],
    output_formats: ['png', 'webp'],
    reference_images: {
      min: 0,
      max: 16,
      formats: ['png', 'jpeg'],
      max_bytes_each: 20 * 1024 * 1024,
    },
    operations: [
      {
        id: 'text_to_image',
        executable: true,
        inputs: [{ slot: 'prompt', type: 'text', required: true }],
        parameters: [
          {
            name: 'aspect_ratio',
            type: 'enum',
            enum: ['auto', '1:1', '3:4', '16:9'],
            default: '1:1',
          },
          {
            name: 'resolution',
            type: 'enum',
            enum: ['1K', '2K'],
            default: '2K',
          },
          {
            name: 'output_format',
            type: 'enum',
            enum: ['png', 'webp'],
            default: 'png',
          },
        ],
        output: { type: 'image' },
      },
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
            enum: ['auto', '1:1', '3:4', '16:9'],
            default: '1:1',
          },
          {
            name: 'resolution',
            type: 'enum',
            enum: ['1K', '2K'],
            default: '2K',
          },
          {
            name: 'output_format',
            type: 'enum',
            enum: ['png', 'webp'],
            default: 'png',
          },
        ],
        output: { type: 'image' },
      },
    ],
  },
})

const MUSE_PERMISSIVE_IMAGE = makeModel({
  id: 106,
  model_name: 'muse-image',
  contract: {
    model_id: 'muse-image',
    family: 'image',
    reference_images: {
      min: 0,
      max: 5,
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
            max: 5,
            allowedMimes: ['png', 'jpeg', 'gif'],
            maxSizeMb: 40,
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
    aspect_ratios: ['1:1', '16:9'],
    resolutions: ['1K', '2K'],
    operations: [
      {
        id: 'text_to_image',
        executable: true,
        inputs: [{ slot: 'prompt', type: 'text', required: true }],
        parameters: [
          {
            name: 'resolution',
            type: 'enum',
            enum: ['1K', '2K'],
            default: '1K',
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
    reference_images: { min: 0, max: 1 },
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

const VOLC_UPSCALE = makeModel({
  id: 104,
  model_name: 'volc-image-upscale',
  contract: {
    model_id: 'volc-image-upscale',
    family: 'image',
    operations: [
      {
        id: 'image_upscale',
        executable: true,
        inputs: [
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

const SEEDANCE_VIDEO = makeModel({
  id: 201,
  model_name: 'seedance-2-5',
  contract: {
    model_id: 'seedance-2-5',
    family: 'video',
  },
})

const CLAUDE_LLM = makeModel({
  id: 301,
  model_name: 'claude-sonnet',
  contract: {
    model_id: 'claude-sonnet',
    family: 'llm',
    operations: [
      {
        id: 'chat',
        executable: true,
        inputs: [{ slot: 'prompt', type: 'text', required: true }],
        parameters: [],
        output: { type: 'text' },
      },
    ],
  },
})

const GPT5_CONTRACTLESS = makeModel({
  id: 302,
  model_name: 'gpt-5.2',
  output_modalities: ['text'],
})

const SEED_TTS_AUDIO = makeModel({
  id: 303,
  model_name: 'seed-tts-3.0',
  contract: { model_id: 'seed-tts-3.0', family: 'audio' },
})

const TIKTOK_DATA = makeModel({
  id: 304,
  model_name: 'tiktok-user',
  contract: { model_id: 'tiktok-user', family: 'data' },
})

const UNAVAILABLE_IMAGE = makeModel({
  id: 305,
  model_name: 'gpt-image-2.5',
  contract: {
    model_id: 'gpt-image-2.5',
    family: 'image',
    execution_status: 'unavailable',
    operations: [
      {
        id: 'text_to_image',
        executable: false,
        inputs: [],
        parameters: [],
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
    operations: [
      {
        id: 'text_to_image',
        executable: true,
        inputs: [{ slot: 'prompt', type: 'text', required: true }],
        parameters: [],
        output: { type: 'image' },
      },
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

describe('AI Image Generator & catalog filtering', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    authState.user = null
    sessionStorage.clear()
    vi.stubGlobal('URL', {
      ...URL,
      createObjectURL: vi.fn(() => 'blob:mock-preview'),
      revokeObjectURL: vi.fn(),
    })
  })

  afterEach(() => {
    cleanup()
    vi.unstubAllGlobals()
  })

  it('filters live image generation models and excludes llm/audio/data/unavailable/upscale/1-ref models', () => {
    const allModels = [
      VOLC_UPSCALE,
      SEEDANCE_VIDEO,
      CLAUDE_LLM,
      GPT5_CONTRACTLESS,
      SEED_TTS_AUDIO,
      TIKTOK_DATA,
      UNAVAILABLE_IMAGE,
      SEEDREAM_TEXT_ONLY,
      SUNBURST_SINGLE_REF,
      GPT_IMAGE_26,
      SEEDREAM_5_0_PRO,
    ]
    const imageModels = filterImageGeneratorModels(allModels).map(
      (m) => m.model_name
    )
    expect(imageModels).toEqual([
      'gpt-image-2.6',
      'seedream-5-5',
      'gpt-image-2.5-sunburst',
      'seedream-5-0-pro',
    ])

    const tryOnModels = filterTryOnModels(allModels).map((m) => m.model_name)
    expect(tryOnModels).toEqual(['gpt-image-2.6', 'seedream-5-0-pro'])

    const nanoBanana3 = {
      ...SEEDREAM_5_0_PRO,
      id: 199,
      model_name: 'nano-banana-3',
    }
    const withoutPrimary = [nanoBanana3, SEEDREAM_5_0_PRO]
    expect(
      filterImageGeneratorModels(withoutPrimary).map((m) => m.model_name)
    ).toEqual(['seedream-5-0-pro', 'nano-banana-3'])
    expect(filterTryOnModels(withoutPrimary).map((m) => m.model_name)).toEqual([
      'seedream-5-0-pro',
      'nano-banana-3',
    ])
  })

  it('submits text-only generation and multi-ref edit through existing /pg/images/* endpoints', async () => {
    authState.user = { id: 7, username: 'creator' }
    mockApiGet.mockImplementation(async (url: string) => {
      if (url === '/api/pricing') {
        return {
          data: {
            success: true,
            data: [GPT_IMAGE_26, SEEDREAM_TEXT_ONLY],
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
                  task_id: 'task_img_1',
                  status: 'SUCCESS',
                  progress: '100%',
                  properties: { origin_model_name: 'gpt-image-2.6' },
                },
              ],
            },
          },
        }
      }
      if (url === '/api/task/task_img_1/artifacts') {
        return {
          data: {
            success: true,
            data: {
              artifacts: [
                {
                  key: 'image',
                  type: 'image',
                  content_url: 'https://cdn.example.com/generated.png',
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
        return {
          data: {
            success: true,
            data: { file_url: 'https://cdn.example.com/uploaded-ref.png' },
          },
        }
      }
      if (url === '/pg/images/generations' || url === '/pg/images/edits') {
        return { data: { task_id: 'task_img_1' } }
      }
      return { data: {} }
    })

    const user = userEvent.setup()
    renderWithQuery(<ImageGeneratorPage locale='zh-CN' />)

    const modelSelect = await screen.findByLabelText(/生成模型/)
    expect(modelSelect).toHaveTextContent('gpt-image-2.6')

    // Switch to text-only seedream-5-5: reference slot hides and generations endpoint is used.
    await user.click(modelSelect)
    await user.click(
      await screen.findByRole('option', { name: 'seedream-5-5' })
    )
    expect(screen.getByText(/仅支持纯文生图/)).toBeInTheDocument()

    const submitBtn = screen.getByRole('button', { name: '生成图片' })
    fireEvent.click(submitBtn)

    await waitFor(() => {
      expect(mockApiPost).toHaveBeenCalledWith(
        '/pg/images/generations',
        expect.objectContaining({
          model: 'seedream-5-5',
          resolution: '1K',
        }),
        expect.anything()
      )
    })

    // Switch back to gpt-image-2.6, attach reference PNG, and submit via /pg/images/edits.
    await user.click(modelSelect)
    await user.click(
      await screen.findByRole('option', { name: 'gpt-image-2.6' })
    )
    const fileInput = await screen.findByLabelText('添加参考图')
    const pngFile = new File([new Uint8Array([1, 2, 3])], 'serum.png', {
      type: 'image/png',
    })
    fireEvent.change(fileInput, { target: { files: [pngFile] } })

    fireEvent.click(screen.getByRole('button', { name: '生成图片' }))

    await waitFor(() => {
      expect(mockApiPost).toHaveBeenCalledWith(
        '/api/v1/files/upload/stream',
        expect.any(FormData)
      )
      expect(mockApiPost).toHaveBeenCalledWith(
        '/pg/images/edits',
        expect.objectContaining({
          model: 'gpt-image-2.6',
          images: ['https://cdn.example.com/uploaded-ref.png'],
        }),
        expect.anything()
      )
    })

    expect(
      await screen.findByRole('link', { name: '下载图片' })
    ).toHaveAttribute('href', 'https://cdn.example.com/generated.png')
    expect(
      screen.getByRole('link', { name: '去写入 Amazon 合规标记' })
    ).toHaveAttribute('href', '/zh/tools/synthetic-performer-tagger')
  })

  it('blocks image_to_image submission before upload when reference count is below contract min', async () => {
    authState.user = { id: 7, username: 'creator' }
    mockApiGet.mockResolvedValue({
      data: {
        success: true,
        data: [SEEDREAM_5_0_PRO],
        usable_group: { default: 'Standard' },
        group_ratio: { default: 1 },
      },
    })

    renderWithQuery(<ImageGeneratorPage locale='zh-CN' />)
    const fileInput = await screen.findByLabelText('添加参考图')
    const oneFile = new File([new Uint8Array([1, 2, 3])], 'one.png', {
      type: 'image/png',
    })
    fireEvent.change(fileInput, { target: { files: [oneFile] } })
    fireEvent.click(screen.getByRole('button', { name: '生成图片' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      '当前模型至少需要上传 2 张参考图'
    )
    expect(mockApiPost).not.toHaveBeenCalled()
  })

  it('saves form draft and preserves it under React StrictMode reload after /sign-in redirect', async () => {
    mockApiGet.mockResolvedValue({
      data: {
        success: true,
        data: [GPT_IMAGE_26, SEEDREAM_TEXT_ONLY],
        usable_group: {},
        group_ratio: {},
      },
    })

    const user = userEvent.setup()
    const first = renderWithQuery(
      <StrictMode>
        <ImageGeneratorPage locale='en' />
      </StrictMode>
    )
    const modelSelect = await screen.findByLabelText(/Generation model/)
    await user.click(modelSelect)
    await user.click(
      await screen.findByRole('option', { name: 'seedream-5-5' })
    )

    const promptInput = screen.getByRole('textbox')
    fireEvent.change(promptInput, {
      target: { value: 'Minimalist glass perfume bottle' },
    })

    fireEvent.click(screen.getByRole('button', { name: 'Sign in to generate' }))
    expect(mockNavigate).toHaveBeenCalledWith({
      href: '/sign-in?redirect=%2Ftools%2Fai-image-generator',
    })
    first.unmount()

    renderWithQuery(
      <StrictMode>
        <ImageGeneratorPage locale='en' />
      </StrictMode>
    )
    const restoredModel = await screen.findByLabelText(/Generation model/)
    expect(restoredModel).toHaveTextContent('seedream-5-5')
    expect((screen.getByRole('textbox') as HTMLTextAreaElement).value).toBe(
      'Minimalist glass perfume bottle'
    )
  })

  it('lists AI Image Generator under image category on /tools hub', () => {
    renderWithQuery(<ToolsHubPage locale='zh-CN' />)
    const imageTab = screen.getByRole('tab', { name: '图片创作' })
    fireEvent.click(imageTab)

    const main = screen.getByRole('main')
    expect(within(main).getByText('AI 图片生成')).toBeInTheDocument()
    expect(within(main).queryByText('Amazon AI 人像合规标记')).toBeNull()
  })

  it('re-screens existing reference files when switching to a stricter MIME or size model before upload', async () => {
    authState.user = { id: 7, username: 'creator' }
    mockApiGet.mockResolvedValue({
      data: {
        success: true,
        data: [GPT_IMAGE_26, MUSE_PERMISSIVE_IMAGE],
        usable_group: { default: 'Standard' },
        group_ratio: { default: 1 },
      },
    })

    const user = userEvent.setup()
    renderWithQuery(<ImageGeneratorPage locale='zh-CN' />)
    const modelSelect = await screen.findByLabelText(/生成模型/)
    await user.click(modelSelect)
    await user.click(await screen.findByRole('option', { name: 'muse-image' }))

    const gifRef = new File([new Uint8Array([1])], 'motion-ref.gif', {
      type: 'image/gif',
    })
    fireEvent.change(screen.getByLabelText('添加参考图'), {
      target: { files: [gifRef] },
    })
    expect(screen.getByAltText('motion-ref.gif')).toBeInTheDocument()

    // Switch back to stricter gpt-image-2.6 (png/jpeg only): immediate alert and upload blocked.
    await user.click(modelSelect)
    await user.click(
      await screen.findByRole('option', { name: 'gpt-image-2.6' })
    )
    expect(await screen.findByRole('alert')).toHaveTextContent(
      '不支持的文件格式（image/gif）'
    )
    fireEvent.click(screen.getByRole('button', { name: '生成图片' }))
    expect(mockApiPost).not.toHaveBeenCalled()
  })

  it('updates dynamic #img-param-* enum ToolSelect controls and sends selected values in the generation payload', async () => {
    authState.user = { id: 7, username: 'creator' }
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
                  task_id: 'task_img_1',
                  status: 'SUCCESS',
                  progress: '100%',
                  properties: { origin_model_name: 'gpt-image-2.6' },
                },
              ],
            },
          },
        }
      }
      if (url === '/api/task/task_img_1/artifacts') {
        return {
          data: {
            success: true,
            data: {
              artifacts: [
                {
                  key: 'image',
                  type: 'image',
                  content_url: 'https://cdn.example.com/generated.png',
                },
              ],
            },
          },
        }
      }
      return { data: { success: true } }
    })

    mockApiPost.mockImplementation(async (url: string) => {
      if (url === '/pg/images/generations') {
        return { data: { task_id: 'task_img_1' } }
      }
      return { data: {} }
    })

    const user = userEvent.setup()
    renderWithQuery(<ImageGeneratorPage locale='zh-CN' />)

    const ratioSelect = await screen.findByLabelText('画幅比例')
    const resolutionSelect = screen.getByLabelText('输出分辨率')
    const formatSelect = screen.getByLabelText('输出格式')

    expect(ratioSelect).toHaveAttribute('id', 'img-param-aspect_ratio')
    expect(ratioSelect).toHaveTextContent('1:1')
    expect(resolutionSelect).toHaveAttribute('id', 'img-param-resolution')
    expect(resolutionSelect).toHaveTextContent('2K')
    expect(formatSelect).toHaveAttribute('id', 'img-param-output_format')
    expect(formatSelect).toHaveTextContent('png')

    await user.click(ratioSelect)
    await user.click(await screen.findByRole('option', { name: '自动' }))
    expect(ratioSelect).toHaveTextContent('自动')

    await user.click(ratioSelect)
    await user.click(await screen.findByRole('option', { name: '16:9' }))
    expect(ratioSelect).toHaveTextContent('16:9')

    await user.click(resolutionSelect)
    await user.click(await screen.findByRole('option', { name: '1K' }))
    expect(resolutionSelect).toHaveTextContent('1K')

    await user.click(formatSelect)
    await user.click(await screen.findByRole('option', { name: 'webp' }))
    expect(formatSelect).toHaveTextContent('webp')

    fireEvent.click(screen.getByRole('button', { name: '生成图片' }))

    await waitFor(() => {
      expect(mockApiPost).toHaveBeenCalledWith(
        '/pg/images/generations',
        expect.objectContaining({
          model: 'gpt-image-2.6',
          aspect_ratio: '16:9',
          resolution: '1K',
          output_format: 'webp',
        }),
        expect.anything()
      )
    })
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

    const { container } = renderWithQuery(<ImageGeneratorPage locale='zh-CN' />)

    const slider = await screen.findByRole('slider', {
      name: '拖动对比生成前后效果',
    })
    await screen.findByLabelText(/生成模型/)
    const compareImgs = container.querySelectorAll<HTMLImageElement>(
      '.tool-compare-layer img'
    )
    expect(compareImgs).toHaveLength(2)
    expect(container.querySelectorAll('.tool-compare-layer svg')).toHaveLength(
      0
    )

    const [beforeImg, afterImg] = [...compareImgs]
    expect(beforeImg.getAttribute('alt')).toBe('原始参考图')
    expect(afterImg.getAttribute('alt')).toBe('棚拍生成效果')
    expect(beforeImg.getAttribute('src')).toBeTruthy()
    expect(afterImg.getAttribute('src')).toBeTruthy()
    expect(beforeImg.draggable).toBe(false)
    expect(afterImg.draggable).toBe(false)

    const stage = container.querySelector('.tool-compare-stage') as HTMLElement
    expect(stage.style.getPropertyValue('--split')).toBe('52%')

    fireEvent.change(slider, { target: { value: '75' } })
    expect(stage.style.getPropertyValue('--split')).toBe('75%')
  })
})
