import { describe, expect, it } from 'vitest'

import {
  SAFE_ZONE_PAGES,
  TOOL_PAGES,
  type ToolKind,
  type ToolLocale,
} from '../../omnimux-landing/desktop/tools/content'

const TOOL_KINDS: ToolKind[] = ['video', 'photo', 'transcript', 'avatar']
const TOOL_LOCALES: ToolLocale[] = ['en', 'zh-CN', 'zh-TW', 'ja', 'es', 'id']

describe('tool page related links', () => {
  it('does not point related links at /influencer', () => {
    for (const locale of TOOL_LOCALES) {
      for (const kind of TOOL_KINDS) {
        const hrefs = TOOL_PAGES[locale][kind].related.map((link) => link.href)
        expect(hrefs, `${locale} ${kind}`).not.toContain('/influencer')
      }
      const safeZoneHrefs = SAFE_ZONE_PAGES[locale].related.map(
        (link) => link.href
      )
      expect(safeZoneHrefs, `${locale} safeZone`).not.toContain('/influencer')
    }
  })

  it('keeps related-link hrefs unique on each page', () => {
    for (const locale of TOOL_LOCALES) {
      for (const kind of TOOL_KINDS) {
        const hrefs = TOOL_PAGES[locale][kind].related.map((link) => link.href)
        expect(hrefs, `${locale} ${kind}`).toEqual([...new Set(hrefs)])
      }
      const safeZoneHrefs = SAFE_ZONE_PAGES[locale].related.map(
        (link) => link.href
      )
      expect(safeZoneHrefs, `${locale} safeZone`).toEqual([
        ...new Set(safeZoneHrefs),
      ])
    }
  })

  it('labels the studio related link to match the landing page', () => {
    for (const kind of TOOL_KINDS) {
      expect(
        TOOL_PAGES.en[kind].related.map((link) => [link.label, link.href])
      ).toContainEqual(['AI Influencer Studio', '/ai-influencer-studio'])
      expect(
        TOOL_PAGES['zh-CN'][kind].related.map((link) => [link.label, link.href])
      ).toContainEqual(['AI 网红工作室', '/ai-influencer-studio'])
    }
    expect(
      SAFE_ZONE_PAGES.en.related.map((link) => [link.label, link.href])
    ).toContainEqual(['AI Influencer Studio', '/ai-influencer-studio'])
    expect(
      SAFE_ZONE_PAGES['zh-CN'].related.map((link) => [link.label, link.href])
    ).toContainEqual(['AI 网红工作室', '/ai-influencer-studio'])
  })
})
