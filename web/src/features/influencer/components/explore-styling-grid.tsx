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

import { Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'

import type { StylingPreset } from '../types'
import { FadeInImage } from './fade-in-image'

interface Props {
  presets: readonly StylingPreset[]
  onApply: (preset: StylingPreset) => void
}

export function ExploreStylingGrid({ presets, onApply }: Props) {
  const { t } = useTranslation()

  if (!presets.length) {
    return (
      <EmptyState
        icon={Sparkles}
        title={t('No styling looks yet')}
      />
    )
  }

  return (
    <div className='columns-2 gap-4 py-4 sm:columns-3 xl:columns-4'>
      {presets.map((preset) => {
        const title = t(preset.titleKey)
        return (
          <article key={preset.id} className='inf-masonry-item inf-preset-card'>
            <FadeInImage
              src={preset.coverUrl}
              alt={title}
              width={480}
              height={640}
              className='h-auto w-full object-cover'
            />
            <div className='inf-preset-overlay'>
              <div className='inf-preset-meta'>
                <span className='inf-preset-name'>{title}</span>
              </div>
              <button
                type='button'
                onClick={() => onApply(preset)}
                className='inf-preset-use'
              >
                <Sparkles className='h-3.5 w-3.5' aria-hidden='true' />
                {t('Apply look')}
              </button>
            </div>
          </article>
        )
      })}
    </div>
  )
}
