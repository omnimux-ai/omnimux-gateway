import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { createAppQueryClient } from '@/lib/query-client'

import { HistoryPreviewDialog } from '../components/history-preview-dialog'
import { InfluencerWorkbench } from '../index'
import type { StylingTaxonomy, TaskRecord } from '../types'
import { mockReferenceLayout } from './reference-layout-fixture'

const { getMock, postMock } = vi.hoisted(() => ({
  getMock: vi.fn(),
  postMock: vi.fn(),
}))

vi.mock('@/lib/api', () => ({
  api: {
    get: getMock,
    post: postMock,
    delete: vi.fn(),
  },
}))

vi.mock('@tanstack/react-router', () => ({
  useSearch: () => ({}),
  useNavigate: () => vi.fn(),
}))

vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (select: (state: unknown) => unknown) =>
    select({
      auth: {
        user: { id: 7, username: 'tester', role: 1 },
        accessToken: 'test-token',
      },
    }),
}))

const TAXONOMY_RESPONSE = {
  data: {
    success: true,
    etag: 'tax-v1',
    styling_etag: 'style-v1',
    data: {
      version: 1,
      source: 'test',
      tier_group: {
        options: [
          { id: 'normal', label_en: 'Human', visibleIn: ['normal'] },
        ],
        comingSoonImageUrls: [],
      },
      category_priority: ['hair'],
      categories: [
        {
          id: 'hair',
          label_en: 'Hair',
          kind: 'text',
          max: 1,
          options: [{ id: 'short', label_en: 'Short hair', visibleIn: ['normal'] }],
        },
      ],
      prompt_map: {
        tiers: { normal: 'human' },
        categories: { hair: [{ id: 'short', fragment: 'short hair' }] },
      },
    },
    styling: {
      version: 1,
      aspect_ratios: ['3:4', '9:16', '1:1', '16:9'],
      framings: [
        { id: 'closeup', label_en: 'Close-up' },
        { id: 'half_body', label_en: 'Half body' },
        { id: 'full_body', label_en: 'Full body' },
      ],
      category_priority: ['body_type', 'makeup', 'pose'],
      categories: [
        {
          id: 'body_type',
          label_en: 'Build',
          max: 1,
          default_open: true,
          default_option: 'keep_original',
          options: [
            { id: 'keep_original', label_en: 'Keep original' },
            { id: 'slim', label_en: 'Slim' },
          ],
        },
        {
          id: 'makeup',
          label_en: 'Makeup',
          max: 1,
          default_open: true,
          default_option: 'keep_original',
          options: [
            { id: 'keep_original', label_en: 'Keep original' },
            { id: 'fresh_daily', label_en: 'Fresh natural' },
          ],
        },
        {
          id: 'pose',
          label_en: 'Pose',
          max: 1,
          default_open: false,
          options: [
            { id: 'relaxed_stand', label_en: 'Relaxed stance' },
          ],
        },
      ],
    } satisfies StylingTaxonomy,
  },
}

