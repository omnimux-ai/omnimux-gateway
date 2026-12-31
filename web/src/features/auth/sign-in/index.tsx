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
import { useSearch, Link } from '@tanstack/react-router'
import { ShieldCheck, Terminal } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { resolveWebAuthCapabilities } from '@/features/auth/lib/auth-mode'
import {
  isCliLoginRedirect,
  isOAuthConsentRedirect,
  sanitizeAuthRedirect,
} from '@/features/auth/lib/auth-redirect'
import { useStatus } from '@/hooks/use-status'

import { AuthLayout } from '../auth-layout'
import { TermsFooter } from '../components/terms-footer'
import { UserAuthForm } from './components/user-auth-form'

export function SignIn() {
  const { t } = useTranslation()
  const { redirect } = useSearch({ from: '/(auth)/sign-in' })
  const { status } = useStatus()
  // Switching to sign-up keeps only a same-origin destination.
  const keptRedirect =
    sanitizeAuthRedirect(redirect, window.location.origin) ?? undefined
  const showCliContext = isCliLoginRedirect(keptRedirect)
  const showOAuthContext = isOAuthConsentRedirect(keptRedirect)
  const { passwordLoginEnabled, smsAuthEnabled, isUnifiedPasswordlessMode } =
    resolveWebAuthCapabilities(status)
  const showUnifiedHeading =
    isUnifiedPasswordlessMode || (!passwordLoginEnabled && smsAuthEnabled)
  const canSignUp =
    !isUnifiedPasswordlessMode &&
    !status?.self_use_mode_enabled &&
    status?.register_enabled !== false

  return (
    <AuthLayout>
      <div className='w-full space-y-5'>
        <div className='space-y-3'>
          {showCliContext && (
            <div className='border-border/80 bg-card text-foreground/80 inline-flex items-center gap-2 rounded-full border px-3 py-1 text-xs font-medium'>
              <Terminal className='size-3.5 shrink-0' aria-hidden='true' />
              <span>{t('Sign in to continue CLI authorization')}</span>
            </div>
          )}
          {showOAuthContext && (
            <div className='border-border/80 bg-card text-foreground/80 inline-flex items-center gap-2 rounded-full border px-3 py-1 text-xs font-medium'>
              <ShieldCheck className='size-3.5 shrink-0' aria-hidden='true' />
              <span>{t('Sign in to authorize client access')}</span>
            </div>
          )}
          <h1 className='text-2xl font-semibold tracking-tight'>
            {showUnifiedHeading ? t('Sign in or sign up') : t('Sign in')}
          </h1>
        </div>

        <UserAuthForm redirectTo={redirect} />

        {canSignUp && (
          <div className='text-muted-foreground flex min-h-11 items-center justify-center gap-1 text-sm'>
            <span>{t("Don't have an account?")}</span>
            <Link
              to='/sign-up'
              search={{ redirect: keptRedirect }}
              replace={showCliContext}
              className='text-foreground inline-flex min-h-11 items-center px-1.5 font-semibold underline underline-offset-4'
            >
              {t('Sign up')}
            </Link>
          </div>
        )}

        {!status?.legal_consent_required && (
          <TermsFooter
            variant='sign-in'
            status={status}
            className='text-center'
          />
        )}
      </div>
    </AuthLayout>
  )
}
