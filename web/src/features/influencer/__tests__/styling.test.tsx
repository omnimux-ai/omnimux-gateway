import { QueryClientProvider } from '@tanstack/react-query'
import {
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { createAppQueryClient } from '@/lib/query-client'

import { HistoryPreviewDialog } from '../components/history-preview-dialog'
import { MediaSlot } from '../components/media-slot'
import { StylingPanel } from '../components/styling-panel'
import { StylingReferencePicker } from '../components/styling-reference-picker'
import { StylingSettingsSummary } from '../components/styling-settings-summary'
import { InfluencerWorkbench } from '../index'
import type {
  StylingRefSlot,
  StylingReferenceMeta,
  StylingTaxonomy,
  TaskRecord,
} from '../types'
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
        options: [{ id: 'normal', label_en: 'Human', visibleIn: ['normal'] }],
        comingSoonImageUrls: [],
      },
      category_priority: ['hair'],
      categories: [
        {
          id: 'hair',
          label_en: 'Hair',
          kind: 'text',
          max: 1,
          options: [
            { id: 'short', label_en: 'Short hair', visibleIn: ['normal'] },
          ],
        },
      ],
      prompt_map: {
        tiers: { normal: 'human' },
        categories: { hair: [{ id: 'short', fragment: 'short hair' }] },
      },
    },
    styling: {
      version: 1,
      aspect_ratios: ['3:4', '9:16', '1:1', '16:9', '3:2', '4:3'],
      framings: [
        { id: 'closeup', label_en: 'Close-up' },
        { id: 'half_body', label_en: 'Half body' },
        { id: 'full_body', label_en: 'Full body' },
      ],
      category_priority: [
        'body_type',
        'makeup',
        'costume',
        'pose',
        'furniture',
        'animal',
      ],
      categories: [
        {
          id: 'body_type',
          label_en: 'Build',
          max: 1,
          default_open: true,
          options: [{ id: 'slim', label_en: 'Slim' }],
        },
        {
          id: 'makeup',
          label_en: 'Makeup',
          max: 1,
          default_open: true,
          options: [{ id: 'fresh_daily', label_en: 'Fresh natural' }],
        },
        {
          id: 'costume',
          label_en: 'Outfit',
          max: 1,
          default_open: false,
          template_slot: 'costume',
          options: [
            { id: 'c1', label_en: 'Smart casual' },
            { id: 'c2', label_en: 'Tailored office' },
            { id: 'c3', label_en: 'French trench' },
            { id: 'c4', label_en: 'Urban street' },
            { id: 'c5', label_en: 'New Chinese' },
            { id: 'c6', label_en: 'Chinese classic' },
            { id: 'c7', label_en: 'Evening glam' },
            { id: 'c8', label_en: 'Athleisure' },
            { id: 'c9', label_en: 'Vintage denim' },
          ],
        },
        {
          id: 'pose',
          label_en: 'Pose',
          max: 1,
          default_open: false,
          template_slot: 'pose',
          options: [{ id: 'relaxed_stand', label_en: 'Relaxed stance' }],
        },
        {
          id: 'furniture',
          label_en: 'Furniture',
          max: 1,
          default_open: false,
          template_slot: 'furniture',
          options: [{ id: 'ming_armchair', label_en: 'Ming armchair' }],
        },
        {
          id: 'animal',
          label_en: 'Animals',
          max: 1,
          default_open: false,
          template_slot: 'animal',
          options: [{ id: 'companion_dog', label_en: 'Companion dog' }],
        },
      ],
    } satisfies StylingTaxonomy,
  },
}

