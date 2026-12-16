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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { handleServerError } from '@/lib/handle-server-error'

import { updateResearchAlertConfig } from '../api'
import { RESEARCH_LINKS_KEYS } from '../constants'
import type { ResearchLinkAlertConfig } from '../types'

interface AlertRulesDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  initialConfig: ResearchLinkAlertConfig | undefined
}

interface AlertFormDraft {
  enabled: boolean
  threshold_pct: string
  min_samples: string
  cooldown_min: string
  window_min: string
}

const DEFAULT_CONFIG: ResearchLinkAlertConfig = {
  enabled: true,
  threshold_pct: 80,
  min_samples: 10,
  cooldown_min: 30,
  window_min: 30,
}

function toDraft(cfg: ResearchLinkAlertConfig): AlertFormDraft {
  return {
    enabled: cfg.enabled,
    threshold_pct: String(cfg.threshold_pct),
    min_samples: String(cfg.min_samples),
    cooldown_min: String(cfg.cooldown_min),
    window_min: String(cfg.window_min),
  }
}

function clampInt(
  raw: string,
  fallback: number,
  minVal: number,
  maxVal: number
): number {
  const parsed = Number.parseInt(raw, 10)
  if (!Number.isFinite(parsed)) return fallback
  return Math.min(maxVal, Math.max(minVal, parsed))
}

export function AlertRulesDialog(props: AlertRulesDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [draft, setDraft] = useState<AlertFormDraft>(
    toDraft(props.initialConfig ?? DEFAULT_CONFIG)
  )

  useEffect(() => {
    if (!props.open) return
    setDraft(toDraft(props.initialConfig ?? DEFAULT_CONFIG))
  }, [props.initialConfig, props.open])

  const saveMutation = useMutation({
    mutationFn: (payload: ResearchLinkAlertConfig) =>
      updateResearchAlertConfig(payload),
    onSuccess: async () => {
      toast.success(t('Extraction alert settings saved'))
      props.onOpenChange(false)
      await queryClient.invalidateQueries({ queryKey: RESEARCH_LINKS_KEYS.all })
    },
    onError: (err) => {
      handleServerError(err)
    },
  })

  function handleSave() {
    saveMutation.mutate({
      enabled: draft.enabled,
      threshold_pct: clampInt(draft.threshold_pct, 80, 1, 99),
      min_samples: clampInt(draft.min_samples, 10, 1, 1000),
      window_min: clampInt(draft.window_min, 30, 5, 1440),
      cooldown_min: clampInt(draft.cooldown_min, 30, 5, 1440),
    })
  }

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className='sm:max-w-md'>
        <DialogHeader>
          <DialogTitle>{t('Extraction Alert Rules')}</DialogTitle>
          <DialogDescription>
            {t(
              'Notify the root administrator when any supported platform drops below the extraction success threshold.'
            )}
          </DialogDescription>
        </DialogHeader>

        <div className='space-y-4'>
          <div className='flex items-center justify-between gap-4 rounded-lg border px-3 py-2.5'>
            <div className='space-y-0.5'>
              <Label htmlFor='research-alert-enabled'>
                {t('Enable periodic anomaly alerts')}
              </Label>
              <p className='text-muted-foreground text-xs'>
                {t('Evaluated every 10 minutes on the master node.')}
              </p>
            </div>
            <Switch
              id='research-alert-enabled'
              checked={draft.enabled}
              onCheckedChange={(checked) =>
                setDraft((prev) => ({ ...prev, enabled: checked }))
              }
            />
          </div>

          <div className='grid grid-cols-2 gap-3'>
            <div className='space-y-1.5'>
              <Label htmlFor='research-alert-threshold'>
                {t('Success rate threshold (%)')}
              </Label>
              <Input
                id='research-alert-threshold'
                type='number'
                min={1}
                max={99}
                value={draft.threshold_pct}
                onChange={(e) =>
                  setDraft((prev) => ({
                    ...prev,
                    threshold_pct: e.target.value,
                  }))
                }
              />
            </div>

            <div className='space-y-1.5'>
              <Label htmlFor='research-alert-samples'>
                {t('Minimum samples')}
              </Label>
              <Input
                id='research-alert-samples'
                type='number'
                min={1}
                max={1000}
                value={draft.min_samples}
                onChange={(e) =>
                  setDraft((prev) => ({
                    ...prev,
                    min_samples: e.target.value,
                  }))
                }
              />
            </div>

            <div className='space-y-1.5'>
              <Label htmlFor='research-alert-window'>
                {t('Sliding window (min)')}
              </Label>
              <Input
                id='research-alert-window'
                type='number'
                min={5}
                max={1440}
                value={draft.window_min}
                onChange={(e) =>
                  setDraft((prev) => ({
                    ...prev,
                    window_min: e.target.value,
                  }))
                }
              />
            </div>

            <div className='space-y-1.5'>
              <Label htmlFor='research-alert-cooldown'>
                {t('Alert cooldown (min)')}
              </Label>
              <Input
                id='research-alert-cooldown'
                type='number'
                min={5}
                max={1440}
                value={draft.cooldown_min}
                onChange={(e) =>
                  setDraft((prev) => ({
                    ...prev,
                    cooldown_min: e.target.value,
                  }))
                }
              />
            </div>
          </div>
        </div>

        <DialogFooter>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='button'
            disabled={saveMutation.isPending}
            onClick={handleSave}
          >
            {saveMutation.isPending ? t('Saving...') : t('Save settings')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
