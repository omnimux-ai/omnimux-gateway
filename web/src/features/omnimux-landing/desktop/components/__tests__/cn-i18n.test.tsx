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
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'

import { AGENT_PAGES } from '../../agent/locales'
import subsetManifest from '../../assets/cn/fonts/smiley/subset-chars.json'
import {
  LANDING_COPIES,
  LANDING_LANG_STORAGE_KEY,
  LANDING_LANGS,
  resolveLandingLang,
} from '../../i18n'
import type { LandingLang } from '../../i18n/types'
import { DesktopLanding } from '../../index'
import {
  COMPLIANCE_TAGGER_PAGES,
  IMAGE_GENERATOR_PAGES,
  TOOLS_HUB_PAGES,
  VIRTUAL_TRY_ON_PAGES,
} from '../../tools/catalog-content'
import {
  STANDALONE_TOOL_PATHS,
  TOOLS_HUB_PATHS,
} from '../../tools/catalog-paths'
import { TOOL_PAGES } from '../../tools/locales'
import { TOOL_PATHS } from '../../tools/paths'
import { SAFE_ZONE_PAGES } from '../../tools/safe-zone-content'

afterEach(cleanup)

function stubNavigatorLangs(tags: readonly string[]) {
  Object.defineProperty(window.navigator, 'language', {
    value: tags[0],
    configurable: true,
  })
  Object.defineProperty(window.navigator, 'languages', {
    value: [...tags],
    configurable: true,
  })
}

beforeEach(() => {
  window.localStorage.clear()
  window.history.replaceState(null, '', '/')
  document.documentElement.lang = ''
  document.title = ''
  stubNavigatorLangs(['zh-CN'])
})

