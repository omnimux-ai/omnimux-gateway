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
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency, getCurrencyDisplay } from '@/lib/currency'

import type { UserWalletData } from '../types'

interface AffiliateRewardsCardProps {
  user: UserWalletData | null
  affiliateLink: string
  onTransfer: () => void
  complianceConfirmed?: boolean
  loading?: boolean
}

function formatRewardStat(
  quota: number,
  locale: string | undefined
): { value: string; unit?: string } {
  const { meta } = getCurrencyDisplay()
  if (meta.kind === 'custom') {
    return {
      value: formatQuotaWithCurrency(quota, {
        digitsLarge: 2,
        digitsSmall: 2,
        abbreviate: false,
        showSymbol: false,
        locale,
      }),
      unit: meta.symbol,
    }
  }
  return {
    value: formatQuotaWithCurrency(quota, {
      digitsLarge: 2,
      digitsSmall: 4,
      abbreviate: true,
      locale,
    }),
  }
}

export function AffiliateRewardsCard(props: AffiliateRewardsCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const transferDisabledDescId = useId()

  if (props.loading) {
    return (
      <Card data-card-hover='false' className='gap-4 rounded-2xl p-4 sm:p-5'>
        <div className='flex items-center justify-between gap-2'>
          <Skeleton className='h-5 w-24' />
          <Skeleton className='h-4 w-16' />
        </div>
        <Skeleton className='h-20 rounded-xl' />
        <Skeleton className='h-10 rounded-lg' />
        <Skeleton className='h-10 rounded-lg' />
      </Card>
    )
  }

  const complianceConfirmed = props.complianceConfirmed !== false
  const hasRewards = (props.user?.aff_quota ?? 0) > 0
  let transferDisabledReason: string | undefined
  if (!complianceConfirmed) {
    transferDisabledReason = t(
      'Referral reward transfer is disabled until the administrator confirms compliance terms.'
    )
  } else if (!hasRewards) {
    transferDisabledReason = t('No rewards available to transfer')
  }

  const pending = formatRewardStat(props.user?.aff_quota ?? 0, locale)
  const totalEarned = formatRewardStat(
    props.user?.aff_history_quota ?? 0,
    locale
  )

  return (
    <Card data-card-hover='false' className='gap-4 rounded-2xl p-4 sm:p-5'>
      <div className='flex items-center justify-between gap-3'>
        <h2 className='text-foreground text-base font-semibold'>
          {t('Referral Rewards')}
        </h2>
        <span className='text-muted-foreground text-xs whitespace-nowrap'>
          {t('{{count}} invited', { count: props.user?.aff_count ?? 0 })}
        </span>
      </div>

      <div className='bg-background/60 grid grid-cols-2 gap-3 rounded-xl border p-4'>
        <div className='min-w-0'>
          <div className='text-muted-foreground mb-1 text-xs'>
            {t('Pending')}
          </div>
          <div className='flex flex-wrap items-baseline gap-1'>
            <span className='text-foreground font-mono text-lg font-semibold tabular-nums'>
              {pending.value}
            </span>
            {pending.unit ? (
              <span className='text-muted-foreground text-xs'>
                {pending.unit}
              </span>
            ) : null}
          </div>
        </div>
        <div className='min-w-0'>
          <div className='text-muted-foreground mb-1 text-xs'>
            {t('Total Earned')}
          </div>
          <div className='flex flex-wrap items-baseline gap-1'>
            <span className='text-foreground font-mono text-lg font-semibold tabular-nums'>
              {totalEarned.value}
            </span>
            {totalEarned.unit ? (
              <span className='text-muted-foreground text-xs'>
                {totalEarned.unit}
              </span>
            ) : null}
          </div>
        </div>
      </div>

      <div className='space-y-3'>
        <div className='space-y-1.5'>
          <Label
            htmlFor='wallet-referral-link'
            className='text-muted-foreground text-xs font-medium'
          >
            {t('Referral Link')}
          </Label>
          <div className='flex items-center gap-2'>
            <Input
              id='wallet-referral-link'
              value={props.affiliateLink}
              readOnly
              className='bg-background/60 h-10 min-w-0 flex-1 font-mono text-xs'
            />
            <CopyButton
              value={props.affiliateLink}
              variant='outline'
              className='size-10 shrink-0'
              iconClassName='size-4'
              tooltip={t('Copy referral link')}
              aria-label={t('Copy referral link')}
            />
          </div>
        </div>

        {transferDisabledReason ? (
          <TooltipProvider>
            <span id={transferDisabledDescId} className='sr-only'>
              {transferDisabledReason}
            </span>
            <Tooltip>
              <TooltipTrigger
                render={
                  <span className='inline-flex w-full' tabIndex={0}>
                    <Button
                      type='button'
                      variant='outline'
                      size='lg'
                      disabled
                      title={transferDisabledReason}
                      aria-describedby={transferDisabledDescId}
                      className='h-10 w-full text-[13px]'
                    >
                      {t('Transfer to Balance')}
                    </Button>
                  </span>
                }
              />
              <TooltipContent>{transferDisabledReason}</TooltipContent>
            </Tooltip>
          </TooltipProvider>
        ) : (
          <Button
            type='button'
            variant='outline'
            size='lg'
            onClick={props.onTransfer}
            className='h-10 w-full text-[13px]'
          >
            {t('Transfer to Balance')}
          </Button>
        )}
      </div>
    </Card>
  )
}
