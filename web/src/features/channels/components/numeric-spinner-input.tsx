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
import { Minus, Plus } from 'lucide-react'
import { useContext, useState, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

import { ChannelRowActionsLayoutContext } from './channel-row-actions-context'

interface NumericSpinnerInputProps {
  value: number | null | undefined
  onChange: (value: number) => void
  onCommit?: () => void
  min?: number
  max?: number
  step?: number
  disabled?: boolean
  className?: string
  label: string
}

export function NumericSpinnerInput({
  value,
  onChange,
  onCommit,
  min = 0,
  max,
  step = 1,
  disabled = false,
  className,
  label,
}: NumericSpinnerInputProps) {
  const { t } = useTranslation()
  const isCard = useContext(ChannelRowActionsLayoutContext) === 'card'
  const [localValue, setLocalValue] = useState(String(value ?? 0))
  const [editing, setEditing] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const [restoreFocus, setRestoreFocus] = useState(false)

  useEffect(() => {
    if (!editing) {
      // eslint-disable-next-line react-hooks/set-state-in-effect
      setLocalValue(String(value ?? 0))
    }
  }, [value, editing])

  const clamp = (v: number) => {
    let result = v
    if (min !== undefined) result = Math.max(min, result)
    if (max !== undefined) result = Math.min(max, result)
    return result
  }

  const handleIncrement = (e: React.MouseEvent) => {
    e.stopPropagation()
    if (disabled) return
    const next = clamp((Number(localValue) || 0) + step)
    setLocalValue(String(next))
    onChange(next)
  }

  const handleDecrement = (e: React.MouseEvent) => {
    e.stopPropagation()
    if (disabled) return
    const next = clamp((Number(localValue) || 0) - step)
    setLocalValue(String(next))
    onChange(next)
  }

  const handleStartEdit = () => {
    if (disabled) return
    setRestoreFocus(false)
    setEditing(true)
    requestAnimationFrame(() => inputRef.current?.select())
  }

  const handleInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const raw = e.target.value
    if (raw === '' || raw === '-') {
      setLocalValue(raw)
      return
    }
    if (!/^-?\d+$/.test(raw)) return
    setLocalValue(raw)
  }

  const commitValue = () => {
    setEditing(false)
    const num = Number(localValue)
    if (Number.isNaN(num) || localValue === '' || localValue === '-') {
      setLocalValue(String(value ?? 0))
      return
    }
    const clamped = clamp(num)
    setLocalValue(String(clamped))
    if (clamped !== (value ?? 0)) {
      onChange(clamped)
    }
  }

  const handleControlBlur = (e: React.FocusEvent<HTMLDivElement>) => {
    if (
      e.relatedTarget instanceof Node &&
      e.currentTarget.contains(e.relatedTarget)
    ) {
      return
    }
    onCommit?.()
  }

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      // Blurring routes Enter through the same focusout path as clicking
      // away (input onBlur -> commitValue, container onBlur -> onCommit),
      // so commit and onCommit each fire exactly once.
      inputRef.current?.blur()
    } else if (e.key === 'Escape') {
      setEditing(false)
      setLocalValue(String(value ?? 0))
    } else {
      return
    }
    // Restore on mount so a batch dialog can remember the initiating button.
    setRestoreFocus(true)
  }

  const atMin = min !== undefined && Number(localValue) <= min
  const atMax = max !== undefined && Number(localValue) >= max

  const stepButtonClass = cn(
    'text-muted-foreground/0 group-hover/spinner:text-muted-foreground group-focus-within/spinner:text-muted-foreground focus-visible:ring-ring flex shrink-0 items-center justify-center transition-colors focus-visible:outline-none focus-visible:ring-2 max-sm:text-muted-foreground max-sm:disabled:opacity-30',
    isCard ? 'size-(--step-size)' : 'h-7 w-6 max-sm:h-11 max-sm:w-11'
  )
  const cardValueSize = 'h-(--step-size) w-[3.25rem] shrink-0'

  return (
    <div className={cn('inline-flex items-center', className)}>
      <div
        role='group'
        aria-label={label}
        onBlur={handleControlBlur}
        className={cn(
          'group/spinner border-input inline-flex items-center gap-0 rounded-md border transition-colors',
          isCard
            ? '[--step-size:2.25rem] max-sm:[--step-size:2.75rem]'
            : 'h-7 max-sm:h-auto',
          !disabled && 'hover:bg-muted/60',
          editing && 'bg-muted/60 ring-primary/30 ring-1'
        )}
      >
        <button
          type='button'
          aria-label={t('Decrement')}
          onClick={handleDecrement}
          disabled={disabled || atMin}
          className={cn(
            stepButtonClass,
            'rounded-s-md',
            !disabled &&
              !atMin &&
              'group-hover/spinner:hover:text-foreground group-hover/spinner:hover:bg-muted',
            (disabled || atMin) && 'group-hover/spinner:opacity-30'
          )}
        >
          <Minus className='size-3' aria-hidden='true' />
        </button>

        {editing ? (
          <input
            ref={inputRef}
            type='text'
            aria-label={label}
            value={localValue}
            onChange={handleInputChange}
            onBlur={commitValue}
            onKeyDown={handleKeyDown}
            className={cn(
              'bg-transparent text-center font-mono text-sm outline-none max-sm:text-base',
              isCard ? cardValueSize : 'h-7 w-10 max-sm:h-11 max-sm:w-11'
            )}
            autoFocus
          />
        ) : (
          <button
            autoFocus={restoreFocus}
            type='button'
            aria-label={`${label} ${localValue}`}
            onClick={handleStartEdit}
            disabled={disabled}
            title={localValue}
            className={cn(
              'focus-visible:ring-ring cursor-text truncate text-center font-mono text-sm tabular-nums focus-visible:outline-none focus-visible:ring-2',
              isCard
                ? cardValueSize
                : 'h-7 min-w-8 max-w-16 px-1 max-sm:h-11 max-sm:min-w-11',
              isCard && localValue.length === 6 && 'text-[14px]',
              isCard && localValue.length > 6 && 'text-[12px]',
              disabled && 'cursor-default opacity-50'
            )}
          >
            {localValue}
          </button>
        )}

        <button
          type='button'
          aria-label={t('Increment')}
          onClick={handleIncrement}
          disabled={disabled || atMax}
          className={cn(
            stepButtonClass,
            'rounded-e-md',
            !disabled &&
              !atMax &&
              'group-hover/spinner:hover:text-foreground group-hover/spinner:hover:bg-muted',
            (disabled || atMax) && 'group-hover/spinner:opacity-30'
          )}
        >
          <Plus className='size-3' aria-hidden='true' />
        </button>
      </div>
    </div>
  )
}
