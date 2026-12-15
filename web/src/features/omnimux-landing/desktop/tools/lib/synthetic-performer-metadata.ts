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
// Pure browser-side reader/writer/verifier for the AI disclosure keyword
// (`contains-synthetic-performer`) across JPEG, PNG, and MP4/MOV/M4V files.

export const SYNTHETIC_PERFORMER_TAG = 'contains-synthetic-performer'

const JPEG_APP1_XMP_PREFIX = 'http://ns.adobe.com/xap/1.0/\0'
const JPEG_APP13_PHOTOSHOP_PREFIX = 'Photoshop 3.0\0'
const PNG_XMP_KEYWORD = 'XML:com.adobe.xmp'

// Standard Adobe XMP UUID box identifier inside ISO BMFF containers.
const ADOBE_XMP_UUID = new Uint8Array([
  0xbe, 0x7a, 0xcf, 0xcb, 0x97, 0xa9, 0x42, 0xe8, 0x9c, 0x71, 0x99, 0x94, 0x91,
  0xe3, 0xaf, 0xac,
])

const PNG_SIGNATURE = new Uint8Array([
  0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
])

const textEncoder = new TextEncoder()
const textDecoder = new TextDecoder('utf-8', { fatal: false })

const CRC32_TABLE = (() => {
  const table = new Uint32Array(256)
  for (let n = 0; n < 256; n += 1) {
    let c = n
    for (let k = 0; k < 8; k += 1) {
      c = (c & 1) !== 0 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
    }
    table[n] = c >>> 0
  }
  return table
})()

export type SupportedMediaFormat = 'jpeg' | 'png' | 'isobmff'

export interface ComplianceInspection {
  format: SupportedMediaFormat | 'unsupported'
  hasXmpTag: boolean
  hasIptcTag: boolean
  compliant: boolean
}

export interface ComplianceTagResult {
  bytes: Uint8Array
  inspection: ComplianceInspection
  verified: boolean
  alreadyCompliant: boolean
}

function crc32(parts: readonly Uint8Array[]): number {
  let c = 0xffffffff
  for (const part of parts) {
    for (const byte of part) {
      c = CRC32_TABLE[(c ^ byte) & 0xff] ^ (c >>> 8)
    }
  }
  return (c ^ 0xffffffff) >>> 0
}

function readUint16BE(bytes: Uint8Array, offset: number): number {
  return ((bytes[offset] << 8) | bytes[offset + 1]) >>> 0
}

function writeUint16BE(target: Uint8Array, offset: number, value: number) {
  target[offset] = (value >>> 8) & 0xff
  target[offset + 1] = value & 0xff
}

function readUint32BE(bytes: Uint8Array, offset: number): number {
  return (
    ((bytes[offset] << 24) |
      (bytes[offset + 1] << 16) |
      (bytes[offset + 2] << 8) |
      bytes[offset + 3]) >>>
    0
  )
}

function writeUint32BE(target: Uint8Array, offset: number, value: number) {
  target[offset] = (value >>> 24) & 0xff
  target[offset + 1] = (value >>> 16) & 0xff
  target[offset + 2] = (value >>> 8) & 0xff
  target[offset + 3] = value & 0xff
}

function readAscii(bytes: Uint8Array, start: number, end: number): string {
  let out = ''
  for (let i = start; i < end; i += 1) {
    out += String.fromCharCode(bytes[i])
  }
  return out
}

function concatUint8Arrays(chunks: readonly Uint8Array[]): Uint8Array {
  let total = 0
  for (const chunk of chunks) {
    total += chunk.length
  }
  const out = new Uint8Array(total)
  let offset = 0
  for (const chunk of chunks) {
    out.set(chunk, offset)
    offset += chunk.length
  }
  return out
}

function bytesEqual(a: Uint8Array, b: Uint8Array): boolean {
  if (a.length !== b.length) return false
  for (let i = 0; i < a.length; i += 1) {
    if (a[i] !== b[i]) return false
  }
  return true
}

