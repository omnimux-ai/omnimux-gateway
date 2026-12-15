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
import ClaudeCodeColor from '@lobehub/icons/es/ClaudeCode/components/Color'
import CodexColor from '@lobehub/icons/es/Codex/components/Color'
import CursorMono from '@lobehub/icons/es/Cursor/components/Mono'
import OpenClawColor from '@lobehub/icons/es/OpenClaw/components/Color'
import type { ComponentType } from 'react'

import { IconWorkBuddy } from '@/assets/custom/icon-workbuddy'

export type AgentBrandKey =
  | 'claude'
  | 'codex'
  | 'cursor'
  | 'workbuddy'
  | 'openclaw'

type BrandSvgComponent = ComponentType<{
  size?: number | string
  'aria-hidden'?: boolean | 'true' | 'false'
}>

const AGENT_BRAND_COMPONENTS: Record<AgentBrandKey, BrandSvgComponent> = {
  claude: ClaudeCodeColor,
  codex: CodexColor,
  cursor: CursorMono,
  workbuddy: IconWorkBuddy,
  openclaw: OpenClawColor,
}

/**
 * Landing-only decorative static agent host brand marks: imports exact
 * @lobehub/icons subpaths and local SVG components so the landing chunk never
 * pulls in the full icon registry. Always paired with a visible brand label.
 */
export function AgentBrandIcon(props: { brand: AgentBrandKey; size?: number }) {
  const BrandIcon = AGENT_BRAND_COMPONENTS[props.brand]
  return <BrandIcon size={props.size ?? 16} aria-hidden='true' />
}
