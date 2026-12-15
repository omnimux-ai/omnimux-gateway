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

    renderWithQuery(<VirtualTryOnPage locale='zh-CN' />)

    const modelSelect = (await screen.findByLabelText(
      /推理模型/
    )) as HTMLSelectElement
    const optionValues = [...modelSelect.options].map((opt) => opt.value)
    expect(optionValues).toEqual(['gpt-image-2.6', 'seedream-5-0-pro'])
    expect((screen.getByLabelText(/画幅比例/) as HTMLSelectElement).value).toBe(
      '3:4'
    )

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

    const first = renderWithQuery(
      <StrictMode>
        <VirtualTryOnPage locale='en' />
      </StrictMode>
    )
    const modelSelect = (await screen.findByLabelText(
      /Try-on model/
    )) as HTMLSelectElement
    fireEvent.change(modelSelect, { target: { value: 'seedream-5-0-pro' } })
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
    const restoredModel = (await screen.findByLabelText(
      /Try-on model/
    )) as HTMLSelectElement
    expect(restoredModel.value).toBe('seedream-5-0-pro')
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
})
