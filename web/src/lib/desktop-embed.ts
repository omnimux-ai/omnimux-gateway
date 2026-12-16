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
export interface DesktopEmbedTaskEvent {
  type: 'task-created' | 'task-updated'
  taskId?: string
  action?: string
}

export interface DesktopEmbedAssetResult {
  ok: boolean
  assetId?: string
  alreadySaved?: boolean
  error?: string
}

export interface DesktopEmbedChatResult {
  ok: boolean
  error?: string
}

export interface DesktopEmbedBridge {
  readonly protocolVersion: 1
  readonly surface: 'influencer'
  getExpectedUserId: () => number | null
  getLocale: () => 'zh' | 'en'
  onLocaleChange: (cb: (locale: 'zh' | 'en') => void) => () => void
  requestSsoTicket: () => Promise<string | null>
  onTaskEvent: (cb: (event: DesktopEmbedTaskEvent) => void) => () => void
  saveToDesktopAssets: (payload: {
    taskId: string
    kind: 'sheet' | 'multiview' | 'styling'
    imageUrl: string
    name?: string
  }) => Promise<DesktopEmbedAssetResult>
  sendToChat: (payload: {
    kind: 'image' | 'video'
    url: string
    taskId?: string
    title?: string
  }) => Promise<DesktopEmbedChatResult>
  openExternal: (url: string) => void
}

declare global {
  interface Window {
    omnimuxDesktopEmbed?: DesktopEmbedBridge
  }
}

export function getDesktopEmbedBridge(): DesktopEmbedBridge | null {
  if (typeof window === 'undefined') return null
  const candidate = window.omnimuxDesktopEmbed
  if (!candidate || typeof candidate !== 'object') return null
  if (candidate.protocolVersion !== 1 || candidate.surface !== 'influencer') {
    return null
  }
  if (
    typeof candidate.getExpectedUserId !== 'function' ||
    typeof candidate.getLocale !== 'function' ||
    typeof candidate.onLocaleChange !== 'function' ||
    typeof candidate.requestSsoTicket !== 'function' ||
    typeof candidate.onTaskEvent !== 'function' ||
    typeof candidate.saveToDesktopAssets !== 'function' ||
    typeof candidate.sendToChat !== 'function' ||
    typeof candidate.openExternal !== 'function'
  ) {
    return null
  }
  return candidate
}

export function isDesktopEmbedMode(searchEmbed?: string): boolean {
  if (Boolean(getDesktopEmbedBridge()) || searchEmbed === 'desktop') {
    return true
  }
  if (searchEmbed === undefined && typeof window !== 'undefined') {
    try {
      return new URLSearchParams(window.location.search).get('embed') === 'desktop'
    } catch {
      return false
    }
  }
  return false
}