const TEMPLATES_RESPONSE = {
  data: {
    success: true,
    data: {
      version: 'tpl-1',
      page: 1,
      page_size: 24,
      has_more: false,
      categories: [],
      presets: [
        {
          id: 'catalog-look',
          title: 'Studio gesture',
          cover_url: '/studio-thumb.webp',
          framing: 'half_body',
          aspect_ratio: '3:4',
          selection: { makeup: ['fresh_daily'] },
          references: [
            {
              asset_id: 'pose-stand-front',
              revision: 'v1',
              variant: 'depth',
              usage: 'pose',
            },
          ],
        },
      ],
      total: 2,
      slots: [
        { id: 'pose', label_key: 'Pose', default_aspect: '3:4', facets: [] },
        {
          id: 'portrait',
          label_key: 'Character reference',
          default_aspect: '3:4',
          facets: [],
        },
        {
          id: 'furniture',
          label_key: 'Furniture',
          default_aspect: '3:4',
          facets: [],
        },
        {
          id: 'animal',
          label_key: 'Animals',
          default_aspect: '3:4',
          facets: [],
        },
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
          thumb_url:
            '/api/reference-templates/pose-stand-front/asset/mannequin',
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
          thumb_url:
            '/api/reference-templates/portrait-short-natural/asset/default',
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
          thumb_url:
            'https://files.example.test/reference-templates/shisei/v1/furniture/grey/w900/furniture_F024_front.webp',
          variants: [
            {
              key: 'front',
              label_key: 'Front view',
              url: 'https://files.example.test/reference-templates/shisei/v1/furniture/grey/w900/furniture_F024_front.webp',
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
          thumb_url:
            'https://files.example.test/reference-templates/shisei/v1/animal/plain/w900/animal_A004_front.webp',
          variants: [
            {
              key: 'front',
              label_key: 'Front view',
              url: 'https://files.example.test/reference-templates/shisei/v1/animal/plain/w900/animal_A004_front.webp',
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
    getMock.mockImplementation(
      (url: string, config?: { params?: Record<string, string> }) => {
        if (url === '/api/influencer/taxonomy') {
          return Promise.resolve(TAXONOMY_RESPONSE)
        }
        if (url === '/api/influencer/presets') {
          return Promise.resolve({
            data: { success: true, data: { items: [] } },
          })
        }
        if (url === '/api/task/self') {
          return Promise.resolve({
            data: { success: true, data: { items: [], total: 0 } },
          })
        }
        if (url === '/api/user/self/groups') {
          return Promise.resolve({
            data: { success: true, data: { default: { ratio: 1 } } },
          })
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
        if (url === '/api/assets/v1/catalog') {
          return Promise.resolve(TEMPLATES_RESPONSE)
        }
        if (url === '/api/assets/v1/items') {
          const slot = config?.params?.usage
          const filtered = {
            ...TEMPLATES_RESPONSE.data.data,
            items: TEMPLATES_RESPONSE.data.data.items
              .filter((i) => !slot || i.slot === slot)
              .map((i) => ({
                ...i,
                revision: 'v1',
                category: i.slot,
                media_type: 'image',
                usages: [i.slot],
              })),
          }
          return Promise.resolve({ data: { success: true, data: filtered } })
        }
        return Promise.resolve({ data: { success: true, data: {} } })
      }
    )
    postMock.mockImplementation(async (url: string) => {
      if (url === '/api/assets/v1/resolve') {
        return {
          data: {
            success: true,
            data: {
              items: [
                {
                  asset_id: 'pose-stand-front',
                  revision: 'v1',
                  variant: 'depth',
                  url: '/api/reference-templates/pose-stand-front/asset/depth',
                  title: 'Front standing',
                },
              ],
            },
          },
        }
      }
      return { data: { task_id: 'task-styling-1' } }
    })
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('converges Image styling to MediaSlot subject picker, count-free accordions, 8 built-in cards + More templates in-place replacement, and mutual exclusion', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()

    render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    const stylingTab = await screen.findByRole('radio', {
      name: 'Image styling',
    })
    await user.click(stylingTab)

    expect(
      await screen.findByText('Select reference images')
    ).toBeInTheDocument()
    expect(
      screen.queryByText(/Character reference 0\/3/)
    ).not.toBeInTheDocument()
    expect(screen.queryByText('Shot framing')).not.toBeInTheDocument()
    expect(screen.getByText('View mode')).toBeInTheDocument()
    expect(screen.queryByText('Reference slots')).not.toBeInTheDocument()
    expect(screen.queryByText('Keep original')).not.toBeInTheDocument()
    expect(screen.queryByText('Ref first')).not.toBeInTheDocument()

    // View mode shows 6 visual cards by default, collapses 4 behind More layouts (4),
    // locks compatible ratios, and restores the previous single ratio.
    await user.click(screen.getByRole('button', { name: '9:16' }))
    const expandLayoutsBtn = screen.getByRole('button', {
      name: 'More layouts (4)',
    })
    expect(expandLayoutsBtn).toHaveAttribute('aria-expanded', 'false')
    expect(
      screen.queryByRole('button', { name: '3-view' })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: '4-expressions' })
    ).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: '6-view' }))
    expect(screen.getByRole('button', { name: '3:2' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(screen.getByRole('button', { name: '3:4' })).toBeDisabled()
    expect(screen.getByRole('button', { name: '16:9' })).toBeDisabled()

    await user.click(screen.getByRole('button', { name: 'Classic sheet' }))
    expect(screen.getByRole('button', { name: '4:3' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(screen.getByRole('button', { name: '3:2' })).toBeDisabled()

    await user.click(expandLayoutsBtn)
    expect(
      screen.getByRole('button', { name: 'Show less' })
    ).toHaveAttribute('aria-expanded', 'true')
    await user.click(screen.getByRole('button', { name: '3-view' }))
    expect(screen.getByRole('button', { name: '16:9' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(screen.getByRole('button', { name: '3:4' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: '4-expressions' }))
    expect(screen.getByRole('button', { name: '1:1' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(screen.getByRole('button', { name: '16:9' })).toBeDisabled()
    await user.click(screen.getByRole('button', { name: 'Single' }))
    expect(screen.getByRole('button', { name: '9:16' })).toBeEnabled()
    expect(screen.getByRole('button', { name: '9:16' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    await user.click(screen.getByRole('button', { name: '3:4' }))

    // Select portrait sample from Reference templates tab via reused MediaSlot
    await user.click(
      screen.getByRole('button', { name: 'Character reference' })
    )
    await user.click(
      await screen.findByRole('radio', { name: 'Reference templates' })
    )
    await user.click(
      await screen.findByRole('button', { name: 'Short crop portrait' })
    )
    expect(
      screen.queryByText(/Character reference 1\/3/)
    ).not.toBeInTheDocument()

    // Outfit truncates 9 options to 8 built-in cards + 9th More templates card
    await user.click(screen.getByRole('button', { name: 'Outfit' }))
    expect(
      screen.getByRole('button', { name: 'Athleisure' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Vintage denim' })
    ).not.toBeInTheDocument()
    const outfitCard = screen
      .getByRole('button', { name: 'Outfit' })
      .closest('.inf-acc') as HTMLElement
    expect(
      within(outfitCard).getByRole('button', { name: 'More templates' })
    ).toBeInTheDocument()
    expect(within(outfitCard).queryByText('9')).not.toBeInTheDocument()

    // Open Pose accordion -> click More templates -> select Depth map -> replaces More templates in-place
    const poseBtn = screen.getByRole('button', { name: 'Pose' })
    const poseCard = poseBtn.closest('.inf-acc') as HTMLElement
    expect(within(poseBtn).queryByText('1')).not.toBeInTheDocument()
    await user.click(poseBtn)
    await user.click(
      within(poseCard).getByRole('button', { name: 'More templates' })
    )
    await user.click(await screen.findByRole('radio', { name: 'Depth map' }))
    await user.click(
      await screen.findByRole('button', { name: 'Front standing' })
    )

    expect(screen.queryByText('Ref first')).not.toBeInTheDocument()
    const pinnedPoseTile = within(poseCard).getByRole('button', {
      name: 'Front standing',
    })
    expect(pinnedPoseTile).toHaveAttribute('aria-pressed', 'true')
    expect(within(poseCard).getByText('Depth map')).toBeInTheDocument()
    expect(
      within(poseCard).getByRole('button', { name: 'More templates' })
    ).toBeInTheDocument()

    // Mutual exclusion: clicking built-in Pose card dims the pinned template for 1-click switch-back
    const relaxedBtn = within(poseCard).getByRole('button', {
      name: 'Relaxed stance',
    })
    await user.click(relaxedBtn)
    expect(relaxedBtn).toHaveAttribute('aria-pressed', 'true')
    expect(pinnedPoseTile).toHaveAttribute('aria-pressed', 'false')

    // One-click switch back activates pinned template and clears built-in selection
    await user.click(pinnedPoseTile)
    expect(pinnedPoseTile).toHaveAttribute('aria-pressed', 'true')
    expect(relaxedBtn).toHaveAttribute('aria-pressed', 'false')

    // Clearing pinned template restores More templates
    await user.click(
      within(poseCard).getByRole('button', { name: 'Remove Front standing' })
    )
    expect(
      within(poseCard).getByRole('button', { name: 'More templates' })
    ).toBeInTheDocument()

    // Switch to Styling looks shelf & Apply look while preserving the user portrait
    await user.click(screen.getByRole('radio', { name: 'Styling looks' }))
    const applyBtns = await screen.findAllByRole('button', {
      name: 'Apply look',
    })
    expect(screen.getByText('Studio gesture')).toBeInTheDocument()
    await user.click(applyBtns[0])
    await waitFor(() =>
      expect(postMock).toHaveBeenCalledWith(
        '/api/assets/v1/resolve',
        {
          surface: 'web',
          items: TEMPLATES_RESPONSE.data.data.presets[0].references,
        },
        expect.any(Object)
      )
    )
    expect(
      screen.getByRole('button', { name: 'Replace Character reference' })
    ).toBeInTheDocument()
    expect(
      screen.queryByText('Character reference 1/3')
    ).not.toBeInTheDocument()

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
          subject_images: [
            '/api/reference-templates/portrait-short-natural/asset/default',
          ],
          subject_pins: [
            {
              asset_id: 'portrait-short-natural',
              revision: 'v1',
              variant: 'default',
              usage: 'portrait',
            },
          ],
          references: [
            {
              template_id: 'pose-stand-front',
              revision: 'v1',
              variant: 'depth',
              slot: 'pose',
              title: 'Front standing',
            },
          ],
          view_mode: 'portrait',
          aspect_ratio: '3:4',
        }),
        expect.any(Object)
      )
    })

    // Switching back to Character builder leaves BuilderPanel + AccHead counts intact without Optional corner badge
    await user.click(screen.getByRole('radio', { name: 'Character builder' }))
    expect(screen.getByText('Character type')).toBeInTheDocument()
    expect(screen.queryByText('Optional')).not.toBeInTheDocument()
  })

  it('uses /api/influencer/v1/options billing_quote and omits X-Omnimux-Group when submitting gpt-image-2.6', async () => {
    const baseImpl = getMock.getMockImplementation()
    getMock.mockImplementation(
      (url: string, config?: { params?: Record<string, string> }) => {
        if (url === '/api/influencer/v1/options') {
          return Promise.resolve({
            data: {
              success: true,
              data: {
                version: 1,
                character: {
                  models: [
                    {
                      id: 'gpt-image-2.6',
                      available: true,
                      billing_quote: {
                        kind: 'tiered',
                        unit: 'image',
                        groups: {
                          default: {
                            ratio: 1.3,
                            tiers: [
                              {
                                tier: '1k',
                                when: { resolution: '1K' },
                                unit_usd: 0.0143,
                              },
                            ],
                          },
                        },
                      },
                    },
                  ],
                },
                styling: {
                  default_model: 'gpt-image-2.6',
                  models: [
                    {
                      id: 'gpt-image-2.6',
                      available: true,
                      billing_quote: {
                        kind: 'tiered',
                        unit: 'image',
                        groups: {
                          default: {
                            ratio: 1.3,
                            tiers: [
                              {
                                tier: '1k',
                                when: { resolution: '1K' },
                                unit_usd: 0.0143,
                              },
                            ],
                          },
                        },
                      },
                    },
                  ],
                },
              },
            },
          })
        }
        return baseImpl
          ? baseImpl(url, config)
          : Promise.resolve({ data: { success: true, data: {} } })
      }
    )

    const user = userEvent.setup()
    const client = createAppQueryClient()

    render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    await user.click(
      await screen.findByRole('radio', { name: 'Image styling' })
    )
    await user.click(
      await screen.findByRole('button', { name: 'Character reference' })
    )
    await user.click(
      await screen.findByRole('radio', { name: 'Reference templates' })
    )
    await user.click(
      await screen.findByRole('button', { name: 'Short crop portrait' })
    )

    expect(await screen.findByText(/0\.143/)).toBeInTheDocument()

    const generateBtn = screen.getByRole('button', { name: /Generate/i })
    await waitFor(() => expect(generateBtn).toBeEnabled())
    await user.click(generateBtn)

    await waitFor(() => {
      const stylingCall = postMock.mock.calls.find(
        ([url]) => url === '/pg/influencer/styling'
      )
      expect(stylingCall).toBeTruthy()
      const payload = stylingCall?.[1] as Record<string, unknown>
      const opts = stylingCall?.[2] as { headers?: Record<string, string> }
      expect(payload.model).toBe('gpt-image-2.6')
      expect(payload).not.toHaveProperty('group')
      expect(opts.headers ?? {}).not.toHaveProperty('X-Omnimux-Group')
    })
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
      artifacts: [{ content_url: 'https://cdn.example.com/styled.png' }],
      properties: {
        origin_model_name: 'gpt-image-2.6',
        input: JSON.stringify({
          kind: 'styling',
          subject_images: [
            '/api/reference-templates/portrait-short-natural/asset/default',
          ],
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

    expect(
      screen.getByRole('button', { name: 'Regenerate' })
    ).toBeInTheDocument()
    const restyleBtn = screen.getByRole('button', { name: 'Restyle' })
    expect(restyleBtn).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Turn to motion' })
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Generate multi-view' })
    ).not.toBeInTheDocument()

    await user.click(restyleBtn)
    expect(onRestyleResult).toHaveBeenCalledWith(stylingTask)
  })

  it('submits absolute gateway artifact URL when picking a history asset as subject', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()

    getMock.mockImplementation((url: string) => {
      if (url === '/api/influencer/taxonomy') {
        return Promise.resolve(TAXONOMY_RESPONSE)
      }
      if (url === '/api/influencer/presets') {
        return Promise.resolve({ data: { success: true, data: { items: [] } } })
      }
      if (url === '/api/user/self/groups') {
        return Promise.resolve({
          data: { success: true, data: { default: { ratio: 1 } } },
        })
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
                  artifacts: [
                    {
                      content_url:
                        'https://gateway.example.test/v1/tasks/task-hist-gw/artifacts/main/content',
                    },
                  ],
                },
                {
                  id: 12,
                  task_id: 'task-hist-rel',
                  action: 'influencer_sheet',
                  status: 'SUCCESS',
                  submit_time: 1700000050,
                  artifacts: [
                    {
                      content_url:
                        '/v1/tasks/task-hist-rel/artifacts/main/content',
                    },
                  ],
                },
              ],
              total: 2,
            },
          },
        })
      }
      return Promise.resolve({
        data: { success: true, data: TEMPLATES_RESPONSE.data.data },
      })
    })

    render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    await user.click(
      await screen.findByRole('radio', { name: 'Image styling' })
    )
    await user.click(
      await screen.findByRole('button', { name: 'Character reference' })
    )

    const historyButtons = await screen.findAllByRole('button', {
      name: 'History asset',
    })
    expect(historyButtons).toHaveLength(1)
    await user.click(historyButtons[0])
    expect(
      screen.getByRole('button', { name: 'Replace Character reference' })
    ).toBeInTheDocument()
    expect(
      screen.queryByText('Character reference 1/3')
    ).not.toBeInTheDocument()

    const generateBtn = screen.getByRole('button', { name: /Generate/i })
    await waitFor(() => expect(generateBtn).toBeEnabled())
    await user.click(generateBtn)

    await waitFor(() => {
      expect(postMock).toHaveBeenCalledWith(
        '/pg/influencer/styling',
        expect.objectContaining({
          subject_images: [
            'https://gateway.example.test/v1/tasks/task-hist-gw/artifacts/main/content',
          ],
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

    await user.click(
      await screen.findByRole('radio', { name: 'Image styling' })
    )

    const slimBtn = await screen.findByRole('button', { name: 'Slim' })
    const freshNaturalBtn = screen.getByRole('button', {
      name: 'Fresh natural',
    })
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

  it('exposes Furniture and Animals accordions with More templates and submits both references to styling generation', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()

    render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    await user.click(
      await screen.findByRole('radio', { name: 'Image styling' })
    )

    await user.click(
      screen.getByRole('button', { name: 'Character reference' })
    )
    await user.click(
      await screen.findByRole('radio', { name: 'Reference templates' })
    )
    await user.click(
      await screen.findByRole('button', { name: 'Short crop portrait' })
    )

    const furnitureCard = screen
      .getByRole('button', { name: 'Furniture' })
      .closest('.inf-acc') as HTMLElement
    await user.click(
      within(furnitureCard).getByRole('button', { name: 'Furniture' })
    )
    await user.click(
      within(furnitureCard).getByRole('button', { name: 'More templates' })
    )
    await user.click(
      await screen.findByRole('button', {
        name: 'Ming Horseshoe Armchair (Huanghuali)',
      })
    )

    const animalCard = screen
      .getByRole('button', { name: 'Animals' })
      .closest('.inf-acc') as HTMLElement
    await user.click(
      within(animalCard).getByRole('button', { name: 'Animals' })
    )
    await user.click(
      within(animalCard).getByRole('button', { name: 'More templates' })
    )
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
              revision: 'v1',
            }),
            expect.objectContaining({
              slot: 'animal',
              template_id: 'shisei-animal-a004',
              revision: 'v1',
            }),
          ]),
        }),
        expect.any(Object)
      )
    })
  })

  it('never picks hidden 9th slot option during Randomize and strips stale cached keep_original entries', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()
    const randomSpy = vi.spyOn(Math, 'random').mockReturnValue(0.9999)

    const staleTaxonomyResponse = {
      ...TAXONOMY_RESPONSE,
      data: {
        ...TAXONOMY_RESPONSE.data,
        styling: {
          ...TAXONOMY_RESPONSE.data.styling,
          categories: TAXONOMY_RESPONSE.data.styling.categories.map((cat) =>
            cat.id === 'body_type'
              ? {
                  ...cat,
                  default_option: 'keep_original',
                  options: [
                    { id: 'keep_original', label_en: 'Keep original' },
                    ...cat.options,
                  ],
                }
              : cat
          ),
        },
      },
    }

    let useFresh = false
    getMock.mockImplementation((url: string) => {
      if (url === '/api/influencer/taxonomy') {
        return Promise.resolve(
          useFresh ? TAXONOMY_RESPONSE : staleTaxonomyResponse
        )
      }
      if (url === '/api/pricing') {
        return Promise.resolve({
          data: {
            success: true,
            data: [
              {
                model_name: 'gpt-image-2.6',
                model_price: 0.04,
                enable_groups: ['default'],
              },
            ],
            group_ratio: { default: 1 },
          },
        })
      }
      if (url === '/api/user/groups') {
        return Promise.resolve({
          data: { success: true, data: { default: { ratio: 1 } } },
        })
      }
      return Promise.resolve({ data: { success: true, data: {} } })
    })

    const { rerender } = render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    await user.click(
      await screen.findByRole('radio', { name: 'Image styling' })
    )
    expect(
      screen.queryByRole('button', { name: 'Keep original' })
    ).not.toBeInTheDocument()

    // Simulate background refetch replacing cached taxonomy with clean styling taxonomy
    useFresh = true
    await client.invalidateQueries({ queryKey: ['influencer', 'taxonomy'] })
    rerender(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    // No active indicator dot should linger on Build from stale keep_original default
    await waitFor(() => {
      const buildCard = screen
        .getByRole('button', { name: 'Build' })
        .closest('.inf-acc') as HTMLElement
      expect(buildCard.querySelector('.inf-acc-active-dot')).toBeNull()
    })

    // With Math.random = 0.9999, Randomize on Outfit (9 options capped to 8) must pick 8th card (Athleisure), never 9th (Vintage denim)
    await user.click(screen.getByRole('button', { name: 'Outfit' }))
    await user.click(screen.getByRole('button', { name: 'Randomize' }))
    expect(screen.getByRole('button', { name: 'Athleisure' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(
      screen.queryByRole('button', { name: 'Vintage denim' })
    ).not.toBeInTheDocument()
    randomSpy.mockRestore()
  })

  it('keeps subject picker open for multi-select, toggles removal, previews, drops files, and renders unified grid', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()
    const onClose = vi.fn()
    const onSelectSubject = vi.fn()
    const onRemoveSubject = vi.fn()
    const onPreviewImage = vi.fn()
    const onUploadFiles = vi.fn()

    const uploadedCharacters = [
      { url: 'https://cdn.example.com/u1.png', fileName: 'Look 1' },
      { url: 'https://cdn.example.com/u2.png', fileName: 'Look 2' },
      { url: 'https://cdn.example.com/u3.png', fileName: 'Look 3' },
      { url: 'https://cdn.example.com/u4.png', fileName: 'Look 4' },
    ]
    const onLoadMore = vi.fn()

    const renderPicker = (
      selectedUrls: string[],
      extra?: {
        target?: { kind: 'subject' } | { kind: 'slot'; slot: 'pose' }
        hasMore?: boolean
        isFetchingMore?: boolean
        loadMoreFailed?: boolean
        onSelectSlotUpload?: (
          slot: StylingRefSlot,
          ref: StylingReferenceMeta
        ) => void
      }
    ) => (
      <QueryClientProvider client={client}>
        <div className='influencer-page'>
          <StylingReferencePicker
            target={extra?.target ?? { kind: 'subject' }}
            selectedUrls={selectedUrls}
            uploadedCharacters={uploadedCharacters}
            pendingUploads={[]}
            historyItems={[]}
            hasMore={extra?.hasMore}
            isFetchingMore={extra?.isFetchingMore}
            loadMoreFailed={extra?.loadMoreFailed}
            onLoadMore={onLoadMore}
            onClose={onClose}
            onUploadFiles={onUploadFiles}
            onSelectSubject={onSelectSubject}
            onRemoveSubject={onRemoveSubject}
            onPreviewImage={onPreviewImage}
            onSelectSlotTemplate={vi.fn()}
            onSelectSlotUpload={extra?.onSelectSlotUpload ?? vi.fn()}
          />
        </div>
      </QueryClientProvider>
    )

    const { rerender, container } = render(renderPicker([], { hasMore: true }))

    const panel = container.querySelector(
      '.inf-character-picker'
    ) as HTMLElement
    const grid = container.querySelector('.inf-character-grid') as HTMLElement
    expect(panel).toHaveClass('inf-character-picker-wide')
    expect(grid).not.toBeNull()
    expect(container.querySelector('.inf-picker-grid')).toBeNull()
    expect(
      within(panel).getByRole('heading', { name: 'Character reference' })
    ).toBeInTheDocument()
    expect(within(panel).getByText('0/3')).toBeInTheDocument()

    // Empty sentinel stays inside grid while Load more button renders outside grid
    const sentinel = grid.querySelector('.inf-picker-sentinel') as HTMLElement
    expect(sentinel).not.toBeNull()
    expect(sentinel.textContent).toBe('')
    const loadMoreBtn = within(panel).getByRole('button', { name: 'Load more' })
    expect(grid.contains(loadMoreBtn)).toBe(false)
    await user.click(loadMoreBtn)
    expect(onLoadMore).toHaveBeenCalledTimes(1)

    // Retry loading more state
    rerender(renderPicker([], { loadMoreFailed: true }))
    expect(
      within(panel).getByRole('button', { name: 'Retry loading more' })
    ).toBeInTheDocument()

    // Drop allowed PNG file uploads; unsupported GIF is ignored
    const pngFile = new File(['img'], 'drop.png', { type: 'image/png' })
    const gifFile = new File(['gif'], 'ignore.gif', { type: 'image/gif' })
    fireEvent.drop(panel, { dataTransfer: { files: [pngFile, gifFile] } })
    expect(onUploadFiles).toHaveBeenCalledWith([pngFile])
    onUploadFiles.mockClear()

    // Preview card
    await user.click(
      within(panel).getByRole('button', { name: 'Preview: Look 1' })
    )
    expect(onPreviewImage).toHaveBeenCalledWith(
      'https://cdn.example.com/u1.png'
    )

    // Pick 1/3 and 2/3 without closing
    await user.click(within(panel).getByRole('button', { name: 'Look 1' }))
    expect(onSelectSubject).toHaveBeenCalledWith(
      'https://cdn.example.com/u1.png',
      'Look 1',
      'upload'
    )
    expect(onClose).not.toHaveBeenCalled()

    rerender(renderPicker(['https://cdn.example.com/u1.png']))
    expect(within(panel).getByText('1/3')).toBeInTheDocument()

    await user.click(within(panel).getByRole('button', { name: 'Look 2' }))
    expect(onClose).not.toHaveBeenCalled()

    rerender(
      renderPicker([
        'https://cdn.example.com/u1.png',
        'https://cdn.example.com/u2.png',
      ])
    )
    expect(within(panel).getByText('2/3')).toBeInTheDocument()

    // Clicking an already-selected card removes it; simulate parent removal to 1/3 before adding 2nd & 3rd
    await user.click(within(panel).getByRole('button', { name: 'Look 1' }))
    expect(onRemoveSubject).toHaveBeenCalledWith(
      'https://cdn.example.com/u1.png'
    )
    expect(onClose).not.toHaveBeenCalled()

    rerender(renderPicker(['https://cdn.example.com/u2.png']))
    await user.click(within(panel).getByRole('button', { name: 'Look 1' }))
    rerender(
      renderPicker([
        'https://cdn.example.com/u2.png',
        'https://cdn.example.com/u1.png',
      ])
    )

    // Selecting the 3rd image closes the picker automatically
    await user.click(within(panel).getByRole('button', { name: 'Look 3' }))
    expect(onSelectSubject).toHaveBeenLastCalledWith(
      'https://cdn.example.com/u3.png',
      'Look 3',
      'upload'
    )
    expect(onClose).toHaveBeenCalledTimes(1)

    // At 3/3 subject capacity, Upload image and unselected cards are disabled, and drop is blocked
    rerender(
      renderPicker([
        'https://cdn.example.com/u1.png',
        'https://cdn.example.com/u2.png',
        'https://cdn.example.com/u3.png',
      ])
    )
    expect(
      within(panel).getByRole('button', { name: 'Upload image' })
    ).toBeDisabled()
    expect(within(panel).getByRole('button', { name: 'Look 4' })).toBeDisabled()
    fireEvent.drop(panel, { dataTransfer: { files: [pngFile] } })
    expect(onUploadFiles).not.toHaveBeenCalled()

    // Slot mode renders slot heading without N/3 count pill and closes immediately on pick
    onClose.mockClear()
    const onSelectSlotUpload =
      vi.fn<(slot: StylingRefSlot, ref: StylingReferenceMeta) => void>()
    rerender(
      renderPicker([], {
        target: { kind: 'slot', slot: 'pose' },
        onSelectSlotUpload,
      })
    )
    expect(
      within(panel).getByRole('heading', { name: 'Pose' })
    ).toBeInTheDocument()
    expect(within(panel).queryByText('0/3')).not.toBeInTheDocument()
    await user.click(within(panel).getByRole('radio', { name: 'My assets' }))
    await user.click(within(panel).getByRole('button', { name: 'Look 1' }))
    expect(onSelectSlotUpload).toHaveBeenCalledWith('pose', {
      slot: 'pose',
      url: 'https://cdn.example.com/u1.png',
      title: 'Look 1',
    })
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('keeps MediaSlot fallback Upload a reference image copy when onOpenPicker is omitted', () => {
    render(
      <MediaSlot
        kind='image'
        variant='reference'
        label='Style reference'
        hint=''
        accept='image/png'
        onPick={vi.fn()}
        onClear={vi.fn()}
      />
    )
    expect(screen.getByText('Upload a reference image')).toBeInTheDocument()
  })

  it('omits Character reference echo from StylingSettingsSummary and hides Show more unless overflowing', async () => {
    const user = userEvent.setup()

    const { rerender, container } = render(
      <StylingSettingsSummary
        references={{}}
        selection={{}}
        viewMode='portrait'
        aspectRatio='3:4'
        onReset={vi.fn()}
      />
    )

    const preview = container.querySelector(
      '.inf-settings-preview'
    ) as HTMLParagraphElement
    expect(preview.textContent).toBe('3:4 / Single')
    expect(preview.textContent).not.toContain('Character reference')
    expect(
      screen.queryByRole('button', { name: 'Show more' })
    ).not.toBeInTheDocument()

    // Simulate vertical overflow on preview element
    Object.defineProperty(preview, 'clientHeight', {
      configurable: true,
      value: 36,
    })
    Object.defineProperty(preview, 'scrollHeight', {
      configurable: true,
      value: 72,
    })

    rerender(
      <StylingSettingsSummary
        references={{
          costume: {
            slot: 'costume',
            url: '/o.png',
            title: 'Oversized suit jacket',
          },
        }}
        selection={{}}
        viewMode='portrait'
        aspectRatio='3:4'
        onReset={vi.fn()}
      />
    )

    const showMore = await screen.findByRole('button', { name: 'Show more' })
    await user.click(showMore)
    expect(
      screen.getByRole('button', { name: 'Show less' })
    ).toBeInTheDocument()
  })

  it('keeps the template browse order through source switches and refreshes it after reopening', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()
    const renderPicker = (open: boolean) => (
      <QueryClientProvider client={client}>
        <div className='influencer-page'>
          <StylingReferencePicker
            target={open ? { kind: 'slot', slot: 'pose' } : null}
            selectedUrls={[]}
            uploadedCharacters={[]}
            pendingUploads={[]}
            historyItems={[]}
            onClose={vi.fn()}
            onUploadFiles={vi.fn()}
            onSelectSubject={vi.fn()}
            onSelectSlotTemplate={vi.fn()}
            onSelectSlotUpload={vi.fn()}
          />
        </div>
      </QueryClientProvider>
    )
    const { rerender } = render(renderPicker(true))
    const browseRequests = () =>
      getMock.mock.calls.filter(
        ([url, config]) =>
          url === '/api/assets/v1/items' && config.params.usage === 'pose'
      )
    await screen.findByRole('button', { name: 'Front standing' })
    const initialSeed = browseRequests()[0][1].params.shuffle_seed
    expect(initialSeed).toMatch(/^[A-Za-z0-9_-]{1,64}$/)

    await user.click(screen.getByRole('radio', { name: 'My assets' }))
    expect(screen.queryByRole('button', { name: 'Front standing' })).toBeNull()
    await user.click(screen.getByRole('radio', { name: 'Reference templates' }))
    expect(screen.getByRole('button', { name: 'Front standing' })).toBeVisible()
    expect(browseRequests()).toHaveLength(1)

    rerender(renderPicker(false))
    rerender(renderPicker(true))
    await screen.findByRole('button', { name: 'Front standing' })
    expect(browseRequests()).toHaveLength(2)
    const reopenedSeed = browseRequests()[1][1].params.shuffle_seed
    expect(reopenedSeed).toMatch(/^[A-Za-z0-9_-]{1,64}$/)
    expect(reopenedSeed).not.toBe(initialSeed)
  })

  it('expands header search on templates tab, handles / shortcut, two-stage Escape, clear focus, and smart blur', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()
    getMock.mockImplementation((url: string) => {
      if (
        url.startsWith('/api/assets/v1/items') ||
        url.startsWith('/api/reference-templates')
      ) {
        return Promise.resolve(TEMPLATES_RESPONSE)
      }
      return Promise.resolve({ data: { success: true, data: {} } })
    })

    const onClose = vi.fn()
    const { container } = render(
      <QueryClientProvider client={client}>
        <div className='influencer-page'>
          <StylingReferencePicker
            target={{ kind: 'slot', slot: 'pose' }}
            selectedUrls={[]}
            uploadedCharacters={[]}
            pendingUploads={[]}
            historyItems={[]}
            onClose={onClose}
            onUploadFiles={vi.fn()}
            onSelectSubject={vi.fn()}
            onSelectSlotTemplate={vi.fn()}
            onSelectSlotUpload={vi.fn()}
          />
        </div>
      </QueryClientProvider>
    )

    const searchWrap = container.querySelector('.inf-header-search')
    expect(searchWrap).toBeInstanceOf(HTMLElement)
    const searchPill = container.querySelector('.inf-header-search-pill')
    expect(searchPill).toBeInstanceOf(HTMLElement)
    const triggerBtn = screen.getByRole('button', { name: 'Search templates' })
    const closeBtn = screen.getByRole('button', { name: 'Close panel' })

    expect(searchWrap).toHaveAttribute('data-open', 'false')
    expect(searchWrap).toHaveAttribute('data-hidden', 'false')
    expect(searchPill).toHaveAttribute('aria-hidden', 'true')
    expect(
      screen.queryByRole('searchbox', { name: 'Search templates' })
    ).not.toBeInTheDocument()

    await user.click(triggerBtn)
    await waitFor(() => expect(searchWrap).toHaveAttribute('data-open', 'true'))
    const searchInput = screen.getByRole('searchbox', {
      name: 'Search templates',
    })
    // Duplicate inline browser search input should not appear inside body.
    expect(
      screen.getAllByRole('searchbox', { name: 'Search templates' })
    ).toHaveLength(1)
    expect(triggerBtn).toHaveAttribute('aria-hidden', 'true')
    await waitFor(() => expect(searchInput).toHaveFocus())
    expect(
      screen.queryByRole('button', { name: 'Clear search' })
    ).not.toBeInTheDocument()

    await user.type(searchInput, 'dance')
    expect(searchWrap).toHaveAttribute('data-has-query', 'true')

    const pickerBody = container.querySelector('.inf-character-picker-body')
    expect(pickerBody).toBeTruthy()

    // Outside pointerdown and focus blur with non-empty query keep header search open.
    if (pickerBody) fireEvent.pointerDown(pickerBody)
    fireEvent.blur(searchInput, { relatedTarget: closeBtn })
    expect(searchWrap).toHaveAttribute('data-open', 'true')

    // Pressing Escape on the Clear button clears query, returns focus to input, and does not close picker.
    const clearBtn = screen.getByRole('button', { name: 'Clear search' })
    clearBtn.focus()
    expect(clearBtn).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(searchInput).toHaveValue('')
    expect(searchInput).toHaveFocus()
    expect(searchWrap).toHaveAttribute('data-open', 'true')
    expect(onClose).not.toHaveBeenCalled()

    // Clear button click resets non-empty query while keeping input open & focused.
    await user.type(searchInput, 'pose')
    await user.click(screen.getByRole('button', { name: 'Clear search' }))
    expect(searchInput).toHaveValue('')
    expect(searchWrap).toHaveAttribute('data-open', 'true')
    expect(searchInput).toHaveFocus()

    // Second Escape on empty input collapses & refocuses trigger.
    await user.keyboard('{Escape}')
    expect(searchWrap).toHaveAttribute('data-open', 'false')
    expect(searchPill).toHaveAttribute('aria-hidden', 'true')
    expect(triggerBtn).toHaveFocus()

    // '/' shortcut opens search from outside inputs; moving focus out while empty collapses it.
    triggerBtn.blur()
    await user.keyboard('/')
    await waitFor(() => expect(searchWrap).toHaveAttribute('data-open', 'true'))
    await waitFor(() => expect(searchInput).toHaveFocus())
    fireEvent.blur(searchInput, { relatedTarget: closeBtn })
    expect(searchWrap).toHaveAttribute('data-open', 'false')

    // Empty outside pointerdown collapses search too.
    await user.click(triggerBtn)
    await waitFor(() => expect(searchWrap).toHaveAttribute('data-open', 'true'))
    if (pickerBody) fireEvent.pointerDown(pickerBody)
    expect(searchWrap).toHaveAttribute('data-open', 'false')

    // Switching to My assets hides the search control from UI and a11y tree.
    await user.click(screen.getByRole('radio', { name: 'My assets' }))
    expect(searchWrap).toHaveAttribute('data-hidden', 'true')
    expect(searchWrap).toHaveAttribute('aria-hidden', 'true')
    expect(
      screen.queryByRole('button', { name: 'Search templates' })
    ).not.toBeInTheDocument()
  })

  it('marks header tabs inert and aria-hidden when search obscures compact headers', async () => {
    const user = userEvent.setup()
    const client = createAppQueryClient()
    const origMatchMedia = window.matchMedia
    Object.defineProperty(window, 'matchMedia', {
      configurable: true,
      value: vi.fn().mockImplementation((query: string) => ({
        matches: query === '(max-width: 1099px)',
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    })
    try {
      const { container } = render(
        <QueryClientProvider client={client}>
          <div className='influencer-page'>
            <StylingReferencePicker
              target={{ kind: 'slot', slot: 'pose' }}
              selectedUrls={[]}
              uploadedCharacters={[]}
              pendingUploads={[]}
              historyItems={[]}
              onClose={vi.fn()}
              onUploadFiles={vi.fn()}
              onSelectSubject={vi.fn()}
              onSelectSlotTemplate={vi.fn()}
              onSelectSlotUpload={vi.fn()}
            />
          </div>
        </QueryClientProvider>
      )

      const header = container.querySelector('.inf-character-picker-header')
      const headWrap = container.querySelector('.inf-picker-head-wrap')
      expect(header).toHaveAttribute('data-search-obscures-header', 'false')
      expect(headWrap).not.toHaveAttribute('aria-hidden')

      await user.click(screen.getByRole('button', { name: 'Search templates' }))
      expect(header).toHaveAttribute('data-search-obscures-header', 'true')
      expect(headWrap).toHaveAttribute('aria-hidden', 'true')
      expect(headWrap).toHaveAttribute('inert')
    } finally {
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        value: origMatchMedia,
      })
    }
  })

  it('auto-expands overflow view modes when an overflow layout is active', async () => {
    const baseState = {
      subjectImages: [],
      references: {},
      pinnedReferences: {},
      randomizedRefSlots: {},
      selection: {},
      locks: {},
      openGroups: [],
      viewMode: 'portrait' as const,
      lastSingleAspectRatio: '3:4' as const,
      aspectRatio: '3:4' as const,
      promptOpen: false,
      userPrompt: '',
      preferredModel: '',
    }
    const commonProps = {
      locks: {},
      assetsRef: { current: null },
      onOpenPicker: vi.fn(),
      onUploadSubjectFiles: vi.fn(),
      onClearSubjects: vi.fn(),
      onActivatePinnedReference: vi.fn(),
      onClearReference: vi.fn(),
      onToggleGroup: vi.fn(),
      onPickOption: vi.fn(),
      onViewModeChange: vi.fn(),
      onAspectRatioChange: vi.fn(),
      onPromptOpenChange: vi.fn(),
      onUserPromptChange: vi.fn(),
    }

    const { rerender } = render(
      <StylingPanel {...commonProps} state={baseState} />
    )
    expect(
      screen.getByRole('button', { name: 'More layouts (4)' })
    ).toHaveAttribute('aria-expanded', 'false')
    expect(
      screen.queryByRole('button', { name: '8-view' })
    ).not.toBeInTheDocument()

    rerender(
      <StylingPanel
        {...commonProps}
        state={{ ...baseState, viewMode: 'multiview_8', aspectRatio: '16:9' }}
      />
    )
    expect(screen.getByRole('button', { name: 'Show less' })).toHaveAttribute(
      'aria-expanded',
      'true'
    )
    expect(screen.getByRole('button', { name: '8-view' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
  })

  it('renders 8 dynamic quick-pick cards with permanent More templates, promotes external pins to slot 1, and shows shimmer before load', async () => {
    const user = userEvent.setup()
    const baseGetImpl = getMock.getMockImplementation()
    getMock.mockImplementation(
      (url: string, config?: { params?: Record<string, string> }) => {
        if (url === '/api/influencer/styling/quick-picks') {
          return Promise.resolve({
            data: {
              success: true,
              data: {
                catalog_version: 'qp-test-v1',
                limit: 8,
                slots: {
                  pose: Array.from({ length: 8 }, (_, idx) => ({
                    kind: 'template',
                    slot: 'pose',
                    id: `pose-qp-${idx + 1}`,
                    source: idx === 0 ? 'personal' : 'curated',
                    title: `Quick Pose ${idx + 1}`,
                    thumb_url: `https://files.example.test/thumbs/pose-${idx + 1}.webp`,
                    url: `https://files.example.test/media/pose-${idx + 1}.png`,
                    revision: `rev-${idx + 1}`,
                    variant: 'front',
                  })),
                },
              },
            },
          })
        }
        return baseGetImpl
          ? baseGetImpl(url, config)
          : Promise.resolve({ data: { success: true, data: {} } })
      }
    )

    const client = createAppQueryClient()
    render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    await user.click(
      await screen.findByRole('radio', { name: 'Image styling' })
    )
    const poseBtn = await screen.findByRole('button', { name: 'Pose' })
    const poseCard = poseBtn.closest('.inf-acc') as HTMLElement
    await user.click(poseBtn)

    // 8 dynamic cards + permanent 9th More templates tile.
    expect(
      await within(poseCard).findByRole('button', { name: 'Quick Pose 8' })
    ).toBeInTheDocument()
    const body = poseCard.querySelector('.inf-acc-body') as HTMLElement
    expect(body.children.length).toBe(9)
    expect(
      within(poseCard).getByRole('button', { name: 'More templates' })
    ).toBeInTheDocument()

    // Unloaded thumbnail renders shimmer skeleton before image load completes.
    expect(body.querySelector('[data-slot="skeleton"]')).not.toBeNull()

    // Selecting an external template promotes it to Slot 1, keeps 7 quick picks + permanent 9th More templates.
    await user.click(
      within(poseCard).getByRole('button', { name: 'More templates' })
    )
    await user.click(await screen.findByRole('radio', { name: 'Depth map' }))
    await user.click(
      await screen.findByRole('button', { name: 'Front standing' })
    )
    expect(body.children.length).toBe(9)
    expect(
      within(body.children[0] as HTMLElement).getByRole('button', {
        name: 'Front standing',
      })
    ).toHaveAttribute('aria-pressed', 'true')
    expect(
      within(poseCard).getByRole('button', { name: 'More templates' })
    ).toBeInTheDocument()
    expect(
      within(poseCard).queryByRole('button', { name: 'Quick Pose 8' })
    ).not.toBeInTheDocument()

    // Clicking a dynamic cloud card selects it as an active reference.
    const qp1 = within(poseCard).getByRole('button', { name: 'Quick Pose 1' })
    await user.click(qp1)
    expect(
      within(poseCard).getByRole('button', { name: 'Quick Pose 1' })
    ).toHaveAttribute('aria-pressed', 'true')
  })

  it('includes independent hair and lighting slots and remaps legacy lighting pins', async () => {
    const { STYLING_REF_SLOTS, stylingReferencesFromArray } = await import(
      '../lib/styling'
    )
    expect(STYLING_REF_SLOTS).toContain('hair')
    expect(STYLING_REF_SLOTS).toContain('lighting')

    const remapped = stylingReferencesFromArray([
      {
        slot: 'style',
        template_id: 'shisei-light-l038',
        url: 'https://files.example/light_L038.webp',
      },
      {
        slot: 'style',
        template_id: 'style-art-film-35mm-warm',
        url: 'https://files.example/art_35mm.webp',
        prompt_only: true,
      },
    ])
    expect(remapped.lighting?.slot).toBe('lighting')
    expect(remapped.lighting?.template_id).toBe('shisei-light-l038')
    expect(remapped.style?.slot).toBe('style')
    expect(remapped.style?.prompt_only).toBe(true)
  })

  it('keeps dynamic template slots re-rollable on Randomize and uses English titles under English locale', async () => {
    const user = userEvent.setup()
    const baseGetImpl = getMock.getMockImplementation()
    getMock.mockImplementation(
      (url: string, config?: { params?: Record<string, string> }) => {
        if (url === '/api/influencer/styling/quick-picks') {
          return Promise.resolve({
            data: {
              success: true,
              data: {
                catalog_version: 'qp-test-v2',
                limit: 8,
                slots: {
                  pose: [
                    {
                      kind: 'template',
                      slot: 'pose',
                      id: 'pose-rand-a',
                      source: 'curated',
                      title: 'English Pose A',
                      title_zh: '中文姿势 A',
                      thumb_url: 'https://files.example.test/thumbs/rand-a.webp',
                      url: 'https://files.example.test/media/rand-a.png',
                      revision: 'rev-a',
                      variant: 'front',
                    },
                    {
                      kind: 'template',
                      slot: 'pose',
                      id: 'pose-rand-b',
                      source: 'curated',
                      title: 'English Pose B',
                      title_zh: '中文姿势 B',
                      thumb_url: 'https://files.example.test/thumbs/rand-b.webp',
                      url: 'https://files.example.test/media/rand-b.png',
                      revision: 'rev-b',
                      variant: 'front',
                    },
                  ],
                },
              },
            },
          })
        }
        return baseGetImpl
          ? baseGetImpl(url, config)
          : Promise.resolve({ data: { success: true, data: {} } })
      }
    )

    const client = createAppQueryClient()
    render(
      <QueryClientProvider client={client}>
        <InfluencerWorkbench />
      </QueryClientProvider>
    )

    await user.click(
      await screen.findByRole('radio', { name: 'Image styling' })
    )
    const poseBtn = await screen.findByRole('button', { name: 'Pose' })
    const poseCard = poseBtn.closest('.inf-acc') as HTMLElement
    await user.click(poseBtn)
    await within(poseCard).findByRole('button', { name: 'English Pose A' })

    const randSpy = vi.spyOn(Math, 'random')
    try {
      randSpy.mockReturnValue(0.1)
      await user.click(screen.getByRole('button', { name: 'Randomize' }))
      expect(
        await within(poseCard).findByRole('button', { name: 'English Pose A' })
      ).toHaveAttribute('aria-pressed', 'true')
      expect(within(poseCard).queryByText('中文姿势 A')).toBeNull()

      randSpy.mockReturnValue(0.9)
      await user.click(screen.getByRole('button', { name: 'Randomize' }))
      expect(
        await within(poseCard).findByRole('button', { name: 'English Pose B' })
      ).toHaveAttribute('aria-pressed', 'true')
      expect(within(poseCard).queryByText('中文姿势 B')).toBeNull()
    } finally {
      randSpy.mockRestore()
    }
  })

  it('falls back to title_zh in zh locale when title_key is untranslated', async () => {
    const { resolveQuickPickTitle } = await import('../lib/styling')
    const pick = {
      kind: 'template' as const,
      slot: 'style' as const,
      id: 'style-art-jp-oxygen-daylight',
      source: 'curated' as const,
      title: 'Airy Daylight Magazine',
      title_zh: '清透日系氧气',
      title_key: 'Airy Daylight Magazine',
      thumb_url: 'https://files.example.test/thumbs/style-1.webp',
      url: 'https://files.example.test/media/style-1.png',
    }
    const mockT = (key: string) =>
      key === 'Smartphone candid' ? '手机生活感' : key

    expect(resolveQuickPickTitle(pick, mockT, 'zh')).toBe('清透日系氧气')
    expect(resolveQuickPickTitle(pick, mockT, 'zh-CN')).toBe('清透日系氧气')
    expect(resolveQuickPickTitle(pick, mockT, 'en')).toBe(
      'Airy Daylight Magazine'
    )
    expect(
      resolveQuickPickTitle(
        {
          ...pick,
          kind: 'option',
          id: 'smartphone_candid',
          option_id: 'smartphone_candid',
          title: 'Smartphone candid',
          title_zh: undefined,
          title_key: 'Smartphone candid',
        },
        mockT,
        'zh'
      )
    ).toBe('手机生活感')
  })
})
