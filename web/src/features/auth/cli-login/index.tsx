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
import { useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useSearch } from '@tanstack/react-router'
import { isAxiosError } from 'axios'
import {
  ArrowLeftRight,
  Check,
  ChevronDown,
  ChevronUp,
  Loader2,
  ShieldAlert,
  Terminal,
  X,
} from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { logout } from '@/features/auth/api'
import {
  AUTH_INPUT_CLASS,
  AUTH_PRIMARY_BUTTON_CLASS,
  AUTH_SECONDARY_BUTTON_CLASS,
} from '@/features/auth/constants'
import { formatBackupCode } from '@/features/auth/lib/validation'
import {
  SecureVerificationDialog,
  useSecureVerification,
} from '@/features/auth/secure-verification'
import { clearAuthenticatedClientState } from '@/lib/auth-session'
import { handleServerError } from '@/lib/handle-server-error'
import { api } from '@/lib/http-client'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { AuthLayout } from '../auth-layout'

type DeviceGrantResponse = {
  success: boolean
  message?: string
  data?: {
    verification_scope: 'cli.device.approve'
    verification_context: {
      device_flow_id: number
      user_code: string
      client_name?: string
      scopes: string[]
      expires_at: number
    }
  }
}

type DeviceActionResponse = {
  success: boolean
  message?: string
  data?: { approved?: boolean; denied?: boolean; user_id?: number }
}

const CLI_AUTH_AUTO_CLOSE_DELAY_MS = 800
const CLI_AUTH_CLOSE_FALLBACK_DELAY_MS = 300

function DeviceCodeField(props: {
  userCode: string
  isEditing: boolean
  codeReady: boolean
  disabled?: boolean
  showDoneWhenEmpty?: boolean
  onChange: (value: string) => void
  onEditingChange: (editing: boolean) => void
}) {
  const { t } = useTranslation()
  const showDoneButton = props.showDoneWhenEmpty || props.userCode.length > 0

  return (
    <div className='bg-muted/60 flex items-center justify-between gap-2 rounded-(--radius-chip) py-1.5 ps-4 pe-2'>
      {props.isEditing ? (
        <>
          <Input
            id='user-code'
            aria-label={t('Device code')}
            value={props.userCode}
            disabled={props.disabled}
            onChange={(e) => props.onChange(formatBackupCode(e.target.value))}
            placeholder='XXXX-XXXX'
            maxLength={9}
            autoComplete='one-time-code'
            autoCapitalize='characters'
            spellCheck={false}
            className='h-11 border-0 bg-transparent px-0 font-mono text-xl font-semibold tracking-[0.14em] tabular-nums shadow-none focus-visible:ring-0'
          />
          {showDoneButton && (
            <Button
              type='button'
              variant='ghost'
              disabled={props.disabled || !props.codeReady}
              onClick={() => props.onEditingChange(false)}
              className='h-11 min-w-11 px-3 text-xs'
            >
              {t('Done')}
            </Button>
          )}
        </>
      ) : (
        <>
          <span
            data-testid='cli-device-code'
            className='font-mono text-xl font-semibold tracking-[0.14em] tabular-nums'
          >
            {props.userCode}
          </span>
          <Button
            type='button'
            variant='ghost'
            disabled={props.disabled}
            onClick={() => props.onEditingChange(true)}
            className='text-muted-foreground hover:text-foreground h-11 min-w-11 px-3 text-xs'
          >
            {t('Edit')}
          </Button>
        </>
      )}
    </div>
  )
}

