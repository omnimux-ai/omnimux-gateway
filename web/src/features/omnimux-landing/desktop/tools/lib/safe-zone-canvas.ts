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
// fork: browser-only 1080x1920 safe-zone canvas renderers (sample, overlay, export).

import {
  computeSafeBox,
  SAFE_ZONE_CANVAS_HEIGHT,
  SAFE_ZONE_CANVAS_WIDTH,
  SAFE_ZONE_PRESETS,
  type SafeZonePresetId,
} from './safe-zone'

function traceRoundedRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number
) {
  if (typeof ctx.roundRect === 'function') {
    ctx.roundRect(x, y, w, h, r)
    return
  }
  const radius = Math.min(r, w / 2, h / 2)
  ctx.moveTo(x + radius, y)
  ctx.arcTo(x + w, y, x + w, y + h, radius)
  ctx.arcTo(x + w, y + h, x, y + h, radius)
  ctx.arcTo(x, y + h, x, y, radius)
  ctx.arcTo(x, y, x + w, y, radius)
  ctx.closePath()
}

export function drawEditorialSample(canvas: HTMLCanvasElement): void {
  const ctx = canvas.getContext('2d')
  if (!ctx) return
  const W = SAFE_ZONE_CANVAS_WIDTH
  const H = SAFE_ZONE_CANVAS_HEIGHT

  const bg = ctx.createLinearGradient(0, 0, W, H)
  bg.addColorStop(0, '#1C1917')
  bg.addColorStop(0.5, '#121013')
  bg.addColorStop(1, '#09090B')
  ctx.fillStyle = bg
  ctx.fillRect(0, 0, W, H)

  const glow = ctx.createRadialGradient(540, 740, 80, 540, 760, 620)
  glow.addColorStop(0, 'rgba(245, 208, 160, 0.34)')
  glow.addColorStop(0.5, 'rgba(180, 125, 82, 0.14)')
  glow.addColorStop(1, 'rgba(0, 0, 0, 0)')
  ctx.fillStyle = glow
  ctx.fillRect(0, 0, W, H)

  const strip = ctx.createLinearGradient(120, 0, 500, H)
  strip.addColorStop(0, 'rgba(255, 255, 255, 0.05)')
  strip.addColorStop(0.45, 'rgba(255, 255, 255, 0)')
  ctx.fillStyle = strip
  ctx.beginPath()
  ctx.moveTo(0, 0)
  ctx.lineTo(440, 0)
  ctx.lineTo(200, H)
  ctx.lineTo(0, H)
  ctx.closePath()
  ctx.fill()

  const plinth = ctx.createLinearGradient(250, 1080, 830, 1340)
  plinth.addColorStop(0, '#2B2726')
  plinth.addColorStop(1, '#151314')
  ctx.fillStyle = plinth
  ctx.beginPath()
  traceRoundedRect(ctx, 220, 1110, 640, 190, 28)
  ctx.fill()
  ctx.fillStyle = 'rgba(255, 232, 200, 0.12)'
  ctx.fillRect(250, 1112, 580, 3)

  ctx.save()
  ctx.shadowColor = 'rgba(0, 0, 0, 0.65)'
  ctx.shadowBlur = 48
  ctx.shadowOffsetY = 24
  const bottleGrad = ctx.createLinearGradient(390, 560, 690, 1120)
  bottleGrad.addColorStop(0, '#9A5B32')
  bottleGrad.addColorStop(0.32, '#5C3119')
  bottleGrad.addColorStop(0.7, '#2A160B')
  bottleGrad.addColorStop(1, '#6E3E20')
  ctx.fillStyle = bottleGrad
  ctx.beginPath()
  traceRoundedRect(ctx, 405, 620, 270, 505, 52)
  ctx.fill()
  ctx.restore()

  const hl = ctx.createLinearGradient(440, 640, 480, 640)
  hl.addColorStop(0, 'rgba(255, 235, 205, 0.42)')
  hl.addColorStop(1, 'rgba(255, 235, 205, 0)')
  ctx.fillStyle = hl
  ctx.beginPath()
  traceRoundedRect(ctx, 435, 648, 36, 444, 18)
  ctx.fill()

  const capGrad = ctx.createLinearGradient(455, 500, 625, 500)
  capGrad.addColorStop(0, '#27272A')
  capGrad.addColorStop(0.45, '#111113')
  capGrad.addColorStop(1, '#202024')
  ctx.fillStyle = capGrad
  ctx.beginPath()
  traceRoundedRect(ctx, 468, 492, 144, 134, 24)
  ctx.fill()

  ctx.fillStyle = '#EAE2D6'
  ctx.beginPath()
  traceRoundedRect(ctx, 436, 754, 208, 224, 14)
  ctx.fill()
  ctx.fillStyle = '#1C1917'
  ctx.font = '600 28px "PingFang SC", sans-serif'
  ctx.textAlign = 'center'
  ctx.fillText('NO. 04', 540, 840)
  ctx.font = '500 20px "PingFang SC", sans-serif'
  ctx.fillStyle = '#57534E'
  ctx.fillText('BOTANICAL', 540, 886)
  ctx.fillText('SERUM', 540, 916)

  ctx.fillStyle = '#FFFFFF'
  ctx.font = '700 58px "PingFang SC", sans-serif'
  ctx.textAlign = 'center'
  ctx.fillText('Morning Glow', 500, 386)
  ctx.font = '500 30px "PingFang SC", sans-serif'
  ctx.fillStyle = 'rgba(255, 255, 255, 0.82)'
  ctx.fillText('3-step daily routine', 500, 442)

  ctx.fillStyle = 'rgba(9, 9, 11, 0.56)'
  ctx.beginPath()
  traceRoundedRect(ctx, 236, 1168, 528, 72, 20)
  ctx.fill()
  ctx.fillStyle = '#FFFFFF'
  ctx.font = '600 30px "PingFang SC", sans-serif'
  ctx.fillText('Lightweight finish for all day', 500, 1215)
}

