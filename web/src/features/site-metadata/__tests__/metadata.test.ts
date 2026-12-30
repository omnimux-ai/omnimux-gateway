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
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

import { describe, expect, it } from 'vitest'

import { landingStructuredData } from '../../../../scripts/landing-structured-data.mjs'
import translations from '../../../i18n/locales/en.json'
import { renderGuideDocuments } from '../../guides/render'
import { HOMEPAGE_DESCRIPTION, PRODUCT_DESCRIPTION } from '../content'
import { applyPageMetadata } from '../dom'
import {
  browserSearchPageManifest,
  createSearchPageManifest,
  renderSearchSitemap,
  resolveSearchPage,
} from '../metadata'

const brand = {
  brandName: 'OmniMux',
  seoTitle: 'OmniMux | AI Characters and Reference Videos',
  brandDescription: PRODUCT_DESCRIPTION,
  siteUrl: 'https://omnimux.ai',
  ogImageUrl: 'https://omnimux.ai/og.png',
}

const manifest = createSearchPageManifest(
  brand,
  landingStructuredData(brand),
  translations.translation,
  {
    privacy: '<p>Privacy document.</p>',
    terms: '<p>Terms document.</p>',
    refunds: '<p>Refund document.</p>',
    acceptableUse: '<p>Acceptable use document.</p>',
  }
)

const publicDir = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  '../../../../public'
)

const ALLOWED_BILLING_NEGATIVES = /\bno subscriptions?\b|没有订阅/gi
const FORBIDDEN_BILLING_CLAIMS = new RegExp(
  [
    'subscri',
    '订阅',
    'monthly plan',
    'per month',
    '包月',
    '\\/month\\b',
    'billed monthly',
    'monthly membership',
    '\\bstart(?:\\s+for)?\\s+free\\b',
    '\\bstart-free\\b',
    'try(?:\\s+it)?\\s+free',
    'get started free',
    'free trial',
    'free credit',
    'free plan',
    'free tokens',
    '免费试用',
    '免费额度',
    '免费积分',
    '免费体验',
    '赠送积分',
    '送积分',
    '开通会员',
    '按月付费',
    '按月收费',
    '\\/mo\\b',
    'free to start',
    'forever free',
  ].join('|'),
  'i'
)

function billingClaimRemainder(text: string): string {
  return text.replace(ALLOWED_BILLING_NEGATIVES, '')
}

function expectNoForbiddenBillingClaims(text: string, label: string) {
  expect(billingClaimRemainder(text), label).not.toMatch(
    FORBIDDEN_BILLING_CLAIMS
  )
}

