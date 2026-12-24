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
import { cleanup, fireEvent, render, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'

import {
  InputOTP,
  InputOTPGroup,
  InputOTPSlot,
  normalizeOtpValue,
} from '../input-otp'

const SLOTS = [0, 1, 2, 3, 4, 5] as const

function ControlledOtp(props: {
  inputMode?: 'numeric' | 'text'
  sanitizeMode?: 'numeric' | 'alphanumeric' | 'none'
  autoComplete?: string
  onComplete?: (value: string) => void
}) {
  const [value, setValue] = useState('')
  return (
    <InputOTP
      aria-label='Verification code'
      maxLength={6}
      value={value}
      onChange={setValue}
      onComplete={props.onComplete}
      inputMode={props.inputMode ?? 'numeric'}
      sanitizeMode={props.sanitizeMode}
      autoComplete={props.autoComplete ?? 'one-time-code'}
    >
      <InputOTPGroup>
        {SLOTS.map((index) => (
          <InputOTPSlot key={index} index={index} />
        ))}
      </InputOTPGroup>
    </InputOTP>
  )
}

function getSlotElements(container: HTMLElement): HTMLElement[] {
  return Array.from(container.querySelectorAll('[data-slot="input-otp-slot"]'))
}

describe('InputOTP', () => {
  afterEach(() => {
    cleanup()
    vi.restoreAllMocks()
    Reflect.deleteProperty(window, 'OTPCredential')
  })

  it('fills slots sequentially, updates active slot, supports backspace, and fires onComplete once at maxLength', async () => {
    const user = userEvent.setup()
    const onComplete = vi.fn()
    const { container } = render(<ControlledOtp onComplete={onComplete} />)
    const input = container.querySelector(
      'input[data-slot="input-otp"]'
    ) as HTMLInputElement

    await user.click(input)
    await user.type(input, '482910')
    expect(input).toHaveValue('482910')
    expect(onComplete).toHaveBeenCalledTimes(1)
    expect(onComplete).toHaveBeenCalledWith('482910')
    expect(getSlotElements(container).map((el) => el.textContent)).toEqual([
      '4',
      '8',
      '2',
      '9',
      '1',
      '0',
    ])
    expect(getSlotElements(container)[5]).toHaveAttribute('data-active', 'true')

    await user.keyboard('{Backspace}')
    expect(input).toHaveValue('48291')
    expect(getSlotElements(container)[5]).toHaveAttribute('data-active', 'true')
    await user.type(input, '7')
    expect(input).toHaveValue('482917')
    expect(onComplete).toHaveBeenCalledTimes(2)
    expect(onComplete).toHaveBeenLastCalledWith('482917')
  })

  it('strips iOS Pinyin U+2006 separator during IME composition without leaving blank slots', () => {
    const { container } = render(
      <ControlledOtp inputMode='text' sanitizeMode='alphanumeric' />
    )
    const input = container.querySelector(
      'input[data-slot="input-otp"]'
    ) as HTMLInputElement

    fireEvent.compositionStart(input, { target: { value: 'c70e' } })
    fireEvent.change(input, { target: { value: 'c70e\u2006e' } })
    fireEvent.compositionEnd(input, { target: { value: 'c70e\u2006e' } })

    expect(input).toHaveValue('c70ee')
    expect(getSlotElements(container).map((el) => el.textContent)).toEqual([
      'c',
      '7',
      '0',
      'e',
      'e',
      '',
    ])
  })

  it('strips letters and U+2006 in numeric mode', () => {
    expect(normalizeOtpValue('c70e\u2006e482910', 6, 'numeric')).toBe('482910')
  })

  it.each([
    ['482 910', '482910'],
    ['482-910', '482910'],
    ['【OmniMux】验证码 482 910，10分钟内有效', '482910'],
    ['您的验证码在10分钟内有效：482 910', '482910'],
  ])('extracts 6-digit code from pasted text %s', (pasted, expected) => {
    const { container } = render(<ControlledOtp />)
    const input = container.querySelector(
      'input[data-slot="input-otp"]'
    ) as HTMLInputElement

    fireEvent.paste(input, {
      clipboardData: { getData: () => pasted },
    })

    expect(input).toHaveValue(expected)
    expect(getSlotElements(container).map((el) => el.textContent)).toEqual(
      expected.split('')
    )
  })

  it('autofills via Android WebOTP API and aborts pending listener on unmount', async () => {
    let capturedSignal: AbortSignal | undefined
    const getSpy = vi.fn(
      (options: CredentialRequestOptions) =>
        new Promise<Credential | null>((resolve) => {
          capturedSignal = options.signal
          queueMicrotask(() => {
            resolve({
              id: 'sms',
              type: 'otp',
              code: '482 910',
            } as unknown as Credential)
          })
        })
    )
    Object.defineProperty(window, 'OTPCredential', {
      configurable: true,
      value: function OTPCredential() {},
    })
    const originalCredentials = navigator.credentials
    Object.defineProperty(navigator, 'credentials', {
      configurable: true,
      value: { get: getSpy },
    })

    try {
      const { container, unmount } = render(<ControlledOtp />)
      const input = container.querySelector(
        'input[data-slot="input-otp"]'
      ) as HTMLInputElement

      await waitFor(() => {
        expect(input).toHaveValue('482910')
      })
      expect(getSpy).toHaveBeenCalledTimes(1)
      expect(capturedSignal?.aborted).toBe(true)

      unmount()
    } finally {
      Object.defineProperty(navigator, 'credentials', {
        configurable: true,
        value: originalCredentials,
      })
    }
  })

  it('aborts an unresolved WebOTP request on unmount without errors', () => {
    let capturedSignal: AbortSignal | undefined
    const getSpy = vi.fn(
      (options: CredentialRequestOptions) =>
        new Promise<Credential | null>(() => {
          capturedSignal = options.signal
        })
    )
    Object.defineProperty(window, 'OTPCredential', {
      configurable: true,
      value: function OTPCredential() {},
    })
    const originalCredentials = navigator.credentials
    Object.defineProperty(navigator, 'credentials', {
      configurable: true,
      value: { get: getSpy },
    })

    try {
      const { unmount } = render(<ControlledOtp />)
      expect(capturedSignal?.aborted).toBe(false)
      unmount()
      expect(capturedSignal?.aborted).toBe(true)
    } finally {
      Object.defineProperty(navigator, 'credentials', {
        configurable: true,
        value: originalCredentials,
      })
    }
  })

  it('does not leak timers when unmounted immediately after focus and typing', async () => {
    const user = userEvent.setup()
    const { container, unmount } = render(<ControlledOtp />)
    const input = container.querySelector(
      'input[data-slot="input-otp"]'
    ) as HTMLInputElement

    await user.click(input)
    await user.type(input, '12')
    expect(() => unmount()).not.toThrow()
  })
})
