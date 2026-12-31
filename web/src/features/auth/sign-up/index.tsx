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
import { Link, useSearch } from '@tanstack/react-router'
import { ShieldCheck, Terminal } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { login, register } from '@/features/auth/api'
import { useAuthRedirect } from '@/features/auth/hooks/use-auth-redirect'
import { useEmailVerification } from '@/features/auth/hooks/use-email-verification'
import { useTurnstile } from '@/features/auth/hooks/use-turnstile'
import { resolveWebAuthCapabilities } from '@/features/auth/lib/auth-mode'
import {
  isCliLoginRedirect,
  isOAuthConsentRedirect,
  sanitizeAuthRedirect,
} from '@/features/auth/lib/auth-redirect'
import { getAffiliateCode } from '@/features/auth/lib/storage'
import { useStatus } from '@/hooks/use-status'
import { handleServerError } from '@/lib/handle-server-error'
import { AuthOperationError } from '@/lib/secure-verification'
import { createServerError } from '@/lib/server-error-message'

import { AuthLayout } from '../auth-layout'
import { TermsFooter } from '../components/terms-footer'
import { SignUpForm, type SignUpCredentials } from './components/sign-up-form'
import { VerificationStep } from './components/verification-step'

type SignUpStep = 'credentials' | 'verification'