export function detectMediaFormat(
  bytes: Uint8Array
): SupportedMediaFormat | 'unsupported' {
  if (bytes.length >= 2 && bytes[0] === 0xff && bytes[1] === 0xd8) {
    return 'jpeg'
  }
  if (
    bytes.length >= PNG_SIGNATURE.length &&
    bytesEqual(bytes.subarray(0, PNG_SIGNATURE.length), PNG_SIGNATURE)
  ) {
    return 'png'
  }
  if (bytes.length >= 12 && readAscii(bytes, 4, 8) === 'ftyp') {
    const firstBoxSize = readUint32BE(bytes, 0)
    if (
      firstBoxSize >= 12 &&
      (firstBoxSize <= bytes.length || firstBoxSize === 0)
    ) {
      return 'isobmff'
    }
  }
  return 'unsupported'
}

function hasXmpSubjectTag(xml: string): boolean {
  const escaped = SYNTHETIC_PERFORMER_TAG.replaceAll(
    /[.*+?^${}()|[\]\\]/g,
    '\\$&'
  )
  const liPattern = new RegExp(
    `<dc:subject\\b[^>]*>[\\s\\S]*?<rdf:li\\b[^>]*>\\s*${escaped}\\s*</rdf:li>[\\s\\S]*?</dc:subject>`,
    'i'
  )
  return liPattern.test(xml)
}

function buildFreshXmpXml(): string {
  return (
    '<?xpacket begin="\uFEFF" id="W5M0MpCehiHzreSzNTczkc9d"?>\n' +
    '<x:xmpmeta xmlns:x="adobe:ns:meta/">\n' +
    ' <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">\n' +
    '  <rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/">\n' +
    '   <dc:subject>\n' +
    '    <rdf:Bag>\n' +
    `     <rdf:li>${SYNTHETIC_PERFORMER_TAG}</rdf:li>\n` +
    '    </rdf:Bag>\n' +
    '   </dc:subject>\n' +
    '  </rdf:Description>\n' +
    ' </rdf:RDF>\n' +
    '</x:xmpmeta>\n' +
    '<?xpacket end="w"?>'
  )
}

function mergeXmpXml(existingXml: string | null): string {
  if (!existingXml || !existingXml.includes('<rdf:Description')) {
    return buildFreshXmpXml()
  }
  if (hasXmpSubjectTag(existingXml)) {
    return existingXml
  }
  if (/<dc:subject>[\s\S]*?<rdf:Bag>/i.test(existingXml)) {
    return existingXml.replace(
      /(<dc:subject>[\s\S]*?<rdf:Bag[^>]*>)/i,
      `$1<rdf:li>${SYNTHETIC_PERFORMER_TAG}</rdf:li>`
    )
  }
  const hasDcNs = /xmlns:dc=/.test(existingXml)
  const subjectBlock = hasDcNs
    ? `<dc:subject><rdf:Bag><rdf:li>${SYNTHETIC_PERFORMER_TAG}</rdf:li></rdf:Bag></dc:subject>`
    : `<dc:subject xmlns:dc="http://purl.org/dc/elements/1.1/"><rdf:Bag><rdf:li>${SYNTHETIC_PERFORMER_TAG}</rdf:li></rdf:Bag></dc:subject>`

  if (/<rdf:Description\b[^>]*\/>/.test(existingXml)) {
    return existingXml.replace(
      /<rdf:Description\b([^>]*)\/>/,
      `<rdf:Description$1>${subjectBlock}</rdf:Description>`
    )
  }
  if (existingXml.includes('</rdf:Description>')) {
    return existingXml.replace(
      '</rdf:Description>',
      `${subjectBlock}</rdf:Description>`
    )
  }
  return buildFreshXmpXml()
}

interface JpegSegment {
  marker: number
  payload: Uint8Array
}

interface ParsedJpeg {
  segments: JpegSegment[]
  entropyTail: Uint8Array
}

