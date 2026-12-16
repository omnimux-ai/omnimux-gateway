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
import {
  AlertTriangle,
  Bell,
  FlaskConical,
  Play,
  RefreshCw,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  getResearchOverview,
  listResearchEvents,
  listResearchLinks,
  runResearchRegression,
} from './api'
import { AlertRulesDialog } from './components/alert-rules-dialog'
import { LinkDetailSheet } from './components/link-detail-sheet'
import {
  ProbeConfirmDialog,
  RegressionResultDialog,
} from './components/regression-dialog'
import {
  ENTRY_POINT_LABEL_KEY,
  ENTRY_POINT_OPTIONS,
  EVENT_STATUS_OPTIONS,
  eventStatusBadgeVariant,
  formatDurationCompact,
  formatUnixTimestamp,
  LINK_SORT_OPTIONS,
  MAX_DRY_RUN_BATCH,
  MAX_LIVE_PROBE_BATCH,
  OPS_STATUS_LABEL_KEY,
  OPS_STATUS_OPTIONS,
  opsStatusBadgeVariant,
  PLATFORM_LABEL_KEY,
  RESEARCH_LINKS_KEYS,
  RESEARCH_TIME_RANGE_OPTIONS,
  SUPPORTED_PLATFORM_OPTIONS,
} from './constants'
import type {
  RegressionBatchResult,
  ResearchLinkSort,
  ResearchTimeRangeDays,
  ResearchVideoLink,
} from './types'

const PAGE_SIZE = 20

function successToneClass(rate: number, total: number): string {
  if (total === 0) return 'text-muted-foreground'
  if (rate < 80) return 'text-destructive'
  if (rate < 95) return 'text-amber-500'
  return 'text-emerald-500'
}

