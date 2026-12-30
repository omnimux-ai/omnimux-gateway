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
import { Link } from '@tanstack/react-router'
import { useId } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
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

interface WalletStatsCardProps {
  user: UserWalletData | null
  loading?: boolean
  monthlyUsageQuota: number | null
  monthlyUsageLoading?: boolean
  onOpenBilling: () => void
  onOpenRedeem: () => void
  redemptionEnabled?: boolean
}

function formatStatValue(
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

export function WalletStatsCard(props: WalletStatsCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const redeemDisabledDescId = useId()

  if (props.loading) {
    return (
      <div className='grid grid-cols-1 gap-4 md:grid-cols-3'>
        {['balance', 'monthly-usage', 'referral'].map((key) => (
          <Card
            key={key}
            data-card-hover='false'
            className='gap-3 rounded-2xl p-4 sm:p-5'
          >
            <Skeleton className='h-4 w-20' />
            <div className='flex items-end justify-between gap-3'>
              <Skeleton className='h-8 w-32' />
              <Skeleton className='h-9 w-24 rounded-lg' />
            </div>
          </Card>
        ))}
      </div>
    )
  }

  const balance = formatStatValue(props.user?.quota ?? 0, locale)
  const referral = formatStatValue(props.user?.aff_quota ?? 0, locale)
  const monthly =
    props.monthlyUsageQuota === null
      ? null
      : formatStatValue(props.monthlyUsageQuota, locale)
  const redemptionDisabled = props.redemptionEnabled === false
  const redemptionDisabledReason = redemptionDisabled
    ? t(
        'Redemption codes are disabled until the administrator confirms compliance terms.'
      )
    : undefined

  return (
    <div className='grid grid-cols-1 gap-4 md:grid-cols-3'>
      <Card
        data-card-hover='false'
        className='justify-between gap-3 rounded-2xl p-4 sm:p-5'
      >
        <div className='text-muted-foreground text-[13px] font-medium'>
          {t('Account Balance')}
        </div>
        <div className='flex min-w-0 items-end justify-between gap-3'>
          <div className='flex min-w-0 flex-wrap items-baseline gap-1.5'>
            <span className='text-foreground font-mono text-2xl font-semibold tracking-tight tabular-nums sm:text-[28px] sm:leading-tight'>
              {balance.value}
            </span>
            {balance.unit ? (
              <span className='text-muted-foreground text-[13px] font-medium'>
                {balance.unit}
              </span>
            ) : null}
          </div>
          <Button
            type='button'
            variant='outline'
            size='lg'
            onClick={props.onOpenBilling}
            className='shrink-0 px-3.5 text-[13px]'
          >
            {t('Order History')}
          </Button>
        </div>
      </Card>

      <Card
        data-card-hover='false'
        className='justify-between gap-3 rounded-2xl p-4 sm:p-5'
      >
        <div className='text-muted-foreground text-[13px] font-medium'>
          {t("This Month's Usage")}
        </div>
        <div className='flex min-w-0 items-end justify-between gap-3'>
          {props.monthlyUsageLoading ? (
            <Skeleton className='h-8 w-28' />
          ) : (
            <div className='flex min-w-0 flex-wrap items-baseline gap-1.5'>
              <span className='text-foreground font-mono text-2xl font-semibold tracking-tight tabular-nums sm:text-[28px] sm:leading-tight'>
                {monthly ? monthly.value : '—'}
              </span>
              {monthly?.unit ? (
                <span className='text-muted-foreground text-[13px] font-medium'>
                  {monthly.unit}
                </span>
              ) : null}
            </div>
          )}
          <Button
            variant='outline'
            size='lg'
            className='shrink-0 px-3.5 text-[13px]'
            render={<Link to='/usage-logs'>{t('View Usage')}</Link>}
          />
        </div>
      </Card>

      <Card
        data-card-hover='false'
        className='justify-between gap-3 rounded-2xl p-4 sm:p-5'
      >
        <div className='text-muted-foreground text-[13px] font-medium'>
          {t('Referral Rewards')}
        </div>
        <div className='flex min-w-0 items-end justify-between gap-3'>
          <div className='flex min-w-0 flex-wrap items-baseline gap-1.5'>
            <span className='text-foreground font-mono text-2xl font-semibold tracking-tight tabular-nums sm:text-[28px] sm:leading-tight'>
              {referral.value}
            </span>
            {referral.unit ? (
              <span className='text-muted-foreground text-[13px] font-medium'>
                {referral.unit}
              </span>
            ) : null}
          </div>
          {redemptionDisabledReason ? (
            <TooltipProvider>
              <span id={redeemDisabledDescId} className='sr-only'>
                {redemptionDisabledReason}
              </span>
              <Tooltip>
                <TooltipTrigger
                  render={
                    <span className='inline-flex shrink-0' tabIndex={0}>
                      <Button
                        type='button'
                        variant='outline'
                        size='lg'
                        disabled
                        title={redemptionDisabledReason}
                        aria-describedby={redeemDisabledDescId}
                        className='shrink-0 px-3.5 text-[13px]'
                      >
                        {t('Redeem Code')}
                      </Button>
                    </span>
                  }
                />
                <TooltipContent>{redemptionDisabledReason}</TooltipContent>
              </Tooltip>
            </TooltipProvider>
          ) : (
            <Button
              type='button'
              variant='outline'
              size='lg'
              onClick={props.onOpenRedeem}
              className='shrink-0 px-3.5 text-[13px]'
            >
              {t('Redeem Code')}
            </Button>
          )}
        </div>
      </Card>
    </div>
  )
}
