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
// fork: path maps for the /tools hub index and standalone browser utilities.
// Kept free of React/JSX so rsbuild.config.ts and site-metadata can import it.

import type { ToolLocale } from './paths'

export type StandaloneToolKind =
  | 'complianceTagger'
  | 'aiImageGenerator'
  | 'virtualTryOn'
  | 'safeZone'

export const TOOLS_HUB_PATHS: Record<ToolLocale, string> = {
  en: '/tools',
  'zh-CN': '/zh/tools',
  'zh-TW': '/zh-tw/tools',
  ja: '/ja/tools',
  es: '/es/tools',
  id: '/id/tools',
}

export const STANDALONE_TOOL_PATHS: Record<
  ToolLocale,
  Record<StandaloneToolKind, string>
> = {
  en: {
    complianceTagger: '/tools/synthetic-performer-tagger',
    aiImageGenerator: '/tools/ai-image-generator',
    virtualTryOn: '/tools/virtual-try-on',
    safeZone: '/tools/tiktok-safe-zone-checker',
  },
  'zh-CN': {
    complianceTagger: '/zh/tools/synthetic-performer-tagger',
    aiImageGenerator: '/zh/tools/ai-image-generator',
    virtualTryOn: '/zh/tools/virtual-try-on',
    safeZone: '/zh/tools/tiktok-safe-zone-checker',
  },
  'zh-TW': {
    complianceTagger: '/zh-tw/tools/synthetic-performer-tagger',
    aiImageGenerator: '/zh-tw/tools/ai-image-generator',
    virtualTryOn: '/zh-tw/tools/virtual-try-on',
    safeZone: '/zh-tw/tools/tiktok-safe-zone-checker',
  },
  ja: {
    complianceTagger: '/ja/tools/synthetic-performer-tagger',
    aiImageGenerator: '/ja/tools/ai-image-generator',
    virtualTryOn: '/ja/tools/virtual-try-on',
    safeZone: '/ja/tools/tiktok-safe-zone-checker',
  },
  es: {
    complianceTagger: '/es/tools/synthetic-performer-tagger',
    aiImageGenerator: '/es/tools/ai-image-generator',
    virtualTryOn: '/es/tools/virtual-try-on',
    safeZone: '/es/tools/tiktok-safe-zone-checker',
  },
  id: {
    complianceTagger: '/id/tools/synthetic-performer-tagger',
    aiImageGenerator: '/id/tools/ai-image-generator',
    virtualTryOn: '/id/tools/virtual-try-on',
    safeZone: '/id/tools/tiktok-safe-zone-checker',
  },
}
