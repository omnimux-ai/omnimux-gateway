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
import { Loader2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'

import { Turnstile } from '@/components/turnstile'
import { Button } from '@/components/ui/button'
import {
  InputOTP,
  InputOTPGroup,
  InputOTPSlot,
} from '@/components/ui/input-otp'
import { AUTH_PRIMARY_BUTTON_CLASS } from '@/features/auth/constants'

const OTP_SLOT_INDEXES = [0, 1, 2, 3, 4, 5] as const

export interface VerificationStepProps {
  email: string
  isSubmitting: boolean
  secondsLeft: number
  isSendingCode: boolean
  isTurnstileEnabled?: boolean
  turnstileSiteKey?: string
  turnstileToken?: string
  turnstileWidgetKey?: number
  setTurnstileToken?: (token: string) => void
  onConfirm: (code: string) => Promise<void>
  onResendCode: () => Promise<boolean>
  onBack: () => void
}

export function VerificationStep(props: VerificationStepProps) {
  const { t } = useTranslation()
  const [code, setCode] = useState('')
  const turnstileReady =
    !props.isTurnstileEnabled || Boolean(props.turnstileToken)
  const turnstilePendingTitle = !turnstileReady
    ? t('Please wait a moment, human check is initializing...')
    : undefined

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (code.length !== 6 || props.isSubmitting || !turnstileReady) return
    await props.onConfirm(code)
  }

  const handleResend = async () => {
    if (
      props.isSubmitting ||
      props.isSendingCode ||
      props.secondsLeft > 0 ||
      !turnstileReady
    ) {
      return
    }
    const sent = await props.onResendCode()
    if (sent) {
      setCode('')
    }
  }

  const renderResendContent = () => {
    if (props.isSendingCode) {
      return (
        <span className='inline-flex items-center gap-1.5'>
          <Loader2 className='h-3.5 w-3.5 animate-spin' />
          {t('Sending...')}
        </span>
      )
    }
    if (props.secondsLeft > 0) {
      return t('Resend ({{seconds}}s)', { seconds: props.secondsLeft })
    }
    return t('Resend code')
  }

  return (
    <div className='w-full space-y-5'>
      <div className='space-y-2'>
        <h1 className='text-2xl font-semibold tracking-tight'>
          {t('Enter verification code')}
        </h1>
        <p className='text-muted-foreground text-sm'>
          {t('Sent to')}{' '}
          <span className='text-foreground font-semibold break-all'>
            {props.email}
          </span>
        </p>
      </div>

      <form onSubmit={handleSubmit} className='space-y-5'>
        <InputOTP
          aria-label={t('Verification code')}
          name='one-time-code'
          maxLength={6}
          value={code}
          onChange={setCode}
          inputMode='numeric'
          pattern='[0-9]*'
          autoCapitalize='none'
          autoCorrect='off'
          autoComplete='one-time-code'
          enterKeyHint='done'
          autoFocus
          containerClassName='w-full'
        >
          <InputOTPGroup className='grid w-full grid-cols-6 gap-2'>
            {OTP_SLOT_INDEXES.map((slot) => (
              <InputOTPSlot
                key={slot}
                index={slot}
                className='border-border/80 bg-card h-13 w-full rounded-(--radius-chip)! border font-mono text-xl font-semibold shadow-none first:rounded-(--radius-chip) last:rounded-(--radius-chip)'
              />
            ))}
          </InputOTPGroup>
        </InputOTP>

        {props.isTurnstileEnabled && props.turnstileSiteKey && (
          <div>
            <Turnstile
              key={props.turnstileWidgetKey}
              siteKey={props.turnstileSiteKey}
              theme='dark'
              onVerify={(token) => props.setTurnstileToken?.(token)}
              onExpire={() => props.setTurnstileToken?.('')}
            />
          </div>
        )}

        <Button
          type='submit'
          className={AUTH_PRIMARY_BUTTON_CLASS}
          disabled={props.isSubmitting || code.length !== 6 || !turnstileReady}
          title={turnstilePendingTitle}
        >
          {props.isSubmitting ? (
            <Loader2 className='h-4 w-4 animate-spin' />
          ) : null}
          {t('Complete sign-up')}
        </Button>

        <div className='text-muted-foreground flex items-center justify-between text-sm'>
          <button
            type='button'
            onClick={props.onBack}
            className='hover:text-foreground inline-flex min-h-11 cursor-pointer items-center px-1 underline underline-offset-4 transition-colors'
            disabled={props.isSubmitting}
          >
            {t('Change email')}
          </button>

          <button
            type='button'
            onClick={handleResend}
            disabled={
              props.isSubmitting ||
              props.isSendingCode ||
              props.secondsLeft > 0 ||
              !turnstileReady
            }
            title={props.secondsLeft === 0 ? turnstilePendingTitle : undefined}
            className='hover:text-foreground inline-flex min-h-11 cursor-pointer items-center px-1 transition-colors disabled:cursor-not-allowed disabled:opacity-50'
          >
            {renderResendContent()}
          </button>
        </div>
      </form>
    </div>
  )
}
