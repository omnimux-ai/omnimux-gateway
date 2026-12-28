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
import { Bell } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { NOTIFICATION_METHODS } from '@/features/profile/constants'
import { parseUserSettings } from '@/features/profile/lib/format'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency, getCurrencyDisplay } from '@/lib/currency'

interface BalanceAlertCardProps {
  userSetting?: string
  loading?: boolean
  onOpenAlert: () => void
}

export function BalanceAlertCard(props: BalanceAlertCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  if (props.loading) {
    return (
      <Card
        data-card-hover='false'
        className='flex-row items-center justify-between gap-4 rounded-2xl p-4 sm:p-5'
      >
        <div className='min-w-0 flex-1 space-y-2'>
          <Skeleton className='h-5 w-20' />
          <Skeleton className='h-4 w-44' />
        </div>
        <Skeleton className='size-10 shrink-0 rounded-lg' />
      </Card>
    )
  }
  const parsed = parseUserSettings(props.userSetting)
  const threshold = parsed.quota_warning_threshold ?? 0
  const isConfigured = threshold > 0
  const matchedMethod = NOTIFICATION_METHODS.find(
    (item) => item.value === parsed.notify_type
  )
  const methodLabel = t(matchedMethod?.label ?? 'Email')
  const { meta } = getCurrencyDisplay()
  let formattedThreshold = ''
  if (isConfigured) {
    if (meta.kind === 'custom') {
      const numberOnly = formatQuotaWithCurrency(threshold, {
        digitsLarge: 2,
        digitsSmall: 4,
        abbreviate: false,
        showSymbol: false,
        locale,
      })
      formattedThreshold = `${numberOnly} ${meta.symbol}`
    } else {
      formattedThreshold = formatQuotaWithCurrency(threshold, {
        digitsLarge: 2,
        digitsSmall: 4,
        abbreviate: false,
        locale,
      })
    }
  }

  return (
    <Card
      data-card-hover='false'
      className='flex-row items-center justify-between gap-4 rounded-2xl p-4 sm:p-5'
    >
      <div className='min-w-0 space-y-1'>
        <h2 className='text-foreground text-base font-semibold'>
          {t('Balance Alert')}
        </h2>
        <p
          className={
            isConfigured
              ? 'text-muted-foreground text-[13px]'
              : 'text-muted-foreground/70 text-[13px]'
          }
        >
          {isConfigured
            ? t('Alert via {{method}} below {{threshold}}', {
                method: methodLabel,
                threshold: formattedThreshold,
              })
            : t('Click the bell to configure balance alerts')}
        </p>
      </div>
      <Button
        type='button'
        variant='outline'
        size='icon'
        onClick={props.onOpenAlert}
        aria-label={t('Configure balance alert')}
        title={t('Configure balance alert')}
        className='relative size-10 shrink-0 rounded-lg'
      >
        <Bell className='size-4' aria-hidden='true' />
        {isConfigured ? (
          <span
            aria-hidden='true'
            className='bg-success absolute top-2 right-2 size-1.5 rounded-full'
          />
        ) : null}
      </Button>
    </Card>
  )
}