export function CliLogin() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const search = useSearch({ from: '/cli/login' })
  const user = useAuthStore((s) => s.auth.user)
  const sessionId = useAuthStore((s) => s.auth.session?.sid)
  const prefilledCode =
    typeof search.user_code === 'string'
      ? formatBackupCode(search.user_code)
      : ''
  const hasCompletePrefill =
    prefilledCode.replaceAll(/[^A-Za-z0-9]/g, '').length === 8
  const [userCode, setUserCode] = useState(prefilledCode)
  const [isEditingCode, setIsEditingCode] = useState(!hasCompletePrefill)
  const [scopesOpen, setScopesOpen] = useState(false)
  const [status, setStatus] = useState<'idle' | 'approved' | 'denied'>('idle')
  const [closeState, setCloseState] = useState<'closing' | 'manual'>('closing')
  const [submitting, setSubmitting] = useState(false)
  const [switchingAccount, setSwitchingAccount] = useState(false)
  const [grant, setGrant] = useState<DeviceGrantResponse['data'] | null>(null)
  const currentOperation = useRef<AbortController | null>(null)
  const switchingAccountRef = useRef(false)
  const mountedRef = useRef(true)
  const verification = useSecureVerification()
  const cancelVerification = verification.cancel

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  useEffect(() => {
    setUserCode(prefilledCode)
    setIsEditingCode(!hasCompletePrefill)
    setScopesOpen(false)
  }, [prefilledCode, hasCompletePrefill])

  useEffect(
    () => () => {
      const current = currentOperation.current
      currentOperation.current = null
      current?.abort()
      cancelVerification()
      setSubmitting(false)
      setStatus('idle')
    },
    [cancelVerification, user?.id, sessionId, userCode, search.user_code]
  )

  const normalizedUserCode = userCode.replaceAll(/[^A-Za-z0-9]/g, '')
  useEffect(() => {
    if (!user || normalizedUserCode.length !== 8 || status !== 'idle') {
      setGrant(null)
      return
    }
    const controller = new AbortController()
    void api
      .post<DeviceGrantResponse>(
        '/api/user/device/code',
        { user_code: normalizedUserCode },
        { skipBusinessError: true, signal: controller.signal }
      )
      .then((response) => {
        const data = response.data
        if (
          data.success &&
          data.data?.verification_scope === 'cli.device.approve'
        ) {
          setGrant(data.data)
          return
        }
        setGrant(null)
      })
      .catch(() => {
        if (!controller.signal.aborted) setGrant(null)
      })
    return () => controller.abort()
  }, [normalizedUserCode, status, user])

  useEffect(() => {
    if (status !== 'approved') {
      setCloseState('closing')
      return
    }
    setCloseState('closing')
    let fallbackTimer: number | undefined
    const closeTimer = window.setTimeout(() => {
      try {
        window.close()
      } catch {
        setCloseState('manual')
        return
      }
      if (window.closed) return
      fallbackTimer = window.setTimeout(() => {
        if (!window.closed) {
          setCloseState('manual')
        }
      }, CLI_AUTH_CLOSE_FALLBACK_DELAY_MS)
    }, CLI_AUTH_AUTO_CLOSE_DELAY_MS)

    return () => {
      window.clearTimeout(closeTimer)
      if (fallbackTimer !== undefined) {
        window.clearTimeout(fallbackTimer)
      }
    }
  }, [status])

  const trimmedCode = userCode.trim()
  const cliRedirectTarget = trimmedCode
    ? `/cli/login?user_code=${encodeURIComponent(trimmedCode)}`
    : '/cli/login'

  const redirectToSignIn = () => {
    void navigate({
      to: '/sign-in',
      search: { redirect: cliRedirectTarget },
      replace: true,
    })
  }

  const handleSwitchAccount = async () => {
    if (switchingAccountRef.current || currentOperation.current || submitting) {
      return
    }
    switchingAccountRef.current = true
    setSwitchingAccount(true)
    try {
      const response = await logout()
      if (!mountedRef.current) return
      if (!response.success) {
        handleServerError(response, t('Failed to sign out session'))
        return
      }
      clearAuthenticatedClientState(queryClient)
      void navigate({
        to: '/sign-in',
        search: { redirect: cliRedirectTarget },
        replace: true,
      })
    } catch (error: unknown) {
      if (mountedRef.current) {
        handleServerError(error, t('Failed to sign out session'))
      }
    } finally {
      switchingAccountRef.current = false
      if (mountedRef.current) {
        setSwitchingAccount(false)
      }
    }
  }

  const runAction = async (action: 'approve' | 'deny') => {
    if (currentOperation.current || switchingAccountRef.current) return
    if (!user) {
      redirectToSignIn()
      return
    }
    const code = userCode.trim()
    if (!code) {
      toast.error(t('Enter the code shown in your terminal'))
      return
    }
    const controller = new AbortController()
    const approvingUserId = user.id
    const approvingSessionId = sessionId
    currentOperation.current = controller
    setSubmitting(true)
    try {
      let proof = null
      if (action === 'approve') {
        let metadata =
          grant?.verification_context.user_code === normalizedUserCode
            ? grant
            : null
        if (!metadata) {
          const response = await api.post<DeviceGrantResponse>(
            '/api/user/device/code',
            { user_code: code },
            { skipBusinessError: true, signal: controller.signal }
          )
          metadata =
            response.data.success &&
            response.data.data?.verification_scope === 'cli.device.approve'
              ? response.data.data
              : null
          if (!metadata) {
            toast.error(
              getServerErrorMessage(response.data, t('Invalid or expired code'))
            )
            return
          }
        }
        const liveAuth = useAuthStore.getState().auth
        if (
          currentOperation.current !== controller ||
          liveAuth.user?.id !== approvingUserId ||
          liveAuth.session?.sid !== approvingSessionId
        ) {
          return
        }
        proof = await verification.requestVerification({
          scope: metadata.verification_scope,
          context: metadata.verification_context,
        })
      }
      const currentAuth = useAuthStore.getState().auth
      if (
        currentOperation.current !== controller ||
        (action === 'approve' && !proof) ||
        currentAuth.user?.id !== approvingUserId ||
        currentAuth.session?.sid !== approvingSessionId
      ) {
        return
      }
      const res = await api.post<DeviceActionResponse>(
        `/api/user/device/${action}`,
        { user_code: code },
        {
          skipBusinessError: true,
          signal: controller.signal,
          ...(proof && {
            headers: { 'X-Security-Proof': proof.proof_token },
            singleUseAuthorization: true,
          }),
        }
      )
      if (currentOperation.current !== controller) return
      if (!res.data?.success) {
        toast.error(
          getServerErrorMessage(res.data, t('Invalid or expired code'))
        )
        return
      }
      setStatus(action === 'approve' ? 'approved' : 'denied')
      if (action === 'deny') {
        toast.success(t('CLI authorization denied'))
      }
    } catch (error: unknown) {
      if (currentOperation.current !== controller) return
      const serverPayload =
        isAxiosError(error) && error.response?.data
          ? error.response.data
          : undefined
      const payloadCode =
        serverPayload &&
        typeof serverPayload === 'object' &&
        'code' in serverPayload
          ? (serverPayload as { code?: unknown }).code
          : undefined
      if (
        isAxiosError(error) &&
        error.response?.status === 403 &&
        payloadCode === 'AUTH_INSUFFICIENT_PRIVILEGE'
      ) {
        handleServerError(error, t('Invalid or expired code'), {
          title: t('Admin privileges are required for this action.'),
        })
      } else {
        handleServerError(error, t('Invalid or expired code'), {
          title: serverPayload
            ? getServerErrorMessage(serverPayload, t('Invalid or expired code'))
            : t('Invalid or expired code'),
        })
      }
    } finally {
      if (currentOperation.current === controller) {
        currentOperation.current = null
        setSubmitting(false)
      }
    }
  }

  const requestClientName =
    grant?.verification_context.client_name?.trim() || 'OmniMux CLI'
  const requestedScopes = grant?.verification_context.scopes ?? []
  const accountLabel =
    user?.email?.trim() || user?.display_name?.trim() || user?.username || ''
  const codeReady = normalizedUserCode.length === 8
  const isManualFlow = !prefilledCode && isEditingCode

  const disclosureBody = (
    <>
      <div className='flex items-center justify-between gap-2 text-sm'>
        <span className='flex min-w-0 items-center gap-2 font-semibold'>
          <Terminal className='size-4 shrink-0' aria-hidden='true' />
          <span className='truncate'>{requestClientName}</span>
        </span>
        {accountLabel && (
          <span className='text-muted-foreground max-w-40 truncate text-xs'>
            {accountLabel}
          </span>
        )}
      </div>

      {!isManualFlow && (
        <DeviceCodeField
          userCode={userCode}
          isEditing={isEditingCode}
          codeReady={codeReady}
          disabled={submitting || switchingAccount}
          showDoneWhenEmpty
          onChange={setUserCode}
          onEditingChange={setIsEditingCode}
        />
      )}

      <div className='bg-border/60 h-px' />

      <div className='space-y-2 text-sm'>
        <div className='flex items-start gap-2'>
          <Check
            className='text-success mt-0.5 size-4 shrink-0'
            aria-hidden='true'
          />
          <span>{t('Generate and read creations (uses account credits)')}</span>
        </div>
        <div className='flex items-start gap-2'>
          <Check
            className='text-success mt-0.5 size-4 shrink-0'
            aria-hidden='true'
          />
          <span>
            {t(
              'Manage API keys and files for 30 days (replaces prior CLI token)'
            )}
          </span>
        </div>
      </div>

      {requestedScopes.length > 0 && (
        <>
          <button
            type='button'
            aria-expanded={scopesOpen}
            onClick={() => setScopesOpen((prev) => !prev)}
            className='text-muted-foreground hover:text-foreground flex min-h-11 w-full items-center justify-between px-1 text-xs font-medium transition-colors'
          >
            <span>
              {t('View {{count}} permissions', {
                count: requestedScopes.length,
              })}
            </span>
            {scopesOpen ? (
              <ChevronUp className='size-4' aria-hidden='true' />
            ) : (
              <ChevronDown className='size-4' aria-hidden='true' />
            )}
          </button>

          {scopesOpen && (
            <div className='flex flex-wrap gap-1.5 pt-1'>
              {requestedScopes.map((scope) => (
                <span
                  key={scope}
                  className='bg-muted/60 text-muted-foreground rounded-(--radius-chip) px-2 py-1 font-mono text-xs'
                >
                  {scope}
                </span>
              ))}
            </div>
          )}
        </>
      )}
    </>
  )

  let statusContent
  if (status === 'approved') {
    statusContent = (
      <div className='border-border/80 bg-card space-y-4 rounded-(--radius-card) border p-6 text-center'>
        <div className='bg-success/15 text-success mx-auto flex size-12 items-center justify-center rounded-full'>
          <Check className='size-6' aria-hidden='true' />
        </div>
        <div className='space-y-2'>
          <h2 className='text-xl font-semibold'>{t('CLI authorized')}</h2>
          <p
            role='status'
            aria-live='polite'
            className='text-muted-foreground text-sm'
          >
            {closeState === 'closing'
              ? t('Closing this page...')
              : t(
                  'Could not close automatically. Close this page and return to your terminal.'
                )}
          </p>
        </div>
        {closeState === 'manual' && (
          <Button
            variant='outline'
            className={AUTH_SECONDARY_BUTTON_CLASS}
            render={<Link to='/dashboard' />}
          >
            {t('Go to dashboard')}
          </Button>
        )}
      </div>
    )
  } else if (status === 'denied') {
    statusContent = (
      <div className='border-border/80 bg-card space-y-4 rounded-(--radius-card) border p-6 text-center'>
        <div className='bg-muted text-muted-foreground mx-auto flex size-12 items-center justify-center rounded-full'>
          <X className='size-6' aria-hidden='true' />
        </div>
        <div className='space-y-2'>
          <h2 className='text-xl font-semibold'>{t('Authorization denied')}</h2>
          <p className='text-muted-foreground text-sm'>
            {t('No credentials were issued to the CLI.')}
          </p>
        </div>
        <Button
          type='button'
          variant='outline'
          className={AUTH_SECONDARY_BUTTON_CLASS}
          onClick={() => {
            setUserCode('')
            setGrant(null)
            setStatus('idle')
            setIsEditingCode(true)
          }}
        >
          {t('Enter another code')}
        </Button>
      </div>
    )
  } else if (!user) {
    statusContent = (
      <div className='space-y-4'>
        <div className='border-border/80 bg-card space-y-3 rounded-(--radius-card) border p-4'>
          <div className='flex items-center justify-between gap-2 text-sm'>
            <span className='flex items-center gap-2 font-semibold'>
              <Terminal className='size-4 shrink-0' aria-hidden='true' />
              <span>OmniMux CLI</span>
            </span>
            <span className='text-muted-foreground text-xs'>
              {t('Sign in required')}
            </span>
          </div>

          <DeviceCodeField
            userCode={userCode}
            isEditing={isEditingCode}
            codeReady={codeReady}
            onChange={setUserCode}
            onEditingChange={setIsEditingCode}
          />
        </div>

        <p className='text-warning flex items-center gap-2 px-1 text-xs'>
          <ShieldAlert className='size-4 shrink-0' aria-hidden='true' />
          <span>{t('Sign in first, then confirm the terminal code')}</span>
        </p>

        <Button
          type='button'
          className={AUTH_PRIMARY_BUTTON_CLASS}
          onClick={redirectToSignIn}
        >
          {t('Sign in to continue')}
        </Button>

        <div className='text-muted-foreground flex min-h-11 items-center justify-center gap-1 text-sm'>
          <span>{t("Don't have an account?")}</span>
          <Link
            to='/sign-up'
            search={{ redirect: cliRedirectTarget }}
            replace
            className='text-foreground inline-flex min-h-11 items-center px-1.5 font-semibold underline underline-offset-4'
          >
            {t('Sign up and authorize')}
          </Link>
        </div>
      </div>
    )
  } else {
    let signedInCard
    if (!isManualFlow || grant) {
      signedInCard = (
        <div className='border-border/80 bg-card space-y-3 rounded-(--radius-card) border p-4'>
          {disclosureBody}
        </div>
      )
    } else {
      signedInCard = (
        <div className='border-border/80 bg-card text-muted-foreground flex items-center gap-2 rounded-(--radius-card) border px-4 py-3 text-sm'>
          <Terminal className='size-4 shrink-0' aria-hidden='true' />
          <span>{t('Enter the 8-character code shown in your terminal')}</span>
        </div>
      )
    }

    statusContent = (
      <div className='space-y-4'>
        {isManualFlow && (
          <div className='space-y-2'>
            <Label htmlFor='user-code'>{t('Device code')}</Label>
            <Input
              id='user-code'
              value={userCode}
              disabled={submitting || switchingAccount}
              onChange={(e) => setUserCode(formatBackupCode(e.target.value))}
              placeholder='XXXX-XXXX'
              maxLength={9}
              autoComplete='one-time-code'
              autoCapitalize='characters'
              spellCheck={false}
              className={cn(
                AUTH_INPUT_CLASS,
                'text-center font-mono text-xl font-semibold tracking-[0.16em] tabular-nums'
              )}
            />
          </div>
        )}

        {signedInCard}

        <p className='text-warning flex items-center gap-2 px-1 text-xs'>
          <ShieldAlert className='size-4 shrink-0' aria-hidden='true' />
          <span>{t('Only confirm if you started this in your terminal')}</span>
        </p>

        <div className='flex flex-col gap-3'>
          <Button
            type='button'
            className={AUTH_PRIMARY_BUTTON_CLASS}
            disabled={submitting || switchingAccount || !codeReady}
            onClick={() => void runAction('approve')}
          >
            {t('Authorize CLI')}
          </Button>
          <Button
            type='button'
            variant='outline'
            className={AUTH_SECONDARY_BUTTON_CLASS}
            disabled={submitting || switchingAccount || !codeReady}
            onClick={() => void runAction('deny')}
          >
            {t('Deny')}
          </Button>
          <div className='flex justify-center'>
            <Button
              type='button'
              variant='ghost'
              disabled={submitting || switchingAccount}
              onClick={() => void handleSwitchAccount()}
              className='text-muted-foreground hover:text-foreground h-11 gap-2 rounded-full px-4 text-sm font-medium'
            >
              {switchingAccount ? (
                <Loader2 className='size-4 animate-spin' aria-hidden='true' />
              ) : (
                <ArrowLeftRight className='size-4' aria-hidden='true' />
              )}
              <span>
                {switchingAccount
                  ? t('Switching account...')
                  : t('Switch account')}
              </span>
            </Button>
          </div>
        </div>
      </div>
    )
  }

  return (
    <AuthLayout>
      <div className='w-full space-y-5'>
        <h1 className='text-2xl font-semibold tracking-tight'>
          {t('Authorize CLI sign-in')}
        </h1>

        {statusContent}
        <SecureVerificationDialog {...verification.dialogProps} />
      </div>
    </AuthLayout>
  )
}
