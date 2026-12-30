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
  COMPLIANCE_TAGGER_PAGES,
  IMAGE_GENERATOR_PAGES,
  SAFE_ZONE_PAGES,
  TOOL_LOCALE_TAGS as LOCALE_TAGS,
  TOOL_LOCALES,
  TOOL_PAGES,
  TOOLS_HUB_PAGES,
  VIRTUAL_TRY_ON_PAGES,
  type ToolKind,
  type ToolPageContent,
  type ToolsHubPageCopy,
} from '../omnimux-landing/desktop/tools/content'
import type { SearchPage, SiteBrand } from './metadata'

/** Renderers owned by metadata.ts; passed in to avoid an import cycle. */
export interface ToolPageRenderers {
  escapeHtml: (value: string) => string
  paragraph: (text: string) => string
  summary: (title: string, body: string, brand: SiteBrand) => string
}

/**
 * fork: the public tool pages publish one URL per language. Each page names
 * every language alternate plus x-default (English), and carries the same
 * steps and FAQ the page renders so the crawler-visible text cannot drift.
 */
export function toolSearchPages(
  brand: SiteBrand,
  render: ToolPageRenderers
): (SearchPage & { path: string })[] {
  const pages: (SearchPage & { path: string })[] = []
  for (const kind of ['video', 'photo', 'transcript', 'avatar'] as ToolKind[]) {
    const alternates = [
      ...TOOL_LOCALES.map((locale) => ({
        hreflang: LOCALE_TAGS[locale].hreflang,
        path: TOOL_PAGES[locale][kind].path,
      })),
      { hreflang: 'x-default', path: TOOL_PAGES.en[kind].path },
    ]
    for (const locale of TOOL_LOCALES) {
      const page = TOOL_PAGES[locale][kind]
      pages.push({
        path: page.path,
        title: page.title,
        description: page.description,
        alternates,
        ogLocale: LOCALE_TAGS[locale].og,
        graph: toolGraph(brand, page, LOCALE_TAGS[locale].hreflang),
        summary: render.summary(page.h1, toolBody(brand, page, render), brand),
      })
    }
  }

  const hubAlternates = [
    ...TOOL_LOCALES.map((locale) => ({
      hreflang: LOCALE_TAGS[locale].hreflang,
      path: TOOLS_HUB_PAGES[locale].path,
    })),
    { hreflang: 'x-default', path: TOOLS_HUB_PAGES.en.path },
  ]
  for (const locale of TOOL_LOCALES) {
    const hub = TOOLS_HUB_PAGES[locale]
    pages.push({
      path: hub.path,
      title: hub.title,
      description: hub.description,
      alternates: hubAlternates,
      ogLocale: LOCALE_TAGS[locale].og,
      graph: hubGraph(brand, hub, LOCALE_TAGS[locale].hreflang),
      summary: render.summary(hub.h1, hubBody(brand, hub, render), brand),
    })
  }

  const taggerAlternates = [
    ...TOOL_LOCALES.map((locale) => ({
      hreflang: LOCALE_TAGS[locale].hreflang,
      path: COMPLIANCE_TAGGER_PAGES[locale].complianceTagger.path,
    })),
    {
      hreflang: 'x-default',
      path: COMPLIANCE_TAGGER_PAGES.en.complianceTagger.path,
    },
  ]
  for (const locale of TOOL_LOCALES) {
    const page = COMPLIANCE_TAGGER_PAGES[locale].complianceTagger
    pages.push({
      path: page.path,
      title: page.title,
      description: page.description,
      alternates: taggerAlternates,
      ogLocale: LOCALE_TAGS[locale].og,
      graph: toolGraph(brand, page, LOCALE_TAGS[locale].hreflang),
      summary: render.summary(page.h1, toolBody(brand, page, render), brand),
    })
  }

  const imageGenAlternates = [
    ...TOOL_LOCALES.map((locale) => ({
      hreflang: LOCALE_TAGS[locale].hreflang,
      path: IMAGE_GENERATOR_PAGES[locale].path,
    })),
    {
      hreflang: 'x-default',
      path: IMAGE_GENERATOR_PAGES.en.path,
    },
  ]
  for (const locale of TOOL_LOCALES) {
    const page = IMAGE_GENERATOR_PAGES[locale]
    pages.push({
      path: page.path,
      title: page.title,
      description: page.description,
      alternates: imageGenAlternates,
      ogLocale: LOCALE_TAGS[locale].og,
      graph: toolGraph(brand, page, LOCALE_TAGS[locale].hreflang),
      summary: render.summary(page.h1, toolBody(brand, page, render), brand),
    })
  }

  const tryOnAlternates = [
    ...TOOL_LOCALES.map((locale) => ({
      hreflang: LOCALE_TAGS[locale].hreflang,
      path: VIRTUAL_TRY_ON_PAGES[locale].path,
    })),
    {
      hreflang: 'x-default',
      path: VIRTUAL_TRY_ON_PAGES.en.path,
    },
  ]
  for (const locale of TOOL_LOCALES) {
    const page = VIRTUAL_TRY_ON_PAGES[locale]
    pages.push({
      path: page.path,
      title: page.title,
      description: page.description,
      alternates: tryOnAlternates,
      ogLocale: LOCALE_TAGS[locale].og,
      graph: toolGraph(brand, page, LOCALE_TAGS[locale].hreflang),
      summary: render.summary(page.h1, toolBody(brand, page, render), brand),
    })
  }

  const safeZoneAlternates = [
    ...TOOL_LOCALES.map((locale) => ({
      hreflang: LOCALE_TAGS[locale].hreflang,
      path: SAFE_ZONE_PAGES[locale].path,
    })),
    {
      hreflang: 'x-default',
      path: SAFE_ZONE_PAGES.en.path,
    },
  ]
  for (const locale of TOOL_LOCALES) {
    const page = SAFE_ZONE_PAGES[locale]
    pages.push({
      path: page.path,
      title: page.title,
      description: page.description,
      alternates: safeZoneAlternates,
      ogLocale: LOCALE_TAGS[locale].og,
      graph: toolGraph(brand, page, LOCALE_TAGS[locale].hreflang),
      summary: render.summary(page.h1, toolBody(brand, page, render), brand),
    })
  }

  return pages
}