export function SignUp() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { redirect } = useSearch({ from: '/(auth)/sign-up' })
  // Only a same-origin destination survives into sign-in, OTP or the landing.
  const redirectTo =
    sanitizeAuthRedirect(redirect, window.location.origin) ?? undefined
  const [step, setStep] = useState<SignUpStep>('credentials')
  const [credentials, setCredentials] = useState<SignUpCredentials | null>(null)
  const [isRegistering, setIsRegistering] = useState(false)
  const [turnstileWidgetKey, setTurnstileWidgetKey] = useState(0)

  const {
    isTurnstileEnabled,
    turnstileSiteKey,
    turnstileToken,
    setTurnstileToken,
    validateTurnstile,
  } = useTurnstile()

  const { redirectToLogin, handleLoginResult } = useAuthRedirect()

  const {
    isSending: isSendingCode,
    secondsLeft,
    isActive: isResendCooldownActive,
    sendCode,
  } = useEmailVerification({
    turnstileToken,
    validateTurnstile,
  })

  const passwordLoginEncryptionEnabled = Boolean(
    status?.password_login_encryption_enabled ??
    status?.data?.password_login_encryption_enabled
  )

  const resetTurnstile = () => {
    if (!isTurnstileEnabled) return
    setTurnstileToken('')
    setTurnstileWidgetKey((current) => current + 1)
  }

  const handleSendVerificationCode = async (email: string) => {
    if (isSendingCode) return false
    if (!email) {
      return sendCode(email)
    }
    if (!validateTurnstile()) {
      return false
    }
    const submittedTurnstileToken = turnstileToken
    resetTurnstile()
    return sendCode(email, submittedTurnstileToken)
  }

  const handleRequireVerification = (newCredentials: SignUpCredentials) => {
    setCredentials(newCredentials)
    setStep('verification')
  }

  const handleConfirmVerification = async (verificationCode: string) => {
    if (!credentials) return
    if (!validateTurnstile()) return

    const submittedTurnstileToken = turnstileToken
    setIsRegistering(true)
    try {
      const res = await register({
        username: credentials.username,
        password: credentials.password,
        email: credentials.email,
        verification_code: verificationCode,
        aff_code: getAffiliateCode(),
        turnstile: '',
      })

      if (res?.success) {
        resetTurnstile()
        try {
          const loginRes = await login({
            username: credentials.email || credentials.username,
            password: credentials.password,
            turnstile: submittedTurnstileToken,
            ...(passwordLoginEncryptionEnabled
              ? { passwordEncryptionEnabled: true }
              : {}),
          })
          if (loginRes?.success) {
            toast.success(t('Signed in'))
            await handleLoginResult(loginRes.data, redirectTo)
            return
          }
        } catch {
          // Fallback to manual login redirect if auto-login encounters unexpected issues
        }
        toast.success(t('Account created! Please sign in'))
        redirectToLogin(redirectTo)
      } else {
        handleServerError(createServerError(res, t('Failed to create account')))
      }
    } catch (error) {
      handleServerError(
        AuthOperationError.from(error, t('Failed to create account'))
      )
    } finally {
      setIsRegistering(false)
    }
  }

  const handleBackToCredentials = () => {
    resetTurnstile()
    setStep('credentials')
  }

  const showCliContext = isCliLoginRedirect(redirectTo)
  const showOAuthContext = isOAuthConsentRedirect(redirectTo)
  const { passwordRegisterEnabled, smsAuthEnabled, isUnifiedPasswordlessMode } =
    resolveWebAuthCapabilities(status)
  const showUnifiedHeading =
    isUnifiedPasswordlessMode || (!passwordRegisterEnabled && smsAuthEnabled)

  return (
    <AuthLayout>
      <div className='w-full space-y-5'>
        {step === 'credentials' ? (
          <>
            <div className='space-y-3'>
              {showCliContext && (
                <div className='border-border/80 bg-card text-foreground/80 inline-flex items-center gap-2 rounded-full border px-3 py-1 text-xs font-medium'>
                  <Terminal className='size-3.5 shrink-0' aria-hidden='true' />
                  <span>{t('Sign up to continue CLI authorization')}</span>
                </div>
              )}
              {showOAuthContext && (
                <div className='border-border/80 bg-card text-foreground/80 inline-flex items-center gap-2 rounded-full border px-3 py-1 text-xs font-medium'>
                  <ShieldCheck
                    className='size-3.5 shrink-0'
                    aria-hidden='true'
                  />
                  <span>{t('Sign up to authorize client access')}</span>
                </div>
              )}
              <h1 className='text-2xl font-semibold tracking-tight'>
                {showUnifiedHeading
                  ? t('Sign in or sign up')
                  : t('Create account')}
              </h1>
            </div>

            <SignUpForm
              initialValues={{
                email: credentials?.email,
                password: credentials?.password,
              }}
              turnstileToken={turnstileToken}
              turnstileSiteKey={turnstileSiteKey}
              isTurnstileEnabled={isTurnstileEnabled}
              turnstileWidgetKey={turnstileWidgetKey}
              setTurnstileToken={setTurnstileToken}
              validateTurnstile={validateTurnstile}
              onResetTurnstile={resetTurnstile}
              onRequireVerification={handleRequireVerification}
              onSendVerificationCode={handleSendVerificationCode}
              isSendingCode={isSendingCode}
              redirectTo={redirectTo}
            />

            {!isUnifiedPasswordlessMode ? (
              <div className='text-muted-foreground flex min-h-11 items-center justify-center gap-1 text-sm'>
                <span>{t('Already have an account?')}</span>
                <Link
                  to='/sign-in'
                  search={{ redirect: redirectTo }}
                  replace={showCliContext}
                  className='text-foreground inline-flex min-h-11 items-center px-1.5 font-semibold underline underline-offset-4'
                >
                  {t('Sign in')}
                </Link>
              </div>
            ) : null}
          </>
        ) : (
          <VerificationStep
            email={credentials?.email || ''}
            isSubmitting={isRegistering}
            secondsLeft={isResendCooldownActive ? secondsLeft : 0}
            isSendingCode={isSendingCode}
            isTurnstileEnabled={isTurnstileEnabled}
            turnstileSiteKey={turnstileSiteKey}
            turnstileToken={turnstileToken}
            turnstileWidgetKey={turnstileWidgetKey}
            setTurnstileToken={setTurnstileToken}
            onConfirm={handleConfirmVerification}
            onResendCode={() =>
              handleSendVerificationCode(credentials?.email || '')
            }
            onBack={handleBackToCredentials}
          />
        )}

        {!status?.legal_consent_required && (
          <TermsFooter
            variant='sign-up'
            status={status}
            className='text-center'
          />
        )}
      </div>
    </AuthLayout>
  )
}
