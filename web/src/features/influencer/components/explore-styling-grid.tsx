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

import { useMutation } from '@tanstack/react-query'
import { Sparkles } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { EmptyState } from '@/components/empty-state'
import type { ReferenceTemplatePreset } from '@/features/reference-templates'

import { resolveStylingPreset } from '../lib/styling-presets'
import type { StylingPreset } from '../types'
import { FadeInImage } from './fade-in-image'

interface Props {
  presets: readonly ReferenceTemplatePreset[]
  onApply: (preset: StylingPreset) => void
}

export function ExploreStylingGrid(props: Props) {
  const { t } = useTranslation()
  const apply = useMutation({ mutationFn: resolveStylingPreset, retry: false })

  if (!props.presets.length) {
    return <EmptyState icon={Sparkles} title={t('No styling looks yet')} />
  }

  return (
    <div className='columns-2 gap-4 py-4 sm:columns-3 xl:columns-4'>
      {props.presets.map((preset) => {
        const title = t(preset.title)
        return (
          <article
            key={preset.id}
            className='group/preset relative isolate mb-4 break-inside-avoid overflow-hidden rounded-[var(--radius-card)] bg-[var(--inf-surface-2)] ring-1 ring-[var(--inf-line)] ring-inset'
          >
            <FadeInImage
              src={preset.cover_url}
              loading='lazy'
              alt={title}
              width={480}
              height={640}
              style={{ aspectRatio: '3 / 4' }}
              className='w-full bg-[var(--inf-surface-2)] object-cover'
            />
            <div className='absolute inset-x-0 bottom-0 flex flex-wrap items-end justify-between gap-2 bg-gradient-to-t from-black/80 via-black/40 to-transparent px-3 pt-10 pb-2.5'>
              <span className='line-clamp-2 text-xs font-medium text-white'>
                {title}
              </span>
              <button
                type='button'
                disabled={apply.isPending}
                onClick={() =>
                  apply.mutate(preset, {
                    onSuccess: props.onApply,
                    onError: () =>
                      toast.error(
                        t(
                          'Preset settings are being updated. Please try again later.'
                        )
                      ),
                  })
                }
                className='inf-abtn inline-flex shrink-0 items-center gap-1.5'
              >
                <Sparkles className='h-3.5 w-3.5' aria-hidden='true' />
                <span>{t('Apply look')}</span>
              </button>
            </div>
          </article>
        )
      })}
    </div>
  )
}