export function ResearchLinksPage() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const [days, setDays] = useState<ResearchTimeRangeDays>('7')
  const [activeTab, setActiveTab] = useState<'links' | 'events'>('links')

  const [linkPlatform, setLinkPlatform] = useState('all')
  const [linkOpsStatus, setLinkOpsStatus] = useState('all')
  const [linkSort, setLinkSort] = useState<ResearchLinkSort>('unique_users')
  const [linkSearch, setLinkSearch] = useState('')
  const [linkPage, setLinkPage] = useState(1)

  const [eventPlatform, setEventPlatform] = useState('all')
  const [eventStatus, setEventStatus] = useState('all')
  const [eventEntryPoint, setEventEntryPoint] = useState('all')
  const [eventErrorCode, setEventErrorCode] = useState('all')
  const [eventSearch, setEventSearch] = useState('')
  const [eventPage, setEventPage] = useState(1)
  const [selectedEventIds, setSelectedEventIds] = useState<number[]>([])

  const [detailLink, setDetailLink] = useState<ResearchVideoLink | null>(null)
  const [alertDialogOpen, setAlertDialogOpen] = useState(false)
  const [probeConfirmOpen, setProbeConfirmOpen] = useState(false)
  const [regressionResult, setRegressionResult] =
    useState<RegressionBatchResult | null>(null)

  const overviewQuery = useQuery({
    queryKey: RESEARCH_LINKS_KEYS.overview(days),
    queryFn: () => getResearchOverview(days),
  })

  const linksQueryParams = useMemo(
    () => ({
      days,
      platform: linkPlatform,
      ops_status: linkOpsStatus,
      sort: linkSort,
      q: linkSearch.trim(),
      page: linkPage,
      page_size: PAGE_SIZE,
    }),
    [days, linkOpsStatus, linkPage, linkPlatform, linkSearch, linkSort]
  )

  const linksQuery = useQuery({
    queryKey: RESEARCH_LINKS_KEYS.links(linksQueryParams),
    queryFn: () => listResearchLinks(linksQueryParams),
  })

  const eventsQueryParams = useMemo(
    () => ({
      days,
      platform: eventPlatform,
      status: eventStatus,
      error_code: eventErrorCode,
      entry_point: eventEntryPoint,
      q: eventSearch.trim(),
      page: eventPage,
      page_size: PAGE_SIZE,
    }),
    [
      days,
      eventEntryPoint,
      eventErrorCode,
      eventPage,
      eventPlatform,
      eventSearch,
      eventStatus,
    ]
  )

  const eventsQuery = useQuery({
    queryKey: RESEARCH_LINKS_KEYS.events(eventsQueryParams),
    queryFn: () => listResearchEvents(eventsQueryParams),
  })

  const regressionMutation = useMutation({
    mutationFn: runResearchRegression,
    onSuccess: (data) => {
      setProbeConfirmOpen(false)
      setRegressionResult(data)
    },
    onError: (err) => {
      handleServerError(err)
    },
  })

  const overview = overviewQuery.data
  const linkRows = linksQuery.data?.items ?? []
  const linkTotal = linksQuery.data?.total ?? 0
  const eventRows = useMemo(() => eventsQuery.data?.items ?? [], [eventsQuery.data?.items])
  const eventTotal = eventsQuery.data?.total ?? 0

  const errorCodeOptions = useMemo(() => {
    const base = [{ value: 'all', label: t('All error codes') }]
    const seen = new Set<string>()
    for (const err of overview?.error_stats ?? []) {
      if (!err.error_code || seen.has(err.error_code)) continue
      seen.add(err.error_code)
      base.push({ value: err.error_code, label: err.error_code })
    }
    if (eventErrorCode !== 'all' && !seen.has(eventErrorCode)) {
      base.push({ value: eventErrorCode, label: eventErrorCode })
    }
    return base
  }, [eventErrorCode, overview?.error_stats, t])

  const allVisibleEventsSelected =
    eventRows.length > 0 &&
    eventRows.every((row) => selectedEventIds.includes(row.id))

  function toggleSelectAllVisible(checked: boolean) {
    if (!checked) {
      const visibleSet = new Set(eventRows.map((row) => row.id))
      setSelectedEventIds((prev) => prev.filter((id) => !visibleSet.has(id)))
      return
    }
    const next = new Set(selectedEventIds)
    for (const row of eventRows) {
      next.add(row.id)
    }
    setSelectedEventIds([...next])
  }

  function toggleEventSelection(eventId: number, checked: boolean) {
    setSelectedEventIds((prev) => {
      if (checked) {
        return prev.includes(eventId) ? prev : [...prev, eventId]
      }
      return prev.filter((id) => id !== eventId)
    })
  }

  function handleDryRunRegression() {
    if (selectedEventIds.length === 0) return
    if (selectedEventIds.length > MAX_DRY_RUN_BATCH) {
      toast.error(
        t('Dry-run regression supports at most {{limit}} events per batch', {
          limit: MAX_DRY_RUN_BATCH,
        })
      )
      return
    }
    regressionMutation.mutate({
      mode: 'dry_run',
      event_ids: selectedEventIds,
    })
  }

  function handleOpenProbeConfirm() {
    if (selectedEventIds.length === 0) return
    if (selectedEventIds.length > MAX_LIVE_PROBE_BATCH) {
      toast.error(
        t('Live probe supports at most {{limit}} events per batch', {
          limit: MAX_LIVE_PROBE_BATCH,
        })
      )
      return
    }
    setProbeConfirmOpen(true)
  }

  function jumpToFailedPlatformEvents(platform: string, errorCode = 'all') {
    setEventPlatform(platform)
    setEventStatus('failed')
    setEventErrorCode(errorCode)
    setEventPage(1)
    setActiveTab('events')
  }

  const remakeRatePct =
    overview && overview.unique_users > 0
      ? (overview.remake_converts * 100) / overview.unique_users
      : 0

  return (
    <>
      <SectionPageLayout stackActionsOnMobile>
      <SectionPageLayout.Title>{t('Imported Links')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Select
          items={RESEARCH_TIME_RANGE_OPTIONS.map((opt) => ({
            value: opt.value,
            label: t(opt.labelKey),
          }))}
          value={days}
          onValueChange={(next) => {
            if (!next) return
            setDays(next as ResearchTimeRangeDays)
            setLinkPage(1)
            setEventPage(1)
          }}
        >
          <SelectTrigger aria-label={t('Time range')} className='w-36'>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            {RESEARCH_TIME_RANGE_OPTIONS.map((opt) => (
              <SelectItem key={opt.value} value={opt.value}>
                {t(opt.labelKey)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>

        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={() => setAlertDialogOpen(true)}
        >
          <Bell className='mr-1.5 size-4' />
          {t('Alert Rules')}
        </Button>

        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={() =>
            queryClient.invalidateQueries({ queryKey: RESEARCH_LINKS_KEYS.all })
          }
        >
          <RefreshCw className='mr-1.5 size-4' />
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>

      <SectionPageLayout.Content>
        <div className='space-y-4'>
          {overview && overview.active_alerts.length > 0 ? (
            <div className='border-destructive/40 bg-destructive/10 flex flex-wrap items-center justify-between gap-3 rounded-lg border px-4 py-3'>
              <div className='flex items-start gap-2.5'>
                <AlertTriangle className='text-destructive mt-0.5 size-4 shrink-0' />
                <div className='space-y-1 text-sm'>
                  <p className='text-destructive font-medium'>
                    {t(
                      'Platform extraction success rate dropped below threshold'
                    )}
                  </p>
                  <div className='flex flex-wrap gap-2'>
                    {overview.active_alerts.map((alert) => (
                      <Button
                        key={alert.platform}
                        type='button'
                        variant='outline'
                        size='sm'
                        className='h-7 text-xs'
                        onClick={() =>
                          jumpToFailedPlatformEvents(alert.platform)
                        }
                      >
                        {t(
                          PLATFORM_LABEL_KEY[alert.platform] ?? alert.platform
                        )}{' '}
                        {formatNumber(alert.success_rate, locale)}% (
                        {formatNumber(alert.total_samples, locale)})
                      </Button>
                    ))}
                  </div>
                </div>
              </div>
            </div>
          ) : null}

          {overviewQuery.isLoading ? <LoadingState /> : null}
          {overviewQuery.isError ? (
            <ErrorState
              description={t('Failed to load imported video link metrics.')}
              onRetry={() => overviewQuery.refetch()}
            />
          ) : null}

          {!overviewQuery.isLoading && !overviewQuery.isError && overview ? (
            <div className='grid grid-cols-2 gap-3 lg:grid-cols-4'>
              <Card size='sm'>
                <CardHeader>
                  <CardTitle className='text-muted-foreground text-xs font-medium'>
                    {t('Total Imports')}
                  </CardTitle>
                </CardHeader>
                <CardContent>
                  <p className='text-2xl font-semibold tabular-nums'>
                    {formatNumber(overview.total_imports, locale)}
                  </p>
                  <p className='text-muted-foreground mt-1 text-xs tabular-nums'>
                    {t('{{count}} unique users', {
                      count: formatNumber(overview.unique_users, locale),
                    })}
                  </p>
                </CardContent>
              </Card>

              <Card size='sm'>
                <CardHeader>
                  <CardTitle className='text-muted-foreground text-xs font-medium'>
                    {t('Parse Success Rate')}
                  </CardTitle>
                </CardHeader>
                <CardContent>
                  <p
                    className={`text-2xl font-semibold tabular-nums ${successToneClass(overview.success_rate, overview.total_imports)}`}
                  >
                    {formatNumber(overview.success_rate, locale)}%
                  </p>
                  <p className='text-muted-foreground mt-1 text-xs tabular-nums'>
                    {t('{{failed}} failed', {
                      failed: formatNumber(overview.failure_count, locale),
                    })}
                  </p>
                </CardContent>
              </Card>

              <Card size='sm'>
                <CardHeader>
                  <CardTitle className='text-muted-foreground text-xs font-medium'>
                    {t('Unique Links')}
                  </CardTitle>
                </CardHeader>
                <CardContent>
                  <p className='text-2xl font-semibold tabular-nums'>
                    {formatNumber(overview.unique_links, locale)}
                  </p>
                </CardContent>
              </Card>

              <Card size='sm'>
                <CardHeader>
                  <CardTitle className='text-muted-foreground text-xs font-medium'>
                    {t('Remake Conversions')}
                  </CardTitle>
                </CardHeader>
                <CardContent>
                  <p className='text-2xl font-semibold tabular-nums'>
                    {formatNumber(overview.remake_converts, locale)}
                  </p>
                  <p className='text-muted-foreground mt-1 text-xs tabular-nums'>
                    {formatNumber(remakeRatePct, locale)}%{' '}
                    {t('of active users')}
                  </p>
                </CardContent>
              </Card>
            </div>
          ) : null}

          {!overviewQuery.isLoading && !overviewQuery.isError && overview ? (
            <div className='grid grid-cols-1 gap-3 lg:grid-cols-3'>
              <Card size='sm' className='lg:col-span-2'>
                <CardHeader>
                  <CardTitle className='text-sm'>
                    {t('Platform Distribution and Health')}
                  </CardTitle>
                </CardHeader>
                <CardContent>
                  <div className='grid grid-cols-2 gap-2 sm:grid-cols-4'>
                    {overview.platform_stats.map((stat) => (
                      <button
                        key={stat.platform}
                        type='button'
                        className='hover:bg-muted/50 rounded-md border px-2.5 py-2 text-left transition-colors'
                        onClick={() => {
                          setLinkPlatform(stat.platform)
                          setLinkPage(1)
                          setActiveTab('links')
                        }}
                      >
                        <div className='flex items-center justify-between gap-1 text-xs font-medium'>
                          <span className='truncate'>
                            {t(
                              PLATFORM_LABEL_KEY[stat.platform] ?? stat.platform
                            )}
                          </span>
                          <span
                            className={`font-mono tabular-nums ${successToneClass(stat.success_rate, stat.total_imports)}`}
                          >
                            {stat.total_imports > 0
                              ? `${formatNumber(stat.success_rate, locale)}%`
                              : '-'}
                          </span>
                        </div>
                        <p className='text-muted-foreground mt-1 font-mono text-xs tabular-nums'>
                          {formatNumber(stat.total_imports, locale)}{' '}
                          {t('imports')}
                        </p>
                      </button>
                    ))}
                  </div>
                </CardContent>
              </Card>

              <Card size='sm'>
                <CardHeader>
                  <CardTitle className='text-sm'>
                    {t('Top Extraction Failures')}
                  </CardTitle>
                </CardHeader>
                <CardContent>
                  {overview.error_stats.length === 0 ? (
                    <p className='text-muted-foreground text-xs'>
                      {t('No failures recorded in this window.')}
                    </p>
                  ) : (
                    <div className='space-y-1.5'>
                      {overview.error_stats.slice(0, 6).map((errStat) => (
                        <button
                          key={errStat.error_code}
                          type='button'
                          className='hover:bg-muted/50 flex w-full items-center justify-between rounded-md border px-2.5 py-1.5 text-xs transition-colors'
                          onClick={() =>
                            jumpToFailedPlatformEvents(
                              'all',
                              errStat.error_code
                            )
                          }
                        >
                          <span className='truncate font-mono'>
                            {errStat.error_code}
                          </span>
                          <Badge variant='destructive' className='tabular-nums'>
                            {formatNumber(errStat.count, locale)}
                          </Badge>
                        </button>
                      ))}
                    </div>
                  )}
                </CardContent>
              </Card>
            </div>
          ) : null}

          <Tabs
            value={activeTab}
            onValueChange={(next) => {
              if (next === 'links' || next === 'events') {
                setActiveTab(next)
              }
            }}
          >
            <TabsList>
              <TabsTrigger value='links'>{t('Hot Links')}</TabsTrigger>
              <TabsTrigger value='events'>{t('Import Events')}</TabsTrigger>
            </TabsList>

            <TabsContent value='links' className='space-y-3 pt-2'>
              <div className='flex flex-wrap items-center gap-2'>
                <Input
                  value={linkSearch}
                  onChange={(e) => {
                    setLinkSearch(e.target.value)
                    setLinkPage(1)
                  }}
                  placeholder={t(
                    'Search title, URL, creator handle, or template ID'
                  )}
                  className='w-full sm:w-64'
                />

                <Select
                  items={SUPPORTED_PLATFORM_OPTIONS.map((opt) => ({
                    value: opt.value,
                    label: t(opt.labelKey),
                  }))}
                  value={linkPlatform}
                  onValueChange={(next) => {
                    if (!next) return
                    setLinkPlatform(next)
                    setLinkPage(1)
                  }}
                >
                  <SelectTrigger aria-label={t('Platform filter')} className='w-36'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    {SUPPORTED_PLATFORM_OPTIONS.map((opt) => (
                      <SelectItem key={opt.value} value={opt.value}>
                        {t(opt.labelKey)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>

                <Select
                  items={OPS_STATUS_OPTIONS.map((opt) => ({
                    value: opt.value,
                    label: t(opt.labelKey),
                  }))}
                  value={linkOpsStatus}
                  onValueChange={(next) => {
                    if (!next) return
                    setLinkOpsStatus(next)
                    setLinkPage(1)
                  }}
                >
                  <SelectTrigger aria-label={t('Triage filter')} className='w-36'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    {OPS_STATUS_OPTIONS.map((opt) => (
                      <SelectItem key={opt.value} value={opt.value}>
                        {t(opt.labelKey)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>

                <Select
                  items={LINK_SORT_OPTIONS.map((opt) => ({
                    value: opt.value,
                    label: t(opt.labelKey),
                  }))}
                  value={linkSort}
                  onValueChange={(next) => {
                    if (!next) return
                    setLinkSort(next as ResearchLinkSort)
                    setLinkPage(1)
                  }}
                >
                  <SelectTrigger aria-label={t('Sort order')} className='w-40'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    {LINK_SORT_OPTIONS.map((opt) => (
                      <SelectItem key={opt.value} value={opt.value}>
                        {t(opt.labelKey)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              {linksQuery.isLoading ? <LoadingState /> : null}
              {linksQuery.isError ? (
                <ErrorState onRetry={() => linksQuery.refetch()} />
              ) : null}
              {!linksQuery.isLoading &&
              !linksQuery.isError &&
              linkRows.length === 0 ? (
                <EmptyState title={t('No imported video links found')} />
              ) : null}

              {!linksQuery.isLoading &&
              !linksQuery.isError &&
              linkRows.length > 0 ? (
                <div className='bg-card overflow-hidden rounded-lg border'>
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('Platform')}</TableHead>
                        <TableHead>{t('Video & Creator')}</TableHead>
                        <TableHead className='text-right'>
                          {t('Users')}
                        </TableHead>
                        <TableHead className='text-right'>
                          {t('Imports')}
                        </TableHead>
                        <TableHead className='text-right'>
                          {t('Remakes')}
                        </TableHead>
                        <TableHead>{t('Triage')}</TableHead>
                        <TableHead>{t('Template')}</TableHead>
                        <TableHead>{t('Last seen')}</TableHead>
                        <TableHead className='text-right'>
                          {t('Actions')}
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {linkRows.map((row) => (
                        <TableRow key={row.id}>
                          <TableCell>
                            <Badge variant='outline'>
                              {t(
                                PLATFORM_LABEL_KEY[row.platform] ?? row.platform
                              )}
                            </Badge>
                          </TableCell>
                          <TableCell className='max-w-xs'>
                            <p className='truncate font-medium'>
                              {row.title || row.canonical_url}
                            </p>
                            <p className='text-muted-foreground truncate text-xs'>
                              {row.author_handle || row.author_name || '-'}
                              {row.duration_sec > 0
                                ? ` (${formatDurationCompact(row.duration_sec)})`
                                : ''}
                            </p>
                          </TableCell>
                          <TableCell className='text-right font-mono tabular-nums'>
                            {formatNumber(row.unique_user_count, locale)}
                          </TableCell>
                          <TableCell className='text-right font-mono tabular-nums'>
                            {formatNumber(row.total_imports, locale)}
                          </TableCell>
                          <TableCell className='text-right font-mono tabular-nums'>
                            {formatNumber(row.remake_convert_count, locale)}
                          </TableCell>
                          <TableCell>
                            <Badge variant={opsStatusBadgeVariant(row.ops_status)}>
                              {t(
                                OPS_STATUS_LABEL_KEY[row.ops_status] ??
                                  row.ops_status
                              )}
                            </Badge>
                          </TableCell>
                          <TableCell className='font-mono text-xs'>
                            {row.linked_explore_id || '-'}
                          </TableCell>
                          <TableCell className='text-muted-foreground font-mono text-xs tabular-nums'>
                            {formatUnixTimestamp(row.last_seen_at, locale)}
                          </TableCell>
                          <TableCell className='text-right'>
                            <div className='inline-flex items-center gap-1'>
                              <CopyButton
                                value={row.canonical_url}
                                size='icon'
                                aria-label={t('Copy canonical URL')}
                              />
                              <Button
                                type='button'
                                variant='outline'
                                size='sm'
                                onClick={() => setDetailLink(row)}
                              >
                                {t('Review')}
                              </Button>
                            </div>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              ) : null}

              <div className='flex items-center justify-between text-xs'>
                <span className='text-muted-foreground tabular-nums'>
                  {t('Total {{count}} links', {
                    count: formatNumber(linkTotal, locale),
                  })}
                </span>
                <div className='flex items-center gap-2'>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    disabled={linkPage <= 1}
                    onClick={() => setLinkPage((p) => Math.max(1, p - 1))}
                  >
                    {t('Previous')}
                  </Button>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    disabled={linkPage * PAGE_SIZE >= linkTotal}
                    onClick={() => setLinkPage((p) => p + 1)}
                  >
                    {t('Next')}
                  </Button>
                </div>
              </div>
            </TabsContent>

            <TabsContent value='events' className='space-y-3 pt-2'>
              <div className='flex flex-wrap items-center gap-2'>
                <Input
                  value={eventSearch}
                  onChange={(e) => {
                    setEventSearch(e.target.value)
                    setEventPage(1)
                  }}
                  placeholder={t('Search URL, host, error, task ID, or request')}
                  className='w-full sm:w-64'
                />

                <Select
                  items={SUPPORTED_PLATFORM_OPTIONS.map((opt) => ({
                    value: opt.value,
                    label: t(opt.labelKey),
                  }))}
                  value={eventPlatform}
                  onValueChange={(next) => {
                    if (!next) return
                    setEventPlatform(next)
                    setEventPage(1)
                  }}
                >
                  <SelectTrigger aria-label={t('Event platform filter')} className='w-36'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    {SUPPORTED_PLATFORM_OPTIONS.map((opt) => (
                      <SelectItem key={opt.value} value={opt.value}>
                        {t(opt.labelKey)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>

                <Select
                  items={ENTRY_POINT_OPTIONS.map((opt) => ({
                    value: opt.value,
                    label: t(opt.labelKey),
                  }))}
                  value={eventEntryPoint}
                  onValueChange={(next) => {
                    if (!next) return
                    setEventEntryPoint(next)
                    setEventPage(1)
                  }}
                >
                  <SelectTrigger aria-label={t('Entry point filter')} className='w-40'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    {ENTRY_POINT_OPTIONS.map((opt) => (
                      <SelectItem key={opt.value} value={opt.value}>
                        {t(opt.labelKey)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>

                <Select
                  items={EVENT_STATUS_OPTIONS.map((opt) => ({
                    value: opt.value,
                    label: t(opt.labelKey),
                  }))}
                  value={eventStatus}
                  onValueChange={(next) => {
                    if (!next) return
                    setEventStatus(next)
                    setEventPage(1)
                  }}
                >
                  <SelectTrigger aria-label={t('Status filter')} className='w-32'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    {EVENT_STATUS_OPTIONS.map((opt) => (
                      <SelectItem key={opt.value} value={opt.value}>
                        {t(opt.labelKey)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>

                <Select
                  items={errorCodeOptions}
                  value={eventErrorCode}
                  onValueChange={(next) => {
                    if (!next) return
                    setEventErrorCode(next)
                    setEventPage(1)
                  }}
                >
                  <SelectTrigger aria-label={t('Error code filter')} className='w-44'>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent alignItemWithTrigger={false}>
                    {errorCodeOptions.map((opt) => (
                      <SelectItem key={opt.value} value={opt.value}>
                        {opt.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>

              <div className='bg-muted/30 flex flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs'>
                <span className='tabular-nums'>
                  {t('{{count}} events selected', {
                    count: formatNumber(selectedEventIds.length, locale),
                  })}
                </span>
                <div className='flex flex-wrap items-center gap-2'>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    disabled={
                      selectedEventIds.length === 0 ||
                      regressionMutation.isPending
                    }
                    onClick={handleDryRunRegression}
                  >
                    <FlaskConical className='mr-1.5 size-3.5' />
                    {t('Dry-Run Regression')}
                  </Button>
                  <Button
                    type='button'
                    size='sm'
                    disabled={
                      selectedEventIds.length === 0 ||
                      regressionMutation.isPending
                    }
                    onClick={handleOpenProbeConfirm}
                  >
                    <Play className='mr-1.5 size-3.5' />
                    {t('Live Probe')}
                  </Button>
                  {selectedEventIds.length > 0 ? (
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      onClick={() => setSelectedEventIds([])}
                    >
                      {t('Clear')}
                    </Button>
                  ) : null}
                </div>
              </div>

              {eventsQuery.isLoading ? <LoadingState /> : null}
              {eventsQuery.isError ? (
                <ErrorState onRetry={() => eventsQuery.refetch()} />
              ) : null}
              {!eventsQuery.isLoading &&
              !eventsQuery.isError &&
              eventRows.length === 0 ? (
                <EmptyState title={t('No import events recorded')} />
              ) : null}

              {!eventsQuery.isLoading &&
              !eventsQuery.isError &&
              eventRows.length > 0 ? (
                <div className='bg-card overflow-hidden rounded-lg border'>
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead className='w-10'>
                          <Checkbox
                            aria-label={t('Select all visible events')}
                            checked={allVisibleEventsSelected}
                            onCheckedChange={(checked) =>
                              toggleSelectAllVisible(Boolean(checked))
                            }
                          />
                        </TableHead>
                        <TableHead>{t('Time')}</TableHead>
                        <TableHead>{t('Platform')}</TableHead>
                        <TableHead>{t('Entry Point')}</TableHead>
                        <TableHead>{t('Source URL')}</TableHead>
                        <TableHead>{t('Status & Error')}</TableHead>
                        <TableHead>{t('Linked Task')}</TableHead>
                        <TableHead className='text-right'>
                          {t('Latency')}
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {eventRows.map((evt) => (
                        <TableRow key={evt.id}>
                          <TableCell>
                            <Checkbox
                              aria-label={t('Select event {{id}}', {
                                id: evt.id,
                              })}
                              checked={selectedEventIds.includes(evt.id)}
                              onCheckedChange={(checked) =>
                                toggleEventSelection(evt.id, Boolean(checked))
                              }
                            />
                          </TableCell>
                          <TableCell className='text-muted-foreground font-mono text-xs tabular-nums'>
                            {formatUnixTimestamp(evt.created_at, locale)}
                          </TableCell>
                          <TableCell>
                            <Badge variant='outline'>
                              {t(
                                PLATFORM_LABEL_KEY[evt.platform] ?? evt.platform
                              )}
                            </Badge>
                          </TableCell>
                          <TableCell className='text-xs'>
                            {t(
                              ENTRY_POINT_LABEL_KEY[evt.entry_point] ??
                                evt.entry_point
                            )}
                          </TableCell>
                          <TableCell className='max-w-xs'>
                            <div className='flex items-center gap-1'>
                              <span className='truncate font-mono text-xs'>
                                {evt.canonical_url || evt.raw_host || '-'}
                              </span>
                              {evt.canonical_url ? (
                                <CopyButton
                                  value={evt.canonical_url}
                                  size='icon'
                                  aria-label={t('Copy event URL')}
                                />
                              ) : null}
                            </div>
                          </TableCell>
                          <TableCell>
                            <Badge variant={eventStatusBadgeVariant(evt.status)}>
                              {evt.status === 'succeeded'
                                ? t('Succeeded')
                                : evt.error_code || t('Failed')}
                            </Badge>
                          </TableCell>
                          <TableCell className='font-mono text-xs'>
                            {evt.linked_task_id || '-'}
                          </TableCell>
                          <TableCell className='text-right font-mono text-xs tabular-nums'>
                            {evt.latency_ms > 0
                              ? `${formatNumber(evt.latency_ms, locale)} ms`
                              : '-'}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              ) : null}

              <div className='flex items-center justify-between text-xs'>
                <span className='text-muted-foreground tabular-nums'>
                  {t('Total {{count}} events', {
                    count: formatNumber(eventTotal, locale),
                  })}
                </span>
                <div className='flex items-center gap-2'>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    disabled={eventPage <= 1}
                    onClick={() => setEventPage((p) => Math.max(1, p - 1))}
                  >
                    {t('Previous')}
                  </Button>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    disabled={eventPage * PAGE_SIZE >= eventTotal}
                    onClick={() => setEventPage((p) => p + 1)}
                  >
                    {t('Next')}
                  </Button>
                </div>
              </div>
            </TabsContent>
          </Tabs>
        </div>
      </SectionPageLayout.Content>
      </SectionPageLayout>

      <LinkDetailSheet
        link={detailLink}
        onClose={() => setDetailLink(null)}
        onUpdated={(updated) => setDetailLink(updated)}
      />

      <AlertRulesDialog
        open={alertDialogOpen}
        onOpenChange={setAlertDialogOpen}
      />

      <ProbeConfirmDialog
        open={probeConfirmOpen}
        onOpenChange={setProbeConfirmOpen}
        selectedCount={selectedEventIds.length}
        isLoading={regressionMutation.isPending}
        onConfirm={() =>
          regressionMutation.mutate({
            mode: 'probe',
            confirm_probe: true,
            event_ids: selectedEventIds,
          })
        }
      />

      <RegressionResultDialog
        result={regressionResult}
        onClose={() => setRegressionResult(null)}
      />
    </>
  )
}
