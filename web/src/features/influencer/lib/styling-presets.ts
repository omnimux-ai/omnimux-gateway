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

import {
  resolveReferenceTemplateMedia,
  type ReferenceTemplatePreset,
} from '@/features/reference-templates'

import type { StylingPreset } from '../types'
import {
  STYLING_ASPECT_RATIOS,
  STYLING_FRAMINGS,
  STYLING_REF_SLOTS,
} from './styling'

export async function resolveStylingPreset(
  preset: ReferenceTemplatePreset
): Promise<StylingPreset> {
  const framing = STYLING_FRAMINGS.find((f) => f.id === preset.framing)
  const aspectRatio = STYLING_ASPECT_RATIOS.find(
    (r) => r === preset.aspect_ratio
  )
  if (!framing || !aspectRatio || !preset.references.length) {
    throw new Error('Unsupported styling preset')
  }

  const media = await resolveReferenceTemplateMedia(preset.references)
  const references: StylingPreset['references'] = {}
  for (const [index, pin] of preset.references.entries()) {
    const slot = STYLING_REF_SLOTS.find((s) => s === pin.usage)
    if (!slot || references[slot]) {
      throw new Error('Unsupported styling reference')
    }
    const item = media[index]
    references[slot] = {
      slot,
      template_id: item.asset_id,
      revision: item.revision,
      variant: item.variant,
      url: item.url,
      title: item.title,
    }
  }
  return {
    framing: framing.id,
    aspectRatio,
    selection: preset.selection,
    references,
  }
}
