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
import { canvasToBlob, createCanvas } from './media-thumbnails'

const MAX_EDGE = 2048
const REENCODE_MIN_BYTES = 2 * 1024 * 1024
const MAX_DECODE_BYTES = 40 * 1024 * 1024
const ENCODE_QUALITY = 0.9
const RETRY_QUALITY = 0.82

const SUPPORTED_RASTER_MIME_TYPES = new Set([
  'image/jpeg',
  'image/jpg',
  'image/png',
  'image/webp',
  'image/bmp',
  'image/avif',
  'image/heic',
  'image/heif',
])

const OPAQUE_MIME_TYPES = new Set(['image/jpeg', 'image/jpg', 'image/bmp'])

const SUPPORTED_RASTER_EXTENSIONS = new Set([
  'jpg',
  'jpeg',
  'png',
  'webp',
  'bmp',
  'avif',
  'heic',
  'heif',
])

const OPAQUE_EXTENSIONS = new Set(['jpg', 'jpeg', 'bmp'])

const OUTPUT_EXTENSIONS: Record<string, string> = {
  'image/jpeg': '.jpg',
  'image/webp': '.webp',
  'image/png': '.png',
}

function abortError(): DOMException {
  return new DOMException('Cancelled', 'AbortError')
}

function normalizedMimeType(file: File): string {
  return (file.type.split(';')[0] ?? '').trim().toLowerCase()
}

function fileExtension(name: string): string {
  const dot = name.lastIndexOf('.')
  if (dot < 0 || dot === name.length - 1) return ''
  return name.slice(dot + 1).toLowerCase()
}

function isSupportedRasterImage(file: File): {
  supported: boolean
  opaqueInput: boolean
} {
  const mime = normalizedMimeType(file)
  const ext = fileExtension(file.name)
  if (mime === 'image/svg+xml' || mime === 'image/gif') {
    return { supported: false, opaqueInput: false }
  }
  if (!mime && (ext === 'svg' || ext === 'gif')) {
    return { supported: false, opaqueInput: false }
  }
  if (mime) {
    return {
      supported: SUPPORTED_RASTER_MIME_TYPES.has(mime),
      opaqueInput: OPAQUE_MIME_TYPES.has(mime),
    }
  }
  return {
    supported: SUPPORTED_RASTER_EXTENSIONS.has(ext),
    opaqueInput: OPAQUE_EXTENSIONS.has(ext),
  }
}

function hasTransparentPixels(
  context: CanvasRenderingContext2D | OffscreenCanvasRenderingContext2D,
  width: number,
  height: number
): boolean {
  try {
    const data = context.getImageData(0, 0, width, height).data
    for (let i = 3; i < data.length; i += 4) {
      if ((data[i] ?? 255) < 255) return true
    }
    return false
  } catch {
    return true
  }
}

function resolveOutputMime(blobType: string, fallbackMime: string): string {
  const normalized = (blobType.split(';')[0] ?? '').trim().toLowerCase()
  if (normalized in OUTPUT_EXTENSIONS) return normalized
  return fallbackMime
}

function replaceImageExtension(fileName: string, mimeType: string): string {
  const nextExt = OUTPUT_EXTENSIONS[mimeType] ?? '.jpg'
  const dotIndex = fileName.lastIndexOf('.')
  if (dotIndex > 0) return fileName.slice(0, dotIndex) + nextExt
  return fileName + nextExt
}

/** Returns true when browser bitmap APIs can inspect and normalize the file. */
export function canNormalizeReferenceImage(file: File): boolean {
  if (file.size <= 0 || file.size > MAX_DECODE_BYTES) return false
  if (typeof createImageBitmap !== 'function') return false
  return isSupportedRasterImage(file).supported
}

/**
 * Downscales and re-encodes oversized reference images in the browser before
 * presigned upload while preserving alpha transparency and never inflating size.
 */
export async function normalizeReferenceImageForUpload(
  file: File,
  signal?: AbortSignal
): Promise<File> {
  if (signal?.aborted) throw abortError()
  if (file.size <= 0 || file.size > MAX_DECODE_BYTES) return file
  if (typeof createImageBitmap !== 'function') return file

  const raster = isSupportedRasterImage(file)
  if (!raster.supported) return file

  let bitmap: ImageBitmap | null = null
  let canvas: HTMLCanvasElement | OffscreenCanvas | null = null
  try {
    bitmap = await createImageBitmap(file, { imageOrientation: 'from-image' })
    if (signal?.aborted) throw abortError()

    const maxDim = Math.max(bitmap.width, bitmap.height)
    if (maxDim <= 0) return file
    const oversized = maxDim > MAX_EDGE
    if (!oversized && file.size <= REENCODE_MIN_BYTES) return file

    const scale = Math.min(1, MAX_EDGE / maxDim)
    const width = Math.max(1, Math.round(bitmap.width * scale))
    const height = Math.max(1, Math.round(bitmap.height * scale))
    canvas = createCanvas(width, height)
    const context = canvas.getContext('2d') as
      | CanvasRenderingContext2D
      | OffscreenCanvasRenderingContext2D
      | null
    if (!context) return file

    context.drawImage(bitmap, 0, 0, width, height)

    let targetMime: 'image/jpeg' | 'image/webp' | 'image/png' = 'image/jpeg'
    if (!raster.opaqueInput && hasTransparentPixels(context, width, height)) {
      targetMime = 'image/webp'
    }

    let blob = await canvasToBlob(canvas, targetMime, ENCODE_QUALITY)
    if (signal?.aborted) throw abortError()

    if (targetMime === 'image/webp' && (!blob || blob.size === 0)) {
      targetMime = 'image/png'
      blob = await canvasToBlob(canvas, 'image/png', 1)
      if (signal?.aborted) throw abortError()
    }

    const encodedMime = resolveOutputMime(blob?.type ?? '', targetMime)
    if (
      oversized &&
      encodedMime !== 'image/png' &&
      (!blob || blob.size === 0 || blob.size >= file.size)
    ) {
      const retried = await canvasToBlob(canvas, targetMime, RETRY_QUALITY)
      if (signal?.aborted) throw abortError()
      if (retried && retried.size > 0) blob = retried
    }

    if (!blob || blob.size === 0 || blob.size >= file.size) return file

    const finalMime = resolveOutputMime(blob.type, targetMime)
    return new File([blob], replaceImageExtension(file.name, finalMime), {
      type: finalMime,
      lastModified: file.lastModified,
    })
  } catch (error: unknown) {
    if (signal?.aborted) {
      throw abortError()
    }
    if (error instanceof DOMException && error.name === 'AbortError') {
      throw error
    }
    return file
  } finally {
    bitmap?.close()
    if (canvas) {
      canvas.width = 0
      canvas.height = 0
    }
  }
}