const TEMPLATES_RESPONSE = {
  data: {
    success: true,
    data: {
      etag: 'tpl-1',
      source_mode: 'embedded',
      total: 2,
      slots: [
        { id: 'pose', label_key: 'Pose', default_aspect: '3:4', facets: [] },
        { id: 'portrait', label_key: 'Character reference', default_aspect: '3:4', facets: [] },
        { id: 'furniture', label_key: 'Furniture', default_aspect: '3:4', facets: [] },
        { id: 'animal', label_key: 'Animals', default_aspect: '3:4', facets: [] },
      ],
      items: [
        {
          id: 'pose-stand-front',
          slot: 'pose',
          title_key: 'Front standing',
          tags: ['pose'],
          facets: { posture: 'standing' },
          aspect: '3:4',
          safety: 'sfw',
          origin: 'omnimux-original',
          sort_order: 10,
          default_variant: 'mannequin',
          thumb_url: '/api/reference-templates/pose-stand-front/asset/mannequin',
          variants: [
            {
              key: 'mannequin',
              label_key: 'Mannequin',
              url: '/api/reference-templates/pose-stand-front/asset/mannequin',
              width: 512,
              height: 682,
              format: 'webp',
            },
            {
              key: 'depth',
              label_key: 'Depth map',
              url: '/api/reference-templates/pose-stand-front/asset/depth',
              width: 512,
              height: 682,
              format: 'webp',
            },
          ],
        },
        {
          id: 'portrait-short-natural',
          slot: 'portrait',
          title_key: 'Short crop portrait',
          tags: ['portrait'],
          facets: {},
          aspect: '3:4',
          safety: 'sfw',
          origin: 'omnimux-original',
          sort_order: 10,
          default_variant: 'default',
          thumb_url: '/api/reference-templates/portrait-short-natural/asset/default',
          variants: [
            {
              key: 'default',
              label_key: 'Standard',
              url: '/api/reference-templates/portrait-short-natural/asset/default',
              width: 512,
              height: 682,
              format: 'webp',
            },
          ],
        },
        {
          id: 'shisei-furn-f024',
          slot: 'furniture',
          title: 'Ming Horseshoe Armchair (Huanghuali)',
          tags: ['furniture'],
          facets: { category: 'seating' },
          aspect: '3:4',
          safety: 'sfw',
          origin: 'shisei',
          sort_order: 10,
          default_variant: 'front',
          thumb_url: 'https://files.omnimux.ai/reference-templates/shisei/v1/furniture/grey/w900/furniture_F024_front.webp',
          variants: [
            {
              key: 'front',
              label_key: 'Front view',
              url: 'https://files.omnimux.ai/reference-templates/shisei/v1/furniture/grey/w900/furniture_F024_front.webp',
              width: 900,
              height: 1200,
              format: 'webp',
            },
          ],
        },
        {
          id: 'shisei-animal-a004',
          slot: 'animal',
          title: 'Medium Dog Sitting (Base)',
          tags: ['animal'],
          facets: { species: 'pets' },
          aspect: '3:4',
          safety: 'sfw',
          origin: 'shisei',
          sort_order: 10,
          default_variant: 'front',
          thumb_url: 'https://files.omnimux.ai/reference-templates/shisei/v1/animal/plain/w900/animal_A004_front.webp',
          variants: [
            {
              key: 'front',
              label_key: 'Front view',
              url: 'https://files.omnimux.ai/reference-templates/shisei/v1/animal/plain/w900/animal_A004_front.webp',
              width: 900,
              height: 1200,
              format: 'webp',
            },
          ],
        },
      ],
    },
  },
}