function hubBody(
  brand: SiteBrand,
  page: ToolsHubPageCopy,
  render: ToolPageRenderers
): string {
  const { escapeHtml, paragraph } = render
  const items = page.tools
    .map(
      (item) =>
        `<li><a href="${escapeHtml(`${brand.siteUrl}${item.href}`)}">${escapeHtml(item.title)}</a> — ${escapeHtml(item.description)}</li>`
    )
    .join('')
  return `${paragraph(page.subtitle)}<ul>${items}</ul>`
}

function hubGraph(
  brand: SiteBrand,
  page: ToolsHubPageCopy,
  inLanguage: string
): Record<string, unknown> {
  const url = `${brand.siteUrl}${page.path}`
  return {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'CollectionPage',
        '@id': `${url}#webpage`,
        url,
        name: page.title,
        description: page.description,
        inLanguage,
        isPartOf: {
          '@type': 'WebSite',
          name: brand.brandName,
          url: `${brand.siteUrl}/`,
        },
        breadcrumb: { '@id': `${url}#breadcrumb` },
      },
      {
        '@type': 'BreadcrumbList',
        '@id': `${url}#breadcrumb`,
        itemListElement: [
          {
            '@type': 'ListItem',
            position: 1,
            name: brand.brandName,
            item: `${brand.siteUrl}/`,
          },
          { '@type': 'ListItem', position: 2, name: page.h1, item: url },
        ],
      },
    ],
  }
}

function toolBody(
  brand: SiteBrand,
  page: ToolPageContent,
  render: ToolPageRenderers
): string {
  const { escapeHtml, paragraph } = render
  const steps = page.steps
    .map(
      (step) =>
        `<li><strong>${escapeHtml(step.title)}</strong> ${escapeHtml(step.body)}</li>`
    )
    .join('')
  const faq = page.faq
    .map((item) => `<h3>${escapeHtml(item.q)}</h3>${paragraph(item.a)}`)
    .join('')
  const related = page.related
    .map(
      (link) =>
        `<a href="${escapeHtml(`${brand.siteUrl}${link.href}`)}">${escapeHtml(link.label)}</a>`
    )
    .join(' | ')
  return `${paragraph(page.subtitle)}<ol>${steps}</ol><h2>FAQ</h2>${faq}<p>${related}</p>`
}

function toolGraph(
  brand: SiteBrand,
  page: ToolPageContent,
  inLanguage: string
): Record<string, unknown> {
  const url = `${brand.siteUrl}${page.path}`
  return {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'WebPage',
        '@id': `${url}#webpage`,
        url,
        name: page.title,
        description: page.description,
        inLanguage,
        isPartOf: {
          '@type': 'WebSite',
          name: brand.brandName,
          url: `${brand.siteUrl}/`,
        },
        breadcrumb: { '@id': `${url}#breadcrumb` },
      },
      {
        '@type': 'BreadcrumbList',
        '@id': `${url}#breadcrumb`,
        itemListElement: [
          {
            '@type': 'ListItem',
            position: 1,
            name: brand.brandName,
            item: `${brand.siteUrl}/`,
          },
          { '@type': 'ListItem', position: 2, name: page.h1, item: url },
        ],
      },
      {
        '@type': 'WebApplication',
        name: page.h1,
        url,
        applicationCategory: 'MultimediaApplication',
        operatingSystem: 'Web',
        browserRequirements: 'Requires JavaScript',
        inLanguage,
        publisher: {
          '@type': 'Organization',
          name: brand.brandName,
          url: `${brand.siteUrl}/`,
        },
      },
      {
        '@type': 'FAQPage',
        mainEntity: page.faq.map((item) => ({
          '@type': 'Question',
          name: item.q,
          acceptedAnswer: { '@type': 'Answer', text: item.a },
        })),
      },
    ],
  }
}