export interface DrawOverlayOptions {
  presetId: SafeZonePresetId
  showZone: boolean
  showUi: boolean
  opacity: number
  templateMode?: boolean
  presetExportLabel?: string
}

export function drawSafeZoneOverlay(
  ctx: CanvasRenderingContext2D,
  options: DrawOverlayOptions
): void {
  const {
    presetId,
    showZone,
    showUi,
    opacity,
    templateMode = false,
    presetExportLabel,
  } = options
  const W = SAFE_ZONE_CANVAS_WIDTH
  const H = SAFE_ZONE_CANVAS_HEIGHT
  const spec = SAFE_ZONE_PRESETS[presetId]
  const box = computeSafeBox(presetId)
  ctx.clearRect(0, 0, W, H)

  if (showZone || templateMode) {
    const washAlpha = templateMode ? 0.34 : Math.max(0.14, opacity * 0.44)
    const strokeAlpha = templateMode ? 0.92 : Math.max(0.45, opacity)
    ctx.save()
    ctx.fillStyle = `rgba(239, 68, 68, ${washAlpha.toFixed(3)})`

    ctx.fillRect(0, 0, W, spec.top)
    ctx.fillRect(0, H - spec.bottom, W, spec.bottom)
    ctx.fillRect(0, spec.top, box.left, H - spec.top - spec.bottom)
    ctx.fillRect(W - box.right, spec.top, box.right, H - spec.top - spec.bottom)

    ctx.strokeStyle = `rgba(98, 212, 157, ${strokeAlpha.toFixed(3)})`
    ctx.lineWidth = templateMode ? 6 : 5
    ctx.setLineDash([22, 14])
    ctx.strokeRect(box.x + 2, box.y + 2, box.w - 4, box.h - 4)
    ctx.setLineDash([])

    // Draw dimension labels only when simulated Platform UI is hidden or when
    // exporting the transparent PNG template to prevent text collisions.
    if (templateMode || !showUi) {
      const labelAlpha = templateMode ? 0.95 : Math.max(0.75, opacity)
      ctx.fillStyle = `rgba(255, 255, 255, ${labelAlpha.toFixed(3)})`
      ctx.font = '600 32px ui-monospace, Menlo, Consolas, monospace'
      ctx.textAlign = 'center'
      ctx.textBaseline = 'middle'
      ctx.fillText(`${spec.top}px`, W / 2, spec.top / 2 + 20)
      ctx.fillText(`${spec.bottom}px`, W / 2, H - spec.bottom / 2)

      ctx.save()
      ctx.translate(box.left / 2, box.y + box.h / 2)
      ctx.rotate(-Math.PI / 2)
      ctx.fillText(`${box.left}px`, 0, 0)
      ctx.restore()

      ctx.save()
      ctx.translate(W - box.right / 2, box.y + box.h / 2)
      ctx.rotate(Math.PI / 2)
      ctx.fillText(`${box.right}px`, 0, 0)
      ctx.restore()
    }

    if (templateMode) {
      const drawBadge = (
        text: string,
        centerY: number,
        font: string,
        textColor: string,
        height: number
      ) => {
        ctx.font = font
        const rawWidth =
          typeof ctx.measureText === 'function'
            ? ctx.measureText(text).width
            : text.length * 18
        const pillW = Math.min(box.w - 32, rawWidth + 40)
        const pillX = box.x + (box.w - pillW) / 2
        const pillY = centerY - height / 2

        ctx.fillStyle = 'rgba(9, 9, 11, 0.82)'
        ctx.beginPath()
        traceRoundedRect(ctx, pillX, pillY, pillW, height, 18)
        ctx.fill()
        ctx.strokeStyle = 'rgba(255, 255, 255, 0.16)'
        ctx.lineWidth = 2
        ctx.stroke()

        ctx.fillStyle = textColor
        ctx.textAlign = 'center'
        ctx.textBaseline = 'middle'
        ctx.fillText(text, box.x + box.w / 2, centerY, Math.max(1, pillW - 40))
      }

      drawBadge(
        `${box.w} x ${box.h} px`,
        box.y + 48,
        '600 32px ui-monospace, Menlo, Consolas, monospace',
        '#62D49D',
        56
      )
      drawBadge(
        (presetExportLabel ?? spec.exportLabel).toUpperCase(),
        box.y + box.h - 48,
        '600 26px ui-monospace, Menlo, Consolas, monospace',
        '#FFFFFF',
        50
      )
    }
    ctx.restore()
  }

  if (showUi && !templateMode) {
    const uiA = Math.max(0.35, opacity)
    ctx.save()
    ctx.globalAlpha = uiA

    ctx.fillStyle = 'rgba(255, 255, 255, 0.85)'
    ctx.font = '600 32px "PingFang SC", sans-serif'
    ctx.textAlign = 'center'
    let topLabel = 'For You'
    if (spec.uiKind === 'reels') {
      topLabel = 'Reels'
    } else if (spec.uiKind === 'shorts') {
      topLabel = 'Shorts'
    }
    ctx.fillText(topLabel, W / 2, 150)

    ctx.strokeStyle = 'rgba(255, 255, 255, 0.82)'
    ctx.lineWidth = 5
    ctx.beginPath()
    ctx.arc(W - 86, 146, 18, 0, Math.PI * 2)
    ctx.stroke()

    const railX = W - Math.min(92, Math.max(66, box.right / 2))
    const railStart = spec.railY + 80
    const drawRailIcon = (
      cy: number,
      kind: 'avatar' | 'heart' | 'comment' | 'share',
      count: string
    ) => {
      ctx.fillStyle = 'rgba(255, 255, 255, 0.24)'
      ctx.beginPath()
      ctx.arc(railX, cy, 42, 0, Math.PI * 2)
      ctx.fill()
      ctx.strokeStyle = 'rgba(255, 255, 255, 0.9)'
      ctx.lineWidth = 4
      if (kind === 'avatar') {
        ctx.fillStyle = '#EAE2D6'
        ctx.beginPath()
        ctx.arc(railX, cy, 38, 0, Math.PI * 2)
        ctx.fill()
      } else if (kind === 'heart') {
        ctx.fillStyle = '#FFFFFF'
        ctx.beginPath()
        ctx.arc(railX - 10, cy - 5, 11, 0, Math.PI * 2)
        ctx.arc(railX + 10, cy - 5, 11, 0, Math.PI * 2)
        ctx.moveTo(railX - 20, cy - 1)
        ctx.lineTo(railX, cy + 20)
        ctx.lineTo(railX + 20, cy - 1)
        ctx.fill()
      } else if (kind === 'comment') {
        ctx.beginPath()
        traceRoundedRect(ctx, railX - 18, cy - 16, 36, 26, 8)
        ctx.stroke()
      } else if (kind === 'share') {
        ctx.beginPath()
        ctx.moveTo(railX - 14, cy + 8)
        ctx.lineTo(railX + 14, cy - 10)
        ctx.lineTo(railX + 14, cy + 6)
        ctx.stroke()
      }
      if (count) {
        ctx.fillStyle = '#FFFFFF'
        ctx.font = '600 24px ui-monospace, Menlo, Consolas, monospace'
        ctx.textAlign = 'center'
        ctx.fillText(count, railX, cy + 66)
      }
    }

    drawRailIcon(railStart, 'avatar', '')
    drawRailIcon(railStart + 136, 'heart', '24K')
    drawRailIcon(railStart + 272, 'comment', '418')
    drawRailIcon(railStart + 408, 'share', '1.9K')

    const capTop = H - spec.bottom + 84
    ctx.textAlign = 'left'
    ctx.fillStyle = '#FFFFFF'
    ctx.font = '700 32px "PingFang SC", sans-serif'
    ctx.fillText('@northstar.studio', 56, capTop)
    ctx.fillStyle = 'rgba(255, 255, 255, 0.82)'
    ctx.font = '500 28px "PingFang SC", sans-serif'
    ctx.fillText('Warm amber lighting and morning', 56, capTop + 52)
    ctx.fillText('routine breakdown for creators.', 56, capTop + 92)

    if (spec.uiKind === 'tiktok-ads' || spec.uiKind === 'universal') {
      ctx.fillStyle = 'rgba(255, 255, 255, 0.16)'
      ctx.beginPath()
      traceRoundedRect(ctx, 56, capTop + 132, 168, 42, 8)
      ctx.fill()
      ctx.fillStyle = '#FFFFFF'
      ctx.font = '600 24px "PingFang SC", sans-serif'
      ctx.fillText('Sponsored', 78, capTop + 162)

      ctx.fillStyle = '#FFFFFF'
      ctx.beginPath()
      traceRoundedRect(ctx, 56, capTop + 196, 680, 84, 18)
      ctx.fill()
      ctx.fillStyle = '#09090B'
      ctx.font = '700 30px "PingFang SC", sans-serif'
      ctx.textAlign = 'center'
      ctx.fillText('Shop Now', 396, capTop + 248)
    }

    ctx.fillStyle = 'rgba(9, 9, 11, 0.72)'
    ctx.fillRect(0, H - 118, W, 118)
    const tabs = ['Home', 'Shop', '+', 'Inbox', 'Profile']
    ctx.fillStyle = 'rgba(255, 255, 255, 0.76)'
    ctx.font = '600 24px "PingFang SC", sans-serif'
    ctx.textAlign = 'center'
    for (let idx = 0; idx < tabs.length; idx += 1) {
      ctx.fillText(tabs[idx], (idx + 0.5) * (W / 5), H - 52)
    }
    ctx.restore()
  }
}