describe('Influencer Image Styling sub-mode', () => {
  beforeEach(() => {
    localStorage.clear()
    vi.clearAllMocks()
    mockReferenceLayout()
    getMock.mockImplementation((url: string, config?: { params?: Record<string, string> }) => {
      if (url === '/api/influencer/taxonomy') return Promise.resolve(TAXONOMY_RESPONSE)
      if (url === '/api/influencer/presets') return Promise.resolve({ data: { success: true, data: { items: [] } } })
      if (url === '/api/task/self') return Promise.resolve({ data: { success: true, data: { items: [], total: 0 } } })
      if (url === '/api/user/self/groups') {
        return Promise.resolve({ data: { success: true, data: { default: { ratio: 1 } } } })
      }
      if (url === '/api/pricing') {
        return Promise.resolve({
          data: {
            success: true,
            group_ratio: { default: 1 },
            data: [
              {
                model_name: 'gpt-image-2.6',
                enable_groups: ['default'],
                quota_type: 1,
                model_price: 0.04,
                completion_ratio: 1,
              },
            ],
          },
        })
      }
      if (url === '/api/reference-templates') {
        const slot = config?.params?.slot
        const filtered = {
          ...TEMPLATES_RESPONSE.data.data,
          items: TEMPLATES_RESPONSE.data.data.items.filter((i) => !slot || i.slot === slot),
        }
        return Promise.resolve({ data: { success: true, data: filtered } })
      }
      return Promise.resolve({ data: { success: true, data: {} } })
    })
    postMock.mockResolvedValue({ data: { task_id: 'task-styling-1' } })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('switches cleanly between Character design and Image styling, picks templates with Ref first badge, applies look preserving portrait, and submits styling payload', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()

    render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    const stylingTab = await screen.findByRole('radio', { name: 'Image styling' })
    await user.click(stylingTab)

    expect(await screen.findByText('Character reference')).toBeInTheDocument()
    expect(screen.getByText('Reference slots')).toBeInTheDocument()

    // Select portrait sample from Reference templates tab
    await user.click(screen.getByRole('button', { name: 'Add portrait' }))
    await user.click(await screen.findByRole('radio', { name: 'Reference templates' }))
    await user.click(await screen.findByRole('button', { name: 'Short crop portrait' }))
    expect(screen.getByText('1/3')).toBeInTheDocument()

    // Select pose depth template via Reference slots section
    const slotsSection = screen.getByText('Reference slots').closest('section')
    expect(slotsSection).toBeTruthy()
    await user.click(within(slotsSection as HTMLElement).getByRole('button', { name: 'Pose' }))
    await user.click(await screen.findByRole('radio', { name: 'Depth map' }))
    await user.click(await screen.findByRole('button', { name: 'Front standing' }))

    expect(screen.getByText('Depth map')).toBeInTheDocument()
    expect(screen.getByText('Ref first')).toBeInTheDocument()

    // Switch to Styling looks shelf & Apply look while preserving the user portrait
    await user.click(screen.getByRole('radio', { name: 'Styling looks' }))
    const applyBtns = await screen.findAllByRole('button', { name: 'Apply look' })
    await user.click(applyBtns[0])
    expect(screen.getByText('1/3')).toBeInTheDocument()

    // Submit styling generation
    const generateBtn = screen.getByRole('button', { name: /Generate/i })
    await waitFor(() => expect(generateBtn).toBeEnabled())
    await user.click(generateBtn)

    await waitFor(() => {
      expect(postMock).toHaveBeenCalledWith(
        '/pg/influencer/styling',
        expect.objectContaining({
          model: 'gpt-image-2.6',
          group: 'default',
          subject_images: ['/api/reference-templates/portrait-short-natural/asset/default'],
          framing: 'half_body',
          aspect_ratio: '3:4',
        }),
        expect.any(Object)
      )
    })

    // Switching back to Character builder leaves BuilderPanel intact
    await user.click(screen.getByRole('radio', { name: 'Character builder' }))
    expect(screen.getByText('Character type')).toBeInTheDocument()
  })

  it('shows Restyle and hides multi-view for styling history tasks in preview dialog', async () => {
    const user = userEvent.setup()
    const onRestyleResult = vi.fn()
    const onRegenerate = vi.fn()
    const onTurnToMotion = vi.fn()

    const stylingTask: TaskRecord = {
      id: 1,
      task_id: 'task-style-ok',
      action: 'influencer_sheet',
      status: 'SUCCESS',
      submit_time: 1700000000,
      result_url: 'https://cdn.example.com/styled.png',
      artifacts: [
        { content_url: 'https://cdn.example.com/styled.png' },
      ],
      properties: {
        origin_model_name: 'gpt-image-2.6',
        input: JSON.stringify({
          kind: 'styling',
          subject_images: ['/api/reference-templates/portrait-short-natural/asset/default'],
          framing: 'half_body',
          aspect_ratio: '3:4',
          selection: { makeup: ['fresh_daily'] },
        }),
      },
    }

    render(
      <HistoryPreviewDialog
        stack={[{ kind: 'task', task: stylingTask }]}
        taxonomy={null}
        stylingTaxonomy={TAXONOMY_RESPONSE.data.styling}
        onClose={vi.fn()}
        onBack={vi.fn()}
        taskActions={() => ({
          onRegenerate,
          onRestyleResult,
          onTurnToMotion,
          onDelete: vi.fn(),
          onGenerateMultiView: vi.fn(),
        })}
      />
    )

    expect(screen.getByRole('button', { name: 'Regenerate' })).toBeInTheDocument()
    const restyleBtn = screen.getByRole('button', { name: 'Restyle' })
    expect(restyleBtn).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn to motion' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Generate multi-view' })).not.toBeInTheDocument()

    await user.click(restyleBtn)
    expect(onRestyleResult).toHaveBeenCalledWith(stylingTask)
  })

  it('submits absolute gateway artifact URL when picking a history asset as subject', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()

    getMock.mockImplementation((url: string) => {
      if (url === '/api/influencer/taxonomy') return Promise.resolve(TAXONOMY_RESPONSE)
      if (url === '/api/influencer/presets') return Promise.resolve({ data: { success: true, data: { items: [] } } })
      if (url === '/api/user/self/groups') {
        return Promise.resolve({ data: { success: true, data: { default: { ratio: 1 } } } })
      }
      if (url === '/api/pricing') {
        return Promise.resolve({
          data: {
            success: true,
            group_ratio: { default: 1 },
            data: [{ model_name: 'gpt-image-2.6', enable_groups: ['default'], quota_type: 1, model_price: 0.04, completion_ratio: 1 }],
          },
        })
      }
      if (url === '/api/task/self') {
        return Promise.resolve({
          data: {
            success: true,
            data: {
              items: [
                {
                  id: 11,
                  task_id: 'task-hist-gw',
                  action: 'influencer_sheet',
                  status: 'SUCCESS',
                  submit_time: 1700000100,
                  artifacts: [{ content_url: 'https://omnimux.ai/v1/tasks/task-hist-gw/artifacts/main/content' }],
                },
                {
                  id: 12,
                  task_id: 'task-hist-rel',
                  action: 'influencer_sheet',
                  status: 'SUCCESS',
                  submit_time: 1700000050,
                  artifacts: [{ content_url: '/v1/tasks/task-hist-rel/artifacts/main/content' }],
                },
              ],
              total: 2,
            },
          },
        })
      }
      return Promise.resolve({ data: { success: true, data: TEMPLATES_RESPONSE.data.data } })
    })

    render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    await user.click(await screen.findByRole('radio', { name: 'Image styling' }))
    await user.click(await screen.findByRole('button', { name: 'Add portrait' }))

    const historyButtons = await screen.findAllByRole('button', { name: 'History asset' })
    expect(historyButtons).toHaveLength(1)
    await user.click(historyButtons[0])
    expect(screen.getByText('1/3')).toBeInTheDocument()

    const generateBtn = screen.getByRole('button', { name: /Generate/i })
    await waitFor(() => expect(generateBtn).toBeEnabled())
    await user.click(generateBtn)

    await waitFor(() => {
      expect(postMock).toHaveBeenCalledWith(
        '/pg/influencer/styling',
        expect.objectContaining({
          subject_images: ['https://omnimux.ai/v1/tasks/task-hist-gw/artifacts/main/content'],
        }),
        expect.any(Object)
      )
    })
  })

  it('locks manually picked styling traits across Randomize rolls and clears locks on Reset', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()

    render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    await user.click(await screen.findByRole('radio', { name: 'Image styling' }))

    const slimBtn = await screen.findByRole('button', { name: 'Slim' })
    const freshNaturalBtn = screen.getByRole('button', { name: 'Fresh natural' })
    expect(slimBtn).toHaveAttribute('aria-pressed', 'false')

    await user.click(slimBtn)
    expect(slimBtn).toHaveAttribute('aria-pressed', 'true')
    expect(slimBtn).toHaveAttribute('aria-describedby', 'inf-styling-lock-desc')
    expect(slimBtn).toHaveAttribute('data-locked', 'true')

    await user.click(screen.getByRole('button', { name: 'Randomize' }))
    expect(slimBtn).toHaveAttribute('aria-pressed', 'true')
    expect(slimBtn).toHaveAttribute('data-locked', 'true')
    expect(freshNaturalBtn).toHaveAttribute('aria-pressed', 'true')

    await user.click(screen.getByRole('button', { name: 'Reset' }))
    expect(slimBtn).toHaveAttribute('aria-pressed', 'false')
    expect(slimBtn).not.toHaveAttribute('data-locked')
    expect(freshNaturalBtn).toHaveAttribute('aria-pressed', 'false')
  })

  it('exposes Furniture and Animals slots and submits both references to styling generation', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()

    render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    await user.click(await screen.findByRole('radio', { name: 'Image styling' }))

    await user.click(screen.getByRole('button', { name: 'Add portrait' }))
    await user.click(await screen.findByRole('radio', { name: 'Reference templates' }))
    await user.click(await screen.findByRole('button', { name: 'Short crop portrait' }))

    const slotsSection = screen.getByText('Reference slots').closest('section')
    expect(slotsSection).toBeTruthy()
    const slotContainer = slotsSection as HTMLElement

    await user.click(within(slotContainer).getByRole('button', { name: 'Furniture' }))
    await user.click(
      await screen.findByRole('button', {
        name: 'Ming Horseshoe Armchair (Huanghuali)',
      })
    )

    await user.click(within(slotContainer).getByRole('button', { name: 'Animals' }))
    await user.click(
      await screen.findByRole('button', {
        name: 'Medium Dog Sitting (Base)',
      })
    )

    const generateBtn = screen.getByRole('button', { name: /Generate/i })
    await waitFor(() => expect(generateBtn).toBeEnabled())
    await user.click(generateBtn)

    await waitFor(() => {
      expect(postMock).toHaveBeenCalledWith(
        '/pg/influencer/styling',
        expect.objectContaining({
          references: expect.arrayContaining([
            expect.objectContaining({
              slot: 'furniture',
              template_id: 'shisei-furn-f024',
            }),
            expect.objectContaining({
              slot: 'animal',
              template_id: 'shisei-animal-a004',
            }),
          ]),
        }),
        expect.any(Object)
      )
    })
  })
})
