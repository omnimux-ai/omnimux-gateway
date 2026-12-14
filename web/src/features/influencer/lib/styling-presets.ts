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

import type { StylingPreset } from '../types'

export const STYLING_PRESETS: readonly StylingPreset[] = [
  {
    id: 'styling-urban-minimal',
    titleKey: 'Minimalist commute',
    coverUrl: '/images/influencer/styling/preset-urban-minimal.webp',
    framing: 'half_body',
    aspectRatio: '3:4',
    references: {
      costume: {
        slot: 'costume',
        template_id: 'costume-smart-trench',
        variant: 'default',
        url: '/api/reference-templates/costume-smart-trench/asset/default',
        title: 'Sand trench coat',
      },
      scene: {
        slot: 'scene',
        template_id: 'scene-sunlit-studio',
        variant: 'default',
        url: '/api/reference-templates/scene-sunlit-studio/asset/default',
        title: 'Sunlit gallery studio',
      },
      pose: {
        slot: 'pose',
        template_id: 'pose-stand-three-quarter',
        variant: 'mannequin',
        url: '/api/reference-templates/pose-stand-three-quarter/asset/mannequin',
        title: 'Three-quarter turn',
      },
    },
    selection: {
      body_type: ['keep_original'],
      makeup: ['fresh_daily'],
      hair: ['keep_original'],
      costume: ['french_chic'],
      scene: ['art_gallery'],
      style: ['natural_photo'],
    },
  },
  {
    id: 'styling-new-chinese-chic',
    titleKey: 'New Chinese courtyard',
    coverUrl: '/images/influencer/styling/preset-new-chinese-chic.webp',
    framing: 'half_body',
    aspectRatio: '3:4',
    references: {
      costume: {
        slot: 'costume',
        template_id: 'costume-new-chinese',
        variant: 'front',
        url: '/api/reference-templates/costume-new-chinese/asset/front',
        title: 'New-Chinese silk jacket',
      },
      pose: {
        slot: 'pose',
        template_id: 'pose-stand-front',
        variant: 'mannequin',
        url: '/api/reference-templates/pose-stand-front/asset/mannequin',
        title: 'Front standing',
      },
    },
    selection: {
      body_type: ['keep_original'],
      makeup: ['soft_glam'],
      hair: ['low_bun'],
      accessory: ['hair_clip'],
      costume: ['new_chinese'],
      scene: ['garden_courtyard'],
      style: ['magazine_editorial'],
    },
  },
  {
    id: 'styling-cafe-film',
    titleKey: 'Afternoon film cafe',
    coverUrl: '/images/influencer/styling/preset-cafe-film.webp',
    framing: 'half_body',
    aspectRatio: '3:4',
    references: {
      costume: {
        slot: 'costume',
        template_id: 'costume-summer-linen',
        variant: 'default',
        url: '/api/reference-templates/costume-summer-linen/asset/default',
        title: 'Ivory linen set',
      },
      scene: {
        slot: 'scene',
        template_id: 'scene-warm-cafe',
        variant: 'default',
        url: '/api/reference-templates/scene-warm-cafe/asset/default',
        title: 'Afternoon window cafe',
      },
      style: {
        slot: 'style',
        template_id: 'style-film-35mm',
        variant: 'default',
        url: '/api/reference-templates/style-film-35mm/asset/default',
        title: '35mm dusk film grain',
      },
      accessory: {
        slot: 'accessory',
        template_id: 'accessory-metal-sunglasses',
        variant: 'default',
        url: '/api/reference-templates/accessory-metal-sunglasses/asset/default',
        title: 'Brushed titanium eyewear',
      },
    },
    selection: {
      body_type: ['keep_original'],
      makeup: ['no_makeup'],
      hair: ['keep_original'],
      accessory: ['sunglasses'],
      pose: ['seated_poise'],
      scene: ['sunlit_cafe'],
      style: ['film_35mm'],
    },
  },
  {
    id: 'styling-evening-editorial',
    titleKey: 'Monochrome evening editorial',
    coverUrl: '/images/influencer/styling/preset-evening-editorial.webp',
    framing: 'half_body',
    aspectRatio: '3:4',
    references: {
      costume: {
        slot: 'costume',
        template_id: 'costume-evening-blazer',
        variant: 'default',
        url: '/api/reference-templates/costume-evening-blazer/asset/default',
        title: 'Midnight velvet blazer',
      },
      style: {
        slot: 'style',
        template_id: 'style-mono-editorial',
        variant: 'default',
        url: '/api/reference-templates/style-mono-editorial/asset/default',
        title: 'Monochrome editorial light',
      },
      pose: {
        slot: 'pose',
        template_id: 'pose-editorial-walk',
        variant: 'depth',
        url: '/api/reference-templates/pose-editorial-walk/asset/depth',
        title: 'Runway stride',
      },
    },
    selection: {
      body_type: ['keep_original'],
      makeup: ['editorial_bold'],
      hair: ['sleek_straight'],
      costume: ['evening_gown'],
      style: ['magazine_editorial'],
    },
  },
]
