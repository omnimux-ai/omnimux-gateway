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
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { ComplianceTaggerPage } from '../compliance-tagger-page'
import {
  applySyntheticPerformerTag,
  detectMediaFormat,
  inspectSyntheticPerformerTag,
  SYNTHETIC_PERFORMER_TAG,
} from '../lib/synthetic-performer-metadata'
import { ToolsHubPage } from '../tools-hub-page'

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  Link: (props: {
    to: string
    className?: string
    children: React.ReactNode
  }) => (
    <a href={props.to} className={props.className}>
      {props.children}
    </a>
  ),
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

function buildBox(
  type: string,
  payload: Uint8Array,
  useZeroSize = false
): Uint8Array {
  const size = 8 + payload.length
  const out = new Uint8Array(size)
  if (!useZeroSize) {
    out[0] = (size >>> 24) & 0xff
    out[1] = (size >>> 16) & 0xff
    out[2] = (size >>> 8) & 0xff
    out[3] = size & 0xff
  }
  for (let i = 0; i < 4; i += 1) out[4 + i] = type.charCodeAt(i)
  out.set(payload, 8)
  return out
}

function buildMinimalJpeg(): Uint8Array {
  const soi = [0xff, 0xd8]
  // APP0 JFIF (length 16 = 2 + 14)
  const app0 = [
    0xff, 0xe0, 0x00, 0x10, 0x4a, 0x46, 0x49, 0x46, 0x00, 0x01, 0x01, 0x00,
    0x00, 0x01, 0x00, 0x01, 0x00, 0x00,
  ]
  const sosAndTail = [
    0xff, 0xda, 0x00, 0x08, 0x01, 0x01, 0x00, 0x00, 0x3f, 0x00, 0x12, 0x34,
    0xff, 0xd9,
  ]
  return new Uint8Array([...soi, ...app0, ...sosAndTail])
}

function buildMinimalPng(): Uint8Array {
  const sig = [0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]
  // IHDR (13 bytes)
  const ihdrData = Array.from({ length: 13 }, () => 0)
  ihdrData[3] = 1 // width=1
  ihdrData[7] = 1 // height=1
  ihdrData[8] = 8 // depth=8
  const makeChunk = (type: string, data: number[]) => {
    const out = new Uint8Array(12 + data.length)
    out[0] = (data.length >>> 24) & 0xff
    out[1] = (data.length >>> 16) & 0xff
    out[2] = (data.length >>> 8) & 0xff
    out[3] = data.length & 0xff
    for (let i = 0; i < 4; i += 1) out[4 + i] = type.charCodeAt(i)
    out.set(data, 8)
    return out
  }
  const ihdr = makeChunk('IHDR', ihdrData)
  const idat = makeChunk(
    'IDAT',
    [0x78, 0x9c, 0x63, 0x00, 0x00, 0x00, 0x02, 0x00, 0x01]
  )
  const iend = makeChunk('IEND', [])
  const out = new Uint8Array(
    sig.length + ihdr.length + idat.length + iend.length
  )
  out.set(sig, 0)
  out.set(ihdr, sig.length)
  out.set(idat, sig.length + ihdr.length)
  out.set(iend, sig.length + ihdr.length + idat.length)
  return out
}

function concatBytes(parts: Uint8Array[]): Uint8Array {
  const total = parts.reduce((sum, p) => sum + p.length, 0)
  const out = new Uint8Array(total)
  let offset = 0
  for (const part of parts) {
    out.set(part, offset)
    offset += part.length
  }
  return out
}

function readAscii(bytes: Uint8Array, start: number, end: number): string {
  return String.fromCharCode(...bytes.subarray(start, end))
}

function renderWithQuery(ui: React.ReactElement) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  return render(
    <QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>
  )
}