function parseJpeg(bytes: Uint8Array): ParsedJpeg {
  if (bytes.length < 4 || bytes[0] !== 0xff || bytes[1] !== 0xd8) {
    throw new Error('Invalid JPEG header')
  }
  const segments: JpegSegment[] = []
  let pos = 2
  while (pos < bytes.length) {
    if (bytes[pos] !== 0xff) {
      throw new Error('Malformed JPEG marker stream')
    }
    while (pos < bytes.length && bytes[pos] === 0xff) {
      pos += 1
    }
    if (pos >= bytes.length) break
    const marker = bytes[pos]
    pos += 1
    if (marker === 0x00) continue
    // SOS (0xDA) starts entropy-coded scan data; EOI (0xD9) ends the stream.
    if (marker === 0xda || marker === 0xd9) {
      return {
        segments,
        entropyTail: bytes.subarray(pos - 2),
      }
    }
    // Standalone markers without length field (RST0..RST7, TEM).
    if ((marker >= 0xd0 && marker <= 0xd7) || marker === 0x01) {
      continue
    }
    if (pos + 2 > bytes.length) {
      throw new Error('Truncated JPEG marker length')
    }
    const segLen = readUint16BE(bytes, pos)
    if (segLen < 2 || pos + segLen > bytes.length) {
      throw new Error('Invalid JPEG segment length')
    }
    segments.push({
      marker,
      payload: bytes.subarray(pos + 2, pos + segLen),
    })
    pos += segLen
  }
  return {
    segments,
    entropyTail: new Uint8Array([0xff, 0xd9]),
  }
}

function isJpegXmpPayload(payload: Uint8Array): boolean {
  const prefix = textEncoder.encode(JPEG_APP1_XMP_PREFIX)
  return (
    payload.length >= prefix.length &&
    bytesEqual(payload.subarray(0, prefix.length), prefix)
  )
}

function isJpegApp13Payload(payload: Uint8Array): boolean {
  const prefix = textEncoder.encode(JPEG_APP13_PHOTOSHOP_PREFIX)
  return (
    payload.length >= prefix.length &&
    bytesEqual(payload.subarray(0, prefix.length), prefix)
  )
}

interface PhotoshopResourceBlock {
  id: number
  rawHeaderAndName: Uint8Array
  data: Uint8Array
}

function parsePhotoshop8Bim(payload: Uint8Array): PhotoshopResourceBlock[] {
  const prefixLen = JPEG_APP13_PHOTOSHOP_PREFIX.length
  const blocks: PhotoshopResourceBlock[] = []
  let pos = prefixLen
  while (pos + 8 <= payload.length) {
    if (readAscii(payload, pos, pos + 4) !== '8BIM') {
      throw new Error('Invalid 8BIM block inside JPEG APP13')
    }
    const id = readUint16BE(payload, pos + 4)
    const nameLen = payload[pos + 6]
    const nameTotal = 1 + nameLen + ((1 + nameLen) % 2)
    const headerEnd = pos + 6 + nameTotal
    if (headerEnd + 4 > payload.length) {
      throw new Error('Truncated 8BIM resource header')
    }
    const dataLen = readUint32BE(payload, headerEnd)
    const dataStart = headerEnd + 4
    const dataEnd = dataStart + dataLen
    if (dataEnd > payload.length) {
      throw new Error('Truncated 8BIM resource payload')
    }
    blocks.push({
      id,
      rawHeaderAndName: payload.subarray(pos, headerEnd),
      data: payload.subarray(dataStart, dataEnd),
    })
    pos = dataEnd + (dataLen % 2)
  }
  return blocks
}

function inspectIptcDataForTag(iptcData: Uint8Array): boolean {
  let pos = 0
  while (pos + 5 <= iptcData.length) {
    if (iptcData[pos] !== 0x1c) {
      pos += 1
      continue
    }
    const record = iptcData[pos + 1]
    const dataset = iptcData[pos + 2]
    const rawLen = readUint16BE(iptcData, pos + 3)
    if ((rawLen & 0x8000) !== 0) {
      const extBytes = rawLen & 0x7fff
      pos += 5 + extBytes
      continue
    }
    const dataStart = pos + 5
    const dataEnd = dataStart + rawLen
    if (dataEnd > iptcData.length) break
    if (record === 0x02 && dataset === 0x19) {
      const kw = textDecoder
        .decode(iptcData.subarray(dataStart, dataEnd))
        .trim()
      if (kw === SYNTHETIC_PERFORMER_TAG) {
        return true
      }
    }
    pos = dataEnd
  }
  return false
}

