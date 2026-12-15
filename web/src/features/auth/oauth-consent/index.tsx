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
import { Link, useNavigate, useSearch } from '@tanstack/react-router'
import { AlertCircle, ShieldCheck } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  AUTH_PRIMARY_BUTTON_CLASS,
  AUTH_SECONDARY_BUTTON_CLASS,
} from '@/features/auth/constants'
import { useAuthStore } from '@/stores/auth-store'

import { AuthLayout } from '../auth-layout'
import {
  getOAuthConsentView,
  OAuthConsentApiError,
  submitOAuthConsentDecision,
  type OAuthConsentView,
} from './api'
import {
  creditsInputToQuota,
  formatCreditsCount,
  getEffectiveQuotaPerCredit,
  getOAuthScopeMeta,
  quotaToCreditsInput,
  validateQuotaSpendCaps,
} from './lib/oauth-grant-helpers'

type OAuthConsentProps = {
  onRedirect?: (url: string) => void
}

type ConsentLoadState =
  | { status: 'missing_flow' }
  | { status: 'auth_required' }
  | { status: 'loading' }
  | { status: 'expired'; message: string }
  | { status: 'error'; message: string }
  | { status: 'ready'; view: OAuthConsentView }

function navigateBrowserExternal(url: string) {
  window.location.assign(url)
}