describe('synthetic performer binary metadata engine', () => {
  it('writes and verifies JPEG APP1 XMP + APP13 IPTC without altering scan tail', () => {
    const jpeg = buildMinimalJpeg()
    expect(detectMediaFormat(jpeg)).toBe('jpeg')
    expect(inspectSyntheticPerformerTag(jpeg)).toEqual({
      format: 'jpeg',
      hasXmpTag: false,
      hasIptcTag: false,
      compliant: false,
    })

    const tagged = applySyntheticPerformerTag(jpeg)
    expect(tagged.verified).toBe(true)
    expect(tagged.alreadyCompliant).toBe(false)
    expect(tagged.inspection).toEqual({
      format: 'jpeg',
      hasXmpTag: true,
      hasIptcTag: true,
      compliant: true,
    })
    // Preserve exact SOS..EOI tail bytes.
    const origTail = jpeg.subarray(jpeg.length - 14)
    const outTail = tagged.bytes.subarray(tagged.bytes.length - 14)
    expect([...outTail]).toEqual([...origTail])

    // Second write is idempotent.
    const second = applySyntheticPerformerTag(tagged.bytes)
    expect(second.alreadyCompliant).toBe(true)
    expect(second.bytes).toBe(tagged.bytes)
  })

  it('writes PNG XMP iTXt chunk after IHDR and passes read-back', () => {
    const png = buildMinimalPng()
    expect(detectMediaFormat(png)).toBe('png')
    const tagged = applySyntheticPerformerTag(png)
    expect(tagged.verified).toBe(true)
    expect(tagged.inspection).toEqual({
      format: 'png',
      hasXmpTag: true,
      hasIptcTag: false,
      compliant: true,
    })
    const xmlText = new TextDecoder().decode(tagged.bytes)
    expect(xmlText).toContain('XML:com.adobe.xmp')
    expect(xmlText).toContain(SYNTHETIC_PERFORMER_TAG)
  })

  it('appends ISO BMFF trailing XMP uuid box while keeping mdat offset exact', () => {
    const ftyp = buildBox(
      'ftyp',
      new TextEncoder().encode('isom\0\0\x02\0isom')
    )
    const oldXmpPayload = concatBytes([
      new Uint8Array([
        0xbe, 0x7a, 0xcf, 0xcb, 0x97, 0xa9, 0x42, 0xe8, 0x9c, 0x71, 0x99, 0x94,
        0x91, 0xe3, 0xaf, 0xac,
      ]),
      new TextEncoder().encode(
        '<rdf:Description xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:subject><rdf:Bag><rdf:li>legacy</rdf:li></rdf:Bag></dc:subject></rdf:Description>'
      ),
    ])
    const midUuid = buildBox('uuid', oldXmpPayload)
    const mdat = buildBox(
      'mdat',
      new Uint8Array([1, 2, 3, 4, 5, 6, 7, 8]),
      true
    )
    const mp4 = concatBytes([ftyp, midUuid, mdat])

    const mdatStart = ftyp.length + midUuid.length
    const tagged = applySyntheticPerformerTag(mp4)
    expect(tagged.verified).toBe(true)
    expect(tagged.inspection.compliant).toBe(true)

    // Mid-file XMP uuid became a 'free' box in-place, preserving mdat byte offset.
    expect(readAscii(tagged.bytes, ftyp.length + 4, ftyp.length + 8)).toBe(
      'free'
    )
    expect(readAscii(tagged.bytes, mdatStart + 4, mdatStart + 8)).toBe('mdat')
    // Trailing size=0 mdat materialized its exact length before the appended uuid.
    const materializedLen =
      ((tagged.bytes[mdatStart] << 24) |
        (tagged.bytes[mdatStart + 1] << 16) |
        (tagged.bytes[mdatStart + 2] << 8) |
        tagged.bytes[mdatStart + 3]) >>>
      0
    expect(materializedLen).toBe(mdat.length)
    // Legacy metadata item preserved inside merged XMP.
    const tailXml = new TextDecoder().decode(tagged.bytes)
    expect(tailXml).toContain('<rdf:li>legacy</rdf:li>')
    expect(tailXml).toContain(`<rdf:li>${SYNTHETIC_PERFORMER_TAG}</rdf:li>`)
  })

  it('rejects unsupported file payloads cleanly', () => {
    const junk = new TextEncoder().encode('plain text not media')
    expect(inspectSyntheticPerformerTag(junk)).toEqual({
      format: 'unsupported',
      hasXmpTag: false,
      hasIptcTag: false,
      compliant: false,
    })
    expect(() => applySyntheticPerformerTag(junk)).toThrow(/Unsupported/i)
  })
})

describe('ToolsHubPage and ComplianceTaggerPage UI flows', () => {
  it('filters catalog cards on ToolsHubPage and preserves localized links', () => {
    const { container } = renderWithQuery(<ToolsHubPage locale='zh-CN' />)
    expect(
      screen.getByRole('heading', { name: 'AI 内容工具' })
    ).toBeInTheDocument()
    const grid = container.querySelector<HTMLElement>('.tool-hub-grid')
    if (!grid) throw new Error('missing .tool-hub-grid')
    expect(
      within(grid).getByRole('link', { name: /Amazon AI 人像合规标记/ })
    ).toHaveAttribute('href', '/zh/tools/synthetic-performer-tagger')

    fireEvent.click(screen.getByRole('tab', { name: '创意合规' }))
    expect(
      within(grid).getByRole('link', { name: /Amazon AI 人像合规标记/ })
    ).toBeInTheDocument()
    expect(
      within(grid).queryByRole('link', { name: /TikTok 视频下载/ })
    ).toBeNull()

    fireEvent.click(screen.getByRole('tab', { name: '全部' }))
    fireEvent.change(screen.getByLabelText('搜索工具'), {
      target: { value: '字幕' },
    })
    const filteredGrid = container.querySelector<HTMLElement>('.tool-hub-grid')
    if (!filteredGrid) throw new Error('missing filtered .tool-hub-grid')
    expect(
      within(filteredGrid).getByRole('link', { name: /TikTok 字幕提取/ })
    ).toBeInTheDocument()
    expect(
      within(filteredGrid).queryByRole('link', {
        name: /Amazon AI 人像合规标记/,
      })
    ).toBeNull()
  })

  it('tags and verifies a local PNG file inside ComplianceTaggerPage', async () => {
    renderWithQuery(<ComplianceTaggerPage locale='zh-CN' />)
    const pngBytes = buildMinimalPng()
    const fileBuffer = new Uint8Array(pngBytes).buffer
    const file = new File([fileBuffer], 'creator-poster.png', {
      type: 'image/png',
    })
    Object.defineProperty(file, 'arrayBuffer', {
      value: async () => new Uint8Array(pngBytes).buffer,
    })

    const input = screen.getByLabelText('选择本地文件')
    fireEvent.change(input, { target: { files: [file] } })

    await waitFor(() => {
      expect(screen.getByText('creator-poster.png')).toBeInTheDocument()
    })
    expect(screen.getByText('缺少合规标记')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: '写入合规标记' }))
    expect(screen.getByText('已写入并回读通过')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '下载文件' })).toBeInTheDocument()
  })
})
