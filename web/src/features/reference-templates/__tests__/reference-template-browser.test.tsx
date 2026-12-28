import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { describe, expect, it, vi } from 'vitest'

import { ReferenceTemplateBrowser } from '../components/reference-template-browser'
import { ReferenceTemplatePickerDialog } from '../components/reference-template-picker-dialog'
import type { ReferenceTemplatePage } from '../types'

const { getMock } = vi.hoisted(() => ({
  getMock: vi.fn(),
}))

vi.mock('@/lib/api', () => ({
  api: {
    get: getMock,
  },
}))

const MOCK_CATALOG: ReferenceTemplatePage = {
  version: 'catalog-1',
  page: 1,
  page_size: 24,
  has_more: false,
  modalities: [],
  total: 2,
  slots: [
    {
      id: 'pose',
      label_key: 'Pose',
      default_aspect: '3:4',
      facets: [
        {
          key: 'posture',
          label_key: 'Posture',
          options: [
            { id: 'standing', label_key: 'Standing' },
            { id: 'sitting', label_key: 'Sitting' },
          ],
        },
      ],
    },
  ],
  items: [
    {
      id: 'pose-stand-front',
      slot: 'pose',
      revision: 'pose-r1',
      category: 'pose',
      media_type: 'image',
      usages: ['pose'],
      title_key: 'Front standing',
      tags: ['pose', 'standing'],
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
  ],
}

function renderWithQuery(ui: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

describe('ReferenceTemplateBrowser', () => {
  it('defers images without thumbnails until an explicit preview', async () => {
    const item = { ...MOCK_CATALOG.items[0], thumb_url: '' }
    getMock.mockImplementation((url: string) =>
      Promise.resolve({
        data: {
          success: true,
          data: url.endsWith('/pose-stand-front')
            ? { version: MOCK_CATALOG.version, item }
            : { ...MOCK_CATALOG, items: [item] },
        },
      })
    )
    const user = userEvent.setup()
    renderWithQuery(<ReferenceTemplateBrowser slot='pose' onSelect={vi.fn()} />)
    const preview = await screen.findByRole('button', {
      name: 'Preview Front standing',
    })
    expect(
      screen.queryByRole('img', { name: 'Front standing' })
    ).not.toBeInTheDocument()
    await user.click(preview)
    expect(
      await screen.findByRole('img', { name: 'Front standing' })
    ).toHaveAttribute('src', item.variants[0].url)
  })

  it('switches pose variants between mannequin and depth map and forwards selected variant', async () => {
    getMock.mockResolvedValue({
      data: { success: true, data: MOCK_CATALOG },
    })

    const onSelect = vi.fn()
    const user = userEvent.setup()

    renderWithQuery(
      <ReferenceTemplateBrowser slot='pose' onSelect={onSelect} />
    )

    const cardBtn = await screen.findByRole('button', {
      name: 'Front standing',
    })
    expect(cardBtn).toBeInTheDocument()

    const depthToggle = screen.getByRole('radio', { name: 'Depth map' })
    await user.click(depthToggle)
    await user.click(cardBtn)

    expect(onSelect).toHaveBeenCalledWith({
      id: 'pose-stand-front',
      slot: 'pose',
      revision: 'pose-r1',
      variant: 'depth',
      url: '/api/reference-templates/pose-stand-front/asset/depth',
      thumbUrl: '/api/reference-templates/pose-stand-front/asset/depth',
      title: 'Front standing',
    })

    const standingChip = screen.getByRole('button', { name: 'Standing' })
    await user.click(standingChip)
    await waitFor(() => {
      expect(getMock).toHaveBeenCalledWith(
        '/api/assets/v1/items',
        expect.objectContaining({
          params: expect.objectContaining({
            surface: 'web',
            media_type: 'image',
            usage: 'pose',
            'facet.posture': 'standing',
          }),
        })
      )
    })
  })

  it('loads additional pages on Load more, highlights selectedUrls, displays title_zh in zh, and confirms selection from preview lightbox', async () => {
    const user = userEvent.setup()
    const onSelect = vi.fn()
    const page1: ReferenceTemplatePage = {
      ...MOCK_CATALOG,
      slots: [
        {
          id: 'costume',
          label_key: 'Outfit',
          default_aspect: '3:4',
          facets: [],
        },
      ],
      items: [
        {
          id: 'costume-linen-set',
          slot: 'costume',
          revision: 'linen-r1',
          category: 'costume',
          media_type: 'image',
          usages: ['costume'],
          title: 'Linen blazer',
          title_zh: '亚麻西装',
          title_key: 'Linen blazer',
          tags: [],
          facets: {},
          aspect: '3:4',
          safety: 'safe',
          origin: 'shisei',
          sort_order: 1,
          default_variant: 'default',
          thumb_url: 'https://files.omnimux.ai/test/costume-1.webp',
          variants: [
            {
              key: 'default',
              label: 'Default',
              url: 'https://files.omnimux.ai/test/costume-1.webp',
              width: 900,
              height: 1200,
              format: 'webp',
            },
          ],
        },
      ],
      total: 2,
      page: 1,
      page_size: 24,
      has_more: true,
    }
    const page2: ReferenceTemplatePage = {
      ...page1,
      items: [
        {
          id: 'costume-trench-coat',
          slot: 'costume',
          revision: 'trench-r2',
          category: 'costume',
          media_type: 'image',
          usages: ['costume'],
          title: 'Trench coat',
          title_zh: '风衣套装',
          tags: [],
          facets: {},
          aspect: '3:4',
          safety: 'safe',
          origin: 'shisei',
          sort_order: 2,
          default_variant: 'default',
          thumb_url: 'https://files.omnimux.ai/test/costume-2.webp',
          variants: [
            {
              key: 'default',
              label: 'Default',
              url: 'https://files.omnimux.ai/test/costume-2.webp',
              width: 900,
              height: 1200,
              format: 'webp',
            },
          ],
        },
      ],
      page: 2,
      has_more: false,
    }

    getMock.mockImplementation(
      (url: string, config?: { params?: Record<string, unknown> }) => {
        if (url === '/api/assets/v1/items/costume-trench-coat') {
          return Promise.resolve({
            data: {
              success: true,
              data: { version: page2.version, item: page2.items[0] },
            },
          })
        }
        const page = Number(config?.params?.page ?? 1)
        return Promise.resolve({
          data: { success: true, data: page === 2 ? page2 : page1 },
        })
      }
    )

    await i18next.changeLanguage('zh')
    try {
      renderWithQuery(
        <ReferenceTemplateBrowser
          slot='costume'
          selectedUrls={['https://files.omnimux.ai/test/costume-1.webp']}
          onSelect={onSelect}
        />
      )

      const firstCard = await screen.findByRole('button', { name: '亚麻西装' })
      expect(firstCard).toHaveAttribute('aria-pressed', 'true')
      expect(screen.getByText('1 / 2')).toBeInTheDocument()

      await user.click(screen.getByRole('button', { name: 'Load more' }))
      await waitFor(() => {
        expect(getMock).toHaveBeenCalledWith(
          '/api/assets/v1/items',
          expect.objectContaining({
            params: expect.objectContaining({
              usage: 'costume',
              page: '2',
              version: page1.version,
            }),
          })
        )
      })
      expect(
        await screen.findByRole('button', { name: '风衣套装' })
      ).toHaveAttribute('aria-pressed', 'false')
      expect(screen.getByText('2 / 2')).toBeInTheDocument()

      await user.click(screen.getByRole('button', { name: 'Preview 风衣套装' }))
      await user.click(
        await screen.findByRole('button', { name: 'Use template' })
      )

      expect(getMock).toHaveBeenCalledWith(
        '/api/assets/v1/items/costume-trench-coat',
        expect.objectContaining({
          params: { surface: 'web', version: page1.version },
        })
      )
      expect(onSelect).toHaveBeenCalledWith({
        id: 'costume-trench-coat',
        slot: 'costume',
        revision: 'trench-r2',
        variant: 'default',
        url: 'https://files.omnimux.ai/test/costume-2.webp',
        thumbUrl: 'https://files.omnimux.ai/test/costume-2.webp',
        title: '风衣套装',
      })
    } finally {
      await i18next.changeLanguage('en')
    }
  })

  it('starts again from page one when the active catalog version changes', async () => {
    const user = userEvent.setup()
    const onSelect = vi.fn()
    const item = MOCK_CATALOG.items[0]
    getMock
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: { ...MOCK_CATALOG, has_more: true },
        },
      })
      .mockRejectedValueOnce({ response: { status: 409 } })
      .mockResolvedValueOnce({
        data: {
          success: true,
          data: {
            ...MOCK_CATALOG,
            version: 'catalog-2',
            items: [{ ...item, title_key: 'New pose', revision: 'pose-r2' }],
          },
        },
      })
    renderWithQuery(
      <ReferenceTemplateBrowser
        slot='pose'
        shuffleSeed='session-1'
        onSelect={onSelect}
      />
    )
    await screen.findByRole('button', { name: 'Front standing' })
    await user.click(screen.getByRole('button', { name: 'Load more' }))
    const newCard = await screen.findByRole('button', { name: 'New pose' })
    expect(screen.queryByRole('button', { name: 'Front standing' })).toBeNull()
    expect(getMock).toHaveBeenNthCalledWith(
      2,
      '/api/assets/v1/items',
      expect.objectContaining({
        params: expect.objectContaining({
          page: '2',
          version: 'catalog-1',
          shuffle_seed: 'session-1',
        }),
      })
    )
    expect(getMock).toHaveBeenNthCalledWith(
      3,
      '/api/assets/v1/items',
      expect.objectContaining({
        params: expect.objectContaining({
          page: '1',
          shuffle_seed: 'session-1',
        }),
      })
    )
    expect(getMock.mock.calls[2][1].params).not.toHaveProperty('version')
    await user.click(newCard)
    expect(onSelect).toHaveBeenCalledWith(
      expect.objectContaining({ revision: 'pose-r2' })
    )
  })

  it('filters the approved city images using the shared taxonomy and loads thumbnails', async () => {
    const user = userEvent.setup()
    const onSelect = vi.fn()
    const street = {
      ...MOCK_CATALOG.items[0],
      id: 'street-city',
      revision: 'street-r1',
      slot: 'style',
      title_key: 'City street',
      category: 'scene',
      sub_category: 'city',
      usages: ['style', 'scene'],
      thumb_url: '/test/street-thumb.webp',
      default_variant: 'front',
      variants: [
        {
          key: 'front',
          url: '/test/street-original.webp',
          width: 1200,
          height: 900,
          format: 'webp',
        },
      ],
    }
    getMock.mockImplementation((url: string) =>
      Promise.resolve({
        data: {
          success: true,
          data:
            url === '/api/assets/v1/catalog'
              ? {
                  version: MOCK_CATALOG.version,
                  categories: [
                    {
                      id: 'scene',
                      zh: '场景',
                      en: 'Scene',
                      sub_categories: [
                        { id: 'city', zh: '城市街景', en: 'City streets' },
                        { id: 'indoor', zh: '室内场景', en: 'Indoors' },
                      ],
                    },
                  ],
                }
              : { ...MOCK_CATALOG, items: [street], total: 1 },
        },
      })
    )

    renderWithQuery(
      <ReferenceTemplateBrowser slot='scene' onSelect={onSelect} />
    )
    await user.click(
      await screen.findByRole('button', { name: 'City streets' })
    )
    expect(
      await screen.findByRole('img', { name: 'City street' })
    ).toHaveAttribute('src', '/test/street-thumb.webp')
    expect(getMock).toHaveBeenCalledWith(
      '/api/assets/v1/items',
      expect.objectContaining({
        params: expect.objectContaining({
          surface: 'web',
          usage: 'scene',
          media_type: 'image',
          category: 'scene',
          subcategory: 'city',
        }),
      })
    )
    await user.click(await screen.findByRole('button', { name: 'City street' }))
    expect(onSelect).toHaveBeenCalledWith(
      expect.objectContaining({
        slot: 'scene',
        revision: 'street-r1',
        url: '/test/street-original.webp',
      })
    )
  })

  it('switches between multiple slots in ReferenceTemplatePickerDialog with live counts and emits selection', async () => {
    const user = userEvent.setup()
    const onSelect = vi.fn()
    const onOpenChange = vi.fn()

    getMock.mockImplementation(
      (_url: string, config?: { params?: Record<string, unknown> }) => {
        const slot = config?.params?.usage
        if (slot === 'furniture') {
          return Promise.resolve({
            data: {
              success: true,
              data: {
                ...MOCK_CATALOG,
                slot_counts: { pose: 111, furniture: 41, animal: 100 },
                slots: [
                  {
                    id: 'furniture',
                    label_key: 'Furniture',
                    default_aspect: '3:4',
                    facets: [],
                  },
                ],
                items: [
                  {
                    id: 'shisei-furn-f024',
                    revision: 'chair-r1',
                    media_type: 'image',
                    slot: 'furniture',
                    title: 'Ming Horseshoe Armchair (Huanghuali)',
                    tags: ['furniture'],
                    facets: {},
                    aspect: '3:4',
                    safety: 'safe',
                    origin: 'shisei',
                    sort_order: 1,
                    default_variant: 'front',
                    thumb_url: 'https://files.omnimux.ai/test/furn-f024.webp',
                    variants: [
                      {
                        key: 'front',
                        label: 'Front',
                        url: 'https://files.omnimux.ai/test/furn-f024.webp',
                        width: 900,
                        height: 1200,
                        format: 'webp',
                      },
                    ],
                  },
                ],
                total: 1,
              },
            },
          })
        }
        return Promise.resolve({
          data: {
            success: true,
            data: {
              ...MOCK_CATALOG,
              slot_counts: { pose: 111, furniture: 41, animal: 100 },
            },
          },
        })
      }
    )

    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const renderPicker = (open: boolean) => (
      <QueryClientProvider client={client}>
        <ReferenceTemplatePickerDialog
          open={open}
          slot='pose'
          slots={['pose', 'furniture', 'animal']}
          onOpenChange={onOpenChange}
          onSelect={onSelect}
        />
      </QueryClientProvider>
    )
    const { rerender } = render(renderPicker(true))

    await screen.findByRole('button', { name: 'Front standing' })
    const poseRequests = () =>
      getMock.mock.calls.filter(
        ([url, config]) =>
          url === '/api/assets/v1/items' && config.params.usage === 'pose'
      )
    const firstSeed = poseRequests()[0][1].params.shuffle_seed
    expect(firstSeed).toMatch(/^[A-Za-z0-9_-]{1,64}$/)
    const furnitureTab = await screen.findByRole('radio', { name: /Furniture/ })
    expect(furnitureTab).toHaveTextContent('41')
    await user.click(furnitureTab)

    const chairCard = await screen.findByRole('button', {
      name: 'Ming Horseshoe Armchair (Huanghuali)',
    })
    expect(getMock).toHaveBeenCalledWith(
      '/api/assets/v1/items',
      expect.objectContaining({
        params: expect.objectContaining({
          usage: 'furniture',
          shuffle_seed: firstSeed,
        }),
      })
    )
    await user.click(chairCard)

    expect(onSelect).toHaveBeenCalledWith({
      id: 'shisei-furn-f024',
      slot: 'furniture',
      revision: 'chair-r1',
      variant: 'front',
      url: 'https://files.omnimux.ai/test/furn-f024.webp',
      thumbUrl: 'https://files.omnimux.ai/test/furn-f024.webp',
      title: 'Ming Horseshoe Armchair (Huanghuali)',
    })
    expect(onOpenChange).toHaveBeenCalledWith(false)

    rerender(renderPicker(false))
    rerender(renderPicker(true))
    await screen.findByRole('button', { name: 'Front standing' })
    expect(poseRequests()).toHaveLength(2)
    const reopenedSeed = poseRequests()[1][1].params.shuffle_seed
    expect(reopenedSeed).toMatch(/^[A-Za-z0-9_-]{1,64}$/)
    expect(reopenedSeed).not.toBe(firstSeed)
  })

  it('renders Subject facet row above Category and omits counts on facet pills', async () => {
    getMock.mockResolvedValue({
      data: {
        success: true,
        data: {
          ...MOCK_CATALOG,
          slots: [
            {
              id: 'costume',
              label_key: 'Outfit',
              default_aspect: '3:4',
              facets: [
                {
                  key: 'gender',
                  label_key: 'Subject',
                  options: [
                    { id: 'female', label_key: 'Female', count: 173 },
                    { id: 'male', label_key: 'Male', count: 154 },
                    { id: 'unisex', label_key: 'Unisex', count: 69 },
                  ],
                },
                {
                  key: 'category',
                  label_key: 'Category',
                  options: [
                    { id: 'modern', label_key: 'Modern daily', count: 80 },
                    { id: 'chinese', label_key: 'Chinese classic', count: 58 },
                  ],
                },
              ],
            },
          ],
          items: [
            {
              id: 'costume-sample',
              revision: 'costume-r1',
              media_type: 'image',
              slot: 'costume',
              title: 'Sample outfit',
              tags: [],
              facets: { gender: 'female', category: 'modern' },
              aspect: '3:4',
              safety: 'sfw',
              origin: 'omnimux-original',
              sort_order: 1,
              default_variant: 'default',
              thumb_url:
                '/api/reference-templates/costume-sample/asset/default',
              variants: [
                {
                  key: 'default',
                  label_key: 'Default',
                  url: '/api/reference-templates/costume-sample/asset/default',
                  width: 512,
                  height: 682,
                  format: 'webp',
                },
              ],
            },
          ],
          total: 1,
        },
      },
    })

    renderWithQuery(
      <ReferenceTemplateBrowser slot='costume' onSelect={vi.fn()} />
    )

    const subjectGroup = await screen.findByLabelText('Subject')
    const categoryGroup = screen.getByLabelText('Category')
    expect(
      subjectGroup.compareDocumentPosition(categoryGroup) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()

    expect(screen.getByRole('button', { name: 'Female' })).toHaveTextContent(
      /^Female$/
    )
    expect(screen.getByRole('button', { name: 'Male' })).toHaveTextContent(
      /^Male$/
    )
    expect(
      screen.getByRole('button', { name: 'Modern daily' })
    ).toHaveTextContent(/^Modern daily$/)

    for (const countText of ['173', '154', '69', '80', '58']) {
      expect(screen.queryByText(countText)).not.toBeInTheDocument()
    }
  })

  it('supports external controlled searchQuery with hideSearchInput and onSearchReset', async () => {
    const user = userEvent.setup()
    getMock.mockResolvedValue({
      data: {
        success: true,
        data: {
          ...MOCK_CATALOG,
          items: [],
          total: 0,
        },
      },
    })
    const onSearchReset = vi.fn()

    renderWithQuery(
      <ReferenceTemplateBrowser
        slot='pose'
        searchQuery='acrobatic'
        shuffleSeed='session-1'
        hideSearchInput
        onSearchReset={onSearchReset}
        onSelect={vi.fn()}
      />
    )

    expect(
      screen.queryByRole('searchbox', { name: 'Search templates' })
    ).not.toBeInTheDocument()
    await waitFor(() =>
      expect(getMock).toHaveBeenCalledWith(
        '/api/assets/v1/items',
        expect.objectContaining({
          params: expect.objectContaining({ q: 'acrobatic' }),
        })
      )
    )
    const searchRequest = getMock.mock.calls.find(
      ([url, config]) =>
        url === '/api/assets/v1/items' && config.params.q === 'acrobatic'
    )
    expect(searchRequest?.[1].params).not.toHaveProperty('shuffle_seed')
    const clearBtn = await screen.findByRole('button', {
      name: 'Reset',
    })
    await user.click(clearBtn)
    expect(onSearchReset).toHaveBeenCalledTimes(1)
  })

  it('reveals cached thumbnails immediately without sticking on skeleton and marks first 8 eager', async () => {
    const cachedUrls = new Set(['https://files.omnimux.ai/thumbs/cached-0.webp'])
    const origComplete = Object.getOwnPropertyDescriptor(
      HTMLImageElement.prototype,
      'complete'
    )
    const origNaturalWidth = Object.getOwnPropertyDescriptor(
      HTMLImageElement.prototype,
      'naturalWidth'
    )
    Object.defineProperty(HTMLImageElement.prototype, 'complete', {
      configurable: true,
      get(this: HTMLImageElement) {
        return cachedUrls.has(this.getAttribute('src') ?? '')
      },
    })
    Object.defineProperty(HTMLImageElement.prototype, 'naturalWidth', {
      configurable: true,
      get(this: HTMLImageElement) {
        return cachedUrls.has(this.getAttribute('src') ?? '') ? 240 : 0
      },
    })

    const manyItems = Array.from({ length: 10 }, (_, idx) => ({
      ...MOCK_CATALOG.items[0],
      id: `item-${idx}`,
      title: `Template ${idx}`,
      title_key: undefined,
      thumb_url: `https://files.omnimux.ai/thumbs/cached-${idx}.webp`,
      variants: [
        {
          key: 'default',
          label_key: 'Default',
          url: `https://files.omnimux.ai/media/full-${idx}.webp`,
          width: 512,
          height: 682,
          format: 'webp',
        },
      ],
    }))
    getMock.mockResolvedValue({
      data: {
        success: true,
        data: { ...MOCK_CATALOG, categories: [], items: manyItems, total: 10 },
      },
    })

    try {
      renderWithQuery(
        <ReferenceTemplateBrowser slot='scene' onSelect={vi.fn()} />
      )
      const firstImg = await screen.findByRole('img', { name: 'Template 0' })
      expect(firstImg).toHaveClass('opacity-100')
      expect(firstImg).toHaveAttribute('loading', 'eager')
      expect(firstImg).toHaveAttribute('fetchpriority', 'high')
      expect(firstImg).toHaveAttribute('decoding', 'async')
      expect(firstImg.parentElement?.querySelector('[data-slot="skeleton"]')).toBeNull()

      const eighthImg = screen.getByRole('img', { name: 'Template 7' })
      expect(eighthImg).toHaveAttribute('loading', 'eager')
      expect(eighthImg).toHaveAttribute('fetchpriority', 'high')

      const ninthImg = screen.getByRole('img', { name: 'Template 8' })
      expect(ninthImg).toHaveAttribute('loading', 'lazy')
      expect(ninthImg).not.toHaveAttribute('fetchpriority', 'high')
      expect(ninthImg).toHaveClass('opacity-0')
    } finally {
      if (origComplete) {
        Object.defineProperty(
          HTMLImageElement.prototype,
          'complete',
          origComplete
        )
      }
      if (origNaturalWidth) {
        Object.defineProperty(
          HTMLImageElement.prototype,
          'naturalWidth',
          origNaturalWidth
        )
      }
    }
  })

  it('falls back once from failed thumbnail to variant url and then renders icon placeholder', async () => {
    getMock.mockResolvedValue({
      data: {
        success: true,
        data: {
          ...MOCK_CATALOG,
          items: [
            {
              ...MOCK_CATALOG.items[0],
              thumb_url: 'https://files.omnimux.ai/thumbs/bad.webp',
              variants: [
                {
                  key: 'mannequin',
                  label_key: 'Mannequin',
                  url: 'https://files.omnimux.ai/media/backup.webp',
                  width: 512,
                  height: 682,
                  format: 'webp',
                },
              ],
            },
          ],
          total: 1,
        },
      },
    })
    const { fireEvent } = await import('@testing-library/react')
    renderWithQuery(<ReferenceTemplateBrowser slot='pose' onSelect={vi.fn()} />)
    const img = await screen.findByRole('img', { name: 'Front standing' })
    expect(img).toHaveAttribute('src', 'https://files.omnimux.ai/thumbs/bad.webp')

    fireEvent.error(img)
    const fallback = screen.getByRole('img', { name: 'Front standing' })
    expect(fallback).toHaveAttribute(
      'src',
      'https://files.omnimux.ai/media/backup.webp'
    )

    fireEvent.error(fallback)
    expect(
      screen.queryByRole('img', { name: 'Front standing' })
    ).not.toBeInTheDocument()
  })
})
