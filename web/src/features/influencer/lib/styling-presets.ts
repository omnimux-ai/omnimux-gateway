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
      hair_colour: ['keep_original'],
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
      hair_colour: ['keep_original'],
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
      hair_colour: ['keep_original'],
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
      hair_colour: ['keep_original'],
      costume: ['evening_gown'],
      style: ['magazine_editorial'],
    },
  },
  {
    id: 'styling-hanfu-heritage',
    titleKey: 'Chinese classic garden look',
    coverUrl:
      'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C030_front.webp',
    framing: 'full_body',
    aspectRatio: '3:4',
    references: {
      costume: {
        slot: 'costume',
        template_id: 'shisei-costume-c030',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C030_front.webp',
        title: 'Standing-collar jacket and mamianqun',
      },
      pose: {
        slot: 'pose',
        template_id: 'shisei-pose-p017',
        variant: 'clay_front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/clay/w900/std_P017_front.webp',
        title: 'Standing back-turned glance',
      },
      scene: {
        slot: 'scene',
        template_id: 'shisei-scene-e050',
        variant: 'eye',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/scene/plain/w900/scene_E050_eye.webp',
        title: 'Classical garden corridor',
      },
      accessory: {
        slot: 'accessory',
        template_id: 'shisei-prop-t013',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/prop/grey/w900/prop_T013_front.webp',
        title: 'Plum-blossom oil-paper umbrella',
      },
    },
    selection: {
      body_type: ['keep_original'],
      makeup: ['retro_red_lip'],
      hair: ['braided_updo'],
      hair_colour: ['hc_black'],
      costume: ['chinese_classic'],
      scene: ['garden_courtyard'],
      style: ['korean_soft'],
    },
  },
  {
    id: 'styling-cyber-street-neon',
    titleKey: 'Neon street bomber look',
    coverUrl:
      'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C120_front.webp',
    framing: 'full_body',
    aspectRatio: '3:4',
    references: {
      costume: {
        slot: 'costume',
        template_id: 'shisei-costume-c120',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C120_front.webp',
        title: 'Cropped bomber and cargo pants',
      },
      pose: {
        slot: 'pose',
        template_id: 'shisei-pose-p015',
        variant: 'clay_front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/clay/w900/std_P015_front.webp',
        title: 'Relaxed contrapposto hip stand',
      },
      scene: {
        slot: 'scene',
        template_id: 'shisei-scene-e020',
        variant: 'eye',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/scene/plain/w900/scene_E020_eye.webp',
        title: 'Neon night street',
      },
      style: {
        slot: 'style',
        template_id: 'shisei-light-l048',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/light/plain/w900/light_L048_front.webp',
        title: 'Teal and orange split light',
      },
    },
    selection: {
      body_type: ['keep_original'],
      makeup: ['cool_smoky'],
      hair: ['wolf_cut'],
      hair_colour: ['keep_original'],
      costume: ['streetwear'],
      style: ['cinematic_moody'],
    },
  },
  {
    id: 'styling-french-atelier',
    titleKey: 'French knit studio look',
    coverUrl:
      'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C127_front.webp',
    framing: 'half_body',
    aspectRatio: '3:4',
    references: {
      costume: {
        slot: 'costume',
        template_id: 'shisei-costume-c127',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C127_front.webp',
        title: 'Unlined blazer and knit polo',
      },
      scene: {
        slot: 'scene',
        template_id: 'shisei-scene-e012',
        variant: 'eye',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/scene/plain/w900/scene_E012_eye.webp',
        title: 'White-box gallery',
      },
      accessory: {
        slot: 'accessory',
        template_id: 'shisei-acc-c407',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C407_front.webp',
        title: 'Brick red beret',
      },
      style: {
        slot: 'style',
        template_id: 'shisei-light-l013',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/light/plain/w900/light_L013_front.webp',
        title: 'Soft north-window light',
      },
    },
    selection: {
      body_type: ['keep_original'],
      makeup: ['fresh_daily'],
      hair: ['french_bob'],
      hair_colour: ['hc_chestnut'],
      accessory: ['beret_hat'],
      costume: ['smart_casual'],
      scene: ['art_gallery'],
      style: ['natural_photo'],
    },
  },
  {
    id: 'styling-coastal-furisode',
    titleKey: 'Coastal editorial portrait',
    coverUrl:
      'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C061_front.webp',
    framing: 'half_body',
    aspectRatio: '3:4',
    references: {
      costume: {
        slot: 'costume',
        template_id: 'shisei-costume-c061',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C061_front.webp',
        title: 'Vermilion floral kimono',
      },
      pose: {
        slot: 'pose',
        template_id: 'shisei-pose-u001',
        variant: 'clay_above',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/clay/w900/upper_U001_above.webp',
        title: 'Two-hand chest heart gesture',
      },
      scene: {
        slot: 'scene',
        template_id: 'shisei-scene-e039',
        variant: 'above',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/scene/plain/w900/scene_E039_above.webp',
        title: 'Clifftop coastal view',
      },
      style: {
        slot: 'style',
        template_id: 'shisei-light-l036',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/light/plain/w900/light_L036_front.webp',
        title: 'Butterfly studio light',
      },
    },
    selection: {
      body_type: ['keep_original'],
      makeup: ['soft_glam'],
      hair: ['soft_waves'],
      hair_colour: ['hc_darkbrown'],
      scene: ['golden_beach'],
      style: ['magazine_editorial'],
    },
  },
  {
    id: 'styling-ming-chair-tea',
    titleKey: 'Ming chair studio portrait',
    coverUrl:
      'https://files.omnimux.ai/reference-templates/shisei/v1/furniture/grey/w900/furniture_F024_front.webp',
    framing: 'full_body',
    aspectRatio: '3:4',
    references: {
      furniture: {
        slot: 'furniture',
        template_id: 'shisei-furn-f024',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/furniture/grey/w900/furniture_F024_front.webp',
        title: 'Ming Horseshoe Armchair (Huanghuali)',
      },
      costume: {
        slot: 'costume',
        template_id: 'shisei-costume-c030',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C030_front.webp',
        title: 'Standing-collar jacket and mamianqun',
      },
      pose: {
        slot: 'pose',
        template_id: 'shisei-pose-p001',
        variant: 'clay_front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/clay/w900/std_P001_front.webp',
        title: 'Reclining single-knee sit',
      },
      scene: {
        slot: 'scene',
        template_id: 'shisei-scene-e050',
        variant: 'eye',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/scene/plain/w900/scene_E050_eye.webp',
        title: 'Classical garden corridor',
      },
    },
    selection: {
      body_type: ['keep_original'],
      makeup: ['soft_glam'],
      hair: ['low_bun'],
      hair_colour: ['hc_black'],
      costume: ['new_chinese'],
      scene: ['garden_courtyard'],
      style: ['magazine_editorial'],
    },
  },
  {
    id: 'styling-pet-companion-walk',
    titleKey: 'Autumn park pet portrait',
    coverUrl:
      'https://files.omnimux.ai/reference-templates/shisei/v1/animal/plain/w900/animal_A004_front.webp',
    framing: 'full_body',
    aspectRatio: '3:4',
    references: {
      animal: {
        slot: 'animal',
        template_id: 'shisei-animal-a004',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/animal/plain/w900/animal_A004_front.webp',
        title: 'Medium Dog Sitting (Base)',
      },
      costume: {
        slot: 'costume',
        template_id: 'shisei-costume-c127',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/costume/grey/w900/costume_C127_front.webp',
        title: 'Unlined blazer and knit polo',
      },
      scene: {
        slot: 'scene',
        template_id: 'shisei-scene-e012',
        variant: 'eye',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/scene/plain/w900/scene_E012_eye.webp',
        title: 'White-box gallery',
      },
      style: {
        slot: 'style',
        template_id: 'shisei-light-l013',
        variant: 'front',
        url: 'https://files.omnimux.ai/reference-templates/shisei/v1/light/plain/w900/light_L013_front.webp',
        title: 'Soft north-window light',
      },
    },
    selection: {
      body_type: ['keep_original'],
      makeup: ['fresh_daily'],
      hair: ['soft_waves'],
      hair_colour: ['hc_chestnut'],
      costume: ['smart_casual'],
      scene: ['art_gallery'],
      style: ['natural_photo'],
    },
  },
]
