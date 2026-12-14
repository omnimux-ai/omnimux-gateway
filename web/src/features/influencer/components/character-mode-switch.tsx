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

import { Sparkles, UserRound } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import type { ImageSubMode } from '../types'
import { SegmentedToggle, type SegmentedOption } from './segmented-toggle'

interface Props {
  value: ImageSubMode
  onChange: (value: ImageSubMode) => void
}

const MODE_COPY: Record<
  ImageSubMode,
  {
    title: string
    switchLabel: string
    preview: string
  }
> = {
  design: {
    title: 'Character builder',
    switchLabel: 'Character builder',
    preview: '/images/influencer/character-design-preview.webp',
  },
  styling: {
    title: 'Image styling',
    switchLabel: 'Image styling',
    preview: '/images/influencer/image-styling-preview.webp',
  },
}

/**
 * Mirrors MotionPanel's mode preview banner + capsule segmented toggle so
 * Character design and Image styling switch seamlessly within the image surface.
 */
export function CharacterModeSwitch({ value, onChange }: Props) {
  const { t } = useTranslation()
  const copy = MODE_COPY[value]

  const options = useMemo<SegmentedOption<ImageSubMode>[]>(
    () => [
      {
        value: 'design',
        label: t(MODE_COPY.design.switchLabel),
        icon: <UserRound className='h-3.5 w-3.5' aria-hidden='true' />,
      },
      {
        value: 'styling',
        label: t(MODE_COPY.styling.switchLabel),
        icon: <Sparkles className='h-3.5 w-3.5' aria-hidden='true' />,
      },
    ],
    [t]
  )

  return (
    <div className='inf-panel-pad inf-styling-mode-switch flex shrink-0 flex-col gap-2 pb-1'>
      <figure className='inf-mode-preview' aria-label={t(copy.title)}>
        <img
          src={copy.preview}
          alt={t(copy.title)}
          width={304}
          height={130}
          className='inf-mode-preview-image'
        />
        <figcaption className='inf-mode-preview-copy' aria-live='polite'>
          <h2 className='inf-mode-preview-title'>{t(copy.title)}</h2>
        </figcaption>
      </figure>
      <SegmentedToggle
        value={value}
        onChange={onChange}
        options={options}
        ariaLabel={t('Image mode')}
        variant='pill'
        className='inf-pill'
        block
      />
    </div>
  )
}
