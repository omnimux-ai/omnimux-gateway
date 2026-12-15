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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

export interface ToolSelectOption {
  value: string
  label: string
}

export interface ToolSelectProps {
  id?: string
  ariaLabel?: string
  value: string
  options: readonly ToolSelectOption[]
  onValueChange: (value: string) => void
  disabled?: boolean
  variant?: 'default' | 'compact'
}

/**
 * Landing-scoped adapter over `@/components/ui/select` so public tool pages
 * share Base UI trigger, chevron, keyboard, and checkmark behavior inside `.omc`.
 */
export function ToolSelect(props: ToolSelectProps) {
  const triggerClassName =
    props.variant === 'compact'
      ? 'tool-select-trigger tool-select-trigger-compact'
      : 'tool-select-trigger'

  return (
    <Select
      modal={false}
      items={props.options}
      value={props.value}
      disabled={props.disabled}
      onValueChange={(next) => {
        if (next !== null) {
          props.onValueChange(next)
        }
      }}
    >
      <SelectTrigger
        id={props.id}
        aria-label={props.ariaLabel}
        className={triggerClassName}
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent
        align='start'
        alignItemWithTrigger={false}
        sideOffset={6}
        positionerClassName='tool-select-pos'
        className='tool-select-popup'
      >
        {props.options.map((option) => (
          <SelectItem
            key={option.value}
            value={option.value}
            className='tool-select-item'
          >
            {option.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}
