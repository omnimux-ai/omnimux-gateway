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
import { useEffect, useMemo, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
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
  creditsInputToQuota,
  formatCreditsCount,
  getEffectiveQuotaPerCredit,
  quotaToCreditsInput,
  validateQuotaSpendCaps,
} from '@/features/auth/oauth-consent/lib/oauth-grant-helpers'

import type {
  OAuthEligibleTokenOption,
  OAuthGrantItem,
  OAuthGrantUpdate,
} from '../../api'

type OAuthGrantEditDialogProps = {
  grant: OAuthGrantItem | null
  quotaPerCredit: number
  eligibleTokens: OAuthEligibleTokenOption[]
  loadingTokens: boolean
  pending: boolean
  onClose: () => void
  onSave: (grantId: string, input: OAuthGrantUpdate) => Promise<boolean>
}

export function OAuthGrantEditDialog(props: OAuthGrantEditDialogProps) {
  const { t, i18n } = useTranslation()
  const perCredit = getEffectiveQuotaPerCredit(props.quotaPerCredit)
  const language = i18n.resolvedLanguage || i18n.language || 'en'

  const [singleCapInput, setSingleCapInput] = useState('')
  const [dailyCapInput, setDailyCapInput] = useState('')
  const [boundTokenId, setBoundTokenId] = useState('0')

  useEffect(() => {
    if (!props.grant) return
    setSingleCapInput(
      quotaToCreditsInput(props.grant.max_single_quota, perCredit)
    )
    setDailyCapInput(
      quotaToCreditsInput(props.grant.max_daily_quota, perCredit)
    )
    setBoundTokenId(
      props.grant.bound_api_token_id > 0
        ? String(props.grant.bound_api_token_id)
        : '0'
    )
  }, [props.grant, perCredit])

  const parsedSingleQuota = useMemo(
    () => creditsInputToQuota(singleCapInput, perCredit),
    [singleCapInput, perCredit]
  )
  const parsedDailyQuota = useMemo(
    () => creditsInputToQuota(dailyCapInput, perCredit),
    [dailyCapInput, perCredit]
  )
  const spendCapError = useMemo(
    () => validateQuotaSpendCaps(parsedSingleQuota, parsedDailyQuota),
    [parsedSingleQuota, parsedDailyQuota]
  )

  let capErrorText: string | null = null
  if (spendCapError === 'invalid_number') {
    capErrorText = t('Spend limits must be non-negative numbers')
  } else if (spendCapError === 'single_exceeds_zero_daily') {
    capErrorText = t('Single-request limit cannot exceed zero daily limit')
  } else if (spendCapError === 'single_exceeds_daily') {
    capErrorText = t('Single-request limit cannot exceed daily limit')
  }

  const hasCurrentTokenInList = useMemo(() => {
    if (!props.grant || props.grant.bound_api_token_id <= 0) return true
    return props.eligibleTokens.some(
      (item) => item.id === props.grant?.bound_api_token_id
    )
  }, [props.grant, props.eligibleTokens])

  const tokenSelectItems = useMemo(() => {
    const items = [{ value: '0', label: t('Auto-managed key (recommended)') }]
    if (
      props.grant &&
      props.grant.bound_api_token_id > 0 &&
      !hasCurrentTokenInList
    ) {
      items.push({
        value: String(props.grant.bound_api_token_id),
        label:
          props.grant.bound_api_token_name ||
          `#${props.grant.bound_api_token_id}`,
      })
    }
    for (const tok of props.eligibleTokens) {
      const balanceLabel = tok.unlimited_quota
        ? t('Unlimited')
        : t('{{credits}} credits', {
            credits: formatCreditsCount(tok.remain_quota, perCredit, language),
          })
      items.push({
        value: String(tok.id),
        label: tok.group
          ? `${tok.name} (${tok.group}, ${balanceLabel})`
          : `${tok.name} (${balanceLabel})`,
      })
    }
    return items
  }, [
    props.grant,
    hasCurrentTokenInList,
    props.eligibleTokens,
    perCredit,
    language,
    t,
  ])

  const close = () => {
    if (!props.pending) props.onClose()
  }

  const handleSubmit = async (event: FormEvent) => {
    event.preventDefault()
    if (
      !props.grant ||
      props.pending ||
      spendCapError ||
      parsedSingleQuota === null ||
      parsedDailyQuota === null
    ) {
      return
    }
    const tokenNum = Number(boundTokenId)
    const saved = await props.onSave(props.grant.grant_id, {
      max_single_quota: parsedSingleQuota,
      max_daily_quota: parsedDailyQuota,
      bound_api_token_id:
        Number.isSafeInteger(tokenNum) && tokenNum > 0 ? tokenNum : 0,
    })
    if (saved) props.onClose()
  }

  return (
    <Dialog
      open={props.grant !== null}
      onOpenChange={(open) => {
        if (!open) close()
      }}
      title={t('Edit MCP client limits')}
      description={props.grant?.client_name || props.grant?.client_id}
      contentClassName='sm:max-w-lg'
      contentHeight='auto'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            disabled={props.pending}
            onClick={close}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='oauth-grant-edit-form'
            disabled={props.pending || spendCapError !== null}
          >
            {props.pending ? t('Saving...') : t('Save')}
          </Button>
        </>
      }
    >
      <form
        id='oauth-grant-edit-form'
        className='space-y-4 py-2'
        onSubmit={(event) => void handleSubmit(event)}
      >
        <p className='text-muted-foreground text-xs'>
          {t('Credits per request and per UTC day. Enter 0 for unlimited.')}
        </p>

        <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 sm:items-end'>
          <div className='space-y-1.5'>
            <Label htmlFor='grant-single-cap' className='text-xs'>
              {t('Single-request limit (credits)')}
            </Label>
            <Input
              id='grant-single-cap'
              type='number'
              min={0}
              step='any'
              value={singleCapInput}
              disabled={props.pending}
              onChange={(event) => setSingleCapInput(event.target.value)}
            />
          </div>

          <div className='space-y-1.5'>
            <Label htmlFor='grant-daily-cap' className='text-xs'>
              {t('Daily limit (credits)')}
            </Label>
            <Input
              id='grant-daily-cap'
              type='number'
              min={0}
              step='any'
              value={dailyCapInput}
              disabled={props.pending}
              onChange={(event) => setDailyCapInput(event.target.value)}
            />
          </div>
        </div>

        {capErrorText && (
          <p className='text-destructive text-xs' role='alert'>
            {capErrorText}
          </p>
        )}

        <div className='space-y-1.5'>
          <Label htmlFor='grant-bound-token' className='text-xs'>
            {t('Billing API key')}
          </Label>
          <Select
            items={tokenSelectItems}
            value={boundTokenId}
            onValueChange={(value) => setBoundTokenId(value ?? '0')}
            disabled={props.pending || props.loadingTokens}
          >
            <SelectTrigger id='grant-bound-token' className='w-full'>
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
      </form>
    </Dialog>
  )
}