function buildIptcKeywordBytes(): Uint8Array {
  // IPTC Record 1:90 Coded Character Set = UTF-8 (ESC % G)
  const utf8Marker = new Uint8Array([
    0x1c, 0x01, 0x5a, 0x00, 0x03, 0x1b, 0x25, 0x47,
  ])
  const tagBytes = textEncoder.encode(SYNTHETIC_PERFORMER_TAG)
  const keywordDataset = new Uint8Array(5 + tagBytes.length)
  keywordDataset[0] = 0x1c
  keywordDataset[1] = 0x02
  keywordDataset[2] = 0x19
  writeUint16BE(keywordDataset, 3, tagBytes.length)
  keywordDataset.set(tagBytes, 5)
  return concatUint8Arrays([utf8Marker, keywordDataset])
}

function buildApp13PayloadWithTag(
  existingPayload: Uint8Array | null
): Uint8Array {
  const prefix = textEncoder.encode(JPEG_APP13_PHOTOSHOP_PREFIX)
  const keywordOnly = (() => {
    const tagBytes = textEncoder.encode(SYNTHETIC_PERFORMER_TAG)
    const buf = new Uint8Array(5 + tagBytes.length)
    buf[0] = 0x1c
    buf[1] = 0x02
    buf[2] = 0x19
    writeUint16BE(buf, 3, tagBytes.length)
    buf.set(tagBytes, 5)
    return buf
  })()

  let blocks: PhotoshopResourceBlock[] = []
  if (existingPayload) {
    try {
      blocks = parsePhotoshop8Bim(existingPayload)
    } catch {
      blocks = []
    }
  }

  let found0404 = false
  const updatedBlocks = blocks.map((block) => {
    if (block.id !== 0x0404) return block
    found0404 = true
    if (inspectIptcDataForTag(block.data)) return block
    return {
      ...block,
      data: concatUint8Arrays([block.data, keywordOnly]),
    }
  })

  if (!found0404) {
    const header = new Uint8Array([
      0x38, 0x42, 0x49, 0x4d, 0x04, 0x04, 0x00, 0x00,
    ])
    updatedBlocks.push({
      id: 0x0404,
      rawHeaderAndName: header,
      data: buildIptcKeywordBytes(),
    })
  }

  const outParts: Uint8Array[] = [prefix]
  for (const block of updatedBlocks) {
    const lenBuf = new Uint8Array(4)
    writeUint32BE(lenBuf, 0, block.data.length)
    outParts.push(block.rawHeaderAndName, lenBuf, block.data)
    if (block.data.length % 2 !== 0) {
      outParts.push(new Uint8Array([0x00]))
    }
  }
  const payload = concatUint8Arrays(outParts)
  if (payload.length + 2 > 0xffff) {
    throw new Error('JPEG APP13 IPTC segment exceeds maximum 64KB size')
  }
  return payload
}

function inspectJpeg(bytes: Uint8Array): ComplianceInspection {
  let hasXmpTag = false
  let hasIptcTag = false
  try {
    const parsed = parseJpeg(bytes)
    for (const seg of parsed.segments) {
      if (seg.marker === 0xe1 && isJpegXmpPayload(seg.payload)) {
        const xml = textDecoder.decode(
          seg.payload.subarray(JPEG_APP1_XMP_PREFIX.length)
        )
        if (hasXmpSubjectTag(xml)) hasXmpTag = true
      } else if (seg.marker === 0xed && isJpegApp13Payload(seg.payload)) {
        const blocks = parsePhotoshop8Bim(seg.payload)
        for (const block of blocks) {
          if (block.id === 0x0404 && inspectIptcDataForTag(block.data)) {
            hasIptcTag = true
          }
        }
      }
    }
  } catch {
    return {
      format: 'jpeg',
      hasXmpTag: false,
      hasIptcTag: false,
      compliant: false,
    }
  }
  return {
    format: 'jpeg',
    hasXmpTag,
    hasIptcTag,
    compliant: hasXmpTag && hasIptcTag,
  }
}

