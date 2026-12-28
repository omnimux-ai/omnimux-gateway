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
import { ExternalLink, Loader2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

interface RedeemCodeDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  redemptionCode: string
  onRedemptionCodeChange: (code: string) => void
  onRedeem: () => Promise<boolean>
  redeeming: boolean
  topupLink?: string
}

export function RedeemCodeDialog(props: RedeemCodeDialogProps) {
  const { t } = useTranslation()

  const handleSubmit = async (e: React.FormEvent<HTMLFormElement>) => {
    e.preventDefault()
    const success = await props.onRedeem()
    if (success) {
      props.onOpenChange(false)
    }
  }

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Redeem Credit Code')}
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
            disabled={props.redeeming}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='wallet-redeem-form'
            disabled={props.redeeming}
            className='bg-foreground text-background hover:bg-foreground/90 font-semibold'
          >
            {props.redeeming ? (
              <Loader2
                className='mr-2 size-4 animate-spin'
                aria-hidden='true'
              />
            ) : null}
            {t('Redeem')}
          </Button>
        </>
      }
    >
      <form
        id='wallet-redeem-form'
        onSubmit={handleSubmit}
        className='space-y-3 py-1'
      >
        <div className='space-y-1.5'>
          <Label htmlFor='redemption-code'>{t('Redemption Code')}</Label>
          <Input
            id='redemption-code'
            value={props.redemptionCode}
            onChange={(e) => props.onRedemptionCodeChange(e.target.value)}
            placeholder={t('Enter your redemption code')}
            className='h-10 font-mono text-sm'
          />
        </div>
        {props.topupLink ? (
          <p className='text-muted-foreground text-xs'>
            {t('Need a redemption code?')}{' '}
            <a
              href={props.topupLink}
              target='_blank'
              rel='noopener noreferrer'
              className='inline-flex items-center gap-1 underline-offset-4 hover:underline'
            >
              {t('Get one here')}
              <ExternalLink className='size-3' aria-hidden='true' />
            </a>
          </p>
        ) : null}
      </form>
    </Dialog>
  )
}
