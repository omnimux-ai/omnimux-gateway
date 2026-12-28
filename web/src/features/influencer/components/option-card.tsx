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

import { Check, ImageOff, Lock } from 'lucide-react'
import { useLayoutEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

import { CategoryGlyph, ICON_SPECS } from './category-icons'
import { getOptionLabelKey } from './option-label'

export interface OptionCardOption {
  id: string
  label_en: string
  visibleIn?: string[]
  imageUrl?: string | null
  fallbackImageUrl?: string | null
  swatch?: string | null
}

interface ThumbnailProps {
  src: string
  fallbackSrc?: string | null
  className: string
  eager?: boolean
}

function OptionCardThumbnailInner(props: ThumbnailProps) {
  const imgRef = useRef<HTMLImageElement>(null)
  const [usedFallback, setUsedFallback] = useState(false)
  const [loaded, setLoaded] = useState(false)
  const [failed, setFailed] = useState(false)

  const activeSrc =
    usedFallback && props.fallbackSrc ? props.fallbackSrc : props.src

  useLayoutEffect(() => {
    const img = imgRef.current
    if (!img || !img.complete) return
    if (img.naturalWidth > 0) {
      setLoaded(true)
      return
    }
    if (!usedFallback && props.fallbackSrc && props.fallbackSrc !== props.src) {
      setUsedFallback(true)
      setLoaded(false)
      return
    }
    setFailed(true)
  }, [activeSrc, usedFallback, props.fallbackSrc, props.src])

  if (failed) {
    return (
      <span
        className='flex h-full w-full items-center justify-center bg-[var(--inf-surface-soft)] text-[var(--inf-txt-3)]'
        aria-hidden='true'
      >
        <ImageOff className='size-4' />
      </span>
    )
  }

  return (
    <>
      {loaded ? null : (
        <Skeleton
          className='absolute inset-0 h-full w-full rounded-none'
          aria-hidden='true'
        />
      )}
      <img
        ref={imgRef}
        className={cn(
          props.className,
          'transition-opacity duration-200',
          loaded ? 'opacity-100' : 'opacity-0'
        )}
        loading={props.eager ? 'eager' : 'lazy'}
        src={activeSrc}
        alt=''
        onLoad={() => setLoaded(true)}
        onError={() => {
          if (
            !usedFallback &&
            props.fallbackSrc &&
            props.fallbackSrc !== props.src
          ) {
            setUsedFallback(true)
            setLoaded(false)
            return
          }
          setFailed(true)
        }}
      />
    </>
  )
}

export function OptionCardThumbnail(props: ThumbnailProps) {
  return (
    <OptionCardThumbnailInner
      key={`${props.src}\0${props.fallbackSrc ?? ''}`}
      src={props.src}
      fallbackSrc={props.fallbackSrc}
      className={props.className}
      eager={props.eager}
    />
  )
}

interface Props {
  categoryId?: string
  kind: 'media' | 'color' | 'text'
  option: OptionCardOption
  selected: boolean
  /** Keeps the label permanently visible on styling thumbnails & keepsake tiles. */
  alwaysLabel?: boolean
  /** The visitor picked this tile by hand, so the dice leaves it alone. */
  locked?: boolean
  /** Id of the shared hidden node that names the lock badge. */
  lockDescriptionId?: string
  /** Optional custom display label overriding option label translation. */
  labelOverride?: string
  /** Optional eager loading flag for immediately visible cards. */
  eager?: boolean
  onClick: () => void
}

export function OptionCard(props: Props) {
  const { t } = useTranslation()
  const label =
    props.labelOverride ?? t(getOptionLabelKey(props.categoryId, props.option))
  const gender = props.categoryId === 'gender'
  const tier = props.categoryId === 'tier'
  const compact = [
    'age',
    'skin_tone',
    'eye_color',
    'hair_colour',
    'makeup',
  ].includes(props.categoryId ?? '')
  const animalText =
    props.kind === 'text' &&
    ['animal_breed', 'coat_pattern'].includes(props.categoryId ?? '')
  const labeled = Boolean(props.alwaysLabel)
  const cls = `inf-opt inf-opt-${props.kind}${gender ? ' inf-opt-gender' : ''}${tier ? ' inf-opt-tier' : ''}${compact ? ' inf-opt-compact' : ''}${animalText ? ' inf-opt-animal-text' : ''}${labeled ? ' inf-opt-labeled' : ''}${props.selected ? ' sel' : ''}${props.locked ? ' inf-opt-locked' : ''}`

  let visual
  if (props.kind === 'color') {
    visual = (
      <span
        className='inf-swatch'
        style={{ background: props.option.swatch ?? 'var(--inf-surface-soft)' }}
      />
    )
  } else if (props.categoryId === 'age') {
    visual = <CategoryGlyph icon={ICON_SPECS.age} className='h-6 w-6' />
  } else if (props.kind !== 'text') {
    if (props.option.imageUrl) {
      visual = (
        <OptionCardThumbnail
          className={gender ? 'inf-gender-icon' : 'inf-thumb'}
          src={props.option.imageUrl}
          fallbackSrc={props.option.fallbackImageUrl}
          eager={props.eager}
        />
      )
    } else {
      visual = <span className='inf-thumb' />
    }
  }
  return (
    <Button
      type='button'
      variant='ghost'
      className={cls}
      onClick={props.onClick}
      aria-label={label}
      aria-pressed={props.selected}
      aria-describedby={props.locked ? props.lockDescriptionId : undefined}
      data-locked={props.locked ? 'true' : undefined}
    >
      {visual ? (
        <span className='inf-opt-visual'>
          {visual}
          {compact && props.selected && props.kind === 'color' ? (
            <span className='inf-opt-check' aria-hidden='true'>
              <Check />
            </span>
          ) : null}
          {props.locked ? (
            <span className='inf-opt-lock' aria-hidden='true'>
              <Lock />
            </span>
          ) : null}
        </span>
      ) : null}
      <span className='inf-lbl'>{label}</span>
    </Button>
  )
}