describe('public page metadata', () => {
  it('lists exactly the published public pages in the sitemap', () => {
    const guideDocuments = renderGuideDocuments({
      brand,
      cssUrls: ['/static/css/guides.css'],
    })
    const fullManifest = {
      ...manifest,
      pages: {
        ...manifest.pages,
        ...Object.fromEntries(
          Object.entries(guideDocuments).map(([path, page]) => [
            path,
            { ...page, summary: '' },
          ])
        ),
      },
    }
    const sitemap = renderSearchSitemap(
      fullManifest,
      brand.siteUrl,
      '2026-11-10'
    )
    expect(sitemap).toContain(
      '<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">'
    )
    const urls = [...sitemap.matchAll(/<loc>([^<]+)<\/loc>/g)].map(
      (match) => match[1]
    )
    expect(urls).toEqual(
      Object.keys(fullManifest.pages).map((path) => `${brand.siteUrl}${path}`)
    )
    expect(urls).toHaveLength(85)
    expect(sitemap).not.toContain('/influencer')
    expect([
      ...sitemap.matchAll(/<lastmod>2026-11-10<\/lastmod>/g),
    ]).toHaveLength(85)
    expect([
      ...sitemap.matchAll(/<lastmod>2026-11-10<\/lastmod><\/url>/g),
    ]).toHaveLength(13)

    const urlBlocks = [...sitemap.matchAll(/<url>([\s\S]*?)<\/url>/g)].map(
      (match) => match[1]
    )
    expect(urlBlocks).toHaveLength(85)
    const multiLocaleBlocks = urlBlocks.filter((block) =>
      block.includes('<xhtml:link')
    )
    expect(multiLocaleBlocks).toHaveLength(72)
    for (const block of multiLocaleBlocks) {
      const hreflangs = [
        ...block.matchAll(
          /<xhtml:link rel="alternate" hreflang="([^"]+)" href="https:\/\/omnimux\.ai[^"]+" \/>/g
        ),
      ].map((match) => match[1])
      expect(hreflangs).toEqual([
        'en',
        'zh-Hans',
        'zh-Hant',
        'ja',
        'es',
        'id',
        'x-default',
      ])
    }

    const browserManifest = browserSearchPageManifest(manifest)
    expect(
      'alternates' in browserManifest.pages['/tools/tiktok-video-downloader']
    ).toBe(false)
  })

  it('states pay-as-you-go with no subscription on the homepage and links core hubs in noscript nav', () => {
    expect(HOMEPAGE_DESCRIPTION).toContain('Pay-as-you-go, no subscription.')
    expect(HOMEPAGE_DESCRIPTION).not.toContain('trial packs are paid')
    expect(HOMEPAGE_DESCRIPTION.length).toBeLessThanOrEqual(160)
    const homeSummary = manifest.pages['/'].summary
    for (const hubPath of [
      '/pricing',
      '/tools',
      '/blog',
      '/inspiration',
      '/ai-influencer-studio',
      '/mcp',
      '/cli',
      '/guides',
      '/about',
    ]) {
      expect(homeSummary, hubPath).toContain(`href="https://omnimux.ai${hubPath}"`)
    }
    expect(homeSummary).not.toContain('·')
  })

  it('keeps public heads and fallbacks free of subscription offers and free-credit claims', () => {
    const billingCopyCases = [
      {
        label: 'explicit negatives',
        allow: [
          'No subscription; trial packs are paid.',
          'No subscriptions are required.',
          '没有订阅、试用包付费',
        ],
        reject: ['Nano subscription'],
      },
      {
        label: 'Chinese offers',
        allow: ['打开工作室，按次付费。体验工作流并退还积分。'],
        reject: [
          '开通会员',
          '按月付费',
          '按月收费',
          '免费体验',
          '送积分',
          '开通订阅',
          '包月会员',
          '免费积分',
        ],
      },
      {
        label: 'English offers',
        allow: [
          'Pay-per-generation credits. No free studio credits.',
          'Prices update this month.',
          'Get started with a paid trial pack.',
          'Use design tokens in the stylesheet.',
        ],
        reject: [
          'Monthly plan',
          'per month',
          'Choose a subscription',
          '$9/month',
          '$9/mo',
          'billed monthly',
          'monthly membership',
          'free plan',
          'free tokens',
          'get started free',
          'Start for free',
          'Free to start',
          'forever free',
          'free credit',
        ],
      },
      {
        label: 'start-free spacing and hyphen variants',
        allow: [
          'Start creating in the studio.',
          'Start with the reference video guide.',
          'restart freely after a failed generation.',
        ],
        reject: ['start  free', 'start-free'],
      },
    ] as const
    for (const group of billingCopyCases) {
      for (const text of group.allow) {
        expectNoForbiddenBillingClaims(text, `${group.label}: ${text}`)
      }
      for (const text of group.reject) {
        expect(billingClaimRemainder(text), `${group.label}: ${text}`).toMatch(
          FORBIDDEN_BILLING_CLAIMS
        )
      }
    }
    for (const [path, page] of Object.entries(manifest.pages)) {
      const text = `${page.head}\n${page.summary}`
      expectNoForbiddenBillingClaims(text, path)
      const head = new DOMParser().parseFromString(page.head, 'text/html')
      const description =
        head
          .querySelector('meta[name="description"]')
          ?.getAttribute('content') ?? ''
      expect(description.length, path).toBeLessThanOrEqual(160)
      if (path !== '/') {
        expect(head.title.length, path).toBeLessThanOrEqual(60)
        expect(
          new TextEncoder().encode(head.title).length,
          path
        ).toBeLessThanOrEqual(60)
      }
    }
    const guideDocuments = renderGuideDocuments({
      brand,
      cssUrls: ['/static/css/guides.css'],
    })
    for (const [guidePath, page] of Object.entries(guideDocuments)) {
      expectNoForbiddenBillingClaims(
        `${page.head}\n${page.documentHtml}`,
        guidePath
      )
    }
    const publicSurfaces: Record<string, string> = {
      'llms.txt': readFileSync(path.join(publicDir, 'llms.txt'), 'utf8'),
      'manifest.webmanifest': readFileSync(
        path.join(publicDir, 'manifest.webmanifest'),
        'utf8'
      ),
    }
    for (const [label, text] of Object.entries(publicSurfaces)) {
      expectNoForbiddenBillingClaims(text, label)
    }
    for (const path of [
      '/tools/tiktok-video-downloader',
      '/tools/tiktok-photo-downloader',
    ]) {
      expect(manifest.pages[path].head).toContain(
        'Then recreate the post as an AI product video in OmniMux.'
      )
    }
    for (const path of [
      '/zh/tools/tiktok-video-downloader',
      '/zh/tools/tiktok-photo-downloader',
      '/zh/tools/tiktok-transcript-generator',
    ]) {
      if (path !== '/zh/tools/tiktok-transcript-generator') {
        expect(manifest.pages[path].head).toContain(
          '下载后可在 OmniMux 拆解并复刻为带货视频。'
        )
      }
      const head = new DOMParser().parseFromString(
        manifest.pages[path].head,
        'text/html'
      )
      const description =
        head
          .querySelector('meta[name="description"]')
          ?.getAttribute('content') ?? ''
      expect(description.length, path).toBeGreaterThanOrEqual(70)
    }
    for (const path of [
      '/tools/tiktok-transcript-generator',
      '/zh/tools/tiktok-transcript-generator',
    ]) {
      const head = new DOMParser().parseFromString(
        manifest.pages[path].head,
        'text/html'
      )
      expect(head.title.length, path).toBeLessThanOrEqual(60)
      expect(
        new TextEncoder().encode(head.title).length,
        path
      ).toBeLessThanOrEqual(60)
    }
  })

  it('gives each public page its own canonical, title and matching fallback content', () => {
    expect(Object.keys(manifest.pages)).toEqual([
      '/',
      '/about',
      '/ai-influencer-studio',
      '/privacy',
      '/terms',
      '/refunds',
      '/acceptable-use',
      '/pricing',
      '/inspiration',
      '/inspiration/tiktok',
      '/tools/tiktok-video-downloader',
      '/zh/tools/tiktok-video-downloader',
      '/zh-tw/tools/tiktok-video-downloader',
      '/ja/tools/tiktok-video-downloader',
      '/es/tools/tiktok-video-downloader',
      '/id/tools/tiktok-video-downloader',
      '/tools/tiktok-photo-downloader',
      '/zh/tools/tiktok-photo-downloader',
      '/zh-tw/tools/tiktok-photo-downloader',
      '/ja/tools/tiktok-photo-downloader',
      '/es/tools/tiktok-photo-downloader',
      '/id/tools/tiktok-photo-downloader',
      '/tools/tiktok-transcript-generator',
      '/zh/tools/tiktok-transcript-generator',
      '/zh-tw/tools/tiktok-transcript-generator',
      '/ja/tools/tiktok-transcript-generator',
      '/es/tools/tiktok-transcript-generator',
      '/id/tools/tiktok-transcript-generator',
      '/tools/tiktok-profile-picture-downloader',
      '/zh/tools/tiktok-profile-picture-downloader',
      '/zh-tw/tools/tiktok-profile-picture-downloader',
      '/ja/tools/tiktok-profile-picture-downloader',
      '/es/tools/tiktok-profile-picture-downloader',
      '/id/tools/tiktok-profile-picture-downloader',
      '/tools',
      '/zh/tools',
      '/zh-tw/tools',
      '/ja/tools',
      '/es/tools',
      '/id/tools',
      '/tools/synthetic-performer-tagger',
      '/zh/tools/synthetic-performer-tagger',
      '/zh-tw/tools/synthetic-performer-tagger',
      '/ja/tools/synthetic-performer-tagger',
      '/es/tools/synthetic-performer-tagger',
      '/id/tools/synthetic-performer-tagger',
      '/tools/ai-image-generator',
      '/zh/tools/ai-image-generator',
      '/zh-tw/tools/ai-image-generator',
      '/ja/tools/ai-image-generator',
      '/es/tools/ai-image-generator',
      '/id/tools/ai-image-generator',
      '/tools/virtual-try-on',
      '/zh/tools/virtual-try-on',
      '/zh-tw/tools/virtual-try-on',
      '/ja/tools/virtual-try-on',
      '/es/tools/virtual-try-on',
      '/id/tools/virtual-try-on',
      '/tools/tiktok-safe-zone-checker',
      '/zh/tools/tiktok-safe-zone-checker',
      '/zh-tw/tools/tiktok-safe-zone-checker',
      '/ja/tools/tiktok-safe-zone-checker',
      '/es/tools/tiktok-safe-zone-checker',
      '/id/tools/tiktok-safe-zone-checker',
      '/mcp',
      '/zh/mcp',
      '/zh-tw/mcp',
      '/ja/mcp',
      '/es/mcp',
      '/id/mcp',
      '/cli',
      '/zh/cli',
      '/zh-tw/cli',
      '/ja/cli',
      '/es/cli',
      '/id/cli',
      '/skills',
      '/zh/skills',
      '/zh-tw/skills',
      '/ja/skills',
      '/es/skills',
      '/id/skills',
    ])
    const titles = new Set<string>()
    for (const [path, page] of Object.entries(manifest.pages)) {
      const head = new DOMParser().parseFromString(page.head, 'text/html')
      titles.add(head.title)
      expect(
        head.querySelector('link[rel="canonical"]')?.getAttribute('href')
      ).toBe(`https://omnimux.ai${path}`)
      expect(
        head.querySelector('meta[property="og:url"]')?.getAttribute('content')
      ).toBe(`https://omnimux.ai${path}`)
      expect(
        head.querySelector('meta[name="robots"]')?.getAttribute('content')
      ).toBe('index,follow')
      expect(page.summary).toContain('<noscript>')
      expect(page.summary).not.toMatch(/\bhidden\b|display:\s*none/)
      expect(page.summary).not.toContain('undefined')
    }
    expect(titles.size).toBe(82)
    expect(manifest.pages['/about'].summary).toContain(PRODUCT_DESCRIPTION)
    expect(manifest.pages['/about'].summary).not.toContain(
      'Put your character in any trend'
    )
    expect(manifest.pages['/privacy'].summary).toContain('Privacy document.')
  })

  it('points the about official docs link at the English quickstart without changing its text', () => {
    const about = manifest.pages['/about'].summary
    expect(about).toContain(
      '<li><a href="https://docs.omnimux.ai/en/quickstart">https://docs.omnimux.ai/</a></li>'
    )
    expect(about).not.toContain('href="https://docs.omnimux.ai/"')
    expect(about).not.toContain('href="https://docs.omnimux.ai"')
  })

  it('lists supported API families and quickstart/studio links in the /pricing summary', () => {
    const pricing = manifest.pages['/pricing'].summary
    expect(pricing).toContain('<h2>Supported API &amp; model families</h2>')
    expect(pricing).toContain('Claude, GPT, and Gemini')
    expect(pricing).toContain('Doubao ASR')
    expect(pricing).toContain('href="https://docs.omnimux.ai/en/quickstart"')
    expect(pricing).toContain('href="https://omnimux.ai/ai-influencer-studio"')
  })

  it('publishes CollectionPage structured data and summary for /inspiration/tiktok', () => {
    const page = manifest.pages['/inspiration/tiktok']
    const head = new DOMParser().parseFromString(page.head, 'text/html')
    const graph = JSON.parse(
      head.querySelector('script[type="application/ld+json"]')?.textContent ??
        '{}'
    ) as { '@graph': { '@type': string }[] }
    expect(graph['@graph'].map((node) => node['@type'])).toEqual([
      'CollectionPage',
      'BreadcrumbList',
    ])
    expect(page.summary).toContain('<noscript>')
    expect(page.summary).toContain(
      translations.translation['TikTok Ad Library']
    )
    expect(page.summary).not.toContain(' · /inspiration')
  })

  it('links every TikTok tool page to its six language alternates and publishes its FAQ', () => {
    const groups = {
      video: {
        en: '/tools/tiktok-video-downloader',
        'zh-Hans': '/zh/tools/tiktok-video-downloader',
        'zh-Hant': '/zh-tw/tools/tiktok-video-downloader',
        ja: '/ja/tools/tiktok-video-downloader',
        es: '/es/tools/tiktok-video-downloader',
        id: '/id/tools/tiktok-video-downloader',
      },
      photo: {
        en: '/tools/tiktok-photo-downloader',
        'zh-Hans': '/zh/tools/tiktok-photo-downloader',
        'zh-Hant': '/zh-tw/tools/tiktok-photo-downloader',
        ja: '/ja/tools/tiktok-photo-downloader',
        es: '/es/tools/tiktok-photo-downloader',
        id: '/id/tools/tiktok-photo-downloader',
      },
      transcript: {
        en: '/tools/tiktok-transcript-generator',
        'zh-Hans': '/zh/tools/tiktok-transcript-generator',
        'zh-Hant': '/zh-tw/tools/tiktok-transcript-generator',
        ja: '/ja/tools/tiktok-transcript-generator',
        es: '/es/tools/tiktok-transcript-generator',
        id: '/id/tools/tiktok-transcript-generator',
      },
      avatar: {
        en: '/tools/tiktok-profile-picture-downloader',
        'zh-Hans': '/zh/tools/tiktok-profile-picture-downloader',
        'zh-Hant': '/zh-tw/tools/tiktok-profile-picture-downloader',
        ja: '/ja/tools/tiktok-profile-picture-downloader',
        es: '/es/tools/tiktok-profile-picture-downloader',
        id: '/id/tools/tiktok-profile-picture-downloader',
      },
      safeZone: {
        en: '/tools/tiktok-safe-zone-checker',
        'zh-Hans': '/zh/tools/tiktok-safe-zone-checker',
        'zh-Hant': '/zh-tw/tools/tiktok-safe-zone-checker',
        ja: '/ja/tools/tiktok-safe-zone-checker',
        es: '/es/tools/tiktok-safe-zone-checker',
        id: '/id/tools/tiktok-safe-zone-checker',
      },
    }
    const expectedOgLocale: Record<string, string> = {
      en: 'en_US',
      'zh-Hans': 'zh_CN',
      'zh-Hant': 'zh_TW',
      ja: 'ja_JP',
      es: 'es_ES',
      id: 'id_ID',
    }
    for (const paths of Object.values(groups)) {
      const expectedAlternates = {
        ...Object.fromEntries(
          Object.entries(paths).map(([lang, p]) => [
            lang,
            `https://omnimux.ai${p}`,
          ])
        ),
        'x-default': `https://omnimux.ai${paths.en}`,
      }
      for (const [hreflang, path] of Object.entries(paths)) {
        const page = manifest.pages[path]
        const head = new DOMParser().parseFromString(page.head, 'text/html')
        const alternates = Object.fromEntries(
          [...head.querySelectorAll('link[rel="alternate"]')].map((link) => [
            link.getAttribute('hreflang'),
            link.getAttribute('href'),
          ])
        )
        expect(alternates).toEqual(expectedAlternates)
        expect(
          head
            .querySelector('meta[property="og:locale"]')
            ?.getAttribute('content')
        ).toBe(expectedOgLocale[hreflang])
        expect(head.title.length).toBeLessThanOrEqual(60)
        if (hreflang !== 'en' && hreflang !== 'zh-Hans') {
          expect(Buffer.byteLength(head.title, 'utf8')).toBeLessThanOrEqual(60)
        }
        const graph = JSON.parse(
          head.querySelector('script[type="application/ld+json"]')
            ?.textContent ?? '{}'
        ) as { '@graph': Record<string, unknown>[] }
        const types = graph['@graph'].map((node) => node['@type'])
        expect(types).toEqual([
          'WebPage',
          'BreadcrumbList',
          'WebApplication',
          'FAQPage',
        ])
        expect(graph['@graph'][0].inLanguage).toBe(hreflang)
        expect(graph['@graph'][2].inLanguage).toBe(hreflang)
        expect(graph['@graph'][2]).not.toHaveProperty('isAccessibleForFree')
        expect(graph['@graph'][2]).not.toHaveProperty('offers')
        const faq =
          (graph['@graph'][3].mainEntity as unknown[] | undefined) ?? []
        expect(faq.length).toBeGreaterThan(0)
        expect(page.summary).toContain('<noscript>')
        expect(`${page.head}\n${page.summary}`.toLowerCase()).not.toMatch(
          /watermark|无水印|無浮水印|ウォーターマーク|marca de agua|tanda air/
        )
        const mainHtml = page.summary.match(/<main>[\s\S]*<\/main>/)?.[0] ?? ''
        expect(mainHtml.length).toBeGreaterThan(0)
        expect(`${page.head}\n${mainHtml}`).not.toContain('\u00b7')
      }
    }
  })

  it('links every Agent entry page to all six language alternates and publishes its FAQ', () => {
    const groups = {
      mcp: {
        en: '/mcp',
        'zh-Hans': '/zh/mcp',
        'zh-Hant': '/zh-tw/mcp',
        ja: '/ja/mcp',
        es: '/es/mcp',
        id: '/id/mcp',
      },
      cli: {
        en: '/cli',
        'zh-Hans': '/zh/cli',
        'zh-Hant': '/zh-tw/cli',
        ja: '/ja/cli',
        es: '/es/cli',
        id: '/id/cli',
      },
      skills: {
        en: '/skills',
        'zh-Hans': '/zh/skills',
        'zh-Hant': '/zh-tw/skills',
        ja: '/ja/skills',
        es: '/es/skills',
        id: '/id/skills',
      },
    } as const
    const expectedOgLocale: Record<string, string> = {
      en: 'en_US',
      'zh-Hans': 'zh_CN',
      'zh-Hant': 'zh_TW',
      ja: 'ja_JP',
      es: 'es_ES',
      id: 'id_ID',
    }
    for (const pathsByLang of Object.values(groups)) {
      const expectedAlternates = {
        ...Object.fromEntries(
          Object.entries(pathsByLang).map(([lang, path]) => [
            lang,
            `https://omnimux.ai${path}`,
          ])
        ),
        'x-default': `https://omnimux.ai${pathsByLang.en}`,
      }
      for (const [lang, path] of Object.entries(pathsByLang)) {
        const page = manifest.pages[path]
        const head = new DOMParser().parseFromString(page.head, 'text/html')
        const alternates = Object.fromEntries(
          [...head.querySelectorAll('link[rel="alternate"]')].map((link) => [
            link.getAttribute('hreflang'),
            link.getAttribute('href'),
          ])
        )
        expect(alternates, path).toEqual(expectedAlternates)
        expect(
          head
            .querySelector('meta[property="og:locale"]')
            ?.getAttribute('content'),
          path
        ).toBe(expectedOgLocale[lang])
        expect(page.head).not.toContain('isAccessibleForFree')
        const graph = JSON.parse(
          head.querySelector('script[type="application/ld+json"]')
            ?.textContent ?? '{}'
        ) as { '@graph': { '@type': string; mainEntity?: unknown[] }[] }
        expect(
          graph['@graph'].map((node) => node['@type']),
          path
        ).toEqual([
          'WebPage',
          'BreadcrumbList',
          'SoftwareApplication',
          'FAQPage',
        ])
        expect(
          (graph['@graph'][3].mainEntity ?? []).length,
          path
        ).toBeGreaterThan(0)
        expect(page.summary, path).toContain('<noscript>')
      }
    }
  })

  it('projects only heads into the browser metadata, including static tutorials', () => {
    const full = {
      ...manifest,
      pages: {
        ...manifest.pages,
        '/guides': {
          head: '<title>Guides</title>',
          summary: 'summary sentinel',
          documentHtml: '<main>article body sentinel</main>',
        },
      },
    }
    const browser = browserSearchPageManifest(full)
    const serialized = JSON.stringify(browser)
    expect(browser.pages['/guides'].head).toBe(full.pages['/guides'].head)
    expect(serialized).not.toContain('sentinel')
    expect(serialized).not.toContain('documentHtml')
    expect(
      Object.values(browser.pages).every((page) => page.summary === '')
    ).toBe(true)
  })

  it('normalizes public filters and trailing slashes without making workspaces indexable', () => {
    expect(resolveSearchPage(manifest, '/about/?group=test#prices')).toBe(
      manifest.pages['/about']
    )
    for (const path of [
      '/influencer',
      '/sign-in',
      '/wallet',
      '/privacy-policy',
      '/user-agreement',
      '/unknown',
    ]) {
      const page = resolveSearchPage(manifest, path)
      expect(page).toBe(manifest.private)
      expect(page.head).toContain('noindex,follow')
      expect(page.head).not.toContain('rel="canonical"')
      expect(page.summary).toBe('')
    }
  })

  it('escapes quoted brand values and script delimiters in metadata', () => {
    const hostile = createSearchPageManifest(
      { ...brand, seoTitle: 'Name "quoted" </title><script>alert(1)</script>' },
      {
        '@context': 'https://schema.org',
        name: '</script><script>alert(1)</script>',
      },
      translations.translation,
      { privacy: '', terms: '', refunds: '', acceptableUse: '' }
    )
    const parsed = new DOMParser().parseFromString(
      hostile.pages['/'].head,
      'text/html'
    )
    expect(parsed.title).toContain('Name "quoted" </title><script>')
    expect(parsed.querySelectorAll('script')).toHaveLength(1)
    expect(
      JSON.parse(parsed.querySelector('script')?.textContent ?? '')
    ).toEqual({
      '@context': 'https://schema.org',
      name: '</script><script>alert(1)</script>',
    })
  })

  it('replaces page metadata through public and private navigation without removing analytics', () => {
    document.head.innerHTML =
      '<title>Old</title><script id="analytics"></script><meta name="viewport" content="width=device-width">'
    applyPageMetadata(manifest, '/')
    applyPageMetadata(manifest, '/cli')
    expect(
      document.querySelectorAll('link[rel="alternate"][hreflang]')
    ).toHaveLength(7)
    applyPageMetadata(manifest, '/about')
    expect(
      document.querySelectorAll('link[rel="alternate"][hreflang]')
    ).toHaveLength(0)
    expect(document.title).toContain('About')
    expect(document.querySelectorAll('link[rel="canonical"]')).toHaveLength(1)
    expect(
      document.querySelector('link[rel="canonical"]')?.getAttribute('href')
    ).toBe('https://omnimux.ai/about')
    applyPageMetadata(manifest, '/wallet')
    expect(document.querySelector('link[rel="canonical"]')).toBeNull()
    expect(document.querySelector('meta[property="og:url"]')).toBeNull()
    expect(
      document.querySelector('meta[name="robots"]')?.getAttribute('content')
    ).toBe('noindex,follow')
    applyPageMetadata(manifest, '/zh/skills')
    expect(
      document.querySelectorAll('link[rel="alternate"][hreflang]')
    ).toHaveLength(7)
    applyPageMetadata(manifest, '/about')
    expect(document.title).toContain('About OmniMux')
    expect(
      document.querySelectorAll('script[type="application/ld+json"]')
    ).toHaveLength(1)
    expect(document.querySelector('#analytics')).not.toBeNull()
    expect(document.querySelector('meta[name="viewport"]')).not.toBeNull()
  })

  it('preserves matching server-rendered dynamic head unless quarantine or route navigation occurs', () => {
    document.head.innerHTML = [
      '<title>Seedance 2.5 Prompts (1,933+) | OmniMux</title>',
      '<meta name="omnimux-server-head-path" content="/inspiration/models/seedance-2.5" />',
      '<meta name="robots" content="index,follow" />',
      '<link rel="canonical" href="https://omnimux.ai/inspiration/models/seedance-2.5" />',
      '<script type="application/ld+json">{"@type":"CollectionPage"}</script>',
    ].join('')
    applyPageMetadata(manifest, '/inspiration/models/seedance-2.5', '')
    expect(document.title).toBe('Seedance 2.5 Prompts (1,933+) | OmniMux')
    expect(
      document.querySelector('link[rel="canonical"]')?.getAttribute('href')
    ).toBe('https://omnimux.ai/inspiration/models/seedance-2.5')
    expect(
      document.querySelector('meta[name="robots"]')?.getAttribute('content')
    ).toBe('index,follow')
    expect(
      document.querySelector('script[type="application/ld+json"]')?.textContent
    ).toBe('{"@type":"CollectionPage"}')

    applyPageMetadata(
      manifest,
      '/inspiration/models/seedance-2.5',
      '?quarantine=1'
    )
    expect(document.querySelector('link[rel="canonical"]')).toBeNull()
    expect(
      document.querySelector('meta[name="robots"]')?.getAttribute('content')
    ).toBe('noindex,follow')
    expect(
      document.querySelector('meta[name="omnimux-server-head-path"]')
    ).toBeNull()

    document.head.innerHTML = [
      '<title>Seedance 2.5 Prompts | OmniMux</title>',
      '<meta name="omnimux-server-head-path" content="/inspiration/models/seedance-2.5" />',
      '<link rel="canonical" href="https://omnimux.ai/inspiration/models/seedance-2.5" />',
    ].join('')
    applyPageMetadata(
      manifest,
      '/inspiration/models/seedance-2.5',
      '?quarantine=true'
    )
    expect(
      document.querySelector('meta[name="robots"]')?.getAttribute('content')
    ).toBe('noindex,follow')

    document.head.innerHTML = [
      '<title>Seedance 2.5 Prompts | OmniMux</title>',
      '<meta name="omnimux-server-head-path" content="/inspiration/models/seedance-2.5" />',
      '<link rel="canonical" href="https://omnimux.ai/inspiration/models/seedance-2.5" />',
    ].join('')
    applyPageMetadata(manifest, '/about', '')
    expect(document.title).toContain('About OmniMux')
    expect(
      document.querySelector('meta[name="omnimux-server-head-path"]')
    ).toBeNull()
    expect(
      document.querySelector('link[rel="canonical"]')?.getAttribute('href')
    ).toBe('https://omnimux.ai/about')
  })
})
