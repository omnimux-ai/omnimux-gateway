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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { PasswordInput } from '@/components/password-input'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { updateUserSettings } from '@/features/profile/api'
import { NOTIFICATION_METHODS } from '@/features/profile/constants'
import { normalizeUserSettings } from '@/features/profile/lib/user-settings'
import type { NotifyType } from '@/features/profile/types'
import { getCurrencyLabel } from '@/lib/currency'
import {
  getEditableQuotaStep,
  parseQuotaFromDollars,
  quotaUnitsToEditableAmount,
} from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

interface BalanceAlertDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  userSetting?: string
  onSaved: () => void | Promise<void>
}

export function BalanceAlertDialog(props: BalanceAlertDialogProps) {
  const { t } = useTranslation()
  const [saving, setSaving] = useState(false)
  const [notifyType, setNotifyType] = useState<NotifyType>('email')
  const [thresholdInput, setThresholdInput] = useState('')
  const [notificationEmail, setNotificationEmail] = useState('')
  const [webhookUrl, setWebhookUrl] = useState('')
  const [webhookSecret, setWebhookSecret] = useState('')
  const [barkUrl, setBarkUrl] = useState('')
  const [gotifyUrl, setGotifyUrl] = useState('')
  const [gotifyToken, setGotifyToken] = useState('')
  const [gotifyPriority, setGotifyPriority] = useState('5')

  const unitLabel = getCurrencyLabel()
  const step = getEditableQuotaStep()
  const wasOpenRef = useRef(false)

  useEffect(() => {
    const justOpened = props.open && !wasOpenRef.current
    wasOpenRef.current = props.open
    if (!justOpened) return
    const normalized = normalizeUserSettings(props.userSetting)
    setNotifyType(normalized.notify_type)
    setThresholdInput(
      String(quotaUnitsToEditableAmount(normalized.quota_warning_threshold))
    )
    setNotificationEmail(normalized.notification_email)
    setWebhookUrl(normalized.webhook_url)
    setWebhookSecret(normalized.webhook_secret)
    setBarkUrl(normalized.bark_url)
    setGotifyUrl(normalized.gotify_url)
    setGotifyToken(normalized.gotify_token)
    setGotifyPriority(String(normalized.gotify_priority))
  }, [props.open, props.userSetting])

  const handleSave = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const displayValue = Number.parseFloat(thresholdInput)
    const rawThreshold = parseQuotaFromDollars(displayValue)
    if (
      !Number.isFinite(displayValue) ||
      displayValue <= 0 ||
      rawThreshold <= 0
    ) {
      toast.error(t('Warning threshold must be greater than 0'))
      return
    }

    if (notifyType === 'webhook' && !webhookUrl.trim()) {
      toast.error(t('Webhook URL cannot be empty'))
      return
    }
    if (notifyType === 'bark' && !barkUrl.trim()) {
      toast.error(t('Bark push URL cannot be empty'))
      return
    }
    if (notifyType === 'gotify') {
      if (!gotifyUrl.trim()) {
        toast.error(t('Gotify server URL cannot be empty'))
        return
      }
      if (!gotifyToken.trim()) {
        toast.error(t('Gotify token cannot be empty'))
        return
      }
    }

    const parsedPriority = Number.parseInt(gotifyPriority, 10)
    const safePriority =
      Number.isFinite(parsedPriority) &&
      parsedPriority >= 0 &&
      parsedPriority <= 10
        ? parsedPriority
        : 5

    try {
      setSaving(true)
      const response = await updateUserSettings({
        notify_type: notifyType,
        quota_warning_threshold: rawThreshold,
        notification_email: notificationEmail.trim(),
        webhook_url: webhookUrl.trim(),
        webhook_secret: webhookSecret,
        bark_url: barkUrl.trim(),
        gotify_url: gotifyUrl.trim(),
        gotify_token: gotifyToken,
        gotify_priority: safePriority,
      })

      if (response.success) {
        toast.success(t('Settings updated successfully'))
        await props.onSaved()
        props.onOpenChange(false)
      } else {
        handleServerError(response, t('Failed to update settings'))
      }
    } catch (error) {
      handleServerError(error, t('Failed to update settings'))
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Balance Alert Settings')}
      contentClassName='max-sm:w-[calc(100vw-1.5rem)] sm:max-w-md'
      titleClassName='text-lg font-semibold'
      footerClassName='grid grid-cols-2 gap-2 sm:flex'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
            disabled={saving}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='wallet-balance-alert-form'
            disabled={saving}
            className='bg-foreground text-background hover:bg-foreground/90 font-semibold'
          >
            {saving ? (
              <Loader2
                className='mr-2 size-4 animate-spin'
                aria-hidden='true'
              />
            ) : null}
            {saving ? t('Saving...') : t('Save Settings')}
          </Button>
        </>
      }
    >
      <form
        id='wallet-balance-alert-form'
        onSubmit={handleSave}
        className='space-y-4 py-1'
      >
        <div className='space-y-2'>
          <Label>{t('Notification Method')}</Label>
          <ToggleGroup
            value={[notifyType]}
            onValueChange={(value) => {
              const nextValue = value.find((item) => item !== notifyType)
              if (nextValue) setNotifyType(nextValue as NotifyType)
            }}
            aria-label={t('Notification Method')}
            variant='outline'
            spacing={2}
            className='grid w-full grid-cols-2 gap-2 sm:grid-cols-4'
          >
            {NOTIFICATION_METHODS.map((method) => (
              <ToggleGroupItem
                key={method.value}
                value={method.value}
                className='h-10 w-full justify-center text-xs font-medium'
              >
                {t(method.label)}
              </ToggleGroupItem>
            ))}
          </ToggleGroup>
        </div>

        <div className='space-y-1.5'>
          <Label htmlFor='wallet-alert-threshold'>
            {t('When balance falls below')}
          </Label>
          <div className='border-input bg-background/60 flex h-10 items-center gap-2 rounded-lg border px-3'>
            <Input
              id='wallet-alert-threshold'
              type='number'
              min={step}
              step={step}
              value={thresholdInput}
              onChange={(e) => setThresholdInput(e.target.value)}
              className='h-full border-0 bg-transparent px-0 font-mono text-sm shadow-none focus-visible:ring-0'
            />
            <span className='text-muted-foreground shrink-0 text-xs'>
              {unitLabel}
            </span>
          </div>
        </div>

        {notifyType === 'email' ? (
          <div className='space-y-1.5'>
            <Label htmlFor='wallet-alert-email'>
              {t('Notification Email')}
            </Label>
            <Input
              id='wallet-alert-email'
              type='email'
              value={notificationEmail}
              onChange={(e) => setNotificationEmail(e.target.value)}
              placeholder={t('Leave empty to use account email')}
              className='h-10'
            />
          </div>
        ) : null}

        {notifyType === 'webhook' ? (
          <>
            <div className='space-y-1.5'>
              <Label htmlFor='wallet-alert-webhook-url'>
                {t('Webhook URL')}
              </Label>
              <Input
                id='wallet-alert-webhook-url'
                type='url'
                value={webhookUrl}
                onChange={(e) => setWebhookUrl(e.target.value)}
                placeholder={t('https://example.com/webhook')}
                className='h-10'
              />
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='wallet-alert-webhook-secret'>
                {t('Webhook Secret')}
              </Label>
              <PasswordInput
                id='wallet-alert-webhook-secret'
                value={webhookSecret}
                onChange={(e) => setWebhookSecret(e.target.value)}
                placeholder={t('Enter secret key')}
              />
            </div>
          </>
        ) : null}

        {notifyType === 'bark' ? (
          <div className='space-y-1.5'>
            <Label htmlFor='wallet-alert-bark-url'>{t('Bark Push URL')}</Label>
            <Input
              id='wallet-alert-bark-url'
              type='url'
              value={barkUrl}
              onChange={(e) => setBarkUrl(e.target.value)}
              placeholder={t(
                'https://api.day.app/yourkey/{{title}}/{{content}}'
              )}
              className='h-10'
            />
          </div>
        ) : null}

        {notifyType === 'gotify' ? (
          <>
            <div className='space-y-1.5'>
              <Label htmlFor='wallet-alert-gotify-url'>
                {t('Gotify Server URL')}
              </Label>
              <Input
                id='wallet-alert-gotify-url'
                type='url'
                value={gotifyUrl}
                onChange={(e) => setGotifyUrl(e.target.value)}
                placeholder={t('https://gotify.example.com')}
                className='h-10'
              />
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='wallet-alert-gotify-token'>
                {t('Gotify Application Token')}
              </Label>
              <PasswordInput
                id='wallet-alert-gotify-token'
                value={gotifyToken}
                onChange={(e) => setGotifyToken(e.target.value)}
                placeholder={t('Enter application token')}
              />
            </div>
            <div className='space-y-1.5'>
              <Label htmlFor='wallet-alert-gotify-priority'>
                {t('Message Priority')}
              </Label>
              <Input
                id='wallet-alert-gotify-priority'
                type='number'
                min='0'
                max='10'
                value={gotifyPriority}
                onChange={(e) => setGotifyPriority(e.target.value)}
                placeholder='5'
                className='h-10'
              />
            </div>
          </>
        ) : null}
      </form>
    </Dialog>
  )
}
