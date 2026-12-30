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
  within,
} from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { classifySafeZoneFile, computeSafeBox } from '../lib/safe-zone'
import { drawSafeZoneOverlay } from '../lib/safe-zone-canvas'
import { TOOL_LOCALES } from '../paths'
import { SafeZoneCheckerPage } from '../safe-zone-checker-page'
import { SAFE_ZONE_PAGES } from '../safe-zone-content'

const { mockToastError, mockToastSuccess } = vi.hoisted(() => ({
  mockToastError: vi.fn(),
  mockToastSuccess: vi.fn(),
}))

vi.mock('sonner', () => ({
  toast: {
    error: mockToastError,
    success: mockToastSuccess,
  },
}))

vi.mock('@tanstack/react-router', () => ({
  Link: (props: {
    to: string
    className?: string
    children: React.ReactNode
  }) => (
    <a href={props.to} className={props.className}>
      {props.children}
    </a>
  ),
  useNavigate: () => vi.fn(),
}))

vi.mock('@/stores/auth-store', () => ({
  useAuthStore: (select: (state: unknown) => unknown) =>
    select({ auth: { user: null } }),
}))

vi.mock('@/hooks/use-sidebar-config', () => ({
  useIsSidebarModuleVisible: () => false,
}))

vi.mock('@/lib/chatwoot', () => ({
  syncChatwootLocale: vi.fn(),
}))

function stubCanvas() {
  const gradientStub = { addColorStop: vi.fn() }
  const ctxStub = {
    clearRect: vi.fn(),
    fillRect: vi.fn(),
    fillText: vi.fn(),
    strokeRect: vi.fn(),
    beginPath: vi.fn(),
    closePath: vi.fn(),
    moveTo: vi.fn(),
    lineTo: vi.fn(),
    arc: vi.fn(),
    arcTo: vi.fn(),
    roundRect: vi.fn(),
    fill: vi.fn(),
    stroke: vi.fn(),
    save: vi.fn(),
    restore: vi.fn(),
    translate: vi.fn(),
    rotate: vi.fn(),
    setLineDash: vi.fn(),
    drawImage: vi.fn(),
    createLinearGradient: vi.fn(() => gradientStub),
    createRadialGradient: vi.fn(() => gradientStub),
  }
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue(
    ctxStub as unknown as CanvasRenderingContext2D
  )
  vi.spyOn(HTMLCanvasElement.prototype, 'toDataURL').mockReturnValue(
    'data:image/png;base64,AAAA'
  )
}

function renderPage() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <SafeZoneCheckerPage locale='en' />
    </QueryClientProvider>
  )
}

