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

import { ICON_SPECS, type IconSpec } from '../components/category-icons'

const CATEGORY_ICON_KEY: Record<string, keyof typeof ICON_SPECS> = {
  tier: 'character',
  gender: 'gender',
  body_type: 'build',
  hair: 'hairstyle',
  hair_colour: 'hairColor',
  aesthetic: 'style',
  style: 'style',
  lighting: 'lighting',
  costume: 'style',
  makeup: 'makeup',
  pose: 'pose',
  scene: 'scene',
  ethnicity_origin_base: 'ethnicity',
  age: 'age',
  skin_tone: 'skinColor',
  height: 'height',
  proportions: 'proportions',
  freak_head: 'headShape',
  freak_neck: 'neck',
  eye_shape: 'eyeShape',
  eye_color: 'eyeColor',
  freak_face: 'features',
  facial_hair: 'facialHair',
  distinctive: 'distinctive',
  accessory: 'accessories',
  furniture: 'furniture',
  animal: 'animal',
}

/** Look up the SVG icon spec matching a builder or styling taxonomy category. */
export function categoryIconSpec(catId: string): IconSpec | null {
  return ICON_SPECS[CATEGORY_ICON_KEY[catId]] ?? null
}