function applyJpegTag(bytes: Uint8Array): Uint8Array {
  const parsed = parseJpeg(bytes)
  let existingXmpXml: string | null = null
  let existingApp13: Uint8Array | null = null
  const remaining: JpegSegment[] = []

  for (const seg of parsed.segments) {
    if (seg.marker === 0xe1 && isJpegXmpPayload(seg.payload)) {
      if (!existingXmpXml) {
        existingXmpXml = textDecoder.decode(
          seg.payload.subarray(JPEG_APP1_XMP_PREFIX.length)
        )
      }
      continue
    }
    if (seg.marker === 0xed && isJpegApp13Payload(seg.payload)) {
      if (!existingApp13) {
        existingApp13 = seg.payload
      }
      continue
    }
    remaining.push(seg)
  }

  const nextXmpPayload = concatUint8Arrays([
    textEncoder.encode(JPEG_APP1_XMP_PREFIX),
    textEncoder.encode(mergeXmpXml(existingXmpXml)),
  ])
  if (nextXmpPayload.length + 2 > 0xffff) {
    throw new Error('JPEG APP1 XMP segment exceeds maximum 64KB size')
  }
  const nextApp13Payload = buildApp13PayloadWithTag(existingApp13)

  const ordered: JpegSegment[] = []
  let insertedMeta = false
  for (const seg of remaining) {
    ordered.push(seg)
    // Preserve JFIF APP0 immediately after SOI when present.
    if (!insertedMeta && seg.marker === 0xe0) {
      ordered.push(
        { marker: 0xe1, payload: nextXmpPayload },
        { marker: 0xed, payload: nextApp13Payload }
      )
      insertedMeta = true
    }
  }
  if (!insertedMeta) {
    ordered.unshift(
      { marker: 0xe1, payload: nextXmpPayload },
      { marker: 0xed, payload: nextApp13Payload }
    )
  }

  const outParts: Uint8Array[] = [new Uint8Array([0xff, 0xd8])]
  for (const seg of ordered) {
    const header = new Uint8Array(4)
    header[0] = 0xff
    header[1] = seg.marker
    writeUint16BE(header, 2, seg.payload.length + 2)
    outParts.push(header, seg.payload)
  }
  outParts.push(parsed.entropyTail)
  return concatUint8Arrays(outParts)
}

interface PngChunk {
  type: string
  data: Uint8Array
}

function parsePngChunks(bytes: Uint8Array): PngChunk[] {
  if (
    bytes.length < PNG_SIGNATURE.length ||
    !bytesEqual(bytes.subarray(0, PNG_SIGNATURE.length), PNG_SIGNATURE)
  ) {
    throw new Error('Invalid PNG signature')
  }
  const chunks: PngChunk[] = []
  let pos = PNG_SIGNATURE.length
  while (pos + 12 <= bytes.length) {
    const len = readUint32BE(bytes, pos)
    const type = readAscii(bytes, pos + 4, pos + 8)
    const dataStart = pos + 8
    const dataEnd = dataStart + len
    if (dataEnd + 4 > bytes.length) {
      throw new Error('Truncated PNG chunk')
    }
    const data = bytes.subarray(dataStart, dataEnd)
    chunks.push({ type, data })
    pos = dataEnd + 4
    if (type === 'IEND') break
  }
  if (chunks.length === 0 || chunks[0].type !== 'IHDR') {
    throw new Error('Invalid PNG IHDR chunk')
  }
  return chunks
}

function parsePngXmpITXt(data: Uint8Array): string | null {
  const nulIdx = data.indexOf(0)
  if (nulIdx === -1) return null
  const keyword = readAscii(data, 0, nulIdx)
  if (keyword !== PNG_XMP_KEYWORD) return null
  if (nulIdx + 3 >= data.length) return null
  const compFlag = data[nulIdx + 1]
  // Only uncompressed XMP iTXt chunks are inspected without zlib.
  if (compFlag !== 0) return null
  const langEnd = data.indexOf(0, nulIdx + 3)
  if (langEnd === -1) return null
  const transEnd = data.indexOf(0, langEnd + 1)
  if (transEnd === -1) return null
  return textDecoder.decode(data.subarray(transEnd + 1))
}