describe('safe-zone pure geometry and file classification', () => {
  it('computes exact 1080x1920 safe boxes across all five presets', () => {
    expect(computeSafeBox('tiktok-organic')).toMatchObject({
      top: 240,
      bottom: 420,
      left: 120,
      right: 180,
      w: 780,
      h: 1260,
    })
    expect(computeSafeBox('tiktok-ads')).toMatchObject({
      top: 240,
      bottom: 660,
      left: 120,
      right: 180,
      w: 780,
      h: 1020,
    })
    expect(computeSafeBox('reels')).toMatchObject({
      top: 269,
      bottom: 672,
      left: 65,
      right: 120,
      w: 895,
      h: 979,
    })
    expect(computeSafeBox('shorts')).toMatchObject({
      top: 288,
      bottom: 672,
      left: 48,
      right: 192,
      w: 840,
      h: 960,
    })
    expect(computeSafeBox('universal')).toMatchObject({
      top: 288,
      bottom: 672,
      left: 120,
      right: 192,
      w: 768,
      h: 960,
    })
  })

  it('accepts only supported image and video MIME types', () => {
    expect(classifySafeZoneFile('image/png')).toBe('image')
    expect(classifySafeZoneFile('image/jpeg')).toBe('image')
    expect(classifySafeZoneFile('image/webp')).toBe('image')
    expect(classifySafeZoneFile('video/mp4')).toBe('video')
    expect(classifySafeZoneFile('video/quicktime')).toBe('video')
    expect(classifySafeZoneFile('video/webm')).toBe('video')
    expect(classifySafeZoneFile('text/plain')).toBeNull()
    expect(classifySafeZoneFile('image/svg+xml')).toBeNull()
  })

  it('keeps all six locales free of middle dots', () => {
    for (const locale of TOOL_LOCALES) {
      expect(JSON.stringify(SAFE_ZONE_PAGES[locale]), locale).not.toContain(
        '\u00b7'
      )
    }
  })

  it('draws pixel labels only when simulated UI is hidden or exporting template', () => {
    const fillText = vi.fn()
    let currentFillStyle = ''
    const fillCalls: string[] = []
    const fill = vi.fn(() => {
      fillCalls.push(currentFillStyle)
    })
    const ctx = {
      clearRect: vi.fn(),
      save: vi.fn(),
      restore: vi.fn(),
      fillRect: vi.fn(),
      strokeRect: vi.fn(),
      setLineDash: vi.fn(),
      beginPath: vi.fn(),
      moveTo: vi.fn(),
      lineTo: vi.fn(),
      arc: vi.fn(),
      arcTo: vi.fn(),
      closePath: vi.fn(),
      roundRect: vi.fn(),
      fill,
      stroke: vi.fn(),
      translate: vi.fn(),
      rotate: vi.fn(),
      fillText,
      get fillStyle() {
        return currentFillStyle
      },
      set fillStyle(val: string) {
        currentFillStyle = val
      },
    } as unknown as CanvasRenderingContext2D

    drawSafeZoneOverlay(ctx, {
      presetId: 'tiktok-organic',
      showZone: true,
      showUi: true,
      opacity: 0.65,
      templateMode: false,
    })
    expect(fillText.mock.calls.map((c) => c[0])).not.toContain('240px')

    fillText.mockClear()
    fill.mockClear()
    fillCalls.length = 0
    drawSafeZoneOverlay(ctx, {
      presetId: 'tiktok-organic',
      showZone: true,
      showUi: false,
      opacity: 0.65,
      templateMode: false,
    })
    expect(fillText.mock.calls.map((c) => c[0])).toContain('240px')
    expect(fill).not.toHaveBeenCalled()

    fillText.mockClear()
    fill.mockClear()
    fillCalls.length = 0
    drawSafeZoneOverlay(ctx, {
      presetId: 'tiktok-organic',
      showZone: true,
      showUi: true,
      opacity: 0.65,
      templateMode: true,
    })
    const exportedLabels = fillText.mock.calls.map((c) => c[0])
    expect(exportedLabels).toContain('240px')
    expect(exportedLabels).toContain('780 x 1260 px')
    expect(exportedLabels).toContain('TIKTOK ORGANIC')
    expect(fill).toHaveBeenCalledTimes(2)
    expect(fillCalls).toEqual(['rgba(9, 9, 11, 0.82)', 'rgba(9, 9, 11, 0.82)'])
  })
})

