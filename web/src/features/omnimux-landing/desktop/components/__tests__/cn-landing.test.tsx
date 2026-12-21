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
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { TOPUP_LADDER } from '@/features/pricing/constants'

import { LandingLangProvider } from '../../i18n'
import { zhCN } from '../../i18n/locales/zh-CN'
import {
  DOWNLOAD_MAC_ARM64,
  DOWNLOAD_MAC_X64,
  DOWNLOAD_WIN,
  SOURCE_REPO,
} from '../cn/data'
import { CnFaq } from '../cn/faq'
import { CnFooter } from '../cn/footer'
import { CnHero } from '../cn/hero'
import { LazyVideo } from '../cn/lazy-video'
import { CnProof } from '../cn/proof'
import { CnSurfaces } from '../cn/surfaces'
import { CnTools } from '../cn/tools'

beforeEach(() => {
  window.localStorage.clear()
  vi.stubGlobal('innerWidth', 1440)
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function renderWithLanding(node: React.ReactNode) {
  return render(<LandingLangProvider lang='zh-CN'>{node}</LandingLangProvider>)
}

async function renderFooter() {
  const root = createRootRoute()
  const index = createRoute({
    getParentRoute: () => root,
    path: '/',
    component: () => (
      <LandingLangProvider lang='zh-CN'>
        <CnFooter />
      </LandingLangProvider>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([index]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  const view = render(<RouterProvider router={router} />)
  await screen.findByText(zhCN.footer.source)
  return view
}

async function renderSurfaces() {
  const root = createRootRoute()
  const index = createRoute({
    getParentRoute: () => root,
    path: '/',
    component: () => (
      <LandingLangProvider lang='zh-CN'>
        <CnSurfaces />
      </LandingLangProvider>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren([index]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  const view = render(<RouterProvider router={router} />)
  await screen.findByText(zhCN.surfaces.cli.title)
  return view
}

describe('desktop CN landing', () => {
  it('renders every FAQ entry', () => {
    const { container } = renderWithLanding(<CnFaq />)
    const items = container.querySelectorAll('details')
    expect(items).toHaveLength(zhCN.faq.items.length)
    expect(screen.getByText('怎么复刻竞品的爆款视频？')).toBeTruthy()
  })

  it('states product facts without invented traction numbers', () => {
    const { container } = renderWithLanding(<CnProof />)
    expect(zhCN.proof.facts).toHaveLength(3)
    for (const fact of zhCN.proof.facts) {
      expect(screen.getByText(fact.value)).toBeTruthy()
      expect(screen.getByText(fact.label)).toBeTruthy()
    }
    for (const platform of zhCN.proof.platforms) {
      expect(screen.getByText(platform)).toBeTruthy()
    }
    const platformBadges = container.querySelectorAll('.platforms > span')
    expect(platformBadges).toHaveLength(zhCN.proof.platforms.length)
    for (const badge of platformBadges) {
      expect(badge.querySelector('svg')).not.toBeNull()
    }
    expect(container.textContent).not.toMatch(/50万\+|1000万\+|官方认证/)
  })
})

describe('desktop CN hero composer', () => {
  it('shows no model hint for Agent but keeps the parameter hint for video and image', async () => {
    const user = userEvent.setup()
    const { container } = renderWithLanding(<CnHero />)
    const hint = () => container.querySelector('.c-model')

    expect(hint()).toBeNull()

    await user.click(screen.getByRole('tab', { name: zhCN.hero.tabs.video }))
    expect(hint()?.textContent).toBe(zhCN.hero.modes.video.model)

    await user.click(screen.getByRole('tab', { name: zhCN.hero.tabs.image }))
    expect(hint()?.textContent).toBe(zhCN.hero.modes.image.model)

    await user.click(screen.getByRole('tab', { name: zhCN.hero.tabs.agent }))
    expect(hint()).toBeNull()
  })
})

describe('desktop CN hero split download', () => {
  const openMenu = async () => {
    const user = userEvent.setup()
    renderWithLanding(<CnHero />)
    const caret = screen.getByRole('button', { name: zhCN.hero.dlMenuAria })
    await user.click(caret)
    return { user, caret }
  }

  it('toggles the menu via the caret and exposes three installer links', async () => {
    const { user, caret } = await openMenu()

    expect(caret).toHaveAttribute('aria-expanded', 'true')
    const menu = screen.getByRole('menu')
    expect(menu).toBeTruthy()

    const items = screen.getAllByRole('menuitem')
    expect(items).toHaveLength(3)
    expect(items[0]).toHaveAttribute('href', DOWNLOAD_MAC_ARM64)
    expect(items[1]).toHaveAttribute('href', DOWNLOAD_MAC_X64)
    expect(items[2]).toHaveAttribute('href', DOWNLOAD_WIN)

    await user.click(caret)
    expect(caret).toHaveAttribute('aria-expanded', 'false')
  })

  it('renders each menu item as a compact single-line label using Apple 芯片 in zh-CN', async () => {
    await openMenu()
    const items = screen.getAllByRole('menuitem')
    expect(zhCN.hero.dlMacArm).toBe('macOS（Apple 芯片）')
    expect(items[0].textContent).toBe(zhCN.hero.dlMacArm)
    expect(items[1].textContent).toBe(zhCN.hero.dlMacIntel)
    expect(items[2].textContent).toBe(zhCN.hero.dlWinX64)
  })

  it('flips the menu upward when space below the button is smaller than the menu height', async () => {
    const originalInnerHeight = window.innerHeight
    Object.defineProperty(window, 'innerHeight', {
      value: 500,
      configurable: true,
      writable: true,
    })
    try {
      const user = userEvent.setup()
      renderWithLanding(<CnHero />)
      const wrap = document.querySelector<HTMLDivElement>('.split-dl')
      expect(wrap).toBeTruthy()
      if (!wrap) return
      wrap.getBoundingClientRect = () =>
        ({
          top: 420,
          bottom: 464,
          left: 100,
          right: 260,
          width: 160,
          height: 44,
          x: 100,
          y: 420,
          toJSON: () => ({}),
        }) as DOMRect

      const caret = screen.getByRole('button', { name: zhCN.hero.dlMenuAria })
      await user.click(caret)
      expect(wrap.classList.contains('up')).toBe(true)

      // When scrolled up so there is plenty of space below, it flips back down.
      wrap.getBoundingClientRect = () =>
        ({
          top: 120,
          bottom: 164,
          left: 100,
          right: 260,
          width: 160,
          height: 44,
          x: 100,
          y: 120,
          toJSON: () => ({}),
        }) as DOMRect
      act(() => {
        window.dispatchEvent(new Event('scroll'))
      })
      expect(wrap.classList.contains('up')).toBe(false)
    } finally {
      Object.defineProperty(window, 'innerHeight', {
        value: originalInnerHeight,
        configurable: true,
        writable: true,
      })
    }
  })

  it('closes the menu on Escape', async () => {
    const { user, caret } = await openMenu()
    await user.keyboard('{Escape}')
    expect(caret).toHaveAttribute('aria-expanded', 'false')
  })

  it('closes the menu on an outside pointerdown', async () => {
    const { user, caret } = await openMenu()
    // The listener lives on document; a pointerdown outside .split-dl must
    // dismiss it even when the click lands on the page body.
    await user.click(document.body)
    expect(caret).toHaveAttribute('aria-expanded', 'false')
  })

  it('main button defaults to the arm64 build when detection has not run', () => {
    renderWithLanding(<CnHero />)
    const main = document.querySelector<HTMLAnchorElement>('.split-main')
    expect(main?.getAttribute('href')).toBe(DOWNLOAD_MAC_ARM64)
    expect(main?.textContent).toBe(zhCN.hero.dlMac)
  })
})

describe('desktop CN hero mobile copy', () => {
  it('copies the homepage download section and reports only the hero copy event', async () => {
    vi.stubGlobal('innerWidth', 820)
    const user = userEvent.setup()
    const writeText = vi.spyOn(navigator.clipboard, 'writeText')
    const tracker = vi.fn()
    vi.stubGlobal('__OMNIMUX_TRACK__', tracker)
    const { container } = renderWithLanding(<CnHero />)
    expect(
      container.querySelector('a[href$=".dmg"], a[href$=".exe"]')
    ).toBeNull()
    expect(
      screen.queryByRole('button', { name: zhCN.hero.dlMenuAria })
    ).toBeNull()

    await user.click(
      screen.getByRole('button', { name: zhCN.hero.mobileCopyLabel })
    )
    expect(writeText).toHaveBeenCalledExactlyOnceWith(
      'https://omnimux.ai/#download'
    )
    expect(
      screen.getByRole('button', { name: zhCN.hero.mobileCopiedLabel })
    ).toBeTruthy()
    expect(tracker).toHaveBeenCalledExactlyOnceWith('home_hero_cta_click', {
      cta_type: 'copy_link',
      platform: 'mobile_fallback',
    })
  })

  it('offers a manual copy when a wide phone denies clipboard access', async () => {
    vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(
      'Mozilla/5.0 (iPhone; Mobile)'
    )
    const user = userEvent.setup()
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValueOnce(
      new Error('Denied')
    )
    const prompt = vi.spyOn(window, 'prompt').mockReturnValue(null)
    const tracker = vi.fn()
    vi.stubGlobal('__OMNIMUX_TRACK__', tracker)
    renderWithLanding(<CnHero />)

    await user.click(
      screen.getByRole('button', { name: zhCN.hero.mobileCopyLabel })
    )
    expect(prompt).toHaveBeenCalledExactlyOnceWith(
      zhCN.hero.mobileHint,
      'https://omnimux.ai/#download'
    )
    expect(
      screen.queryByRole('button', { name: zhCN.hero.mobileCopiedLabel })
    ).toBeNull()
    expect(tracker).toHaveBeenCalledExactlyOnceWith('home_hero_cta_click', {
      cta_type: 'copy_link',
      platform: 'mobile_fallback',
    })
  })
})

describe('desktop CN GitHub referrer links', () => {
  it('keeps rel="noopener" without noreferrer on the hero GitHub link', () => {
    const { container } = renderWithLanding(<CnHero />)
    const link = container.querySelector<HTMLAnchorElement>('a.gh-star')
    expect(link).not.toBeNull()
    expect(link?.getAttribute('href')).toBe(SOURCE_REPO)
    expect(link?.getAttribute('target')).toBe('_blank')
    expect(link?.getAttribute('rel')).toBe('noopener')
  })

  it('keeps rel="noopener" without noreferrer on the footer GitHub link', async () => {
    const { container } = await renderFooter()
    const link = container.querySelector<HTMLAnchorElement>(
      `a[href="${SOURCE_REPO}"]`
    )
    expect(link).not.toBeNull()
    expect(link?.getAttribute('target')).toBe('_blank')
    expect(link?.getAttribute('rel')).toBe('noopener')
  })

  it('renders crawlable internal links for pricing, tools hub, and MCP in the footer', async () => {
    const { container } = await renderFooter()
    expect(container.querySelector('a[href="#models"]')).toBeNull()
    expect(container.querySelector('a[href="#tools"]')).toBeNull()
    for (const href of ['/pricing/seedance-2-5', '/zh/tools', '/zh/mcp']) {
      expect(container.querySelector(`a[href="${href}"]`)).not.toBeNull()
    }
  })
})

describe('desktop CN tools wall and payg pricing', () => {
  it('filters tool tiles by category tab and updates the quick detail card', async () => {
    const user = userEvent.setup()
    const { container } = renderWithLanding(<CnTools />)

    expect(container.querySelector('.tool-tile-anchor')).not.toBeNull()

    await user.click(
      screen.getByRole('tab', { name: zhCN.tools.filters.assets })
    )
    expect(container.querySelector('.tool-tile-anchor')).toBeNull()
    expect(screen.queryByText('Seedance 2.5')).toBeNull()

    await user.click(screen.getByRole('button', { name: /17 内置技能/ }))
    const detail = container.querySelector('.tool-detail')
    expect(detail?.textContent).toContain('17 内置技能')

    const sources = container.querySelectorAll('.tool-sources .tool-src')
    expect(sources).toHaveLength(5)
    expect(sources[0]?.querySelector('img[src="/logo.svg"]')).not.toBeNull()
    for (const source of [...sources].slice(1)) {
      expect(source.querySelector('svg')).not.toBeNull()
    }
  })

  it('renders brand marks and internal /mcp convergence CTA in the Agent surface card', async () => {
    const { container } = await renderSurfaces()
    const agentCard = container.querySelector(
      '.surf article:nth-of-type(2)'
    ) as HTMLElement
    const cliCardIcons = agentCard.querySelectorAll('.sc-icons > span')
    expect(cliCardIcons).toHaveLength(3)
    for (const badge of cliCardIcons) {
      expect(badge.querySelector('svg')).not.toBeNull()
    }
    expect(within(agentCard).getByText(zhCN.surfaces.cli.title)).toBeTruthy()
    const ctaLink = agentCard.querySelector('a.sc-cta')
    expect(ctaLink).toHaveAttribute('href', '/zh/mcp')
  })

  it('renders all TOPUP_LADDER tiers and updates summary when selecting $3,000', async () => {
    const user = userEvent.setup()
    const { container } = renderWithLanding(<CnProof />)

    const rungs = screen.getAllByRole('radio')
    expect(rungs).toHaveLength(TOPUP_LADDER.length)

    await user.click(rungs[TOPUP_LADDER.length - 1])
    const checkout = container.querySelector('.payg-checkout') as HTMLElement
    expect(within(checkout).getByText('30,000 积分')).toBeTruthy()
    expect(within(checkout).getByText('$2,550')).toBeTruthy()
    expect(within(checkout).getByText(/15%/)).toBeTruthy()
  })
})

describe('desktop CN hero reel lazy video', () => {
  function stubReducedMotion(reduced: boolean) {
    vi.stubGlobal(
      'matchMedia',
      vi.fn().mockImplementation((query: string) => ({
        matches: reduced && query === '(prefers-reduced-motion: reduce)',
        media: query,
        addEventListener: () => {},
        removeEventListener: () => {},
        addListener: () => {},
        removeListener: () => {},
        onchange: null,
        dispatchEvent: () => false,
      }))
    )
  }

  function setupIntersectionObserver() {
    const observed: Array<{
      element: Element
      callback: IntersectionObserverCallback
    }> = []
    class MockIntersectionObserver {
      callback: IntersectionObserverCallback
      constructor(callback: IntersectionObserverCallback) {
        this.callback = callback
      }
      observe(element: Element) {
        observed.push({ element, callback: this.callback })
      }
      disconnect() {}
      unobserve() {}
      takeRecords() {
        return []
      }
    }
    vi.stubGlobal('IntersectionObserver', MockIntersectionObserver)
    return observed
  }

  it('observes only the center hero reel card and defers until window load', () => {
    stubReducedMotion(false)
    const observed = setupIntersectionObserver()
    const readyStateDesc = Object.getOwnPropertyDescriptor(
      document,
      'readyState'
    )
    Object.defineProperty(document, 'readyState', {
      value: 'interactive',
      configurable: true,
    })
    try {
      const { container } = renderWithLanding(<CnHero />)
      const videos = [...container.querySelectorAll('.reel-card video')]
      expect(videos).toHaveLength(7)
      expect(observed).toHaveLength(0)

      for (const [index, video] of videos.entries()) {
        expect(video.getAttribute('src')).toBeNull()
        if (index === 3) {
          expect(video.getAttribute('tabindex')).toBeNull()
        } else {
          expect(video.getAttribute('tabindex')).toBe('0')
        }
      }

      act(() => {
        window.dispatchEvent(new Event('load'))
      })
      expect(observed).toHaveLength(1)
      expect(observed[0]?.element).toBe(videos[3])
    } finally {
      if (readyStateDesc) {
        Object.defineProperty(document, 'readyState', readyStateDesc)
      }
    }
  })

  it('loads and toggles interaction-mode videos on hover, focus, and click', () => {
    stubReducedMotion(false)
    const observed = setupIntersectionObserver()
    const playSpy = vi
      .spyOn(HTMLMediaElement.prototype, 'play')
      .mockResolvedValue()
    const pauseSpy = vi
      .spyOn(HTMLMediaElement.prototype, 'pause')
      .mockImplementation(() => {})

    const { container } = render(
      <LazyVideo
        src='/sample.mp4'
        poster='/sample.webp'
        activation='interaction'
        ariaLabel='Sample clip'
      />
    )
    const video = container.querySelector('video') as HTMLVideoElement
    expect(observed).toHaveLength(0)
    expect(video.getAttribute('src')).toBeNull()
    expect(video).toHaveAttribute('tabindex', '0')
    expect(video).toHaveAttribute('aria-label', 'Sample clip')

    fireEvent.pointerEnter(video)
    expect(video.getAttribute('src')).toBe('/sample.mp4')
    expect(playSpy).toHaveBeenCalledTimes(1)

    fireEvent.pointerLeave(video)
    expect(pauseSpy).toHaveBeenCalledTimes(1)

    fireEvent.focus(video)
    expect(playSpy).toHaveBeenCalledTimes(2)
    fireEvent.blur(video)
    expect(pauseSpy).toHaveBeenCalledTimes(2)

    fireEvent.click(video)
    expect(playSpy).toHaveBeenCalledTimes(3)
    fireEvent.pointerLeave(video)
    expect(pauseSpy).toHaveBeenCalledTimes(2)
    fireEvent.blur(video)
    expect(pauseSpy).toHaveBeenCalledTimes(2)

    fireEvent.click(video)
    expect(pauseSpy).toHaveBeenCalledTimes(3)

    // Keyboard Enter/Space toggles pinned playback; pointerLeave does not pause focused video.
    video.focus()
    expect(playSpy).toHaveBeenCalledTimes(4)
    fireEvent.pointerLeave(video)
    expect(pauseSpy).toHaveBeenCalledTimes(3)
    fireEvent.keyDown(video, { key: 'Enter' })
    video.blur()
    expect(pauseSpy).toHaveBeenCalledTimes(3)
    fireEvent.keyDown(video, { key: ' ' })
    expect(pauseSpy).toHaveBeenCalledTimes(4)
  })

  it('observes immediately in visible mode when document.readyState is complete', () => {
    stubReducedMotion(false)
    const observed = setupIntersectionObserver()
    const readyStateDesc = Object.getOwnPropertyDescriptor(
      document,
      'readyState'
    )
    Object.defineProperty(document, 'readyState', {
      value: 'complete',
      configurable: true,
    })
    try {
      const { container } = render(
        <LazyVideo
          src='/sample.mp4'
          poster='/sample.webp'
          activation='visible'
          deferUntilLoad
        />
      )
      expect(observed).toHaveLength(1)
      expect(observed[0]?.element).toBe(container.querySelector('video'))
    } finally {
      if (readyStateDesc) {
        Object.defineProperty(document, 'readyState', readyStateDesc)
      }
    }
  })

  it('never loads or plays when prefers-reduced-motion is enabled', () => {
    stubReducedMotion(true)
    const observed = setupIntersectionObserver()
    const playSpy = vi
      .spyOn(HTMLMediaElement.prototype, 'play')
      .mockResolvedValue()

    const { container } = render(
      <LazyVideo
        src='/sample.mp4'
        poster='/sample.webp'
        activation='interaction'
      />
    )
    const video = container.querySelector('video') as HTMLVideoElement
    fireEvent.pointerEnter(video)
    fireEvent.click(video)
    expect(observed).toHaveLength(0)
    expect(video.getAttribute('src')).toBeNull()
    expect(playSpy).not.toHaveBeenCalled()
  })
})