function buildPngXmpChunk(xml: string): PngChunk {
  const kwBytes = textEncoder.encode(PNG_XMP_KEYWORD)
  const xmlBytes = textEncoder.encode(xml)
  // iTXt fields: keyword \0, compFlag(0), compMethod(0), langTag \0, translatedKw \0, text
  const headerTail = new Uint8Array([0x00, 0x00, 0x00, 0x00, 0x00])
  return {
    type: 'iTXt',
    data: concatUint8Arrays([kwBytes, headerTail, xmlBytes]),
  }
}

function inspectPng(bytes: Uint8Array): ComplianceInspection {
  let hasXmpTag = false
  try {
    const chunks = parsePngChunks(bytes)
    for (const chunk of chunks) {
      if (chunk.type === 'iTXt') {
        const xml = parsePngXmpITXt(chunk.data)
        if (xml && hasXmpSubjectTag(xml)) {
          hasXmpTag = true
        }
      }
    }
  } catch {
    return {
      format: 'png',
      hasXmpTag: false,
      hasIptcTag: false,
      compliant: false,
    }
  }
  return {
    format: 'png',
    hasXmpTag,
    hasIptcTag: false,
    compliant: hasXmpTag,
  }
}

function applyPngTag(bytes: Uint8Array): Uint8Array {
  const chunks = parsePngChunks(bytes)
  let existingXml: string | null = null
  const filtered: PngChunk[] = []
  for (const chunk of chunks) {
    if (chunk.type === 'iTXt') {
      const xml = parsePngXmpITXt(chunk.data)
      if (xml !== null) {
        if (!existingXml) existingXml = xml
        continue
      }
    }
    filtered.push(chunk)
  }

  const xmpChunk = buildPngXmpChunk(mergeXmpXml(existingXml))
  const finalChunks: PngChunk[] = [filtered[0], xmpChunk, ...filtered.slice(1)]
  const outParts: Uint8Array[] = [PNG_SIGNATURE]
  for (const chunk of finalChunks) {
    const lenBuf = new Uint8Array(4)
    writeUint32BE(lenBuf, 0, chunk.data.length)
    const typeBuf = textEncoder.encode(chunk.type)
    const crcBuf = new Uint8Array(4)
    writeUint32BE(crcBuf, 0, crc32([typeBuf, chunk.data]))
    outParts.push(lenBuf, typeBuf, chunk.data, crcBuf)
  }
  return concatUint8Arrays(outParts)
}

interface IsoBoxSpan {
  start: number
  end: number
  headerSize: number
  type: string
  isAdobeXmp: boolean
  xml: string | null
}

function parseIsoBmffTopLevelBoxes(bytes: Uint8Array): IsoBoxSpan[] {
  const boxes: IsoBoxSpan[] = []
  let pos = 0
  while (pos + 8 <= bytes.length) {
    const size32 = readUint32BE(bytes, pos)
    const type = readAscii(bytes, pos + 4, pos + 8)
    let headerSize = 8
    let boxSize = size32
    if (size32 === 1) {
      if (pos + 16 > bytes.length) {
        throw new Error('Truncated 64-bit ISO BMFF box header')
      }
      const hi = readUint32BE(bytes, pos + 8)
      const lo = readUint32BE(bytes, pos + 12)
      boxSize = hi * 0x100000000 + lo
      headerSize = 16
    } else if (size32 === 0) {
      boxSize = bytes.length - pos
    }
    if (boxSize < headerSize || pos + boxSize > bytes.length) {
      throw new Error(`Invalid ISO BMFF box span for "${type}"`)
    }
    const payloadStart = pos + headerSize
    let isAdobeXmp = false
    let xml: string | null = null
    if (type === 'uuid' && pos + boxSize - payloadStart >= 16) {
      const candidateUuid = bytes.subarray(payloadStart, payloadStart + 16)
      if (bytesEqual(candidateUuid, ADOBE_XMP_UUID)) {
        isAdobeXmp = true
        xml = textDecoder.decode(
          bytes.subarray(payloadStart + 16, pos + boxSize)
        )
      }
    }
    boxes.push({
      start: pos,
      end: pos + boxSize,
      headerSize,
      type,
      isAdobeXmp,
      xml,
    })
    pos += boxSize
  }
  return boxes
}