describe('SafeZoneCheckerPage interactions', () => {
  beforeEach(() => {
    mockToastError.mockReset()
    mockToastSuccess.mockReset()
    stubCanvas()
  })

  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
  })

  it('updates active preset and safe-core pixel readouts when switching presets', () => {
    renderPage()
    const organicBtn = screen.getByRole('button', { name: 'TikTok Organic' })
    const adsBtn = screen.getByRole('button', { name: 'TikTok Ads & Shop' })
    const universalBtn = screen.getByRole('button', { name: 'All 3 Platforms' })

    const metrics = document.querySelector('.sz-metrics') as HTMLElement
    expect(metrics).toBeTruthy()
    expect(organicBtn).toHaveAttribute('aria-pressed', 'true')
    expect(within(metrics).getByText('780×1260')).toBeInTheDocument()

    fireEvent.click(adsBtn)
    expect(adsBtn).toHaveAttribute('aria-pressed', 'true')
    expect(within(metrics).getByText('660px')).toBeInTheDocument()
    expect(within(metrics).getByText('780×1020')).toBeInTheDocument()

    fireEvent.click(universalBtn)
    expect(universalBtn).toHaveAttribute('aria-pressed', 'true')
    expect(within(metrics).getByText('768×960')).toBeInTheDocument()
  })

  it('rejects unsupported files with toast error and manages object URLs on valid upload/reset', () => {
    const createUrl = vi
      .spyOn(URL, 'createObjectURL')
      .mockReturnValue('blob:safe-zone-test')
    const revokeUrl = vi
      .spyOn(URL, 'revokeObjectURL')
      .mockImplementation(() => undefined)

    renderPage()
    const input = document.querySelector(
      'input[type="file"]'
    ) as HTMLInputElement
    expect(input).toBeTruthy()

    const badFile = new File(['hello'], 'notes.txt', { type: 'text/plain' })
    fireEvent.change(input, { target: { files: [badFile] } })
    expect(mockToastError).toHaveBeenCalledWith(
      SAFE_ZONE_PAGES.en.errUnsupportedType
    )
    expect(screen.queryByRole('button', { name: 'Reset' })).toBeNull()
    expect(createUrl).not.toHaveBeenCalled()

    const goodFile = new File(['png'], 'frame.png', { type: 'image/png' })
    fireEvent.change(input, { target: { files: [goodFile] } })
    expect(createUrl).toHaveBeenCalledTimes(1)

    const resetBtn = screen.getByRole('button', { name: 'Reset' })
    fireEvent.click(resetBtn)
    expect(revokeUrl).toHaveBeenCalledWith('blob:safe-zone-test')
    expect(screen.queryByRole('button', { name: 'Reset' })).toBeNull()
  })

  it('exports the transparent 1080x1920 template PNG with preset filename', () => {
    let downloadedName = ''
    let downloadedHref = ''
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
      this: HTMLAnchorElement
    ) {
      downloadedName = this.download
      downloadedHref = this.href
    })

    renderPage()
    fireEvent.click(screen.getByRole('button', { name: 'TikTok Ads & Shop' }))
    fireEvent.click(
      screen.getByRole('button', { name: 'Download 1080×1920 PNG Template' })
    )

    expect(downloadedName).toBe('tiktok-ads-safe-zone-1080x1920.png')
    expect(downloadedHref).toBe('data:image/png;base64,AAAA')
    expect(mockToastSuccess).toHaveBeenCalledWith(
      SAFE_ZONE_PAGES.en.toastTemplateDone
    )
  })

  it('revokes object URL on unmount and rejects preview export before image decode finishes', () => {
    vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:unmount-check')
    const revokeUrl = vi
      .spyOn(URL, 'revokeObjectURL')
      .mockImplementation(() => undefined)
    const clickSpy = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => undefined)

    const { unmount } = renderPage()
    const input = document.querySelector(
      'input[type="file"]'
    ) as HTMLInputElement
    const goodFile = new File(['png'], 'frame.png', { type: 'image/png' })
    fireEvent.change(input, { target: { files: [goodFile] } })

    fireEvent.click(screen.getByRole('button', { name: 'Download Preview' }))
    expect(mockToastError).toHaveBeenCalledWith(
      SAFE_ZONE_PAGES.en.toastExportFailed
    )
    expect(clickSpy).not.toHaveBeenCalled()

    unmount()
    expect(revokeUrl).toHaveBeenCalledWith('blob:unmount-check')
  })

  it('renders the bundled sample image by default and validates decode readiness on preview export', () => {
    const clickSpy = vi
      .spyOn(HTMLAnchorElement.prototype, 'click')
      .mockImplementation(() => undefined)

    renderPage()
    const mediaLayer = document.querySelector('.sz-media-layer') as HTMLElement
    expect(mediaLayer.querySelector('canvas')).toBeNull()
    const sampleImg = mediaLayer.querySelector('img') as HTMLImageElement
    expect(sampleImg).toBeTruthy()

    // Undecoded sample image fails closed instead of exporting a blank frame.
    fireEvent.click(screen.getByRole('button', { name: 'Download Preview' }))
    expect(mockToastError).toHaveBeenCalledWith(
      SAFE_ZONE_PAGES.en.toastExportFailed
    )
    expect(clickSpy).not.toHaveBeenCalled()

    Object.defineProperty(sampleImg, 'complete', {
      value: true,
      configurable: true,
    })
    Object.defineProperty(sampleImg, 'naturalWidth', {
      value: 1080,
      configurable: true,
    })
    Object.defineProperty(sampleImg, 'naturalHeight', {
      value: 1920,
      configurable: true,
    })

    let downloadedName = ''
    clickSpy.mockImplementation(function (this: HTMLAnchorElement) {
      downloadedName = this.download
    })
    fireEvent.click(screen.getByRole('button', { name: 'Download Preview' }))
    expect(downloadedName).toBe('tiktok-organic-preview-1080x1920.png')
    expect(mockToastSuccess).toHaveBeenCalledWith(
      SAFE_ZONE_PAGES.en.toastPreviewDone
    )
  })
})
