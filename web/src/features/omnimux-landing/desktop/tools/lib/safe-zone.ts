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
// fork: pure 1080x1920 safe-zone presets, bounds, and file classification.
// Kept free of DOM types, React/JSX, and '@/...' aliases so rsbuild.config.ts
// and site-metadata can share preset definitions without cycles.

export const SAFE_ZONE_CANVAS_WIDTH = 1080
export const SAFE_ZONE_CANVAS_HEIGHT = 1920

export type SafeZonePresetId =
  | 'tiktok-organic'
  | 'tiktok-ads'
  | 'reels'
  | 'shorts'
  | 'universal'

export interface SafeZonePresetSpec {
  id: SafeZonePresetId
  top: number
  bottom: number
  left: number
  right: number
  rightRail: number
  railY: number
  railH: number
  uiKind: SafeZonePresetId
  exportLabel: string
}

export interface SafeZoneBox {
  top: number
  bottom: number
  left: number
  right: number
  x: number
  y: number
  w: number
  h: number
}

export const SAFE_ZONE_PRESET_ORDER: readonly SafeZonePresetId[] = [
  'tiktok-organic',
  'tiktok-ads',
  'reels',
  'shorts',
  'universal',
]

export const SAFE_ZONE_PRESETS: Record<SafeZonePresetId, SafeZonePresetSpec> = {
  'tiktok-organic': {
    id: 'tiktok-organic',
    top: 240,
    bottom: 420,
    left: 120,
    right: 120,
    rightRail: 180,
    railY: 840,
    railH: 660,
    uiKind: 'tiktok-organic',
    exportLabel: 'TIKTOK ORGANIC',
  },
  'tiktok-ads': {
    id: 'tiktok-ads',
    top: 240,
    bottom: 660,
    left: 120,
    right: 120,
    rightRail: 180,
    railY: 840,
    railH: 420,
    uiKind: 'tiktok-ads',
    exportLabel: 'TIKTOK ADS & SHOP',
  },
  reels: {
    id: 'reels',
    top: 269,
    bottom: 672,
    left: 65,
    right: 120,
    rightRail: 120,
    railY: 960,
    railH: 288,
    uiKind: 'reels',
    exportLabel: 'INSTAGRAM REELS',
  },
  shorts: {
    id: 'shorts',
    top: 288,
    bottom: 672,
    left: 48,
    right: 192,
    rightRail: 192,
    railY: 900,
    railH: 348,
    uiKind: 'shorts',
    exportLabel: 'YOUTUBE SHORTS',
  },
  universal: {
    id: 'universal',
    top: 288,
    bottom: 672,
    left: 120,
    right: 192,
    rightRail: 192,
    railY: 840,
    railH: 408,
    uiKind: 'universal',
    exportLabel: 'ALL 3 PLATFORMS',
  },
}

const IMAGE_MIME_TYPES = new Set(['image/png', 'image/jpeg', 'image/webp'])
const VIDEO_MIME_TYPES = new Set(['video/mp4', 'video/quicktime', 'video/webm'])

export function computeSafeBox(presetId: SafeZonePresetId): SafeZoneBox {
  const spec = SAFE_ZONE_PRESETS[presetId]
  const rightClear = Math.max(spec.right, spec.rightRail)
  return {
    top: spec.top,
    bottom: spec.bottom,
    left: spec.left,
    right: rightClear,
    x: spec.left,
    y: spec.top,
    w: SAFE_ZONE_CANVAS_WIDTH - spec.left - rightClear,
    h: SAFE_ZONE_CANVAS_HEIGHT - spec.top - spec.bottom,
  }
}

export function classifySafeZoneFile(
  mimeType: string
): 'image' | 'video' | null {
  const normalized = mimeType.trim().toLowerCase()
  if (IMAGE_MIME_TYPES.has(normalized)) return 'image'
  if (VIDEO_MIME_TYPES.has(normalized)) return 'video'
  return null
}
