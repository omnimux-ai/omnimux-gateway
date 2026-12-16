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
import { useTranslation } from 'react-i18next'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { PLATFORM_LABEL_KEY } from '../constants'
import type { RegressionBatchResult } from '../types'

interface ProbeConfirmDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  selectedCount: number
  isLoading: boolean
  onConfirm: () => void
}

export function ProbeConfirmDialog(props: ProbeConfirmDialogProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  return (
    <ConfirmDialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Confirm Live Upstream Probe')}
      desc={t(
        'Live probe sends real extraction requests for {{count}} selected events to upstream providers. User billing and import analytics are not affected.',
        { count: formatNumber(props.selectedCount, locale) }
      )}
      confirmText={t('Run Live Probe')}
      isLoading={props.isLoading}
      handleConfirm={props.onConfirm}
    />
  )
}

interface RegressionResultDialogProps {
  result: RegressionBatchResult | null
  onClose: () => void
}

export function RegressionResultDialog(props: RegressionResultDialogProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const result = props.result

  return (
    <Dialog
      open={result != null}
      onOpenChange={(next) => {
        if (!next) props.onClose()
      }}
    >
      <DialogContent className='sm:max-w-3xl'>
        <DialogHeader>
          <DialogTitle>
            {result?.mode === 'probe'
              ? t('Live Probe Results')
              : t('Dry-Run Regression Results')}
          </DialogTitle>
          <DialogDescription>
            {result
              ? t('Total {{total}}, Passed {{passed}}, Failed {{failed}}', {
                  total: formatNumber(result.total, locale),
                  passed: formatNumber(result.passed, locale),
                  failed: formatNumber(result.failed, locale),
                })
              : ''}
          </DialogDescription>
        </DialogHeader>

        {result ? (
          <div className='max-h-96 overflow-auto rounded-lg border'>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('Event ID')}</TableHead>
                  <TableHead>{t('Platform')}</TableHead>
                  <TableHead>{t('Previous error')}</TableHead>
                  <TableHead>{t('Outcome')}</TableHead>
                  <TableHead>{t('Latency')}</TableHead>
                  <TableHead>{t('Message')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {result.items.map((item) => (
                  <TableRow key={item.event_id}>
                    <TableCell className='font-mono text-xs tabular-nums'>
                      #{item.event_id}
                    </TableCell>
                    <TableCell>
                      {t(PLATFORM_LABEL_KEY[item.platform] ?? item.platform)}
                    </TableCell>
                    <TableCell className='font-mono text-xs'>
                      {item.prev_error_code || '-'}
                    </TableCell>
                    <TableCell>
                      <Badge
                        variant={item.passed ? 'default' : 'destructive'}
                      >
                        {item.passed
                          ? t('Passed')
                          : item.error_code || t('Failed')}
                      </Badge>
                    </TableCell>
                    <TableCell className='font-mono text-xs tabular-nums'>
                      {formatNumber(item.latency_ms, locale)} ms
                    </TableCell>
                    <TableCell className='max-w-xs text-xs break-words'>
                      {item.message}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        ) : null}

        <DialogFooter>
          <Button type='button' variant='outline' onClick={props.onClose}>
            {t('Close')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