async function renderLanding(lang: LandingLang = 'zh-CN') {
  const root = createRootRoute()
  const index = createRoute({
    getParentRoute: () => root,
    path: '/',
    component: DesktopLanding,
  })
  const router = createRouter({
    routeTree: root.addChildren([index]),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  await screen.findByRole('button', { name: LANDING_COPIES[lang].nav.download })
}

describe('resolveLandingLang', () => {
  it('prefers an explicit ?lang= parameter over storage', () => {
    window.localStorage.setItem(LANDING_LANG_STORAGE_KEY, 'ja')
    window.history.replaceState(null, '', '/?lang=es')
    expect(resolveLandingLang()).toBe('es')
  })

  it('falls back to a stored choice when no parameter is present', () => {
    window.localStorage.setItem(LANDING_LANG_STORAGE_KEY, 'id')
    expect(resolveLandingLang()).toBe('id')
  })

  it('defaults to Simplified Chinese for unsupported browser languages', () => {
    stubNavigatorLangs(['fr-FR'])
    expect(resolveLandingLang()).toBe('zh-CN')
  })

  it('maps Traditional-Chinese browser languages to zh-TW', () => {
    stubNavigatorLangs(['zh-Hant-TW', 'en-US'])
    expect(resolveLandingLang()).toBe('zh-TW')
  })
})

describe('landing locale data', () => {
  it('ships one complete copy dictionary per supported language', () => {
    const codes = LANDING_LANGS.map((option) => option.code)
    expect(codes).toEqual(['en', 'id', 'es', 'ja', 'zh-TW', 'zh-CN'])
    for (const code of codes) {
      expect(LANDING_COPIES[code as LandingLang].meta.title).toBeTruthy()
    }
  })

  it('keeps capability boundaries out of every locale', () => {
    for (const copy of Object.values(LANDING_COPIES)) {
      const blob = JSON.stringify(copy)
      expect(blob).not.toMatch(
        /50万\+|1000万\+|官方认证|guaranteed viral|TikTok Shop official/i
      )
    }
  })

  it.each(LANDING_LANGS)(
    'labels the main $code download buttons as beta',
    ({ code }) => {
      const betaMark: Record<LandingLang, RegExp> = {
        en: /\bbeta\b/i,
        id: /\bbeta\b/i,
        es: /\bbeta\b/i,
        ja: /β版|ベータ版/,
        'zh-TW': /公測版/,
        'zh-CN': /公测版/,
      }
      const { nav, hero, finalCta } = LANDING_COPIES[code]
      for (const label of [
        nav.download,
        hero.dlMac,
        hero.dlWin,
        finalCta.dlMac,
        finalCta.dlWin,
      ]) {
        expect(label).toMatch(betaMark[code])
      }
    }
  )
})

describe('DesktopLanding language switching', () => {
  it('renders Simplified Chinese by default and a compact language trigger', async () => {
    await renderLanding()
    const trigger = screen.getByRole('button', {
      name: '中 · 页面语言：简体中文',
    })
    expect(trigger.textContent).toBe('中')
    expect(screen.getByText('社交营销内容自动化')).toBeTruthy()
  })

  it('switches the page to English and persists the choice', async () => {
    const user = userEvent.setup()
    await renderLanding()
    await user.click(
      screen.getByRole('button', { name: '中 · 页面语言：简体中文' })
    )
    const menu = document.querySelector('.cn-langmenu')
    expect(menu).toBeTruthy()
    await user.click(within(menu as HTMLElement).getByText('English'))
    expect(await screen.findByText('AI Social Marketing')).toBeTruthy()
    expect(window.localStorage.getItem(LANDING_LANG_STORAGE_KEY)).toBe('en')
    expect(new URL(window.location.href).searchParams.get('lang')).toBe('en')
    expect(window.location.pathname).toBe('/')
    await waitFor(() => {
      expect(document.documentElement.lang).toBe('en')
      expect(document.title).toBe(LANDING_COPIES.en.meta.title)
    })
  })

  it('honours a stored language on initial render', async () => {
    window.localStorage.setItem(LANDING_LANG_STORAGE_KEY, 'ja')
    await renderLanding('ja')
    expect(
      screen.getByRole('button', { name: '日 · ページの言語：日本語' })
    ).toBeTruthy()
    await waitFor(() => {
      expect(document.documentElement.lang).toBe('ja')
      expect(document.title).toBe(LANDING_COPIES.ja.meta.title)
    })
  })
})

describe('DesktopLanding language links and headings', () => {
  it('offers each language as a homepage ?lang= link and marks only the current one', async () => {
    const user = userEvent.setup()
    await renderLanding()
    await user.click(
      screen.getByRole('button', { name: '中 · 页面语言：简体中文' })
    )
    const menu = document.querySelector('.cn-langmenu') as HTMLElement
    const links = within(menu).getAllByRole('menuitem')
    expect(links).toHaveLength(LANDING_LANGS.length)
    const english = within(menu).getByText('English').closest('a')
    const chinese = within(menu).getByText('简体中文').closest('a')
    expect(english).toHaveAttribute('href', '/?lang=en')
    expect(english).not.toHaveAttribute('aria-current')
    expect(chinese).toHaveAttribute('href', '/?lang=zh-CN')
    expect(chinese).toHaveAttribute('aria-current', 'page')
  })

  it('puts a space between the H1 halves in English but not in Chinese', async () => {
    await renderLanding()
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      '社交营销内容自动化AI 桌面工作台'
    )
    cleanup()
    window.localStorage.setItem(LANDING_LANG_STORAGE_KEY, 'en')
    await renderLanding('en')
    expect(screen.getByRole('heading', { level: 1 }).textContent).toBe(
      'AI Social Marketing Content Automation'
    )
  })

  it('moves the MuseHer mobile app link out of top nav into tools menu, mobile sheet, and footer safely', async () => {
    const user = userEvent.setup()
    await renderLanding()
    expect(
      document.querySelectorAll('a[href="https://starmiro.omnimux.ai"]')
    ).toHaveLength(0)
    const header = document.querySelector('header.nav') as HTMLElement
    expect(
      within(header).queryByRole('link', { name: 'TikTok 跨境' })
    ).toBeNull()

    await user.click(within(header).getByRole('button', { name: /工具/ }))
    const menu = document.querySelector('.cn-toolsmenu') as HTMLElement
    expect(menu).toBeTruthy()
    expect(within(menu).getByText('移动端')).toBeTruthy()
    const menuLink = within(menu).getByRole('menuitem', { name: '创造她 App' })
    expect(menuLink).toHaveAttribute(
      'href',
      'https://museher.omnimux.ai/?lang=zh'
    )
    expect(menuLink).toHaveAttribute('target', '_blank')
    expect(menuLink).toHaveAttribute('rel', 'noopener noreferrer')

    const sheetLinks = [
      ...document.querySelectorAll<HTMLAnchorElement>(
        '#cn-sheet a[href="https://museher.omnimux.ai/?lang=zh"]'
      ),
    ]
    expect(sheetLinks).toHaveLength(1)
    expect(sheetLinks[0]).toHaveAttribute('target', '_blank')
    expect(sheetLinks[0]).toHaveAttribute('rel', 'noopener noreferrer')

    const footer = document.querySelector('footer.foot') as HTMLElement
    const footerApp = footer.querySelector(
      'a[href="https://museher.omnimux.ai/?lang=zh"]'
    )
    expect(footerApp).not.toBeNull()
    expect(footerApp).toHaveAttribute('target', '_blank')
    expect(footerApp).toHaveAttribute('rel', 'noopener noreferrer')
    for (const href of [
      'mailto:hello@omnimux.ai',
      '/guides',
      '/blog/zh',
      '#download',
    ]) {
      const anchor = footer.querySelector(`a[href="${href}"]`)
      expect(anchor, `footer ${href}`).not.toBeNull()
      expect(anchor, `footer ${href} target`).not.toHaveAttribute('target')
      expect(anchor, `footer ${href} rel`).not.toHaveAttribute('rel')
    }
    for (const { code } of LANDING_LANGS) {
      const copy = LANDING_COPIES[code]
      const expectedHref = code.startsWith('zh')
        ? 'https://museher.omnimux.ai/?lang=zh'
        : 'https://museher.omnimux.ai'
      expect(copy.nav.toolsMenu.mobileGroup).toBeTruthy()
      expect(copy.nav.toolsMenu.mobileApp).toBeTruthy()
      for (const text of [
        copy.nav.toolsMenu.mobileGroup,
        copy.nav.toolsMenu.mobileApp,
        copy.meta.title,
        copy.hero.titleA,
        copy.hero.titleB,
        copy.hero.subPre,
        copy.hero.subPost,
        copy.footer.tagline,
      ]) {
        expect(text, code).not.toContain('·')
      }
      const exploreLink = copy.footer.columns[0].links.find(
        (item) => item.href === expectedHref
      )
      expect(exploreLink?.external, `${code} footer MuseHer link`).toBe(true)
      expect(exploreLink?.label, `${code} footer label`).not.toContain('·')
      expect(
        copy.footer.columns[0].links.some((item) =>
          item.href.includes('starmiro.omnimux.ai')
        ),
        `${code} legacy starmiro link removed`
      ).toBe(false)
    }
  })

  it('titles the footer columns as level-2 headings', async () => {
    await renderLanding()
    const footer = document.querySelector('footer.foot') as HTMLElement
    expect(footer.querySelector('h4')).toBeNull()
    expect(
      within(footer)
        .getAllByRole('heading', { level: 2 })
        .map((heading) => heading.textContent)
    ).toEqual(['探索', '工具', '模型', '资源', '关于'])
  })

  it('points every language footer docs link at its quickstart', () => {
    const expected: Record<LandingLang, string> = {
      en: 'https://docs.omnimux.ai/en/quickstart',
      id: 'https://docs.omnimux.ai/en/quickstart',
      es: 'https://docs.omnimux.ai/en/quickstart',
      ja: 'https://docs.omnimux.ai/en/quickstart',
      'zh-TW': 'https://docs.omnimux.ai/zh/quickstart',
      'zh-CN': 'https://docs.omnimux.ai/zh/quickstart',
    }
    for (const lang of Object.keys(expected) as LandingLang[]) {
      const docsLinks = LANDING_COPIES[lang].footer.columns
        .flatMap((column) => column.links)
        .filter((link) => link.href.startsWith('https://docs.omnimux.ai'))
      expect(docsLinks.map((link) => link.href)).toEqual([expected[lang]])
    }
  })

  it('replaces dead footer anchors with crawlable tool, pricing, and agent routes in every locale', () => {
    const modelHrefs = [
      '/pricing/seedance-2-5',
      '/pricing/seedance-2-0',
      '/pricing/gpt-image-2.6',
      '/pricing/nano-banana-2-1',
      '/pricing/suno',
    ]
    const agentHrefs: Record<LandingLang, string[]> = {
      en: ['/mcp', '/cli', '/skills'],
      'zh-CN': ['/zh/mcp', '/zh/cli', '/zh/skills'],
      'zh-TW': ['/zh-tw/mcp', '/zh-tw/cli', '/zh-tw/skills'],
      ja: ['/ja/mcp', '/ja/cli', '/ja/skills'],
      es: ['/es/mcp', '/es/cli', '/es/skills'],
      id: ['/id/mcp', '/id/cli', '/id/skills'],
    }
    for (const { code } of LANDING_LANGS) {
      const columns = LANDING_COPIES[code].footer.columns
      const allHrefs = columns.flatMap((column) =>
        column.links.map((link) => link.href)
      )
      expect(allHrefs, code).not.toContain('#tools')
      expect(allHrefs, code).not.toContain('#models')

      const toolHrefs = columns[1].links.map((link) => link.href)
      expect(toolHrefs, `${code} tools`).toEqual([
        TOOLS_HUB_PATHS[code],
        STANDALONE_TOOL_PATHS[code].aiImageGenerator,
        STANDALONE_TOOL_PATHS[code].virtualTryOn,
        STANDALONE_TOOL_PATHS[code].complianceTagger,
        TOOL_PATHS[code].video,
        TOOL_PATHS[code].photo,
        TOOL_PATHS[code].transcript,
      ])

      expect(
        columns[2].links.map((link) => link.href),
        `${code} models`
      ).toEqual(modelHrefs)

      const resourceLinks = columns[3].links
      for (const href of agentHrefs[code]) {
        const entry = resourceLinks.find((link) => link.href === href)
        expect(entry, `${code} missing ${href}`).toBeDefined()
        expect(entry?.external, `${code} ${href} external`).toBeFalsy()
      }
    }
  })

  it('covers all Simplified Chinese and Latin display-heading glyphs in the Smiley Sans subset', () => {
    const chars = [...subsetManifest.chars]
    expect(subsetManifest.font).toBe('smiley-display.woff2')
    expect(subsetManifest.count).toBe(chars.length)
    const covered = new Set(chars)

    const collectMissing = (label: string, value: unknown, out: string[]) => {
      if (!value || typeof value !== 'object') return
      for (const [key, entry] of Object.entries(value)) {
        if (key === 'subtitle') continue
        if (
          typeof entry === 'string' &&
          /(h1|h2|title|bigmark|heading)/i.test(key)
        ) {
          const absent = [...new Set(entry)].filter(
            (ch) => (ch.codePointAt(0) ?? 0) >= 0x20 && !covered.has(ch)
          )
          if (absent.length > 0) {
            out.push(`${label}.${key}: ${absent.join('')}`)
          }
        } else if (typeof entry === 'object') {
          collectMissing(`${label}.${key}`, entry, out)
        }
      }
    }

    const missing: string[] = []
    for (const lang of ['zh-CN', 'en', 'es', 'id'] as const) {
      const copy = LANDING_COPIES[lang]
      collectMissing(
        `home.${lang}`,
        {
          titleA: copy.hero.titleA,
          titleB: copy.hero.titleB,
          flow: copy.flow.h2,
          create: copy.create.h2,
          agentDemo: copy.agentDemo.h2,
          tools: copy.tools.h2,
          surfaces: copy.surfaces.h2,
          proof: copy.proof.h2,
          faq: copy.faq.h2,
          finalCta: copy.finalCta.h2,
          paygTitle: copy.proof.paygTitle,
          pillars: copy.proof.pillars.map((pillar) => ({
            title: pillar.value,
          })),
          facts: copy.proof.facts.map((fact) => ({ title: fact.value })),
          platforms: copy.proof.platforms.map((platform) => ({
            title: platform,
          })),
        },
        missing
      )
    }
    collectMissing('agent.zh-CN', AGENT_PAGES['zh-CN'], missing)
    collectMissing('tool.zh-CN', TOOL_PAGES['zh-CN'], missing)
    collectMissing('hub.zh-CN', TOOLS_HUB_PAGES['zh-CN'], missing)
    collectMissing('tagger.zh-CN', COMPLIANCE_TAGGER_PAGES['zh-CN'], missing)
    collectMissing('imggen.zh-CN', IMAGE_GENERATOR_PAGES['zh-CN'], missing)
    collectMissing('tryon.zh-CN', VIRTUAL_TRY_ON_PAGES['zh-CN'], missing)
    collectMissing('safezone.zh-CN', SAFE_ZONE_PAGES['zh-CN'], missing)

    expect(missing).toEqual([])
  })
})