export function OAuthConsent(props: OAuthConsentProps) {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const search = useSearch({ from: '/oauth/consent' })
  const user = useAuthStore((s) => s.auth.user)
  const flow = typeof search.flow === 'string' ? search.flow.trim() : ''

  const [loadState, setLoadState] = useState<ConsentLoadState>(() => {
    if (!flow) return { status: 'missing_flow' }
    if (!user) return { status: 'auth_required' }
    return { status: 'loading' }
  })
  const [selectedScopes, setSelectedScopes] = useState<string[]>([])
  const [singleCapInput, setSingleCapInput] = useState('')
  const [dailyCapInput, setDailyCapInput] = useState('')
  const [boundTokenId, setBoundTokenId] = useState('0')
  const [submittingAction, setSubmittingAction] = useState<
    'approve' | 'deny' | null
  >(null)
  const [reloadNonce, setReloadNonce] = useState(0)
  const submitControllerRef = useRef<AbortController | null>(null)

  const language = i18n.resolvedLanguage || i18n.language || 'en'
  const redirectTarget = flow
    ? `/oauth/consent?flow=${encodeURIComponent(flow)}`
    : '/oauth/consent'

  useEffect(() => {
    return () => {
      submitControllerRef.current?.abort()
      submitControllerRef.current = null
    }
  }, [])

  useEffect(() => {
    if (!flow) {
      setLoadState({ status: 'missing_flow' })
      return
    }
    if (!user) {
      setLoadState({ status: 'auth_required' })
      return
    }

    const controller = new AbortController()
    setLoadState({ status: 'loading' })

    void getOAuthConsentView(flow, controller.signal)
      .then((view) => {
        if (controller.signal.aborted) return
        const allowedSet = new Set(view.allowed_scopes)
        const initialScopes = view.requested_scopes.filter((scope) =>
          allowedSet.has(scope)
        )
        const perCredit = getEffectiveQuotaPerCredit(view.quota_per_credit)
        setSelectedScopes(initialScopes)
        setSingleCapInput(
          quotaToCreditsInput(view.default_single_quota, perCredit)
        )
        setDailyCapInput(
          quotaToCreditsInput(view.default_daily_quota, perCredit)
        )
        setBoundTokenId('0')
        setLoadState({ status: 'ready', view })
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted) return
        const apiErr =
          error instanceof OAuthConsentApiError
            ? error
            : new OAuthConsentApiError(
                t('Failed to load authorization request')
              )
        if (apiErr.status === 403 || apiErr.code === 'AUTH_SESSION_REQUIRED') {
          setLoadState({ status: 'auth_required' })
          return
        }
        if (apiErr.status === 400 || apiErr.code === 'OAUTH_FLOW_INVALID') {
          setLoadState({ status: 'expired', message: apiErr.message })
          return
        }
        setLoadState({ status: 'error', message: apiErr.message })
      })

    return () => controller.abort()
  }, [flow, user, reloadNonce, t])

  const quotaPerCredit =
    loadState.status === 'ready'
      ? getEffectiveQuotaPerCredit(loadState.view.quota_per_credit)
      : getEffectiveQuotaPerCredit(undefined)

  const parsedSingleQuota = useMemo(
    () => creditsInputToQuota(singleCapInput, quotaPerCredit),
    [singleCapInput, quotaPerCredit]
  )
  const parsedDailyQuota = useMemo(
    () => creditsInputToQuota(dailyCapInput, quotaPerCredit),
    [dailyCapInput, quotaPerCredit]
  )
  const spendCapError = useMemo(
    () => validateQuotaSpendCaps(parsedSingleQuota, parsedDailyQuota),
    [parsedSingleQuota, parsedDailyQuota]
  )

  const eligibleApiTokens =
    loadState.status === 'ready' ? loadState.view.eligible_api_tokens : null

  const tokenSelectItems = useMemo(() => {
    const items = [{ value: '0', label: t('Auto-managed key (recommended)') }]
    if (!eligibleApiTokens) return items
    for (const tok of eligibleApiTokens) {
      const balanceLabel = tok.unlimited_quota
        ? t('Unlimited')
        : t('{{credits}} credits', {
            credits: formatCreditsCount(
              tok.remain_quota,
              quotaPerCredit,
              language
            ),
          })
      items.push({
        value: String(tok.id),
        label: tok.group
          ? `${tok.name} (${tok.group}, ${balanceLabel})`
          : `${tok.name} (${balanceLabel})`,
      })
    }
    return items
  }, [eligibleApiTokens, quotaPerCredit, language, t])

  const goSignIn = useCallback(() => {
    void navigate({
      to: '/sign-in',
      search: { redirect: redirectTarget },
    })
  }, [navigate, redirectTarget])

  const toggleScope = useCallback((scope: string, checked: boolean) => {
    setSelectedScopes((prev) => {
      if (checked) {
        return prev.includes(scope) ? prev : [...prev, scope]
      }
      return prev.filter((item) => item !== scope)
    })
  }, [])

  const submitDecision = async (action: 'approve' | 'deny') => {
    if (submitControllerRef.current || !flow) return
    if (action === 'approve') {
      if (selectedScopes.length === 0) {
        toast.error(t('Select at least one permission'))
        return
      }
      if (
        spendCapError ||
        parsedSingleQuota === null ||
        parsedDailyQuota === null
      ) {
        toast.error(t('Enter valid spend cap limits before authorizing'))
        return
      }
    }

    const controller = new AbortController()
    submitControllerRef.current = controller
    setSubmittingAction(action)
    try {
      const boundIdNum = Number(boundTokenId)
      const payload =
        action === 'deny'
          ? { decision: 'deny' as const }
          : {
              decision: 'approve' as const,
              scopes: selectedScopes,
              max_single_quota: parsedSingleQuota ?? 0,
              max_daily_quota: parsedDailyQuota ?? 0,
              bound_api_token_id:
                Number.isSafeInteger(boundIdNum) && boundIdNum > 0
                  ? boundIdNum
                  : 0,
            }
      const res = await submitOAuthConsentDecision(
        flow,
        payload,
        controller.signal
      )
      const redirectHandler = props.onRedirect ?? navigateBrowserExternal
      redirectHandler(res.redirect_url)
    } catch (error: unknown) {
      if (controller.signal.aborted) return
      const apiErr =
        error instanceof OAuthConsentApiError
          ? error
          : new OAuthConsentApiError(t('Failed to complete authorization'))
      if (apiErr.status === 403 || apiErr.code === 'AUTH_SESSION_REQUIRED') {
        setLoadState({ status: 'auth_required' })
        return
      }
      if (apiErr.code === 'OAUTH_FLOW_INVALID') {
        setLoadState({ status: 'expired', message: apiErr.message })
        return
      }
      toast.error(apiErr.message)
    } finally {
      if (submitControllerRef.current === controller) {
        submitControllerRef.current = null
      }
      setSubmittingAction(null)
    }
  }

  let capErrorText: string | null = null
  if (spendCapError === 'invalid_number') {
    capErrorText = t('Spend limits must be non-negative numbers')
  } else if (spendCapError === 'single_exceeds_zero_daily') {
    capErrorText = t('Single-request limit cannot exceed zero daily limit')
  } else if (spendCapError === 'single_exceeds_daily') {
    capErrorText = t('Single-request limit cannot exceed daily limit')
  }

  let body: React.ReactNode
  if (loadState.status === 'missing_flow' || loadState.status === 'expired') {
    const title =
      loadState.status === 'missing_flow'
        ? t('Invalid authorization request')
        : t('Authorization request expired')
    body = (
      <div className='border-border/80 bg-card space-y-4 rounded-(--radius-card) border p-6 text-center'>
        <div className='bg-destructive/10 text-destructive mx-auto flex size-12 items-center justify-center rounded-full'>
          <AlertCircle className='size-6' aria-hidden='true' />
        </div>
        <div className='space-y-1.5'>
          <h1 className='text-xl font-semibold tracking-tight'>{title}</h1>
          <p className='text-muted-foreground text-sm'>
            {t(
              'This authorization link is invalid or has already been used. Return to your client app and start connecting again.'
            )}
          </p>
        </div>
        <Button
          variant='outline'
          className={AUTH_SECONDARY_BUTTON_CLASS}
          render={<Link to='/security' />}
        >
          {t('Manage authorized apps')}
        </Button>
      </div>
    )
  } else if (loadState.status === 'auth_required') {
    body = (
      <div className='space-y-4'>
        <div className='border-border/80 bg-card space-y-2 rounded-(--radius-card) border p-5'>
          <div className='flex items-center gap-2 font-semibold'>
            <ShieldCheck className='size-4 shrink-0' aria-hidden='true' />
            <h1>{t('Authorize MCP client access')}</h1>
          </div>
          <p className='text-muted-foreground text-sm'>
            {t(
              'Sign in to your OmniMux account to review permissions and set spend limits for this client.'
            )}
          </p>
        </div>

        <Button
          type='button'
          className={AUTH_PRIMARY_BUTTON_CLASS}
          onClick={goSignIn}
        >
          {t('Sign in to continue')}
        </Button>

        <div className='text-muted-foreground flex min-h-11 items-center justify-center gap-1 text-sm'>
          <span>{t("Don't have an account?")}</span>
          <Link
            to='/sign-up'
            search={{ redirect: redirectTarget }}
            className='text-foreground inline-flex min-h-11 items-center px-1.5 font-semibold underline underline-offset-4'
          >
            {t('Sign up and authorize')}
          </Link>
        </div>
      </div>
    )
  } else if (loadState.status === 'loading') {
    body = (
      <div
        role='status'
        className='border-border/80 bg-card rounded-(--radius-card) border p-6'
      >
        <LoadingState size='md' className='min-h-40' />
      </div>
    )
  } else if (loadState.status === 'error') {
    body = (
      <div role='alert'>
        <ErrorState
          title={t('Failed to load authorization request')}
          description={loadState.message}
          onRetry={() => setReloadNonce((n) => n + 1)}
        />
      </div>
    )
  } else {
    const { view } = loadState
    const accountLabel =
      user?.username || user?.email || (user ? String(user.id) : '')
    const canApprove =
      !submittingAction && selectedScopes.length > 0 && spendCapError === null

    body = (
      <div className='space-y-4'>
        <div className='border-border/80 bg-card space-y-2 rounded-(--radius-card) border p-5'>
          <div className='flex items-start justify-between gap-3'>
            <div className='space-y-1'>
              <div className='flex items-center gap-2'>
                <ShieldCheck className='size-4 shrink-0' aria-hidden='true' />
                <h1 className='text-lg font-semibold tracking-tight'>
                  {t('Authorize {{client}}', { client: view.client_name })}
                </h1>
              </div>
              <p className='text-muted-foreground text-xs'>
                {t('Redirects back to {{host}}', { host: view.redirect_host })}
              </p>
            </div>
            <Badge variant='outline' className='shrink-0'>
              OAuth 2.1
            </Badge>
          </div>
          {accountLabel && (
            <p className='text-muted-foreground border-t pt-2.5 text-xs'>
              {t('Signed in as {{account}}', { account: accountLabel })}
            </p>
          )}
        </div>

        <div className='border-border/80 bg-card space-y-3 rounded-(--radius-card) border p-5'>
          <div className='flex items-center justify-between gap-2'>
            <h2 className='text-sm font-semibold'>
              {t('Requested permissions')}
            </h2>
            <span className='text-muted-foreground text-xs'>
              {t('{{count}} selected', { count: selectedScopes.length })}
            </span>
          </div>

          <div className='space-y-2.5'>
            {view.allowed_scopes.map((scope) => {
              const meta = getOAuthScopeMeta(scope)
              const checked = selectedScopes.includes(scope)
              const checkboxId = `oauth-scope-${scope}`
              return (
                <label
                  key={scope}
                  htmlFor={checkboxId}
                  className='hover:bg-muted/40 flex cursor-pointer items-start gap-3 rounded-lg border p-2.5 transition-colors'
                >
                  <Checkbox
                    id={checkboxId}
                    checked={checked}
                    disabled={submittingAction !== null}
                    onCheckedChange={(next) =>
                      toggleScope(scope, next === true)
                    }
                    className='mt-0.5'
                  />
                  <div className='min-w-0 flex-1 space-y-0.5'>
                    <div className='flex flex-wrap items-center gap-2'>
                      <span className='text-sm font-medium'>
                        {t(meta.labelKey)}
                      </span>
                      <code className='text-muted-foreground text-xs'>
                        {scope}
                      </code>
                      {meta.highPrivilege && (
                        <Badge
                          variant='outline'
                          className='border-warning/40 text-warning'
                        >
                          {t('High privilege')}
                        </Badge>
                      )}
                    </div>
                    {meta.descriptionKey && (
                      <p className='text-muted-foreground text-xs'>
                        {t(meta.descriptionKey)}
                      </p>
                    )}
                  </div>
                </label>
              )
            })}
          </div>

          {selectedScopes.length === 0 && (
            <p className='text-destructive text-xs' role='alert'>
              {t('Select at least one permission')}
            </p>
          )}
        </div>

        <div className='border-border/80 bg-card space-y-4 rounded-(--radius-card) border p-5'>
          <div className='space-y-1'>
            <h2 className='text-sm font-semibold'>{t('Spend limits')}</h2>
            <p className='text-muted-foreground text-xs'>
              {t('Credits per request and per UTC day. Enter 0 for unlimited.')}
            </p>
          </div>

          <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 sm:items-end'>
            <div className='space-y-1.5'>
              <Label htmlFor='oauth-single-cap' className='text-xs'>
                {t('Single-request limit (credits)')}
              </Label>
              <Input
                id='oauth-single-cap'
                type='number'
                min={0}
                step='any'
                value={singleCapInput}
                disabled={submittingAction !== null}
                onChange={(e) => setSingleCapInput(e.target.value)}
              />
            </div>

            <div className='space-y-1.5'>
              <Label htmlFor='oauth-daily-cap' className='text-xs'>
                {t('Daily limit (credits)')}
              </Label>
              <Input
                id='oauth-daily-cap'
                type='number'
                min={0}
                step='any'
                value={dailyCapInput}
                disabled={submittingAction !== null}
                onChange={(e) => setDailyCapInput(e.target.value)}
              />
            </div>
          </div>

          {capErrorText && (
            <p className='text-destructive text-xs' role='alert'>
              {capErrorText}
            </p>
          )}

          <div className='space-y-1.5'>
            <Label htmlFor='oauth-bound-token' className='text-xs'>
              {t('Billing API key')}
            </Label>
            <Select
              items={tokenSelectItems}
              value={boundTokenId}
              onValueChange={(val) => setBoundTokenId(val ?? '0')}
              disabled={submittingAction !== null}
            >
              <SelectTrigger id='oauth-bound-token' className='w-full'>
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false}>
                {tokenSelectItems.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>

        <div className='space-y-2.5'>
          <Button
            type='button'
            className={AUTH_PRIMARY_BUTTON_CLASS}
            disabled={!canApprove}
            onClick={() => void submitDecision('approve')}
          >
            {submittingAction === 'approve'
              ? t('Authorizing...')
              : t('Authorize client')}
          </Button>
          <Button
            type='button'
            variant='outline'
            className={AUTH_SECONDARY_BUTTON_CLASS}
            disabled={submittingAction !== null}
            onClick={() => void submitDecision('deny')}
          >
            {submittingAction === 'deny' ? t('Denying...') : t('Deny access')}
          </Button>
        </div>
      </div>
    )
  }

  return (
    <AuthLayout>
      <div className='w-full'>{body}</div>
    </AuthLayout>
  )
}
