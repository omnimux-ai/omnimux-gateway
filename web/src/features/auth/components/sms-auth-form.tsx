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
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Turnstile } from '@/components/turnstile'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { sendSmsAuthCode, verifySmsAuthLogin } from '@/features/auth/api'
import { LegalConsent } from '@/features/auth/components/legal-consent'
import {
  AUTH_PRIMARY_BUTTON_CLASS,
  AUTH_SMS_CODE_INPUT_CLASS,
  AUTH_SMS_PHONE_INPUT_CLASS,
  CN_MOBILE_REGEX,
  OTP_REGEX,
  SMS_VERIFICATION_COUNTDOWN,
} from '@/features/auth/constants'
import { useAuthRedirect } from '@/features/auth/hooks/use-auth-redirect'
import { useTurnstile } from '@/features/auth/hooks/use-turnstile'
import { useCountdown } from '@/hooks/use-countdown'
import { useStatus } from '@/hooks/use-status'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { createServerError } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

export interface SmsAuthFormProps {
  redirectTo?: string
  agreedToLegal: boolean
  onAgreedToLegalChange: (checked: boolean) => void
  requiresLegalConsent: boolean
  submitLabel?: string
  onBusyChange?: (busy: boolean) => void
  className?: string
}

export function SmsAuthForm(props: SmsAuthFormProps) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { handleLoginResult } = useAuthRedirect()
  const {
    isTurnstileEnabled,
    turnstileSiteKey,
    turnstileToken,
    setTurnstileToken,
    validateTurnstile,
  } = useTurnstile()
  const {
    secondsLeft,
    isActive: isCooldownActive,
    start: startCountdown,
  } = useCountdown({ initialSeconds: SMS_VERIFICATION_COUNTDOWN })

  const [phone, setPhone] = useState('')
  const [code, setCode] = useState('')
  const [challengeToken, setChallengeToken] = useState('')
  const [phoneError, setPhoneError] = useState('')
  const [codeError, setCodeError] = useState('')
  const [isSendingCode, setIsSendingCode] = useState(false)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [turnstileWidgetKey, setTurnstileWidgetKey] = useState(0)

  const phoneInputRef = useRef<HTMLInputElement | null>(null)
  const codeInputRef = useRef<HTMLInputElement | null>(null)
  const latestPhoneRef = useRef(phone)
  latestPhoneRef.current = phone

  const smsTurnstileRequired =
    isTurnstileEnabled &&
    Boolean(
      status?.sms_turnstile_required ?? status?.data?.sms_turnstile_required
    )
  const legalConsentErrorMessage = t('Please agree to the legal terms first')
  const sendFailedMessage = t('Failed to send verification code')
  const loginFailedMessage = t('Login failed')

  const isBusy = isSendingCode || isSubmitting
  const onBusyChange = props.onBusyChange
  useEffect(() => {
    onBusyChange?.(isBusy)
  }, [isBusy, onBusyChange])

  const resetTurnstile = () => {
    if (!smsTurnstileRequired) return
    setTurnstileToken('')
    setTurnstileWidgetKey((current) => current + 1)
  }

  const handlePhoneChange = (raw: string) => {
    const cleaned = raw.replaceAll(/\D/g, '').slice(0, 11)
    setPhone(cleaned)
    if (cleaned !== phone) {
      setChallengeToken('')
    }
    if (phoneError) {
      setPhoneError('')
    }
  }

  const handleCodeChange = (raw: string) => {
    const cleaned = raw.replaceAll(/\D/g, '').slice(0, 6)
    setCode(cleaned)
    if (codeError) {
      setCodeError('')
    }
  }

  const handleSendCode = async () => {
    if (isSendingCode || isCooldownActive) return
    if (props.requiresLegalConsent && !props.agreedToLegal) {
      toast.error(legalConsentErrorMessage)
      return
    }
    if (!CN_MOBILE_REGEX.test(phone)) {
      setPhoneError(t('Please enter a valid 11-digit phone number'))
      phoneInputRef.current?.focus()
      return
    }
    if (smsTurnstileRequired && !validateTurnstile()) {
      return
    }

    const requestedPhone = phone
    const submittedTurnstileToken = smsTurnstileRequired ? turnstileToken : ''
    resetTurnstile()
    setPhoneError('')
    setIsSendingCode(true)
    try {
      const res = await sendSmsAuthCode({
        phone: requestedPhone,
        intent: 'login',
        client_type: 'web',
        turnstile_token: submittedTurnstileToken,
      })
      if (latestPhoneRef.current !== requestedPhone) {
        return
      }
      if (res?.success && res.data?.challenge_token) {
        setChallengeToken(res.data.challenge_token)
        const cooldown =
          typeof res.data.cooldown === 'number' && res.data.cooldown > 0
            ? res.data.cooldown
            : SMS_VERIFICATION_COUNTDOWN
        startCountdown(cooldown)
        toast.success(t('Verification code sent'))
        codeInputRef.current?.focus()
      } else {
        handleServerError(createServerError(res, sendFailedMessage))
      }
    } catch (error: unknown) {
      handleServerError(AuthOperationError.from(error, sendFailedMessage))
    } finally {
      setIsSendingCode(false)
    }
  }

  const handleSubmit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    if (isSubmitting) return
    if (props.requiresLegalConsent && !props.agreedToLegal) {
      toast.error(legalConsentErrorMessage)
      return
    }

    let valid = true
    if (!CN_MOBILE_REGEX.test(phone)) {
      setPhoneError(t('Please enter a valid 11-digit phone number'))
      valid = false
    }
    if (!OTP_REGEX.test(code)) {
      setCodeError(t('Please enter a 6-digit verification code'))
      valid = false
    }
    if (!valid) return

    if (!challengeToken) {
      toast.error(t('Please request a verification code first'))
      return
    }

    setIsSubmitting(true)
    try {
      const res = await verifySmsAuthLogin({
        phone,
        challenge_token: challengeToken,
        code,
        client_type: 'web',
      })
      if (res?.success) {
        if (await handleLoginResult(res.data, props.redirectTo)) {
          toast.success(t('Signed in'))
        }
      } else {
        handleServerError(createServerError(res, loginFailedMessage))
      }
    } catch (error: unknown) {
      handleServerError(AuthOperationError.from(error, loginFailedMessage))
    } finally {
      setIsSubmitting(false)
    }
  }

  let sendCodeContent: React.ReactNode = t('Get code')
  if (isSendingCode) {
    sendCodeContent = <Loader2 className='size-4 animate-spin' />
  } else if (isCooldownActive) {
    sendCodeContent = `${secondsLeft}s`
  }

  return (
    <form
      onSubmit={handleSubmit}
      className={cn('grid gap-4', props.className)}
      noValidate
    >
      <div className='grid gap-2'>
        <Label htmlFor='sms-phone'>{t('Phone number')}</Label>
        <div className='relative flex items-center'>
          <span
            aria-hidden='true'
            className='text-foreground border-border pointer-events-none absolute start-0 top-3 bottom-3 inline-flex w-[60px] items-center justify-center border-e text-sm font-medium'
          >
            +86
          </span>
          <Input
            ref={phoneInputRef}
            id='sms-phone'
            name='phone'
            type='tel'
            inputMode='numeric'
            maxLength={11}
            autoComplete='tel-national'
            enterKeyHint='next'
            placeholder={t('Enter 11-digit phone number')}
            className={AUTH_SMS_PHONE_INPUT_CLASS}
            value={phone}
            disabled={isSendingCode}
            onChange={(event) => handlePhoneChange(event.target.value)}
            aria-invalid={Boolean(phoneError)}
            aria-describedby={phoneError ? 'sms-phone-error' : undefined}
          />
        </div>
        {phoneError ? (
          <p
            id='sms-phone-error'
            className='text-destructive text-xs font-medium'
          >
            {phoneError}
          </p>
        ) : null}
      </div>

      <div className='grid gap-2'>
        <Label htmlFor='sms-code'>{t('Verification code')}</Label>
        <div className='relative flex items-center'>
          <Input
            ref={codeInputRef}
            id='sms-code'
            name='code'
            type='text'
            inputMode='numeric'
            maxLength={6}
            autoComplete='one-time-code'
            enterKeyHint='done'
            placeholder={t('Enter 6-digit verification code')}
            className={AUTH_SMS_CODE_INPUT_CLASS}
            value={code}
            onChange={(event) => handleCodeChange(event.target.value)}
            aria-invalid={Boolean(codeError)}
            aria-describedby={codeError ? 'sms-code-error' : undefined}
          />
          <button
            type='button'
            onClick={handleSendCode}
            disabled={isSendingCode || isCooldownActive}
            className='text-foreground hover:bg-muted disabled:text-muted-foreground focus-visible:outline-ring absolute end-1.5 inline-flex h-9 min-w-[84px] items-center justify-end rounded-(--radius-chip) px-2.5 text-sm font-medium whitespace-nowrap tabular-nums transition-colors focus-visible:outline-2 disabled:cursor-not-allowed disabled:hover:bg-transparent'
          >
            {sendCodeContent}
          </button>
        </div>
        {codeError ? (
          <p
            id='sms-code-error'
            className='text-destructive text-xs font-medium'
          >
            {codeError}
          </p>
        ) : null}
      </div>

      {smsTurnstileRequired ? (
        <div>
          <Turnstile
            key={turnstileWidgetKey}
            siteKey={turnstileSiteKey}
            theme='dark'
            onVerify={setTurnstileToken}
            onExpire={() => setTurnstileToken('')}
          />
        </div>
      ) : null}

      <LegalConsent
        status={status}
        checked={props.agreedToLegal}
        onCheckedChange={props.onAgreedToLegalChange}
      />

      <Button
        type='submit'
        className={AUTH_PRIMARY_BUTTON_CLASS}
        disabled={isSubmitting}
      >
        {isSubmitting ? <Loader2 className='size-4 animate-spin' /> : null}
        {props.submitLabel ?? t('Sign in or sign up')}
      </Button>
    </form>
  )
}
