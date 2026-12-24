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
import { MinusSignIcon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import * as React from 'react'

import { cn } from '@/lib/utils'

export type OTPSanitizeMode = 'numeric' | 'alphanumeric' | 'none'

interface OTPInputSlotState {
  char: string | null
  hasFakeCaret: boolean
  isActive: boolean
}

interface OTPInputContextValue {
  slots: OTPInputSlotState[]
  isFocused: boolean
}

const OTPInputContext = React.createContext<OTPInputContextValue>({
  slots: [],
  isFocused: false,
})

const OTP_INVISIBLE_RE = /[\u2006\u200B-\u200D\uFEFF]+/g
const OTP_SEPARATOR_RE = /[\u2006\u200B-\u200D\uFEFF\u00A0\s\-\u2013\u2014]+/g

function resolveSanitizeMode(
  sanitizeMode: OTPSanitizeMode | undefined,
  inputMode: React.HTMLAttributes<HTMLInputElement>['inputMode'],
  pattern: string | undefined
): OTPSanitizeMode {
  if (sanitizeMode) return sanitizeMode
  if (
    inputMode === 'numeric' ||
    inputMode === 'decimal' ||
    pattern === '[0-9]*' ||
    pattern === '^\\d+$'
  ) {
    return 'numeric'
  }
  return 'alphanumeric'
}

export function normalizeOtpValue(
  raw: string,
  maxLength: number,
  mode: OTPSanitizeMode
): string {
  if (maxLength <= 0) return ''
  if (mode === 'none') {
    return raw.slice(0, maxLength)
  }

  if (mode === 'numeric') {
    const visible = raw.replaceAll(OTP_INVISIBLE_RE, '')
    if (/^\d+$/.test(visible)) {
      return visible.slice(0, maxLength)
    }

    // 1. Exact contiguous N-digit token (e.g. "26-12-24 验证码 482910" or "c70e\u2006e482910").
    const contiguousMatch = visible.match(
      new RegExp(`(?:^|\\D)(\\d{${maxLength}})(?!\\d)`)
    )
    if (contiguousMatch?.[1]) {
      return contiguousMatch[1]
    }

    // 2. Two-half grouped N-digit token (e.g. "482 910", "482-910", "2026 482 910",
    //    "26-12-24 验证码 482 910") without matching 3-part dashed dates/IDs.
    if (maxLength >= 4 && maxLength % 2 === 0) {
      const half = maxLength / 2
      const groupedMatch = visible.match(
        new RegExp(
          `(?:^|[^\\d\\-\\u2013\\u2014])(\\d{${half}})[\\u00A0\\s\\-\\u2013\\u2014]+(\\d{${half}})(?![\\d\\-\\u2013\\u2014])`
        )
      )
      if (groupedMatch?.[1] && groupedMatch[2]) {
        return `${groupedMatch[1]}${groupedMatch[2]}`
      }
    }

    // 3. Space-separated single digits (e.g. "4 8 2 9 1 0").
    if (maxLength >= 2) {
      const spacedMatch = visible.match(
        new RegExp(
          `(?:^|[^\\d\\-\\u2013\\u2014])((?:\\d[\\u00A0\\s]+){${maxLength - 1}}\\d)(?![\\d\\-\\u2013\\u2014])`
        )
      )
      if (spacedMatch?.[1]) {
        return spacedMatch[1].replaceAll(/\D+/g, '')
      }
    }

    return visible.replaceAll(/\D+/g, '').slice(0, maxLength)
  }

  return raw
    .replaceAll(OTP_SEPARATOR_RE, '')
    .replaceAll(/[^a-zA-Z0-9]+/g, '')
    .slice(0, maxLength)
}

interface OTPCredentialResult extends Credential {
  code?: string
}

interface OTPCredentialRequestOptions extends CredentialRequestOptions {
  otp: { transport: ['sms'] }
}

export interface InputOTPProps extends Omit<
  React.InputHTMLAttributes<HTMLInputElement>,
  'value' | 'defaultValue' | 'onChange' | 'maxLength'
> {
  maxLength: number
  value?: string
  defaultValue?: string
  onChange?: (value: string) => void
  onComplete?: (value: string) => void
  containerClassName?: string
  sanitizeMode?: OTPSanitizeMode
  pasteTransformer?: (pasted: string) => string
}

const InputOTP = React.forwardRef<HTMLInputElement, InputOTPProps>(
  function InputOTP(
    {
      className,
      containerClassName,
      children,
      maxLength,
      value,
      defaultValue,
      onChange,
      onComplete,
      sanitizeMode,
      pasteTransformer,
      autoFocus,
      autoComplete = 'one-time-code',
      inputMode = 'numeric',
      pattern,
      disabled,
      onFocus,
      onBlur,
      onPaste,
      onSelect,
      onClick,
      onKeyUp,
      onCompositionStart,
      onCompositionEnd,
      ...rest
    },
    forwardedRef
  ) {
    const mode = resolveSanitizeMode(sanitizeMode, inputMode, pattern)
    const isControlled = value !== undefined
    const [uncontrolledValue, setUncontrolledValue] = React.useState(() =>
      normalizeOtpValue(defaultValue ?? '', maxLength, mode)
    )
    const [composingRaw, setComposingRaw] = React.useState<string | null>(null)
    const [isFocused, setIsFocused] = React.useState(false)
    const [caretIndex, setCaretIndex] = React.useState<number | null>(null)

    const inputRef = React.useRef<HTMLInputElement | null>(null)
    const isComposingRef = React.useRef(false)
    const currentValue = isControlled
      ? normalizeOtpValue(value, maxLength, mode)
      : uncontrolledValue
    const prevValueRef = React.useRef(currentValue)
    const lastCompletedRef = React.useRef(
      currentValue.length === maxLength ? currentValue : ''
    )
    const onCompleteRef = React.useRef(onComplete)
    const onChangeRef = React.useRef(onChange)

    React.useEffect(() => {
      onCompleteRef.current = onComplete
    }, [onComplete])

    React.useEffect(() => {
      onChangeRef.current = onChange
    }, [onChange])

    React.useEffect(() => {
      prevValueRef.current = currentValue
      if (currentValue.length < maxLength) {
        lastCompletedRef.current = ''
      }
    }, [currentValue, maxLength])

    const setMergedRef = React.useCallback(
      (node: HTMLInputElement | null) => {
        inputRef.current = node
        if (typeof forwardedRef === 'function') {
          forwardedRef(node)
        } else if (forwardedRef) {
          forwardedRef.current = node
        }
      },
      [forwardedRef]
    )

    const commitValue = React.useCallback(
      (nextValue: string, options?: { suppressComplete?: boolean }) => {
        const previousValue = prevValueRef.current
        if (nextValue !== previousValue) {
          prevValueRef.current = nextValue
          if (!isControlled) {
            setUncontrolledValue(nextValue)
          }
          onChangeRef.current?.(nextValue)
        }
        if (nextValue.length < maxLength) {
          lastCompletedRef.current = ''
          return
        }
        if (
          !options?.suppressComplete &&
          nextValue.length === maxLength &&
          nextValue !== lastCompletedRef.current
        ) {
          lastCompletedRef.current = nextValue
          onCompleteRef.current?.(nextValue)
        }
      },
      [isControlled, maxLength]
    )

    const syncCaretFromInput = (target: HTMLInputElement) => {
      if (isComposingRef.current) return
      if (target.selectionStart !== null) {
        setCaretIndex(target.selectionStart)
      }
    }

    // Use preventScroll focus instead of native DOM autoFocus to avoid mobile
    // viewport jumping when the soft keyboard opens.
    React.useEffect(() => {
      if (autoFocus && !disabled) {
        inputRef.current?.focus({ preventScroll: true })
      }
    }, [autoFocus, disabled])

    // Android Chrome WebOTP support for one-tap SMS code extraction.
    const isComplete = currentValue.length >= maxLength
    React.useEffect(() => {
      if (disabled || autoComplete !== 'one-time-code' || isComplete) return
      if (
        typeof window === 'undefined' ||
        !('OTPCredential' in window) ||
        typeof navigator === 'undefined' ||
        typeof navigator.credentials?.get !== 'function'
      ) {
        return
      }

      const controller = new AbortController()
      const requestOptions: OTPCredentialRequestOptions = {
        otp: { transport: ['sms'] },
        signal: controller.signal,
      }
      navigator.credentials
        .get(requestOptions)
        .then((credential) => {
          if (controller.signal.aborted || !credential) return
          const code = (credential as OTPCredentialResult).code
          if (!code) return
          const normalized = normalizeOtpValue(code, maxLength, mode)
          if (normalized) {
            isComposingRef.current = false
            setComposingRaw(null)
            commitValue(normalized)
            setCaretIndex(normalized.length)
          }
        })
        .catch(() => {
          // Ignore AbortError and browsers rejecting WebOTP without user action.
        })

      return () => {
        controller.abort()
      }
    }, [autoComplete, commitValue, disabled, isComplete, maxLength, mode])

    const handleChange = (event: React.ChangeEvent<HTMLInputElement>) => {
      const raw = event.currentTarget.value
      const nativeEvent = event.nativeEvent as InputEvent | undefined
      const composing =
        isComposingRef.current || Boolean(nativeEvent?.isComposing)
      const normalized = normalizeOtpValue(raw, maxLength, mode)

      if (composing) {
        // Keep the active IME buffer intact while exposing sanitized characters.
        setComposingRaw(raw)
        commitValue(normalized, { suppressComplete: true })
        return
      }

      const changed = normalized !== prevValueRef.current
      setComposingRaw(null)
      commitValue(normalized)
      if (changed) {
        if (event.currentTarget.selectionStart !== null) {
          setCaretIndex(event.currentTarget.selectionStart)
        } else {
          setCaretIndex(normalized.length)
        }
      }
    }

    const handleCompositionStart = (
      event: React.CompositionEvent<HTMLInputElement>
    ) => {
      isComposingRef.current = true
      setComposingRaw(event.currentTarget.value)
      onCompositionStart?.(event)
    }

    const handleCompositionEnd = (
      event: React.CompositionEvent<HTMLInputElement>
    ) => {
      isComposingRef.current = false
      setComposingRaw(null)
      const normalized = normalizeOtpValue(
        event.currentTarget.value,
        maxLength,
        mode
      )
      commitValue(normalized)
      setCaretIndex(normalized.length)
      onCompositionEnd?.(event)
    }

    const handlePaste = (event: React.ClipboardEvent<HTMLInputElement>) => {
      const rawClipboard = event.clipboardData?.getData('text') ?? ''
      if (rawClipboard) {
        event.preventDefault()
        const transformed = pasteTransformer
          ? pasteTransformer(rawClipboard)
          : rawClipboard
        const extracted = normalizeOtpValue(transformed, maxLength, mode)
        const baseText = composingRaw ?? currentValue
        const start = event.currentTarget.selectionStart ?? baseText.length
        const end = event.currentTarget.selectionEnd ?? baseText.length
        const replacesAll =
          extracted.length === maxLength ||
          currentValue.length === 0 ||
          (start === 0 && end === baseText.length)

        const nextValue = replacesAll
          ? extracted
          : normalizeOtpValue(
              baseText.slice(0, start) + transformed + baseText.slice(end),
              maxLength,
              mode
            )

        isComposingRef.current = false
        setComposingRaw(null)
        commitValue(nextValue)
        setCaretIndex(nextValue.length)
      }
      onPaste?.(event)
    }

    const handleFocus = (event: React.FocusEvent<HTMLInputElement>) => {
      setIsFocused(true)
      syncCaretFromInput(event.currentTarget)
      onFocus?.(event)
    }

    const handleBlur = (event: React.FocusEvent<HTMLInputElement>) => {
      const wasComposing = isComposingRef.current || composingRaw !== null
      isComposingRef.current = false
      setIsFocused(false)
      setComposingRaw(null)
      setCaretIndex(null)
      if (wasComposing) {
        commitValue(
          normalizeOtpValue(event.currentTarget.value, maxLength, mode)
        )
      }
      onBlur?.(event)
    }

    const handleSelect = (event: React.SyntheticEvent<HTMLInputElement>) => {
      syncCaretFromInput(event.currentTarget)
      onSelect?.(event)
    }

    const handleClick = (event: React.MouseEvent<HTMLInputElement>) => {
      syncCaretFromInput(event.currentTarget)
      onClick?.(event)
    }

    const handleKeyUp = (event: React.KeyboardEvent<HTMLInputElement>) => {
      syncCaretFromInput(event.currentTarget)
      onKeyUp?.(event)
    }

    const contextValue = React.useMemo<OTPInputContextValue>(() => {
      const maxSlotIndex = Math.max(maxLength - 1, 0)
      const clampedEnd = Math.min(currentValue.length, maxSlotIndex)
      const activeIndex =
        caretIndex !== null
          ? Math.min(Math.max(caretIndex, 0), clampedEnd)
          : clampedEnd
      const slots: OTPInputSlotState[] = Array.from(
        { length: maxLength },
        (_, index) => {
          const char = currentValue[index] ?? null
          const isActive = isFocused && index === activeIndex
          return {
            char,
            isActive,
            hasFakeCaret: isActive && char === null,
          }
        }
      )
      return { slots, isFocused }
    }, [caretIndex, currentValue, isFocused, maxLength])

    return (
      <OTPInputContext.Provider value={contextValue}>
        <div
          data-slot='input-otp-container'
          className={cn(
            'cn-input-otp relative flex items-center has-disabled:opacity-50',
            containerClassName
          )}
        >
          <input
            ref={setMergedRef}
            data-slot='input-otp'
            type='text'
            autoComplete={autoComplete}
            inputMode={inputMode}
            pattern={pattern}
            spellCheck={false}
            disabled={disabled}
            value={composingRaw ?? currentValue}
            onChange={handleChange}
            onCompositionStart={handleCompositionStart}
            onCompositionEnd={handleCompositionEnd}
            onPaste={handlePaste}
            onFocus={handleFocus}
            onBlur={handleBlur}
            onSelect={handleSelect}
            onClick={handleClick}
            onKeyUp={handleKeyUp}
            className={cn(
              'absolute inset-0 z-10 h-full w-full cursor-text border-0 bg-transparent p-0 text-base tracking-normal text-transparent caret-transparent opacity-100 shadow-none outline-none selection:bg-transparent selection:text-transparent [-webkit-text-fill-color:transparent] autofill:bg-transparent autofill:[-webkit-text-fill-color:transparent] disabled:cursor-not-allowed',
              className
            )}
            {...rest}
          />
          {children}
        </div>
      </OTPInputContext.Provider>
    )
  }
)

function InputOTPGroup({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot='input-otp-group'
      aria-hidden='true'
      className={cn(
        'has-aria-invalid:border-destructive has-aria-invalid:ring-destructive/20 dark:has-aria-invalid:ring-destructive/40 pointer-events-none flex items-center rounded-lg has-aria-invalid:ring-3',
        className
      )}
      {...props}
    />
  )
}

function InputOTPSlot({
  index,
  className,
  ...props
}: React.ComponentProps<'div'> & {
  index: number
}) {
  const inputOTPContext = React.useContext(OTPInputContext)
  const { char, hasFakeCaret, isActive } = inputOTPContext.slots[index] ?? {}

  return (
    <div
      data-slot='input-otp-slot'
      data-active={isActive}
      className={cn(
        'border-input aria-invalid:border-destructive data-[active=true]:border-ring data-[active=true]:ring-ring/50 data-[active=true]:aria-invalid:border-destructive data-[active=true]:aria-invalid:ring-destructive/20 dark:bg-input/30 dark:data-[active=true]:aria-invalid:ring-destructive/40 relative flex size-8 items-center justify-center border-y border-r text-sm transition-[border-color,box-shadow] outline-none first:rounded-l-lg first:border-l last:rounded-r-lg data-[active=true]:z-10 data-[active=true]:ring-3',
        className
      )}
      {...props}
    >
      {char}
      {hasFakeCaret && (
        <div className='pointer-events-none absolute inset-0 flex items-center justify-center'>
          <div className='animate-caret-blink bg-foreground h-4 w-px duration-1000' />
        </div>
      )}
    </div>
  )
}

function InputOTPSeparator({ ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot='input-otp-separator'
      className="flex items-center [&_svg:not([class*='size-'])]:size-4"
      role='separator'
      {...props}
    >
      <HugeiconsIcon icon={MinusSignIcon} strokeWidth={2} />
    </div>
  )
}

export { InputOTP, InputOTPGroup, InputOTPSlot, InputOTPSeparator }
