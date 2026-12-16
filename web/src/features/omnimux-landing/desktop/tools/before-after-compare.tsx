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
import { useState, type CSSProperties, type ReactNode } from 'react'

export interface BeforeAfterCompareProps {
  beforeLabel: string
  afterLabel: string
  sliderAriaLabel: string
  beforeSrc?: string
  afterSrc?: string
  beforeAlt?: string
  afterAlt?: string
  beforeNode?: ReactNode
  afterNode?: ReactNode
  initialSplit?: number
  aspectRatio?: '4:3' | '3:4'
}

/** Interactive drag-slider stage comparing input reference vs generated output. */
export function BeforeAfterCompare(props: BeforeAfterCompareProps) {
  const [split, setSplit] = useState(props.initialSplit ?? 52)
  const stageStyle = { '--split': `${split}%` } as CSSProperties
  const wrapClass =
    props.aspectRatio === '3:4'
      ? 'tool-compare-wrap tool-compare-wrap-portrait'
      : 'tool-compare-wrap'

  return (
    <div className={wrapClass}>
      <div className='tool-compare-legend'>
        <span>{props.beforeLabel}</span>
        <span>{props.afterLabel}</span>
      </div>
      <div className='tool-compare-stage' style={stageStyle}>
        <div className='tool-compare-layer'>
          {props.beforeSrc ? (
            <img
              src={props.beforeSrc}
              alt={props.beforeAlt ?? props.beforeLabel}
              draggable={false}
              decoding='async'
            />
          ) : (
            props.beforeNode
          )}
        </div>
        <div className='tool-compare-layer tool-compare-after'>
          {props.afterSrc ? (
            <img
              src={props.afterSrc}
              alt={props.afterAlt ?? props.afterLabel}
              draggable={false}
              decoding='async'
            />
          ) : (
            props.afterNode
          )}
        </div>
        <div className='tool-compare-divider' aria-hidden='true' />
        <div className='tool-compare-knob' aria-hidden='true'>
          <svg
            width='16'
            height='16'
            viewBox='0 0 24 24'
            fill='none'
            stroke='currentColor'
            strokeWidth='2'
            strokeLinecap='round'
            strokeLinejoin='round'
          >
            <path d='m9 18-6-6 6-6' />
            <path d='m15 6 6 6-6 6' />
          </svg>
        </div>
        <input
          type='range'
          min={5}
          max={95}
          value={split}
          aria-label={props.sliderAriaLabel}
          className='tool-compare-range'
          onChange={(event) => setSplit(Number(event.target.value))}
        />
      </div>
    </div>
  )
}
