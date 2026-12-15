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
import { PlugZap } from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Separator } from '@/components/ui/separator'
import {
  formatCreditsCount,
  getEffectiveQuotaPerCredit,
  getOAuthScopeMeta,
} from '@/features/auth/oauth-consent/lib/oauth-grant-helpers'
import { toIntlLocale } from '@/i18n/languages'

import type { OAuthGrantItem } from '../api'
import { useOAuthGrants } from '../hooks/use-oauth-grants'
import { OAuthGrantEditDialog } from './dialogs/oauth-grant-edit-dialog'

export function ConnectedOAuthAppsCard() {
  const { t, i18n } = useTranslation()
  const [editTarget, setEditTarget] = useState<OAuthGrantItem | null>(null)
  const [revokeTarget, setRevokeTarget] = useState<OAuthGrantItem | null>(null)

  const grants = useOAuthGrants(editTarget !== null)
  const language = i18n.resolvedLanguage || i18n.language || 'en'
  const intlLocale = toIntlLocale(language)
  const timeFormat = useMemo(
    () =>
      new Intl.DateTimeFormat(intlLocale, {
        dateStyle: 'medium',
        timeStyle: 'short',
      }),
    [intlLocale]
  )
  const formatTime = (seconds: number) =>
    timeFormat.format(new Date(seconds * 1000))

  const confirmRevoke = async () => {
    const target = revokeTarget
    if (!target || grants.pending) return
    setRevokeTarget(null)
    await grants.revoke(target.grant_id)
  }

  const data = grants.list.data
  const perCredit = getEffectiveQuotaPerCredit(data?.quota_per_credit)

  let content: ReactNode
  if (grants.list.isPending) {
    content = (
      <div role='status'>
        <LoadingState size='sm' className='min-h-24' />
      </div>
    )
  } else if (grants.list.isError || !data) {
    content = (
      <div role='alert'>
        <ErrorState
          className='min-h-40'
          title={t('Failed to load connected clients')}
          onRetry={() => void grants.list.refetch()}
        />
      </div>
    )
  } else if (data.items.length === 0) {
    content = (
      <EmptyState
        icon={PlugZap}
        className='min-h-40'
        title={t('No connected MCP clients')}
        description={t(
          'Clients you authorize over OAuth 2.1 appear here so you can manage spend caps and revoke access.'
        )}
      />
    )
  } else {
    content = (
      <div className='flex flex-col'>
        {data.items.map((grant, index) => {
          const spentText = formatCreditsCount(
            grant.daily_spent_quota,
            perCredit,
            language
          )
          const dailyBadge =
            grant.max_daily_quota > 0
              ? t('{{spent}} / {{limit}} credits today', {
                  spent: spentText,
                  limit: formatCreditsCount(
                    grant.max_daily_quota,
                    perCredit,
                    language
                  ),
                })
              : t('{{spent}} credits today (unlimited)', { spent: spentText })

          const singleLimitLabel =
            grant.max_single_quota > 0
              ? t('Max {{limit}} per request', {
                  limit: formatCreditsCount(
                    grant.max_single_quota,
                    perCredit,
                    language
                  ),
                })
              : t('Unlimited per request')

          let keyLabel = t('Auto-managed key')
          if (grant.bound_api_token_id > 0) {
            if (grant.bound_api_token_name) {
              keyLabel = grant.bound_api_token_group
                ? `${grant.bound_api_token_name} (${grant.bound_api_token_group})`
                : grant.bound_api_token_name
            } else {
              keyLabel = `#${grant.bound_api_token_id}`
            }
          }

          return (
            <div key={grant.grant_id}>
              {index > 0 && <Separator />}
              <div className='flex flex-col gap-3 py-3 sm:flex-row sm:items-start sm:justify-between'>
                <div className='min-w-0 space-y-2'>
                  <div className='flex flex-wrap items-center gap-2'>
                    <span className='text-sm font-medium'>
                      {grant.client_name || grant.client_id}
                    </span>
                    <Badge variant='outline'>{dailyBadge}</Badge>
                  </div>

                  <p className='text-muted-foreground flex flex-wrap gap-x-3 gap-y-1 text-xs'>
                    <span>{singleLimitLabel}</span>
                    <span>
                      {t('Billing key: {{name}}', { name: keyLabel })}
                    </span>
                    <span>
                      {grant.last_used_at
                        ? t('Last used {{time}}', {
                            time: formatTime(grant.last_used_at),
                          })
                        : t('Never used')}
                    </span>
                    <span>
                      {t('Authorized {{time}}', {
                        time: formatTime(grant.created_at),
                      })}
                    </span>
                  </p>

                  {grant.scopes.length > 0 && (
                    <div className='flex flex-wrap gap-1.5'>
                      {grant.scopes.map((scope) => {
                        const meta = getOAuthScopeMeta(scope)
                        return (
                          <Badge
                            key={scope}
                            variant='secondary'
                            className={
                              meta.highPrivilege
                                ? 'border-warning/40 text-warning border'
                                : undefined
                            }
                          >
                            {t(meta.labelKey)}
                          </Badge>
                        )
                      })}
                    </div>
                  )}
                </div>

                <div className='flex shrink-0 flex-wrap gap-2'>
                  <Button
                    size='sm'
                    variant='outline'
                    disabled={grants.pending}
                    onClick={() => setEditTarget(grant)}
                  >
                    {t('Edit limits')}
                  </Button>
                  <Button
                    size='sm'
                    variant='destructive'
                    disabled={grants.pending}
                    onClick={() => setRevokeTarget(grant)}
                  >
                    {t('Revoke')}
                  </Button>
                </div>
              </div>
            </div>
          )
        })}
      </div>
    )
  }

  return (
    <>
      <Card data-card-hover='false'>
        <CardHeader>
          <CardTitle>{t('Connected MCP clients')}</CardTitle>
          <CardDescription>
            {t(
              'External AI tools authorized via OAuth 2.1. Review granted permissions, adjust credit caps, or revoke access immediately.'
            )}
          </CardDescription>
        </CardHeader>
        <CardContent>{content}</CardContent>
      </Card>

      <OAuthGrantEditDialog
        grant={editTarget}
        quotaPerCredit={perCredit}
        eligibleTokens={grants.eligibleTokens.data ?? []}
        loadingTokens={grants.eligibleTokens.isPending}
        pending={grants.pending}
        onClose={() => setEditTarget(null)}
        onSave={grants.update}
      />

      <ConfirmDialog
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null)
        }}
        title={t('Revoke client access')}
        desc={t(
          'Revoke {{client}}? Its refresh and access tokens will stop working immediately.',
          {
            client: revokeTarget?.client_name || revokeTarget?.client_id || '',
          }
        )}
        confirmText={t('Revoke')}
        destructive
        isLoading={grants.pending}
        handleConfirm={() => void confirmRevoke()}
      />
    </>
  )
}
