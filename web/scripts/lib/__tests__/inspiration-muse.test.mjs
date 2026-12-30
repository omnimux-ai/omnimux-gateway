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
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

import { afterAll, describe, expect, it } from 'vitest'

import {
  CATALOG_LIMITS,
  collectMuse,
  fromMuse,
} from '../inspiration-sources.mjs'

const SECTION = { key: 'muse-video-2', label: 'Muse Video 2', muse: true }

function rawRow(overrides = {}) {
  return {
    id: 'x:2133575695179866503',
    slug: 'mv2-sample-001',
    title: '雨夜霓虹一镜到底',
    titleEn: 'Neon rain one-take',
    description: '示例描述',
    descriptionEn: 'Sample description',
    prompt:
      'A single continuous 15-second vertical shot through neon-lit rain with native street audio.',
    category: 'one-take',
    tags: ['One-take', 'Native audio'],
    posterUrl: 'https://example.com/posters/mv2-sample-001.jpg',
    videoUrl: 'https://example.com/videos/mv2-sample-001.mp4',
    authorName: 'creator_handle',
    sourceUrl: 'https://x.com/creator_handle/status/20',
    publishedAt: '2026-12-17T00:00:00',
    ...overrides,
  }
}

const tempDirs = []

function writeJsonl(rows) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'muse-test-'))
  tempDirs.push(dir)
  const file = path.join(dir, 'items.jsonl')
  fs.writeFileSync(
    file,
    `${rows.map((row) => (typeof row === 'string' ? row : JSON.stringify(row))).join('\n')}\n`
  )
  return file
}

afterAll(() => {
  for (const dir of tempDirs) fs.rmSync(dir, { recursive: true, force: true })
})

describe('fromMuse', () => {
  it('maps a normalized Muse Video 2 JSONL row into a catalog video item', () => {
    const item = fromMuse(rawRow(), SECTION, CATALOG_LIMITS)

    expect(item.id).toBe('muse:muse-video-2:mv2-sample-001')
    expect(item.slug).toBe('mv2-sample-001')
    expect(item.modelKey).toBe('muse-video-2')
    expect(item.modelLabel).toBe('Muse Video 2')
    expect(item.mediaType).toBe('video')
    expect(item.title).toBe('雨夜霓虹一镜到底')
    expect(item.titleEn).toBe('Neon rain one-take')
    expect(item.prompt).toBe(rawRow().prompt)
    expect(item.category).toBe('one-take')
    expect(item.styles).toEqual(['one-take'])
    expect(item.tags).toEqual(['One-take', 'Native audio'])
    expect(item.posterUrl).toBe(rawRow().posterUrl)
    expect(item.previewImageUrl).toBe(rawRow().posterUrl)
    expect(item.previewVideoUrl).toBe(rawRow().videoUrl)
    expect(item.sourcePlatform).toBe('muse')
    expect(item.demoUrl).toBe('')
    expect(item.derivedFields).toEqual([])
  })

  it('derives authorName and publishedAt from X status URL when omitted or whitespace', () => {
    const item = fromMuse(
      rawRow({
        authorName: '',
        publishedAt: '   ',
        sourceUrl: 'https://x.com/jack/status/20',
      }),
      SECTION,
      CATALOG_LIMITS
    )

    expect(item.authorName).toBe('jack')
    expect(item.publishedAt).toBe('2010-11-04T01:42:54')
    expect(item.derivedFields).toEqual(['authorName', 'publishedAt'])
  })

  it('normalizes Chinese Muse categories to canonical ASCII slugs and drops non-string or CJK tags', () => {
    const item = fromMuse(
      rawRow({
        category: '动作-武打',
        tags: ['action', 42, '', 'Muse Video 2.0 示例', 'martial-arts'],
      }),
      SECTION,
      CATALOG_LIMITS
    )

    expect(item.category).toBe('martial-arts-action')
    expect(item.styles).toEqual(['martial-arts-action'])
    expect(item.tags).toEqual(['action', 'martial-arts'])

    const dialogue = fromMuse(rawRow({ category: '对话-音效' }), SECTION, CATALOG_LIMITS)
    expect(dialogue.category).toBe('dialogue-audio')
    expect(dialogue.styles).toEqual(['dialogue-audio'])

    const unmapped = fromMuse(rawRow({ category: '未知分类' }), SECTION, CATALOG_LIMITS)
    expect(unmapped.category).toBe('未知分类')
    expect(unmapped.styles).toEqual([])
  })
})

describe('collectMuse', () => {
  it('collects valid rows and tracks unparsable, prompt, media, and duplicate drops', async () => {
    const file = writeJsonl([
      rawRow(),
      rawRow(), // duplicate slug
      rawRow({ slug: 'short-prompt', prompt: 'Too short.' }),
      rawRow({ slug: 'no-poster', posterUrl: '' }),
      '{bad-json',
    ])

    const { wanted, scanned, modelled, dropped } = await collectMuse({ file })
    const items = wanted.get('muse-video-2').items

    expect(scanned).toBe(5)
    expect(modelled).toBe(5)
    expect(items).toHaveLength(1)
    expect(items[0].slug).toBe('mv2-sample-001')
    expect(dropped.duplicate).toBe(1)
    expect(dropped.prompt).toBe(1)
    expect(dropped.media).toBe(1)
    expect(dropped.unparsable).toBe(1)
  })

  it('returns an empty bucket when the optional feed file does not exist and throws when required', async () => {
    const { wanted, scanned, modelled } = await collectMuse({
      file: '/nonexistent/muse-video-2/items.jsonl',
    })

    expect(scanned).toBe(0)
    expect(modelled).toBe(0)
    expect(wanted.get('muse-video-2').items).toEqual([])

    await expect(
      collectMuse({
        file: '/nonexistent/muse-video-2/items.jsonl',
        required: true,
      })
    ).rejects.toThrow()
  })
})