export function renderSafeZoneTemplateCanvas(
  presetId: SafeZonePresetId,
  opacity: number
): HTMLCanvasElement {
  const canvas = document.createElement('canvas')
  canvas.width = SAFE_ZONE_CANVAS_WIDTH
  canvas.height = SAFE_ZONE_CANVAS_HEIGHT
  const ctx = canvas.getContext('2d')
  if (ctx) {
    drawSafeZoneOverlay(ctx, {
      presetId,
      showZone: true,
      showUi: false,
      opacity,
      templateMode: true,
      presetExportLabel: SAFE_ZONE_PRESETS[presetId].exportLabel,
    })
  }
  return canvas
}

export interface RenderPreviewCanvasParams {
  source: CanvasImageSource | null
  sourceWidth: number
  sourceHeight: number
  fit: 'cover' | 'contain'
  overlayCanvas: HTMLCanvasElement | null
}

export function renderSafeZonePreviewCanvas(
  params: RenderPreviewCanvasParams
): HTMLCanvasElement {
  const W = SAFE_ZONE_CANVAS_WIDTH
  const H = SAFE_ZONE_CANVAS_HEIGHT
  const canvas = document.createElement('canvas')
  canvas.width = W
  canvas.height = H
  const ctx = canvas.getContext('2d')
  if (!ctx) return canvas

  ctx.fillStyle = '#09090B'
  ctx.fillRect(0, 0, W, H)

  if (params.source && params.sourceWidth > 0 && params.sourceHeight > 0) {
    const scale =
      params.fit === 'contain'
        ? Math.min(W / params.sourceWidth, H / params.sourceHeight)
        : Math.max(W / params.sourceWidth, H / params.sourceHeight)
    const dw = params.sourceWidth * scale
    const dh = params.sourceHeight * scale
    ctx.drawImage(params.source, (W - dw) / 2, (H - dh) / 2, dw, dh)
  }

  if (params.overlayCanvas) {
    ctx.drawImage(params.overlayCanvas, 0, 0)
  }
  return canvas
}
