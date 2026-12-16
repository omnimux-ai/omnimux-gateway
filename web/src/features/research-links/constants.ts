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
import type {
  ResearchLinkSort,
  ResearchOpsStatus,
  ResearchTimeRangeDays,
} from './types'

export const RESEARCH_LINKS_KEYS = {
  all: ['research-links'] as const,
  overview: (days: ResearchTimeRangeDays) =>
    ['research-links', 'overview', days] as const,
  links: (params: Record<string, unknown>) =>
    ['research-links', 'links', params] as const,
  events: (params: Record<string, unknown>) =>
    ['research-links', 'events', params] as const,
  linkEvents: (linkId: number) =>
    ['research-links', 'link-events', linkId] as const,
  exploreTemplates: (surface: string) =>
    ['research-links', 'explore-templates', surface] as const,
  alertConfig: ['research-links', 'alert-config'] as const,
}

export const RESEARCH_TIME_RANGE_OPTIONS: Array<{
  value: ResearchTimeRangeDays
  labelKey: string
}> = [
  { value: '1', labelKey: 'Last 24 hours' },
  { value: '7', labelKey: 'Last 7 days' },
  { value: '30', labelKey: 'Last 30 days' },
]

export const SUPPORTED_PLATFORM_OPTIONS: Array<{
  value: string
  labelKey: string
}> = [
  { value: 'all', labelKey: 'All platforms' },
  { value: 'douyin', labelKey: 'Douyin' },
  { value: 'xiaohongshu', labelKey: 'Xiaohongshu' },
  { value: 'wechat_channels', labelKey: 'WeChat Channels' },
  { value: 'tiktok', labelKey: 'TikTok' },
  { value: 'kuaishou', labelKey: 'Kuaishou' },
  { value: 'bilibili', labelKey: 'Bilibili' },
  { value: 'instagram', labelKey: 'Instagram' },
  { value: 'x', labelKey: 'X' },
  { value: 'youtube', labelKey: 'YouTube' },
  { value: 'direct', labelKey: 'Direct media' },
  { value: 'other', labelKey: 'Other' },
]

export const PLATFORM_LABEL_KEY: Record<string, string> = {
  douyin: 'Douyin',
  xiaohongshu: 'Xiaohongshu',
  wechat_channels: 'WeChat Channels',
  tiktok: 'TikTok',
  kuaishou: 'Kuaishou',
  bilibili: 'Bilibili',
  instagram: 'Instagram',
  x: 'X',
  youtube: 'YouTube',
  direct: 'Direct media',
  other: 'Other',
}

export const OPS_STATUS_OPTIONS: Array<{
  value: 'all' | ResearchOpsStatus
  labelKey: string
}> = [
  { value: 'all', labelKey: 'All triage states' },
  { value: 'new', labelKey: 'New' },
  { value: 'reviewing', labelKey: 'Reviewing' },
  { value: 'adopted', labelKey: 'Adopted' },
  { value: 'ignored', labelKey: 'Ignored' },
]

export const OPS_STATUS_LABEL_KEY: Record<ResearchOpsStatus, string> = {
  new: 'New',
  reviewing: 'Reviewing',
  adopted: 'Adopted',
  ignored: 'Ignored',
}

export const LINK_SORT_OPTIONS: Array<{
  value: ResearchLinkSort
  labelKey: string
}> = [
  { value: 'unique_users', labelKey: 'Unique users' },
  { value: 'total_imports', labelKey: 'Total imports' },
  { value: 'remake_count', labelKey: 'Remake conversions' },
  { value: 'failures', labelKey: 'Failure count' },
  { value: 'recent', labelKey: 'Most recent' },
]

export const ENTRY_POINT_OPTIONS: Array<{
  value: string
  labelKey: string
}> = [
  { value: 'all', labelKey: 'All entry points' },
  { value: 'gateway_research', labelKey: 'Gateway extraction' },
  { value: 'client_rejected', labelKey: 'Client rejected' },
  { value: 'direct_imported', labelKey: 'Direct video URL' },
  { value: 'share_extension', labelKey: 'Share extension' },
]

export const ENTRY_POINT_LABEL_KEY: Record<string, string> = {
  gateway_research: 'Gateway extraction',
  client_rejected: 'Client rejected',
  direct_imported: 'Direct video URL',
  share_extension: 'Share extension',
}

export const EVENT_STATUS_OPTIONS: Array<{
  value: string
  labelKey: string
}> = [
  { value: 'all', labelKey: 'All statuses' },
  { value: 'succeeded', labelKey: 'Succeeded' },
  { value: 'failed', labelKey: 'Failed' },
]

export const MAX_DRY_RUN_BATCH = 50
export const MAX_LIVE_PROBE_BATCH = 10

export function opsStatusBadgeVariant(
  status: string
): 'default' | 'secondary' | 'warning' | 'outline' {
  switch (status) {
    case 'adopted':
      return 'default'
    case 'reviewing':
      return 'warning'
    case 'ignored':
      return 'outline'
    default:
      return 'secondary'
  }
}

export function eventStatusBadgeVariant(
  status: string
): 'default' | 'destructive' {
  return status === 'succeeded' ? 'default' : 'destructive'
}

export function formatUnixTimestamp(
  unixSec: number,
  locale?: string
): string {
  if (!unixSec || unixSec <= 0) return '-'
  return Intl.DateTimeFormat(locale, {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  }).format(new Date(unixSec * 1000))
}

export function formatDurationCompact(seconds: number): string {
  if (!seconds || seconds <= 0) return '-'
  const mins = Math.floor(seconds / 60)
  const secs = Math.floor(seconds % 60)
  return `${mins}:${secs.toString().padStart(2, '0')}`
}
