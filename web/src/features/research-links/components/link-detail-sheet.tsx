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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ExternalLink } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Textarea } from '@/components/ui/textarea'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  getExploreTemplates,
  listResearchEvents,
  patchResearchLink,
} from '../api'
import {
  ENTRY_POINT_LABEL_KEY,
  eventStatusBadgeVariant,
  formatDurationCompact,
  formatUnixTimestamp,
  OPS_STATUS_LABEL_KEY,
  opsStatusBadgeVariant,
  PLATFORM_LABEL_KEY,
  RESEARCH_LINKS_KEYS,
} from '../constants'
import type { ResearchOpsStatus, ResearchVideoLink } from '../types'

interface LinkDetailSheetProps {
  link: ResearchVideoLink | null
  onClose: () => void
  onUpdated?: (updated: ResearchVideoLink) => void
}

const EDITABLE_OPS_STATUSES: ResearchOpsStatus[] = [
  'new',
  'reviewing',
  'adopted',
  'ignored',
]

const SURFACE_OPTIONS = [
  { value: 'app', labelKey: 'Mobile app surface' },
  { value: 'web', labelKey: 'Web studio surface' },
]

export function LinkDetailSheet(props: LinkDetailSheetProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const activeLink = props.link
  const open = activeLink != null

  const [opsStatus, setOpsStatus] = useState<ResearchOpsStatus>('new')
  const [opsNote, setOpsNote] = useState('')
  const [exploreSurface, setExploreSurface] = useState('app')
  const [exploreId, setExploreId] = useState('')

  useEffect(() => {
    if (!activeLink) return
    setOpsStatus(activeLink.ops_status || 'new')
    setOpsNote(activeLink.ops_note || '')
    setExploreSurface(activeLink.linked_explore_surface || 'app')
    setExploreId(activeLink.linked_explore_id || '')
  }, [activeLink])

  const templatesQuery = useQuery({
    queryKey: RESEARCH_LINKS_KEYS.exploreTemplates(exploreSurface),
    queryFn: () => getExploreTemplates(exploreSurface),
    enabled: open,
  })

  const recentEventsQuery = useQuery({
    queryKey: RESEARCH_LINKS_KEYS.linkEvents(activeLink?.id ?? 0),
    queryFn: () =>
      listResearchEvents({
        days: '30',
        platform: 'all',
        status: 'all',
        error_code: 'all',
        entry_point: 'all',
        link_id: activeLink?.id,
        q: '',
        page: 1,
        page_size: 10,
      }),
    enabled: open && (activeLink?.id ?? 0) > 0,
  })

  const saveMutation = useMutation({
    mutationFn: () => {
      if (!activeLink) {
        return Promise.reject(new Error('no active link'))
      }
      return patchResearchLink(activeLink.id, {
        ops_status: opsStatus,
        ops_note: opsNote,
        linked_explore_surface: exploreId ? exploreSurface : '',
        linked_explore_id: exploreId,
      })
    },
    onSuccess: async (updated) => {
      toast.success(t('Link review settings saved'))
      props.onUpdated?.(updated)
      await queryClient.invalidateQueries({ queryKey: RESEARCH_LINKS_KEYS.all })
    },
    onError: (err) => {
      handleServerError(err)
    },
  })

  const conversionRate =
    activeLink && activeLink.unique_user_count > 0
      ? (activeLink.remake_convert_count * 100) / activeLink.unique_user_count
      : 0

  const templateItems = [
    { value: '', label: t('Not linked to a template') },
    ...(templatesQuery.data ?? []).map((tpl) => ({
      value: tpl.id,
      label: tpl.category ? `${tpl.title} (${tpl.category})` : tpl.title,
    })),
  ]

  if (exploreId && !templateItems.some((item) => item.value === exploreId)) {
    templateItems.push({ value: exploreId, label: exploreId })
  }

  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        if (!next) props.onClose()
      }}
    >
      <SheetContent className='sm:max-w-lg'>
        <SheetHeader>
          <SheetTitle>{t('Imported Link Review')}</SheetTitle>
        </SheetHeader>

        {activeLink ? (
          <div className='space-y-5 overflow-y-auto px-4 pb-6'>
            <div className='bg-muted/30 space-y-2 rounded-lg border p-3'>
              <div className='flex flex-wrap items-center justify-between gap-2'>
                <Badge variant='outline'>
                  {t(
                    PLATFORM_LABEL_KEY[activeLink.platform] ??
                      activeLink.platform
                  )}
                </Badge>
                <Badge variant={opsStatusBadgeVariant(activeLink.ops_status)}>
                  {t(
                    OPS_STATUS_LABEL_KEY[activeLink.ops_status] ??
                      activeLink.ops_status
                  )}
                </Badge>
              </div>
              <p className='text-sm font-medium break-words'>
                {activeLink.title || activeLink.canonical_url}
              </p>
              <div className='flex items-center gap-1.5 text-xs'>
                <span className='text-muted-foreground min-w-0 flex-1 truncate font-mono'>
                  {activeLink.canonical_url}
                </span>
                <CopyButton
                  value={activeLink.canonical_url}
                  size='icon'
                  aria-label={t('Copy canonical URL')}
                />
                {activeLink.canonical_url.startsWith('http') ? (
                  <a
                    href={activeLink.canonical_url}
                    target='_blank'
                    rel='noreferrer'
                    aria-label={t('Open source URL')}
                    className='text-muted-foreground hover:text-foreground inline-flex size-8 items-center justify-center rounded-md'
                  >
                    <ExternalLink className='size-4' />
                  </a>
                ) : null}
              </div>
              <dl className='grid grid-cols-2 gap-2 pt-1 text-xs'>
                <div>
                  <dt className='text-muted-foreground'>{t('Creator')}</dt>
                  <dd className='font-medium'>
                    {activeLink.author_handle || activeLink.author_name || '-'}
                  </dd>
                </div>
                <div>
                  <dt className='text-muted-foreground'>{t('Duration')}</dt>
                  <dd className='font-mono tabular-nums'>
                    {formatDurationCompact(activeLink.duration_sec)}
                  </dd>
                </div>
                <div>
                  <dt className='text-muted-foreground'>
                    {t('Unique users / Imports')}
                  </dt>
                  <dd className='font-mono tabular-nums'>
                    {formatNumber(activeLink.unique_user_count, locale)} /{' '}
                    {formatNumber(activeLink.total_imports, locale)}
                  </dd>
                </div>
                <div>
                  <dt className='text-muted-foreground'>
                    {t('Remake conversion')}
                  </dt>
                  <dd className='font-mono tabular-nums'>
                    {formatNumber(activeLink.remake_convert_count, locale)} (
                    {formatNumber(conversionRate, locale)}%)
                  </dd>
                </div>
              </dl>
            </div>

            <div className='space-y-3'>
              <h3 className='text-sm font-semibold'>
                {t('Triage and Template Mapping')}
              </h3>
              <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                <div className='space-y-1.5'>
                  <Label htmlFor='research-link-ops-status'>
                    {t('Triage status')}
                  </Label>
                  <Select
                    items={EDITABLE_OPS_STATUSES.map((value) => ({
                      value,
                      label: t(OPS_STATUS_LABEL_KEY[value]),
                    }))}
                    value={opsStatus}
                    onValueChange={(next) => {
                      if (next) setOpsStatus(next as ResearchOpsStatus)
                    }}
                  >
                    <SelectTrigger
                      id='research-link-ops-status'
                      className='w-full'
                    >
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent alignItemWithTrigger={false}>
                      {EDITABLE_OPS_STATUSES.map((value) => (
                        <SelectItem key={value} value={value}>
                          {t(OPS_STATUS_LABEL_KEY[value])}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>

                <div className='space-y-1.5'>
                  <Label htmlFor='research-link-surface'>
                    {t('Explore surface')}
                  </Label>
                  <Select
                    items={SURFACE_OPTIONS.map((opt) => ({
                      value: opt.value,
                      label: t(opt.labelKey),
                    }))}
                    value={exploreSurface}
                    onValueChange={(next) => {
                      if (next) setExploreSurface(next)
                    }}
                  >
                    <SelectTrigger id='research-link-surface' className='w-full'>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent alignItemWithTrigger={false}>
                      {SURFACE_OPTIONS.map((opt) => (
                        <SelectItem key={opt.value} value={opt.value}>
                          {t(opt.labelKey)}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </div>

              <div className='space-y-1.5'>
                <div className='flex items-center justify-between gap-2'>
                  <Label htmlFor='research-link-template'>
                    {t('Linked Explore template')}
                  </Label>
                  {templatesQuery.isError ? (
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      className='h-6 px-2 text-xs'
                      onClick={() => templatesQuery.refetch()}
                    >
                      {t('Retry')}
                    </Button>
                  ) : null}
                </div>
                <Select
                  items={templateItems}
                  value={exploreId}
                  onValueChange={(next) => {
                    setExploreId(next ?? '')
                  }}
                >
                  <SelectTrigger id='research-link-template' className='w-full'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    {templateItems.map((item) => (
                      <SelectItem
                        key={item.value || '__none'}
                        value={item.value}
                      >
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              <div className='space-y-1.5'>
                <Label htmlFor='research-link-ops-note'>
                  {t('Reviewer note')}
                </Label>
                <Textarea
                  id='research-link-ops-note'
                  value={opsNote}
                  onChange={(event) => setOpsNote(event.target.value)}
                  placeholder={t(
                    'Add editorial rationale, scene notes, or rejection reason...'
                  )}
                  maxLength={500}
                />
              </div>

              <div className='flex justify-end'>
                <Button
                  type='button'
                  disabled={saveMutation.isPending}
                  onClick={() => saveMutation.mutate()}
                >
                  {saveMutation.isPending ? t('Saving...') : t('Save review')}
                </Button>
              </div>
            </div>

            <div className='space-y-2 border-t pt-4'>
              <h3 className='text-sm font-semibold'>
                {t('Recent Intake Events')}
              </h3>
              {recentEventsQuery.isLoading ? <LoadingState size='sm' /> : null}
              {recentEventsQuery.isError ? (
                <ErrorState onRetry={() => recentEventsQuery.refetch()} />
              ) : null}
              {!recentEventsQuery.isLoading &&
              !recentEventsQuery.isError &&
              (recentEventsQuery.data?.items.length ?? 0) === 0 ? (
                <EmptyState title={t('No intake events recorded')} />
              ) : null}
              <ul className='space-y-2 text-xs'>
                {(recentEventsQuery.data?.items ?? []).map((evt) => (
                  <li key={evt.id} className='rounded-md border px-3 py-2'>
                    <div className='flex items-center justify-between gap-2'>
                      <Badge variant={eventStatusBadgeVariant(evt.status)}>
                        {evt.status === 'succeeded'
                          ? t('Succeeded')
                          : evt.error_code || t('Failed')}
                      </Badge>
                      <span className='text-muted-foreground font-mono tabular-nums'>
                        {formatUnixTimestamp(evt.created_at, locale)}
                      </span>
                    </div>
                    <div className='text-muted-foreground mt-1 flex flex-wrap items-center justify-between gap-2'>
                      <span>
                        {t(
                          ENTRY_POINT_LABEL_KEY[evt.entry_point] ??
                            evt.entry_point
                        )}
                      </span>
                      <span className='font-mono tabular-nums'>
                        {evt.linked_task_id
                          ? `${t('Task')}: ${evt.linked_task_id}`
                          : `${formatNumber(evt.latency_ms, locale)} ms`}
                      </span>
                    </div>
                  </li>
                ))}
              </ul>
            </div>
          </div>
        ) : null}
      </SheetContent>
    </Sheet>
  )
}
