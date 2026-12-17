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
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  canNormalizeReferenceImage,
  normalizeReferenceImageForUpload,
} from '../lib/reference-image-normalize'

const MiB = 1024 * 1024

interface MockCanvasState {
  width: number
  height: number
  drawImage: ReturnType<typeof vi.fn>
  getImageData: ReturnType<typeof vi.fn>
  convertToBlob: ReturnType<typeof vi.fn>
}

function makeFile(
  name: string,
  type: string,
  bytes: number,
  lastModified = 12345
) {
  return new File([new Uint8Array(bytes)], name, { type, lastModified })
}

function stubCanvasRuntime(options: {
  bitmapWidth: number
  bitmapHeight: number
  alphaPixel?: number
  convertToBlobImpl?: (opts: {
    type?: string
    quality?: number
  }) => Promise<Blob>
}) {
  const close = vi.fn()
  const createImageBitmapMock = vi.fn(async () => ({
    width: options.bitmapWidth,
    height: options.bitmapHeight,
    close,
  }))
  const drawImage = vi.fn()
  const alpha = options.alphaPixel ?? 255
  const getImageData = vi.fn(() => ({
    data: new Uint8ClampedArray([255, 255, 255, alpha]),
  }))
  const convertToBlob = vi.fn(
    options.convertToBlobImpl ??
      (async ({ type }: { type?: string }) =>
        new Blob([new Uint8Array(150_000)], { type: type ?? 'image/jpeg' }))
  )
  const createdCanvases: MockCanvasState[] = []

  class MockOffscreenCanvas {
    width: number
    height: number
    constructor(width: number, height: number) {
      this.width = width
      this.height = height
      createdCanvases.push({
        width,
        height,
        drawImage,
        getImageData,
        convertToBlob,
      })
    }
    getContext() {
      return { drawImage, getImageData }
    }
    convertToBlob(opts: { type?: string; quality?: number }) {
      return convertToBlob(opts)
    }
  }

  vi.stubGlobal('createImageBitmap', createImageBitmapMock)
  vi.stubGlobal('OffscreenCanvas', MockOffscreenCanvas)

  return {
    close,
    createImageBitmapMock,
    drawImage,
    getImageData,
    convertToBlob,
    createdCanvases,
  }
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('normalizeReferenceImageForUpload', () => {
  it('returns small in-bounds images untouched without creating a canvas', async () => {
    const runtime = stubCanvasRuntime({ bitmapWidth: 1600, bitmapHeight: 1200 })
    const input = makeFile('portrait.jpg', 'image/jpeg', 500_000)

    const result = await normalizeReferenceImageForUpload(input)

    expect(result).toBe(input)
    expect(runtime.createdCanvases).toHaveLength(0)
    expect(runtime.close).toHaveBeenCalledOnce()
  })

  it('downscales oversized JPEG photos proportionally to <=2048px at quality 0.9', async () => {
    const runtime = stubCanvasRuntime({ bitmapWidth: 4032, bitmapHeight: 3024 })
    const input = makeFile('camera.jpeg', 'image/jpeg', 3_500_000, 9999)

    const result = await normalizeReferenceImageForUpload(input)

    expect(runtime.createImageBitmapMock).toHaveBeenCalledWith(input, {
      imageOrientation: 'from-image',
    })
    expect(runtime.createdCanvases).toHaveLength(1)
    expect(runtime.createdCanvases[0]?.width).toBe(2048)
    expect(runtime.createdCanvases[0]?.height).toBe(1536)
    expect(runtime.convertToBlob).toHaveBeenCalledWith({
      type: 'image/jpeg',
      quality: 0.9,
    })
    expect(runtime.close).toHaveBeenCalledOnce()
    expect(result.name).toBe('camera.jpg')
    expect(result.type).toBe('image/jpeg')
    expect(result.size).toBe(150_000)
    expect(result.lastModified).toBe(9999)
  })

  it('re-encodes opaque PNGs larger than 2 MiB within 2048px as smaller JPEG', async () => {
    const runtime = stubCanvasRuntime({
      bitmapWidth: 1920,
      bitmapHeight: 1080,
      alphaPixel: 255,
    })
    const input = makeFile('screenshot.png', 'image/png', 2.5 * MiB)

    const result = await normalizeReferenceImageForUpload(input)

    expect(runtime.getImageData).toHaveBeenCalledWith(0, 0, 1920, 1080)
    expect(runtime.convertToBlob).toHaveBeenCalledWith({
      type: 'image/jpeg',
      quality: 0.9,
    })
    expect(result.name).toBe('screenshot.jpg')
    expect(result.type).toBe('image/jpeg')
    expect(result.size).toBeLessThan(input.size)
  })

  it('preserves alpha transparency as WebP and adapts PNG fallback suffix', async () => {
    const runtime = stubCanvasRuntime({
      bitmapWidth: 3000,
      bitmapHeight: 2000,
      alphaPixel: 120,
    })
    const input = makeFile('cutout.png', 'image/png', 3 * MiB)

    const result = await normalizeReferenceImageForUpload(input)

    expect(runtime.createdCanvases[0]?.width).toBe(2048)
    expect(runtime.createdCanvases[0]?.height).toBe(1365)
    expect(runtime.convertToBlob).toHaveBeenCalledWith({
      type: 'image/webp',
      quality: 0.9,
    })
    expect(result.name).toBe('cutout.webp')
    expect(result.type).toBe('image/webp')

    const fallbackRuntime = stubCanvasRuntime({
      bitmapWidth: 3000,
      bitmapHeight: 2000,
      alphaPixel: 0,
      convertToBlobImpl: async () =>
        new Blob([new Uint8Array(200_000)], { type: 'image/png' }),
    })
    const pngFallback = await normalizeReferenceImageForUpload(input)
    expect(fallbackRuntime.convertToBlob).toHaveBeenCalledTimes(1)
    expect(fallbackRuntime.close).toHaveBeenCalledOnce()
    expect(pngFallback.type).toBe('image/png')
    expect(pngFallback.name).toBe('cutout.png')

    const largePngRuntime = stubCanvasRuntime({
      bitmapWidth: 3000,
      bitmapHeight: 2000,
      alphaPixel: 0,
      convertToBlobImpl: async () =>
        new Blob([new Uint8Array(4 * MiB)], { type: 'image/png' }),
    })
    const noRetryOnSilentPng = await normalizeReferenceImageForUpload(input)
    expect(largePngRuntime.convertToBlob).toHaveBeenCalledTimes(1)
    expect(noRetryOnSilentPng).toBe(input)
  })

  it('reports synchronous normalization eligibility in canNormalizeReferenceImage', () => {
    stubCanvasRuntime({ bitmapWidth: 3000, bitmapHeight: 3000 })

    expect(
      canNormalizeReferenceImage(makeFile('photo.png', 'image/png', 1024))
    ).toBe(true)
    expect(
      canNormalizeReferenceImage(makeFile('empty.png', 'image/png', 0))
    ).toBe(false)
    expect(
      canNormalizeReferenceImage(makeFile('huge.png', 'image/png', 41 * MiB))
    ).toBe(false)
    expect(
      canNormalizeReferenceImage(makeFile('anim.gif', 'image/gif', 1024))
    ).toBe(false)
    expect(
      canNormalizeReferenceImage(makeFile('vector.svg', 'image/svg+xml', 1024))
    ).toBe(false)
    expect(
      canNormalizeReferenceImage(makeFile('clip.mp4', 'video/mp4', 1024))
    ).toBe(false)

    vi.stubGlobal('createImageBitmap', undefined)
    expect(
      canNormalizeReferenceImage(makeFile('photo.png', 'image/png', 1024))
    ).toBe(false)
  })

  it('skips GIF, SVG, non-images, >40 MiB inputs, unavailable APIs, and decode failures', async () => {
    const runtime = stubCanvasRuntime({ bitmapWidth: 4000, bitmapHeight: 4000 })

    const gif = makeFile('anim.gif', 'image/gif', 3 * MiB)
    const svg = makeFile('vector.svg', 'image/svg+xml', 3 * MiB)
    const video = makeFile('clip.mp4', 'video/mp4', 3 * MiB)
    const huge = makeFile('huge.png', 'image/png', 41 * MiB)

    expect(await normalizeReferenceImageForUpload(gif)).toBe(gif)
    expect(await normalizeReferenceImageForUpload(svg)).toBe(svg)
    expect(await normalizeReferenceImageForUpload(video)).toBe(video)
    expect(await normalizeReferenceImageForUpload(huge)).toBe(huge)
    expect(runtime.createImageBitmapMock).not.toHaveBeenCalled()

    runtime.createImageBitmapMock.mockRejectedValueOnce(new Error('corrupt'))
    const broken = makeFile('broken.png', 'image/png', 3 * MiB)
    expect(await normalizeReferenceImageForUpload(broken)).toBe(broken)

    vi.stubGlobal('createImageBitmap', undefined)
    const valid = makeFile('photo.png', 'image/png', 3 * MiB)
    expect(await normalizeReferenceImageForUpload(valid)).toBe(valid)
  })

  it('retries oversized output once at 0.82 quality and returns original if never smaller', async () => {
    const runtime = stubCanvasRuntime({
      bitmapWidth: 3000,
      bitmapHeight: 3000,
      convertToBlobImpl: async ({ quality }) =>
        new Blob([new Uint8Array(quality === 0.9 ? 2_500_000 : 1_200_000)], {
          type: 'image/jpeg',
        }),
    })
    const input = makeFile('photo.png', 'image/png', 2_000_000)

    const retried = await normalizeReferenceImageForUpload(input)
    expect(runtime.convertToBlob).toHaveBeenNthCalledWith(1, {
      type: 'image/jpeg',
      quality: 0.9,
    })
    expect(runtime.convertToBlob).toHaveBeenNthCalledWith(2, {
      type: 'image/jpeg',
      quality: 0.82,
    })
    expect(retried.size).toBe(1_200_000)

    const noShrinkRuntime = stubCanvasRuntime({
      bitmapWidth: 3000,
      bitmapHeight: 3000,
      convertToBlobImpl: async () =>
        new Blob([new Uint8Array(2_200_000)], { type: 'image/jpeg' }),
    })
    const alreadyCompact = makeFile('compact.jpg', 'image/jpeg', 2_000_000)
    const kept = await normalizeReferenceImageForUpload(alreadyCompact)
    expect(noShrinkRuntime.close).toHaveBeenCalledOnce()
    expect(kept).toBe(alreadyCompact)
  })

  it('rejects with AbortError before or during decode while closing any decoded bitmap', async () => {
    const preAborted = new AbortController()
    preAborted.abort()
    await expect(
      normalizeReferenceImageForUpload(
        makeFile('a.jpg', 'image/jpeg', 3 * MiB),
        preAborted.signal
      )
    ).rejects.toMatchObject({ name: 'AbortError' })

    const controller = new AbortController()
    const close = vi.fn()
    vi.stubGlobal(
      'createImageBitmap',
      vi.fn(async () => {
        controller.abort()
        return { width: 4000, height: 3000, close }
      })
    )
    await expect(
      normalizeReferenceImageForUpload(
        makeFile('b.jpg', 'image/jpeg', 3 * MiB),
        controller.signal
      )
    ).rejects.toMatchObject({ name: 'AbortError' })
    expect(close).toHaveBeenCalledOnce()
  })
})
