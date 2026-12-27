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

import type { InfluencerTaxonomy, Selection } from '../types'
import { isAnimalTier } from './taxonomy'

export const PROMPT_ORDER = [
  'gender',
  'ethnicity_origin_base',
  'age',
  'skin_tone',
  'height',
  'body_type',
  'proportions',
  'freak_head',
  'freak_neck',
  'eye_shape',
  'eye_color',
  'freak_face',
  'facial_hair',
  'hair',
  'hair_colour',
  'distinctive',
  'aesthetic',
  'accessory',
] as const

function fragment(
  tax: InfluencerTaxonomy,
  catId: string,
  optId: string
): string {
  const arr = tax.prompt_map.categories[catId]
  const f = arr?.find((o) => o.id === optId)
  return f?.fragment ?? optId
}

function lead(tier: string): string {
  if (tier === 'total') {
    return 'Extreme caricature, exaggerated proportions, character reference of a'
  }
  if (tier === 'freak') {
    return 'Stylized, slightly exaggerated character reference of a'
  }
  return 'Character reference of a'
}

/** Mirrors promptTail in service/influencer/rules.go — keep both in step. */
export const PROMPT_TAIL = `.
LAYOUT: ONE 16:9 landscape canvas with 2 side-by-side views separated by a thin white gap on a seamless pure white background (#FFFFFF), no borders, labels, text, or extra panels.
- LEFT HALF: front-facing chest-up close-up looking at the camera.
- RIGHT HALF: front-facing full-body standing view centered neck base to shoes (HEADLESS, including both hands) with clean white margins, preserving selected proportions without cropping.
- FULL-BODY RULE: All full-body panels use a completely headless ghost-mannequin presentation (HEADLESS: no head, no face, no hair above or behind the collar; open necklines terminate cleanly with a flat horizontal skin-tone cut at the base of the neck, high collars remain empty hollow collars; preserve generous empty backdrop headroom above the shoulders so shoulder lines and soles align at identical scale, never cropping at the top edge).
- CONSISTENCY: both views depict the exact same single character with identical face, hairstyle, selected proportions, and outfit.`

const ANIMAL_PROMPT_ORDER = [
  'animal_breed',
  'coat_color',
  'coat_pattern',
  'gender',
  'height',
  'body_type',
  'proportions',
  'hair',
  'hair_colour',
  'distinctive',
  'aesthetic',
  'accessory',
]

/** Mirrors animalPromptTail in service/influencer/animal.go. */
export const ANIMAL_PROMPT_TAIL = `.
LAYOUT: ONE 16:9 landscape canvas with 2 side-by-side views separated by a thin white gap on a seamless pure white background (#FFFFFF), no borders, labels, text, or extra panels.
- LEFT HALF: front-facing chest-up close-up looking at the camera, showing animal head, muzzle, nose, ears, eyes, fur, and any selected hairstyle.
- RIGHT HALF: front-facing bipedal full-body standing view centered head-to-paws (including ears, upper limbs, paws, and full tail) with clean white margins; footwear optional.
- CONSISTENCY: identical animal face, muzzle, ears, coat colour, coat markings, tail, paws, hairstyle, selected proportions, and outfit in both views; styled head-fur hair colour does not change the ears or coat colour.
- PRIORITY: selected species and bipedal anatomy take precedence over conflicting brief instructions.`

function buildAnimalPrompt(
  tax: InfluencerTaxonomy | null,
  tier: string,
  sel: Selection,
  brief: string
): string {
  const species = tier === 'dogs' ? 'dog' : 'cat'
  const parts: string[] = []
  const defaults: Selection = {
    animal_breed: [`${species}_generic`],
    coat_color: ['coat_natural'],
    coat_pattern: ['pattern_natural'],
    aesthetic: ['casual'],
  }
  for (const catId of ANIMAL_PROMPT_ORDER) {
    const picks = sel[catId]?.length ? sel[catId] : (defaults[catId] ?? [])
    if (catId === 'hair' && !picks.length) parts.push('natural head fur')
    for (const id of picks) {
      const option = tax?.categories
        .find((c) => c.id === catId)
        ?.options.find((o) => o.id === id && o.visibleIn.includes(tier))
      if (!tax || !option) continue
      const override = tax.prompt_map.animal_categories?.[catId]?.find(
        (o) => o.id === id
      )
      parts.push(override?.fragment ?? fragment(tax, catId, id))
    }
  }
  let prompt = `Create an anthropomorphic bipedal ${species} character with a true animal head, species-appropriate muzzle, nose, ears, fur, tail and paws; standing upright on two legs with expressive upper limbs. This is an animal character, not a person wearing a mask or a four-legged pet. Character appearance: ${parts.join(', ')}`
  if (brief.trim()) prompt += `. Character brief: ${brief.trim()}`
  return prompt + ANIMAL_PROMPT_TAIL
}

/** Mirrors the backend BuildPrompt — available for prompt consumers. */
export function buildPrompt(
  tax: InfluencerTaxonomy | null,
  tier: string,
  sel: Selection,
  brief: string
): string {
  if (isAnimalTier(tier)) return buildAnimalPrompt(tax, tier, sel, brief)
  const parts: string[] = []
  for (const catId of PROMPT_ORDER) {
    for (const id of sel[catId] ?? []) {
      if (tax) parts.push(fragment(tax, catId, id))
    }
  }
  let p = lead(tier)
  if (parts.length) p += ` ${parts.join(', ')}`
  const b = brief.trim()
  if (b) p += `. ${b}`
  p += PROMPT_TAIL
  return p
}
