import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'

import { ReferenceTemplateBrowser } from '../components/reference-template-browser'
import type { ReferenceTemplateCatalog } from '../types'

const { getMock } = vi.hoisted(() => ({
  getMock: vi.fn(),
}))

vi.mock('@/lib/api', () => ({
  api: {
    get: getMock,
  },
}))

const MOCK_CATALOG: ReferenceTemplateCatalog = {
  etag: 'test-etag',
  source_mode: 'embedded',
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
  return render(
    <QueryClientProvider client={client}>{ui}</QueryClientProvider>
  )
}

describe('ReferenceTemplateBrowser', () => {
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
      variant: 'depth',
      url: '/api/reference-templates/pose-stand-front/asset/depth',
      title: 'Front standing',
    })

    const standingChip = screen.getByRole('button', { name: 'Standing' })
    await user.click(standingChip)
    await waitFor(() => {
      expect(getMock).toHaveBeenCalledWith(
        '/api/reference-templates',
        expect.objectContaining({
          params: expect.objectContaining({
            slot: 'pose',
            'facet.posture': 'standing',
          }),
        })
      )
    })
  })
})