function buildIsoXmpUuidBox(xml: string): Uint8Array {
  const xmlBytes = textEncoder.encode(xml)
  const totalSize = 8 + ADOBE_XMP_UUID.length + xmlBytes.length
  const box = new Uint8Array(totalSize)
  writeUint32BE(box, 0, totalSize)
  box.set(textEncoder.encode('uuid'), 4)
  box.set(ADOBE_XMP_UUID, 8)
  box.set(xmlBytes, 8 + ADOBE_XMP_UUID.length)
  return box
}

function inspectIsoBmff(bytes: Uint8Array): ComplianceInspection {
  let hasXmpTag = false
  try {
    const boxes = parseIsoBmffTopLevelBoxes(bytes)
    for (const box of boxes) {
      if (box.isAdobeXmp && box.xml && hasXmpSubjectTag(box.xml)) {
        hasXmpTag = true
      }
    }
  } catch {
    return {
      format: 'isobmff',
      hasXmpTag: false,
      hasIptcTag: false,
      compliant: false,
    }
  }
  return {
    format: 'isobmff',
    hasXmpTag,
    hasIptcTag: false,
    compliant: hasXmpTag,
  }
}

function applyIsoBmffTag(bytes: Uint8Array): Uint8Array {
  const boxes = parseIsoBmffTopLevelBoxes(bytes)
  let existingXml: string | null = null
  const out = new Uint8Array(bytes)
  let truncateTo = out.length

  for (let i = 0; i < boxes.length; i += 1) {
    const box = boxes[i]
    if (!box.isAdobeXmp) continue
    if (!existingXml && box.xml) existingXml = box.xml
    const isTrailing = i === boxes.length - 1 && box.end === out.length
    if (isTrailing) {
      truncateTo = box.start
    } else {
      // Zero-shift replacement keeps stco/co64 chunk offsets untouched.
      out.set(textEncoder.encode('free'), box.start + 4)
    }
  }

  // If the last kept box uses size=0 (extends to EOF), materialize its exact
  // 32-bit length before appending the trailing XMP uuid box.
  const keptBoxes = boxes.filter((box) => box.end <= truncateTo)
  const lastKept = keptBoxes.at(-1)
  if (lastKept && readUint32BE(out, lastKept.start) === 0) {
    writeUint32BE(out, lastKept.start, lastKept.end - lastKept.start)
  }

  const uuidBox = buildIsoXmpUuidBox(mergeXmpXml(existingXml))
  return concatUint8Arrays([out.subarray(0, truncateTo), uuidBox])
}

export function inspectSyntheticPerformerTag(
  bytes: Uint8Array
): ComplianceInspection {
  const format = detectMediaFormat(bytes)
  switch (format) {
    case 'jpeg':
      return inspectJpeg(bytes)
    case 'png':
      return inspectPng(bytes)
    case 'isobmff':
      return inspectIsoBmff(bytes)
    default:
      return {
        format: 'unsupported',
        hasXmpTag: false,
        hasIptcTag: false,
        compliant: false,
      }
  }
}

export function applySyntheticPerformerTag(
  input: Uint8Array
): ComplianceTagResult {
  const initial = inspectSyntheticPerformerTag(input)
  if (initial.format === 'unsupported') {
    throw new Error('Unsupported or corrupted media format')
  }
  if (initial.compliant) {
    return {
      bytes: input,
      inspection: initial,
      verified: true,
      alreadyCompliant: true,
    }
  }

  let output: Uint8Array
  switch (initial.format) {
    case 'jpeg':
      output = applyJpegTag(input)
      break
    case 'png':
      output = applyPngTag(input)
      break
    case 'isobmff':
      output = applyIsoBmffTag(input)
      break
  }

  const readBack = inspectSyntheticPerformerTag(output)
  if (!readBack.compliant) {
    throw new Error('Read-back verification failed after writing metadata')
  }
  return {
    bytes: output,
    inspection: readBack,
    verified: true,
    alreadyCompliant: false,
  }
}
